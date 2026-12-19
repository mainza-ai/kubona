"""Chem-bio computational lead context (C4.8): ligand + protein contacts + ADMET.

Given a bounded protein structure (PDB all-heavy-atom contacts; mmCIF falls
back to BioAlign C-alpha context and says so explicitly) and a ligand SMILES,
compute geometric residue-ligand contacts and an RDKit heuristic ADMET
descriptor profile, plus a chem-bio ``lead`` envelope.

This is a computational prioritization lead only: ``binding_claim`` and
``experimental_validation`` are always ``not_assessed``, binding affinity is
never estimated, and no claimable binding/activity/safety conclusion is
emitted. BioAlign's alignment computation is untouched; contact geometry is
new bounded code using its structure parser for mmCIF only.
"""

from __future__ import annotations

import importlib.util
import math
from pathlib import Path
from typing import Any

from .constants import MAX_SMILES_CHARS
from .problem import ProblemValidationError, canonical_json_bytes, normalize_problem, sha256_hex
from .provenance import attach_provenance
from .safety import screen_chemistry_request

MAX_PROTEIN_TEXT_BYTES = 2 * 1024 * 1024
MAX_PROTEIN_ATOMS = 5000
MAX_CONTACTS = 64
CONTACT_CUTOFF_ANGSTROM_DEFAULT = 4.5


def _load_bridge_admet():
    """Load the existing single-source bridge ADMET evaluator without copying it."""
    bridge_chem = Path(__file__).resolve().parents[2] / "bridge" / "chemistry.py"
    if not bridge_chem.exists():
        raise RuntimeError(f"bridge chemistry ADMET evaluator not found at {bridge_chem}")
    spec = importlib.util.spec_from_file_location("kubona_bridge_admet_source", bridge_chem)
    if spec is None or spec.loader is None:
        raise RuntimeError("could not load bridge chemistry ADMET evaluator")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    fn = getattr(mod, "evaluate_molecular_admet", None)
    if not callable(fn):
        raise RuntimeError("bridge chemistry module has no evaluate_molecular_admet")
    return fn


def _ligand_heavy_atoms(smiles: str) -> dict[str, Any]:
    from rdkit import Chem
    from rdkit.Chem import AllChem

    if not isinstance(smiles, str) or not smiles.strip():
        raise ProblemValidationError("invalid_problem", "ligand_smiles must be a non-empty SMILES string")
    smi = smiles.strip()
    if len(smi) > MAX_SMILES_CHARS:
        raise ProblemValidationError("invalid_problem", f"ligand_smiles exceeds {MAX_SMILES_CHARS} characters")
    mol = Chem.MolFromSmiles(smi)
    if mol is None:
        raise ProblemValidationError("invalid_problem", f"invalid ligand SMILES {smi!r}")
    mol_h = Chem.AddHs(mol)
    if AllChem.EmbedMolecule(mol_h, randomSeed=0x5EED) != 0:
        raise ProblemValidationError("invalid_problem", "RDKit could not embed a 3D ligand geometry")
    try:
        AllChem.MMFFOptimizeMolecule(mol_h, maxIters=200)
    except Exception:  # noqa: BLE001
        pass
    conf = mol_h.GetConformer()
    heavy = []
    for i, atom in enumerate(mol_h.GetAtoms()):
        if atom.GetAtomicNum() == 1:
            continue
        pos = conf.GetAtomPosition(i)
        heavy.append({
            "index": i, "symbol": atom.GetSymbol(),
            "x": float(pos.x), "y": float(pos.y), "z": float(pos.z),
        })
    if not heavy:
        raise ProblemValidationError("invalid_problem", "ligand SMILES produced no heavy atoms")
    return {"smiles": smi, "atoms": heavy, "heavy_atom_count": len(heavy),
            "geometry_model": "rdkit_etkdg_mmff_3d_seed_0x5eed"}


