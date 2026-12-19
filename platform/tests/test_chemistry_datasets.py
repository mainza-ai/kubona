"""C4.0 dataset licence/local-data governance register tests."""

from __future__ import annotations

import copy
import json

import pytest

from kubona.chemistry import (
    DatasetRegisterError,
    approved_entries,
    assert_local_dataset_allowed,
    load_register,
    validate_register,
)


def test_register_catalogues_external_datasets_unapproved_and_repo_smoke_approved():
    doc = load_register()
    entries = {e["id"]: e for e in doc["entries"]}
    assert {"qm9", "tmqm", "omol25", "kubona_tier0_smoke"} <= set(entries)
    for did in ("qm9", "tmqm", "omol25"):
        assert entries[did]["license_approved"] is False
        assert entries[did]["local_retention"] == "not_downloaded"
        assert entries[did]["local_path"] is None
        assert entries[did]["access"] == "external_url_only_default_off"
    approved = approved_entries()
    assert all(e["license_approved"] is True for e in approved)
    assert any(e["id"] == "kubona_tier0_smoke" for e in approved)
    smoke = assert_local_dataset_allowed("kubona_tier0_smoke")
    assert smoke["local_path"] == "benchmarks/chemistry/registry.json"


def test_register_refuses_unapproved_access_and_invalid_licence_claims(tmp_path):
    with pytest.raises(DatasetRegisterError) as ei:
        assert_local_dataset_allowed("qm9")
    assert "not licence-approved" in str(ei.value)
    with pytest.raises(DatasetRegisterError):
        assert_local_dataset_allowed("unknown_dataset")
    doc = load_register()
    bad = copy.deepcopy(doc)
    # Approving an entry with the placeholder licence must refuse.
    bad["entries"][0]["license_approved"] = True
    with pytest.raises(DatasetRegisterError):
        validate_register(bad)
    # Unapproved dataset pointing at a local path with non-local access refuses.
    bad2 = copy.deepcopy(doc)
    bad2["entries"][0]["local_path"] = "/tmp/qm9.xyz"
    bad2["entries"][0]["local_retention"] = "retained"
    with pytest.raises(DatasetRegisterError):
        validate_register(bad2)
    # Approved entry with missing local file refuses.
    bad3 = copy.deepcopy(doc)
    bad3["entries"].append({
        "id": "fabricated", "source_url": "https://example.invalid/x", "citation": "x",
        "attribution": "x", "license": "MIT", "license_approved": True,
        "local_retention": "retained", "local_path": str(tmp_path / "missing.xyz"),
        "content_sha256": None, "access": "local_repo", "status": "adopted",
    })
    with pytest.raises(DatasetRegisterError):
        validate_register(bad3)
