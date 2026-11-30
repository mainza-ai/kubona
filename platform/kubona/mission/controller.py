"""Bounded mission controller and domain adapters."""

from __future__ import annotations

import json
import os
import shlex
import shutil
import subprocess
import time
from datetime import datetime, timezone

from kubona.mission.client import KubonaClient
from kubona.mission.models import Mission, MissionStep
from kubona.mission.portfolio import PortfolioCandidate, rank_portfolio
from kubona.mission.store import MissionStore

OWNER = f"pid-{os.getpid()}"


def _now() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def _claim_verified(claims: list[dict]) -> bool:
    return any((c.get("verdict") or "").lower() == "verified" for c in claims)


def experiment_step(mission: Mission, client: KubonaClient) -> MissionStep:
    step = MissionStep(index=mission.checkpoint + 1, action="experiment", status="running", started_at=_now())
    code, gen = client.generate_hypotheses(mission.session_id, mission.objective)
    if code != 201:
        step.status, step.reason = "blocked", f"hypothesis generation refused: {code} {gen}"
        return step
    hyps = gen.get("hypotheses", [])
    # Availability-aware reranking before the tournament ordering. Scores are
    # v1 heuristics: executable spec patches are available; novelty is not
    # upgraded when unmeasured.
    pcs = []
    for h in hyps:
        pid = h.get("id")
        if not pid:
            continue
        pcs.append(PortfolioCandidate(
            candidate_id=pid, title=h.get("statement", "")[:120],
            cognitive_availability=0.7 if h.get("novelty_status") == "measured" else 0.5,
            execution_availability=0.9 if h.get("spec_patch") else 0.6,
            feasibility=0.9 if h.get("spec_patch") else 0.5,
            falsifiability=1.0 if h.get("falsifier") else 0.2,
            evidence=0.6 if h.get("literature") else 0.4,
            cost_usd=1.0, tags=[h.get("experiment_kind", "unknown")]))
    ranked_portfolio = rank_portfolio(pcs)
    tour = client.tournament(mission.session_id, rounds=3)
    tour_order = [r.get("id") for r in tour.get("ranking", []) if r.get("id")]
    order = [r.candidate_id for r in ranked_portfolio]
    order = [i for i in order if i in tour_order] + [i for i in order if i not in tour_order]
    by_id = {h.get("id"): h for h in hyps}
    target = next((by_id[i] for i in order if i in by_id and by_id[i].get("spec_patch")), None)
    if target is None:
        target = next((h for h in hyps if h.get("spec_patch")), None)
    if target is None:
        target = next((h for h in hyps if h.get("id")), None)
    if target is None:
        step.status, step.reason = "blocked", "no hypothesis was generated"
        return step
    client.shortlist(mission.session_id, target["id"])
    step.evidence["hypothesis_id"] = target["id"]
    remaining = max(0.0, mission.constraints.budget_usd - mission.spent_usd)
    if remaining <= 0:
        step.status, step.reason = "blocked", "mission budget exhausted"
        return step
    code, created = client.create_plan(mission.session_id, target["id"], min(1.0, remaining))
    plan = created.get("plan", {}) if isinstance(created, dict) else {}
    pid = plan.get("id")
    if code != 201 or not pid:
        step.status, step.reason = "blocked", f"plan create refused: {code} {created}"
        return step
    step.plan_id = pid
    code, run = client.execute_plan(mission.session_id, pid)
    if code != 200:
        reason = str(run.get("code") or "")
        step.status = "blocked"
        step.reason = ("human approval required: " + str(run.get("message") or "risk gate refused")
                       if "approval" in reason or "risk" in reason
                       else f"plan execute refused: {code} {run}")
        return step
    settled = client.wait_plan(mission.session_id, pid)
    step.status = "completed" if settled.get("status") == "completed" else "failed"
    step.job_id = settled.get("job_id", "")
    step.evidence["plan_status"] = settled.get("status")
    claims = client.claims(mission.session_id)
    step.claim_ids = [c.get("id", "") for c in claims if c.get("id")]
    step.evidence["claims"] = [{"id": c.get("id"), "verdict": c.get("verdict")} for c in claims[-5:]]
    step.reason = "" if step.status == "completed" else f"plan ended {settled.get('status')}"
    step.ended_at = _now()
    return step


