"""OAuth 2.1-shaped token issuer + gateway AuthProvider (closes the Phase-3 IdP gap).

A minimal, real issuer: signs short-lived, scoped access tokens (JWT-style)
that the gateway verifies per call. Exposed as an AuthProvider swappable with
the dev provider — the token endpoint / PKCE flow is deployment scope, but
token issuance, scope, expiry, and tamper-rejection are real and tested.

JOSE serialization and signature verification are delegated to vetted
released libraries: PyJWT for legacy EdDSA tokens and jwskate (MIT) for RFC
9964 AKP / ML-DSA-65 tokens. Key material and claims policy remain in the
Kubona crypto facade/keyring. Dual-verify rollout accepts old EdDSA tokens and
new ML-DSA-65 tokens; composites remain deferred (no standardized/vetted
library; never custom crypto).
"""

from __future__ import annotations

import json
import os
import re
import time
from collections.abc import Mapping
from typing import Any

import jwt as jose
from jwskate import Jwk, Jwt, SignedJwt

from kubona.crypto import (
    Ed25519PrivateKey,
    Ed25519PublicKey,
    b64url_decode,
    b64url_encode,
    ed25519_from_seed,
    ed25519_private_key_from_pem,
    ed25519_private_key_to_pem,
    ed25519_public_bytes,
    ed25519_public_key_from_raw,
    ed25519_public_key_to_pem,
    generate_ed25519,
    hash_sha256_hex,
    mldsa65_from_seed,
    mldsa65_public_bytes,
    open_secret_string,
    seal_secret_string,
)
from kubona.crypto.keyring import (
    resolve_ed25519_keyring,
    resolve_mldsa65_keyring,
    verify_ed25519_keyring,
    verify_mldsa65_keyring,
)
from kubona.mcp.auth import AuthError, AuthProvider, Principal
from kubona.session import strict_tenant_slug

# Maximum token lifetime: a leaked bearer is live at most this long (W0.13).
# Callers requesting more get clamped, never honored.
MAX_TTL_S = 900
MAX_TOKEN_BYTES = 64 * 1024
ALG_EDDSA = "EdDSA"
ALG_MLDSA65 = "ML-DSA-65"
SUPPORTED_OAUTH_ALGS = (ALG_EDDSA, ALG_MLDSA65)
OAUTH_MLDSA_KEY_AAD_PREFIX = "oauth-mldsa-key:v1:"
MLDSA65_PUBLIC_KEY_SIZE = 1952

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
    sealed = seal_secret_string(data.decode("ascii"), "oauth-signing-key:v1")
    if not sealed.startswith("enc:v2:"):
        raise AuthError("OAuth signing key sealing failed: refusing to write plaintext PEM")
    return sealed.encode("ascii")


def _write_key_atomic(target, data: bytes) -> None:
    import tempfile
    fd, tmp = tempfile.mkstemp(dir=str(target.parent), prefix=target.name + ".", suffix=".tmp")
    try:
        os.fchmod(fd, 0o600)
        with os.fdopen(fd, "wb") as f:
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp, target)
        os.chmod(target, 0o600)
    except BaseException:
        try:
            os.unlink(tmp)
        except OSError:
            pass
        raise


def _mldsa_private_jwk(kid: str, seed: bytes) -> Jwk:
    if not isinstance(kid, str) or not kid.strip():
        raise AuthError("ML-DSA-65 key id must be non-empty")
    if len(seed) != 32:
        raise AuthError("ML-DSA-65 seed must be 32 bytes")
    priv = mldsa65_from_seed(seed)
    pub_raw = mldsa65_public_bytes(priv)
    try:
        return Jwk({
            "kty": "AKP", "alg": ALG_MLDSA65, "kid": kid.strip(),
            "pub": b64url_encode(pub_raw), "priv": b64url_encode(seed),
        })
    except Exception as e:  # noqa: BLE001
        raise AuthError(f"ML-DSA-65 private JWK invalid: {e}") from e


def _mldsa_public_jwk(kid: str, pub_raw: bytes) -> Jwk:
    if not isinstance(kid, str) or not kid.strip():
        raise AuthError("ML-DSA-65 key id must be non-empty")
    if len(pub_raw) != MLDSA65_PUBLIC_KEY_SIZE:
        raise AuthError("ML-DSA-65 public key length invalid")
    try:
        return Jwk({"kty": "AKP", "alg": ALG_MLDSA65, "kid": kid.strip(),
                    "pub": b64url_encode(pub_raw)})
    except Exception as e:  # noqa: BLE001
        raise AuthError(f"ML-DSA-65 public JWK invalid: {e}") from e


