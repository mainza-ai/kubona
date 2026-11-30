#!/usr/bin/env python3
"""Two-stage Lean 4.36 comparator export verification (L4).

Stage 1 builds the challenge/solution modules and writes NDJSON exports. Stage 2
replays them in a read-only, no-network, capability-dropped container with the
trusted kernel. This script is the end-to-end convenience wrapper; the library
functions are the contract.

Example:
    scripts/comparator-export-verify.py \
      --lean-dir /tmp/lean436-proof \
      --challenge Challenge --solution Solution \
      --theorems demo_add \
      --image kubona-lean:4.36.0 --toolchain 4.36.0
"""

from __future__ import annotations

import argparse
import json
import subprocess
import sys
from pathlib import Path

from kubona.eval.comparator_eval import (
    ComparatorChallengeRegistry,
    LeanSandboxConfig,
    sandbox_export_build_cmd,
    sandbox_export_leanexport_cmd,
)

# The standard export closure used by the Lean 4.36 comparator test. Theorem
# names are appended. Keeping this list explicit avoids accidentally exporting
# the whole environment.
EXPORT_TARGETS = [
    "propext", "Quot.sound", "Classical.choice",
    "Quot", "Quot.mk", "Quot.lift", "Quot.ind",
    "Nat.add", "Nat.sub", "Nat.mul", "Nat.pow", "Nat.gcd", "Nat.div",
    "Nat.mod", "Nat.beq", "Nat.ble", "Nat.land", "Nat.lor", "Nat.xor",
    "Nat.shiftLeft", "Nat.shiftRight", "String.ofList", "Char.ofNat", "List",
    "eagerReduce", "Nat", "String", "String.mk", "Char", "optParam",
    "autoParam", "semiOutParam", "outParam",
]


def _run(cmd: list[str], *, timeout: int) -> subprocess.CompletedProcess:
    return subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--lean-dir", required=True, type=Path)
    parser.add_argument("--challenge", required=True)
    parser.add_argument("--solution", required=True)
    parser.add_argument("--theorems", required=True,
                        help="comma-separated theorem names")
    parser.add_argument("--image", default=LeanSandboxConfig.from_env().image)
    parser.add_argument("--toolchain",
                        default=LeanSandboxConfig.from_env().resolved_toolchain())
    parser.add_argument("--work-subdir", default="work")
    parser.add_argument("--config", default=None,
                        help="comparator JSON (default: ComparatorChallenges/<challenge>.json)")
    parser.add_argument("--timeout", type=int, default=1800)
    args = parser.parse_args(argv)

    cfg = LeanSandboxConfig(image=args.image, toolchain=args.toolchain)
    if not cfg.uses_lake_comparator():
        print("comparator-export-verify: requires the 4.35+ lake comparator rail",
              file=sys.stderr)
        return 2
    work_dir = args.lean_dir.resolve()
    work = work_dir / args.work_subdir
    work.mkdir(parents=True, exist_ok=True)

    build_cmd = sandbox_export_build_cmd(
        cfg, work_dir, [args.challenge, args.solution])
    proc = _run(build_cmd, timeout=args.timeout)
    if proc.returncode != 0:
        print(proc.stderr[-2000:] or proc.stdout[-2000:], file=sys.stderr)
        return 1

    targets = EXPORT_TARGETS + [t for t in args.theorems.split(",") if t]
    for module, name in ((args.challenge, "Challenge"), (args.solution, "Solution")):
        cmd = sandbox_export_leanexport_cmd(cfg, work_dir, module, targets)
        proc = _run(cmd, timeout=args.timeout)
        if proc.returncode != 0:
            print(proc.stderr[-2000:] or proc.stdout[-2000:], file=sys.stderr)
            return 1
        (work / f"{name}.export").write_text(proc.stdout, encoding="utf-8")

    config = (Path(args.config) if args.config else
              work_dir / "ComparatorChallenges" / f"{args.challenge}.json")
    # The registry discovers the challenge spec from the same directory.
    reg = ComparatorChallengeRegistry(work_dir / "ComparatorChallenges")
    result = reg.verify_lean4_export(
        args.challenge,
        work_dir=work_dir,
        challenge_export=work / "Challenge.export",
        solution_export=work / "Solution.export",
        sandbox=cfg,
        config_path=config,
    )
    print(json.dumps(result.to_dict(), indent=2, sort_keys=True))
    return 0 if result.ok else 1


if __name__ == "__main__":  # pragma: no cover - CLI
    raise SystemExit(main())
