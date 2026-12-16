"""Ed25519 identities + dual-signed delegation attestations.

The OAuth/PQC layer authenticates at the transport; this registry is the
*identity* layer beneath it: who is who, who delegated what to which agent,
and whether a delegation is still live.

Delegation records are dual-signed by the owner's Ed25519 identity key plus a
deterministically derived ML-DSA-65 key (domain-separated HKDF-SHA384), using
the shared ``kubona.crypto`` envelope. Legacy unsigned records remain
readable for inspection but never authorize access; re-delegate with the
owner key to upgrade them.
"""

from __future__ import annotations

import json
import time
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Any

from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import (
    Ed25519PrivateKey, Ed25519PublicKey,
)

from kubona.config import state_path
from kubona.crypto import (
    SEALED_V2_PREFIX, derive_mldsa65_from_ed25519_seed, open_secret_string,
    seal_secret_string, sign_dual, verify_dual_raw,
)
from kubona.jsonstore import atomic_write_json, exclusive

IDENTITY_KEY_AAD = "kubona:identity-key:v1"

DELEGATION_DOMAIN = "kubona:identity-delegation:v1"
DELEGATION_ALG = "Ed25519+ML-DSA-65"


@dataclass(frozen=True)
class Identity:
    sub: str          # identity id (person or agent)
    kind: str         # "user" | "agent"
    pubkey_hex: str
    owner: str | None = None   # for agents: the delegating user

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


@dataclass(frozen=True)
class Delegation:
    delegation_id: str
    owner: str
    agent: str
    scopes: tuple[str, ...]
    issued_at: float
    expires_at: float | None
    revoked: bool = False
    alg: str = ""
    kid: str = ""
    mldsa_pubkey_hex: str = ""
    signature: dict[str, Any] | None = None

    def is_live(self, now: float | None = None) -> bool:
        # ``is not None`` so an explicit epoch-0 timestamp is not replaced.
        current = time.time() if now is None else now
        return not self.revoked and (self.expires_at is None or current < self.expires_at)

    def to_dict(self) -> dict[str, Any]:
        d = asdict(self)
        d["scopes"] = list(self.scopes)
        return d


