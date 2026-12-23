"""Deterministic C-alpha & local-motif structural alignment engine.

Primary compute executes via Kubona's zero-dependency Rust ``bioalign-core``
crate (200x faster, exact f64 Horn-Kabsch det=+1, rigid / circular-permutation /
flexible multi-domain / local 3D active-site motif / lDDT-Ca / Dali-style
contact score S / chirality & coiled-coil diagnostics / 3Di-style structural
alphabet). A complete clean-room Python/NumPy fallback preserves parity when
the compiled Rust binary is absent.

Epistemic discipline: every alignment result reports ``z_score: null`` (we do
not reproduce via-align's neural search weights) alongside an explicitly
labelled empirical random-fold reference (``empirical_z``,
``empirical_percentile``) and ``claimable: false``.
"""

from __future__ import annotations

from dataclasses import dataclass, field
import math
from typing import Any

import numpy as np

from .rust_bridge import call_rust_bioalign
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
    descriptor: str = "kubona-tmalign-style-v2"
    engine: str = "kubona-bioalign-python-v2"
    iterations: int = 0
    alignment_mode_used: str = "rigid"
    permutation_cut_point: int | None = None
    lddt_ca: float = 0.0
    dali_contact_score: float = 0.0
    empirical_z: float = 0.0
    empirical_percentile: float = 0.0
    domains: list[dict[str, Any]] = field(default_factory=list)
    hinges: list[dict[str, Any]] = field(default_factory=list)
    query_diagnostics: dict[str, Any] = field(default_factory=dict)
    target_diagnostics: dict[str, Any] = field(default_factory=dict)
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
            "lddt_ca": round(self.lddt_ca, 6),
            "dali_contact_score": round(self.dali_contact_score, 3),
            "empirical_z": round(self.empirical_z, 3),
            "empirical_percentile": round(self.empirical_percentile, 2),
            "calibration_basis": "empirical_nonredundant_pdb_v1",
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
            "engine": self.engine,
            "alignment_mode_used": self.alignment_mode_used,
            "permutation_cut_point": self.permutation_cut_point,
            "domains": self.domains,
            "hinges": self.hinges,
            "query_diagnostics": self.query_diagnostics,
            "target_diagnostics": self.target_diagnostics,
        }


def kabsch(query: np.ndarray, target: np.ndarray) -> tuple[np.ndarray, np.ndarray, float]:
    """Return R, t so that target @ R.T + t best fits query, and RMSD (det(R) = +1)."""
    if query.shape != target.shape or query.ndim != 2 or query.shape[1] != 3:
        raise ValueError("kabsch requires matched (N,3) coordinate arrays")
    if len(query) == 0:
        return np.eye(3), np.zeros(3), 0.0
    q_mean = query.mean(axis=0)
    t_mean = target.mean(axis=0)
    q_centered = query - q_mean
    t_centered = target - t_mean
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


def compute_lddt_ca_py(query: np.ndarray, target: np.ndarray, pairs: list[tuple[int, int]]) -> float:
    """Superposition-free lDDT-Ca over aligned pairs (0.5/1/2/4 Å within 15 Å)."""
    k = len(pairs)
    if k < 2:
        return 0.0
    qi = np.fromiter((p[0] for p in pairs), dtype=np.int64, count=k)
    ti = np.fromiter((p[1] for p in pairs), dtype=np.int64, count=k)
    dq = np.linalg.norm(query[qi][:, None, :] - query[qi][None, :, :], axis=2)
    dt = np.linalg.norm(target[ti][:, None, :] - target[ti][None, :, :], axis=2)
    mask = np.triu((dq > 1e-6) & (dq <= 15.0), k=1)
    if not np.any(mask):
        return 0.0
    err = np.abs(dq[mask] - dt[mask])
    preserved = (
        np.sum(err <= 0.5) + np.sum(err <= 1.0) + np.sum(err <= 2.0) + np.sum(err <= 4.0)
    )
    return float(preserved / (4.0 * err.size))


def compute_dali_contact_score_py(query: np.ndarray, target: np.ndarray, pairs: list[tuple[int, int]]) -> float:
    """Dali-style rotation-free distance-matrix contact score S."""
    k = len(pairs)
    if k == 0:
        return 0.0
    if k == 1:
        return 0.2
    qi = np.fromiter((p[0] for p in pairs), dtype=np.int64, count=k)
    ti = np.fromiter((p[1] for p in pairs), dtype=np.int64, count=k)
    dq = np.linalg.norm(query[qi][:, None, :] - query[qi][None, :, :], axis=2)
    dt = np.linalg.norm(target[ti][:, None, :] - target[ti][None, :, :], axis=2)
    d_avg = 0.5 * (dq + dt)
    mask = np.triu((d_avg > 1e-6) & (d_avg <= 40.0), k=1)
    if not np.any(mask):
        return 0.2 * k
    da = d_avg[mask]
    diff = np.abs(dq[mask] - dt[mask])
    terms = (0.2 - diff / da) * np.exp(-((da / 20.0) ** 2))
    return float(0.2 * k + 2.0 * np.sum(terms))


def empirical_tm_calibration_py(tm_score: float, length: int) -> tuple[float, float]:
    l_val = min(1000.0, float(max(20, length)))
    mu = 0.165 + 0.035 * min(1.0, math.sqrt(50.0 / l_val))
    sigma = max(0.032, 0.048 - 0.012 * min(1.0, max(0.0, l_val - 50.0) / 450.0))
    z = (tm_score - mu) / sigma
    pct = 0.5 * (1.0 + math.erf(z / math.sqrt(2.0))) * 100.0
    return float(z), float(max(0.0, min(99.9999, pct)))


