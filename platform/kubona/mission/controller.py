"""Bounded mission controller and domain adapters."""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import json
import os
import shlex
import shutil
import subprocess
import time
from datetime import datetime, timezone

from kubona.mission.advantage import AdvantageInstance, MetricResult, certify as certify_advantage
from kubona.mission.client import KubonaClient
from kubona.mission.models import Mission, MissionStep
from kubona.mission.oversight import OversightEvent, measure as measure_oversight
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
    # Blend Elo tournament rank and availability-aware portfolio rank (P2-03)
    # rather than silently discarding Elo ordering.
    port_rank = {r.candidate_id: idx for idx, r in enumerate(ranked_portfolio)}
    elo_rank = {cid: idx for idx, cid in enumerate(tour_order)}
    all_ids = list(dict.fromkeys([r.candidate_id for r in ranked_portfolio] + tour_order))
    fallback_rank = len(all_ids)
    order = sorted(
        all_ids,
        key=lambda cid: (
            0.5 * port_rank.get(cid, fallback_rank) + 0.5 * elo_rank.get(cid, fallback_rank),
            elo_rank.get(cid, fallback_rank),
            port_rank.get(cid, fallback_rank),
        ),
    )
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
    remaining = max(0.0, mission.constraints.budget_usd - mission.budget_committed_usd)
    if remaining <= 0:
        step.status, step.reason = "blocked", "mission budget exhausted"
        return step
    plan_budget = min(1.0, remaining)
    code, created = client.create_plan(mission.session_id, target["id"], plan_budget)
    plan = created.get("plan", {}) if isinstance(created, dict) else {}
    pid = plan.get("id")
    if code != 201 or not pid:
        step.status, step.reason = "blocked", f"plan create refused: {code} {created}"
        return step
    step.plan_id = pid
    step.evidence["budget_committed_usd"] = plan_budget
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


DEFAULT_QEC_SPEC = {
    "kind": "qec_memory_sim",
    "family": "bb", "ell": 6, "m": 6,
    "a_terms": [[3, 0], [0, 1], [0, 2]],
    "b_terms": [[0, 3], [1, 0], [2, 0]],
    "code_name": "bravyi2024_bb_72_12_6",
    "noise_model": "si1000", "physical_error_rate": 0.003,
    "rounds": 2, "shots": 500, "decoder": "auto",
    "schedule": "serial", "basis": "z", "per_layer_idle": True,
}


