"""Offline active-space Quantum Subspace Expansion (QSE) excited-state tool.

Bounded exact active-space determinant implementation:
  * Build the exact CASCI Hamiltonian matrix in the fixed (n_alpha, n_beta)
    determinant basis (ncas <= 4, determinant dim <= 64).
  * Compute the exact active-space ground state vector.
  * Generate a deterministic excitation operator expansion basis
    ``{I, singles, doubles}`` (spin-conserving within alpha/beta blocks) and
    apply it to the ground state: ``|phi_i> = E_i |psi_0>``.
  * Solve the generalized eigenvalue problem ``H c = E S c`` with overlap
    cutoff ``s_min`` and return the lowest roots, alongside the exact CASCI
    spectrum and per-root errors.

This is an offline classical emulation of QSE matrix elements (no shot noise,
no hardware). It is useful for validating expansion-basis coverage and
multi-root excited-state claims; ``measured``/``hardware``/``claimable`` are
false and provenance is attached.
"""

from __future__ import annotations

import itertools
import math
from typing import Any

import numpy as np

from .geometry import atom_from_problem
from .problem import ProblemValidationError, normalize_problem, require_supported_problem
from .provenance import attach_provenance


def _basis_determinants(ncas: int, n_alpha: int, n_beta: int) -> list[int]:
    """Combined bitmask determinants (alpha low ncas bits, beta high ncas bits)."""
    alpha_states = []
    for comb in itertools.combinations(range(ncas), n_alpha):
        m = 0
        for i in comb:
            m |= 1 << i
        alpha_states.append(m)
    beta_states = []
    for comb in itertools.combinations(range(ncas), n_beta):
        m = 0
        for j in comb:
            m |= 1 << (ncas + j)
        beta_states.append(m)
    return sorted(a | b for a in alpha_states for b in beta_states)


def _apply_excitation(state: int, ann: tuple[int, ...], cre: tuple[int, ...], nspin: int) -> tuple[int, int]:
    """Apply ``prod a†_p a_q`` to one determinant bitmask. Returns (new_state, sign)."""
    cur = state
    sign = 1.0
    # Annihilate in descending canonical order.
    for q in sorted(ann, reverse=True):
        if not ((cur >> q) & 1):
            return 0, 0.0
        if (cur & ((1 << q) - 1)).bit_count() & 1:
            sign = -sign
        cur ^= 1 << q
    # Create in ascending canonical order.
    for p in sorted(cre):
        if (cur >> p) & 1:
            return 0, 0.0
        if (cur & ((1 << p) - 1)).bit_count() & 1:
            sign = -sign
        cur |= 1 << p
    return cur, sign


def _operator_generators(ncas: int, spin: int, max_operators: int) -> list[dict[str, Any]]:
    """Deterministic spin-conserving excitation generators in combined indexing."""
    nspin = 2 * ncas
    n_alpha = (int(spin) + 0) // 2  # caller supplies exact sector; generators stay sector-agnostic
    ops: list[dict[str, Any]] = [{"label": "identity", "ann": (), "cre": (),
                                  "order": 0, "kind": "identity"}]
    singles: list[dict[str, Any]] = []
    for spin_block in (0, 1):
        off = spin_block * ncas
        for i in range(ncas):
            for a in range(ncas):
                if i == a:
                    continue
                singles.append({
                    "label": f"single({'beta' if spin_block else 'alpha'},{i}->{a})",
                    "ann": (off + i,), "cre": (off + a,), "order": 1, "kind": "single",
                })
    doubles: list[dict[str, Any]] = []
    # same-spin doubles
    for spin_block in (0, 1):
        off = spin_block * ncas
        for i, j in itertools.combinations(range(ncas), 2):
            for a, b in itertools.combinations(range(ncas), 2):
                if {i, j} == {a, b}:
                    continue
                doubles.append({
                    "label": f"double({'beta' if spin_block else 'alpha'},{i},{j}->{a},{b})",
                    "ann": (off + i, off + j), "cre": (off + a, off + b),
                    "order": 2, "kind": "double",
                })
    # opposite-spin doubles
    for ia in range(ncas):
        for ja in range(ncas):
            for a in range(ncas):
                for b in range(ncas):
                    if ia == a and ja == b:
                        continue
                    doubles.append({
                        "label": f"double(alpha,{ia}->{a};beta,{ja}->{b})",
                        "ann": (ia, ncas + ja), "cre": (a, ncas + b),
                        "order": 3, "kind": "mixed_double",
                    })
    # Deterministic sort then cap, ensuring operators span common valence swaps.
    singles.sort(key=lambda o: o["label"])
    doubles.sort(key=lambda o: o["label"])
    ops.extend(singles)
    ops.extend(doubles)
    if len(ops) > int(max_operators):
        # Preserve identity + evenly prioritized prefix of singles then doubles.
        ops = ops[:max(1, int(max_operators))]
    return ops


