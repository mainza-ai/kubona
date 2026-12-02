"""Blame-Before-Repair 3-Layer Failure Classifier (F-01).

Grounded in Lacuna hypothesis 895035e6 ("Blame-Before-Repair Routing of Lab
Automation Failures for Small Local Models"): before a small local model
(oMLX / Ollama) attempts to repair a failed mission or autoresearch step,
classify the root cause into one of three orthogonal layers so the agent does
not corrupt working code on a transient infrastructure fault or re-run a
scientifically disconfirmed hypothesis:

  1. `code_bug`         — syntax, type, schema, assertion, or serialization error
                          -> route to targeted code/spec patch.
  2. `execution_fault`  — timeout, daemon/bridge unreachable, lock contention,
                          OOM, rate-limit, or transient HTTP 5xx
                          -> route to bounded backoff/retry or operator infra alert
                             (NEVER mutate code!).
  3. `hypothesis_miss`  — job completed cleanly and measured a result that failed
                          the scientific gate (e.g. LER above target, delta > 1.6 mHa,
                          non-claimable CI, proof rejected by Lean kernel)
                          -> route to hypothesis revision / MemRL strategic failure
                             retention (NEVER retry identical spec!).
"""

from __future__ import annotations

import re
from dataclasses import dataclass
from typing import Literal

BlameLayer = Literal["code_bug", "execution_fault", "hypothesis_miss"]
RepairAction = Literal["patch_code", "retry_with_backoff", "revise_hypothesis_and_retain_negative"]

_EXECUTION_PATTERNS = (
    r"timed?\s*out",
    r"deadline\s+exceeded",
    r"connection\s+refused",
    r"bridge[_\s]+unavailable",
    r"http\s*50[0234]",
    r"rate\s*limit|429",
    r"out\s+of\s+memory|oom|killed",
    r"lock|busy|lease\s+expired|contention",
    r"interrupted|outcome_unknown",
)

_CODE_PATTERNS = (
    r"syntaxerror|typeerror|valueerror|keyerror|attributeerror|importerror",
    r"traceback\s+\(most\s+recent\s+call",
    r"jsondecodeerror|invalid\s+json|unknown\s+field|schema",
    r"assertionerror|indexerror|zerodivisionerror",
    r"bad_request|http\s*400|unprocessable",
)

_HYPOTHESIS_PATTERNS = (
    r"above\s+chemical\s+accuracy|>\s*1\.6\s*mha|not\s+claimable",
    r"model\s+adequacy|chi2_red|underpowered|power\s+gate",
    r"ler\s+exceed|failed\s+threshold|metric\s+not\s+met|not\s+reproduced",
    r"sorryax|illegal\s+axiom|unsolved\s+goals|formalization\s+audit\s+failed",
    r"disconfirmed|refuted|worse\s+than\s+baseline",
)


@dataclass(frozen=True)
class BlameVerdict:
    layer: BlameLayer
    action: RepairAction
    confidence: float
    matched_rule: str
    should_mutate_code: bool
    should_retry_identical: bool


def classify_failure(
    reason: str,
    *,
    completed_cleanly: bool = False,
    exit_code: int | None = None,
) -> BlameVerdict:
    """Classify a failed mission/experiment step before routing repair."""
    text = (reason or "").strip().lower()

    if completed_cleanly:
        return BlameVerdict(
            layer="hypothesis_miss",
            action="revise_hypothesis_and_retain_negative",
            confidence=0.92,
            matched_rule="completed_cleanly_gate_miss",
            should_mutate_code=False,
            should_retry_identical=False,
        )

    for pat in _EXECUTION_PATTERNS:
        if re.search(pat, text):
            return BlameVerdict(
                layer="execution_fault",
                action="retry_with_backoff",
                confidence=0.90,
                matched_rule=pat,
                should_mutate_code=False,
                should_retry_identical=True,
            )

    for pat in _HYPOTHESIS_PATTERNS:
        if re.search(pat, text):
            return BlameVerdict(
                layer="hypothesis_miss",
                action="revise_hypothesis_and_retain_negative",
                confidence=0.88,
                matched_rule=pat,
                should_mutate_code=False,
                should_retry_identical=False,
            )

    for pat in _CODE_PATTERNS:
        if re.search(pat, text):
            return BlameVerdict(
                layer="code_bug",
                action="patch_code",
                confidence=0.90,
                matched_rule=pat,
                should_mutate_code=True,
                should_retry_identical=False,
            )

    if exit_code in (124, 137, 143):
        return BlameVerdict(
            layer="execution_fault",
            action="retry_with_backoff",
            confidence=0.80,
            matched_rule=f"signal_exit_{exit_code}",
            should_mutate_code=False,
            should_retry_identical=True,
        )

    # Conservative fallback: treat unclassified non-completed failures as code/spec bugs
    # requiring inspection rather than blind identical retries.
    return BlameVerdict(
        layer="code_bug",
        action="patch_code",
        confidence=0.55,
        matched_rule="default_unclassified",
        should_mutate_code=True,
        should_retry_identical=False,
    )
