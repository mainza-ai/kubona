"""Bounded fragment active-space embedding (C2.6, closed-shell v1).

This is an active-space fragment embedding model, not a full DMET bath
construction: occupied and virtual canonical orbitals are localized
separately (Boys), active orbitals are selected by their weight on the
caller-stated fragment atoms, the non-selected occupied orbitals are frozen
as the core, and CASCI is solved in the resulting fragment-localized active
space. It reports the energy against the same-size canonical CASCI and, for
small molecules, full-system FCI in the stated basis.

Limits: Boys active-space lane is closed-shell (spin=0) only with ncas<=6
and active determinant dimension <=64; neutral/charged [-2,2]. Open-shell
Boys embedding refuses explicitly; opt-in DMET (`embedding_scheme='dmet'`)
routes to the closed-shell or open-shell DMET lane. Solvent uses the shared
IEF-PCM allowlist for the Boys lane; solvent DMET refuses explicitly.
"""

from __future__ import annotations

import copy
import math
from typing import Any

from .challenger import resolve_solvent
from .constants import MOLECULAR_BASIS_ALLOWLIST_V1
from .geometry import atom_from_problem
from .problem import ProblemValidationError, require_supported_problem
from .provenance import attach_provenance


def run_fragment_embedding(spec: dict[str, Any], *, store: Any | None = None) -> dict[str, Any]:
    """Run fragment-localized active-space embedding (Boys CASCI or opt-in DMET/CCSD)."""
    if not isinstance(spec, dict):
        return {"success": False, "kind": "embedding_offline", "error": "embedding spec must be a JSON object", "error_code": "invalid_problem"}
    scheme_req = str(spec.get("embedding_scheme") or spec.get("scheme") or "").strip().lower()
    if spec.get("fragment_groups") is not None or spec.get("fragments") is not None:
        from .dmet import run_dmet_embedding
        return run_dmet_embedding(spec, store=store)
    if scheme_req in (
        "dmet", "dmet_oneshot", "dmet_fci", "dmet_oneshot_fci", "dmet_oneshot_fci_v1",
        "dmet_oneshot_ccsd", "dmet_self_consistent", "dmet_self_consistent_fci",
        "dmet_self_consistent_ccsd", "dmet_sc", "dmet_sc_fci", "dmet_sc_ccsd",
        "dmet_oneshot_fci_open_shell_v1", "dmet_self_consistent_fci_open_shell_v1",
        "dmet_multifragment_oneshot_fci_open_shell_v1",
        "dmet_multifragment_self_consistent_fci_open_shell_v1",
        "dmet_multifragment_one_shot_fci_v1", "dmet_multifragment_self_consistent_fci_v1",
    ):
        from .dmet import run_dmet_embedding
        return run_dmet_embedding(spec, store=store)
    if scheme_req and scheme_req not in (
        "fragment_boys_localized", "fragment_boys_localized_active_space_v1",
        "fragment_boys_localized_active_space_ccsd_v1",
    ):
        return {"success": False, "kind": "embedding_offline",
                "error": f"unsupported embedding scheme {scheme_req!r}; allowed: fragment_boys_localized, dmet",
                "error_code": "unsupported_method"}
    solver_req = str(spec.get("solver") or spec.get("embedding_solver") or "casci").strip().lower()
    if solver_req not in ("casci", "ccsd"):
        return {"success": False, "kind": "embedding_offline",
                "error": f"unsupported embedding solver {solver_req!r}; allowed: casci, ccsd",
                "error_code": "unsupported_method"}
    try:
        norm = require_supported_problem(spec)
        basis = norm["method"]["basis"]
        if basis not in MOLECULAR_BASIS_ALLOWLIST_V1:
            raise ProblemValidationError("unsupported_basis", f"basis {basis!r} not allowlisted")
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        if spin != 0:
            raise ProblemValidationError("unsupported_input", "fragment embedding v1 Boys CASCI supports closed-shell spin=0 only; use embedding_scheme='dmet' for open-shell DMET or closed-shell Boys")
        if not (-2 <= charge <= 2):
            raise ProblemValidationError("unsupported_input", "fragment embedding supports charge in [-2,2]")
        active = norm["method"].get("active_space") or {}
        ncas = active.get("ncas") if active.get("ncas") is not None else spec.get("ncas")
        nelecas = active.get("nelecas") if active.get("nelecas") is not None else spec.get("nelecas")
        if ncas is None or nelecas is None:
            raise ProblemValidationError("unsupported_active_space", "fragment embedding requires explicit ncas and nelecas")
        ncas, nelecas = int(ncas), int(nelecas)
        if ncas < 1 or ncas > 6 or nelecas < 1 or nelecas >= 2 * ncas or nelecas % 2 != 0:
            raise ProblemValidationError("unsupported_active_space", "fragment embedding requires closed-shell nelecas even and 1<=ncas<=6 with nelecas<2*ncas")
        fragment_atoms = spec.get("fragment_atoms") if spec.get("fragment_atoms") is not None else active.get("fragment_atoms")
        if not isinstance(fragment_atoms, list) or not fragment_atoms or any(isinstance(x, bool) or not isinstance(x, int) for x in fragment_atoms):
            raise ProblemValidationError("invalid_problem", "fragment_atoms must be a non-empty list of integer atom indices")
        raw_solvent = spec.get("solvent") if spec.get("solvent") is not None else norm["method"].get("solvent")
        solvent = resolve_solvent(raw_solvent)
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    try:
        from pyscf import fci, gto, lo, mcscf, scf
        import numpy as np
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline", "error": f"embedding dependencies unavailable: {exc}", "error_code": "unsupported_method"}
    try:
        mol = gto.M(atom=atom, basis=basis, charge=charge, spin=0, verbose=0)
        natm = int(mol.natm)
        if any(x < 0 or x >= natm for x in fragment_atoms):
            raise ProblemValidationError("invalid_problem", f"fragment_atoms indices must be in [0,{natm - 1}]")
        if len(set(fragment_atoms)) != len(fragment_atoms):
            raise ProblemValidationError("invalid_problem", "fragment_atoms must not contain duplicates")
        norb = int(mol.nao_nr())
        nelec = int(mol.nelectron)
        nocc = nelec // 2
        k_occ = nelecas // 2
        k_vir = ncas - k_occ
        ncore = nocc - k_occ
        n_virt = norb - nocc
        if k_occ < 0 or ncore < 0 or k_vir < 0 or k_vir > n_virt or ncas > norb:
            raise ProblemValidationError("unsupported_active_space", f"fragment embedding active space ({nelecas}e,{ncas}o) incompatible with {nocc} occupied/{n_virt} virtual orbitals")
        dim = math.comb(ncas, k_occ) * math.comb(ncas, k_vir)
        if dim > 64:
            raise ProblemValidationError("unsupported_active_space", f"fragment embedding active determinant dimension {dim} exceeds cap 64")
        mf = scf.RHF(mol)
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        if solvent is not None:
            mf = mf.PCM()
            mf.with_solvent.method = str(solvent.get("pcm_method") or "IEF-PCM")
            mf.with_solvent.eps = float(solvent["eps"])
        mf.kernel()
        if not mf.converged:
            raise RuntimeError("reference RHF did not converge")
        occ_loc = lo.Boys(mol, mf.mo_coeff[:, :nocc]).kernel()
        vir_loc = lo.Boys(mol, mf.mo_coeff[:, nocc:]).kernel()
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"fragment orbital preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    try:
        ao_labels = list(mol.ao_labels())
        ao_atom = np.array([int(lab.split()[0]) for lab in ao_labels], dtype=int)
        frag_mask = np.isin(ao_atom, np.asarray(fragment_atoms, dtype=int))
        if not np.any(frag_mask):
            raise RuntimeError("fragment atoms have no basis functions in this molecule")
        occ_weights = np.asarray(np.sum(occ_loc[frag_mask, :] ** 2, axis=0), dtype=float)
        vir_weights = np.asarray(np.sum(vir_loc[frag_mask, :] ** 2, axis=0), dtype=float)
        def select_top(weights: np.ndarray, k: int) -> list[int]:
            if k <= 0:
                return []
            # Deterministic tie-break by orbital index.
            return sorted(sorted(range(len(weights)), key=lambda i: (-float(weights[i]), i))[:k])
        sel_occ = select_top(occ_weights, k_occ)
        sel_vir = select_top(vir_weights, k_vir)
        unsel_occ = [i for i in range(nocc) if i not in sel_occ]
        unsel_vir = [i for i in range(n_virt) if i not in sel_vir]
        cols = ([occ_loc[:, i] for i in unsel_occ]
                + [occ_loc[:, i] for i in sel_occ]
                + [vir_loc[:, i] for i in sel_vir]
                + [vir_loc[:, i] for i in unsel_vir])
        mo_custom = np.column_stack(cols)
        if mo_custom.shape != (norb, norb):
            raise RuntimeError(f"custom MO matrix shape {mo_custom.shape} != ({norb},{norb})")
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"fragment orbital selection failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    ccsd_energy: float | None = None
    ccsd_corr: float | None = None
    try:
        cas_frag = mcscf.CASCI(mf, ncas, nelecas)
        cas_frag.mo_coeff = mo_custom
        e_frag = float(cas_frag.kernel()[0])
        e_casci_frag = e_frag
        e_canon = float(mcscf.CASCI(mf, ncas, nelecas).kernel()[0])
        e_full: float | None = None
        if norb <= 8:
            e_full = float(fci.FCI(mf).kernel()[0])
        if solver_req == "ccsd":
            from pyscf import cc as pyscf_cc
            mf_cc = copy.copy(mf)
            mf_cc.mo_coeff = mo_custom
            mf_cc.mo_occ = np.asarray([2.0] * nocc + [0.0] * (norb - nocc), dtype=float)
            mycc = pyscf_cc.CCSD(mf_cc)
            # Freeze environment occupied (0..ncore-1) and environment virtual
            # (after active virtual orbitals) so correlation lives in the
            # fragment-localized active space against the HF environment.
            env_frozen = list(range(ncore)) + list(range(nocc + k_vir, norb))
            mycc.frozen = env_frozen
            mycc.conv_tol = 1e-8
            mycc.max_cycle = 100
            mycc.kernel()
            if not mycc.converged:
                return {"success": False, "kind": "embedding_offline",
                        "error": "active-space CCSD solver did not converge", "error_code": "numerical_error"}
            ccsd_energy = float(mycc.e_tot)
            ccsd_corr = float(mycc.e_corr)
            e_frag = ccsd_energy
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"fragment CASCI/CCSD solve failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    short_scheme = "fragment_boys_localized_active_space_ccsd_v1" if solver_req == "ccsd" else "fragment_boys_localized_active_space_v1"
    out: dict[str, Any] = {
        "success": True,
        "kind": "embedding_offline",
        "result_version": "experiment-result-v1",
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": 0,
        "fragment_atoms": sorted(fragment_atoms),
        "solvent": solvent["name"] if solvent else None,
        "environment_model": ("IEF-PCM" if solvent else "gas_phase"),
        "active_space": {"ncas": ncas, "nelecas": nelecas, "full_space": False},
        "embedding_scheme": short_scheme,
        "solver": "ccsd_active_space_frozen_environment" if solver_req == "ccsd" else "casci_fragment_active_space",
        "fragment_casci_energy_hartree": float(e_casci_frag),
        "fragment_ccsd_energy_hartree": ccsd_energy,
        "fragment_ccsd_correlation_hartree": ccsd_corr,
        "selected_orbitals": {
            "occupied": sel_occ, "virtual": sel_vir,
            "occupied_fragment_weights": [round(float(occ_weights[i]), 6) for i in sel_occ],
            "virtual_fragment_weights": [round(float(vir_weights[i]), 6) for i in sel_vir],
            "n_frozen_core": int(ncore),
        },
        "fragment_energy_hartree": e_frag,
        "canonical_active_space_energy_hartree": e_canon,
        "full_system_fci_energy_hartree": e_full,
        "delta_vs_canonical_mha": abs(e_frag - e_canon) * 1000.0,
        "delta_vs_full_fci_mha": (abs(e_frag - e_full) * 1000.0 if e_full is not None else None),
        "energy": e_frag,
        "energy_exact": e_full if e_full is not None else e_canon,
        "active_space_fci_energy": e_canon,
        "fci_exact_energy": e_full,
        "anchor_mode": "full_fci" if e_full is not None else "casci_active_space",
        "method": ("Fragment-localized Boys active-space embedding CCSD (frozen environment)" if solver_req == "ccsd" else "Fragment-localized Boys active-space embedding CASCI"),
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "fragment_embedding_casci",
        "limitations": (
            "Fragment-localized active-space embedding (Boys occupied/virtual localization + fragment-weight selection + CASCI); "
            "this is not a full DMET bath-potential self-consistency or a fragment CCSD solver. "
            "Closed-shell only; active dimension cap 64; error vs same-size canonical CASCI/full-system FCI is reported explicitly."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    try:
        return attach_provenance(
            out, norm, store=store,
            active_space={"ncas": ncas, "nelecas": nelecas,
                          "selection_method": "fragment_boys_localized",
                          "orbitals": "boys_localized"},
            payloads={"embedding_summary": {
                "fragment_atoms": sorted(fragment_atoms),
                "selected_orbitals": out["selected_orbitals"],
                "fragment_energy_hartree": e_frag,
                "canonical_energy_hartree": e_canon,
                "full_fci_energy_hartree": e_full,
                "solver": out["solver"],
                "fragment_casci_energy_hartree": e_casci_frag,
                "fragment_ccsd_energy_hartree": ccsd_energy,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["run_fragment_embedding"]
