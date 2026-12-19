"""Content-addressed chemistry artifact store (bounded, tamper-evident).

Artifacts live under ``KUBONA_CHEMISTRY_ARTIFACT_DIR`` or the Kubona state root
(default ``~/.kubona/chemistry/artifacts``). Paths are derived only from a
SHA-256 hex digest; callers never supply a filesystem path. Reads verify the
content hash before returning bytes.
"""

from __future__ import annotations

import os
import re
import time
from pathlib import Path
from typing import Any

from .constants import CHEMISTRY_ERROR_CODES
from .problem import canonical_json_bytes, sha256_hex

MAX_ARTIFACT_BYTES = 4 * 1024 * 1024
_SHA_RE = re.compile(r"^[0-9a-f]{64}$")
_KIND_RE = re.compile(r"^[A-Za-z0-9_.-]{1,64}$")


class ArtifactError(RuntimeError):
    def __init__(self, code: str, message: str):
        if code not in CHEMISTRY_ERROR_CODES:
            raise ValueError(f"unknown artifact error code {code!r}")
        self.code = code
        self.message = message
        super().__init__(f"{code}: {message}")


def _default_root() -> Path:
    env = os.environ.get("KUBONA_CHEMISTRY_ARTIFACT_DIR", "").strip()
    if env:
        p = Path(env).expanduser()
    else:
        try:
            from kubona.config import state_path
            p = state_path("chemistry/artifacts")
        except Exception:
            p = Path.home() / ".kubona" / "chemistry" / "artifacts"
    p = p.resolve()
    if p == Path("/"):
        raise ArtifactError("invalid_problem", "chemistry artifact root must not be '/'")
    p.mkdir(parents=True, exist_ok=True, mode=0o700)
    return p


_TENANT_RE = re.compile(r"^[A-Za-z0-9_.-]{1,64}$")


def _tenant_root(base: Path, tenant_id: str) -> Path:
    if not isinstance(tenant_id, str) or not _TENANT_RE.match(tenant_id) or tenant_id in (".", ".."):
        raise ArtifactError("invalid_problem", f"invalid tenant id {tenant_id!r} for artifact namespace")
    root = (base / "tenants" / tenant_id).resolve()
    base_resolved = base.resolve()
    if root != base_resolved and base_resolved not in root.parents:
        raise ArtifactError("invalid_problem", "tenant artifact root escapes base directory")
    return root


