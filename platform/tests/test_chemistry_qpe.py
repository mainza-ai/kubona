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
