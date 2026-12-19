"""Adaptive QEM selector evaluation under equal-shot offline budget (C3.4).

Evaluates a transparent evidence-only selector between raw (NONE) and fixed
-ZNE Richardson estimates using only measured scale/interval/conditioning
metadata from archived matrix runs (never the true value). Reports uplift vs
raw and fixed-ZNE baselines; adoption requires a measured uplift, otherwise
the negative result is recorded and nothing is adopted.
"""

from __future__ import annotations

from typing import Any


def evaluate_adaptive_qem_selector(
    matrix_result: dict[str, Any],
    *,
    condition_limit: float = 25.0,
    interval_width_limit: float = 0.75,
) -> dict[str, Any]:
    if not isinstance(matrix_result, dict) or not isinstance(matrix_result.get("runs"), list):
        return {"ok": False, "error_code": "invalid_problem", "error": "matrix_result.runs list required"}
    runs = [
        r for r in matrix_result["runs"]
        if isinstance(r, dict)
        and r.get("status") == "executed_noisy_simulation"
        and r.get("method") in ("NONE", "ZNE")
    ]
    by_key: dict[tuple[Any, Any, Any, Any], dict[str, dict[str, Any]]] = {}
    for r in runs:
        key = (r.get("circuit"), r.get("noise_rate"), r.get("seed"), r.get("shots"))
        by_key.setdefault(key, {})[str(r["method"])] = r
    decisions: list[dict[str, Any]] = []
    errors_adaptive: list[float] = []
    errors_raw: list[float] = []
    errors_zne: list[float] = []
    for key, methods in sorted(by_key.items(), key=lambda item: str(item[0])):
        raw = methods.get("NONE")
        zne = methods.get("ZNE")
        if not raw or not zne:
            continue
        true_value = float(raw.get("true_value", 0.0))
        raw_val = float(raw.get("value", 0.0))
        zne_val = float(zne.get("value", 0.0))
        interval = zne.get("interval_95") if isinstance(zne.get("interval_95"), list) else None
        width = abs(float(interval[1]) - float(interval[0])) if interval and len(interval) == 2 else float("inf")
        cond = float(zne.get("condition_number", float("inf")))
        clipped = bool(zne.get("clip", False))
        raw_min = min(float(v) for v in (raw_val, zne_val))
        raw_max = max(float(v) for v in (raw_val, zne_val))
        zne_valid = (
            cond <= float(condition_limit)
            and width <= float(interval_width_limit)
            and not clipped
            and (raw_min - 0.25) <= zne_val <= (raw_max + 0.25)
        )
        chosen_method = "ZNE" if zne_valid else "NONE"
        chosen_value = zne_val if chosen_method == "ZNE" else raw_val
        e_adapt = abs(chosen_value - true_value)
        e_raw = abs(raw_val - true_value)
        e_zne = abs(zne_val - true_value)
        errors_adaptive.append(e_adapt)
        errors_raw.append(e_raw)
        errors_zne.append(e_zne)
        decisions.append({
            "circuit": key[0], "noise_rate": key[1], "seed": key[2], "shots": key[3],
            "selected_method": chosen_method, "selected_value": chosen_value,
            "adaptive_abs_error": e_adapt, "raw_abs_error": e_raw, "zne_abs_error": e_zne,
            "zne_condition_number": cond, "zne_interval_width": width if width != float("inf") else None,
            "selection_inputs_used": ["raw_value", "zne_value", "interval_95", "condition_number", "clip"],
            "true_value_used_in_selection": False,
        })
    n = len(decisions)
    if n == 0:
        return {"ok": False, "error_code": "invalid_problem",
                "error": "no paired executed NONE/ZNE runs available for adaptive evaluation"}
    mean_adapt = float(sum(errors_adaptive) / n)
    mean_raw = float(sum(errors_raw) / n)
    mean_zne = float(sum(errors_zne) / n)
    best_baseline = min(mean_raw, mean_zne)
    uplift_vs_raw = mean_raw - mean_adapt
    uplift_vs_best = best_baseline - mean_adapt
    adopted = uplift_vs_best > 1e-6 and n >= 4
    return {
        "ok": True,
        "evaluation_version": "qem_adaptive_selector_eval_v1",
        "sample_count": n,
        "thresholds": {"condition_limit": float(condition_limit),
                       "interval_width_limit": float(interval_width_limit)},
        "mean_abs_error_adaptive": mean_adapt,
        "mean_abs_error_raw": mean_raw,
        "mean_abs_error_zne": mean_zne,
        "uplift_vs_raw": uplift_vs_raw,
        "uplift_vs_best_baseline": uplift_vs_best,
        "adopted": adopted,
        "decision": "adopt_adaptive_selector" if adopted else "negative_result_not_adopted",
        "decisions": decisions,
        "limitations": (
            "Offline equal-shot selector evaluation between NONE and fixed ZNE only; does not implement "
            "MoSAIC/EMRE and does not claim hardware advantage. Selection never reads true_value."
        ),
    }


__all__ = ["evaluate_adaptive_qem_selector"]
