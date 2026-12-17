from __future__ import annotations

import json
import os
import stat

import pytest

from kubona.security.opaque_tokens import OpaqueTokenStore, TokenError
from kubona.security.principals import (
    STATUS_ACTIVE,
    STATUS_REVOKED,
    STATUS_SUSPENDED,
    PrincipalError,
    PrincipalStore,
)


def test_principal_lifecycle_and_linked_token_verification(tmp_path):
    ppath = tmp_path / "agent_principals.json"
    tpath = tmp_path / "agent_tokens.json"
    ps = PrincipalStore(ppath)
    p = ps.create("research-agent", "alice", "lab-a", ("api:read", "api:write"),
                  rate_per_minute=120, burst=5, daily_budget_calls=100)
    assert p.principal_id.startswith("agp_")
    assert p.status == STATUS_ACTIVE
    assert stat.S_IMODE(os.stat(ppath).st_mode) == 0o600
    # Validation failures.
    with pytest.raises(PrincipalError):
        ps.create("x", "alice", "lab-a", ("*",))
    with pytest.raises(PrincipalError):
        ps.create("x", "", "lab-a", ("api:read",))
    with pytest.raises(PrincipalError):
        ps.create("x", "alice", "lab-a", ("api:read",), role="operator")
    with pytest.raises(PrincipalError):
        ps.create("x", "alice", "lab-a", ("api:read",), rate_per_minute=-1)
    # Reload from disk.
    ps2 = PrincipalStore(ppath)
    got = ps2.get(p.principal_id)
    assert got.name == "research-agent" and got.daily_budget_calls == 100
    ts = OpaqueTokenStore(tpath, principals_store=ps2)
    token, rec = ts.issue("", "lab-a", ("api:read",), 60, role="agent", principal_id=p.principal_id)
    assert rec.principal_id == p.principal_id
    assert rec.subject == "research-agent" and rec.tenant_id == "lab-a"
    verified = ts.verify(token)
    assert verified.principal_id == p.principal_id
    assert verified.scopes == ("api:read",)
    with pytest.raises(TokenError):
        ts.issue("", "lab-a", ("operator:admin",), 60, role="agent", principal_id=p.principal_id)
    with pytest.raises(TokenError):
        ts.issue("", "lab-b", ("api:read",), 60, role="agent", principal_id=p.principal_id)
    # Suspend/enforce live, resume, revoke terminal.
    ps2.suspend(p.principal_id)
    with pytest.raises(TokenError, match="suspended"):
        ts.verify(token)
    ps2.resume(p.principal_id)
    assert ts.verify(token).subject == "research-agent"
    ps2.revoke(p.principal_id)
    assert ps2.get(p.principal_id).status == STATUS_REVOKED
    with pytest.raises(PrincipalError):
        ps2.resume(p.principal_id)
    with pytest.raises(TokenError, match="revoked"):
        ts.verify(token)
    # Require-principal mode refuses unlinked tokens.
    ts.set_require_principal(True)
    with pytest.raises(TokenError):
        ts.issue("legacy", "lab-a", ("api:read",), 60)


def test_principal_store_and_token_store_fail_closed_on_bad_state(tmp_path):
    ppath = tmp_path / "agent_principals.json"
    ps = PrincipalStore(ppath)
    ps.create("a", "o", "t", ("api:read",))
    os.chmod(ppath, 0o644)
    with pytest.raises(PrincipalError, match="unsafe permissions"):
        PrincipalStore(ppath)
    os.chmod(ppath, 0o600)
    ppath.write_text("not-json")
    with pytest.raises(ValueError):
        PrincipalStore(ppath)
    tpath = tmp_path / "tokens.json"
    ts = OpaqueTokenStore(tpath)
    token, _ = ts.issue("legacy", "t", ("api:read",), 60)
    assert isinstance(json.loads(tpath.read_text()), list)
    assert ts.verify(token).subject == "legacy"


