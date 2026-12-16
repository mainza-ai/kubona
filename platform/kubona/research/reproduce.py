"""Sandboxed artifact reproduction runner.

Verifies manifest hashes, then executes the recorded command in a constrained
container: no network, read-only workspace, cap-drop, memory/CPU/PID caps,
and a hard timeout. It returns the actual exit code and bounded output.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import os
import subprocess
import time
from pathlib import Path
from typing import Any


def verify_manifest(manifest: dict[str, Any], root: str | Path) -> dict[str, Any]:
    root = Path(root).resolve()
    if not root.is_dir():
        raise ValueError("root must be an existing directory")
    files: dict[str, str] = manifest.get("files") or {}
    if not files:
        raise ValueError("manifest has no files")
    missing, mismatched = [], []
    for rel, want in files.items():
        if not isinstance(rel, str) or not rel.strip() or "\x00" in rel:
            raise ValueError(f"invalid manifest file path: {rel!r}")
        rel_path = Path(rel)
        if rel_path.is_absolute() or ".." in rel_path.parts:
            raise ValueError(f"manifest file path escapes root: {rel!r}")
        candidate = root / rel_path
        if not candidate.exists() and not candidate.is_symlink():
            missing.append(rel)
            continue
        resolved = candidate.resolve()
        if not resolved.is_relative_to(root) or resolved == root:
            raise ValueError(f"manifest file symlink escapes root: {rel!r}")
        if not resolved.is_file():
            missing.append(rel)
            continue
        if hash_sha256_hex(resolved.read_bytes()) != want:
            mismatched.append(rel)
    return {"match": not missing and not mismatched, "missing": missing, "mismatched": mismatched}


def run_reproduction(
    manifest: dict[str, Any],
    root: str | Path,
    *,
    image: str,
    timeout: int = 600,
) -> dict[str, Any]:
    root = Path(root).resolve()
    if not root.is_dir():
        raise ValueError("root must be an existing directory")
    command = manifest.get("command") or []
    if not command:
        raise ValueError("manifest has no command")
    if not image or "@sha256:" not in image:
        raise ValueError("digest-pinned image (@sha256:...) is required")
    verified = verify_manifest(manifest, root)
    if not verified["match"]:
        return {**verified, "executed": False, "reason": "hash verification failed"}
    args = [
        "docker", "run", "--rm", "--network", "none", "--read-only",
        "--tmpfs", "/tmp:rw,noexec,nosuid,size=64m",
        "--memory", "1g", "--cpus", "1", "--pids-limit", "128",
        "--security-opt", "no-new-privileges", "--cap-drop", "ALL",
        "-v", f"{root}:/workspace:ro", "-w", "/workspace",
        image, *command,
    ]
    started = time.monotonic()
    proc = subprocess.run(args, capture_output=True, text=True, timeout=timeout)
    return {
        **verified,
        "executed": True,
        "exit_code": proc.returncode,
        "stdout": proc.stdout[-8000:],
        "stderr": proc.stderr[-8000:],
        "duration_ms": int((time.monotonic() - started) * 1000),
        "image": image,
        "sandboxed": True,
    }


def default_image() -> str:
    return os.environ.get("KUBONA_RESEARCH_REPRO_IMAGE", "").strip()
