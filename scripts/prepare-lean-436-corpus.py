#!/usr/bin/env python3
"""Materialize the Lean 4.36 challenge-corpus overlay (L2).

The 405 `ComparatorChallenges/*.lean` files live in the `openai/math` submodule
at the 4.34.1 pin. This script copies their statements (and comparator JSON) into
a work directory with the committed 4.36 `lean-toolchain` and
`lakefile.toml` (Mathlib `fc4f59e...`). It does **not** copy the 11 GB OAI
library or the `OAI.*` solution modules.

Example:
    scripts/prepare-lean-436-corpus.py --out /tmp/kubona-lean436-corpus

Then:
    cd /tmp/kubona-lean436-corpus
    lake update
    lake exe cache get
    lake env lean ComparatorChallenges/Heisenberg.lean
"""

from __future__ import annotations

import argparse
import hashlib
import json
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
DEFAULT_SOURCE = ROOT / "submodules" / "math" / "lean" / "ComparatorChallenges"
DEFAULT_OVERLAY = ROOT / "platform" / "lean436"
DEFAULT_OUT = Path("/tmp/kubona-lean436-corpus")


def _sha256(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def prepare(source: Path, overlay: Path, out: Path, *, force: bool) -> dict:
    if not source.is_dir():
        raise SystemExit(f"prepare-lean-436-corpus: source not found: {source}")
    if not overlay.is_dir():
        raise SystemExit(f"prepare-lean-436-corpus: overlay not found: {overlay}")

    lean_files = sorted(source.glob("*.lean"))
    json_files = sorted(source.glob("*.json"))
    if not lean_files:
        raise SystemExit(f"prepare-lean-436-corpus: no *.lean under {source}")

    if out.exists() and any(out.iterdir()):
        if not force:
            raise SystemExit(
                f"prepare-lean-436-corpus: {out} is not empty; pass --force to replace")
        shutil.rmtree(out)
    out.mkdir(parents=True, exist_ok=True)

    for name in ("lean-toolchain", "lakefile.toml", "README.md"):
        src = overlay / name
        if not src.is_file():
            raise SystemExit(f"prepare-lean-436-corpus: missing overlay file {src}")
        shutil.copy2(src, out / name)

    challenges = out / "ComparatorChallenges"
    challenges.mkdir(exist_ok=True)
    for path in lean_files + json_files:
        shutil.copy2(path, challenges / path.name)

    applied: list[str] = []
    patches_dir = overlay / "patches"
    if patches_dir.is_dir():
        for patch_file in sorted(patches_dir.glob("*.patch")):
            proc = subprocess.run(
                ["patch", "-p1", "-d", str(out), "-i", str(patch_file)],
                capture_output=True, text=True,
            )
            if proc.returncode != 0:
                raise SystemExit(
                    f"prepare-lean-436-corpus: patch {patch_file.name} failed:\n"
                    f"{proc.stdout}{proc.stderr}")
            applied.append(patch_file.name)

    files: dict[str, str] = {}
    for path in lean_files + json_files:
        target = challenges / path.name
        files[f"ComparatorChallenges/{path.name}"] = _sha256(target)

    manifest = {
        "kind": "kubona_lean436_corpus_overlay",
        "source": str(source),
        "lean_toolchain": (overlay / "lean-toolchain").read_text(
            encoding="utf-8").strip(),
        "mathlib_rev": "fc4f59e577feb1a4956671bc04ac18aaaf8cd842",
        "lean_files": len(lean_files),
        "json_files": len(json_files),
        "patches": applied,
        "files": files,
    }
    (out / "manifest.json").write_text(
        json.dumps(manifest, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    return manifest


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, default=DEFAULT_SOURCE)
    parser.add_argument("--overlay", type=Path, default=DEFAULT_OVERLAY)
    parser.add_argument("--out", type=Path, default=DEFAULT_OUT)
    parser.add_argument("--force", action="store_true",
                        help="replace a non-empty output directory")
    args = parser.parse_args(argv)
    try:
        manifest = prepare(args.source, args.overlay, args.out, force=args.force)
    except SystemExit as exc:
        print(exc, file=sys.stderr)
        return 2
    print(
        f"prepare-lean-436-corpus: {manifest['lean_files']} challenge files "
        f"+ {manifest['json_files']} configs -> {args.out}")
    print(f"prepare-lean-436-corpus: toolchain {manifest['lean_toolchain']}, "
          f"mathlib {manifest['mathlib_rev']}")
    return 0


if __name__ == "__main__":  # pragma: no cover - CLI
    raise SystemExit(main())
