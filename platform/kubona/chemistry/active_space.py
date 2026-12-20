"""Deterministic active-space workbench (diagnostics + candidate proposals).

Produces bounded, reproducible active-space candidates (canonical frontier and
MP2 natural-orbital selection when available) with occupancy/gap diagnostics,
a policy hash, and rationale text. It is advisory: applying a chosen orbital
rotation to a solver happens only when a caller explicitly adopts the policy;
no candidate is silently substituted for a caller-supplied active space.
"""

from __future__ import annotations

import math
from typing import Any
import json

from .geometry import atom_from_problem
from .problem import (
    ProblemValidationError,
    active_space_policy_hash,
    require_supported_problem,
)


def _choose_nelecas(nelec: int, spin: int, ncas: int, requested: int | None) -> int:
    if requested is not None:
        ne = int(requested)
    else:
        ne = min(4, int(nelec))
    # parity constraint: ne - spin must be even and >= 0
    if ne < int(spin) or (ne - int(spin)) % 2 != 0:
        ne = max(int(spin), ne - 1)
        if (ne - int(spin)) % 2 != 0:
            ne -= 1
        if ne < 1:
            ne = max(1, int(spin) if spin % 2 else 2)
            while (ne - int(spin)) % 2 != 0:
                ne += 1
    # at least one virtual orbital if possible for correlated solvers
    while ne >= 2 * ncas and ne > 1:
        ne -= 2
    if ne < 1:
        ne = 1
    return int(ne)


