"""Tests for the durable autonomous mission runner."""

from __future__ import annotations

import pytest

from kubona.mission import controller
from kubona.mission.controller import run_mission
from kubona.mission.models import Constraints, Mission, MissionStep, SuccessCriteria
from kubona.mission.store import MissionStore


def make_mission(mid="mis_test", **kw):
    return Mission(
        mission_id=mid, session_id="ses_test", objective="test goal",
        domain=kw.get("domain", "experiment"),
        success=SuccessCriteria(kind=kw.get("success", "plan_completed")),
        constraints=Constraints(budget_usd=kw.get("budget", 3), max_steps=kw.get("steps", 2),
                                deadline_seconds=60, max_no_progress=2),
    )


def test_mission_store_roundtrip_and_lease(tmp_path):
    store = MissionStore(tmp_path)
    m = make_mission()
    m.validate()
    store.save(m)
    got = store.load("mis_test")
    assert got.mission_id == "mis_test" and got.status == "draft"
    assert store.acquire("mis_test", "owner-a")
    assert not store.acquire("mis_test", "owner-b")
    store.release("mis_test", "owner-a")
    assert store.acquire("mis_test", "owner-b")


def test_mission_validation_refuses_unbounded_contract(tmp_path):
    with pytest.raises(ValueError):
        make_mission(domain="nope").validate()
    with pytest.raises(ValueError):
        make_mission(budget=-1).validate()
    with pytest.raises(ValueError):
        Mission(mission_id="x", session_id="s", objective="", domain="experiment",
                success=SuccessCriteria("plan_completed"), constraints=Constraints()).validate()


def test_controller_completes_and_checkpoints(tmp_path, monkeypatch):
    store = MissionStore(tmp_path)
    mission = make_mission(steps=2)
    store.save(mission)

    def fake_step(m, client):
        return MissionStep(index=m.checkpoint + 1, action="experiment", status="completed",
                           plan_id=f"plan-{m.checkpoint}", job_id="job-1", claim_ids=["clm-1"])

    monkeypatch.setitem(controller.ADAPTERS, "experiment", fake_step)
    done = run_mission(mission, store=store, client=object())
    assert done.status == "completed"
    assert done.checkpoint == 1
    assert done.report["success"] == "plan completed"
    assert done.evidence_refs == ["clm-1"]


def test_controller_preserves_concrete_blocker(tmp_path, monkeypatch):
    store = MissionStore(tmp_path)
    mission = make_mission(domain="math", success="proof_checked", steps=1)
    store.save(mission)

    def fake_step(m, client):
        return MissionStep(index=1, action="math_proof", status="blocked",
                           reason="proof synthesis/attestation is unavailable")

    monkeypatch.setitem(controller.ADAPTERS, "math", fake_step)
    done = run_mission(mission, store=store, client=object())
    assert done.status == "blocked"
    assert "proof synthesis" in done.blocker


def test_controller_step_cap_blocks_without_success(tmp_path, monkeypatch):
    store = MissionStore(tmp_path)
    mission = make_mission(steps=2, success="verified_claim")
    store.save(mission)

    def fake_step(m, client):
        return MissionStep(index=m.checkpoint + 1, action="experiment", status="completed",
                           plan_id="p", job_id="j", evidence={"claims": [{"id": "c", "verdict": "contested"}]})

    monkeypatch.setitem(controller.ADAPTERS, "experiment", fake_step)
    done = run_mission(mission, store=store, client=object())
    assert done.status == "blocked"
    assert "step cap" in done.blocker


def test_resume_continues_from_checkpoint(tmp_path, monkeypatch):
    store = MissionStore(tmp_path)
    mission = make_mission(steps=2, success="verified_claim")
    store.save(mission)
    calls = {"n": 0}

    def fake_step(m, client):
        calls["n"] += 1
        return MissionStep(index=m.checkpoint + 1, action="experiment", status="completed",
                           plan_id="p", job_id="j", evidence={"claims": [{"id": "c", "verdict": "contested"}]})

    monkeypatch.setitem(controller.ADAPTERS, "experiment", fake_step)
    first = run_mission(mission, store=store, client=object(), max_steps=1)
    assert first.status == "blocked" and first.checkpoint == 1
    first.status = "running"  # same transition the CLI resume performs
    second = run_mission(first, store=store, client=object(), max_steps=2)
    assert second.checkpoint == 2
    assert calls["n"] == 2

class _RiskClient:
    def generate_hypotheses(self, *_):
        return 201, {"hypotheses": [{"id": "h1", "spec_patch": {"layers_delta": 1}}]}
    def tournament(self, *_, **__):
        return {"ranking": [{"id": "h1"}]}
    def shortlist(self, *_):
        return None
    def create_plan(self, *_):
        return 201, {"plan": {"id": "p1"}}
    def execute_plan(self, *_):
        return 403, {"code": "risk_approval_required", "message": "high-risk plan requires approval"}
    def claims(self, *_):
        return []


def test_experiment_adapter_respects_risk_approval(tmp_path):
    from kubona.mission.controller import experiment_step
    step = experiment_step(make_mission(), _RiskClient())
    assert step.status == "blocked"
    assert step.reason.startswith("human approval required")
