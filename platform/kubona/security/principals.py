"""Owner-bound agent principals linked to opaque kbt_ tokens.

Mirrors the Go `pkg/agents.PrincipalStore` JSON schema. Tokens never carry
authority: live status, scopes, rate and call budget are read from this table.
"""
from __future__ import annotations

import json
import math
import os
import re
import time
from dataclasses import dataclass
from datetime import datetime, timezone
from pathlib import Path

from kubona.crypto import hexs, random_bytes

_SCOPE_RE = re.compile(r"^[a-z0-9][a-z0-9:._-]{1,63}$")
STATUS_ACTIVE = "active"
STATUS_SUSPENDED = "suspended"
STATUS_REVOKED = "revoked"


class PrincipalError(ValueError):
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
            raise PrincipalError(f"invalid timestamp {value!r}") from exc
        if dt.tzinfo is None:
            dt = dt.replace(tzinfo=timezone.utc)
        return dt.timestamp()
    raise PrincipalError(f"invalid timestamp {value!r}")


def _wire_time(value: float | None) -> str | None:
    """Render a timestamp in RFC3339 UTC so Go time.Time parses the store."""
    if value is None:
        return None
    dt = datetime.fromtimestamp(float(value), tz=timezone.utc)
    return dt.strftime("%Y-%m-%dT%H:%M:%S.%f") + "Z"


@dataclass
class Principal:
    principal_id: str
    name: str
    owner: str
    tenant_id: str
    role: str
    scopes: tuple[str, ...]
    status: str = STATUS_ACTIVE
    rate_per_minute: float = 60.0
    burst: int = 20
    daily_budget_calls: int = 10000
    created_at: float = 0.0
    updated_at: float = 0.0
    suspended_at: float | None = None
    revoked_at: float | None = None

    def effective_scopes(self, token_scopes: tuple[str, ...]) -> tuple[str, ...]:
        if self.status != STATUS_ACTIVE:
            return ()
        allowed = set(self.scopes)
        return tuple(s for s in token_scopes if s in allowed)


