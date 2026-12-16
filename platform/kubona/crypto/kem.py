"""Hybrid X25519+ML-KEM-768 envelope v1 (parity with Go facade)."""
from __future__ import annotations

import json
from datetime import datetime, timezone

from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.asymmetric.mlkem import (
    MLKEM768PrivateKey, MLKEM768PublicKey,
)
from cryptography.hazmat.primitives.asymmetric.x25519 import (
    X25519PrivateKey, X25519PublicKey,
)
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

from .aead import open_aead, seal_aead
from .sign import sign_dual, verify_dual
from .suite import (
    AEAD_AES256GCM, KDF_HKDF384, KEM_HYBRID, SUITE_HYBRID_V1,
    b64, b64d, hash_sha256, hexs, random_bytes,
)


def _json_compact(obj: object) -> bytes:
    # Field order is significant for parity with Go structs; maps are
    # pre-sorted by callers where Go's encoding/json sorts map keys.
    return json.dumps(obj, separators=(",", ":"), ensure_ascii=False).encode("utf-8")


def _sorted_map(m: dict[str, str]) -> dict[str, str]:
    return {k: m[k] for k in sorted(m)}


def hybrid_kem_info(envelope_id: str, recipient_kid: str,
                    ephemeral_x: bytes, recipient_x: bytes,
                    recipient_mlkem: bytes, ciphertext: bytes) -> str:
    return "kubona-envelope-v1|" + envelope_id + "|" + recipient_kid + "|" + \
        hexs(hash_sha256(ephemeral_x)) + "|" + hexs(hash_sha256(recipient_x)) + "|" + \
        hexs(hash_sha256(recipient_mlkem)) + "|" + hexs(hash_sha256(ciphertext))


def hybrid_kem_combine(mlkem_ss: bytes, x25519_ss: bytes, salt: bytes, info: str) -> bytes:
    if len(mlkem_ss) != 32 or len(x25519_ss) != 32:
        raise ValueError("crypto: invalid hybrid shared secret length")
    return HKDF(algorithm=hashes.SHA384(), length=32, salt=salt,
                info=info.encode("utf-8")).derive(mlkem_ss + x25519_ss)


class RecipientKey:
    def __init__(self, kid: str, x25519: X25519PrivateKey, mlkem: MLKEM768PrivateKey):
        self.kid = kid
        self.x25519 = x25519
        self.mlkem = mlkem

    def public(self) -> dict:
        return recipient_public(self)

    def marshal_seeds(self) -> tuple[bytes, bytes]:
        return self.x25519.private_bytes_raw(), self.mlkem.private_bytes_raw()

    def marshal_seed(self) -> bytes:
        """Raw X25519 (32B) + ML-KEM-768 (64B) seed = 96 bytes for sealed storage."""
        x, ml = self.marshal_seeds()
        return x + ml


def generate_recipient_key(kid: str = "") -> RecipientKey:
    x = X25519PrivateKey.generate()
    ml = MLKEM768PrivateKey.generate()
    if not kid:
        kid = "kid-" + hexs(random_bytes(8))
    return RecipientKey(kid, x, ml)


def parse_recipient_key(kid: str, x_seed: bytes, mlkem_seed: bytes) -> RecipientKey:
    return RecipientKey(kid, X25519PrivateKey.from_private_bytes(x_seed),
                        MLKEM768PrivateKey.from_seed_bytes(mlkem_seed))


def recipient_public(r: RecipientKey) -> dict:
    x = r.x25519.public_key().public_bytes_raw()
    ml = r.mlkem.public_key().public_bytes_raw()
    return {
        "kid": r.kid,
        "alg": KEM_HYBRID,
        "x25519_pk": b64(x),
        "mlkem768_pk": b64(ml),
        "fingerprint": hexs(hash_sha256(x + ml)),
    }


def parse_recipient_public(p: dict) -> tuple[X25519PublicKey, MLKEM768PublicKey]:
    xb = b64d(p["x25519_pk"])
    if len(xb) != 32:
        raise ValueError("crypto: invalid X25519 public key")
    mb = b64d(p["mlkem768_pk"])
    try:
        return X25519PublicKey.from_public_bytes(xb), MLKEM768PublicKey.from_public_bytes(mb)
    except Exception as e:  # noqa: BLE001
        raise ValueError("crypto: invalid recipient public key") from e


def _aad_bytes(env: dict) -> bytes:
    # Exact field order parity with Go envelopeAAD struct: v,type,suite,id,aad.
    return _json_compact({
        "v": env["v"],
        "type": env["type"],
        "suite": env["suite"],
        "id": env["id"],
        "aad": _sorted_map(env.get("aad", {})),
    })


def _wrap_aad(env_id: str, kid: str) -> bytes:
    return ("kubona-envelope-wrap-v1|" + env_id + "|" + kid).encode("utf-8")


