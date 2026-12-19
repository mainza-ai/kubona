"""Finite-difference vibrational analysis for small molecules (C2.8, bounded).

Uses exact analytic RHF/ROHF nuclear gradients evaluated by PySCF at
displaced Cartesian geometries to build the Cartesian Hessian. Rigid-body
translation/rotation modes are projected out before mass-weighting, then
harmonic frequencies are reported in cm^-1. The geometry is NOT auto-relaxed:
the input gradient norm is reported so a non-stationary input is visible.

Caps: 2-3 atoms, allowlisted basis, charge in [-2,2], spin in [0,4]. This is
a harmonic, single-reference Born-Oppenheimer model in the stated basis, not
an anharmonic/experimental vibrational spectrum or a quantum dynamics claim.
"""

from __future__ import annotations

import math
from typing import Any

from .constants import BASIS_ALLOWLIST_V1
from .geometry import atom_from_problem
from .problem import ProblemValidationError, require_supported_problem
from .provenance import attach_provenance

# Physical conversion: sqrt(Hartree / (amu * bohr^2)) -> wavenumber cm^-1.
_HARTREE_J = 4.3597447222071e-18
_AMU_KG = 1.66053906660e-27
_BOHR_M = 5.29177210903e-11
_C_CM_S = 2.99792458e10
_WAVENUMBER_FACTOR = math.sqrt(_HARTREE_J / (_AMU_KG * _BOHR_M ** 2)) / (2.0 * math.pi * _C_CM_S)


def _masses_for_symbols(symbols: list[str]) -> list[float]:
    from pyscf.data import elements

    masses = []
    for sym in symbols:
        try:
            z = elements.charge(sym)
            mass = float(elements.MASSES[z])
        except Exception as exc:  # noqa: BLE001
            raise ProblemValidationError("invalid_problem", f"unknown element symbol {sym!r}") from exc
        if not math.isfinite(mass) or mass <= 0:
            raise ProblemValidationError("invalid_problem", f"non-positive atomic mass for {sym!r}")
        masses.append(mass)
    return masses


def _rigid_body_basis(coords_bohr: list[list[float]], masses: list[float]) -> list[list[float]]:
    """Return orthonormal mass-weighted rigid-body translation/rotation vectors."""
    import numpy as np

    n = len(masses)
    coords = np.asarray(coords_bohr, dtype=float)
    com = np.average(coords, axis=0, weights=masses)
    rel = coords - com
    vecs: list[np.ndarray] = []
    # Translations
    for axis in range(3):
        v = np.zeros((n, 3))
        v[:, axis] = np.sqrt(masses)
        vecs.append(v.reshape(-1))
    # Rotations around x,y,z (mass-weighted)
    for axis in range(3):
        v = np.zeros((n, 3))
        e = np.zeros(3)
        e[axis] = 1.0
        for i in range(n):
            v[i] = np.cross(e, rel[i]) * math.sqrt(masses[i])
        norm = float(np.linalg.norm(v))
        if norm > 1e-8:
            vecs.append(v.reshape(-1) / norm)
    # Orthonormalize
    ortho: list[np.ndarray] = []
    for v in vecs:
        w = v.copy()
        for q in ortho:
            w -= float(np.dot(w, q)) * q
        nw = float(np.linalg.norm(w))
        if nw > 1e-8:
            ortho.append(w / nw)
    return [o.tolist() for o in ortho]


