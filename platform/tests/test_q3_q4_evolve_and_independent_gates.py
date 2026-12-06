"""Tests for Track B Phases Q3 & Q4:
- Sandboxed Python generator program execution (valid + forbidden AST refusal)
- OpenEvolve multi-island search with 5D MAP-Elites, DEM-proximity, verifier-in-loop & SQLite CAS checkpointing
- Three ablation baselines (enumerate, random, one-shot)
- Independent second exact distance solver (pure GF(2) MITM matching HiGHS MILP on Steane & [[18,4,4]] BB)
- Upgraded Gate 4 (4-tuple + 99% CI), Gate 6 (second decoder ranking invariance + independent solver),
  and Two-Speed Gate 7 (internal usability of verified + auto-retract vs human escalation on claimed)
"""

from __future__ import annotations

import pytest

from kubona.qec.catalog import CatalogEntry, build_builtin_catalog
from kubona.qec.claims import (
    DiscoveryClaim,
    evaluate_seven_gates,
    reverify_claims,
    sign_discovery_claim_ed25519,
)
from kubona.qec.codes import build_bb_code, build_color_code_666
from kubona.qec.distance import prove_distance_independent, prove_distance_milp
from kubona.qec.evolve import (
    OpenEvolveQecSearch,
    enumerate_bb_space,
    oneshot_proposer_baseline,
    random_bb_search,
    run_generator_program_sandboxed,
)


def test_q3_generator_program_sandbox_executes_and_blocks_unsafe_code():
    good_src = """
def generate():
    from kubona.qec.codes import build_color_code_666
    return build_color_code_666(3)
"""
    hx, hz, phash = run_generator_program_sandboxed(good_src, timeout_s=5.0)
    assert hx.shape == (3, 7)
    assert hz.shape == (3, 7)
    assert len(phash) == 64

    bad_src = """
import os
def generate():
    os.system("echo pwned")
    return [[1]], [[1]]
"""
    with pytest.raises(ValueError, match="forbidden import"):
        run_generator_program_sandboxed(bad_src)


def test_q3_openevolve_search_checkpoint_and_ablation_baselines(tmp_path):
    eng = OpenEvolveQecSearch(ell=3, m=3, num_islands=2, weight_a=3, weight_b=2, seed=7)
    gen0 = eng.step_with_proposer(generation=0)
    assert len(gen0) == 2
    prompt = eng.build_mutation_prompt(0)
    assert "Target space:" in prompt

    db_path = tmp_path / "evolve.db"
    v1 = eng.save_checkpoint(db_path, "camp-q3", session_id="s1", generation=1, expected_version=0)
    assert v1 == 1
    loaded, ver, gen = OpenEvolveQecSearch.load_checkpoint(db_path, "camp-q3")
    assert ver == 1 and gen == 1
    assert loaded.evaluations == eng.evaluations

    # Ablation baselines
    b_enum = enumerate_bb_space(3, 3, max_evals=6)
    b_rand = random_bb_search(3, 3, max_evals=6, seed=11)
    b_one = oneshot_proposer_baseline(
        lambda i: (((0, 0), (1, 0), (0, 1)), ((0, 0), (0, 2))),
        3,
        3,
        max_evals=2,
    )
    assert b_enum["evaluations"] <= 6
    assert b_rand["evaluations"] == 6
    assert b_one["evaluations"] == 2


def test_q4_independent_distance_solver_matches_milp():
    # Steane [[7,1,3]]
    hx7, hz7 = build_color_code_666(3)
    milp7 = prove_distance_milp(hx7, hz7, time_limit_s=5.0)
    indep7 = prove_distance_independent(hx7, hz7, time_limit_s=5.0)
    assert milp7["kind"] == "proved" and milp7["value"] == 3
    assert indep7["kind"] == "proved" and indep7["value"] == 3

    # [[18, 4, 4]] small BB code (non-trivial k=4, d=4)
    hx18, hz18 = build_bb_code(3, 3, [(0, 0), (1, 0), (0, 1)], [(0, 0), (2, 0), (0, 2)])
    milp18 = prove_distance_milp(hx18, hz18, time_limit_s=10.0)
    indep18 = prove_distance_independent(hx18, hz18, time_limit_s=10.0)
    assert milp18["kind"] == "proved"
    assert indep18["kind"] == "proved"
    assert indep18["value"] == milp18["value"]


