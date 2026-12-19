"""Deterministic C-alpha structural alignment (TM-align-style heuristic).

This is a clean-room, numpy-only implementation of the classical TM-score
formulation (Zhang & Skolnick 2004) with fragment-seeded, iterative
Kabsch/Needleman-Wunsch refinement. It is intentionally honest about what it
is: a reproducible structural-similarity baseline, not via-align's fitted
neural search engine and not a calibrated evolutionary Z-score. Results carry
``z_score: null`` and never label a hit as a confirmed homology or discovery.
"""

from __future__ import annotations

import math
from dataclasses import dataclass, field
from typing import Any

import numpy as np

from .structure import Chain


@dataclass
class AlignmentResult:
    tm_score_query: float
    tm_score_target: float
    tm_score: float
    rmsd: float
    aligned: int
    identity: float
    coverage: float
    rotation: list[list[float]]
    translation: list[float]
    pairs: list[tuple[int, int]]
    blocks: list[dict[str, Any]]
    query_length: int
    target_length: int
    descriptor: str = "kubona-tmalign-style-v1"
    iterations: int = 0
    limitations: list[str] = field(default_factory=list)

    @property
    def query_coverage(self) -> float:
        return self.aligned / self.query_length if self.query_length else 0.0

    @property
    def target_coverage(self) -> float:
        return self.aligned / self.target_length if self.target_length else 0.0

    def as_dict(self, query_chain: Chain, target_chain: Chain,
                max_blocks: int = 64) -> dict[str, Any]:
        q_start = query_chain.residues[self.pairs[0][0]].label() if self.pairs else None
        q_end = query_chain.residues[self.pairs[-1][0]].label() if self.pairs else None
        t_start = target_chain.residues[self.pairs[0][1]].label() if self.pairs else None
        t_end = target_chain.residues[self.pairs[-1][1]].label() if self.pairs else None
        blocks = self.blocks[:max(1, int(max_blocks))]
        return {
            "tm_score": round(self.tm_score, 6),
            "tm_score_query": round(self.tm_score_query, 6),
            "tm_score_target": round(self.tm_score_target, 6),
            "tm_score_normalization": "query",
            "rmsd": round(self.rmsd, 6),
            "aligned_residues": self.aligned,
            "sequence_identity": round(self.identity, 6),
            "query_coverage": round(self.aligned / self.query_length, 6) if self.query_length else 0.0,
            "target_coverage": round(self.aligned / self.target_length, 6) if self.target_length else 0.0,
            "coverage": round(self.coverage, 6),
            "query_length": self.query_length,
            "target_length": self.target_length,
            "query_range": {"start": q_start, "end": q_end},
            "target_range": {"start": t_start, "end": t_end},
            "blocks": blocks,
            "blocks_total": len(self.blocks),
            "blocks_truncated": len(self.blocks) > len(blocks),
            "pairs": [
                {"query": query_chain.residues[i].label(), "target": target_chain.residues[j].label()}
                for i, j in self.pairs
            ],
            "rotation": [[round(float(v), 9) for v in row] for row in self.rotation],
            "translation": [round(float(v), 6) for v in self.translation],
            "iterations": self.iterations,
            "descriptor": self.descriptor,
        }


def kabsch(query: np.ndarray, target: np.ndarray) -> tuple[np.ndarray, np.ndarray, float]:
    """Return R, t so that target @ R.T + t best fits query, and RMSD."""
    if query.shape != target.shape or query.ndim != 2 or query.shape[1] != 3:
        raise ValueError("kabsch requires matched (N,3) coordinate arrays")
    if len(query) == 0:
        return np.eye(3), np.zeros(3), 0.0
    q_mean = query.mean(axis=0)
    t_mean = target.mean(axis=0)
    q_centered = query - q_mean
    t_centered = target - t_mean
    # Row-vector convention: target_centered @ R.T ≈ query_centered.
    h = t_centered.T @ q_centered
    u, _s, vt = np.linalg.svd(h)
    d = np.sign(np.linalg.det(vt.T @ u.T))
    if d == 0:
        d = 1.0
    correction = np.diag([1.0, 1.0, 1.0 if d > 0 else -1.0])
    r = vt.T @ correction @ u.T
    t = q_mean - t_mean @ r.T
    fitted = target @ r.T + t
    diff = fitted - query
    rmsd = float(np.sqrt(np.mean(np.sum(diff * diff, axis=1))))
    return r, t, rmsd