def _frontier_candidate(
    mf: Any,
    norb: int,
    nelec: int,
    spin: int,
    ncas: int,
    nelecas: int,
) -> dict[str, Any]:
    import numpy as np

    energies = [float(x) for x in np.asarray(mf.mo_energy, dtype=float).reshape(-1)]
    # For restricted orbitals, occupied count is nelec//2; clamp to [0, norb].
    n_occ_orb = max(0, min(norb, int(nelec + spin) // 2 if spin == 0 else int((nelec + spin) // 2)))
    # If odd/ROHF, keep nelecas//2 occupied spatial orbitals as a bounded choice.
    n_active_occ = max(0, min(ncas, int(round(nelecas / 2.0))))
    if spin != 0:
        n_active_occ = max(0, min(ncas, (nelecas + spin) // 2))
    n_active_occ = min(n_active_occ, n_occ_orb, ncas)
    n_active_virt = max(0, ncas - n_active_occ)
    occ_indices = list(range(max(0, n_occ_orb - n_active_occ), n_occ_orb))
    virt_indices = list(range(n_occ_orb, min(norb, n_occ_orb + n_active_virt)))
    selected = sorted(set(occ_indices + virt_indices))
    # If selection short (e.g., very few virtuals), fill from sorted energy order around HOMO.
    if len(selected) < ncas:
        order = sorted(range(norb), key=lambda i: abs(energies[i] - energies[min(norb - 1, max(0, n_occ_orb - 1))]))
        for i in order:
            if i not in selected:
                selected.append(i)
                if len(selected) >= ncas:
                    break
    selected = sorted(selected[:ncas])
    return {
        "candidate_id": f"canonical_frontier_{ncas}o_{nelecas}e",
        "selection_method": "canonical_frontier",
        "orbital_source": "canonical_hf",
        "ncas": int(ncas),
        "nelecas": int(nelecas),
        "selected_mo_indices": [int(i) for i in selected],
        "orbital_energies_hartree": [energies[i] for i in selected],
        "rationale": (
            f"Select canonical-HF frontier orbitals around the HOMO (occupied={len(occ_indices)}, "
            f"virtual={len(virt_indices)}) for CAS({nelecas},{ncas}); deterministic heuristic, inspect diagnostics before use."
        ),
    }


def _mp2_natural_candidate(
    mf: Any, norb: int, spin: int, ncas: int, nelecas: int,
) -> tuple[dict[str, Any] | None, dict[str, Any] | None]:
    if int(spin) != 0:
        return None, {"available": False, "reason": "MP2 natural orbitals currently computed for closed-shell RHF only"}
    if norb > 30:
        return None, {"available": False, "reason": f"MP2 natural-orbital diagnostic capped at 30 orbitals (got {norb})"}
    try:
        from pyscf import mp
        import numpy as np

        mp2 = mp.MP2(mf)
        mp2.kernel()
        dm1 = mp2.make_rdm1()  # MO-basis spin-traced 1-RDM (trace = nelec)
        if getattr(dm1, "ndim", 0) != 2 or dm1.shape != (norb, norb):
            return None, {"available": False, "reason": f"unexpected MP2 1-RDM shape {getattr(dm1, 'shape', None)}"}
        occ, vecs = np.linalg.eigh(np.asarray(dm1, dtype=float))
        occ = [float(x) for x in occ]
        if not all(np.isfinite(x) for x in occ):
            return None, {"available": False, "reason": "non-finite MP2 natural occupation numbers"}
        # Fractional / near-degenerate orbitals are the correlation-active ones.
        ranking = sorted(range(norb), key=lambda i: (-abs(occ[i] - 1.0), i))
        selected = sorted(ranking[:ncas])
        energies = [float(x) for x in np.asarray(mf.mo_energy, dtype=float).reshape(-1)]
        return {
            "candidate_id": f"mp2_natural_{ncas}o_{nelecas}e",
            "selection_method": "mp2_natural_orbital",
            "orbital_source": "mp2_natural_orbital",
            "ncas": int(ncas),
            "nelecas": int(nelecas),
            "selected_mo_indices": [int(i) for i in selected],
            "natural_occupations": [occ[i] for i in selected],
            "orbital_energies_hartree": [energies[i] for i in selected],
            "rationale": (
                f"Rank MP2 natural orbitals by |occupation - 1| (fractional correlation character) and select "
                f"{ncas} orbitals for CAS({nelecas},{ncas}); inspect occupations and rerun if near-degenerate states are omitted."
            ),
        }, {
            "available": True,
            "natural_occupations_all": [round(x, 6) for x in occ],
            "fractional_orbital_count": int(sum(1 for x in occ if 0.05 < x < 1.95)),
        }
    except Exception as exc:  # noqa: BLE001 — diagnostic failure is reported, never invented
        return None, {"available": False, "reason": f"MP2 natural-orbital diagnostic failed: {type(exc).__name__}: {exc}"}


def _avas_candidate(
    mf: Any, labels: str, threshold: float, target_ncas: int, target_nelecas: int,
    norb: int, nelec: int,
) -> tuple[dict[str, Any] | None, dict[str, Any]]:
    """Optional AVAS active-space candidate; reports mismatch instead of substituting."""
    if not isinstance(labels, str) or not labels.strip():
        return None, {"available": False, "reason": "avas_labels not provided"}
    try:
        from pyscf.mcscf import avas
        ncas_out, nelecas_out, mo_coeff = avas.avas(
            mf, labels.strip(), threshold=float(threshold), with_iao=False,
            canonicalize=True, verbose=0,
        )
        ncas_out, nelecas_out = int(ncas_out), int(nelecas_out)
        if ncas_out != target_ncas or nelecas_out != target_nelecas:
            return None, {
                "available": False,
                "reason": f"AVAS selected CAS({nelecas_out},{ncas_out}) != target CAS({target_nelecas},{target_ncas})",
                "avas_ncas": ncas_out, "avas_nelecas": nelecas_out,
            }
        ncore = max(0, (int(nelec) - target_nelecas) // 2)
        selected = list(range(ncore, min(int(mo_coeff.shape[1]), ncore + ncas_out)))
        candidate = {
            "candidate_id": f"avas_{ncas_out}o_{nelecas_out}e",
            "selection_method": "avas",
            "orbital_source": "avas",
            "ncas": ncas_out,
            "nelecas": nelecas_out,
            "selected_mo_indices": selected,
            "avas_labels": labels.strip(),
            "avas_threshold": float(threshold),
            "rationale": (
                f"AVAS projection on AO labels {labels.strip()!r} at threshold {float(threshold):g} selected "
                f"CAS({nelecas_out},{ncas_out}); inspect projected orbitals before using."
            ),
        }
        return candidate, {
            "available": True, "avas_labels": labels.strip(),
            "avas_threshold": float(threshold), "avas_ncas": ncas_out,
            "avas_nelecas": nelecas_out, "ncore": ncore,
        }
    except Exception as exc:  # noqa: BLE001 — optional diagnostic reports failure honestly
        return None, {"available": False, "reason": f"AVAS diagnostic failed: {type(exc).__name__}: {exc}"}


def _boys_localized_candidate(
    mf: Any, mol: Any, norb: int, nelec: int, spin: int, ncas: int, nelecas: int,
) -> tuple[dict[str, Any] | None, dict[str, Any]]:
    """Deterministic Boys-localized frontier candidate (closed-shell v1)."""
    if int(spin) != 0:
        return None, {"available": False, "reason": "Boys localized-orbital candidate is closed-shell RHF only in v1"}
    if norb > 60:
        return None, {"available": False, "reason": f"Boys localization capped at 60 orbitals (got {norb})"}
    try:
        from pyscf import lo
        import numpy as np
        from .problem import sha256_hex
        n_occ = int(nelec) // 2
        n_vir = int(norb) - n_occ
        k_occ = int(nelecas) // 2
        k_vir = int(ncas) - k_occ
        if k_occ < 0 or k_occ > n_occ or k_vir < 0 or k_vir > n_vir:
            return None, {
                "available": False,
                "reason": f"requested CAS({nelecas},{ncas}) incompatible with {n_occ} occupied/{n_vir} virtual orbitals",
            }
        occ_loc = np.asarray(lo.Boys(mol, mf.mo_coeff[:, :n_occ]).kernel(), dtype=float)
        vir_loc = np.asarray(lo.Boys(mol, mf.mo_coeff[:, n_occ:]).kernel(), dtype=float)
        fock = np.asarray(mf.get_fock(), dtype=float)
        occ_diag = [float(x) for x in np.diag(occ_loc.T @ fock @ occ_loc)]
        vir_diag = [float(x) for x in np.diag(vir_loc.T @ fock @ vir_loc)]
        if not all(np.isfinite(x) for x in occ_diag + vir_diag):
            return None, {"available": False, "reason": "non-finite localized Fock diagonal"}
        # Frontier localized orbitals: highest occupied, lowest virtual; a degenerate
        # boundary is genuinely ambiguous for multi-reference selection, so refuse
        # rather than publish a tie-break that can flip across BLAS/degenerate bases.
        occ_order = sorted(range(n_occ), key=lambda i: (-occ_diag[i], i))
        vir_order = sorted(range(n_vir), key=lambda i: (vir_diag[i], i))
        if 0 < k_occ < n_occ:
            occ_gap = abs(float(occ_diag[occ_order[k_occ - 1]]) - float(occ_diag[occ_order[k_occ]]))
            if occ_gap <= 1e-6:
                return None, {
                    "available": False,
                    "reason": f"degenerate occupied localized frontier boundary (gap={occ_gap:.2e} Ha <= 1e-6); ambiguous proposal refused",
                }
        if 0 < k_vir < n_vir:
            vir_gap = abs(float(vir_diag[vir_order[k_vir]]) - float(vir_diag[vir_order[k_vir - 1]]))
            if vir_gap <= 1e-6:
                return None, {
                    "available": False,
                    "reason": f"degenerate virtual localized frontier boundary (gap={vir_gap:.2e} Ha <= 1e-6); ambiguous proposal refused",
                }
        chosen_occ = sorted(occ_order[:k_occ])
        chosen_vir = sorted(vir_order[:k_vir])
        selected = [int(i) for i in chosen_occ] + [int(n_occ + j) for j in chosen_vir]
        coeff_mat = np.ascontiguousarray(np.column_stack([occ_loc, vir_loc]), dtype=float).copy()
        for col in range(coeff_mat.shape[1]):
            idx_max = int(np.argmax(np.abs(coeff_mat[:, col])))
            if coeff_mat[idx_max, col] < 0.0:
                coeff_mat[:, col] *= -1.0
        coeff_mat = np.round(coeff_mat + 0.0, 5)
        candidate = {
            "candidate_id": f"boys_localized_{ncas}o_{nelecas}e",
            "selection_method": "boys_localized_frontier",
            "orbital_source": "boys_localized",
            "ncas": int(ncas),
            "nelecas": int(nelecas),
            "selected_mo_indices": sorted(selected),
            "localized_occupied_indices": [int(i) for i in chosen_occ],
            "localized_virtual_indices": [int(j) for j in chosen_vir],
            "localized_fock_diagonal_hartree": {
                "occupied": [occ_diag[i] for i in chosen_occ],
                "virtual": [vir_diag[j] for j in chosen_vir],
            },
            "localized_mo_coeff_sha256": sha256_hex(
                np.ascontiguousarray(coeff_mat + 0.0, dtype=np.float64).tobytes()
            ),
            "rationale": (
                f"Boys-localize occupied and virtual RHF orbitals separately, then take the {k_occ} highest-Fock "
                f"occupied and {k_vir} lowest-Fock virtual localized orbitals for CAS({nelecas},{ncas}); indices refer "
                "to the localized basis (occupied block then virtual block), not canonical MOs."
            ),
        }
        return candidate, {
            "available": True,
            "n_occupied_localized": n_occ,
            "n_virtual_localized": n_vir,
            "localized_fock_diagonal_hartree": {
                "occupied": [round(x, 8) for x in occ_diag],
                "virtual": [round(x, 8) for x in vir_diag],
            },
            "selected_localized_indices": sorted(selected),
        }
    except Exception as exc:  # noqa: BLE001 — optional diagnostic reports failure honestly
        return None, {"available": False, "reason": f"Boys localization diagnostic failed: {type(exc).__name__}: {exc}"}


def _casscf_candidate(
    mf: Any, norb: int, nelec: int, spin: int, ncas: int, nelecas: int,
) -> tuple[dict[str, Any] | None, dict[str, Any]]:
    """Bounded CASSCF orbital optimization candidate (RHF or ROHF reference)."""
    ncas_i, nelecas_i, spin_i = int(ncas), int(nelecas), int(spin)
    if ncas_i < 1 or nelecas_i < 1 or nelecas_i > 2 * ncas_i:
        return None, {"available": False, "reason": f"invalid CAS({nelecas_i},{ncas_i}) active-space size"}
    if nelecas_i < spin_i or (nelecas_i - spin_i) % 2 != 0:
        return None, {
            "available": False,
            "reason": f"CAS({nelecas_i},{ncas_i}) electron count incompatible with 2S={spin_i} parity",
        }
    if ncas_i > 6 or norb > 30:
        return None, {"available": False, "reason": f"CASSCF candidate capped at ncas<=6 and norb<=30 (got ncas={ncas_i}, norb={norb})"}
    try:
        from pyscf import mcscf
        import numpy as np
        from .problem import sha256_hex
        mc = mcscf.CASSCF(mf, ncas_i, nelecas_i)
        mc.max_cycle = 100
        mc.conv_tol = 1e-8
        out = mc.kernel()
        energy = float(out[0] if isinstance(out, (tuple, list)) else out)
        converged = bool(mc.converged)
        if not converged:
            return None, {
                "available": False,
                "reason": f"CASSCF({nelecas_i},{ncas_i}) did not converge within {mc.max_cycle} cycles; no optimized orbitals proposed",
                "casscf_energy_hartree": energy,
                "converged": False,
            }
        if spin_i == 0:
            ncore = int(getattr(mc, "ncore", max(0, int(nelec) // 2 - nelecas_i // 2)))
        else:
            ncore = int(getattr(mc, "ncore", max(0, (int(nelec) - nelecas_i) // 2)))
        mo_coeff = np.asarray(mc.mo_coeff, dtype=float)
        if mo_coeff.ndim != 2 or mo_coeff.shape != (norb, norb):
            return None, {"available": False, "reason": f"unexpected CASSCF MO matrix shape {mo_coeff.shape}"}
        selected = list(range(ncore, min(ncore + ncas_i, norb)))
        if len(selected) != ncas_i:
            return None, {"available": False, "reason": f"CASSCF active column range {ncore}:{ncore + ncas_i} exceeds {norb} orbitals"}
        dm1_raw = mc.fcisolver.make_rdm1(mc.ci, mc.ncas, mc.nelecas)
        if isinstance(dm1_raw, (tuple, list)) and len(dm1_raw) == 2:
            dm1_active = np.asarray(dm1_raw[0], dtype=float) + np.asarray(dm1_raw[1], dtype=float)
        else:
            dm1_active = np.asarray(dm1_raw, dtype=float)
        if dm1_active.shape != (ncas_i, ncas_i) or not np.all(np.isfinite(dm1_active)):
            return None, {"available": False, "reason": "CASSCF active-space 1-RDM diagnostics unavailable/malformed"}
        nat_occ = [float(x) for x in sorted(np.linalg.eigvalsh(0.5 * (dm1_active + dm1_active.T)), reverse=True)]
        if not all(math.isfinite(x) for x in nat_occ) or any(x < -1e-6 or x > 2.0 + 1e-6 for x in nat_occ):
            return None, {"available": False, "reason": "CASSCF active-space natural occupations are outside [0,2]"}
        # Hash only the stable candidate-selection invariants; CASSCF solver
        # convergence can vary within tolerance across BLAS/thread schedules, so
        # optimizer outputs are reported as numeric diagnostics, not hashed.
        reference_driver = "rhf" if spin_i == 0 else "rohf"
        selection_invariants = {
            "selection_method": "casscf_optimized",
            "selected_mo_indices": selected,
            "ncore": ncore, "ncas": ncas_i, "nelecas": nelecas_i,
            "reference_driver": reference_driver,
        }
        invariants_sha256 = sha256_hex(
            json.dumps(selection_invariants, sort_keys=True, separators=(",", ":")).encode("utf-8")
        )
        candidate = {
            "candidate_id": f"casscf_{ncas_i}o_{nelecas_i}e",
            "selection_method": "casscf_optimized",
            "orbital_source": "casscf",
            "ncas": ncas_i,
            "nelecas": nelecas_i,
            "selected_mo_indices": selected,
            "ncore": ncore,
            "natural_occupations": nat_occ,
            "casscf_energy_hartree": energy,
            "casscf_converged": True,
            "casscf_invariants_sha256": invariants_sha256,
            "rationale": (
                f"Converged CASSCF({nelecas_i},{ncas_i}) optimization from the {reference_driver.upper()} reference "
                f"produced these optimized orbitals (active columns {ncore}:{ncore + ncas_i}); natural occupations "
                f"sum to {sum(nat_occ):.4f}. Shell occupations are rotated; verify the active space before adopting."
            ),
        }
        return candidate, {
            "available": True,
            "converged": True,
            "reference_driver": reference_driver,
            "casscf_energy_hartree": energy,
            "ncore": ncore,
            "active_natural_occupations": [round(x, 6) for x in nat_occ],
            "casscf_invariants_sha256": invariants_sha256,
        }
    except Exception as exc:  # noqa: BLE001 — optional solver reports failure honestly
        return None, {"available": False, "reason": f"CASSCF diagnostic failed: {type(exc).__name__}: {exc}"}


def _orbital_grid_view(
    mf: Any,
    mol: Any,
    norb: int,
    n_occ_orb: int,
    *,
    orbital_index_raw: Any,
    grid_dim_raw: Any,
    spin: int,
    basis: str,
) -> dict[str, Any]:
    """Evaluate a real canonical MO on a bounded Cartesian grid for 3D visualization.

    Uses PySCF GTO evaluation at grid points around the molecular bounding box
    (margin 2.0 Angstrom) in Bohr coordinates. Values are returned normalized
    by their measured max |psi| (never synthetic); metadata preserves the
    normalization factor, orbital energy/occupation and exact grid geometry.
    """
    import numpy as np
    from .units import ANGSTROM_TO_BOHR

    if grid_dim_raw is None:
        grid_dim = 9
    elif isinstance(grid_dim_raw, bool) or not isinstance(grid_dim_raw, int) or not (5 <= grid_dim_raw <= 11):
        raise ProblemValidationError("invalid_problem", "orbital_grid_dim must be an integer in [5,11]")
    else:
        grid_dim = int(grid_dim_raw)
    if orbital_index_raw is None:
        idx = max(0, min(norb - 1, n_occ_orb - 1))
    elif isinstance(orbital_index_raw, bool) or not isinstance(orbital_index_raw, int) or not (0 <= orbital_index_raw < norb):
        raise ProblemValidationError("invalid_problem", f"orbital_index must be an integer in [0,{norb - 1}]")
    else:
        idx = int(orbital_index_raw)
    coords_ang = np.asarray(mol.atom_coords(unit="Angstrom"), dtype=float)
    if coords_ang.ndim != 2 or coords_ang.shape[1] != 3 or coords_ang.shape[0] == 0 or not np.all(np.isfinite(coords_ang)):
        raise RuntimeError("molecular coordinates for orbital grid are invalid")
    margin_ang = 2.0
    lo = np.min(coords_ang, axis=0) - margin_ang
    hi = np.max(coords_ang, axis=0) + margin_ang
    for axis in range(3):
        if float(hi[axis] - lo[axis]) < 1e-3:
            lo[axis] -= 0.5
            hi[axis] += 0.5
    axes = [np.linspace(float(lo[i]), float(hi[i]), grid_dim) for i in range(3)]
    X, Y, Z = np.meshgrid(axes[0], axes[1], axes[2], indexing="ij")
    coords_ang_grid = np.stack([X.ravel(), Y.ravel(), Z.ravel()], axis=1)
    coords_bohr = coords_ang_grid * float(ANGSTROM_TO_BOHR)
    ao = np.asarray(mol.eval_gto("GTOval_sph", coords_bohr), dtype=float)
    mo_coeff_raw = np.asarray(mf.mo_coeff)
    if mo_coeff_raw.ndim != 2 or mo_coeff_raw.shape[0] != ao.shape[1] or mo_coeff_raw.shape[1] <= idx:
        raise RuntimeError("MO coefficient matrix is incompatible with the AO grid")
    coeff = mo_coeff_raw[:, idx]
    vals = ao @ coeff
    if np.iscomplexobj(vals):
        if float(np.max(np.abs(np.imag(vals)))) > 1e-8:
            raise RuntimeError("orbital grid evaluation produced unexpected imaginary amplitudes")
        vals = np.real(vals)
    vals = np.asarray(vals, dtype=float)
    max_abs = float(np.max(np.abs(vals)))
    if not math.isfinite(max_abs) or max_abs <= 1e-15:
        raise ProblemValidationError("invalid_problem", "orbital grid amplitude is zero; choose another orbital or grid")
    mo_energy = np.asarray(mf.mo_energy, dtype=float).reshape(-1)
    mo_occ = np.asarray(mf.mo_occ, dtype=float).reshape(-1)
    energy = float(mo_energy[idx])
    occ_val = float(mo_occ[idx])
    return {
        "orbital_index": int(idx),
        "orbital_energy_hartree": energy,
        "orbital_occupation": occ_val,
        "occupied": bool(occ_val > 0.5),
        "spin": int(spin),
        "basis": basis,
        "grid_shape": [int(grid_dim), int(grid_dim), int(grid_dim)],
        "grid_points": int(vals.size),
        "origin_angstrom": [float(lo[0]), float(lo[1]), float(lo[2])],
        "upper_angstrom": [float(hi[0]), float(hi[1]), float(hi[2])],
        "spacing_angstrom": [
            float((hi[i] - lo[i]) / float(grid_dim - 1)) if grid_dim > 1 else 0.0 for i in range(3)
        ],
        "bounds_margin_angstrom": float(margin_ang),
        "eval_units": "bohr",
        "amplitude_unit": "bohr^-3/2",
        "normalized_by_max_abs": True,
        "max_abs_amplitude": max_abs,
        "values_normalized": [round(float(v / max_abs), 6) for v in vals],
    }


def run_active_space_selection(
    spec: dict[str, Any],
    *,
    store: Any | None = None,
) -> dict[str, Any]:
    """Generate deterministic active-space candidates and diagnostics."""
    if not isinstance(spec, dict):
        return {"success": False, "error": "active-space spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        probe = dict(spec)
        if isinstance(probe.get("method"), dict):
            probe["method"] = dict(probe["method"])
            if not probe["method"].get("active_space") and (spec.get("ncas") is not None or spec.get("nelecas") is not None):
                probe["method"]["active_space"] = {
                    "ncas": spec.get("ncas"), "nelecas": spec.get("nelecas"),
                    "selection_method": spec.get("active_space_selection") or "manual",
                    "orbitals": spec.get("orbital_source") or "canonical",
                }
        elif not isinstance(probe.get("method"), dict):
            probe["method"] = "rhf"
        norm = require_supported_problem(probe)
        _, atom = atom_from_problem(norm)
        active = norm["method"].get("active_space") or {}
        target_ncas = active.get("ncas") if active.get("ncas") is not None else spec.get("target_ncas")
        target_nelecas = active.get("nelecas") if active.get("nelecas") is not None else spec.get("target_nelecas")
        basis = norm["method"]["basis"]
        charge = norm["system"]["charge"]
        spin = norm["system"]["spin"]
    except ProblemValidationError as exc:
        return {"success": False, "error": str(exc), "error_code": exc.code}
    try:
        from pyscf import gto, scf

        mol = gto.M(atom=atom, basis=basis, charge=int(charge), spin=int(spin), verbose=0)
        norb = int(mol.nao_nr())
        nelec = int(mol.nelectron)
        ncas = int(target_ncas) if target_ncas is not None else min(4, norb)
        if ncas < 1 or ncas > min(12, norb):
            return {"success": False, "error": f"target ncas {ncas} outside [1,{min(12, norb)}]", "error_code": "unsupported_active_space"}
        nelecas = _choose_nelecas(nelec, int(spin), ncas, int(target_nelecas) if target_nelecas is not None else None)
        if nelecas < 1 or nelecas > min(nelec, 2 * ncas):
            return {"success": False, "error": "target nelecas incompatible with molecule/spin", "error_code": "unsupported_active_space"}
        mf = scf.RHF(mol) if int(spin) == 0 else scf.ROHF(mol)
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.kernel()
        if not mf.converged:
            return {"success": False, "error": "reference SCF did not converge", "error_code": "numerical_error"}
        import numpy as np

        mo_energy = [float(x) for x in np.asarray(mf.mo_energy, dtype=float).reshape(-1)]
        mo_occ = [float(x) for x in np.asarray(mf.mo_occ, dtype=float).reshape(-1)]
        n_occ_orb = int(round(sum(mo_occ) / 2.0))
        homo = mo_energy[max(0, n_occ_orb - 1)] if norb else None
        lumo = mo_energy[n_occ_orb] if 0 <= n_occ_orb < norb else None
        gap = float(lumo - homo) if homo is not None and lumo is not None else None
        diagnostics: dict[str, Any] = {
            "n_orbitals": norb,
            "n_electrons": nelec,
            "spin": int(spin),
            "charge": int(charge),
            "reference_driver": "rhf" if int(spin) == 0 else "rohf",
            "scf_energy_hartree": float(mf.e_tot),
            "orbital_energies_hartree": [round(x, 8) for x in mo_energy],
            "orbital_occupations": [round(x, 8) for x in mo_occ],
            "homo_energy_hartree": homo,
            "lumo_energy_hartree": lumo,
            "homo_lumo_gap_hartree": gap,
            "n_occupied_spatial_orbitals": n_occ_orb,
        }
        mp2_candidate, mp2_diag = _mp2_natural_candidate(mf, norb, int(spin), ncas, nelecas)
        diagnostics["mp2_natural_orbitals"] = mp2_diag
        avas_labels = str(spec.get("avas_labels") or active.get("avas_labels") or "").strip()
        try:
            avas_threshold = float(spec.get("avas_threshold", active.get("avas_threshold", 0.3)))
        except (TypeError, ValueError):
            avas_threshold = 0.3
        avas_candidate, avas_diag = _avas_candidate(
            mf, avas_labels, avas_threshold, ncas, nelecas, norb, nelec,
        )
        diagnostics["avas"] = avas_diag
        boys_candidate, boys_diag = _boys_localized_candidate(
            mf, mol, norb, nelec, int(spin), ncas, nelecas,
        )
        diagnostics["boys_localized"] = boys_diag
        include_casscf = bool(spec.get("include_casscf", active.get("include_casscf", False)))
        if include_casscf:
            casscf_candidate, casscf_diag = _casscf_candidate(
                mf, norb, nelec, int(spin), ncas, nelecas,
            )
        else:
            casscf_candidate = None
            casscf_diag = {
                "available": False,
                "reason": "CASSCF candidate not requested; set include_casscf=true (bounded RHF/ROHF optimization, ncas<=6, norb<=30)",
            }
        diagnostics["casscf"] = casscf_diag
        candidates = [_frontier_candidate(mf, norb, nelec, int(spin), ncas, nelecas)]
        if casscf_candidate is not None:
            candidates.insert(0, casscf_candidate)
        if boys_candidate is not None:
            candidates.insert(0, boys_candidate)
        if mp2_candidate is not None:
            candidates.insert(0, mp2_candidate)
        if avas_candidate is not None:
            candidates.insert(0, avas_candidate)
        for idx, c in enumerate(candidates):
            c["recommended"] = idx == 0
            c["diagnostics"] = {
                "homo_lumo_gap_hartree": gap,
                "n_orbital_energies": len(mo_energy),
            }
        requested_orbital_view = bool(
            spec.get("include_orbital_grid", active.get("include_orbital_grid", False))
        )
        orbital_view: dict[str, Any] | None = None
        if requested_orbital_view:
            try:
                orbital_view = _orbital_grid_view(
                    mf, mol, norb, n_occ_orb,
                    orbital_index_raw=spec.get("orbital_index", active.get("orbital_index")),
                    grid_dim_raw=spec.get("orbital_grid_dim", active.get("orbital_grid_dim")),
                    spin=int(spin), basis=basis,
                )
            except ProblemValidationError as exc:
                return {"success": False, "kind": "chemistry_active_space",
                        "error": str(exc), "error_code": exc.code}
        recommended = candidates[0]
        active_obj = {
            "ncas": recommended["ncas"],
            "nelecas": recommended["nelecas"],
            "selection_method": recommended["selection_method"],
            "orbitals": recommended["orbital_source"],
            "candidate_id": recommended["candidate_id"],
            "rationale": recommended["rationale"],
            "candidates": [
                {k: v for k, v in c.items() if k in ("candidate_id", "selection_method", "orbital_source", "ncas", "nelecas", "recommended")}
                for c in candidates
            ],
        }
        from .provenance import attach_provenance as _attach

        out: dict[str, Any] = {
            "success": True,
            "kind": "chemistry_active_space",
            "result_version": "experiment-result-v1",
            "molecule": norm["system"].get("formula") or "custom",
            "basis": basis,
            "charge": int(charge),
            "spin": int(spin),
            "atom": atom,
            "diagnostics": diagnostics,
            "candidates": candidates,
            "recommended": recommended,
            "suggested_active_space": active_obj,
            "active_space_policy": {
                k: active_obj.get(k)
                for k in ("ncas", "nelecas", "selection_method", "orbitals", "candidate_id")
            },
            "active_space_policy_hash": active_space_policy_hash(active_obj),
            "measured": False,
            "hardware": False,
            "claimable": False,
            "evidence_class": "computational_active_space_selection",
            "limitations": (
                "Advisory active-space candidate selection; orbital coefficients are not rotated into the solver automatically in this phase. "
                "Inspect diagnostics and use an explicit active-space policy; no active space is silently applied to a caller problem."
            ),
            "execution_time_ms": 0.0,
        }
        if orbital_view is not None:
            out["orbital_view"] = orbital_view
        try:
            diagnostics_payload = {
                "system": diagnostics,
                "candidates": [
                    {k: v for k, v in c.items() if k in ("candidate_id", "selection_method", "ncas", "nelecas", "selected_mo_indices", "natural_occupations", "rationale", "localized_occupied_indices", "localized_virtual_indices", "casscf_invariants_sha256", "casscf_energy_hartree")}
                    for c in candidates
                ],
            }
            if orbital_view is not None:
                diagnostics_payload["orbital_view"] = orbital_view
            return _attach(
                out, norm, store=store, active_space=active_obj,
                payloads={"active_space_diagnostics": diagnostics_payload},
            )
        except Exception as exc:  # noqa: BLE001
            return {
                "success": False, "kind": "chemistry_active_space",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal"),
            }
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "error": f"{type(exc).__name__}: {exc}", "error_code": "numerical_error"}


__all__ = ["run_active_space_selection"]
