"""Sparse symbolic regression with holdout and explicit candidate status.

This is a small, dependency-light equation discoverer: build a library of
candidate terms, fit by least squares, prune small coefficients, and report
train/holdout error. It never calls a discovered law a theorem.
"""

from __future__ import annotations

import itertools
from typing import Any

import numpy as np


def _library(x: np.ndarray) -> tuple[list[str], np.ndarray]:
    cols = [np.ones(len(x))]
    names = ["1"]
    for j in range(x.shape[1]):
        for power in (1, 2, 3):
            cols.append(x[:, j] ** power)
            names.append(f"x{j+1}^{power}")
        cols.append(np.sin(x[:, j]))
        names.append(f"sin(x{j+1})")
    for a, b in itertools.combinations(range(x.shape[1]), 2):
        cols.append(x[:, a] * x[:, b])
        names.append(f"x{a+1}*x{b+1}")
    return names, np.column_stack(cols)


def discover_law(
    x: np.ndarray,
    y: np.ndarray,
    *,
    max_terms: int = 4,
    threshold: float = 0.05,
    holdout: float = 0.25,
) -> dict[str, Any]:
    """Discover a sparse closed-form candidate and report holdout error.

    x may be 1-D (n,) or 2-D (n, d). At least 8 samples are required. The
    returned `status` is `candidate`, never `theorem`.
    """
    x = np.asarray(x, dtype=float)
    if x.ndim == 1:
        x = x.reshape(-1, 1)
    y = np.asarray(y, dtype=float).reshape(-1)
    if x.ndim != 2 or x.shape[0] != y.shape[0] or len(y) < 8:
        raise ValueError("x and y must share at least 8 samples; x is (n,) or (n,d)")
    if not (0 < holdout < 1):
        raise ValueError("holdout must be in (0,1)")
    n = len(y)
    split = max(4, int(n * (1 - holdout)))
    xtr, ytr = x[:split], y[:split]
    xte, yte = x[split:], y[split:]
    names, A = _library(xtr)
    active = list(range(len(names)))
    coef = np.zeros(len(names))
    for _ in range(max_terms + 1):
        if not active:
            break
        sol, *_ = np.linalg.lstsq(A[:, active], ytr, rcond=None)
        coef = np.zeros(len(names))
        coef[active] = sol
        strongest = sorted(active, key=lambda i: abs(coef[i]), reverse=True)
        keep = strongest[:max_terms]
        keep = [i for i in keep if abs(coef[i]) >= threshold]
        # Drop the intercept only if it is below threshold and others survive.
        if set(keep) == set(active):
            break
        active = keep
    if not active:
        return {"status": "unresolved", "terms": [], "coefficients": [], "reason": "no term cleared threshold"}
    # Refit selected terms on train and evaluate on holdout.
    sol, *_ = np.linalg.lstsq(A[:, active], ytr, rcond=None)
    _, Ate = _library(xte)
    pred = Ate[:, active] @ sol
    rmse = float(np.sqrt(np.mean((pred - yte) ** 2)))
    baseline = float(np.sqrt(np.mean((yte - np.mean(ytr)) ** 2)))
    terms = [names[i] for i in active]
    return {
        "schema_version": 1,
        "kind": "symbolic_regression",
        "status": "candidate",
        "terms": terms,
        "coefficients": [round(float(v), 8) for v in sol],
        "equation": " + ".join(f"{v:.6g}*{t}" for v, t in zip(sol, terms)),
        "holdout_rmse": round(rmse, 8),
        "baseline_rmse": round(baseline, 8),
        "improved_over_mean": bool(rmse < baseline),
        "measured": True,
        "claim": "candidate law; not a theorem",
    }
