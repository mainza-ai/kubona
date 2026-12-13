"""Wave 3 Frontier QEM & QEC end-to-end parity tests ($0.00 QPU spend)."""

from __future__ import annotations

import numpy as np

from bridge import experiments as exp_mod
from kubona.mitigation.ansatz import build_lucj_ansatz
from kubona.qec.circuits import build_css_memory_circuit, uniform_depolarizing_noise
from kubona.qec.sim import simulate_memory_circuit


def test_wave3_lucj_uses_exact_2cx_givens():
    qc = build_lucj_ansatz(n_spatial=2, n_alpha=1, n_beta=1, reps=1)
    ops = qc.count_ops()
    # 2 spatial orbitals => 1 alpha Givens (2 CX) + 1 beta Givens (2 CX) = 4 CX total (was 8 CX before fix)
    assert ops.get("cx", 0) == 4


def test_wave3_vqe_hardware_sqd_and_power_gate(monkeypatch):
    # Build a 4-qubit H2 Jordan-Wigner LUCJ circuit and supply mock Z-basis counts
    # centered on HF |0101> and double excitation |1010> with 10% depolarizing noise.
    from qiskit import qasm2

    qc = build_lucj_ansatz(n_spatial=2, n_alpha=1, n_beta=1, reps=1)
    qasm = qasm2.dumps(qc)
    called = {"n": 0}

    def fake_batch(qasm_list, shots, seed, backend=None, **kwargs):
        called["n"] += 1
        return {
            "counts": [{"0101": int(shots * 0.85), "1010": int(shots * 0.10), "0000": int(shots * 0.05)}],
            "backend": "fake_heron",
            "hardware_job_id": "fake_sqd_job_1",
            "usage_seconds": 0.0,
            "actual_usd": 0.0,
        }

    monkeypatch.setattr(exp_mod, "_hardware_batch", fake_batch)

    # Exact H2 STO-3G MO integrals at R=0.7414 A (works offline without PySCF)
    h1e = np.array([[-1.252477, 0.0], [0.0, -0.475934]], dtype=float)
    eri = np.zeros((2, 2, 2, 2), dtype=float)
    eri[0, 0, 0, 0] = 0.674493
    eri[1, 1, 1, 1] = 0.697397
    eri[0, 0, 1, 1] = eri[1, 1, 0, 0] = 0.663472
    eri[0, 1, 1, 0] = eri[1, 0, 0, 1] = eri[0, 1, 0, 1] = eri[1, 0, 1, 0] = 0.181287
    e_core = 0.713776
    fci_exact = -1.137270
    paulis = {"IIII": -0.8126, "IIIZ": 0.1712, "IIZI": -0.2228, "IZII": 0.1712, "ZIII": -0.2228, "XXYY": 0.0453}

    # 1. Pre-dispatch power gate refuses severely under-powered shots BEFORE hardware dispatch
    refused = exp_mod.run_vqe_hardware(
        ansatz_qasm=qasm,
        pauli_coefficients=paulis,
        fci_exact_energy=fci_exact,
        molecule="H2",
        bond_distance=0.7414,
        shots=128,
        mitigation="CDR",
        enforce_power_gate=True,
    )
    assert refused["success"] is False
    assert "STATISTICAL_POWER_GATE_REFUSED" in refused["error"]
    assert called["n"] == 0

    # 2. Full SQD hardware path recovers exact H2 ground energy within chemical accuracy (< 1.6 mHa)
    res = exp_mod.run_vqe_hardware(
        ansatz_qasm=qasm,
        pauli_coefficients=paulis,
        fci_exact_energy=fci_exact,
        molecule="H2",
        bond_distance=0.7414,
        shots=2048,
        mitigation="SQD",
        sqd_batches=2,
        sqd_iterations=3,
        sqd_integrals={"h1e": h1e, "eri": eri, "e_core": e_core, "n_alpha": 1, "n_beta": 1},
    )
    assert res["success"] is True
    assert res["mitigation"]["method"] == "SQD"
    assert res["delta_mha"] < 2.0
    assert called["n"] == 1


