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
from dataclasses import dataclass, replace
from datetime import datetime, timezone
from pathlib import Path

from kubona.crypto import hash_sha256, hexs, random_bytes

_SCOPE_RE = re.compile(r"^[a-z0-9][a-z0-9:._-]{1,63}$")


class TokenError(ValueError):
    pass


def _parse_wire_time(value) -> float | None:
    """Parse the shared Go/RFC3339 timestamp form (and legacy float epochs)."""
    if value is None or value == "":
        return None
    if isinstance(value, (int, float)):
        return float(value)
    if isinstance(value, str):
        raw = value.strip()
        if raw.endswith("Z") or raw.endswith("z"):
            raw = raw[:-1] + "+00:00"
        try:
            dt = datetime.fromisoformat(raw)
        except ValueError as exc:
            raise TokenError(f"invalid timestamp {value!r}") from exc
        if dt.tzinfo is None:
            dt = dt.replace(tzinfo=timezone.utc)
        return dt.timestamp()
    raise TokenError(f"invalid timestamp {value!r}")


def _wire_time(value: float | None) -> str | None:
    """Render a timestamp in RFC3339 UTC so Go time.Time parses the store."""
    if value is None:
        return None
    dt = datetime.fromtimestamp(float(value), tz=timezone.utc)
    return dt.strftime("%Y-%m-%dT%H:%M:%S.%f") + "Z"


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
    principal_id: str = ""


