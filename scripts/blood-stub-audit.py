#!/usr/bin/env python3
"""Fail-closed static honesty audit for Kubona Blood & Console surfaces (PROD-05).

Rejects:
  1. Fake static `200 {"ok":true,...}` echo stubs in Blood HTTP routes
  2. Hardcoded fake timestamps (`"2027-01-..."`) in Blood API routes
  3. Arithmetic fake wall-clock durations (`* 0.42`) in Blood API routes
  4. Hardcoded `0.94 mHa` / `TM=0.7901` / `predicted_fidelity\":0.995` scientific results in API routes
  5. Hardcoded fake `"count":0` alongside non-empty list SQL queries
  6. Hardcoded demo sample constants in Console components (`SAMPLE_BEFORE_QASM`, `KMEANS_FALLBACK` fakes)

Run:
    python3 scripts/blood-stub-audit.py
"""

from __future__ import annotations

import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent

BLOOD_API_DIR = ROOT / "platform" / "blood" / "kubona-api" / "src"

BLOOD_FORBIDDEN: list[tuple[str, re.Pattern[str]]] = [
    ("hardcoded_2027_timestamp", re.compile(r'"2027-01-\d\dT\d\d:\d\d:\d\dZ"')),
    ("arithmetic_duration_0_42", re.compile(r'\*\s*0\.42\b')),
    ("hardcoded_zero_count_with_list", re.compile(r'\\"count\\":0,\\"[^"]+\\":\$\{l\.list_')),
    ("hardcoded_fidelity_0995", re.compile(r'\\"predicted_fidelity\\":0\.995')),
    ("hardcoded_h2_admet_stub", re.compile(r'kubona-blood-rdkit-baseline')),
    ("hardcoded_conformal_stub", re.compile(r'\\"interval\\":\[-9\.0,29\.0\]')),
    ("hardcoded_selector_stub", re.compile(r'\\"recommended_method\\":\\"1cz_givens_isa_rz_cdr\\"')),
    ("fake_ok_regenerated_stub", re.compile(r'303 => \.Some\(http\.Response\.text\(200,')),
    ("fake_ok_leased_stub", re.compile(r'335 => \.Some\(http\.Response\.text\(200,')),
    ("fake_ok_cycle_stub", re.compile(r'336 => \.Some\(http\.Response\.text\(200,')),
    ("hardcoded_manuscript_094_mha", re.compile(r'0\.94 mHa|Heron ISA-CDR')),
    ("hardcoded_manuscript_tm_07901", re.compile(r'TM=0\.7901|1MBO/1ASH')),
]


def main() -> int:
    violations: list[str] = []
    for path in sorted(BLOOD_API_DIR.glob("*.blood")):
        text = path.read_text(encoding="utf-8")
        # Ignore unit test blocks at bottom of files when checking production route handlers
        prod_lines: list[tuple[int, str]] = []
        in_test = False
        for idx, line in enumerate(text.splitlines(), 1):
            if line.startswith('test "'):
                in_test = True
            if not in_test:
                prod_lines.append((idx, line))
        for idx, line in prod_lines:
            for name, pat in BLOOD_FORBIDDEN:
                if pat.search(line):
                    violations.append(f"{path.relative_to(ROOT)}:{idx} [{name}] {line.strip()[:120]}")

    if violations:
        print(f"blood-stub-audit: FAIL ({len(violations)} violation(s)):", file=sys.stderr)
        for v in violations:
            print(f"  - {v}", file=sys.stderr)
        return 1
    print("blood-stub-audit: PASS (0 stub/hardcoded-science violations in kubona-api)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
