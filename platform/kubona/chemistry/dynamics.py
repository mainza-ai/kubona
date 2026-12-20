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
_BOHR_PER_ANGSTROM = 1.0 / 0.529177210903
_MAX_SURFACE_HOPPING_STATES = 3
_MAX_SURFACE_HOPPING_CAS_DIM = 36
_MAX_SURFACE_HOPPING_TEMPERATURE_K = 5000.0
_MAX_FSSH_ENSEMBLE_TRAJECTORIES = 8


def _sa_casscf_properties(
    coords_ang: Any,
    *,
    symbols: list[str],
    basis: str,
    charge: int,
    ncas: int,
    nelecas: int,
    n_states: int,
) -> dict[str, Any]:
    """Compute SA-CASSCF state energies, state gradients and derivative couplings."""
    import numpy as np
    from pyscf import gto, mcscf, scf
    from pyscf.nac.sacasscf import NonAdiabaticCouplings

    def encode(coords: Any) -> str:
        return "; ".join(
            f"{symbols[i]} {float(coords[i, 0]):.10f} {float(coords[i, 1]):.10f} {float(coords[i, 2]):.10f}"
            for i in range(len(symbols))
        )

    mol = gto.M(atom=encode(coords_ang), basis=basis, charge=int(charge), spin=0, verbose=0)
    mf = scf.RHF(mol)
    mf.conv_tol = 1e-10
    mf.max_cycle = 200
    mf.verbose = 0
    mf.kernel()
    if not mf.converged:
        raise RuntimeError("SA-CASSCF reference RHF did not converge")
    mc = mcscf.CASSCF(mf, int(ncas), int(nelecas))
    # Keep the state-averaged manifold on the closed-shell singlet surface;
    # otherwise PySCF's spin-averaged roots can mix low-lying triplet Ms=0
    # states whose derivative couplings vanish by spin symmetry.
    mc.fix_spin_(shift=0.5, ss=0)
    mc.state_average_([1.0 / float(n_states)] * int(n_states))
    mc.conv_tol = 1e-9
    mc.max_cycle_macro = 100
    mc.verbose = 0
    mc.kernel()
    if not bool(getattr(mc, "converged", False)):
        raise RuntimeError("state-averaged CASSCF did not converge")
    energies = np.asarray(mc.e_states, dtype=float).reshape(-1)
    if energies.size != int(n_states) or not np.all(np.isfinite(energies)):
        raise RuntimeError("SA-CASSCF returned invalid state energies")
    from pyscf.fci import spin_op
    spin_squared = []
    for state in range(int(n_states)):
        try:
            ss_val = float(spin_op.spin_square0(np.asarray(mc.ci[state]), int(ncas), mc.nelecas)[0])
        except Exception as exc:  # noqa: BLE001
            raise RuntimeError(f"could not evaluate SA-CASSCF state {state} spin expectation: {exc}") from exc
        if not math.isfinite(ss_val) or abs(ss_val) > 1e-3:
            raise RuntimeError(
                f"SA-CASSCF state {state} spin expectation S^2={ss_val:.6f} is not a closed-shell singlet"
            )
        spin_squared.append(ss_val)
    grad_obj = mc.nuc_grad_method()
    gradients = []
    for state in range(int(n_states)):
        g = np.asarray(grad_obj.kernel(state=state), dtype=float)
        if g.shape != (len(symbols), 3) or not np.all(np.isfinite(g)):
            raise RuntimeError(f"SA-CASSCF state {state} nuclear gradient is invalid")
        gradients.append(g)
    # Canonicalize MO column signs on both the converged CASSCF object and
    # its RHF reference, and transform active-space CI coefficients to keep
    # the many-electron states physically unchanged when an active orbital
    # flips sign. LAPACK may return either sign for an eigenvector between
    # adjacent geometries; without this gauge fixing PySCF NAC signs flip and
    # corrupt FSSH electronic propagation and replay determinism.
    ncore_orb = int(mc.ncore)
    ncas_orb = int(mc.ncas)
    mo_cols = [int(C.shape[1]) for C in (np.asarray(mc.mo_coeff), np.asarray(mc._scf.mo_coeff))]
    if len(set(mo_cols)) != 1 or mo_cols[0] < ncore_orb + ncas_orb:
        raise RuntimeError("SA-CASSCF MO coefficient dimensions are inconsistent")
    flipped_active: list[int] = []
    for obj in (mc, mc._scf):
        C = np.array(obj.mo_coeff, dtype=float, copy=True)
        for col in range(mo_cols[0]):
            col_arr = C[:, col]
            lead = int(np.argmax(np.abs(col_arr)))
            if float(col_arr[lead]) < 0.0:
                C[:, col] = -col_arr
                if obj is mc and ncore_orb <= col < ncore_orb + ncas_orb:
                    flipped_active.append(col - ncore_orb)
        obj.mo_coeff = C
    ci_list = list(mc.ci) if not isinstance(mc.ci, list) else mc.ci
    if len(ci_list) < int(n_states):
        raise RuntimeError("SA-CASSCF returned fewer CI roots than requested")
    if flipped_active:
        from pyscf.fci import cistring
        from pyscf.fci.direct_spin1 import _unpack_nelec
        na_cas, nb_cas = _unpack_nelec(mc.nelecas)
        str_a = cistring.gen_occslst(range(ncas_orb), int(na_cas))
        str_b = cistring.gen_occslst(range(ncas_orb), int(nb_cas))
        sign_a = np.asarray([
            -1.0 if (sum(1 for k in flipped_active if k in occ) % 2) else 1.0
            for occ in str_a
        ], dtype=float)
        sign_b = np.asarray([
            -1.0 if (sum(1 for k in flipped_active if k in occ) % 2) else 1.0
            for occ in str_b
        ], dtype=float)
        for state in range(int(n_states)):
            ci_arr = np.asarray(ci_list[state])
            if ci_arr.shape != (len(str_a), len(str_b)):
                raise RuntimeError(f"SA-CASSCF state {state} CI shape {ci_arr.shape} does not match active strings")
            ci_list[state] = ci_arr * sign_a[:, None] * sign_b[None, :]
    # Canonicalize each CI root's remaining arbitrary global sign (largest
    # magnitude coefficient positive) in the now-canonical MO basis.
    for state in range(int(n_states)):
        ci_arr = np.asarray(ci_list[state])
        flat = ci_arr.reshape(-1)
        if flat.size == 0:
            raise RuntimeError(f"SA-CASSCF state {state} has an empty CI vector")
        lead = int(np.argmax(np.abs(flat)))
        lead_val = complex(flat[lead])
        if abs(lead_val) <= 1e-14:
            raise RuntimeError(f"SA-CASSCF state {state} has a zero CI vector")
        if lead_val.real < 0.0:
            ci_list[state] = -ci_arr
    mc.ci = ci_list
    ci_gauge_lead_signs = [
        int(np.sign(float(np.real(np.asarray(ci_list[s]).reshape(-1)[int(np.argmax(np.abs(np.asarray(ci_list[s]).reshape(-1))))]))))
        for s in range(int(n_states))
    ]
    mo_gauge_active_flips = [int(x) for x in flipped_active]
    # Electron translation factors omit the CSF translation contribution so
    # derivative couplings are orthogonal to uniform nuclear translation and
    # conserve total electron+nuclear momentum (Fatehi & Subotnik 2012).
    nac_obj = NonAdiabaticCouplings(mc, use_etfs=True)
    nac: dict[tuple[int, int], Any] = {}
    for i in range(int(n_states)):
        nac[(i, i)] = np.zeros((len(symbols), 3), dtype=float)
        for j in range(i + 1, int(n_states)):
            v = np.asarray(nac_obj.kernel(state=(i, j)), dtype=float)
            if v.size != 3 * len(symbols):
                raise RuntimeError(f"SA-CASSCF derivative coupling ({i},{j}) has invalid shape {v.shape}")
            v = v.reshape(len(symbols), 3)
            if not np.all(np.isfinite(v)):
                raise RuntimeError(f"SA-CASSCF derivative coupling ({i},{j}) is non-finite")
            nac[(i, j)] = v
            nac[(j, i)] = -v
    return {"energies": energies, "gradients": gradients, "nac": nac,
            "spin_squared": spin_squared, "ci_gauge_lead_signs": ci_gauge_lead_signs,
            "mo_gauge_active_flips": mo_gauge_active_flips}


