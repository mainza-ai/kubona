"""Availability-aware multi-objective research portfolio."""

from __future__ import annotations

from dataclasses import dataclass, field


@dataclass
class PortfolioCandidate:
    candidate_id: str
    title: str
    cognitive_availability: float  # novelty / prior-work gap
    execution_availability: float  # provider/budget/calibration readiness
    feasibility: float
    falsifiability: float
    evidence: float
    cost_usd: float = 0.0
    tags: list[str] = field(default_factory=list)

    def validate(self) -> None:
        for name in ("cognitive_availability", "execution_availability", "feasibility", "falsifiability", "evidence"):
            value = getattr(self, name)
            if value < 0 or value > 1:
                raise ValueError(f"{name} must be in [0,1]")
        if self.cost_usd < 0:
            raise ValueError("cost_usd must be non-negative")


@dataclass
class RankedCandidate:
    candidate_id: str
    title: str
    score: float
    availability: float
    cost_usd: float
    tags: list[str]


def rank_portfolio(
    candidates: list[PortfolioCandidate],
    *,
    cost_weight: float = 0.1,
    diversity_penalty: float = 0.05,
) -> list[RankedCandidate]:
    """Rank by a multi-objective score with a deterministic tag-diversity penalty.

    The score is not the only decision input: callers get the availability and
    cost columns so a portfolio can be diversified deliberately. Duplicate tags
    are penalized relative to earlier picks.
    """
    if not candidates:
        return []
    if cost_weight < 0 or diversity_penalty < 0:
        raise ValueError("weights must be non-negative")
    scored = []
    for c in candidates:
        c.validate()
        availability = (c.cognitive_availability + c.execution_availability) / 2
        score = (
            0.25 * c.cognitive_availability
            + 0.25 * c.execution_availability
            + 0.2 * c.feasibility
            + 0.15 * c.falsifiability
            + 0.15 * c.evidence
            - cost_weight * c.cost_usd
        )
        scored.append((score, availability, c))
    scored.sort(key=lambda x: (-x[0], x[2].candidate_id))
    out: list[RankedCandidate] = []
    seen_tags: dict[str, int] = {}
    for score, availability, c in scored:
        penalty = sum(diversity_penalty * seen_tags.get(t, 0) for t in c.tags)
        out.append(RankedCandidate(c.candidate_id, c.title, round(score - penalty, 6),
                                   availability, c.cost_usd, c.tags))
        for t in c.tags:
            seen_tags[t] = seen_tags.get(t, 0) + 1
    out.sort(key=lambda r: (-r.score, r.candidate_id))
    return out


def portfolio_metrics(ranked: list[RankedCandidate]) -> dict[str, float]:
    if not ranked:
        return {"n": 0, "mean_availability": 0, "tag_diversity": 0, "mean_cost": 0}
    tags = {t for r in ranked for t in r.tags}
    return {
        "n": len(ranked),
        "mean_availability": round(sum(r.availability for r in ranked) / len(ranked), 6),
        "tag_diversity": round(len(tags) / max(1, sum(len(r.tags) for r in ranked)), 6),
        "mean_cost": round(sum(r.cost_usd for r in ranked) / len(ranked), 6),
    }
