"""Bridge to Kubona's compiled Rust ``bioalign-core`` binary with clean fallback.

Discovers the release or debug binary under ``platform/crates/bioalign-core/target/``
or ``KUBONA_BIOALIGN_BIN``. When unavailable (e.g. Python-only environment),
returns ``None`` so callers transparently execute the deterministic Python
fallback and label ``algorithm.engine`` honestly.
"""

from __future__ import annotations

import json
import os
import shutil
import subprocess
from pathlib import Path
from typing import Any


def find_bioalign_rust_binary() -> str | None:
    """Locate the compiled Rust or Blood ``bioalign-core`` executable, if present."""
    if os.environ.get("KUBONA_BIOALIGN_FORCE_PYTHON", "").strip().lower() in {"1", "true", "yes"}:
        return None
    engine = os.environ.get("KUBONA_CORE_ENGINE", "").strip().lower()
    if engine == "python":
        return None
    env_bin = os.environ.get("KUBONA_BIOALIGN_BIN", "").strip()
    if env_bin and os.path.isfile(env_bin) and os.access(env_bin, os.X_OK):
        return env_bin
    platform_dir = Path(__file__).resolve().parents[2]
    if engine == "blood":
        blood_cand = platform_dir / "blood" / "bin" / "kubona-bioalign-core"
        return str(blood_cand) if blood_cand.is_file() and os.access(blood_cand, os.X_OK) else None
    # Walk from platform/kubona/bioalign/rust_bridge.py -> platform/crates/bioalign-core/target/
    for profile in ("release", "debug"):
        cand = platform_dir / "crates" / "bioalign-core" / "target" / profile / "bioalign-core"
        if cand.is_file() and os.access(cand, os.X_OK):
            return str(cand)
    found = shutil.which("bioalign-core")
    return found


def call_rust_bioalign(subcommand: str, payload: dict[str, Any], timeout_s: float = 30.0) -> dict[str, Any] | None:
    """Invoke ``bioalign-core <subcommand>`` via JSON stdin/stdout, or return None."""
    binary = find_bioalign_rust_binary()
    if not binary:
        return None
    try:
        proc = subprocess.run(
            [binary, subcommand],
            input=json.dumps(payload, separators=(",", ":")),
            text=True,
            capture_output=True,
            timeout=timeout_s,
            check=False,
        )
    except (OSError, subprocess.TimeoutExpired):
        return None
    if proc.returncode != 0 or not proc.stdout.strip():
        return None
    try:
        data = json.loads(proc.stdout)
    except json.JSONDecodeError:
        return None
    return data if isinstance(data, dict) else None
