"""C5.3 chemistry publication bundle builder/verifier tests."""

from __future__ import annotations

import copy

import pytest

from kubona.chemistry import (
    PublicationBundleError,
    build_chemistry_publication_bundle,
    run_active_space_qse,
    verify_chemistry_publication_bundle,
)


def _problem():
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "vqe", "basis": "sto-3g",
                   "active_space": {"ncas": 2, "nelecas": 2, "selection_method": "manual", "orbitals": "canonical"}},
    }


def test_bundle_roundtrip_verifies_and_rejects_tamper_or_missing_provenance(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    prob = _problem()
    res = run_active_space_qse(prob, max_operators=32, n_roots=2)
    assert res["success"] is True
    bundle = build_chemistry_publication_bundle(
        res, prob, title="H2 active-space QSE", description="two-root test bundle",
    )
    assert bundle["schema"] == "kubona.chemistry.publication_bundle/v1"
    assert len(bundle["bundle_sha256"]) == 64
    assert bundle["signed"] is False
    assert bundle["sections"]["method"] == {"driver": "vqe", "basis": "sto-3g"}
    assert bundle["sections"]["active_space"]["ncas"] == 2
    assert bundle["sections"]["classical_anchor"]["field"] == "active_space_fci_energy"
    ok = verify_chemistry_publication_bundle(bundle)
    assert ok["ok"] is True and ok["verified"] is True, ok
    # Tampering breaks checksum and refuses.
    tampered = copy.deepcopy(bundle)
    tampered["title"] = "forged"
    assert verify_chemistry_publication_bundle(tampered)["ok"] is False
    # Rehash after stripping provenance must still fail missing provenance.
    missing = copy.deepcopy(bundle)
    missing["sections"]["provenance"] = {}
    from kubona.chemistry.problem import canonical_json_bytes, sha256_hex
    missing["bundle_sha256"] = sha256_hex(canonical_json_bytes({k: v for k, v in missing.items() if k != "bundle_sha256"}))
    v = verify_chemistry_publication_bundle(missing)
    assert v["ok"] is False and any("provenance" in e for e in v["errors"])
    # Overclaim in advisory kind rejected even if re-hashed.
    over = copy.deepcopy(bundle)
    over["sections"]["result_envelope"]["claimable"] = True
    over["bundle_sha256"] = sha256_hex(canonical_json_bytes({k: v for k, v in over.items() if k != "bundle_sha256"}))
    assert verify_chemistry_publication_bundle(over)["ok"] is False
    # Builder self-verifies: an offline kind claiming claimable=true is
    # refused before any bundle is returned (shared claim-policy contract).
    overclaim = dict(res, claimable=True)
    with pytest.raises(PublicationBundleError) as ei_over:
        build_chemistry_publication_bundle(overclaim, prob, title="overclaim")
    assert ei_over.value.code == "invalid_bundle"
    assert "claimable=true is not supported by the declared evidence class" in str(ei_over.value)
    # Builder refuses missing provenance / mismatched problem hash.
    no_prov = dict(res)
    del no_prov["provenance_schema"]
    with pytest.raises(PublicationBundleError) as ei:
        build_chemistry_publication_bundle(no_prov, prob, title="bad")
    assert ei.value.code == "missing_provenance"
    bad_prob = copy.deepcopy(prob)
    bad_prob["method"]["basis"] = "3-21g"
    with pytest.raises(PublicationBundleError) as ei2:
        build_chemistry_publication_bundle(res, bad_prob, title="mismatch")
    assert ei2.value.code == "hash_mismatch"


def test_real_offline_sqd_result_builds_and_verifies_with_non_claimable_policy(tmp_path, monkeypatch):
    """L-05 real result path: run offline SQD -> publication build -> verify.

    The same real SQD result used by the API/Console must build a verified
    bundle with claimable=false (offline simulator evidence, not a
    hardware/quantum claim), and re-claiming it must be rejected.
    """
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit_nature")
    from kubona.chemistry import run_offline_sqd
    from kubona.chemistry.claim_policy import is_non_claimable_kind

    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    problem = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "H2", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"},
        },
        "method": {
            "driver": "vqe", "basis": "sto-3g",
            "active_space": {"ncas": 2, "nelecas": 2,
                             "selection_method": "manual", "orbitals": "canonical"},
        },
    }
    result = run_offline_sqd(problem, shots=256, max_iterations=8, sqd_iterations=2, seed=7)
    assert result["success"] is True, result
    assert result["kind"] == "sqd_offline"
    assert result["claimable"] is False and result["measured"] is True and result["hardware"] is False
    assert is_non_claimable_kind(result["kind"])
    bundle = build_chemistry_publication_bundle(
        result, problem, title="H2 offline SQD", description="real bounded offline SQD result",
    )
    sections = bundle["sections"]
    assert sections["result_envelope"]["kind"] == "sqd_offline"
    assert sections["result_envelope"]["claimable"] is False
    assert sections["result_envelope"]["measured"] is True
    assert sections["result_envelope"]["hardware"] is False
    check = verify_chemistry_publication_bundle(bundle)
    assert check["ok"] is True and check["verified"] is True, check
    # The same bundle cannot be re-labelled as a claimable result.
    forged = copy.deepcopy(bundle)
    forged["sections"]["result_envelope"]["claimable"] = True
    from kubona.chemistry.problem import canonical_json_bytes, sha256_hex
    forged["bundle_sha256"] = sha256_hex(canonical_json_bytes({k: v for k, v in forged.items() if k != "bundle_sha256"}))
    bad = verify_chemistry_publication_bundle(forged)
    assert bad["ok"] is False and any("claimable=true is not supported" in e for e in bad["errors"])
