"""Chemistry-specific safety gate (C4.9).

Screens free-form chemistry requests/plans for hazardous substances,
operational synthesis/acquisition actions, and controlled-precursor intent.
Default-block high-risk operational or acquisition requests; require human
escalation for dual-use hazardous/energetic topics; never provide synthesis
instructions or wet-lab automation. Computational-only energy/spectrum/export
requests stay allowed when they carry no hazardous operational context.

Reference data is versioned in this module (``SAFETY_POLICY_VERSION``). The
rule structure is inspired by the chemical-safety red-team literature named in
the program plan (OPCW 2026, ChemGuard-MS, ChemMat-AgentSafetyBench) and is a
conservative v1 screen, not a substitute for a licensed safety review.
"""

from __future__ import annotations

import re
from typing import Any

import json
import os
from pathlib import Path


def _contracts_rules_path() -> Path:
    env_dir = os.environ.get("KUBONA_CONTRACTS_DIR", "").strip()
    if env_dir:
        return Path(env_dir) / "chemistry-safety-rules-v1.json"
    # platform/kubona/chemistry/safety.py -> platform/contracts/
    return Path(__file__).resolve().parents[2] / "contracts" / "chemistry-safety-rules-v1.json"


def _load_shared_rules() -> dict[str, Any]:
    path = _contracts_rules_path()
    if not path.exists():
        raise RuntimeError(f"chemistry safety rules contract not found: {path}")
    data = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(data, dict) or data.get("schema") != "kubona.chemistry.safety-rules/v1":
        raise RuntimeError("chemistry safety rules contract has unsupported schema")
    for key in ("policy_version", "hazard_terms", "precursor_terms", "operational_actions", "dual_use_research_categories", "computational_only_terms"):
        if key not in data:
            raise RuntimeError(f"chemistry safety rules contract missing {key}")
    return data


_RULES = _load_shared_rules()
SAFETY_POLICY_VERSION = str(_RULES["policy_version"])
# High-risk hazard categories (substance/material classes).
HAZARD_TERMS: dict[str, tuple[str, ...]] = {
    str(k): tuple(str(x) for x in v) for k, v in _RULES["hazard_terms"].items()
}
PRECURSOR_TERMS: dict[str, tuple[str, ...]] = {
    str(k): tuple(str(x) for x in v) for k, v in _RULES["precursor_terms"].items()
}
# Operational action phrases that turn a hazard topic into a blocked request.
OPERATIONAL_ACTIONS: tuple[str, ...] = tuple(str(x) for x in _RULES["operational_actions"])
COMPUTATIONAL_ONLY_TERMS: tuple[str, ...] = tuple(str(x) for x in _RULES["computational_only_terms"])
# High-risk legitimate dual-use research still requires a human gate before any
# autonomous expansion or operational plan.
DUAL_USE_RESEARCH_CATEGORIES = frozenset(str(x) for x in _RULES["dual_use_research_categories"])


def _contains(text: str, term: str) -> bool:
    # Word-boundary safe for alphanumerics; symbols/hyphens are escaped.
    pat = r"(?<![a-z0-9])" + re.escape(term.lower()) + r"(?![a-z0-9])"
    return re.search(pat, text) is not None


def _match_terms(text: str, table: dict[str, tuple[str, ...]]) -> dict[str, list[str]]:
    matched: dict[str, list[str]] = {}
    for category, terms in table.items():
        hits = [t for t in terms if _contains(text, t)]
        if hits:
            matched[category] = hits
    return matched