def delegation_payload(d: Delegation) -> bytes:
    """Canonical signed bytes for a delegation's immutable authority fields."""
    return json.dumps({
        "delegation_id": d.delegation_id,
        "owner": d.owner,
        "agent": d.agent,
        "scopes": list(d.scopes),
        "issued_at": d.issued_at,
        "expires_at": d.expires_at,
    }, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode("utf-8")


class IdentityRegistry:
    """Persistent registry of principals and delegations (JSON file)."""

    def __init__(self, path: str | Path | None = None):
        self.path = Path(path) if path else state_path("identity.json")
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self._principals: dict[str, Identity] = {}
        self._delegations: dict[str, Delegation] = {}
        self._load()

    # -- persistence ------------------------------------------------------
    def _load(self) -> None:
        if self.path.exists():
            data = json.loads(self.path.read_text())
            self._principals = {k: Identity(**v) for k, v in data.get("principals", {}).items()}
            self._delegations = {}
            for k, v in data.get("delegations", {}).items():
                row = dict(v)
                if isinstance(row.get("scopes"), list):
                    row["scopes"] = tuple(row["scopes"])
                self._delegations[k] = Delegation(**row)

    def _save(self) -> None:
        data = {
            "principals": {k: p.to_dict() for k, p in self._principals.items()},
            "delegations": {k: d.to_dict() for k, d in self._delegations.items()},
        }
        atomic_write_json(self.path, data)

    # -- principals -------------------------------------------------------
    def register(self, sub: str, kind: str, pubkey_hex: str, owner: str | None = None) -> Identity:
        with exclusive(self.path):
            self._load()
            existing = self._principals.get(sub)
            p = Identity(sub=sub, kind=kind, pubkey_hex=pubkey_hex, owner=owner)
            if existing is not None:
                # Registration is not an unauthenticated overwrite primitive;
                # identical re-register is idempotent, any change must go
                # through an explicit key-rotation admin path.
                if existing == p:
                    return existing
                raise ValueError(f"identity {sub!r} already registered with different attributes")
            self._principals[sub] = p
            self._save()
            return p

    def get(self, sub: str) -> Identity | None:
        return self._principals.get(sub)

    def agents_of(self, owner: str) -> list[Identity]:
        return [p for p in self._principals.values() if p.owner == owner]

    # -- delegations ------------------------------------------------------
    def delegate(self, owner: str, agent: str, scopes: tuple[str, ...],
                 expires_at: float | None = None,
                 owner_private_key_pem: str | bytes | None = None,
                 kid: str | None = None) -> Delegation:
        """Mint a dual-signed owner→agent delegation. Unsigned records are
        refused: the owner's Ed25519 private key is required and must match the
        registered owner public key."""
        if owner_private_key_pem is None:
            raise ValueError(
                "owner_private_key_pem is required: unsigned delegation records are refused"
            )
        raw_key = (owner_private_key_pem.encode("utf-8")
                   if isinstance(owner_private_key_pem, str)
                   else bytes(owner_private_key_pem))
        if raw_key.startswith(SEALED_V2_PREFIX.encode("ascii")):
            raw_key = open_secret_string(raw_key.decode("utf-8"), IDENTITY_KEY_AAD).encode("utf-8")
        try:
            priv = serialization.load_pem_private_key(raw_key, password=None)
        except Exception as e:  # noqa: BLE001 - typed refusal
            raise ValueError(f"owner signing key is not a valid PEM private key: {e}") from e
        if not isinstance(priv, Ed25519PrivateKey):
            raise ValueError("owner signing key must be an Ed25519 private key")
        seed = priv.private_bytes(
            serialization.Encoding.Raw, serialization.PrivateFormat.Raw,
            serialization.NoEncryption())
        pub_hex = priv.public_key().public_bytes(
            serialization.Encoding.Raw, serialization.PublicFormat.Raw).hex()
        with exclusive(self.path):
            self._load()
            op, ap = self.get(owner), self.get(agent)
            if op is None or ap is None:
                raise KeyError("owner and agent must both be registered")
            if op.kind != "user":
                raise ValueError("delegation owner must be a user identity")
            if ap.kind != "agent":
                raise ValueError("delegation target must be an agent identity")
            if ap.owner is not None and ap.owner != owner:
                raise ValueError("agent is owned by another principal: refusing delegation")
            if op.pubkey_hex.lower() != pub_hex.lower():
                raise ValueError("owner private key does not match the registered owner public key")
            clean_scopes = tuple(str(s) for s in scopes)
            if not clean_scopes or any(not s.strip() for s in clean_scopes):
                raise ValueError("delegation scopes must be a non-empty tuple of scope strings")
            issued_at = time.time()
            base = Delegation(
                delegation_id=f"{owner}:{agent}", owner=owner, agent=agent,
                scopes=clean_scopes, issued_at=issued_at, expires_at=expires_at)
            ml_priv = derive_mldsa65_from_ed25519_seed(seed, "identity-delegation-v1")
            ml_pub_hex = ml_priv.public_key().public_bytes(
                serialization.Encoding.Raw, serialization.PublicFormat.Raw).hex()
            prefix = kid or ("ed25519:" + pub_hex[:16])
            sig = sign_dual(DELEGATION_DOMAIN, delegation_payload(base), prefix, priv, ml_priv)
            d = Delegation(**{**asdict(base), "alg": DELEGATION_ALG, "kid": prefix,
                              "mldsa_pubkey_hex": ml_pub_hex, "signature": sig})
            self._delegations[d.delegation_id] = d
            self._save()
            return d

    def verify_delegation(self, d: Delegation | None) -> bool:
        """Verify a delegation's dual signature against the registered owner
        key and its stored ML-DSA-65 public key. Any mismatch is False."""
        if d is None or d.alg != DELEGATION_ALG or not d.mldsa_pubkey_hex or not d.signature:
            return False
        op = self._principals.get(d.owner)
        ap = self._principals.get(d.agent)
        if op is None or ap is None or op.kind != "user" or ap.kind != "agent":
            return False
        if ap.owner is not None and ap.owner != d.owner:
            return False
        if d.delegation_id != f"{d.owner}:{d.agent}":
            return False
        try:
            ed_pub = bytes.fromhex(op.pubkey_hex)
            ml_pub = bytes.fromhex(d.mldsa_pubkey_hex)
            env = d.signature if isinstance(d.signature, dict) else json.loads(d.signature)
            verify_dual_raw(env, delegation_payload(d), ed_pub, ml_pub)
            return True
        except (ValueError, KeyError, TypeError):
            return False

    def revoke(self, delegation_id: str) -> Delegation:
        with exclusive(self.path):
            self._load()
            d = self._delegations[delegation_id]
            row = d.to_dict()
            row["revoked"] = True
            d = Delegation(**{**row, "scopes": tuple(row["scopes"])})
            self._delegations[delegation_id] = d
            self._save()
            return d

    def revoke_all_for(self, owner: str) -> list[str]:
        """Revoke every delegation owned by `owner` — instant cascade."""
        ids = [d.delegation_id for d in self._delegations.values()
               if d.owner == owner and not d.revoked]
        for i in ids:
            self.revoke(i)
        return ids

    def access(self, agent: str) -> tuple[str, ...] | None:
        """Effective scopes for an agent via a live, signature-verified owner
        delegation. Reloads from disk so revocations and re-delegations by
        another process are observed immediately (fail-closed)."""
        if self.path.exists():
            self._load()
        p = self.get(agent)
        if p is None or p.kind != "agent" or p.owner is None:
            return None
        d = self._delegations.get(f"{p.owner}:{agent}")
        if d is None or not d.is_live() or not self.verify_delegation(d):
            return None
        return tuple(d.scopes)

    def verify_signature(self, sub: str, message: bytes, signature: bytes) -> bool:
        p = self.get(sub)
        if p is None:
            return False
        try:
            pub = Ed25519PublicKey.from_public_bytes(bytes.fromhex(p.pubkey_hex))
            pub.verify(signature, message)
            return True
        except (InvalidSignature, ValueError):
            return False


def create_identity() -> tuple[str, str]:
    """Create a fresh Ed25519 keypair; returns (pubkey_hex, private_key_pem).

    This is the legacy caller-supplied PEM helper; production key material
    should use ``create_identity_sealed()`` which returns an ``enc:v2:``
    sealed string instead of plaintext PKCS#8 PEM.
    """
    priv = Ed25519PrivateKey.generate()
    pub_hex = priv.public_key().public_bytes(
        serialization.Encoding.Raw, serialization.PublicFormat.Raw).hex()
    pem = priv.private_bytes(
        serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8,
        serialization.NoEncryption()).decode()
    return pub_hex, pem


def seal_identity_pem(pem: str) -> str:
    """Seal a PKCS#8 PEM with KUBONA_SECRET_KEY (fails closed in production)."""
    return seal_secret_string(pem, IDENTITY_KEY_AAD)


def open_identity_pem(sealed: str) -> str:
    """Open a sealed identity key (or return legacy plaintext PEM unchanged)."""
    return open_secret_string(sealed, IDENTITY_KEY_AAD)


def create_identity_sealed() -> tuple[str, str]:
    """Create a fresh Ed25519 keypair; returns (pubkey_hex, sealed_key).

    The private key is returned only as an ``enc:v2:`` sealed string and is
    accepted directly by ``IdentityRegistry.delegate``.
    """
    pub_hex, pem = create_identity()
    sealed = seal_identity_pem(pem)
    if not sealed.startswith(SEALED_V2_PREFIX):
        raise ValueError("identity sealing failed: KUBONA_SECRET_KEY is required to seal keys")
    return pub_hex, sealed
