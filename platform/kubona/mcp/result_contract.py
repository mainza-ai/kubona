"""Uniform MCP tool result contract (E-02).

Every MCP tool invoked through the gateway returns one normalized envelope:

    {"ok": bool,
     "data": {...},                       # present on success
     "error": {"code", "message", "remediation"},  # present on failure
     "meta": {"server", "tool", "contract", "plane"}}

Legacy top-level fields from the underlying tool are preserved so existing
clients keep reading them, while new clients can rely on the stable envelope.
Operational/authorization/sidecar failures are surfaced with MCP
``isError: true`` (never a successful result that merely embeds ``ok:false``).
"""

from __future__ import annotations

import json
from typing import Any

from mcp.types import CallToolResult, TextContent

CONTRACT_VERSION = "kubona.mcp.result/v1"

_REMEDIATION = {
    "forbidden": "Verify bearer token scopes and tenant ownership; cross-lab access requires a live grant.",
    "unauthorized": "Present a valid Bearer token (operator or scoped agent principal).",
    "bad_request": "Fix the request arguments or parameters as reported and retry.",
    "not_found": "Check the identifier belongs to your session/tenant before retrying.",
    "approval_required": "Paid execution requires human/mandate approval; use a zero-cost simulator for free runs.",
    "server_misconfigured": "Configure KUBONA_API_URL and an MCP service token (kubonad API reachable).",
    "bridge_unavailable": "Check kubonad and the bridge sidecar are running and retry.",
    "lacuna_disabled": "Enable the literature sidecar explicitly (KUBONA_LACUNA_ENABLED=1, air-gap off) or use an offline fixture/cache.",
    "upstream_unavailable": "Upstream sidecar unavailable or circuit breaker open; retry later or use a cached/offline fixture.",
    "plane_unconfigured": "Configure the authoritative Go plane (KUBONA_MCP_PLANE=go with kubonad/token) or explicitly set KUBONA_MCP_PLANE=local for the isolated dev fallback.",
    "authoritative_plane_unconfigured": "Configure the authoritative Go plane (KUBONA_MCP_PLANE=go with kubonad/token) or explicitly set KUBONA_MCP_PLANE=local for the isolated dev fallback.",
}


def _error_code(raw: dict[str, Any], status: Any) -> str:
    for key in ("error_code", "code"):
        val = raw.get(key)
        if isinstance(val, str) and val.strip():
            return val.strip()
    err = raw.get("error")
    if isinstance(err, dict):
        for key in ("code", "error_code"):
            val = err.get(key)
            if isinstance(val, str) and val.strip():
                return val.strip()
    if status == 401:
        return "unauthorized"
    if status == 403:
        return "forbidden"
    if status == 404:
        return "not_found"
    if isinstance(status, int) and status >= 500:
        return "internal"
    return "tool_error"


def _error_message(raw: dict[str, Any], code: str) -> str:
    err = raw.get("error")
    if isinstance(err, dict):
        for key in ("message", "error", "detail"):
            val = err.get(key)
            if isinstance(val, str) and val.strip():
                return val.strip()[:1000]
    if isinstance(err, str) and err.strip():
        return err.strip()[:1000]
    for key in ("message", "detail", "reason"):
        val = raw.get(key)
        if isinstance(val, str) and val.strip():
            return val.strip()[:1000]
    return code


def _remediation(raw: dict[str, Any], code: str) -> str:
    err = raw.get("error")
    if isinstance(err, dict):
        val = err.get("remediation")
        if isinstance(val, str) and val.strip():
            return val.strip()
    val = raw.get("remediation")
    if isinstance(val, str) and val.strip():
        return val.strip()
    steps = raw.get("enablement_steps")
    if isinstance(steps, list) and steps:
        return "; ".join(str(x) for x in steps[:4])
    return _REMEDIATION.get(code, "Inspect the typed error and remediation metadata, then retry or escalate.")


def result_is_ok(raw: Any) -> bool:
    if not isinstance(raw, dict):
        return True
    if isinstance(raw.get("ok"), bool):
        return raw["ok"]
    if isinstance(raw.get("success"), bool):
        return raw["success"]
    if isinstance(raw.get("valid"), bool):
        return raw["valid"]
    err = raw.get("error")
    if err not in (None, "", {}, []):
        return False
    if raw.get("error_code") or raw.get("code"):
        return False
    return True


def normalize_result(server: str, tool: str, raw: Any, *, plane: str = "") -> dict[str, Any]:
    """Return the canonical envelope while preserving legacy top-level fields."""
    meta = {
        "server": server,
        "tool": tool,
        "contract": CONTRACT_VERSION,
        **({"plane": plane} if plane else {}),
    }
    if not isinstance(raw, dict):
        return {"ok": True, "data": raw, "error": None, "meta": meta}
    out: dict[str, Any] = dict(raw)
    ok = result_is_ok(raw)
    out["ok"] = ok
    if ok:
        if "data" not in out:
            out["data"] = {
                k: v for k, v in raw.items()
                if k not in ("ok", "error", "error_code", "remediation", "meta")
            }
        out["error"] = None
    else:
        code = _error_code(raw, raw.get("status"))
        message = _error_message(raw, code)
        remediation = _remediation(raw, code)
        legacy_error = raw.get("error")
        if isinstance(legacy_error, str) and legacy_error.strip():
            out["legacy_error"] = legacy_error.strip()[:1000]
        out["error_code"] = code
        out["error"] = {"code": code, "message": message, "remediation": remediation}
        if "data" not in out:
            out["data"] = None
    out["meta"] = meta
    return out


def to_call_tool_result(envelope: dict[str, Any]) -> CallToolResult:
    return CallToolResult(
        content=[TextContent(type="text", text=json.dumps(envelope, sort_keys=True, default=str))],
        structured_content=envelope,
        is_error=not bool(envelope.get("ok")),
    )
