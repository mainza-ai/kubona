"""Secret management — production credential posture.

No credentials live in code or in the capability JSON. A `SecretStore` reads from
the environment (or an injected backend) at call time, per provider and key, and
returns None when absent so providers fail closed with actionable guidance.
Production can swap the `Source` for a KMS/secrets-manager without touching the
providers.

Env convention:  KUBONA_{PROVIDER}_{KEY}   (provider normalized: A-Z -> uppercase, - -> _)
  e.g. KUBONA_IBM_QISKIT_TOKEN, KUBONA_QUANTINUUM_API_KEY, KUBONA_DWAVE_LEAP_TOKEN
"""

from __future__ import annotations

import os
import re
import threading
import time
from abc import ABC, abstractmethod
from contextlib import contextmanager
from contextvars import ContextVar
from typing import Any, Iterator
from urllib.parse import quote

import httpx
from kubona.config import is_production
from kubona.egress import validate_outbound_url

_PROVIDER_RE = re.compile(r"[^A-Z0-9]+")


def _env_key(provider: str, key: str) -> str:
    p = _PROVIDER_RE.sub("_", provider.upper()).strip("_")
    k = _PROVIDER_RE.sub("_", key.upper()).strip("_")
    return f"KUBONA_{p}_{k}"


def provider_slug(provider: str) -> str:
    """Bao KV path slug for a provider (W2.7, single shared rule).

    Validated by the W0.13 canonical `kubona.session.tenant_slug` rule
    (non-empty, max 64 chars, alnum plus dash/underscore — hostile names
    refuse instead of collapsing onto another provider's path), then
    lowercased so "IBM-Qiskit" and "ibm-qiskit" agree on one path.

    Note: the pre-W2.7 rule folded underscores to dashes; names written with
    underscores now keep them, so their Bao paths change. Canonical provider
    names are dashed-lowercase ("ibm-qiskit", "quantinuum", "rigetti") and
    unaffected.
    """
    from kubona.session import tenant_slug

    return tenant_slug(provider).lower()


class SecretSource(ABC):
    @abstractmethod
    def get(self, provider: str, key: str) -> str | None:
        ...


class EnvSecretSource(SecretSource):
    """Reads KUBONA_{PROVIDER}_{KEY} from the environment (default; KMS-ready)."""

    def get(self, provider: str, key: str) -> str | None:
        return os.environ.get(_env_key(provider, key))


class OpenBaoSecretSource(SecretSource):
    """OpenBao KV-v2 backend: secret/data/quantum/<provider>.

    AppRole credentials come from the environment (BAO_ROLE_ID,
    BAO_SECRET_ID; BAO_TOKEN dev override skips login). Reads use a cached
    login token; every failure mode is explicit:
      - transport/auth/permission errors RAISE (fail-closed): an outage
        must never masquerade as "no credential", which would silently
        downgrade hardware paths to simulators and defeat rotation.
      - 404 (no such secret) returns None: absent credentials keep the
        existing provider fail-closed path (Aer fallback with guidance).
    Revocation (revoke_lease) exists for dynamic mounts; static KV secrets
    carry no meaningful lease, so no submit path calls it spuriously.
    """

    def __init__(self, addr: str, role_id: str = "", secret_id: str = "",
                 token: str = "", timeout_s: float = 10.0):
        self._httpx = httpx
        # OpenBao in the production compose profile is loopback-published and
        # addressed over the internal compose network as http://openbao:8200.
        self.addr = validate_outbound_url(addr, allow_service_hosts=("openbao",) if is_production() else ("openbao", "bao"))
        if not role_id and not token:
            raise ValueError(
                "OpenBao source needs BAO_ROLE_ID + BAO_SECRET_ID (or BAO_TOKEN dev override)"
            )
        self.role_id = role_id
        self.secret_id = secret_id
        self.token = token
        self.timeout_s = timeout_s

    def _login(self) -> str:
        if self.token:
            return self.token
        try:
            resp = self._httpx.post(
                f"{self.addr}/v1/auth/approle/login",
                json={"role_id": self.role_id, "secret_id": self.secret_id},
                timeout=self.timeout_s,
            )
        except Exception as e:
            raise ConnectionError(f"OpenBao AppRole login unreachable at {self.addr}: {e}")
        if resp.status_code != 200:
            raise PermissionError(
                f"OpenBao AppRole login refused (HTTP {resp.status_code}): {resp.text[:200]}"
            )
        try:
            token = resp.json()["auth"]["client_token"]
        except Exception as e:
            raise ValueError(f"OpenBao login response unparseable: {e}")
        if not token:
            raise ValueError("OpenBao login returned no client token")
        self.token = token
        return token

    def get(self, provider: str, key: str) -> str | None:
        token = self._login()
        # W2.7: single shared slug rule (kubona.session.tenant_slug) — the
        # Bao path and the tenant/session namespace can no longer disagree.
        slug = provider_slug(provider)
        try:
            resp = self._httpx.get(
                f"{self.addr}/v1/secret/data/quantum/{slug}",
                headers={"X-Vault-Token": token},
                timeout=self.timeout_s,
            )
        except Exception as e:
            raise ConnectionError(
                f"OpenBao read unreachable at {self.addr} (no silent env fallback): {e}"
            )
        if resp.status_code == 404:
            return None
        if resp.status_code == 403:
            raise PermissionError(
                f"OpenBao denied read of secret/quantum/{slug} (HTTP 403)"
            )
        if resp.status_code != 200:
            raise ConnectionError(
                f"OpenBao read failed (HTTP {resp.status_code}): {resp.text[:200]}"
            )
        try:
            data = resp.json()["data"]["data"]
        except Exception as e:
            raise ValueError(f"OpenBao KV response unparseable for {slug}: {e}")
        value = data.get(key)
        if value is None:
            return None
        return str(value)

    def revoke_lease(self, lease_id: str) -> None:
        """Revoke a dynamic-secret lease. For static KV secrets there is no
        meaningful lease — callers must not invoke this spuriously."""
        if not lease_id:
            raise ValueError("revoke_lease requires a lease id")
        token = self._login()
        try:
            resp = self._httpx.put(
                f"{self.addr}/v1/sys/leases/revoke",
                headers={"X-Vault-Token": token},
                json={"lease_id": lease_id},
                timeout=self.timeout_s,
            )
        except Exception as e:
            raise ConnectionError(f"OpenBao revoke unreachable at {self.addr}: {e}")
        if resp.status_code not in (200, 204):
            raise PermissionError(
                f"OpenBao revoke refused (HTTP {resp.status_code}): {resp.text[:200]}"
            )