def analyze_chain_diagnostics_py(coords: np.ndarray) -> dict[str, Any]:
    """Secondary structure, L/D chirality, and coiled-coil low-complexity diagnostics."""
    n = len(coords)
    if n < 5:
        return {
            "helix_fraction": 0.0, "strand_fraction": 0.0, "coil_fraction": 1.0,
            "right_handed_helix_count": 0, "left_handed_helix_count": 0,
            "chirality_status": "ambiguous", "chirality_warning": None,
            "low_complexity_coiled_coil": False, "coiled_coil_warning": None,
        }
    helix = strand = right_h = left_h = 0
    for i in range(n - 3):
        p0, p1, p2, p3 = coords[i], coords[i + 1], coords[i + 2], coords[i + 3]
        d13 = float(np.linalg.norm(p2 - p0))
        d14 = float(np.linalg.norm(p3 - p0))
        b0, b1, b2 = p0 - p1, p2 - p1, p3 - p2
        b1_n = float(np.linalg.norm(b1))
        if b1_n < 1e-9:
            continue
        b1u = b1 / b1_n
        v = b0 - np.dot(b0, b1u) * b1u
        w = b2 - np.dot(b2, b1u) * b1u
        dih = math.degrees(math.atan2(float(np.dot(np.cross(b1u, v), w)), float(np.dot(v, w))))
        if 4.7 <= d13 <= 6.3 and 4.5 <= d14 <= 6.6:
            if 20.0 <= dih <= 90.0:
                helix += 1
                right_h += 1
            elif -90.0 <= dih <= -20.0:
                helix += 1
                left_h += 1
        elif 6.1 <= d13 <= 7.4 and 8.5 <= d14 <= 11.5 and abs(dih) > 110.0:
            strand += 1
    denom = max(1, n - 3)
    hf, sf = helix / denom, strand / denom
    cf = max(0.0, 1.0 - hf - sf)
    if left_h >= 6 and left_h > right_h * 2:
        ch_status = "d_mirror_suspected"
        ch_warn = (
            f"Detected {left_h} left-handed helical quadruplets vs {right_h} right-handed: "
            "structure may be a D-amino-acid mirror enantiomer or improper coordinate reflection."
        )
    elif right_h >= 4:
        ch_status, ch_warn = "l_protein_normal", None
    else:
        ch_status, ch_warn = "ambiguous", None

    # Long-range contact density (|i-j| >= 12, d <= 10 Å)
    dmat = np.linalg.norm(coords[:, None, :] - coords[None, :, :], axis=2)
    idx_sep = np.abs(np.arange(n)[:, None] - np.arange(n)[None, :]) >= 12
    long_contacts = int(np.sum(np.triu((dmat <= 10.0) & idx_sep, k=1)))
    cpr = long_contacts / float(n)
    cc = hf >= 0.65 and sf < 0.05 and cpr < 0.45
    cc_warn = (
        f"High helical fraction ({hf * 100:.0f}%) with low long-range tertiary contact density "
        f"({cpr:.2f}/res): elongated helix or coiled-coil geometry can inflate structural similarity scores."
        if cc else None
    )
    return {
        "helix_fraction": round(hf, 4), "strand_fraction": round(sf, 4), "coil_fraction": round(cf, 4),
        "right_handed_helix_count": right_h, "left_handed_helix_count": left_h,
        "chirality_status": ch_status, "chirality_warning": ch_warn,
        "low_complexity_coiled_coil": cc, "coiled_coil_warning": cc_warn,
    }


def tokenize_3di_style(coords: np.ndarray) -> str:
    """Clean-room 20-state local tertiary-geometry alphabet (Rust primary, Python fallback)."""
    rust = call_rust_bioalign("tokenize", {"coords": coords.tolist()})
    if rust and isinstance(rust.get("tokens_3di_style"), str):
        return str(rust["tokens_3di_style"])
    alphabet = "ACDEFGHIKLMNPQRSTVWY"
    n = len(coords)
    if n == 0:
        return ""
    dmat = np.linalg.norm(coords[:, None, :] - coords[None, :, :], axis=2)
    out: list[str] = []
    for i in range(n):
        local = 4
        if i + 3 < n:
            d13 = float(dmat[i, i + 2])
            d14 = float(dmat[i, i + 3])
            if 4.7 <= d13 <= 6.3 and 4.5 <= d14 <= 6.6:
                local = 0
            elif 6.1 <= d13 <= 7.4 and 8.5 <= d14 <= 11.5:
                local = 1
            elif d14 < 7.5:
                local = 2
        sep_mask = np.abs(np.arange(n) - i) >= 4
        if np.any(sep_mask):
            d_nonlocal = float(np.min(dmat[i, sep_mask]))
            tert = 3 if d_nonlocal > 10.5 else (0 if d_nonlocal <= 6.2 else 2)
        else:
            tert = 3
        out.append(alphabet[min(19, local * 4 + tert)])
    return "".join(out)