def tm_d0(length: int) -> float:
    """TM-score distance scale d0(L) from Zhang & Skolnick 2004."""
    length = max(1, int(length))
    if length <= 21:
        return 0.5
    return float(max(0.5, 1.24 * (length - 15) ** (1.0 / 3.0) - 1.8))


def _tm_component(values_sq: np.ndarray, d0: float) -> float:
    if values_sq.size == 0:
        return 0.0
    return float(np.sum(1.0 / (1.0 + values_sq / (d0 * d0))))


def _dp_align(sim: np.ndarray, gap_penalty: float) -> list[tuple[int, int]]:
    """Free-end-gap Needleman-Wunsch on a similarity matrix.

    Internal gaps pay ``gap_penalty`` (negative). Returns matched index pairs
    in ascending order. Ties are resolved deterministically (match first,
    then gap in query, then gap in target).
    """
    n, m = sim.shape
    if n == 0 or m == 0:
        return []
    neg = -1e30
    dp = np.full((n + 1, m + 1), neg, dtype=np.float64)
    trace = np.zeros((n + 1, m + 1), dtype=np.int8)  # 0=match,1=up,2=left
    dp[0, :] = 0.0
    dp[:, 0] = 0.0
    s = sim
    gap = float(gap_penalty)
    for i in range(1, n + 1):
        row = dp[i]
        prev_row = dp[i - 1]
        trace_row = trace[i]
        sim_row = s[i - 1]
        for j in range(1, m + 1):
            match = prev_row[j - 1] + sim_row[j - 1]
            up = prev_row[j] + gap
            left = row[j - 1] + gap
            if match >= up and match >= left:
                row[j] = match
                trace_row[j] = 0
            elif up >= left:
                row[j] = up
                trace_row[j] = 1
            else:
                row[j] = left
                trace_row[j] = 2
    # Free leading/trailing gaps: start traceback at the best cell in last row/col.
    best_i, best_j, best_score = 0, 0, 0.0
    for i in range(1, n + 1):
        if dp[i, m] > best_score:
            best_i, best_j, best_score = i, m, float(dp[i, m])
    for j in range(1, m + 1):
        if dp[n, j] > best_score:
            best_i, best_j, best_score = n, j, float(dp[n, j])
    if best_score <= 0:
        return []
    pairs: list[tuple[int, int]] = []
    i, j = best_i, best_j
    while i > 0 and j > 0:
        direction = trace[i, j]
        if direction == 0:
            pairs.append((i - 1, j - 1))
            i -= 1
            j -= 1
        elif direction == 1:
            i -= 1
        else:
            j -= 1
    pairs.reverse()
    return pairs