def _parse_pdb_heavy_atoms(text: str) -> list[dict[str, Any]]:
    atoms: list[dict[str, Any]] = []
    for line in text.splitlines():
        if not line.startswith(("ATOM  ", "HETATM")):
            continue
        if len(line) < 54:
            continue
        atom_name = line[12:16].strip()
        res_name = line[17:20].strip()
        chain = line[21:22].strip() or "A"
        res_seq = line[22:26].strip()
        try:
            x = float(line[30:38]); y = float(line[38:46]); z = float(line[46:54])
        except ValueError:
            continue
        element = line[76:78].strip().upper() if len(line) >= 78 else ""
        if not element:
            element = "".join(ch for ch in atom_name if ch.isalpha())[:1].upper() or "C"
        if element in ("H", "D") or atom_name.startswith("H"):
            continue
        if res_name in ("HOH", "WAT", "DOD") and line.startswith("HETATM"):
            continue
        if not all(math.isfinite(v) for v in (x, y, z)):
            continue
        atoms.append({
            "chain": chain, "residue_number": res_seq, "residue_name": res_name,
            "atom_name": atom_name, "element": element,
            "x": x, "y": y, "z": z,
        })
        if len(atoms) > MAX_PROTEIN_ATOMS:
            raise ProblemValidationError("unsupported_input", f"protein atom count exceeds cap {MAX_PROTEIN_ATOMS}")
    return atoms


def _parse_structure_ca_atoms(text: str, fmt: str, chain_id: str | None) -> tuple[list[dict[str, Any]], str, dict[str, Any]]:
    from kubona.bioalign.structure import BioAlignError, parse_structure

    try:
        struct = parse_structure(text, fmt=fmt)
        chain = struct.select_chain(chain_id)
    except BioAlignError as exc:
        raise ProblemValidationError("invalid_problem", f"BioAlign structure parse failed: {exc}") from exc
    atoms = []
    for res in chain.residues:
        atoms.append({
            "chain": chain.chain_id, "residue_number": res.label(),
            "residue_name": res.name, "atom_name": "CA", "element": "C",
            "x": float(res.ca[0]), "y": float(res.ca[1]), "z": float(res.ca[2]),
        })
    meta = {"format": struct.fmt, "chain": chain.chain_id,
            "residues": len(chain.residues), "source_sha256": struct.source_sha256}
    return atoms, chain.chain_id, meta