def _coupling_matrix(v: Any, nac: dict[tuple[int, int], Any], n_states: int) -> Any:
    """Velocity-dot-derivative-coupling matrix D_ij = v . <i|grad j>.

    PySCF's NAC kernel for state=(i, j) returns <j|grad i> = -d_ij, so the
    physical matrix element d_ij uses the negative dot product.
    """
    import numpy as np

    mat = np.zeros((int(n_states), int(n_states)), dtype=float)
    for i in range(int(n_states)):
        for j in range(i + 1, int(n_states)):
            val = -float(np.sum(np.asarray(v, dtype=float) * np.asarray(nac[(i, j)], dtype=float)))
            mat[i, j] = val
            mat[j, i] = -val
    return mat


def _fssh_hop_probabilities(
    active: int,
    c: Any,
    d_matrix: Any,
    dt_au: float,
) -> dict[int, float]:
    """Tully fewest-switches leaving probabilities from the electronic flux."""
    import numpy as np

    c_arr = np.asarray(c, dtype=complex)
    d_mat = np.asarray(d_matrix, dtype=float)
    denom = max(float(abs(c_arr[int(active)]) ** 2), 1e-15)
    probs: dict[int, float] = {}
    for target in range(d_mat.shape[0]):
        if target == int(active):
            continue
        # d|c_k|^2/dt = -2 sum_j D_kj Re(c_k^* c_j); leaving flux = +2 Re(...) D_kj.
        flux = 2.0 * float(np.real(np.conj(c_arr[int(active)]) * c_arr[target])) * float(d_mat[int(active), target])
        probs[int(target)] = min(1.0, max(0.0, flux * float(dt_au)) / denom)
    return probs


def _fssh_attempt_hop(
    *,
    active: int,
    probabilities: dict[int, float],
    draw: float,
    step: int,
    energies: Any,
    velocity_new_pre: Any,
    nac_new: dict[tuple[int, int], Any],
    masses_me: Any,
) -> tuple[int, Any, dict[str, Any] | None]:
    """Select one FSSH hop target and apply energy-conserving velocity rescaling."""
    import numpy as np

    chosen = None
    acc = 0.0
    for target in sorted(probabilities):
        acc += float(probabilities[target])
        if float(draw) < acc:
            chosen = int(target)
            break
    if chosen is None:
        return int(active), velocity_new_pre, None
    e_new = np.asarray(energies, dtype=float)
    delta_ke_req = float(e_new[int(active)] - e_new[chosen])
    v_hop, mu, refusal = _rescale_velocity_after_hop(
        velocity_new_pre, nac_new[(int(active), chosen)], masses_me, delta_ke_req,
    )
    decision: dict[str, Any] = {
        "step": int(step), "from_state": int(active), "to_state": int(chosen),
        "energy_gap_hartree": float(e_new[chosen] - e_new[int(active)]),
        "draw": float(draw), "probabilities": {str(k): float(v) for k, v in probabilities.items()},
    }
    if v_hop is None:
        decision.update({"accepted": False, "reason": refusal})
        return int(active), velocity_new_pre, decision
    decision.update({
        "accepted": True, "reason": "energy_rescaled", "velocity_rescale_mu": float(mu),
        "kinetic_before_hartree": float(0.5 * np.sum(masses_me[:, None] * velocity_new_pre * velocity_new_pre)),
        "kinetic_after_hartree": float(0.5 * np.sum(masses_me[:, None] * v_hop * v_hop)),
    })
    return chosen, v_hop, decision


