"""Experiment Atom Extractor over Kubona's QEC, VQE, Claims & Memory Ledger (L3a).

Inspired by "The Alien Space of Science" (arXiv:2507.01898 / Lacuna Althea)
adapted to Kubona's verifiable quantum-experiment graph: every settled job
(INCLUDING failed runs!), QEC attempt, claim (INCLUDING contested/disconfirmed
claims!), and Hindsight memory decomposes into typed Experiment Atoms:
  - ``ansatz``           (e.g. givens_1cz, lucj, hea_l2, uccsd)
  - ``molecule``         (e.g. H2, LiH, BeH2, H2O, N2)
  - ``qec_code``         (e.g. bb_72_12_6, weight5_bb_18_4_3, surface_d3, steane_7_1_3)
  - ``decoder``          (e.g. bposd, mwpm, coset_ensemble, belief_matching)
  - ``noise_model``      (e.g. si1000, heron_non_unital, depolarizing)
  - ``mitigation``       (e.g. isa_rz_cdr, vd_m3, ev_m3, mcweeny_1rdm, cut_gnn, zne)
  - ``backend``          (e.g. qiskit_aer, ibm_fez, ibm_kingston, stim)
  - ``theorem_family``   (e.g. css_orthogonality, stabilizer_distance, radial_moments)
  - ``failure_mode``     (e.g. idle_slot_leakage, non_increasing_zne_axis, barren_plateau)

Hard Invariant (Q-81): Strict per-tenant isolation — mixing records from
different ``tenant_id`` values raises ``TenantIsolationError`` immediately.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import re
from dataclasses import dataclass, field
from typing import Any


class TenantIsolationError(ValueError):
    """Raised when records from multiple tenants are passed into one atom graph."""


@dataclass(frozen=True)
class ExperimentAtom:
    atom_id: str
    tenant_id: str
    atom_type: str
    label: str
    source_kind: str
    source_id: str
    is_negative: bool = False
    timestamp_order: int = 0
    metadata: dict[str, Any] = field(default_factory=dict)


@dataclass
class AtomDocument:
    """One experimental episode (job, QEC run, claim, or memory) as a set of atoms."""

    doc_id: str
    tenant_id: str
    source_kind: str
    atoms: tuple[ExperimentAtom, ...]
    is_negative: bool = False
    timestamp_order: int = 0


_KNOWN_ATOM_VOCAB: dict[str, tuple[str, ...]] = {
    "ansatz": ("givens_1cz", "givens", "lucj", "uccsd", "hea", "qaoa", "trotter", "adapt_vqe"),
    "molecule": ("h2", "lih", "beh2", "h2o", "n2", "nh3", "ch4", "tfim", "heisenberg"),
    "qec_code": ("bb_72_12_6", "weight5_bb", "pbb", "hgp", "lifted_product", "surface_d3", "surface_d5", "steane_7_1_3", "color_code_666"),
    "decoder": ("bposd", "mwpm", "pymatching", "coset_ensemble", "belief_matching", "osd"),
    "noise_model": ("si1000", "heron_non_unital", "depolarizing", "biased_noise", "readout_asymmetric"),
    "mitigation": ("isa_rz_cdr", "cdr", "vncdr", "vd_m3", "ev_m3", "mcweeny_1rdm", "mcweeny_2rdm", "cut_gnn", "pec", "pea", "sqd", "qse", "trex", "zne"),
    "backend": ("qiskit_aer", "local_simulator", "stim", "ibm_fez", "ibm_kingston", "ibm_marrakesh"),
    "theorem_family": ("css_orthogonality", "stabilizer_commutation", "drat_distance", "radial_moments", "circuit_equivalence"),
    "failure_mode": ("idle_slot_leakage", "barren_plateau", "non_increasing_zne_axis", "calibration_drift", "shot_underpowered", "high_readout_outlier"),
}


def _norm_label(raw: str) -> str:
    return re.sub(r"[^a-z0-9_]+", "_", str(raw or "").strip().lower()).strip("_")


def _make_atom_id(tenant_id: str, atom_type: str, label: str) -> str:
    dig = hash_sha256_hex(f"{tenant_id}|{atom_type}|{label}".encode("utf-8"))[:12]
    return f"atm_{atom_type[:3]}_{dig}"


def _extract_from_text(text: str, tenant_id: str, source_kind: str, source_id: str, is_negative: bool, order: int) -> list[ExperimentAtom]:
    low = (text or "").lower()
    found: dict[tuple[str, str], ExperimentAtom] = {}
    for atype, vocab in _KNOWN_ATOM_VOCAB.items():
        for term in vocab:
            pat = r"(?<![a-z0-9_])" + re.escape(term).replace("_", r"[_\-\s]?") + r"(?![a-z0-9_])"
            if re.search(pat, low):
                lbl = _norm_label(term)
                found[(atype, lbl)] = ExperimentAtom(
                    atom_id=_make_atom_id(tenant_id, atype, lbl),
                    tenant_id=tenant_id,
                    atom_type=atype,
                    label=lbl,
                    source_kind=source_kind,
                    source_id=source_id,
                    is_negative=is_negative,
                    timestamp_order=order,
                )
    return list(found.values())


def extract_experiment_atoms(
    records: list[dict[str, Any]],
    *,
    tenant_id: str,
) -> tuple[list[ExperimentAtom], list[AtomDocument]]:
    """Extract per-tenant Experiment Atoms and AtomDocuments from Kubona ledger records.

    Includes BOTH successful AND failed/contested records so negative results
    shape both coherence and failure-mode awareness. Strictly refuses any record
    whose ``tenant_id`` differs from ``tenant_id`` (Q-81).
    """
    tid = str(tenant_id or "").strip()
    if not tid:
        raise TenantIsolationError("tenant_id is required for experiment atom extraction")

    all_atoms: dict[str, ExperimentAtom] = {}
    docs: list[AtomDocument] = []

    for idx, rec in enumerate(records):
        rec_tenant = str(rec.get("tenant_id") or tid).strip()
        if rec_tenant != tid:
            raise TenantIsolationError(
                f"cross-tenant atom extraction refused: expected tenant {tid!r}, saw {rec_tenant!r}"
            )
        source_kind = str(rec.get("source_kind") or rec.get("job_type") or rec.get("kind") or "experiment")
        source_id = str(rec.get("id") or rec.get("run_id") or rec.get("job_id") or f"rec_{idx}")
        status = str(rec.get("status") or rec.get("verdict") or "").strip().lower()
        is_neg = status in ("failed", "contested", "falsified", "disconfirmed", "refuted", "blocked", "aborted") or bool(rec.get("is_negative"))

        doc_atoms: dict[str, ExperimentAtom] = {}

        # Structured field extraction
        field_map = (
            ("ansatz", rec.get("ansatz")),
            ("molecule", rec.get("molecule") or rec.get("target_system")),
            ("qec_code", rec.get("code_family") or rec.get("code_name")),
            ("decoder", rec.get("decoder")),
            ("noise_model", rec.get("noise_model")),
            ("mitigation", rec.get("mitigation")),
            ("backend", rec.get("backend")),
            ("theorem_family", rec.get("theorem_family")),
            ("failure_mode", rec.get("failure_mode") or (rec.get("blame") or {}).get("layer") if isinstance(rec.get("blame"), dict) else rec.get("failure_mode")),
        )
        for atype, val in field_map:
            if val and str(val).strip():
                lbl = _norm_label(str(val))
                if lbl:
                    atm = ExperimentAtom(
                        atom_id=_make_atom_id(tid, atype, lbl),
                        tenant_id=tid,
                        atom_type=atype,
                        label=lbl,
                        source_kind=source_kind,
                        source_id=source_id,
                        is_negative=is_neg,
                        timestamp_order=idx,
                    )
                    doc_atoms[atm.atom_id] = atm

        # Textual extraction from statement / notes / error / summary / content
        text_blob = " ".join(
            str(rec.get(k) or "")
            for k in ("statement", "content", "summary", "notes", "error", "reason", "objective")
        )
        for atm in _extract_from_text(text_blob, tid, source_kind, source_id, is_neg, idx):
            doc_atoms.setdefault(atm.atom_id, atm)

        if doc_atoms:
            for aid, atm in doc_atoms.items():
                # Keep latest negative flag if atom appeared in a negative episode
                prev = all_atoms.get(aid)
                if prev is None or (atm.is_negative and not prev.is_negative):
                    all_atoms[aid] = atm
            docs.append(
                AtomDocument(
                    doc_id=source_id,
                    tenant_id=tid,
                    source_kind=source_kind,
                    atoms=tuple(doc_atoms.values()),
                    is_negative=is_neg,
                    timestamp_order=idx,
                )
            )

    return list(all_atoms.values()), docs
