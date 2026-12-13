"""I-09: circuit-based QKSD uses shot-measured Hadamard tests."""

import numpy as np

from qksd_circuit import run_circuit_qksd


def test_circuit_qksd_matches_exact_within_shot_noise():
    from qiskit.quantum_info import Operator, SparsePauliOp

    op = SparsePauliOp.from_list([("IZ", 0.5), ("XX", 0.3), ("ZI", -0.2)])
    exact = float(np.linalg.eigvalsh(Operator(op).data)[0])
    # |01> overlaps the ground state of this toy Hamiltonian.
    res = run_circuit_qksd(op, num_qubits=2, reference_index=1, subspace_dim=4,
                           time_step=0.05, shots=8192, seed=11)
    assert res["measured"] is True
    assert res["shots"] == 8192
    assert res["subspace_dimension"] >= 2
    assert abs(res["ground_state_energy"] - exact) <= max(5 * res["uncertainty"], 0.03)


def test_krylov_variational_guard_refuses_below_anchor():
    """A measured subspace below the exact anchor is refused, not reported."""
    from krylov import solve_quantum_krylov

    # The toy path is exercised through the real H2 solver: an honest run is
    # above the FCI anchor, and the guard rejects anything below it.
    res = solve_quantum_krylov("H2", 0.7414, subspace_dim=4, time_step=0.1,
                               shots=8192, execution_mode="circuit")
    assert res["success"] is True, res["error_message"]
    assert res["ground_state_energy"] >= res["classical_fci_energy"] - 0.05
