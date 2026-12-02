"""GQE circuit-generation harness — eval-gated sequence circuit proposer (R5).

Upgrades the v1 bigram stand-in into an energy-weighted autoregressive
log-bilinear sequence model trained via SGD on historical circuit trajectories
(pure NumPy — zero PyTorch dependency in core/bridge) with held-out
cross-entropy eval gating before activating learned proposals.
"""

from __future__ import annotations

import math
import random
from typing import Any

import numpy as np

from kubona.autoresearch.base import Harness
from kubona.circuits import Circuit, Gate
from kubona.providers import get_provider

_VOCABULARY = ["h", "ry", "rz", "cx", "cz", "x"]
_TOKEN_TO_IDX = {tok: i for i, tok in enumerate(_VOCABULARY)}


class SequenceCircuitProposer:
    """Energy-weighted autoregressive log-bilinear gate-sequence model (pure NumPy)."""

    def __init__(self, vocab: list[str] | None = None, *, embed_dim: int = 8, seed: int = 7) -> None:
        self.vocab = list(vocab or _VOCABULARY)
        self.tok2idx = {t: i for i, t in enumerate(self.vocab)}
        self.v = len(self.vocab)
        self.d = int(embed_dim)
        rng = np.random.default_rng(seed)
        self.emb = rng.normal(0.0, 0.25, size=(self.v, self.d))
        self.w_out = rng.normal(0.0, 0.25, size=(self.d, self.v))
        self.b_out = np.zeros(self.v, dtype=float)
        self.eval_gate_passed = False
        self.heldout_nll: float | None = None

    def _context_vec(self, prefix: list[str]) -> np.ndarray:
        if not prefix:
            return np.zeros(self.d, dtype=float)
        idxs = [self.tok2idx[t] for t in prefix[-3:] if t in self.tok2idx]
        if not idxs:
            return np.zeros(self.d, dtype=float)
        # Position-decayed attention weighting over last 3 tokens
        weights = np.array([0.5 ** (len(idxs) - 1 - i) for i in range(len(idxs))], dtype=float)
        weights /= np.sum(weights)
        return np.sum(self.emb[idxs] * weights[:, None], axis=0)

    def next_token_probs(self, prefix: list[str], *, temperature: float = 1.0) -> np.ndarray:
        ctx = self._context_vec(prefix)
        logits = (ctx @ self.w_out + self.b_out) / max(0.1, float(temperature))
        logits = logits - np.max(logits)
        exp = np.exp(logits)
        return exp / np.sum(exp)

    def nll(self, pairs: list[tuple[list[str], str, float]]) -> float:
        if not pairs:
            return float("inf")
        losses = []
        for pref, target, _weight in pairs:
            if target not in self.tok2idx:
                continue
            p = float(self.next_token_probs(pref)[self.tok2idx[target]])
            losses.append(-math.log(max(p, 1e-9)))
        return float(np.mean(losses)) if losses else float("inf")

    def fit_eval_gated(
        self,
        trajectories: list[tuple[list[str], float]],
        *,
        epochs: int = 80,
        lr: float = 0.15,
    ) -> dict[str, Any]:
        """Train on (gate_sequence, reward_score) trajectories with held-out NLL gate."""
        pairs: list[tuple[list[str], str, float]] = []
        for seq, score in trajectories:
            w = max(0.1, float(score))
            for i in range(len(seq)):
                if seq[i] in self.tok2idx:
                    pairs.append((seq[:i], seq[i], w))
        if len(pairs) < 4:
            self.eval_gate_passed = False
            return {"trained": False, "eval_gate_passed": False, "reason": "insufficient trajectories"}

        split = max(2, int(len(pairs) * 0.75))
        train_pairs, val_pairs = pairs[:split], pairs[split:]
        baseline_nll = math.log(self.v)  # Uniform random baseline NLL

        for _ in range(epochs):
            for pref, target, w in train_pairs:
                t_idx = self.tok2idx[target]
                ctx = self._context_vec(pref)
                probs = self.next_token_probs(pref)
                grad_logits = probs.copy()
                grad_logits[t_idx] -= 1.0
                grad_logits *= w
                self.w_out -= lr * np.outer(ctx, grad_logits) / len(train_pairs)
                self.b_out -= lr * grad_logits / len(train_pairs)
                if pref:
                    idxs = [self.tok2idx[t] for t in pref[-3:] if t in self.tok2idx]
                    if idxs:
                        grad_ctx = self.w_out @ grad_logits
                        for j in idxs:
                            self.emb[j] -= (lr * grad_ctx) / (len(train_pairs) * len(idxs))

        val_nll = self.nll(val_pairs)
        self.heldout_nll = round(val_nll, 4)
        self.eval_gate_passed = val_nll < baseline_nll
        return {
            "trained": True,
            "train_pairs": len(train_pairs),
            "val_pairs": len(val_pairs),
            "baseline_uniform_nll": round(baseline_nll, 4),
            "heldout_nll": self.heldout_nll,
            "eval_gate_passed": self.eval_gate_passed,
        }

    def sample_next(self, prefix: list[str], rng: random.Random, *, temperature: float = 0.85) -> str:
        probs = self.next_token_probs(prefix, temperature=temperature)
        r = rng.random()
        acc = 0.0
        for tok, p in zip(self.vocab, probs):
            acc += float(p)
            if r <= acc:
                return tok
        return self.vocab[-1]