def qec_step(mission: Mission, client: KubonaClient) -> MissionStep:
    """Run a real QEC memory experiment twice and record a reproduction claim.

    A single measured run is `executed`; two seeds with overlapping Wilson
    intervals and a verified circuit distance are `reproduced`. The mission
    never relabels a VQE run as QEC and never marks a one-shot result verified.
    """
    step = MissionStep(index=mission.checkpoint + 1, action="qec", status="running", started_at=_now())
    spec = dict(DEFAULT_QEC_SPEC)
    if isinstance(mission.success.value, str) and mission.success.value.strip().startswith("{"):
        try:
            override = json.loads(mission.success.value)
            if isinstance(override, dict):
                spec.update(override)
        except json.JSONDecodeError:
            pass
    runs: list[dict] = []
    job_ids: list[str] = []
    run_ids: list[str] = []
    remaining = max(0.0, mission.constraints.budget_usd - mission.budget_committed_usd)
    if remaining <= 0:
        step.status, step.reason = "blocked", "mission budget exhausted"
        step.ended_at = _now()
        return step
    per_run_ceiling = min(1.0, remaining / 2.0)
    committed = 0.0
    for seed in (7, 11):
        job_spec = dict(spec)
        job_spec["seed"] = seed
        code, created = client.experiment(mission.session_id, job_spec, per_run_ceiling)
        job = (created.get("job") or {}) if isinstance(created, dict) else {}
        job_id = job.get("id")
        if code not in (200, 201) or not job_id:
            step.status = "blocked"
            step.reason = f"QEC experiment refused: {code} {created}"
            step.evidence["budget_committed_usd"] = committed
            step.ended_at = _now()
            return step
        committed += per_run_ceiling
        settled = client.wait_job(mission.session_id, job_id)
        if str(settled.get("status", "")).lower() != "completed":
            from kubona.mission.blame import classify_failure

            step.status = "failed"
            step.reason = f"QEC job {job_id} ended {settled.get('status')}"
            verdict = classify_failure(step.reason, completed_cleanly=False)
            step.evidence["blame"] = {
                "layer": verdict.layer,
                "action": verdict.action,
                "should_mutate_code": verdict.should_mutate_code,
                "should_retry_identical": verdict.should_retry_identical,
            }
            step.evidence["budget_committed_usd"] = committed
            step.ended_at = _now()
            return step
        run_id = f"qec_{job_id}"
        run = client.qec_run(run_id)
        result = settled.get("result_json") or settled.get("result") or {}
        runs.append({**result, **run})
        job_ids.append(job_id)
        run_ids.append(run_id)
    # Fail closed if Wilson CIs or d_circ are missing (never coerce missing CIs to 0.0).
    lers = [float(r["ler"]) for r in runs if r.get("ler") is not None]
    raw_los = [r.get("ci_low") for r in runs]
    raw_his = [r.get("ci_high") for r in runs]
    has_both_cis = len(runs) >= 2 and all(v is not None for v in raw_los) and all(v is not None for v in raw_his)
    los = [float(v) for v in raw_los] if has_both_cis else []
    his = [float(v) for v in raw_his] if has_both_cis else []
    d_circ = runs[0].get("d_circ") if runs else None
    overlap = bool(has_both_cis and not (los[0] > his[1] or los[1] > his[0]))
    reproduced = bool(
        has_both_cis
        and len(lers) >= 2
        and isinstance(d_circ, (int, float))
        and d_circ > 0
        and overlap
        and len({r.get("seed") for r in runs}) >= 2
    )
    claim_status = "reproduced" if reproduced else "executed"
    subject = f"code:{runs[0].get('code_canonical_hash') or spec.get('code_name')}"
    claim_body: dict = {
        "subject": subject, "predicate": "logical_error_rate", "polarity": "positive",
        "value": lers[0] if lers else 0.0,
        "evidence_run_ids": run_ids, "status": claim_status,
        "author": "mission-runner", "conditions": {"noise_model": spec.get("noise_model"), "rounds": spec.get("rounds")},
    }
    if has_both_cis:
        claim_body["ci_low"] = los[0]
        claim_body["ci_high"] = his[0]
    code, claim_out = client.qec_claim(mission.session_id, claim_body)
    claim = ((claim_out.get("result") or {}).get("claim") or {}) if isinstance(claim_out, dict) else {}
    claim_id = claim.get("claim_id") or claim.get("id") or ""
    if code != 201 or not claim_id:
        step.status = "blocked"
        step.reason = f"QEC claim refused: {code} {claim_out}"
        step.evidence["budget_committed_usd"] = committed
        step.ended_at = _now()
        return step
    step.job_id = job_ids[-1]
    step.claim_ids = [claim_id]
    step.evidence.update({
        "qec_runs": run_ids, "job_ids": job_ids, "seeds": [7, 11],
        "lers": lers, "ci": list(zip(los, his)) if has_both_cis else [], "d_circ": d_circ,
        "reproduced": reproduced, "claim_status": claim_status,
        "budget_committed_usd": committed,
        "claims": [{"id": claim_id, "verdict": "verified" if reproduced else claim_status}],
        "metric": {"name": "logical_error_rate", "value": lers[0] if lers else None, "target": mission.success.value if isinstance(mission.success.value, (int, float)) else None},
    })
    step.status = "completed"
    step.reason = "" if reproduced else "one-shot QEC result recorded; reproduction gate not met"
    step.ended_at = _now()
    return step


