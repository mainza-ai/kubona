"""Kubona's Own ML/AI Alien Hypothesis Sampler & Evaluation Harness (L3a/L4).

Samples diverse, scientifically coherent, low-cognitive-availability, and
Kubona-executable Experiment Atom triples, decodes them into concrete
Kubona hypotheses with ``spec_patch`` and ``falsifier``, filters them through
tractability critique and dual-use screening, monitors diversity with Vendi
Score to prevent mode collapse, and provides temporal-holdout and blinded
comparison evaluation harnesses.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import itertools
from dataclasses import dataclass
from typing import Any

from kubona.safety import screen_dual_use, screen_record_dual_use

from .atoms import ExperimentAtom, extract_experiment_atoms
from .scoring import (
    build_ppmi_index,
    compute_cognitive_availability,
    compute_coherence,
    compute_execution_availability,
    f_beta_alienness,
    vendi_score,
)


@dataclass
class AlienProposal:
    proposal_id: str
    tenant_id: str
    source: str
    atoms: list[dict[str, Any]]
    statement: str
    falsifier: str
    spec_patch: dict[str, Any]
    coherence: float
    cognitive_availability: float
    execution_availability: float
    alienness_score: float
    dual_use_status: str
    tractability_notes: list[str]

    def to_dict(self) -> dict[str, Any]:
        return {
            "proposal_id": self.proposal_id,
            "tenant_id": self.tenant_id,
            "source": self.source,
            "atoms": self.atoms,
            "statement": self.statement,
            "falsifier": self.falsifier,
            "spec_patch": self.spec_patch,
            "coherence": self.coherence,
            "cognitive_availability": self.cognitive_availability,
            "execution_availability": self.execution_availability,
            "alienness_score": self.alienness_score,
            "dual_use_status": self.dual_use_status,
            "tractability_notes": self.tractability_notes,
        }


def _decode_triple_to_hypothesis(
    triple: tuple[ExperimentAtom, ExperimentAtom, ExperimentAtom],
    *,
    tenant_id: str,
    coherence: float,
    a_cog: float,
    a_exec: float,
    score: float,
) -> AlienProposal:
    by_type = {a.atom_type: a.label for a in triple}
    labels_key = "|".join(sorted(f"{a.atom_type}:{a.label}" for a in triple))
    pid = "alp_" + hash_sha256_hex(f"{tenant_id}|{labels_key}".encode("utf-8"))[:12]

    # Build an executable Kubona spec_patch matching the triple's domain
    if "qec_code" in by_type or "decoder" in by_type:
        code = by_type.get("qec_code", "weight5_bb")
        decoder = by_type.get("decoder", "bposd")
        noise = by_type.get("noise_model", "si1000")
        statement = (
            f"Evaluate QEC code {code} with decoder {decoder} under {noise} circuit noise "
            f"(bridging {', '.join(f'{a.atom_type}={a.label}' for a in triple)})."
        )
        falsifier = "Disconfirmed if 2-seed Wilson 99% LER upper bound exceeds baseline surface_d3 or d_circ < 3."
        spec_patch = {
            "kind": "qec_memory_sim",
            "family": code,
            "code_family": code,
            "decoder": decoder,
            "noise_model": noise,
            "physical_error_rate": 0.003,
            "rounds": 2,
            "shots": 500,
        }
    elif "theorem_family" in by_type:
        thm = by_type["theorem_family"]
        statement = (
            f"Formalize and kernel-verify {thm} property linked to "
            f"{', '.join(f'{a.atom_type}={a.label}' for a in triple if a.atom_type != 'theorem_family')}."
        )
        falsifier = "Disconfirmed if Lean 4 kernel rejects proof, introduces sorryAx, or counterexample probe fires."
        spec_patch = {
            "kind": "conjecture",
            "theorem_family": thm,
            "lean_verify": True,
        }
    else:
        mol = by_type.get("molecule", "h2").upper()
        ansatz = by_type.get("ansatz", "givens_1cz")
        mit = by_type.get("mitigation", "isa_rz_cdr")
        backend = by_type.get("backend", "qiskit_aer")
        statement = (
            f"Test {mol} ground-state accuracy combining {ansatz} ansatz with {mit} error mitigation "
            f"on {backend} (alien triple score {score:.3f})."
        )
        falsifier = "Disconfirmed if |E_mitigated - E_FCI| > 1.6 mHa or 95% difference CI overlaps raw baseline."
        spec_patch = {
            "kind": "vqe",
            "molecule": mol,
            "ansatz": ansatz,
            "mitigation": mit,
            "backend": backend,
            "shots": 4096,
        }

    tractability: list[str] = []
    if a_exec < 0.5:
        tractability.append("low execution availability under current simulator/budget ceiling")
    if any(a.is_negative for a in triple):
        tractability.append("incorporates prior negative/failure-mode atom for targeted falsification")
    if not tractability:
        tractability.append("executable within local $0.00 simulator budget")

    dual_use, _ = screen_dual_use(statement)
    if dual_use != "prohibited":
        dual_use = "clear"
    return AlienProposal(
        proposal_id=pid,
        tenant_id=tenant_id,
        source="alien",
        atoms=[{"atom_id": a.atom_id, "atom_type": a.atom_type, "label": a.label, "is_negative": a.is_negative} for a in triple],
        statement=statement,
        falsifier=falsifier,
        spec_patch=spec_patch,
        coherence=coherence,
        cognitive_availability=a_cog,
        execution_availability=a_exec,
        alienness_score=score,
        dual_use_status=dual_use,
        tractability_notes=tractability,
    )


def sample_alien_hypotheses(
    records: list[dict[str, Any]],
    *,
    tenant_id: str,
    k: int = 5,
    beta: float = 1.5,
    budget_usd: float = 0.0,
    max_qubits: int = 16,
    available_backends: tuple[str, ...] = ("qiskit_aer", "local_simulator", "stim"),
    min_execution_availability: float = 0.35,
    focus_atom_ids: Sequence[str] | None = None,
) -> dict[str, Any]:
    """Run Kubona's end-to-end Experiment Atom extraction + Alien Sampler pipeline.

    Returns extracted atoms, top-K diverse Alien proposals (with greedy Vendi
    diversity maximization), Vendi Score, and collapse warning if diversity drops.
    """
    safe_records: list[dict[str, Any]] = []
    rejected_dual_use: list[str] = []
    for rec in records:
        risk_level, reason = screen_record_dual_use(rec)
        if risk_level == "prohibited":
            rejected_dual_use.append(reason)
            continue
        safe_records.append(rec)

    if records and not safe_records and rejected_dual_use:
        return {
            "tenant_id": tenant_id,
            "atom_count": 0,
            "document_count": 0,
            "atoms": [],
            "proposals": [],
            "vendi_diversity": 0.0,
            "mode_collapse_warning": False,
            "dual_use_status": "prohibited",
            "dual_use_reason": rejected_dual_use[0],
            "note": f"Refused fail-closed: {rejected_dual_use[0]}",
        }

    atoms, docs = extract_experiment_atoms(safe_records, tenant_id=tenant_id)
    if focus_atom_ids:
        wanted = {str(x) for x in focus_atom_ids if str(x).strip()}
        atoms = [a for a in atoms if a.atom_id in wanted]
        if not atoms:
            return {
                "tenant_id": tenant_id,
                "atom_count": 0,
                "document_count": len(docs),
                "atoms": [],
                "proposals": [],
                "vendi_diversity": 0.0,
                "mode_collapse_warning": False,
                "dual_use_status": "clear",
                "note": "focus_atom_ids matched no extracted atom; nothing sampled",
            }
    doc_sigs = [
        tuple(sorted(f"{a.atom_type}:{a.label}" for a in d.atoms))
        for d in docs
        if d.atoms
    ]
    unique_doc_ratio = (len(set(doc_sigs)) / len(doc_sigs)) if doc_sigs else 0.0
    corpus_vendi = vendi_score([set(sig) for sig in doc_sigs]) if doc_sigs else 0.0

    if len(atoms) < 3:
        collapse_reasons: list[str] = []
        if len(doc_sigs) >= 3 and unique_doc_ratio <= 0.35:
            collapse_reasons.append(f"redundant source corpus (unique_ratio={unique_doc_ratio:.2f})")
        return {
            "tenant_id": tenant_id,
            "atom_count": len(atoms),
            "document_count": len(docs),
            "atoms": [
                {"atom_id": a.atom_id, "atom_type": a.atom_type, "label": a.label, "is_negative": a.is_negative}
                for a in atoms
            ],
            "proposals": [],
            "vendi_diversity": 0.0,
            "corpus_vendi_diversity": round(corpus_vendi, 4),
            "unique_document_ratio": round(unique_doc_ratio, 4),
            "mode_collapse_warning": bool(collapse_reasons),
            "mode_collapse_reasons": collapse_reasons,
            "note": "Need at least 3 distinct Experiment Atoms to sample alien triples.",
        }

    ppmi = build_ppmi_index(docs)
    # Bound candidate pool deterministically to keep runtime sub-50ms even on huge ledgers
    pool = sorted(atoms, key=lambda a: (a.atom_type, a.label))[:28]

    scored: list[tuple[float, AlienProposal, set[str]]] = []
    for triple in itertools.combinations(pool, 3):
        # Require at least 2 distinct atom types so triples form real cross-axis hypotheses
        if len({a.atom_type for a in triple}) < 2:
            continue
        coh = compute_coherence(triple, ppmi, docs)
        a_cog = compute_cognitive_availability(triple, docs)
        a_exec = compute_execution_availability(
            triple,
            budget_usd=budget_usd,
            max_qubits=max_qubits,
            available_backends=available_backends,
        )
        if a_exec < min_execution_availability:
            continue
        score = f_beta_alienness(coh, a_cog, a_exec, beta=beta)
        prop = _decode_triple_to_hypothesis(
            triple,
            tenant_id=tenant_id,
            coherence=coh,
            a_cog=a_cog,
            a_exec=a_exec,
            score=score,
        )
        if prop.dual_use_status != "clear":
            continue
        aset = {f"{a.atom_type}:{a.label}" for a in triple}
        scored.append((score, prop, aset))

    scored.sort(key=lambda x: (-x[0], x[1].proposal_id))

    # Greedy Vendi-regularized selection to prevent mode collapse
    selected: list[AlienProposal] = []
    selected_sets: list[set[str]] = []
    remaining = list(scored)
    target_k = max(1, min(int(k), 12))

    while remaining and len(selected) < target_k:
        best_idx = 0
        best_obj = -1.0
        for idx, (sc, _prop, aset) in enumerate(remaining[:60]):
            trial_vendi = vendi_score(selected_sets + [aset])
            # Reward both alienness_score and marginal Vendi diversity gain
            obj = sc + 0.15 * (trial_vendi / max(1, len(selected_sets) + 1))
            if obj > best_obj:
                best_obj = obj
                best_idx = idx
        _, chosen_prop, chosen_set = remaining.pop(best_idx)
        selected.append(chosen_prop)
        selected_sets.append(chosen_set)

    v_score = vendi_score(selected_sets)
    mean_cog = (
        sum(p.cognitive_availability for p in selected) / len(selected)
        if selected
        else 0.0
    )
    mean_alien = (
        sum(p.alienness_score for p in selected) / len(selected)
        if selected
        else 0.0
    )
    all_exact_habit = bool(selected) and all(p.cognitive_availability >= 0.9 for p in selected)

    collapse_reasons: list[str] = []
    if len(selected) >= 3 and v_score < (0.55 * len(selected)):
        collapse_reasons.append(f"proposal Vendi diversity {v_score:.2f} below {0.55 * len(selected):.2f}")
    if len(doc_sigs) >= 3 and (corpus_vendi < 1.35 or unique_doc_ratio <= 0.35):
        collapse_reasons.append(
            f"source corpus redundancy (corpus_vendi={corpus_vendi:.2f}, unique_ratio={unique_doc_ratio:.2f})"
        )
    if selected and (all_exact_habit or mean_alien < 0.05):
        collapse_reasons.append(
            f"zero-novelty habit exhaustion (mean_cog={mean_cog:.2f}, mean_alienness={mean_alien:.3f})"
        )
    collapse_warn = bool(collapse_reasons)

    return {
        "tenant_id": tenant_id,
        "atom_count": len(atoms),
        "document_count": len(docs),
        "beta": beta,
        "atoms": [
            {"atom_id": a.atom_id, "atom_type": a.atom_type, "label": a.label, "is_negative": a.is_negative}
            for a in atoms
        ],
        "proposals": [p.to_dict() for p in selected],
        "vendi_diversity": v_score,
        "corpus_vendi_diversity": round(corpus_vendi, 4),
        "unique_document_ratio": round(unique_doc_ratio, 4),
        "mean_cognitive_availability": round(mean_cog, 4),
        "mode_collapse_warning": collapse_warn,
        "mode_collapse_reasons": collapse_reasons,
    }


def evaluate_temporal_holdout(
    records: list[dict[str, Any]],
    *,
    tenant_id: str,
    split_ratio: float = 0.7,
    k: int = 5,
    beta: float = 1.5,
) -> dict[str, Any]:
    """Temporal holdout evaluation (L4): train atom graph on earlier records,
    test whether sampled alien proposals anticipate atom combinations discovered
    in later held-out experiments (pair/triple recall + Vendi diversity).
    """
    n = len(records)
    split = max(2, min(n - 1, int(n * split_ratio)))
    train = records[:split]
    future = records[split:]

    out = sample_alien_hypotheses(train, tenant_id=tenant_id, k=k, beta=beta)
    _, future_docs = extract_experiment_atoms(future, tenant_id=tenant_id)
    future_pairs: set[tuple[str, str]] = set()
    for d in future_docs:
        if d.is_negative:
            continue
        lbls = sorted({f"{a.atom_type}:{a.label}" for a in d.atoms})
        for pair in itertools.combinations(lbls, 2):
            future_pairs.add(pair)

    hits = 0
    for prop in out["proposals"]:
        plbls = sorted({f"{a['atom_type']}:{a['label']}" for a in prop["atoms"]})
        if any(pair in future_pairs for pair in itertools.combinations(plbls, 2)):
            hits += 1
    hit_rate = round(hits / max(1, len(out["proposals"])), 4)
    return {
        "train_count": len(train),
        "future_count": len(future),
        "proposals_evaluated": len(out["proposals"]),
        "future_pair_hits": hits,
        "temporal_hit_rate": hit_rate,
        "vendi_diversity": out["vendi_diversity"],
    }


def compare_sampler_vs_baseline(
    records: list[dict[str, Any]],
    *,
    tenant_id: str,
    k: int = 5,
) -> dict[str, Any]:
    """Blinded comparison between Kubona Alien Sampler (beta=1.5) and a
    pure-coherence baseline (beta=0.1, ignoring low cognitive availability).
    """
    alien = sample_alien_hypotheses(records, tenant_id=tenant_id, k=k, beta=1.5)
    familiar = sample_alien_hypotheses(records, tenant_id=tenant_id, k=k, beta=0.1)
    alien_mean_cog = sum(p["cognitive_availability"] for p in alien["proposals"]) / max(1, len(alien["proposals"]))
    fam_mean_cog = sum(p["cognitive_availability"] for p in familiar["proposals"]) / max(1, len(familiar["proposals"]))
    return {
        "alien_vendi": alien["vendi_diversity"],
        "baseline_vendi": familiar["vendi_diversity"],
        "alien_mean_cognitive_availability": round(alien_mean_cog, 4),
        "baseline_mean_cognitive_availability": round(fam_mean_cog, 4),
        "novelty_gain": round(fam_mean_cog - alien_mean_cog, 4),
    }
