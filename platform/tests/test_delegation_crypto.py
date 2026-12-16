"""W0.9: delegation is real Ed25519 with enforced invariants."""

import os

import pytest

from kubona.governance.delegation import (
    DelegationBudgetExceededError,
    DelegationError,
    SpendDelegationManager,
)


def _mgr(tmp_path):
    return SpendDelegationManager(os.urandom(32), path=tmp_path / "delegations.json")


def test_no_default_key():
    with pytest.raises(DelegationError):
        SpendDelegationManager()
    with pytest.raises(DelegationError):
        SpendDelegationManager("kubona-dev-signing-key")


def test_root_and_sub_mandate_verify(tmp_path):
    mgr = _mgr(tmp_path)
    root = mgr.create_root_mandate("lab-a", "agent-1", 100.0)
    assert mgr.verify(root.mandate_id).mandate_id == root.mandate_id
    child = mgr.delegate_sub_mandate(root.mandate_id, "agent-2", 40.0)
    assert mgr.verify(child.mandate_id).parent_mandate_id == root.mandate_id
    assert child.tenant_id == "lab-a"


def test_over_delegation_refuses(tmp_path):
    mgr = _mgr(tmp_path)
    root = mgr.create_root_mandate("lab-a", "agent-1", 100.0)
    mgr.delegate_sub_mandate(root.mandate_id, "agent-2", 60.0)
    with pytest.raises(DelegationBudgetExceededError):
        mgr.delegate_sub_mandate(root.mandate_id, "agent-3", 50.0)


def test_record_spend_advances_and_caps(tmp_path):
    mgr = _mgr(tmp_path)
    root = mgr.create_root_mandate("lab-a", "agent-1", 100.0)
    assert mgr.record_spend(root.mandate_id, 30.0) == 30.0
    assert mgr.verify(root.mandate_id).remaining() == 70.0
    with pytest.raises(DelegationBudgetExceededError):
        mgr.record_spend(root.mandate_id, 71.0)
    with pytest.raises(DelegationError):
        mgr.record_spend(root.mandate_id, -5.0)


def test_revoke_kills_descendants(tmp_path):
    mgr = _mgr(tmp_path)
    root = mgr.create_root_mandate("lab-a", "agent-1", 100.0)
    child = mgr.delegate_sub_mandate(root.mandate_id, "agent-2", 40.0)
    revoked = mgr.revoke(root.mandate_id)
    assert set(revoked) == {root.mandate_id, child.mandate_id}
    with pytest.raises(DelegationError):
        mgr.verify(child.mandate_id)
    with pytest.raises(DelegationError):
        mgr.delegate_sub_mandate(root.mandate_id, "agent-9", 5.0)


def test_validation(tmp_path):
    mgr = _mgr(tmp_path)
    with pytest.raises(DelegationError):
        mgr.create_root_mandate("", "agent-1", 100.0)
    with pytest.raises(DelegationError):
        mgr.create_root_mandate("lab-a", "agent-1", -10.0)
    root = mgr.create_root_mandate("lab-a", "agent-1", 100.0)
    with pytest.raises(DelegationError):
        mgr.delegate_sub_mandate("nope", "agent-2", 10.0)
    with pytest.raises(DelegationError):
        mgr.delegate_sub_mandate(root.mandate_id, "", 10.0)
    with pytest.raises(DelegationError):
        mgr.delegate_sub_mandate(root.mandate_id, "agent-2", float("nan"))


def test_mandates_survive_restart(tmp_path):
    key = os.urandom(32)
    path = tmp_path / "delegations.json"
    mgr = SpendDelegationManager(key, path=path)
    root = mgr.create_root_mandate("lab-a", "agent-1", 10.0)
    mgr.record_spend(root.mandate_id, 3.0)

    restarted = SpendDelegationManager(key, path=path)
    assert restarted.verify(root.mandate_id).remaining() == 7.0
    restarted.revoke(root.mandate_id)
    with pytest.raises(DelegationError):
        SpendDelegationManager(key, path=path).verify(root.mandate_id)


def test_spend_mandates_are_dual_signed_and_tamper_refused(tmp_path):
    import json
    key = os.urandom(32)
    path = tmp_path / "delegations.json"
    mgr = SpendDelegationManager(key, path=path)
    root = mgr.create_root_mandate("lab-a", "agent-1", 100.0)
    child = mgr.delegate_sub_mandate(root.mandate_id, "agent-2", 40.0)
    assert root.alg == "Ed25519+ML-DSA-65" and root.mldsa_pubkey_hex
    assert isinstance(root.dual_signature, dict) and root.dual_signature["domain"] == "kubona:spend-mandate:v1"
    mgr.record_spend(child.mandate_id, 5.0)
    restarted = SpendDelegationManager(key, path=path)
    assert restarted.verify(child.mandate_id).remaining() == 35.0
    assert restarted.verify(root.mandate_id).remaining() == 95.0

    # Tampering spent_usd (or parent linkage) breaks the dual signature.
    raw = json.loads(path.read_text())
    for row in raw["mandates"]:
        if row["mandate_id"] == child.mandate_id:
            row["spent_usd"] = 0.0
    path.write_text(json.dumps(raw))
    with pytest.raises(DelegationError):
        SpendDelegationManager(key, path=path).verify(child.mandate_id)

    # A different manager key cannot inherit mandates from the file.
    with pytest.raises(DelegationError):
        SpendDelegationManager(os.urandom(32), path=path).verify(root.mandate_id)


def test_legacy_ed25519_spend_mandate_is_upgraded_to_dual(tmp_path):
    import json
    key = os.urandom(32)
    path = tmp_path / "delegations.json"
    mgr = SpendDelegationManager(key, path=path)
    root = mgr.create_root_mandate("lab-a", "agent-1", 25.0)
    # Simulate an older full-payload Ed25519-only row.
    raw = json.loads(path.read_text())
    for row in raw["mandates"]:
        for field in ("alg", "kid", "mldsa_pubkey_hex", "dual_signature"):
            row.pop(field, None)
    path.write_text(json.dumps(raw))
    upgraded = SpendDelegationManager(key, path=path)
    verified = upgraded.verify(root.mandate_id)
    assert verified.alg == "Ed25519+ML-DSA-65"
    assert isinstance(verified.dual_signature, dict)
