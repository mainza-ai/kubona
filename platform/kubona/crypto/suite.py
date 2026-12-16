"""Shared algorithm identifiers and encoding helpers (parity with Go facade)."""
from __future__ import annotations

import base64
import hashlib
import hmac as _stdlib_hmac
import os
import secrets as _stdlib_secrets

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


def hash_sha256_hex(b: bytes) -> str:
    return hashlib.sha256(b).hexdigest()


def new_sha256():
    """Return a streaming SHA-256 hasher (facade for hashlib.sha256())."""
    return hashlib.sha256()


def hash_sha1_hex(b: bytes) -> str:
    """Legacy identifier digest (never used for signatures/security)."""
    return hashlib.sha1(b, usedforsecurity=False).hexdigest()


def hmac_sha256(key: bytes, data: bytes) -> bytes:
    return _stdlib_hmac.new(key, data, hashlib.sha256).digest()


def hmac_sha256_hex(key: bytes, data: bytes) -> str:
    return _stdlib_hmac.new(key, data, hashlib.sha256).hexdigest()


def hmac_sha256_hex_str(key: bytes | str, data: bytes | str) -> str:
    k = key.encode("utf-8") if isinstance(key, str) else key
    d = data.encode("utf-8") if isinstance(data, str) else data
    return _stdlib_hmac.new(k, d, hashlib.sha256).hexdigest()


def hmac_compare(a: str | bytes, b: str | bytes) -> bool:
    aa = a.encode("utf-8") if isinstance(a, str) else a
    bb = b.encode("utf-8") if isinstance(b, str) else b
    return _stdlib_hmac.compare_digest(aa, bb)


def token_hex(nbytes: int | None = None) -> str:
    return _stdlib_secrets.token_hex(nbytes)


def token_bytes(nbytes: int | None = None) -> bytes:
    return _stdlib_secrets.token_bytes(nbytes)


def randbelow(n: int) -> int:
    return _stdlib_secrets.randbelow(n)


def randbits(k: int) -> int:
    return _stdlib_secrets.randbits(k)


def hash_sha384_domain(domain: str, payload: bytes) -> bytes:
    h = hashlib.sha384()
    h.update(domain.encode("utf-8"))
    h.update(b"\x00")
    h.update(payload)
    return h.digest()
