"""Content-addressed chemistry artifact store (bounded, tamper-evident).

Artifacts live under ``KUBONA_CHEMISTRY_ARTIFACT_DIR`` or the Kubona state root
(default ``~/.kubona/chemistry/artifacts``). Paths are derived only from a
SHA-256 hex digest; callers never supply a filesystem path. Reads verify the
content hash before returning bytes.
"""

from __future__ import annotations

import os
import re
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


class ArtifactStore:
    """Bounded content-addressed JSON/binary store."""

    def __init__(self, root: str | Path | None = None, max_bytes: int = MAX_ARTIFACT_BYTES):
        self.root = Path(root).expanduser().resolve() if root is not None else _default_root()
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
