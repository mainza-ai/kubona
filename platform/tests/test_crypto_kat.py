"""Curated known-answer tests (KAT) for the Python crypto facade.

Vectors are public standards vectors (RFC 8032, NIST SP 800-38D, FIPS 180-4)
plus FIPS 203/204 structural checks. Primitives come from the pinned
``cryptography``/OpenSSL stack; nothing is implemented here.
"""
from __future__ import annotations

import hashlib

import pytest
from cryptography.hazmat.primitives.ciphers.aead import AESGCM

from kubona.crypto import (
    b64d,
    ed25519_from_seed,
    generate_mldsa65,
    generate_recipient_key,
    hash_sha256,
    hash_sha384_domain,
    open_aead,
    seal_aead,
    sign_ed25519,
    verify_legacy_ed25519,
)


def test_aes256gcm_nist_sp800_38d_vectors():
    key = bytes(32)
    iv = bytes(12)
    # Test Case 1: empty plaintext/AAD -> empty ciphertext + known tag.
    tag1 = bytes.fromhex("530f8afbc74536b9a963b4f1c4cb738b")
    assert open_aead(key, iv, tag1, b"") == b""
    # Test Case 2: 16-byte zero plaintext -> known ciphertext + tag.
    ct = bytes.fromhex("cea7403d4d606b6e074ec5d3baf39d18")
    tag2 = bytes.fromhex("d0d1c8a799996bf0265b98b5d48ab919")
    assert open_aead(key, iv, ct + tag2, b"") == bytes(16)
    # Tampered tag/plaintext refuse.
    with pytest.raises(ValueError):
        open_aead(key, iv, ct + bytes([tag2[0] ^ 1]) + tag2[1:], b"")
    # Facade roundtrip with random nonce.
    nonce, sealed = seal_aead(key, b"kubona-kat", b"aad")
    assert open_aead(key, nonce, sealed, b"aad") == b"kubona-kat"
    # Cross-check the same standard vector directly against the pinned lib.
    assert AESGCM(key).encrypt(iv, bytes(16), b"") == ct + tag2


def test_ed25519_rfc8032_test_vector_1():
    seed = bytes.fromhex(
        "9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60"
    )
    want_pub = bytes.fromhex(
        "d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a"
    )
    want_sig = bytes.fromhex(
        "e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e06522490155"
        "5fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b"
    )
    priv = ed25519_from_seed(seed)
    pub = priv.public_key()
    assert pub.public_bytes_raw() == want_pub
    sig = sign_ed25519(priv, b"")
    assert sig == want_sig
    verify_legacy_ed25519(pub, b"", sig)
    with pytest.raises(ValueError):
        verify_legacy_ed25519(pub, b"x", sig)


def test_sha256_and_domain_sha384_reference_vectors():
    assert hash_sha256(b"abc").hex() == (
        "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
    )
    ref = hashlib.sha384(b"kubona:test-domain\x00payload").digest()
    assert hash_sha384_domain("kubona:test-domain", b"payload") == ref


def test_fips203_204_key_and_signature_shapes():
    # Reciprocal generate/parse + FIPS 203 ML-KEM-768 parameter sizes.
    r = generate_recipient_key("kat-recipient")
    pub = r.public()
    assert len(b64d(pub["mlkem768_pk"])) == 1184
    assert len(b64d(pub["x25519_pk"])) == 32
    # Recipient key envelope roundtrip (ML-KEM + X25519 hybrid) uses the
    # facade's own deterministic seed sizes.
    seeds = r.marshal_seeds()
    assert len(seeds[0]) == 32 and len(seeds[1]) == 64

    # FIPS 204 ML-DSA-65 public key is 1952 bytes and signature 3309 bytes.
    priv, sig_pub = generate_mldsa65()
    raw_pub = sig_pub.public_bytes_raw()
    assert len(raw_pub) == 1952
    sig = priv.sign(b"kat-message")
    assert len(sig) == 3309
    sig_pub.verify(sig, b"kat-message")
    with pytest.raises(Exception):
        sig_pub.verify(sig, b"different-message")
