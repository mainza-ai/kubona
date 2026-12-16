"""Identity groundwork: keypairs, delegation, instant revocation."""

import pytest

from kubona.identity import IdentityRegistry, create_identity


@pytest.fixture()
def reg(tmp_path):
    return IdentityRegistry(path=str(tmp_path / "identity.json"))


def test_sealed_identity_creation_and_delegation(reg, monkeypatch):
    monkeypatch.setenv("KUBONA_ENV", "production")
    monkeypatch.setenv("KUBONA_SECRET_KEY", "22" * 32)
    from kubona.identity import create_identity_sealed, open_identity_pem
    pub_user, sealed_user = create_identity_sealed()
    assert sealed_user.startswith("enc:v2:")
    assert "BEGIN PRIVATE KEY" not in sealed_user
    assert "BEGIN PRIVATE KEY" in open_identity_pem(sealed_user)
    pub_agent, _ = create_identity_sealed()
    reg.register("user-s", "user", pub_user)
    reg.register("agent-s", "agent", pub_agent, owner="user-s")
    reg.delegate("user-s", "agent-s", scopes=("submit_job",),
                 owner_private_key_pem=sealed_user)
    assert reg.access("agent-s") == ("submit_job",)


def test_register_and_agents_of(reg):
    pub_user, _ = create_identity()
    pub_agent, _ = create_identity()
    reg.register("user-1", "user", pub_user)
    reg.register("agent-1", "agent", pub_agent, owner="user-1")
    assert reg.agents_of("user-1")[0].sub == "agent-1"


def test_delegation_gives_access(reg):
    pub_user, pem_user = create_identity()
    pub_agent, _ = create_identity()
    reg.register("user-1", "user", pub_user)
    reg.register("agent-1", "agent", pub_agent, owner="user-1")
    reg.delegate("user-1", "agent-1", scopes=("submit_job", "get_result"),
                 owner_private_key_pem=pem_user)
    assert reg.access("agent-1") == ("submit_job", "get_result")


def test_revoke_cascade(reg):
    pub_user, pem_user = create_identity()
    for i in range(3):
        pub_a, _ = create_identity()
        reg.register("user-1", "user", pub_user)
        reg.register(f"agent-{i}", "agent", pub_a, owner="user-1")
        reg.delegate("user-1", f"agent-{i}", scopes=("submit_job",),
                     owner_private_key_pem=pem_user)
    revoked = reg.revoke_all_for("user-1")
    assert len(revoked) == 3
    for i in range(3):
        assert reg.access(f"agent-{i}") is None  # instantly revoked, no per-agent surgery


def test_expired_delegation(reg):
    import time
    pub_user, pem_user = create_identity()
    pub_agent, _ = create_identity()
    reg.register("u", "user", pub_user)
    reg.register("a", "agent", pub_agent, owner="u")
    reg.delegate("u", "a", scopes=("x",), expires_at=time.time() - 1,
                 owner_private_key_pem=pem_user)
    assert reg.access("a") is None


def test_signature_verify(reg):
    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
    from cryptography.hazmat.primitives import serialization
    priv = Ed25519PrivateKey.generate()
    pub_hex = priv.public_key().public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw).hex()
    reg.register("u", "user", pub_hex)
    msg = b"delegation proof"
    sig = priv.sign(msg)
    assert reg.verify_signature("u", msg, sig) is True
    assert reg.verify_signature("u", msg, b"bad" * 16) is False


def test_unsigned_delegation_refused_and_tamper_rejected(reg):
    import json
    pub_user, pem_user = create_identity()
    pub_agent, _ = create_identity()
    reg.register("user-1", "user", pub_user)
    reg.register("agent-1", "agent", pub_agent, owner="user-1")
    with pytest.raises(ValueError, match="owner_private_key_pem is required"):
        reg.delegate("user-1", "agent-1", scopes=("execution:submit",))
    d = reg.delegate("user-1", "agent-1", scopes=("execution:submit",),
                     owner_private_key_pem=pem_user)
    assert d.alg == "Ed25519+ML-DSA-65" and d.mldsa_pubkey_hex
    assert reg.verify_delegation(d) is True
    # Tampering scopes in the stored JSON breaks verification -> access denied.
    raw = json.loads(reg.path.read_text())
    raw["delegations"]["user-1:agent-1"]["scopes"].append("execution:override")
    reg.path.write_text(json.dumps(raw))
    assert IdentityRegistry(path=reg.path).access("agent-1") is None

    # Wrong owner key cannot mint a delegation for the registered owner.
    _, other_pem = create_identity()
    with pytest.raises(ValueError, match="does not match"):
        reg.delegate("user-1", "agent-1", scopes=("execution:submit",),
                     owner_private_key_pem=other_pem)


def test_legacy_unsigned_delegation_is_readable_but_not_authorized(reg):
    import json
    pub_user, _ = create_identity()
    pub_agent, _ = create_identity()
    reg.register("u", "user", pub_user)
    reg.register("a", "agent", pub_agent, owner="u")
    raw = json.loads(reg.path.read_text())
    raw["delegations"] = {"u:a": {
        "delegation_id": "u:a", "owner": "u", "agent": "a",
        "scopes": ["execution:submit"], "issued_at": 1.0,
        "expires_at": None, "revoked": False,
    }}
    reg.path.write_text(json.dumps(raw))
    loaded = IdentityRegistry(path=reg.path)
    assert loaded._delegations["u:a"].scopes == ("execution:submit",)
    assert loaded.access("a") is None
