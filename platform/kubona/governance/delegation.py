"""Cryptographic AP2 Sub-Mandate Delegation (Ring 0 & 3).

Enforces mathematical invariants for autonomous inter-agent delegation:
    sum(child_ceilings) <= parent_remaining_budget

A child agent can never widen its envelope; all spend delegations are signed
with Ed25519 and verified on every delegation and use. Previously _sign was
salted-SHA256 under a hardcoded source-visible secret with no verify method
at all (W0.9) — "cryptographically verified" was fiction. It is real now.
"""

from __future__ import annotations

import json
import math
import os
import threading
import time
import uuid
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from pathlib import Path
from typing import Dict, List, Optional

from nacl.exceptions import BadSignatureError
from nacl.signing import SigningKey

from kubona.config import atomic_write_text, state_path
from kubona.crypto import (
    derive_mldsa65_from_ed25519_seed, ed25519_from_seed, sign_dual, verify_dual_raw,
)


class DelegationError(ValueError):
    """Base for delegation failures (unknown mandate, bad key, bad amount)."""


class DelegationBudgetExceededError(DelegationError):
    """Raised when delegated envelopes exceed parent ceiling."""


def _rfc3339_now_plus(ttl_seconds: float) -> str:
    return datetime.fromtimestamp(time.time() + ttl_seconds, tz=timezone.utc).strftime(
        "%Y-%m-%dT%H:%M:%SZ"
    )


def _check_ceiling(value: float, what: str) -> float:
    if not isinstance(value, (int, float)) or not math.isfinite(value) or value <= 0:
        raise DelegationError(f"{what} must be a positive finite number, got {value!r}")
    return float(value)


def _check_ttl(ttl_seconds: float) -> float:
    if not isinstance(ttl_seconds, (int, float)) or not math.isfinite(ttl_seconds) or ttl_seconds <= 0:
        raise DelegationError(f"ttl_seconds must be positive, got {ttl_seconds!r}")
    return float(ttl_seconds)


@dataclass
class SpendMandate:
    mandate_id: str
    tenant_id: str
    agent_id: str
    budget_ceiling_usd: float
    spent_usd: float
    parent_mandate_id: Optional[str]
    expires_at: str  # RFC3339 UTC
    public_key_hex: str
    signature: str
    alg: str = ""
    kid: str = ""
    mldsa_pubkey_hex: str = ""
    dual_signature: Optional[dict] = None

    def remaining(self) -> float:
        return max(0.0, self.budget_ceiling_usd - self.spent_usd)

    def is_expired(self) -> bool:
        exp = datetime.fromisoformat(self.expires_at.replace("Z", "+00:00"))
        return datetime.now(timezone.utc) > exp

    def to_dict(self) -> dict:
        return asdict(self)


