"""Short-lived QPU provider lease consumption (OpenBao KV-v2 broker)."""

from __future__ import annotations

import pytest

from kubona import secrets as secrets_mod
from kubona.secrets import SecretStore, provider_lease


class _Resp:
    def __init__(self, status_code=200, payload=None, text=""):
        self.status_code = status_code
        self._payload = payload
        self.text = text or ""

    def json(self):
        if isinstance(self._payload, Exception):
            raise self._payload
        return self._payload


def _configure_broker(monkeypatch):
    monkeypatch.setenv("KUBONA_OPENBAO_ADDR", "http://bao:8200")
    monkeypatch.setenv("KUBONA_OPENBAO_TOKEN", "lease-token")
    monkeypatch.setenv("KUBONA_OPENBAO_SECRET_PREFIX", "secret/data/kubona/leases")
    monkeypatch.setenv("KUBONA_PROVIDER_LEASE_CACHE_SECONDS", "120")
    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "env-static-token")


def _stub(monkeypatch, *, get, delete):
    calls = []

    def fake_get(url, headers=None, timeout=None):
        calls.append(("GET", url, headers))
        return get(url, headers)

    def fake_delete(url, headers=None, timeout=None):
        calls.append(("DELETE", url, headers))
        return delete(url, headers)

    monkeypatch.setattr(secrets_mod.httpx, "get", fake_get)
    monkeypatch.setattr(secrets_mod.httpx, "delete", fake_delete)
    return calls


def test_provider_lease_is_consumed_single_use_then_cached(monkeypatch):
    _configure_broker(monkeypatch)
    lease_id = "lease_provider:ibm-qiskit_abcdef012345"
    seen = {"n": 0}

    def get(url, headers):
        seen["n"] += 1
        if seen["n"] == 1:
            assert "secret/data/kubona/leases/lease_provider%3Aibm-qiskit_abcdef012345" in url
        assert headers == {"X-Vault-Token": "lease-token"}
        return _Resp(200, {"data": {"data": {"secret": "lease-secret-value"}}})

    calls = _stub(monkeypatch, get=get, delete=lambda url, headers: _Resp(204))
    with provider_lease("ibm-qiskit", lease_id):
        assert SecretStore.from_env().get("ibm-qiskit", "token") == "lease-secret-value"
        # Same execution context reuses the short-lived cache: broker was hit once.
        assert SecretStore.from_env().get("ibm-qiskit", "token") == "lease-secret-value"
    assert seen["n"] == 1
    assert [c[0] for c in calls] == ["GET", "DELETE"]


def test_provider_lease_failure_never_falls_back_to_env(monkeypatch):
    _configure_broker(monkeypatch)
    monkeypatch.setenv("KUBONA_PROVIDER_LEASE_CACHE_SECONDS", "0")
    calls = _stub(monkeypatch, get=lambda url, headers: _Resp(404), delete=lambda url, headers: _Resp(404))
    with provider_lease("ibm-qiskit", "lease_provider:ibm-qiskit_dead"):
        with pytest.raises(PermissionError, match="not found|consumed"):
            SecretStore.from_env().get("ibm-qiskit", "token")
    assert calls and calls[0][0] == "GET"


def test_provider_lease_scope_mismatch_refused_before_network(monkeypatch):
    _configure_broker(monkeypatch)
    calls = _stub(monkeypatch, get=lambda url, headers: _Resp(500), delete=lambda url, headers: _Resp(500))
    with provider_lease("ibm-qiskit", "lease_provider:quantinuum_other"):
        with pytest.raises(PermissionError, match="not scoped"):
            SecretStore.from_env().get("ibm-qiskit", "token")
    assert calls == []


def test_provider_lease_without_broker_refuses_even_if_env_set(monkeypatch):
    monkeypatch.delenv("KUBONA_OPENBAO_ADDR", raising=False)
    monkeypatch.delenv("BAO_ADDR", raising=False)
    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "env-static-token")
    with provider_lease("ibm-qiskit", "lease_provider:ibm-qiskit_x"):
        with pytest.raises(PermissionError, match="broker unavailable"):
            SecretStore.from_env().get("ibm-qiskit", "token")


def test_qiskit_provider_uses_active_provider_lease(monkeypatch):
    pytest.importorskip("qiskit")
    _configure_broker(monkeypatch)
    _stub(monkeypatch,
          get=lambda url, headers: _Resp(200, {"data": {"data": {"secret": "leased-ibm-token"}}}),
          delete=lambda url, headers: _Resp(204))
    from kubona.providers import get_provider
    provider = get_provider("qiskit-aer-simulator")
    with provider_lease("ibm-qiskit", "lease_provider:ibm-qiskit_ok"):
        assert provider._credential() == "leased-ibm-token"
