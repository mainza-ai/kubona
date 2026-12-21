"""Authoritative Go/Kubonad control/data plane adapter for MCP tools (E-01).

Production MCP tools route sessions, jobs, loops and provenance records to
kubonad over authenticated HTTP so no MCP-only SQLite/JSONL session or job id
can bypass Go budget, autonomy, settlement or ledger gates. The legacy
in-process Python plane remains available ONLY when explicitly selected with
``KUBONA_MCP_PLANE=local`` for isolated stdio/dev use.
"""

from __future__ import annotations

import contextlib
import contextvars
import json
import os
import time
import urllib.error
import urllib.parse
import urllib.request
from typing import Any

PLANE_GO = "go"
PLANE_LOCAL = "local"
PLANE_UNCONFIGURED = "unconfigured"

_DEFAULT_API_URL = "http://127.0.0.1:8080"
_LOCAL_INTERNAL_PLANE = contextvars.ContextVar("kubona_internal_local_plane", default=False)


@contextlib.contextmanager
def internal_local_plane():
    """Explicit internal-rail context (gRPC bridge / workflow engine) that uses
    the in-process Python execution rail without changing MCP tool behavior."""
    token = _LOCAL_INTERNAL_PLANE.set(True)
    try:
        yield
    finally:
        _LOCAL_INTERNAL_PLANE.reset(token)


def resolve_plane() -> str:
    if _LOCAL_INTERNAL_PLANE.get():
        return PLANE_LOCAL
    raw = (os.environ.get("KUBONA_MCP_PLANE") or "").strip().lower()
    if raw in ("go", "local"):
        return raw
    if raw:
        return PLANE_UNCONFIGURED
    # Any explicit Go-plane credential/configuration selects the authoritative
    # rail; otherwise callers must opt into the local fallback explicitly.
    if (
        (os.environ.get("KUBONA_API_URL") or "").strip()
        or (os.environ.get("KUBONA_MCP_TOKEN") or "").strip()
        or (os.environ.get("KUBONA_MCP_TOKEN_FILE") or "").strip()
        or (os.environ.get("KUBONA_ENV") or "").strip().lower() == "production"
    ):
        return PLANE_GO
    return PLANE_UNCONFIGURED


def plane_unconfigured_error() -> dict[str, Any]:
    return {
        "ok": False,
        "error_code": "authoritative_plane_unconfigured",
        "error": (
            "MCP state-plane is unconfigured: set KUBONA_MCP_PLANE=go with "
            "KUBONA_API_URL/KUBONA_MCP_TOKEN for the authoritative Go plane, or "
            "explicitly set KUBONA_MCP_PLANE=local for the isolated dev fallback"
        ),
        "remediation": (
            "Set KUBONA_MCP_PLANE=go, KUBONA_API_URL=http://127.0.0.1:8080 and a scoped "
            "MCP service token (KUBONA_MCP_TOKEN/KUBONA_MCP_TOKEN_FILE); local in-process "
            "mode requires explicit KUBONA_MCP_PLANE=local."
        ),
    }


def api_base() -> str:
    return (os.environ.get("KUBONA_API_URL") or _DEFAULT_API_URL).strip().rstrip("/")


def _token() -> str | None:
    from kubona.mcp.outbound_auth import outbound_token

    return outbound_token()


