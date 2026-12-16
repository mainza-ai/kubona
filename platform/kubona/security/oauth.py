"""OAuth 2.1-shaped token issuer + gateway AuthProvider (closes the Phase-3 IdP gap).

A minimal, real issuer: signs short-lived, scoped access tokens (JWT-style,
Ed25519-signed) that the gateway verifies per call. Exposed as an AuthProvider
swappable with the dev provider — the token endpoint / PKCE flow is deployment
scope, but token issuance, scope, expiry, and tamper-rejection are real and tested.

JOSE serialization and signature verification are delegated to the vetted
PyJWT library; key material and claims policy remain in the Kubona crypto
facade/keyring. RFC 9964 ML-DSA JOSE remains deferred until a vetted released
library supports it (see docs/crypto/jose-cose-evaluation.md).
"""

from __future__ import annotations

import os
import re
import time
from collections.abc import Mapping
from typing import Any

import jwt as jose

from kubona.crypto import (
    Ed25519PrivateKey,
    Ed25519PublicKey,
    ed25519_from_seed,
    ed25519_private_key_from_pem,
    ed25519_private_key_to_pem,
    ed25519_public_bytes,
    ed25519_public_key_from_raw,
    ed25519_public_key_to_pem,
    generate_ed25519,
    hash_sha256_hex,
)
from kubona.crypto.keyring import resolve_ed25519_keyring
from kubona.mcp.auth import AuthError, AuthProvider, Principal
from kubona.session import strict_tenant_slug


# Maximum token lifetime: a leaked bearer is live at most this long (W0.13).
# Callers requesting more get clamped, never honored.
MAX_TTL_S = 900

# Scope vocabulary guard (W0.13): scopes are lowercase alnum plus : . * - _.
# Blank or exotic scopes refuse at issuance — the verifier trusts them.
_SCOPE_RE = re.compile(r"^[a-z0-9:.*_-]+$")


def _scope_ok(scope: str) -> bool:
    return isinstance(scope, str) and bool(_SCOPE_RE.match(scope))


def _default_kid(pub: Ed25519PublicKey) -> str:
    """Deterministic non-secret key id from the Ed25519 public key."""
    return "ed25519-" + hash_sha256_hex(ed25519_public_bytes(pub))[:16]


def load_or_seed_signing_key() -> bytes:
    """Reuse a persisted Ed25519 private key (PEM) so issued tokens survive
    restarts (W0.13: single home for the key lifecycle — the issuer used to
    generate an ephemeral key per construction, forking auth on every
    restart; run.py's copy of this helper now delegates here).

    B-06: the key is created atomically (0600 temp in the 0700 state root +
    fsync + rename) with no window where a half-written or world-readable key
    exists. Legacy files with looser permissions are tightened to 0600.
    """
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
    key, _ = generate_ed25519()
    data = ed25519_private_key_to_pem(key).encode("ascii")
    _write_key_atomic(pem, _seal_pem(data) if secret_configured else data)
    return data


def _seal_pem(data: bytes) -> bytes:
    from kubona.crypto import seal_secret_string
    sealed = seal_secret_string(data.decode("ascii"), "oauth-signing-key:v1")
    if not sealed.startswith("enc:v2:"):
        raise AuthError("OAuth signing key sealing failed: refusing to write plaintext PEM")
    return sealed.encode("ascii")


def _write_key_atomic(pem, data: bytes) -> None:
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


def _coerce_public_key(value: Ed25519PublicKey | bytes) -> Ed25519PublicKey:
    if isinstance(value, Ed25519PublicKey):
        return value
    if isinstance(value, (bytes, bytearray)):
        return ed25519_public_key_from_raw(bytes(value))
    raise AuthError("OAuth verification key must be an Ed25519 public key")


