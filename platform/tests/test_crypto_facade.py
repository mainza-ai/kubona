"""Facade roundtrip/tamper tests and cross-language vectors (PQC Phase 1.1)."""
from __future__ import annotations

import json
from pathlib import Path

import pytest

from kubona.crypto import ALG_ED25519, ALG_MLDSA65
from kubona.crypto import (
    b64, b64d, generate_ed25519, generate_mldsa65, generate_recipient_key,
    open_envelope, parse_recipient_key, seal_envelope_with_signature,
    sign_dual, verify_dual, verify_envelope_signature, verify_legacy_ed25519,
    TransparencyLog, verify_inclusion, verify_consistency, verify_checkpoint,
    Keyring, KeyRecord, sign_ed25519,
)
from kubona.crypto.kem import seal_envelope, RecipientKey

VECTORS = Path(__file__).resolve().parents[1] / "contracts" / "crypto-vectors.json"


def test_hybrid_envelope_roundtrip_and_tamper():
    a = generate_recipient_key("alice-1")
    b = generate_recipient_key("bob-1")
    aad = {"tenant": "lab-a", "bundle_id": "exp_1", "purpose": "experiment-bundle"}
    env = seal_envelope(b"secret payload", aad, [a.public(), b.public()])
    for r in (a, b):
        assert open_envelope(env, r) == b"secret payload"
    # wrong kid refuses
    wrong = RecipientKey("mallory", a.x25519, a.mlkem)
    with pytest.raises(ValueError):
        open_envelope(env, wrong)
    # tampered ciphertext/AAD/suite/version refuse
    cp = json.loads(json.dumps(env))
    ct = bytearray(b64d(cp["ciphertext"]))
    ct[0] ^= 0x80
    cp["ciphertext"] = b64(bytes(ct))
    with pytest.raises(ValueError):
        open_envelope(cp, a)
    cp = json.loads(json.dumps(env))
    cp["aad"]["tenant"] = "lab-b"
    with pytest.raises(ValueError):
        open_envelope(cp, a)
    cp = json.loads(json.dumps(env))
    cp["suite"] += "-downgrade"
    with pytest.raises(ValueError):
        open_envelope(cp, a)
    cp = json.loads(json.dumps(env))
    cp["v"] = 2
    with pytest.raises(ValueError):
        open_envelope(cp, a)


def test_dual_signal_envelope_and_legacy():
    ed_priv, ed_pub = generate_ed25519()
    ml_priv, ml_pub = generate_mldsa65()
    payload = b'{"run_id":"run-1"}'
    env = sign_dual("kubona:run-manifest:v1", payload, "rev-1", ed_priv, ml_priv)
    verify_dual(env, payload, ed_pub, ml_pub)
    # both signatures required
    only_ed = dict(env)
    only_ed["alg"] = [ALG_ED25519]
    only_ed["sigs"] = {ALG_ED25519: env["sigs"][ALG_ED25519]}
    with pytest.raises(ValueError):
        verify_dual(only_ed, payload, ed_pub, ml_pub)
    with pytest.raises(ValueError):
        verify_dual(env, b'{"run_id":"run-2"}', ed_pub, ml_pub)
    _, other_ml = generate_mldsa65()
    with pytest.raises(ValueError):
        verify_dual(env, payload, ed_pub, other_ml)
    sig = sign_ed25519(ed_priv, payload)
    verify_legacy_ed25519(ed_pub, payload, sig)
    with pytest.raises(ValueError):
        verify_legacy_ed25519(ed_pub, b"other", sig)


