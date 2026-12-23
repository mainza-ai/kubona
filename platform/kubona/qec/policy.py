"""Single fail-closed QEC claimability projection (policy v1).

Mirrors Go ``ledger.QecClaimPolicyVersion`` and the shared row/card policy:
simulator/algebraic QEC results never carry claim authority under v1.
"""

from __future__ import annotations

from typing import Any

# Keep in sync with platform/core/pkg/ledger/qec_runs.go (QecClaimPolicyVersion).
QEC_CLAIM_POLICY_VERSION = "kubona.qec.claimability/v1"
QEC_CLAIM_EVIDENCE_CLASS = {
    "qec_code_eval": "qec_code_property_computation",
    "qec_distance": "qec_code_distance_proof_or_bound",
    "qec_memory_sim": "qec_simulator_memory",
    "qec_campaign_a": "qec_simulator_campaign_code_search",
    "qec_campaign_b": "qec_simulator_campaign_schedule_search",
    "qec_magic_state_search": "qec_bounded_magic_state_search",
}
QEC_CLAIM_LIMITATIONS = (
    "Offline/simulator QEC result: hardware=false and claimable=false. "
    "Distance/property results are bounded computations; simulated memory LER is Stim sampling "
    "under the declared noise model, not a QPU measurement."
)


def apply_qec_claim_policy(result: dict[str, Any], kind: str | None = None) -> dict[str, Any]:
    """Force fail-closed claim fields and the policy version onto a QEC result."""
    result_kind = str(kind or result.get("kind") or "")
    result["hardware"] = False
    result["claimable"] = False
    result["claim_policy_version"] = QEC_CLAIM_POLICY_VERSION
    result.setdefault("evidence_class", QEC_CLAIM_EVIDENCE_CLASS.get(result_kind, "qec_computation"))
    result.setdefault("limitations", QEC_CLAIM_LIMITATIONS)
    return result
