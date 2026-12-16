"""OAuth 2.1-shaped token issuer + gateway AuthProvider (closes the Phase-3 IdP gap).

A minimal, real issuer: signs short-lived, scoped access tokens (JWT-style,
Ed25519-signed) that the gateway verifies per call. Exposed as an AuthProvider
swappable with the dev provider — the token endpoint / PKCE flow is deployment
scope, but token issuance, scope, expiry, and tamper-rejection are real and tested.
"""

from __future__ import annotations

import base64
import json
import time
from typing import Any

from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey, Ed25519PublicKey

from kubona.mcp.auth import AuthError, AuthProvider, Principal
from kubona.session import strict_tenant_slug


def _b64url(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode()


# Maximum token lifetime: a leaked bearer is live at most this long (W0.13).
# Callers requesting more get clamped, never honored.
MAX_TTL_S = 900

# Scope vocabulary guard (W0.13): scopes are lowercase alnum plus : . * - _.
# Blank or exotic scopes refuse at issuance — the verifier trusts them.
_SCOPE_RE = None  # compiled lazily to keep import light


def _scope_ok(scope: str) -> bool:
    import re
    global _SCOPE_RE
    if _SCOPE_RE is None:
        _SCOPE_RE = re.compile(r"^[a-z0-9:.*_-]+$")
    return isinstance(scope, str) and bool(_SCOPE_RE.match(scope))


def load_or_seed_signing_key() -> bytes:
    """Reuse a persisted Ed25519 private key (PEM) so issued tokens survive
    restarts (W0.13: single home for the key lifecycle — the issuer used to
    generate an ephemeral key per construction, forking auth on every
    restart; run.py's copy of this helper now delegates here).

    B-06: the key is created atomically (0600 temp in the 0700 state root +
    fsync + rename) with no window where a half-written or world-readable key
    exists. Legacy files with looser permissions are tightened to 0600.
    """
    import os
    from kubona.config import signing_key_path

    pem = signing_key_path()  # state_path ensures parents (0700)
    secret_configured = bool(os.environ.get("KUBONA_SECRET_KEY", "").strip())
    if pem.exists():
        try:
            mode = pem.stat().st_mode & 0o777
            if mode & 0o077:
                os.chmod(pem, 0o600)
        except OSError as e:
            raise AuthError(f"OAuth signing key permissions unsafe: {e}") from e
        raw = pem.read_bytes()
        if not raw.strip():
            raise AuthError("OAuth signing key file is empty: refusing")
        text = raw.decode("utf-8", "replace").strip()
        if text.startswith("enc:v2:"):
            from kubona.crypto import open_secret_string
            try:
                data = open_secret_string(text, "oauth-signing-key:v1").encode("utf-8")
            except ValueError as e:
                raise AuthError(f"OAuth signing key cannot be unsealed: {e}") from e
            return data
        data = raw
        if secret_configured:
            # Migrate legacy plaintext PEM to sealed enc:v2 atomically.
            _write_key_atomic(pem, _seal_pem(data))
        return data
    key = Ed25519PrivateKey.generate()
    data = key.private_bytes(
        encoding=serialization.Encoding.PEM,
        format=serialization.PrivateFormat.PKCS8,
        encryption_algorithm=serialization.NoEncryption(),
    )
    _write_key_atomic(pem, _seal_pem(data) if secret_configured else data)
    return data


def _seal_pem(data: bytes) -> bytes:
    from kubona.crypto import seal_secret_string
    sealed = seal_secret_string(data.decode("ascii"), "oauth-signing-key:v1")
    if not sealed.startswith("enc:v2:"):
        raise AuthError("OAuth signing key sealing failed: refusing to write plaintext PEM")
    return sealed.encode("ascii")


def _write_key_atomic(pem, data: bytes) -> None:
    import os
    import tempfile
    fd, tmp = tempfile.mkstemp(dir=str(pem.parent), prefix=pem.name + ".", suffix=".tmp")
    try:
        os.fchmod(fd, 0o600)
        with os.fdopen(fd, "wb") as f:
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp, pem)
        os.chmod(pem, 0o600)
    except BaseException:
        try:
            os.unlink(tmp)
        except OSError:
            pass
        raise


def _b64url_decode(s: str) -> bytes:
    return base64.urlsafe_b64decode(s + "=" * (-len(s) % 4))


