"""Outbound egress policy: HTTPS validation, loopback-only HTTP, air-gap.

Every operator-supplied URL override goes through ``validate_outbound_url``.
Non-loopback plaintext HTTP is refused so bearer tokens/credentials cannot
cross plaintext. The only internal service exception is the compose network
hostname ``openbao`` for the loopback-published prod profile.
"""
from __future__ import annotations

from urllib.parse import urlparse

from kubona.safety import is_airgapped

__all__ = ["validate_outbound_url", "require_egress_allowed", "is_loopback_host", "is_airgapped"]


def is_loopback_host(host: str) -> bool:
    h = (host or "").strip().lower().rstrip(".")
    if h.startswith("[") and h.endswith("]"):
        h = h[1:-1]
    if h == "localhost" or h.endswith(".localhost"):
        return True
    if h == "::1":
        return True
    if h.startswith("127."):
        return True
    return False


def validate_outbound_url(raw: str, *, allow_service_hosts: tuple[str, ...] = ()) -> str:
    u = (raw or "").strip()
    if not u:
        raise ValueError("egress: URL is empty")
    parsed = urlparse(u)
    if parsed.scheme not in ("http", "https") or not parsed.netloc:
        raise ValueError("egress: URL must use http(s) with a host")
    if parsed.username is not None or parsed.password is not None:
        raise ValueError("egress: URL must not embed credentials")
    if parsed.query or parsed.fragment:
        raise ValueError("egress: base URL must not include query or fragment")
    host = (parsed.hostname or "").lower()
    scheme = parsed.scheme.lower()
    if scheme == "http" and not is_loopback_host(host) and host not in allow_service_hosts:
        raise ValueError("egress: plaintext http is allowed only for loopback hosts")
    return u.rstrip("/")


def require_egress_allowed(raw: str, *, allow_service_hosts: tuple[str, ...] = ()) -> str:
    if is_airgapped():
        raise RuntimeError("air-gapped deployment: network egress is refused")
    return validate_outbound_url(raw, allow_service_hosts=allow_service_hosts)
