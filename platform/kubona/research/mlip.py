"""Anchored MLIP-style screening: kernel ridge surrogate with uncertainty.

No Torch and no claim of first-principles accuracy. The surrogate maps
Coulomb-matrix descriptors to energies; predictions carry a distance-based
uncertainty and must be anchored to exact/reference calculations before any
chemical-accuracy claim.
"""

from __future__ import annotations

from typing import Any

import numpy as np


def coulomb_matrix(coords: np.ndarray, charges: np.ndarray | None = None) -> np.ndarray:
    """Flattened Coulomb matrix: Z_i Z_j / r_ij off-diagonal, 0.5 Z_i^2.4 diagonal."""
    coords = np.asarray(coords, dtype=float)
    if coords.ndim != 2 or coords.shape[1] != 3:
        raise ValueError("coords must be (n_atoms, 3)")
    n = len(coords)
    charges = np.ones(n) if charges is None else np.asarray(charges, dtype=float)
    if len(charges) != n:
        raise ValueError("charges must match atoms")
    m = np.zeros((n, n))
    for i in range(n):
        m[i, i] = 0.5 * charges[i] ** 2.4
        for j in range(i + 1, n):
            r = float(np.linalg.norm(coords[i] - coords[j]))
            if r < 1e-9:
                raise ValueError("atoms must not coincide")
            m[i, j] = m[j, i] = charges[i] * charges[j] / r
    return m.ravel()


class MLIPSurrogate:
    """Kernel ridge regression with an RBF kernel and distance uncertainty."""

    def __init__(self, gamma: float = 1e-3, ridge: float = 1e-6):
        self.gamma = gamma
        self.ridge = ridge
        self._x: np.ndarray | None = None
        self._alpha: np.ndarray | None = None
        self._mean = 0.0
        self._std = 1.0

    def fit(self, descriptors: np.ndarray, energies: np.ndarray) -> "MLIPSurrogate":
        x = np.asarray(descriptors, dtype=float)
        y = np.asarray(energies, dtype=float).reshape(-1)
        if x.ndim != 2 or x.shape[0] != len(y) or len(y) < 2:
            raise ValueError("need at least 2 descriptor rows matching energies")
        self._mean, self._std = float(np.mean(y)), float(np.std(y) or 1.0)
        yn = (y - self._mean) / self._std
        k = np.exp(-self.gamma * ((x[:, None, :] - x[None, :, :]) ** 2).sum(axis=2))
        k += self.ridge * np.eye(len(x))
        self._x = x
        self._alpha = np.linalg.solve(k, yn)
        return self

    def predict(self, descriptors: np.ndarray) -> tuple[np.ndarray, np.ndarray]:
        if self._x is None or self._alpha is None:
            raise RuntimeError("fit before predict")
        x = np.asarray(descriptors, dtype=float)
        k = np.exp(-self.gamma * ((x[:, None, :] - self._x[None, :, :]) ** 2).sum(axis=2))
        mean = (k @ self._alpha) * self._std + self._mean
        # Distance-based uncertainty: farther from training data is less certain.
        d = np.sqrt(np.min(((x[:, None, :] - self._x[None, :, :]) ** 2).sum(axis=2), axis=1))
        unc = self._std * (1.0 + d)
        return mean, unc


def screen_candidates(
    train_descriptors: np.ndarray,
    train_energies: np.ndarray,
    candidates: np.ndarray,
    *,
    top_k: int = 5,
    gamma: float = 1e-3,
) -> dict[str, Any]:
    """Fit the surrogate and rank candidates by predicted energy with uncertainty."""
    sur = MLIPSurrogate(gamma=gamma).fit(train_descriptors, train_energies)
    mean, unc = sur.predict(candidates)
    order = np.argsort(mean)[:max(1, top_k)]
    ranked = [{"index": int(i), "predicted_energy": round(float(mean[i]), 6),
               "uncertainty": round(float(unc[i]), 6)} for i in order]
    return {
        "schema_version": 1,
        "kind": "mlip_screening",
        "ranked": ranked,
        "anchored": False,
        "claim": "surrogate screening only; anchor to exact/reference energies before a claim",
        "measured": True,
    }
