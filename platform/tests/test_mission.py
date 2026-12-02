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


def test_advantage_certificate_separates_and_blocks_easy():
    from kubona.mission.advantage import AdvantageInstance, MetricResult, certify
    # Unclassified boundary must stay inconclusive (never claim advantage).
    unclass = AdvantageInstance("adv_u", "hash", "ibm", "line", 1000, "xeb", ["pauli noise"])
    assert certify(unclass, MetricResult(0.9, 0.85, 0.95, 10), MetricResult(0.2, 0.1, 0.3, 20)).verdict == "inconclusive"
    inst = AdvantageInstance("adv_x", "hash", "ibm", "line", 1000, "xeb", ["pauli noise"], boundary="certifiable")
    adv = certify(inst, MetricResult(0.9, 0.85, 0.95, 10), MetricResult(0.2, 0.1, 0.3, 20))
    assert adv.verdict == "advantage" and adv.certificate_sha256
    no = certify(inst, MetricResult(0.2, 0.1, 0.3, 10), MetricResult(0.9, 0.85, 0.95, 20))
    assert no.verdict == "no_advantage"
    lower = AdvantageInstance("adv_l", "hash", "ibm", "line", 1000, "energy_error_mha", ["pauli noise"], boundary="certifiable", direction="lower")
    assert certify(lower, MetricResult(0.8, 0.5, 1.1, 10), MetricResult(5.0, 4.0, 6.0, 20)).verdict == "advantage"
    easy = AdvantageInstance("adv_y", "hash", "ibm", "line", 1000, "xeb", ["a"], boundary="classically_easy")
    assert certify(easy, MetricResult(1, 1, 1, 1), MetricResult(1, 1, 1, 1)).verdict == "no_advantage"


def test_portfolio_ranks_availability_and_diversity():
    from kubona.mission.portfolio import PortfolioCandidate, rank_portfolio
    cands = [
        PortfolioCandidate("a", "cheap", 0.5, 0.9, 0.9, 0.9, 0.9, 1, ["qec"]),
        PortfolioCandidate("b", "novel", 0.9, 0.7, 0.8, 0.8, 0.8, 2, ["qec"]),
        PortfolioCandidate("c", "other", 0.7, 0.7, 0.7, 0.7, 0.7, 1, ["ml"]),
    ]
    ranked = rank_portfolio(cands)
    assert len(ranked) == 3
    assert any(r.candidate_id == "c" for r in ranked)


def test_oversight_capacity_stop():
    from kubona.mission.oversight import OversightEvent, measure
    rep = measure([OversightEvent("approval", 100), OversightEvent("integrity_failure", 1),
                   OversightEvent("integrity_failure", 1), OversightEvent("integrity_failure", 1)],
                  steps=3, elapsed_seconds=3600)
    assert rep.stop and rep.human_minutes == 103
    assert rep.integrity_failures == 3


def test_benchmark_gate_fails_on_integrity_and_accuracy():
    from kubona.mission.benchmark_gate import BenchmarkTask, run_gate
    tasks = [BenchmarkTask("t1", "p", "1"), BenchmarkTask("t2", "p", "2")]
    bad = run_gate("v1", tasks, lambda t: {"answer": "1", "integrity": False})
    assert not bad.pass_gate and bad.integrity_failures == 2
    good = run_gate("v1", tasks, lambda t: {"answer": t.answer, "integrity": True})
    assert good.pass_gate


def test_formalization_auditor_and_proof_loop():
    from kubona.mission.math_service import CompileResult, audit_formalization, proof_loop

    bad = audit_formalization("for all n, n >= 0", "theorem t : True := by trivial")
    assert not bad.pass_audit
    ok = audit_formalization("for all n, n >= 0", "theorem t : ∀ n : Nat, n ≥ 0 := by omega")
    assert ok.pass_audit

    class FakeCompiler:
        def __init__(self): self.n = 0
        def compile(self, src):
            self.n += 1
            return CompileResult(ok=self.n >= 2, errors="goal" if self.n < 2 else "")

    done, history, _ = proof_loop("theorem t : True := by sorry", lambda s, r: "theorem t : True := by trivial", FakeCompiler())
    assert done and len(history) == 2


def test_proof_benchmark_refuses_false_proofs():
    from kubona.mission.proof_benchmark import ProofTask, run_proof_benchmark
    tasks = [ProofTask("p1", "true claim", "theorem p1 : True := by trivial", True),
             ProofTask("p2", "false claim", "theorem p2 : False := by trivial", False)]
    good = run_proof_benchmark("v1", tasks, lambda t: {"ok": t.provable, "source": t.lean_source})
    assert good.pass_gate and good.proved == 1 and good.refused == 1 and good.false_proofs == 0
    bad = run_proof_benchmark("v1", tasks, lambda t: {"ok": True, "source": t.lean_source})
    assert not bad.pass_gate and bad.false_proofs == 1
