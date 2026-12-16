from kubona.mcp.http_gateway import _ApiTokenBridgeAuth, static_api_token_allowed


class _RejectAll:
    def verify(self, token):
        raise ValueError("not an issued token")


def test_static_token_gate_production_requires_break_glass(monkeypatch):
    monkeypatch.setenv("KUBONA_ENV", "production")
    monkeypatch.delenv("KUBONA_ALLOW_STATIC_API_TOKEN", raising=False)
    assert static_api_token_allowed() is False
    auth = _ApiTokenBridgeAuth(_RejectAll(), "op-token")
    try:
        auth.verify("op-token")
    except ValueError:
        pass
    else:
        raise AssertionError("static token must be refused in production without break-glass")

    monkeypatch.setenv("KUBONA_ALLOW_STATIC_API_TOKEN", "true")
    assert static_api_token_allowed() is False
    monkeypatch.setenv("KUBONA_ALLOW_STATIC_API_TOKEN", "1")
    assert static_api_token_allowed() is True
    principal = auth.verify("op-token")
    assert principal.role == "operator" and principal.sub == "kubona-api-operator"

    monkeypatch.setenv("KUBONA_ENV", "development")
    monkeypatch.delenv("KUBONA_ALLOW_STATIC_API_TOKEN", raising=False)
    assert static_api_token_allowed() is True
    assert auth.verify("op-token").role == "operator"