def test_signed_envelope_and_merkle_log():
    r = generate_recipient_key("r1")
    ed_priv, ed_pub = generate_ed25519()
    ml_priv, ml_pub = generate_mldsa65()
    env = seal_envelope_with_signature(b"hi", {"tenant": "lab"}, [r.public()],
                                       "sender-1", ed_priv, ml_priv)
    verify_envelope_signature(env, ed_pub, ml_pub)
    env["aad"]["tenant"] = "lab-x"
    with pytest.raises(ValueError):
        verify_envelope_signature(env, ed_pub, ml_pub)

    log = TransparencyLog()
    for i in range(9):
        log.append(bytes([i]))
    root = log.root()
    for idx in (0, 3, 8):
        proof = log.inclusion_proof(idx)
        verify_inclusion(log.hex[idx], idx, len(log.leaves), proof, root)
        with pytest.raises(ValueError):
            verify_inclusion(log.hex[(idx + 1) % len(log.leaves)], idx, len(log.leaves), proof, root)
    small = TransparencyLog()
    for i in range(5):
        small.append(bytes([i]))
    proof = log.consistency_proof(5)
    verify_consistency(5, small.root(), 9, root, proof)
    with pytest.raises(ValueError):
        verify_consistency(5, small.root(), 9, "0" * 64, proof)
    cp = log.sign_checkpoint("audit-1", ed_priv, ml_priv)
    verify_checkpoint(cp, ed_pub, ml_pub)
    cp["root"] = "0" * 64
    with pytest.raises(ValueError):
        verify_checkpoint(cp, ed_pub, ml_pub)


def test_keyring_rotation_and_revocation(tmp_path):
    kr = Keyring()
    kr.register(KeyRecord("k1", ["sign"], [ALG_ED25519, ALG_MLDSA65], "tenant:a",
                          {"Ed25519": "aa"}))
    with pytest.raises(ValueError):
        kr.register(KeyRecord("k1", ["sign"], [ALG_ED25519], "tenant:a"))
    assert kr.active_for("sign", ALG_MLDSA65).kid == "k1"
    kr.rotate("k1", KeyRecord("k2", ["sign"], [ALG_ED25519, ALG_MLDSA65], "tenant:a",
                              {"Ed25519": "bb"}))
    assert kr.active_for("sign", ALG_MLDSA65).kid == "k2"
    assert kr.keys["k1"].status == "verify-only"
    kr.revoke("k2")
    with pytest.raises(ValueError):
        kr.active_for("sign", ALG_MLDSA65)
    p = tmp_path / "keyring.json"
    kr.save(p)
    assert p.stat().st_mode & 0o777 == 0o600
    assert Keyring.load(p).keys["k1"].status == "verify-only"


def test_cross_language_vectors():
    if not VECTORS.exists():
        pytest.skip("crypto vectors not generated yet")
    vec = json.loads(VECTORS.read_text())
    # Signed envelope generated by Go must decrypt/verify in Python.
    sig = vec["signature"]
    ed_pub = vec["keys"]["ed25519_public"]  # raw bytes base64
    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
    from cryptography.hazmat.primitives.asymmetric.mldsa import MLDSA65PublicKey
    verify_dual(sig["envelope"], sig["payload"].encode(),
                Ed25519PublicKey.from_public_bytes(b64d(ed_pub)),
                MLDSA65PublicKey.from_public_bytes(b64d(vec["keys"]["mldsa_public"])))
    if sig.get("python_envelope") is not None:
        verify_dual(sig["python_envelope"], sig["payload"].encode(),
                    Ed25519PublicKey.from_public_bytes(b64d(ed_pub)),
                    MLDSA65PublicKey.from_public_bytes(b64d(vec["keys"]["mldsa_public"])))
    # Legacy Ed25519 signature vector.
    verify_legacy_ed25519(Ed25519PublicKey.from_public_bytes(b64d(ed_pub)),
                          b"legacy-payload", b64d(sig["legacy_sig"]))
    # Go envelope must open in Python with the fixed recipient seeds.
    rk = parse_recipient_key("alice-1", b64d(vec["recipient"]["x25519_seed"]),
                             b64d(vec["recipient"]["mlkem_seed"]))
    env = vec["envelope"]["go"]
    assert open_envelope(env, rk) == b"cross-language secret"
    # Python-generated envelope must open in Go (checked by Go test).
    py_env = vec["envelope"].get("python")
    if py_env is not None:
        assert open_envelope(py_env, rk) == b"python secret"
    # Checkpoint generated by Go verifies in Python.
    cpv = vec["checkpoint"]
    verify_checkpoint(cpv["checkpoint"],
                      Ed25519PublicKey.from_public_bytes(b64d(ed_pub)),
                      MLDSA65PublicKey.from_public_bytes(b64d(vec["keys"]["mldsa_public"])))


