"""Outbound service credential for MCP servers calling kubonad.

Production disables the shared static ``KUBONA_API_TOKEN`` bearer unless an
operator explicitly opts into break-glass. MCP tools that proxy to kubonad
therefore need a real scoped credential. This module reuses the existing
owner-bound opaque agent-token rail: a fixed ``agp_mcp_gateway`` service
principal granted the gateway's explicit core API and per-tool policy scopes
(never a wildcard) with a short-lived (24h) hashed token.

Resolution order for tool calls:
  1. explicit ``KUBONA_MCP_TOKEN`` (operator-issued, never auto-rotated)
  2. ``KUBONA_MCP_TOKEN_FILE`` (auto-managed JSON, 0600 in the state root)
  3. legacy ``KUBONA_API_TOKEN`` (local/dev or explicit production break-glass)

``ensure_service_token`` runs when the production gateway boots and a
background rotator keeps the managed token fresh while the process runs
(unless disabled with ``KUBONA_MCP_SERVICE_AUTO=0``). If the service principal
is suspended or revoked the manager fails closed instead of re-activating it.
"""

from __future__ import annotations

import json
import logging
import os
import threading
import time
from pathlib import Path

SERVICE_PRINCIPAL_ID = "agp_mcp_gateway"
SERVICE_PRINCIPAL_NAME = "kubona-mcp-gateway"
# Core kubonad API scopes plus every explicit scope in the MCP tool policy.
# Kept sorted/static so review diffs are obvious; a test pins it to the union
# of ``security.policy.TOOL_SCOPES`` so adding a tool cannot silently leave the
# gateway unable to authorize it. No wildcard scope is ever granted.
CORE_API_SCOPES = ("api:read", "api:write")
SERVICE_TOOL_SCOPES = (
    "compiler:read",
    "control:manage",
    "control:override",
    "control:read",
    "cost:approve",
    "cost:manage",
    "cost:read",
    "crypto:read",
    "execution:override",
    "execution:read",
    "execution:submit",
    "literature:read",
    "provenance:read",
    "provenance:write",
    "providers:read",
    "science:execute",
    "science:read",
    "science:write",
    "world:read",
    "world:write",
)
SERVICE_SCOPES = (*CORE_API_SCOPES, *SERVICE_TOOL_SCOPES)
SERVICE_TOKEN_TTL_S = 86400
SERVICE_TOKEN_RENEW_MARGIN_S = 3600
SERVICE_TOKEN_ROTATE_CHECK_S = 300

_logger = logging.getLogger("kubona-mcp-outbound-auth")
_lock = threading.Lock()
_rotator: threading.Thread | None = None
_rotator_stop: threading.Event | None = None


def service_token_file() -> Path:
    """Path of the auto-managed token document (0600)."""
    explicit = os.environ.get("KUBONA_MCP_TOKEN_FILE", "").strip()
    if explicit:
        return Path(explicit)
    from kubona import config

    return config.state_path("mcp_service_token.json")


def _agent_store_paths() -> tuple[Path, Path]:
    """Same resolution as ``kubona.run.build_auth`` and Go kubonad defaults."""
    from kubona import config

    tokens = Path(
        os.environ.get("KUBONA_AGENT_TOKENS_PATH", "").strip()
        or config.state_path("agent_tokens.json")
    )
    principals = Path(
        os.environ.get("KUBONA_AGENT_PRINCIPALS_PATH", "").strip()
        or config.state_path("agent_principals.json")
    )
    return tokens, principals


def _read_token_doc(path: Path) -> dict | None:
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    if not isinstance(raw, dict) or not isinstance(raw.get("token"), str):
        return None
    try:
        expires = float(raw.get("expires_at", 0))
    except (TypeError, ValueError):
        return None
    raw["expires_at"] = expires
    return raw


