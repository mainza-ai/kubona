"""Circuit-based quantum Krylov subspace diagonalization (QKSD), item I-09.

The subspace overlaps S_jk and projected Hamiltonian elements H_jk are
estimated with Hadamard tests on Aer: an ancilla controls the Trotterized
time-evolution unitary U_{k-j}, and a Pauli term is applied to the reference
state before the controlled evolution. Energies therefore come from shot
measurements (measured=True), never from a classical matrix exponential.

The implementation is intentionally small and explicit so its assumptions
can be tested: real-time Trotterization, a computational-basis reference, and
a generalized eigenvalue solve on the measured matrices.
"""

from __future__ import annotations

import math
from typing import Any

import numpy as np


def _pauli_terms(qubit_op: Any) -> tuple[list[str], np.ndarray, float]:
    """Return (labels, coefficients, constant) for a qubit operator."""
    from qiskit.quantum_info import SparsePauliOp

    op = qubit_op
    if not isinstance(op, SparsePauliOp):
        # qiskit-nature returns SparsePauliOp today; refuse anything we cannot
        # read rather than silently dropping terms.
        try:
            op = op.primitive if hasattr(op, "primitive") else SparsePauliOp.from_operator(op)
        except Exception as exc:  # pragma: no cover - defensive
            raise ValueError(f"QKSD needs a SparsePauliOp: {exc}") from exc
    labels: list[str] = []
    coeffs: list[complex] = []
    constant = 0.0
    for label, coeff in zip(op.paulis, op.coeffs):
        text = str(label)
        value = complex(coeff)
        if set(text) <= {"I"}:
            constant += float(value.real)
            continue
        labels.append(text)
        coeffs.append(value)
    return labels, np.asarray(coeffs, dtype=complex), float(constant)


def _reference_circuit(num_qubits: int, index: int):
    from qiskit import QuantumCircuit

    qc = QuantumCircuit(num_qubits)
    for q in range(num_qubits):
        if (index >> q) & 1:
            qc.x(q)
    return qc


def _trotter_unitary(labels, coeffs, time: float, num_qubits: int):
    """First-order Trotterized e^{-i H t} as a circuit."""
    from qiskit import QuantumCircuit
    from qiskit.circuit.library import PauliEvolutionGate
    from qiskit.quantum_info import Pauli

    qc = QuantumCircuit(num_qubits)
    if abs(time) < 1e-15:
        return qc
    for label, coeff in zip(labels, coeffs):
        # exp(-i * c * t * P): PauliEvolutionGate applies e^{-i t H}.
        qc.append(PauliEvolutionGate(Pauli(label), time=float(np.real(coeff)) * time), range(num_qubits))
        if abs(float(np.imag(coeff))) > 1e-15:
            qc.append(PauliEvolutionGate(Pauli(label), time=float(np.imag(coeff)) * time), range(num_qubits))
    return qc


def _hadamard_expectation(
    simulator,
    num_qubits: int,
    ref_index: int,
    pauli_label: str,
    labels,
    coeffs,
    time: float,
    shots: int,
    seed: int,
    imaginary: bool,
) -> float:
    """Estimate Re/Im <psi0| U(time) P |psi0> with one Hadamard test."""
    from qiskit import QuantumCircuit, transpile
    from qiskit.quantum_info import Pauli

    prep = _reference_circuit(num_qubits, ref_index)
    unitary = _trotter_unitary(labels, coeffs, time, num_qubits)
    controlled = unitary.control(1) if unitary.size() > 0 else None

    qc = QuantumCircuit(num_qubits + 1, 1)
    qc.compose(prep, qubits=range(1, num_qubits + 1), inplace=True)
    qc.h(0)
    if pauli_label and set(pauli_label) != {"I"}:
        # Controlled P first: |0>|psi> + |1>P|psi>, then controlled U gives
        # amplitude <psi|U P|psi> on the ancilla.
        for q, axis in enumerate(reversed(pauli_label)):
            target = q + 1
            if axis == "X":
                qc.cx(0, target)
            elif axis == "Y":
                qc.cy(0, target)
            elif axis == "Z":
                qc.cz(0, target)
    if controlled is not None:
        qc.append(controlled, range(num_qubits + 1))
    if imaginary:
        qc.sdg(0)
    qc.h(0)
    qc.measure(0, 0)
    compiled = transpile(qc, simulator, optimization_level=0, seed_transpiler=seed)
    result = simulator.run(compiled, shots=shots, seed_simulator=seed).result()
    counts = result.get_counts()
    zero = int(counts.get("0", 0))
    one = int(counts.get("1", 0))
    total = zero + one
    if total <= 0:
        raise ValueError("Hadamard test returned no shots")
    return (zero - one) / total


