"""Lean/Mathlib/openai-math release-sync and drift check (L8).

Local checks are network-free and suitable for CI. `--upstream` additionally
queries the GitHub release/commit APIs to detect a newer Lean or a moved
`openai/math` HEAD. The check never edits pins; it reports and exits nonzero.
"""

from __future__ import annotations

import argparse
import json
import re
import subprocess
import urllib.request
from dataclasses import dataclass
from pathlib import Path
from typing import Callable, Optional

from kubona.egress import require_egress_allowed

LEAN_RELEASE_URL = "https://api.github.com/repos/leanprover/lean4/releases/latest"
OPENAI_MATH_HEAD_URL = "https://api.github.com/repos/openai/math/commits/main"
_SHA40 = re.compile(r"^[0-9a-f]{40}$")
_SHA256 = re.compile(r"^[0-9a-f]{64}$")


@dataclass(frozen=True)
class LeanPins:
    contracts_toolchain: str
    submodule_toolchain: Optional[str]
    docker_version: str
    docker_amd64_sha: str
    docker_arm64_sha: str
    docker436_version: Optional[str]
    docker436_amd64_sha: Optional[str] = None
    docker436_arm64_sha: Optional[str] = None
    overlay_toolchain: Optional[str] = None
    mathlib_rev: Optional[str] = None
    submodule_commit: Optional[str] = None
    gitmodules_url: Optional[str] = None


def _read(path: Path) -> Optional[str]:
    return path.read_text(encoding="utf-8").strip() if path.is_file() else None


def _toolchain_version(text: Optional[str]) -> Optional[str]:
    if not text:
        return None
    match = re.fullmatch(r"leanprover/lean4:v(.+)", text.strip())
    return match.group(1) if match else None


def _docker_arg(text: Optional[str], name: str) -> Optional[str]:
    if not text:
        return None
    match = re.search(rf"^ARG {re.escape(name)}=(\S+)$", text, re.MULTILINE)
    return match.group(1) if match else None


def _submodule_commit(root: Path) -> Optional[str]:
    try:
        proc = subprocess.run(
            ["git", "submodule", "status", "submodules/math"],
            cwd=str(root), capture_output=True, text=True, timeout=15,
        )
    except (FileNotFoundError, subprocess.TimeoutExpired, OSError):
        return None
    if proc.returncode != 0:
        return None
    line = proc.stdout.strip().splitlines()[0] if proc.stdout.strip() else ""
    match = re.match(r"\s*([0-9a-f]{40})\s+submodules/math", line)
    return match.group(1) if match else None


def _gitmodules_url(root: Path) -> Optional[str]:
    text = _read(root / ".gitmodules")
    if not text:
        return None
    match = re.search(
        r'\[submodule "submodules/math"\]\s*path = submodules/math\s*url = (\S+)',
        text,
    )
    return match.group(1) if match else None


def read_pins(root: Path) -> LeanPins:
    docker = _read(root / "platform" / "docker" / "Dockerfile.lean")
    docker436 = _read(root / "platform" / "docker" / "Dockerfile.lean436")
    overlay = _read(root / "platform" / "lean436" / "lean-toolchain")
    lakefile = _read(root / "platform" / "lean436" / "lakefile.toml")
    mathlib = None
    if lakefile:
        match = re.search(r'rev = "([0-9a-f]{40})"', lakefile)
        mathlib = match.group(1) if match else None
    return LeanPins(
        contracts_toolchain=_read(root / "platform" / "contracts" / "lean-toolchain") or "",
        submodule_toolchain=_read(root / "submodules" / "math" / "lean" / "lean-toolchain"),
        docker_version=_docker_arg(docker, "LEAN_VERSION") or "",
        docker_amd64_sha=_docker_arg(docker, "LEAN_LINUX_AMD64_SHA256") or "",
        docker_arm64_sha=_docker_arg(docker, "LEAN_LINUX_ARM64_SHA256") or "",
        docker436_version=_docker_arg(docker436, "LEAN_VERSION"),
        docker436_amd64_sha=_docker_arg(docker436, "LEAN_LINUX_AMD64_SHA256"),
        docker436_arm64_sha=_docker_arg(docker436, "LEAN_LINUX_ARM64_SHA256"),
        overlay_toolchain=_toolchain_version(overlay),
        mathlib_rev=mathlib,
        submodule_commit=_submodule_commit(root),
        gitmodules_url=_gitmodules_url(root),
    )