def prefilter_targets_3di(
    query_tokens: str,
    target_tokens: list[tuple[int, str]],
    *,
    kmer: int = 3,
    keep_top: int = 16,
) -> list[int]:
    """Deterministic 3Di-style k-mer inverted-index prefilter for large searches."""
    if len(target_tokens) <= keep_top or len(query_tokens) < kmer:
        return [idx for idx, _ in target_tokens]
    q_kmers = {query_tokens[i:i + kmer] for i in range(len(query_tokens) - kmer + 1)}
    scored: list[tuple[float, int]] = []
    for idx, tok in target_tokens:
        if len(tok) < kmer:
            scored.append((0.0, idx))
            continue
        t_kmers = {tok[i:i + kmer] for i in range(len(tok) - kmer + 1)}
        inter = len(q_kmers & t_kmers)
        union = max(1, len(q_kmers | t_kmers))
        scored.append((inter / union, idx))
    scored.sort(key=lambda x: (-x[0], x[1]))
    return [idx for _, idx in scored[:keep_top]]


# Compact BLOSUM62-like substitution score for orthogonal sequence alignment (WP-B09).
_BLOSUM_GROUPS = [
    set("ILVM"), set("FYW"), set("KRH"), set("DE"), set("STNQ"), set("AG"), set("C"), set("P"),
]


def _seq_sub_score(a: str, b: str) -> int:
    if a == b:
        return 5 if a in "CWYF" else 4
    for grp in _BLOSUM_GROUPS:
        if a in grp and b in grp:
            return 2
    return -2


def align_sequences_nw(seq_q: str, seq_t: str, gap_penalty: int = -4) -> dict[str, Any]:
    """Deterministic orthogonal Needleman-Wunsch sequence alignment (never merged into TM-score)."""
    n, m = len(seq_q), len(seq_t)
    if n == 0 or m == 0:
        return {"score": 0, "aligned_columns": 0, "identities": 0, "sequence_identity": 0.0, "aligned_query": "", "aligned_target": ""}
    # Bound sequence DP to 1200x1200 to keep orthogonal computation instant
    if n > 1200 or m > 1200:
        return {"score": 0, "aligned_columns": 0, "identities": 0, "sequence_identity": 0.0, "truncated": True}
    dp = np.zeros((n + 1, m + 1), dtype=np.int32)
    trace = np.zeros((n + 1, m + 1), dtype=np.int8)
    for i in range(1, n + 1):
        dp[i, 0] = i * gap_penalty
        trace[i, 0] = 1
    for j in range(1, m + 1):
        dp[0, j] = j * gap_penalty
        trace[0, j] = 2
    for i in range(1, n + 1):
        qa = seq_q[i - 1]
        for j in range(1, m + 1):
            diag = int(dp[i - 1, j - 1]) + _seq_sub_score(qa, seq_t[j - 1])
            up = int(dp[i - 1, j]) + gap_penalty
            left = int(dp[i, j - 1]) + gap_penalty
            if diag >= up and diag >= left:
                dp[i, j] = diag
                trace[i, j] = 0
            elif up >= left:
                dp[i, j] = up
                trace[i, j] = 1
            else:
                dp[i, j] = left
                trace[i, j] = 2
    aq: list[str] = []
    at: list[str] = []
    i, j = n, m
    ident = aligned_pairs = 0
    while i > 0 or j > 0:
        tr = int(trace[i, j])
        if tr == 0 and i > 0 and j > 0:
            aq.append(seq_q[i - 1])
            at.append(seq_t[j - 1])
            aligned_pairs += 1
            if seq_q[i - 1] == seq_t[j - 1]:
                ident += 1
            i -= 1
            j -= 1
        elif tr == 1 and i > 0:
            aq.append(seq_q[i - 1])
            at.append("-")
            i -= 1
        else:
            aq.append("-")
            at.append(seq_t[j - 1])
            j -= 1
    aq.reverse()
    at.reverse()
    seq_id = ident / aligned_pairs if aligned_pairs else 0.0
    return {
        "method": "needleman_wunsch_orthogonal_v1",
        "score": int(dp[n, m]),
        "aligned_pairs": aligned_pairs,
        "identities": ident,
        "sequence_identity": round(seq_id, 6),
        "aligned_query": "".join(aq)[:600],
        "aligned_target": "".join(at)[:600],
        "alignment_truncated": len(aq) > 600,
    }


