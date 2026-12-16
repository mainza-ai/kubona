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