def math_step(mission: Mission, client: KubonaClient) -> MissionStep:
    """Run a pre-existing Lean comparator challenge, never synthesize a fake proof."""
    step = MissionStep(index=mission.checkpoint + 1, action="math_proof", status="running", started_at=_now())
    challenge = str(mission.success.value or "").strip()
    if not challenge:
        step.status, step.reason = "blocked", "math mission requires a comparator challenge name"
        return step
    priv = os.environ.get("KUBONA_COMPARATOR_PRIVKEY_HEX", "").strip()
    lean_dir = os.environ.get("KUBONA_LEAN_DIR", "submodules/math/lean")
    version = os.environ.get("KUBONA_LEAN_VERSION", "").strip()
    image = os.environ.get("KUBONA_LEAN_IMAGE", "").strip()
    if not version and image.startswith("kubona-lean:"):
        version = image.split(":", 1)[1]
    version = version or "4.34.1"
    image = image or f"kubona-lean:{version}"
    if not priv:
        step.status = "blocked"
        step.reason = "proof synthesis/attestation is unavailable: KUBONA_COMPARATOR_PRIVKEY_HEX not set"
        return step
    if not shutil.which("docker"):
        step.status, step.reason = "blocked", "Docker is unavailable; Lean kernel cannot run"
        return step
    cmd = [os.environ.get("KUBONA_PYTHON", "python3"), "-m", "kubona.eval.comparator_cli",
           "--challenge", challenge, "--session", mission.session_id,
           "--lean-dir", lean_dir, "--image", image, "--toolchain", version]
    proc = subprocess.run(cmd, capture_output=True, text=True, timeout=1800)
    if proc.returncode != 0:
        step.status, step.reason = "blocked", f"comparator refused: {proc.stderr.strip()[:500]}"
        return step
    try:
        attestation = json.loads(proc.stdout)
    except Exception as e:
        step.status, step.reason = "blocked", f"comparator output unreadable: {e}"
        return step
    code, out = client.post_formal_attestation(mission.session_id, attestation)
    step.status = "completed" if code in (200, 201) else "failed"
    step.evidence["attestation"] = {"challenge": challenge, "verdict": attestation.get("payload", {}).get("verdict")}
    step.reason = "" if step.status == "completed" else f"attestation refused: {code} {out}"
    step.ended_at = _now()
    return step


def advantage_step(mission: Mission, client: KubonaClient) -> MissionStep:
    """Run a configured classical challenger; never claim advantage without one."""
    step = MissionStep(index=mission.checkpoint + 1, action="advantage", status="running", started_at=_now())
    cmd = os.environ.get("KUBONA_ADVANTAGE_CHALLENGER_CMD", "").strip()
    if not cmd:
        step.status = "blocked"
        step.reason = "no advantage certifier/classical challenger is configured; refusing to claim advantage"
        return step
    proc = subprocess.run(shlex.split(cmd), capture_output=True, text=True, timeout=1800)
    if proc.returncode != 0:
        step.status, step.reason = "blocked", f"classical challenger failed: {proc.stderr.strip()[:500]}"
        return step
    try:
        out = json.loads(proc.stdout)
    except Exception as e:
        step.status, step.reason = "blocked", f"challenger output unreadable: {e}"
        return step
    step.evidence["challenger"] = out
    if out.get("advantage") is True and out.get("classical_challenged") is True:
        step.status = "completed"
    else:
        step.status = "blocked"
        step.reason = "challenger did not certify advantage against the classical baseline"
    step.ended_at = _now()
    return step


ADAPTERS = {
    "experiment": experiment_step,
    "ml": experiment_step,
    "qec": experiment_step,
    "math": math_step,
    "advantage": advantage_step,
}


def _success(mission: Mission) -> tuple[bool, str]:
    kind = mission.success.kind
    if kind == "plan_completed":
        return any(s.status == "completed" and s.plan_id for s in mission.steps), "plan completed"
    if kind == "verified_claim":
        claims = [c for s in mission.steps for c in s.evidence.get("claims", [])]
        return any((c.get("verdict") or "").lower() == "verified" for c in claims), "verified claim"
    if kind == "proof_checked":
        return any(s.action == "math_proof" and s.status == "completed" for s in mission.steps), "kernel proof attested"
    if kind == "advantage_certified":
        return any(s.action == "advantage" and s.status == "completed" for s in mission.steps), "advantage certified"
    if kind == "metric":
        return False, "metric success is not configured"
    return False, "unknown success criterion"