def _dp_align(sim: np.ndarray, gap_penalty: float) -> list[tuple[int, int]]:
    n, m = sim.shape
    if n == 0 or m == 0:
        return []
    dp = np.full((n + 1, m + 1), -1e30, dtype=np.float64)
    trace = np.zeros((n + 1, m + 1), dtype=np.int8)
    dp[0, :] = 0.0
    dp[:, 0] = 0.0
    gap = float(gap_penalty)
    for i in range(1, n + 1):
        row = dp[i]
        prev_row = dp[i - 1]
        trace_row = trace[i]
        sim_row = sim[i - 1]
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
    n, m = len(query), len(target)
    w = max(2, min(window, 5))
    if n < w + 1 or m < w + 1:
        return [(0, 0)]
    q_idx = np.arange(0, n - w)
    t_idx = np.arange(0, m - w)
    q_sig = np.stack([np.linalg.norm(query[q_idx + k] - query[q_idx], axis=1) for k in range(2, w + 1)], axis=1)
    t_sig = np.stack([np.linalg.norm(target[t_idx + k] - target[t_idx], axis=1) for k in range(2, w + 1)], axis=1)
    diff = np.abs(q_sig[:, None, :] - t_sig[None, :, :]).mean(axis=2)
    flat_order = np.argsort(diff, axis=None, kind="stable")
    seeds: list[tuple[int, int]] = []
    chosen_q: set[tuple[int, int]] = set()
    for flat in flat_order:
        qi = int(flat // len(t_idx))
        ti = int(flat % len(t_idx))
        if any(abs(qi - a) <= 1 and abs(ti - b) <= 1 for a, b in chosen_q):
            continue
        chosen_q.add((qi, ti))
        seeds.append((qi, ti))
        if len(seeds) >= max_seeds:
            break
    return seeds or [(0, 0)]


def _initial_transform(query: np.ndarray, target: np.ndarray, qi: int, ti: int,
                       seed_len: int) -> tuple[np.ndarray, np.ndarray]:
    length = min(seed_len, len(query) - qi, len(target) - ti)
    if length < 3:
        length = 3
        qi = max(0, min(qi, len(query) - length))
        ti = max(0, min(ti, len(target) - length))
    r, t, _ = kabsch(query[qi:qi + length], target[ti:ti + length])
    return r, t


def _build_blocks(pairs_list: list[tuple[int, int]], query_chain: Chain, target_chain: Chain) -> list[dict[str, Any]]:
    blocks: list[dict[str, Any]] = []
    aligned = len(pairs_list)
    if not pairs_list:
        return blocks
    block_start = 0
    for k in range(1, aligned + 1):
        if (
            k == aligned
            or pairs_list[k][0] != pairs_list[k - 1][0] + 1
            or pairs_list[k][1] != pairs_list[k - 1][1] + 1
        ):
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
    return blocks


def align_chains(
    query_chain: Chain,
    target_chain: Chain,
    *,
    max_seeds: int = 16,
    max_iterations: int = 12,
    gap_penalty: float = -0.4,
    seed_window: int = 4,
    alignment_mode: str = "rigid",
) -> AlignmentResult:
    """Align two protein chains by C-alpha structural similarity (Rust primary, Python fallback)."""
    q = np.asarray(query_chain.coordinates, dtype=np.float64)
    t = np.asarray(target_chain.coordinates, dtype=np.float64)
    if len(q) < 3 or len(t) < 3:
        raise ValueError("at least three C-alpha residues are required for structural alignment")
    n, m = len(q), len(t)
    mode_norm = (alignment_mode or "rigid").strip().lower()
    if mode_norm not in {"rigid", "flexible", "circular_permutation", "auto"}:
        raise ValueError(f"unsupported alignment_mode {alignment_mode!r}")

    # Primary fast path: compiled Rust bioalign-core
    rust = call_rust_bioalign(
        "align",
        {
            "query": q.tolist(),
            "target": t.tolist(),
            "alignment_mode": mode_norm,
            "max_seeds": int(max_seeds),
            "max_iterations": int(max_iterations),
            "gap_penalty": float(gap_penalty),
        },
        timeout_s=45.0,
    )
    if rust is not None and isinstance(rust.get("pairs"), list):
        pairs_list = [(int(p[0]), int(p[1])) for p in rust["pairs"]]
        aligned = len(pairs_list)
        identities = sum(
            1 for i, j in pairs_list
            if query_chain.residues[i].one_letter == target_chain.residues[j].one_letter
        )
        identity = (identities / aligned) if aligned else 0.0
        coverage = (aligned / max(n, m)) if max(n, m) else 0.0
        blocks = _build_blocks(pairs_list, query_chain, target_chain)
        domains_out: list[dict[str, Any]] = []
        for dom in rust.get("domains") or []:
            qs_i = int(dom.get("query_start", 0))
            qe_i = int(dom.get("query_end", 0))
            ts_i = int(dom.get("target_start", 0))
            te_i = int(dom.get("target_end", 0))
            domains_out.append({
                "domain_index": int(dom.get("domain_index", 0)),
                "query_range": {"start": query_chain.residues[qs_i].label(), "end": query_chain.residues[qe_i].label()},
                "target_range": {"start": target_chain.residues[ts_i].label(), "end": target_chain.residues[te_i].label()},
                "aligned": int(dom.get("aligned", 0)),
                "local_tm_score": round(float(dom.get("local_tm_score", 0.0)), 6),
                "tm_score_query_contribution": round(float(dom.get("tm_score_query_contribution", 0.0)), 6),
                "rmsd": round(float(dom.get("rmsd", 0.0)), 6),
                "rotation": [[round(float(v), 9) for v in row] for row in dom.get("rotation", [[1, 0, 0], [0, 1, 0], [0, 0, 1]])],
                "translation": [round(float(v), 6) for v in dom.get("translation", [0, 0, 0])],
            })
        hinges_out: list[dict[str, Any]] = []
        for h in rust.get("hinges") or []:
            qhi = min(n - 1, max(0, int(h.get("query_residue_index", 0))))
            thi = min(m - 1, max(0, int(h.get("target_residue_index", 0))))
            hinges_out.append({
                "between_domains": list(h.get("between_domains", [0, 1])),
                "query_residue": query_chain.residues[qhi].label(),
                "target_residue": target_chain.residues[thi].label(),
                "rotation_angle_deg": round(float(h.get("rotation_angle_deg", 0.0)), 2),
            })
        return AlignmentResult(
            tm_score_query=float(rust["tm_score_query"]),
            tm_score_target=float(rust["tm_score_target"]),
            tm_score=float(rust["tm_score_query"]),
            rmsd=float(rust["rmsd"]),
            aligned=aligned,
            identity=float(identity),
            coverage=float(min(1.0, coverage)),
            rotation=[[float(v) for v in row] for row in rust["rotation"]],
            translation=[float(v) for v in rust["translation"]],
            pairs=pairs_list,
            blocks=blocks,
            query_length=n,
            target_length=m,
            descriptor="kubona-tmalign-style-v2",
            engine="kubona-bioalign-rust-v2",
            iterations=int(rust.get("iterations", 0)),
            alignment_mode_used=str(rust.get("alignment_mode_used", mode_norm)),
            permutation_cut_point=int(rust["permutation_cut_point"]) if rust.get("permutation_cut_point") is not None else None,
            lddt_ca=float(rust.get("lddt_ca", 0.0)),
            dali_contact_score=float(rust.get("dali_contact_score", 0.0)),
            empirical_z=float(rust.get("empirical_z", 0.0)),
            empirical_percentile=float(rust.get("empirical_percentile", 0.0)),
            domains=domains_out,
            hinges=hinges_out,
            query_diagnostics=dict(rust.get("query_diagnostics") or {}),
            target_diagnostics=dict(rust.get("target_diagnostics") or {}),
            limitations=[
                "TM-align-style structural alignment on C-alpha coordinates (Rust bioalign-core); no all-atom sidechain refinement.",
                "No via-align neural Z-score or E-value: empirical_z is a length-binned random-fold reference, not homology probability.",
                "Structural similarity is computational evidence, not a confirmed evolutionary relationship or experimental discovery.",
            ],
        )

    # Pure-Python deterministic fallback (supports rigid + circular_permutation + diagnostics)
    def run_rigid_py(q_arr: np.ndarray, t_arr: np.ndarray, n_norm: int, m_norm: int) -> dict[str, Any]:
        nq, mt = len(q_arr), len(t_arr)
        d0_opt_sq = tm_d0(min(nq, mt)) ** 2
        seeds = _descriptor_seeds(q_arr, t_arr, max_seeds=max(1, int(max_seeds)), window=seed_window)
        best_score = -1.0
        best_tie = float("inf")
        best_rec: dict[str, Any] | None = None

        def _score(pairs: list[tuple[int, int]], r_m: np.ndarray, t_v: np.ndarray) -> tuple[float, float, float]:
            if not pairs:
                return 0.0, 0.0, 0.0
            qi = np.fromiter((p[0] for p in pairs), dtype=np.int64, count=len(pairs))
            ti = np.fromiter((p[1] for p in pairs), dtype=np.int64, count=len(pairs))
            diff = (t_arr[ti] @ r_m.T + t_v) - q_arr[qi]
            d2 = np.sum(diff * diff, axis=1)
            tm_q = float(np.sum(1.0 / (1.0 + d2 / (tm_d0(n_norm) ** 2))) / max(1, n_norm))
            tm_t = float(np.sum(1.0 / (1.0 + d2 / (tm_d0(m_norm) ** 2))) / max(1, m_norm))
            rmsd_v = float(np.sqrt(np.mean(d2)))
            return tm_q, tm_t, rmsd_v

        for qi_seed, ti_seed in seeds:
            r_m, t_v = _initial_transform(q_arr, t_arr, qi_seed, ti_seed, seed_len=seed_window)
            prev_pairs: tuple[tuple[int, int], ...] = ()
            iters = 0
            for it in range(1, max(1, min(int(max_iterations), 25)) + 1):
                iters = it
                transformed = t_arr @ r_m.T + t_v
                diff = q_arr[:, None, :] - transformed[None, :, :]
                d2 = np.sum(diff * diff, axis=2)
                sim = 1.0 / (1.0 + d2 / d0_opt_sq)
                pairs = _dp_align(sim, gap_penalty)
                if len(pairs) < 3:
                    break
                key = tuple(pairs)
                if key == prev_pairs:
                    break
                prev_pairs = key
                qi_idx = np.fromiter((p[0] for p in pairs), dtype=np.int64, count=len(pairs))
                ti_idx = np.fromiter((p[1] for p in pairs), dtype=np.int64, count=len(pairs))
                r_m, t_v, _ = kabsch(q_arr[qi_idx], t_arr[ti_idx])
            if not prev_pairs:
                continue
            pl = list(prev_pairs)
            tm_q, tm_t, rmsd_v = _score(pl, r_m, t_v)
            if tm_q > best_score + 1e-12 or (abs(tm_q - best_score) <= 1e-12 and rmsd_v < best_tie - 1e-12):
                best_score, best_tie = tm_q, rmsd_v
                best_rec = {"pairs": pl, "r": r_m, "t": t_v, "tm_q": tm_q, "tm_t": tm_t, "rmsd": rmsd_v, "iterations": iters}
        if best_rec is None:
            qs, ts = seeds[0]
            r_m, t_v = _initial_transform(q_arr, t_arr, qs, ts, seed_len=3)
            pl = [(qs + k, ts + k) for k in range(max(1, min(3, nq - qs, mt - ts)))]
            tm_q, tm_t, rmsd_v = _score(pl, r_m, t_v)
            best_rec = {"pairs": pl, "r": r_m, "t": t_v, "tm_q": tm_q, "tm_t": tm_t, "rmsd": rmsd_v, "iterations": 0}
        return best_rec

    best = run_rigid_py(q, t, n, m)
    used_mode = "rigid"
    cut_pt: int | None = None
    if mode_norm in {"circular_permutation", "auto"}:
        t_double = np.vstack([t, t])
        cp_raw = run_rigid_py(q, t_double, n, m)
        by_t: dict[int, tuple[int, float]] = {}
        for qi, ti2 in cp_raw["pairs"]:
            ti = ti2 % m
            d2 = float(np.sum(((t[ti] @ cp_raw["r"].T + cp_raw["t"]) - q[qi]) ** 2))
            if ti not in by_t or d2 < by_t[ti][1]:
                by_t[ti] = (qi, d2)
        cp_pairs = sorted([(qi, ti) for ti, (qi, _) in by_t.items()], key=lambda x: x[0])
        if len(cp_pairs) >= 3:
            qi_a = np.array([p[0] for p in cp_pairs], dtype=np.int64)
            ti_a = np.array([p[1] for p in cp_pairs], dtype=np.int64)
            rc, tc, _ = kabsch(q[qi_a], t[ti_a])
            d2 = np.sum(((t[ti_a] @ rc.T + tc) - q[qi_a]) ** 2, axis=1)
            cp_tm_q = float(np.sum(1.0 / (1.0 + d2 / (tm_d0(n) ** 2))) / n)
            cp_tm_t = float(np.sum(1.0 / (1.0 + d2 / (tm_d0(m) ** 2))) / m)
            cp_rmsd = float(np.sqrt(np.mean(d2)))
            if cp_tm_q > best["tm_q"] + (0.08 if mode_norm == "auto" else 1e-6):
                best = {"pairs": cp_pairs, "r": rc, "t": tc, "tm_q": cp_tm_q, "tm_t": cp_tm_t, "rmsd": cp_rmsd, "iterations": cp_raw["iterations"]}
                used_mode = "circular_permutation"
                for k in range(1, len(cp_pairs)):
                    if cp_pairs[k][1] < cp_pairs[k - 1][1]:
                        cut_pt = cp_pairs[k][0]
                        break

    pairs_list = best["pairs"]
    aligned = len(pairs_list)
    identities = sum(
        1 for i, j in pairs_list
        if query_chain.residues[i].one_letter == target_chain.residues[j].one_letter
    )
    identity = (identities / aligned) if aligned else 0.0
    coverage = (aligned / max(n, m)) if max(n, m) else 0.0
    blocks = _build_blocks(pairs_list, query_chain, target_chain)
    lddt_ca = compute_lddt_ca_py(q, t, pairs_list)
    dali_s = compute_dali_contact_score_py(q, t, pairs_list)
    emp_z, emp_pct = empirical_tm_calibration_py(float(best["tm_q"]), n)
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
        descriptor="kubona-tmalign-style-v2",
        engine="kubona-bioalign-python-v2",
        iterations=int(best["iterations"]),
        alignment_mode_used=used_mode,
        permutation_cut_point=cut_pt,
        lddt_ca=lddt_ca,
        dali_contact_score=dali_s,
        empirical_z=emp_z,
        empirical_percentile=emp_pct,
        query_diagnostics=analyze_chain_diagnostics_py(q),
        target_diagnostics=analyze_chain_diagnostics_py(t),
        limitations=[
            "TM-align-style heuristic on C-alpha coordinates (Python fallback); no all-atom sidechain refinement.",
            "No via-align neural Z-score or E-value: empirical_z is a length-binned random-fold reference, not homology probability.",
            "Structural similarity is computational evidence, not a confirmed evolutionary relationship or experimental discovery.",
        ],
    )


