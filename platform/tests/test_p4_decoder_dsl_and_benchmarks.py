"""Unit tests for Wave 5 (P4.2 Decoder DSL + MAP-Elites + Certified qLDPC, P4.3 External Benchmarks)."""

from __future__ import annotations

import random

import numpy as np
import pytest

from kubona.benchmarks import run_full_benchmark_suite
from kubona.qec.decoder_dsl import (
    DecoderEvaluation,
    DecoderGenome,
    certify_ldpc_decoding,
    evolve_decoders,
)


def test_decoder_genome_validation_mutation_and_crossover():
    g = DecoderGenome()
    g.validate()
    gid = g.genome_id()
    assert len(gid) == 16

    with pytest.raises(ValueError):
        DecoderGenome(schedule="bogus").validate()
    with pytest.raises(ValueError):
        DecoderGenome(damping=1.5).validate()
    with pytest.raises(ValueError):
        DecoderGenome(post_processor="magic").validate()

    rng = random.Random(123)
    mut = g.mutate(rng)
    mut.validate()
    cross = g.crossover(mut, rng)
    cross.validate()


def test_certify_ldpc_decoding_bounded_distance_dual_and_invalid():
    # Steane [[7, 1, 3]] X-check matrix (d_proved = 3 -> unique decoding radius t = 1).
    H = np.array(
        [
            [1, 0, 1, 0, 1, 0, 1],
            [0, 1, 1, 0, 0, 1, 1],
            [0, 0, 0, 1, 1, 1, 1],
        ],
        dtype=np.int64,
    )
    e_true = np.array([0, 0, 1, 0, 0, 0, 0], dtype=np.int64)
    syndrome = (H @ e_true) % 2

    # 1. Bounded-distance optimality certificate (wt=1 <= floor((3-1)/2) = 1).
    res = certify_ldpc_decoding(H, syndrome, e_true, d_proved=3)
    assert res.syndrome_satisfied is True
    assert res.certified_optimal is True
    assert res.certificate_status == "certified_optimal"

    # 2. Invalid syndrome fails closed.
    bad_e = np.array([1, 0, 0, 0, 0, 0, 0], dtype=np.int64)
    bad = certify_ldpc_decoding(H, syndrome, bad_e, d_proved=3)
    assert bad.syndrome_satisfied is False
    assert bad.certified_optimal is False
    assert bad.certificate_status == "invalid_syndrome"

    # 3. Weight-2 error with same syndrome (degenerate/beyond unique radius) without dual bound is uncertified.
    e_wt2 = np.array([1, 1, 0, 0, 0, 0, 0], dtype=np.int64)
    assert np.array_equal((H @ e_wt2) % 2, syndrome)
    uncert = certify_ldpc_decoding(H, syndrome, e_wt2, d_proved=3)
    assert uncert.syndrome_satisfied is True
    assert uncert.certified_optimal is False
    assert uncert.certificate_status == "syndrome_valid_uncertified"

    # 4. Zero duality gap certifies optimality even under weighted channel LLRs.
    probs = np.full(7, 0.01)
    dual_cert = certify_ldpc_decoding(H, syndrome, e_true, channel_probs=probs, dual_lower_bound=10.0)
    assert dual_cert.certified_optimal is True
    assert dual_cert.certificate_status == "certified_optimal"


def test_map_elites_decoder_evolution_and_pareto_frontier():
    def synthetic_eval(g: DecoderGenome) -> DecoderEvaluation:
        # Deterministic proxy: layered/serial + moderate damping + osd_cs yields lower LER at higher latency.
        base_ler = 0.012
        if g.schedule in ("serial", "layered"):
            base_ler -= 0.003
        if g.post_processor in ("osd_cs", "mwpf"):
            base_ler -= 0.004
        base_ler += abs(g.damping - 0.25) * 0.01
        ler = max(0.001, base_ler)
        latency = 0.4 + 0.04 * g.max_iter + (2.5 if g.post_processor in ("osd_cs", "mwpf") else 0.3)
        conv = min(0.99, max(0.2, 0.65 + (0.2 if g.schedule != "parallel" else 0.0) - g.damping * 0.2))
        return DecoderEvaluation(
            genome=g,
            logical_error_rate=ler,
            ci_high=ler * 1.15,
            mean_latency_ms=latency,
            bp_convergence_rate=conv,
            certified_fraction=0.92,
        )

    out = evolve_decoders(synthetic_eval, generations=16, rng_seed=7)
    assert out["evaluated"] == 19
    assert out["niches_filled"] >= 2
    assert out["frontier_size"] >= 1
    assert out["best_ler"] < 0.008


def test_external_benchmark_suite_passes_with_zero_qpu_spend():
    rep = run_full_benchmark_suite()
    assert rep.all_passed is True
    assert rep.passed_count == 4
    assert rep.total_count == 4
    assert rep.qpu_spend_usd == 0.0
    as_json = rep.to_dict()
    assert len(as_json["results"]) == 4