def test_oauth_signing_key_permissions_and_atomic(tmp_path, monkeypatch):
    from kubona.security.oauth import load_or_seed_signing_key
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    data1 = load_or_seed_signing_key()
    p = tmp_path / "state" / "signing-key.pem"
    assert p.exists() and data1 == p.read_bytes()
    assert p.stat().st_mode & 0o777 == 0o600
    assert (tmp_path / "state").stat().st_mode & 0o777 == 0o700
    # A legacy loose-permission key is repaired, not silently left readable.
    p.chmod(0o644)
    assert load_or_seed_signing_key() == data1
    assert p.stat().st_mode & 0o777 == 0o600


def test_settings_seals_llm_key_and_validates_url(tmp_path, monkeypatch):
    from kubona.settings import SettingsStore
    monkeypatch.setenv("KUBONA_SECRET_KEY", "11" * 32)
    monkeypatch.delenv("KUBONA_ENV", raising=False)
    p = tmp_path / "settings.json"
    store = SettingsStore(path=p)
    public = store.apply_llm_edge({"llm_provider": "ollama", "llm_base_url": "http://127.0.0.1:11434",
                                   "llm_model": "m", "llm_api_key": "sk-secret"})
    assert public["llm_api_key"] == "********"
    raw = json.loads(p.read_text())
    assert raw["llm_api_key"].startswith("enc:v2:")
    assert "sk-secret" not in p.read_text()
    assert store.get("llm_api_key") == "sk-secret"
    assert SettingsStore(path=p).get("llm_api_key") == "sk-secret"
    from pytest import raises
    with raises(ValueError):
        store.apply_llm_edge({"llm_provider": "ollama", "llm_base_url": "http://api.example.com/v1",
                              "llm_model": "m"})
    out = store.apply_llm_edge({"llm_provider": "ollama", "llm_base_url": "https://api.example.com/v1",
                                "llm_model": "m"})
    assert out["llm_provider"] == "ollama"


def test_openbao_http_override_refused():
    from kubona.secrets import OpenBaoSecretSource
    with pytest.raises(ValueError):
        OpenBaoSecretSource("http://vault.example.com:8200", token="t")
    # loopback and compose service host are allowed; token never crosses public http
    assert OpenBaoSecretSource("http://127.0.0.1:8200", token="t").addr == "http://127.0.0.1:8200"
    assert OpenBaoSecretSource("http://openbao:8200", token="t").addr == "http://openbao:8200"


def test_opaque_token_lifecycle_and_policy_wildcard_prod(tmp_path, monkeypatch):
    from kubona.security.opaque_tokens import OpaqueTokenStore, TokenError
    from kubona.security.policy import PolicyEngine
    from kubona.mcp.auth import Principal
    import time
    store = OpaqueTokenStore(tmp_path / "tokens.json")
    plain, rec = store.issue("agent-1", "lab-a", ("execution:submit", "cost:read"), 60)
    assert plain.startswith("kbt_") and rec.token_hash != plain and plain not in rec.token_hash
    assert store.verify(plain).subject == "agent-1"
    store.revoke(rec.token_id)
    with pytest.raises(TokenError):
        store.verify(plain)
    with pytest.raises(TokenError):
        store.issue("a", "t", ("*",), 60)
    with pytest.raises(TokenError):
        store.issue("a", "t", ("execution:submit",), 86401)
    # persisted reload + expiry
    p2 = OpaqueTokenStore(tmp_path / "t2.json")
    plain2, _ = p2.issue("agent-2", "lab-b", ("science:read",), 0.05)
    assert OpaqueTokenStore(tmp_path / "t2.json").verify(plain2).subject == "agent-2"
    time.sleep(0.08)
    with pytest.raises(TokenError):
        OpaqueTokenStore(tmp_path / "t2.json").verify(plain2)
    monkeypatch.setenv("KUBONA_ENV", "production")
    with pytest.raises(TokenError):
        OpaqueTokenStore(tmp_path / "t3.json").issue("a", "t", ("*",), 60)
    from kubona.security.oauth import OAuth2TokenIssuer
    from kubona.mcp.auth import AuthError
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    with pytest.raises(AuthError):
        OAuth2TokenIssuer().issue("a", scopes=("*",))
    # wildcard fails authorization in production
    decision = PolicyEngine(identities=None).decide(Principal(sub="x", scopes=("*",)), "execution/submit_job")
    assert decision.allowed is False


