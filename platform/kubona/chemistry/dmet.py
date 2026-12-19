"""One-shot DMET fragment embedding with exact FCI impurity solver (C2.6 extension).

Constructs a single-fragment density-matrix embedding theory (DMET)
calculation on a closed-shell molecule:

  1. RHF reference and orthonormal Löwdin orbital basis.
  2. Environment block of the spin 1-RDM gives fractional-occupancy bath
     orbitals (0 < lambda < 1); fully occupied environment modes become frozen
     core orbitals (their Hartree-Fock potential enters the impurity one-body
     Hamiltonian and their energy is carried in the impurity constant).
  3. Fragment orbitals + bath orbitals form the impurity; exact FCI solves it
     for the impurity electron count derived from the fragment and fractional
     bath occupations.
  4. Reports the DMET energy, full-system FCI anchor when bounded (<=8 AOs),
     canonical active-space CASCI when an active space is supplied, and the
     complete bath/core diagnostics.

Bounded gas-phase closed-shell one-shot DMET (no correlation-potential
self-consistency, no CCSD impurity solver in this lane). Not a hardware claim.
"""

from __future__ import annotations

from typing import Any

from .challenger import resolve_solvent
from .constants import BASIS_ALLOWLIST_V1
from .geometry import atom_from_problem
from .problem import ProblemValidationError, require_supported_problem
from .provenance import attach_provenance

DMET_SCHEMA = "kubona.chemistry.dmet_oneshot_fci/v1"
MAX_DMET_AO = 12
MAX_DMET_IMPURITY_ORBITALS = 10


