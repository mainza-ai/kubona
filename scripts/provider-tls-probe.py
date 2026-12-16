#!/usr/bin/env python3
"""Zero-spend provider TLS capability probe (PQC policy Phase 0/production ops).

Performs a TLS 1.3 handshake only (no HTTP request, no credentials) against
known provider endpoints with hybrid group offered first, records the
negotiated group/version/cipher, and flags downgrade to classical-only.

Usage: provider-tls-probe.py [--out FILE] [--timeout SECONDS] [--baseline FILE] [--fail-on-regression]
Exit non-zero when an endpoint fails to negotiate TLS at all (--strict), or
when --baseline/--fail-on-regression detects a provider that previously
negotiated hybrid falling back to classical-only or losing TLS.
"""
from __future__ import annotations

import argparse
import json
import re
import shutil
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path

ENDPOINTS = [
    ("openai", "api.openai.com"),
    ("anthropic", "api.anthropic.com"),
    ("google-gemini", "generativelanguage.googleapis.com"),
    ("nvidia-nim", "integrate.api.nvidia.com"),
    ("xai", "api.x.ai"),
    ("mistral", "api.mistral.ai"),
    ("openrouter", "openrouter.ai"),
    ("worldlabs-atlas", "api.atlas-beta.worldlabs.ai"),
    ("zenodo", "zenodo.org"),
    ("huggingface", "huggingface.co"),
    ("github-api", "api.github.com"),
    ("ibm-quantum-iam", "iam.cloud.ibm.com"),
    ("lacuna", "lacuna.tiptreesystems.com"),
]


def probe(host: str, timeout: float = 8.0) -> dict:
    exe = shutil.which("openssl")
    if not exe:
        return {"host": host, "ok": False, "error": "openssl CLI unavailable"}
    cmd = [
        exe, "s_client", "-connect", f"{host}:443", "-servername", host,
        "-tls1_3", "-groups", "X25519MLKEM768:X25519:P-256",
        "-brief",
    ]
    try:
        proc = subprocess.run(
            cmd, input=b"", capture_output=True, timeout=timeout,
        )
        text = (proc.stdout + proc.stderr).decode("utf-8", "replace")
    except subprocess.TimeoutExpired:
        return {"host": host, "ok": False, "error": "handshake timeout"}
    except OSError as exc:
        return {"host": host, "ok": False, "error": str(exc)}
    group = ""
    proto = ""
    cipher = ""
    m = re.search(r"(?:Negotiated TLS1\.3 group|Server Temp Key|Negotiated group):\s*([A-Za-z0-9_:-]+)", text)
    if m:
        group = m.group(1)
    m = re.search(r"Protocol version:\s*(\S+)", text)
    if m:
        proto = m.group(1)
    m = re.search(r"Ciphersuite:\s*(\S+)", text)
    if m:
        cipher = m.group(1)
    ok = bool(proto or cipher or group) and "no peer certificate" not in text
    hybrid = group in ("X25519MLKEM768", "SecP256r1MLKEM768", "SecP384r1MLKEM1024")
    return {
        "host": host, "ok": ok, "protocol": proto, "group": group,
        "cipher": cipher, "hybrid": hybrid,
        "downgrade": ok and not hybrid,
        "error": "" if ok else "TLS handshake did not complete",
    }


def compare_with_baseline(results: list[dict], baseline: dict) -> list[dict]:
    """Return unexpected regressions vs a baseline probe document.

    A provider that previously negotiated a hybrid group and now reports a
    classical downgrade (or loses TLS entirely) is a regression; a provider
    that was already classical in the baseline stays a recorded downgrade.
    """
    previous = {str(r.get("provider")): r for r in baseline.get("results", []) if isinstance(r, dict)}
    regressions: list[dict] = []
    for row in results:
        prov = str(row.get("provider"))
        prev = previous.get(prov)
        if not prev or not prev.get("hybrid"):
            continue
        if row.get("downgrade") or not row.get("ok"):
            regressions.append({
                "provider": prov,
                "host": row.get("host", prev.get("host", "")),
                "reason": "downgrade" if row.get("downgrade") else "unreachable",
                "group": row.get("group", ""),
                "protocol": row.get("protocol", ""),
            })
    return regressions


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--out", default="")
    ap.add_argument("--timeout", type=float, default=8.0)
    ap.add_argument("--strict", action="store_true", help="fail when any endpoint is unreachable")
    ap.add_argument("--baseline", default="", help="baseline probe JSON to compare regressions against")
    ap.add_argument("--fail-on-regression", action="store_true", help="exit non-zero on unexpected regression vs --baseline")
    args = ap.parse_args()
    results = []
    for provider, host in ENDPOINTS:
        r = probe(host, args.timeout)
        results.append({"provider": provider, **r})
        status = "hybrid" if r.get("hybrid") else ("DOWNGRADE" if r.get("downgrade") else "FAIL")
        print(f"{provider:18s} {host:38s} {status:8s} {r.get('group','')} {r.get('protocol','')}")
    payload = {
        "v": 1,
        "probed_at": datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z"),
        "tls_client": subprocess.run(["openssl", "version"], capture_output=True, text=True).stdout.strip(),
        "results": results,
    }
    regressions: list[dict] = []
    if args.baseline:
        try:
            baseline = json.loads(Path(args.baseline).read_text())
        except (OSError, ValueError) as exc:
            print(f"provider-tls-probe: baseline unreadable: {exc}", file=sys.stderr)
            return 2
        regressions = compare_with_baseline(results, baseline)
        payload["baseline"] = str(args.baseline)
        payload["regressions"] = regressions
        for reg in regressions:
            print(f"REGRESSION {reg['provider']}: {reg['reason']} (group={reg['group']!r} protocol={reg['protocol']!r})")
    if args.out:
        Path(args.out).write_text(json.dumps(payload, indent=2, sort_keys=True) + "\n")
    unreachable = [r for r in results if not r.get("ok")]
    if args.strict and unreachable:
        return 1
    if args.fail_on_regression and regressions:
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
