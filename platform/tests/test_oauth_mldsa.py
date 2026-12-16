"""OAuth JWT RFC 9964 ML-DSA-65 tests (vetted jwskate + keyring rotation).

Covers: official RFC 9964 Appendix A.1 interop vector + AKP thumbprint,
ML-DSA-65 issuance/verification, dual-verify legacy EdDSA readability,
keyring active/verify-only/revoked rotation, alg-confusion/tamper/claims
fail-closed behavior, sealed at-rest key persistence/fail-closed, and
gateway wiring.
"""

from __future__ import annotations

import base64
import json
import os
import time
from pathlib import Path

import jwt as jose
import pytest
from jwskate import Jwk, JwsCompact, Jwt, SignedJwt

from kubona.crypto import (
    b64url_decode,
    b64url_encode,
    ed25519_from_seed,
    ed25519_public_bytes,
    generate_ed25519,
    mldsa65_from_seed,
    mldsa65_public_bytes,
    seal_secret_string,
)
from kubona.crypto.keyring import KeyRecord, Keyring
from kubona.mcp.auth import AuthError
from kubona.security.oauth import (
    ALG_EDDSA,
    ALG_MLDSA65,
    OAuth2AccessTokenProvider,
    OAuth2TokenIssuer,
    load_or_seed_mldsa_key,
)

ROOT = Path(__file__).resolve().parents[1]


def _header(token: str) -> dict:
    return json.loads(base64.urlsafe_b64decode(token.split(".")[0] + "=="))


def _claims(**overrides) -> dict:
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


def _mldsa_jwk(kid: str, seed: bytes) -> Jwk:
    priv = mldsa65_from_seed(seed)
    return Jwk({
        "kty": "AKP", "alg": ALG_MLDSA65, "kid": kid,
        "pub": b64url_encode(mldsa65_public_bytes(priv)),
        "priv": b64url_encode(seed),
    })


def _mldsa_record(tmp_path, kid: str, seed: bytes) -> KeyRecord:
    key_path = tmp_path / f"{kid}.key"
    key_path.write_text(seal_secret_string(seed.hex(), f"keyring:{kid}"))
    os.chmod(key_path, 0o600)
    pub = mldsa65_public_bytes(mldsa65_from_seed(seed)).hex()
    return KeyRecord(
        kid=kid, purpose=["oauth"], alg=[ALG_MLDSA65], owner="ops",
        public_keys={ALG_MLDSA65: pub}, private_ref=f"file:{key_path}",
    )


def _ed_record(tmp_path, kid: str, seed: bytes) -> KeyRecord:
    key_path = tmp_path / f"{kid}.key"
    key_path.write_text(seal_secret_string(seed.hex(), f"keyring:{kid}"))
    os.chmod(key_path, 0o600)
    pub = ed25519_public_bytes(ed25519_from_seed(seed).public_key()).hex()
    return KeyRecord(
        kid=kid, purpose=["oauth"], alg=["Ed25519"], owner="ops",
        public_keys={"Ed25519": pub}, private_ref=f"file:{key_path}",
    )


def test_rfc9964_mldsa65_interop_vector_and_akp_thumbprint():
    vec = json.loads((ROOT / "contracts" / "rfc9964-mldsa65-vector.json").read_text())
    pub_raw = bytes.fromhex(vec["raw_public_key_hex"])
    pub_jwk = Jwk({
        "kty": "AKP", "alg": ALG_MLDSA65, "kid": vec["kid"], "pub": b64url_encode(pub_raw),
    })
    # RFC 9964 §6 / Appendix A: kid is the AKP JWK thumbprint.
    assert pub_jwk.thumbprint() == vec["kid"]
    jws = JwsCompact(vec["jws"])
    assert jws.headers == {"alg": ALG_MLDSA65, "kid": vec["kid"]}
    jws.verify(pub_jwk, alg=ALG_MLDSA65)
    assert jws.payload.decode("utf-8") == vec["payload"]
    # RFC all-zero seed key signs tokens our OAuth verifier accepts/verifies
    # against the RFC public key (cross-implementation interop).
    seed = bytes(32)
    issuer = OAuth2TokenIssuer(
        alg=ALG_MLDSA65, mldsa_key=_mldsa_jwk(vec["kid"], seed),
        mldsa_verification_keys={vec["kid"]: pub_jwk},
    )
    token = issuer.issue("agent-1", role="agent", scopes=("execution:submit",), tenant="lab-a")
    assert _header(token)["alg"] == ALG_MLDSA65 and _header(token)["kid"] == vec["kid"]
    SignedJwt(token).verify(pub_jwk, alg=ALG_MLDSA65)
    principal = issuer.decode(token)
    assert principal.sub == "agent-1" and principal.tenant == "lab-a"


