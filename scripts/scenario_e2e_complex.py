#!/usr/bin/env python3
"""Aggressive live scenario audit: security, mission store, QEC/lab, SSE.

No mocks. Uses the running Kubona API and creates only disposable sessions,
missions, QEC runs, notebook entries, claims, board messages, and leased tasks.
"""

from __future__ import annotations

import json
import os
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path

BASE = os.environ.get("KUBONA_BASE_URL", "http://127.0.0.1:8080").rstrip("/")
TOKEN = os.environ.get("KUBONA_API_TOKEN", "")
PASS: list[str] = []
FAIL: list[str] = []
GAPS: list[str] = []


def check(name: str, cond: bool, detail: str = "") -> None:
    if cond:
        PASS.append(name)
        print(f"PASS {name}")
    else:
        FAIL.append(f"{name}: {detail}")
        print(f"FAIL {name}: {detail}")


def gap(name: str, detail: str) -> None:
    GAPS.append(f"{name}: {detail}")
    print(f"GAP  {name}: {detail}")


def req(method: str, path: str, body=None, token: str | None = TOKEN):
    if isinstance(body, (bytes, bytearray)):
        data = bytes(body)
    else:
        data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        r.add_header("Content-Type", "application/json")
    if token:
        r.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(r, timeout=60) as resp:
            raw = resp.read().decode()
            return resp.status, json.loads(raw) if raw else {}, dict(resp.headers)
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        try:
            return e.code, json.loads(raw), dict(e.headers)
        except Exception:
            return e.code, {"raw": raw}, dict(e.headers)


_TMP_DIR = Path(tempfile.mkdtemp(prefix="kubona-scenario-"))
_SSE_BODY = _TMP_DIR / "sse-body.txt"


def curl_headers(url: str, token: str | None, extra: list[str] | None = None) -> tuple[int, str, str]:
    cmd = ["curl", "-sS", "-N", "--max-time", "3", "-D", "-", "-o", str(_SSE_BODY)]
    if token:
        cmd += ["-H", f"Authorization: Bearer {token}"]
    if extra:
        cmd += extra
    cmd.append(url)
    proc = subprocess.run(cmd, capture_output=True, text=True, timeout=10)
    body = ""
    try:
        body = _SSE_BODY.read_text(encoding="utf-8")
    except OSError:
        pass
    return proc.returncode, proc.stdout, body