def ml_step(mission: Mission, client: KubonaClient) -> MissionStep:
    """Execute a real, eval-gated Kubona ML Spine step (R2/R3).

    Fails closed when fewer than 4 labeled dataset records are supplied — never
    relabeling a VQE run or fabricating synthetic metrics. When records are
    available (via ``mission.success.value`` JSON or ``client.ml_records``),
    builds a content-addressed temporal dataset, trains a calibrated advisory
    predictor, registers its ModelCard, and promotes ONLY if Brier/ECE gates pass.
    """
    import tempfile
    from pathlib import Path

    step = MissionStep(index=mission.checkpoint + 1, action="ml", status="running", started_at=_now())
    records: list[dict] = []
    task = "failure_probability"
    registry_dir: str | None = None

    if isinstance(mission.success.value, str) and mission.success.value.strip().startswith("{"):
        try:
            cfg = json.loads(mission.success.value)
            if isinstance(cfg, dict):
                if isinstance(cfg.get("records"), list):
                    records = cfg["records"]
                if isinstance(cfg.get("task"), str) and cfg["task"].strip():
                    task = cfg["task"].strip()
                if isinstance(cfg.get("registry_dir"), str) and cfg["registry_dir"].strip():
                    registry_dir = cfg["registry_dir"].strip()
        except json.JSONDecodeError:
            pass
    if not records and callable(getattr(client, "ml_records", None)):
        try:
            fetched = client.ml_records(mission.session_id)
            if isinstance(fetched, list):
                records = fetched
        except Exception:
            records = []

    if len(records) < 4:
        step.status = "blocked"
        step.reason = (
            "no ML training/eval adapter dataset configured (>=4 labeled session records required): "
            "the mission runner will not relabel a VQE run as ML."
        )
        step.ended_at = _now()
        return step

    from kubona.ml import (
        ModelRegistry,
        PromotionRefusedError,
        build_experiment_dataset,
        train_advisory_predictor,
    )

    tenant_id = str(records[0].get("tenant_id") or mission.session_id or "default")
    manifest = build_experiment_dataset(records, tenant_id=tenant_id, task=task)
    model, metrics = train_advisory_predictor(manifest)

    reg_path = Path(registry_dir) if registry_dir else Path(tempfile.gettempdir()) / "kubona-ml-registry" / tenant_id
    registry = ModelRegistry(reg_path)
    card = registry.register(
        task=task,
        tenant_id=tenant_id,
        dataset_id=manifest.dataset_id,
        dataset_sha256=manifest.content_sha256,
        weights=model.to_weights_dict(),
        brier_score=metrics["brier_score"],
        ece=metrics["ece"],
        accuracy=metrics["accuracy"],
        advisory_only=True,
        notes=f"mission {mission.mission_id} step {step.index}",
    )
    promoted = False
    promo_note = "promoted"
    try:
        card = registry.promote(task, card.model_id)
        promoted = True
    except PromotionRefusedError as exc:
        promo_note = str(exc)

    step.status = "completed"
    step.reason = "" if promoted else f"model registered as unpromoted candidate: {promo_note}"
    step.evidence.update({
        "dataset": manifest.to_metadata(),
        "metrics": metrics,
        "model_card": card.to_dict(),
        "promoted": promoted,
        "advisory_only": True,
        "claims": [{"id": card.model_id, "verdict": "verified" if promoted else "contested"}],
    })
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
    # Wire advantage.certify() whenever structured hardware/classical intervals are provided.
    if isinstance(out.get("hardware"), dict) and isinstance(out.get("classical"), dict):
        inst = AdvantageInstance(
            instance_id=str(out.get("instance_id") or f"adv_{mission.mission_id}"),
            circuit_hash=str(out.get("circuit_hash") or "unspecified"),
            backend=str(out.get("backend") or "unknown"),
            layout=str(out.get("layout") or "default"),
            shots=max(1, int(out.get("shots") or 1024)),
            metric=str(out.get("metric") or "score"),
            assumptions=list(out.get("assumptions") or ["measured hardware vs classical challenger"]),
            boundary=str(out.get("boundary") or "unclassified"),
            direction=str(out.get("direction") or "higher"),
        )
        hw = MetricResult(**out["hardware"])
        cl = MetricResult(**out["classical"])
        cert = certify_advantage(inst, hw, cl)
        step.evidence["certificate"] = cert.__dict__
        if cert.verdict == "advantage":
            step.status = "completed"
        else:
            step.status = "blocked"
            step.reason = cert.reason
    elif out.get("advantage") is True and out.get("classical_challenged") is True:
        step.status = "completed"
    else:
        step.status = "blocked"
        step.reason = "challenger did not certify advantage against the classical baseline"
    step.ended_at = _now()
    return step


