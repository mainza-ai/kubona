"""Dataset/licence/local-data governance register (C4.0).

No external chemistry dataset is downloaded or ingested by this module. The
register is the policy gate: an external dataset must be explicitly approved
with a verified licence and (once present) a content SHA-256 before local use.
"""

from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
from typing import Any


class DatasetRegisterError(ValueError):
    pass


def _default_register_path() -> Path:
    repo_root = Path(__file__).resolve().parents[3]
    return repo_root / "benchmarks" / "chemistry" / "datasets.json"


def load_register(path: str | Path | None = None) -> dict[str, Any]:
    p = Path(path) if path is not None else _default_register_path()
    if not p.exists():
        raise DatasetRegisterError(f"dataset register not found: {p}")
    try:
        doc = json.loads(p.read_text(encoding="utf-8"))
    except Exception as exc:  # noqa: BLE001
        raise DatasetRegisterError(f"dataset register is not valid JSON: {exc}") from exc
    validate_register(doc)
    return doc


def validate_register(doc: Any) -> dict[str, Any]:
    if not isinstance(doc, dict):
        raise DatasetRegisterError("dataset register must be an object")
    if doc.get("schema") != "kubona.chemistry.dataset-register/v1":
        raise DatasetRegisterError("unsupported dataset register schema")
    entries = doc.get("entries")
    if not isinstance(entries, list) or not entries:
        raise DatasetRegisterError("dataset register requires a non-empty entries list")
    seen = set()
    repo_root = Path(__file__).resolve().parents[3]
    for i, e in enumerate(entries):
        if not isinstance(e, dict):
            raise DatasetRegisterError(f"entry {i} must be an object")
        did = str(e.get("id") or "").strip()
        if not did or did in seen:
            raise DatasetRegisterError(f"entry {i} missing or duplicate id {did!r}")
        seen.add(did)
        for key in ("source_url", "citation", "attribution", "license", "local_retention", "access", "status"):
            if not isinstance(e.get(key), str) or not e[key].strip():
                raise DatasetRegisterError(f"entry {did}: missing {key}")
        if not isinstance(e.get("license_approved"), bool):
            raise DatasetRegisterError(f"entry {did}: license_approved must be boolean")
        if e["license_approved"]:
            if e["license"].startswith("requires-"):
                raise DatasetRegisterError(f"entry {did}: approved entry cannot carry unverified licence placeholder")
            if e.get("local_path"):
                local = Path(e["local_path"])
                full = local if local.is_absolute() else repo_root / local
                if not full.exists():
                    raise DatasetRegisterError(f"entry {did}: approved local_path {e['local_path']!r} does not exist")
                digest = hashlib.sha256(full.read_bytes()).hexdigest()
                if e.get("content_sha256") and e["content_sha256"] != digest:
                    raise DatasetRegisterError(f"entry {did}: content_sha256 does not match local file")
        else:
            if e.get("local_path") is not None and e.get("local_retention") != "not_downloaded":
                if e.get("access") != "local_repo":
                    raise DatasetRegisterError(f"entry {did}: unapproved dataset must not reference a local path")
    return doc


def approved_entries(path: str | Path | None = None) -> list[dict[str, Any]]:
    doc = load_register(path)
    return [dict(e) for e in doc["entries"] if e.get("license_approved") is True]


def assert_local_dataset_allowed(dataset_id: str, local_path: str | Path | None = None,
                                 *, register_path: str | Path | None = None) -> dict[str, Any]:
    """Fail closed unless the dataset is operator-licence-approved; verify hash when set."""
    doc = load_register(register_path)
    entry = next((e for e in doc["entries"] if e["id"] == dataset_id), None)
    if entry is None:
        raise DatasetRegisterError(f"dataset {dataset_id!r} not in governance register")
    if entry.get("license_approved") is not True:
        raise DatasetRegisterError(f"dataset {dataset_id!r} is not licence-approved; download/local use refused")
    if local_path is not None:
        if entry.get("local_path") and str(local_path) != str(entry["local_path"]):
            raise DatasetRegisterError(f"dataset {dataset_id!r} local path differs from governed path")
        p = Path(local_path)
        if not p.exists():
            raise DatasetRegisterError(f"dataset file missing: {p}")
        digest = hashlib.sha256(p.read_bytes()).hexdigest()
        if entry.get("content_sha256") and digest != entry["content_sha256"]:
            raise DatasetRegisterError(f"dataset {dataset_id!r} content hash mismatch")
    return dict(entry)


__all__ = [
    "DatasetRegisterError",
    "approved_entries",
    "assert_local_dataset_allowed",
    "load_register",
    "validate_register",
]