def seal_envelope(plaintext: bytes, aad: dict[str, str],
                  recipients: list[dict]) -> dict:
    if not recipients:
        raise ValueError("crypto: envelope requires at least one recipient")
    env_id = hexs(random_bytes(16))
    ephemeral = X25519PrivateKey.generate()
    eph_pub = ephemeral.public_key().public_bytes_raw()
    dek = random_bytes(32)
    env = {
        "v": 1,
        "type": "kubona.envelope",
        "suite": SUITE_HYBRID_V1,
        "kem": KEM_HYBRID,
        "kdf": KDF_HKDF384,
        "aead": AEAD_AES256GCM,
        "id": env_id,
        "kid": recipients[0].get("kid", ""),
        "recipients": [],
        "ephemeral_x25519_pk": b64(eph_pub),
        "nonce": "",
        "aad": dict(aad),
        "ciphertext": "",
        "created_at": datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z"),
    }
    nonce, ct = seal_aead(dek, plaintext, _aad_bytes(env))
    env["nonce"] = b64(nonce)
    env["ciphertext"] = b64(ct)
    salt = hash_sha256(("kubona-envelope-v1|" + env_id).encode("utf-8"))
    for r in recipients:
        kid = r.get("kid", "")
        if not kid:
            raise ValueError("crypto: recipient kid required")
        xpk, mpk = parse_recipient_public(r)
        ss_ml, ct_ml = mpk.encapsulate()
        ss_x = ephemeral.exchange(xpk)
        xpub = xpk.public_bytes_raw()
        mpub = mpk.public_bytes_raw()
        info = hybrid_kem_info(env_id, kid, eph_pub, xpub, mpub, ct)
        kek = hybrid_kem_combine(ss_ml, ss_x, salt, info)
        wrap_nonce, wrapped = seal_aead(kek, dek, _wrap_aad(env_id, kid))
        env["recipients"].append({
            "kid": kid,
            "alg": "ML-KEM-768",
            "ek_fingerprint": hexs(hash_sha256(xpub + mpub)),
            "ct": b64(ct_ml),
            "wrapped_dek": b64(wrapped),
            "wrap_nonce": b64(wrap_nonce),
        })
    return env


def open_envelope(env: dict, recipient: RecipientKey) -> bytes:
    if not isinstance(env, dict) or env.get("v") != 1 or env.get("type") != "kubona.envelope":
        raise ValueError("crypto: unsupported envelope version/type")
    if env.get("suite") != SUITE_HYBRID_V1 or env.get("kem") != KEM_HYBRID or \
            env.get("kdf") != KDF_HKDF384 or env.get("aead") != AEAD_AES256GCM:
        raise ValueError("crypto: unsupported envelope suite")
    rec = next((r for r in env.get("recipients", []) if r.get("kid") == recipient.kid), None)
    if rec is None:
        raise ValueError(f"crypto: no recipient wrap for kid {recipient.kid!r}")
    if rec.get("alg") != "ML-KEM-768":
        raise ValueError("crypto: unsupported recipient wrap alg")
    pub = recipient_public(recipient)
    if str(rec.get("ek_fingerprint", "")).lower() != pub["fingerprint"]:
        raise ValueError("crypto: recipient key fingerprint mismatch")
    try:
        eph_pub = X25519PublicKey.from_public_bytes(b64d(env["ephemeral_x25519_pk"]))
        ct_ml = b64d(rec["ct"])
        ss_ml = recipient.mlkem.decapsulate(ct_ml)
        ss_x = recipient.x25519.exchange(eph_pub)
        ct = b64d(env["ciphertext"])
        salt = hash_sha256(("kubona-envelope-v1|" + env["id"]).encode("utf-8"))
        info = hybrid_kem_info(env["id"], recipient.kid, eph_pub.public_bytes_raw(),
                               recipient.x25519.public_key().public_bytes_raw(),
                               recipient.mlkem.public_key().public_bytes_raw(), ct)
        kek = hybrid_kem_combine(ss_ml, ss_x, salt, info)
        dek = open_aead(kek, b64d(rec["wrap_nonce"]), b64d(rec["wrapped_dek"]),
                        _wrap_aad(env["id"], recipient.kid))
        return open_aead(dek, b64d(env["nonce"]), ct, _aad_bytes(env))
    except ValueError:
        raise
    except Exception as e:  # noqa: BLE001
        raise ValueError("crypto: envelope authentication failed") from e


def envelope_signing_bytes(env: dict) -> bytes:
    # Exact field order parity with Go Envelope struct (sig omitted).
    ordered = {
        "v": env["v"],
        "type": env["type"],
        "suite": env["suite"],
        "kem": env["kem"],
        "kdf": env["kdf"],
        "aead": env["aead"],
        "id": env["id"],
        "kid": env.get("kid", ""),
        "recipients": [
            {
                "kid": r["kid"],
                "alg": r["alg"],
                "ek_fingerprint": r["ek_fingerprint"],
                "ct": r["ct"],
                "wrapped_dek": r["wrapped_dek"],
                "wrap_nonce": r["wrap_nonce"],
            }
            for r in env.get("recipients", [])
        ],
        "ephemeral_x25519_pk": env["ephemeral_x25519_pk"],
        "nonce": env["nonce"],
        "aad": _sorted_map(env.get("aad", {})),
        "ciphertext": env["ciphertext"],
        "created_at": env["created_at"],
    }
    return _json_compact(ordered)


def seal_envelope_with_signature(plaintext: bytes, aad: dict[str, str],
                                 recipients: list[dict], kid: str,
                                 ed_priv, ml_priv) -> dict:
    env = seal_envelope(plaintext, aad, recipients)
    msg = envelope_signing_bytes(env)
    env["sig"] = sign_dual("kubona.envelope.v1", msg, kid, ed_priv, ml_priv)
    return env


def verify_envelope_signature(env: dict, ed_pub, ml_pub) -> None:
    sig = env.get("sig")
    if not sig:
        raise ValueError("crypto: envelope is unsigned")
    if sig.get("domain") != "kubona.envelope.v1":
        raise ValueError("crypto: envelope signature domain mismatch")
    verify_dual(sig, envelope_signing_bytes(env), ed_pub, ml_pub)
