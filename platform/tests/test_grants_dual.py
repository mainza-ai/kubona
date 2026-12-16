"""Dual Ed25519+ML-DSA-65 cross-tenant grants (Python rail)."""
from __future__ import annotations

from datetime import datetime, timedelta, timezone

import pytest

from kubona.crypto import (
    derive_mldsa65_from_ed25519_seed, ed25519_from_seed, sign_dual,
    sign_ed25519, hexs,
)
from kubona.security.tenant import (
    CrossTenantRefusal, GrantStore, grant_canonical_payload,
)


def _pair():
    seed = bytes(range(32))
    ed = ed25519_from_seed(seed)
    ed_pub = hexs(ed.public_key().public_bytes_raw())
    ml = derive_mldsa65_from_ed25519_seed(seed)
    ml_pub = hexs(ml.public_key().public_bytes_raw())
    return seed, ed, ed_pub, ml, ml_pub


def _dual(ed, ml, ml_pub, canonical):
    kid = "ed25519:" + hexs(ed.public_key().public_bytes_raw())[:16]
    env = sign_dual("kubona:tenant-grant-v1:" + ml_pub, canonical, kid, ed, ml)
    return alg_kwargs(ed, ml_pub, kid, env)


def alg_kwargs(ed, ml_pub, kid, env):
    return {"alg": ["Ed25519", "ML-DSA-65"], "kid": kid,
            "mldsa_pubkey_hex": ml_pub, "dual_signature": env}


def test_issue_and_check_dual_grant_memory():
    seed, ed, ed_pub, ml, ml_pub = _pair()
    st = GrantStore()
    st.register_admin_key("lab-owner", ed_pub)
    st.register_admin_key("lab-guest", "bb" * 32)
    exp = (datetime.now(timezone.utc) + timedelta(hours=1)).replace(microsecond=0)
    canonical = grant_canonical_payload("lab-owner", "lab-guest", ("read",), exp)
    sig = sign_ed25519(ed, canonical)
    g = st.issue_grant("lab-owner", "lab-guest", ("read",), exp, ed_pub,
                       hexs(sig), **_dual(ed, ml, ml_pub, canonical))
    assert g.mldsa_pubkey_hex == ml_pub and g.dual_signature is not None
    assert st.check_grant("lab-owner", "lab-guest", "read") is not None
    # Incomplete dual metadata refuses at issue.
    with pytest.raises(CrossTenantRefusal):
        st.issue_grant("lab-owner", "lab-guest", ("read",), exp, ed_pub,
                       hexs(sign_ed25519(ed, grant_canonical_payload("lab-owner", "lab-guest", ("read",), exp))),
                       kid="ed25519:" + ed_pub[:16])
    # Tampered dual proof denies at check.
    g.dual_signature["kid"] = "tampered"
    assert st.check_grant("lab-owner", "lab-guest", "read") is None


def test_attached_go_registry_verifies_dual_grant(tmp_path):
    import json
    import sqlite3
    from kubona.security.tenant import grant_id_for

    seed, ed, ed_pub, ml, ml_pub = _pair()
    db = tmp_path / "kubona.db"
    con = sqlite3.connect(str(db))
    con.execute("CREATE TABLE tenants (id TEXT PRIMARY KEY, admin_pubkey_hex TEXT NOT NULL DEFAULT '')")
    con.execute("""CREATE TABLE tenant_grants (
        grant_id TEXT PRIMARY KEY, source_tenant TEXT NOT NULL,
        target_tenant TEXT NOT NULL, scopes_csv TEXT NOT NULL,
        expiry DATETIME NOT NULL, grantor_pubkey_hex TEXT NOT NULL,
        signature_hex TEXT NOT NULL, revoked INTEGER NOT NULL DEFAULT 0,
        created_at DATETIME, alg_csv TEXT NOT NULL DEFAULT '',
        kid TEXT NOT NULL DEFAULT '', mldsa_pubkey_hex TEXT NOT NULL DEFAULT '',
        dual_signature_json TEXT NOT NULL DEFAULT '')""")
    con.execute("INSERT INTO tenants (id, admin_pubkey_hex) VALUES (?, ?)", ("lab-owner", ed_pub))
    exp = (datetime.now(timezone.utc) + timedelta(hours=1)).replace(microsecond=0)
    canonical = grant_canonical_payload("lab-owner", "lab-guest", ("read",), exp)
    sig = sign_ed25519(ed, canonical)
    kw = _dual(ed, ml, ml_pub, canonical)
    gid = grant_id_for(canonical, bytes(sig))
    con.execute("INSERT INTO tenant_grants VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
                (gid, "lab-owner", "lab-guest", "read", exp.isoformat().replace("+00:00", "Z"),
                 ed_pub, hexs(sig), 0, exp.isoformat(),
                 ",".join(kw["alg"]), kw["kid"], ml_pub, json.dumps(kw["dual_signature"])))
    con.commit()
    con.close()
    st = GrantStore()
    st.attach_go_registry(db)
    assert st.grant_allows("lab-owner", "lab-guest", "read") is True
    # Tampered stored dual proof denies.
    con = sqlite3.connect(str(db))
    con.execute("UPDATE tenant_grants SET dual_signature_json = ? WHERE grant_id = ?",
                (json.dumps({"v": 1}), gid))
    con.commit()
    con.close()
    assert st.grant_allows("lab-owner", "lab-guest", "read") is False
