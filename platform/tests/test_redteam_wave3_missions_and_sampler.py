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


def test_rt02_experiment_mission_step_runs_the_real_local_vqe():
    """Mission experiment steps must use the same real VQE entry point.

    Regression for the live mission failure "cannot import name
    'run_vqe_experiment' from 'experiments'": the adapter named a function
    that has never existed.
    """
    out = _run_bridge_spec({
        "kind": "mission_step",
        "mission_id": "mis_exp_01",
        "domain": "experiment",
        "action": "experiment",
        "objective": "Verify H2 chemical accuracy",
        "step_index": 1,
        "payload": {"molecule": "H2", "bond_distance": 0.735, "shots": 256, "seed": 7, "max_iterations": 8},
    })
    assert out["status"] == "completed", out
    ev = out["evidence"]
    assert ev["measured"] is True
    assert ev["molecule"] == "H2"
    assert ev["shots"] == 256
    assert ev["backend"] == "qiskit-aer-simulator"
    assert ev["hardware"] is False
    assert ev["energy_ha"] < 0.0
    assert -1.2 < ev["exact_energy_ha"] < -1.1  # H2 STO-3G FCI at 0.735 A
    assert ev["delta_mha"] >= 0.0
    assert ev["chemical_accuracy_limit_mha"] == 1.6
    assert isinstance(ev["claimable"], bool)
    assert ev["result_sha256"]
    # No fabricated ledger job id: the in-process adapter has no job row yet.
    assert not out.get("job_id")


def test_rt02_ml_mission_step_uses_the_real_dataset_registry_rail(tmp_path: Path, monkeypatch):
    """A labeled step trains through datasets -> predictors -> registry.

    The adapter previously imported `kubona.ml.dataset` / `kubona.ml.trainer`
    (neither exists) and called `register()` with the wrong signature, so the
    advertised ML rail could only ever raise ImportError.
    """
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path))
    records = [
        {
            "id": f"rec-{i}", "tenant_id": "default", "kind": "vqe_run",
            "status": "completed" if i % 2 == 0 else "failed",
            "n_qubits": 4, "depth": 6, "shots": 8192,
            "physical_error": 0.003, "budget_usd": 0.0, "backend": "qiskit-aer-simulator",
        }
        for i in range(6)
    ]
    out = _run_bridge_spec({
        "kind": "mission_step",
        "mission_id": "mis_ml_02",
        "domain": "ml",
        "action": "ml",
        "objective": "Train a failure predictor",
        "step_index": 1,
        "payload": {"records": records},
    })
    assert out["status"] == "completed", out
    ev = out["evidence"]
    assert ev["measured"] is True
    assert ev["model_id"].startswith("mdl_")
    assert ev["record_count"] == 6
    assert ev["advisory_only"] is True
    assert 0.0 <= ev["brier_score"] <= 1.0
    assert isinstance(ev["promoted"], bool)
    assert len(ev["dataset_sha256"]) == 64


def test_lacuna_worker_fails_closed_without_network_policy(monkeypatch):
    """The research worker must refuse (not ImportError, not egress) when off."""
    monkeypatch.delenv("KUBONA_LACUNA_ENABLED", raising=False)
    monkeypatch.delenv("KUBONA_AIR_GAPPED", raising=False)
    svc = QuantumBridgeServicer()
    req = SimpleNamespace(spec_json=json.dumps({
        "kind": "pra_worker",
        "worker_kind": "lacuna",
        "payload": {"query": "surface code thresholds", "limit": 3},
    }), session_id="w3-test")
    resp = svc.RunExperiment(req, None)
    # A policy refusal is a structured refusal, not a transport success.
    assert resp.ok is False
    out = json.loads(resp.result_json)
    assert out["success"] is False, out
    assert out["refused"] is True
    assert out["measured"] is False
    assert "disabled" in out["reason"].lower() or "air-gap" in out["reason"].lower()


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
    # In-process QEC evidence carries a run id and an explicit basis; it must
    # never look like a ledger job.
    assert "job_id" not in out
    assert out["evidence"]["run_id"].startswith("qec_step_")
    assert out["evidence"]["evidence_mode"] == "in_process"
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