class ProviderLeaseBroker:
    """Consume Go-issued single-use provider leases from the OpenBao KV-v2
    broker (prefix ``secret/data/kubona/leases``).

    The Go vault client stores a short-lived credential at
    ``<prefix>/<lease_id>``; consuming is read+delete and therefore single-use.
    Failures raise (never fall back to env/static credentials): a configured
    lease that cannot be consumed must not silently degrade to a long-lived
    token. The same env names as Go's broker are accepted
    (``KUBONA_OPENBAO_ADDR/TOKEN/ROLE_ID/SECRET_ID/SECRET_PREFIX``), with
    ``BAO_*`` fallback.
    """

    def __init__(self, addr: str, token: str = "", role_id: str = "",
                 secret_id: str = "", prefix: str = "secret/data/kubona/leases",
                 timeout_s: float = 10.0):
        self._httpx = httpx
        self.addr = validate_outbound_url(addr, allow_service_hosts=("openbao",) if is_production() else ("openbao", "bao"))
        if not token and not role_id:
            raise ValueError(
                "provider lease broker needs KUBONA_OPENBAO_ROLE_ID + KUBONA_OPENBAO_SECRET_ID (or token)"
            )
        self.token = token
        self.role_id = role_id
        self.secret_id = secret_id
        self.prefix = prefix.strip("/")
        self.timeout_s = timeout_s
        self._cache: dict[str, tuple[str, float]] = {}
        self._cache_lock = threading.Lock()
        try:
            self.cache_seconds = max(0.0, float(os.environ.get("KUBONA_PROVIDER_LEASE_CACHE_SECONDS", "120")))
        except ValueError:
            self.cache_seconds = 120.0

    def _login(self) -> str:
        if self.token:
            return self.token
        try:
            resp = self._httpx.post(
                f"{self.addr}/v1/auth/approle/login",
                json={"role_id": self.role_id, "secret_id": self.secret_id},
                timeout=self.timeout_s,
            )
        except Exception as e:
            raise ConnectionError(f"OpenBao lease login unreachable at {self.addr}: {e}")
        if resp.status_code != 200:
            raise PermissionError(
                f"OpenBao lease AppRole login refused (HTTP {resp.status_code}): {resp.text[:200]}"
            )
        try:
            token = resp.json()["auth"]["client_token"]
        except Exception as e:
            raise ValueError(f"OpenBao lease login response unparseable: {e}")
        if not token:
            raise ValueError("OpenBao lease login returned no client token")
        self.token = token
        return token

    def _url(self, lease_id: str) -> str:
        return f"{self.addr}/v1/{self.prefix}/{quote(lease_id, safe='')}"

    def consume(self, lease_id: str) -> str:
        if not lease_id:
            raise ValueError("provider lease id is required")
        now = time.monotonic()
        with self._cache_lock:
            hit = self._cache.get(lease_id)
            if hit and hit[1] > now:
                return hit[0]
            if hit:
                self._cache.pop(lease_id, None)
        token = self._login()
        url = self._url(lease_id)
        try:
            resp = self._httpx.get(url, headers={"X-Vault-Token": token}, timeout=self.timeout_s)
        except Exception as e:
            raise ConnectionError(f"OpenBao lease read unreachable at {self.addr}: {e}")
        if resp.status_code == 404:
            raise PermissionError("provider lease not found or already consumed/revoked")
        if resp.status_code != 200:
            raise ConnectionError(
                f"OpenBao lease read failed (HTTP {resp.status_code}): {resp.text[:200]}"
            )
        try:
            data = resp.json()["data"]["data"]
        except Exception as e:
            raise ValueError(f"OpenBao lease response unparseable: {e}")
        secret = data.get("secret")
        if not secret:
            raise ValueError("provider lease carries no secret")
        try:
            delete = self._httpx.delete(url, headers={"X-Vault-Token": token}, timeout=self.timeout_s)
        except Exception as e:
            raise ConnectionError(f"OpenBao lease delete unreachable at {self.addr}: {e}")
        if delete.status_code not in (200, 204, 404):
            raise ConnectionError(
                f"OpenBao lease delete failed (HTTP {delete.status_code}): {delete.text[:200]}"
            )
        if self.cache_seconds > 0:
            with self._cache_lock:
                self._cache[lease_id] = (str(secret), now + self.cache_seconds)
        return str(secret)


