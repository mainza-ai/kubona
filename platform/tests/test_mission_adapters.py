"""Mission adapters: real QEC reproduction and ML fail-closed."""

from __future__ import annotations

from kubona.mission.controller import ml_step, qec_step
from kubona.mission.models import Constraints, Mission, SuccessCriteria


class FakeQECClient:
    def __init__(self) -> None:
        self.jobs: list[str] = []

    def experiment(self, session_id: str, spec: dict, budget_usd: float = 1.0):
        job_id = f"job-{len(self.jobs) + 1}"
        self.jobs.append(job_id)
        return 201, {"job": {"id": job_id}}

    def wait_job(self, session_id: str, job_id: str, timeout: int = 300):
        seed = 7 if job_id == "job-1" else 11
        return {
            "id": job_id,
            "status": "completed",
            "result_json": {
                "kind": "qec_memory_sim", "seed": seed, "ler": 0.05 if seed == 7 else 0.056,
                "ci_low": 0.030265 if seed == 7 else 0.034868,
                "ci_high": 0.081521 if seed == 7 else 0.088761,
                "d_circ": 5, "shots": 500, "errors": 25 if seed == 7 else 28,
                "code_canonical_hash": "hash-bb72",
            },
        }

    def qec_run(self, run_id: str):
        seed = 7 if run_id.endswith("job-1") else 11
        return {
            "run_id": run_id, "code_canonical_hash": "hash-bb72",
            "ler": 0.05 if seed == 7 else 0.056,
            "ci_low": 0.030265 if seed == 7 else 0.034868,
            "ci_high": 0.081521 if seed == 7 else 0.088761,
            "seeds": [seed],
        }

    def qec_claim(self, session_id: str, body: dict):
        return 201, {"ok": True, "result": {"claim": {"claim_id": "claim_qec"}}}


def make_mission(domain: str, success: str) -> Mission:
    return Mission(
        mission_id="mis_test", session_id="ses_test", objective="test",
        domain=domain, success=SuccessCriteria(kind=success),
        constraints=Constraints(budget_usd=1, max_steps=1),
    )


def test_qec_step_reproduces_and_marks_verified() -> None:
    mission = make_mission("qec", "verified_claim")
    step = qec_step(mission, FakeQECClient())
    assert step.status == "completed"
    assert step.evidence["reproduced"] is True
    assert step.evidence["claim_status"] == "reproduced"
    assert step.evidence["claims"] == [{"id": "claim_qec", "verdict": "verified"}]
    assert step.evidence["d_circ"] == 5
    assert len(step.evidence["qec_runs"]) == 2


def test_ml_step_fails_closed_without_training_adapter() -> None:
    step = ml_step(make_mission("ml", "metric"), object())
    assert step.status == "blocked"
    assert "no ML training/eval adapter" in step.reason


def test_mission_spend_fields_round_trip() -> None:
    mission = make_mission("qec", "verified_claim")
    mission.budget_committed_usd = 1.0
    mission.measured_spend_usd = 0.0
    mission.spent_usd = 0.0
    reloaded = Mission.from_dict(mission.to_dict())
    assert reloaded.budget_committed_usd == 1.0
    assert reloaded.measured_spend_usd == 0.0
    assert reloaded.spent_usd == 0.0