def _validate_mldsa_private_jwk(obj: Any, *, expected_kid: str | None = None,
                                expected_pub: str | None = None) -> Jwk:
    if not isinstance(obj, Mapping):
        raise AuthError("ML-DSA-65 private key must be a JWK object")
    raw = dict(obj)
    if raw.get("kty") != "AKP" or raw.get("alg") != ALG_MLDSA65:
        raise AuthError("ML-DSA-65 private JWK has unexpected kty/alg")
    kid = raw.get("kid")
    if not isinstance(kid, str) or not kid.strip():
        raise AuthError("ML-DSA-65 private JWK is missing kid")
    if expected_kid is not None and kid != expected_kid:
        raise AuthError("ML-DSA-65 private JWK kid mismatch")
    pub = raw.get("pub")
    priv = raw.get("priv")
    if not isinstance(pub, str) or not isinstance(priv, str):
        raise AuthError("ML-DSA-65 private JWK missing pub/priv")
    try:
        pub_raw = b64url_decode(pub)
        seed = b64url_decode(priv)
    except ValueError as e:
        raise AuthError(f"ML-DSA-65 private JWK malformed: {e}") from e
    if len(seed) != 32 or len(pub_raw) != MLDSA65_PUBLIC_KEY_SIZE:
        raise AuthError("ML-DSA-65 private JWK has invalid key sizes")
    derived = mldsa65_public_bytes(mldsa65_from_seed(seed))
    if derived != pub_raw:
        raise AuthError("ML-DSA-65 private material does not match public key")
    if expected_pub is not None and pub != expected_pub:
        raise AuthError("ML-DSA-65 private JWK public key mismatch")
    try:
        jwk = Jwk(raw)
    except Exception as e:  # noqa: BLE001
        raise AuthError(f"ML-DSA-65 private JWK rejected: {e}") from e
    if "priv" not in jwk or jwk.get("kid") != kid:
        raise AuthError("ML-DSA-65 private JWK validation failed")
    return jwk


def _write_mldsa_key_file(path, jwk: Jwk) -> None:
    from kubona.config import is_production

    kid = jwk.get("kid")
    if not isinstance(kid, str) or not kid:
        raise AuthError("ML-DSA-65 signing key missing kid")
    inner = dict(jwk)
    inner["kid"] = kid
    inner["kty"] = "AKP"
    inner["alg"] = ALG_MLDSA65
    file_obj: dict[str, Any] = {
        "v": 1, "type": "kubona.oauth-mldsa-key", "kid": kid,
        "alg": ALG_MLDSA65, "pub": jwk.get("pub"),
    }
    secret_configured = bool(os.environ.get("KUBONA_SECRET_KEY", "").strip())
    if secret_configured:
        sealed = seal_secret_string(
            json.dumps(inner, separators=(",", ":"), sort_keys=True),
            OAUTH_MLDSA_KEY_AAD_PREFIX + kid,
        )
        if not sealed.startswith("enc:v2:"):
            raise AuthError("OAuth ML-DSA-65 key sealing failed: refusing to write plaintext key")
        file_obj["sealed"] = sealed
    else:
        if is_production():
            raise AuthError("KUBONA_SECRET_KEY is required in production for the OAuth ML-DSA-65 key")
        file_obj["jwk"] = inner
    data = (json.dumps(file_obj, indent=2, sort_keys=True) + "\n").encode("utf-8")
    _write_key_atomic(path, data)


