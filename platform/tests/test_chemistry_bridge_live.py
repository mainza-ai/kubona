"""Live bridge-dispatch tests for the new chemistry internal operations."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from types import SimpleNamespace

import pytest

BRIDGE = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE) not in sys.path:
    sys.path.insert(0, str(BRIDGE))


def _call(spec):
    import server
    svc = server.QuantumBridgeServicer()
    resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps(spec), session_id="chemistry-bridge-test"), None)
    return json.loads(resp.result_json or "{}")


def test_bridge_dispatch_replay_and_circuit_audit_end_to_end(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    from kubona.chemistry import run_active_space_selection
    problem = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
        "ncas": 2, "nelecas": 2,
    }
    recorded = run_active_space_selection(problem)
    assert recorded["success"] is True, recorded
    replay = _call({"kind": "chemistry_replay", "recorded_result": recorded})
    assert replay["success"] is True, replay
    assert replay["kind"] == "chemistry_replay"
    assert replay["ok"] is True and replay["exact_deterministic_hash_match"] is True
    tampered = dict(recorded, recommended={**recorded["recommended"], "selection_method": "forged"})
    refused = _call({"kind": "chemistry_replay", "recorded_result": tampered})
    assert refused["success"] is False and refused["error_code"] == "replay_mismatch"
    # Adversarial audit through the same live bridge envelope.
    audit = _call({
        "kind": "chemistry_circuit_audit",
        "qasm": 'OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\nh q[0];\ncx q[0],q[1];\n',
        "pauli_coefficients": {"ZZ": -1.0, "ZI": 0.2, "IZ": 0.2},
        "energy": -1.3, "energy_exact": -1.4, "measured": True, "claimable": False,
    })
    assert audit["success"] is True and audit["verdict"] == "allow", audit
    blocked = _call({
        "kind": "chemistry_circuit_audit",
        "qasm": 'OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\nreset q[0];\n',
        "pauli_coefficients": {"ZZ": -1.0},
    })
    assert blocked["success"] is False and blocked["error_code"] == "invalid_problem"


def test_bridge_protocol_check_and_mlip_envelopes_are_transport_success():
    """L-03 regression: real bridge envelope carries success for completed checks."""
    import server
    svc = server.QuantumBridgeServicer()
    policy_hash = "a" * 64

    def call_raw(spec):
        resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps(spec), session_id="envelope-test"), None)
        return resp.ok, json.loads(resp.result_json or "{}")

    ok, out = call_raw({"kind": "chemistry_protocol_check",
                        "points": [{"active_space_policy_hash": policy_hash},
                                   {"active_space_policy_hash": policy_hash}]})
    assert ok is True and out["success"] is True and out["ok"] is True
    assert out["consistent"] is True and out["allowed"] is True

    # Inconsistent policy is a completed check with ok=false/protocol_diff,
    # returned through the 200 envelope (not a transport refusal).
    ok, out = call_raw({"kind": "chemistry_protocol_check",
                        "points": [{"active_space_policy_hash": policy_hash},
                                   {"active_space_policy_hash": "b" * 64}]})
    assert ok is True and out["success"] is True and out["ok"] is False
    assert out["error_code"] == "protocol_diff_unapproved"
    assert out["protocol_diff"]["requires_approval"] is True

    # Malformed check input remains a typed refusal.
    ok, out = call_raw({"kind": "chemistry_protocol_check", "points": [{"energy": -1}]})
    assert ok is False and out["success"] is False
    assert out["error_code"] == "active_space_policy_missing"

    graphs = [{"id": f"g{i}", "coords": [[0, 0, 0], [0, 0, r]], "charges": [1, 1]}
              for i, r in enumerate([0.6, 0.8, 1.0, 1.2])]
    ok, out = call_raw({"kind": "chemistry_mlip_screen", "train_graphs": graphs,
                        "train_energies": [-0.98, -1.10, -1.12, -1.07],
                        "candidate_graphs": [{"id": "c", "coords": [[0, 0, 0], [0, 0, 0.9]], "charges": [1, 1]}]})
    assert ok is True and out["success"] is True and out["ok"] is True
    assert out["kind"] == "chemistry_mlip_screening" and out["advisory_only"] is True
    assert out["claimable"] is False and len(out["predictions"]) == 1