def _sign_report(report: dict) -> None:
    """Sign the report with the configured reviewer key, or mark it unsigned."""
    import hashlib
    material = json.dumps(report, sort_keys=True, separators=(",", ":")).encode()
    report["report_sha256"] = hashlib.sha256(material).hexdigest()
    priv = os.environ.get("KUBONA_REVIEWER_PRIVKEY_HEX", "").strip()
    if not priv:
        report["signed"] = False
        return
    try:
        from nacl.signing import SigningKey
        key = SigningKey(bytes.fromhex(priv))
        sig = key.sign(material).signature
        report["signed"] = True
        report["signature_hex"] = sig.hex()
        report["signer_pubkey_hex"] = key.verify_key.encode().hex()
    except Exception as e:  # malformed key refuses to claim a signature
        report["signed"] = False
        report["signature_error"] = str(e)[:200]


def run_mission(mission: Mission, *, store: MissionStore | None = None, client: KubonaClient | None = None,
                max_steps: int | None = None, on_step=None) -> Mission:
    store = store or MissionStore()
    client = client or KubonaClient()
    if mission.status in ("paused", "aborted", "completed", "blocked"):
        return mission
    if not store.acquire(mission.mission_id, OWNER, ttl_seconds=max(60, mission.constraints.deadline_seconds)):
        mission.status = "blocked"
        mission.blocker = "mission is leased by another runner"
        store.save(mission)
        return mission
    started = time.time()
    mission.status = "running"
    store.save(mission)
    adapter = ADAPTERS.get(mission.domain)
    if adapter is None:
        mission.status, mission.blocker = "blocked", f"no adapter for domain {mission.domain!r}"
        store.save(mission)
        store.release(mission.mission_id, OWNER)
        return mission
    limit = max_steps if max_steps is not None else mission.constraints.max_steps
    no_progress = 0
    try:
        while mission.checkpoint < limit:
            cur = store.load(mission.mission_id)
            if cur.status in ("paused", "aborted", "blocked", "completed"):
                return cur
            if time.time() - started > mission.constraints.deadline_seconds:
                mission.status, mission.blocker = "blocked", "mission deadline exceeded"
                break
            step = adapter(mission, client)
            mission.steps.append(step)
            mission.checkpoint += 1
            mission.spent_usd += 1.0 if step.status in ("completed", "failed") and step.plan_id else 0.0
            if step.claim_ids:
                mission.evidence_refs.extend(x for x in step.claim_ids if x not in mission.evidence_refs)
            if step.status in ("blocked", "failed"):
                no_progress += 1
            else:
                no_progress = 0
            ok, why = _success(mission)
            if ok:
                mission.status = "completed"
                mission.report = {"success": why, "steps": len(mission.steps),
                                  "spent_usd": mission.spent_usd, "evidence": mission.evidence_refs}
                break
            if step.status == "blocked":
                mission.status = "waiting_approval" if step.reason.startswith("human approval required") else "blocked"
                mission.blocker = step.reason or "mission step blocked"
                break
            if no_progress >= mission.constraints.max_no_progress:
                mission.status = "blocked"
                mission.blocker = step.reason or "no progress after repeated steps"
                break
            if mission.spent_usd >= mission.constraints.budget_usd:
                mission.status = "blocked"
                mission.blocker = "mission budget exhausted"
                break
            store.save(mission)
            if on_step:
                on_step(mission, step)
        if mission.status == "running":
            mission.status = "blocked"
            mission.blocker = "mission step cap reached without satisfying success criteria"
    finally:
        mission.report.setdefault("objective", mission.objective)
        mission.report.setdefault("domain", mission.domain)
        mission.report.setdefault("status", mission.status)
        mission.report.setdefault("blocker", mission.blocker)
        mission.report.setdefault("steps", len(mission.steps))
        mission.report.setdefault("spent_usd", mission.spent_usd)
        mission.report.setdefault("elapsed_seconds", round(time.time() - started, 3))
        mission.report.setdefault("oversight", {
            "approvals_required": sum(1 for st in mission.steps if st.reason.startswith("human approval required")),
            "human_minutes": None,
            "measured": False,
            "note": "human minutes are not instrumented yet; approval count is measured",
        })
        _sign_report(mission.report)
        store.save(mission)
        store.release(mission.mission_id, OWNER)
    return mission
