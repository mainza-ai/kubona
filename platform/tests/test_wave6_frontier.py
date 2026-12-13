"""Wave 6 Frontier Python Tests (F-01, F-05, F-06, F-07) — $0.00 QPU spend."""

from __future__ import annotations

import json
from pathlib import Path

import numpy as np

from kubona.mission.blame import classify_failure
from kubona.mission.math_service import audit_formalization
from kubona.mitigation.cut_gnn_qem import DriftRobustCutGNNMitigator, SubcircuitSample
from kubona.research.qec_lab import run_coset_ensemble_benchmark


def test_blame_before_repair_three_layers() -> None:
    """F-01: Blame classifier separates execution faults, code bugs, and hypothesis misses."""
    infra = classify_failure("gRPC bridge_unavailable: connection refused")
    assert infra.layer == "execution_fault"
    assert infra.should_mutate_code is False
    assert infra.should_retry_identical is True

    code = classify_failure("TypeError: unexpected keyword argument 'mitigation_scales'")
    assert code.layer == "code_bug"
    assert code.should_mutate_code is True
    assert code.should_retry_identical is False

    hyp = classify_failure("VQE error 4.2 mHa above chemical accuracy > 1.6 mHa", completed_cleanly=True)
    assert hyp.layer == "hypothesis_miss"
    assert hyp.should_mutate_code is False
    assert hyp.should_retry_identical is False


def test_pistis_five_condition_audit_and_circuitprover_library() -> None:
    """F-05: Pistis 5-condition audit catches vacuous statements and counterexamples."""
    vacuous = audit_formalization(
        "For all real x > 0, x + 1 > 0",
        "theorem t : False -> True := by intro h; exact False.elim h",
    )
    assert vacuous.pass_audit is False
    assert vacuous.conditions["non_vacuous_hypothesis"] is False

    good = audit_formalization(
        "For all real x > 0, x + 1 > 0",
        "theorem t : ∀ (x : Real), x > 0 -> x + 1 > 0 := by intro x hx; linarith",
    )
    assert good.pass_audit is True
    assert all(good.conditions.values())

    refuted = audit_formalization(
        "For all real x > 0, x > 10",
        "theorem t : ∀ (x : Real), x > 0 -> x > 10 := by omega",
        counterexample_probe=lambda _code: "x = 1 satisfies x > 0 but not x > 10",
    )
    assert refuted.pass_audit is False
    assert refuted.counterexample_checked is True

    from kubona.mission.math_service import _strip_lean_comments

    lib_dir = Path(__file__).resolve().parents[1] / "lean" / "KubonaLibrary"
    lean_src = _strip_lean_comments((lib_dir / "QecCore.lean").read_text(encoding="utf-8"))
    assert "sorry" not in lean_src
    idx = json.loads((lib_dir / "index.json").read_text(encoding="utf-8"))
    assert len(idx["lemmas"]) >= 4


def test_coset_ensemble_qec_pareto_frontier() -> None:
    """F-06/A-12: Coset ensemble measures decoders + accuracy-vs-p99-latency Pareto."""
    res = run_coset_ensemble_benchmark(
        distance=3, rounds=2, shots=64, physical_error=0.003, decoders=["pymatching", "bposd", "bplsd"], seed=7
    )
    assert res["kind"] == "qec_coset_ensemble_lab"
    assert res["measured"] is True and res["hardware"] is False
    assert len(res["pareto_frontier"]) >= 1
    assert res["ensemble"]["decoder"] == "coset_ensemble"
    # A-12: every real decoder is a member (no silent BP-OSD/BP-LSD drop).
    assert len(res["ensemble"]["members"]) == 3, res["decoders"]
    # Weights come from an independent calibration batch, never the test batch.
    assert res["ensemble"]["calibration_seed"] != res["ensemble"]["test_seed"]
    assert res["ensemble"]["logicals"] >= 1


def test_coset_ensemble_helpers_are_multilogical() -> None:
    """A-12: failure counting and voting handle k > 1."""
    from kubona.research.qec_lab import _shot_failures, _weighted_coset_vote

    observed = np.array([[0, 0, 0], [1, 1, 1]], dtype=np.uint8)
    # Shot 0: only logical 2 is wrong -> still a failed shot.
    # Shot 1: all correct.
    preds = np.array([[0, 0, 1], [1, 1, 1]], dtype=np.uint8)
    assert _shot_failures(preds, observed) == 1

    # 3 members, 2 shots, 2 logicals: per-logical majority.
    stack = np.array(
        [
            [[1, 0], [0, 0]],
            [[1, 1], [0, 0]],
            [[0, 0], [1, 1]],
        ],
        dtype=np.uint8,
    )
    vote = _weighted_coset_vote(stack, [1.0, 1.0, 1.0])
    assert vote.tolist() == [[1, 0], [0, 0]]


def test_cut_gnn_drift_adversarial_mitigator_reduces_error() -> None:
    """F-07: Offline 4-qubit Cut-GNN mitigator suppresses depolarizing + drift bias."""
    rng = np.random.default_rng(123)
    adj = np.array(
        [[0, 1, 0, 0], [1, 0, 1, 0], [0, 1, 0, 1], [0, 0, 1, 0]], dtype=float
    )
    samples = []
    for _ in range(24):
        ideal = float(rng.uniform(-1.0, 1.0))
        err_scale = float(rng.uniform(0.08, 0.20))
        nodes = np.full((4, 4), err_scale)
        noisy = ideal * (1.0 - err_scale) + 0.02 * err_scale
        samples.append(SubcircuitSample(node_features=nodes, adjacency=adj, noisy_expectation=noisy, ideal_expectation=ideal))

    mit = DriftRobustCutGNNMitigator(hidden_dim=8, seed=7)
    metrics = mit.fit(samples[:18], drift_eps=0.03)
    assert metrics["mitigated_mae"] < metrics["raw_mae"]

    # Held-out drift test (+15% error-rate drift).
    held_raw = []
    held_mit = []
    for s in samples[18:]:
        drifted = SubcircuitSample(
            node_features=s.node_features * 1.15,
            adjacency=s.adjacency,
            noisy_expectation=s.noisy_expectation,
            ideal_expectation=s.ideal_expectation,
        )
        assert s.ideal_expectation is not None
        held_raw.append(abs(drifted.noisy_expectation - s.ideal_expectation))
        held_mit.append(abs(mit.predict(drifted) - s.ideal_expectation))
    assert float(np.mean(held_mit)) < float(np.mean(held_raw))

    # LOCC wire-cut recombination.
    val = mit.mitigate_cut_circuit(samples[18:20], [0.5, 0.5])
    assert np.isfinite(val)
