"""Hybrid post-quantum transport — X25519 + ML-KEM768 (FIPS 203).

The Phase-0 'cryptographic agility' decision pays off here: the transport is a
swappable suite. This suite is the X25519MLKEM768 hybrid pattern: both a
classical ECDH (X25519) and a post-quantum KEM (ML-KEM-768) contribute shared
secrets, combined with HKDF-SHA256 (domain-separated, canonically key-bound)
into AES-256-GCM session keys — so the channel is secure even if one of the two
is broken (harvest-now-decrypt-later mitigation, wiki security-and-pqc).

Handshake: initiator sends (its hybrid pubkey, ML-KEM ciphertext); both sides
derive the same session key. Every ciphertext carries its own fresh 96-bit
nonce, so both directions share one key safely (random-nonce GCM).

DEPRECATED / NON-PRODUCTION (PQC plan Phase 1.1): this hand-written stand-in
is retained for compatibility tests only. Production transport is hybrid TLS
(X25519MLKEM768) + opaque server-side tokens; the legacy handshake refuses in
KUBONA_ENV=production. Parsing is strict (exact lengths, no trailing bytes)
and HKDF transcript-binds both public keys + the ML-KEM ciphertext.
"""

from __future__ import annotations

import os
from dataclasses import dataclass

from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import mlkem, x25519
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

HYBRID_SUITE = "X25519+MLKEM768"
_KEM_CONTEXT = b"kubona-hybrid-transport-v2"


class TransportError(RuntimeError):
    pass


@dataclass
class HybridKeyPair:
    """One party's hybrid identity: an X25519 key + an ML-KEM768 key."""

    x25519_priv: x25519.X25519PrivateKey
    mlkem_priv: mlkem.MLKEM768PrivateKey

    @classmethod
    def generate(cls) -> "HybridKeyPair":
        return cls(x25519.X25519PrivateKey.generate(), mlkem.MLKEM768PrivateKey.generate())

    def public_bytes(self) -> bytes:
        x = self.x25519_priv.public_key().public_bytes(
            serialization.Encoding.Raw, serialization.PublicFormat.Raw)
        m = self.mlkem_priv.public_key().public_bytes(
            serialization.Encoding.Raw, serialization.PublicFormat.Raw)
        return len(x).to_bytes(2, "big") + x + len(m).to_bytes(2, "big") + m

    @classmethod
    def from_public_bytes(cls, data: bytes) -> "HybridPublic":
        # Strict frame: u16 len1 + 32-byte X25519 + u16 len2 + 1184-byte ML-KEM.
        if not isinstance(data, (bytes, bytearray)) or len(data) != 2 + 32 + 2 + 1184:
            raise TransportError("malformed hybrid public key frame length")
        raw = bytes(data)
        n1 = int.from_bytes(raw[:2], "big")
        if n1 != 32:
            raise TransportError("malformed X25519 public key length")
        x = raw[2:34]
        rest = raw[34:]
        n2 = int.from_bytes(rest[:2], "big")
        if n2 != 1184 or len(rest) != 2 + 1184:
            raise TransportError("malformed ML-KEM-768 public key length")
        try:
            return HybridPublic(x=x25519.X25519PublicKey.from_public_bytes(x),
                                m=mlkem.MLKEM768PublicKey.from_public_bytes(rest[2:]))
        except Exception as e:  # noqa: BLE001 - uniform parse refusal
            raise TransportError("malformed hybrid public key") from e


@dataclass(frozen=True)
class HybridPublic:
    x: x25519.X25519PublicKey
    m: mlkem.MLKEM768PublicKey


class HybridSession:
    """Established hybrid channel (both directions share one derived key)."""

    def __init__(self, aead_key: bytes, peer_id: bytes):
        self._aead = AESGCM(aead_key)
        self.peer_id = peer_id
        self.suite = HYBRID_SUITE
        # Envelope replay registry (W0.14): nonce hex -> exp. Lives on the
        # session (the long-lived object), NOT on per-request RPC wrappers —
        # a fresh wrapper per request would forget spent nonces and accept
        # replays. Only the unwrap (server) side records here.
        self.envelope_nonces: dict[str, float] = {}

    def encrypt(self, plaintext: bytes, aad: bytes = b"") -> bytes:
        nonce = os.urandom(12)
        return nonce + self._aead.encrypt(nonce, plaintext, aad)

    def decrypt(self, ciphertext: bytes, aad: bytes = b"") -> bytes:
        try:
            nonce, body = ciphertext[:12], ciphertext[12:]
            return self._aead.decrypt(nonce, body, aad)
        except Exception as e:  # InvalidTag / truncation
            raise TransportError("decryption failed (tampered ciphertext or wrong key)") from e


def _combine(ss_classical: bytes, ss_pqc: bytes, pub_a: bytes, pub_b: bytes, ct: bytes) -> bytes:
    """HKDF-SHA384 over both secrets, transcript-bound to both public keys
    and the ML-KEM ciphertext (prevents ciphertext splice/replay cross-talk)."""
    if len(ss_classical) != 32 or len(ss_pqc) != 32 or not isinstance(ct, (bytes, bytearray)):
        raise TransportError("malformed hybrid handshake material")
    ct = bytes(ct)
    if len(ct) != 1088:
        raise TransportError("malformed ML-KEM ciphertext length")
    lo, hi = sorted([bytes(pub_a), bytes(pub_b)])
    info = (_KEM_CONTEXT + len(lo).to_bytes(2, "big") + lo + len(hi).to_bytes(2, "big") + hi
            + len(ct).to_bytes(2, "big") + ct)
    return HKDF(algorithm=hashes.SHA384(), length=32, salt=None, info=info).derive(ss_classical + ss_pqc)


def _refuse_production() -> None:
    if os.environ.get("KUBONA_ENV", "").strip().lower() == "production":
        raise TransportError(
            "legacy hybrid handshake is disabled in production: use hybrid TLS + opaque tokens"
        )


def handshake_initiator(my_kp: HybridKeyPair, peer_pub_bytes: bytes) -> tuple[HybridSession, bytes]:
    """Initiator: returns (session, mlkem_ciphertext to send to the responder)."""
    _refuse_production()
    peer = HybridKeyPair.from_public_bytes(peer_pub_bytes)
    ss_x = my_kp.x25519_priv.exchange(peer.x)
    ss_m, ct = peer.m.encapsulate()  # returns (shared_secret, ciphertext)
    key = _combine(ss_x, ss_m, my_kp.public_bytes(), peer_pub_bytes, ct)
    return HybridSession(key, peer_id=peer_pub_bytes), ct


def handshake_responder(my_kp: HybridKeyPair, peer_pub_bytes: bytes, ct: bytes) -> HybridSession:
    """Responder: completes the handshake with the initiator's pubkey + ciphertext."""
    _refuse_production()
    peer = HybridKeyPair.from_public_bytes(peer_pub_bytes)
    ss_x = my_kp.x25519_priv.exchange(peer.x)
    ss_m = my_kp.mlkem_priv.decapsulate(ct)
    key = _combine(ss_x, ss_m, peer_pub_bytes, my_kp.public_bytes(), ct)
    return HybridSession(key, peer_id=peer_pub_bytes)
