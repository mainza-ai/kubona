"""PPMI Coherence, Per-Lab Cognitive/Execution Availability, F_beta & Vendi Score (L3a/L4).

Implements the mathematical core of Kubona's Althea-inspired Alien Sampler
(grounded in *The Alien Space of Science*, arXiv:2507.01898):
  - **Shifted PPMI Coherence** over the tenant's AtomDocument corpus, measuring
    whether a triple of Experiment Atoms (e.g. a QEC code + decoder + noise model,
    or molecule + ansatz + mitigation) is physically/scientifically compatible
    via shared bridging contexts without collapsing to already-overused pairs.
  - **Cognitive Availability** ``A_cog(T) in [0, 1]``: recency-weighted frequency
    with which this specific lab has already explored these atoms together.
    Lower ``A_cog`` = more "alien" to this lab's existing habits.
  - **Execution Availability** ``A_exec(T) in [0, 1]``: concrete feasibility
    under Kubona's runtime envelope (available simulator/QPU backends, qubit
    ceiling, and USD budget — defaulting to $0.00 simulator feasibility).
  - **F_beta Alienness Objective**:
      F_beta(C, 1 - A_cog) * A_exec
    balancing scientific coherence against genuine novelty under execution constraints.
  - **Vendi Diversity Score** (Friedman & Dieng, TMLR 2023):
      V(K) = exp(-sum_i lambda_i log lambda_i)
    where K is the normalized cosine similarity kernel over sampled proposals,
    giving the effective number of distinct hypotheses to detect mode collapse.
"""

from __future__ import annotations

import math
from collections import Counter, defaultdict
from typing import Any

import numpy as np

from .atoms import AtomDocument, ExperimentAtom


def build_ppmi_index(docs: list[AtomDocument], *, smoothing: float = 0.5) -> dict[tuple[str, str], float]:
    """Compute smoothed Positive Pointwise Mutual Information (PPMI) between atom labels."""
    n_docs = max(1, len(docs))
    atom_counts: Counter[str] = Counter()
    pair_counts: Counter[tuple[str, str]] = Counter()

    for doc in docs:
        labels = sorted({f"{a.atom_type}:{a.label}" for a in doc.atoms})
        for lbl in labels:
            atom_counts[lbl] += 1
        for i in range(len(labels)):
            for j in range(i + 1, len(labels)):
                pair_counts[(labels[i], labels[j])] += 1

    ppmi: dict[tuple[str, str], float] = {}
    denom = float(n_docs) + 2.0 * smoothing
    for (u, v), c_uv in pair_counts.items():
        p_uv = (c_uv + smoothing * 0.25) / denom
        p_u = (atom_counts[u] + smoothing) / denom
        p_v = (atom_counts[v] + smoothing) / denom
        raw = math.log(max(p_uv / max(p_u * p_v, 1e-12), 1e-12))
        val = max(0.0, raw)
        ppmi[(u, v)] = val
        ppmi[(v, u)] = val
    return ppmi


def _atom_key(atom: ExperimentAtom) -> str:
    return f"{atom.atom_type}:{atom.label}"


def compute_coherence(
    triple: tuple[ExperimentAtom, ExperimentAtom, ExperimentAtom],
    ppmi: dict[tuple[str, str], float],
    docs: list[AtomDocument],
) -> float:
    """Estimate scientific coherence in [0, 1] using direct + 2-hop bridging PPMI."""
    keys = [_atom_key(a) for a in triple]
    # Direct pairwise PPMI + 2-hop neighbor overlap so genuinely novel triples
    # that share bridging atoms still achieve high scientific coherence!
    neighbors: dict[str, set[str]] = defaultdict(set)
    for (u, v), w in ppmi.items():
        if w > 0:
            neighbors[u].add(v)

    pair_scores: list[float] = []
    for i in range(3):
        for j in range(i + 1, 3):
            u, v = keys[i], keys[j]
            direct = ppmi.get((u, v), 0.0)
            shared = neighbors[u].intersection(neighbors[v])
            union = neighbors[u].union(neighbors[v])
            bridge = len(shared) / max(1, len(union)) if union else 0.0
            # Cross-type complementarity bonus (distinct atom roles compose better)
            type_bonus = 0.25 if triple[i].atom_type != triple[j].atom_type else 0.0
            raw = 0.45 * math.tanh(direct) + 0.35 * bridge + type_bonus
            pair_scores.append(max(0.0, min(1.0, raw)))

    # Penalize exact repetition of a known negative-only combination unless a new
    # mitigation or decoder atom is introduced.
    tset = set(keys)
    has_mit_or_dec = any(a.atom_type in ("mitigation", "decoder") for a in triple)
    neg_exact = sum(
        1 for d in docs if d.is_negative and tset.issubset({_atom_key(a) for a in d.atoms})
    )
    penalty = 0.35 if (neg_exact > 0 and not has_mit_or_dec) else 0.0
    return round(max(0.05, min(1.0, (sum(pair_scores) / 3.0) - penalty)), 4)


