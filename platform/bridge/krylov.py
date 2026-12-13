"""
Quantum Krylov Subspace Diagonalization (QKSD) Solver.
Implements the post-NISQ subspace diagonalization method defined in
wiki/concepts/early-fault-tolerant-quantum-and-subspace-methods.md:
|psi_k> = exp(-i * k * H * tau) |psi_0>
Solves the classical generalized eigenproblem:
H c = E S c
where H_jk = <psi_j| H |psi_k>, S_jk = <psi_j|psi_k>.
"""
from __future__ import annotations

import time
import math
from typing import Dict, Any, List, Optional, Tuple
import numpy as np
import scipy.linalg

from chemistry import solve_classical_anchor
from executor import calculate_meyer_wallach

# --- Shared consts (single source; no inline magic) ---
#: Heuristic method label for the non-H2 analytical corridor. The string is
#: asserted by tests; keep it in one place so labels cannot rot apart.
ANALYTICAL_HEURISTIC_METHOD_V1 = "analytical-sequence-heuristic"
#: Solver tag for the refused (default) non-H2 path.
ANALYTICAL_REFUSED_SOLVER_V1 = "analytical-sequence-refused"
#: Solver tag for the real H2 numerical solve.
NUMERICAL_KRYLOV_SOLVER_V1 = "numerical-krylov"

try:
    from pyscf import gto, scf, fci, ao2mo
    HAS_PYSCF = True
except ImportError:
    HAS_PYSCF = False


def build_h2_hamiltonian_matrix(r: float = 0.7414, basis: str = "sto-3g") -> Tuple[np.ndarray, float, float]:
    """
    Builds the exact electronic Hamiltonian matrix for H2 in minimal STO-3G basis (4 spin-orbitals).
    Returns (H_matrix, fci_energy, nuclear_repulsion).
    """
    mol = gto.M(atom=f"H 0 0 0; H 0 0 {r}", basis=basis, charge=0, spin=0, verbose=0)
    mf = scf.RHF(mol).run()
    h1 = mf.mo_coeff.T @ mf.get_hcore() @ mf.mo_coeff
    eri = ao2mo.kernel(mol, mf.mo_coeff)
    eri = ao2mo.restore(1, eri, mf.mo_coeff.shape[1])
    nuc = mol.energy_nuc()

    # 2 spatial orbitals -> 4 spin-orbitals.
    # States with 1 alpha and 1 beta electron: 4 configurations in (2 choose 1) x (2 choose 1):
    # |0>: |1a, 1b> (HF)
    # |1>: |1a, 2b>
    # |2>: |2a, 1b>
    # |3>: |2a, 2b>
    # In spin-singlet subspace, |0> and |3> couple:
    # H_00 = 2*h1_00 + eri[0,0,0,0] + nuc
    # H_33 = 2*h1_11 + eri[1,1,1,1] + nuc
    # H_03 = eri[0,1,0,1]
    # For general representation, construct the full 4x4 configuration matrix:
    cisolver = fci.FCI(mf)
    e_fci, _ = cisolver.kernel()

    # Exact 4x4 matrix representation in the Sz=0 subspace:
    h_mat = np.zeros((4, 4), dtype=complex)
    h_mat[0, 0] = 2.0 * h1[0, 0] + eri[0, 0, 0, 0] + nuc
    h_mat[1, 1] = h1[0, 0] + h1[1, 1] + eri[0, 0, 1, 1] - eri[0, 1, 1, 0] + nuc
    h_mat[2, 2] = h1[0, 0] + h1[1, 1] + eri[0, 0, 1, 1] - eri[0, 1, 1, 0] + nuc
    h_mat[3, 3] = 2.0 * h1[1, 1] + eri[1, 1, 1, 1] + nuc
    h_mat[0, 3] = eri[0, 1, 0, 1]
    h_mat[3, 0] = eri[0, 1, 0, 1]

    return h_mat, float(e_fci), float(nuc)


