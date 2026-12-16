from __future__ import annotations

import os
import stat

import pytest
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

from kubona.cost.mandate import operator_key_from_env
from kubona.crypto import seal_secret_string
from kubona.crypto.keyring import (
    KeyRecord,
    Keyring,
    active_secret,
    resolve_ed25519_seed,
    verify_secrets,
)


def _seed(n: int) -> bytes:
    return bytes((i + n) % 256 for i in range(32))


def _pub(seed: bytes) -> str:
    return Ed25519PrivateKey.from_private_bytes(seed).public_key().public_bytes(
        encoding=serialization.Encoding.Raw, format=serialization.PublicFormat.Raw
    ).hex()


def _sealed_key(dirpath, kid: str, seed: bytes) -> str:
    path = dirpath / f"{kid}.key"
    path.write_text(seal_secret_string(seed.hex(), f"keyring:{kid}"))
    os.chmod(path, 0o600)
    return f"file:{path}"


def test_keyring_resolve_ed25519_operator_and_rotation(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_ENV", "")
    monkeypatch.setenv("KUBONA_SECRET_KEY", "77" * 32)
    seed1, seed2 = _seed(1), _seed(2)
    kr = Keyring()
    kr.register(KeyRecord(kid="op-1", purpose=["operator"], alg=["Ed25519"], owner="ops",
                          public_keys={"Ed25519": _pub(seed1)},
                          private_ref=_sealed_key(tmp_path, "op-1", seed1)))
    path = tmp_path / "keyring.json"
    kr.save(path)
    assert stat.S_IMODE(os.stat(path).st_mode) == 0o600
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path))
    monkeypatch.delenv("KUBONA_OPERATOR_PRIVKEY_HEX", raising=False)
    assert operator_key_from_env() == seed1
    assert resolve_ed25519_seed("operator", "KUBONA_OPERATOR_PRIVKEY_HEX") == seed1
    # Rotation: active signer changes, old key remains in verify set.
    kr.rotate("op-1", KeyRecord(kid="op-2", purpose=["operator"], alg=["Ed25519"], owner="ops",
                                public_keys={"Ed25519": _pub(seed2)},
                                private_ref=_sealed_key(tmp_path, "op-2", seed2)))
    kr.save(path)
    assert operator_key_from_env() == seed2
    # HMAC secret active/verify-only + env-seed import semantics.
    hmac_secret = "lease-secret-0123456789abcdefghijklmnop"
    hkey = tmp_path / "lease.key"
    hkey.write_text(seal_secret_string(hmac_secret, "keyring:lease-1"))
    os.chmod(hkey, 0o600)
    kr.register(KeyRecord(kid="lease-1", purpose=["lease"], alg=["HMAC-SHA256"], owner="ops",
                          private_ref=f"file:{hkey}"))
    kr.save(path)
    kid, secret = active_secret(path, "lease", "HMAC-SHA256")
    assert kid == "lease-1" and secret == hmac_secret
    all_secrets = verify_secrets(path, "lease", "HMAC-SHA256")
    assert all_secrets == {"lease-1": hmac_secret}
    kr.revoke("lease-1")
    kr.save(path)
    with pytest.raises(ValueError):
        active_secret(path, "lease", "HMAC-SHA256")


def test_keyring_fail_closed_public_key_permissions_and_env_ref(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_ENV", "production")
    monkeypatch.setenv("KUBONA_SECRET_KEY", "88" * 32)
    monkeypatch.delenv("KUBONA_ALLOW_ENV_SIGNING_KEYS", raising=False)
    seed = _seed(5)
    kr = Keyring()
    # Public-key mismatch refuses.
    kr.register(KeyRecord(kid="bad", purpose=["operator"], alg=["Ed25519"], owner="ops",
                          public_keys={"Ed25519": "00" * 32},
                          private_ref=_sealed_key(tmp_path, "bad", seed)))
    path = tmp_path / "kr-bad.json"
    kr.save(path)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path))
    with pytest.raises(ValueError, match="does not match recorded public key"):
        resolve_ed25519_seed("operator", "KUBONA_OPERATOR_PRIVKEY_HEX")
    # Unsafe file permissions refuse.
    kr2 = Keyring()
    keypath = tmp_path / "ok.key"
    keypath.write_text(seal_secret_string(seed.hex(), "keyring:ok"))
    os.chmod(keypath, 0o600)
    kr2.register(KeyRecord(kid="ok", purpose=["operator"], alg=["Ed25519"], owner="ops",
                           public_keys={"Ed25519": _pub(seed)}, private_ref=f"file:{keypath}"))
    path2 = tmp_path / "kr2.json"
    kr2.save(path2)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path2))
    assert resolve_ed25519_seed("operator", "KUBONA_OPERATOR_PRIVKEY_HEX") == seed
    os.chmod(keypath, 0o644)
    with pytest.raises(ValueError, match="unsafe permissions"):
        resolve_ed25519_seed("operator", "KUBONA_OPERATOR_PRIVKEY_HEX")
    # Unsealed file refused in production.
    os.chmod(keypath, 0o600)
    keypath.write_text(seed.hex())
    with pytest.raises(ValueError, match="unsealed"):
        resolve_ed25519_seed("operator", "KUBONA_OPERATOR_PRIVKEY_HEX")
    # env private_ref refused without break-glass, allowed with it.
    monkeypatch.setenv("MY_OP_SEED", seed.hex())
    kr3 = Keyring()
    kr3.register(KeyRecord(kid="env-1", purpose=["operator"], alg=["Ed25519"], owner="ops",
                           public_keys={"Ed25519": _pub(seed)}, private_ref="env:MY_OP_SEED"))
    path3 = tmp_path / "kr3.json"
    kr3.save(path3)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path3))
    with pytest.raises(ValueError, match="KUBONA_ALLOW_ENV_SIGNING_KEYS"):
        resolve_ed25519_seed("operator", "KUBONA_OPERATOR_PRIVKEY_HEX")
    monkeypatch.setenv("KUBONA_ALLOW_ENV_SIGNING_KEYS", "1")
    assert resolve_ed25519_seed("operator", "KUBONA_OPERATOR_PRIVKEY_HEX") == seed
    # Corrupt keyring fails closed (no env fallback).
    path3.write_text("corrupt")
    monkeypatch.setenv("KUBONA_OPERATOR_PRIVKEY_HEX", seed.hex())
    with pytest.raises(ValueError):
        resolve_ed25519_seed("operator", "KUBONA_OPERATOR_PRIVKEY_HEX")
