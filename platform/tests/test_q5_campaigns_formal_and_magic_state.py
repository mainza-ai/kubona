"""Tests for Track B Phase Q5:
- Campaign B weight-5 BB schedule search (DEM-proximity + interleaved vs serial + M1 RunManifest)
- Campaign A joint code + schedule OpenEvolve search with SQLite CAS checkpoint & MILP promotion
- DRAT/CNF formal certificate bundle export
- Magic-state distinct-nonzero-syndrome exact search & gamma computation
"""

from __future__ import annotations

from kubona.qec.campaigns import (
    run_campaign_a_joint_code_schedule_search,
    run_campaign_b_weight5_schedule_search,
)
from kubona.qec.codes import build_color_code_666
from kubona.qec.formal import export_drat_distance_certificate
from kubona.qec.magic_state import search_magic_state_parity_matrix
from kubona.qec.records import ArtifactStore


def test_q5_campaign_b_weight5_schedule_search_and_manifest(tmp_path):
    res = run_campaign_b_weight5_schedule_search(
        ell=3,
        m=3,
        a_terms=[(0, 0), (1, 0), (0, 1)],
        b_terms=[(0, 0), (1, 1)],
        p=0.005,
        rounds=2,
        shots=200,
        decoder="bplsd",
        seed=7,
        artifact_root=tmp_path,
    )
    assert res["campaign"] == "B"
    assert res["n"] == 18 and res["k"] == 4
    assert res["dem_proximity_interleaved"]["total_dem_mechanisms"] > 0
    assert res["dem_proximity_interleaved"]["min_seed_proximity"] is not None
    assert res["manifest_hash"]
    store = ArtifactStore(tmp_path)
    ver = store.verify_manifest(res["run_id"])
    assert ver["ok"] is True
    assert ver["manifest_sha256"] == res["manifest_hash"]


def test_q5_campaign_a_joint_search_checkpoint_and_promotion(tmp_path):
    db_path = tmp_path / "camp_a.db"
    res = run_campaign_a_joint_code_schedule_search(
        ell=3,
        m=3,
        weight_a=3,
        weight_b=2,
        generations=1,
        num_islands=2,
        p=0.005,
        rounds=2,
        shots=150,
        seed=11,
        checkpoint_db=db_path,
        campaign_id="campA_test",
    )
    assert res["campaign"] == "A"
    assert res["evaluations"] >= 2
    assert res["checkpoint_version"] == 1


def test_q5_drat_certificate_and_magic_state_search():
    hx, hz = build_color_code_666(3)
    bundle = export_drat_distance_certificate(hx, hz, d_proved=3, claim_id="steane-test")
    assert bundle["n"] == 7 and bundle["k"] == 1 and bundle["refute_weight_le"] == 2
    assert len(bundle["cnf_problem_sha256"]) == 64

    ms = search_magic_state_parity_matrix(n=15, r=4, seed=7)
    assert ms["verified"] is True
    assert ms["triorthogonal"] is True
    assert ms["k"] == 1
    assert ms["d_lower_bound"] == 3
    assert ms["gamma"] > 0
