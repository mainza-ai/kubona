"""D-08: exact gate-cut reconstruction for every 2-qubit Pauli.

The A-13 refusal was correct because the old QPD channels were wrong. This
test pins the replacement: a 4-qubit circuit cut between qubits 1 and 2 must
reconstruct every 2-qubit Pauli exactly (statevector) and within 2 sigma
(shots), against the uncut circuit.
"""

from __future__ import annotations

import itertools
import sys
from pathlib import Path

import numpy as np
import pytest
from qiskit import QuantumCircuit
from qiskit.quantum_info import SparsePauliOp, Statevector

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from bridge.circuit_cutting import (  # noqa: E402
    exact_cut_expectation,
    plan_cut_circuit,
    sampled_cut_expectation,
)


def _circuit() -> QuantumCircuit:
    qc = QuantumCircuit(4)
    qc.h(0)
    qc.cx(0, 1)
    qc.cz(1, 2)
    qc.ry(0.35, 2)
    qc.cx(2, 3)
    qc.rx(0.2, 1)
    return qc


def _pauli(letters: str, positions: tuple[int, ...], n: int = 4) -> str:
    chars = ["I"] * n
    for ch, pos in zip(letters, positions):
        chars[pos] = ch
    return "".join(chars)


def _direct(qc: QuantumCircuit, pauli: str) -> float:
    sv = Statevector.from_instruction(qc)
    op = SparsePauliOp.from_list([(pauli[::-1], 1.0)])
    return float(np.real(sv.expectation_value(op)))


def test_every_two_qubit_pauli_reconstructs_exactly():
    qc = _circuit()
    plan = plan_cut_circuit(qc, max_partition_qubits=2)
    assert plan.total_cuts == 1
    assert plan.dropped == []
    assert abs(plan.kappa - 4.0) < 1e-12

    pairs = [(0, 1), (1, 2), (2, 3), (0, 3)]
    for pair in pairs:
        for letters in itertools.product("IXYZ", repeat=2):
            pauli = _pauli("".join(letters), pair)
            exact = exact_cut_expectation(plan, pauli)
            direct = _direct(qc, pauli)
            assert abs(exact - direct) < 1e-12, (pair, letters, exact, direct)


def test_shot_reconstruction_within_two_sigma():
    qc = _circuit()
    plan = plan_cut_circuit(qc, max_partition_qubits=2)
    for pauli in ("ZZII", "XXII", "IZZI", "YIYI"):
        direct = _direct(qc, pauli)
        res = sampled_cut_expectation(plan, pauli, shots=40000, seed=11)
        assert abs(res["energy"] - direct) <= 2.0 * res["uncertainty"] + 1e-9, (
            pauli, res, direct
        )


def test_cut_circuit_qasm_returns_exact_recombination_terms():
    from qiskit import qasm2

    from bridge.executor import cut_circuit_qasm

    qc = _circuit()
    res = cut_circuit_qasm(qasm2.dumps(qc), max_subcircuit_qubits=2)
    assert res["success"] is True
    assert res["total_cuts"] == 1
    assert len(res["subexperiments"]) == 4
    assert abs(res["sampling_overhead_kappa"] - 4.0) < 1e-12
    assert all(len(sub["fragments"]) == 2 for sub in res["subexperiments"])
    # coefficients are the 1/2 weights of the CZ decomposition
    assert sorted(round(sub["coefficient"], 6) for sub in res["subexperiments"]) == [
        -0.5, 0.5, 0.5, 0.5,
    ]
