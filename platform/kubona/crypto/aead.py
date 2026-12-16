"""AES-256-GCM AEAD helpers using the vetted cryptography implementation."""
from __future__ import annotations

from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from .suite import random_bytes


def seal_aead(key: bytes, plaintext: bytes, aad: bytes) -> tuple[bytes, bytes]:
    if len(key) != 32:
        raise ValueError("crypto: AES-256-GCM requires a 32-byte key")
    nonce = random_bytes(12)
    ct = AESGCM(key).encrypt(nonce, plaintext, aad)
    return nonce, ct


def open_aead(key: bytes, nonce: bytes, ciphertext: bytes, aad: bytes) -> bytes:
    if len(key) != 32:
        raise ValueError("crypto: AES-256-GCM requires a 32-byte key")
    if len(nonce) != 12:
        raise ValueError("crypto: invalid nonce length")
    try:
        return AESGCM(key).decrypt(nonce, ciphertext, aad)
    except Exception as e:  # noqa: BLE001 - uniform fail-closed error
        raise ValueError("crypto: AEAD authentication failed") from e
