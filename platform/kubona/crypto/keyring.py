"""Public key registry with kid rotation/revocation (parity with Go)."""
from __future__ import annotations

import json
import os
from dataclasses import dataclass, field
from datetime import datetime, timezone
from pathlib import Path

from .secretbox import open_secret_string
from .sign import mldsa65_from_seed, mldsa65_public_bytes
from .suite import ALG_ED25519, ALG_MLDSA65


@dataclass
class KeyRecord:
    kid: str
    purpose: list[str]
    alg: list[str]
    owner: str
    public_keys: dict[str, str] = field(default_factory=dict)
    status: str = "active"
    created_at: str = ""
    rotated_at: str | None = None
    not_after: str | None = None
    private_ref: str = ""

    def to_dict(self) -> dict:
        out = {
            "kid": self.kid,
            "purpose": self.purpose,
            "alg": self.alg,
            "owner": self.owner,
            "status": self.status,
            "created_at": self.created_at,
            "public_keys": self.public_keys,
        }
        if self.rotated_at is not None:
            out["rotated_at"] = self.rotated_at
        if self.not_after is not None:
            out["not_after"] = self.not_after
        if self.private_ref:
            out["private_ref"] = self.private_ref
        return out

    @classmethod
    def from_dict(cls, d: dict) -> "KeyRecord":
        return cls(
            kid=d["kid"], purpose=list(d.get("purpose", [])), alg=list(d.get("alg", [])),
            owner=d.get("owner", ""), public_keys=dict(d.get("public_keys", {})),
            status=d.get("status", "active"), created_at=d.get("created_at", ""),
            rotated_at=d.get("rotated_at"), not_after=d.get("not_after"),
            private_ref=d.get("private_ref", ""),
        )


class Keyring:
    def __init__(self, keys: dict[str, KeyRecord] | None = None, version: int = 1):
        self.version = version
        self.keys: dict[str, KeyRecord] = keys or {}

    @classmethod
    def load(cls, path: str | Path) -> "Keyring":
        p = Path(path)
        mode = p.stat().st_mode & 0o777
        if mode & 0o077:
            raise ValueError(f"crypto: keyring {p} has unsafe permissions {oct(mode)}")
        data = json.loads(p.read_text())
        if data.get("version") != 1 or not isinstance(data.get("keys"), dict):
            raise ValueError("crypto: unsupported keyring version")
        return cls({k: KeyRecord.from_dict(v) for k, v in data["keys"].items()})

    def save(self, path: str | Path) -> None:
        p = Path(path)
        p.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        data = {"version": self.version,
                "keys": {k: v.to_dict() for k, v in sorted(self.keys.items())}}
        tmp = p.with_name(p.name + ".tmp")
        tmp.write_text(json.dumps(data, indent=2) + "\n")
        tmp.chmod(0o600)
        tmp.replace(p)

    def register(self, rec: KeyRecord) -> None:
        if not rec.kid or not rec.alg or not rec.purpose:
            raise ValueError("crypto: key record needs kid, alg, purpose")
        if rec.kid in self.keys:
            raise ValueError(f"crypto: kid {rec.kid!r} already registered")
        if not rec.status:
            rec.status = "active"
        if not rec.created_at:
            rec.created_at = datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")
        self.keys[rec.kid] = rec

    def rotate(self, old_kid: str, rec: KeyRecord) -> None:
        if old_kid not in self.keys:
            raise ValueError(f"crypto: unknown old kid {old_kid!r}")
        now = datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")
        old = self.keys[old_kid]
        old.status = "verify-only"
        old.rotated_at = now
        if not rec.kid or rec.kid == old_kid:
            raise ValueError("crypto: rotation requires a new kid")
        self.register(rec)

    def revoke(self, kid: str) -> None:
        if kid not in self.keys:
            raise ValueError(f"crypto: unknown kid {kid!r}")
        self.keys[kid].status = "revoked"

    def active_for(self, purpose: str, alg: str) -> KeyRecord:
        matches = [r for r in self.keys.values()
                   if r.status == "active" and purpose in r.purpose and alg in r.alg]
        if not matches:
            raise ValueError(f"crypto: no active key for purpose={purpose!r} alg={alg!r}")
        return sorted(matches, key=lambda r: r.created_at)[-1]


