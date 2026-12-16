#!/usr/bin/env python3
"""Advisory-only deterministic crypto audit CLI (MVP).

Usage:
  crypto-audit-agent.py --path DIR --out report.json [--markdown report.md]
  crypto-audit-agent.py --path DIR --out report.json \
      --ed25519-seed-file ed.seed --mldsa-seed-file ml.seed --kid auditor-1
  crypto-audit-agent.py --path DIR --out report.json [sign flags] \
      --upload-url http://127.0.0.1:8080/api/crypto/audit/reports
"""
from __future__ import annotations

import argparse
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

PLATFORM = Path(__file__).resolve().parents[1] / "platform"
if str(PLATFORM) not in sys.path:
    sys.path.insert(0, str(PLATFORM))

from kubona.crypto_audit import (
    evaluate_fixture_corpus, explain_finding, export_cbom, render_markdown,
    scan_archive, scan_path, sign_report,
)


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    src = ap.add_mutually_exclusive_group(required=True)
    src.add_argument("--path")
    src.add_argument("--archive")
    src.add_argument("--metrics", action="store_true", help="run the tracked fixture corpus and print metrics")
    ap.add_argument("--out")
    ap.add_argument("--markdown")
    ap.add_argument("--ed25519-seed-file")
    ap.add_argument("--mldsa-seed-file")
    ap.add_argument("--kid", default="crypto-audit")
    ap.add_argument("--upload-url", help="POST the report to the Kubona API (/api/crypto/audit/reports)")
    ap.add_argument("--token-env", default="KUBONA_API_TOKEN",
                    help="env var holding the bearer token for --upload-url (never printed)")
    args = ap.parse_args()
    if bool(args.ed25519_seed_file) != bool(args.mldsa_seed_file):
        raise SystemExit("both --ed25519-seed-file and --mldsa-seed-file are required to sign")
    if args.metrics:
        from kubona.crypto_audit import evaluate_fixture_corpus
        metrics = evaluate_fixture_corpus()
        print(json.dumps(metrics, indent=2, sort_keys=True))
        return 0 if metrics.get("ok") else 1
    if not args.out:
        raise SystemExit("--out is required unless --metrics is used")
    report = scan_archive(args.archive) if args.archive else scan_path(args.path)
    raw = (json.dumps(report, sort_keys=True, separators=(",", ":"), ensure_ascii=False) + "\n").encode("utf-8")
    Path(args.out).write_bytes(raw)
    if args.markdown:
        Path(args.markdown).write_text(render_markdown(report))
    sig = None
    signer = None
    if args.ed25519_seed_file:
        sig = sign_report(raw, args.ed25519_seed_file, args.mldsa_seed_file, args.kid)
        sig_path = Path(args.out + ".sig.json")
        sig_path.write_text(json.dumps(sig, sort_keys=True, indent=2) + "\n")
        print(f"crypto-audit-agent: signed report -> {sig_path}")
        from kubona.crypto import ed25519_from_seed, mldsa65_from_seed
        ed_seed = Path(args.ed25519_seed_file).read_bytes()
        ml_seed = Path(args.mldsa_seed_file).read_bytes()
        if len(ed_seed) != 32 or len(ml_seed) != 32:
            raise SystemExit("signing seed files must each contain exactly 32 bytes")
        signer = {
            "ed25519_pubkey_hex": ed25519_from_seed(ed_seed).public_key().public_bytes_raw().hex(),
            "mldsa65_pubkey_hex": mldsa65_from_seed(ml_seed).public_key().public_bytes_raw().hex(),
        }
    print(f"crypto-audit-agent: {report['summary']['findings_total']} finding(s), "
          f"{report['summary']['coverage_gaps']} coverage gap(s) -> {args.out}")
    if args.upload_url:
        target = urllib.parse.urlparse(args.upload_url)
        if not target.scheme or not target.netloc:
            raise SystemExit("--upload-url must be an absolute URL")
        if target.scheme != "https" and target.hostname not in ("127.0.0.1", "localhost", "::1"):
            raise SystemExit("--upload-url must use https (plaintext http only for loopback)")
        token = os.environ.get(args.token_env, "").strip()
        if not token:
            raise SystemExit(f"--upload-url requires bearer token in ${args.token_env} (refusing anonymous upload)")
        payload: dict = {"report": report, "report_canonical": raw.decode("utf-8")}
        if sig is not None:
            payload["signature"] = sig
            payload["signer"] = signer
        req = urllib.request.Request(
            args.upload_url,
            data=json.dumps(payload, separators=(",", ":")).encode("utf-8"),
            method="POST",
            headers={"Content-Type": "application/json", "Authorization": f"Bearer {token}"},
        )
        try:
            with urllib.request.urlopen(req, timeout=20) as resp:  # noqa: S310 - scheme checked above
                body = json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as exc:
            detail = exc.read().decode("utf-8", "replace")[:400]
            raise SystemExit(f"upload refused: HTTP {exc.code} {detail}") from exc
        except (urllib.error.URLError, OSError, ValueError) as exc:
            raise SystemExit(f"upload failed: {exc}") from exc
        if not body.get("ok"):
            raise SystemExit(f"upload refused: {json.dumps(body)[:400]}")
        report_meta = body.get("report", {})
        print(f"crypto-audit-agent: uploaded report_id={report_meta.get('report_id')} "
              f"signature_verified={report_meta.get('signature_verified')} "
              f"ledger_event={body.get('ledger_event', report_meta.get('ledger_event_id'))}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
