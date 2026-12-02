"""Barren-plateau diagnostics for hardware-efficient ansatz circuits.

Pure NumPy statevector simulation for small systems. The diagnostic is the
variance of parameter-shift gradients across random initialisations; it is a
landscape measurement, not a training result.
"""

from __future__ import annotations

import math
from typing import Any

import numpy as np


def _ry(state: np.ndarray, q: int, theta: float, n: int) -> np.ndarray:
    c, s = math.cos(theta / 2), math.sin(theta / 2)
    out = state.copy()
    step = 1 << (n - 1 - q)
    for base in range(0, 1 << n, step << 1):
        for off in range(step):
            i, j = base + off, base + off + step
            a, b = state[i], state[j]
            out[i] = c * a - s * b
            out[j] = s * a + c * b
    return out


def _cnot(state: np.ndarray, control: int, target: int, n: int) -> np.ndarray:
    out = state.copy()
    step_c = 1 << (n - 1 - control)
    step_t = 1 << (n - 1 - target)
    for i in range(1 << n):
        if state[i] == 0 or not (i & step_c) or (i & step_t):
            continue
        j = i ^ step_t
        out[i], out[j] = state[j], state[i]
    return out


def _expectation_z0(state: np.ndarray, n: int) -> float:
    step = 1 << (n - 1)
    p0 = float(np.sum(np.abs(state[:step]) ** 2))
    p1 = float(np.sum(np.abs(state[step:]) ** 2))
    return p0 - p1


def _circuit_expectation(params: np.ndarray, n: int, depth: int) -> float:
    state = np.zeros(1 << n, dtype=complex)
    state[0] = 1.0
    idx = 0
    for _ in range(depth):
        for q in range(n):
            state = _ry(state, q, float(params[idx]), n)
            idx += 1
        for q in range(n):
            state = _cnot(state, q, (q + 1) % n, n)
    return _expectation_z0(state, n)


def _pauli_expectation_statevector(state: np.ndarray, pauli: str) -> float:
    """Compute <state|P|state> for a Pauli string (e.g. 'ZIII', 'ZZ', 'X0')."""
    from qiskit.quantum_info import SparsePauliOp, Statevector
    sv = Statevector(state)
    op = SparsePauliOp.from_list([(pauli, 1.0)])
    return float(np.real(sv.expectation_value(op)))


def gradient_variance(
    n_qubits: int = 4,
    depth: int = 3,
    samples: int = 24,
    seed: int = 7,
    *,
    qasm: str | None = None,
    pauli: str | None = None,
) -> dict[str, Any]:
    """Estimate parameter-shift gradient variance at a fixed depth or for a
    supplied QASM circuit and Pauli observable.
    """
    if samples < 2:
        raise ValueError("samples must be >= 2")
    rng = np.random.default_rng(seed)

    if qasm and qasm.strip():
        from qiskit import QuantumCircuit
        from qiskit.quantum_info import SparsePauliOp, Statevector
        qc = QuantumCircuit.from_qasm_str(qasm)
        qc.remove_final_measurements(inplace=True)
        nq = qc.num_qubits
        if nq < 1 or nq > 10:
            raise ValueError("qasm circuit qubits must be in [1,10]")
        obs_str = (pauli or ("I" * (nq - 1) + "Z")).strip().upper()
        if len(obs_str) != nq:
            raise ValueError(f"pauli length {len(obs_str)} != circuit num_qubits {nq}")
        op = SparsePauliOp.from_list([(obs_str, 1.0)])
        # Identify rotation gates with numeric angles to perturb via parameter-shift
        rot_indices = [
            i for i, inst in enumerate(qc.data)
            if inst.operation.name in ("rx", "ry", "rz") and len(inst.operation.params) == 1
        ]
        if not rot_indices:
            raise ValueError("qasm circuit has no rx/ry/rz rotation gates for parameter-shift")
        grads = []
        for _ in range(samples):
            base_angles = rng.uniform(-math.pi, math.pi, size=len(rot_indices))
            which = int(rng.integers(0, len(rot_indices)))
            vals = []
            for delta in (math.pi / 2, -math.pi / 2):
                mod = qc.copy()
                for k, gate_idx in enumerate(rot_indices):
                    ang = float(base_angles[k]) + (delta if k == which else 0.0)
                    op_copy = mod.data[gate_idx].operation.copy()
                    op_copy.params = [ang]
                    mod.data[gate_idx] = mod.data[gate_idx].replace(operation=op_copy)
                vals.append(float(np.real(Statevector.from_instruction(mod).expectation_value(op))))
            grads.append(0.5 * (vals[0] - vals[1]))
        var = float(np.var(grads))
        return {
            "schema_version": 1,
            "kind": "barren_plateau",
            "source": "qasm",
            "n_qubits": nq,
            "depth": qc.depth(),
            "pauli": obs_str,
            "samples": samples,
            "gradient_variance": var,
            "mean_gradient": float(np.mean(grads)),
            "barren": var < 1e-4,
            "measured": True,
            "hardware": False,
        }

    if not (2 <= n_qubits <= 10):
        raise ValueError("n_qubits must be in [2,10]")
    if not (1 <= depth <= 8):
        raise ValueError("depth must be in [1,8]")
    obs_str = pauli.strip().upper() if pauli else None
    if obs_str is not None and len(obs_str) != n_qubits:
        raise ValueError(f"pauli length {len(obs_str)} != n_qubits {n_qubits}")

    def _eval(params: np.ndarray) -> float:
        state = np.zeros(1 << n_qubits, dtype=complex)
        state[0] = 1.0
        idx = 0
        for _ in range(depth):
            for q in range(n_qubits):
                state = _ry(state, q, float(params[idx]), n_qubits)
                idx += 1
            for q in range(n_qubits):
                state = _cnot(state, q, (q + 1) % n_qubits, n_qubits)
        if obs_str is None:
            return _expectation_z0(state, n_qubits)
        return _pauli_expectation_statevector(state, obs_str)

    grads = []
    for _ in range(samples):
        params = rng.uniform(-math.pi, math.pi, size=n_qubits * depth)
        which = int(rng.integers(0, len(params)))
        plus, minus = params.copy(), params.copy()
        plus[which] += math.pi / 2
        minus[which] -= math.pi / 2
        g = 0.5 * (_eval(plus) - _eval(minus))
        grads.append(g)
    var = float(np.var(grads))
    return {
        "schema_version": 1,
        "kind": "barren_plateau",
        "source": "hea",
        "n_qubits": n_qubits,
        "depth": depth,
        "pauli": obs_str or ("Z" + "I" * (n_qubits - 1)),
        "samples": samples,
        "gradient_variance": var,
        "mean_gradient": float(np.mean(grads)),
        "barren": var < 1e-4,
        "measured": True,
        "hardware": False,
    }
