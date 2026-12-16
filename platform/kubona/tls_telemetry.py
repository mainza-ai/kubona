"""Outbound TLS telemetry for Python HTTP clients.

Python's stdlib ``ssl`` exposes the negotiated TLS version and cipher after the
handshake (``SSLObject.version()`` / ``cipher()``). Python 3.15 adds
``SSLSocket.group()`` (and some builds expose ``get_negotiated_group()``);
older runtimes such as the pinned Python 3.11 image do not expose the
negotiated group at all. This module records every observable field as
structured JSON logs, flags pre-TLS-1.3 downgrades, and honestly reports
``tls_group_available: false`` when the runtime has no getter.
"""
from __future__ import annotations

import logging
from typing import Any

from kubona.logging import get_logger

_LOGGER = "tls"


def inspect_ssl_object(ssl_obj: Any) -> dict[str, Any] | None:
    if ssl_obj is None:
        return None
    version = ""
    cipher = ""
    try:
        if hasattr(ssl_obj, "version"):
            version = str(ssl_obj.version() or "")
        if hasattr(ssl_obj, "cipher"):
            c = ssl_obj.cipher()
            if isinstance(c, tuple) and c:
                cipher = str(c[0] or "")
    except Exception:  # noqa: BLE001 - telemetry must never break requests
        return None
    group: str | None = None
    group_available = False
    get_group = getattr(ssl_obj, "get_negotiated_group", None)
    if not callable(get_group):
        get_group = getattr(ssl_obj, "group", None)
    if callable(get_group):
        group_available = True
        try:
            value = get_group()
            if value:
                group = str(value)
        except Exception:  # noqa: BLE001
            group = None
    tls13 = version == "TLSv1.3"
    return {
        "tls_version": version,
        "cipher": cipher,
        "tls13": tls13,
        "downgrade": bool(version) and not tls13,
        "tls_group": group,
        "tls_group_available": group_available,
    }


def extract_tls_info(response: Any) -> dict[str, Any] | None:
    try:
        extensions = getattr(response, "extensions", None) or {}
        network_stream = extensions.get("network_stream")
        if network_stream is None or not hasattr(network_stream, "get_extra_info"):
            return None
        ssl_obj = network_stream.get_extra_info("ssl_object")
        return inspect_ssl_object(ssl_obj)
    except Exception:  # noqa: BLE001
        return None


def record_outbound_tls(response: Any, *, purpose: str = "", logger: logging.Logger | None = None) -> dict[str, Any] | None:
    info = extract_tls_info(response)
    if info is None:
        return None
    log = logger or get_logger(_LOGGER)
    extra = {"purpose": purpose or "outbound", **info}
    if info.get("downgrade"):
        log.warning("outbound_tls_downgrade", extra=extra)
    else:
        log.info("outbound_tls", extra=extra)
    return info


def tls_response_hook(purpose: str):
    def _hook(response: Any) -> None:
        record_outbound_tls(response, purpose=purpose)
    return _hook


def attach_tls_telemetry(client: Any, *, purpose: str) -> Any:
    """Attach the telemetry response hook to an httpx Client (idempotent)."""
    hooks = getattr(client, "event_hooks", None)
    if not isinstance(hooks, dict):
        return client
    hook = tls_response_hook(purpose)
    hooks.setdefault("response", [])
    # Tag the hook so repeated attachment doesn't duplicate log lines.
    hook._kubona_tls_hook = True  # type: ignore[attr-defined]
    if not any(getattr(h, "_kubona_tls_hook", False) for h in hooks["response"]):
        hooks["response"].append(hook)
    return client
