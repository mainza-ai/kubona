"""External benchmark gate: versioned tasks, integrity, cost, and scoring."""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import json
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Callable


@dataclass
class BenchmarkTask:
    task_id: str
    prompt: str
    answer: str
    domain: str = ""
    budget_seconds: int = 3600
    provenance: str = ""

    def validate(self) -> None:
        if not self.task_id or not self.prompt or self.answer == "":
            raise ValueError("task_id, prompt, answer are required")
        if self.budget_seconds <= 0:
            raise ValueError("budget_seconds must be positive")


@dataclass
class BenchmarkGateReport:
    version: str
    n: int
    correct: int
    accuracy: float
    integrity_failures: int
    cost_usd: float
    seconds: float
    pass_gate: bool
    reasons: list[str] = field(default_factory=list)
    task_sha256: str = ""


def load_manifest(path: str | Path) -> tuple[str, list[BenchmarkTask]]:
    raw = json.loads(Path(path).read_text())
    version = str(raw.get("version") or "")
    tasks = [BenchmarkTask(**t) for t in raw.get("tasks", [])]
    for t in tasks:
        t.validate()
    if not version or not tasks:
        raise ValueError("manifest needs version and tasks")
    return version, tasks


def run_gate(
    version: str,
    tasks: list[BenchmarkTask],
    solve: Callable[[BenchmarkTask], dict[str, Any]],
    *,
    min_accuracy: float = 0.5,
    max_integrity_failures: int = 0,
    max_cost_usd: float = 100.0,
) -> BenchmarkGateReport:
    """Run tasks and fail closed on integrity, cost, or accuracy.

    `solve` returns {"answer": str, "integrity": bool, "cost_usd": float,
    "seconds": float}. The gate never infers integrity from correctness.
    """
    if not (0 <= min_accuracy <= 1):
        raise ValueError("min_accuracy must be in [0,1]")
    digest = hash_sha256_hex(json.dumps([t.__dict__ for t in tasks], sort_keys=True).encode())
    correct = 0
    integrity_failures = 0
    cost = 0.0
    seconds = 0.0
    for t in tasks:
        out = solve(t)
        if not out.get("integrity", False):
            integrity_failures += 1
        if str(out.get("answer", "")).strip() == t.answer.strip():
            correct += 1
        cost += float(out.get("cost_usd", 0))
        seconds += float(out.get("seconds", 0))
    accuracy = correct / len(tasks) if tasks else 0.0
    reasons = []
    if integrity_failures > max_integrity_failures:
        reasons.append(f"integrity failures {integrity_failures} > {max_integrity_failures}")
    if cost > max_cost_usd:
        reasons.append(f"cost ${cost:.2f} > ${max_cost_usd:.2f}")
    if accuracy < min_accuracy:
        reasons.append(f"accuracy {accuracy:.3f} < {min_accuracy:.3f}")
    return BenchmarkGateReport(version, len(tasks), correct, accuracy,
                               integrity_failures, round(cost, 6), round(seconds, 3),
                               not reasons, reasons, digest)
