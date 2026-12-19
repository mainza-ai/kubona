"""C0.8 deterministic chemistry replay harness (stored artifacts -> re-run -> compare)."""

from __future__ import annotations

import sys
from pathlib import Path

import pytest

BRIDGE = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE) not in sys.path:
    sys.path.insert(0, str(BRIDGE))

from kubona.chemistry import (
    ArtifactError,
    ArtifactStore,
    ReplayError,
    assert_replay_matches,
    load_problem_from_manifest,
    replay_from_manifest,
)


def _run_h2(problem: dict):
    from experiments import run_vqe

    system = problem["system"]
    assert system["geometry"]["format"] == "named"
    molecule = system["geometry"]["data"]
    return run_vqe(
        molecule=molecule,
        bond_distance=float(system["geometry"]["bond_distance_angstrom"]),
        layers=1,
        shots=256,
        seed=7,
        max_iterations=8,
    )


def test_h2_vqe_provenance_and_replay_are_deterministic(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    first = _run_h2({
        "system": {"geometry": {"format": "named", "data": "H2", "bond_distance_angstrom": 0.7414}},
    })
    second = _run_h2({
        "system": {"geometry": {"format": "named", "data": "H2", "bond_distance_angstrom": 0.7414}},
    })
    assert first["success"] is True, first
    assert second["success"] is True, second
    for key in (
        "provenance_schema", "problem_hash", "environment_hash",
        "artifact_manifest_hash", "artifact_manifest", "units",
        "deterministic_result_sha256",
    ):
        assert key in first, key
    assert first["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert first["problem_hash"] == second["problem_hash"]
    assert first["deterministic_result_sha256"] == second["deterministic_result_sha256"]
    assert first["energy"] == second["energy"]
    assert first["theta"] == second["theta"]

    store = ArtifactStore(tmp_path / "artifacts")
    store.verify_manifest(first["artifact_manifest"])
    problem = load_problem_from_manifest(store, first["artifact_manifest"])
    assert problem["system"]["geometry"]["data"] == "H2"
    replay = replay_from_manifest(first, _run_h2, store=store)
    assert replay["ok"] is True
    assert replay["exact_deterministic_hash_match"] is True

    # Tampered artifact must refuse before running.
    sha = next(e["sha256"] for e in first["artifact_manifest"] if e["kind"] == "problem")
    p = tmp_path / "artifacts" / sha[:2] / sha
    p.write_bytes(b'{"tampered":true}')
    with pytest.raises(ReplayError) as ei:
        load_problem_from_manifest(store, first["artifact_manifest"])
    assert ei.value.code == "artifact_corrupt"


def test_replay_mismatch_is_refused():
    recorded = {
        "kind": "vqe", "energy": -1.0, "problem_hash": "a" * 64,
        "active_space_policy_hash": "b" * 64,
        "deterministic_result_sha256": "c" * 64,
    }
    same = dict(recorded)
    out = assert_replay_matches(recorded, same)
    assert out["exact_deterministic_hash_match"] is True
    changed = dict(recorded, energy=-1.1)
    with pytest.raises(ReplayError) as ei:
        assert_replay_matches(recorded, changed)
    assert ei.value.code == "replay_mismatch"
    changed_problem = dict(recorded, problem_hash="d" * 64)
    with pytest.raises(ReplayError):
        assert_replay_matches(recorded, changed_problem)