class OAuth2TokenIssuer:
    """Issues and verifies signed access tokens (sub, role, scopes, exp)."""

    def __init__(self, issuer: str = "https://idp.kubona.local", ttl_s: int = 300,
                 audience: str = "kubona-gateway",
                 signing_key: Ed25519PrivateKey | None = None):
        self.issuer = issuer
        self.audience = audience  # tokens are bound to this audience; verified on decode
        self.ttl_s = min(int(ttl_s), MAX_TTL_S)
        if signing_key is None:
            from cryptography.hazmat.primitives.serialization import load_pem_private_key
            signing_key = load_pem_private_key(load_or_seed_signing_key(), password=None)
            if not isinstance(signing_key, Ed25519PrivateKey):
                raise AuthError("persisted signing key is not Ed25519: refusing")
        self._key = signing_key

    def public_pem(self) -> bytes:
        return self._key.public_key().public_bytes(
            serialization.Encoding.PEM, serialization.PublicFormat.SubjectPublicKeyInfo)

    def issue(self, sub: str, role: str = "user", scopes: tuple[str, ...] = (),
              ttl_s: int | None = None, tenant: str = "default") -> str:
        # W0.13: no god-mode defaults. Every field validated: empty sub,
        # empty scopes, off-vocabulary scopes, and unbounded TTLs refuse.
        # Phase-1: the tenant claim is validated too (strict slug — padded or
        # decorated names refuse instead of collapsing onto a neighbor tenant)
        # and embedded in the signed payload, so the gateway can bind the
        # principal to its tenant server-side.
        if not sub or not sub.strip():
            raise AuthError("token sub is required: refusing to mint anonymous bearers")
        if not scopes:
            raise AuthError("token scopes are required: default-deny, never ('*',)")
        from kubona.config import is_production
        if is_production() and any("*" in str(s) for s in scopes):
            raise AuthError("wildcard token scopes are refused in production: explicit allowlist only")
        clean = []
        for s in scopes:
            if not _scope_ok(s):
                raise AuthError(f"token scope {s!r} is off-vocabulary: refusing")
            clean.append(s)
        try:
            tenant_claim = strict_tenant_slug(tenant)
        except ValueError as e:
            raise AuthError(f"token tenant invalid: refusing ({e})") from e
        ttl = ttl_s if ttl_s is not None else self.ttl_s
        if ttl <= 0:
            raise AuthError("token TTL must be positive: refusing")
        now = int(time.time())
        header = {"alg": "EdDSA", "typ": "JWT"}
        payload = {"iss": self.issuer, "aud": self.audience, "sub": sub, "role": role,
                   "scopes": clean, "tenant": tenant_claim, "iat": now, "nbf": now,
                   "exp": now + min(ttl, MAX_TTL_S)}
        h = _b64url(json.dumps(header, separators=(",", ":")).encode())
        p = _b64url(json.dumps(payload, separators=(",", ":")).encode())
        signing_input = f"{h}.{p}".encode()
        sig = self._key.sign(signing_input)
        return f"{h}.{p}.{_b64url(sig)}"

    def decode(self, token: str) -> Principal:
        try:
            h, p, s = token.split(".")
            header = json.loads(_b64url_decode(h))
            payload = json.loads(_b64url_decode(p))
            key = self._key.public_key()
            key.verify(_b64url_decode(s), f"{h}.{p}".encode())
        except (ValueError, KeyError, json.JSONDecodeError, InvalidSignature) as e:
            raise AuthError("invalid or tampered token") from e
        # W0.13: the header is enforced, not decorative — alg confusion
        # (e.g. a re-signed 'none' header over a valid body) refuses.
        if header.get("alg") != "EdDSA" or header.get("typ") != "JWT":
            raise AuthError("unexpected token header: refusing")
        now = time.time()
        # 60s leeway on nbf only (clock skew): expiry is strict — a leeway
        # on exp would keep short-lived tokens valid past their TTL.
        if now < float(payload.get("nbf", 0)) - 60:
            raise AuthError("token not yet valid")
        if now > float(payload.get("exp", 0)):
            raise AuthError("token expired")
        if payload.get("iss") != self.issuer:
            raise AuthError("unexpected token issuer")
        if payload.get("aud") != self.audience:
            raise AuthError("unexpected token audience")
        sub = payload.get("sub")
        raw_scopes = payload.get("scopes", ())
        if not sub or not isinstance(raw_scopes, list):
            raise AuthError("token missing sub/scopes: refusing")
        # Phase-2: tenant claim is validated strictly (a forged claim cannot
        # exist — the payload is signed — but defense in depth refuses garbage
        # rather than collapsing it). Absent claims (pre-claim tokens, still
        # within their short TTL) resolve to "default"; new issues always
        # carry an explicit tenant. Constructed as a first-class Principal
        # field here at authentication time (not attached at decode).
        try:
            tenant_claim = strict_tenant_slug(payload.get("tenant", "default"))
        except ValueError as e:
            raise AuthError(f"token carries an invalid tenant claim: refusing ({e})") from e
        return Principal(sub=sub, role=payload.get("role", "user"),
                         scopes=tuple(raw_scopes), tenant=tenant_claim)

    def bearer(self, principal_name: str, role: str, scopes: tuple[str, ...],
               ttl_s: int | None = None, tenant: str = "default") -> str:
        return self.issue(principal_name, role, scopes, ttl_s, tenant)


class OAuth2AccessTokenProvider(AuthProvider):
    """Gateway AuthProvider that verifies issuer-signed bearer tokens."""

    def __init__(self, issuer: OAuth2TokenIssuer | None = None):
        self.issuer = issuer or OAuth2TokenIssuer()

    def verify(self, token: str) -> Principal:
        return self.issuer.decode(token)


class OpaqueTokenAuthProvider(AuthProvider):
    """Gateway AuthProvider for server-side hashed opaque agent tokens."""

    def __init__(self, store):
        self.store = store

    def verify(self, token: str) -> Principal:
        from kubona.security.opaque_tokens import TokenError
        try:
            rec = self.store.verify(token)
        except TokenError as exc:
            raise AuthError(str(exc)) from exc
        return Principal(sub=rec.subject, role=rec.role,
                         scopes=tuple(rec.scopes), tenant=rec.tenant_id,
                         principal_id=rec.principal_id)


class CompositeAuthProvider(AuthProvider):
    """Try a fixed list of providers; fail closed when all reject."""

    def __init__(self, *providers: AuthProvider):
        if not providers:
            raise AuthError("composite auth requires at least one provider")
        self.providers = providers

    def verify(self, token: str) -> Principal:
        last: Exception | None = None
        for p in self.providers:
            try:
                return p.verify(token)
            except Exception as exc:  # noqa: BLE001 - try next provider, fail closed
                last = exc
        raise AuthError(f"token rejected by all auth providers: {last}")
