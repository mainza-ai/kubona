"""E-01 cross-surface truth test: MCP gateway on the authoritative Go plane.

Starts the real compiled `kubonad` over HTTP (no mocks of Kubona state), then
drives the real MCP Streamable HTTP gateway with `KUBONA_MCP_PLANE=go`.
Verifies sessions, jobs, provenance records and loop operations are the Go
records (visible through REST/ledger), and that the local in-process plane is
used only when explicitly selected.
"""

from __future__ import annotations

import json
import os
import shutil
import socket
import subprocess
import time
import urllib.request
from pathlib import Path

import pytest
from starlette.testclient import TestClient

ROOT = Path(__file__).resolve().parents[2]
CORE = ROOT / "platform" / "core"


def _free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


def _wait_health(url: str, timeout: float = 30.0) -> None:
    deadline = time.time() + timeout
    last = None
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=1) as r:
                if r.status < 500:
                    return
        except Exception as exc:  # noqa: BLE001
            last = exc
        time.sleep(0.1)
    raise RuntimeError(f"kubonad did not become ready: {last}")


def _mcp_call(client: TestClient, name: str, arguments: dict, *, req_id: int = 1) -> dict:
    headers = {
        "Accept": "application/json, text/event-stream",
        "Content-Type": "application/json",
        "Authorization": "Bearer dev-token",
    }
    r = client.post("/mcp?profile=all", headers=headers, json={
        "jsonrpc": "2.0", "id": req_id, "method": "tools/call",
        "params": {"name": name, "arguments": arguments},
    })
    assert r.status_code == 200, r.text
    body = r.json()["result"]
    text_payload = json.loads(body["content"][0]["text"]) if body.get("content") else {}
    structured = body.get("structuredContent") or text_payload
    return {"isError": bool(body.get("isError", False)), "structured": structured, "text": text_payload}


