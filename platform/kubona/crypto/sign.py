"""Dual Ed25519 + ML-DSA-65 signature envelopes (parity with Go facade)."""
from __future__ import annotations

from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives.asymmetric.ed25519 import (
    Ed25519PrivateKey, Ed25519PublicKey,
)
from cryptography.hazmat.primitives.asymmetric.mldsa import (
    MLDSA65PrivateKey, MLDSA65PublicKey,
)
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

from .suite import (
    ALG_ED25519, ALG_MLDSA65, b64, b64d, hash_sha384_domain, hexs,
)


def generate_ed25519() -> tuple[Ed25519PrivateKey, Ed25519PublicKey]:
    priv = Ed25519PrivateKey.generate()
    return priv, priv.public_key()


def ed25519_private_key_from_pem(pem: str | bytes) -> Ed25519PrivateKey:
    raw = pem.encode("utf-8") if isinstance(pem, str) else bytes(pem)
    try:
        key = serialization.load_pem_private_key(raw, password=None)
    except Exception as e:  # noqa: BLE001
        raise ValueError(f"not a valid PEM private key: {e}") from e
    if not isinstance(key, Ed25519PrivateKey):
        raise ValueError("PEM private key is not Ed25519")
    return key


def ed25519_private_key_to_pem(priv: Ed25519PrivateKey) -> str:
    return priv.private_bytes(
        serialization.Encoding.PEM,
        serialization.PrivateFormat.PKCS8,
        serialization.NoEncryption(),
    ).decode("ascii")


def ed25519_public_key_to_pem(pub: Ed25519PublicKey) -> str:
    return pub.public_bytes(
        serialization.Encoding.PEM,
        serialization.PublicFormat.SubjectPublicKeyInfo,
    ).decode("ascii")


def ed25519_public_key_from_raw(raw: bytes) -> Ed25519PublicKey:
    if len(raw) != 32:
        raise ValueError("crypto: invalid Ed25519 public key length")
    try:
        return Ed25519PublicKey.from_public_bytes(bytes(raw))
    except Exception as e:  # noqa: BLE001
        raise ValueError("crypto: invalid Ed25519 public key") from e


def ed25519_public_bytes(key: Ed25519PrivateKey | Ed25519PublicKey) -> bytes:
    pub = key.public_key() if isinstance(key, Ed25519PrivateKey) else key
    return pub.public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw)


def ed25519_from_seed(seed: bytes) -> Ed25519PrivateKey:
    if len(seed) != 32:
        raise ValueError("crypto: Ed25519 seed must be 32 bytes")
    return Ed25519PrivateKey.from_private_bytes(seed)


def generate_mldsa65() -> tuple[MLDSA65PrivateKey, MLDSA65PublicKey]:
    priv = MLDSA65PrivateKey.generate()
    return priv, priv.public_key()


def mldsa65_from_seed(seed: bytes) -> MLDSA65PrivateKey:
    return MLDSA65PrivateKey.from_seed_bytes(seed)


def mldsa65_public_bytes(key: MLDSA65PrivateKey | MLDSA65PublicKey) -> bytes:
    """Raw FIPS 204 public-key bytes for an ML-DSA-65 private or public key."""
    pub = key.public_key() if isinstance(key, MLDSA65PrivateKey) else key
    try:
        return pub.public_bytes_raw()
    except Exception as e:  # noqa: BLE001
        raise ValueError("crypto: cannot encode ML-DSA-65 public key") from e


def derive_mldsa65_from_ed25519_seed(seed: bytes, info: str = "ledger-dual-signing") -> MLDSA65PrivateKey:
    """Deterministically derive an independent ML-DSA-65 key from an Ed25519
    seed using HKDF-SHA384 with domain separation (matches Go facade derivation
    when ``info == "ledger-dual-signing"``). The derived key is protocol-scoped
    and never reused for a different purpose unless ``info`` says so."""
    if len(seed) != 32:
        raise ValueError("crypto: Ed25519 seed must be 32 bytes")
    if not isinstance(info, str) or not info or len(info.encode("utf-8")) > 64:
        raise ValueError("crypto: derivation info must be a non-empty <=64-byte label")
    ml_seed = HKDF(
        algorithm=hashes.SHA384(),
        length=32,
        salt=b"kubona-mldsa65-key-v1",
        info=info.encode("utf-8"),
    ).derive(seed)
    return mldsa65_from_seed(ml_seed)