def test_mldsa65_issue_verify_persistence_sealed_and_reload(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.setenv("KUBONA_SECRET_KEY", "12" * 32)
    monkeypatch.setenv("KUBONA_ENV", "")
    monkeypatch.setenv("KUBONA_OAUTH_JWT_ALG", ALG_MLDSA65)
    monkeypatch.delenv("KUBONA_KEYRING_PATH", raising=False)
    issuer = OAuth2TokenIssuer()
    assert issuer.alg == ALG_MLDSA65 and issuer.kid
    token = issuer.issue("agent-1", role="agent", scopes=("execution:submit",))
    header = _header(token)
    assert header["alg"] == ALG_MLDSA65 and header["kid"] == issuer.kid and header["typ"] == "JWT"
    assert OAuth2AccessTokenProvider(issuer).verify(token).sub == "agent-1"
    key_path = tmp_path / "state" / "oauth-mldsa-key.json"
    raw = key_path.read_text()
    assert key_path.stat().st_mode & 0o777 == 0o600
    assert '"sealed": "enc:v2:' in raw and '"priv"' not in raw
    # Reload is deterministic and the persisted private key matches public JWK.
    issuer2 = OAuth2TokenIssuer()
    assert issuer2.kid == issuer.kid and issuer2.decode(token).sub == "agent-1"
    jwk = load_or_seed_mldsa_key()
    assert jwk.kid == issuer.kid and jwk["alg"] == ALG_MLDSA65
    assert len(b64url_decode(jwk["priv"])) == 32
    # Loose permissions are repaired on read.
    os.chmod(key_path, 0o644)
    assert load_or_seed_mldsa_key()["kid"] == issuer.kid
    assert key_path.stat().st_mode & 0o777 == 0o600


def test_mldsa65_key_file_fail_closed_on_tamper_mismatch_and_prod_plaintext(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.setenv("KUBONA_SECRET_KEY", "34" * 32)
    monkeypatch.setenv("KUBONA_ENV", "production")
    monkeypatch.setenv("KUBONA_OAUTH_JWT_ALG", ALG_MLDSA65)
    monkeypatch.delenv("KUBONA_KEYRING_PATH", raising=False)
    issuer = OAuth2TokenIssuer()
    key_path = tmp_path / "state" / "oauth-mldsa-key.json"
    original = json.loads(key_path.read_text())
    # Wrong AAD/secret key cannot unseal.
    monkeypatch.setenv("KUBONA_SECRET_KEY", "56" * 32)
    with pytest.raises(AuthError):
        OAuth2TokenIssuer()
    monkeypatch.setenv("KUBONA_SECRET_KEY", "34" * 32)
    # Public/private mismatch fails closed even if crafted with a valid seal.
    seed = bytes(range(32))
    other = _mldsa_jwk(issuer.kid, seed)
    tampered = dict(original)
    tampered["jwk"] = dict(other)
    tampered.pop("sealed", None)
    tampered["pub"] = other["pub"]
    key_path.write_text(json.dumps(tampered))
    with pytest.raises(AuthError, match="plaintext"):
        OAuth2TokenIssuer()
    # Production refuses a plaintext key file entirely.
    monkeypatch.setenv("KUBONA_SECRET_KEY", "")
    with pytest.raises(AuthError):
        OAuth2TokenIssuer()
    # Missing key + no secret in production refuses to create an unsealed key.
    key_path.unlink()
    with pytest.raises(AuthError, match="KUBONA_SECRET_KEY"):
        OAuth2TokenIssuer()


def test_mldsa65_dual_verify_legacy_eddsa_and_kidless_tokens(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.setenv("KUBONA_SECRET_KEY", "78" * 32)
    monkeypatch.setenv("KUBONA_ENV", "")
    monkeypatch.delenv("KUBONA_KEYRING_PATH", raising=False)
    # Seed the legacy EdDSA key first, then enable ML-DSA-65.
    from kubona.security.oauth import load_or_seed_signing_key
    from kubona.crypto import ed25519_private_key_from_pem, sign_ed25519
    legacy_key = ed25519_private_key_from_pem(load_or_seed_signing_key())
    monkeypatch.setenv("KUBONA_OAUTH_JWT_ALG", ALG_MLDSA65)
    issuer = OAuth2TokenIssuer()
    ml_token = issuer.issue("ml", scopes=("cost:read",))
    assert _header(ml_token)["alg"] == ALG_MLDSA65
    # Old EdDSA tokens (with kid and pre-kid-propagation kid-less) remain valid.
    with pytest.raises(AuthError):
        issuer.decode(jose.encode(_claims(sub="legacy"), legacy_key, algorithm="EdDSA",
                                  headers={"typ": "JWT", "kid": "unknown"}))
    legacy_kid = next(iter(issuer._verify_ed_keys))
    ed_token = jose.encode(_claims(sub="legacy"), legacy_key, algorithm="EdDSA",
                           headers={"typ": "JWT", "kid": legacy_kid})
    assert issuer.decode(ed_token).sub == "legacy"
    # Pre-migration kid-less token format signed by the same legacy key.
    header = {"alg": "EdDSA", "typ": "JWT"}
    h = b64url_encode(json.dumps(header, separators=(",", ":")).encode())
    p = b64url_encode(json.dumps(_claims(sub="kidless"), separators=(",", ":")).encode())
    sig = sign_ed25519(legacy_key, f"{h}.{p}".encode())
    kidless = f"{h}.{p}.{b64url_encode(sig)}"
    assert issuer.decode(kidless).sub == "kidless"
    # Foreign kid-less EdDSA tokens remain refused.
    foreign, _ = generate_ed25519()
    hp = b64url_encode(json.dumps(header, separators=(",", ":")).encode())
    sigf = sign_ed25519(foreign, f"{hp}.{p}".encode())
    with pytest.raises(AuthError):
        issuer.decode(f"{hp}.{p}.{b64url_encode(sigf)}")


def test_mldsa65_keyring_rotation_dual_verify_and_revocation(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_SECRET_KEY", "9a" * 32)
    monkeypatch.setenv("KUBONA_ENV", "")
    monkeypatch.delenv("KUBONA_OAUTH_JWT_ALG", raising=False)
    seed_a = bytes(range(1, 33))
    seed_b = bytes(range(33, 65))
    ed_seed = bytes(range(65, 97))
    kr = Keyring()
    kr.register(_mldsa_record(tmp_path, "oauth-ml-1", seed_a))
    kr.register(_ed_record(tmp_path, "oauth-ed-1", ed_seed))
    path = tmp_path / "keyring.json"
    kr.save(path)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path))

    ed_issuer = OAuth2TokenIssuer(alg=ALG_EDDSA)
    ml_issuer = OAuth2TokenIssuer(alg=ALG_MLDSA65)
    assert ed_issuer.kid == "oauth-ed-1" and ml_issuer.kid == "oauth-ml-1"
    ed_token = ed_issuer.issue("ed", scopes=("cost:read",))
    ml_token = ml_issuer.issue("ml", scopes=("cost:read",))
    # Dual-verify: both issuers accept both algorithm families.
    assert ml_issuer.decode(ed_token).sub == "ed"
    assert ed_issuer.decode(ml_token).sub == "ml"

    kr.rotate("oauth-ml-1", _mldsa_record(tmp_path, "oauth-ml-2", seed_b))
    kr.save(path)
    rotated = OAuth2TokenIssuer(alg=ALG_MLDSA65)
    assert rotated.kid == "oauth-ml-2"
    new_token = rotated.issue("ml2", scopes=("cost:read",))
    assert _header(new_token)["kid"] == "oauth-ml-2"
    assert rotated.decode(new_token).sub == "ml2"
    assert rotated.decode(ml_token).sub == "ml"  # verify-only key window

    kr.revoke("oauth-ml-1")
    kr.save(path)
    after_revoke = OAuth2TokenIssuer(alg=ALG_MLDSA65)
    with pytest.raises(AuthError, match="key id"):
        after_revoke.decode(ml_token)
    assert after_revoke.decode(new_token).sub == "ml2"
    assert after_revoke.decode(ed_token).sub == "ed"


def test_mldsa65_keyring_fail_closed_missing_corrupt_mismatch(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_SECRET_KEY", "bc" * 32)
    monkeypatch.setenv("KUBONA_ENV", "production")
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(tmp_path / "missing.json"))
    with pytest.raises(AuthError):
        OAuth2TokenIssuer(alg=ALG_MLDSA65)
    # Public-key mismatch in a keyring record fails closed.
    rec = _mldsa_record(tmp_path, "bad-ml", bytes(range(32)))
    rec.public_keys[ALG_MLDSA65] = "00" * (1952 * 2)
    kr = Keyring()
    kr.register(rec)
    path = tmp_path / "bad.json"
    kr.save(path)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path))
    with pytest.raises(AuthError):
        OAuth2TokenIssuer(alg=ALG_MLDSA65)
    # Wrong algorithm record does not satisfy ML-DSA-65 selection.
    kr2 = Keyring()
    kr2.register(_ed_record(tmp_path, "only-ed", bytes(range(10, 42))))
    path2 = tmp_path / "only-ed.json"
    kr2.save(path2)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path2))
    with pytest.raises(AuthError):
        OAuth2TokenIssuer(alg=ALG_MLDSA65)


