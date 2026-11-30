#!/usr/bin/env python3
"""No-skip Kubona pipeline acceptance against the live stack.

Order:
  session -> measured H2 job -> campaign -> LLM hypotheses -> shortlist ->
  synthesized plan -> approve -> execute -> claim evidence -> claim review ->
  research graph -> experiment export -> RO-Crate -> manuscript build ->
  verify -> completeness -> review -> signoff -> deposit -> artifact download.

No route mocks. Requires KUBONA_API_TOKEN and a running compose stack.
"""

from __future__ import annotations

import datetime as dt
import json
import os
import sys
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
BASE = os.environ.get("KUBONA_BASE_URL", "http://127.0.0.1:8080").rstrip("/")
TOKEN = os.environ.get("KUBONA_API_TOKEN", "")
PASS: list[str] = []
FAIL: list[str] = []


def check(name: str, cond: bool, detail: str = "") -> None:
    if cond:
        PASS.append(name)
        print(f"PASS {name}")
    else:
        FAIL.append(f"{name}: {detail}")
        print(f"FAIL {name}: {detail}")


def req(method: str, path: str, body=None, token: bool = True):
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        r.add_header("Content-Type", "application/json")
    if token and TOKEN:
        r.add_header("Authorization", "Bearer " + TOKEN)
    try:
        with urllib.request.urlopen(r, timeout=240) as resp:
            raw = resp.read().decode()
            return resp.status, json.loads(raw) if raw else {}
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, {"raw": raw}


def wait_job(session_id: str, job_id: str, timeout: int = 120) -> dict:
    deadline = time.time() + timeout
    while time.time() < deadline:
        code, out = req("GET", f"/api/jobs/{job_id}?session_id={session_id}")
        job = out.get("job", {}) if isinstance(out, dict) else {}
        if code == 200 and job.get("status") in ("completed", "failed", "cancelled"):
            return job
        time.sleep(0.5)
    raise TimeoutError(f"job {job_id} did not settle")


def wait_plan(session_id: str, plan_id: str, timeout: int = 120) -> dict:
    deadline = time.time() + timeout
    while time.time() < deadline:
        code, out = req("GET", f"/api/sessions/{session_id}/plans")
        if code == 200:
            for p in out.get("plans", []):
                if p.get("id") == plan_id and p.get("status") in ("completed", "failed", "rejected"):
                    return p
        time.sleep(0.5)
    raise TimeoutError(f"plan {plan_id} did not settle")


