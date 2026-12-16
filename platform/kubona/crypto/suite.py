"""Shared algorithm identifiers and encoding helpers (parity with Go facade)."""
from __future__ import annotations

import base64
import hashlib
import os

SUITE_HYBRID_V1 = "hybrid-x25519-mlkem768/hkdf-sha384/aes-256-gcm"
KEM_HYBRID = "X25519+ML-KEM-768"
KDF_HKDF384 = "HKDF-SHA384"
AEAD_AES256GCM = "AES-256-GCM"
ALG_ED25519 = "Ed25519"
ALG_MLDSA65 = "ML-DSA-65"
ALG_SLHDSA128S = "SLH-DSA-SHA2-128s"
ALG_HMAC_SHA256 = "HMAC-SHA256"


def random_bytes(n: int) -> bytes:
    if n < 0:
        raise ValueError("crypto: negative random length")
    return os.urandom(n)


def b64(b: bytes) -> str:
    return base64.b64encode(b).decode("ascii")


def b64d(s: str) -> bytes:
    return base64.b64decode(s.strip(), validate=True)


def hexs(b: bytes) -> str:
    return b.hex()


def unhex(s: str) -> bytes:
    return bytes.fromhex(s.strip())


def hash_sha256(b: bytes) -> bytes:
    return hashlib.sha256(b).digest()


def hash_sha384_domain(domain: str, payload: bytes) -> bytes:
    h = hashlib.sha384()
    h.update(domain.encode("utf-8"))
    h.update(b"\x00")
    h.update(payload)
    return h.digest()