class ArtifactStore:
    """Bounded content-addressed JSON/binary store.

    When ``tenant_id`` is supplied the store lives under
    ``base/tenants/<tenant_id>`` with the same content-address/quota rules;
    tenant ids are sanitized and path traversal is refused. ``root`` remains
    the base directory and can also be scoped by deployment env.
    """

    def __init__(self, root: str | Path | None = None, max_bytes: int = MAX_ARTIFACT_BYTES,
                 tenant_id: str | None = None):
        base = Path(root).expanduser().resolve() if root is not None else _default_root()
        if base == Path("/"):
            raise ArtifactError("invalid_problem", "chemistry artifact root must not be '/'")
        self.base_root = base
        self.tenant_id = str(tenant_id) if tenant_id is not None else None
        self.root = _tenant_root(base, self.tenant_id) if self.tenant_id is not None else base
        if self.root == Path("/"):
            raise ArtifactError("invalid_problem", "chemistry artifact root must not be '/'")
        self.root.mkdir(parents=True, exist_ok=True, mode=0o700)
        self.max_bytes = int(max_bytes)

    def _path(self, sha: str) -> Path:
        if not isinstance(sha, str) or not _SHA_RE.match(sha):
            raise ArtifactError("invalid_problem", f"artifact digest must be 64 lowercase hex chars, got {sha!r}")
        return self.root / sha[:2] / sha

    def put_bytes(self, data: bytes, kind: str = "binary", media_type: str = "application/octet-stream") -> dict[str, Any]:
        if not isinstance(kind, str) or not _KIND_RE.match(kind):
            raise ArtifactError("invalid_problem", f"artifact kind {kind!r} must match [A-Za-z0-9_.-]{{1,64}}")
        if not isinstance(data, (bytes, bytearray)):
            raise ArtifactError("invalid_problem", "artifact data must be bytes")
        raw = bytes(data)
        if len(raw) > self.max_bytes:
            raise ArtifactError(
                "invalid_problem",
                f"artifact is {len(raw)} bytes; cap is {self.max_bytes} bytes",
            )
        sha = sha256_hex(raw)
        path = self._path(sha)
        if path.exists():
            existing = path.read_bytes()
            if sha256_hex(existing) != sha:
                raise ArtifactError("artifact_corrupt", f"existing artifact {sha[:12]} failed integrity check")
        else:
            path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            tmp = path.with_name(path.name + f".tmp.{os.getpid()}")
            with open(tmp, "wb") as f:
                f.write(raw)
                f.flush()
                os.fsync(f.fileno())
            os.replace(tmp, path)
        return {
            "sha256": sha,
            "kind": str(kind),
            "size_bytes": len(raw),
            "media_type": str(media_type),
        }

    def put_json(self, value: Any, kind: str = "json") -> dict[str, Any]:
        try:
            raw = canonical_json_bytes(value)
        except (TypeError, ValueError) as exc:
            raise ArtifactError("invalid_problem", f"artifact is not canonical JSON: {exc}") from exc
        return self.put_bytes(raw, kind=kind, media_type="application/json")

    def get_bytes(self, sha: str) -> bytes:
        path = self._path(sha)
        if not path.exists():
            raise ArtifactError("artifact_missing", f"artifact {sha} not found")
        raw = path.read_bytes()
        if len(raw) > self.max_bytes:
            raise ArtifactError("artifact_corrupt", f"artifact {sha} exceeds cap {self.max_bytes}")
        if sha256_hex(raw) != sha:
            raise ArtifactError("artifact_corrupt", f"artifact {sha} failed content hash verification")
        return raw

    def get_json(self, sha: str) -> Any:
        import json
        try:
            return json.loads(self.get_bytes(sha).decode("utf-8"))
        except ArtifactError:
            raise
        except Exception as exc:
            raise ArtifactError("artifact_corrupt", f"artifact {sha} is not valid JSON: {exc}") from exc

    def collect_garbage(
        self,
        referenced_shas: Any,
        *,
        dry_run: bool = True,
        max_age_seconds: float = 0.0,
        max_delete_bytes: int | None = None,
        now: float | None = None,
    ) -> dict[str, Any]:
        """Delete unreferenced artifact blobs older than ``max_age_seconds``.

        ``referenced_shas`` must be supplied explicitly (a set/list of hex
        digests) so GC can never guess from a partial manifest and break a
        referenced result. Symlinks/directories under digest paths are
        ignored, digests are validated, and the operation is bounded. Dry-run
        is the default; callers opt in to deletion explicitly.
        """
        if not isinstance(referenced_shas, (set, frozenset, list, tuple)):
            raise ArtifactError("invalid_problem", "collect_garbage requires an explicit referenced_shas set/list")
        refs: set[str] = set()
        for raw in referenced_shas:
            sha = str(raw).strip().lower()
            if not _SHA_RE.match(sha):
                raise ArtifactError("invalid_problem", f"invalid referenced artifact digest {raw!r}")
            refs.add(sha)
        if not isinstance(max_age_seconds, (int, float)) or isinstance(max_age_seconds, bool) \
                or not (0.0 <= float(max_age_seconds) <= 10 * 365 * 86400):
            raise ArtifactError("invalid_problem", "max_age_seconds must be in [0, 315360000]")
        if max_delete_bytes is not None and (isinstance(max_delete_bytes, bool) or not isinstance(max_delete_bytes, int)
                                             or max_delete_bytes < 0):
            raise ArtifactError("invalid_problem", "max_delete_bytes must be non-negative int or omitted")
        ts = float(now) if now is not None else time.time()
        candidates: list[dict[str, Any]] = []
        removed: list[dict[str, Any]] = []
        skipped_referenced = 0
        skipped_recent = 0
        skipped_symlink = 0
        skipped_invalid = 0
        total_deleted = 0
        if not self.root.exists():
            return {"ok": True, "dry_run": bool(dry_run), "deleted": [], "candidates": [],
                    "deleted_count": 0, "deleted_bytes": 0, "skipped": {"referenced": 0, "recent": 0, "symlink": 0, "invalid": 0}}
        # Only two-hex subdirectories of valid digest files are in scope.
        for prefix_dir in sorted(self.root.iterdir()):
            if not prefix_dir.is_dir() or prefix_dir.is_symlink():
                continue
            prefix = prefix_dir.name
            if not re.match(r"^[0-9a-f]{2}$", prefix):
                continue
            for entry in sorted(prefix_dir.iterdir()):
                name = entry.name
                if name.endswith(".tmp") or ".tmp." in name:
                    continue
                if not _SHA_RE.match(name) or not name.startswith(prefix):
                    skipped_invalid += 1
                    continue
                if entry.is_symlink() or not entry.is_file():
                    skipped_symlink += 1
                    continue
                if name in refs:
                    skipped_referenced += 1
                    continue
                try:
                    st = entry.stat()
                    size = int(st.st_size)
                    age = max(0.0, ts - float(st.st_mtime))
                except OSError:
                    skipped_invalid += 1
                    continue
                if size > self.max_bytes:
                    skipped_invalid += 1
                    continue
                if age < float(max_age_seconds):
                    skipped_recent += 1
                    continue
                item = {"sha256": name, "size_bytes": size, "age_seconds": round(age, 3)}
                candidates.append(item)
                if dry_run:
                    continue
                if max_delete_bytes is not None and total_deleted + size > max_delete_bytes:
                    continue
                try:
                    entry.unlink()
                except OSError:
                    skipped_invalid += 1
                    continue
                total_deleted += size
                removed.append(item)
        return {
            "ok": True,
            "dry_run": bool(dry_run),
            "deleted": removed,
            "candidates": candidates,
            "deleted_count": len(removed),
            "deleted_bytes": total_deleted,
            "candidate_count": len(candidates),
            "candidate_bytes": sum(int(x["size_bytes"]) for x in candidates),
            "skipped": {"referenced": skipped_referenced, "recent": skipped_recent,
                        "symlink": skipped_symlink, "invalid": skipped_invalid},
            "max_age_seconds": float(max_age_seconds),
            "max_delete_bytes": max_delete_bytes,
            "scope_root": str(self.root),
            "tenant_id": self.tenant_id,
        }

    def verify_manifest(self, manifest: Any) -> None:
        if manifest is None:
            return
        if not isinstance(manifest, list):
            raise ArtifactError("invalid_problem", "artifact manifest must be a list")
        for entry in manifest:
            if not isinstance(entry, dict) or not isinstance(entry.get("sha256"), str):
                raise ArtifactError("invalid_problem", "artifact manifest entry missing sha256")
            raw = self.get_bytes(entry["sha256"])
            expected_size = entry.get("size_bytes")
            if expected_size is not None and int(expected_size) != len(raw):
                raise ArtifactError("artifact_corrupt", f"artifact {entry['sha256'][:12]} size mismatch")


def normalize_manifest(entries: list[dict[str, Any]] | None) -> tuple[list[dict[str, Any]], str]:
    """Return sorted/deduplicated manifest entries and its canonical SHA-256."""
    clean_by_key: dict[tuple[str, str], dict[str, Any]] = {}
    for entry in entries or []:
        if not isinstance(entry, dict):
            raise ArtifactError("invalid_problem", "artifact manifest entry must be an object")
        sha = str(entry.get("sha256") or "").strip().lower()
        if not _SHA_RE.match(sha):
            raise ArtifactError("invalid_problem", f"artifact manifest entry has invalid sha256 {sha!r}")
        item = {
            "sha256": sha,
            "kind": str(entry.get("kind") or "binary"),
            "size_bytes": int(entry.get("size_bytes") or 0),
        }
        if entry.get("media_type"):
            item["media_type"] = str(entry["media_type"])
        clean_by_key[(item["kind"], sha)] = item
    clean = sorted(clean_by_key.values(), key=lambda e: (e["kind"], e["sha256"]))
    digest = sha256_hex(canonical_json_bytes(clean))
    return clean, digest


__all__ = [
    "ArtifactError",
    "ArtifactStore",
    "MAX_ARTIFACT_BYTES",
    "normalize_manifest",
]