class OpaqueTokenStore:
    def __init__(self, path: str | os.PathLike | None = None, principals_store=None):
        self.path = Path(path) if path else None
        self._principals = principals_store
        self._require_principal = False
        self._by_hash: dict[str, OpaqueToken] = {}
        self._by_id: dict[str, OpaqueToken] = {}
        self._load()

    def set_principals(self, principals_store) -> None:
        self._principals = principals_store

    def set_require_principal(self, require: bool) -> None:
        self._require_principal = require

    def _load(self) -> None:
        if self.path is None:
            return
        self._by_hash.clear()
        self._by_id.clear()
        if not self.path.exists():
            return
        if self.path.stat().st_mode & 0o077:
            raise TokenError(f"opaque token store {self.path} has unsafe permissions")
        try:
            raw = json.loads(self.path.read_text())
        except Exception as exc:  # noqa: BLE001
            raise TokenError(f"opaque token store corrupt: {exc}") from exc
        if not isinstance(raw, list):
            raise TokenError("opaque token store must be a JSON array")
        for row in raw:
            if not isinstance(row, dict):
                raise TokenError("opaque token store row must be an object")
            token_id = row.get("id", row.get("token_id", ""))
            token_hash = row.get("token_hash", "")
            if not token_id or not token_hash:
                continue
            try:
                t = OpaqueToken(
                    token_id=str(token_id),
                    token_hash=str(token_hash),
                    subject=str(row.get("subject", "")),
                    tenant_id=str(row.get("tenant_id", "")),
                    role=str(row.get("role", "")),
                    scopes=tuple(row.get("scopes", ())),
                    created_at=_parse_wire_time(row.get("created_at")) or 0.0,
                    expires_at=_parse_wire_time(row.get("expires_at")) or 0.0,
                    revoked_at=_parse_wire_time(row.get("revoked_at")),
                    principal_id=str(row.get("principal_id", "") or ""),
                )
            except (TokenError, TypeError, ValueError) as exc:
                raise TokenError(f"opaque token store corrupt: {exc}") from exc
            self._by_hash[t.token_hash] = t
            self._by_id[t.token_id] = t

    def _save(self) -> None:
        if self.path is None:
            return
        self.path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        tmp = self.path.with_name(self.path.name + ".tmp")
        rows = []
        for t in self._by_id.values():
            # Canonical schema shared with Go pkg/agents.OpaqueToken: `id`,
            # `token_hash`, and RFC3339 timestamps. Python keeps float epochs
            # internally for TTL arithmetic; only the wire form is interop.
            row = {
                "id": t.token_id,
                "token_hash": t.token_hash,
                "subject": t.subject,
                "tenant_id": t.tenant_id,
                "role": t.role,
                "scopes": list(t.scopes),
                "created_at": _wire_time(t.created_at),
                "expires_at": _wire_time(t.expires_at),
            }
            if t.principal_id:
                row["principal_id"] = t.principal_id
            if t.revoked_at is not None:
                row["revoked_at"] = _wire_time(t.revoked_at)
            rows.append(row)
        tmp.write_text(json.dumps(rows, indent=2, sort_keys=True) + "\n")
        tmp.chmod(0o600)
        os.replace(tmp, self.path)

    def issue(self, subject: str, tenant_id: str, scopes: tuple[str, ...],
              ttl_s: float, role: str = "agent", principal_id: str | None = None
              ) -> tuple[str, OpaqueToken]:
        principal_id = (principal_id or "").strip()
        if not principal_id and self._require_principal:
            raise TokenError("opaque token requires principal_id (unlinked tokens refused)")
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
        if principal_id:
            if self._principals is None:
                raise TokenError("principal store required for linked token")
            from kubona.security.principals import PrincipalError, STATUS_ACTIVE
            try:
                p = self._principals.get(principal_id)
            except PrincipalError as exc:
                raise TokenError(str(exc)) from exc
            if p.status != STATUS_ACTIVE:
                raise TokenError(f"agent principal {p.principal_id!r} is {p.status}: token issuance refused")
            if not tenant_id.strip():
                tenant_id = p.tenant_id
            if tenant_id != p.tenant_id:
                raise TokenError(f"token tenant {tenant_id!r} does not match principal tenant {p.tenant_id!r}")
            if not subject.strip():
                subject = p.name
            if not role.strip():
                role = p.role
            elif role != p.role:
                raise TokenError(f"token role {role!r} must match principal role {p.role!r}")
            outside = [s for s in clean if s not in p.scopes]
            if outside:
                raise TokenError(f"scopes {outside} outside principal envelope")
        if not subject.strip() or not tenant_id.strip():
            raise TokenError("opaque token requires subject and tenant")
        plain = "kbt_" + base64.urlsafe_b64encode(random_bytes(32)).decode().rstrip("=")
        now = time.time()
        rec = OpaqueToken(
            token_id="agt_" + hexs(random_bytes(12)),
            token_hash=hexs(hash_sha256(plain.encode())),
            subject=subject, tenant_id=tenant_id, role=role, scopes=tuple(clean),
            created_at=now, expires_at=now + ttl_s, principal_id=principal_id,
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
        if not rec.principal_id:
            if self._require_principal:
                raise TokenError("opaque token is unlinked: principal required")
            return rec
        if self._principals is None:
            raise TokenError(f"opaque token links principal {rec.principal_id!r} but no principal store is configured")
        from kubona.security.principals import PrincipalError, STATUS_ACTIVE
        try:
            p = self._principals.get(rec.principal_id)
        except PrincipalError as exc:
            raise TokenError(f"opaque token principal unavailable: {exc}") from exc
        if p.status != STATUS_ACTIVE:
            raise TokenError(f"opaque token principal {p.principal_id!r} is {p.status}")
        if p.tenant_id != rec.tenant_id:
            raise TokenError("opaque token tenant differs from principal tenant")
        eff = p.effective_scopes(rec.scopes)
        if not eff:
            raise TokenError(f"opaque token has no scopes permitted by principal {p.principal_id!r}")
        return replace(rec, scopes=eff, role=p.role or rec.role)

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
            "role": t.role, "scopes": list(t.scopes), "principal_id": t.principal_id,
            "created_at": t.created_at, "expires_at": t.expires_at, "revoked_at": t.revoked_at,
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
    issue.add_argument("--principal-id", default="")
    issue.add_argument("--principals-store", default="")
    verify = sub.add_parser("verify")
    verify.add_argument("--store", required=True)
    verify.add_argument("--token", required=True)
    revoke = sub.add_parser("revoke")
    revoke.add_argument("--store", required=True)
    revoke.add_argument("--token-id", required=True)
    lst = sub.add_parser("list")
    lst.add_argument("--store", required=True)
    args = ap.parse_args(argv)
    principals = None
    ppath = getattr(args, "principals_store", "") or os.environ.get("KUBONA_AGENT_PRINCIPALS_PATH", "")
    if not ppath and args.cmd == "issue" and getattr(args, "principal_id", ""):
        ppath = str(Path(args.store).with_name("agent_principals.json"))
    if ppath and Path(ppath).exists():
        from kubona.security.principals import PrincipalStore
        principals = PrincipalStore(ppath)
    store = OpaqueTokenStore(args.store, principals_store=principals)
    if os.environ.get("KUBONA_AGENT_REQUIRE_PRINCIPAL") == "1":
        store.set_require_principal(True)
    if args.cmd == "issue":
        plain, rec = store.issue(args.subject, args.tenant, tuple(args.scope),
                                 args.ttl_seconds, role=args.role,
                                 principal_id=getattr(args, "principal_id", "") or None)
        print(json.dumps({"token": plain, "token_id": rec.token_id,
                          "principal_id": rec.principal_id,
                          "expires_at": rec.expires_at}, sort_keys=True))
    elif args.cmd == "verify":
        rec = store.verify(args.token)
        print(json.dumps({"subject": rec.subject, "tenant_id": rec.tenant_id,
                          "role": rec.role, "scopes": list(rec.scopes),
                          "principal_id": rec.principal_id}, sort_keys=True))
    elif args.cmd == "revoke":
        store.revoke(args.token_id)
        print(json.dumps({"revoked": args.token_id}, sort_keys=True))
    elif args.cmd == "list":
        print(json.dumps(list_tokens(store), sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