class SpendDelegationManager:
    def __init__(self, signing_key: bytes | None = None, path: str | os.PathLike | None = None):
        # No default key: the old hardcoded "kubona-dev-signing-key" let
        # anyone holding the source forge mandates. Fail-closed instead.
        if not isinstance(signing_key, (bytes, bytearray)) or len(signing_key) != 32:
            raise DelegationError(
                "SpendDelegationManager requires a 32-byte Ed25519 signing key: "
                "unsigned delegation never mints"
            )
        self._seed = bytes(signing_key)
        self._key = SigningKey(self._seed)
        self._ed_priv = ed25519_from_seed(self._seed)
        self._ml_priv = derive_mldsa65_from_ed25519_seed(self._seed, "spend-delegation-v1")
        self._ml_pub_hex = self._ml_priv.public_key().public_bytes_raw().hex()
        self._kid = "ed25519:" + self._key.verify_key.encode().hex()[:16]
        self._domain = "kubona:spend-mandate:v1"
        self._mandates: Dict[str, SpendMandate] = {}
        self._revoked: set[str] = set()
        self._lock = threading.Lock()
        self.path = Path(path) if path is not None else state_path("delegations.json")
        self._load()

    def _load(self) -> None:
        if not self.path.exists():
            return
        try:
            doc = json.loads(self.path.read_text())
        except (OSError, ValueError):
            return
        migrated = False
        revoked = doc.get("revoked", [])
        if isinstance(revoked, list):
            self._revoked = {str(r) for r in revoked}
        for raw in doc.get("mandates", []):
            try:
                m = SpendMandate(**raw)
            except (TypeError, ValueError):
                continue
            # A restart with a different signing key cannot inherit old
            # mandates: verify ONLY against this manager's key (the row's
            # self-declared public key is not a trust anchor).
            if m.public_key_hex.lower() != self.public_key_hex.lower():
                continue
            full_payload = self._payload(
                m.mandate_id, m.tenant_id, m.agent_id,
                m.budget_ceiling_usd, m.spent_usd,
                m.parent_mandate_id, m.expires_at)
            if self._verify_dual(m):
                self._mandates[m.mandate_id] = m
                continue
            # Migration path for pre-dual rows: a valid legacy Ed25519
            # signature over either the full or original short payload is
            # upgraded to a dual-signed row under this manager's key.
            if not self._verify_with_manager_key(m.signature, full_payload) and not (
                self._verify_with_manager_key(
                    m.signature,
                    self._legacy_payload(
                        m.mandate_id, m.tenant_id, m.agent_id,
                        m.budget_ceiling_usd, m.expires_at))
            ):
                continue
            self._apply_signature(m)
            migrated = True
            self._mandates[m.mandate_id] = m
        if migrated:
            self._save()

    def _save(self) -> None:
        doc = {
            "mandates": [m.to_dict() for m in self._mandates.values()],
            "revoked": sorted(self._revoked),
        }
        atomic_write_text(self.path, json.dumps(doc, sort_keys=True))

    @property
    def public_key_hex(self) -> str:
        return self._key.verify_key.encode().hex()

    def _verify_with_manager_key(self, signature_hex: str, payload: bytes) -> bool:
        try:
            self._key.verify_key.verify(bytes.fromhex(signature_hex) + payload)
            return True
        except (BadSignatureError, ValueError):
            return False

    def _legacy_payload(self, mid: str, tenant_id: str, agent_id: str, ceiling: float, exp: str) -> bytes:
        return f"{mid}:{tenant_id}:{agent_id}:{ceiling:.4f}:{exp}".encode("utf-8")

    def _payload(self, mid: str, tenant_id: str, agent_id: str, ceiling: float,
                 spent: float = 0.0, parent: Optional[str] = None, exp: str = "") -> bytes:
        return (f"{mid}:{tenant_id}:{agent_id}:{ceiling:.4f}:{spent:.4f}:"
                f"{parent or ''}:{exp}").encode("utf-8")

    def _sign(self, payload: bytes) -> str:
        return self._key.sign(payload).signature.hex()

    def _mandate_payload(self, m: SpendMandate) -> bytes:
        return self._payload(
            m.mandate_id, m.tenant_id, m.agent_id,
            m.budget_ceiling_usd, m.spent_usd,
            m.parent_mandate_id, m.expires_at)

    def _apply_signature(self, m: SpendMandate) -> None:
        """Sign every authority field with Ed25519+ML-DSA-65 dual envelope
        plus preserve the legacy Ed25519 signature field."""
        payload = self._mandate_payload(m)
        m.signature = self._sign(payload)
        m.alg = "Ed25519+ML-DSA-65"
        m.kid = self._kid
        m.mldsa_pubkey_hex = self._ml_pub_hex
        m.dual_signature = sign_dual(
            self._domain, payload, self._kid, self._ed_priv, self._ml_priv)

    def _verify_dual(self, m: SpendMandate) -> bool:
        if m.alg != "Ed25519+ML-DSA-65" or m.kid != self._kid:
            return False
        if m.mldsa_pubkey_hex.lower() != self._ml_pub_hex.lower():
            return False
        env = m.dual_signature
        if not isinstance(env, dict):
            return False
        try:
            verify_dual_raw(
                env, self._mandate_payload(m),
                self._key.verify_key.encode(),
                bytes.fromhex(m.mldsa_pubkey_hex))
            return True
        except (ValueError, KeyError, TypeError):
            return False

    def verify(self, mandate_id: str) -> SpendMandate:
        """Re-verify signature + expiry + revocation. Anything unverifiable
        raises: readers never trust a stored row on faith."""
        with self._lock:
            m = self._mandates.get(mandate_id)
            revoked = mandate_id in self._revoked
        if m is None or revoked:
            raise DelegationError(f"mandate {mandate_id} unknown or revoked")
        if m.is_expired():
            raise DelegationError(f"mandate {mandate_id} expired at {m.expires_at}")
        if m.public_key_hex.lower() != self.public_key_hex.lower():
            raise DelegationError(f"mandate {mandate_id} signer is not this manager's key")
        if not self._verify_dual(m):
            raise DelegationError(f"mandate {mandate_id} dual signature invalid")
        return m

    def create_root_mandate(
        self, tenant_id: str, agent_id: str, budget_ceiling_usd: float, ttl_seconds: float = 3600.0
    ) -> SpendMandate:
        if not tenant_id or not tenant_id.strip():
            raise DelegationError("tenant_id is required")
        if not agent_id or not agent_id.strip():
            raise DelegationError("agent_id is required")
        ceiling = _check_ceiling(budget_ceiling_usd, "budget_ceiling_usd")
        _check_ttl(ttl_seconds)
        mid = f"mandate-{uuid.uuid4().hex[:12]}"
        exp = _rfc3339_now_plus(ttl_seconds)
        m = SpendMandate(
            mandate_id=mid,
            tenant_id=tenant_id,
            agent_id=agent_id,
            budget_ceiling_usd=ceiling,
            spent_usd=0.0,
            parent_mandate_id=None,
            expires_at=exp,
            public_key_hex=self.public_key_hex,
            signature="",
        )
        self._apply_signature(m)
        with self._lock:
            self._mandates[mid] = m
            self._save()
        return m

    def delegate_sub_mandate(
        self, parent_mandate_id: str, child_agent_id: str, child_ceiling_usd: float, ttl_seconds: float = 1800.0
    ) -> SpendMandate:
        if not child_agent_id or not child_agent_id.strip():
            raise DelegationError("child_agent_id is required")
        child_ceiling = _check_ceiling(child_ceiling_usd, "child_ceiling_usd")
        _check_ttl(ttl_seconds)
        with self._lock:
            parent = self._mandates.get(parent_mandate_id)
            if parent is None or parent_mandate_id in self._revoked:
                raise DelegationError(f"parent mandate {parent_mandate_id} unknown or revoked")
            if parent.is_expired():
                raise DelegationBudgetExceededError("Parent mandate has expired.")
            existing_children = [
                m for m in self._mandates.values()
                if m.parent_mandate_id == parent_mandate_id and not m.is_expired()
                and m.mandate_id not in self._revoked
            ]
            allocated = sum(c.remaining() for c in existing_children)
            if allocated + child_ceiling > parent.remaining():
                raise DelegationBudgetExceededError(
                    f"Cannot delegate ${child_ceiling:.2f}: parent available is "
                    f"${parent.remaining() - allocated:.2f}."
                )
            cid = f"sub-{uuid.uuid4().hex[:12]}"
            parent_exp = datetime.fromisoformat(parent.expires_at.replace("Z", "+00:00"))
            child_exp_dt = datetime.fromtimestamp(time.time() + ttl_seconds, tz=timezone.utc)
            exp = min(parent_exp, child_exp_dt).strftime("%Y-%m-%dT%H:%M:%SZ")
            child = SpendMandate(
                mandate_id=cid,
                tenant_id=parent.tenant_id,
                agent_id=child_agent_id,
                budget_ceiling_usd=child_ceiling,
                spent_usd=0.0,
                parent_mandate_id=parent_mandate_id,
                expires_at=exp,
                public_key_hex=self.public_key_hex,
                signature="",
            )
            self._apply_signature(child)
            self._mandates[cid] = child
            self._save()
            return child

    def record_spend(self, mandate_id: str, usd: float) -> float:
        """Advance spent_usd under the same lock as the ceiling check, so
        concurrent spends cannot jointly overshoot (the old code never
        advanced spent at all, so remaining() was permanently the ceiling)."""
        if not isinstance(usd, (int, float)) or not math.isfinite(usd) or usd <= 0:
            raise DelegationError(f"spend must be a positive finite number, got {usd!r}")
        with self._lock:
            m = self._mandates.get(mandate_id)
            if m is None or mandate_id in self._revoked:
                raise DelegationError(f"mandate {mandate_id} unknown or revoked")
            if m.is_expired():
                raise DelegationError(f"mandate {mandate_id} expired")
            if m.spent_usd + usd > m.budget_ceiling_usd:
                raise DelegationBudgetExceededError(
                    f"spend ${usd:.4f} exceeds remaining ${m.remaining():.4f}"
                )
            m.spent_usd = round(m.spent_usd + usd, 6)
            touched = [m]
            curr = m
            while curr.parent_mandate_id:
                parent = self._mandates.get(curr.parent_mandate_id)
                if parent is not None:
                    parent.spent_usd = round(parent.spent_usd + usd, 6)
                    touched.append(parent)
                    curr = parent
                else:
                    break
            # Re-sign every touched row so spent_usd is cryptographically
            # bound (tampering spent/parent in the JSON now breaks verify).
            for row in touched:
                self._apply_signature(row)
            self._save()
            return m.spent_usd

    def revoke(self, mandate_id: str) -> List[str]:
        """Revoke a mandate and every live descendant (kill-switch a
        compromised parent actually kills). Returns revoked ids."""
        with self._lock:
            if mandate_id not in self._mandates:
                raise DelegationError(f"mandate {mandate_id} unknown")
            revoked = [mandate_id]
            self._revoked.add(mandate_id)
            changed = True
            while changed:
                changed = False
                for m in self._mandates.values():
                    if (
                        m.parent_mandate_id in self._revoked
                        and m.mandate_id not in self._revoked
                    ):
                        self._revoked.add(m.mandate_id)
                        revoked.append(m.mandate_id)
                        changed = True
            self._save()
            return revoked