def test_opaque_token_auth_provider_and_gateway(tmp_path, monkeypatch):
    from kubona.security.opaque_tokens import OpaqueTokenStore, main as token_cli
    from kubona.run import build_auth
    from kubona.security.policy import PolicyEngine
    from kubona.mcp.auth import AuthError
    import io
    import contextlib
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    token_path = tmp_path / "agent_tokens.json"
    monkeypatch.setenv("KUBONA_AGENT_TOKENS_PATH", str(token_path))
    store = OpaqueTokenStore(token_path)
    token, rec = store.issue("agent-7", "lab-a", ("control:read",), 60)
    auth = build_auth()
    principal = auth.verify(token)
    assert principal.sub == "agent-7" and principal.tenant == "lab-a" and principal.scopes == ("control:read",)
    assert PolicyEngine(identities=None).decide(principal, "control/list_loops").allowed
    assert PolicyEngine(identities=None).decide(principal, "execution/submit_job").allowed is False
    store.revoke(rec.token_id)
    with pytest.raises(AuthError):
        auth.verify(token)
    # CLI issue/list/verify/revoke writes the same shared store.
    out = io.StringIO()
    with contextlib.redirect_stdout(out):
        token_cli(["issue", "--store", str(token_path), "--subject", "agent-8",
                   "--tenant", "lab-b", "--scope", "control:read", "--ttl-seconds", "60"])
    issued = json.loads(out.getvalue())
    assert issued["token"].startswith("kbt_")
    assert OpaqueTokenStore(token_path).verify(issued["token"]).subject == "agent-8"


def test_approval_registry_persists_and_refuses_replay_across_restart(tmp_path):
    from kubona.mcp.approval import ApprovalRegistry
    p = tmp_path / "nonces.json"
    reg = ApprovalRegistry(path=p)
    reg.consume("nonce-1", ttl_s=60)
    assert p.stat().st_mode & 0o777 == 0o600
    with pytest.raises(ValueError, match="replay"):
        reg.consume("nonce-1", ttl_s=60)
    reg2 = ApprovalRegistry(path=p)
    with pytest.raises(ValueError, match="replay"):
        reg2.consume("nonce-1", ttl_s=60)
    # expired nonce is swept and persisted away
    now = __import__("time").time() + 120
    reg2.consume("nonce-2", ttl_s=60, now=now)
    data = json.loads(p.read_text())
    assert "nonce-1" not in data and "nonce-2" in data


def test_oauth_signing_key_sealed_at_rest(tmp_path, monkeypatch):
    from kubona.security.oauth import load_or_seed_signing_key
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path / "state"))
    monkeypatch.setenv("KUBONA_SECRET_KEY", "ab" * 32)
    data = load_or_seed_signing_key()
    p = tmp_path / "state" / "signing-key.pem"
    raw = p.read_text()
    assert raw.startswith("enc:v2:") and "BEGIN PRIVATE KEY" not in raw
    assert load_or_seed_signing_key() == data
    # Legacy plaintext PEM is migrated on read when KUBONA_SECRET_KEY is set.
    p.write_text(data.decode("ascii"))
    assert load_or_seed_signing_key() == data
    assert p.read_text().startswith("enc:v2:")
    # Wrong/unset key fails closed rather than returning garbage.
    monkeypatch.setenv("KUBONA_SECRET_KEY", "")
    with pytest.raises(Exception):
        load_or_seed_signing_key()