KEY_REF_AAD_PREFIX = "keyring:"


def _production_default(production: bool | None) -> bool:
    if production is not None:
        return production
    return os.environ.get("KUBONA_ENV", "").strip().lower() == "production"


def _resolve_secret_ref(rec: KeyRecord, *, production: bool | None = None,
                        allow_env: bool | None = None) -> str:
    prod = _production_default(production)
    ref = (rec.private_ref or "").strip()
    if not ref:
        raise ValueError(f"crypto: key {rec.kid!r} has no private_ref")
    if ref.startswith("file:"):
        path = Path(ref[len("file:"):])
        if not path.is_absolute():
            raise ValueError("crypto: file private_ref must be absolute")
        st = path.stat()
        if st.st_mode & 0o077:
            raise ValueError(f"crypto: private key file {path} has unsafe permissions {oct(st.st_mode & 0o777)} (want 0600)")
        text = path.read_text().strip()
        if text.startswith("enc:v2:"):
            return open_secret_string(text, KEY_REF_AAD_PREFIX + rec.kid)
        if prod:
            raise ValueError(f"crypto: unsealed private key file for {rec.kid} refused in production")
        return text
    if ref.startswith("env:"):
        name = ref[len("env:"):].strip()
        if not name:
            raise ValueError("crypto: empty env private_ref")
        allow = allow_env if allow_env is not None else os.environ.get("KUBONA_ALLOW_ENV_SIGNING_KEYS") == "1"
        if prod and not allow:
            raise ValueError(f"crypto: env private_ref {name} refused in production without KUBONA_ALLOW_ENV_SIGNING_KEYS=1")
        val = os.environ.get(name, "").strip()
        if not val:
            raise ValueError(f"crypto: env {name} is unset")
        return val
    if ref.startswith("openbao:"):
        # Shared production custody: resolve OpenBao KV-v2 secrets with the
        # same egress/TLS rules as the Go resolver. AppRole or token auth.
        import httpx
        from kubona.egress import validate_outbound_url
        addr = (os.environ.get("KUBONA_OPENBAO_ADDR") or os.environ.get("BAO_ADDR") or "").strip()
        if not addr:
            raise ValueError("crypto: openbao private_ref requires KUBONA_OPENBAO_ADDR")
        base = validate_outbound_url(addr)
        token = (os.environ.get("KUBONA_OPENBAO_TOKEN") or os.environ.get("BAO_TOKEN") or "").strip()
        if not token:
            role_id = (os.environ.get("KUBONA_OPENBAO_ROLE_ID") or os.environ.get("BAO_ROLE_ID") or "").strip()
            secret_id = (os.environ.get("KUBONA_OPENBAO_SECRET_ID") or os.environ.get("BAO_SECRET_ID") or "").strip()
            if not role_id or not secret_id:
                raise ValueError("crypto: openbao private_ref requires token or AppRole credentials")
            try:
                login = httpx.post(f"{base}/v1/auth/approle/login",
                                   json={"role_id": role_id, "secret_id": secret_id}, timeout=5.0)
            except Exception as e:  # noqa: BLE001
                raise ValueError(f"crypto: openbao approle login failed: {e}") from e
            if login.status_code != 200 or not (login.json().get("auth") or {}).get("client_token"):
                raise ValueError(f"crypto: openbao approle login refused ({login.status_code})")
            token = login.json()["auth"]["client_token"]
        path = ref[len("openbao:"):].lstrip("/")
        try:
            resp = httpx.get(f"{base}/v1/{path}", headers={"X-Vault-Token": token}, timeout=5.0)
        except Exception as e:  # noqa: BLE001
            raise ValueError(f"crypto: openbao read failed: {e}") from e
        if resp.status_code != 200:
            raise ValueError(f"crypto: openbao read refused ({resp.status_code})")
        data = ((resp.json().get("data") or {}).get("data") or {})
        for field in ("private_key_hex", "seed_hex", "secret", "value"):
            val = data.get(field)
            if isinstance(val, str) and val.strip():
                return val.strip()
        raise ValueError(f"crypto: openbao secret for {rec.kid} missing secret material")
    raise ValueError(f"crypto: unsupported private_ref scheme in {ref!r}")


