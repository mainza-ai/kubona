"""SqDRIFT stochastic sampling prototype (C2.4 first pass, bounded offline).

Implements Campbell (2019) stochastic compilation (SqDRIFT) on small Pauli
Hamiltonians (<=4 qubits): at each step sample a Pauli term with probability
|c_i|/lambda and apply exp(-i sign(c_i) P_i tau), tau = t*lambda/steps.
Returns trajectory-sampled final energies, exact time-evolved reference, and
error vs steps/trajectories. No synthetic convergence schedule and no hardware
claim. SKQD circuit-level sampling remains planned; this module is the governed
SqDRIFT sampling lane.
"""

from __future__ import annotations

import math
from typing import Any

import numpy as np

from .provenance import attach_provenance

SQDRIFT_SCHEMA = "kubona.chemistry.sqdrift/v1"


def _pauli_matrix(label: str, n: int) -> np.ndarray:
    mats = {
        "I": np.eye(2, dtype=complex),
        "X": np.array([[0, 1], [1, 0]], dtype=complex),
        "Y": np.array([[0, -1j], [1j, 0]], dtype=complex),
        "Z": np.array([[1, 0], [0, -1]], dtype=complex),
    }
    op = np.array([[1.0 + 0j]])
    for ch in label:
        op = np.kron(op, mats[ch])
    return op


def _build_hamiltonian(pauli_coefficients: dict[str, float], n_qubits: int):
    terms = []
    hmat = np.zeros((2 ** n_qubits, 2 ** n_qubits), dtype=complex)
    for label, coeff in pauli_coefficients.items():
        lab = str(label).strip().upper()
        if len(lab) != n_qubits or any(ch not in "IXYZ" for ch in lab):
            raise ValueError(f"Pauli label {label!r} must be length {n_qubits} over IXYZ")
        c = float(coeff)
        if not math.isfinite(c):
            raise ValueError(f"Pauli coefficient for {label!r} must be finite")
        if c == 0.0:
            continue
        mat = _pauli_matrix(lab, n_qubits)
        terms.append((lab, c, mat))
        hmat += c * mat
    if not terms:
        raise ValueError("pauli_coefficients needs at least one non-zero term")
    lam = float(sum(abs(c) for _, c, _ in terms))
    return terms, hmat, lam