ADAPTERS = {
    "experiment": experiment_step,
    "ml": ml_step,
    "qec": qec_step,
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
        target = mission.success.value
        if not isinstance(target, (int, float)):
            return False, "metric success requires numeric target value"
        tol = mission.success.tolerance
        for st in reversed(mission.steps):
            m = st.evidence.get("metric")
            if isinstance(m, dict) and isinstance(m.get("value"), (int, float)):
                val = float(m["value"])
                if tol is not None:
                    if abs(val - float(target)) <= float(tol):
                        return True, f"metric {m.get('name', 'value')}={val} within {tol} of {target}"
                elif val <= float(target):
                    return True, f"metric {m.get('name', 'value')}={val} <= {target}"
        return False, "metric target not yet met"
    return False, "unknown success criterion"


def _sign_report(report: dict) -> None:
    """Sign the report with the configured reviewer key, or mark it unsigned."""
    material = json.dumps(report, sort_keys=True, separators=(",", ":")).encode()
    report["report_sha256"] = hash_sha256_hex(material)
    keyring = os.environ.get("KUBONA_KEYRING_PATH", "").strip()
    priv = os.environ.get("KUBONA_REVIEWER_PRIVKEY_HEX", "").strip()
    if not keyring and not priv:
        report["signed"] = False
        return
    try:
        from kubona.crypto import ed25519_from_seed, ed25519_public_bytes, sign_ed25519
        if keyring:
            from kubona.crypto.keyring import resolve_ed25519_seed
            seed = resolve_ed25519_seed("reviewer", "KUBONA_REVIEWER_PRIVKEY_HEX")
        else:
            seed = bytes.fromhex(priv)
        key = ed25519_from_seed(seed)
        sig = sign_ed25519(key, material)
        report["signed"] = True
        report["signature_hex"] = sig.hex()
        report["signer_pubkey_hex"] = ed25519_public_bytes(key).hex()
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
        # P0-05: NEVER overwrite the active owner's mission state on failed lease!
        mission.status = "blocked"
        mission.blocker = "mission is leased by another runner"
        return mission
    started = time.time()
    mission.status = "running"
    if mission.spend_baseline_usd is None and mission.measured_spend_usd is None:
        try:
            session = client.session(mission.session_id)
            mission.spend_baseline_usd = float(session.get("current_spend_usd") or 0.0)
        except Exception:  # noqa: BLE001 - baseline is recorded at report time
            pass
    store.save(mission)
    adapter = ADAPTERS.get(mission.domain)
    if adapter is None:
        mission.status, mission.blocker = "blocked", f"no adapter for domain {mission.domain!r}"
        store.save(mission)
        store.release(mission.mission_id, OWNER)
        return mission
    limit = max_steps if max_steps is not None else mission.constraints.max_steps
    no_progress = 0
    externally_halted = False
    try:
        while mission.checkpoint < limit:
            cur = store.load(mission.mission_id)
            if cur.status in ("paused", "aborted", "blocked", "completed"):
                # P0-05: sync mission = cur so finally: preserves external pause/abort!
                mission = cur
                externally_halted = True
                return cur
            if time.time() - started > mission.constraints.deadline_seconds:
                mission.status, mission.blocker = "blocked", "mission deadline exceeded"
                break
            step = adapter(mission, client)
            mission.steps.append(step)
            mission.checkpoint += 1
            step_committed = step.evidence.get("budget_committed_usd")
            if isinstance(step_committed, (int, float)) and step_committed > 0:
                mission.budget_committed_usd = round(mission.budget_committed_usd + float(step_committed), 6)
            elif step.status in ("completed", "failed") and step.plan_id:
                mission.budget_committed_usd = round(mission.budget_committed_usd + 1.0, 6)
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
                                  "budget_committed_usd": mission.budget_committed_usd,
                                  "evidence": mission.evidence_refs}
                break
            if step.status == "blocked":
                mission.status = "waiting_approval" if step.reason.startswith("human approval required") else "blocked"
                mission.blocker = step.reason or "mission step blocked"
                break
            if no_progress >= mission.constraints.max_no_progress:
                mission.status = "blocked"
                mission.blocker = step.reason or "no progress after repeated steps"
                break
            if mission.budget_committed_usd >= mission.constraints.budget_usd:
                mission.status = "blocked"
                mission.blocker = "mission budget exhausted"
                break
            # Re-check disk status before saving so an external pause/abort
            # issued while the step was running is never overwritten.
            try:
                latest = store.load(mission.mission_id)
                if latest.status in ("paused", "aborted"):
                    mission.status = latest.status
                    mission.blocker = latest.blocker or mission.blocker
                    externally_halted = True
                    store.save(mission)
                    return mission
            except Exception:
                pass
            store.save(mission)
            if on_step:
                on_step(mission, step)
        if not externally_halted and mission.status == "running":
            mission.status = "blocked"
            mission.blocker = "mission step cap reached without satisfying success criteria"
    finally:
        mission.report.setdefault("objective", mission.objective)
        mission.report.setdefault("domain", mission.domain)
        mission.report["status"] = mission.status
        mission.report["blocker"] = mission.blocker
        mission.report["steps"] = len(mission.steps)
        # Spend is measured against the session ledger, not the admitted
        # ceiling. A killed or failed session read leaves None + the error;
        # it never reports zero as if measured.
        try:
            session = client.session(mission.session_id)
            current = float(session.get("current_spend_usd") or 0.0)
            if mission.spend_baseline_usd is None:
                # Baseline was unavailable at start; cannot compute delta accurately.
                mission.report["measured_spend_usd"] = None
                mission.report["spend_basis"] = "baseline_unavailable"
                mission.report["session_spend_end_usd"] = current
            else:
                mission.measured_spend_usd = round(max(0.0, current - mission.spend_baseline_usd), 6)
                mission.spent_usd = mission.measured_spend_usd
                mission.report["measured_spend_usd"] = mission.measured_spend_usd
                mission.report["spend_basis"] = "session_ledger_delta"
                mission.report["spend_baseline_usd"] = mission.spend_baseline_usd
        except Exception as exc:  # noqa: BLE001 - report the failure, never fake $0
            mission.report["measured_spend_usd"] = None
            mission.report["spend_measurement_error"] = str(exc)[:200]
            mission.report["spend_basis"] = "unavailable"
        mission.report["budget_committed_usd"] = mission.budget_committed_usd
        mission.report["spent_usd"] = mission.spent_usd
        elapsed = round(time.time() - started, 3)
        mission.report.setdefault("elapsed_seconds", elapsed)
        oversight_events = [
            OversightEvent(kind="approval", minutes=0.0, decision="required", at_step=st.index)
            for st in mission.steps
            if st.reason.startswith("human approval required")
        ]
        ov_rep = measure_oversight(oversight_events, steps=len(mission.steps), elapsed_seconds=max(elapsed, 0.001))
        mission.report["oversight"] = {
            "events": ov_rep.events,
            "approvals_required": ov_rep.approvals,
            "overrides": ov_rep.overrides,
            "integrity_failures": ov_rep.integrity_failures,
            "approvals_per_hour": ov_rep.approvals_per_hour,
            "stop_triggered": ov_rep.stop,
            "stop_reasons": ov_rep.reasons,
            "human_minutes": None,
            "measured": False,
            "note": "approval counts and rates are measured via oversight.measure; human minutes remain uninstrumented (null)",
        }
        _sign_report(mission.report)
        store.save(mission)
        store.release(mission.mission_id, OWNER)
    return mission