def local_issues(pins: LeanPins) -> list[str]:
    issues: list[str] = []
    version = _toolchain_version(pins.contracts_toolchain)
    if not version:
        issues.append("platform/contracts/lean-toolchain is missing or malformed")
        return issues
    if pins.submodule_toolchain and _toolchain_version(pins.submodule_toolchain) != version:
        issues.append(
            "math submodule lean-toolchain "
            f"({pins.submodule_toolchain}) != contracts ({pins.contracts_toolchain})")
    if pins.docker_version != version:
        issues.append(
            f"Dockerfile.lean ARG LEAN_VERSION={pins.docker_version or '<missing>'} "
            f"!= contracts {version}")
    for name, digest in (
        ("amd64", pins.docker_amd64_sha), ("arm64", pins.docker_arm64_sha)):
        if not _SHA256.fullmatch(digest or ""):
            issues.append(f"Dockerfile.lean {name} SHA-256 is malformed")
    if pins.gitmodules_url and pins.gitmodules_url.rstrip("/") != "https://github.com/openai/math":
        issues.append(f"submodules/math URL is {pins.gitmodules_url}, expected openai/math")
    if pins.submodule_commit and not _SHA40.fullmatch(pins.submodule_commit):
        issues.append("submodules/math commit is not a 40-hex SHA")

    if pins.docker436_version:
        if pins.docker436_version != "4.36.0":
            issues.append(
                f"Dockerfile.lean436 ARG LEAN_VERSION={pins.docker436_version}, expected 4.36.0")
        for name, digest in (
            ("amd64", pins.docker436_amd64_sha),
            ("arm64", pins.docker436_arm64_sha),
        ):
            if not _SHA256.fullmatch(digest or ""):
                issues.append(f"Dockerfile.lean436 {name} SHA-256 is malformed")
        if pins.overlay_toolchain != "4.36.0":
            issues.append(
                "platform/lean436/lean-toolchain "
                f"({pins.overlay_toolchain or '<missing>'}) != 4.36.0")
        if not _SHA40.fullmatch(pins.mathlib_rev or ""):
            issues.append("platform/lean436/lakefile.toml Mathlib rev is missing/malformed")
    return issues


def fetch_json(url: str, timeout: float = 15.0) -> dict:
    url = require_egress_allowed(url)
    request = urllib.request.Request(
        url, headers={"Accept": "application/vnd.github+json",
                      "User-Agent": "kubona-lean-release-check"})
    with urllib.request.urlopen(request, timeout=timeout) as response:
        return json.loads(response.read().decode("utf-8"))


def upstream_issues(
    pins: LeanPins,
    fetch: Optional[Callable[[str], dict]] = None,
) -> list[str]:
    fetch = fetch or fetch_json
    issues: list[str] = []
    version = _toolchain_version(pins.contracts_toolchain)
    try:
        latest = fetch(LEAN_RELEASE_URL)
    except Exception as exc:  # noqa: BLE001 - report, never fake a green check
        issues.append(f"Lean upstream check failed: {exc}")
        latest = {}
    tag = str(latest.get("tag_name", "")).lstrip("v")
    if version and tag and tag != version:
        issues.append(f"Lean upstream latest is v{tag}; pinned v{version}")
    try:
        head = fetch(OPENAI_MATH_HEAD_URL)
    except Exception as exc:  # noqa: BLE001
        issues.append(f"openai/math upstream check failed: {exc}")
        head = {}
    sha = str(head.get("sha", ""))
    if pins.submodule_commit and sha and sha != pins.submodule_commit:
        issues.append(
            f"openai/math upstream HEAD {sha[:12]}; submodule pinned "
            f"{pins.submodule_commit[:12]}")
    return issues


def main(argv: Optional[list[str]] = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path,
                        default=Path(__file__).resolve().parents[3])
    parser.add_argument("--upstream", action="store_true",
                        help="query GitHub for the latest Lean and openai/math HEAD")
    parser.add_argument("--json", action="store_true")
    args = parser.parse_args(argv)

    pins = read_pins(args.root)
    issues = local_issues(pins)
    if args.upstream:
        issues += upstream_issues(pins)
    result = {
        "pins": {
            "contracts": _toolchain_version(pins.contracts_toolchain),
            "docker": pins.docker_version,
            "docker436": pins.docker436_version,
            "overlay": pins.overlay_toolchain,
            "mathlib": pins.mathlib_rev,
            "submodule": pins.submodule_commit,
        },
        "issues": issues,
        "ok": not issues,
    }
    if args.json:
        print(json.dumps(result, indent=2, sort_keys=True))
    else:
        print(f"lean-release-check: contracts={result['pins']['contracts']} "
              f"docker={result['pins']['docker']} "
              f"docker436={result['pins']['docker436']} "
              f"submodule={result['pins']['submodule']}")
        if issues:
            for issue in issues:
                print(f"  DRIFT: {issue}")
        else:
            print("  no drift")
    return 0 if not issues else 1


if __name__ == "__main__":  # pragma: no cover - CLI
    raise SystemExit(main())
