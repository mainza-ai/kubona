"""Atomic mission store and single-owner lease."""

from __future__ import annotations

import json
import os
import re
import tempfile
import time
from pathlib import Path

from kubona.mission.models import Mission


def mission_root() -> Path:
    root = os.environ.get("KUBONA_MISSION_DIR", "").strip()
    if root:
        return Path(root)
    return Path.home() / ".kubona" / "missions"


class MissionStore:
    def __init__(self, root: str | Path | None = None):
        self.root = Path(root) if root else mission_root()
        self.root.mkdir(parents=True, exist_ok=True)

    def path(self, mission_id: str) -> Path:
        if not re.fullmatch(r"mis_[A-Za-z0-9_-]{1,64}", mission_id):
            raise ValueError(f"invalid mission id {mission_id!r}")
        return self.root / f"{mission_id}.json"

    def lease_path(self, mission_id: str) -> Path:
        self.path(mission_id)  # validates the id
        return self.root / f"{mission_id}.lease"

    def save(self, mission: Mission) -> None:
        mission.updated_at = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        payload = json.dumps(mission.to_dict(), indent=2, sort_keys=True)
        fd, tmp_name = tempfile.mkstemp(dir=str(self.root), prefix=f".{mission.mission_id}.", suffix=".tmp")
        try:
            with os.fdopen(fd, "w", encoding="utf-8") as fh:
                fh.write(payload)
                fh.flush()
                os.fsync(fh.fileno())
            os.replace(tmp_name, self.path(mission.mission_id))
        except Exception:
            try:
                os.unlink(tmp_name)
            except OSError:
                pass
            raise

    def load(self, mission_id: str) -> Mission:
        raw = json.loads(self.path(mission_id).read_text())
        return Mission.from_dict(raw)

    def list(self) -> list[Mission]:
        out = []
        for p in sorted(self.root.glob("*.json")):
            try:
                out.append(Mission.from_dict(json.loads(p.read_text())))
            except Exception:
                continue
        return out

    def acquire(self, mission_id: str, owner: str, ttl_seconds: int = 60) -> bool:
        """Atomically acquire a mission lease. Same-owner re-entry is refused (use renew)."""
        lease = self.lease_path(mission_id)
        now = time.time()
        payload = json.dumps({"owner": owner, "expires": now + ttl_seconds}).encode()
        for _ in range(2):
            try:
                fd = os.open(lease, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
                try:
                    os.write(fd, payload)
                finally:
                    os.close(fd)
                return True
            except FileExistsError:
                try:
                    cur = json.loads(lease.read_text())
                except Exception:
                    cur = {}
                if cur.get("expires", 0) > now:
                    return False
                lease.unlink(missing_ok=True)
        return False

    def renew(self, mission_id: str, owner: str, ttl_seconds: int = 60) -> bool:
        """Extend an active lease already held by owner."""
        lease = self.lease_path(mission_id)
        now = time.time()
        try:
            cur = json.loads(lease.read_text())
        except Exception:
            return False
        if cur.get("owner") != owner or cur.get("expires", 0) <= now:
            return False
        lease.write_text(json.dumps({"owner": owner, "expires": now + ttl_seconds}))
        return True

    def release(self, mission_id: str, owner: str) -> None:
        lease = self.lease_path(mission_id)
        try:
            cur = json.loads(lease.read_text())
        except Exception:
            return
        if cur.get("owner") == owner:
            lease.unlink(missing_ok=True)