def test_opaque_token_auth_provider_carries_principal_id(tmp_path):
    from kubona.core.auth import AuthError
    from kubona.security.oauth import OpaqueTokenAuthProvider
    ps = PrincipalStore(tmp_path / "agent_principals.json")
    p = ps.create("gateway-agent", "alice", "lab-a", ("science:read",))
    ts = OpaqueTokenStore(tmp_path / "agent_tokens.json", principals_store=ps)
    token, _ = ts.issue("", "lab-a", ("science:read",), 60, role="agent", principal_id=p.principal_id)
    auth = OpaqueTokenAuthProvider(ts)
    principal = auth.verify(token)
    assert principal.principal_id == p.principal_id
    assert principal.sub == "gateway-agent" and principal.tenant == "lab-a"
    ps.suspend(p.principal_id)
    with pytest.raises(AuthError):
        auth.verify(token)


def test_wire_schema_matches_go_store_and_reads_legacy(tmp_path):
    """Python and Go share agent_principals.json/agent_tokens.json on disk.

    Go's time.Time requires RFC3339 strings and pkg/agents.OpaqueToken uses
    `id` (not `token_id`). Pin the wire contract both ways.
    """
    import time as _time
    from datetime import datetime

    ppath = tmp_path / "agent_principals.json"
    tpath = tmp_path / "agent_tokens.json"
    ps = PrincipalStore(ppath)
    p = ps.create("bridge-agent", "alice", "default", ("api:read", "api:write"),
                  principal_id="agp_bridge_test")
    ts = OpaqueTokenStore(tpath, principals_store=ps)
    token, rec = ts.issue("", "default", ("api:read",), 600, principal_id=p.principal_id)

    p_rows = json.loads(ppath.read_text())
    assert len(p_rows) == 1
    row = p_rows[0]
    assert row["principal_id"] == "agp_bridge_test" and row["status"] == "active"
    for field in ("created_at", "updated_at"):
        assert isinstance(row[field], str) and row[field].endswith("Z")
        datetime.fromisoformat(row[field].replace("Z", "+00:00"))
    assert "suspended_at" not in row and "revoked_at" not in row

    t_rows = json.loads(tpath.read_text())
    trow = t_rows[0]
    assert trow["id"] == rec.token_id and "token_id" not in trow
    assert trow["token_hash"] == rec.token_hash and trow["principal_id"] == p.principal_id
    for field in ("created_at", "expires_at"):
        assert isinstance(trow[field], str) and trow[field].endswith("Z")
        datetime.fromisoformat(trow[field].replace("Z", "+00:00"))
    assert "revoked_at" not in trow
    # Reopen round-trips TTL ordering and links.
    ts2 = OpaqueTokenStore(tpath, principals_store=PrincipalStore(ppath))
    got = ts2.verify(token)
    assert got.principal_id == p.principal_id and got.expires_at > _time.time()

    # Legacy Python-format rows (token_id + numeric epochs) still load.
    legacy_t = tmp_path / "legacy_tokens.json"
    legacy_t.write_text(json.dumps([{
        "token_id": "agt_legacy", "token_hash": rec.token_hash, "subject": "legacy",
        "tenant_id": "default", "role": "agent", "scopes": ["api:read"],
        "created_at": _time.time() - 10, "expires_at": _time.time() + 600,
        "revoked_at": None, "principal_id": "",
    }]))
    legacy_t.chmod(0o600)
    assert OpaqueTokenStore(legacy_t).verify(token).token_id == "agt_legacy"
    legacy_p = tmp_path / "legacy_principals.json"
    legacy_p.write_text(json.dumps([{
        "principal_id": "agp_legacy", "name": "legacy", "owner": "o",
        "tenant_id": "default", "role": "agent", "scopes": ["api:read"],
        "status": "active", "rate_per_minute": 60.0, "burst": 20,
        "daily_budget_calls": 100, "created_at": 1.5, "updated_at": 1.5,
    }]))
    legacy_p.chmod(0o600)
    assert PrincipalStore(legacy_p).get("agp_legacy").name == "legacy"


