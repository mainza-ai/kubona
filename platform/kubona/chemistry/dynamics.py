"""Finite-difference vibrational analysis for small molecules (C2.8, bounded).

Uses exact analytic RHF/ROHF nuclear gradients (gas phase or IEF-PCM
reaction-field solvation from the shared solvent allowlist) evaluated by
PySCF at displaced Cartesian geometries to build the Cartesian Hessian.
Rigid-body translation/rotation modes are projected out before
mass-weighting, then harmonic frequencies are reported in cm^-1. The geometry
is NOT auto-relaxed: the input gradient norm is reported so a non-stationary
input is visible.

Caps: 2-3 atoms, allowlisted basis, charge in [-2,2], spin in [0,4]. This is
a harmonic, single-reference Born-Oppenheimer model in the stated basis, not
an anharmonic/experimental vibrational spectrum or a quantum dynamics claim.
"""

from __future__ import annotations

import math
from typing import Any

from .challenger import resolve_solvent
from .constants import MOLECULAR_BASIS_ALLOWLIST_V1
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
        if basis not in MOLECULAR_BASIS_ALLOWLIST_V1:
            raise ProblemValidationError("unsupported_basis", f"basis {basis!r} not allowlisted")
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        if not (-2 <= charge <= 2):
            raise ProblemValidationError("unsupported_input", "vibrational analysis supports charge in [-2,2]")
        if not (0 <= spin <= 4):
            raise ProblemValidationError("unsupported_input", "vibrational analysis supports spin in [0,4]")
        raw_solvent = spec.get("solvent") if spec.get("solvent") is not None else norm["method"].get("solvent")
        solvent = resolve_solvent(raw_solvent)
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "vibrational_analysis", "error": str(exc), "error_code": exc.code}
    disp_ang = float(displacement_angstrom)
    if not math.isfinite(disp_ang) or disp_ang < 1e-4 or disp_ang > 0.1:
        return {"success": False, "kind": "vibrational_analysis",
                "error": "displacement_angstrom must be in [1e-4, 0.1]", "error_code": "invalid_problem"}
    try:
        import numpy as np
        from pyscf import gto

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
        from pyscf import gto, scf

        m = gto.M(atom=encode(coords_ang), basis=basis, charge=charge, spin=spin, verbose=0)
        mf = scf.RHF(m) if spin == 0 else scf.ROHF(m)
        if solvent is not None:
            mf = mf.PCM()
            mf.with_solvent.method = str(solvent.get("pcm_method") or "IEF-PCM")
            mf.with_solvent.eps = float(solvent["eps"])
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.kernel()
        if not mf.converged:
            raise RuntimeError("SCF did not converge")
        g_ang = np.asarray(mf.nuc_grad_method().kernel(), dtype=float) * (1.0 / 0.529177210903)  # Ha / Angstrom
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
        "environment_model": ("IEF-PCM" if solvent else "gas_phase"),
        "solvent": solvent["name"] if solvent else None,
        "solvent_eps": float(solvent["eps"]) if solvent else None,
        "gradient_norm_hartree_per_angstrom": float(np.linalg.norm(grad0)),
        "max_gradient_hartree_per_angstrom": max_grad,
        "stationary_geometry": bool(max_grad <= 1e-3),
        "displacement_angstrom": disp_ang,
        "frequencies_cm1": [round(m["signed_frequency_cm1"], 6) for m in modes],
        "real_frequencies_cm1": real_freqs,
        "imaginary_frequencies_cm1": imag_freqs,
        "modes": modes,
        "method": (
            f"Harmonic finite-difference RHF/ROHF/{basis} analytic-gradient Hessian"
            + (f" in IEF-PCM ({solvent['name']}, eps={float(solvent['eps']):g})" if solvent else " (gas phase)")
        ),
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "vibrational_harmonic_finite_difference",
        "limitations": (
            "Harmonic single-reference RHF/ROHF finite-difference Hessian in the stated basis for 2-3 atoms; "
            "input geometry is not relaxed (see gradient norm); no anharmonicity or quantum dynamics. "
            + (
                "IEF-PCM is an implicit equilibrium reaction-field continuum with the stated static dielectric "
                "constant (no explicit solvent molecules or dynamics). "
                if solvent else "Gas-phase model only. "
            )
            + "Frequencies in cm^-1 are model harmonic values, not an experimental spectrum or hardware result."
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
                "environment_model": out["environment_model"],
                "solvent": out["solvent"],
                "solvent_eps": out["solvent_eps"],
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "vibrational_analysis",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


# ---------------------------------------------------------------------------
# Born-Oppenheimer ab initio molecular dynamics (AIMD) — bounded NVE lane
# ---------------------------------------------------------------------------

_AUTIME_FS = 0.024188843265857     # 1 atomic time unit in femtoseconds
_KB_HARTREE_PER_K = 3.166811563e-6  # Boltzmann constant in Hartree/K
_AMU_TO_ME = 1822.888486209        # atomic mass unit in electron masses
_MAX_AIMD_EXCITED_STATE = 4
_HARTREE_TO_EV = 27.211386245988


def run_aimd(
    spec: dict[str, Any],
    *,
    steps: int = 4,
    timestep_fs: float = 0.25,
    temperature_k: float = 300.0,
    seed: int = 7,
    electronic_state: int = 0,
    excitation_method: str = "tda",
    store: Any | None = None,
) -> dict[str, Any]:
    """Bounded Born-Oppenheimer NVE AIMD using analytic RHF/ROHF/TDA/TDHF gradients.

    Velocity-Verlet integration in atomic units over 2-3 atoms. Ground-state
    trajectories use RHF/ROHF gradients and support gas phase or IEF-PCM
    reaction-field solvation from the shared solvent allowlist. Closed-shell
    excited-state trajectories select TDA or TDHF root 1..4 and use analytic
    excited-state gradients (gas phase only; PySCF PCM-TDDFT gradients are
    unavailable). Initial velocities are Maxwell-Boltzmann samples (deterministic
    seed, COM removed); each step runs a converged electronic structure solve and
    analytic nuclear gradient. Adiabatic only: no nonadiabatic hopping/coupling,
    no thermostat, no nuclear quantum sampling, and no auto-relaxation.
    """
    import time as _time
    t0 = _time.perf_counter()
    if not isinstance(spec, dict):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "AIMD spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        norm = require_supported_problem(spec)
        basis = norm["method"]["basis"]
        if basis not in MOLECULAR_BASIS_ALLOWLIST_V1:
            raise ProblemValidationError("unsupported_basis", f"basis {basis!r} not allowlisted")
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        if not (-2 <= charge <= 2):
            raise ProblemValidationError("unsupported_input", "AIMD supports charge in [-2,2]")
        if not (0 <= spin <= 4):
            raise ProblemValidationError("unsupported_input", "AIMD supports spin in [0,4]")
        raw_solvent = spec.get("solvent") if spec.get("solvent") is not None else norm["method"].get("solvent")
        solvent = resolve_solvent(raw_solvent)
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "chemistry_aimd", "error": str(exc), "error_code": exc.code}

    if isinstance(steps, bool) or not isinstance(steps, int) or steps < 2 or steps > 16:
        return {"success": False, "kind": "chemistry_aimd",
                "error": "steps must be an integer in [2,16]", "error_code": "invalid_problem"}
    try:
        dt_fs = float(timestep_fs)
        temp_k = float(temperature_k)
    except (TypeError, ValueError):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "timestep_fs and temperature_k must be numeric", "error_code": "invalid_problem"}
    if not math.isfinite(dt_fs) or dt_fs < 0.05 or dt_fs > 2.0:
        return {"success": False, "kind": "chemistry_aimd",
                "error": "timestep_fs must be in [0.05,2.0]", "error_code": "invalid_problem"}
    if not math.isfinite(temp_k) or temp_k < 0.0 or temp_k > 1000.0:
        return {"success": False, "kind": "chemistry_aimd",
                "error": "temperature_k must be in [0,1000]", "error_code": "invalid_problem"}
    if isinstance(seed, bool) or not isinstance(seed, int):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "seed must be an integer", "error_code": "invalid_problem"}
    if isinstance(electronic_state, bool) or not isinstance(electronic_state, int) \
            or electronic_state < 0 or electronic_state > _MAX_AIMD_EXCITED_STATE:
        return {"success": False, "kind": "chemistry_aimd",
                "error": f"electronic_state must be an integer in [0,{_MAX_AIMD_EXCITED_STATE}]",
                "error_code": "invalid_problem"}
    method_norm = str(excitation_method or "tda").strip().lower()
    if method_norm not in ("tda", "tdhf"):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "excitation_method must be tda or tdhf", "error_code": "invalid_problem"}
    if electronic_state > 0 and spin != 0:
        return {"success": False, "kind": "chemistry_aimd",
                "error": "excited-state AIMD currently supports closed-shell spin=0 only",
                "error_code": "unsupported_input"}
    if electronic_state > 0 and solvent is not None:
        return {"success": False, "kind": "chemistry_aimd",
                "error": "PCM-TDDFT excited-state gradients are not available; excited-state AIMD is gas-phase only",
                "error_code": "unsupported_input"}

    try:
        import numpy as np
        from pyscf import gto, scf
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_aimd",
                "error": f"AIMD dependencies unavailable: {type(exc).__name__}: {exc}",
                "error_code": "unsupported_method"}

    try:
        mol0 = gto.M(atom=atom, basis=basis, charge=charge, spin=spin, verbose=0)
        symbols = [str(mol0.atom_pure_symbol(i)) for i in range(mol0.natm)]
        if not (2 <= len(symbols) <= 3):
            return {"success": False, "kind": "chemistry_aimd",
                    "error": f"AIMD supports 2..3 atoms, got {len(symbols)}",
                    "error_code": "unsupported_input"}
        masses_amu = np.asarray(_masses_for_symbols(symbols), dtype=float)
        masses_me = masses_amu * _AMU_TO_ME
        coords0_ang = np.asarray(mol0.atom_coords(unit="Angstrom"), dtype=float)
        if coords0_ang.shape != (len(symbols), 3) or not np.all(np.isfinite(coords0_ang)):
            raise ProblemValidationError("invalid_problem", "geometry contains invalid coordinates")
    except ProblemValidationError as exc:
        return {"success": False, "kind": "chemistry_aimd", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_aimd",
                "error": f"PySCF geometry preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    def encode(coords_ang: np.ndarray) -> str:
        return "; ".join(
            f"{symbols[i]} {float(coords_ang[i, 0]):.10f} {float(coords_ang[i, 1]):.10f} {float(coords_ang[i, 2]):.10f}"
            for i in range(len(symbols))
        )

    def scf_energy_gradient(coords_ang: np.ndarray) -> tuple[float, np.ndarray, bool, float | None]:
        m = gto.M(atom=encode(coords_ang), basis=basis, charge=charge, spin=spin, verbose=0)
        mf = scf.RHF(m) if spin == 0 else scf.ROHF(m)
        if solvent is not None:
            mf = mf.PCM()
            mf.with_solvent.method = str(solvent.get("pcm_method") or "IEF-PCM")
            mf.with_solvent.eps = float(solvent["eps"])
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.kernel()
        if not mf.converged:
            return float("nan"), np.full((len(symbols), 3), float("nan")), False, None
        if electronic_state == 0:
            g_ha_bohr = np.asarray(mf.nuc_grad_method().kernel(), dtype=float).reshape(len(symbols), 3)
            if not np.all(np.isfinite(g_ha_bohr)):
                return float("nan"), g_ha_bohr, False, None
            return float(mf.e_tot), g_ha_bohr, True, None
        td = mf.TDA() if method_norm == "tda" else mf.TDHF()
        td.nstates = int(electronic_state)
        td.kernel()
        roots = getattr(td, "e", None)
        if roots is None or len(roots) < electronic_state:
            return float("nan"), np.full((len(symbols), 3), float("nan")), False, None
        conv = getattr(td, "converged", True)
        try:
            root_converged = bool(conv[electronic_state - 1]) if not isinstance(conv, bool) else bool(conv)
        except Exception:  # noqa: BLE001
            root_converged = bool(conv)
        if not root_converged:
            return float("nan"), np.full((len(symbols), 3), float("nan")), False, None
        e_exc = float(td.e_tot[electronic_state - 1])
        vertical_ev = float(roots[electronic_state - 1]) * _HARTREE_TO_EV
        if not (math.isfinite(e_exc) and math.isfinite(vertical_ev)):
            return float("nan"), np.full((len(symbols), 3), float("nan")), False, None
        td_grad = td.Gradients()
        td_grad.state = int(electronic_state)
        g_ha_bohr = np.asarray(td_grad.kernel(), dtype=float).reshape(len(symbols), 3)
        if not np.all(np.isfinite(g_ha_bohr)):
            return float("nan"), g_ha_bohr, False, None
        return e_exc, g_ha_bohr, True, vertical_ev

    # Atomic units: Bohr, Hartree, electron mass, atomic time.
    bohr_per_ang = 1.0 / 0.529177210903
    pos = coords0_ang * bohr_per_ang
    dt_au = dt_fs / _AUTIME_FS
    rng = np.random.default_rng(int(seed))
    if temp_k > 0.0:
        sigma = np.sqrt(_KB_HARTREE_PER_K * temp_k / masses_me)[:, None]
        vel = rng.normal(0.0, 1.0, size=(len(symbols), 3)) * sigma
        # Remove center-of-mass translation.
        com_v = np.sum(masses_me[:, None] * vel, axis=0) / float(np.sum(masses_me))
        vel = vel - com_v[None, :]
    else:
        vel = np.zeros((len(symbols), 3), dtype=float)

    def kinetic_energy(v: np.ndarray) -> float:
        return float(0.5 * np.sum(masses_me[:, None] * v * v))

    def temperature_from_ke(ke: float) -> float:
        # 3N Cartesian degrees of freedom (momentum-conserving COM constraint ignored for reporting).
        dof = 3 * len(symbols)
        return float(2.0 * ke / (dof * _KB_HARTREE_PER_K))

    trajectory: list[dict[str, Any]] = []
    initial_vertical_ev: float | None = None
    try:
        e0, g0, conv0, vertical0 = scf_energy_gradient(pos / bohr_per_ang)
        if not conv0:
            raise RuntimeError("initial electronic-structure/gradient solve did not converge")
        initial_vertical_ev = vertical0
        f0 = -g0
        ke0 = kinetic_energy(vel)
        total0 = e0 + ke0
        trajectory.append({
            "step": 0, "time_fs": 0.0,
            "positions_angstrom": [[round(float(x), 8) for x in row] for row in (pos / bohr_per_ang)],
            "potential_energy_hartree": float(e0), "kinetic_energy_hartree": float(ke0),
            "total_energy_hartree": float(total0), "temperature_kelvin": temperature_from_ke(ke0),
            "max_force_hartree_per_bohr": float(np.max(np.abs(f0))),
            "max_displacement_angstrom": 0.0,
            "electronic_state": int(electronic_state),
            "vertical_excitation_energy_ev": vertical0,
        })
        prev_pos = pos.copy()
        for step in range(1, int(steps) + 1):
            vel = vel + 0.5 * dt_au * f0 / masses_me[:, None]
            pos = pos + dt_au * vel
            e_new, g_new, conv, vertical_new = scf_energy_gradient(pos / bohr_per_ang)
            if not conv:
                raise RuntimeError(f"electronic-structure/gradient did not converge at MD step {step}")
            f_new = -g_new
            vel = vel + 0.5 * dt_au * f_new / masses_me[:, None]
            ke = kinetic_energy(vel)
            total = e_new + ke
            disp = float(np.max(np.linalg.norm(pos - prev_pos, axis=1)) / bohr_per_ang)
            trajectory.append({
                "step": int(step), "time_fs": float(step * dt_fs),
                "positions_angstrom": [[round(float(x), 8) for x in row] for row in (pos / bohr_per_ang)],
                "potential_energy_hartree": float(e_new), "kinetic_energy_hartree": float(ke),
                "total_energy_hartree": float(total), "temperature_kelvin": temperature_from_ke(ke),
                "max_force_hartree_per_bohr": float(np.max(np.abs(f_new))),
                "max_displacement_angstrom": float(disp),
                "electronic_state": int(electronic_state),
                "vertical_excitation_energy_ev": vertical_new,
            })
            prev_pos = pos.copy()
            f0 = f_new
        final = trajectory[-1]
        drift = float(final["total_energy_hartree"] - total0)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_aimd",
                "error": f"AIMD integration failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    out: dict[str, Any] = {
        "success": True,
        "kind": "chemistry_aimd",
        "result_version": "experiment-result-v1",
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": spin,
        "n_atoms": len(symbols),
        "symbols": symbols,
        "masses_amu": [round(float(x), 8) for x in masses_amu],
        "environment_model": ("IEF-PCM" if solvent else "gas_phase"),
        "solvent": solvent["name"] if solvent else None,
        "solvent_eps": float(solvent["eps"]) if solvent else None,
        "electronic_state": int(electronic_state),
        "excitation_method": (method_norm if electronic_state > 0 else None),
        "vertical_excitation_energy_initial_ev": initial_vertical_ev,
        "vertical_excitation_energy_final_ev": final.get("vertical_excitation_energy_ev"),
        "method": (
            (
                f"Adiabatic excited-state Born-Oppenheimer NVE AIMD "
                f"({method_norm.upper()} root {int(electronic_state)}, RHF analytic excited-state gradients, "
                f"velocity Verlet, {basis}, gas phase)"
                if electronic_state > 0 else
                f"Born-Oppenheimer NVE AIMD (RHF/ROHF analytic gradients, velocity Verlet, {basis}"
                + (f", IEF-PCM {solvent['name']} eps={float(solvent['eps']):g})" if solvent else ", gas phase)")
            )
        ),
        "integrator": "velocity_verlet_nve",
        "timestep_fs": float(dt_fs),
        "steps": int(steps),
        "temperature_target_kelvin": float(temp_k),
        "seed": int(seed),
        "initial_geometry_angstrom": [[round(float(x), 8) for x in row] for row in coords0_ang],
        "final_geometry_angstrom": final["positions_angstrom"],
        "total_energy_initial_hartree": float(total0),
        "total_energy_final_hartree": float(final["total_energy_hartree"]),
        "total_energy_drift_hartree": drift,
        "total_energy_drift_mha": drift * 1000.0,
        "temperature_initial_kelvin": float(trajectory[0]["temperature_kelvin"]),
        "temperature_final_kelvin": float(final["temperature_kelvin"]),
        "max_force_hartree_per_bohr": float(max(t["max_force_hartree_per_bohr"] for t in trajectory)),
        "max_displacement_angstrom": float(max(t["max_displacement_angstrom"] for t in trajectory)),
        "trajectory": trajectory,
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": (
            f"born_oppenheimer_aimd_{method_norm}_state_{int(electronic_state)}"
            if electronic_state > 0 else "born_oppenheimer_aimd_rhf_gradients"
        ),
        "limitations": (
            "Bounded Born-Oppenheimer NVE AIMD (2-3 atoms, <=16 steps) with classical "
            "Maxwell-Boltzmann initial velocities and analytic nuclear gradients; no thermostat, "
            "nuclear quantum/SQD sampling, or auto-relaxation. "
            + (
                f"Excited-state trajectory follows the selected {method_norm.upper()} root "
                f"{int(electronic_state)} adiabatically on its potential surface; nonadiabatic "
                "couplings/surface hopping/state crossings are NOT modeled, excited-state PCM "
                "gradients are unavailable, and state ordering may change near crossings. "
                if electronic_state > 0 else
                "Ground-state RHF/ROHF only; no excited-state/nonadiabatic dynamics. "
            )
            + (
                "IEF-PCM is an implicit equilibrium reaction-field continuum with the stated static "
                "dielectric constant (no explicit solvent molecules/dynamics). "
                if solvent else "Gas-phase model only. "
            )
            + "Energy drift is reported, not assumed zero."
        ),
        "execution_time_ms": (_time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }
    try:
        return attach_provenance(
            out, norm, store=store,
            payloads={"aimd_summary": {
                "n_atoms": len(symbols), "integrator": "velocity_verlet_nve",
                "timestep_fs": float(dt_fs), "steps": int(steps),
                "temperature_target_kelvin": float(temp_k), "seed": int(seed),
                "environment_model": out["environment_model"],
                "solvent": out["solvent"], "solvent_eps": out["solvent_eps"],
                "electronic_state": out["electronic_state"],
                "excitation_method": out["excitation_method"],
                "vertical_excitation_energy_initial_ev": out["vertical_excitation_energy_initial_ev"],
                "initial_geometry_angstrom": out["initial_geometry_angstrom"],
                "final_geometry_angstrom": out["final_geometry_angstrom"],
                "total_energy_initial_hartree": float(total0),
                "total_energy_final_hartree": float(final["total_energy_hartree"]),
                "total_energy_drift_mha": drift * 1000.0,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_aimd",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["run_vibrational_analysis", "run_aimd"]