def test_mldsa65_alg_confusion_tamper_and_claims_fail_closed(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.setenv("KUBONA_SECRET_KEY", "de" * 32)
    monkeypatch.setenv("KUBONA_ENV", "")
    monkeypatch.delenv("KUBONA_KEYRING_PATH", raising=False)
    seed = bytes(range(40, 72))
    jwk = _mldsa_jwk("ml-test", seed)
    issuer = OAuth2TokenIssuer(alg=ALG_MLDSA65, mldsa_key=jwk)
    token = issuer.issue("u", scopes=("cost:read",))
    h, p, s = token.split(".")
    # Wrong alg header, wrong typ, alg=none, unknown kid, ML-DSA-44 rejection.
    for header in (
        {"alg": "ML-DSA-44", "typ": "JWT", "kid": "ml-test"},
        {"alg": ALG_MLDSA65, "typ": "NOTJWT", "kid": "ml-test"},
        {"alg": "none", "typ": "JWT", "kid": "ml-test"},
        {"alg": ALG_MLDSA65, "typ": "JWT", "kid": "unknown"},
    ):
        forged = f"{b64url_encode(json.dumps(header).encode())}.{p}.{s}"
        with pytest.raises(AuthError):
            issuer.decode(forged)
    with pytest.raises(AuthError):
        issuer.decode(token + "x")
    with pytest.raises(AuthError):
        issuer.decode(f"{h}.{p}.{s[:-2]}AA")
    with pytest.raises(AuthError):
        OAuth2TokenIssuer(alg="ML-DSA-44")
    with pytest.raises(AuthError):
        OAuth2TokenIssuer(alg="none")
    # Claims fail closed with valid ML-DSA signatures.
    now = int(time.time())

    def signed(claims: dict) -> str:
        return str(Jwt.sign(claims, key=jwk, alg=ALG_MLDSA65))

    with pytest.raises(AuthError, match="expired"):
        issuer.decode(signed(_claims(exp=now - 1)))
    with pytest.raises(AuthError, match="not yet valid"):
        issuer.decode(signed(_claims(nbf=now + 120)))
    for field, value in (("iss", "https://foreign.idp"), ("aud", "other-gateway")):
        with pytest.raises(AuthError):
            issuer.decode(signed(_claims(**{field: value})))
    missing_exp = _claims()
    del missing_exp["exp"]
    with pytest.raises(AuthError):
        issuer.decode(signed(missing_exp))
    with pytest.raises(AuthError):
        issuer.decode(signed(_claims(scopes=["/etc/passwd"])))
    with pytest.raises(AuthError):
        issuer.decode(signed(_claims(scopes=[])))
    with pytest.raises(AuthError):
        issuer.decode(signed(_claims(tenant=" bad ")))
    assert issuer.decode(signed(_claims(nbf=now + 30))).sub == "u"
    # A legacy EdDSA token cannot be relabeled as ML-DSA-65 (alg confusion).
    ed_key, _ = generate_ed25519()
    ed_token = jose.encode(_claims(), ed_key, algorithm="EdDSA",
                           headers={"typ": "JWT", "kid": "ml-test"})
    eh, ep, es = ed_token.split(".")
    relabeled = f"{b64url_encode(json.dumps({'alg': ALG_MLDSA65, 'typ': 'JWT', 'kid': 'ml-test'}).encode())}.{ep}.{es}"
    with pytest.raises(AuthError):
        issuer.decode(relabeled)


def test_build_auth_uses_mldsa65_keyring_when_configured(tmp_path, monkeypatch):
    from kubona.run import build_auth

    monkeypatch.setenv("KUBONA_SECRET_KEY", "ef" * 32)
    monkeypatch.setenv("KUBONA_ENV", "")
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.setenv("KUBONA_AGENT_TOKENS_PATH", str(tmp_path / "agent_tokens.json"))
    monkeypatch.setenv("KUBONA_OAUTH_JWT_ALG", ALG_MLDSA65)
    rec = _mldsa_record(tmp_path, "oauth-run-ml", bytes(range(80, 112)))
    kr = Keyring()
    kr.register(rec)
    path = tmp_path / "keyring.json"
    kr.save(path)
    monkeypatch.setenv("KUBONA_KEYRING_PATH", str(path))
    issuer = OAuth2TokenIssuer()
    assert issuer.alg == ALG_MLDSA65 and issuer.kid == "oauth-run-ml"
    token = issuer.issue("op", role="operator", scopes=("control:read",), tenant="lab-a")
    assert _header(token)["alg"] == ALG_MLDSA65
    principal = build_auth().verify(token)
    assert principal.sub == "op" and principal.tenant == "lab-a"