def _electronic_propagate(
    c: Any,
    *,
    e0: Any,
    e1: Any,
    d0: Any,
    d1: Any,
    dt_au: float,
    n_substeps: int = 4,
) -> Any:
    """Unitary integration of i dc/dt = E c - i D c with linear endpoint interpolation.

    Uses a midpoint exponential propagator ``exp(-i H_eff dt/n)`` on n<=4
    substeps per nuclear step. This is unconditionally norm-preserving for
    large nuclear timesteps where explicit RK4 is unstable due to electronic
    eigenphase differences.
    """
    import numpy as np
    from scipy.linalg import expm

    c_cur = np.asarray(c, dtype=complex)
    h = float(dt_au) / float(max(1, int(n_substeps)))
    for sub in range(int(max(1, int(n_substeps)))):
        t_mid = (float(sub) + 0.5) / float(max(1, int(n_substeps)))
        e_mid = (1.0 - t_mid) * np.asarray(e0, dtype=float) + t_mid * np.asarray(e1, dtype=float)
        d_mid = (1.0 - t_mid) * np.asarray(d0, dtype=float) + t_mid * np.asarray(d1, dtype=float)
        h_eff = np.diag(e_mid.astype(complex)) - 1j * d_mid
        c_cur = expm(-1j * h_eff * h) @ c_cur
    norm = float(np.linalg.norm(c_cur))
    if not math.isfinite(norm) or abs(norm - 1.0) > 1e-8:
        raise RuntimeError(f"electronic amplitude norm drifted to {norm:.3e} during propagation")
    return c_cur


def _rescale_velocity_after_hop(
    v: Any,
    d_vec: Any,
    masses_me: Any,
    delta_ke_required: float,
) -> tuple[Any | None, float, str | None]:
    """Scale velocity along the derivative-coupling direction to conserve energy.

    Uses v' = v + mu * d / m per nuclear DOF and solves the exact quadratic
    kinetic-energy condition for the smaller-|mu| root. Returns (v_new, mu,
    refusal_reason) where refusal_reason is non-None when no classically allowed
    hop exists or the coupling direction is numerically zero.
    """
    import numpy as np

    v_arr = np.asarray(v, dtype=float)
    d_arr = np.asarray(d_vec, dtype=float)
    m = np.asarray(masses_me, dtype=float)[:, None]
    c_coeff = float(np.sum((d_arr * d_arr) / m))
    if not math.isfinite(c_coeff) or c_coeff <= 1e-24:
        return None, 0.0, "zero_derivative_coupling"
    b_coeff = float(np.sum(v_arr * d_arr))
    disc = b_coeff * b_coeff + 2.0 * c_coeff * float(delta_ke_required)
    if disc < 0.0 or not math.isfinite(disc):
        return None, 0.0, "insufficient_kinetic_energy"
    root = math.sqrt(max(0.0, disc))
    if abs(b_coeff) <= 1e-18:
        if delta_ke_required < 0.0:
            return None, 0.0, "insufficient_kinetic_energy"
        mu = root / c_coeff
    else:
        mu = (-b_coeff + math.copysign(root, b_coeff)) / c_coeff
    v_new = v_arr + mu * (d_arr / m)
    ke_before = 0.5 * float(np.sum(m * v_arr * v_arr))
    ke_after = 0.5 * float(np.sum(m * v_new * v_new))
    if abs((ke_after - ke_before) - float(delta_ke_required)) > 1e-6 * max(1.0, abs(delta_ke_required)):
        return None, 0.0, "velocity_rescale_energy_mismatch"
    return v_new, float(mu), None




def _langevin_velocity_update(
    velocity: Any,
    masses_me: Any,
    *,
    temperature_k: float,
    friction_per_fs: float,
    timestep_fs: float,
    rng: Any,
) -> Any:
    """Exact Ornstein-Uhlenbeck Langevin velocity update over one timestep.

    v' = exp(-gamma dt) v + sqrt((1-exp(-2 gamma dt)) k_B T / m) xi, with the
    mass-weighted center-of-mass drift projected out so translational motion
    stays bounded. This is a stochastic thermostat; it exchanges kinetic heat
    with a bath and therefore does not conserve mechanical total energy.
    """
    import numpy as np

    v = np.asarray(velocity, dtype=float)
    masses = np.asarray(masses_me, dtype=float)
    gamma_dt = float(friction_per_fs) * float(timestep_fs)
    c1 = math.exp(-gamma_dt)
    if float(temperature_k) <= 0.0:
        noise = np.zeros_like(v)
    else:
        sigma = np.sqrt(
            max(0.0, 1.0 - c1 * c1) * _KB_HARTREE_PER_K * float(temperature_k) / masses[:, None]
        )
        noise = sigma * np.asarray(rng.normal(0.0, 1.0, size=v.shape), dtype=float)
    out = c1 * v + noise
    com_v = np.sum(masses[:, None] * out, axis=0) / float(np.sum(masses))
    return out - com_v[None, :]