class OAuth2TokenIssuer:
    """Issues and verifies signed access tokens (sub, role, scopes, exp).

    Signing material comes from `KUBONA_KEYRING_PATH` purpose `oauth` when
    configured (active key signs; verify-only keys keep unexpired old tokens
    valid; revoked keys are refused), otherwise from the sealed legacy PEM
    file. Tokens carry a `kid` header; legacy kid-less tokens remain readable.
    """

    def __init__(self, issuer: str = "https://idp.kubona.local", ttl_s: int = 300,
                 audience: str = "kubona-gateway",
                 signing_key: Ed25519PrivateKey | None = None,
                 kid: str | None = None,
                 verification_keys: Mapping[str, Ed25519PublicKey | bytes] | None = None,
                 keyring_purpose: str = "oauth"):
        self.issuer = issuer
        self.audience = audience  # tokens are bound to this audience; verified on decode
        self.ttl_s = min(int(ttl_s), MAX_TTL_S)
        keyring_verify: dict[str, Ed25519PublicKey] = {}
        if signing_key is None:
            if os.environ.get("KUBONA_KEYRING_PATH", "").strip():
                try:
                    active_kid, active_seed, seeds = resolve_ed25519_keyring(keyring_purpose)
                    signing_key = ed25519_from_seed(active_seed)
                    keyring_verify = {
                        k: ed25519_from_seed(seed).public_key() for k, seed in seeds.items()
                    }
                    kid = active_kid if kid is None else kid
                except Exception as e:  # noqa: BLE001
                    raise AuthError(f"OAuth keyring signing key failed: {e}") from e
            else:
                try:
                    signing_key = ed25519_private_key_from_pem(load_or_seed_signing_key())
                except ValueError as e:
                    raise AuthError(f"persisted signing key is not Ed25519: refusing ({e})") from e
        self._key = signing_key
        if kid is None:
            kid = _default_kid(self._key.public_key())
        if not isinstance(kid, str) or not kid.strip():
            raise AuthError("OAuth key id must be a non-empty string")
        self.kid = kid.strip()
        verify: dict[str, Ed25519PublicKey] = dict(keyring_verify)
        if verification_keys is not None:
            verify = {
                str(k).strip(): _coerce_public_key(v)
                for k, v in verification_keys.items()
            }
        # The active signing key must always be able to verify what it signs.
        verify.setdefault(self.kid, self._key.public_key())
        if self.kid not in verify:
            raise AuthError("OAuth signing key missing from verification key set")
        self._verify_keys = verify

    def public_pem(self) -> bytes:
        return ed25519_public_key_to_pem(self._key.public_key()).encode("ascii")

    def issue(self, sub: str, role: str = "user", scopes: tuple[str, ...] = (),
              ttl_s: int | None = None, tenant: str = "default") -> str:
        # W0.13: no god-mode defaults. Every field validated: empty sub,
        # empty scopes, off-vocabulary scopes, and unbounded TTLs refuse.
        # Phase-1: the tenant claim is validated too (strict slug — padded or
        # decorated names refuse instead of collapsing onto a neighbor tenant)
        # and embedded in the signed payload, so the gateway can bind the
        # principal to its tenant server-side.
        if not isinstance(sub, str) or not sub.strip():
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
        payload: dict[str, Any] = {
            "iss": self.issuer, "aud": self.audience, "sub": sub, "role": role,
            "scopes": clean, "tenant": tenant_claim, "iat": now, "nbf": now,
            "exp": now + min(ttl, MAX_TTL_S),
        }
        return jose.encode(
            payload,
            self._key,
            algorithm="EdDSA",
            headers={"typ": "JWT", "kid": self.kid},
        )

    def _decode_candidates(self, token: str) -> tuple[list[tuple[str, Ed25519PublicKey]], str | None]:
        try:
            header = jose.get_unverified_header(token)
        except Exception as e:  # noqa: BLE001
            raise AuthError("invalid or tampered token") from e
        # W0.13: the header is enforced, not decorative — alg confusion
        # (e.g. a re-signed 'none' header over a valid body) refuses.
        if not isinstance(header, dict) or header.get("alg") != "EdDSA" or header.get("typ") != "JWT":
            raise AuthError("unexpected token header: refusing")
        kid = header.get("kid")
        if kid is not None:
            if not isinstance(kid, str) or not kid or kid not in self._verify_keys:
                raise AuthError("unexpected token key id: refusing")
            return [(kid, self._verify_keys[kid])], kid
        # Legacy tokens minted before kid propagation carry no kid. Try the
        # active key first, then verify-only keys; a token with an explicit
        # unknown/revoked kid never falls back to another key.
        ordered = [(self.kid, self._verify_keys[self.kid])]
        ordered.extend((k, self._verify_keys[k]) for k in sorted(self._verify_keys)
                       if k != self.kid)
        return ordered, None

    def decode(self, token: str) -> Principal:
        if not isinstance(token, str) or token.count(".") != 2:
            raise AuthError("invalid or tampered token")
        candidates, expected_kid = self._decode_candidates(token)
        decoded: dict[str, Any] | None = None
        last_error: Exception | None = None
        options = {
            "verify_signature": True,
            "verify_exp": False,
            "verify_nbf": False,
            "verify_iat": False,
            "verify_aud": False,
            "verify_iss": False,
            "verify_sub": False,
            "require": ["exp", "iss", "aud", "sub"],
        }
        for _, pub in candidates:
            try:
                result = jose.decode_complete(
                    token, pub, algorithms=["EdDSA"], options=options,
                )
            except Exception as e:  # noqa: BLE001 - failed key candidate, fail closed below
                last_error = e
                continue
            header = result.get("header")
            payload = result.get("payload")
            if (not isinstance(header, dict) or not isinstance(payload, dict)
                    or header.get("alg") != "EdDSA" or header.get("typ") != "JWT"
                    or header.get("kid") != expected_kid):
                last_error = AuthError("invalid or tampered token")
                continue
            decoded = payload
            break
        if decoded is None:
            raise AuthError("invalid or tampered token") from last_error
        payload = decoded
        now = time.time()
        exp = payload.get("exp")
        if isinstance(exp, bool) or not isinstance(exp, (int, float)):
            raise AuthError("invalid or tampered token")
        # Expiry is strict: a leeway on exp would keep short-lived tokens
        # valid past their TTL. nbf allows 60s clock skew only.
        if now > float(exp):
            raise AuthError("token expired")
        if "nbf" in payload:
            nbf = payload.get("nbf")
            if isinstance(nbf, bool) or not isinstance(nbf, (int, float)):
                raise AuthError("invalid or tampered token")
            if now < float(nbf) - 60:
                raise AuthError("token not yet valid")
        if payload.get("iss") != self.issuer:
            raise AuthError("unexpected token issuer")
        if payload.get("aud") != self.audience:
            raise AuthError("unexpected token audience")
        sub = payload.get("sub")
        raw_scopes = payload.get("scopes")
        if (not isinstance(sub, str) or not sub.strip()
                or not isinstance(raw_scopes, list) or not raw_scopes
                or not all(_scope_ok(s) for s in raw_scopes)):
            raise AuthError("token missing sub/scopes: refusing")
        role = payload.get("role", "user")
        if not isinstance(role, str) or not role.strip():
            raise AuthError("token carries an invalid role: refusing")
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
        return Principal(sub=sub, role=role,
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
