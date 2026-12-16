"""Sealed secret fields (enc:v2:) with AAD, compatible with Go facade."""
from __future__ import annotations

import base64
import os

from .aead import open_aead, seal_aead

SEALED_V2_PREFIX = "enc:v2:"


def _secret_key() -> bytes | None:
    raw = os.environ.get("KUBONA_SECRET_KEY", "").strip()
    if not raw:
        return None
    try:
        b = bytes.fromhex(raw)
        if len(b) == 32:
            return b
    except ValueError:
        pass
    for fn in (base64.b64decode, base64.urlsafe_b64decode):
        try:
            b = fn(raw + "=" * (-len(raw) % 4))
            if len(b) == 32:
                return b
        except Exception:  # noqa: BLE001
            continue
    raise ValueError("KUBONA_SECRET_KEY must be 32 bytes encoded as hex or base64")


def seal_secret_string(plain: str, aad: str) -> str:
    if not plain:
        return ""
    key = _secret_key()
    if key is None:
        if os.environ.get("KUBONA_ENV", "").strip().lower() == "production":
            raise ValueError("KUBONA_SECRET_KEY is required in production to seal secrets at rest")
        return plain
    nonce, ct = seal_aead(key, plain.encode("utf-8"), aad.encode("utf-8"))
    return SEALED_V2_PREFIX + base64.b64encode(nonce + ct).decode("ascii").rstrip("=")


def open_secret_string(stored: str, aad: str) -> str:
    if not stored.startswith(SEALED_V2_PREFIX):
        return stored
    key = _secret_key()
    if key is None:
        raise ValueError("sealed secret found but KUBONA_SECRET_KEY is unset")
    payload = stored[len(SEALED_V2_PREFIX):]
    try:
        raw = base64.b64decode(payload + "=" * (-len(payload) % 4), validate=True)
    except Exception as e:  # noqa: BLE001
        raise ValueError("invalid sealed secret encoding") from e
    if len(raw) < 12:
        raise ValueError("sealed secret is truncated")
    plain = open_aead(key, raw[:12], raw[12:], aad.encode("utf-8"))
    return plain.decode("utf-8")


def is_sealed_secret(stored: object) -> bool:
    return isinstance(stored, str) and stored.startswith(SEALED_V2_PREFIX)