def test_q4_two_speed_gate7_second_decoder_and_reverify_escalation():
    hx, hz = build_bb_code(3, 3, [(0, 0), (1, 0), (0, 1)], [(0, 0), (2, 0), (0, 2)])
    proved = prove_distance_milp(hx, hz, time_limit_s=10.0)
    d_exact = int(proved["value"])

    # Empty catalog so our test code is novel at Gate 3.
    empty_cat: list[CatalogEntry] = []

    # 1. Second decoder ranking failure must fail closed at Gate 6.
    bad_dec_claim = DiscoveryClaim(
        claim_id="cl-q4-bad-dec",
        code_name="test-bb-18",
        hx=hx,
        hz=hz,
        d=d_exact,
        d_kind="proved",
        total_qubits=36,
        baseline_total_qubits=50,
        code_ci_high=0.002,
        baseline_ci_low=0.010,
        held_out_ci_high=0.003,
        held_out_baseline_ci_low=0.012,
        held_out_noise_is_held_out=True,
        reproduced=True,
        d_circ=d_exact,
        reproduction_ler=0.0015,
        reproduction_ci_low=0.0010,
        reproduction_ci_high=0.0022,
        seeds=[7, 11],
        declared_decoder="bplsd",
        second_decoder="bposd",
        second_decoder_ci_high=0.015,  # overlaps baseline!
        second_decoder_baseline_ci_low=0.010,
        require_independent_distance_crosscheck=True,
    )
    rep_bad = evaluate_seven_gates(bad_dec_claim, catalog=empty_cat)
    assert not rep_bad["all_deterministic_passed"]
    assert rep_bad["failure_code"] == "second_decoder_ranking_failed"

    # 2. Valid claim without signature -> Two-Speed Gate 7: status="verified", internal_campaign_usable=True
    good_claim = DiscoveryClaim(
        claim_id="cl-q4-good",
        code_name="test-bb-18",
        hx=hx,
        hz=hz,
        d=d_exact,
        d_kind="proved",
        total_qubits=36,
        baseline_total_qubits=50,
        code_ci_high=0.002,
        baseline_ci_low=0.010,
        held_out_ci_high=0.003,
        held_out_baseline_ci_low=0.012,
        held_out_noise_is_held_out=True,
        reproduced=True,
        d_circ=d_exact,
        reproduction_ler=0.0015,
        reproduction_ci_low=0.0010,
        reproduction_ci_high=0.0022,
        seeds=[7, 11],
        declared_decoder="bplsd",
        second_decoder="bposd",
        second_decoder_ci_high=0.003,
        second_decoder_baseline_ci_low=0.010,
        require_independent_distance_crosscheck=True,
    )
    rep_ver = evaluate_seven_gates(good_claim, catalog=empty_cat)
    assert rep_ver["all_deterministic_passed"] is True
    assert rep_ver["internal_campaign_usable"] is True
    assert rep_ver["claimed"] is False
    assert good_claim.status == "verified"
    assert rep_ver["gates"]["gate6_reproduced"]["independent_distance_crosscheck"] == "proved_agreement"

    # 3. Sign with Ed25519 -> status="claimed"
    priv_hex = "11" * 32
    pk_hex, sig_hex = sign_discovery_claim_ed25519(
        good_claim.claim_id,
        good_claim.artifact_sha256,
        good_claim.gates_digest,
        priv_hex,
    )
    good_claim.operator_pubkey_hex = pk_hex
    good_claim.operator_signature_hex = sig_hex
    # P0.8: untrusted self-carried key MUST NOT promote to claimed
    rep_untrusted = evaluate_seven_gates(good_claim, catalog=empty_cat)
    assert rep_untrusted["claimed"] is False
    assert good_claim.status == "verified"
    # Pinned trusted operator key promotes to claimed
    rep_claimed = evaluate_seven_gates(good_claim, catalog=empty_cat, trusted_pubkeys_hex=[pk_hex])
    assert rep_claimed["claimed"] is True
    assert good_claim.status == "claimed"

    # 4. Re-verify after catalog adds the same code -> claimed retracts AND triggers human escalation!
    from kubona.qec.canon import canonical_fingerprint
    updated_cat = [
        CatalogEntry(
            name="newly_published_bb18",
            n=18,
            k=4,
            d=d_exact,
            d_kind="proved",
            source="test_literature",
            hx=hx,
            hz=hz,
            fingerprint=canonical_fingerprint(hx, hz),
            swapped_fingerprint=canonical_fingerprint(hz, hx),
        )
    ]
    rev = reverify_claims([good_claim], catalog=updated_cat)
    assert rev[0]["status"] == "retracted"
    assert rev[0]["human_escalation_required"] is True
    assert rev[0]["escalation_code"] == "contested_reverify_failed"
