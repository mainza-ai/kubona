#!/usr/bin/env python3
"""REM-03 Automated Route Parity Gate: Go `server.go` (233 patterns) vs Blood `kubona-api`.

Verifies that every `s.route(...)` pattern registered in Go `platform/core/pkg/api/server.go`
is natively registered in `platform/blood/kubona-api/src/*.blood` (mapping Go trailing-slash
prefix patterns `/api/foo/` to Blood `pkg/http` terminal catch-all `/api/foo/*rest`).
"""
from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def normalize_go_pattern(pat: str) -> str:
    if pat.endswith("/") and len(pat) > 1:
        return pat + "*rest"
    return pat


def main() -> int:
    strict = "--strict" in sys.argv
    go_src = (ROOT / "platform/core/pkg/api/server.go").read_text()
    go_patterns = list(dict.fromkeys(re.findall(r's\.route\("([^"]+)"', go_src)))

    blood_routes: set[str] = set()
    blood_total_regs = 0
    for bf in sorted((ROOT / "platform/blood/kubona-api/src").glob("*.blood")):
        txt = bf.read_text()
        found = re.findall(r'b\.add\(\.[A-Za-z]+,\s*"([^"]+)"', txt)
        blood_total_regs += len(found)
        blood_routes.update(found)

    missing = [p for p in go_patterns if normalize_go_pattern(p) not in blood_routes]
    covered = len(go_patterns) - len(missing)
    pct = 100.0 * covered / len(go_patterns) if go_patterns else 0.0
    print(
        f"blood-route-parity: {covered}/{len(go_patterns)} ({pct:.1f}%) Go route patterns covered natively "
        f"({blood_total_regs} total Blood method+path registrations across {len(blood_routes)} unique paths)"
    )
    if missing:
        print(f"Missing ({len(missing)}): {missing}", file=sys.stderr)
        if strict:
            return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
