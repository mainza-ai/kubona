"""Advisory Calibrated Tabular Predictors (R3) — Pure NumPy with Brier & ECE Gates.

Every model emitted here is strictly ``advisory_only=True``: it informs operator
triage, pre-flight warnings, and hypothesis ranking, NEVER bypassing Kubona's
hard budget, autonomy, or dual-use enforcement rails.
"""

from __future__ import annotations

from typing import Any

import numpy as np

from .datasets import DatasetManifest


def brier_score(y_true: np.ndarray, probs: np.ndarray) -> float:
    y = np.asarray(y_true, dtype=float)
    p = np.clip(np.asarray(probs, dtype=float), 0.0, 1.0)
    if len(y) == 0:
        return 1.0
    return float(np.mean((p - y) ** 2))


def expected_calibration_error(y_true: np.ndarray, probs: np.ndarray, *, n_bins: int = 5) -> float:
    y = np.asarray(y_true, dtype=float)
    p = np.clip(np.asarray(probs, dtype=float), 0.0, 1.0)
    if len(y) == 0:
        return 1.0
    bins = np.linspace(0.0, 1.0, n_bins + 1)
    ece = 0.0
    n = float(len(y))
    for i in range(n_bins):
        lo, hi = bins[i], bins[i + 1]
        mask = (p >= lo) & (p <= hi if i == n_bins - 1 else p < hi)
        if not np.any(mask):
            continue
        conf = float(np.mean(p[mask]))
        acc = float(np.mean(y[mask]))
        ece += (np.sum(mask) / n) * abs(acc - conf)
    return float(ece)


class CalibratedLogisticModel:
    """L2-regularized logistic regression with Platt temperature scaling (pure NumPy)."""

    def __init__(self, *, l2: float = 0.2, lr: float = 0.3, epochs: int = 300) -> None:
        self.l2 = float(l2)
        self.lr = float(lr)
        self.epochs = int(epochs)
        self.weights: np.ndarray | None = None
        self.bias: float = 0.0
        self.temperature: float = 1.0

    @staticmethod
    def _sigmoid(z: np.ndarray) -> np.ndarray:
        z_clip = np.clip(z, -30.0, 30.0)
        return 1.0 / (1.0 + np.exp(-z_clip))

    def fit(self, x_train: np.ndarray, y_train: np.ndarray, x_val: np.ndarray | None = None, y_val: np.ndarray | None = None) -> "CalibratedLogisticModel":
        x = np.asarray(x_train, dtype=float)
        y = np.asarray(y_train, dtype=float)
        n, d = x.shape
        w = np.zeros(d, dtype=float)
        b = 0.0
        for _ in range(self.epochs):
            preds = self._sigmoid(x @ w + b)
            err = preds - y
            grad_w = (x.T @ err) / max(1, n) + self.l2 * w / max(1, n)
            grad_b = float(np.mean(err))
            w -= self.lr * grad_w
            b -= self.lr * grad_b
        self.weights = w
        self.bias = b

        # Temperature calibration on held-out validation fold (Platt scaling)
        if x_val is not None and y_val is not None and len(y_val) > 0:
            logits = np.asarray(x_val, dtype=float) @ w + b
            best_t, best_brier = 1.0, float("inf")
            for t in (0.5, 0.75, 1.0, 1.25, 1.5, 2.0, 3.0):
                p = self._sigmoid(logits / t)
                bs = brier_score(y_val, p)
                if bs < best_brier:
                    best_brier = bs
                    best_t = t
            self.temperature = best_t
        return self

    def predict_proba(self, x: np.ndarray) -> np.ndarray:
        if self.weights is None:
            raise RuntimeError("model must be fit before predict_proba")
        logits = np.asarray(x, dtype=float) @ self.weights + self.bias
        return self._sigmoid(logits / max(1e-4, self.temperature))

    def to_weights_dict(self) -> dict[str, Any]:
        return {
            "kind": "calibrated_logistic_v1",
            "advisory_only": True,
            "weights": [round(float(v), 8) for v in (self.weights if self.weights is not None else [])],
            "bias": round(float(self.bias), 8),
            "temperature": round(float(self.temperature), 6),
        }

    @classmethod
    def from_weights_dict(cls, data: dict[str, Any]) -> "CalibratedLogisticModel":
        m = cls()
        m.weights = np.asarray(data["weights"], dtype=float)
        m.bias = float(data["bias"])
        m.temperature = float(data.get("temperature", 1.0))
        return m


def train_advisory_predictor(manifest: DatasetManifest) -> tuple[CalibratedLogisticModel, dict[str, Any]]:
    """Train & evaluate a calibrated advisory predictor on a DatasetManifest."""
    x_tr = np.asarray([r["features"] for r in manifest.split.train], dtype=float)
    y_tr = np.asarray([r["label"] for r in manifest.split.train], dtype=float)
    x_va = np.asarray([r["features"] for r in manifest.split.val], dtype=float)
    y_va = np.asarray([r["label"] for r in manifest.split.val], dtype=float)
    x_te = np.asarray([r["features"] for r in manifest.split.test], dtype=float)
    y_te = np.asarray([r["label"] for r in manifest.split.test], dtype=float)

    model = CalibratedLogisticModel().fit(x_tr, y_tr, x_va, y_va)
    eval_x = x_te if len(y_te) > 0 else x_va
    eval_y = y_te if len(y_te) > 0 else y_va
    probs = model.predict_proba(eval_x)
    bs = brier_score(eval_y, probs)
    ece = expected_calibration_error(eval_y, probs)
    acc = float(np.mean((probs >= 0.5).astype(float) == eval_y)) if len(eval_y) > 0 else 0.0

    return model, {
        "task": manifest.task,
        "dataset_id": manifest.dataset_id,
        "brier_score": round(bs, 6),
        "ece": round(ece, 6),
        "accuracy": round(acc, 6),
        "advisory_only": True,
        "test_samples": len(eval_y),
    }