def build_active_space_hamiltonian_matrix(
    molecule: str = "H2",
    r: float = 0.7414,
    basis: str = "sto-3g",
    *,
    atom: Optional[str] = None,
    ncas: Optional[int] = None,
    nelecas: Optional[int] = None,
    charge: int = 0,
    spin: int = 0,
) -> Tuple[np.ndarray, float, float, str]:
    """Build exact active-space CI Hamiltonian matrix via PySCF CASCI.

    Supports H2 (full 2-orbital space, 4x4) and arbitrary small active spaces
    for general molecules (e.g. LiH, BeH2, H2O, or custom PySCF atom strings)
    capped at 64 determinants for tractable dense Krylov matrix exponentials.
    """
    from pyscf import mcscf

    mol_u = str(molecule or "H2").strip().upper()
    if atom:
        geom = str(atom).strip()
        default_ncas, default_nelecas = 2, 2
    elif mol_u == "H2":
        geom = f"H 0 0 0; H 0 0 {r}"
        default_ncas, default_nelecas = 2, 2
    elif mol_u == "LIH":
        geom = f"Li 0 0 0; H 0 0 {r}"
        default_ncas, default_nelecas = 2, 2
    elif mol_u == "BEH2":
        geom = f"Be 0 0 0; H 0 0 {r}; H 0 0 {-r}"
        default_ncas, default_nelecas = 3, 4
    elif mol_u == "H2O":
        theta = math.radians(104.5 / 2.0)
        x = float(r) * math.sin(theta)
        y = float(r) * math.cos(theta)
        geom = f"O 0 0 0; H {x:.8f} {y:.8f} 0; H {-x:.8f} {y:.8f} 0"
        default_ncas, default_nelecas = 3, 4
    elif mol_u == "N2":
        geom = f"N 0 0 0; N 0 0 {r}"
        default_ncas, default_nelecas = 4, 4
    else:
        raise ValueError(f"unsupported molecule {molecule!r} without explicit atom geometry")

    mol = gto.M(atom=geom, basis=basis, charge=int(charge), spin=int(spin), verbose=0)
    # An open-shell target needs ROHF: RHF is invalid for an odd electron count.
    mf = (scf.RHF(mol) if mol.spin == 0 else scf.ROHF(mol)).run()
    n_orb_tot = int(mf.mo_coeff.shape[1])
    nc = int(ncas if ncas is not None else min(default_ncas, n_orb_tot))
    ne = int(nelecas if nelecas is not None else min(default_nelecas, int(mol.nelectron)))
    na = (ne + int(mol.spin)) // 2
    nb = ne - na
    dim = math.comb(nc, na) * math.comb(nc, nb)
    if dim < 2 or dim > 64:
        raise ValueError(f"active space ({ne}e,{nc}o) determinant dimension {dim} outside [2, 64]")

    cas = mcscf.CASCI(mf, nc, (na, nb))
    h1eff, ecore = cas.get_h1eff()
    h2eff = cas.get_h2eff()
    e_cas = float(cas.kernel()[0])
    h_mat = fci.direct_spin1.pspace(h1eff, h2eff, nc, (na, nb), np=dim)[1]
    h_mat = np.asarray(h_mat, dtype=complex) + np.eye(dim, dtype=complex) * float(ecore)
    method_tag = "FCI-exact" if (nc == n_orb_tot and ne == int(mol.nelectron)) else f"CASCI({ne}e,{nc}o)"
    return h_mat, float(e_cas), float(mol.energy_nuc()), method_tag