def test_mcp_outbound_service_token_auto_rotation_and_fail_closed(tmp_path, monkeypatch):
    from kubona.mcp import outbound_auth

    monkeypatch.delenv("KUBONA_MCP_TOKEN", raising=False)
    monkeypatch.delenv("KUBONA_API_TOKEN", raising=False)
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.delenv("KUBONA_AGENT_TOKENS_PATH", raising=False)
    monkeypatch.delenv("KUBONA_AGENT_PRINCIPALS_PATH", raising=False)
    monkeypatch.delenv("KUBONA_MCP_TOKEN_FILE", raising=False)

    token = outbound_auth.ensure_service_token()
    assert token.startswith("kbt_")
    tfile = outbound_auth.service_token_file()
    assert stat.S_IMODE(os.stat(tfile).st_mode) == 0o600
    doc = json.loads(tfile.read_text())
    assert doc["token"] == token and doc["principal_id"] == "agp_mcp_gateway"
    assert doc["scopes"] == ["api:read", "api:write"] and doc["tenant_id"] == "default"
    # Token works against the same stores (gateway + Go core contract).
    tokens_path, principals_path = outbound_auth._agent_store_paths()
    ps = PrincipalStore(principals_path)
    ts = OpaqueTokenStore(tokens_path, principals_store=ps)
    assert ts.verify(token).principal_id == "agp_mcp_gateway"
    assert ps.get("agp_mcp_gateway").scopes == ("api:read", "api:write")
    # Same token reused until renewal margin; forced renewal rotates token id.
    assert outbound_auth.ensure_service_token() == token
    rotated = outbound_auth.ensure_service_token(force=True)
    assert rotated != token and ts.verify(rotated).token_id != ts.verify(token).token_id
    # outbound_token reads the managed file when env token is unset.
    monkeypatch.setenv("KUBONA_MCP_TOKEN_FILE", str(tfile))
    assert outbound_auth.outbound_token() == rotated
    # Explicit env token wins.
    monkeypatch.setenv("KUBONA_MCP_TOKEN", "explicit-token")
    assert outbound_auth.outbound_token() == "explicit-token"
    monkeypatch.delenv("KUBONA_MCP_TOKEN", raising=False)
    # Suspended/revoked service principal fails closed (never re-activated).
    ps.suspend("agp_mcp_gateway")
    with pytest.raises(RuntimeError, match="suspended"):
        outbound_auth.ensure_service_token(force=True)
    ps.revoke("agp_mcp_gateway")
    with pytest.raises(RuntimeError, match="revoked"):
        outbound_auth.ensure_service_token(force=True)


def test_serve_gateway_configures_production_service_token(tmp_path, monkeypatch):
    import kubona.run as run
    import kubona.config as config
    from kubona.mcp import outbound_auth

    monkeypatch.delenv("KUBONA_MCP_TOKEN", raising=False)
    monkeypatch.delenv("KUBONA_MCP_TOKEN_FILE", raising=False)
    monkeypatch.delenv("KUBONA_MCP_SERVICE_AUTO", raising=False)
    monkeypatch.delenv("KUBONA_AGENT_TOKENS_PATH", raising=False)
    monkeypatch.delenv("KUBONA_AGENT_PRINCIPALS_PATH", raising=False)
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.setenv("KUBONA_ENV", "production")
    assert config.is_production()
    # _configure_mcp_service_token mutates os.environ directly (needed in
    # production with optional credential precedence), so restore it
    # explicitly: monkeypatch only restores variables it tracked itself.
    saved_token_file = os.environ.pop("KUBONA_MCP_TOKEN_FILE", None)
    try:
        run._configure_mcp_service_token()
        token_file = outbound_auth.service_token_file()
        assert os.environ.get("KUBONA_MCP_TOKEN_FILE") == str(token_file)
        assert stat.S_IMODE(os.stat(token_file).st_mode) == 0o600
        doc = json.loads(token_file.read_text())
        assert doc["principal_id"] == "agp_mcp_gateway" and doc["token"].startswith("kbt_")
        # Explicit operator token bypasses auto-provisioning entirely.
        os.environ.pop("KUBONA_MCP_TOKEN_FILE", None)
        monkeypatch.setenv("KUBONA_MCP_TOKEN", "operator-token")
        run._configure_mcp_service_token()
        assert "KUBONA_MCP_TOKEN_FILE" not in os.environ
    finally:
        os.environ.pop("KUBONA_MCP_TOKEN_FILE", None)
        if saved_token_file is not None:
            os.environ["KUBONA_MCP_TOKEN_FILE"] = saved_token_file