def run_active_space_qse(spec: dict[str, Any], *, max_operators: int = 48,
                         n_roots: int = 4, s_min: float = 1e-8,
                         store: Any | None = None) -> dict[str, Any]:
    """Run exact-determinant offline QSE on a canonical chemistry problem."""
    if not isinstance(spec, dict):
        return {"success": False, "kind": "qse_offline", "error": "QSE spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        norm = require_supported_problem(spec)
        active = norm["method"].get("active_space") or {}
        ncas = active.get("ncas") if active.get("ncas") is not None else spec.get("ncas")
        nelecas = active.get("nelecas") if active.get("nelecas") is not None else spec.get("nelecas")
        if ncas is None or nelecas is None:
            raise ProblemValidationError("unsupported_active_space", "offline QSE requires explicit ncas and nelecas")
        ncas, nelecas = int(ncas), int(nelecas)
        basis = norm["method"]["basis"]
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "qse_offline", "error": str(exc), "error_code": exc.code}
    if ncas < 1 or ncas > 4:
        return {"success": False, "kind": "qse_offline",
                "error": "offline QSE support caps active space at 4 spatial orbitals (det dim <= 64); use ncas<=4",
                "error_code": "unsupported_active_space"}
    if nelecas < 1 or nelecas > 2 * ncas or (nelecas - spin) % 2 != 0 or nelecas < spin:
        return {"success": False, "kind": "qse_offline",
                "error": f"active space nelecas={nelecas} incompatible with spin={spin}",
                "error_code": "unsupported_active_space"}
    if not (1 <= int(n_roots) <= 8):
        return {"success": False, "kind": "qse_offline", "error": "n_roots must be in [1,8]", "error_code": "invalid_problem"}
    if not (2 <= int(max_operators) <= 256):
        return {"success": False, "kind": "qse_offline", "error": "max_operators must be in [2,256]", "error_code": "invalid_problem"}
    if not math.isfinite(float(s_min)) or float(s_min) < 0:
        return {"success": False, "kind": "qse_offline", "error": "s_min must be finite and >= 0", "error_code": "invalid_problem"}
    try:
        from pyscf import ao2mo, gto, mcscf, scf
        from kubona.mitigation.sqd import slater_condon_matrix
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "qse_offline", "error": f"QSE dependencies unavailable: {exc}", "error_code": "unsupported_method"}
    n_alpha = (nelecas + spin) // 2
    n_beta = (nelecas - spin) // 2
    dim = math.comb(ncas, n_alpha) * math.comb(ncas, n_beta)
    if dim < 2 or dim > 64:
        return {"success": False, "kind": "qse_offline",
                "error": f"active-space determinant dimension {dim} outside [2,64]",
                "error_code": "unsupported_active_space"}
    try:
        mol = gto.M(atom=atom, basis=basis, charge=charge, spin=spin, verbose=0)
        mf = scf.RHF(mol) if spin == 0 else scf.ROHF(mol)
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.kernel()
        if not mf.converged:
            return {"success": False, "kind": "qse_offline", "error": "reference SCF did not converge", "error_code": "numerical_error"}
        cas = mcscf.CASCI(mf, ncas, (n_alpha, n_beta))
        e_casci = float(cas.kernel()[0])
        h1, ecore = cas.get_h1eff()
        eri = ao2mo.restore(1, cas.get_h2eff(), ncas)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "qse_offline",
                "error": f"active-space QSE preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    basis_dets = _basis_determinants(ncas, n_alpha, n_beta)
    det_pairs = [(d & ((1 << ncas) - 1), (d >> ncas) & ((1 << ncas) - 1)) for d in basis_dets]
    index = {d: i for i, d in enumerate(basis_dets)}
    try:
        hmat = slater_condon_matrix(det_pairs, h1, eri, float(ecore), ncas)
        exact_evals, exact_evecs = np.linalg.eigh(hmat)
        ground_vec = np.asarray(exact_evecs[:, 0], dtype=float)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "qse_offline",
                "error": f"active-space Hamiltonian construction failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    exact_energies = [float(x) for x in exact_evals[:int(n_roots)]]
    # Build expansion vectors in determinant basis.
    ops = _operator_generators(ncas, spin, int(max_operators))
    nspin = 2 * ncas
    vectors: list[np.ndarray] = []
    used_ops: list[dict[str, Any]] = []
    for op in ops:
        vec = np.zeros(dim, dtype=float)
        ann = tuple(op["ann"])
        cre = tuple(op["cre"])
        if not ann and not cre:
            vec = ground_vec.copy()
        else:
            for col, det in enumerate(basis_dets):
                amp = float(ground_vec[col])
                if abs(amp) < 1e-14:
                    continue
                new_state, sign = _apply_excitation(det, ann, cre, nspin)
                if sign == 0.0:
                    continue
                row = index.get(new_state)
                if row is not None:
                    vec[row] += sign * amp
        vec_norm = float(np.linalg.norm(vec))
        if vec_norm > 1e-10:
            vectors.append(vec)
            used_ops.append({"label": op["label"], "kind": op["kind"],
                             "normalization": vec_norm})
    if len(vectors) < 2:
        return {"success": False, "kind": "qse_offline",
                "error": "QSE expansion basis produced fewer than 2 independent vectors",
                "error_code": "numerical_error"}
    vmat = np.column_stack(vectors)
    h_qse = vmat.T @ hmat @ vmat
    s_qse = vmat.T @ vmat
    try:
        s_evals, s_evecs = np.linalg.eigh(s_qse)
        keep = s_evals > float(s_min)
        if not np.any(keep):
            raise ValueError(f"QSE overlap has no eigenvalues > s_min={s_min}")
        u = s_evecs[:, keep]
        inv_sqrt = np.diag(1.0 / np.sqrt(s_evals[keep]))
        x = u @ inv_sqrt
        heff = x.T @ h_qse @ x
        heff = 0.5 * (heff + heff.T)
        qse_evals = [float(x) for x in np.linalg.eigvalsh(heff)]
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "qse_offline",
                "error": f"QSE generalized eigenproblem failed: {exc}", "error_code": "numerical_error"}
    roots = qse_evals[:int(n_roots)]
    exact_roots = exact_energies[:len(roots)]
    errors_mha = [abs(r - e) * 1000.0 for r, e in zip(roots, exact_roots)]
    out: dict[str, Any] = {
        "success": True,
        "kind": "qse_offline",
        "result_version": "experiment-result-v1",
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": spin,
        "active_space": {"ncas": ncas, "nelecas": nelecas, "full_space": False},
        "method": "Active-space QSE generalized eigenproblem (exact determinant matrix elements, classical emulation)",
        "qse_solver": "exact_determinant_projection",
        "expansion_basis": used_ops,
        "operator_count": len(used_ops),
        "subspace_dim": int(np.sum(s_evals > float(s_min))),
        "s_min": float(s_min),
        "ground_energy": float(roots[0]),
        "excited_energies": [float(x) for x in roots[1:]],
        "energies_hartree": [float(x) for x in roots],
        "exact_energies_hartree": [float(x) for x in exact_roots],
        "root_errors_mha": [float(x) for x in errors_mha],
        "gap_hartree": float(roots[1] - roots[0]) if len(roots) > 1 else None,
        "gap_exact_hartree": float(exact_roots[1] - exact_roots[0]) if len(exact_roots) > 1 else None,
        "casci_ground_energy_hartree": e_casci,
        "energy_exact": e_casci,
        "fci_exact_energy": None,
        "active_space_fci_energy": e_casci,
        "anchor_mode": "casci_active_space",
        "delta_mha": float(errors_mha[0]),
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "offline_active_space_qse",
        "limitations": (
            "Classical this-work emulation of QSE matrix elements in the active-space determinant basis; "
            "ncas<=4 and operator basis capped. Result is exact within the projected expansion subspace "
            "and active-space model; no shot noise, hardware, or full-molecule FCI claim."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    try:
        return attach_provenance(
            out, norm, store=store,
            active_space={"ncas": ncas, "nelecas": nelecas,
                          "selection_method": active.get("selection_method", "manual"),
                          "orbitals": active.get("orbitals", "canonical")},
            payloads={"qse_spectrum": {
                "energies_hartree": out["energies_hartree"],
                "exact_energies_hartree": exact_roots,
                "expansion_basis": used_ops,
                "s_min": float(s_min),
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "qse_offline",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["run_active_space_qse"]
