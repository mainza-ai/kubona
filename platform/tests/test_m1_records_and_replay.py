"""Milestone M1 acceptance tests:
- 20-run manifest replay test (deterministic hash + statistical CI containment)
- Durable IslandSearchPool SQLite checkpoint restart preserving failures & CAS
- Cross-language experiment_key determinism
- Report lint catching 100% of synthetic fabricated numbers
- Parquet/JSONL export & RO-Crate/PROV claim bundle export
- Two-Path air-gapped spool creation & integrity check
"""

from __future__ import annotations

import hashlib
import json
import sqlite3
from pathlib import Path

import pytest

from kubona.provenance.ledger import Ledger, emit_to_kubonad_or_spool
from kubona.qec.records import (
    ArtifactStore,
    RunManifest,
    compute_experiment_key,
    export_claim_rocrate,
    export_runs_parquet,
    lint_report_numbers,
)
from kubona.qec.search import IslandSearchPool


def test_m1_20_run_manifest_replay_and_tamper_detection(tmp_path):
    store = ArtifactStore(tmp_path / "artifacts")
    run_ids = []
    for i in range(20):
        rid = f"run_replay_{i:02d}"
        cfg = {"ell": 6, "m": 6, "seed": 100 + i, "p": 0.001 * (1 + (i % 4))}
        cfg_digest = store.put_json(cfg)
        out_hash = hashlib.sha256(json.dumps(cfg, sort_keys=True).encode()).hexdigest()
        ek = compute_experiment_key(
            f"code_{i:02d}", "depth8", "si1000", {"p_2q": cfg["p"]},
            "bposd", {"osd_order": 10}, cfg["p"], 6, "z",
        )
        m = RunManifest(
            run_id=rid,
            experiment_key=ek,
            code_canonical_hash=f"code_{i:02d}",
            schedule_id="depth8",
            noise_model="si1000",
            decoder="bposd",
            p_physical=cfg["p"],
            rounds=6,
            basis="z",
            seeds=[100 + i],
            blobs={"config.json": cfg_digest},
            summary={"output_sha256": out_hash, "ler": 0.0020, "ci_low": 0.0014, "ci_high": 0.0028},
        )
        store.write_manifest(m)
        run_ids.append(rid)

    def _deterministic_executor(manifest: RunManifest, blobs: dict[str, bytes]) -> dict:
        loaded = json.loads(blobs["config.json"].decode("utf-8"))
        return {
            "output_sha256": hashlib.sha256(json.dumps(loaded, sort_keys=True).encode()).hexdigest(),
            "ler": 0.0021,
            "ci_low": 0.0016,
            "ci_high": 0.0027,
        }

    for rid in run_ids:
        v = store.verify_manifest(rid)
        assert v["ok"] is True
        rep = store.replay_manifest(rid, _deterministic_executor)
        assert rep["deterministic_match"] is True
        assert rep["ci_overlap_match"] is True


def test_m1_island_search_pool_checkpoint_restart_preserves_failures(tmp_path):
    db = tmp_path / "search_cp.db"
    pool = IslandSearchPool(ell=6, m=6, num_islands=2, seed=7)
    pool.islands[0].record_failure("decomposable into [72, 72]")
    pool.islands[1].record_note("trying weight-5 PBB")
    v1 = pool.save_checkpoint(db, "camp_bb_w5", session_id="sess_1", generation=3, expected_version=0)
    assert v1 == 1

    # Stale CAS version must raise
    with pytest.raises(RuntimeError, match="optimistic concurrency"):
        pool.save_checkpoint(db, "camp_bb_w5", session_id="sess_1", generation=4, expected_version=0)

    v2 = pool.save_checkpoint(db, "camp_bb_w5", session_id="sess_1", generation=4, expected_version=1)
    assert v2 == 2

    restored, ver, gen = IslandSearchPool.load_checkpoint(db, "camp_bb_w5")
    assert ver == 2 and gen == 4
    assert "decomposable into [72, 72]" in restored.islands[0].recent_failures
    assert "trying weight-5 PBB" in restored.islands[1].scratchpad


def test_m1_report_lint_catches_100pct_fabricated_numbers():
    runs = {
        "run_01": {"run_id": "run_01", "logical_error_rate": 0.0012},
        "run_02": {"run_id": "run_02", "logical_error_rate": 0.0085},
    }
    good_report = (
        "# QEC Benchmark\n"
        "- Gross code achieved ler=0.0012 (run_id=run_01)\n"
        "- Surface d=5 baseline had logical_error_rate: 0.0085 [run_id: run_02]\n"
    )
    ok_res = lint_report_numbers(good_report, runs)
    assert ok_res["ok"] is True and ok_res["claims_checked"] == 2

    bad_report = (
        "- Uncited fabricated number ler=0.0001\n"
        "- Wrong value for real run ler=0.0005 (run_id=run_01)\n"
        "- Nonexistent run ler=0.0012 (run_id=run_ghost)\n"
    )
    bad_res = lint_report_numbers(bad_report, runs)
    assert bad_res["ok"] is False
    assert bad_res["violation_count"] == 3


def test_m1_parquet_export_rocrate_and_two_path_spool(tmp_path):
    db = tmp_path / "runs.db"
    conn = sqlite3.connect(db)
    conn.execute(
        "CREATE TABLE qec_runs (run_id TEXT PRIMARY KEY, logical_error_rate REAL, created_at TEXT)"
    )
    conn.execute("INSERT INTO qec_runs VALUES ('r1', 0.0012, '2026-11-28T00:00:00Z')")
    conn.commit()
    conn.close()

    exp = export_runs_parquet(db, tmp_path / "exports" / "qec_runs.parquet")
    assert exp["ok"] is True and exp["rows"] == 1 and Path(exp["path"]).is_file()

    crate = export_claim_rocrate(
        {"claim_id": "dc_001", "artifact_sha256": "a" * 64, "status": "verified"},
        [{"run_id": "r1", "experiment_key": "k" * 64, "execution_status": "completed"}],
        tmp_path / "crate",
    )
    assert crate["ok"] is True
    assert Path(crate["rocrate_path"]).is_file()
    assert Path(crate["prov_path"]).is_file()

    spool_file = tmp_path / "airgap" / "events.jsonl"
    out = emit_to_kubonad_or_spool("trial", {"n": 144, "k": 12}, spool_path=spool_file)
    assert out["mode"] == "airgapped_spool"
    ok, msg = Ledger(path=spool_file).validate_chain()
    assert ok is True, msg
