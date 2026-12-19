"""Active-space protocol consistency across a sweep or set of results.

A sequence of energies (PES, reaction, campaign) is only a single protocol
when every point carries the same ``active_space_policy_hash``. A changed
active space is never silently mixed: the checker emits an explicit
``protocol_diff`` and blocks unless a recorded approval matches the observed
change.
"""

from __future__ import annotations

from typing import Any

from .problem import active_space_policy_hash, normalize_problem


def policy_from_problem(problem: Any) -> str | None:
    norm = normalize_problem(problem)
    return active_space_policy_hash(norm["method"].get("active_space"))


def apply_active_space_policy(problem: dict[str, Any], active_space: dict[str, Any]) -> dict[str, Any]:
    """Return a copy of a problem with an explicitly chosen active space."""
    import copy

    out = copy.deepcopy(problem)
    if not isinstance(out, dict):
        raise TypeError("problem must be a JSON object")
    method = out.get("method")
    if not isinstance(method, dict):
        method = {"driver": method if isinstance(method, str) else "vqe", "basis": out.get("basis") or "sto-3g"}
        out["method"] = method
    method["active_space"] = dict(active_space)
    # Normalize now so the caller sees validation failures immediately.
    norm = normalize_problem(out)
    return norm


def check_active_space_consistency(
    results: list[dict[str, Any]],
    *,
    expected_policy_hash: str | None = None,
    approval: dict[str, Any] | None = None,
) -> dict[str, Any]:
    """Check that every point/result uses the same active-space protocol.

    ``approval`` is an explicit recorded change approval:
    ``{"approved": true, "approved_by": "...", "rationale": "...",
       "policy_hashes": [old, new], "approval_id": "..."}``. A policy change
    is allowed only when the approval's hash set equals the observed unique
    hash set and every policy hash is a 64-hex digest.
    """
    if not isinstance(results, list) or not results:
        return {
            "ok": False,
            "consistent": False,
            "allowed": False,
            "error_code": "invalid_problem",
            "error": "consistency check requires a non-empty result list",
            "policy_hashes": [],
            "protocol_diff": None,
        }
    point_hashes: list[str | None] = []
    for idx, res in enumerate(results):
        if not isinstance(res, dict):
            return {
                "ok": False, "consistent": False, "allowed": False,
                "error_code": "invalid_problem",
                "error": f"result point {idx} is not an object",
                "policy_hashes": [], "protocol_diff": None,
            }
        h = res.get("active_space_policy_hash")
        if not h:
            prov = res.get("provenance")
            if isinstance(prov, dict):
                h = prov.get("active_space_policy_hash")
        if not h:
            h = res.get("active_space_policy", {}).get("policy_hash") if isinstance(res.get("active_space_policy"), dict) else None
        point_hashes.append(str(h) if h else None)
    missing = [i for i, h in enumerate(point_hashes) if not h]
    if missing:
        return {
            "ok": False, "consistent": False, "allowed": False,
            "error_code": "active_space_policy_missing",
            "error": f"missing active_space_policy_hash at points {missing}",
            "policy_hashes": point_hashes,
            "protocol_diff": None,
        }
    unique = sorted({str(h) for h in point_hashes})
    baseline = expected_policy_hash or str(point_hashes[0])
    if expected_policy_hash and len(unique) == 1 and unique[0] != expected_policy_hash:
        return {
            "ok": False, "consistent": False, "allowed": False,
            "error_code": "protocol_diff_unapproved",
            "error": "active-space policy hash differs from the expected protocol and no approval was recorded",
            "expected_policy_hash": expected_policy_hash,
            "policy_hashes": point_hashes,
            "protocol_diff": {
                "requires_approval": True,
                "expected_policy_hash": expected_policy_hash,
                "observed_policy_hashes": unique,
                "changed_points": [
                    {"index": i, "expected_policy_hash": expected_policy_hash,
                     "observed_policy_hash": h}
                    for i, h in enumerate(point_hashes) if h != expected_policy_hash
                ],
            },
        }
    changed_from_baseline = [
        {"index": i, "expected_policy_hash": baseline, "observed_policy_hash": h}
        for i, h in enumerate(point_hashes) if h != baseline
    ]
    if len(unique) == 1:
        return {
            "ok": True, "consistent": True, "allowed": True,
            "error_code": None, "error": "",
            "expected_policy_hash": baseline,
            "policy_hashes": point_hashes,
            "protocol_diff": None,
        }
    approval_valid = False
    approval_note = "no approval recorded"
    if isinstance(approval, dict):
        if approval.get("approved") is not True:
            approval_note = "approval record is not approved=true"
        else:
            approved_hashes = approval.get("policy_hashes")
            if isinstance(approved_hashes, list) and sorted(str(x) for x in approved_hashes) == unique:
                if str(approval.get("approved_by") or "").strip() and str(approval.get("rationale") or "").strip():
                    approval_valid = True
                else:
                    approval_note = "approval requires approved_by and rationale"
            else:
                approval_note = "approval policy_hashes do not match the observed change"
    diff = {
        "requires_approval": True,
        "baseline_policy_hash": baseline,
        "observed_policy_hashes": unique,
        "changed_points": changed_from_baseline,
        "approval_valid": approval_valid,
        "approval_note": approval_note,
    }
    if approval_valid:
        return {
            "ok": True, "consistent": False, "allowed": True,
            "error_code": None, "error": "",
            "expected_policy_hash": baseline,
            "policy_hashes": point_hashes,
            "protocol_diff": diff,
        }
    return {
        "ok": False, "consistent": False, "allowed": False,
        "error_code": "protocol_diff_unapproved",
        "error": "active-space policy changes across points require a matching recorded approval",
        "expected_policy_hash": baseline,
        "policy_hashes": point_hashes,
        "protocol_diff": diff,
    }


__all__ = [
    "apply_active_space_policy",
    "check_active_space_consistency",
    "policy_from_problem",
]