_LEASE_BROKERS: dict[tuple[str, str, str, str, str, str], ProviderLeaseBroker] = {}
_LEASE_BROKERS_LOCK = threading.Lock()


def lease_broker_from_env() -> ProviderLeaseBroker:
    """Build/reuse the lease broker from env; raises when unconfigured (fail closed)."""
    addr = os.environ.get("KUBONA_OPENBAO_ADDR", "").strip() or os.environ.get("BAO_ADDR", "").strip()
    token = os.environ.get("KUBONA_OPENBAO_TOKEN", "").strip() or os.environ.get("BAO_TOKEN", "").strip()
    role = os.environ.get("KUBONA_OPENBAO_ROLE_ID", "").strip() or os.environ.get("BAO_ROLE_ID", "").strip()
    secret = os.environ.get("KUBONA_OPENBAO_SECRET_ID", "").strip() or os.environ.get("BAO_SECRET_ID", "").strip()
    prefix = os.environ.get("KUBONA_OPENBAO_SECRET_PREFIX", "").strip() or "secret/data/kubona/leases"
    cache_seconds = os.environ.get("KUBONA_PROVIDER_LEASE_CACHE_SECONDS", "120").strip() or "120"
    if not addr:
        raise ValueError(
            "provider lease active but KUBONA_OPENBAO_ADDR/BAO_ADDR is not configured: refusing env fallback"
        )
    key = (addr, token, role, secret, prefix, cache_seconds)
    with _LEASE_BROKERS_LOCK:
        broker = _LEASE_BROKERS.get(key)
        if broker is None:
            broker = ProviderLeaseBroker(addr=addr, token=token, role_id=role, secret_id=secret, prefix=prefix)
            _LEASE_BROKERS[key] = broker
        return broker


_ACTIVE_PROVIDER_LEASE: ContextVar[tuple[str, str] | None] = ContextVar(
    "kubona_active_provider_lease", default=None
)


@contextmanager
def provider_lease(provider: str, lease_id: str) -> Iterator[None]:
    """Bind a short-lived provider lease to the current execution context."""
    token = _ACTIVE_PROVIDER_LEASE.set((provider, lease_id) if lease_id else None)
    try:
        yield
    finally:
        _ACTIVE_PROVIDER_LEASE.reset(token)


class SecretStore:
    def __init__(self, source: SecretSource | None = None):
        self.source = source or EnvSecretSource()

    @classmethod
    def from_env(cls) -> "SecretStore":
        """Select the secret backend from the environment, read at CALL time
        (never import time) so tests and rotation stay honest:
          - BAO_ADDR set    -> OpenBao (authoritative; failures raise, no
                               env fallback — rotation/revocation must bite)
          - BAO_ADDR unset  -> environment (current behavior everywhere)
        """
        addr = os.environ.get("BAO_ADDR", "").strip()
        if not addr:
            return cls()
        return cls(OpenBaoSecretSource(
            addr=addr,
            role_id=os.environ.get("BAO_ROLE_ID", ""),
            secret_id=os.environ.get("BAO_SECRET_ID", ""),
            token=os.environ.get("BAO_TOKEN", ""),
        ))

    def get(self, provider: str, key: str, *, required: bool = False) -> str | None:
        active = _ACTIVE_PROVIDER_LEASE.get()
        if active is not None and active[0] == provider:
            lease_id = active[1]
            expected = f"lease_provider:{provider}_"
            if not lease_id.startswith(expected):
                raise PermissionError(
                    f"provider lease {lease_id!r} is not scoped to provider {provider!r}: refusing"
                )
            try:
                broker = lease_broker_from_env()
            except Exception as e:
                raise PermissionError(f"provider lease {lease_id!r} configured but broker unavailable: {e}") from e
            return broker.consume(lease_id)
        v = self.source.get(provider, key)
        if required and not v:
            raise KeyError(
                f"{provider} requires credential '{key}' — set {_env_key(provider, key)} "
                "(or provide a SecretStore/Source backend). Providers fail closed."
            )
        return v

    def require(self, provider: str, key: str) -> str:
        v = self.get(provider, key)
        if not v:
            raise KeyError(
                f"{provider} requires credential '{key}' — set {_env_key(provider, key)} "
                "(or provide a SecretStore/Source backend). Providers fail closed."
            )
        return v
