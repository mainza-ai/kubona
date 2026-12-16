#!/usr/bin/env python3
"""Dual ML-DSA-65 + SLH-DSA-SHA2-128s sign/verify for release digests.

Uses the OpenSSL 3.5+ CLI for both standardized FIPS 204/205 algorithms
(never custom crypto). Output is a versioned, algorithm-tagged JSON bundle
that can be verified offline with pinned public keys.

Usage:
  pqc-sign-release.py sign --input FILE --out BUNDLE.json \
      --mldsa-key mldsa.pem --slhdsa-key slhdsa.pem [--kid RELEASE]
  pqc-sign-release.py verify --bundle BUNDLE.json --input FILE \
      [--mldsa-pub mldsa.pub --slhdsa-pub slhdsa.pub]
"""
from __future__ import annotations

import argparse
import base64
import hashlib
import json
import subprocess
import sys
import tempfile
from datetime import datetime, timezone
from pathlib import Path

ALGS = ("ML-DSA-65", "SLH-DSA-SHA2-128s")


def _run(args: list[str], *, stdin: bytes | None = None) -> bytes:
    proc = subprocess.run(args, input=stdin, capture_output=True)
    if proc.returncode != 0:
        raise RuntimeError(
            f"openssl failed ({proc.returncode}): {proc.stderr.decode('utf-8', 'replace').strip()[:300]}"
        )
    return proc.stdout


def _pub_from_priv(priv: Path, out: Path) -> None:
    _run(["openssl", "pkey", "-in", str(priv), "-pubout", "-out", str(out)])


def _sign_file(priv: Path, data: Path, out: Path) -> bytes:
    _run(["openssl", "pkeyutl", "-sign", "-inkey", str(priv), "-rawin",
          "-in", str(data), "-out", str(out)])
    return out.read_bytes()


def _verify_file(pub: Path, data: Path, sig: Path) -> None:
    _run(["openssl", "pkeyutl", "-verify", "-pubin", "-inkey", str(pub),
          "-rawin", "-in", str(data), "-sigfile", str(sig)])


def cmd_sign(args: argparse.Namespace) -> int:
    data = Path(args.input).read_bytes()
    with tempfile.TemporaryDirectory() as td:
        tmp = Path(td)
        src = tmp / "input.bin"
        src.write_bytes(data)
        sigs: dict[str, str] = {}
        pubs: dict[str, str] = {}
        key_for = {
            ALGS[0]: Path(args.mldsa_key),
            ALGS[1]: Path(args.slhdsa_key),
        }
        for alg in ALGS:
            key = key_for[alg]
            if not key.is_file():
                raise SystemExit(f"pqc-sign-release: missing key for {alg}: {key}")
            pub = tmp / (alg + ".pub")
            _pub_from_priv(key, pub)
            sig_path = tmp / (alg + ".sig")
            sig = _sign_file(key, src, sig_path)
            # Self-verify before emitting anything.
            _verify_file(pub, src, sig_path)
            sigs[alg] = base64.b64encode(sig).decode("ascii")
            pubs[alg] = pub.read_text()
    bundle = {
        "v": 1,
        "type": "kubona.release-signatures",
        "alg": list(ALGS),
        "kid": args.kid,
        "digest": "sha256:" + hashlib.sha256(data).hexdigest(),
        "signed_at": datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z"),
        "signatures": sigs,
        "public_keys": pubs,
    }
    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(bundle, indent=2, sort_keys=True) + "\n")
    print(f"pqc-sign-release: signed {args.input} -> {out} ({', '.join(ALGS)})")
    return 0


def cmd_verify(args: argparse.Namespace) -> int:
    bundle = json.loads(Path(args.bundle).read_text())
    data = Path(args.input).read_bytes()
    if bundle.get("v") != 1 or bundle.get("type") != "kubona.release-signatures":
        raise SystemExit("pqc-sign-release: unsupported bundle version/type")
    if bundle.get("alg") != list(ALGS):
        raise SystemExit("pqc-sign-release: bundle algorithm list mismatch")
    want_digest = "sha256:" + hashlib.sha256(data).hexdigest()
    if bundle.get("digest") != want_digest:
        raise SystemExit("pqc-sign-release: artifact digest mismatch")
    pinned = {
        ALGS[0]: getattr(args, "mldsa_pub", None),
        ALGS[1]: getattr(args, "slhdsa_pub", None),
    }
    with tempfile.TemporaryDirectory() as td:
        tmp = Path(td)
        src = tmp / "input.bin"
        src.write_bytes(data)
        for alg in ALGS:
            sig_b64 = (bundle.get("signatures") or {}).get(alg)
            if not sig_b64:
                raise SystemExit(f"pqc-sign-release: missing {alg} signature")
            try:
                sig = base64.b64decode(sig_b64, validate=True)
            except Exception as exc:  # noqa: BLE001
                raise SystemExit(f"pqc-sign-release: invalid {alg} signature encoding") from exc
            pub_pem = None
            if pinned[alg]:
                pub_pem = Path(pinned[alg]).read_bytes()
            else:
                pem = (bundle.get("public_keys") or {}).get(alg)
                if not pem:
                    raise SystemExit(f"pqc-sign-release: no {alg} public key in bundle")
                pub_pem = pem.encode("utf-8")
            pub = tmp / (alg + ".pub")
            pub.write_bytes(pub_pem)
            sig_path = tmp / (alg + ".sig")
            sig_path.write_bytes(sig)
            try:
                _verify_file(pub, src, sig_path)
            except RuntimeError as exc:
                raise SystemExit(f"pqc-sign-release: {alg} verification failed: {exc}") from exc
            if pinned[alg]:
                bundle_pem = (bundle.get("public_keys") or {}).get(alg)
                if bundle_pem and bundle_pem.encode("utf-8") != pub_pem:
                    raise SystemExit(f"pqc-sign-release: {alg} bundle public key differs from pinned key")
    print(f"pqc-sign-release: verified {args.bundle} against {args.input} ({', '.join(ALGS)})")
    return 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    sub = ap.add_subparsers(dest="cmd", required=True)
    sign = sub.add_parser("sign")
    sign.add_argument("--input", required=True)
    sign.add_argument("--out", required=True)
    sign.add_argument("--mldsa-key", required=True)
    sign.add_argument("--slhdsa-key", required=True)
    sign.add_argument("--kid", default="release-default")
    sign.set_defaults(func=cmd_sign)
    verify = sub.add_parser("verify")
    verify.add_argument("--bundle", required=True)
    verify.add_argument("--input", required=True)
    verify.add_argument("--mldsa-pub")
    verify.add_argument("--slhdsa-pub")
    verify.set_defaults(func=cmd_verify)
    args = ap.parse_args()
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main())