def _descriptor_seeds(query: np.ndarray, target: np.ndarray, max_seeds: int,
                      window: int = 4) -> list[tuple[int, int]]:
    """Rank local backbone-geometry seeds by descriptor distance.

    Each position descriptor is the vector of C-alpha distances to the next
    ``window`` residues plus local bond-angle proxy. Raises no error for short
    chains: short chains fall back to a single start.
    """
    n, m = len(query), len(target)
    w = max(2, min(window, 5))
    if n < w + 1 or m < w + 1:
        return [(0, 0)]
    q_idx = np.arange(0, n - w)
    t_idx = np.arange(0, m - w)
    q_sig = np.stack(
        [np.linalg.norm(query[q_idx + k] - query[q_idx], axis=1) for k in range(2, w + 1)],
        axis=1,
    )
    t_sig = np.stack(
        [np.linalg.norm(target[t_idx + k] - target[t_idx], axis=1) for k in range(2, w + 1)],
        axis=1,
    )
    # Normalize each signature block to Å-scale so no single term dominates.
    diff = np.abs(q_sig[:, None, :] - t_sig[None, :, :]).mean(axis=2)
    flat_order = np.argsort(diff, axis=None, kind="stable")
    seeds: list[tuple[int, int]] = []
    chosen_q: set[tuple[int, int]] = set()
    for flat in flat_order:
        qi = int(flat // len(t_idx))
        ti = int(flat % len(t_idx))
        # Keep seeds spatially diverse to cover multiple structural regions.
        if any(abs(qi - a) <= 1 and abs(ti - b) <= 1 for a, b in chosen_q):
            continue
        chosen_q.add((qi, ti))
        seeds.append((qi, ti))
        if len(seeds) >= max_seeds:
            break
    if not seeds:
        seeds = [(0, 0)]
    return seeds


def _initial_transform(query: np.ndarray, target: np.ndarray, qi: int, ti: int,
                       seed_len: int) -> tuple[np.ndarray, np.ndarray]:
    length = min(seed_len, len(query) - qi, len(target) - ti)
    if length < 3:
        length = 3
        qi = max(0, min(qi, len(query) - length))
        ti = max(0, min(ti, len(target) - length))
    r, t, _ = kabsch(query[qi:qi + length], target[ti:ti + length])
    return r, t


def align_chains(
    query_chain: Chain,
    target_chain: Chain,
    *,
    max_seeds: int = 16,
    max_iterations: int = 12,
    gap_penalty: float = -0.4,
    seed_window: int = 4,
) -> AlignmentResult:
    """Align two protein chains by C-alpha structural similarity.

    The result is deterministic for fixed input coordinate order. It optimises
    a TM-score-style similarity with iterative Kabsch fits and reports both
    query- and target-normalised TM-scores; no statistical significance or
    remote-homology probability is claimed.
    """
    q = np.asarray(query_chain.coordinates, dtype=np.float64)
    t = np.asarray(target_chain.coordinates, dtype=np.float64)
    if len(q) < 3 or len(t) < 3:
        raise ValueError("at least three C-alpha residues are required for structural alignment")
    n, m = len(q), len(t)
    d0_opt = tm_d0(min(n, m))
    d0_sq = d0_opt * d0_opt
    seeds = _descriptor_seeds(q, t, max_seeds=max(1, int(max_seeds)), window=seed_window)
    best_score = -1.0
    best_tie = float("inf")
    best: dict[str, Any] | None = None

    def score_pairs(pairs: list[tuple[int, int]], r: np.ndarray, t_vec: np.ndarray) -> tuple[float, float, float, float]:
        if not pairs:
            return 0.0, 0.0, 0.0, 0.0
        qi = np.fromiter((p[0] for p in pairs), dtype=np.int64, count=len(pairs))
        ti = np.fromiter((p[1] for p in pairs), dtype=np.int64, count=len(pairs))
        fitted = t[ti] @ r.T + t_vec
        diff = fitted - q[qi]
        d2 = np.sum(diff * diff, axis=1)
        tm_q = float(np.sum(1.0 / (1.0 + d2 / (tm_d0(n) ** 2))) / n)
        tm_t = float(np.sum(1.0 / (1.0 + d2 / (tm_d0(m) ** 2))) / m)
        rmsd = float(np.sqrt(np.mean(d2)))
        return tm_q, tm_t, rmsd, float(d2[0]) if len(d2) else 0.0

    for qi_seed, ti_seed in seeds:
        r, t_vec = _initial_transform(q, t, qi_seed, ti_seed, seed_len=seed_window)
        prev_pairs: tuple[tuple[int, int], ...] = ()
        iterations = 0
        for it in range(1, max(1, min(int(max_iterations), 25)) + 1):
            iterations = it
            transformed = t @ r.T + t_vec
            # Pairwise squared distances, chunks bounded by numpy allocation.
            diff = q[:, None, :] - transformed[None, :, :]
            d2 = np.sum(diff * diff, axis=2)
            sim = 1.0 / (1.0 + d2 / d0_sq)
            pairs = _dp_align(sim, gap_penalty)
            if len(pairs) < 3:
                break
            key = tuple(pairs)
            if key == prev_pairs:
                break
            prev_pairs = key
            qi_idx = np.fromiter((p[0] for p in pairs), dtype=np.int64, count=len(pairs))
            ti_idx = np.fromiter((p[1] for p in pairs), dtype=np.int64, count=len(pairs))
            r, t_vec, _ = kabsch(q[qi_idx], t[ti_idx])
        if not prev_pairs:
            continue
        pairs_list = list(prev_pairs)
        tm_q, tm_t, rmsd, _ = score_pairs(pairs_list, r, t_vec)
        primary = tm_q
        if primary > best_score + 1e-12 or (abs(primary - best_score) <= 1e-12 and rmsd < best_tie - 1e-12):
            best_score = primary
            best_tie = rmsd
            best = {
                "pairs": pairs_list,
                "r": r,
                "t": t_vec,
                "tm_q": tm_q,
                "tm_t": tm_t,
                "rmsd": rmsd,
                "iterations": iterations,
            }

    if best is None:
        # Fallback: descriptor-best three-residue local fit.
        qi_seed, ti_seed = seeds[0]
        r, t_vec = _initial_transform(q, t, qi_seed, ti_seed, seed_len=3)
        length = min(3, n - qi_seed, m - ti_seed)
        pairs_list = [(qi_seed + k, ti_seed + k) for k in range(max(1, length))]
        tm_q, tm_t, rmsd, _ = score_pairs(pairs_list, r, t_vec)
        best = {"pairs": pairs_list, "r": r, "t": t_vec, "tm_q": tm_q, "tm_t": tm_t,
                "rmsd": rmsd, "iterations": 0}

    pairs_list = best["pairs"]
    aligned = len(pairs_list)
    identities = sum(
        1 for i, j in pairs_list
        if query_chain.residues[i].one_letter == target_chain.residues[j].one_letter
    )
    identity = (identities / aligned) if aligned else 0.0
    coverage = (aligned / max(n, m)) if max(n, m) else 0.0
    blocks: list[dict[str, Any]] = []
    if pairs_list:
        block_start = 0
        for k in range(1, aligned + 1):
            if k == aligned or pairs_list[k][0] != pairs_list[k - 1][0] + 1 or pairs_list[k][1] != pairs_list[k - 1][1] + 1:
                q0, t0 = pairs_list[block_start]
                q1, t1 = pairs_list[k - 1]
                blocks.append({
                    "query_start": query_chain.residues[q0].label(),
                    "query_end": query_chain.residues[q1].label(),
                    "target_start": target_chain.residues[t0].label(),
                    "target_end": target_chain.residues[t1].label(),
                    "length": k - block_start,
                })
                block_start = k
    return AlignmentResult(
        tm_score_query=float(best["tm_q"]),
        tm_score_target=float(best["tm_t"]),
        tm_score=float(best["tm_q"]),
        rmsd=float(best["rmsd"]),
        aligned=aligned,
        identity=float(identity),
        coverage=float(min(1.0, coverage)),
        rotation=best["r"].tolist(),
        translation=best["t"].tolist(),
        pairs=pairs_list,
        blocks=blocks,
        query_length=n,
        target_length=m,
        iterations=int(best["iterations"]),
        limitations=[
            "TM-align-style heuristic on C-alpha coordinates only; no all-atom refinement or symmetry handling.",
            "No calibrated Z-score or E-value: via-align's fitted log-odds search weights are not reproduced.",
            "Structural similarity is computational evidence, not a confirmed evolutionary relationship or experimental discovery.",
        ],
    )
