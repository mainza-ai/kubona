"""Public key registry with kid rotation/revocation (parity with Go)."""
from __future__ import annotations

import json
from dataclasses import dataclass, field
from datetime import datetime, timezone
from pathlib import Path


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
        data = json.loads(Path(path).read_text())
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