def run_chem_bio_lead(spec: dict[str, Any], *, store: Any | None = None) -> dict[str, Any]:
    """Compute ligand-protein contact context + ADMET heuristic profile (advisory)."""
    if not isinstance(spec, dict):
        return {"success": False, "kind": "chem_bio_lead", "error": "chem-bio spec must be a JSON object", "error_code": "invalid_problem"}
    ligand = spec.get("ligand_smiles") or spec.get("smiles")
    structure_text = spec.get("structure") if isinstance(spec.get("structure"), str) else None
    if structure_text is None and isinstance(spec.get("protein"), dict):
        structure_text = spec["protein"].get("data") if isinstance(spec["protein"].get("data"), str) else None
    fmt = str(spec.get("format") or (spec.get("protein", {}).get("format") if isinstance(spec.get("protein"), dict) else "") or "auto").strip().lower()
    chain_id = spec.get("chain")
    if chain_id is None and isinstance(spec.get("protein"), dict):
        chain_id = spec["protein"].get("chain")
    ligand_name = str(spec.get("ligand_name") or "").strip()
    cutoff = spec.get("contact_cutoff_angstrom", CONTACT_CUTOFF_ANGSTROM_DEFAULT)
    try:
        cutoff_f = float(cutoff)
    except (TypeError, ValueError):
        return {"success": False, "kind": "chem_bio_lead", "error": "contact_cutoff_angstrom must be numeric", "error_code": "invalid_problem"}
    if not math.isfinite(cutoff_f) or cutoff_f < 2.0 or cutoff_f > 6.0:
        return {"success": False, "kind": "chem_bio_lead",
                "error": "contact_cutoff_angstrom must be in [2.0,6.0]", "error_code": "invalid_problem"}
    if not isinstance(structure_text, str) or not structure_text.strip():
        return {"success": False, "kind": "chem_bio_lead", "error": "protein structure text is required", "error_code": "invalid_problem"}
    if len(structure_text.encode("utf-8")) > MAX_PROTEIN_TEXT_BYTES:
        return {"success": False, "kind": "chem_bio_lead", "error": "protein structure exceeds 2 MiB cap", "error_code": "resource_constraint"}
    if fmt not in ("auto", "pdb", "cif", "mmcif"):
        return {"success": False, "kind": "chem_bio_lead", "error": "format must be auto|pdb|cif|mmcif", "error_code": "unsupported_input"}
    # Safety screen: ligand name/smiles + any user-supplied context text.
    safety_input = " ".join(x for x in (
        ligand_name, str(spec.get("context") or ""), str(ligand or ""),
    ) if x).strip()
    safety = screen_chemistry_request(safety_input)
    if safety["decision"] != "allow":
        code = "safety_blocked" if safety["decision"] == "block" else "safety_escalation_required"
        return {"success": False, "kind": "chem_bio_lead",
                "error": str(safety.get("rationale") or "chem-bio safety screen refused"),
                "error_code": code, "safety_decision": safety["decision"],
                "matched_categories": safety.get("matched_categories", [])}
    try:
        lig = _ligand_heavy_atoms(str(ligand or ""))
        is_cif = fmt in ("cif", "mmcif") or (fmt == "auto" and ("data_" in structure_text[:2000] or "_atom_site." in structure_text[:5000]))
        if is_cif:
            protein_atoms, selected_chain, protein_meta = _parse_structure_ca_atoms(structure_text, "cif" if fmt == "auto" else fmt, str(chain_id) if chain_id else None)
            contact_atom_set = "calpha_only_from_bioalign"
        else:
            protein_atoms = _parse_pdb_heavy_atoms(structure_text)
            if not protein_atoms:
                return {"success": False, "kind": "chem_bio_lead",
                        "error": "protein PDB contains no heavy atoms within the supported parser bounds",
                        "error_code": "invalid_problem"}
            selected_chain = str(chain_id).strip() if chain_id else None
            if selected_chain:
                protein_atoms = [a for a in protein_atoms if a["chain"] == selected_chain]
                if not protein_atoms:
                    return {"success": False, "kind": "chem_bio_lead",
                            "error": f"chain {selected_chain!r} has no heavy atoms in the PDB",
                            "error_code": "invalid_problem"}
            else:
                selected_chain = sorted({a["chain"] for a in protein_atoms})[0] if len({a["chain"] for a in protein_atoms}) == 1 else "ALL"
            protein_meta = {
                "format": "pdb", "chain": selected_chain, "heavy_atoms": len(protein_atoms),
                "source_sha256": sha256_hex(structure_text.encode("utf-8")),
            }
            contact_atom_set = "pdb_heavy_atoms"
    except ProblemValidationError as exc:
        return {"success": False, "kind": "chem_bio_lead", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chem_bio_lead",
                "error": f"chem-bio parsing/embedding failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    # Geometric contact search (exact pairwise distances, no binding inference).
    contacts: list[dict[str, Any]] = []
    for la in lig["atoms"]:
        for pa in protein_atoms:
            dx = la["x"] - pa["x"]
            dy = la["y"] - pa["y"]
            dz = la["z"] - pa["z"]
            dist = math.sqrt(dx * dx + dy * dy + dz * dz)
            if dist <= cutoff_f:
                contacts.append({
                    "distance_angstrom": round(dist, 4),
                    "ligand_atom_index": int(la["index"]), "ligand_symbol": la["symbol"],
                    "protein_chain": pa["chain"], "protein_residue": pa["residue_number"],
                    "protein_residue_name": pa["residue_name"], "protein_atom": pa["atom_name"],
                })
    contacts.sort(key=lambda c: (c["distance_angstrom"], c["protein_chain"], c["protein_residue"], c["protein_atom"], c["ligand_atom_index"]))
    contacts = contacts[:MAX_CONTACTS]
    unique_residues: list[str] = []
    for c in contacts:
        label = f"{c['protein_chain']}:{c['protein_residue_name']}{c['protein_residue']}"
        if label not in unique_residues:
            unique_residues.append(label)
    # ADMET profile from the existing single-source bridge evaluator.
    try:
        admet_fn = _load_bridge_admet()
        admet = admet_fn(str(lig["smiles"]))
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chem_bio_lead",
                "error": f"ADMET evaluator unavailable: {type(exc).__name__}: {exc}",
                "error_code": "unsupported_method"}
    out: dict[str, Any] = {
        "success": True,
        "kind": "chem_bio_lead",
        "result_version": "experiment-result-v1",
        "ligand_smiles": lig["smiles"],
        "ligand_name": ligand_name or None,
        "ligand_geometry_model": lig["geometry_model"],
        "ligand_heavy_atom_count": lig["heavy_atom_count"],
        "protein": protein_meta,
        "chain": selected_chain,
        "contact_atom_set": contact_atom_set,
        "contact_cutoff_angstrom": cutoff_f,
        "contact_count": len(contacts),
        "contact_residues": unique_residues[:MAX_CONTACTS],
        "contacts": contacts,
        "admet_profile": {
            "molecular_weight": admet.get("molecular_weight"),
            "clogp": admet.get("clogp"),
            "hbd": admet.get("hbd"), "hba": admet.get("hba"),
            "tpsa": admet.get("tpsa"),
            "qed": admet.get("qed"),
            "lipinski": admet.get("lipinski"),
            "admet": admet.get("admet"),
            "pains_alerts": admet.get("pains_alerts"),
            "sa_score": admet.get("sa_score"),
            "sa_model": admet.get("sa_model"),
            "models_are_heuristic": True,
        },
        "fragment_context": {
            "ligand_heavy_atoms": lig["heavy_atom_count"],
            "contact_residue_count": len(unique_residues),
            "nearest_contact_angstrom": contacts[0]["distance_angstrom"] if contacts else None,
            "contact_residues": unique_residues[:MAX_CONTACTS],
        },
        "binding_affinity": None,
        "binding_claim": "not_assessed",
        "experimental_validation": "not_assessed",
        "computational_lead_only": True,
        "overclaim_lock": {
            "binding_claim": "not_assessed", "affinity_measured": False,
            "activity_measured": False, "safety_claim": "not_assessed",
            "claimable": False,
        },
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "chem_bio_computational_lead",
        "method": "RDKit ligand 3D heavy-atom contact geometry + protein heavy-atom/C-alpha distance filter + heuristic ADMET profile",
        "limitations": (
            "Computational contact/fragment context and heuristic ADMET descriptors only; no docking, "
            "free-energy, binding-affinity, activity, or safety claim is produced. PDB uses heavy-atom "
            "distance contacts; mmCIF uses BioAlign C-alpha atoms only (no side-chain geometry). "
            "Contact proximity is not evidence of binding."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    problem_for_prov = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "chem_bio_ligand", "charge": 0, "spin": 0,
                   "geometry": {"format": "smiles", "data": lig["smiles"]}},
        "method": {"driver": "vqe", "basis": "sto-3g"},
    }
    try:
        normalized = normalize_problem(problem_for_prov)
        return attach_provenance(
            out, normalized, store=store,
            payloads={
                "chem_bio_summary": {
                    "ligand_smiles": lig["smiles"], "protein_meta": protein_meta,
                    "contact_cutoff_angstrom": cutoff_f, "contacts": contacts[:16],
                    "contact_residues": unique_residues[:MAX_CONTACTS],
                },
                "admet_profile": out["admet_profile"],
            },
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chem_bio_lead",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["run_chem_bio_lead"]
