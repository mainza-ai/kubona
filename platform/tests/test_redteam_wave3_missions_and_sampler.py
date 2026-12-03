"""Wave 3 red-team regression tests: honest mission steps, lease exclusion, and Alien Sampler collapse."""

from __future__ import annotations

import json
from pathlib import Path
from types import SimpleNamespace

from bridge.server import QuantumBridgeServicer
from kubona.mission.store import MissionStore
from kubona.sampler.sampler import sample_alien_hypotheses


def _run_bridge_spec(spec: dict) -> dict:
    svc = QuantumBridgeServicer()
    req = SimpleNamespace(spec_json=json.dumps(spec), session_id="w3-test")
    resp = svc.RunExperiment(req, None)
    assert resp.ok, resp.error_message
    return json.loads(resp.result_json)


def test_rt02_ml_mission_step_never_fabricates_completed():
    out = _run_bridge_spec({
        "kind": "mission_step",
        "mission_id": "mis_ml_01",
        "domain": "ml",
        "action": "ml",
        "objective": "Train nonexistent model",
        "step_index": 1,
        "payload": {},
    })
    assert out["status"] == "blocked", out
    assert out["evidence"]["measured"] is False


def test_rt02_math_and_advantage_steps_fail_closed_without_inputs():
    math_out = _run_bridge_spec({
        "kind": "mission_step",
        "mission_id": "mis_math_01",
        "domain": "math",
        "action": "math",
        "objective": "Prove theorem",
        "step_index": 1,
        "payload": {},
    })
    assert math_out["status"] == "blocked"
    assert math_out["evidence"]["measured"] is False

    adv_out = _run_bridge_spec({
        "kind": "mission_step",
        "mission_id": "mis_adv_01",
        "domain": "advantage",
        "action": "advantage",
        "objective": "Certify advantage",
        "step_index": 1,
        "payload": {},
    })
    assert adv_out["status"] == "blocked"
    assert adv_out["evidence"]["measured"] is False


def test_rt02_qec_mission_step_executes_real_stim_measurement():
    out = _run_bridge_spec({
        "kind": "mission_step",
        "mission_id": "mis_qec_01",
        "domain": "qec",
        "action": "qec",
        "objective": "Measure rotated surface d=3",
        "step_index": 1,
        "payload": {"distance": 3, "shots": 128, "physical_error_rate": 0.005},
    })
    assert out["status"] == "completed", out
    assert out["job_id"]
    assert out["evidence"]["measured"] is True
    assert out["evidence"]["shots"] == 128
    assert 0.0 <= out["evidence"]["ler"] <= 1.0


def test_rt18_alien_sampler_flags_mode_collapse_on_identical_corpus():
    identical = [
        {
            "id": f"rec-{i}",
            "tenant_id": "lab-collapse",
            "source_kind": "vqe_run",
            "molecule": "H2",
            "ansatz": "hea",
            "mitigation": "ZNE",
            "statement": "H2 HEA with ZNE baseline run",
        }
        for i in range(12)
    ]
    out = sample_alien_hypotheses(tenant_id="lab-collapse", records=identical, k=4)
    assert out["mode_collapse_warning"] is True, out
    assert out["corpus_vendi_diversity"] <= 1.2
    assert out["unique_document_ratio"] <= 0.2
    assert out["mode_collapse_reasons"]


def test_rt07_python_mission_store_refuses_same_owner_reentry(tmp_path: Path):
    store = MissionStore(tmp_path)
    assert store.acquire("mis_py_1", "owner-1", ttl_seconds=60) is True
    assert store.acquire("mis_py_1", "owner-1", ttl_seconds=60) is False
    assert store.renew("mis_py_1", "owner-1", ttl_seconds=60) is True
    store.release("mis_py_1", "owner-1")
    assert store.acquire("mis_py_1", "owner-1", ttl_seconds=60) is True
