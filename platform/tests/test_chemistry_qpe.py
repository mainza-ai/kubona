"""Executable active-space QPE circuit tests (C2.10/C2.5 QPE lane)."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from types import SimpleNamespace

import pytest

from kubona.chemistry import run_qpe

BRIDGE = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE) not in sys.path:
    sys.path.insert(0, str(BRIDGE))


def _h2_spec():
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "vqe", "basis": "sto-3g",
                   "active_space": {"ncas": 2, "nelecas": 2}},
    }


def test_qpe_executes_real_circuit_and_reaches_casci_anchor(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit")
    pytest.importorskip("qiskit_aer")
    pytest.importorskip("qiskit_nature")
    pytest.importorskip("scipy")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_qpe(_h2_spec(), n_eval=10, shots=1024, seed=7)
    assert res["success"] is True, res
    assert res["kind"] == "chemistry_qpe" and res["schema_version"] == "kubona.chemistry.qpe/v1"
    assert res["n_system_qubits"] == 4 and res["n_evaluation_qubits"] == 10
    assert res["total_qubits"] == 14
    assert res["active_space"] == {"ncas": 2, "nelecas": 2, "full_space": False}
    assert res["reference_state"] == "hartree_fock"
    pw = res["phase_window"]
    assert pw["gershgorin_lower_hartree"] < -1.85 < pw["gershgorin_upper_hartree"]
    assert pw["width_hartree"] > 0 and pw["resolution_mha"] > 0
    assert res["phase_bits"] and len(res["phase_bits"]) == 10
    assert 0.0 <= res["phase_estimate"] < 1.0
    assert res["modal_probability"] > 0.5
    assert res["energy_estimate_hartree"] == pytest.approx(
        pw["shift_hartree"] + res["phase_estimate"] * pw["width_hartree"]
        + res["nuclear_repulsion_energy_hartree"]
    )
    assert res["casci_anchor_hartree"] == pytest.approx(res["active_space_fci_energy"])
    assert res["delta_mha"] == pytest.approx(
        abs(res["energy_estimate_hartree"] - res["casci_anchor_hartree"]) * 1000.0
    )
    assert res["delta_mha"] <= 1.6 and res["chemical_accuracy"] is True
    assert res["delta_within_phase_resolution"] is True
    assert res["claimable"] is False and res["measured"] is False
    assert res["simulated"] is True and res["hardware"] is False
    assert res["evidence_class"] == "qpe_circuit_simulation"
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["circuit_gate_count"] > 1000 and res["circuit_depth"] > 100
    assert res["top_outcomes"] and res["top_outcomes"][0]["phase_bits"] == res["phase_bits"]
    # Deterministic same seed/shot reproduction.
    res2 = run_qpe(_h2_spec(), n_eval=10, shots=1024, seed=7)
    assert res2["success"] is True, res2
    assert res2["phase_bits"] == res["phase_bits"]
    assert res2["modal_probability"] == res["modal_probability"]
    assert res2["energy_estimate_hartree"] == res["energy_estimate_hartree"]


def test_qpe_refuses_bounds_and_bad_problems(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = _h2_spec()
    too_big = _h2_spec()
    too_big["method"]["active_space"] = {"ncas": 3, "nelecas": 2}
    out = run_qpe(too_big)
    assert out["success"] is False and out["error_code"] == "unsupported_active_space"
    no_active = _h2_spec()
    no_active["method"] = {"driver": "vqe", "basis": "sto-3g"}
    out = run_qpe(no_active)
    assert out["success"] is False and out["error_code"] == "unsupported_active_space"
    bad_spin = _h2_spec()
    bad_spin["system"]["spin"] = 1
    out = run_qpe(bad_spin)
    assert out["success"] is False and out["error_code"] == "unsupported_active_space"
    assert run_qpe(spec, n_eval=2)["error_code"] == "invalid_problem"
    assert run_qpe(spec, n_eval=13)["error_code"] == "invalid_problem"
    assert run_qpe(spec, shots=64)["error_code"] == "invalid_problem"
    assert run_qpe({"schema": "wrong"})["error_code"] == "unsupported_input"


def test_qpe_bridge_dispatch_roundtrip(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    import server
    svc = server.QuantumBridgeServicer()
    spec = _h2_spec()
    spec.update({"kind": "chemistry_qpe", "n_eval": 8, "shots": 512, "seed": 11})
    resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps(spec), session_id="qpe-test"), None)
    out = json.loads(resp.result_json or "{}")
    assert resp.ok is True and out.get("success") is True, out
    assert out.get("kind") == "chemistry_qpe"
    assert out.get("n_evaluation_qubits") == 8
    assert out.get("provenance_schema") == "kubona.chemistry.provenance/v1"


def test_qpe_resolution_advisor_warns_and_auto_selects_target(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit")
    pytest.importorskip("qiskit_aer")
    pytest.importorskip("qiskit_nature")
    pytest.importorskip("scipy")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = _h2_spec()

    # n_eval=8 computes a resolution too coarse for 1.6 mHa chemical accuracy
    # and surfaces an explicit warning plus the min n_eval needed.
    coarse = run_qpe(spec, n_eval=8, shots=128, seed=7)
    assert coarse["success"] is True, coarse
    assert coarse["n_evaluation_qubits"] == 8
    width = coarse["phase_window"]["width_hartree"]
    assert coarse["phase_window_width"] == pytest.approx(width)
    assert coarse["resolution_mha"] == pytest.approx(width / 256.0 * 1000.0, rel=1e-9)
    assert coarse["accuracy_bound_mha"] == pytest.approx(coarse["resolution_mha"] / 2.0)
    assert coarse["accuracy_bound_mha"] > 1.6
    assert coarse["meets_chemical_accuracy_resolution"] is False
    assert "1.6 mHa" in (coarse["accuracy_warning"] or "")
    assert coarse["min_n_eval_for_chemical_accuracy"] >= 10
    assert coarse["warning"] == coarse["accuracy_warning"]
    assert coarse["phase_window"]["resolution_mha"] == pytest.approx(coarse["resolution_mha"])
    assert coarse["phase_window"]["accuracy_bound_mha"] == pytest.approx(coarse["accuracy_bound_mha"])

    # n_eval=10 meets the worst-case 1.6 mHa bound (full phase bin <= 3.2 mHa)
    # and therefore carries no warning.
    fine = run_qpe(spec, n_eval=10, shots=128, seed=7)
    assert fine["success"] is True, fine
    assert fine["accuracy_bound_mha"] <= 1.6
    assert fine["meets_chemical_accuracy_resolution"] is True
    assert fine["accuracy_warning"] is None
    assert fine["resolution_mha"] == pytest.approx(width / 1024.0 * 1000.0, rel=1e-9)

    # target_accuracy_mha auto-selects n_eval before the circuit when n_eval
    # is omitted, meeting a 1.0 mHa target with n_eval >= 10.
    auto = run_qpe(spec, shots=128, seed=7, target_accuracy_mha=1.0)
    assert auto["success"] is True, auto
    assert auto["n_evaluation_qubits"] >= 10
    assert auto["target_accuracy_mha"] == 1.0
    assert auto["target_accuracy_met"] is True
    assert auto["accuracy_bound_mha"] <= 1.0
    assert auto["resolution_mha"] == pytest.approx(width / (2 ** auto["n_evaluation_qubits"]) * 1000.0, rel=1e-9)
    assert auto["min_n_eval_for_target_accuracy"] == auto["n_evaluation_qubits"]

    # An explicit n_eval too coarse for the requested target refuses before circuit execution.
    refused = run_qpe(spec, n_eval=8, shots=128, seed=7, target_accuracy_mha=1.0)
    assert refused["success"] is False and refused["error_code"] == "invalid_problem"
    assert "cannot meet target_accuracy_mha=1.0" in refused["error"]
    # Malformed / out-of-range target inputs refuse.
    for bad in (True, "1.0", 0.0, -1.0, float("nan"), float("inf"), 1001.0):
        res = run_qpe(spec, n_eval=10, target_accuracy_mha=bad)
        assert res["success"] is False and res["error_code"] == "invalid_problem", (bad, res)


def test_qpe_preflight_returns_resolution_without_executing_circuit(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit")
    pytest.importorskip("qiskit_aer")
    pytest.importorskip("qiskit_nature")
    pytest.importorskip("scipy")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = _h2_spec()

    pre = run_qpe({**spec, "preflight": True}, n_eval=8, shots=128, seed=7)
    assert pre["success"] is True and pre["ok"] is True, pre
    assert pre["kind"] == "chemistry_qpe" and pre["preflight"] is True
    assert pre["n_evaluation_qubits"] == 8
    assert pre["evidence_class"] == "qpe_preflight_resolution_estimate"
    assert pre["claimable"] is False and pre["measured"] is False and pre["hardware"] is False
    assert "no QPE circuit was built or executed" in pre["limitations"]
    assert "energy_estimate_hartree" not in pre
    width = pre["phase_window_width"]
    assert pre["resolution_mha"] == pytest.approx(width / 256.0 * 1000.0, rel=1e-9)
    assert pre["accuracy_bound_mha"] == pytest.approx(pre["resolution_mha"] / 2.0)
    assert pre["accuracy_bound_mha"] > 1.6
    assert pre["meets_chemical_accuracy_resolution"] is False
    assert pre["min_n_eval_for_chemical_accuracy"] >= 10
    assert "use n_eval>=" in (pre["accuracy_warning"] or "")

    auto = run_qpe({**spec, "preflight": True}, shots=128, seed=7, target_accuracy_mha=1.0)
    assert auto["success"] is True, auto
    assert auto["target_accuracy_mha"] == 1.0
    assert auto["target_accuracy_met"] is True
    assert auto["n_evaluation_qubits"] >= 10
    assert auto["accuracy_bound_mha"] <= 1.0
    assert auto["accuracy_warning"] is None

    under = run_qpe({**spec, "preflight": True}, n_eval=8, shots=128, seed=7, target_accuracy_mha=1.0)
    assert under["success"] is True and under["preflight"] is True, under
    assert under["target_accuracy_met"] is False
    assert under["min_n_eval_for_target_accuracy"] >= 10
    assert "cannot meet" not in str(under)
    assert "above target_accuracy_mha=1.0" in (under["accuracy_warning"] or "")
    # Without preflight the execution path still refuses an under-resolved explicit n_eval.
    refused = run_qpe(spec, n_eval=8, shots=128, seed=7, target_accuracy_mha=1.0)
    assert refused["success"] is False and refused["error_code"] == "invalid_problem"

    bad = run_qpe({**spec, "preflight": "yes"}, n_eval=8)
    assert bad["success"] is False and bad["error_code"] == "invalid_problem"