def main() -> int:
    if not TOKEN:
        print("KUBONA_API_TOKEN is required", file=sys.stderr)
        return 2

    # 1. Session.
    code, sess = req("POST", "/api/sessions", {"title": "full pipeline acceptance"})
    sid = sess.get("id") if isinstance(sess, dict) else None
    check("session created", code == 201 and bool(sid), str(sess)[:200])
    if not sid:
        return 1

    # 2. Measured job.
    code, out = req("POST", "/api/experiments", {
        "session_id": sid,
        "spec": {"kind": "vqe", "molecule": "H2", "bond_distance": 0.7414,
                 "layers": 2, "shots": 4096, "max_iterations": 20},
        "budget_usd": 1, "request_id": f"pipeline-vqe-{time.time_ns()}",
    })
    jid = out.get("job", {}).get("id") if isinstance(out, dict) else None
    check("measured job submitted", code == 201 and bool(jid), str(out)[:250])
    job = wait_job(sid, jid)
    result = job.get("result_json") or {}
    check("measured job completed", job.get("status") == "completed"
          and result.get("kind") == "vqe" and result.get("measured") is True
          and result.get("result_receipt"), str(job)[:300])

    # 3. Campaign fold.
    code, camp = req("GET", f"/api/sessions/{sid}/campaign")
    check("campaign folded measurement", code == 200 and bool(camp.get("measurement")),
          str(camp)[:300])

    # 4. LLM hypotheses and shortlist.
    code, gen = req("POST", f"/api/sessions/{sid}/hypotheses",
                    {"goal": "Test the H2 bond length with a measured VQE and classical anchor",
                     "count": 12, "use_llm": True})
    hyps = gen.get("hypotheses", []) if isinstance(gen, dict) else []
    check("LLM hypotheses generated", code == 201 and gen.get("llm", {}).get("used") is True
          and len(hyps) > 0, str(gen)[:350])
    target = next((h for h in hyps if h.get("spec_patch")), None)
    check("hypothesis has executable spec patch", target is not None, str(hyps)[:400])
    if not target:
        return 1
    code, _ = req("PATCH", f"/api/sessions/{sid}/hypotheses/{target['id']}", {"status": "shortlisted"})
    check("hypothesis shortlisted", code == 200, str(code))

    # 5. Plan create/approve/execute.
    code, created = req("POST", f"/api/sessions/{sid}/plans", {
        "hypothesis_id": target["id"], "observable": "energy",
        "acceptance_metric": "fci_exact_energy", "tolerance": 0.02,
        "stop_rule": "one run; reject if outside tolerance", "budget_usd": 1.0,
    })
    plan = created.get("plan", {}) if isinstance(created, dict) else {}
    pid = plan.get("id")
    check("plan synthesized", code == 201 and bool(pid) and plan.get("status") == "proposed",
          str(created)[:350])
    if not pid:
        return 1
    code, _ = req("PATCH", f"/api/sessions/{sid}/plans/{pid}", {"status": "approved"})
    check("plan approved", code == 200, str(code))
    code, run = req("POST", f"/api/sessions/{sid}/plans/{pid}/execute", {})
    check("plan execution accepted", code == 200 and run.get("accepted") is True, str(run)[:350])
    settled = wait_plan(sid, pid)
    check("plan completed with job", settled.get("status") == "completed" and bool(settled.get("job_id")),
          str(settled)[:350])

    # 6. Claim evidence and review.
    code, claims = req("GET", f"/api/sessions/{sid}/claims")
    claim = next((c for c in claims.get("claims", []) if c.get("id")), None)
    check("claim minted", code == 200 and claim is not None, str(claims)[:350])
    if claim:
        cid = claim["id"]
        code, ev = req("POST", f"/api/sessions/{sid}/claims/{cid}/evidence",
                       {"kind": "job_result", "job_id": jid})
        check("claim evidence linked", code == 201 and ev.get("evidence", {}).get("result_sha256"),
              str(ev)[:300])
        code, rev = req("POST", f"/api/sessions/{sid}/claims/{cid}/review",
                        {"decision": "contested", "reason": "measured delta exceeds chemical accuracy",
                         "evidence_json": "{}"})
        check("claim reviewed", code == 201 and rev.get("review", {}).get("decision") == "contested",
              str(rev)[:300])
        code, prov = req("GET", f"/api/sessions/{sid}/claims/{cid}/provenance")
        check("claim provenance complete", code == 200 and prov.get("summary", {}).get("complete") is True,
              str(prov)[:350])

    # 7. Research graph and portable exports.
    code, graph = req("GET", f"/api/sessions/{sid}/research-graph")
    check("research graph", code == 200 and bool(graph), str(graph)[:250])
    code, exp = req("GET", f"/api/sessions/{sid}/experiment-export")
    check("experiment export", code == 200 and exp.get("payload", {}).get("export_version") == "experiment-export-v1",
          str(exp)[:300])
    code, ro = req("GET", f"/api/sessions/{sid}/rocrate")
    check("RO-Crate export", code == 200 and bool(ro), str(ro)[:250])

    # 8. Manuscript build/verify/review/signoff/deposit.
    code, ms = req("POST", f"/api/sessions/{sid}/manuscripts",
                   {"title": "Measured H2 pipeline results", "build": True})
    manuscript = ms.get("manuscript", {}) if isinstance(ms, dict) else {}
    mid = manuscript.get("id")
    check("manuscript built", code == 201 and bool(mid) and manuscript.get("state") in ("built", "draft"),
          str(ms)[:350])
    if mid:
        code, ver = req("POST", f"/api/sessions/{sid}/manuscripts/{mid}/verify", {})
        summary = (ver.get("report") or {}).get("summary") or {}
        check("manuscript verified", code == 200 and ver.get("report", {}).get("version") == "verification-v1"
              and int(summary.get("blocking") or 0) == 0, str(ver)[:300])
        code, comp = req("GET", f"/api/sessions/{sid}/manuscripts/{mid}/completeness")
        check("manuscript complete", code == 200 and comp.get("completeness", {}).get("complete") is True,
              str(comp)[:300])
        code, rev = req("POST", f"/api/sessions/{sid}/manuscripts/{mid}/reviews", {})
        reviews = rev.get("reviews") if isinstance(rev, dict) else None
        accepted = bool(reviews) and any(r.get("recommendation") == "ACCEPT" for r in reviews)
        if not reviews:
            # Some builds return the detail object with reviews attached.
            code2, detail = req("GET", f"/api/sessions/{sid}/manuscripts/{mid}")
            reviews = detail.get("reviews", []) if code2 == 200 else []
            accepted = any(r.get("recommendation") == "ACCEPT" for r in reviews)
        check("manuscript peer review accepted", accepted, str(rev)[:350])
        code, detail = req("GET", f"/api/sessions/{sid}/manuscripts/{mid}")
        content_hash = detail.get("manuscript", {}).get("content_hash")
        expiry = (dt.datetime.now(dt.timezone.utc) + dt.timedelta(days=30)).strftime("%Y-%m-%dT%H:%M:%SZ")
        code, sign = req("POST", f"/api/sessions/{sid}/manuscripts/{mid}/signoff",
                         {"content_hash": content_hash, "expiry": expiry})
        check("manuscript signed off", code == 200 and sign.get("manuscript", {}).get("signoff"),
              str(sign)[:300])
        code, dep = req("POST", f"/api/sessions/{sid}/manuscripts/{mid}/deposit", {})
        check("manuscript deposit staged", code == 200
              and dep.get("manifest", {}).get("state") == "staged-needs-human-upload",
              str(dep)[:350])
        code, detail = req("GET", f"/api/sessions/{sid}/manuscripts/{mid}")
        check("manuscript deposit-ready", code == 200
              and detail.get("manuscript", {}).get("state") == "deposit_ready",
              str(detail)[:250])
        art = urllib.request.Request(BASE + f"/api/sessions/{sid}/manuscripts/{mid}/artifacts/main.pdf")
        art.add_header("Authorization", "Bearer " + TOKEN)
        with urllib.request.urlopen(art, timeout=120) as resp:
            head = resp.read(8)
            sha = resp.headers.get("X-Kubona-SHA256")
        check("manuscript PDF artifact", head.startswith(b"%PDF-") and bool(sha), f"{head!r} sha={sha}")

    print(f"\n{len(PASS)} passed, {len(FAIL)} failed")
    if FAIL:
        for f in FAIL:
            print(" -", f)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
