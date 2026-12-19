"""C5.3 publication bridge build/verify + detached dual-signature tests."""

from __future__ import annotations

import copy
import json
import sys
from pathlib import Path
from types import SimpleNamespace

import pytest

from kubona.chemistry import (
    run_active_space_qse,
    verify_chemistry_publication_bundle,
    verify_signed_chemistry_publication_bundle,
)
from kubona.chemistry.publication import (
    SIGNED_PUBLICATION_SCHEMA,
    publication_signature_domain,
    publication_signature_payload,
)

BRIDGE = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE) not in sys.path:
    sys.path.insert(0, str(BRIDGE))


def _call(spec):
    import server
    svc = server.QuantumBridgeServicer()
    resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps(spec), session_id="pub-test"), None)
    return json.loads(resp.result_json or "{}")


def _problem():
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "vqe", "basis": "sto-3g",
                   "active_space": {"ncas": 2, "nelecas": 2,
                                    "selection_method": "manual", "orbitals": "canonical"}},
    }


def _signed(bundle, *, tamper_domain=False, tamper_sig=False, tamper_sha=False):
    from kubona.crypto import (
        derive_mldsa65_from_ed25519_seed, generate_ed25519,
        mldsa65_public_bytes, sign_dual,
    )
    ed_priv, _ = generate_ed25519()
    seed = ed_priv.private_bytes_raw()
    ml_priv = derive_mldsa65_from_ed25519_seed(seed, info="ledger-dual-signing")
    ml_pub_hex = mldsa65_public_bytes(ml_priv).hex()
    domain = publication_signature_domain(ml_pub_hex)
    sha = str(bundle["bundle_sha256"])
    payload = publication_signature_payload(sha)
    kid = "ed25519:" + (seed.hex()[:16])
    sig = sign_dual(domain, payload, kid, ed_priv, ml_priv)
    if tamper_sig:
        sig = copy.deepcopy(sig)
        sig["sigs"]["ML-DSA-65"] = sig["sigs"]["ML-DSA-65"][:-4] + "AAAA"
    if tamper_domain:
        domain = "kubona.chemistry.publication.v1:" + ("0" * 64)
    return {
        "schema": SIGNED_PUBLICATION_SCHEMA,
        "bundle": bundle,
        "bundle_sha256": ("f" * 64) if tamper_sha else sha,
        "signature_domain": domain,
        "signature": sig,
        "signer_ed25519_pubkey_hex": seed.hex()[:0] + _ed_pub_hex(ed_priv),
        "signer_mldsa65_pubkey_hex": ml_pub_hex,
        "kid": kid,
        "signed": True,
    }


def _ed_pub_hex(ed_priv):
    from kubona.crypto import ed25519_public_bytes
    return ed25519_public_bytes(ed_priv).hex()


def test_publication_bridge_build_verify_and_detached_dual_signature(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit_nature")
    pytest.importorskip("cryptography")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    prob = _problem()
    res = run_active_space_qse(prob, max_operators=32, n_roots=2)
    assert res["success"] is True, res

    built = _call({"kind": "chemistry_publication_build", "result": res, "problem": prob,
                   "title": "H2 QSE publication", "description": "signed bundle test"})
    assert built["success"] is True, built
    bundle = built["bundle"]
    assert bundle["schema"] == "kubona.chemistry.publication_bundle/v1"
    assert built["bundle_sha256"] == bundle["bundle_sha256"]
    assert verify_chemistry_publication_bundle(bundle)["ok"] is True

    verified = _call({"kind": "chemistry_publication_verify", "bundle": bundle})
    assert verified["success"] is True and verified["verified"] is True, verified
    assert verified["bundle_sha256"] == bundle["bundle_sha256"]
    assert verified["signature_verified"] is False

    # Tampered bundle is refused with a typed error.
    forged = copy.deepcopy(bundle)
    forged["title"] = "forged title"
    refused = _call({"kind": "chemistry_publication_verify", "bundle": forged})
    assert refused["success"] is False and refused["error_code"] == "bundle_hash_mismatch"
    assert refused["verified"] is False and refused["errors"]

    # Detached dual Ed25519+ML-DSA-65 signed envelope verifies and rejects tamper.
    signed = _signed(bundle)
    direct = verify_signed_chemistry_publication_bundle(signed)
    assert direct["ok"] is True and direct["signature_verified"] is True, direct
    bridge_ok = _call({"kind": "chemistry_publication_verify", "signed_bundle": signed})
    assert bridge_ok["success"] is True and bridge_ok["verified"] is True, bridge_ok
    assert bridge_ok["signature_verified"] is True
    for bad in (
        _signed(bundle, tamper_sig=True),
        _signed(bundle, tamper_domain=True),
        _signed(bundle, tamper_sha=True),
    ):
        out = verify_signed_chemistry_publication_bundle(bad)
        assert out["ok"] is False and out["signature_verified"] is False
        assert _call({"kind": "chemistry_publication_verify", "signed_bundle": bad})["success"] is False
    # Tampered bundle under a valid signature must also fail bundle verification.
    bad_bundle = _signed(copy.deepcopy(bundle))
    bad_bundle["bundle"]["title"] = "changed after signing"
    out = verify_signed_chemistry_publication_bundle(bad_bundle)
    assert out["ok"] is False and out["bundle_verified"] is False
