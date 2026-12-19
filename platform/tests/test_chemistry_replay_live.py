"""C0.8/C0.11 live manifest replay + artifact GC/namespace tests."""

from __future__ import annotations

import os
import time

import pytest

from kubona.chemistry import (
    ArtifactError,
    ArtifactStore,
    ReplayError,
    replay_result_from_manifest,
    run_active_space_selection,
    run_classical_challenger,
)


def _h2_problem():
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
    }


def test_manifest_replay_verifies_active_space_result_and_rejects_tamper(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    recorded = run_active_space_selection({**_h2_problem(), "ncas": 2, "nelecas": 2})
    assert recorded["success"] is True, recorded
    summary = replay_result_from_manifest(recorded)
    assert summary["ok"] is True
    assert summary["kind"] == "chemistry_active_space"
    assert summary["problem_hash"] == recorded["problem_hash"]
    assert summary["numeric_core_match"] is True
    # Tampered scientific value must refuse as replay_mismatch.
    bad = dict(recorded, recommended={**recorded["recommended"], "selection_method": "forged"})
    with pytest.raises(ReplayError) as ei:
        replay_result_from_manifest(bad)
    assert ei.value.code == "replay_mismatch"
    # Missing manifest refuses before execution.
    with pytest.raises(ReplayError) as ei:
        replay_result_from_manifest({"kind": "chemistry_active_space"})
    assert ei.value.code == "artifact_missing"
    # Unsupported result kind refuses explicitly instead of guessing a runner.
    with pytest.raises(ReplayError) as ei:
        replay_result_from_manifest({**recorded, "kind": "chemistry_unknown"})
    assert ei.value.code == "unsupported_method"
    # Corrupt artifact evidence refuses.
    sha = next(e["sha256"] for e in recorded["artifact_manifest"] if e["kind"] == "problem")
    p = tmp_path / "artifacts" / sha[:2] / sha
    p.write_bytes(b'{"tampered":true}')
    with pytest.raises(ReplayError) as ei:
        replay_result_from_manifest(recorded)
    assert ei.value.code == "artifact_corrupt"


def test_manifest_replay_replays_classical_challenger(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    recorded = run_classical_challenger({**_h2_problem(), "methods": ["rhf", "mp2"]})
    assert recorded["success"] is True, recorded
    summary = replay_result_from_manifest(recorded)
    assert summary["ok"] is True and summary["kind"] == "classical_challenger"
    assert summary["replayed_energy"] == pytest.approx(recorded["primary_energy_hartree"], abs=1e-9)


def test_artifact_gc_and_tenant_namespace_are_bounded_and_fail_closed(tmp_path):
    base = tmp_path / "base"
    store = ArtifactStore(base)
    keep = store.put_json({"kind": "keep"}, kind="problem")
    old = store.put_json({"kind": "old"}, kind="payload")
    recent = store.put_json({"kind": "recent"}, kind="payload")
    # Age the old blob(s) via mtime; leave recent fresh.
    for item, age in ((keep, 3600), (old, 3600)):
        p = base / item["sha256"][:2] / item["sha256"]
        os.utime(p, (time.time() - age, time.time() - age))
    dry = store.collect_garbage([keep["sha256"]], dry_run=True, max_age_seconds=60)
    assert dry["ok"] is True and dry["dry_run"] is True
    assert [c["sha256"] for c in dry["candidates"]] == [old["sha256"]]
    assert (base / old["sha256"][:2] / old["sha256"]).exists()
    deleted = store.collect_garbage([keep["sha256"]], dry_run=False, max_age_seconds=60)
    assert deleted["deleted_count"] == 1 and deleted["deleted"][0]["sha256"] == old["sha256"]
    assert not (base / old["sha256"][:2] / old["sha256"]).exists()
    # Referenced + recent blobs are preserved.
    assert (base / keep["sha256"][:2] / keep["sha256"]).exists()
    assert (base / recent["sha256"][:2] / recent["sha256"]).exists()
    # Bounded max_delete_bytes skips candidates without partial corruption.
    many = [store.put_json({"i": i}, kind="payload") for i in range(3)]
    for item in many:
        p = base / item["sha256"][:2] / item["sha256"]
        os.utime(p, (time.time() - 3600, time.time() - 3600))
    bounded = store.collect_garbage([keep["sha256"]], dry_run=False, max_age_seconds=60,
                                     max_delete_bytes=many[0]["size_bytes"])
    assert bounded["deleted_count"] <= 1
    # Refuse ambiguous / invalid reference lists instead of deleting everything.
    with pytest.raises(ArtifactError):
        store.collect_garbage(None)  # type: ignore[arg-type]
    with pytest.raises(ArtifactError):
        store.collect_garbage(["not-a-digest"])
    with pytest.raises(ArtifactError):
        store.collect_garbage([], max_age_seconds=-1)
    # Tenant namespace isolates roots and refuses traversal.
    t1 = ArtifactStore(base, tenant_id="lab-a")
    t2 = ArtifactStore(base, tenant_id="lab-b")
    assert t1.root != t2.root and t1.root.parent == (base / "tenants").resolve()
    item = t1.put_json({"tenant": "a"}, kind="problem")
    assert t1.get_json(item["sha256"]) == {"tenant": "a"}
    with pytest.raises(ArtifactError):
        t2.get_bytes(item["sha256"])
    for bad in ("../escape", "a/b", "", "x" * 65, ".."):
        with pytest.raises(ArtifactError):
            ArtifactStore(base, tenant_id=bad)