def run_dmet_embedding(spec: dict[str, Any], *, store: Any | None = None) -> dict[str, Any]:
    """Run bounded one-shot DMET with exact FCI impurity solver."""
    if not isinstance(spec, dict):
        return {"success": False, "kind": "embedding_offline",
                "error": "DMET spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        norm = require_supported_problem(spec)
        basis = norm["method"]["basis"]
        if basis not in BASIS_ALLOWLIST_V1:
            raise ProblemValidationError("unsupported_basis", f"basis {basis!r} not allowlisted")
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        if spin != 0:
            raise ProblemValidationError("unsupported_input", "one-shot DMET supports closed-shell spin=0 only")
        if not (-2 <= charge <= 2):
            raise ProblemValidationError("unsupported_input", "one-shot DMET supports charge in [-2,2]")
        raw_solvent = spec.get("solvent") if spec.get("solvent") is not None else norm["method"].get("solvent")
        if raw_solvent is not None:
            # Validate the solvent name for a consistent refusal taxonomy, then
            # refuse because PCM integrals are not wired into the DMET bath.
            resolve_solvent(raw_solvent)
            raise ProblemValidationError("unsupported_input", "one-shot DMET currently supports gas-phase cells only; solvent/PCM is not implemented")
        fragment_atoms = spec.get("fragment_atoms")
        if not isinstance(fragment_atoms, list) or not fragment_atoms or any(
            isinstance(x, bool) or not isinstance(x, int) for x in fragment_atoms
        ):
            raise ProblemValidationError("invalid_problem", "fragment_atoms must be a non-empty list of integer atom indices")
        if len(set(fragment_atoms)) != len(fragment_atoms):
            raise ProblemValidationError("invalid_problem", "fragment_atoms must not contain duplicates")
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"DMET preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "invalid_problem"}

    try:
        import numpy as np
        from pyscf import fci, gto, mcscf, scf
        from pyscf.scf import hf as scf_hf
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"DMET dependencies unavailable: {type(exc).__name__}: {exc}",
                "error_code": "unsupported_method"}

    try:
        mol = gto.M(atom=atom, basis=basis, charge=charge, spin=0, verbose=0)
        natm = int(mol.natm)
        if any(x < 0 or x >= natm for x in fragment_atoms):
            raise ProblemValidationError("invalid_problem", f"fragment_atoms indices must be in [0,{natm - 1}]")
        norb_ao = int(mol.nao_nr())
        if norb_ao > MAX_DMET_AO:
            raise ProblemValidationError(
                "unsupported_active_space",
                f"one-shot DMET caps the AO basis at {MAX_DMET_AO} functions (got {norb_ao}); use a smaller molecule/basis",
            )
        mf = scf.RHF(mol)
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.verbose = 0
        mf.kernel()
        if not mf.converged:
            raise RuntimeError("reference RHF did not converge")
        nao = int(mol.nao_nr())
        nocc_global = int(mol.nelectron) // 2
        if nocc_global < 1 or nocc_global >= nao:
            raise ProblemValidationError("unsupported_active_space", "DMET requires both occupied and virtual orbitals")
        ao_atoms = [int(lab.split()[0]) for lab in mol.ao_labels()]
        F = [i for i, a in enumerate(ao_atoms) if a in set(fragment_atoms)]
        E = [i for i, a in enumerate(ao_atoms) if a not in set(fragment_atoms)]
        if not F:
            raise ProblemValidationError("invalid_problem", "fragment atoms have no basis functions in this molecule")
        S = np.asarray(mol.intor("int1e_ovlp"), dtype=float)
        evals_s, evecs_s = np.linalg.eigh(S)
        if float(np.min(evals_s)) <= 1e-10:
            raise RuntimeError("AO overlap matrix is not positive definite")
        sh = evecs_s @ np.diag(np.sqrt(evals_s)) @ evecs_s.T
        invsh = evecs_s @ np.diag(1.0 / np.sqrt(evals_s)) @ evecs_s.T
        dm_total = np.asarray(mf.make_rdm1(), dtype=float)
        gamma_spin = sh @ (dm_total / 2.0) @ sh
        hcore = np.asarray(mol.intor("int1e_kin"), dtype=float) + np.asarray(mol.intor("int1e_nuc"), dtype=float)
        eri_ao = np.asarray(mol.intor("int2e"), dtype=float)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"DMET reference/integral preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    try:
        # Environment 1-RDM block -> fractional bath modes + frozen core modes.
        env_eigs = np.zeros(0, dtype=float)
        bath_vecs: list[np.ndarray] = []
        core_vecs: list[np.ndarray] = []
        if E:
            g_ee = gamma_spin[np.ix_(E, E)]
            env_eigs, env_vecs = np.linalg.eigh(g_ee)
            tol = 1e-6
            for ev, vec in zip(env_eigs, env_vecs.T):
                full = np.zeros(nao, dtype=float)
                full[E] = vec
                if ev > tol and ev < 1.0 - tol:
                    bath_vecs.append(full)
                elif ev >= 1.0 - tol:
                    core_vecs.append(full)
                elif ev < -tol:
                    raise RuntimeError(f"negative environment 1-RDM eigenvalue {ev:.3e}")
        nfrag = len(F)
        nbath = len(bath_vecs)
        nimp = nfrag + nbath
        if nimp < 1 or nimp > MAX_DMET_IMPURITY_ORBITALS:
            raise ProblemValidationError(
                "unsupported_active_space",
                f"one-shot DMET impurity has {nimp} orbitals (cap {MAX_DMET_IMPURITY_ORBITALS})",
            )
        # Impurity orbitals in the Löwdin basis, then AO coefficients.
        B = np.zeros((nao, nimp), dtype=float)
        for j, idx in enumerate(F):
            B[idx, j] = 1.0
        for j, vec in enumerate(bath_vecs):
            B[:, nfrag + j] = vec
        C_imp = invsh @ B  # low orbital |lambda_i> = sum_mu |chi_mu> X_{mu,i}; B in lambda basis.
        h_imp = C_imp.T @ hcore @ C_imp
        eri_imp = np.einsum(
            "pqrs,pi,qj,rk,sl->ijkl", eri_ao, C_imp, C_imp, C_imp, C_imp, optimize=True,
        )
        e_const = float(mol.energy_nuc())
        veff_core_energy = 0.0
        if core_vecs:
            C_core = invsh @ np.column_stack(core_vecs)
            D_core = 2.0 * (C_core @ C_core.T)
            veff_core = np.asarray(scf_hf.get_veff(mol, D_core), dtype=float)
            h_imp = h_imp + (C_imp.T @ veff_core @ C_imp)
            veff_core_energy = float(0.5 * np.einsum("ij,ji->", D_core, veff_core))
            e_const += float(np.einsum("ij,ji->", D_core, hcore)) + veff_core_energy
        frac_evals = [float(ev) for ev in env_eigs if 1e-6 < ev < 1.0 - 1e-6]
        trace_frag_spin = float(np.trace(gamma_spin[np.ix_(F, F)])) if F else 0.0
        impurity_elec_raw = 2.0 * trace_frag_spin + 2.0 * float(sum(frac_evals))
        n_imp_elec = int(round(impurity_elec_raw))
        if abs(impurity_elec_raw - n_imp_elec) > 0.05:
            raise RuntimeError(
                f"non-integer impurity electron count {impurity_elec_raw:.6f} (one-shot DMET bath inconsistent)"
            )
        if n_imp_elec <= 0 or n_imp_elec > 2 * nimp or n_imp_elec % 2 != 0:
            raise ProblemValidationError(
                "unsupported_active_space",
                f"DMET impurity electron count {n_imp_elec} incompatible with {nimp} orbitals (closed-shell requires even in (0,2*nimp))",
            )
        nocc_imp = n_imp_elec // 2
        # Deteminant dimension guard for the exact impurity FCI.
        from math import comb
        imp_dim = comb(nimp, nocc_imp) ** 2
        if imp_dim > 8192:
            raise ProblemValidationError(
                "unsupported_active_space",
                f"DMET impurity FCI dimension {imp_dim} exceeds cap 8192",
            )
        e_imp, _ci = fci.direct_spin1.kernel(
            h_imp, eri_imp, nimp, (nocc_imp, nocc_imp), ecore=float(e_const),
        )
        e_dmet = float(e_imp)
        rhf_energy = float(mf.e_tot)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"DMET impurity solve failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    # Anchors: full-system FCI when bounded (<=8 AOs); canonical CASCI if an
    # explicit active space is supplied.
    full_fci: float | None = None
    canonical_casci: float | None = None
    active_out: dict[str, Any] | None = None
    try:
        if nao <= 8:
            full_fci = float(fci.FCI(mf).kernel()[0])
        active = norm["method"].get("active_space")
        if isinstance(active, dict):
            ncas = int(active.get("ncas"))
            nelecas = int(active.get("nelecas"))
            if 1 <= ncas <= 6 and 0 < nelecas <= 2 * ncas and nelecas % 2 == 0:
                canonical_casci = float(mcscf.CASCI(mf, ncas, nelecas).kernel()[0])
                active_out = {"ncas": ncas, "nelecas": nelecas, "full_space": False,
                              "selection_method": active.get("selection_method", "manual"),
                              "orbitals": active.get("orbitals", "canonical")}
    except Exception:  # noqa: BLE001 — anchors are optional diagnostics
        full_fci = None if full_fci is None else full_fci
        canonical_casci = None if canonical_casci is None else canonical_casci

    delta_canon = abs(e_dmet - canonical_casci) * 1000.0 if canonical_casci is not None else None
    delta_full = abs(e_dmet - full_fci) * 1000.0 if full_fci is not None else None
    out: dict[str, Any] = {
        "success": True,
        "kind": "embedding_offline",
        "result_version": "experiment-result-v1",
        "schema_version": DMET_SCHEMA,
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": 0,
        "fragment_atoms": sorted(fragment_atoms),
        "solvent": None,
        "environment_model": "gas_phase",
        "active_space": active_out or {"ncas": nimp, "nelecas": n_imp_elec, "full_space": False},
        "embedding_scheme": "dmet_oneshot_fci_v1",
        "solver": "exact_fci_impurity",
        "selected_orbitals": {
            "fragment_ao_indices": F,
            "environment_ao_indices": E,
            "n_core_orbitals": len(core_vecs),
            "n_bath_orbitals": nbath,
            "n_impurity_orbitals": nimp,
            "bath_occupations": [round(x, 10) for x in frac_evals],
            "environment_1rdm_eigenvalues": [round(float(x), 10) for x in env_eigs],
        },
        "dmet": {
            "mode": "one_shot",
            "impurity_solver": "exact_fci",
            "n_fragment_orbitals": nfrag,
            "n_bath_orbitals": nbath,
            "n_core_orbitals": len(core_vecs),
            "n_impurity_orbitals": nimp,
            "impurity_electrons_raw": float(impurity_elec_raw),
            "impurity_electrons": int(n_imp_elec),
            "impurity_determinant_dim": int(imp_dim),
            "core_constant_energy_hartree": float(e_const),
            "core_effective_potential_energy_hartree": float(veff_core_energy),
            "impurity_energy_hartree": float(e_dmet),
            "rhf_energy_hartree": rhf_energy,
        },
        "fragment_energy_hartree": float(e_dmet),
        "canonical_active_space_energy_hartree": canonical_casci,
        "full_system_fci_energy_hartree": full_fci,
        "delta_vs_canonical_mha": delta_canon,
        "delta_vs_full_fci_mha": delta_full,
        "energy": float(e_dmet),
        "energy_exact": full_fci if full_fci is not None else (canonical_casci if canonical_casci is not None else rhf_energy),
        "active_space_fci_energy": canonical_casci,
        "fci_exact_energy": full_fci,
        "anchor_mode": "full_fci" if full_fci is not None else ("casci_active_space" if canonical_casci is not None else "rhf"),
        "method": "One-shot DMET fragment embedding with exact FCI impurity solver",
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "dmet_oneshot_fci",
        "limitations": (
            "Bounded gas-phase closed-shell one-shot DMET (single fragment): bath orbitals from the RHF "
            "1-RDM environment block, frozen environment core via Hartree-Fock potential, exact FCI impurity. "
            "No correlation-potential self-consistency, no CCSD impurity, no open-shell/PCM/periodic cells, "
            "no hardware claim; full-system FCI anchor is available only for <=8 AOs."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    try:
        return attach_provenance(
            out, norm, store=store,
            payloads={"dmet_summary": {
                "fragment_atoms": sorted(fragment_atoms),
                "selected_orbitals": out["selected_orbitals"],
                "dmet": out["dmet"],
                "fragment_energy_hartree": float(e_dmet),
                "canonical_casci_hartree": canonical_casci,
                "full_fci_hartree": full_fci,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["DMET_SCHEMA", "MAX_DMET_AO", "MAX_DMET_IMPURITY_ORBITALS", "run_dmet_embedding"]
