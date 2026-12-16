"""Lacuna sidecar client: policy-gated, cached, read-only research access.

The client speaks MCP Streamable HTTP directly to Lacuna's public endpoint. It
is deliberately not mounted inside the gateway: callers get an explicit cache,
air-gap refusal, and source receipts.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import json
from pathlib import Path
from typing import Any

import httpx

from kubona.literature.lacuna import is_lacuna_enabled
from kubona.safety import is_airgapped, redact_outbound_text

DEFAULT_ENDPOINT = "https://lacuna.tiptreesystems.com/api/mcp"


class LacunaRefused(RuntimeError):
    """Raised when policy forbids network access."""


class LacunaClient:
    def __init__(
        self,
        endpoint: str = DEFAULT_ENDPOINT,
        *,
        timeout: float = 20.0,
        cache_path: str | Path | None = None,
        transport: httpx.BaseTransport | None = None,
        allow_network: bool | None = None,
    ):
        if allow_network is None:
            allow_network = is_lacuna_enabled() and not is_airgapped()
        self.endpoint = endpoint.rstrip("/")
        self.allow_network = allow_network
        self.cache_path = Path(cache_path) if cache_path else None
        self._client = httpx.Client(timeout=timeout, transport=transport)
        from kubona.tls_telemetry import attach_tls_telemetry
        attach_tls_telemetry(self._client, purpose="research:lacuna")
        self._session_id: str | None = None
        self._initialized = False
        self._cache: dict[str, Any] = {}
        if self.cache_path and self.cache_path.exists():
            try:
                self._cache = json.loads(self.cache_path.read_text())
            except Exception:
                self._cache = {}

    def close(self) -> None:
        self._client.close()

    def _headers(self) -> dict[str, str]:
        h = {"Accept": "application/json, text/event-stream", "Content-Type": "application/json"}
        if self._session_id:
            h["Mcp-Session-Id"] = self._session_id
        return h

    def _parse(self, resp: httpx.Response) -> Any:
        sid = resp.headers.get("mcp-session-id")
        if sid:
            self._session_id = sid
        if resp.status_code >= 400:
            raise RuntimeError(f"lacuna: HTTP {resp.status_code}: {resp.text[:300]}")
        text = resp.text.strip()
        if not text:
            return None
        if text.startswith("event:") or "\ndata:" in text or text.startswith("data:"):
            chunks = []
            for line in text.splitlines():
                if line.startswith("data:"):
                    chunks.append(line[5:].strip())
            text = "\n".join(chunks)
        return json.loads(text)

    def _rpc(self, method: str, params: dict[str, Any] | None = None) -> Any:
        if not self.allow_network:
            raise LacunaRefused("Lacuna network access is disabled by air-gap policy")
        payload = {"jsonrpc": "2.0", "id": 1, "method": method, "params": params or {}}
        resp = self._client.post(self.endpoint, headers=self._headers(), json=payload)
        data = self._parse(resp)
        if isinstance(data, dict) and "error" in data:
            raise RuntimeError(f"lacuna: {data['error']}")
        return data.get("result") if isinstance(data, dict) else data

    def initialize(self) -> dict[str, Any]:
        if self._initialized:
            return {"initialized": True}
        result = self._rpc("initialize", {
            "protocolVersion": "2025-06-18",
            "capabilities": {},
            "clientInfo": {"name": "kubona-research-sidecar", "version": "0.1.0"},
        })
        self._initialized = True
        return result or {}

    def call(self, tool: str, arguments: dict[str, Any] | None = None, *, use_cache: bool = True) -> Any:
        raw_args = arguments or {}
        safe_args = {
            k: (redact_outbound_text(v) if isinstance(v, str) else v)
            for k, v in raw_args.items()
        }
        key = hash_sha256_hex((tool + "\x00" + json.dumps(safe_args, sort_keys=True)).encode())
        if use_cache and key in self._cache:
            return self._cache[key]
        self.initialize()
        result = self._rpc("tools/call", {"name": tool, "arguments": safe_args})
        out = result
        if isinstance(result, dict) and isinstance(result.get("content"), list):
            texts = [c.get("text", "") for c in result["content"] if c.get("type") == "text"]
            if texts:
                joined = "\n".join(texts)
                try:
                    out = json.loads(joined)
                except Exception:
                    out = joined
        if use_cache:
            self._cache[key] = out
            self._write_cache()
        return out

    def search(self, query: str, *, search_type: str = "paper", limit: int = 5) -> Any:
        return self.call("search_lacuna", {"query": query, "search_type": search_type, "limit": limit})

    def _write_cache(self) -> None:
        if not self.cache_path:
            return
        self.cache_path.parent.mkdir(parents=True, exist_ok=True)
        self.cache_path.write_text(json.dumps(self._cache, indent=2, sort_keys=True))