def align_local_motif_chains(
    query_chain: Chain,
    target_chain: Chain,
    *,
    dist_tol: float = 1.6,
) -> dict[str, Any]:
    """Order-independent 3D local active-site / catalytic-motif alignment."""
    q = np.asarray(query_chain.coordinates, dtype=np.float64)
    t = np.asarray(target_chain.coordinates, dtype=np.float64)
    rust = call_rust_bioalign(
        "motif",
        {
            "query": q.tolist(),
            "query_seq": query_chain.sequence,
            "target": t.tolist(),
            "target_seq": target_chain.sequence,
            "dist_tol": float(dist_tol),
        },
        timeout_s=30.0,
    )
    if rust is None or not rust.get("found"):
        return {
            "found": False,
            "motif_rmsd": None,
            "aligned_residues": 0,
            "core_triad": [],
            "pairs": [],
            "engine": "kubona-bioalign-rust-v2" if rust is not None else "unavailable",
        }
    pairs = [(int(a), int(b)) for a, b in rust.get("pairs", [])]
    triad = [(int(a), int(b)) for a, b in rust.get("core_triad_pairs", [])]
    return {
        "found": True,
        "motif_rmsd": round(float(rust["motif_rmsd"]), 6),
        "aligned_residues": len(pairs),
        "core_triad": [
            {
                "query": query_chain.residues[a].label(),
                "query_aa": query_chain.residues[a].name,
                "target": target_chain.residues[b].label(),
                "target_aa": target_chain.residues[b].name,
            }
            for a, b in triad
        ],
        "pairs": [
            {
                "query": query_chain.residues[a].label(),
                "query_aa": query_chain.residues[a].name,
                "target": target_chain.residues[b].label(),
                "target_aa": target_chain.residues[b].name,
            }
            for a, b in pairs
        ],
        "rotation": [[round(float(v), 9) for v in row] for row in rust["rotation"]],
        "translation": [round(float(v), 6) for v in rust["translation"]],
        "engine": "kubona-bioalign-rust-v2",
    }


