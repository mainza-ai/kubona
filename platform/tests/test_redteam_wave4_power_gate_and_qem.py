"""Wave 4 red-team regression tests: power gate enforcement, QEM parity, QAOA readout kwarg, CI95 anchor."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from types import SimpleNamespace

import pytest

BRIDGE_DIR = str(Path(__file__).resolve().parents[1] / "bridge")
if BRIDGE_DIR not in sys.path:
    sys.path.insert(0, BRIDGE_DIR)

import experiments  # noqa: E402
from bridge.server import QuantumBridgeServicer  # noqa: E402
from kubona.mitigation.power_gate import advise_mitigation, assess_statistical_power  # noqa: E402


def test_rt06_power_gate_enforced_by_default_before_dispatch(monkeypatch):
    """Underpowered hardware VQE refuses BEFORE calling _hardware_batch when enforce_power_gate is omitted."""
    def _must_not_dispatch(*args, **kwargs):
        raise AssertionError("power gate must refuse underpowered run before QPU dispatch")

    monkeypatch.setattr(experiments, "_hardware_batch", _must_not_dispatch)
    h4, fci, _ = experiments.h2_hamiltonian(0.735)
    coeffs = experiments.pauli_coefficients(h4)
    res = experiments.run_vqe_hardware(
        theta=[0.1] * 8,
        pauli_coefficients=coeffs,
        layers=2,
        shots=1024,
        seed=7,
        bond_distance=0.735,
        fci_exact_energy=fci,
        backend="ibm_fez",
        mitigation="CDR",
    )
    assert res["success"] is False
    assert "STATISTICAL_POWER_GATE_REFUSED" in res["error"]
    assert res["power_gate"]["power_ok"] is False
    assert res["power_gate"]["verdict"] == "UNDERPOWERED"
    assert res["power_gate"]["enforced"] is True


def test_new_p1_4_qaoa_hardware_routes_readout_mitigation_to_live_readout_cal(monkeypatch):
    captured: dict = {}

    def fake_qaoa_hw(**kwargs):
        captured.update(kwargs)
        return {"success": True, "kind": "qaoa_hardware", "measured": True}

    monkeypatch.setattr(experiments, "run_qaoa_hardware", fake_qaoa_hw)
    svc = QuantumBridgeServicer()
    spec = {
        "kind": "qaoa_hardware",
        "qasm": 'OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\nh q[0];\n',
        "optimal_cut": 1,
        "nodes": 2,
        "edges": [[0, 1]],
        "shots": 1024,
        "readout_mitigation": True,
        "cvar_alpha": 0.25,
    }
    resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps(spec), session_id="w4-qaoa"), None)
    assert resp.ok, resp.error_message
    assert captured["live_readout_cal"] is True
    assert "readout_mitigation" not in captured
    assert captured["cvar_alpha"] == pytest.approx(0.25)


def test_new_p2_6_claimable_against_anchor_enforces_ci95_and_non_negative_se():
    # 1.0 mHa SE -> 1.96 mHa CI95 > 1.6 mHa tolerance -> NOT claimable!
    assert experiments._claimable_against_anchor(-1.1370, -1.1372, 0.0010, limit_ha=1.6e-3) is False
    # 0.5 mHa SE -> 0.98 mHa CI95 and |delta|=0.2 mHa -> combined 1.18 mHa <= 1.6 mHa -> claimable.
    assert experiments._claimable_against_anchor(-1.1370, -1.1372, 0.0005, limit_ha=1.6e-3) is True
    # Point estimate inside 1.6 mHa but 95% CI crosses the threshold (0.73 + 0.98 = 1.71 mHa):
    # point-estimate-only, not claimable.
    assert experiments._claimable_against_anchor(-1.1380, -1.13727, 0.0005, limit_ha=1.6e-3) is False
    # Negative uncertainty must fail closed.
    assert experiments._claimable_against_anchor(-1.1372, -1.1372, -0.0001, limit_ha=1.6e-3) is False


def test_advise_mitigation_honors_l1_and_qwc_and_includes_sqd_for_4q():
    adv = advise_mitigation(
        problem_kind="chemistry",
        n_qubits=4,
        n_2q_gates=24,
        has_z2_symmetry=True,
        hamiltonian_l1_ha=2.5,
        n_qwc_groups=5,
    )
    ranked_methods = {c["method"] for c in adv["ranked_candidates"]}
    assert "SQD" in ranked_methods
    assert adv["power_assessment"]["verdict"] in ("PASS", "UNDERPOWERED")
    pw = assess_statistical_power(
        method="CDR", n_qubits=2, n_2q_gates=1, shots=8192,
        target_shots=[131072, 98304, 98304], hamiltonian_l1_ha=1.0, has_z2_symmetry=True,
    )
    assert pw["power_ok"] is True and pw["verdict"] == "PASS"
