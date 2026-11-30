#!/usr/bin/env python3
"""Aggressive live scenario audit: security, mission store, QEC/lab, SSE.

No mocks. Uses the running Kubona API and creates only disposable sessions,
missions, QEC runs, notebook entries, claims, board messages, and leased tasks.
"""

from __future__ import annotations

import json
import os
import subprocess
import time
import urllib.error
import urllib.request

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


def curl_headers(url: str, token: str | None, extra: list[str] | None = None) -> tuple[int, str, str]:
    cmd = ["curl", "-sS", "-N", "--max-time", "3", "-D", "-", "-o", "/tmp/scenario-sse-body"]
    if token:
        cmd += ["-H", f"Authorization: Bearer {token}"]
    if extra:
        cmd += extra
    cmd.append(url)
    proc = subprocess.run(cmd, capture_output=True, text=True, timeout=10)
    body = ""
    try:
        body = open("/tmp/scenario-sse-body", encoding="utf-8").read()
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
    mid = f"mis_scenario_{stamp}"
    mission = {
        "mission_id": mid, "session_id": sid,
        "objective": "Scenario audit mission document", "domain": "experiment",
        "status": "blocked", "blocker": "scenario-only",
        "constraints": {"budget_usd": 1, "max_steps": 1},
        "steps": [], "evidence_refs": [],
        "report": {"signed": False, "success": "scenario"},
    }
    code, out, _ = req("POST", f"/api/sessions/{sid}/missions", {"mission": mission})
    check("mission: durable write", code == 200 and out.get("ok") is True, f"{code} {out}")
    code, out, _ = req("GET", f"/api/sessions/{sid}/missions/{mid}")
    check("mission: durable read", code == 200 and out.get("mission_id") == mid, f"{code} {out}")
    code, out, _ = req("GET", f"/api/sessions/{sid}/missions")
    check("mission: list contains", code == 200 and any(m.get("mission_id") == mid for m in out.get("missions", [])), f"{code} {out}")
    code, _, _ = req("GET", f"/api/sessions/does-not-exist/missions/{mid}")
    check("mission: cross-session read hidden", code in (404, 401), f"got {code}")

    # --- QEC discovery store ----------------------------------------------
    run_id = f"run_scenario_{stamp}"
    qec_run = {
        "run_id": run_id, "session_id": sid,
        "code_canonical_hash": f"hash-{stamp}", "code_family": "weight5_bb",
        "n": 72, "k": 12, "d_proved": 6, "schedule_id": "sched-scenario",
        "noise_model": "si1000", "decoder": "bplsd", "p_physical": 0.003,
        "rounds": 2, "basis": "z", "seeds": [7], "shots": 256, "errors": 5,
        "logical_error_rate": 0.0195, "ci_low": 0.01, "ci_high": 0.03,
        "execution_status": "completed", "measurement_status": "valid",
        "scientific_outcome": "supports",
    }
    code, out, _ = req("POST", "/api/qec/runs", qec_run)
    check("qec: run recorded", code == 201, f"{code} {out}")
    code, out, _ = req("GET", f"/api/qec/runs?session_id={sid}")
    check("qec: run listed", code == 200 and out.get("count") == 1, f"{code} {out}")
    code, out, _ = req("GET", f"/api/qec/runs/{run_id}")
    check("qec: run read", code == 200 and out.get("run", {}).get("run_id") == run_id, f"{code} {out}")
    code, out, _ = req("POST", "/api/qec/have-we-tried", {
        "session_id": sid, "code_canonical_hash": f"hash-{stamp}",
        "schedule_id": "sched-scenario", "noise_model": "si1000",
        "decoder": "bplsd", "p_physical": 0.003, "rounds": 2, "basis": "z",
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
        "session_id": sid, "subject": f"code:hash-{stamp}",
        "predicate": "logical_error_rate", "polarity": "positive",
        "value": 0.0195, "evidence_run_ids": [run_id],
    })
    check("qec: claim recorded", code == 201, f"{code} {out}")
    code, out, _ = req("GET", f"/api/qec/claims?session_id={sid}")
    check("qec: claim listed", code == 200 and out.get("count", 0) >= 1, f"{code} {out}")
    code, out, _ = req("GET", f"/api/qec/disputes?session_id={sid}")
    check("qec: dispute list", code == 200, f"{code} {out}")
    code, out, _ = req("POST", "/api/qec/report-lint", {
        "report_markdown": f"LER = 0.0195 run_id = {run_id}",
    })
    check("qec: report lint", code == 200, f"{code} {out}")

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
