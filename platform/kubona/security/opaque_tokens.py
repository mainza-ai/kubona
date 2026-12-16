"""Opaque scoped agent tokens (hashed lookup, TTL, revocation).

The plaintext token is returned once and never persisted; the store holds only
SHA-256 hashes. Scopes are an explicit allowlist (wildcards refused).
"""
from __future__ import annotations

import base64
import json
import os
import re
import time
from dataclasses import asdict, dataclass
from pathlib import Path

from kubona.crypto import hash_sha256, hexs, random_bytes

_SCOPE_RE = re.compile(r"^[a-z0-9][a-z0-9:._-]{1,63}$")


class TokenError(ValueError):
    pass


@dataclass
class OpaqueToken:
    token_id: str
    token_hash: str
    subject: str
    tenant_id: str
    role: str
    scopes: tuple[str, ...]
    created_at: float
    expires_at: float
    revoked_at: float | None = None


class OpaqueTokenStore:
    def __init__(self, path: str | os.PathLike | None = None):
        self.path = Path(path) if path else None
        self._by_hash: dict[str, OpaqueToken] = {}
        self._by_id: dict[str, OpaqueToken] = {}
        self._load()

    def _load(self) -> None:
        if self.path is None:
            return
        self._by_hash.clear()
        self._by_id.clear()
        if not self.path.exists():
            return
        if self.path.stat().st_mode & 0o077:
            raise TokenError(f"opaque token store {self.path} has unsafe permissions")
        raw = json.loads(self.path.read_text())
        if not isinstance(raw, list):
            raise TokenError("opaque token store must be a JSON array")
        for row in raw:
            t = OpaqueToken(**{**row, "scopes": tuple(row.get("scopes", ()))})
            self._by_hash[t.token_hash] = t
            self._by_id[t.token_id] = t

    def _save(self) -> None:
        if self.path is None:
            return
        self.path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        tmp = self.path.with_name(self.path.name + ".tmp")
        rows = [asdict(t) for t in self._by_id.values()]
        tmp.write_text(json.dumps(rows, indent=2, sort_keys=True) + "\n")
        tmp.chmod(0o600)
        os.replace(tmp, self.path)

    def issue(self, subject: str, tenant_id: str, scopes: tuple[str, ...],
              ttl_s: float, role: str = "agent") -> tuple[str, OpaqueToken]:
        if not subject.strip() or not tenant_id.strip():
            raise TokenError("opaque token requires subject and tenant")
        if not (0 < ttl_s <= 86400):
            raise TokenError("opaque token TTL must be within (0, 24h]")
        if not scopes:
            raise TokenError("opaque token requires explicit scopes")
        if self.path is not None:
            self._load()
        clean: list[str] = []
        for s in scopes:
            if not isinstance(s, str) or "*" in s or not _SCOPE_RE.match(s):
                raise TokenError(f"opaque token scope {s!r} refused (explicit allowlist only)")
            clean.append(s)
        plain = "kbt_" + base64.urlsafe_b64encode(random_bytes(32)).decode().rstrip("=")
        now = time.time()
        rec = OpaqueToken(
            token_id="agt_" + hexs(random_bytes(12)),
            token_hash=hexs(hash_sha256(plain.encode())),
            subject=subject, tenant_id=tenant_id, role=role, scopes=tuple(clean),
            created_at=now, expires_at=now + ttl_s,
        )
        self._by_hash[rec.token_hash] = rec
        self._by_id[rec.token_id] = rec
        try:
            self._save()
        except Exception:
            self._by_hash.pop(rec.token_hash, None)
            self._by_id.pop(rec.token_id, None)
            raise
        return plain, rec

    def verify(self, plain: str) -> OpaqueToken:
        if self.path is not None:
            self._load()
        if not isinstance(plain, str) or not plain.startswith("kbt_") or len(plain) < 20:
            raise TokenError("invalid opaque token")
        rec = self._by_hash.get(hexs(hash_sha256(plain.encode())))
        if rec is None or rec.revoked_at is not None or not time.time() < rec.expires_at:
            raise TokenError("opaque token unknown, revoked, or expired")
        return rec

    def revoke(self, token_id: str) -> None:
        if self.path is not None:
            self._load()
        rec = self._by_id.get(token_id)
        if rec is None:
            raise TokenError(f"opaque token {token_id!r} not found")
        rec.revoked_at = time.time()
        self._save()


def list_tokens(store: OpaqueTokenStore) -> list[dict]:
    return [
        {
            "token_id": t.token_id, "subject": t.subject, "tenant_id": t.tenant_id,
            "role": t.role, "scopes": list(t.scopes), "created_at": t.created_at,
            "expires_at": t.expires_at, "revoked_at": t.revoked_at,
        }
        for t in sorted(store._by_id.values(), key=lambda x: x.created_at)
    ]


def main(argv: list[str] | None = None) -> int:
    import argparse

    ap = argparse.ArgumentParser(description="Opaque scoped agent token store CLI")
    sub = ap.add_subparsers(dest="cmd", required=True)
    issue = sub.add_parser("issue", help="issue a token (plaintext printed once)")
    issue.add_argument("--store", required=True)
    issue.add_argument("--subject", required=True)
    issue.add_argument("--tenant", required=True)
    issue.add_argument("--scope", action="append", required=True)
    issue.add_argument("--ttl-seconds", type=float, required=True)
    issue.add_argument("--role", default="agent")
    verify = sub.add_parser("verify")
    verify.add_argument("--store", required=True)
    verify.add_argument("--token", required=True)
    revoke = sub.add_parser("revoke")
    revoke.add_argument("--store", required=True)
    revoke.add_argument("--token-id", required=True)
    lst = sub.add_parser("list")
    lst.add_argument("--store", required=True)
    args = ap.parse_args(argv)
    store = OpaqueTokenStore(args.store)
    if args.cmd == "issue":
        plain, rec = store.issue(args.subject, args.tenant, tuple(args.scope),
                                 args.ttl_seconds, role=args.role)
        print(json.dumps({"token": plain, "token_id": rec.token_id,
                          "expires_at": rec.expires_at}, sort_keys=True))
    elif args.cmd == "verify":
        rec = store.verify(args.token)
        print(json.dumps({"subject": rec.subject, "tenant_id": rec.tenant_id,
                          "role": rec.role, "scopes": list(rec.scopes)}, sort_keys=True))
    elif args.cmd == "revoke":
        store.revoke(args.token_id)
        print(json.dumps({"revoked": args.token_id}, sort_keys=True))
    elif args.cmd == "list":
        print(json.dumps(list_tokens(store), sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
