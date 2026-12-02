"""Durable autonomous scientific mission runner.

The controller is intentionally bounded: a mission stops on declared success,
a concrete blocker, budget/deadline/step exhaustion, or no progress. It never
invents a success verdict. Experiment missions use Kubona's existing
hypothesis/plan/job/claim rails; math/advantage adapters fail closed unless a
real verifier/challenger is configured.
"""

from __future__ import annotations

from dataclasses import asdict, dataclass, field
from typing import Any


VALID_DOMAINS = {"experiment", "qec", "math", "advantage", "ml"}
VALID_STATUSES = {"draft", "running", "paused", "waiting_approval", "blocked", "completed", "failed", "aborted"}


@dataclass
class SuccessCriteria:
    kind: str  # plan_completed | verified_claim | metric | proof_checked | advantage_certified
    value: Any = None
    tolerance: float | None = None

    def validate(self) -> None:
        if self.kind not in {"plan_completed", "verified_claim", "metric", "proof_checked", "advantage_certified"}:
            raise ValueError(f"unknown success criterion {self.kind!r}")


@dataclass
class Constraints:
    budget_usd: float = 5.0
    max_steps: int = 5
    deadline_seconds: int = 3600
    max_no_progress: int = 2

    def validate(self) -> None:
        if self.budget_usd < 0 or self.budget_usd > 10000:
            raise ValueError("budget_usd must be in [0,10000]")
        if self.max_steps < 1 or self.max_steps > 100:
            raise ValueError("max_steps must be in [1,100]")
        if self.deadline_seconds < 30 or self.deadline_seconds > 30 * 24 * 3600:
            raise ValueError("deadline_seconds must be in [30, 30 days]")
        if self.max_no_progress < 1 or self.max_no_progress > 10:
            raise ValueError("max_no_progress must be in [1,10]")


@dataclass
class MissionStep:
    index: int
    action: str
    status: str
    plan_id: str = ""
    job_id: str = ""
    claim_ids: list[str] = field(default_factory=list)
    evidence: dict[str, Any] = field(default_factory=dict)
    reason: str = ""
    started_at: str = ""
    ended_at: str = ""


@dataclass
class Mission:
    mission_id: str
    session_id: str
    objective: str
    domain: str
    success: SuccessCriteria
    constraints: Constraints
    status: str = "draft"
    steps: list[MissionStep] = field(default_factory=list)
    evidence_refs: list[str] = field(default_factory=list)
    blocker: str = ""
    report: dict[str, Any] = field(default_factory=dict)
    created_at: str = ""
    updated_at: str = ""
    checkpoint: int = 0
    # spent_usd is the measured ledger spend (None until measured). The
    # admission ceiling consumed by executed plans is budget_committed_usd.
    spent_usd: float | None = None
    budget_committed_usd: float = 0.0
    measured_spend_usd: float | None = None
    spend_baseline_usd: float | None = None

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)

    @classmethod
    def from_dict(cls, raw: dict[str, Any]) -> "Mission":
        success = SuccessCriteria(**raw.pop("success"))
        constraints = Constraints(**raw.pop("constraints"))
        steps = [MissionStep(**s) for s in raw.pop("steps", [])]
        # Historical missions wrote the committed ceiling into spent_usd.
        # Migrate that value to budget_committed_usd and leave measured spend
        # unset until the ledger is read (never relabel a ceiling as spend).
        legacy_spent = raw.pop("spent_usd", None)
        if "budget_committed_usd" not in raw:
            # Pre-2026-11-30 rows only had spent_usd, which was the committed
            # ceiling. Migrate it to the committed field; measured stays unset.
            raw["budget_committed_usd"] = float(legacy_spent or 0.0)
        else:
            # New rows carry both: spent_usd is the measured alias and must
            # survive a round-trip.
            raw["spent_usd"] = legacy_spent
        return cls(success=success, constraints=constraints, steps=steps, **raw)

    def validate(self) -> None:
        if not self.objective.strip():
            raise ValueError("objective is required")
        if self.domain not in VALID_DOMAINS:
            raise ValueError(f"domain must be one of {sorted(VALID_DOMAINS)}")
        if not self.session_id.strip():
            raise ValueError("session_id is required")
        self.success.validate()
        self.constraints.validate()
        if self.status not in VALID_STATUSES:
            raise ValueError("invalid mission status")
