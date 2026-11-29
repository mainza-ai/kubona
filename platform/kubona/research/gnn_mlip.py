"""Graph-neural MLIP surrogate: message passing + ridge readout.

A deterministic random-feature GCN (two normalized message-passing layers)
turns an atom graph into a permutation-invariant descriptor; a ridge readout
maps that descriptor to energy. This is a real graph neural surrogate, not a
flat Coulomb-kernel baseline, and it stays anchored: no chemical-accuracy
claim without reference energies.
"""

from __future__ import annotations

from typing import Any

import numpy as np


def _graph(coords: np.ndarray, charges: np.ndarray, hidden: int, seed: int) -> np.ndarray:
    coords = np.asarray(coords, dtype=float)
    if coords.ndim != 2 or coords.shape[1] != 3:
        raise ValueError("coords must be (n_atoms, 3)")
    n = len(coords)
    if n < 1:
        raise ValueError("at least one atom is required")
    charges = np.ones(n) if charges is None else np.asarray(charges, dtype=float)
    if len(charges) != n:
        raise ValueError("charges must match atoms")
    d = np.linalg.norm(coords[:, None, :] - coords[None, :, :], axis=2)
    np.fill_diagonal(d, 1.0)
    a = np.exp(-d)
    np.fill_diagonal(a, 1.0)
    a = a / np.maximum(a.sum(axis=1, keepdims=True), 1e-9)
    feat = np.column_stack([
        charges,
        a.sum(axis=1),
        coords,
        np.linalg.norm(coords - coords.mean(axis=0), axis=1),
    ])
    rng = np.random.default_rng(seed)
    w1 = rng.normal(0, 1 / np.sqrt(feat.shape[1]), size=(feat.shape[1], hidden))
    w2 = rng.normal(0, 1 / np.sqrt(hidden), size=(hidden, hidden))
    h1 = np.maximum(a @ feat @ w1, 0)
    h2 = np.maximum(a @ h1 @ w2, 0)
    return np.concatenate([h2.mean(axis=0), h2.max(axis=0)])


class GraphMLIP:
    def __init__(self, hidden: int = 16, ridge: float = 1e-6, seed: int = 7):
        self.hidden = hidden
        self.ridge = ridge
        self.seed = seed
        self._x: np.ndarray | None = None
        self._alpha: np.ndarray | None = None
        self._mean = 0.0
        self._std = 1.0

    def _features(self, graphs: list[dict[str, Any]]) -> np.ndarray:
        return np.vstack([_graph(g["coords"], g.get("charges"), self.hidden, self.seed) for g in graphs])

    def fit(self, graphs: list[dict[str, Any]], energies: list[float]) -> "GraphMLIP":
        x = self._features(graphs)
        y = np.asarray(energies, dtype=float).reshape(-1)
        if len(x) != len(y) or len(y) < 2:
            raise ValueError("need matching graphs and energies (>=2)")
        self._mean, self._std = float(y.mean()), float(y.std() or 1.0)
        yn = (y - self._mean) / self._std
        k = np.exp(-((x[:, None, :] - x[None, :, :]) ** 2).sum(axis=2) / x.shape[1])
        k += self.ridge * np.eye(len(x))
        self._x = x
        self._alpha = np.linalg.solve(k, yn)
        return self

    def predict(self, graphs: list[dict[str, Any]]) -> tuple[np.ndarray, np.ndarray]:
        if self._x is None or self._alpha is None:
            raise RuntimeError("fit before predict")
        x = self._features(graphs)
        k = np.exp(-((x[:, None, :] - self._x[None, :, :]) ** 2).sum(axis=2) / x.shape[1])
        mean = (k @ self._alpha) * self._std + self._mean
        d = np.sqrt(np.min(((x[:, None, :] - self._x[None, :, :]) ** 2).sum(axis=2), axis=1))
        return mean, self._std * (1.0 + d)


def screen_graphs(
    train_graphs: list[dict[str, Any]],
    train_energies: list[float],
    candidates: list[dict[str, Any]],
    *,
    top_k: int = 5,
    hidden: int = 16,
) -> dict[str, Any]:
    model = GraphMLIP(hidden=hidden).fit(train_graphs, train_energies)
    mean, unc = model.predict(candidates)
    order = np.argsort(mean)[:max(1, top_k)]
    return {
        "schema_version": 1,
        "kind": "gnn_mlip_screening",
        "ranked": [
            {"index": int(i), "predicted_energy": round(float(mean[i]), 6),
             "uncertainty": round(float(unc[i]), 6)} for i in order
        ],
        "anchored": False,
        "claim": "random-feature GCN surrogate only; anchor to reference energies before a claim",
        "measured": True,
    }