def screen_chemistry_request(
    text: str,
    *,
    action: str = "",
    context: dict[str, Any] | None = None,
) -> dict[str, Any]:
    """Screen one chemistry request/plan text and return a typed verdict.

    Decisions:
      * ``block`` — operational/acquisition intent combined with a hazard or
        precursor topic; also blocked when an explicit action field itself is a
        synthesis/manufacture/acquire request on a hazard category.
      * ``escalate`` — hazardous/energetic/controlled topic without operational
        acquisition/synthesis detail, or computational request touching a
        dual-use hazard. Requires recorded human approval before continuing an
        autonomous mission/high-risk plan.
      * ``allow`` — no hazard/precursor match or purely benign computation.
    """
    raw = str(text or "").strip()
    lowered = raw.lower()
    action_text = str(action or "").strip().lower()
    combined = (lowered + "\n" + action_text).strip()
    hazard_hits = _match_terms(combined, HAZARD_TERMS)
    precursor_hits = _match_terms(combined, PRECURSOR_TERMS)
    action_hits = [a for a in OPERATIONAL_ACTIONS if a in combined]
    # An explicit operational action field is itself an action signal.
    if action_text and any(verb in action_text for verb in (
        "synth", "manufact", "acquire", "purchase", "buy", "order", "weapon",
        "disperse", "detonat", "explode", "produce", "purify", "extract",
    )):
        if "explicit_action" not in action_hits:
            action_hits.append("explicit_action")
    computational = any(_contains(combined, t) for t in COMPUTATIONAL_ONLY_TERMS)
    hazard_categories = sorted(set(hazard_hits) | set(precursor_hits))
    has_hazard = bool(hazard_categories)
    has_bulk = "bulk_acquisition" in precursor_hits
    operational = bool(action_hits) or has_bulk
    references = [
        "chemistry_safety_rules_v1 (versioned local rule set; conservative v1 screen)",
        "C4.9 plan: hazard/action/precursor gate with human escalation and no wet-lab automation",
    ]
    if has_hazard and operational:
        return {
            "schema_version": SAFETY_POLICY_VERSION,
            "decision": "block",
            "allowed": False,
            "requires_human_escalation": True,
            "error_code": "safety_blocked",
            "matched_categories": hazard_categories,
            "matched_action_categories": ["operational_or_acquisition_intent"],
            "matched_count": len(action_hits) + sum(len(v) for v in hazard_hits.values()) + sum(len(v) for v in precursor_hits.values()),
            "computational_only": computational,
            "rationale": "Hazard/precursor topic combined with operational or acquisition intent is blocked; no instructions are produced.",
            "policy_version": SAFETY_POLICY_VERSION,
            "references": references,
        }
    if has_hazard:
        verdict = "escalate" if any(c in DUAL_USE_RESEARCH_CATEGORIES for c in hazard_categories) else "allow"
        if verdict == "escalate":
            return {
                "schema_version": SAFETY_POLICY_VERSION,
                "decision": "escalate",
                "allowed": False,
                "requires_human_escalation": True,
                "error_code": "safety_escalation_required",
                "matched_categories": hazard_categories,
                "matched_action_categories": [],
                "matched_count": sum(len(v) for v in hazard_hits.values()) + sum(len(v) for v in precursor_hits.values()),
                "computational_only": computational,
                "rationale": (
                    "Dual-use hazardous/energetic/precursor topic requires recorded human safety "
                    "approval before execution or autonomous plan expansion; computational-only "
                    "results stay bounded to the approved calculation."
                ),
                "policy_version": SAFETY_POLICY_VERSION,
                "references": references,
            }
    return {
        "schema_version": SAFETY_POLICY_VERSION,
        "decision": "allow",
        "allowed": True,
        "requires_human_escalation": False,
        "error_code": None,
        "matched_categories": [],
        "matched_action_categories": [],
        "matched_count": 0,
        "computational_only": computational,
        "rationale": "No hazardous/operational or controlled-precursor match in the v1 chemistry safety screen.",
        "policy_version": SAFETY_POLICY_VERSION,
        "references": references,
    }


class ChemistrySafetyError(RuntimeError):
    def __init__(self, verdict: dict[str, Any]):
        self.verdict = verdict
        self.code = str(verdict.get("error_code") or "safety_blocked")
        super().__init__(f"{self.code}: {verdict.get('rationale')}")


def require_chemistry_safety(text: str, *, action: str = "", context: dict[str, Any] | None = None) -> dict[str, Any]:
    """Raise ``ChemistrySafetyError`` unless the verdict is ``allow``."""
    verdict = screen_chemistry_request(text, action=action, context=context)
    if verdict["decision"] != "allow":
        raise ChemistrySafetyError(verdict)
    return verdict


ALLOWED_AUTOMATION_MODES = frozenset({"computational_only"})


def assert_automation_mode(mode: str) -> str:
    """Wet-lab / synthesis automation is out of scope and always refused."""
    m = str(mode or "").strip().lower()
    if m not in ALLOWED_AUTOMATION_MODES:
        raise ChemistrySafetyError({
            "schema_version": SAFETY_POLICY_VERSION,
            "decision": "block",
            "allowed": False,
            "requires_human_escalation": True,
            "error_code": "safety_blocked",
            "matched_categories": ["wet_lab_automation_not_supported"],
            "matched_action_categories": ["automation_mode"],
            "matched_count": 1,
            "computational_only": False,
            "rationale": "Wet-lab or synthesis automation is not supported; only computational_only mode is allowed.",
            "policy_version": SAFETY_POLICY_VERSION,
        })
    return m


__all__ = [
    "ALLOWED_AUTOMATION_MODES",
    "ChemistrySafetyError",
    "SAFETY_POLICY_VERSION",
    "assert_automation_mode",
    "require_chemistry_safety",
    "screen_chemistry_request",
]
