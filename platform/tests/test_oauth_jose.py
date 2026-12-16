"""OAuth JWT JOSE/keyring migration tests (EdDSA via vetted PyJWT).

RFC 9964 ML-DSA JOSE remains deferred until a released vetted library supports
it; these tests pin the vetted EdDSA adapter, kid propagation/rotation, legacy
kid-less readability, and algorithm-confusion/tamper fail-closed behavior.
"""

from __future__ import annotations

import base64
import json
import os
import time

import jwt as jose
import pytest

from kubona.crypto import (
    ed25519_from_seed,
    ed25519_public_bytes,
    generate_ed25519,
    seal_secret_string,
    sign_ed25519,
)
from kubona.crypto.keyring import KeyRecord, Keyring
from kubona.mcp.auth import AuthError
from kubona.security.oauth import OAuth2AccessTokenProvider, OAuth2TokenIssuer


def _b64(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def _header(token: str) -> dict:
    return json.loads(base64.urlsafe_b64decode(token.split(".")[0] + "=="))


def _legacy_token(priv, payload: dict) -> str:
    header = {"alg": "EdDSA", "typ": "JWT"}
    h = _b64(json.dumps(header, separators=(",", ":")).encode())
    p = _b64(json.dumps(payload, separators=(",", ":")).encode())
    sig = sign_ed25519(priv, f"{h}.{p}".encode())
    return f"{h}.{p}.{_b64(sig)}"


def _claim_payload(**overrides) -> dict:
    now = int(time.time())
    payload = {
        "iss": "https://idp.kubona.local",
        "aud": "kubona-gateway",
        "sub": "u",
        "role": "user",
        "scopes": ["cost:read"],
        "tenant": "default",
        "iat": now,
        "nbf": now,
        "exp": now + 300,
    }
    payload.update(overrides)
    return payload


def _keyring(tmp_path, kid: str, seed: bytes, *, status: str = "active") -> tuple[Keyring, str, str]:
    key_path = tmp_path / f"{kid}.key"
    key_path.write_text(seal_secret_string(seed.hex(), f"keyring:{kid}"))
    os.chmod(key_path, 0o600)
    pub = ed25519_public_bytes(ed25519_from_seed(seed).public_key()).hex()
    rec = KeyRecord(
        kid=kid, purpose=["oauth"], alg=["Ed25519"], owner="ops", status=status,
        public_keys={"Ed25519": pub}, private_ref=f"file:{key_path}",
    )
    return rec, pub, str(key_path)


def test_oauth_tokens_use_vetted_jose_and_kid_header():
    issuer = OAuth2TokenIssuer()
    token = issuer.issue("agent-1", role="agent", scopes=("execution:submit",))
    header = _header(token)
    assert header == {"alg": "EdDSA", "kid": issuer.kid, "typ": "JWT"}
    assert issuer.kid.startswith("ed25519-") and len(issuer.kid) == len("ed25519-") + 16
    p = OAuth2AccessTokenProvider(issuer).verify(token)
    assert p.sub == "agent-1" and p.scopes == ("execution:submit",)


def test_oauth_rejects_alg_confusion_wrong_typ_unknown_kid_and_tamper():
    issuer = OAuth2TokenIssuer()
    token = issuer.issue("u", scopes=("cost:read",))
    h, p, s = token.split(".")
    # alg=none / wrong typ over a validly signed payload must refuse.
    for header in ({"alg": "none", "typ": "JWT"}, {"alg": "EdDSA", "typ": "NOTJWT"}):
        forged = f"{_b64(json.dumps(header).encode())}.{p}.{s}"
        with pytest.raises(AuthError):
            issuer.decode(forged)
    # Unknown kid refuses before trusting any fallback key.
    bad_kid = _b64(json.dumps({"alg": "EdDSA", "typ": "JWT", "kid": "unknown"}).encode())
    with pytest.raises(AuthError, match="key id"):
        issuer.decode(f"{bad_kid}.{p}.{s}")
    # Tampered signature/payload and a foreign key fail closed.
    with pytest.raises(AuthError):
        issuer.decode(token + "x")
    other = OAuth2TokenIssuer(signing_key=generate_ed25519()[0])
    with pytest.raises(AuthError):
        issuer.decode(other.issue("u", scopes=("cost:read",)))
    # Same kid header but signed by a different key: signature must fail.
    wrong_sig = other.issue("u", scopes=("cost:read",))
    wh, wp, _ = wrong_sig.split(".")
    with pytest.raises(AuthError):
        issuer.decode(f"{h}.{wp}.{wrong_sig.split('.')[2]}")
    assert wh != h


def test_oauth_claims_fail_closed_for_expiry_nbf_issuer_audience_and_shapes():
    issuer = OAuth2TokenIssuer()
    # Craft tokens with the issuer's own key/kid to exercise claim policy
    # without sleeping or weakening the verifier.
    now = int(time.time())

    def signed(claims: dict) -> str:
        return jose.encode(claims, issuer._key, algorithm="EdDSA",
                           headers={"typ": "JWT", "kid": issuer.kid})

    with pytest.raises(AuthError, match="expired"):
        issuer.decode(signed(_claim_payload(exp=now - 1)))
    with pytest.raises(AuthError, match="not yet valid"):
        issuer.decode(signed(_claim_payload(nbf=now + 120)))
    for field, value in (("iss", "https://foreign.idp"), ("aud", "other-gateway")):
        with pytest.raises(AuthError):
            issuer.decode(signed(_claim_payload(**{field: value})))
    missing_exp = _claim_payload()
    del missing_exp["exp"]
    with pytest.raises(AuthError):
        issuer.decode(signed(missing_exp))
    with pytest.raises(AuthError):
        issuer.decode(signed(_claim_payload(scopes=["/etc/passwd"])))
    with pytest.raises(AuthError):
        issuer.decode(signed(_claim_payload(scopes=[])))
    # 60s nbf skew is allowed; expiry remains strict.
    assert issuer.decode(signed(_claim_payload(nbf=now + 30))).sub == "u"


def test_oauth_legacy_kidless_token_remains_readable():
    issuer = OAuth2TokenIssuer()
    stripped = _header(issuer.issue("u", scopes=("cost:read",)))
    assert stripped["kid"]
    # Recreate the pre-migration wire format: same key, no kid header.
    legacy = _legacy_token(issuer._key, _claim_payload())
    assert "kid" not in _header(legacy)
    assert issuer.decode(legacy).sub == "u"
    # A kid-less token signed by a foreign key still refuses (no downgrade).
    foreign_key, _ = generate_ed25519()
    with pytest.raises(AuthError):
        issuer.decode(_legacy_token(foreign_key, _claim_payload()))


def test_oauth_keyring_rotation_verify_only_and_revocation(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_SECRET_KEY", "99" * 32)
    monkeypatch.setenv("KUBONA_ENV", "")
    seed1 = bytes(range(1, 33))
    seed2 = bytes(range(33, 65))
    rec1, pub1, _ = _keyring(tmp_path, "oauth-1", seed1)
    kr = Keyring()
    kr.register(rec1)
    path = tmp_path / "keyring.json"
    kr.save(path)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path))

    issuer1 = OAuth2TokenIssuer()
    assert issuer1.kid == "oauth-1"
    old_token = issuer1.issue("u", scopes=("cost:read",))
    assert _header(old_token)["kid"] == "oauth-1"

    rec2, pub2, _ = _keyring(tmp_path, "oauth-2", seed2)
    assert pub1 != pub2
    # Manually rotate into the same keyring (old becomes verify-only).
    kr.rotate("oauth-1", rec2)
    kr.save(path)
    issuer2 = OAuth2TokenIssuer()
    assert issuer2.kid == "oauth-2"
    new_token = issuer2.issue("u", scopes=("cost:read",))
    assert _header(new_token)["kid"] == "oauth-2"
    assert issuer2.decode(old_token).sub == "u"  # verify-only key still validates
    assert issuer2.decode(new_token).sub == "u"

    kr.revoke("oauth-1")
    kr.save(path)
    issuer3 = OAuth2TokenIssuer()
    with pytest.raises(AuthError, match="key id"):
        issuer3.decode(old_token)
    assert issuer3.decode(new_token).sub == "u"


