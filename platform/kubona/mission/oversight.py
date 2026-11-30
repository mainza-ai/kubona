"""Oversight-capacity measurement and stop conditions."""

from __future__ import annotations

from dataclasses import dataclass, field


@dataclass
class OversightEvent:
    kind: str  # approval | review | override | integrity_failure
    minutes: float
    decision: str = ""
    at_step: int = 0


@dataclass
class OversightReport:
    events: int
    human_minutes: float
    approvals: int
    overrides: int
    integrity_failures: int
    minutes_per_step: float
    approvals_per_hour: float
    stop: bool
    reasons: list[str] = field(default_factory=list)


def measure(
    events: list[OversightEvent],
    *,
    steps: int,
    elapsed_seconds: float,
    max_human_minutes: float = 120.0,
    max_approvals_per_hour: float = 12.0,
    max_integrity_failures: int = 2,
) -> OversightReport:
    """Measure human load; stop when capacity or integrity thresholds are crossed."""
    if steps < 0 or elapsed_seconds < 0:
        raise ValueError("steps and elapsed_seconds must be non-negative")
    human = sum(max(0.0, e.minutes) for e in events)
    approvals = sum(1 for e in events if e.kind == "approval")
    overrides = sum(1 for e in events if e.kind == "override")
    integrity = sum(1 for e in events if e.kind == "integrity_failure")
    hours = max(elapsed_seconds / 3600.0, 1 / 3600.0)
    reasons = []
    if human > max_human_minutes:
        reasons.append(f"human minutes {human:.1f} exceed cap {max_human_minutes:.1f}")
    if approvals / hours > max_approvals_per_hour:
        reasons.append(f"approval rate {approvals/hours:.1f}/h exceeds cap {max_approvals_per_hour:.1f}/h")
    if integrity > max_integrity_failures:
        reasons.append(f"integrity failures {integrity} exceed cap {max_integrity_failures}")
    return OversightReport(
        events=len(events), human_minutes=round(human, 3), approvals=approvals,
        overrides=overrides, integrity_failures=integrity,
        minutes_per_step=round(human / steps, 3) if steps else 0.0,
        approvals_per_hour=round(approvals / hours, 3),
        stop=bool(reasons), reasons=reasons,
    )
