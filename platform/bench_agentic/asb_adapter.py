"""Autonomous Science Bench (ASB) Replay Adapter & Scorecard (WIK-03 / D4-D6).

Translates external ASB (`Open-SSI/autonomous-science-bench`) task specifications
into Kubona's verifiable scientific mission + scorecard format with zero QPU
spend and strict provenance metadata.
"""

from __future__ import annotations

import hashlib
import json
from dataclasses import dataclass
from typing import Any


ASB_UPSTREAM_REPO = "https://github.com/Open-SSI/autonomous-science-bench"


@dataclass(frozen=True)
class ASBTask:
    task_id: str
    domain: str
    objective: str
    success_metric: str
    target_threshold: float
    higher_is_better: bool = False
    seed: int = 7


def load_asb_tasks(raw_tasks: list[dict[str, Any]]) -> list[ASBTask]:
    tasks: list[ASBTask] = []
    for item in raw_tasks:
        tid = str(item.get("task_id") or item.get("id") or "").strip()
        if not tid:
            raise ValueError("ASB task missing task_id")
        raw_dom = str(item.get("domain") or "experiment").strip().lower()
        domain = raw_dom if raw_dom in ("experiment", "qec", "math", "advantage", "ml") else "experiment"
        tasks.append(
            ASBTask(
                task_id=tid,
                domain=domain,
                objective=str(item.get("objective") or item.get("prompt") or "").strip(),
                success_metric=str(item.get("success_metric") or "delta_mha").strip(),
                target_threshold=float(item.get("target_threshold", 1.6)),
                higher_is_better=bool(item.get("higher_is_better", False)),
                seed=int(item.get("seed", 7)),
            )
        )
    return tasks


def evaluate_asb_scorecard(
    tasks: list[ASBTask],
    outcomes: dict[str, dict[str, Any]],
    *,
    commit_sha: str = "local-dev",
) -> dict[str, Any]:
    """Produce a versioned, content-addressed ASB scorecard (zero QPU spend)."""
    rows: list[dict[str, Any]] = []
    passed = 0
    for task in tasks:
        out = outcomes.get(task.task_id) or {}
        val = out.get("measured_value")
        ok = False
        if isinstance(val, (int, float)):
            ok = (val >= task.target_threshold) if task.higher_is_better else (val <= task.target_threshold)
        if ok:
            passed += 1
        rows.append({
            "task_id": task.task_id,
            "domain": task.domain,
            "metric": task.success_metric,
            "threshold": task.target_threshold,
            "measured_value": val,
            "passed": ok,
            "provenance_hash": str(out.get("provenance_hash") or ""),
        })

    body = {
        "scorecard_version": "asb-v1",
        "upstream_repo": ASB_UPSTREAM_REPO,
        "commit_sha": commit_sha,
        "zero_qpu_spend": True,
        "total_tasks": len(tasks),
        "passed_tasks": passed,
        "pass_rate": round(passed / max(1, len(tasks)), 4),
        "results": rows,
    }
    digest = hashlib.sha256(json.dumps(body, sort_keys=True, separators=(",", ":")).encode("utf-8")).hexdigest()
    body["scorecard_sha256"] = digest
    return body
