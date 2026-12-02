"""Wave 2 verification: E(3)-invariant MLIP, QASM barren plateau, quantum benchmark, comment-stripped Lean audit."""

from __future__ import annotations

import numpy as np

from kubona.mission.math_service import audit_formalization
from kubona.research.barren_plateau import gradient_variance
from kubona.research.benchmark_eval import generate_tasks
from kubona.research.gnn_mlip import GraphMLIP


def test_wave2_mlip_e3_invariance_and_gp_variance():
    # H2-like geometries at different bond lengths
    g1 = {"coords": np.array([[0.0, 0.0, 0.0], [0.0, 0.0, 0.74]]), "charges": [1, 1]}
    g2 = {"coords": np.array([[0.0, 0.0, 0.0], [0.0, 0.0, 1.40]]), "charges": [1, 1]}
    # Rotate and translate g1 by arbitrary rigid E(3) transform
    theta = 1.13
    R = np.array([
        [np.cos(theta), -np.sin(theta), 0.0],
        [np.sin(theta), np.cos(theta), 0.0],
        [0.0, 0.0, 1.0],
    ])
    g1_rot = {"coords": g1["coords"] @ R.T + np.array([5.2, -3.1, 2.7]), "charges": [1, 1]}

    model = GraphMLIP().fit([g1, g2], [-1.137, -0.95])
    m_orig, u_orig = model.predict([g1])
    m_rot, u_rot = model.predict([g1_rot])
    assert np.allclose(m_orig, m_rot, atol=1e-9)
    assert np.allclose(u_orig, u_rot, atol=1e-9)
    # Uncertainty at training point should be tiny (true GP posterior std << std_y)
    assert u_orig[0] < 0.02


def test_wave2_barren_plateau_accepts_qasm_and_pauli():
    qasm = """OPENQASM 2.0;
include "qelib1.inc";
qreg q[2];
ry(0.3) q[0];
ry(0.7) q[1];
cx q[0], q[1];
rz(0.5) q[1];
"""
    res = gradient_variance(samples=8, seed=7, qasm=qasm, pauli="ZZ")
    assert res["source"] == "qasm"
    assert res["pauli"] == "ZZ"
    assert res["n_qubits"] == 2
    assert res["gradient_variance"] >= 0.0


def test_wave2_quantum_benchmark_and_lean_comment_audit():
    tasks = generate_tasks(seed=7, n=8, domain="quantum")
    assert len(tasks) == 8
    assert all(t["domain"] == "quantum" and t["answer"].isdigit() for t in tasks)

    # Commented-out theorem / axiom spoofing must be caught
    spoof = "-- theorem fake : forall x, x = x := by rfl\naxiom bad : True"
    verdict = audit_formalization("for all x, x = x", spoof)
    assert verdict.pass_audit is False
    assert any("axiom" in r for r in verdict.reasons)
    assert any("no theorem/lemma" in r for r in verdict.reasons)