def run_vibrational_analysis(spec: dict[str, Any], *, displacement_angstrom: float = 0.005,
                             store: Any | None = None) -> dict[str, Any]:
    """Finite-difference analytic-gradient Hessian and harmonic frequencies."""
    if not isinstance(spec, dict):
        return {"success": False, "kind": "vibrational_analysis", "error": "vibrational analysis spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        norm = require_supported_problem(spec)
        basis = norm["method"]["basis"]
        if basis not in BASIS_ALLOWLIST_V1:
            raise ProblemValidationError("unsupported_basis", f"basis {basis!r} not allowlisted")
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        if not (-2 <= charge <= 2):
            raise ProblemValidationError("unsupported_input", "vibrational analysis supports charge in [-2,2]")
        if not (0 <= spin <= 4):
            raise ProblemValidationError("unsupported_input", "vibrational analysis supports spin in [0,4]")
        if norm["method"].get("solvent") is not None:
            raise ProblemValidationError("unsupported_input", "vibrational analysis currently supports gas-phase models only; solvent/PCM Hessians are not implemented")
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "vibrational_analysis", "error": str(exc), "error_code": exc.code}
    disp_ang = float(displacement_angstrom)
    if not math.isfinite(disp_ang) or disp_ang < 1e-4 or disp_ang > 0.1:
        return {"success": False, "kind": "vibrational_analysis",
                "error": "displacement_angstrom must be in [1e-4, 0.1]", "error_code": "invalid_problem"}
    try:
        import numpy as np
        from pyscf import gto, grad, scf

        mol0 = gto.M(atom=atom, basis=basis, charge=charge, spin=spin, verbose=0)
        symbols = [str(mol0.atom_pure_symbol(i)) for i in range(mol0.natm)]
        if not (2 <= len(symbols) <= 3):
            return {"success": False, "kind": "vibrational_analysis",
                    "error": f"vibrational analysis supports 2..3 atoms, got {len(symbols)}",
                    "error_code": "unsupported_input"}
        masses = _masses_for_symbols(symbols)
        coords0_ang = np.asarray(mol0.atom_coords(unit="Angstrom"), dtype=float)
        if not np.all(np.isfinite(coords0_ang)):
            return {"success": False, "kind": "vibrational_analysis", "error": "geometry contains non-finite coordinates", "error_code": "invalid_problem"}
    except ProblemValidationError as exc:
        return {"success": False, "kind": "vibrational_analysis", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "vibrational_analysis",
                "error": f"PySCF geometry preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    def encode(coords_ang: np.ndarray) -> str:
        return "; ".join(
            f"{symbols[i]} {float(coords_ang[i, 0]):.10f} {float(coords_ang[i, 1]):.10f} {float(coords_ang[i, 2]):.10f}"
            for i in range(len(symbols))
        )

    def scf_and_gradient(coords_ang: np.ndarray) -> tuple[float, np.ndarray]:
        from pyscf import gto, grad, scf

        m = gto.M(atom=encode(coords_ang), basis=basis, charge=charge, spin=spin, verbose=0)
        mf = scf.RHF(m) if spin == 0 else scf.ROHF(m)
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.kernel()
        if not mf.converged:
            raise RuntimeError("SCF did not converge")
        g_cls = grad.RHF if spin == 0 else grad.ROHF
        g_ang = np.asarray(g_cls(mf).kernel(), dtype=float) * (1.0 / 0.529177210903)  # Ha / Angstrom
        if not np.all(np.isfinite(g_ang)):
            raise RuntimeError("non-finite nuclear gradient")
        return float(mf.e_tot), g_ang.reshape(-1)

    n_atoms = len(symbols)
    ncoord = 3 * n_atoms
    try:
        e0, grad0 = scf_and_gradient(coords0_ang)
        max_grad = float(np.max(np.abs(grad0)))
        hess = np.zeros((ncoord, ncoord), dtype=float)
        for j in range(ncoord):
            cp = coords0_ang.copy()
            cm = coords0_ang.copy()
            cp[j // 3, j % 3] += disp_ang
            cm[j // 3, j % 3] -= disp_ang
            _, gp = scf_and_gradient(cp)
            _, gm = scf_and_gradient(cm)
            hess[:, j] = (gp - gm) / (2.0 * disp_ang)
        hess = 0.5 * (hess + hess.T)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "vibrational_analysis",
                "error": f"finite-difference Hessian failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    # Mass-weight and project out rigid-body modes.
    try:
        mass_rep = np.repeat(np.asarray(masses, dtype=float), 3)
        inv_sqrt_m = 1.0 / np.sqrt(mass_rep)
        # hess is in Hartree / Angstrom^2 (finite difference in Angstrom);
        # convert to Hartree / Bohr^2 to match the wavenumber conversion factor.
        hess_bohr = hess * (0.529177210903 ** 2)
        hess_mw = hess_bohr * inv_sqrt_m[:, None] * inv_sqrt_m[None, :]
        coords_bohr = coords0_ang / 0.529177210903
        rigid = _rigid_body_basis(coords_bohr.tolist(), masses)
        n_rigid = len(rigid)
        # Internal subspace via SVD nullspace of rigid-body constraints.
        if n_rigid:
            rmat = np.asarray(rigid, dtype=float)
            # Nullspace basis of rmat (rows orthonormal).
            _, _, vt = np.linalg.svd(rmat, full_matrices=True)
            internal = vt[n_rigid:]  # shape (ncoord-n_rigid, ncoord)
        else:
            internal = np.eye(ncoord)
        hess_int = internal @ hess_mw @ internal.T
        hess_int = 0.5 * (hess_int + hess_int.T)
        evals = np.linalg.eigvalsh(hess_int)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "vibrational_analysis",
                "error": f"mass-weighting/projection failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    modes = []
    for ev in evals:
        evf = float(ev)
        if evf >= 0:
            freq = _WAVENUMBER_FACTOR * math.sqrt(evf)
            modes.append({"eigenvalue": evf, "frequency_cm1": freq,
                          "signed_frequency_cm1": freq, "imaginary": False})
        else:
            imag = _WAVENUMBER_FACTOR * math.sqrt(-evf)
            modes.append({"eigenvalue": evf, "frequency_cm1": imag,
                          "signed_frequency_cm1": -imag, "imaginary": True})
    modes.sort(key=lambda m: m["signed_frequency_cm1"])
    real_freqs = [round(m["frequency_cm1"], 6) for m in modes if not m["imaginary"] and m["frequency_cm1"] > 20.0]
    imag_freqs = [round(m["frequency_cm1"], 6) for m in modes if m["imaginary"]]
    out: dict[str, Any] = {
        "success": True,
        "kind": "vibrational_analysis",
        "result_version": "experiment-result-v1",
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": spin,
        "n_atoms": n_atoms,
        "n_internal_modes": int(len(evals)),
        "rigid_body_modes_removed": int(n_rigid),
        "nuclear_repulsion_energy_hartree": float(mol0.energy_nuc()),
        "electronic_energy_hartree": float(e0),
        "total_energy_hartree": float(e0),
        "gradient_norm_hartree_per_angstrom": float(np.linalg.norm(grad0)),
        "max_gradient_hartree_per_angstrom": max_grad,
        "stationary_geometry": bool(max_grad <= 1e-3),
        "displacement_angstrom": disp_ang,
        "frequencies_cm1": [round(m["signed_frequency_cm1"], 6) for m in modes],
        "real_frequencies_cm1": real_freqs,
        "imaginary_frequencies_cm1": imag_freqs,
        "modes": modes,
        "method": f"Harmonic finite-difference RHF/ROHF/{basis} analytic-gradient Hessian",
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "vibrational_harmonic_finite_difference",
        "limitations": (
            "Harmonic single-reference RHF/ROHF finite-difference Hessian in the stated basis for 2-3 atoms; "
            "input geometry is not relaxed (see gradient norm); no anharmonicity, solvent, or quantum dynamics. "
            "Frequencies in cm^-1 are model harmonic values, not an experimental spectrum or hardware result."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    try:
        return attach_provenance(
            out, norm, store=store,
            payloads={"vibrational_summary": {
                "frequencies_cm1": out["frequencies_cm1"],
                "gradient_norm_hartree_per_angstrom": out["gradient_norm_hartree_per_angstrom"],
                "displacement_angstrom": disp_ang,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "vibrational_analysis",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["run_vibrational_analysis"]