def active_secret(path: str | Path, purpose: str, alg: str, *, min_len: int = 32,
                  production: bool | None = None, allow_env: bool | None = None) -> tuple[str, str]:
    kr = Keyring.load(path)
    rec = kr.active_for(purpose, alg)
    secret = _resolve_secret_ref(rec, production=production, allow_env=allow_env)
    if len(secret) < min_len:
        raise ValueError(f"crypto: key {rec.kid} secret shorter than {min_len} bytes")
    return rec.kid, secret


def verify_secrets(path: str | Path, purpose: str, alg: str, *, min_len: int = 32,
                   production: bool | None = None, allow_env: bool | None = None) -> dict[str, str]:
    kr = Keyring.load(path)
    out: dict[str, str] = {}
    for rec in kr.keys.values():
        if rec.status not in ("active", "verify-only"):
            continue
        if purpose not in rec.purpose or alg not in rec.alg:
            continue
        secret = _resolve_secret_ref(rec, production=production, allow_env=allow_env)
        if len(secret) < min_len:
            raise ValueError(f"crypto: key {rec.kid} secret shorter than {min_len} bytes")
        out[rec.kid] = secret
    return out


def _ed25519_seed_from_record(rec: KeyRecord, *, production: bool | None = None) -> bytes:
    """Resolve one Ed25519 keyring record and cross-check its recorded public key."""
    secret = _resolve_secret_ref(rec, production=production)
    if len(secret) < 64:
        raise ValueError(f"crypto: key {rec.kid} secret shorter than 64 bytes")
    try:
        raw = bytes.fromhex(secret)
    except ValueError as exc:
        raise ValueError(f"crypto: key {rec.kid} secret is not hex") from exc
    if len(raw) == 64:
        raw = raw[:32]
    if len(raw) != 32:
        raise ValueError(f"crypto: key {rec.kid} is not a 32-byte Ed25519 seed")
    want_pub = (rec.public_keys.get(ALG_ED25519) or "").strip().lower()
    if not want_pub:
        raise ValueError(f"crypto: key {rec.kid} lacks recorded Ed25519 public key")
    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
    from cryptography.hazmat.primitives import serialization
    derived = Ed25519PrivateKey.from_private_bytes(raw).public_key().public_bytes(
        encoding=serialization.Encoding.Raw, format=serialization.PublicFormat.Raw).hex()
    if derived != want_pub:
        raise ValueError(f"crypto: key {rec.kid} private material does not match recorded public key")
    return raw


def _mldsa65_seed_from_record(rec: KeyRecord, *, production: bool | None = None) -> bytes:
    """Resolve one ML-DSA-65 keyring record and cross-check its recorded public key."""
    secret = _resolve_secret_ref(rec, production=production).strip()
    if len(secret) < 64:
        raise ValueError(f"crypto: key {rec.kid} secret shorter than 64 bytes")
    try:
        raw = bytes.fromhex(secret)
    except ValueError as exc:
        raise ValueError(f"crypto: key {rec.kid} secret is not hex") from exc
    if len(raw) != 32:
        raise ValueError(f"crypto: key {rec.kid} is not a 32-byte ML-DSA-65 seed")
    want_pub = (rec.public_keys.get(ALG_MLDSA65) or "").strip().lower()
    if not want_pub:
        raise ValueError(f"crypto: key {rec.kid} lacks recorded ML-DSA-65 public key")
    try:
        derived = mldsa65_public_bytes(mldsa65_from_seed(raw)).hex()
    except Exception as e:  # noqa: BLE001
        raise ValueError(f"crypto: key {rec.kid} ML-DSA-65 key invalid: {e}") from e
    if derived != want_pub:
        raise ValueError(f"crypto: key {rec.kid} private material does not match recorded ML-DSA-65 public key")
    return raw


def _verify_seeds_from_keyring(kr: Keyring, purpose: str, alg: str, resolver, *,
                               production: bool | None = None) -> dict[str, bytes]:
    seeds: dict[str, bytes] = {}
    records = sorted(
        (r for r in kr.keys.values()
         if r.status in ("active", "verify-only") and purpose in r.purpose and alg in r.alg),
        key=lambda r: r.kid,
    )
    for rec in records:
        seeds[rec.kid] = resolver(rec, production=production)
    return seeds