def request(
    method: str,
    path: str,
    *,
    params: dict[str, Any] | None = None,
    payload: Any | None = None,
    timeout: float = 30.0,
    require_token: bool = True,
) -> dict[str, Any]:
    token = _token()
    if require_token and not token:
        return {
            "ok": False,
            "error_code": "server_misconfigured",
            "error": "MCP authoritative Go plane requires KUBONA_MCP_TOKEN / KUBONA_API_TOKEN",
            "remediation": "Configure a scoped MCP service token and restart the gateway.",
        }
    url = api_base() + path
    if params:
        clean = {k: v for k, v in params.items() if v is not None and v != ""}
        if clean:
            url += "?" + urllib.parse.urlencode(clean)
    headers = {"Accept": "application/json"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    data = None
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8")
            parsed = json.loads(raw) if raw.strip() else {}
            return {"ok": True, "status": resp.status, "data": parsed}
    except urllib.error.HTTPError as exc:
        raw = ""
        try:
            raw = exc.read().decode("utf-8", errors="replace")
        except Exception:  # noqa: BLE001
            pass
        code = "bad_request" if exc.code < 500 else "internal"
        detail: Any = raw
        message = raw[:400]
        try:
            body = json.loads(raw) if raw.strip() else {}
            if isinstance(body, dict):
                detail = body
                code = str(body.get("code") or body.get("error_code") or code)
                message = str(body.get("message") or body.get("error") or message)
        except ValueError:
            pass
        if exc.code == 401:
            code = "unauthorized"
        elif exc.code == 403 and code in ("bad_request", "internal"):
            code = "forbidden"
        elif exc.code == 404 and code in ("bad_request", "internal"):
            code = "not_found"
        elif exc.code == 409 and code in ("bad_request", "internal"):
            code = "conflict"
        return {
            "ok": False, "status": exc.code, "error_code": code,
            "error": message[:1000], "detail": detail,
        }
    except Exception as exc:  # noqa: BLE001
        return {
            "ok": False,
            "error_code": "bridge_unavailable",
            "error": f"kubonad request failed: {exc}",
            "remediation": "Check kubonad is running and reachable at KUBONA_API_URL.",
        }


def _unwrap(resp: dict[str, Any]) -> dict[str, Any]:
    if resp.get("ok") and isinstance(resp.get("data"), dict):
        return resp["data"]
    return {}


# --- sessions / cost -------------------------------------------------------

def create_session(name: str, owner: str, budget_ceiling_usd: float | None = None) -> dict[str, Any]:
    if not isinstance(name, str) or not name.strip():
        return {"ok": False, "error_code": "bad_request", "error": "name is required"}
    payload: dict[str, Any] = {"title": name.strip()}
    if budget_ceiling_usd is not None:
        if not isinstance(budget_ceiling_usd, (int, float)) or isinstance(budget_ceiling_usd, bool):
            return {"ok": False, "error_code": "bad_request", "error": "budget_ceiling_usd must be numeric"}
        if budget_ceiling_usd < 0:
            return {"ok": False, "error_code": "bad_request", "error": "budget_ceiling_usd must be >= 0"}
        payload["spend_limit_usd"] = float(budget_ceiling_usd)
    resp = request("POST", "/api/sessions", payload=payload)
    if not resp.get("ok"):
        return resp
    sess = _unwrap(resp)
    sid = str(sess.get("id") or sess.get("session_id") or "")
    if not sid:
        return {"ok": False, "error_code": "internal", "error": "kubonad created session without id"}
    return {
        "ok": True,
        "session_id": sid,
        "id": sid,
        "budget_ceiling_usd": sess.get("spend_limit_usd"),
        "owner": owner,
        "tenant_id": sess.get("tenant_id"),
        "authoritative_plane": "go",
        "authoritative": True,
    }


def get_session(session_id: str) -> dict[str, Any]:
    sid = urllib.parse.quote(str(session_id).strip(), safe="")
    resp = request("GET", f"/api/sessions/{sid}")
    if not resp.get("ok"):
        return resp
    sess = _unwrap(resp)
    return {"ok": True, "session": sess, "data": sess}


def update_session(session_id: str, payload: dict[str, Any]) -> dict[str, Any]:
    sid = urllib.parse.quote(str(session_id).strip(), safe="")
    resp = request("PATCH", f"/api/sessions/{sid}", payload=payload)
    if not resp.get("ok"):
        return resp
    return {"ok": True, "data": _unwrap(resp)}


def session_status(session_id: str, jobs_limit: int = 100) -> dict[str, Any]:
    found = get_session(session_id)
    if not found.get("ok"):
        return {"ok": False, "error": f"unknown session_id {session_id!r}", "error_code": found.get("error_code", "not_found"), "detail": found}
    sess = found["session"]
    jr = request("GET", "/api/jobs", params={"session_id": session_id, "limit": max(1, min(500, int(jobs_limit) if isinstance(jobs_limit, int) else 100))})
    jobs = jr.get("data", {}).get("jobs", []) if jr.get("ok") else []
    return {
        "ok": True,
        "session_id": sess.get("id", session_id),
        "title": sess.get("title"),
        "owner": sess.get("tenant_id"),
        "tenant_id": sess.get("tenant_id"),
        "status": sess.get("status"),
        "budget_ceiling_usd": sess.get("spend_limit_usd"),
        "spend_usd": sess.get("current_spend_usd"),
        "remaining_usd": max(0.0, float(sess.get("spend_limit_usd") or 0) - float(sess.get("current_spend_usd") or 0)),
        "created_at": sess.get("created_at"),
        "jobs": [j.get("id") for j in jobs if isinstance(j, dict)],
        "jobs_total": jr.get("data", {}).get("total", len(jobs)) if jr.get("ok") else len(jobs),
        "jobs_returned": len(jobs),
        "jobs_truncated": bool(jr.get("data", {}).get("has_more")) if jr.get("ok") else False,
        "authoritative_plane": "go",
    }


def close_session(session_id: str) -> dict[str, Any]:
    updated = update_session(session_id, {"status": "archived"})
    if not updated.get("ok"):
        return {"ok": False, "error": updated.get("error"), "error_code": updated.get("error_code")}
    return {"ok": True, "session_id": session_id, "status": "archived", "authoritative_plane": "go"}


def session_burn_rate(session_id: str) -> dict[str, Any]:
    found = get_session(session_id)
    if not found.get("ok"):
        return {"ok": False, "error": f"unknown session_id {session_id!r}", "error_code": found.get("error_code", "not_found")}
    sess = found["session"]
    return {
        "ok": True,
        "session_id": session_id,
        "budget_ceiling_usd": sess.get("spend_limit_usd"),
        "spent_usd": sess.get("current_spend_usd"),
        "remaining_usd": max(0.0, float(sess.get("spend_limit_usd") or 0) - float(sess.get("current_spend_usd") or 0)),
        "authoritative_plane": "go",
    }


# --- jobs -----------------------------------------------------------------

def _job_view_to_mcp(view: dict[str, Any], *, session_id: str | None = None) -> dict[str, Any]:
    jid = str(view.get("id") or view.get("job_id") or "")
    out: dict[str, Any] = {
        "ok": True,
        "job_id": jid,
        "id": jid,
        "session_id": view.get("session_id") or session_id,
        "status": str(view.get("status") or "queued").lower(),
        "status_code": view.get("status_code"),
        "provider": "local-simulator",
        "job_type": view.get("job_type"),
        "created_at": view.get("created_at"),
        "authoritative_plane": "go",
        "job": view,
    }
    comp = view.get("compiler_used")
    if comp:
        out["compiler_used"] = comp
    if view.get("result_json") is not None:
        out["result"] = view.get("result_json")
    if view.get("error"):
        out["error"] = view.get("error")
    return out


def find_job_session(job_id: str) -> str | None:
    resp = request("GET", "/api/sessions", params={"limit": 200})
    if not resp.get("ok"):
        return None
    sessions = _unwrap(resp).get("sessions") or []
    for sess in sessions:
        sid = sess.get("id") if isinstance(sess, dict) else None
        if not sid:
            continue
        jr = request("GET", "/api/jobs", params={"session_id": sid, "limit": 500})
        if not jr.get("ok"):
            continue
        for job in _unwrap(jr).get("jobs") or []:
            if isinstance(job, dict) and (job.get("id") == job_id or job.get("job_id") == job_id):
                return sid
    return None


def submit_job(
    circuit_qasm: str,
    *,
    provider: str = "local-simulator",
    shots: int = 1024,
    session_id: str | None = None,
    budget_ceiling_usd: float | None = None,
    estimate_only: bool = False,
    idempotency_key: str | None = None,
    wait: bool = True,
    wait_timeout_s: float = 30.0,
    caller_jurisdictions: list[str] | None = None,
    caller_export_class: str = "any",
    require_review: bool = False,
) -> dict[str, Any]:
    if not isinstance(circuit_qasm, str) or not circuit_qasm.strip():
        return {"ok": False, "error_code": "bad_request", "error": "circuit_qasm is required"}
    if session_id is None:
        created = create_session("mcp-job", "mcp", budget_ceiling_usd if budget_ceiling_usd is not None else 1.0)
        if not created.get("ok"):
            return created
        session_id = created["session_id"]
    else:
        found = get_session(session_id)
        if not found.get("ok"):
            return {"ok": False, "error_code": "not_found", "error": f"unknown session_id {session_id!r}"}
    if estimate_only:
        return {"ok": True, "estimate_only": True, "session_id": session_id,
                "authoritative_plane": "go",
                "estimate": {"provider": provider, "estimated_usd": 0.0 if provider in ("local-simulator", "qiskit-aer-simulator") else None,
                             "heuristic": True, "note": "Go admission is authoritative at dispatch"}}
    payload: dict[str, Any] = {
        "session_id": session_id,
        "qasm": circuit_qasm,
        "backend": provider,
        "shots": int(shots),
        "budget_usd": float(budget_ceiling_usd) if budget_ceiling_usd is not None else 1.0,
        "caller_jurisdictions": caller_jurisdictions or [],
        "caller_export_class": caller_export_class,
        "export_reviewed": not require_review,
    }
    if idempotency_key:
        payload["request_id"] = idempotency_key
    resp = request("POST", "/api/jobs", payload=payload)
    if not resp.get("ok"):
        return resp
    data = _unwrap(resp)
    view = data.get("job") if isinstance(data.get("job"), dict) else data
    out = _job_view_to_mcp(view, session_id=session_id)
    jid = out["job_id"]
    if wait and jid:
        deadline = time.monotonic() + max(0.5, min(120.0, float(wait_timeout_s or 30.0)))
        while time.monotonic() < deadline:
            st = get_job_status(jid, session_id=session_id)
            if st.get("ok"):
                out.update({k: v for k, v in st.items() if k in ("status", "status_code", "result", "error", "ledger_receipt", "result_receipt")})
                if out["status"] in ("completed", "failed", "cancelled"):
                    break
            time.sleep(0.15)
    return out


def get_job_status(job_id: str, *, session_id: str | None = None) -> dict[str, Any]:
    sid = session_id or find_job_session(job_id)
    if not sid:
        return {"ok": False, "error_code": "not_found", "error": "unknown job_id"}
    jid = urllib.parse.quote(str(job_id).strip(), safe="")
    resp = request("GET", f"/api/jobs/{jid}", params={"session_id": sid})
    if not resp.get("ok"):
        return resp
    data = _unwrap(resp)
    view = data.get("job") if isinstance(data.get("job"), dict) else data
    out = _job_view_to_mcp(view, session_id=sid)
    rj = out.get("result")
    if isinstance(rj, dict):
        if isinstance(rj.get("result_receipt"), dict):
            out["result_receipt"] = rj["result_receipt"]
        if isinstance(rj.get("ledger_receipt"), dict):
            out["ledger_receipt"] = rj["ledger_receipt"]
    return out


def get_result(job_id: str, *, session_id: str | None = None) -> dict[str, Any]:
    st = get_job_status(job_id, session_id=session_id)
    if not st.get("ok"):
        return st
    status = st.get("status")
    if status != "completed":
        return {"ok": False, "job_id": job_id, "session_id": st.get("session_id"),
                "status": status, "error": st.get("error") or f"job is {status}", "authoritative_plane": "go"}
    out = {
        "ok": True, "job_id": job_id, "session_id": st.get("session_id"),
        "provider": st.get("provider"), "result": st.get("result"),
        "authoritative_plane": "go",
    }
    if st.get("result_receipt"):
        out["result_receipt"] = st["result_receipt"]
    return out


def cancel_job(job_id: str, *, reason: str = "") -> dict[str, Any]:
    sid = find_job_session(job_id)
    if not sid:
        return {"ok": False, "job_id": job_id, "error": "job not found or already terminal", "error_code": "not_found"}
    jid = urllib.parse.quote(str(job_id).strip(), safe="")
    resp = request("POST", f"/api/jobs/{jid}/cancel", payload={"reason": reason or "cancelled via MCP"})
    if not resp.get("ok"):
        return resp
    data = _unwrap(resp)
    return {"ok": True, "job_id": job_id, "status": "cancelled", "cancelled": bool(data.get("cancelled")),
            "already_terminal": bool(data.get("already_terminal")), "authoritative_plane": "go"}


# --- control loops ---------------------------------------------------------

def _loop_from_go(raw: dict[str, Any]) -> dict[str, Any]:
    return {
        "loop_id": raw.get("id") or raw.get("loop_id") or raw.get("ID"),
        "name": raw.get("name") or raw.get("title") or "",
        "session_id": raw.get("session_id") or raw.get("sessionId") or "",
        "status": str(raw.get("status") or raw.get("state") or "running").lower(),
        "step": raw.get("step") or raw.get("current_step") or 0,
        "total_steps": raw.get("max_steps") or raw.get("total_steps") or 0,
    }


def list_loops(session_id: str | None = None) -> dict[str, Any]:
    resp = request("GET", "/api/loops", params={"session_id": session_id})
    if not resp.get("ok"):
        return resp
    loops = _unwrap(resp).get("loops") or []
    return {"ok": True, "loops": [_loop_from_go(x) for x in loops if isinstance(x, dict)], "authoritative_plane": "go"}


def _loop_lookup(loop_id: str) -> tuple[dict[str, Any] | None, dict[str, Any] | None]:
    listed = list_loops()
    if not listed.get("ok"):
        return None, listed
    for lp in listed.get("loops", []):
        if lp.get("loop_id") == loop_id:
            return lp, None
    return None, {"ok": False, "error": f"unknown loop_id {loop_id!r}", "error_code": "not_found"}


def register_loop(name: str, session_id: str, total_steps: int = 100) -> dict[str, Any]:
    found = get_session(session_id)
    if not found.get("ok"):
        return {"ok": False, "error": f"unknown session_id {session_id!r}", "error_code": "not_found"}
    resp = request("POST", "/api/loops", payload={"session_id": session_id, "max_steps": max(1, int(total_steps))})
    if not resp.get("ok"):
        return resp
    loop = _loop_from_go(_unwrap(resp))
    return {"ok": True, **loop, "authoritative_plane": "go"}


def step_loop(loop_id: str, step_desc: str = "") -> dict[str, Any]:
    lp, err = _loop_lookup(loop_id)
    if err:
        return err
    # Supervised Go loops advance a simulator step; paused/non-running loops
    # report should_run=False (the established step_loop contract).
    if lp is not None and lp.get("status") not in ("running", "queued", "sleeping"):
        return {"ok": True, "should_run": False, "loop_id": loop_id, "status": lp.get("status"), "step": lp.get("step", 0),
                "authoritative_plane": "go"}
    lid = urllib.parse.quote(str(loop_id), safe="")
    resp = request("POST", f"/api/loops/{lid}/step")
    if not resp.get("ok"):
        return resp
    data = _unwrap(resp)
    status = str(data.get("status") or "running").lower()
    return {"ok": True, "should_run": status in ("running", "queued", "sleeping"), "loop_id": loop_id,
            "status": status, "step": (lp or {}).get("step", 0), "desc": step_desc,
            "authoritative_plane": "go"}


def loop_status(loop_id: str) -> dict[str, Any]:
    lp, err = _loop_lookup(loop_id)
    if err:
        return err
    return {"ok": True, **lp, "authoritative_plane": "go"}


def loop_action(loop_id: str, action: str) -> dict[str, Any]:
    lp, err = _loop_lookup(loop_id)
    if err:
        return err
    lid = urllib.parse.quote(str(loop_id), safe="")
    resp = request("POST", f"/api/loops/{lid}/{action}")
    if not resp.get("ok"):
        return resp
    data = _unwrap(resp)
    return {"ok": True, "loop_id": loop_id, "status": str(data.get("status") or f"{action}d"),
            "authoritative_plane": "go"}


# --- provenance ledger -----------------------------------------------------

def write_record(kind: str, payload: dict[str, Any], label: str | None = None) -> dict[str, Any]:
    if not isinstance(kind, str) or not kind.strip():
        return {"ok": False, "error_code": "bad_request", "error": "kind is required"}
    if not isinstance(payload, dict):
        return {"ok": False, "error_code": "bad_request", "error": "payload must be an object"}
    resp = request("POST", "/api/provenance/records", payload={"kind": kind, "payload": payload, "label": label or ""})
    if not resp.get("ok"):
        return resp
    data = _unwrap(resp)
    return {"ok": True, **data, "authoritative_plane": "go"}


def query_records(kind: str | None = None, requester: str | None = None,
                  limit: int = 100, offset: int = 0) -> dict[str, Any]:
    resp = request("GET", "/api/provenance/records", params={
        "kind": kind or "", "requester": requester or "", "limit": limit, "offset": offset,
    })
    if not resp.get("ok"):
        return resp
    data = _unwrap(resp)
    return {**data, "ok": True, "authoritative_plane": "go"}
