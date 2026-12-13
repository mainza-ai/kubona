"""I-11: ADAPT layers synthesize to an equivalent circuit with QASM/QPY export."""

from __future__ import annotations

import base64
import io
import sys
from pathlib import Path

import numpy as np
from qiskit import qpy
from qiskit.quantum_info import SparsePauliOp, Statevector
from scipy.sparse.linalg import expm_multiply

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))
if str(ROOT / "bridge") not in sys.path:
    sys.path.insert(0, str(ROOT / "bridge"))

import adapt  # noqa: E402


def test_synthesis_matches_optimizer_evolution_and_exports():
    ops = [SparsePauliOp.from_list([("XX", 1.0)]), SparsePauliOp.from_list([("IZ", 0.7)])]
    layers = [("xx", ops[0], ops[0].to_matrix(sparse=True)), ("iz", ops[1], ops[1].to_matrix(sparse=True))]
    params = np.array([0.31, -0.22])
    hf = np.zeros(4, dtype=complex)
    hf[0] = 1.0

    expected = hf.copy()
    for theta, (_name, _op, matrix) in zip(params, layers):
        expected = expm_multiply(1j * float(theta) * matrix, expected)

    circuit = adapt.synthesize_adapt_circuit(hf, layers, params)
    actual = np.asarray(Statevector.from_instruction(circuit).data, dtype=complex)
    fidelity = abs(np.vdot(expected, actual))
    assert 1.0 - fidelity < 1e-10, (1.0 - fidelity)

    qasm, qpy_b64 = adapt.export_adapt_circuit(circuit)
    assert qasm.startswith("OPENQASM 2.0")
    loaded = qpy.load(io.BytesIO(base64.b64decode(qpy_b64)))
    assert len(loaded) == 1
    reloaded = np.asarray(Statevector.from_instruction(loaded[0]).data, dtype=complex)
    assert abs(np.vdot(actual, reloaded)) > 1.0 - 1e-12