def verify_ed25519_keyring(purpose: str, *, production: bool | None = None) -> dict[str, bytes]:
    """Resolve every active/verify-only Ed25519 key for a purpose (no active required)."""
    path = os.environ.get("KUBONA_KEYRING_PATH", "").strip()
    if not path:
        raise ValueError("crypto: KUBONA_KEYRING_PATH is not set")
    kr = Keyring.load(path)
    return _verify_seeds_from_keyring(kr, purpose, ALG_ED25519, _ed25519_seed_from_record,
                                      production=production)


def resolve_ed25519_keyring(purpose: str, *, production: bool | None = None) -> tuple[str, bytes, dict[str, bytes]]:
    """Resolve the active Ed25519 key plus every verify-only key for a purpose.

    Used by rotation-aware verifiers (for example the OAuth JWT issuer) that
    must keep accepting unexpired tokens signed by the previous key while
    marking that key verify-only. The returned map is kid -> 32-byte seed;
    revoked/retired keys are excluded. Missing/corrupt keyring material and
    public-key mismatches fail closed.
    """
    path = os.environ.get("KUBONA_KEYRING_PATH", "").strip()
    if not path:
        raise ValueError("crypto: KUBONA_KEYRING_PATH is not set")
    kr = Keyring.load(path)
    active = kr.active_for(purpose, ALG_ED25519)
    seeds = _verify_seeds_from_keyring(kr, purpose, ALG_ED25519, _ed25519_seed_from_record,
                                       production=production)
    if active.kid not in seeds:
        raise ValueError(f"crypto: active key {active.kid!r} missing from [{purpose}] verify set")
    return active.kid, seeds[active.kid], seeds


def verify_mldsa65_keyring(purpose: str, *, production: bool | None = None) -> dict[str, bytes]:
    """Resolve every active/verify-only ML-DSA-65 key for a purpose (no active required)."""
    path = os.environ.get("KUBONA_KEYRING_PATH", "").strip()
    if not path:
        raise ValueError("crypto: KUBONA_KEYRING_PATH is not set")
    kr = Keyring.load(path)
    return _verify_seeds_from_keyring(kr, purpose, ALG_MLDSA65, _mldsa65_seed_from_record,
                                      production=production)


def resolve_mldsa65_keyring(purpose: str, *, production: bool | None = None) -> tuple[str, bytes, dict[str, bytes]]:
    """Resolve the active ML-DSA-65 key plus verify-only keys for a purpose."""
    path = os.environ.get("KUBONA_KEYRING_PATH", "").strip()
    if not path:
        raise ValueError("crypto: KUBONA_KEYRING_PATH is not set")
    kr = Keyring.load(path)
    active = kr.active_for(purpose, ALG_MLDSA65)
    seeds = _verify_seeds_from_keyring(kr, purpose, ALG_MLDSA65, _mldsa65_seed_from_record,
                                       production=production)
    if active.kid not in seeds:
        raise ValueError(f"crypto: active key {active.kid!r} missing from [{purpose}] verify set")
    return active.kid, seeds[active.kid], seeds


def resolve_ed25519_seed(purpose: str, env_var: str, *, production: bool | None = None) -> bytes:
    """Resolve an Ed25519 seed from KUBONA_KEYRING_PATH (purpose-bound) or the
    named env var. Production keyring refs never fall back to env on error."""
    path = os.environ.get("KUBONA_KEYRING_PATH", "").strip()
    if path:
        _, seed, _ = resolve_ed25519_keyring(purpose, production=production)
        return seed
    raw_hex = os.environ.get(env_var, "").strip()
    if not raw_hex:
        raise ValueError(f"{env_var} is not set: refusing")
    try:
        key = bytes.fromhex(raw_hex)
    except ValueError:
        raise ValueError(f"{env_var} is not hex: refusing") from None
    if len(key) == 64:
        key = key[:32]
    if len(key) != 32:
        raise ValueError(f"{env_var} must be a 32-byte seed hex: refusing")
    return key
