#!/usr/bin/env python3
"""Advisory-only deterministic crypto audit CLI (MVP).

Usage:
  crypto-audit-agent.py --path DIR --out report.json [--markdown report.md]
  crypto-audit-agent.py --path DIR --out report.json \
      --ed25519-seed-file ed.seed --mldsa-seed-file ml.seed --kid auditor-1
"""
from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

PLATFORM = Path(__file__).resolve().parents[1] / "platform"
if str(PLATFORM) not in sys.path:
    sys.path.insert(0, str(PLATFORM))

from kubona.crypto_audit import render_markdown, scan_archive, scan_path, sign_report  # noqa: E402


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    src = ap.add_mutually_exclusive_group(required=True)
    src.add_argument("--path")
    src.add_argument("--archive")
    ap.add_argument("--out", required=True)
    ap.add_argument("--markdown")
    ap.add_argument("--ed25519-seed-file")
    ap.add_argument("--mldsa-seed-file")
    ap.add_argument("--kid", default="crypto-audit")
    args = ap.parse_args()
    report = scan_archive(args.archive) if args.archive else scan_path(args.path)
    raw = (json.dumps(report, sort_keys=True, separators=(",", ":"), ensure_ascii=False) + "\n").encode("utf-8")
    Path(args.out).write_bytes(raw)
    if args.markdown:
        Path(args.markdown).write_text(render_markdown(report))
    if args.ed25519_seed_file or args.mldsa_seed_file:
        if not (args.ed25519_seed_file and args.mldsa_seed_file):
            raise SystemExit("both --ed25519-seed-file and --mldsa-seed-file are required to sign")
        sig = sign_report(raw, args.ed25519_seed_file, args.mldsa_seed_file, args.kid)
        sig_path = Path(args.out + ".sig.json")
        sig_path.write_text(json.dumps(sig, sort_keys=True, indent=2) + "\n")
        print(f"crypto-audit-agent: signed report -> {sig_path}")
    print(f"crypto-audit-agent: {report['summary']['findings_total']} finding(s), "
          f"{report['summary']['coverage_gaps']} coverage gap(s) -> {args.out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