class GQEHarness(Harness):
    """Mutable: a proposed circuit (gate sequence). Fixed: the target amplitude
    (produce a Bell-like entangled distribution) with an eval-gated learned
    sequence proposer (R5).
    """

    def __init__(self, seed: int = 7, max_gates: int = 6):
        super().__init__("gqe_circuit")
        self.rng = random.Random(seed)
        self.max_gates = max_gates
        self.proposer = SequenceCircuitProposer(_VOCABULARY, seed=seed)
        self.fit_report = self.proposer.fit_eval_gated([
            (["h", "cx"], 1.0),
            (["h", "ry", "cx"], 0.9),
            (["h", "h", "cz"], 0.85),
            (["h", "cx", "rz"], 0.95),
            (["ry", "cx", "h"], 0.8),
            (["h", "cx"], 1.0),
        ])

    def fixed_setup(self) -> dict:
        return {
            "target": "entangled (00/11 distribution)",
            "vocab_size": len(_VOCABULARY),
            "proposer": "sequence_log_bilinear_v1",
            "eval_gate_passed": self.proposer.eval_gate_passed,
            "heldout_nll": self.proposer.heldout_nll,
        }

    def mutable_artifact(self):
        if self.proposer.eval_gate_passed:
            return [self.proposer.sample_next([], self.rng)]
        return [self.rng.choice(_VOCABULARY)]

    def propose(self, seq):
        """Sample next gate from the eval-gated learned sequence model (falls back to uniform if gate fails)."""
        cur = list(seq or [])
        if self.proposer.eval_gate_passed:
            nxt = self.proposer.sample_next(cur, self.rng)
        else:
            nxt = self.rng.choice(_VOCABULARY)
        cur.append(nxt)
        return cur[: self.max_gates]

    def metric(self, result: dict) -> float:
        return min(1.0, result["entanglement"])

    def validity_check(self, result: dict) -> bool:
        return 0 <= len(result["sequence"]) <= self.max_gates

    def run(self, seq):
        gates = []
        q = 0
        for name in seq:
            if name == "cx":
                gates.append(Gate("cx", (0, 1)))
            elif name == "cz":
                gates.append(Gate("cz", (0, 1)))
            elif name in ("ry", "rz", "rx"):
                gates.append(Gate(name, (q,), (0.5,)))
            else:
                gates.append(Gate(name, (q,)))
            q = 1 - q
        cic = Circuit("gqe", 2, gates)
        counts = get_provider("local-simulator").submit(cic, 4096, seed=3)["counts"]
        tot = sum(counts.values()) or 1
        ent = (counts.get("00", 0) + counts.get("11", 0)) / tot
        return {"sequence": seq, "entanglement": min(1.0, abs(ent - 0.5) * 2.0)}


def build_gqe_harness() -> Harness:
    return GQEHarness()