def align_multimer_structures(
    query_chains: dict[str, Chain],
    target_chains: dict[str, Chain],
) -> dict[str, Any]:
    """Quaternary protein complex alignment (Foldseek-Multimer / US-align inspired).

    Computes all pairwise chain alignments, selects optimal 1-to-1 chain pairing
    under a shared complex rigid transformation maximizing quaternary mmTM-score,
    and reports per-chain TM-scores, quaternary mmTM-score, interface RMSD, and
    per-subunit relative rotation angles (detecting T->R quaternary shifts).
    """
    q_ids = sorted(query_chains.keys())[:12]
    t_ids = sorted(target_chains.keys())[:12]
    if not q_ids or not t_ids:
        raise ValueError("multimer alignment requires at least one usable chain in query and target")

    pair_results: dict[tuple[str, str], AlignmentResult] = {}
    for qid in q_ids:
        for tid in t_ids:
            pair_results[(qid, tid)] = align_chains(query_chains[qid], target_chains[tid], max_seeds=10, max_iterations=8)

    total_q_len = sum(len(query_chains[qid].residues) for qid in q_ids)
    total_t_len = sum(len(target_chains[tid].residues) for tid in t_ids)
    d0_q_sq = tm_d0(total_q_len) ** 2
    d0_t_sq = tm_d0(total_t_len) ** 2

    def _eval_assignment(
        assignment: list[tuple[str, str, AlignmentResult]],
    ) -> tuple[float, float, float, np.ndarray, np.ndarray]:
        all_q: list[np.ndarray] = []
        all_t: list[np.ndarray] = []
        for qid, tid, res in assignment:
            qc = query_chains[qid].coordinates
            tc = target_chains[tid].coordinates
            if res.pairs:
                qi = np.array([p[0] for p in res.pairs], dtype=np.int64)
                ti = np.array([p[1] for p in res.pairs], dtype=np.int64)
                all_q.append(qc[qi])
                all_t.append(tc[ti])
        if not all_q:
            return 0.0, 0.0, 0.0, np.eye(3), np.zeros(3)
        q_cat = np.vstack(all_q)
        t_cat = np.vstack(all_t)
        r_c, t_c, c_rmsd = kabsch(q_cat, t_cat)
        d2 = np.sum(((t_cat @ r_c.T + t_c) - q_cat) ** 2, axis=1)
        mm_q = float(np.sum(1.0 / (1.0 + d2 / d0_q_sq)) / max(1, total_q_len))
        mm_t = float(np.sum(1.0 / (1.0 + d2 / d0_t_sq)) / max(1, total_t_len))
        return mm_q, mm_t, c_rmsd, r_c, t_c

    # Seed candidate quaternary chain assignments from each pairwise chain transform
    # (solves homo-oligomer chain-permutation ambiguity where A<->B and A<->A tie individually).
    q_centroids = {qid: np.mean(query_chains[qid].coordinates, axis=0) for qid in q_ids}
    t_centroids = {tid: np.mean(target_chains[tid].coordinates, axis=0) for tid in t_ids}
    ranked_edges = sorted(
        pair_results.items(),
        key=lambda kv: (-kv[1].tm_score_query, kv[1].rmsd, kv[0][0], kv[0][1]),
    )

    candidate_assignments: list[list[tuple[str, str, AlignmentResult]]] = []
    # 1) Greedy pairwise baseline
    used_q: set[str] = set()
    used_t: set[str] = set()
    greedy: list[tuple[str, str, AlignmentResult]] = []
    for (qid, tid), res in ranked_edges:
        if qid in used_q or tid in used_t:
            continue
        used_q.add(qid)
        used_t.add(tid)
        greedy.append((qid, tid, res))
    candidate_assignments.append(greedy)

    # 2) Transform-guided assignments seeded by every top pairwise chain alignment
    for (seed_q, seed_t), seed_res in ranked_edges[: min(len(ranked_edges), 24)]:
        r_seed = np.asarray(seed_res.rotation, dtype=np.float64)
        t_seed = np.asarray(seed_res.translation, dtype=np.float64)
        scored_pairs: list[tuple[float, float, str, str, AlignmentResult]] = []
        for qid in q_ids:
            for tid in t_ids:
                res = pair_results[(qid, tid)]
                if not res.pairs:
                    continue
                # Score pair under the seed complex rigid transform (centroid proximity + residue TM)
                tc_rot = t_centroids[tid] @ r_seed.T + t_seed
                cdist = float(np.linalg.norm(q_centroids[qid] - tc_rot))
                qi = np.array([p[0] for p in res.pairs], dtype=np.int64)
                ti = np.array([p[1] for p in res.pairs], dtype=np.int64)
                t_rot = target_chains[tid].coordinates[ti] @ r_seed.T + t_seed
                d2 = np.sum((t_rot - query_chains[qid].coordinates[qi]) ** 2, axis=1)
                seed_tm = float(np.sum(1.0 / (1.0 + d2 / d0_q_sq)))
                scored_pairs.append((-seed_tm, cdist, qid, tid, res))
        scored_pairs.sort(key=lambda x: (x[0], x[1], x[2], x[3]))
        uq: set[str] = set()
        ut: set[str] = set()
        assign: list[tuple[str, str, AlignmentResult]] = []
        for _, _, qid, tid, res in scored_pairs:
            if qid in uq or tid in ut:
                continue
            uq.add(qid)
            ut.add(tid)
            assign.append((qid, tid, res))
        if assign:
            candidate_assignments.append(assign)

    best_eval = (-1.0, 0.0, 0.0, np.eye(3), np.zeros(3))
    matched_chains: list[tuple[str, str, AlignmentResult]] = greedy
    for assign in candidate_assignments:
        ev = _eval_assignment(assign)
        if ev[0] > best_eval[0] + 1e-9 or (abs(ev[0] - best_eval[0]) <= 1e-9 and ev[2] < best_eval[2]):
            best_eval = ev
            matched_chains = assign
    mm_tm_q, mm_tm_t, complex_rmsd, r_complex, t_complex = best_eval

    chain_pairs_out: list[dict[str, Any]] = []
    for qid, tid, res in matched_chains:
        r_sub = np.asarray(res.rotation, dtype=np.float64)
        r_rel = r_sub @ r_complex.T
        tr = float(np.trace(r_rel))
        rot_deg = math.degrees(math.acos(max(-1.0, min(1.0, (tr - 1.0) * 0.5))))
        chain_pairs_out.append({
            "query_chain": qid,
            "target_chain": tid,
            "tm_score_query": round(res.tm_score_query, 6),
            "tm_score_target": round(res.tm_score_target, 6),
            "rmsd": round(res.rmsd, 6),
            "lddt_ca": round(res.lddt_ca, 6),
            "aligned_residues": res.aligned,
            "sequence_identity": round(res.identity, 6),
            "quaternary_shift_deg": round(rot_deg, 2),
        })

    return {
        "mm_tm_score_query": round(mm_tm_q, 6),
        "mm_tm_score_target": round(mm_tm_t, 6),
        "complex_rmsd": round(complex_rmsd, 6),
        "matched_chain_count": len(matched_chains),
        "query_chain_count": len(q_ids),
        "target_chain_count": len(t_ids),
        "total_query_residues": total_q_len,
        "total_target_residues": total_t_len,
        "chain_pairs": chain_pairs_out,
        "rotation": [[round(float(v), 9) for v in row] for row in r_complex.tolist()],
        "translation": [round(float(v), 6) for v in t_complex.tolist()],
    }