def load_or_seed_mldsa_key() -> Jwk:
    """Load or create the sealed ML-DSA-65 OAuth signing key (0600, atomic).

    The private JWK seed is sealed enc:v2 with AAD `oauth-mldsa-key:v1:<kid>`
    when KUBONA_SECRET_KEY is configured. Production requires sealing. A legacy
    plaintext file is migrated when the secret key is configured; public/private
    mismatch, malformed fields, wrong alg/kid, or unseal failure fail closed.
    """
    from kubona.config import is_production, oauth_mldsa_key_path

    path = oauth_mldsa_key_path()
    secret_configured = bool(os.environ.get("KUBONA_SECRET_KEY", "").strip())
    if path.exists():
        try:
            mode = path.stat().st_mode & 0o777
            if mode & 0o077:
                os.chmod(path, 0o600)
        except OSError as e:
            raise AuthError(f"OAuth ML-DSA-65 key permissions unsafe: {e}") from e
        raw = path.read_bytes()
        if not raw.strip():
            raise AuthError("OAuth ML-DSA-65 key file is empty: refusing")
        try:
            obj = json.loads(raw.decode("utf-8"))
        except Exception as e:  # noqa: BLE001
            raise AuthError(f"OAuth ML-DSA-65 key file invalid JSON: {e}") from e
        if (not isinstance(obj, dict) or obj.get("v") != 1
                or obj.get("type") != "kubona.oauth-mldsa-key"
                or obj.get("alg") != ALG_MLDSA65):
            raise AuthError("OAuth ML-DSA-65 key file has unsupported version/type/alg")
        kid = obj.get("kid")
        pub = obj.get("pub")
        if not isinstance(kid, str) or not kid or not isinstance(pub, str) or not pub:
            raise AuthError("OAuth ML-DSA-65 key file missing kid/pub")
        if "sealed" in obj:
            sealed = obj.get("sealed")
            if not isinstance(sealed, str) or not sealed.startswith("enc:v2:"):
                raise AuthError("OAuth ML-DSA-65 sealed key is not enc:v2")
            try:
                plain = open_secret_string(sealed, OAUTH_MLDSA_KEY_AAD_PREFIX + kid)
                inner = json.loads(plain)
            except Exception as e:  # noqa: BLE001
                raise AuthError(f"OAuth ML-DSA-65 key cannot be unsealed: {e}") from e
            return _validate_mldsa_private_jwk(inner, expected_kid=kid, expected_pub=pub)
        if "jwk" in obj:
            if is_production():
                raise AuthError("OAuth ML-DSA-65 plaintext key refused in production")
            jwk = _validate_mldsa_private_jwk(obj["jwk"], expected_kid=kid, expected_pub=pub)
            if secret_configured:
                _write_mldsa_key_file(path, jwk)
            return jwk
        raise AuthError("OAuth ML-DSA-65 key file missing sealed/jwk material")
    if is_production() and not secret_configured:
        raise AuthError("KUBONA_SECRET_KEY is required in production to create the OAuth ML-DSA-65 key")
    try:
        jwk = Jwk.generate(alg=ALG_MLDSA65).with_kid_thumbprint()
    except Exception as e:  # noqa: BLE001
        raise AuthError(f"OAuth ML-DSA-65 key generation failed: {e}") from e
    if not isinstance(jwk.get("kid"), str) or not jwk.get("kid"):
        raise AuthError("OAuth ML-DSA-65 generated key has no kid")
    _write_mldsa_key_file(path, jwk)
    return jwk


def _coerce_ed_public(value: Ed25519PublicKey | bytes) -> Ed25519PublicKey:
    if isinstance(value, Ed25519PublicKey):
        return value
    if isinstance(value, (bytes, bytearray)):
        return ed25519_public_key_from_raw(bytes(value))
    raise AuthError("OAuth verification key must be an Ed25519 public key")


def _coerce_mldsa_public(kid: str, value: Jwk | Mapping[str, Any] | bytes) -> Jwk:
    if not isinstance(kid, str) or not kid.strip():
        raise AuthError("OAuth ML-DSA-65 verification key id must be non-empty")
    kid = kid.strip()
    if isinstance(value, (bytes, bytearray)):
        return _mldsa_public_jwk(kid, bytes(value))
    if isinstance(value, Jwk):
        raw = dict(value)
    elif isinstance(value, Mapping):
        raw = dict(value)
    else:
        raise AuthError("OAuth ML-DSA-65 verification key must be a public JWK or raw public key")
    source_kid = raw.get("kid")
    if source_kid is not None and source_kid != kid:
        raise AuthError("OAuth ML-DSA-65 verification key kid mismatch")
    if raw.get("kty", "AKP") != "AKP" or raw.get("alg", ALG_MLDSA65) != ALG_MLDSA65:
        raise AuthError("OAuth ML-DSA-65 verification key has unexpected kty/alg")
    try:
        if "priv" in raw:
            public = dict(Jwk(raw).public_jwk())
        else:
            public = raw
            Jwk(public)  # validate public AKP material
    except Exception as e:  # noqa: BLE001
        raise AuthError(f"OAuth ML-DSA-65 verification key invalid: {e}") from e
    if "priv" in public:
        raise AuthError("OAuth ML-DSA-65 verification key must not contain private material")
    public["kid"] = kid
    public["kty"] = "AKP"
    public["alg"] = ALG_MLDSA65
    try:
        return Jwk(public)
    except Exception as e:  # noqa: BLE001
        raise AuthError(f"OAuth ML-DSA-65 verification key invalid: {e}") from e


