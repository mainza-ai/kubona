"""Pre-dispatch QEM overhead/budget guards and power-gate calibration (C3.2/C3.3)."""

from __future__ import annotations

import math
from typing import Any


def pre_dispatch_qem_guard(
    *,
    method: str,
    n_qubits: int,
    n_2q_gates: int,
    shots: int,
    budget_usd: float = 0.0,
    ru_budget: float | None = None,
    usd_per_second: float = 0.0,
    max_total_shots: int = 5_000_000,
    tolerance_mha: float = 1.6,
    require_power_ok: bool = True,
) -> dict[str, Any]:
    """Fail-closed pre-dispatch shot/RU/cost guard from the existing power model.

    Explicit price inputs only (default 0.0 local/offline). Returns allowed=false
    with specific blockers when estimated shots/RU/USD exceed budgets or the
    statistical power gate fails when required.
    """
    from kubona.mitigation.power_gate import assess_statistical_power

    if not isinstance(budget_usd, (int, float)) or not math.isfinite(float(budget_usd)) or float(budget_usd) < 0:
        raise ValueError("budget_usd must be finite and >= 0")
    if not isinstance(usd_per_second, (int, float)) or not math.isfinite(float(usd_per_second)) or float(usd_per_second) < 0:
        raise ValueError("usd_per_second must be finite and >= 0")
    if ru_budget is not None:
        if not isinstance(ru_budget, (int, float)) or not math.isfinite(float(ru_budget)) or float(ru_budget) < 0:
            raise ValueError("ru_budget must be finite and >= 0")
    if isinstance(max_total_shots, bool) or not isinstance(max_total_shots, int) or max_total_shots < 1:
        raise ValueError("max_total_shots must be a positive integer")
    est = assess_statistical_power(
        method=method, n_qubits=int(n_qubits), n_2q_gates=int(n_2q_gates),
        shots=int(shots), tolerance_mha=float(tolerance_mha),
    ) if str(method).upper() != "AUTO" else None
    if est is None:
        return {"ok": False, "allowed": False, "error_code": "invalid_problem",
                "error": "AUTO is an advisor, not a pre-dispatch overhead estimate; choose an explicit method"}
    estimated_shots = int(est.get("estimated_total_shots") or 0)
    estimated_qpu_seconds = float(est.get("estimated_qpu_seconds") or 0.0)
    estimated_ru = float(est.get("estimated_ru") or 0.0)
    estimated_usd = estimated_qpu_seconds * float(usd_per_second)
    blockers: list[str] = []
    if estimated_shots > max_total_shots:
        blockers.append(f"estimated_total_shots {estimated_shots} exceeds cap {max_total_shots}")
    if ru_budget is not None and estimated_ru > float(ru_budget):
        blockers.append(f"estimated_ru {estimated_ru:.6f} exceeds ru_budget {float(ru_budget):.6f}")
    if estimated_usd > float(budget_usd):
        blockers.append(f"estimated_usd {estimated_usd:.6f} exceeds budget_usd {float(budget_usd):.6f}")
    if require_power_ok and est.get("power_ok") is not True:
        blockers.append(f"statistical power gate not satisfied (predicted consecutive pass prob {est.get('predicted_consecutive_2x_pass_prob')})")
    allowed = len(blockers) == 0
    return {
        "ok": True,
        "allowed": allowed,
        "decision": "allow" if allowed else "block",
        "blockers": blockers,
        "method": str(method).upper(),
        "estimate_only": True,
        "power_estimate": est,
        "estimated_total_shots": estimated_shots,
        "estimated_qpu_seconds": estimated_qpu_seconds,
        "estimated_ru": estimated_ru,
        "estimated_usd": estimated_usd,
        "budget_usd": float(budget_usd),
        "ru_budget": float(ru_budget) if ru_budget is not None else None,
        "usd_per_second": float(usd_per_second),
        "assumptions": [
            "Pre-dispatch model uses existing assess_statistical_power predictions; no execution or spend.",
            "estimated_usd = estimated_qpu_seconds * caller usd_per_second (0 local/offline default).",
        ],
        "limitations": "Guard over predicted overhead/cost only; actual hardware timing/cost requires measured vendor usage.",
    }


def calibrate_power_gate_from_matrix(matrix_result: dict[str, Any], *,
                                     min_samples: int = 20) -> dict[str, Any]:
    """Evaluate observed CI coverage/error on archived offline matrix runs.

    Thresholds are NOT auto-updated from this function; it reports calibration
    evidence and flags insufficiency when the sample count is below min_samples.
    """
    if not isinstance(matrix_result, dict) or not isinstance(matrix_result.get("runs"), list):
        return {"ok": False, "error_code": "invalid_problem", "error": "matrix_result.runs list required"}
    executed = [
        r for r in matrix_result["runs"]
        if isinstance(r, dict) and r.get("status") == "executed_noisy_simulation" and r.get("method") == "ZNE"
        and isinstance(r.get("interval_95"), list) and len(r["interval_95"]) == 2 and "true_value" in r
    ]
    covered = 0
    for r in executed:
        lo, hi = float(r["interval_95"][0]), float(r["interval_95"][1])
        tv = float(r["true_value"])
        if lo <= tv <= hi:
            covered += 1
    n = len(executed)
    coverage = float(covered / n) if n else None
    mean_abs_err = float(sum(float(r.get("abs_error", 0.0)) for r in executed) / n) if n else None
    sufficient = n >= int(min_samples)
    return {
        "ok": True,
        "calibration_version": "qem_power_gate_calibration_v1",
        "sample_count": n,
        "min_samples_required": int(min_samples),
        "sample_sufficient": sufficient,
        "observed_ci95_coverage": coverage,
        "mean_abs_error": mean_abs_err,
        "thresholds_updated": False,
        "status": "calibration_evidence_recorded" if sufficient else "insufficient_samples_for_threshold_update",
        "limitations": (
            "Offline ZNE matrix subset only; sample count below min_samples cannot justify changing power-gate thresholds. "
            "No thresholds are mutated automatically."
        ),
    }


__all__ = ["calibrate_power_gate_from_matrix", "pre_dispatch_qem_guard"]
