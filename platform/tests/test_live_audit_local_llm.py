"""L-06 local-first LLM doctor/reachability tests (no cloud egress)."""

from __future__ import annotations

import json
import socket
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from kubona.run import _doctor_llm


def _closed_port() -> int:
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


def _serve(status: int, body: dict):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_args):
            return

        def do_GET(self):  # noqa: N802 - stdlib naming
            raw = json.dumps(body).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

    srv = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv


def test_doctor_reports_unreachable_local_engine_and_cloud_opt_in(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.setenv("KUBONA_LLM_PROVIDER", "strata")
    monkeypatch.setenv("STRATA_MODEL", "iq3_s")
    monkeypatch.setenv("STRATA_BASE_URL", f"http://127.0.0.1:{_closed_port()}/v1")
    monkeypatch.delenv("KUBONA_LLM_CLOUD", raising=False)

    text, ok = _doctor_llm()
    assert ok is False
    assert "active=strata" in text
    assert "local=http://127.0.0.1:" in text and "UNREACHABLE" in text
    assert "remediation:" in text
    assert "cloud=not opted in" in text
    assert "cloud_fallback=active" not in text

    monkeypatch.setenv("KUBONA_LLM_CLOUD", "1")
    text, ok = _doctor_llm()
    assert ok is False
    assert "cloud=opted_in" in text and "cloud_fallback=active" in text


def test_doctor_reports_reachable_local_engine(tmp_path, monkeypatch):
    srv = _serve(200, {"data": [{"id": "local-model"}]})
    try:
        port = srv.server_address[1]
        monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
        monkeypatch.setenv("KUBONA_LLM_PROVIDER", "omlx")
        monkeypatch.setenv("OMLX_MODEL", "local-model")
        monkeypatch.setenv("OMLX_BASE_URL", f"http://127.0.0.1:{port}/v1")
        text, ok = _doctor_llm()
        assert ok is True, text
        assert "reachable" in text and "UNREACHABLE" not in text
    finally:
        srv.shutdown()
        srv.server_close()


def test_doctor_reports_http_403_bad_host_reason(tmp_path, monkeypatch):
    srv = _serve(403, {"error": "Open the local Strata app to use host controls.", "code": "bad-host"})
    try:
        port = srv.server_address[1]
        monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
        monkeypatch.setenv("KUBONA_LLM_PROVIDER", "strata")
        monkeypatch.setenv("STRATA_BASE_URL", f"http://127.0.0.1:{port}/v1")
        text, ok = _doctor_llm()
        assert ok is False
        assert "UNREACHABLE" in text and "HTTP 403" in text and "bad-host" in text
    finally:
        srv.shutdown()
        srv.server_close()
