#!/usr/bin/env python3
"""Generate/check the machine-readable crypto policy pack from CRYPTO_POLICY.md."""
from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
POLICY = ROOT / "docs" / "crypto" / "CRYPTO_POLICY.md"
OUT = ROOT / "platform" / "contracts" / "crypto-policy.v1.json"
POLICY_COPY = ROOT / "platform" / "contracts" / "CRYPTO_POLICY.md"


def build() -> dict:
    raw = POLICY.read_bytes()
    text = raw.decode("utf-8")
    required_phrases = [
        "X25519MLKEM768",
        "ML-DSA-65",
        "SLH-DSA-SHA2-128s",
        "AES-256-GCM",
        "HKDF-SHA384",
        "Ed25519",
    ]
    missing = [p for p in required_phrases if p not in text]
    if missing:
        raise SystemExit(f"crypto policy missing required algorithm references: {missing}")
    return {
        "v": 1,
        "type": "kubona.crypto-policy-pack",
        "policy_path": "docs/crypto/CRYPTO_POLICY.md",
        "policy_sha256": "sha256:" + hashlib.sha256(raw).hexdigest(),
        "approved": {
            "transport": ["TLS1.3", "X25519MLKEM768"],
            "envelope_kem": ["X25519+ML-KEM-768"],
            "kdf": ["HKDF-SHA384"],
            "aead": ["AES-256-GCM"],
            "signatures": ["Ed25519", "ML-DSA-65"],
            "archival_signatures": ["ML-DSA-65", "SLH-DSA-SHA2-128s", "SLH-DSA-SHA2-256s"],
            "hash": ["SHA-256", "SHA-384", "SHA-512"],
        },
        "forbidden": ["MD5", "SHA-1", "DES", "3DES", "RC2", "RC4", "Blowfish", "ECB"],
        "metadata_required": ["v", "alg", "kid"],
        "migration_targets": {
            "classical_signature_disallowed_after": "2030",
            "classical_key_exchange_disallowed_after": "2030",
            "legacy_verify_support_until": "2035",
        },
    }


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--write", action="store_true")
    ap.add_argument("--check", action="store_true")
    args = ap.parse_args()
    text = json.dumps(build(), indent=2, sort_keys=True) + "\n"
    if args.write:
        OUT.write_text(text)
        POLICY_COPY.write_bytes(POLICY.read_bytes())
        print(f"crypto-policy-pack: wrote {OUT} and {POLICY_COPY}")
        return 0
    if args.check:
        if not OUT.exists() or OUT.read_text() != text:
            print(f"crypto-policy-pack: {OUT} is stale; run scripts/crypto-policy-pack.py --write", flush=True)
            return 1
        if not POLICY_COPY.exists() or POLICY_COPY.read_bytes() != POLICY.read_bytes():
            print(f"crypto-policy-pack: {POLICY_COPY} is stale; run scripts/crypto-policy-pack.py --write", flush=True)
            return 1
        print("crypto-policy-pack: OK (matches CRYPTO_POLICY.md and shared contracts copy)")
        return 0
    print(text, end="")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