def signature_message(domain: str, payload: bytes) -> bytes:
    digest = hash_sha384_domain("kubona-signature-v1:" + domain, payload)
    return domain.encode("utf-8") + b"\x00" + digest


def sign_ed25519(priv: Ed25519PrivateKey, msg: bytes) -> bytes:
    return priv.sign(msg)


def sign_dual(domain: str, payload: bytes, kid: str,
              ed_priv: Ed25519PrivateKey,
              ml_priv: MLDSA65PrivateKey) -> dict:
    if not domain:
        raise ValueError("crypto: signature domain required")
    msg = signature_message(domain, payload)
    ed_sig = ed_priv.sign(msg)
    ml_sig = ml_priv.sign(msg)
    return {
        "v": 1,
        "type": "kubona.signature",
        "domain": domain,
        "digest": "sha384:" + hexs(hash_sha384_domain("kubona-payload-v1:" + domain, payload)),
        "alg": [ALG_ED25519, ALG_MLDSA65],
        "kid": kid,
        "sigs": {ALG_ED25519: b64(ed_sig), ALG_MLDSA65: b64(ml_sig)},
    }


def verify_dual(env: dict, payload: bytes,
                ed_pub: Ed25519PublicKey,
                ml_pub: MLDSA65PublicKey) -> None:
    if not isinstance(env, dict) or env.get("v") != 1 or env.get("type") != "kubona.signature":
        raise ValueError("crypto: unsupported signature envelope")
    domain = env.get("domain")
    if not isinstance(domain, str) or not domain:
        raise ValueError("crypto: signature envelope missing domain")
    want_digest = "sha384:" + hexs(hash_sha384_domain("kubona-payload-v1:" + domain, payload))
    if env.get("digest") != want_digest:
        raise ValueError("crypto: payload digest mismatch")
    alg = env.get("alg") or []
    if not isinstance(alg, list) or set(alg) != {ALG_ED25519, ALG_MLDSA65}:
        raise ValueError("crypto: dual Ed25519+ML-DSA-65 signatures required")
    if ed_pub is None or ml_pub is None:
        raise ValueError("crypto: verification keys required")
    sigs = env.get("sigs") or {}
    try:
        ed_sig = b64d(sigs[ALG_ED25519])
    except Exception as e:  # noqa: BLE001
        raise ValueError("crypto: missing/invalid Ed25519 signature") from e
    try:
        ml_sig = b64d(sigs[ALG_MLDSA65])
    except Exception as e:  # noqa: BLE001
        raise ValueError("crypto: missing/invalid ML-DSA-65 signature") from e
    msg = signature_message(domain, payload)
    try:
        ed_pub.verify(ed_sig, msg)
    except (InvalidSignature, ValueError) as e:
        raise ValueError("crypto: Ed25519 signature does not verify") from e
    try:
        ml_pub.verify(ml_sig, msg)
    except (InvalidSignature, ValueError) as e:
        raise ValueError("crypto: ML-DSA-65 signature does not verify") from e


def verify_legacy_ed25519(pub: Ed25519PublicKey | bytes, msg: bytes, sig: bytes) -> None:
    if isinstance(pub, bytes):
        if len(pub) != 32:
            raise ValueError("crypto: malformed legacy Ed25519 key")
        pub = Ed25519PublicKey.from_public_bytes(pub)
    if len(sig) != 64:
        raise ValueError("crypto: malformed legacy Ed25519 signature")
    try:
        pub.verify(sig, msg)
    except (InvalidSignature, ValueError) as e:
        raise ValueError("crypto: legacy Ed25519 signature does not verify") from e


def verify_dual_raw(env: dict, payload: bytes,
                    ed_pub_raw: bytes, ml_pub_raw: bytes) -> None:
    """Verify a dual signature envelope from raw public key bytes."""
    if len(ed_pub_raw) != 32:
        raise ValueError("crypto: invalid Ed25519 public key")
    if not ml_pub_raw:
        raise ValueError("crypto: ML-DSA-65 public key required")
    ed_pub = Ed25519PublicKey.from_public_bytes(ed_pub_raw)
    try:
        ml_pub = MLDSA65PublicKey.from_public_bytes(ml_pub_raw)
    except Exception as e:  # noqa: BLE001
        raise ValueError("crypto: invalid ML-DSA-65 public key") from e
    verify_dual(env, payload, ed_pub, ml_pub)
