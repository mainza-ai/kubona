"""L-03 end-to-end production-mode MCP gateway tests for chemistry tools.

The Go HTTP route + real bridge process are covered by
platform/core/pkg/api/chemistry_real_bridge_test.go. Here the real
production-mode Python MCP gateway (opaque service-token auth, policy
enforcement, HTTP /mcp transport) calls the two chemistry tools against a
local captured HTTP core endpoint, proving the service token carries the
required scopes and the outbound Authorization header / payload reach the
core path without a policy refusal.
"""

from __future__ import annotations

import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from starlette.testclient import TestClient


class _CoreCapture:
    def __init__(self):
        self.requests: list[dict] = []

    def handler(self):
        capture = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *_args):  # noqa: D401 - silence test server
                return

            def do_POST(self):  # noqa: N802 - stdlib naming
                length = int(self.headers.get("Content-Length", "0") or 0)
                raw = self.rfile.read(length).decode("utf-8") if length else "{}"
                body = json.loads(raw or "{}")
                capture.requests.append({
                    "path": self.path,
                    "authorization": self.headers.get("Authorization", ""),
                    "body": body,
                })
                if self.path == "/api/chemistry/protocol-check":
                    payload = {
                        "success": True, "kind": "chemistry_protocol_check",
                        "ok": True, "consistent": True, "allowed": True,
                        "protocol_diff": None, "policy_hashes": ["a" * 64],
                    }
                elif self.path == "/api/chemistry/mlip-screen":
                    payload = {
                        "success": True, "kind": "chemistry_mlip_screening", "ok": True,
                        "advisory_only": True, "anchored": False, "claimable": False,
                        "measured": False, "hardware": False,
                        "predictions": [{"id": "c", "predicted_energy_hartree": -1.1}],
                    }
                else:
                    self.send_response(404)
                    self.end_headers()
                    return
                encoded = json.dumps(payload).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(encoded)))
                self.end_headers()
                self.wfile.write(encoded)

        return Handler


def _mcp_post(client: TestClient, token: str, method: str, params: dict):
    headers = {
        "Accept": "application/json, text/event-stream",
        "Content-Type": "application/json",
        "Authorization": f"Bearer {token}",
    }
    return client.post(
        "/mcp?profile=science",
        headers=headers,
        json={"jsonrpc": "2.0", "id": 1, "method": method, "params": params},
    )


def test_production_mcp_gateway_calls_chemistry_tools_with_service_token(tmp_path, monkeypatch):
    from kubona.mcp import outbound_auth
    from kubona.mcp.http_gateway import make_http_gateway
    from kubona.mcp.servers._mount import build_gateway
    from kubona.security.oauth import OpaqueTokenAuthProvider
    from kubona.security.principals import PrincipalStore
    from kubona.security.opaque_tokens import OpaqueTokenStore

    monkeypatch.setenv("KUBONA_ENV", "production")
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.delenv("KUBONA_MCP_TOKEN", raising=False)
    monkeypatch.delenv("KUBONA_API_TOKEN", raising=False)
    monkeypatch.delenv("KUBONA_AGENT_TOKENS_PATH", raising=False)
    monkeypatch.delenv("KUBONA_AGENT_PRINCIPALS_PATH", raising=False)
    monkeypatch.delenv("KUBONA_MCP_TOKEN_FILE", raising=False)

    capture = _CoreCapture()
    server = ThreadingHTTPServer(("127.0.0.1", 0), capture.handler())
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        monkeypatch.setenv("KUBONA_CORE_URL", f"http://127.0.0.1:{server.server_address[1]}")
        service_token = outbound_auth.ensure_service_token()
        monkeypatch.setenv("KUBONA_MCP_TOKEN_FILE", str(outbound_auth.service_token_file()))

        tokens_path, principals_path = outbound_auth._agent_store_paths()
        ps = PrincipalStore(principals_path)
        ts = OpaqueTokenStore(tokens_path, principals_store=ps)
        auth = OpaqueTokenAuthProvider(ts)
        gw = build_gateway(require_auth=True, auth=auth)
        app = make_http_gateway(gw)

        with TestClient(app, base_url="http://127.0.0.1:8123") as client:
            # Unauthenticated /mcp stays 401.
            anon = client.post(
                "/mcp?profile=science",
                headers={"Accept": "application/json, text/event-stream", "Content-Type": "application/json"},
                json={"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                      "params": {"name": "check_active_space_consistency", "arguments": {"points": []}}},
            )
            assert anon.status_code == 401

            policy_hash = "a" * 64
            r = _mcp_post(client, service_token, "tools/call", {
                "name": "check_active_space_consistency",
                "arguments": {"points": [{"active_space_policy_hash": policy_hash},
                                         {"active_space_policy_hash": policy_hash}]},
            })
            assert r.status_code == 200, r.text
            result = json.loads(r.json()["result"]["content"][0]["text"])
            assert result["ok"] is True and result["data"]["consistent"] is True
            assert result["data"]["success"] is True
            assert not r.json()["result"].get("isError", False)

            graphs = [
                {"id": f"g{i}", "coords": [[0, 0, 0], [0, 0, r]], "charges": [1, 1]}
                for i, r in enumerate((0.6, 0.8, 1.0, 1.2))
            ]
            r2 = _mcp_post(client, service_token, "tools/call", {
                "name": "fit_chemistry_mlip",
                "arguments": {
                    "train_graphs": graphs,
                    "train_energies": [-0.98, -1.10, -1.12, -1.07],
                    "candidate_graphs": [
                        {"id": "c", "coords": [[0, 0, 0], [0, 0, 0.9]], "charges": [1, 1]}
                    ],
                },
            })
            assert r2.status_code == 200, r2.text
            result2 = json.loads(r2.json()["result"]["content"][0]["text"])
            assert result2["ok"] is True
            assert result2["data"]["advisory_only"] is True
            assert result2["data"]["claimable"] is False

            # Explicit refusal: a low-scope agent token cannot call a write tool.
            low_ps = PrincipalStore(principals_path)
            low = low_ps.create("read-only-agent", "operator", "default",
                                ("api:read", "science:read"), rate_per_minute=60)
            low_ts = OpaqueTokenStore(tokens_path, principals_store=low_ps)
            low_token, _ = low_ts.issue("", "default", ("api:read", "science:read"), 600,
                                        role="agent", principal_id=low.principal_id)
            denied = client.post(
                "/rpc",
                headers={"Authorization": f"Bearer {low_token}"},
                json={"server": "science", "tool": "propose_hypothesis",
                      "args": {"session_id": "s", "statement": "x"}},
            )
            assert denied.status_code == 403
            assert "lacks" in denied.json()["error"]

        # Both tool calls hit kubonad's chemistry paths with the managed
        # service bearer token (never the legacy static operator token).
        assert [req["path"] for req in capture.requests] == [
            "/api/chemistry/protocol-check", "/api/chemistry/mlip-screen",
        ]
        for req in capture.requests:
            assert req["authorization"] == f"Bearer {service_token}"
        assert capture.requests[0]["body"]["points"][0]["active_space_policy_hash"] == policy_hash
        assert capture.requests[1]["body"]["train_graphs"][0]["id"] == "g0"
    finally:
        server.shutdown()
        server.server_close()