def test_oauth_keyring_fail_closed_on_missing_corrupt_or_mismatch(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_SECRET_KEY", "aa" * 32)
    monkeypatch.setenv("KUBONA_ENV", "production")
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(tmp_path / "missing.json"))
    with pytest.raises(AuthError):
        OAuth2TokenIssuer()
    # Existing keyring without an oauth purpose refuses instead of falling back.
    kr = Keyring()
    key = tmp_path / "other.key"
    key.write_text(seal_secret_string("11" * 32, "keyring:other"))
    os.chmod(key, 0o600)
    kr.register(KeyRecord(kid="other", purpose=["operator"], alg=["Ed25519"], owner="ops",
                          public_keys={"Ed25519": ed25519_public_bytes(
                              ed25519_from_seed(bytes.fromhex("11" * 32)).public_key()).hex()},
                          private_ref=f"file:{key}"))
    path = tmp_path / "other.json"
    kr.save(path)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path))
    with pytest.raises(AuthError):
        OAuth2TokenIssuer()
    # Corrupt keyring and public-key mismatch both fail closed.
    path.write_text("corrupt")
    with pytest.raises(AuthError):
        OAuth2TokenIssuer()
    bad_rec, _, _ = _keyring(tmp_path, "bad", bytes.fromhex("22" * 32))
    bad_rec.public_keys["Ed25519"] = "00" * 32
    kr2 = Keyring()
    kr2.register(bad_rec)
    bad_path = tmp_path / "bad.json"
    kr2.save(bad_path)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(bad_path))
    with pytest.raises(AuthError):
        OAuth2TokenIssuer()


def test_build_auth_uses_oauth_keyring_when_configured(tmp_path, monkeypatch):
    from kubona.run import build_auth

    monkeypatch.setenv("KUBONA_SECRET_KEY", "bb" * 32)
    monkeypatch.setenv("KUBONA_ENV", "")
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.setenv("KUBONA_AGENT_TOKENS_PATH", str(tmp_path / "agent_tokens.json"))
    rec, _, _ = _keyring(tmp_path, "oauth-run", bytes.fromhex("33" * 32))
    kr = Keyring()
    kr.register(rec)
    path = tmp_path / "keyring.json"
    kr.save(path)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path))
    issuer = OAuth2TokenIssuer()
    assert issuer.kid == "oauth-run"
    token = issuer.issue("op", role="operator", scopes=("control:read",), tenant="lab-a")
    principal = build_auth().verify(token)
    assert principal.sub == "op" and principal.tenant == "lab-a"