def _rest(base: str, token: str, method: str, path: str, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(base + path, data=data, method=method)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", f"Bearer {token}")
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            raw = resp.read().decode()
            return resp.status, (json.loads(raw) if raw else {})
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, {"raw": raw}


@pytest.fixture()
def live_kubonad(tmp_path, monkeypatch):
    if not shutil.which("go"):
        pytest.skip("go toolchain unavailable for live kubonad cross-surface test")
    bin_path = tmp_path / "kubonad"
    build = subprocess.run(["go", "build", "-o", str(bin_path), "./cmd/kubonad"],
                           cwd=CORE, capture_output=True, text=True)
    if build.returncode != 0:
        pytest.skip(f"cannot build kubonad for live test: {build.stderr[-500:]}")
    port = _free_port()
    base = f"http://127.0.0.1:{port}"
    token = "mcp-go-plane-token"
    env = os.environ.copy()
    env.update({
        "KUBONA_API_TOKEN": token,
        "KUBONA_ALLOW_STATIC_API_TOKEN": "1",
        "KUBONA_SINGLE_LAB": "1",
        "KUBONA_STATE_DIR": str(tmp_path / "state"),
        "KUBONA_ENV": "",
        "KUBONA_AIR_GAPPED": "",
        "KUBONA_RATE_CARD_PATH": str(ROOT / "platform" / "contracts" / "rate-cards.json"),
        "KUBONA_MISSION_DIR": str(tmp_path / "missions"),
        "KUBONA_LEASE_HMAC_KEY": "0" * 64,
        "KUBONA_ALLOW_EPHEMERAL_SIGNER": "1",
        "KUBONA_GIT_SHA": "test-sha",
    })
    proc = subprocess.Popen(
        [str(bin_path), "--db", str(tmp_path / "kubona.db"), "--bind", "127.0.0.1", "--port", str(port)],
        cwd=CORE, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    try:
        try:
            _wait_health(f"{base}/api/health")
        except Exception:
            proc.terminate()
            try:
                out, _ = proc.communicate(timeout=5)
            except Exception:
                out = ""
            raise RuntimeError(f"kubonad failed to start: {out[-2000:]}")
        monkeypatch.setenv("KUBONA_MCP_PLANE", "go")
        monkeypatch.setenv("KUBONA_API_URL", base)
        monkeypatch.setenv("KUBONA_API_TOKEN", token)
        yield base, token
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()


def _gateway_client():
    from kubona.mcp.auth import DevAuthProvider
    from kubona.mcp.http_gateway import make_http_gateway
    from kubona.mcp.servers._mount import build_gateway

    gw = build_gateway(require_auth=True, auth=DevAuthProvider())
    return TestClient(make_http_gateway(gw), base_url="http://127.0.0.1:8123")


def test_mcp_go_plane_create_session_provenance_and_job_visible_to_rest(live_kubonad, monkeypatch):
    base, token = live_kubonad
    with _gateway_client() as client:
        created = _mcp_call(client, "create_session", {
            "name": "mcp-go-session", "owner": "agent", "budget_ceiling_usd": 0.0,
        })
        assert created["isError"] is False, created
        env = created["structured"]
        assert env["ok"] is True and env["authoritative_plane"] == "go"
        sid = env["session_id"]
        # Every MCP call is linked into the Go hash-chained provenance ledger
        # with a call_id and ledger record hash (audit export not siloed).
        audit_q = _mcp_call(client, "query_records", {"kind": "mcp_tool_call", "limit": 20})
        assert audit_q["isError"] is False, audit_q
        audit_rows = audit_q["structured"].get("records") or []
        mcp_rows = [row for row in audit_rows if row.get("kind") == "mcp_tool_call"]
        assert any(
            isinstance(row.get("payload"), dict)
            and row["payload"].get("tool") == "create_session"
            and row["payload"].get("call_id")
            and isinstance(row.get("event_id"), int)
            for row in mcp_rows
        ), mcp_rows
        # The same session is readable through kubonad's REST API.
        code, sess = _rest(base, token, "GET", f"/api/sessions/{sid}")
        assert code == 200 and sess["id"] == sid and sess["spend_limit_usd"] == 0.0, (code, sess)
        # Provenance write_record lands in the Go hash-chained ledger, covered by /api/ledger/verify.
        prov = _mcp_call(client, "write_record", {
            "kind": "experiment",
            "payload": {"circuit_hash": "mcp-go-plane-hash", "provider": "local-simulator", "shots": 8},
            "label": "public",
        })
        assert prov["isError"] is False, prov
        rec_env = prov["structured"]
        assert rec_env["ok"] is True and rec_env["authoritative_plane"] == "go"
        q = _mcp_call(client, "query_records", {"kind": "experiment", "limit": 10})
        assert q["isError"] is False, q
        records = q["structured"].get("records") or []
        assert any(r.get("kind") == "experiment" and str(r.get("payload", "")).find("mcp-go-plane-hash") >= 0
                   for r in records), records
        code, verified = _rest(base, token, "GET", "/api/ledger/verify?session_id=provenance:public")
        assert code == 200 and verified.get("ok") is True and verified.get("fault_count") == 0, verified
        # Control-plane loops are Go records too.
        loop = _mcp_call(client, "register_loop", {"name": "go-loop", "session_id": sid, "total_steps": 5})
        assert loop["isError"] is False and loop["structured"]["authoritative_plane"] == "go", loop
        lid = loop["structured"]["loop_id"]
        code, loops = _rest(base, token, "GET", "/api/loops")
        assert code == 200 and any(str(loop.get("id") or loop.get("loop_id")) == lid for loop in loops.get("loops", [])), loops
        # Job submission delegates to Go: the returned job id is in Go's /api/jobs row/ledger.
        qasm = 'OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[1];\ncreg c[1];\nx q[0];\nmeasure q -> c;\n'
        sub = _mcp_call(client, "submit_job", {
            "circuit_qasm": qasm, "provider": "local-simulator", "shots": 8,
            "session_id": sid, "budget_ceiling_usd": 0.01, "wait": False, "idempotency_key": "mcp-go-job-1",
        }, req_id=4)
        assert sub["isError"] is False, sub
        je = sub["structured"]
        assert je["ok"] is True and je["authoritative_plane"] == "go" and je["job_id"], je
        jid = je["job_id"]
        # Go REST scoped job read returns the same id (session/job plane is shared).
        code, job = _rest(base, token, "GET", f"/api/jobs/{jid}?session_id={sid}")
        assert code == 200 and job["job"]["id"] == jid, (code, job)
        # MCP polling reads the Go job row as well.
        polled = _mcp_call(client, "get_job_status", {"job_id": jid}, req_id=5)
        assert polled["structured"]["job_id"] == jid and polled["structured"]["authoritative_plane"] == "go"
        # Ledger exported for the session contains the job_queued event.
        code, exported = _rest(base, token, "POST", "/api/ledger/export", {"session_id": sid, "format": "json"})
        assert code == 200 and any(e.get("event_type") in ("job_queued", "job_started", "job_settled")
                                   for e in exported.get("events", [])), exported


def test_mcp_local_plane_requires_explicit_selection_and_is_isolated(live_kubonad, monkeypatch):
    base, token = live_kubonad
    # Unconfigured plane fails closed with typed remediation.
    monkeypatch.setenv("KUBONA_MCP_PLANE", "")
    monkeypatch.delenv("KUBONA_API_URL", raising=False)
    monkeypatch.delenv("KUBONA_API_TOKEN", raising=False)
    monkeypatch.delenv("KUBONA_MCP_TOKEN", raising=False)
    monkeypatch.delenv("KUBONA_MCP_TOKEN_FILE", raising=False)
    with _gateway_client() as client:
        unconf = _mcp_call(client, "create_session", {"name": "no-plane", "owner": "agent"})
        assert unconf["isError"] is True
        err = unconf["structured"]["error"]
        assert err["code"] == "authoritative_plane_unconfigured" and err["remediation"]
    # Explicit local plane works in isolation and its session id is NOT in Go.
    monkeypatch.setenv("KUBONA_MCP_PLANE", "local")
    with _gateway_client() as client:
        local = _mcp_call(client, "create_session", {"name": "local-only", "owner": "agent", "budget_ceiling_usd": 1.0})
        assert local["isError"] is False
        assert local["structured"]["authoritative_plane"] == "local"
        sid = local["structured"]["session_id"]
        code, _ = _rest(base, token, "GET", f"/api/sessions/{sid}")
        assert code == 404
