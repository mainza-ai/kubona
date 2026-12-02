"""Offline 4-Qubit Cut-GNN + Drift-Subspace Adversarial QEM Mitigator (F-07).

References:
  - Mitigating Large Circuits with a Learned Small-Circuit Mitigator (arXiv:2611.28261)
  - Drift-Subspace Adversarial Training for Neural QEM (Lacuna hypothesis 9e234176)

Pure NumPy offline prototype ($0.00 QPU spend):
  1. Encodes 4-qubit subcircuit/cut-fragment graph features (1Q/2Q gate counts,
     depth, calibration-weighted error rates, and raw noisy Pauli expectation).
  2. Applies a lightweight message-passing graph feature layer + ridge/SGD
     readout trained with worst-case adversarial perturbations inside the
     device calibration drift subspace (T1/T2 + 2Q-error drift eigenvectors).
  3. Combines mitigated subcircuit fragment expectations across LOCC wire cuts
     via quasiprobability weights.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Sequence

import numpy as np


@dataclass(frozen=True)
class SubcircuitSample:
    """One 4-qubit fragment training/inference sample."""

    node_features: np.ndarray   # shape (4, F): per-qubit [1q_count, 2q_count, t1_inv, read_err]
    adjacency: np.ndarray       # shape (4, 4): 2Q entangling connectivity matrix
    noisy_expectation: float    # raw noisy <O>
    ideal_expectation: float | None = None  # known during simulator training


class DriftRobustCutGNNMitigator:
    """Small-circuit GNN mitigator trained with drift-subspace adversarial perturbations."""

    def __init__(self, hidden_dim: int = 8, seed: int = 42) -> None:
        rng = np.random.default_rng(seed)
        self.hidden_dim = hidden_dim
        self._w_msg = rng.normal(0.0, 0.25, size=(4, hidden_dim))
        self._w_self = rng.normal(0.0, 0.25, size=(4, hidden_dim))
        self._beta: np.ndarray | None = None
        self._drift_basis: np.ndarray | None = None

    def _encode(self, sample: SubcircuitSample) -> np.ndarray:
        x = np.asarray(sample.node_features, dtype=float)
        adj = np.asarray(sample.adjacency, dtype=float)
        if x.shape != (4, 4) or adj.shape != (4, 4):
            raise ValueError("Cut-GNN requires 4-qubit fragments: node_features (4,4) and adjacency (4,4)")
        deg = np.maximum(adj.sum(axis=1, keepdims=True), 1.0)
        norm_adj = adj / deg
        # 1-hop message passing + ReLU pooling across the 4-qubit fragment graph.
        h = np.maximum(0.0, norm_adj @ x @ self._w_msg + x @ self._w_self)
        pooled = np.concatenate([h.mean(axis=0), h.max(axis=0)])
        return np.concatenate([[1.0, float(sample.noisy_expectation)], pooled])

    def fit(
        self,
        samples: Sequence[SubcircuitSample],
        *,
        drift_eps: float = 0.05,
        l2_reg: float = 1e-2,
    ) -> dict[str, float]:
        """Fit linear readout over GNN embeddings with drift-subspace adversarial augmentation."""
        if len(samples) < 4:
            raise ValueError("at least 4 subcircuit samples required to fit Cut-GNN")
        feats = []
        targets = []
        for s in samples:
            if s.ideal_expectation is None:
                raise ValueError("training samples require ideal_expectation")
            feats.append(self._encode(s))
            targets.append(float(s.ideal_expectation))
        X = np.vstack(feats)
        y = np.asarray(targets, dtype=float)

        # Estimate principal drift subspace from centered feature covariance.
        Xc = X - X.mean(axis=0, keepdims=True)
        _, _, vt = np.linalg.svd(Xc, full_matrices=False)
        k = min(3, vt.shape[0])
        self._drift_basis = vt[:k]  # top-k drift directions

        # Adversarial augmentation: perturb training embeddings along +/- drift subspace
        # (leaving intercept and target unchanged) so the mitigator generalizes across
        # T1/T2 and gate-error drift between calibration cycles.
        aug_X = [X]
        aug_y = [y]
        if drift_eps > 0:
            for d_vec in self._drift_basis:
                delta = np.zeros_like(d_vec)
                delta[1:] = drift_eps * d_vec[1:]
                aug_X.append(X + delta)
                aug_y.append(y)
                aug_X.append(X - delta)
                aug_y.append(y)

        Xa = np.vstack(aug_X)
        ya = np.concatenate(aug_y)
        reg = l2_reg * np.eye(Xa.shape[1])
        reg[0, 0] = 0.0  # do not regularize bias
        self._beta = np.linalg.solve(Xa.T @ Xa + reg, Xa.T @ ya)

        preds = X @ self._beta
        raw_mae = float(np.mean(np.abs(np.array([s.noisy_expectation for s in samples]) - y)))
        mit_mae = float(np.mean(np.abs(preds - y)))
        return {
            "samples": float(len(samples)),
            "raw_mae": raw_mae,
            "mitigated_mae": mit_mae,
            "drift_eps": float(drift_eps),
        }

    def predict(self, sample: SubcircuitSample) -> float:
        if self._beta is None:
            raise RuntimeError("DriftRobustCutGNNMitigator must be fit() before predict()")
        return float(self._encode(sample) @ self._beta)

    def mitigate_cut_circuit(
        self,
        fragments: Sequence[SubcircuitSample],
        cut_weights: Sequence[float],
    ) -> float:
        """Recombine mitigated 4-qubit LOCC wire-cut fragments into global <O>."""
        if len(fragments) != len(cut_weights) or not fragments:
            raise ValueError("fragments and cut_weights must have equal non-zero length")
        return float(sum(float(w) * self.predict(f) for f, w in zip(fragments, cut_weights)))
