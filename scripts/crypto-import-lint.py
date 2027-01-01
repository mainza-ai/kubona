#!/usr/bin/env python3
"""Crypto-agility import lint (PQC policy P0).

Application code must call cryptographic primitives through the language
facade (`pkg/crypto`, `kubona.crypto`, `src/lib/crypto`) instead of importing
primitive packages directly. Existing direct imports are pinned in
`scripts/crypto-import-baseline.json`; a new file importing a primitive fails
closed. The baseline may shrink but never silently gain a path.
"""
from __future__ import annotations

import ast
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BASELINE = ROOT / "scripts/crypto-import-baseline.json"

GO_ALLOWED = (
    "crypto/aes", "crypto/cipher", "crypto/ed25519", "crypto/ecdsa",
    "crypto/rsa", "crypto/hmac", "crypto/sha256", "crypto/sha512",
    "crypto/mlkem", "crypto/mldsa", "crypto/hkdf", "golang.org/x/crypto/",
)
GO_PRIMITIVE_RE = re.compile(r'"(crypto/(?:aes|cipher|ed25519|ecdsa|rsa|hmac|sha256|sha512|mlkem|mldsa|hkdf)|golang\.org/x/crypto/[^"]+)"')
PY_PRIMITIVE_ROOTS = {"cryptography", "nacl", "hmac", "hashlib", "secrets"}
TS_PRIMITIVE_RE = re.compile(r'''(?:from\s+|require\()\s*['"](@noble/[^'"]+|node:crypto|crypto)['"]''')
BLOOD_FORBIDDEN_RULES = (
    ("blood:tls.Unaudited", re.compile(r"\btls\.Unaudited\b")),
    ("blood:signed_cookie", re.compile(r"\b(?:SignedCookie|signed_cookie)\b")),
    ("blood:raw_pqc_ffi", re.compile(r"\bkubona_pqc_(?:x25519|hkdf|aes256|mlkem|mldsa|ed25519|tls13|chmod)")),
)
FACADE_PREFIXES = (
    "platform/core/pkg/crypto/",
    "platform/kubona/crypto/",
    "platform/console/src/lib/crypto/",
    "platform/blood/kubona-crypto/",
)


def tracked_files() -> list[Path]:
    try:
        out = subprocess.check_output(
            ["git", "-C", str(ROOT), "ls-files", "platform/core", "platform/kubona", "platform/console/src", "platform/blood"],
            text=True,
        )
        return [ROOT / line for line in out.splitlines() if line]
    except Exception:
        files: list[Path] = []
        for base in ("platform/core", "platform/kubona", "platform/console/src", "platform/blood"):
            for p in (ROOT / base).rglob("*"):
                if p.is_file() and not any(part in ("node_modules", ".venv", "target", "dist", ".next") for part in p.parts):
                    files.append(p)
        return files


def scan() -> dict[str, set[str]]:
    hits: dict[str, set[str]] = {}
    for path in tracked_files():
        rel = str(path.relative_to(ROOT))
        if any(rel.startswith(prefix) for prefix in FACADE_PREFIXES):
            continue
        try:
            text = path.read_text(errors="ignore")
        except OSError:
            continue
        if path.suffix == ".go":
            for m in GO_PRIMITIVE_RE.finditer(text):
                hits.setdefault("go:" + m.group(1), set()).add(rel)
        elif path.suffix == ".py":
            try:
                tree = ast.parse(text)
            except SyntaxError:
                continue
            for node in ast.walk(tree):
                mods: list[str] = []
                if isinstance(node, ast.Import):
                    mods = [a.name for a in node.names]
                elif isinstance(node, ast.ImportFrom) and node.module:
                    mods = [node.module]
                for mod in mods:
                    root = mod.split(".")[0]
                    if root in PY_PRIMITIVE_ROOTS:
                        hits.setdefault("py:" + root, set()).add(rel)
        elif path.suffix in (".ts", ".tsx", ".js", ".mjs"):
            for m in TS_PRIMITIVE_RE.finditer(text):
                hits.setdefault("ts:" + m.group(1), set()).add(rel)
        elif path.suffix == ".blood":
            for rule, rx in BLOOD_FORBIDDEN_RULES:
                if rx.search(text):
                    hits.setdefault(rule, set()).add(rel)
    return hits


def main() -> int:
    write = "--write" in sys.argv
    hits = scan()
    if write:
        baseline = {rule: sorted(paths) for rule, paths in sorted(hits.items())}
        BASELINE.write_text(json.dumps(baseline, indent=2, sort_keys=True) + "\n")
        total = sum(len(v) for v in hits.values())
        print(f"crypto-import-lint: wrote baseline ({len(hits)} rules, {total} file/rule pairs)")
        return 0
    if not BASELINE.exists():
        print("crypto-import-lint: baseline missing; run --write after review", file=sys.stderr)
        return 2
    baseline = json.loads(BASELINE.read_text())
    violations: list[str] = []
    for rule, paths in sorted(hits.items()):
        allowed = set(baseline.get(rule, []))
        for path in sorted(paths - allowed):
            violations.append(f"{path}: forbidden direct primitive import `{rule}`")
    for v in violations:
        print("crypto-import-lint: " + v, file=sys.stderr)
    if violations:
        print(f"crypto-import-lint: {len(violations)} new violation(s)", file=sys.stderr)
        return 1
    total = sum(len(v) for v in hits.values())
    print(f"crypto-import-lint: OK ({len(hits)} rules, {total} baselined file/rule pairs, 0 new)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