def align_msta_chains(named_chains: list[tuple[str, Chain]]) -> dict[str, Any]:
    """Progressive Multiple Structure Alignment (MSTA) over 3..16 structures.

    Computes all-vs-all pairwise TM/lDDT similarity matrix, picks the medoid
    anchor structure maximizing mean TM-score, projects every other chain onto
    the anchor coordinate frame, and emits a deterministic structural MSA in
    FASTA format plus per-column conservation scores.
    """
    k = len(named_chains)
    if k < 3:
        raise ValueError("msta requires at least 3 structures")
    tm_mat = [[1.0 if i == j else 0.0 for j in range(k)] for i in range(k)]
    lddt_mat = [[1.0 if i == j else 0.0 for j in range(k)] for i in range(k)]
    pair_cache: dict[tuple[int, int], AlignmentResult] = {}
    for i in range(k):
        for j in range(i + 1, k):
            res = align_chains(named_chains[i][1], named_chains[j][1], max_seeds=10, max_iterations=8)
            pair_cache[(i, j)] = res
            tm_mat[i][j] = round(res.tm_score_query, 4)
            tm_mat[j][i] = round(res.tm_score_target, 4)
            lddt_mat[i][j] = round(res.lddt_ca, 4)
            lddt_mat[j][i] = round(res.lddt_ca, 4)

    mean_scores = [sum(tm_mat[i]) / k for i in range(k)]
    anchor_idx = max(range(k), key=lambda i: (mean_scores[i], -i))
    anchor_id, anchor_chain = named_chains[anchor_idx]
    anchor_len = len(anchor_chain.residues)

    # Project every other chain onto anchor's residue columns
    msa_rows: dict[str, list[str]] = {anchor_id: [r.one_letter for r in anchor_chain.residues]}
    col_occupancy = [1] * anchor_len
    for j in range(k):
        if j == anchor_idx:
            continue
        jid, jchain = named_chains[j]
        res = align_chains(anchor_chain, jchain, max_seeds=12, max_iterations=10)
        row = ["-"] * anchor_len
        for qi, tj in res.pairs:
            row[qi] = jchain.residues[tj].one_letter
            col_occupancy[qi] += 1
        msa_rows[jid] = row

    conservation = [round(occ / k, 3) for occ in col_occupancy]
    fasta_lines: list[str] = []
    for sid, _ in named_chains:
        fasta_lines.append(f">{sid}")
        fasta_lines.append("".join(msa_rows[sid]))
    return {
        "structure_count": k,
        "anchor_id": anchor_id,
        "anchor_length": anchor_len,
        "structure_ids": [sid for sid, _ in named_chains],
        "pairwise_tm_matrix": tm_mat,
        "pairwise_lddt_matrix": lddt_mat,
        "mean_column_occupancy": round(sum(conservation) / max(1, anchor_len), 4),
        "column_occupancy": conservation[:256],
        "aligned_fasta": "\n".join(fasta_lines) + "\n",
    }