def compute_cognitive_availability(
    triple: tuple[ExperimentAtom, ExperimentAtom, ExperimentAtom],
    docs: list[AtomDocument],
    *,
    decay: float = 0.85,
) -> float:
    """Measure how familiar/habitual this triple is to this tenant's lab in [0, 1].

    1.0 = lab repeatedly ran this exact triple recently (not alien).
    0.0 = lab has never combined these atoms together (maximally alien).
    """
    if not docs:
        return 0.0
    keys = {_atom_key(a) for a in triple}
    max_order = max((d.timestamp_order for d in docs), default=0)
    weighted_overlap = 0.0
    total_weight = 0.0
    exact_hits = 0

    for doc in docs:
        age = max(0, max_order - doc.timestamp_order)
        w = decay ** age
        total_weight += w
        dkeys = {_atom_key(a) for a in doc.atoms}
        inter = len(keys.intersection(dkeys))
        if inter == 3:
            exact_hits += 1
            weighted_overlap += w * 1.0
        elif inter == 2:
            weighted_overlap += w * 0.45
        elif inter == 1:
            weighted_overlap += w * 0.12

    base = weighted_overlap / max(total_weight, 1e-9)
    if exact_hits > 0:
        base = max(base, min(1.0, 0.75 + 0.1 * exact_hits))
    return round(max(0.0, min(1.0, base)), 4)


def compute_execution_availability(
    triple: tuple[ExperimentAtom, ExperimentAtom, ExperimentAtom],
    *,
    budget_usd: float = 0.0,
    max_qubits: int = 16,
    available_backends: tuple[str, ...] = ("qiskit_aer", "local_simulator", "stim"),
) -> float:
    """Score concrete executability in Kubona's current runtime & budget envelope."""
    score = 1.0
    for atm in triple:
        if atm.atom_type == "backend":
            if atm.label.startswith("ibm_") and budget_usd <= 0.0:
                score *= 0.25  # Hardware requires paid/open-plan quota, not $0 local
            elif atm.label not in available_backends and not atm.label.startswith("ibm_"):
                score *= 0.6
        if atm.atom_type == "qec_code":
            if "72" in atm.label and max_qubits < 20 and "stim" not in available_backends:
                score *= 0.4
        if atm.atom_type == "molecule":
            if atm.label in ("n2", "ch4", "h2o") and max_qubits < 12:
                score *= 0.45
    return round(max(0.05, min(1.0, score)), 4)


def f_beta_alienness(
    coherence: float,
    cognitive_availability: float,
    execution_availability: float,
    *,
    beta: float = 1.5,
) -> float:
    """Althea-style F_beta objective balancing coherence vs alienness (1 - A_cog),
    modulated by concrete Kubona execution availability.
    """
    c = max(1e-6, min(1.0, float(coherence)))
    alienness = max(1e-6, min(1.0, 1.0 - float(cognitive_availability)))
    b2 = float(beta) ** 2
    f_val = (1.0 + b2) * (c * alienness) / (b2 * c + alienness)
    return round(max(0.0, min(1.0, f_val * float(execution_availability))), 4)


def vendi_score(atom_sets: list[set[str]]) -> float:
    """Compute the Vendi Score (effective number of distinct proposals) from atom sets.

    Uses Jaccard similarity kernel ``K_ij = |A_i ∩ A_j| / |A_i ∪ A_j|`` normalized
    by ``n`` so ``Tr(K/n) = 1``. Returns ``1.0`` when all proposals are identical
    and ``n`` when all proposals are completely disjoint.
    """
    n = len(atom_sets)
    if n == 0:
        return 0.0
    if n == 1:
        return 1.0
    k = np.zeros((n, n), dtype=float)
    for i in range(n):
        for j in range(n):
            union = len(atom_sets[i].union(atom_sets[j]))
            k[i, j] = (len(atom_sets[i].intersection(atom_sets[j])) / union) if union else (1.0 if i == j else 0.0)
    k_norm = k / float(n)
    eigvals = np.linalg.eigvalsh(k_norm)
    eigvals = eigvals[eigvals > 1e-12]
    entropy = float(-np.sum(eigvals * np.log(eigvals)))
    return round(float(math.exp(entropy)), 4)