def _run_single_surface_hopping_aimd(
    *,
    norm: dict[str, Any],
    atom: str,
    symbols: list[str],
    masses_amu: Any,
    coords0_ang: Any,
    basis: str,
    charge: int,
    steps: int,
    timestep_fs: float,
    temperature_k: float,
    seed: int,
    n_states: int,
    initial_state: int,
    ncas: int,
    nelecas: int,
    thermostat: str = "none",
    friction_per_fs: float = 0.1,
) -> dict[str, Any]:
    """Bounded single-trajectory FSSH with SA-CASSCF energies/gradients/NACs (gas phase)."""
    import time as _time
    import numpy as np

    t0 = _time.perf_counter()
    masses_me = np.asarray(masses_amu, dtype=float) * _AMU_TO_ME
    dt_au = float(timestep_fs) / _AUTIME_FS
    rng = np.random.default_rng(int(seed))
    natm = len(symbols)
    pos = np.asarray(coords0_ang, dtype=float) * _BOHR_PER_ANGSTROM

    def kinetic_energy(v: Any) -> float:
        return 0.5 * float(np.sum(masses_me[:, None] * v * v))

    def temperature_from_ke(ke: float) -> float:
        dof = 3 * natm
        return float(2.0 * ke / (dof * _KB_HARTREE_PER_K))

    def props(coords_ang: Any) -> dict[str, Any]:
        return _sa_casscf_properties(
            coords_ang, symbols=symbols, basis=basis, charge=charge,
            ncas=ncas, nelecas=nelecas, n_states=n_states,
        )

    if temperature_k > 0.0:
        sigma = np.sqrt(_KB_HARTREE_PER_K * float(temperature_k) / masses_me)[:, None]
        vel = rng.normal(0.0, 1.0, size=(natm, 3)) * sigma
        com_v = np.sum(masses_me[:, None] * vel, axis=0) / float(np.sum(masses_me))
        vel = vel - com_v[None, :]
    else:
        vel = np.zeros((natm, 3), dtype=float)
    c = np.zeros(int(n_states), dtype=complex)
    c[int(initial_state)] = 1.0
    active = int(initial_state)
    hop_events: list[dict[str, Any]] = []
    trajectory: list[dict[str, Any]] = []
    try:
        props_old = props(pos / _BOHR_PER_ANGSTROM)
        e_old = props_old["energies"]
        g_old = props_old["gradients"]
        nac_old = props_old["nac"]
        ke0 = kinetic_energy(vel)
        e_active0 = float(e_old[active])
        total0 = e_active0 + ke0
        trajectory.append({
            "step": 0, "time_fs": 0.0,
            "positions_angstrom": [[round(float(x), 8) for x in row] for row in (pos / _BOHR_PER_ANGSTROM)],
            "potential_energy_hartree": e_active0,
            "kinetic_energy_hartree": float(ke0),
            "total_energy_hartree": float(total0),
            "temperature_kelvin": temperature_from_ke(ke0),
            "max_force_hartree_per_bohr": float(np.max(np.abs(g_old[active]))),
            "max_displacement_angstrom": 0.0,
            "active_state": int(active),
            "state_energies_hartree": [float(x) for x in e_old],
            "state_spin_squared": [float(x) for x in props_old["spin_squared"]],
            "populations": [float(abs(x) ** 2) for x in c],
            "hop_probabilities": {},
            "hop": None,
        })
        for step in range(1, int(steps) + 1):
            prev_pos = pos.copy()
            f_old = -g_old[active]
            v_half = vel + 0.5 * float(dt_au) * f_old / masses_me[:, None]
            pos = pos + float(dt_au) * v_half
            coords_ang = pos / _BOHR_PER_ANGSTROM
            props_new = props(coords_ang)
            e_new = props_new["energies"]
            g_new = props_new["gradients"]
            nac_new = props_new["nac"]
            # Velocity Verlet final kick on the pre-hop active surface.
            v_new_pre = v_half + 0.5 * float(dt_au) * (-g_new[active] / masses_me[:, None])
            d_old_mat = _coupling_matrix(vel, nac_old, n_states)
            d_new_mat = _coupling_matrix(v_new_pre, nac_new, n_states)
            c_new = _electronic_propagate(
                c, e0=e_old, e1=e_new, d0=d_old_mat, d1=d_new_mat, dt_au=float(dt_au), n_substeps=4,
            )
            # Hop probabilities from the electronic flux using midpoint coupling/velocity.
            d_mid_mat = 0.5 * (d_old_mat + d_new_mat)
            probs = _fssh_hop_probabilities(active, c_new, d_mid_mat, float(dt_au))
            hop_decision: dict[str, Any] | None = None
            if probs:
                draw = float(rng.random())
                chosen_state, v_after_hop, hop_decision = _fssh_attempt_hop(
                    active=active, probabilities=probs, draw=draw, step=int(step),
                    energies=e_new, velocity_new_pre=v_new_pre,
                    nac_new=nac_new, masses_me=masses_me,
                )
                if hop_decision is not None:
                    if hop_decision.get("accepted"):
                        active = int(chosen_state)
                        v_new_pre = v_after_hop
                    hop_events.append(hop_decision)
            if thermostat == "langevin":
                v_new_pre = _langevin_velocity_update(
                    v_new_pre, masses_me, temperature_k=float(temperature_k),
                    friction_per_fs=float(friction_per_fs), timestep_fs=float(timestep_fs), rng=rng,
                )
            vel = v_new_pre
            c = c_new
            ke = kinetic_energy(vel)
            e_active = float(e_new[active])
            total = e_active + ke
            disp = float(np.max(np.linalg.norm(pos - prev_pos, axis=1)) / _BOHR_PER_ANGSTROM)
            trajectory.append({
                "step": int(step), "time_fs": float(step * timestep_fs),
                "positions_angstrom": [[round(float(x), 8) for x in row] for row in coords_ang],
                "potential_energy_hartree": e_active,
                "kinetic_energy_hartree": float(ke),
                "total_energy_hartree": float(total),
                "temperature_kelvin": temperature_from_ke(ke),
                "max_force_hartree_per_bohr": float(np.max(np.abs(g_new[active]))),
                "max_displacement_angstrom": disp,
                "active_state": int(active),
                "state_energies_hartree": [float(x) for x in e_new],
                "state_spin_squared": [float(x) for x in props_new["spin_squared"]],
                "populations": [float(abs(x) ** 2) for x in c],
                "hop_probabilities": {str(k): float(v) for k, v in probs.items()},
                "hop": hop_decision,
            })
            props_old = props_new
            e_old = e_new
            g_old = g_new
            nac_old = nac_new
        final = trajectory[-1]
        drift = float(final["total_energy_hartree"] - total0)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_aimd",
                "error": f"surface-hopping AIMD failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    active_hops = [h for h in hop_events if h.get("accepted")]
    out: dict[str, Any] = {
        "success": True,
        "kind": "chemistry_aimd",
        "result_version": "experiment-result-v1",
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": 0,
        "n_atoms": len(symbols),
        "symbols": symbols,
        "masses_amu": [round(float(x), 8) for x in masses_amu],
        "environment_model": "gas_phase",
        "solvent": None,
        "solvent_eps": None,
        "electronic_state": 0,
        "excitation_method": None,
        "method": (
            f"Surface-hopping nonadiabatic {'Langevin' if thermostat == 'langevin' else 'NVE'} AIMD "
            f"(FSSH, SA-CASSCF({n_states} states, CAS({nelecas},{ncas})), midpoint unitary electronic propagator, "
            f"velocity Verlet{', Langevin thermostat' if thermostat == 'langevin' else ''}; {basis}, gas phase)"
        ),
        "integrator": "velocity_verlet_fssh_sa_casscf",
        "surface_hopping": True,
        "thermostat": thermostat,
        "friction_per_fs": float(friction_per_fs),
        "n_states": int(n_states),
        "initial_state": int(initial_state),
        "final_active_state": int(final["active_state"]),
        "state_spin_squared_initial": [float(x) for x in trajectory[0]["state_spin_squared"]],
        "state_spin_squared_final": [float(x) for x in final["state_spin_squared"]],
        "spin_penalty_shift": 0.5,
        "spin_target_s_squared": 0.0,
        "active_space": {"ncas": int(ncas), "nelecas": int(nelecas), "full_space": False},
        "timestep_fs": float(timestep_fs),
        "steps": int(steps),
        "temperature_target_kelvin": float(temperature_k),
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
        "hop_events": hop_events,
        "accepted_hop_count": len(active_hops),
        "frustrated_hop_count": len([h for h in hop_events if not h.get("accepted")]),
        "state_populations_final": [float(x) for x in final["populations"]],
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "surface_hopping_sa_casscf_fssh",
        "limitations": (
            "Bounded gas-phase FSSH nonadiabatic NVE AIMD on 2-3 atoms with explicit SA-CASSCF active space "
            f"(ncas<={ncas}, determinant dim<= {_MAX_SURFACE_HOPPING_CAS_DIM}); closed-shell singlet spin-penalty "
            "restricted SA-CASSCF state energies with S^2 verification, analytic state gradients and PySCF "
            "derivative-coupling vectors with electron translation factors, unitary midpoint-exponential electronic "
            "propagator (4 substeps), Tully fewest-switches "
            "hop probabilities and velocity rescaling along the derivative coupling to conserve energy. Single "
            "stochastic trajectory with deterministic seed, not an ensemble or state-resolved experiment; no "
            "PCM solvent, nuclear quantum/SQD sampling, or hardware/QPU claim; state ordering may change "
            "near crossings and excited-state SA-CASSCF gradients are limited to the chosen active space."
            + (" Langevin thermostat couples nuclear velocities to a stochastic bath at the target temperature "
               "(COM drift removed); mechanical total energy is not conserved by design."
               if thermostat == "langevin" else " NVE integration has no thermostat.")
        ),
        "execution_time_ms": (_time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }
    if thermostat == "langevin":
        out["evidence_class"] = "surface_hopping_sa_casscf_fssh_langevin"
    return out


def _run_surface_hopping_aimd(
    *,
    norm: dict[str, Any],
    atom: str,
    symbols: list[str],
    masses_amu: Any,
    coords0_ang: Any,
    basis: str,
    charge: int,
    steps: int,
    timestep_fs: float,
    temperature_k: float,
    seed: int,
    n_states: int,
    initial_state: int,
    ncas: int,
    nelecas: int,
    n_trajectories: int = 1,
    thermostat: str = "none",
    friction_per_fs: float = 0.1,
    store: Any | None = None,
) -> dict[str, Any]:
    """Run one or an ensemble of bounded FSSH trajectories and attach provenance once."""
    import numpy as np

    common = dict(
        norm=norm, atom=atom, symbols=symbols, masses_amu=masses_amu,
        coords0_ang=coords0_ang, basis=basis, charge=charge, steps=steps,
        timestep_fs=timestep_fs, temperature_k=temperature_k, n_states=n_states,
        initial_state=initial_state, ncas=ncas, nelecas=nelecas,
        thermostat=thermostat, friction_per_fs=float(friction_per_fs),
    )
    if int(n_trajectories) == 1:
        out = _run_single_surface_hopping_aimd(**common, seed=int(seed))
        if not out.get("success"):
            return out
        payload = {
            "n_atoms": len(symbols), "integrator": out["integrator"],
            "surface_hopping": True, "thermostat": thermostat,
            "friction_per_fs": float(friction_per_fs), "n_states": int(n_states),
            "initial_state": int(initial_state), "final_active_state": int(out["final_active_state"]),
            "active_space": out["active_space"],
            "spin_penalty_shift": out["spin_penalty_shift"],
            "state_spin_squared_initial": out["state_spin_squared_initial"],
            "state_spin_squared_final": out["state_spin_squared_final"],
            "timestep_fs": float(timestep_fs), "steps": int(steps),
            "temperature_target_kelvin": float(temperature_k), "seed": int(seed),
            "initial_geometry_angstrom": out["initial_geometry_angstrom"],
            "final_geometry_angstrom": out["final_geometry_angstrom"],
            "total_energy_initial_hartree": float(out["total_energy_initial_hartree"]),
            "total_energy_final_hartree": float(out["total_energy_final_hartree"]),
            "total_energy_drift_mha": float(out["total_energy_drift_mha"]),
            "hop_events": out["hop_events"],
            "state_populations_final": out["state_populations_final"],
        }
        try:
            return attach_provenance(out, norm, store=store, payloads={"aimd_summary": payload})
        except Exception as exc:  # noqa: BLE001
            return {"success": False, "kind": "chemistry_aimd",
                    "error": f"provenance/artifact store failed: {exc}",
                    "error_code": getattr(exc, "code", "internal")}

    # Deterministic independent trajectory seeds: trajectory 0 uses the base seed
    # for single-trajectory continuity; subsequent seeds are spawned deterministically.
    base_seed = int(seed)
    seeds = [base_seed]
    for idx in range(1, int(n_trajectories)):
        ss = np.random.SeedSequence([base_seed & 0xFFFFFFFF, int(idx)])
        seeds.append(int(ss.generate_state(1, dtype=np.uint32)[0]))
    if len(set(seeds)) != len(seeds):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "derived ensemble trajectory seeds collided; choose another base seed",
                "error_code": "invalid_problem"}

    raw_trajectories: list[dict[str, Any]] = []
    for idx, tseed in enumerate(seeds):
        res = _run_single_surface_hopping_aimd(**common, seed=int(tseed))
        if not res.get("success"):
            return {
                **res,
                "ensemble_trajectory_index": int(idx),
                "ensemble_trajectory_seed": int(tseed),
            }
        res["trajectory_index"] = int(idx)
        res["trajectory_seed"] = int(tseed)
        raw_trajectories.append(res)

    first = raw_trajectories[0]
    pops = np.asarray([t["state_populations_final"] for t in raw_trajectories], dtype=float)
    pops_mean = pops.mean(axis=0)
    pops_std = pops.std(axis=0)
    drifts_mha = np.asarray([t["total_energy_drift_mha"] for t in raw_trajectories], dtype=float)
    active_states = [int(t["final_active_state"]) for t in raw_trajectories]
    counts = {str(s): int(active_states.count(s)) for s in range(int(n_states))}
    total_hops = [
        {"trajectory_index": int(t["trajectory_index"]), "trajectory_seed": int(t["trajectory_seed"]), **h}
        for t in raw_trajectories for h in t["hop_events"]
    ]
    accepted_total = int(sum(int(t["accepted_hop_count"]) for t in raw_trajectories))
    frustrated_total = int(sum(int(t["frustrated_hop_count"]) for t in raw_trajectories))
    summary = {
        "n_trajectories": int(n_trajectories),
        "trajectory_seeds": [int(x) for x in seeds],
        "state_populations_mean": [float(x) for x in pops_mean],
        "state_populations_std": [float(x) for x in pops_std],
        "final_active_state_counts": counts,
        "accepted_hop_count_total": accepted_total,
        "frustrated_hop_count_total": frustrated_total,
        "total_energy_drift_mha_mean": float(np.mean(drifts_mha)),
        "total_energy_drift_mha_max_abs": float(np.max(np.abs(drifts_mha))),
        "temperature_initial_kelvin_mean": float(np.mean([t["temperature_initial_kelvin"] for t in raw_trajectories])),
        "temperature_final_kelvin_mean": float(np.mean([t["temperature_final_kelvin"] for t in raw_trajectories])),
        "thermostat": thermostat, "friction_per_fs": float(friction_per_fs),
        "all_trajectories_succeeded": True,
    }
    trajectory_summaries = [
        {
            "trajectory_index": int(t["trajectory_index"]),
            "trajectory_seed": int(t["trajectory_seed"]),
            "final_active_state": int(t["final_active_state"]),
            "state_populations_final": [float(x) for x in t["state_populations_final"]],
            "total_energy_drift_mha": float(t["total_energy_drift_mha"]),
            "accepted_hop_count": int(t["accepted_hop_count"]),
            "frustrated_hop_count": int(t["frustrated_hop_count"]),
            "final_geometry_angstrom": t["final_geometry_angstrom"],
        }
        for t in raw_trajectories
    ]
    out: dict[str, Any] = {
        "success": True,
        "kind": "chemistry_aimd",
        "result_version": "experiment-result-v1",
        "molecule": first["molecule"],
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": 0,
        "n_atoms": len(symbols),
        "symbols": symbols,
        "masses_amu": [round(float(x), 8) for x in masses_amu],
        "environment_model": "gas_phase",
        "solvent": None,
        "solvent_eps": None,
        "electronic_state": 0,
        "excitation_method": None,
        "method": (
            f"Surface-hopping nonadiabatic {'Langevin' if thermostat == 'langevin' else 'NVE'} AIMD ensemble "
            f"({int(n_trajectories)} independent deterministic FSSH trajectories, SA-CASSCF({n_states} states, "
            f"CAS({nelecas},{ncas})), midpoint unitary electronic propagator, velocity Verlet"
            f"{', Langevin thermostat' if thermostat == 'langevin' else ''}; {basis}, gas phase)"
        ),
        "integrator": first["integrator"],
        "surface_hopping": True,
        "thermostat": thermostat,
        "friction_per_fs": float(friction_per_fs),
        "n_states": int(n_states),
        "initial_state": int(initial_state),
        "n_trajectories": int(n_trajectories),
        "trajectory_seeds": [int(x) for x in seeds],
        "final_active_state": None,
        "final_active_state_counts": counts,
        "state_spin_squared_initial": first["state_spin_squared_initial"],
        "state_spin_squared_final": first["state_spin_squared_final"],
        "spin_penalty_shift": first["spin_penalty_shift"],
        "spin_target_s_squared": first["spin_target_s_squared"],
        "active_space": first["active_space"],
        "timestep_fs": float(timestep_fs),
        "steps": int(steps),
        "temperature_target_kelvin": float(temperature_k),
        "seed": base_seed,
        "initial_geometry_angstrom": first["initial_geometry_angstrom"],
        "final_geometry_angstrom": None,
        "final_geometries_angstrom": [t["final_geometry_angstrom"] for t in raw_trajectories],
        "total_energy_initial_hartree": float(np.mean([t["total_energy_initial_hartree"] for t in raw_trajectories])),
        "total_energy_final_hartree": float(np.mean([t["total_energy_final_hartree"] for t in raw_trajectories])),
        "total_energy_drift_hartree": float(np.mean(drifts_mha)) / 1000.0,
        "total_energy_drift_mha": float(np.mean(drifts_mha)),
        "total_energy_drift_mha_max_abs": float(np.max(np.abs(drifts_mha))),
        "drift_aggregation": "mean; see ensemble.total_energy_drift_mha_max_abs for worst trajectory",
        "temperature_initial_kelvin": summary["temperature_initial_kelvin_mean"],
        "temperature_final_kelvin": summary["temperature_final_kelvin_mean"],
        "max_force_hartree_per_bohr": float(max(t["max_force_hartree_per_bohr"] for t in raw_trajectories)),
        "max_displacement_angstrom": float(max(t["max_displacement_angstrom"] for t in raw_trajectories)),
        "trajectory": None,
        "trajectories": raw_trajectories,
        "hop_events": total_hops,
        "accepted_hop_count": accepted_total,
        "frustrated_hop_count": frustrated_total,
        "state_populations_final": [float(x) for x in pops_mean],
        "state_populations_final_std": [float(x) for x in pops_std],
        "ensemble": summary,
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "surface_hopping_sa_casscf_fssh_ensemble",
        "limitations": (
            "Bounded gas-phase FSSH nonadiabatic NVE AIMD ensemble on 2-3 atoms with explicit SA-CASSCF "
            f"active space (ncas<={ncas}, determinant dim<= {_MAX_SURFACE_HOPPING_CAS_DIM}); each trajectory "
            "uses closed-shell singlet spin-penalty restricted SA-CASSCF state energies with S^2 verification, "
            "analytic state gradients and PySCF derivative-coupling vectors with electron translations factors, "
            "unitary midpoint-exponential electronic propagation (4 substeps), Tully fewest-switches hop "
            "probabilities and energy-conserving velocity rescaling. Independent deterministic trajectory seeds "
            "are derived from the base seed; population means/stds and active-state counts are empirical "
            "finite-ensemble estimates (<=8 trajectories), not converged ensemble averages or state-resolved "
            "experiments. No PCM solvent, nuclear quantum/SQD sampling, or hardware/QPU claim; state ordering "
            "may change near crossings and each trajectory's active space is fixed."
            + (" Langevin thermostat couples nuclear velocities to a stochastic bath at the target temperature "
               "(COM drift removed); mechanical total energy is not conserved by design."
               if thermostat == "langevin" else " NVE integration has no thermostat.")
        ),
        "execution_time_ms": float(sum(t["execution_time_ms"] for t in raw_trajectories)),
        "error_message": "",
    }
    if thermostat == "langevin":
        out["evidence_class"] = "surface_hopping_sa_casscf_fssh_ensemble_langevin"
    try:
        return attach_provenance(
            out, norm, store=store,
            payloads={"aimd_summary": {
                "n_atoms": len(symbols), "integrator": out["integrator"],
                "surface_hopping": True, "ensemble": True,
                "thermostat": thermostat, "friction_per_fs": float(friction_per_fs),
                "n_trajectories": int(n_trajectories), "n_states": int(n_states),
                "initial_state": int(initial_state), "active_space": out["active_space"],
                "spin_penalty_shift": out["spin_penalty_shift"],
                "timestep_fs": float(timestep_fs), "steps": int(steps),
                "temperature_target_kelvin": float(temperature_k), "seed": base_seed,
                "trajectory_seeds": [int(x) for x in seeds],
                "ensemble_summary": summary,
                "trajectory_summaries": trajectory_summaries,
                "hop_events": total_hops,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_aimd",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


def run_aimd(
    spec: dict[str, Any],
    *,
    steps: int = 4,
    timestep_fs: float = 0.25,
    temperature_k: float = 300.0,
    seed: int = 7,
    electronic_state: int = 0,
    excitation_method: str = "tda",
    surface_hopping: bool = False,
    n_states: int = 2,
    initial_state: int = 0,
    n_trajectories: int = 1,
    thermostat: str = "none",
    friction_per_fs: float = 0.1,
    ncas: int | None = None,
    nelecas: int | None = None,
    store: Any | None = None,
) -> dict[str, Any]:
    """Bounded Born-Oppenheimer NVE AIMD using analytic RHF/ROHF/TDA/TDHF/SA-CASSCF gradients.

    Velocity-Verlet integration in atomic units over 2-3 atoms. Ground-state
    trajectories use RHF/ROHF gradients and support gas phase or IEF-PCM
    reaction-field solvation from the shared solvent allowlist. Closed-shell
    excited-state trajectories select TDA or TDHF root 1..4 and use analytic
    excited-state gradients (gas phase only; PySCF PCM-TDDFT gradients are
    unavailable). Initial velocities are Maxwell-Boltzmann samples (deterministic
    seed, COM removed); each step runs a converged electronic structure solve and
    analytic nuclear gradient. Adiabatic only by default: no nonadiabatic
    hopping/coupling, no thermostat, no nuclear quantum sampling, and no
    auto-relaxation. `surface_hopping=True` enables bounded gas-phase FSSH with
    state-averaged CASSCF energies/gradients/derivative couplings (2-3 states,
    closed-shell, 2-3 atoms, explicit CAS active space) and energy-conserving
    velocity rescaling along derivative couplings.
    """
    import time as _time
    t0 = _time.perf_counter()
    if not isinstance(spec, dict):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "AIMD spec must be a JSON object", "error_code": "invalid_problem"}
    if not isinstance(surface_hopping, bool):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "surface_hopping must be a boolean", "error_code": "invalid_problem"}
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
    temp_cap = _MAX_SURFACE_HOPPING_TEMPERATURE_K if surface_hopping else 1000.0
    if not math.isfinite(temp_k) or temp_k < 0.0 or temp_k > temp_cap:
        return {"success": False, "kind": "chemistry_aimd",
                "error": f"temperature_k must be in [0,{temp_cap:g}]", "error_code": "invalid_problem"}
    if isinstance(seed, bool) or not isinstance(seed, int):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "seed must be an integer", "error_code": "invalid_problem"}
    if isinstance(n_trajectories, bool) or not isinstance(n_trajectories, int) \
            or not (1 <= n_trajectories <= _MAX_FSSH_ENSEMBLE_TRAJECTORIES):
        return {"success": False, "kind": "chemistry_aimd",
                "error": f"n_trajectories must be an integer in [1,{_MAX_FSSH_ENSEMBLE_TRAJECTORIES}]",
                "error_code": "invalid_problem"}
    if n_trajectories > 1 and not surface_hopping:
        return {"success": False, "kind": "chemistry_aimd",
                "error": "multi-trajectory ensembles currently require surface_hopping=True",
                "error_code": "unsupported_input"}
    if not isinstance(thermostat, str):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "thermostat must be 'none' or 'langevin'", "error_code": "invalid_problem"}
    thermostat_norm = thermostat.strip().lower()
    if thermostat_norm not in ("none", "langevin"):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "thermostat must be none or langevin", "error_code": "invalid_problem"}
    try:
        if isinstance(friction_per_fs, bool):
            raise TypeError("bool")
        friction_f = float(friction_per_fs)
    except (TypeError, ValueError):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "friction_per_fs must be numeric", "error_code": "invalid_problem"}
    if not math.isfinite(friction_f) or friction_f < 1e-4 or friction_f > 10.0:
        return {"success": False, "kind": "chemistry_aimd",
                "error": "friction_per_fs must be in [1e-4,10]", "error_code": "invalid_problem"}
    if isinstance(electronic_state, bool) or not isinstance(electronic_state, int) \
            or electronic_state < 0 or electronic_state > _MAX_AIMD_EXCITED_STATE:
        return {"success": False, "kind": "chemistry_aimd",
                "error": f"electronic_state must be an integer in [0,{_MAX_AIMD_EXCITED_STATE}]",
                "error_code": "invalid_problem"}
    method_norm = str(excitation_method or "tda").strip().lower()
    if method_norm not in ("tda", "tdhf"):
        return {"success": False, "kind": "chemistry_aimd",
                "error": "excitation_method must be tda or tdhf", "error_code": "invalid_problem"}
    if surface_hopping:
        if electronic_state != 0 or method_norm != "tda":
            return {"success": False, "kind": "chemistry_aimd",
                    "error": "surface_hopping uses initial_state (0-based); leave electronic_state=0 and excitation_method='tda'",
                    "error_code": "invalid_problem"}
        if spin != 0:
            return {"success": False, "kind": "chemistry_aimd",
                    "error": "surface-hopping AIMD supports closed-shell spin=0 only",
                    "error_code": "unsupported_input"}
        if solvent is not None:
            return {"success": False, "kind": "chemistry_aimd",
                    "error": "surface-hopping AIMD is gas-phase only; PCM SA-CASSCF gradients/NACs are not implemented",
                    "error_code": "unsupported_input"}
        if isinstance(n_states, bool) or not isinstance(n_states, int) or not (2 <= n_states <= _MAX_SURFACE_HOPPING_STATES):
            return {"success": False, "kind": "chemistry_aimd",
                    "error": f"n_states must be an integer in [2,{_MAX_SURFACE_HOPPING_STATES}]",
                    "error_code": "invalid_problem"}
        if isinstance(initial_state, bool) or not isinstance(initial_state, int) or not (0 <= initial_state < n_states):
            return {"success": False, "kind": "chemistry_aimd",
                    "error": "initial_state must be an integer in [0,n_states-1]",
                    "error_code": "invalid_problem"}
        active_space = norm["method"].get("active_space") if isinstance(norm["method"].get("active_space"), dict) else {}
        ncas_raw = ncas if ncas is not None else active_space.get("ncas")
        nelecas_raw = nelecas if nelecas is not None else active_space.get("nelecas")
        if isinstance(ncas_raw, bool) or not isinstance(ncas_raw, int) or isinstance(nelecas_raw, bool) or not isinstance(nelecas_raw, int):
            return {"success": False, "kind": "chemistry_aimd",
                    "error": "surface_hopping requires explicit integer ncas and nelecas (via active_space or arguments)",
                    "error_code": "invalid_problem"}
        if not (2 <= ncas_raw <= 4) or nelecas_raw < 2 or nelecas_raw > 2 * ncas_raw or nelecas_raw % 2 != 0:
            return {"success": False, "kind": "chemistry_aimd",
                    "error": "surface_hopping requires 2<=ncas<=4 and even nelecas in [2,2*ncas]",
                    "error_code": "unsupported_active_space"}
        cas_dim = math.comb(int(ncas_raw), int(nelecas_raw) // 2) ** 2
        if cas_dim > _MAX_SURFACE_HOPPING_CAS_DIM:
            return {"success": False, "kind": "chemistry_aimd",
                    "error": f"surface_hopping CAS determinant dimension {cas_dim} exceeds cap {_MAX_SURFACE_HOPPING_CAS_DIM}",
                    "error_code": "unsupported_active_space"}
        ncas_use = int(ncas_raw)
        nelecas_use = int(nelecas_raw)
    else:
        ncas_use = 0
        nelecas_use = 0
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

    if surface_hopping:
        return _run_surface_hopping_aimd(
            norm=norm, atom=atom, symbols=symbols, masses_amu=masses_amu,
            coords0_ang=coords0_ang, basis=basis, charge=charge,
            steps=int(steps), timestep_fs=float(dt_fs), temperature_k=float(temp_k),
            seed=int(seed), n_states=int(n_states), initial_state=int(initial_state),
            ncas=int(ncas_use), nelecas=int(nelecas_use),
            n_trajectories=int(n_trajectories),
            thermostat=thermostat_norm, friction_per_fs=friction_f, store=store,
        )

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
            if thermostat_norm == "langevin":
                vel = _langevin_velocity_update(
                    vel, masses_me, temperature_k=temp_k,
                    friction_per_fs=friction_f, timestep_fs=dt_fs, rng=rng,
                )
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
                f"Adiabatic excited-state Born-Oppenheimer {'Langevin' if thermostat_norm == 'langevin' else 'NVE'} AIMD "
                f"({method_norm.upper()} root {int(electronic_state)}, RHF analytic excited-state gradients, "
                f"velocity Verlet{', Langevin thermostat' if thermostat_norm == 'langevin' else ''}, {basis}, gas phase)"
                if electronic_state > 0 else
                f"Born-Oppenheimer {'Langevin' if thermostat_norm == 'langevin' else 'NVE'} AIMD "
                f"(RHF/ROHF analytic gradients, velocity Verlet{', Langevin thermostat' if thermostat_norm == 'langevin' else ''}, {basis}"
                + (f", IEF-PCM {solvent['name']} eps={float(solvent['eps']):g})" if solvent else ", gas phase)")
            )
        ),
        "integrator": "velocity_verlet_nve",
        "thermostat": thermostat_norm,
        "friction_per_fs": float(friction_f),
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
            (f"born_oppenheimer_aimd_{method_norm}_state_{int(electronic_state)}"
             if electronic_state > 0 else "born_oppenheimer_aimd_rhf_gradients")
            + ("_langevin" if thermostat_norm == "langevin" else "")
        ),
        "limitations": (
            "Bounded Born-Oppenheimer NVE AIMD (2-3 atoms, <=16 steps) with classical "
            "Maxwell-Boltzmann initial velocities and analytic nuclear gradients; no thermostat "
            "unless thermostat='langevin' is explicitly requested, and no nuclear quantum/SQD "
            "sampling or auto-relaxation. "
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
            + ("Langevin thermostat updates velocities by an exact Ornstein-Uhlenbeck step at the target "
               "temperature (COM drift removed); mechanical total energy is not conserved and the reported "
               "energy drift reflects bath exchange. " if thermostat_norm == "langevin" else "")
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
                "thermostat": thermostat_norm, "friction_per_fs": float(friction_f),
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
