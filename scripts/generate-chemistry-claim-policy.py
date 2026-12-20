#!/usr/bin/env python3
"""Generate the Console TS mirror of the chemistry claim-policy contract.

The JSON under platform/contracts is the single source; this keeps the browser
decoder's non-claimable kind set generated and drift-checked in CI.
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CONTRACT = ROOT / "platform" / "contracts" / "chemistry-claim-policy-v1.json"
OUT = ROOT / "platform" / "console" / "src" / "lib" / "generated" / "chemistryClaimPolicy.ts"


def render() -> str:
    raw = json.loads(CONTRACT.read_text(encoding="utf-8"))
    if raw.get("schema") != "kubona.chemistry.claim-policy/v1":
        raise SystemExit("generate-chemistry-claim-policy: unsupported contract schema")
    if raw.get("offline_claimable") is not False:
        raise SystemExit("generate-chemistry-claim-policy: offline_claimable must be false")
    kinds = raw.get("non_claimable_kinds")
    if (not isinstance(kinds, list) or not kinds
            or any(not isinstance(k, str) or not k.strip() for k in kinds)
            or len(set(kinds)) != len(kinds)):
        raise SystemExit("generate-chemistry-claim-policy: non_claimable_kinds invalid")
    lines = [
        "// Generated from platform/contracts/chemistry-claim-policy-v1.json.",
        "// Do not hand-edit; run python3 scripts/generate-chemistry-claim-policy.py --write.",
        f"export const CHEMISTRY_CLAIM_POLICY_VERSION = {json.dumps(str(raw.get('policy_version') or ''))};",
        "export const CHEMISTRY_NON_CLAIMABLE_KINDS = [",
    ]
    for kind in kinds:
        lines.append(f"  {json.dumps(kind)},")
    lines.extend([
        "] as const;",
        "export type ChemistryNonClaimableKind = (typeof CHEMISTRY_NON_CLAIMABLE_KINDS)[number];",
        "export function isChemistryNonClaimableKind(kind: string): boolean {",
        "  return (CHEMISTRY_NON_CLAIMABLE_KINDS as readonly string[]).includes(kind);",
        "}",
        "",
    ])
    return "\n".join(lines)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--write", action="store_true")
    ap.add_argument("--check", action="store_true")
    args = ap.parse_args()
    text = render()
    if args.write:
        OUT.parent.mkdir(parents=True, exist_ok=True)
        OUT.write_text(text, encoding="utf-8")
        print(f"wrote {OUT.relative_to(ROOT)} ({len(json.loads(CONTRACT.read_text())['non_claimable_kinds'])} kinds)")
        return 0
    if not OUT.exists() or OUT.read_text(encoding="utf-8") != text:
        print("chemistry-claim-policy: generated TypeScript is stale; run python3 scripts/generate-chemistry-claim-policy.py --write", file=sys.stderr)
        return 1
    print("chemistry-claim-policy: OK")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
