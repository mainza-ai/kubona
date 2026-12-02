"""CLI for autonomous scientific missions."""

from __future__ import annotations

import argparse
import json
import sys
import uuid

from kubona.mission.benchmark_gate import load_manifest, run_gate
from kubona.mission.client import KubonaClient
from kubona.mission.controller import run_mission
from kubona.mission.models import Constraints, Mission, SuccessCriteria
from kubona.mission.store import MissionStore


def _print(obj) -> None:
    json.dump(obj, sys.stdout, indent=2, sort_keys=True)
    sys.stdout.write("\n")


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(prog="kubona-mission")
    sub = ap.add_subparsers(dest="cmd", required=True)

    start = sub.add_parser("start")
    start.add_argument("--objective", required=True)
    start.add_argument("--domain", default="experiment",
                       choices=["experiment", "qec", "math", "advantage", "ml"])
    start.add_argument("--success", default="plan_completed",
                       choices=["plan_completed", "verified_claim", "proof_checked", "advantage_certified", "metric"])
    start.add_argument("--success-value", default="")
    start.add_argument("--budget", type=float, default=5.0)
    start.add_argument("--max-steps", type=int, default=5)
    start.add_argument("--deadline", type=int, default=3600)
    start.add_argument("--session-id", default="")
    start.add_argument("--json", action="store_true")

    status = sub.add_parser("status")
    status.add_argument("mission_id")
    status.add_argument("--json", action="store_true")
    sub.add_parser("list")
    stop = sub.add_parser("stop")
    stop.add_argument("mission_id")
    resume = sub.add_parser("resume")
    resume.add_argument("mission_id")
    resume.add_argument("--max-steps", type=int, default=0)
    bench = sub.add_parser("benchmark-gate")
    bench.add_argument("--manifest", required=True)
    bench.add_argument("--min-accuracy", type=float, default=0.5)
    bench.add_argument("--max-cost", type=float, default=100.0)
    pbench = sub.add_parser("proof-benchmark")
    pbench.add_argument("--manifest", required=True)
    pbench.add_argument("--min-proved", type=int, default=1)
    pbench.add_argument("--max-false-proofs", type=int, default=0)

    args = ap.parse_args(argv)
    store = MissionStore()
    client = KubonaClient()

    if args.cmd == "start":
        created_new = not bool(args.session_id)
        sid = args.session_id or client.create_session(f"mission: {args.objective[:60]}")
        # P1-01: never silently escalate an existing session's autonomy to 'act';
        # only configure autonomy on freshly created mission sessions.
        if created_new:
            client.set_autonomy(sid, args.budget)
        mission = Mission(
            mission_id="mis_" + uuid.uuid4().hex[:12],
            session_id=sid,
            objective=args.objective,
            domain=args.domain,
            success=SuccessCriteria(kind=args.success, value=args.success_value or None),
            constraints=Constraints(budget_usd=args.budget, max_steps=args.max_steps,
                                    deadline_seconds=args.deadline),
        )
        mission.validate()
        store.save(mission)
        client.push_mission(sid, mission.to_dict())
        done = run_mission(mission, store=store, client=client)
        client.push_mission(sid, done.to_dict())
        _print(done.to_dict())
        return 0 if done.status == "completed" else 1
    if args.cmd == "status":
        _print(store.load(args.mission_id).to_dict())
        return 0
    if args.cmd == "list":
        _print([m.to_dict() for m in store.list()])
        return 0
    if args.cmd == "stop":
        m = store.load(args.mission_id)
        m.status = "aborted"
        m.blocker = "operator aborted the mission"
        store.save(m)
        _print(m.to_dict())
        return 0
    if args.cmd == "benchmark-gate":
        version, tasks = load_manifest(args.manifest)
        _, settings = client.req("GET", "/api/llm/settings")
        provider, model = settings.get("active_provider"), settings.get("active_model")
        def solve(task):
            out = client.llm_test(provider, model, task.prompt + " Reply with only the answer.")
            return {"answer": str(out.get("reply") or "").strip(), "integrity": bool(out.get("success")),
                    "cost_usd": float(out.get("cost_usd") or 0),
                    "seconds": float(out.get("duration_ms") or 0) / 1000.0}
        report = run_gate(version, tasks, solve, min_accuracy=args.min_accuracy,
                          max_cost_usd=args.max_cost)
        _print(report.__dict__)
        return 0 if report.pass_gate else 1
    if args.cmd == "proof-benchmark":
        from pathlib import Path
        from kubona.mission.math_service import LeanCLI, audit_formalization
        from kubona.mission.proof_benchmark import ProofTask, run_proof_benchmark

        raw = json.loads(Path(args.manifest).read_text(encoding="utf-8"))
        version = str(raw.get("version") or "v1")
        tasks = [ProofTask(**t) for t in raw.get("tasks", [])]
        cli = LeanCLI()

        def prove_task(t: ProofTask):
            verdict = audit_formalization(t.statement, t.lean_source)
            if not verdict.pass_audit:
                return {"ok": False, "source": t.lean_source, "error": "; ".join(verdict.reasons)}
            comp = cli.compile(t.lean_source)
            return {"ok": comp.ok, "source": t.lean_source, "error": comp.errors}

        rep = run_proof_benchmark(version, tasks, prove_task,
                                  min_proved=args.min_proved,
                                  max_false_proofs=args.max_false_proofs)
        _print(rep.__dict__)
        return 0 if rep.pass_gate else 1
    if args.cmd == "resume":
        m = store.load(args.mission_id)
        if m.status in ("completed", "aborted"):
            print(f"cannot resume mission in status {m.status}", file=sys.stderr)
            return 2
        m.status = "running"
        done = run_mission(m, store=store, client=client,
                           max_steps=args.max_steps or None)
        client.push_mission(m.session_id, done.to_dict())
        _print(done.to_dict())
        return 0 if done.status == "completed" else 1
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
