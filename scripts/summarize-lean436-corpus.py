#!/usr/bin/env python3
"""Summarize the Lean 4.36 405-challenge statement run (L3).

Input is the `corpus-results.txt` written by the run:
    PASS ComparatorChallenges/Foo.lean
    FAIL ComparatorChallenges/Bar.lean rc=1
    ComparatorChallenges/Bar.lean:12:3: error: ...
"""

from __future__ import annotations

import argparse
import re
from collections import Counter
from pathlib import Path


def parse(text: str) -> tuple[list[str], list[dict]]:
    passed: list[str] = []
    failures: list[dict] = []
    current: dict | None = None
    for line in text.splitlines():
        if line.startswith("PASS "):
            passed.append(line[5:].strip())
            current = None
        elif line.startswith("FAIL "):
            match = re.match(r"FAIL (\S+) rc=(\d+)", line)
            if match:
                current = {"file": match.group(1), "rc": int(match.group(2)),
                           "errors": []}
                failures.append(current)
        elif current is not None and line.strip():
            low = line.lower()
            if "error" in low or "warning:" in low:
                current["errors"].append(line.strip())
    for failure in failures:
        failure["category"] = classify(failure["errors"])
    return passed, failures


def classify(errors: list[str]) -> str:
    text = " ".join(errors).lower()
    if "heartbeat" in text or "timeout" in text or "timed out" in text:
        return "heartbeat/timeout"
    if "synthinstance" in text or "typeclass" in text or "instance problem" in text:
        return "Mathlib instance/typeclass"
    if "unknownidentifier" in text or "unknown constant" in text or "unknown identifier" in text:
        return "Mathlib API removed/renamed"
    if "fun_prop" in text or "ring failed" in text or "linear_combination" in text:
        return "tactic capability/behavior"
    if "type mismatch" in text or "failed to synthesize" in text or "failed to elaborate" in text:
        return "Mathlib API/elaboration"
    if "fields missing" in text or "structure" in text:
        return "structure/API drift"
    if "failed to open file" in text or "does not exist" in text:
        return "missing cache/toolchain"
    if "unsolved goals" in text:
        return "elaboration goal"
    return "other"


def render(passed: list[str], failures: list[dict], *, total: int) -> str:
    categories = Counter(f["category"] for f in failures)
    lines = [
        "# Lean 4.36 corpus statement run (L3)",
        "",
        f"- Challenge statements: **{total}** (configured run: {len(passed) + len(failures)})",
        f"- Passed: **{len(passed)}**",
        f"- Failed: **{len(failures)}**",
        "- Scope: statement elaboration on Lean 4.36.0 + Mathlib "
        "`fc4f59e577feb1a4956671bc04ac18aaaf8cd842`; this is **not** a run of "
        "the `OAI.*` solution proofs.",
        "",
        "## Failure categories",
        "",
    ]
    if categories:
        lines += ["| Category | Count |", "|---|---|"]
        for category, count in categories.most_common():
            lines.append(f"| {category} | {count} |")
    else:
        lines.append("None.")
    lines += ["", "## Failures", ""]
    if failures:
        lines += ["| Challenge | rc | Category | First error |", "|---|---|---|---|"]
        for failure in failures:
            first = failure["errors"][0] if failure["errors"] else ""
            first = first.replace("|", "\\|")
            lines.append(
                f"| `{Path(failure['file']).stem}` | {failure['rc']} | "
                f"{failure['category']} | {first[:180]} |")
    else:
        lines.append("None.")
    lines.append("")
    return "\n".join(lines)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--results", type=Path, required=True)
    parser.add_argument("--out", type=Path)
    parser.add_argument("--total", type=int, default=405)
    args = parser.parse_args(argv)
    passed, failures = parse(args.results.read_text(encoding="utf-8"))
    markdown = render(passed, failures, total=args.total)
    if args.out:
        args.out.write_text(markdown, encoding="utf-8")
        print(f"wrote {args.out}")
    else:
        print(markdown)
    return 0


if __name__ == "__main__":  # pragma: no cover - CLI
    raise SystemExit(main())