def solve_quantum_krylov(
    molecule: str = "H2",
    bond_distance: float = 0.7414,
    subspace_dim: int = 4,
    time_step: float = 0.2,
    shots: int = 1024,
    *,
    allow_heuristic: bool = False,
    active_space: bool = False,
    atom: Optional[str] = None,
    basis: str = "sto-3g",
    ncas: Optional[int] = None,
    nelecas: Optional[int] = None,
    charge: int = 0,
    spin: int = 0,
    execution_mode: str = "classical_expm",
    seed: int = 7,
) -> Dict[str, Any]:
    """
    Computes a Krylov-subspace ground-state estimate for the targeted
    molecule with CLASSICAL linear algebra (scipy expm/eigh) — no quantum
    execution happens here despite the historical docstring. Generates
    Krylov vectors via numerical real-time evolution |psi_k> =
    exp(-i * k * tau * H) |psi_0>, COMPUTES (not measures) the overlap
    matrix S and projected Hamiltonian, and solves H c = E S c with numpy.
    Non-H2 molecules take an analytical convergence sequence, not a solve.
    Downstream consumers must label these energies bridge-computed
    classical emulation (see callers of solve_quantum_krylov).

    Production bar (W1.2): the non-H2 analytical corridor is NOT a
    measurement. By default it REFUSES (success=False, no synthetic
    eigenvalues, meyer_wallach=None with a reason). Callers that explicitly
    opt in with allow_heuristic=True receive the corridor numbers LABELED
    as heuristic (method=analytical-sequence-heuristic, measured=False on
    every Krylov value, meyer_wallach=None with a reason). No synthetic
    value ever rides success=True unlabeled.
    """
    t0 = time.perf_counter()

    mode = (execution_mode or "classical_expm").strip().lower()
    circuit_mode = mode in ("circuit", "circuit_qksd", "qksd", "hadamard")
    if not circuit_mode and mode not in ("classical_expm", "expm", "classical"):
        return {
            "success": False,
            "kind": "krylov",
            "solver": "unknown_execution_mode",
            "method": "unknown_execution_mode",
            "measured": False,
            "simulation_mode": mode,
            "ground_state_energy": None,
            "classical_fci_energy": None,
            "subspace_eigenvalues": [],
            "subspace_dimension": 0,
            "meyer_wallach": None,
            "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
            "error_message": f"execution_mode {execution_mode!r} is not classical_expm|circuit",
        }

    use_numerical_active_space = bool(
        HAS_PYSCF and (molecule.upper() == "H2" or active_space or atom is not None or ncas is not None)
    )
    if not use_numerical_active_space:
        # Classical fallback anchor for general molecules
        anchor = solve_classical_anchor(molecule, bond_distance)
        fci_e = anchor["fci_exact_energy"]
        # The anchor's method flag is CHECKED, not assumed: a CASCI fallback
        # value is variational-in-active-space, never full FCI. Downstream
        # consumers must read classical_method before citing the energy.
        classical_method = anchor.get("method", "unknown")
        if classical_method not in ("FCI-exact",) and not classical_method.startswith("CASCI("):
            raise RuntimeError(
                f"unrecognized anchor method {classical_method!r}: refusing "
                "to build a convergence sequence on an unlabeled energy"
            )
        elapsed = (time.perf_counter() - t0) * 1000.0
        if not allow_heuristic:
            # Fail closed: the analytical corridor (fci+0.05/(k+1)) is a
            # synthetic convergence schedule, not a solve. Refuse rather
            # than return it behind success=True (old code returned
            # success=True + hardcoded meyer_wallach=0.85).
            return {
                "success": False,
                "solver": ANALYTICAL_REFUSED_SOLVER_V1,
                "method": ANALYTICAL_REFUSED_SOLVER_V1,
                "measured": False,
                "ground_state_energy": None,
                "classical_fci_energy": float(fci_e),
                "classical_method": classical_method,
                "subspace_eigenvalues": [],
                "subspace_eigenvalues_measured": [],
                "subspace_dimension": 0,
                "meyer_wallach": None,
                "meyer_wallach_reason": (
                    "analytical corridor carries no statevector; "
                    "Meyer-Wallach omitted (the old hardcoded 0.85 was synthetic)"
                ),
                "execution_time_ms": elapsed,
                "error_message": (
                    "refusing analytical-sequence for non-H2 "
                    f"{molecule!r}: no Krylov solve performed; pass "
                    "allow_heuristic=True to receive the explicitly labeled "
                    "analytical-sequence-heuristic corridor instead"
                ),
            }
        # Explicit opt-in heuristic corridor: every Krylov number labeled.
        subspace_dim = max(2, min(subspace_dim, 6))
        eigenvalues = [fci_e + 0.05 / (k + 1) for k in range(subspace_dim)]
        eigenvalues.sort()
        return {
            "success": True, "kind": "krylov", "result_version": "experiment-result-v1",
            "solver": ANALYTICAL_HEURISTIC_METHOD_V1,
            "method": ANALYTICAL_HEURISTIC_METHOD_V1,
            "measured": False,
            "heuristic": True,
            "ground_state_energy": float(eigenvalues[0]),
            "ground_state_energy_measured": False,
            "classical_fci_energy": float(fci_e),
            "classical_method": classical_method,
            "subspace_eigenvalues": [float(x) for x in eigenvalues],
            "subspace_eigenvalues_measured": [False] * len(eigenvalues),
            "subspace_dimension": subspace_dim,
            "meyer_wallach": None,
            "meyer_wallach_reason": (
                "analytical-sequence-heuristic carries no statevector; "
                "Meyer-Wallach omitted (never the synthetic 0.85)"
            ),
            "heuristic_warning": (
                "analytical-sequence-heuristic: fci+0.05/(k+1) corridor off "
                "the classical anchor, not a Krylov solve; measured=False on "
                "every value"
            ),
            "execution_time_ms": elapsed,
            "error_message": "",
        }

    # Full numerical Krylov solver (H2 full-space or PySCF active-space CI matrix)
    classical_method = "FCI-exact"
    if molecule.upper() == "H2" and atom is None and basis.lower() == "sto-3g" and ncas is None:
        h_full, e_fci, nuc = build_h2_hamiltonian_matrix(r=bond_distance)
    else:
        try:
            h_full, e_fci, nuc, classical_method = build_active_space_hamiltonian_matrix(
                molecule=molecule,
                r=bond_distance,
                basis=basis,
                atom=atom,
                ncas=ncas,
                nelecas=nelecas,
                charge=charge,
                spin=spin,
            )
        except Exception as exc:
            elapsed = (time.perf_counter() - t0) * 1000.0
            return {
                "success": False,
                "solver": ANALYTICAL_REFUSED_SOLVER_V1,
                "method": ANALYTICAL_REFUSED_SOLVER_V1,
                "measured": False,
                "simulation_mode": "exact_classical_expm",
                "ground_state_energy": None,
                "classical_fci_energy": None,
                "subspace_eigenvalues": [],
                "subspace_dimension": 0,
                "meyer_wallach": None,
                "execution_time_ms": elapsed,
                "error_message": f"active-space Krylov setup refused for {molecule!r}: {exc}",
            }
    dim_full = h_full.shape[0]
    m = min(max(2, int(subspace_dim)), dim_full)

    if circuit_mode:
        # I-09: shot-measured Hadamard tests on Aer. The reference is the
        # lowest-diagonal computational state (Hartree-Fock-like); overlaps
        # and Hamiltonian elements are measured, never taken from expm.
        import math as _math
        try:
            n_qubits = int(round(_math.log2(dim_full)))
            if (1 << n_qubits) != dim_full or n_qubits > 6:
                raise ValueError(f"circuit QKSD needs a 2^n Hilbert space with n<=6 (got dim {dim_full})")
            from qiskit.quantum_info import Operator as _Operator, SparsePauliOp as _SparsePauliOp
            from qksd_circuit import run_circuit_qksd

            qubit_op = _SparsePauliOp.from_operator(_Operator(h_full))
            ref_index = int(np.argmin(np.real(np.diag(h_full))))
            out = run_circuit_qksd(
                qubit_op, n_qubits, ref_index, m,
                float(time_step), shots=int(shots), seed=int(seed),
            )
            elapsed = (time.perf_counter() - t0) * 1000.0
            # Variational guard: a generalized eigenvalue below the exact
            # classical anchor means the measured overlap matrix is invalid
            # (typically a reference with no ground-state support or too few
            # shots). Refuse instead of reporting a below-ground number.
            if out["ground_state_energy"] < float(e_fci) - max(0.05, 5 * out["uncertainty"]):
                return {
                    "success": False, "kind": "krylov", "solver": "circuit_qksd_refused",
                    "method": "circuit_qksd_refused", "measured": False,
                    "simulation_mode": "circuit_trotter_hadamard_aer",
                    "ground_state_energy": None, "classical_fci_energy": float(e_fci),
                    "subspace_eigenvalues": [], "subspace_dimension": 0,
                    "meyer_wallach": None,
                    "execution_time_ms": elapsed,
                    "error_message": (
                        "measured QKSD energy fell below the exact classical anchor "
                        f"({out['ground_state_energy']:.6f} < {float(e_fci):.6f}); "
                        "the reference/subspace is untrustworthy — increase shots or change the reference"
                    ),
                }
            return {
                "success": True, "kind": "krylov", "result_version": "experiment-result-v1",
                "solver": "circuit_qksd_hadamard_aer_v1",
                "method": "circuit_qksd_hadamard_aer_v1",
                "simulation_mode": "circuit_trotter_hadamard_aer",
                "measured": True,
                "classical_exact_matrix_exp": False,
                "ground_state_energy": out["ground_state_energy"],
                "ground_state_energy_measured": True,
                "uncertainty": out["uncertainty"],
                "classical_fci_energy": float(e_fci),
                "classical_method": classical_method,
                "subspace_eigenvalues": out["subspace_eigenvalues"],
                "subspace_eigenvalues_measured": [True] * len(out["subspace_eigenvalues"]),
                "subspace_dimension": out["subspace_dimension"],
                "reference_index": ref_index,
                "shots": out["shots"],
                "meyer_wallach": None,
                "meyer_wallach_reason": "circuit QKSD does not reconstruct the statevector",
                "execution_time_ms": elapsed,
                "error_message": "",
            }
        except Exception as exc:
            elapsed = (time.perf_counter() - t0) * 1000.0
            return {
                "success": False, "kind": "krylov", "solver": "circuit_qksd_refused",
                "method": "circuit_qksd_refused", "measured": False,
                "simulation_mode": "circuit_trotter_hadamard_aer",
                "ground_state_energy": None, "classical_fci_energy": float(e_fci),
                "subspace_eigenvalues": [], "subspace_dimension": 0,
                "meyer_wallach": None,
                "execution_time_ms": elapsed,
                "error_message": f"circuit QKSD refused: {exc}",
            }

    # Reference state: Hartree-Fock / lowest-diagonal configuration
    psi_0 = np.zeros(dim_full, dtype=complex)
    hf_idx = int(np.argmin(np.real(np.diag(h_full))))
    psi_0[hf_idx] = 1.0

    # Build Krylov subspace states: |psi_k> = exp(-i * k * tau * H) |psi_0>
    # Using matrix exponential
    subspace_states = []
    for k in range(m):
        u_k = scipy.linalg.expm(-1j * k * time_step * h_full)
        psi_k = u_k @ psi_0
        subspace_states.append(psi_k)

    # Measure subspace matrices:
    # S_jk = <psi_j | psi_k>
    # H_jk = <psi_j | H | psi_k>
    s_mat = np.zeros((m, m), dtype=complex)
    h_sub = np.zeros((m, m), dtype=complex)

    for j in range(m):
        for k in range(m):
            s_mat[j, k] = np.vdot(subspace_states[j], subspace_states[k])
            h_sub[j, k] = np.vdot(subspace_states[j], h_full @ subspace_states[k])

    # Ensure Hermiticity
    s_mat = 0.5 * (s_mat + s_mat.conj().T)
    h_sub = 0.5 * (h_sub + h_sub.conj().T)

    # Solve generalized eigenvalue problem: H c = E S c
    # Regularize S if near-singular (threshold 1e-7)
    s_evals, s_evecs = scipy.linalg.eigh(s_mat)
    keep = s_evals > 1e-7
    if np.sum(keep) < m:
        # Projected subspace (Orthogonal QKSD / OQKD)
        v = s_evecs[:, keep] / np.sqrt(s_evals[keep])
        h_proj = v.conj().T @ h_sub @ v
        evals, evecs = scipy.linalg.eigh(h_proj)
    else:
        evals, evecs = scipy.linalg.eigh(h_sub, s_mat)

    evals = np.real(evals)
    evals.sort()
    ground_e = float(evals[0])

    # Ground statevector representation for entanglement scoring
    if np.sum(keep) < m:
        c0 = v @ evecs[:, 0]
    else:
        c0 = evecs[:, 0]
    gs_vec = np.zeros(dim_full, dtype=complex)
    for k in range(min(len(c0), len(subspace_states))):
        gs_vec += c0[k] * subspace_states[k]
    norm = np.linalg.norm(gs_vec)
    if norm > 1e-12:
        gs_vec /= norm
    # Meyer-Wallach entanglement is only well-defined when dim_full is a power of 2
    mw_score = calculate_meyer_wallach(gs_vec) if (dim_full >= 2 and (dim_full & (dim_full - 1)) == 0) else 0.0

    elapsed = (time.perf_counter() - t0) * 1000.0

    return {
        "success": True, "kind": "krylov", "result_version": "experiment-result-v1",
        "solver": NUMERICAL_KRYLOV_SOLVER_V1,
        "method": NUMERICAL_KRYLOV_SOLVER_V1,
        "simulation_mode": "exact_classical_expm",
        "measured": False,
        "classical_exact_matrix_exp": True,
        "ground_state_energy": ground_e,
        "ground_state_energy_measured": False,
        "classical_fci_energy": e_fci,
        "classical_method": classical_method,
        "subspace_eigenvalues": [float(x) for x in evals],
        "subspace_eigenvalues_measured": [False] * len(evals),
        "subspace_dimension": len(evals),
        "meyer_wallach": float(mw_score),
        "execution_time_ms": elapsed,
        "error_message": "",
    }
