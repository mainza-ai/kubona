"""C4.1 benchmark registry v1 validation + tier-0 execution."""

from __future__ import annotations

import copy

import pytest

from kubona.chemistry import (
    BenchmarkRegistryError,
    load_registry,
    run_registry,
    validate_registry,
)


def test_registry_loads_and_validates_all_entries():
    data = load_registry()
    assert data["schema"] == "kubona.chemistry.benchmark-registry/v1"
    ids = [e["id"] for e in data["entries"]]
    assert len(ids) == len(set(ids))
    assert any(e.get("negative_control") for e in data["entries"])
    assert any(e["tier"] == 0 for e in data["entries"])


def test_registry_validation_refuses_bad_shapes():
    data = load_registry()
    bad = copy.deepcopy(data)
    bad["entries"][0]["reference"] = {}
    with pytest.raises(BenchmarkRegistryError):
        validate_registry(bad)
    dup = copy.deepcopy(data)
    dup["entries"].append(copy.deepcopy(dup["entries"][0]))
    with pytest.raises(BenchmarkRegistryError):
        validate_registry(dup)
    bad_schema = copy.deepcopy(data)
    bad_schema["schema"] = "nope"
    with pytest.raises(BenchmarkRegistryError):
        validate_registry(bad_schema)


def test_tier0_registry_entries_pass_and_negative_controls_refuse(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_registry(tier=0)
    assert res["all_passed"] is True, res
    assert res["selected_count"] == res["passed_count"] >= 4
    by_id = {r["id"]: r for r in res["results"]}
    assert by_id["h2_sto3g_classical"]["passed"] is True
    assert by_id["oh_sto3g_open_shell"]["passed"] is True
    assert by_id["negative_unsupported_basis_refused"]["actual_error_code"] == "unsupported_basis"
    assert by_id["negative_protocol_change_unapproved"]["actual_error_code"] == "protocol_diff_unapproved"
    # Registry artifacts include provenance hashes for the classical entries.
    assert by_id["h2_sto3g_classical"]["provenance_schema"] == "kubona.chemistry.provenance/v1"