def run_sqdrift(
    spec: dict[str, Any],
    *,
    store: Any | None = None,
) -> dict[str, Any]:
    if not isinstance(spec, dict):
        return {"success": False, "kind": "chemistry_sqdrift", "error": "SqDRIFT spec must be a JSON object", "error_code": "invalid_problem"}
    pauli = spec.get("pauli_coefficients")
    if not isinstance(pauli, dict) or not pauli:
        return {"success": False, "kind": "chemistry_sqdrift", "error": "pauli_coefficients must be a non-empty object", "error_code": "invalid_problem"}
    n = spec.get("n_qubits")
    if isinstance(n, bool) or not isinstance(n, int) or n < 1 or n > 4:
        return {"success": False, "kind": "chemistry_sqdrift", "error": "n_qubits must be an integer in [1,4]", "error_code": "unsupported_input"}
    try:
        t = float(spec.get("time", 0.5))
    except (TypeError, ValueError):
        return {"success": False, "kind": "chemistry_sqdrift", "error": "time must be numeric", "error_code": "invalid_problem"}
    if not math.isfinite(t) or abs(t) > 10.0:
        return {"success": False, "kind": "chemistry_sqdrift", "error": "time must be finite in [-10,10]", "error_code": "invalid_problem"}
    steps = spec.get("steps", 64)
    trajectories = spec.get("trajectories", 16)
    seed = spec.get("seed", 7)
    if isinstance(steps, bool) or not isinstance(steps, int) or steps < 2 or steps > 4096:
        return {"success": False, "kind": "chemistry_sqdrift", "error": "steps must be an integer in [2,4096]", "error_code": "invalid_problem"}
    if isinstance(trajectories, bool) or not isinstance(trajectories, int) or trajectories < 1 or trajectories > 128:
        return {"success": False, "kind": "chemistry_sqdrift", "error": "trajectories must be an integer in [1,128]", "error_code": "invalid_problem"}
    if isinstance(seed, bool) or not isinstance(seed, int):
        return {"success": False, "kind": "chemistry_sqdrift", "error": "seed must be an integer", "error_code": "invalid_problem"}
    initial = spec.get("initial_state") or "0" * n
    if not isinstance(initial, str) or len(initial) != n or any(ch not in "01" for ch in initial):
        return {"success": False, "kind": "chemistry_sqdrift", "error": f"initial_state must be a {n}-bit string", "error_code": "invalid_problem"}
    try:
        terms, hmat, lam = _build_hamiltonian(pauli, n)
    except ValueError as exc:
        return {"success": False, "kind": "chemistry_sqdrift", "error": str(exc), "error_code": "invalid_problem"}
    dim = 2 ** n
    psi0 = np.zeros(dim, dtype=complex)
    psi0[int(initial, 2)] = 1.0
    # Exact time evolution reference: exp(-i H t) |psi0> via eigendecomposition.
    try:
        evals, evecs = np.linalg.eigh(hmat)
        psi_exact = evecs @ (np.exp(-1j * evals * t) * (evecs.conj().T @ psi0))
        exact_energy = float(np.real(np.vdot(psi_exact, hmat @ psi_exact)))
        initial_energy = float(np.real(np.vdot(psi0, hmat @ psi0)))
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_sqdrift", "error": f"exact reference failed: {exc}", "error_code": "numerical_error"}
    probs = np.asarray([abs(c) / lam for _, c, _ in terms], dtype=float)
    tau = float(t) * lam / float(steps)
    trajectory_energies: list[float] = []
    for traj in range(int(trajectories)):
        rng = np.random.default_rng(int(seed) * 100003 + traj)
        choices = rng.choice(len(terms), size=int(steps), p=probs)
        psi = psi0.copy()
        for idx in choices:
            _, c, mat = terms[int(idx)]
            theta = float(np.sign(c)) * tau
            psi = math.cos(theta) * psi - 1j * math.sin(theta) * (mat @ psi)
        energy = float(np.real(np.vdot(psi, hmat @ psi)))
        trajectory_energies.append(energy)
    mean_energy = float(np.mean(trajectory_energies))
    std_energy = float(np.std(trajectory_energies, ddof=1)) if len(trajectory_energies) > 1 else 0.0
    stderr = std_energy / math.sqrt(len(trajectory_energies)) if len(trajectory_energies) > 1 else 0.0
    out: dict[str, Any] = {
        "success": True,
        "kind": "chemistry_sqdrift",
        "result_version": "experiment-result-v1",
        "schema_version": SQDRIFT_SCHEMA,
        "method": "Stochastic compilation (SqDRIFT) trajectory sampling",
        "n_qubits": n,
        "time": t,
        "steps": int(steps),
        "trajectories": int(trajectories),
        "seed": int(seed),
        "pauli_lambda": lam,
        "tau": tau,
        "initial_state": initial,
        "energy": mean_energy,
        "energy_initial": initial_energy,
        "energy_exact_evolved": exact_energy,
        "energy_std": std_energy,
        "energy_stderr": stderr,
        "energy_error_hartree": abs(mean_energy - exact_energy),
        "energy_error_mha": abs(mean_energy - exact_energy) * 1000.0,
        "trajectory_energies_hartree": trajectory_energies,
        "measured": False,
        "simulated": True,
        "hardware": False,
        "claimable": False,
        "evidence_class": "sqdrift_stochastic_compilation",
        "limitations": (
            "Bounded SqDRIFT statevector sampling (<=4 qubits); fixed step/trajectory counts with explicit "
            "random seed; no synthetic convergence sequence, no SKQD circuit implementation here, no hardware claim."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    problem_for_prov = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": f"sqdrift_{n}q", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 1.0"}},
        "method": {"driver": "vqe", "basis": "sto-3g"},
    }
    try:
        return attach_provenance(
            out, problem_for_prov, store=store,
            payloads={"sqdrift_summary": {
                "n_qubits": n, "time": t, "steps": int(steps), "trajectories": int(trajectories),
                "seed": int(seed), "mean_energy": mean_energy, "exact_evolved": exact_energy,
                "pauli_lambda": lam,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_sqdrift",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["SQDRIFT_SCHEMA", "run_sqdrift"]


# ---------------------------------------------------------------------------
# Sample-based Krylov Quantum Diagonalization (SKQD) circuit sampling (C2.4)
# ---------------------------------------------------------------------------

SKQD_SCHEMA = "kubona.chemistry.skqd/v1"


def run_skqd(
    spec: dict[str, Any],
    *,
    shots: int = 512,
    seed: int = 7,
    time_values: list[float] | None = None,
    trotter_reps: int = 1,
    max_subspace_dim: int = 256,
    store: Any | None = None,
) -> dict[str, Any]:
    """Run bounded circuit-level SKQD sampling on an active-space problem.

    Prepares the Jordan-Wigner active-space Hamiltonian as a Qiskit
    ``SparsePauliOp``, starts from the exact Hartree-Fock state, applies a
    Lie-Trotter time-evolution circuit for each requested time, samples
    computational-basis bitstrings on Aer, and diagonalizes the recovered
    determinant subspace with S-CORE. The exact active-space CASCI energy is
    the classical reference. No hardware execution or advantage claim.
    """
    if not isinstance(spec, dict):
        return {"success": False, "kind": "chemistry_skqd", "error": "SKQD spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        from .problem import ProblemValidationError, require_supported_problem
        norm = require_supported_problem(spec)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "chemistry_skqd", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_skqd", "error": f"invalid problem: {exc}", "error_code": "invalid_problem"}
    active = norm["method"].get("active_space") or {}
    ncas = active.get("ncas") if active.get("ncas") is not None else spec.get("ncas")
    nelecas = active.get("nelecas") if active.get("nelecas") is not None else spec.get("nelecas")
    if ncas is None or nelecas is None:
        return {"success": False, "kind": "chemistry_skqd", "error": "SKQD requires explicit ncas and nelecas", "error_code": "unsupported_active_space"}
    try:
        ncas, nelecas = int(ncas), int(nelecas)
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        basis = str(norm["method"]["basis"])
    except (TypeError, ValueError) as exc:
        return {"success": False, "kind": "chemistry_skqd", "error": f"parameter conversion failed: {exc}", "error_code": "invalid_problem"}
    if ncas < 1 or nelecas < 1 or nelecas >= 2 * ncas:
        return {"success": False, "kind": "chemistry_skqd", "error": "SKQD requires 1<=ncas and 1<=nelecas<2*ncas", "error_code": "unsupported_active_space"}
    if 2 * ncas > min(8, 2 * 4):
        return {"success": False, "kind": "chemistry_skqd", "error": f"bounded SKQD circuit simulation supports <=8 qubits (2*ncas), got {2 * ncas}", "error_code": "unsupported_active_space"}
    if spin < 0 or spin > 4 or (nelecas - spin) % 2 != 0 or nelecas < spin:
        return {"success": False, "kind": "chemistry_skqd", "error": f"nelecas={nelecas} incompatible with spin={spin}", "error_code": "unsupported_active_space"}
    if isinstance(shots, bool) or not isinstance(shots, int) or shots < 128 or shots > 20000:
        return {"success": False, "kind": "chemistry_skqd", "error": "shots must be an integer in [128,20000]", "error_code": "invalid_problem"}
    if isinstance(seed, bool) or not isinstance(seed, int):
        return {"success": False, "kind": "chemistry_skqd", "error": "seed must be an integer", "error_code": "invalid_problem"}
    if isinstance(trotter_reps, bool) or not isinstance(trotter_reps, int) or trotter_reps < 1 or trotter_reps > 4:
        return {"success": False, "kind": "chemistry_skqd", "error": "trotter_reps must be an integer in [1,4]", "error_code": "invalid_problem"}
    if isinstance(max_subspace_dim, bool) or not isinstance(max_subspace_dim, int) or max_subspace_dim < 2 or max_subspace_dim > 1024:
        return {"success": False, "kind": "chemistry_skqd", "error": "max_subspace_dim must be an integer in [2,1024]", "error_code": "invalid_problem"}
    if time_values is None:
        time_values = [0.35, 0.75, 1.25]
    if not isinstance(time_values, list) or not (1 <= len(time_values) <= 6):
        return {"success": False, "kind": "chemistry_skqd", "error": "time_values must be a list of 1..6 finite numbers in [0.05,5.0]", "error_code": "invalid_problem"}
    times: list[float] = []
    for raw_t in time_values:
        if isinstance(raw_t, bool) or not isinstance(raw_t, (int, float)):
            return {"success": False, "kind": "chemistry_skqd", "error": "time_values entries must be numeric", "error_code": "invalid_problem"}
        t = float(raw_t)
        if not math.isfinite(t) or t < 0.05 or t > 5.0:
            return {"success": False, "kind": "chemistry_skqd", "error": "time_values entries must be finite in [0.05,5.0]", "error_code": "invalid_problem"}
        times.append(t)
    try:
        from .geometry import atom_from_problem
        _, atom = atom_from_problem(norm)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_skqd", "error": f"geometry resolution failed: {exc}", "error_code": "invalid_problem"}
    try:
        from pyscf import ao2mo, gto, mcscf, scf
        import numpy as np
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_skqd", "error": f"SKQD dependencies unavailable: {exc}", "error_code": "unsupported_method"}
    try:
        mol = gto.M(atom=atom, basis=basis, charge=charge, spin=spin, verbose=0)
        norb = int(mol.nao_nr())
        if ncas > norb:
            return {"success": False, "kind": "chemistry_skqd", "error": f"ncas {ncas} exceeds molecule orbitals {norb}", "error_code": "unsupported_active_space"}
        mf = scf.RHF(mol) if spin == 0 else scf.ROHF(mol)
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.kernel()
        if not mf.converged:
            return {"success": False, "kind": "chemistry_skqd", "error": "reference SCF did not converge", "error_code": "numerical_error"}
        nelecas_spec: Any = nelecas if spin == 0 else ((nelecas + spin) // 2, (nelecas - spin) // 2)
        cas = mcscf.CASCI(mf, ncas, nelecas_spec)
        e_ref = float(cas.kernel()[0])
        h1, e_core = cas.get_h1eff()
        eri = ao2mo.restore(1, cas.get_h2eff(), ncas)
        h1 = np.asarray(h1, dtype=float)
        eri = np.asarray(eri, dtype=float)
        e_core = float(e_core)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_skqd", "error": f"active-space integral preparation failed: {type(exc).__name__}: {exc}", "error_code": "numerical_error"}
    try:
        from qiskit import QuantumCircuit, transpile
        from qiskit.circuit.library import PauliEvolutionGate
        from qiskit.synthesis import LieTrotter
        from qiskit_aer import AerSimulator
        from qiskit_nature.second_q.circuit.library import HartreeFock
        from qiskit_nature.second_q.drivers import PySCFDriver
        from qiskit_nature.second_q.transformers import ActiveSpaceTransformer
        from kubona.mitigation.ansatz import taper_fermionic_hamiltonian
        from kubona.mitigation.sqd import run_sqd_from_counts
        qproblem = PySCFDriver(atom=atom, basis=basis, charge=charge, spin=spin).run()
        as_nelec: Any = ((nelecas + spin) // 2, (nelecas - spin) // 2) if spin != 0 else nelecas
        reduced = ActiveSpaceTransformer(num_electrons=as_nelec, num_spatial_orbitals=ncas).transform(qproblem)
        mapped = taper_fermionic_hamiltonian(reduced, mode="jordan_wigner")
        mapper = mapped["mapper"]
        qop = mapped["qubit_op"]
        n_qubits = int(qop.num_qubits)
        if n_qubits != 2 * ncas:
            return {"success": False, "kind": "chemistry_skqd", "error": f"Jordan-Wigner operator has {n_qubits} qubits, expected {2 * ncas}", "error_code": "numerical_error"}
        term_count = int(len(qop))
        if term_count > 512:
            return {"success": False, "kind": "chemistry_skqd", "error": f"active-space Hamiltonian has {term_count} Pauli terms (>512 cap); bounded SKQD refuses", "error_code": "unsupported_active_space"}
        hf_state = HartreeFock(reduced.num_spatial_orbitals, reduced.num_particles, mapper)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_skqd", "error": f"SKQD circuit construction refused: {type(exc).__name__}: {exc}", "error_code": "numerical_error"}
    merged_counts: dict[str, int] = {}
    per_time: list[dict[str, Any]] = []
    t0 = __import__("time").perf_counter()
    try:
        sim = AerSimulator()
        for idx, t in enumerate(times):
            qc = QuantumCircuit(n_qubits)
            qc.compose(hf_state, inplace=True)
            evolution = PauliEvolutionGate(qop, time=float(t), synthesis=LieTrotter(reps=int(trotter_reps)))
            qc.append(evolution, range(n_qubits))
            qc.measure_all()
            bound = transpile(qc, basis_gates=["u1", "u2", "u3", "cx"], optimization_level=0, seed_transpiler=int(seed) + idx)
            counts_raw = sim.run(bound, shots=int(shots), seed_simulator=int(seed) + 101 * idx).result().get_counts()
            counts_t = {str(k).replace(" ", ""): int(v) for k, v in counts_raw.items() if int(v) > 0}
            for bs, cnt in counts_t.items():
                merged_counts[bs] = merged_counts.get(bs, 0) + cnt
            per_time.append({"time": float(t), "shots": int(shots), "unique_bitstrings": len(counts_t), "counts": counts_t})
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_skqd", "error": f"SKQD circuit sampling failed: {type(exc).__name__}: {exc}", "error_code": "numerical_error"}
    try:
        n_alpha, n_beta = (nelecas + spin) // 2, (nelecas - spin) // 2
        sqd_res = run_sqd_from_counts(
            merged_counts, h1, eri, e_core, n_alpha=n_alpha, n_beta=n_beta,
            n_iterations=4, n_batches=1, max_subspace_dim=int(max_subspace_dim), seed=int(seed),
        )
        energy = float(sqd_res["energy"])
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_skqd", "error": f"SKQD subspace diagonalization failed: {type(exc).__name__}: {exc}", "error_code": "numerical_error"}
    delta = abs(energy - e_ref)
    chemical_accuracy = bool(math.isfinite(energy) and delta <= 1.6e-3)
    out: dict[str, Any] = {
        "success": True,
        "kind": "chemistry_skqd",
        "result_version": "experiment-result-v1",
        "schema_version": SKQD_SCHEMA,
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": spin,
        "method": "Circuit-level SKQD: Lie-Trotter active-space evolution from HF, computational-basis sampling, S-CORE subspace diagonalization",
        "active_space": {"ncas": ncas, "nelecas": nelecas, "full_space": False},
        "time_values": times,
        "trotter_reps": int(trotter_reps),
        "shots_per_time": int(shots),
        "total_shots": int(shots) * len(times),
        "seed": int(seed),
        "pauli_term_count": int(term_count),
        "unique_sampled_bitstrings": len(merged_counts),
        "samples_by_time": [{"time": x["time"], "shots": x["shots"], "unique_bitstrings": x["unique_bitstrings"]} for x in per_time],
        "counts": merged_counts,
        "energy": energy,
        "energy_exact": e_ref,
        "active_space_fci_energy": e_ref,
        "fci_exact_energy": None,
        "anchor_mode": "casci_active_space",
        "delta_mha": delta * 1000.0,
        "chemical_accuracy": chemical_accuracy,
        "chemical_accuracy_limit_mha": 1.6,
        # Offline circuit simulation: never a claimable quantum/hardware claim;
        # the shared chemistry claim-policy contract is authoritative.
        "claimable": False,
        "subspace": {
            "method": "skqd_time_evolution_samples",
            "energy": energy,
            "subspace_dim": sqd_res.get("subspace_dim"),
            "total_shots": sqd_res.get("total_shots"),
            "raw_valid_fraction": sqd_res.get("raw_valid_fraction"),
            "iterations": sqd_res.get("iterations"),
        },
        "measured": True,
        "simulated": True,
        "hardware": False,
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "evidence_class": "skqd_circuit_sampling",
        "limitations": (
            "Bounded offline SKQD circuit sampling (<=8 qubits, <=512 Pauli terms, 1..6 Lie-Trotter times) "
            "with S-CORE diagonalization and exact active-space CASCI anchor; simulator only, no hardware "
            "execution, no LUCJ frontier sampling and no quantum-advantage claim."
        ),
        "execution_time_ms": (__import__("time").perf_counter() - t0) * 1000.0,
        "error_message": "",
    }
    try:
        from .provenance import attach_provenance
        return attach_provenance(
            out, norm, store=store,
            payloads={
                "skqd_summary": {
                    "active_space": out["active_space"], "time_values": times,
                    "trotter_reps": int(trotter_reps), "shots_per_time": int(shots),
                    "seed": int(seed), "energy": energy, "energy_exact": e_ref,
                    "delta_mha": out["delta_mha"], "unique_sampled_bitstrings": len(merged_counts),
                },
                "skqd_counts": merged_counts,
            },
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_skqd", "error": f"provenance/artifact store failed: {exc}", "error_code": getattr(exc, "code", "internal")}


__all__ += ["SKQD_SCHEMA", "run_skqd"]