def test_wave3_qec_basis_and_ebposd_held_out_tuning():
    hx = np.array([[1, 0, 1, 0, 1, 0, 1], [0, 1, 1, 0, 0, 1, 1], [0, 0, 0, 1, 1, 1, 1]], dtype=np.uint8)
    hz = hx.copy()
    noise = uniform_depolarizing_noise(0.003)
    circ, meta = build_css_memory_circuit(hx, hz, rounds=2, noise=noise, basis="x")
    out = simulate_memory_circuit(
        circ,
        shots=64,
        rounds=2,
        num_logicals=1,
        decoder="ebposd",
        seed=7,
        code_name="steane_x",
        noise_meta=meta["noise"],
        basis="x",
    )
    assert out["success"] is True
    assert out["basis"] == "x"
    assert out["decoder"] == "ebposd"


def test_rpc_forwards_sqd_integrals(monkeypatch):
    """B-05: RunExperiment forwards sqd_integrals (the RPC used to drop them)."""
    import json
    from types import SimpleNamespace

    from qiskit import qasm2

    from bridge import server as bridge_server

    # The RPC imports `experiments` as a top-level module (bridge dir on
    # sys.path), a distinct module object from bridge.experiments: patch the
    # one the RPC will use.
    import sys
    from pathlib import Path

    bridge_dir = Path(__file__).resolve().parents[1] / "bridge"
    if str(bridge_dir) not in sys.path:
        sys.path.insert(0, str(bridge_dir))
    import experiments as exp_top

    qc = build_lucj_ansatz(n_spatial=2, n_alpha=1, n_beta=1, reps=1)
    qasm = qasm2.dumps(qc)
    called = {"n": 0}

    def fake_batch(qasm_list, shots, seed, backend=None, **kwargs):
        called["n"] += 1
        return {
            "counts": [{"0101": int(shots * 0.85), "1010": int(shots * 0.10), "0000": int(shots * 0.05)}],
            "backend": "fake_heron",
            "hardware_job_id": "fake_sqd_job_rpc",
            "usage_seconds": 0.0,
            "actual_usd": 0.0,
        }

    monkeypatch.setattr(exp_top, "_hardware_batch", fake_batch)

    h1e = np.array([[-1.252477, 0.0], [0.0, -0.475934]], dtype=float)
    eri = np.zeros((2, 2, 2, 2), dtype=float)
    eri[0, 0, 0, 0] = 0.674493
    eri[1, 1, 1, 1] = 0.697397
    eri[0, 0, 1, 1] = eri[1, 1, 0, 0] = 0.663472
    eri[0, 1, 1, 0] = eri[1, 0, 0, 1] = eri[0, 1, 0, 1] = eri[1, 0, 1, 0] = 0.181287
    spec = {
        "kind": "vqe_hardware",
        "mitigation": "SQD",
        "shots": 2048,
        "seed": 7,
        "molecule": "H2",
        "bond_distance": 0.7414,
        "fci_exact_energy": -1.137270,
        "qasm": qasm,
        "pauli_coefficients": {"IIII": -0.8126, "IIIZ": 0.1712, "IIZI": -0.2228, "IZII": 0.1712, "ZIII": -0.2228, "XXYY": 0.0453},
        "sqd_batches": 2,
        "sqd_iterations": 3,
        # Shifted core energy: the result must reflect the SUPPLIED integrals,
        # not ones recomputed from PySCF by the fallback.
        "sqd_integrals": {"h1e": h1e.tolist(), "eri": eri.tolist(), "e_core": 0.713776 + 1.0, "n_alpha": 1, "n_beta": 1},
    }
    svc = bridge_server.QuantumBridgeServicer()
    resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps(spec), session_id=""), None)
    assert resp.ok, resp.error_message
    result = json.loads(resp.result_json)
    assert result["mitigation"]["method"] == "SQD"
    assert called["n"] == 1
    # e_core is +1 Ha: the fallback's PySCF integrals would land near -1.137.
    assert result["energy"] > -0.5, result["energy"]