class PrincipalStore:
    def __init__(self, path: str | os.PathLike | None = None):
        self.path = Path(path) if path else None
        self._by_id: dict[str, Principal] = {}
        self._load()

    def _load(self) -> None:
        if self.path is None:
            return
        self._by_id.clear()
        if not self.path.exists():
            return
        if self.path.stat().st_mode & 0o077:
            raise PrincipalError(f"agent principal store {self.path} has unsafe permissions")
        try:
            raw = json.loads(self.path.read_text())
        except Exception as exc:  # noqa: BLE001
            raise PrincipalError(f"agent principal store corrupt: {exc}") from exc
        if not isinstance(raw, list):
            raise PrincipalError("agent principal store must be a JSON array")
        for row in raw:
            if not isinstance(row, dict) or not row.get("principal_id"):
                continue
            try:
                p = Principal(
                    principal_id=str(row["principal_id"]),
                    name=str(row.get("name", "")),
                    owner=str(row.get("owner", "")),
                    tenant_id=str(row.get("tenant_id", "")),
                    role=str(row.get("role", "agent")),
                    scopes=tuple(row.get("scopes", ())),
                    status=str(row.get("status", STATUS_ACTIVE) or STATUS_ACTIVE),
                    rate_per_minute=float(row.get("rate_per_minute", 60.0) or 60.0),
                    burst=int(row.get("burst", 20) or 20),
                    daily_budget_calls=int(row.get("daily_budget_calls", 10000) or 10000),
                    created_at=_parse_wire_time(row.get("created_at")) or 0.0,
                    updated_at=_parse_wire_time(row.get("updated_at")) or 0.0,
                    suspended_at=_parse_wire_time(row.get("suspended_at")),
                    revoked_at=_parse_wire_time(row.get("revoked_at")),
                )
            except (PrincipalError, TypeError, ValueError) as exc:
                raise PrincipalError(f"agent principal store corrupt: {exc}") from exc
            self._by_id[p.principal_id] = p

    def _save(self) -> None:
        if self.path is None:
            return
        self.path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        rows = []
        for p in sorted(self._by_id.values(), key=lambda x: x.principal_id):
            # Canonical schema shared with Go pkg/agents.Principal (RFC3339
            # timestamps; optional timestamps omitted, never null).
            row = {
                "principal_id": p.principal_id,
                "name": p.name,
                "owner": p.owner,
                "tenant_id": p.tenant_id,
                "role": p.role,
                "scopes": list(p.scopes),
                "status": p.status,
                "rate_per_minute": p.rate_per_minute,
                "burst": p.burst,
                "daily_budget_calls": p.daily_budget_calls,
                "created_at": _wire_time(p.created_at),
                "updated_at": _wire_time(p.updated_at),
            }
            if p.suspended_at is not None:
                row["suspended_at"] = _wire_time(p.suspended_at)
            if p.revoked_at is not None:
                row["revoked_at"] = _wire_time(p.revoked_at)
            rows.append(row)
        tmp = self.path.with_name(self.path.name + ".tmp")
        tmp.write_text(json.dumps(rows, indent=2, sort_keys=True) + "\n")
        tmp.chmod(0o600)
        os.replace(tmp, self.path)

    def create(self, name: str, owner: str, tenant_id: str, scopes: tuple[str, ...],
               *, role: str = "agent", rate_per_minute: float = 0.0, burst: int = 0,
               daily_budget_calls: int = 0, principal_id: str = "") -> Principal:
        name, owner, tenant_id = name.strip(), owner.strip(), tenant_id.strip()
        if not name or not owner or not tenant_id:
            raise PrincipalError("agent principal requires name, owner, and tenant")
        role = role.strip() or "agent"
        if role in ("owner", "operator"):
            raise PrincipalError(f"agent principal role {role!r} is reserved")
        if not scopes:
            raise PrincipalError("principal requires explicit scopes")
        clean: list[str] = []
        for s in scopes:
            s = s.strip()
            if "*" in s or not _SCOPE_RE.match(s):
                raise PrincipalError(f"principal scope {s!r} refused (explicit allowlist only)")
            if s not in clean:
                clean.append(s)
        rate = rate_per_minute or 60.0
        if not math.isfinite(rate) or rate <= 0 or rate > 100000:
            raise PrincipalError("agent principal rate_per_minute must be in (0, 100000]")
        burst = burst or 20
        if burst < 0 or burst > 100000:
            raise PrincipalError("agent principal burst must be in [1, 100000]")
        daily = daily_budget_calls or 10000
        if daily < 0 or daily > 100000000:
            raise PrincipalError("agent principal daily_budget_calls must be in [1, 100000000]")
        pid = principal_id.strip() or ("agp_" + hexs(random_bytes(12)))
        if any(c in pid for c in "/\\ \t\r\n"):
            raise PrincipalError("agent principal id contains unsafe characters")
        self._load()
        if pid in self._by_id:
            raise PrincipalError(f"agent principal {pid!r} already exists")
        now = time.time()
        p = Principal(
            principal_id=pid, name=name, owner=owner, tenant_id=tenant_id, role=role,
            scopes=tuple(clean), status=STATUS_ACTIVE, rate_per_minute=rate, burst=burst,
            daily_budget_calls=daily, created_at=now, updated_at=now,
        )
        self._by_id[pid] = p
        self._save()
        return p

    def get(self, principal_id: str) -> Principal:
        self._load()
        p = self._by_id.get(principal_id.strip())
        if p is None:
            raise PrincipalError(f"agent principal {principal_id!r} not found")
        return p

    def list(self) -> list[Principal]:
        self._load()
        return [self._by_id[k] for k in sorted(self._by_id)]

    def suspend(self, principal_id: str) -> Principal:
        return self._set_status(principal_id, STATUS_SUSPENDED)

    def resume(self, principal_id: str) -> Principal:
        return self._set_status(principal_id, STATUS_ACTIVE)

    def revoke(self, principal_id: str) -> Principal:
        return self._set_status(principal_id, STATUS_REVOKED)

    def ensure_scopes(self, principal_id: str, scopes: tuple[str, ...]) -> Principal:
        """Grant missing explicit scopes to an ACTIVE fixed principal.

        Used for versioned built-in service principals (e.g. the MCP gateway)
        whose required tool scopes grow with the mounted tool catalog. It never
        re-activates suspended/revoked principals and never accepts wildcards.
        """
        self._load()
        p = self._by_id.get(principal_id.strip())
        if p is None:
            raise PrincipalError(f"agent principal {principal_id!r} not found")
        if p.status != STATUS_ACTIVE:
            raise PrincipalError(f"agent principal {p.principal_id!r} is {p.status}: refusing scope grant")
        missing: list[str] = []
        for raw in scopes:
            if not isinstance(raw, str):
                raise PrincipalError(f"principal scope {raw!r} refused")
            s = raw.strip()
            if "*" in s or not _SCOPE_RE.match(s):
                raise PrincipalError(f"principal scope {raw!r} refused (explicit allowlist only)")
            if s not in p.scopes and s not in missing:
                missing.append(s)
        if not missing:
            return p
        p.scopes = tuple(dict.fromkeys((*p.scopes, *missing)))
        p.updated_at = time.time()
        self._save()
        return p

    def _set_status(self, principal_id: str, status: str) -> Principal:
        self._load()
        p = self._by_id.get(principal_id.strip())
        if p is None:
            raise PrincipalError(f"agent principal {principal_id!r} not found")
        now = time.time()
        if status == STATUS_SUSPENDED:
            if p.status == STATUS_REVOKED:
                raise PrincipalError(f"agent principal {p.principal_id!r} is revoked: terminal state")
            if p.status != STATUS_SUSPENDED:
                p.status = STATUS_SUSPENDED
                p.suspended_at = now
                p.updated_at = now
        elif status == STATUS_ACTIVE:
            if p.status == STATUS_REVOKED:
                raise PrincipalError(f"agent principal {p.principal_id!r} is revoked: cannot resume")
            if p.status != STATUS_ACTIVE:
                p.status = STATUS_ACTIVE
                p.suspended_at = None
                p.updated_at = now
        elif status == STATUS_REVOKED:
            if p.status != STATUS_REVOKED:
                p.status = STATUS_REVOKED
                p.revoked_at = now
                p.updated_at = now
        self._save()
        return p