def _write_token_doc(path: Path, doc: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    tmp = path.with_name(path.name + ".tmp")
    tmp.write_text(json.dumps(doc, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    tmp.chmod(0o600)
    os.replace(tmp, path)


def _ensure_principal(principals_path: Path):
    from kubona.security.principals import (
        STATUS_ACTIVE,
        PrincipalError,
        PrincipalStore,
    )

    tenant = (os.environ.get("KUBONA_MCP_SERVICE_TENANT", "").strip() or "default")
    owner = (os.environ.get("KUBONA_MCP_SERVICE_OWNER", "").strip() or "operator")
    store = PrincipalStore(principals_path)
    try:
        p = store.get(SERVICE_PRINCIPAL_ID)
    except PrincipalError:
        p = store.create(
            SERVICE_PRINCIPAL_NAME,
            owner,
            tenant,
            SERVICE_SCOPES,
            role="agent",
            rate_per_minute=600,
            burst=200,
            daily_budget_calls=1_000_000,
            principal_id=SERVICE_PRINCIPAL_ID,
        )
    if p.status != STATUS_ACTIVE:
        raise RuntimeError(
            f"MCP service principal {SERVICE_PRINCIPAL_ID!r} is {p.status}: refusing to issue token"
        )
    missing = [s for s in SERVICE_SCOPES if s not in set(p.scopes)]
    if missing:
        # Versioned built-in service principal: grant missing explicit scopes
        # atomically while ACTIVE. Suspended/revoked principals were refused
        # above and are never re-activated.
        try:
            p = store.ensure_scopes(SERVICE_PRINCIPAL_ID, SERVICE_SCOPES)
        except PrincipalError as exc:
            raise RuntimeError(
                f"MCP service principal {SERVICE_PRINCIPAL_ID!r} could not grant required scopes: {exc}"
            ) from exc
    still_missing = [s for s in SERVICE_SCOPES if s not in set(p.scopes)]
    if still_missing:
        raise RuntimeError(
            f"MCP service principal {SERVICE_PRINCIPAL_ID!r} lacks required scopes {still_missing}"
        )
    return p


def ensure_service_token(*, force: bool = False) -> str:
    """Return a valid service bearer, issuing/renewing the stored token if needed."""
    with _lock:
        tokens_path, principals_path = _agent_store_paths()
        token_file = service_token_file()

        from kubona.security.opaque_tokens import OpaqueTokenStore, TokenError
        from kubona.security.principals import PrincipalStore

        ps = PrincipalStore(principals_path)
        ts = OpaqueTokenStore(tokens_path, principals_store=ps)

        if not force:
            doc = _read_token_doc(token_file)
            if doc is not None:
                try:
                    rec = ts.verify(doc["token"])
                    remaining = rec.expires_at - time.time()
                    if remaining > SERVICE_TOKEN_RENEW_MARGIN_S and set(SERVICE_SCOPES) <= set(rec.scopes):
                        return doc["token"]
                except TokenError:
                    pass

        p = _ensure_principal(principals_path)
        # Re-open stores after principal creation so linked token issuance sees it.
        ps = PrincipalStore(principals_path)
        ts = OpaqueTokenStore(tokens_path, principals_store=ps)
        try:
            plain, rec = ts.issue(
                "",
                p.tenant_id,
                SERVICE_SCOPES,
                SERVICE_TOKEN_TTL_S,
                role=p.role,
                principal_id=p.principal_id,
            )
        except TokenError as exc:
            raise RuntimeError(f"MCP service token issuance failed: {exc}") from exc
        _write_token_doc(
            token_file,
            {
                "token": plain,
                "token_id": rec.token_id,
                "principal_id": rec.principal_id,
                "tenant_id": rec.tenant_id,
                "scopes": list(rec.scopes),
                "expires_at": rec.expires_at,
            },
        )
        return plain


def service_token_status() -> dict:
    """Non-secret operational view of the managed MCP service token."""
    doc = _read_token_doc(service_token_file())
    if doc is None:
        return {"configured": False, "valid": False}
    now = time.time()
    remaining = doc["expires_at"] - now
    return {
        "configured": True,
        "valid": remaining > 0,
        "expires_at": doc["expires_at"],
        "expires_in_s": round(remaining, 1),
        "renewal_due": remaining <= SERVICE_TOKEN_RENEW_MARGIN_S,
        "principal_id": str(doc.get("principal_id") or ""),
        "scopes": list(doc.get("scopes") or []),
    }


def _rotator_interval_s(interval_s: float | None = None) -> float:
    if interval_s is not None:
        try:
            v = float(interval_s)
            if 0.05 <= v <= 3600:
                return v
        except (TypeError, ValueError):
            pass
        return float(SERVICE_TOKEN_ROTATE_CHECK_S)
    raw = os.environ.get("KUBONA_MCP_TOKEN_ROTATE_CHECK_S", "").strip()
    if raw:
        try:
            v = float(raw)
            if 0.05 <= v <= 3600:
                return v
        except ValueError:
            pass
    return float(SERVICE_TOKEN_ROTATE_CHECK_S)


def start_service_token_rotator(*, interval_s: float | None = None,
                                stop_event: threading.Event | None = None) -> threading.Thread:
    """Keep the auto-managed MCP service token fresh while the gateway runs.

    Runs as a daemon thread; the first pass is immediate so boot always repairs
    an expired or missing token. Failures are logged and retried; suspended or
    revoked principals stay fail-closed.
    """
    global _rotator, _rotator_stop
    interval = _rotator_interval_s(interval_s)
    if _rotator is not None and _rotator.is_alive() and not stop_event:
        return _rotator
    ev = stop_event or threading.Event()

    def _loop() -> None:
        while not ev.is_set():
            try:
                ensure_service_token()
                doc = _read_token_doc(service_token_file())
                if doc is not None:
                    remaining = doc["expires_at"] - time.time()
                    if remaining <= SERVICE_TOKEN_RENEW_MARGIN_S:
                        _logger.warning("MCP service token renewal still due after pass (%.0fs left)", remaining)
            except Exception as exc:  # noqa: BLE001 - rotator must keep the process alive
                _logger.warning("MCP service token rotation failed: %s", exc)
            if ev.wait(interval):
                break

    t = threading.Thread(target=_loop, name="kubona-mcp-token-rotator", daemon=True)
    t.start()
    if stop_event is None:
        _rotator = t
        _rotator_stop = ev
    return t


def stop_service_token_rotator() -> None:
    global _rotator, _rotator_stop
    if _rotator_stop is not None:
        _rotator_stop.set()
    _rotator = None
    _rotator_stop = None


def outbound_token() -> str | None:
    """Resolve the bearer MCP tools attach to outbound kubonad API calls."""
    explicit = os.environ.get("KUBONA_MCP_TOKEN", "").strip()
    if explicit:
        return explicit
    token_file = os.environ.get("KUBONA_MCP_TOKEN_FILE", "").strip()
    if token_file:
        doc = _read_token_doc(Path(token_file))
        if doc is not None and doc["expires_at"] - time.time() > 300:
            return doc["token"]
        try:
            return ensure_service_token()
        except Exception:  # noqa: BLE001 — fail closed via unconfigured refusal
            return None
    legacy = os.environ.get("KUBONA_API_TOKEN", "").strip()
    return legacy or None
