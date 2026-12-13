"""I-05: DSL evaluator uses ldpc BP and an LP dual lower bound."""

from __future__ import annotations

import sys
from pathlib import Path

import numpy as np

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from kubona.qec.decoder_dsl import (  # noqa: E402
    DecoderGenome,
    evaluate_decoder_genome,
    lp_dual_lower_bound,
    qec_decoder_evolve,
)


def _fixture():
    H = np.array([
        [1, 1, 0, 1, 0, 0],
        [0, 1, 1, 0, 1, 0],
        [0, 0, 1, 1, 0, 1],
    ], dtype=np.int64)
    rng = np.random.default_rng(7)
    errors = [rng.integers(0, 2, size=H.shape[1]) for _ in range(24)]
    syndromes = [tuple(int(v) for v in ((H @ e) % 2)) for e in errors]
    return H, [np.array(s) for s in syndromes]


def test_two_bp_scheduling_variants_are_measured():
    H, syndromes = _fixture()
    serial = evaluate_decoder_genome(
        DecoderGenome(schedule="serial", bp_method="minimum_sum", post_processor="osd_0", osd_order=0),
        H, syndromes,
    )
    parallel = evaluate_decoder_genome(
        DecoderGenome(schedule="parallel", bp_method="product_sum", post_processor="none", osd_order=0),
        H, syndromes,
    )
    for ev in (serial, parallel):
        assert 0.0 <= ev.logical_error_rate <= 1.0
        assert 0.0 <= ev.ci_high <= 1.0
        assert ev.mean_latency_ms >= 0.0
        assert 0.0 <= ev.bp_convergence_rate <= 1.0
        assert 0.0 <= ev.certified_fraction <= 1.0
    assert serial.genome.bp_method != parallel.genome.bp_method


def test_lp_dual_bound_is_a_valid_lower_bound():
    H, syndromes = _fixture()
    for s in syndromes:
        bound = lp_dual_lower_bound(H, s)
        assert bound is not None and bound >= 0.0
        # The zero error is feasible only for the zero syndrome.
        if not s.any():
            assert bound <= 0.0 + 1e-9


def test_evolve_returns_a_measured_frontier():
    H, syndromes = _fixture()
    out = qec_decoder_evolve(H, syndromes, generations=2, seed=7)
    assert out["evaluated"] >= 3
    assert out["frontier"]
    for row in out["frontier"]:
        assert row["genome_id"]
        assert 0.0 <= row["logical_error_rate"] <= 1.0
        assert row["mean_latency_ms"] >= 0.0