def _ed_public_from_seeds(seeds: Mapping[str, bytes]) -> dict[str, Ed25519PublicKey]:
    return {kid: ed25519_from_seed(seed).public_key() for kid, seed in seeds.items()}


def _mldsa_public_from_seeds(seeds: Mapping[str, bytes]) -> dict[str, Jwk]:
    out: dict[str, Jwk] = {}
    for kid, seed in seeds.items():
        out[kid] = _mldsa_public_jwk(kid, mldsa65_public_bytes(mldsa65_from_seed(seed)))
    return out


def _mldsa_public_from_private(jwk: Jwk) -> Jwk:
    kid = jwk.get("kid")
    seed = b64url_decode(jwk["priv"])
    return _mldsa_public_jwk(str(kid), mldsa65_public_bytes(mldsa65_from_seed(seed)))


class OAuth2TokenIssuer:
    """Issues and verifies signed access tokens (sub, role, scopes, exp).

    Signing material comes from `KUBONA_KEYRING_PATH` purpose `oauth` when
    configured (active key signs; verify-only keys keep unexpired old tokens
    valid; revoked keys are refused), otherwise from the sealed ML-DSA-65
    key file (RFC 9964) and/or legacy sealed EdDSA PEM. `KUBONA_OAUTH_JWT_ALG`
    selects `EdDSA` (default, legacy) or `ML-DSA-65`; verification is dual
    during rollout (old EdDSA kid-less tokens remain readable). Tokens carry a
    `kid` header; a token's `alg` selects only the matching pinned key family.
    """

    def __init__(self, issuer: str = "https://idp.kubona.local", ttl_s: int = 300,
                 audience: str = "kubona-gateway",
                 signing_key: Ed25519PrivateKey | None = None,
                 kid: str | None = None,
                 verification_keys: Mapping[str, Ed25519PublicKey | bytes] | None = None,
                 alg: str | None = None,
                 keyring_purpose: str = "oauth",
                 mldsa_key: Jwk | Mapping[str, Any] | None = None,
                 mldsa_verification_keys: Mapping[str, Jwk | Mapping[str, Any] | bytes] | None = None):
        self.issuer = issuer
        self.audience = audience  # tokens are bound to this audience; verified on decode
        self.ttl_s = min(int(ttl_s), MAX_TTL_S)
        self._key: Ed25519PrivateKey | None = None
        self._mldsa_key: Jwk | None = None
        self.alg = self._resolve_alg(alg, signing_key, mldsa_key)
        keyring_configured = bool(os.environ.get("KUBONA_KEYRING_PATH", "").strip())
        explicit_ed = signing_key is not None or verification_keys is not None
        explicit_mldsa = mldsa_key is not None or mldsa_verification_keys is not None
        if signing_key is not None and self.alg != ALG_EDDSA:
            raise AuthError("Ed25519 signing key supplied for non-EdDSA OAuth algorithm")
        if mldsa_key is not None and self.alg != ALG_MLDSA65:
            raise AuthError("ML-DSA-65 signing key supplied for non-ML-DSA-65 OAuth algorithm")

        ed_verify: dict[str, Ed25519PublicKey] = {}
        mldsa_verify: dict[str, Jwk] = {}

        if self.alg == ALG_EDDSA:
            if signing_key is None:
                if keyring_configured:
                    try:
                        active_kid, active_seed, seeds = resolve_ed25519_keyring(keyring_purpose)
                        signing_key = ed25519_from_seed(active_seed)
                        ed_verify.update(_ed_public_from_seeds(seeds))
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
            ed_verify[self.kid] = self._key.public_key()
        else:
            if mldsa_key is None:
                if keyring_configured:
                    try:
                        active_kid, active_seed, seeds = resolve_mldsa65_keyring(keyring_purpose)
                        mldsa_key = _mldsa_private_jwk(active_kid, active_seed)
                        mldsa_verify.update(_mldsa_public_from_seeds(seeds))
                        kid = active_kid if kid is None else kid
                    except Exception as e:  # noqa: BLE001
                        raise AuthError(f"OAuth ML-DSA-65 keyring signing key failed: {e}") from e
                else:
                    mldsa_key = load_or_seed_mldsa_key()
            if isinstance(mldsa_key, Jwk):
                raw_jwk = dict(mldsa_key)
            elif isinstance(mldsa_key, Mapping):
                raw_jwk = dict(mldsa_key)
            else:
                raise AuthError("ML-DSA-65 signing key must be a private JWK")
            if "priv" not in raw_jwk:
                raise AuthError("ML-DSA-65 signing key must include private material")
            source_kid = raw_jwk.get("kid")
            if kid is None:
                kid = source_kid
            if not isinstance(kid, str) or not kid.strip():
                raise AuthError("OAuth key id must be a non-empty string")
            self.kid = kid.strip()
            raw_jwk["kid"] = self.kid
            self._mldsa_key = _validate_mldsa_private_jwk(raw_jwk)
            mldsa_verify[self.kid] = _mldsa_public_from_private(self._mldsa_key)

        if verification_keys is not None:
            ed_verify = {str(k).strip(): _coerce_ed_public(v) for k, v in verification_keys.items()}
            if self.alg == ALG_EDDSA and self._key is not None:
                ed_verify.setdefault(self.kid, self._key.public_key())
        if mldsa_verification_keys is not None:
            mldsa_verify = {
                str(k).strip(): _coerce_mldsa_public(str(k).strip(), v)
                for k, v in mldsa_verification_keys.items()
            }
            if self.alg == ALG_MLDSA65 and self._mldsa_key is not None:
                mldsa_verify.setdefault(self.kid, _mldsa_public_from_private(self._mldsa_key))

        # Automatic dual-verify key loading: accept unexpired tokens from the
        # other algorithm family during the rollout unless callers passed
        # explicit maps. Keyring mode stays registry-authoritative (no disk
        # fallback); legacy file mode loads existing files without creating
        # the other family's key.
        if not explicit_ed and not explicit_mldsa:
            if keyring_configured:
                try:
                    ed_seeds = verify_ed25519_keyring(keyring_purpose)
                    mldsa_seeds = verify_mldsa65_keyring(keyring_purpose)
                except Exception as e:  # noqa: BLE001
                    raise AuthError(f"OAuth keyring verification keys failed: {e}") from e
                ed_verify.update(_ed_public_from_seeds(ed_seeds))
                mldsa_verify.update(_mldsa_public_from_seeds(mldsa_seeds))
            elif self.alg == ALG_EDDSA:
                from kubona.config import oauth_mldsa_key_path
                if oauth_mldsa_key_path().exists():
                    mj = load_or_seed_mldsa_key()
                    mldsa_verify[str(mj["kid"])] = _mldsa_public_from_private(mj)
            elif self.alg == ALG_MLDSA65:
                from kubona.config import signing_key_path
                if signing_key_path().exists():
                    try:
                        legacy = ed25519_private_key_from_pem(load_or_seed_signing_key())
                    except Exception as e:  # noqa: BLE001
                        raise AuthError(f"legacy OAuth EdDSA verification key failed: {e}") from e
                    ed_verify[_default_kid(legacy.public_key())] = legacy.public_key()
        if self.alg == ALG_EDDSA and self._key is not None:
            ed_verify[self.kid] = self._key.public_key()
        if self.alg == ALG_MLDSA65 and self._mldsa_key is not None:
            mldsa_verify[self.kid] = _mldsa_public_from_private(self._mldsa_key)

        overlap = set(ed_verify) & set(mldsa_verify)
        if overlap:
            raise AuthError(f"duplicate OAuth key id across algorithms: {sorted(overlap)}")
        self._verify_ed_keys = ed_verify
        self._verify_mldsa_keys = mldsa_verify

    @staticmethod
    def _resolve_alg(alg: str | None, signing_key: Ed25519PrivateKey | None,
                     mldsa_key: Jwk | Mapping[str, Any] | None) -> str:
        if alg is None:
            if signing_key is not None:
                alg = ALG_EDDSA
            elif mldsa_key is not None:
                alg = ALG_MLDSA65
            else:
                alg = os.environ.get("KUBONA_OAUTH_JWT_ALG", "").strip() or ALG_EDDSA
        if not isinstance(alg, str):
            raise AuthError("OAuth algorithm must be a string")
        alg = alg.strip()
        if alg not in SUPPORTED_OAUTH_ALGS:
            raise AuthError(f"unsupported OAuth JWT algorithm {alg!r}: allowed {SUPPORTED_OAUTH_ALGS}")
        return alg

    def public_pem(self) -> bytes:
        if self._key is None:
            raise AuthError("OAuth issuer is configured for ML-DSA-65, not Ed25519 PEM")
        return ed25519_public_key_to_pem(self._key.public_key()).encode("ascii")

    def public_jwk(self) -> dict[str, Any]:
        if self._mldsa_key is None:
            raise AuthError("OAuth issuer is configured for EdDSA, not ML-DSA-65 JWK")
        return dict(_mldsa_public_from_private(self._mldsa_key))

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
        if self.alg == ALG_EDDSA:
            assert self._key is not None
            return jose.encode(
                payload,
                self._key,
                algorithm=ALG_EDDSA,
                headers={"typ": "JWT", "kid": self.kid},
            )
        assert self._mldsa_key is not None
        try:
            token = Jwt.sign(payload, key=self._mldsa_key, alg=ALG_MLDSA65)
        except Exception as e:  # noqa: BLE001
            raise AuthError(f"ML-DSA-65 token signing failed: {e}") from e
        return str(token)

    def _decode_eddsa(self, token: str, header: Mapping[str, Any]) -> dict[str, Any]:
        kid = header.get("kid")
        if kid is not None:
            if not isinstance(kid, str) or not kid or kid not in self._verify_ed_keys:
                raise AuthError("unexpected token key id: refusing")
            candidates = [(kid, self._verify_ed_keys[kid])]
            expected_kid: str | None = kid
        else:
            if not self._verify_ed_keys:
                raise AuthError("unexpected token key id: refusing")
            # Legacy tokens minted before kid propagation carry no kid. Try
            # all pinned EdDSA keys; an explicit unknown/revoked kid never
            # falls back to another key.
            candidates = [(k, self._verify_ed_keys[k]) for k in sorted(self._verify_ed_keys)]
            expected_kid = None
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
        last_error: Exception | None = None
        for _, pub in candidates:
            try:
                result = jose.decode_complete(token, pub, algorithms=[ALG_EDDSA], options=options)
            except Exception as e:  # noqa: BLE001 - failed key candidate, fail closed below
                last_error = e
                continue
            h = result.get("header")
            payload = result.get("payload")
            if (not isinstance(h, dict) or not isinstance(payload, dict)
                    or h.get("alg") != ALG_EDDSA or h.get("typ") != "JWT"
                    or h.get("kid") != expected_kid):
                last_error = AuthError("invalid or tampered token")
                continue
            return payload
        raise AuthError("invalid or tampered token") from last_error

    def _decode_mldsa65(self, token: str, header: Mapping[str, Any]) -> dict[str, Any]:
        kid = header.get("kid")
        if not isinstance(kid, str) or not kid or kid not in self._verify_mldsa_keys:
            raise AuthError("unexpected token key id: refusing")
        try:
            signed = SignedJwt(token, max_size=MAX_TOKEN_BYTES)
        except Exception as e:  # noqa: BLE001
            raise AuthError("invalid or tampered token") from e
        try:
            h = signed.headers
            if (not isinstance(h, dict) or h.get("alg") != ALG_MLDSA65
                    or h.get("typ") != "JWT" or h.get("kid") != kid):
                raise AuthError("unexpected token header: refusing")
            signed.verify(self._verify_mldsa_keys[kid], alg=ALG_MLDSA65)
            payload = signed.claims
        except AuthError:
            raise
        except Exception as e:  # noqa: BLE001
            raise AuthError("invalid or tampered token") from e
        if not isinstance(payload, dict):
            raise AuthError("invalid or tampered token")
        return payload

    def _validate_claims(self, payload: dict[str, Any]) -> Principal:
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

    def decode(self, token: str) -> Principal:
        if not isinstance(token, str) or token.count(".") != 2 or len(token) > MAX_TOKEN_BYTES:
            raise AuthError("invalid or tampered token")
        try:
            header = jose.get_unverified_header(token)
        except Exception as e:  # noqa: BLE001
            raise AuthError("invalid or tampered token") from e
        # W0.13: the header is enforced, not decorative — alg confusion
        # (e.g. a re-signed 'none' header over a valid body) refuses.
        if not isinstance(header, dict) or header.get("typ") != "JWT":
            raise AuthError("unexpected token header: refusing")
        alg = header.get("alg")
        if alg == ALG_EDDSA:
            payload = self._decode_eddsa(token, header)
        elif alg == ALG_MLDSA65:
            payload = self._decode_mldsa65(token, header)
        else:
            raise AuthError("unexpected token header: refusing")
        return self._validate_claims(payload)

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