def run_circuit_qksd(
    qubit_op: Any,
    num_qubits: int,
    reference_index: int,
    subspace_dim: int,
    time_step: float,
    shots: int = 1024,
    seed: int = 7,
) -> dict[str, Any]:
    """Run a shot-measured circuit QKSD and return the subspace spectrum."""
    from qiskit_aer import AerSimulator

    if num_qubits < 1 or num_qubits > 12:
        raise ValueError("circuit QKSD supports 1..12 qubits locally")
    m = max(2, min(int(subspace_dim), 1 << num_qubits))
    shots = max(64, int(shots))
    labels, coeffs, constant = _pauli_terms(qubit_op)
    if m > 8:
        raise ValueError("circuit QKSD caps the subspace at 8 vectors (shot cost)")

    simulator = AerSimulator()
    s_mat = np.zeros((m, m), dtype=complex)
    h_mat = np.zeros((m, m), dtype=complex)
    var_h = np.zeros((m, m), dtype=float)

    for j in range(m):
        for k in range(m):
            d = k - j
            t = d * float(time_step)
            re_s = _hadamard_expectation(simulator, num_qubits, reference_index, "", labels, coeffs, t, shots, seed + j * 31 + k, False)
            im_s = _hadamard_expectation(simulator, num_qubits, reference_index, "", labels, coeffs, t, shots, seed + j * 31 + k, True)
            s_mat[j, k] = re_s + 1j * im_s
            # H_jk = <psi0| U_{k-j} H |psi0> = sum_p c_p <psi0|U P_p|psi0> + const*S_jk
            h_val = constant * s_mat[j, k]
            variance = 0.0
            for label, coeff in zip(labels, coeffs):
                re_p = _hadamard_expectation(simulator, num_qubits, reference_index, label, labels, coeffs, t, shots, seed + 97 + j * 31 + k, False)
                im_p = _hadamard_expectation(simulator, num_qubits, reference_index, label, labels, coeffs, t, shots, seed + 97 + j * 31 + k, True)
                val = re_p + 1j * im_p
                h_val += coeff * val
                variance += abs(coeff) ** 2 * max(0.0, 1.0 - abs(val) ** 2) / shots
            h_mat[j, k] = h_val
            var_h[j, k] = variance

    s_mat = 0.5 * (s_mat + s_mat.conj().T)
    h_mat = 0.5 * (h_mat + h_mat.conj().T)
    evals_s, evecs_s = np.linalg.eigh(s_mat)
    keep = evals_s > 1e-7
    if not np.any(keep):
        raise ValueError("measured overlap matrix is singular: increase shots")
    v = evecs_s[:, keep] / np.sqrt(evals_s[keep])
    h_proj = v.conj().T @ h_mat @ v
    evals, _ = np.linalg.eigh(0.5 * (h_proj + h_proj.conj().T))
    evals = np.sort(np.real(evals))
    # Conservative shot-noise scale: the largest propagated matrix-element
    # standard error plus the energy's overlap term.
    sigma = float(np.max(np.sqrt(var_h))) if var_h.size else 0.0
    sigma += abs(float(evals[0])) * float(np.max(np.sqrt(np.maximum(0.0, 1.0 - np.abs(np.diag(s_mat)) ** 2) / shots)))
    return {
        "ground_state_energy": float(evals[0]),
        "subspace_eigenvalues": [float(x) for x in evals],
        "subspace_dimension": int(len(evals)),
        "uncertainty": sigma,
        "measured": True,
        "shots": shots,
        "overlap_matrix": [[complex(x) for x in row] for row in s_mat],
    }
