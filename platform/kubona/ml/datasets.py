"""Tenant-scoped, secret-redacted, content-addressed Dataset Builder (R2).

Enforces three Kubona ML invariants:
  1. Strict per-tenant isolation (Q-81): mixing tenant_id raises ValueError.
  2. Secret/PII redaction before serialization or hashing.
  3. Temporal train/val/test splitting (chronological order preserved — never
     leaking future experiments into training folds).
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import json
from dataclasses import dataclass, field
from datetime import datetime, timezone
from typing import Any

from kubona.literature.lacuna import redact_query


@dataclass(frozen=True)
class DatasetSplit:
    train: list[dict[str, Any]]
    val: list[dict[str, Any]]
    test: list[dict[str, Any]]


@dataclass(frozen=True)
class DatasetManifest:
    dataset_id: str
    tenant_id: str
    task: str
    schema_version: int
    record_count: int
    train_count: int
    val_count: int
    test_count: int
    content_sha256: str
    feature_names: tuple[str, ...]
    created_at: str
    split: DatasetSplit = field(repr=False)

    def to_metadata(self) -> dict[str, Any]:
        return {
            "dataset_id": self.dataset_id,
            "tenant_id": self.tenant_id,
            "task": self.task,
            "schema_version": self.schema_version,
            "record_count": self.record_count,
            "train_count": self.train_count,
            "val_count": self.val_count,
            "test_count": self.test_count,
            "content_sha256": self.content_sha256,
            "feature_names": list(self.feature_names),
            "created_at": self.created_at,
        }


FEATURE_NAMES: tuple[str, ...] = (
    "n_qubits",
    "depth",
    "shots_log10",
    "physical_error",
    "budget_usd",
    "is_hardware",
    "is_qec",
    "has_mitigation",
)


def _extract_feature_row(rec: dict[str, Any], task: str) -> dict[str, Any]:
    import math

    n_qubits = float(rec.get("n_qubits") or rec.get("n") or 2.0)
    depth = float(rec.get("depth") or rec.get("rounds") or 4.0)
    shots = max(1.0, float(rec.get("shots") or 1024.0))
    phys_err = float(rec.get("physical_error") or rec.get("physical_error_rate") or 0.003)
    budget = float(rec.get("budget_usd") or rec.get("estimated_cost_usd") or 0.0)
    backend = str(rec.get("backend") or "").lower()
    kind = str(rec.get("kind") or rec.get("job_type") or rec.get("source_kind") or "").lower()
    mit = str(rec.get("mitigation") or "").strip().lower()

    is_hw = 1.0 if (rec.get("hardware") is True or backend.startswith("ibm_")) else 0.0
    is_qec = 1.0 if ("qec" in kind or bool(rec.get("code_family"))) else 0.0
    has_mit = 1.0 if (mit and mit not in ("none", "raw")) else 0.0

    status = str(rec.get("status") or rec.get("verdict") or "").strip().lower()
    if task == "failure_probability":
        label = 1 if status in ("failed", "blocked", "aborted", "contested", "falsified") or rec.get("failed") is True else 0
    elif task == "high_cost_risk":
        label = 1 if (budget >= 5.0 or is_hw > 0.5) else 0
    else:
        label = 1 if status in ("completed", "verified", "reproduced") else 0

    return {
        "record_id": redact_query(str(rec.get("id") or rec.get("job_id") or "")),
        "features": [
            round(n_qubits / 32.0, 6),
            round(min(depth, 200.0) / 50.0, 6),
            round(math.log10(shots) / 5.0, 6),
            round(min(phys_err, 0.2) * 100.0, 6),
            round(min(budget, 100.0) / 20.0, 6),
            is_hw,
            is_qec,
            has_mit,
        ],
        "label": int(label),
    }


def build_experiment_dataset(
    records: list[dict[str, Any]],
    *,
    tenant_id: str,
    task: str = "failure_probability",
    train_ratio: float = 0.65,
    val_ratio: float = 0.15,
) -> DatasetManifest:
    """Build a temporally split, content-addressed, tenant-isolated dataset."""
    tid = str(tenant_id or "").strip()
    if not tid:
        raise ValueError("tenant_id is required")
    if len(records) < 4:
        raise ValueError("need at least 4 records to construct temporal train/val/test splits")

    rows: list[dict[str, Any]] = []
    for rec in records:
        rt = str(rec.get("tenant_id") or tid).strip()
        if rt != tid:
            raise ValueError(f"cross-tenant dataset leak refused: expected {tid!r}, got {rt!r}")
        rows.append(_extract_feature_row(rec, task))

    n = len(rows)
    n_train = max(2, int(n * train_ratio))
    n_val = max(1, int(n * val_ratio))
    if n_train + n_val >= n:
        n_train = max(2, n - 2)
        n_val = 1
    train = rows[:n_train]
    val = rows[n_train : n_train + n_val]
    test = rows[n_train + n_val :]

    canon = json.dumps(
        {"tenant_id": tid, "task": task, "features": FEATURE_NAMES, "rows": rows},
        sort_keys=True,
        separators=(",", ":"),
    ).encode("utf-8")
    digest = hash_sha256_hex(canon)

    return DatasetManifest(
        dataset_id=f"ds_{digest[:12]}",
        tenant_id=tid,
        task=task,
        schema_version=1,
        record_count=n,
        train_count=len(train),
        val_count=len(val),
        test_count=len(test),
        content_sha256=digest,
        feature_names=FEATURE_NAMES,
        created_at=datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        split=DatasetSplit(train=train, val=val, test=test),
    )
