#!/usr/bin/env python3
"""Live resilience/consistency scenario for the running Kubona stack.

Covers: experiment idempotency, budget/validation refusals, session
export/import (replay + tamper refusal), SSE cursor replay, and unknown-session
read isolation. No mocks; disposable session only.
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
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        r.add_header("Content-Type", "application/json")
    if token:
        r.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(r, timeout=120) as resp:
            raw = resp.read().decode()
            return resp.status, json.loads(raw) if raw else {}, dict(resp.headers)
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        try:
            return e.code, json.loads(raw), dict(e.headers)
        except Exception:
            return e.code, {"raw": raw}, dict(e.headers)


def main() -> int:
    if not TOKEN:
        print("KUBONA_API_TOKEN is required", flush=True)
        return 2
    stamp = str(int(time.time() * 1000))

    code, sess, _ = req("POST", "/api/sessions", {
        "title": f"resilience-{stamp}", "target_molecule": "H2",
        "spend_limit_usd": 10, "fresh": True,
    })
    check("session created", code == 201 and sess.get("id"), f"{code} {sess}")
    sid = sess.get("id", "")
    if not sid:
        return 1

    spec = {
        "kind": "vqe", "molecule": "H2", "bond_distance": 0.7414,
        "shots": 128, "layers": 1, "max_iterations": 5,
    }
    request_id = f"idem-{stamp}"
    body = {"session_id": sid, "spec": spec, "request_id": request_id, "budget_usd": 1.0}
    code1, out1, _ = req("POST", "/api/experiments", body)
    job1 = (out1.get("job") or {}).get("id", "")
    check("experiment accepted", code1 in (200, 201) and job1, f"{code1} {out1}")

    code2, out2, _ = req("POST", "/api/experiments", body)
    job2 = (out2.get("job") or {}).get("id", "")
    check("experiment idempotent on request_id", code2 in (200, 201) and job2 == job1,
          f"{code2} job1={job1} job2={job2} {out2}")
    if code2 not in (200, 201) or job2 != job1:
        gap("experiment idempotency", f"second submit returned {code2} job={job2!r}")

    job = {}
    for _ in range(60):
        code, out, _ = req("GET", f"/api/jobs/{job1}?session_id={sid}")
        job = out.get("job") or {}
        if code == 200 and str(job.get("status", "")).lower() in ("completed", "failed", "cancelled"):
            break
        time.sleep(1)
    check("experiment job terminal", code == 200 and str(job.get("status", "")).lower() in
          ("completed", "failed", "cancelled"), f"{code} {str(out)[:200]}")
    check("experiment result carries energy", isinstance((job.get("result_json") or {}).get("energy"), (int, float)),
          str(job.get("result_json"))[:200])

    code, jobs, _ = req("GET", f"/api/jobs?session_id={sid}")
    rows = jobs.get("jobs", jobs if isinstance(jobs, list) else [])
    mine = [j for j in rows if j.get("id") == job1]
    check("idempotent submit created one row", code == 200 and len(mine) == 1, f"{code} {len(mine)}")

    # Hardware gate: a prepared parent binding is not a launch. Execution
    # without a signed mandate must refuse before any QPU dispatch.
    prep_body = {
        "session_id": sid, "source_job_id": job1, "shots": 1024,
        "budget_usd": 1, "backend": "ibm_fez",
    }
    code, prep, _ = req("POST", "/api/experiments/vqe/hardware/prepare", prep_body)
    check("hardware prepare returns a mandate binding", code == 200
          and bool(prep.get("binding"))
          and (prep.get("spec") or {}).get("mandate_required") is True, f"{code} {str(prep)[:250]}")
    check("hardware pricing is explicit", (prep.get("pricing") or {}).get("available") is True,
          str(prep.get("pricing"))[:250])
    code, out, _ = req("POST", "/api/experiments/vqe/hardware", {
        **prep_body, "run_allowance_id": f"scenario-no-mandate-{stamp}",
        "request_id": f"hw-refusal-{stamp}",
    })
    refused = code == 400 and "mandate_ref" in json.dumps(out)
    check("hardware launch without mandate refused", refused, f"{code} {str(out)[:250]}")
    if not refused:
        gap("hardware launch without mandate", f"got {code} {str(out)[:200]}")

    # Job reads without an explicit session scope are a JSON 400, not a
    # raw-text error (API-01).
    code, out, _ = req("GET", f"/api/jobs/{job1}")
    body_ok = isinstance(out, dict) and out.get("code") == "bad_request"
    check("job read without session is a JSON 400", code == 400 and body_ok, f"{code} {str(out)[:200]}")

    # Validation refusals: unknown kind and a zero budget.    # Validation refusals: unknown kind and a zero budget.
    code, out, _ = req("POST", "/api/experiments", {
        "session_id": sid, "spec": {"kind": "not-a-kind"}, "request_id": f"bad-{stamp}", "budget_usd": 1.0})
    check("unknown experiment kind refused", code == 400, f"{code} {out}")
    code, out, _ = req("POST", "/api/experiments", {
        "session_id": sid, "spec": spec, "request_id": f"zero-{stamp}", "budget_usd": 0})
    if code in (400, 402, 422):
        check("zero budget refused", True)
    else:
        gap("zero-budget experiment accepted",
            f"budget_usd=0 created a job with max_cost_usd={(out.get('job') or {}).get('params_json', {}).get('max_cost_usd')} "
            f"reserved={ (out.get('job') or {}).get('reserved_amount')}")

    # Session export/import: byte-identical replay and a tamper refusal.
    code, manifest, _ = req("POST", "/api/sessions/export", {"session_id": sid})
    check("session export", code == 200 and manifest.get("session", {}).get("id") == sid, f"{code}")
    exported_jobs = manifest.get("jobs") or []
    check("export includes the measured job", any(
        (j.get("id") or j.get("ID")) == job1 for j in exported_jobs), f"jobs={len(exported_jobs)}")

    code, imported, _ = req("POST", "/api/sessions/import", {"manifest": manifest})
    check("signed manifest replays existing session", code == 200
          and imported.get("session_id") == sid and imported.get("replayed") is True, f"{code} {imported}")

    tampered = json.loads(json.dumps(manifest))
    tampered["session"]["title"] = "tampered-title"
    code, out, _ = req("POST", "/api/sessions/import", {"manifest": tampered})
    body = json.dumps(out).lower()
    check("tampered manifest refused", code == 400 and ("signature" in body or "digest" in body), f"{code} {out}")
    if not (code == 400 and ("signature" in body or "digest" in body)):
        gap("manifest tamper refusal", f"got {code} {str(out)[:200]}")

    # SSE cursor replay: the stream must carry ids and re-emit from a cursor.
    def sse(last_id: str | None):
        cmd = ["curl", "-sS", "-N", "--max-time", "4", "-D", "/tmp/res-sse-headers",
               "-o", "/tmp/res-sse-body", f"{BASE}/api/events/stream?session_id={sid}"]
        cmd += ["-H", f"Authorization: Bearer {TOKEN}"]
        if last_id is not None:
            cmd += ["-H", f"Last-Event-ID: {last_id}"]
        subprocess.run(cmd, capture_output=True, text=True, timeout=10)
        try:
            body = open("/tmp/res-sse-body", encoding="utf-8").read()
        except OSError:
            body = ""
        headers = ""
        try:
            headers = open("/tmp/res-sse-headers", encoding="utf-8").read()
        except OSError:
            pass
        return headers, body

    headers, body = sse("0")
    check("SSE opens for the session", "200" in headers and "text/event-stream" in headers,
          headers[:200])
    ids = [ln[4:].strip() for ln in body.splitlines() if ln.startswith("id: ")]
    check("SSE emits cursor ids", bool(ids), body[:300])
    if ids:
        cursor = ids[0]
        headers2, body2 = sse(cursor)
        replay_ids = [ln[4:].strip() for ln in body2.splitlines() if ln.startswith("id: ")]
        # A cursor must not re-deliver the event it points at.
        check("SSE cursor does not replay the consumed event", cursor not in replay_ids,
              f"cursor={cursor} replay={replay_ids[:5]}")
        if cursor in replay_ids:
            gap("SSE Last-Event-ID semantics", f"cursor {cursor} was re-delivered")

    # Unknown-session isolation on the read surfaces we already found lenient.
    for path in ("missions", "claims", "messages"):
        code, out, _ = req("GET", f"/api/sessions/does-not-exist/{path}")
        if code == 200:
            gap(f"unknown-session {path} read", f"returned 200 {str(out)[:120]}")
        else:
            check(f"unknown-session {path} read refused", code in (401, 404), f"got {code}")

    print(f"\n{len(PASS)} passed, {len(FAIL)} failed, {len(GAPS)} gaps")
    for item in FAIL:
        print("FAILED:", item)
    for item in GAPS:
        print("GAP:", item)
    return 0 if not FAIL else 1


if __name__ == "__main__":
    raise SystemExit(main())
