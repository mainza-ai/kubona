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


def gradient_variance(
    n_qubits: int = 4,
    depth: int = 3,
    samples: int = 24,
    seed: int = 7,
) -> dict[str, Any]:
    """Estimate parameter-shift gradient variance at a fixed depth.

    The parameter count is n*depth; one randomly chosen parameter is shifted
    per sample, so cost is O(samples * 2 * statevector).
    """
    if not (2 <= n_qubits <= 10):
        raise ValueError("n_qubits must be in [2,10]")
    if not (1 <= depth <= 8):
        raise ValueError("depth must be in [1,8]")
    if samples < 2:
        raise ValueError("samples must be >= 2")
    rng = np.random.default_rng(seed)
    grads = []
    for _ in range(samples):
        params = rng.uniform(-math.pi, math.pi, size=n_qubits * depth)
        which = int(rng.integers(0, len(params)))
        plus, minus = params.copy(), params.copy()
        plus[which] += math.pi / 2
        minus[which] -= math.pi / 2
        g = 0.5 * (_circuit_expectation(plus, n_qubits, depth) -
                   _circuit_expectation(minus, n_qubits, depth))
        grads.append(g)
    var = float(np.var(grads))
    return {
        "schema_version": 1,
        "kind": "barren_plateau",
        "n_qubits": n_qubits,
        "depth": depth,
        "samples": samples,
        "gradient_variance": var,
        "mean_gradient": float(np.mean(grads)),
        "barren": var < 1e-4,
        "measured": True,
        "hardware": False,
    }
