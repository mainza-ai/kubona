#!/usr/bin/env python3
"""Python crypto facade benchmark and budget check (PQC-EXTRA-05).

Budgets are v1 heuristics with intentional CI headroom; they exist to catch
order-of-magnitude regressions, not to certify hardware performance.
Run from repo root with the platform virtualenv python:
  platform/.venv/bin/python scripts/crypto-bench.py
"""
from __future__ import annotations

import argparse
import json
import statistics
import sys
import time
from pathlib import Path

PLATFORM = Path(__file__).resolve().parents[1] / "platform"
if str(PLATFORM) not in sys.path:
    sys.path.insert(0, str(PLATFORM))

from kubona.crypto import (  # noqa: E402
    generate_ed25519,
    generate_mldsa65,
    generate_recipient_key,
    open_envelope,
    seal_envelope,
    sign_dual,
    verify_dual,
)

DEFAULT_BUDGETS_MS = {
    "envelope_seal_open_ms": 750.0,
    "dual_sign_verify_ms": 750.0,
    "merkle_append_1000_ms": 1500.0,
}


def measure(fn, runs: int) -> float:
    samples = []
    for _ in range(runs):
        start = time.perf_counter()
        fn()
        samples.append((time.perf_counter() - start) * 1000.0)
    return statistics.median(samples)


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--runs", type=int, default=3)
    ap.add_argument("--no-budget", action="store_true")
    ap.add_argument("--out", help="optional JSON report path")
    args = ap.parse_args()
    if args.runs < 1:
        raise SystemExit("--runs must be >= 1")

    recipient = generate_recipient_key("bench")
    payload = b"kubona-benchmark-payload-" * 64
    aad = {"purpose": "benchmark", "kid": "bench"}

    def envelope_roundtrip() -> None:
        env = seal_envelope(payload, aad, [recipient.public()])
        assert open_envelope(env, recipient) == payload

    ed_priv, ed_pub = generate_ed25519()
    ml_priv, ml_pub = generate_mldsa65()
    sign_payload = b'{"run_id":"bench","ok":true}'

    def dual_sign_roundtrip() -> None:
        env = sign_dual("kubona:bench:v1", sign_payload, "bench", ed_priv, ml_priv)
        verify_dual(env, sign_payload, ed_pub, ml_pub)

    def merkle_build() -> None:
        from kubona.crypto import TransparencyLog
        log = TransparencyLog()
        for i in range(1000):
            log.append(str(i).encode())
        assert len(log.root()) == 64

    results = {
        "envelope_seal_open_ms": measure(envelope_roundtrip, args.runs),
        "dual_sign_verify_ms": measure(dual_sign_roundtrip, args.runs),
        "merkle_append_1000_ms": measure(merkle_build, args.runs),
    }
    report = {
        "ok": True,
        "runs": args.runs,
        "results_ms": {k: round(v, 3) for k, v in results.items()},
        "budgets_ms": DEFAULT_BUDGETS_MS,
        "note": "v1 heuristic budgets; fail only on clear regression",
    }
    if not args.no_budget:
        over = {k: v for k, v in results.items() if v > DEFAULT_BUDGETS_MS[k]}
        if over:
            report["ok"] = False
            report["over_budget"] = over
    text = json.dumps(report, indent=2, sort_keys=True)
    print(text)
    if args.out:
        Path(args.out).write_text(text + "\n")
    return 0 if report["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
