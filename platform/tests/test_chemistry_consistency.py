"""C1.5 active-space consistency and protocol-diff tests."""

from __future__ import annotations

from kubona.chemistry import (
    apply_active_space_policy,
    check_active_space_consistency,
    policy_from_problem,
)


def _problem(ncas: int, nelecas: int) -> dict:
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "H2", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.74"},
        },
        "method": {"driver": "rhf", "basis": "sto-3g",
                   "active_space": {"ncas": ncas, "nelecas": nelecas,
                                    "selection_method": "manual", "orbitals": "canonical"}},
    }


def test_same_protocol_is_consistent_and_hash_matches_problem():
    h = policy_from_problem(_problem(2, 2))
    assert len(h) == 64
    res = check_active_space_consistency([
        {"energy": -1.1, "active_space_policy_hash": h},
        {"energy": -1.0, "active_space_policy_hash": h},
    ], expected_policy_hash=h)
    assert res["ok"] is True and res["consistent"] is True and res["allowed"] is True
    assert res["protocol_diff"] is None


def test_changed_active_space_blocks_without_approval():
    old = policy_from_problem(_problem(2, 2))
    new = policy_from_problem(_problem(4, 4))
    assert old != new
    res = check_active_space_consistency([
        {"active_space_policy_hash": old},
        {"active_space_policy_hash": new},
    ])
    assert res["ok"] is False and res["allowed"] is False
    assert res["error_code"] == "protocol_diff_unapproved"
    diff = res["protocol_diff"]
    assert diff["requires_approval"] is True
    assert set(diff["observed_policy_hashes"]) == {old, new}
    assert [p["index"] for p in diff["changed_points"]] == [1]


def test_changed_active_space_allows_only_matching_recorded_approval():
    old = policy_from_problem(_problem(2, 2))
    new = policy_from_problem(_problem(4, 4))
    points = [{"active_space_policy_hash": old}, {"active_space_policy_hash": new}]
    bad = check_active_space_consistency(points, approval={
        "approved": True, "approved_by": "operator", "rationale": "expand",
        "policy_hashes": [old],
    })
    assert bad["allowed"] is False
    missing_who = check_active_space_consistency(points, approval={
        "approved": True, "rationale": "expand", "policy_hashes": [old, new],
    })
    assert missing_who["allowed"] is False
    good = check_active_space_consistency(points, approval={
        "approved": True, "approved_by": "operator", "rationale": "expand active space for stretched bond",
        "policy_hashes": [old, new],
    })
    assert good["ok"] is True and good["allowed"] is True and good["consistent"] is False
    assert good["protocol_diff"]["approval_valid"] is True
    assert good["protocol_diff"]["requires_approval"] is True


def test_missing_hash_refuses_and_expected_mismatch_refuses():
    other = policy_from_problem(_problem(2, 2))
    assert policy_from_problem(_problem(4, 4)) != other
    missing = check_active_space_consistency([{"energy": -1}])
    assert missing["ok"] is False and missing["error_code"] == "active_space_policy_missing"
    mismatched = check_active_space_consistency(
        [{"active_space_policy_hash": other}],
        expected_policy_hash=policy_from_problem(_problem(4, 4)),
    )
    assert mismatched["ok"] is False and mismatched["error_code"] == "protocol_diff_unapproved"
    assert mismatched["protocol_diff"]["changed_points"][0]["index"] == 0


def test_apply_active_space_policy_is_explicit_and_non_mutating():
    prob = _problem(2, 2)
    before = policy_from_problem(prob)
    changed = apply_active_space_policy(prob, {"ncas": 4, "nelecas": 4,
                                               "selection_method": "manual", "orbitals": "canonical"})
    assert policy_from_problem(changed) != before
    assert policy_from_problem(prob) == before