def main() -> int:
    stamp = str(int(time.time() * 1000))
    if not TOKEN:
        print("KUBONA_API_TOKEN is required", flush=True)
        return 2

    # A second lab flips the store from single-lab local-private (anonymous
    # reads/writes are the zero-login local flow) to multi-lab (edge auth).
    # Test the multi-lab boundary explicitly so the result does not depend
    # on how many labs a previous suite created.
    code, lab, _ = req("POST", "/api/tenants", {
        "id": f"scenario-lab-{stamp}", "display_name": "Scenario Lab",
    })
    check("security: second lab provisioned", code == 201, f"{code} {lab}")
    lab_id = (lab or {}).get("id", f"scenario-lab-{stamp}")
    code, lab_sess, _ = req("POST", "/api/sessions", {
        "title": "scenario multi-lab session", "tenant_id": lab_id,
    })
    check("security: session minted in the second lab", code == 201, f"{code} {lab_sess}")

    # --- security boundary -------------------------------------------------
    code, _, _ = req("GET", "/api/sessions", token=None)
    check("security: sessions require auth", code == 401, f"got {code}")
    code, _, _ = req("GET", "/api/sessions", token="bogus-token")
    check("security: invalid bearer refused", code == 401, f"got {code}")
    code, _, _ = req("POST", "/api/sessions", body={"title": "x"}, token=None)
    check("security: session create requires auth", code == 401, f"got {code}")

    code, sess, _ = req("POST", "/api/sessions", {"title": f"scenario-security-{stamp}"})
    check("security: session create", code == 201 and sess.get("id"), f"{code} {sess}")
    sid = sess.get("id", "")
    code, out, _ = req("GET", "/api/sessions/does-not-exist/missions")
    check("security: unknown session mission read refused", code in (401, 404), f"got {code} {out}")
    for path in ("claims", "messages"):
        code, out, _ = req("GET", f"/api/sessions/does-not-exist/{path}")
        check(f"security: unknown session {path} read refused", code in (401, 404), f"got {code} {out}")
    code, _, _ = req("POST", "/api/sessions", body=b"{not-json")
    check("validation: malformed session JSON refused", code == 400, f"got {code}")

    # --- mission control-plane store --------------------------------------
    code, out, _ = req("GET", f"/api/sessions/{sid}/missions")
    check("mission: empty list", code == 200 and out.get("missions") == [], f"{code} {out}")
    bad = {
        "mission_id": "../evil", "session_id": sid, "objective": "bad",
        "domain": "experiment", "status": "blocked",
    }
    code, out, _ = req("POST", f"/api/sessions/{sid}/missions", {"mission": bad})
    check("mission: path traversal refused", code == 400, f"{code} {out}")
    mismatch = {
        "mission_id": f"mis_scenario_{stamp}", "session_id": "different-session",
        "objective": "mismatch", "domain": "experiment", "status": "blocked",
    }
    code, out, _ = req("POST", f"/api/sessions/{sid}/missions", {"mission": mismatch})
    check("mission: session mismatch refused", code == 400, f"{code} {out}")
    # Missions start in server-owned 'draft' without client-owned status,
    # report/signature or step fields; start acquires the server lease and
    # creates the root checkpoint (lifecycle E-11).
    mid = f"mis_scenario_{stamp}"
    mission = {
        "mission_id": mid, "session_id": sid,
        "objective": "Scenario audit mission document", "domain": "experiment",
        "constraints": {"budget_usd": 1, "max_steps": 1},
    }
    code, out, _ = req("POST", f"/api/sessions/{sid}/missions", {"mission": mission})
    check("mission: draft durable write", code == 200 and out.get("ok") is True, f"{code} {out}")
    code, out, _ = req("GET", f"/api/sessions/{sid}/missions/{mid}")
    check("mission: durable read starts draft", code == 200 and out.get("mission_id") == mid and out.get("status") == "draft", f"{code} {out}")
    code, out, _ = req("GET", f"/api/sessions/{sid}/missions")
    check("mission: list contains", code == 200 and any(m.get("mission_id") == mid for m in out.get("missions", [])), f"{code} {out}")
    code, out, _ = req("POST", f"/api/sessions/{sid}/missions/{mid}/start", {})
    check("mission: start acquires lease + checkpoint", code == 200 and out.get("status") == "running"
          and bool(out.get("lease_owner")) and bool(out.get("checkpoint_id")), f"{code} {out}")
    code, out, _ = req("GET", f"/api/sessions/{sid}/missions/{mid}")
    if code == 200 and out.get("status") == "running":
        req("POST", f"/api/sessions/{sid}/missions/{mid}/stop", {"reason": "scenario teardown"})
    code, _, _ = req("GET", f"/api/sessions/does-not-exist/missions/{mid}")
    check("mission: cross-session read hidden", code in (404, 401), f"got {code}")

    # --- QEC ledger: direct import must be quarantined/refused; only a real
    # server-executed /api/experiments QEC job writes authoritative qec_runs.
    fake_run = {
        "run_id": f"run_scenario_fake_{stamp}", "session_id": sid,
        "code_canonical_hash": f"hash-{stamp}", "code_family": "surface",
        "n": 9, "k": 1, "d_proved": 3, "schedule_id": "sched-scenario",
        "noise_model": "si1000", "decoder": "pymatching", "p_physical": 0.003,
        "rounds": 2, "basis": "z", "seeds": [7], "shots": 256, "errors": 5,
        "logical_error_rate": 0.0195, "ci_low": 0.01, "ci_high": 0.03,
        "execution_status": "completed", "measurement_status": "valid",
        "scientific_outcome": "supports",
    }
    code, out, _ = req("POST", "/api/qec/runs", fake_run)
    check("qec: direct client write refused (403 quarantine gate)", code == 403, f"{code} {out}")

    qec_spec = {
        "kind": "qec_memory_sim", "family": "surface", "distance": 3,
        "rounds": 2, "shots": 256, "physical_error_rate": 0.003,
        "decoder": "pymatching", "seed": 7,
    }
    code, qout, _ = req("POST", "/api/experiments", {
        "session_id": sid, "spec": qec_spec,
        "request_id": f"scenario-qec-{stamp}", "budget_usd": 0.01,
    })
    qjob = (qout.get("job") or {}).get("id", "")
    check("qec: real experiment job accepted", code in (200, 201) and bool(qjob), f"{code} {qout}")
    qec_job = {}
    for _ in range(90):
        code, jout, _ = req("GET", f"/api/jobs/{qjob}?session_id={sid}")
        qec_job = jout.get("job") or {}
        if code == 200 and str(qec_job.get("status", "")).lower() in ("completed", "failed", "cancelled"):
            break
        time.sleep(1)
    check("qec: real job terminal", str(qec_job.get("status", "")).lower() == "completed",
          f"status={qec_job.get('status')} {str(qec_job.get('result_json'))[:300]}")

    run_id = ""
    run_row = {}
    for _ in range(30):
        code, out, _ = req("GET", f"/api/qec/runs?session_id={sid}")
        rows = out.get("runs") or []
        mine = [r for r in rows if r.get("job_id") == qjob]
        if code == 200 and mine:
            run_row = mine[0]
            run_id = run_row.get("run_id", "")
            break
        time.sleep(0.5)
    check("qec: authoritative run auto-recorded from settled job",
          code == 200 and bool(run_id) and run_row.get("provenance_tier") == "server_measured"
          and run_row.get("kind") == "qec_memory_sim" and run_row.get("claimable") is True,
          f"{code} row={run_row}")
    code, out, _ = req("GET", f"/api/qec/runs/{run_id}")
    check("qec: run read", code == 200 and out.get("run", {}).get("run_id") == run_id, f"{code} {out}")
    code, out, _ = req("GET", f"/api/qec/runs?session_id={sid}&cards=1")
    check("qec: benchmark cards project kind/noise/decoder/CI/claimable",
          code == 200 and any(c.get("run_id") == run_id and c.get("kind") == "qec_memory_sim"
                              and c.get("decoder") == "pymatching" and "ci_low" in c
                              and c.get("claimable") is True for c in (out.get("cards") or [])),
          f"{code} {str(out.get('cards'))[:400]}")
    if run_id:
        code, out, _ = req("POST", "/api/qec/have-we-tried", {
            "session_id": sid,
            "code_canonical_hash": run_row.get("code_canonical_hash", ""),
            "schedule_id": run_row.get("schedule_id", ""),
            "noise_model": run_row.get("noise_model", ""),
            "decoder": run_row.get("decoder", ""),
            "p_physical": run_row.get("p_physical", 0.0),
            "rounds": run_row.get("rounds", 0),
            "basis": run_row.get("basis", "z"),
        })
        check("qec: have-we-tried exact", code == 200 and out.get("result", {}).get("already_tried_exact") is True, f"{code} {out}")
        code, out, _ = req("POST", "/api/qec/notebook", {
            "campaign_id": f"camp-scenario-{stamp}", "session_id": sid,
            "entry_type": "observation", "body": "scenario notebook entry",
            "evidence_run_ids": [run_id],
        })
        check("qec: notebook append", code == 201, f"{code} {out}")
        code, out, _ = req("GET", f"/api/qec/notebook?campaign_id=camp-scenario-{stamp}")
        check("qec: notebook list", code == 200 and len(out.get("entries", [])) >= 1, f"{code} {out}")
        code, out, _ = req("POST", "/api/qec/claims", {
            "session_id": sid, "subject": f"code:{run_row.get('code_canonical_hash', '')}",
            "predicate": "logical_error_rate", "polarity": "positive",
            "value": run_row.get("logical_error_rate", 0.0), "evidence_run_ids": [run_id],
        })
        check("qec: claim recorded", code == 201, f"{code} {out}")
        code, out, _ = req("GET", f"/api/qec/claims?session_id={sid}")
        check("qec: claim listed", code == 200 and out.get("count", 0) >= 1, f"{code} {out}")
        code, out, _ = req("GET", f"/api/qec/disputes?session_id={sid}")
        check("qec: dispute list", code == 200, f"{code} {out}")
        code, out, _ = req("POST", "/api/qec/report-lint", {
            "report_markdown": f"LER = {run_row.get('logical_error_rate')} run_id = {run_id}",
        })
        check("qec: report lint", code == 200 and out.get("ok") is True, f"{code} {out}")
    else:
        for name in ("qec: have-we-tried exact", "qec: notebook append", "qec: notebook list",
                     "qec: claim recorded", "qec: claim listed", "qec: dispute list", "qec: report lint"):
            check(name, False, "no authoritative run recorded from real QEC job")

    # --- Blackboard + leased task queue -----------------------------------
    code, out, _ = req("POST", "/api/lab/board", {
        "session_id": sid, "type": "lesson_candidate", "author": "scenario",
        "body": {"note": f"board {stamp}"},
    })
    check("lab: board message accepted", code == 201, f"{code} {out}")
    code, out, _ = req("POST", "/api/lab/board", {
        "session_id": sid, "type": "not-a-real-type", "author": "scenario",
    })
    check("lab: unknown envelope refused", code == 400, f"{code} {out}")
    code, out, _ = req("GET", f"/api/lab/board?session_id={sid}")
    check("lab: board listed", code == 200 and out.get("count", 0) >= 1, f"{code} {out}")
    code, out, _ = req("POST", "/api/lab/tasks", {
        "session_id": sid, "campaign_id": f"camp-scenario-{stamp}",
        "task_type": "rank", "payload": {"x": 1},
    })
    check("lab: task enqueued", code == 201 and out.get("task", {}).get("task_id"), f"{code} {out}")
    task_id = out.get("task", {}).get("task_id", "")
    code, out, _ = req("GET", f"/api/lab/tasks?campaign_id=camp-scenario-{stamp}")
    check("lab: task listed", code == 200 and out.get("count") == 1, f"{code} {out}")
    code, out, _ = req("POST", "/api/lab/tasks/lease", {
        "action": "lease", "owner": f"scenario-{stamp}", "task_types": ["rank"],
        "lease_seconds": 30,
    })
    check("lab: task leased", code == 200 and out.get("task", {}).get("task_id") == task_id, f"{code} {out}")
    code, out, _ = req("POST", "/api/lab/tasks/lease", {
        "action": "heartbeat", "owner": f"scenario-{stamp}",
        "task_id": task_id, "lease_seconds": 30,
    })
    check("lab: task heartbeat", code == 200, f"{code} {out}")
    code, out, _ = req("POST", "/api/lab/tasks/lease", {
        "action": "complete", "owner": f"scenario-{stamp}",
        "task_id": task_id, "status": "completed", "result": {"rank": 1},
    })
    check("lab: task completed", code == 200, f"{code} {out}")
    code, out, _ = req("POST", "/api/lab/cycle", {
        "session_id": sid, "campaign_id": f"camp-scenario-{stamp}",
        "proposals": [],
    })
    check("lab: coordinator cycle", code == 200 and out.get("ok") is True, f"{code} {out}")

    # --- SSE replay/auth ---------------------------------------------------
    code, headers, _ = curl_headers(f"{BASE}/api/events/stream?session_id={sid}&last_event_id=0", None)
    check("sse: anonymous stream refused", "401" in headers, f"curl={code} {headers[:200]}")
    code, headers, body = curl_headers(
        f"{BASE}/api/events/stream?session_id={sid}&last_event_id=0", TOKEN)
    check("sse: authenticated replay opens", "200" in headers and "text/event-stream" in headers, f"{headers[:300]}")
    check("sse: replay emits data", "data:" in body or "event:" in body, f"{body[:200]}")

    print(f"\n{len(PASS)} passed, {len(FAIL)} failed, {len(GAPS)} gaps")
    for item in FAIL:
        print("FAILED:", item)
    for item in GAPS:
        print("GAP:", item)
    return 0 if not FAIL else 1


if __name__ == "__main__":
    raise SystemExit(main())
