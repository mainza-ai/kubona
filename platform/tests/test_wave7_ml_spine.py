"""Tests for Wave 7: Kubona ML Self-Reliance Spine (R2-R5, ATM-08, ATM-09, WIK-02)."""

from __future__ import annotations

import json
from pathlib import Path

import pytest

from kubona.autoresearch.gqe import GQEHarness, build_gqe_harness
from kubona.mission.controller import ml_step
from kubona.mission.models import Constraints, Mission, SuccessCriteria
from kubona.ml import (
    ModelRegistry,
    PromotionRefusedError,
    build_experiment_dataset,
    train_advisory_predictor,
)
from kubona.research.gnn_mlip import anchor_screen_graphs, screen_graphs


def _sample_ml_records(tenant: str = "lab-ml") -> list[dict]:
    return [
        {"id": "j1", "tenant_id": tenant, "n_qubits": 2, "depth": 4, "shots": 4096, "physical_error": 0.001, "budget_usd": 0.0, "mitigation": "isa_rz_cdr", "status": "completed"},
        {"id": "j2", "tenant_id": tenant, "n_qubits": 12, "depth": 80, "shots": 1024, "physical_error": 0.02, "budget_usd": 12.0, "hardware": True, "backend": "ibm_fez", "status": "failed"},
        {"id": "j3", "tenant_id": tenant, "n_qubits": 4, "depth": 6, "shots": 4096, "physical_error": 0.002, "budget_usd": 0.0, "mitigation": "vd_m3", "status": "completed"},
        {"id": "j4", "tenant_id": tenant, "n_qubits": 16, "depth": 95, "shots": 512, "physical_error": 0.03, "budget_usd": 18.0, "hardware": True, "backend": "ibm_fez", "status": "failed"},
        {"id": "j5", "tenant_id": tenant, "n_qubits": 2, "depth": 5, "shots": 8192, "physical_error": 0.001, "budget_usd": 0.0, "mitigation": "isa_rz_cdr", "status": "completed"},
        {"id": "j6", "tenant_id": tenant, "n_qubits": 14, "depth": 90, "shots": 512, "physical_error": 0.025, "budget_usd": 15.0, "hardware": True, "backend": "ibm_fez", "status": "failed"},
        {"id": "j7", "tenant_id": tenant, "n_qubits": 4, "depth": 8, "shots": 4096, "physical_error": 0.002, "budget_usd": 0.0, "mitigation": "mcweeny_1rdm", "status": "completed"},
        {"id": "j8", "tenant_id": tenant, "n_qubits": 18, "depth": 110, "shots": 256, "physical_error": 0.04, "budget_usd": 20.0, "hardware": True, "backend": "ibm_kingston", "status": "failed"},
        {"id": "j9", "tenant_id": tenant, "n_qubits": 2, "depth": 4, "shots": 4096, "physical_error": 0.001, "budget_usd": 0.0, "mitigation": "isa_rz_cdr", "status": "completed"},
        {"id": "j10", "tenant_id": tenant, "n_qubits": 16, "depth": 100, "shots": 512, "physical_error": 0.035, "budget_usd": 16.0, "hardware": True, "backend": "ibm_fez", "status": "failed"},
    ]


def test_dataset_builder_tenant_isolation_and_registry_rollback(tmp_path: Path) -> None:
    recs = _sample_ml_records("lab-ml")
    ds = build_experiment_dataset(recs, tenant_id="lab-ml", task="failure_probability")
    assert ds.dataset_id.startswith("ds_")
    assert ds.train_count + ds.val_count + ds.test_count == len(recs)

    with pytest.raises(ValueError, match="cross-tenant"):
        build_experiment_dataset(recs + [{"id": "bad", "tenant_id": "lab-other"}], tenant_id="lab-ml")

    model, metrics = train_advisory_predictor(ds)
    assert metrics["advisory_only"] is True
    assert 0.0 <= metrics["brier_score"] <= 1.0

    reg = ModelRegistry(tmp_path / "reg")
    c1 = reg.register(
        task="failure_probability",
        tenant_id="lab-ml",
        dataset_id=ds.dataset_id,
        dataset_sha256=ds.content_sha256,
        weights=model.to_weights_dict(),
        brier_score=0.14,
        ece=0.08,
        accuracy=0.90,
    )
    promoted = reg.promote("failure_probability", c1.model_id)
    assert promoted.promoted is True
    assert reg.active_card("failure_probability").model_id == c1.model_id

    # Poorly calibrated candidate is refused fail-closed.
    bad = reg.register(
        task="failure_probability",
        tenant_id="lab-ml",
        dataset_id=ds.dataset_id,
        dataset_sha256=ds.content_sha256,
        weights={**model.to_weights_dict(), "bias": 9.9},
        brier_score=0.45,
        ece=0.35,
        accuracy=0.50,
    )
    with pytest.raises(PromotionRefusedError):
        reg.promote("failure_probability", bad.model_id)

    # Better candidate promotes and can roll back cleanly to c1.
    c2 = reg.register(
        task="failure_probability",
        tenant_id="lab-ml",
        dataset_id=ds.dataset_id,
        dataset_sha256=ds.content_sha256,
        weights={**model.to_weights_dict(), "bias": 0.01},
        brier_score=0.10,
        ece=0.05,
        accuracy=0.95,
    )
    reg.promote("failure_probability", c2.model_id)
    assert reg.active_card("failure_probability").model_id == c2.model_id
    rolled = reg.rollback("failure_probability")
    assert rolled.model_id == c1.model_id


def test_gnn_mlip_anchored_screening_and_gqe_sequence_proposer() -> None:
    train_g = [
        {"id": "h2_060", "coords": [[0, 0, 0], [0, 0, 0.6]], "charges": [1, 1]},
        {"id": "h2_074", "coords": [[0, 0, 0], [0, 0, 0.74]], "charges": [1, 1]},
        {"id": "h2_100", "coords": [[0, 0, 0], [0, 0, 1.0]], "charges": [1, 1]},
        {"id": "h2_140", "coords": [[0, 0, 0], [0, 0, 1.4]], "charges": [1, 1]},
    ]
    train_e = [-1.116, -1.137, -1.101, -1.015]
    cands = [
        {"id": "h2_075", "coords": [[0, 0, 0], [0, 0, 0.75]], "charges": [1, 1]},
        {"id": "h2_120", "coords": [[0, 0, 0], [0, 0, 1.2]], "charges": [1, 1]},
    ]
    base = screen_graphs(train_g, train_e, cands, top_k=2)
    # I-10: no MACE/Orb adapter is installed, so the honest surrogate label
    # and unanchored flag must remain (never a fake MLIP claim).
    assert base["surrogate"] == "random_feature_kernel"
    assert base["anchored"] is False
    anchored = anchor_screen_graphs(train_g, train_e, cands, reference_energies=[-1.1365, -1.062], top_k=2)
    assert anchored["anchored"] is True
    assert anchored["mae_mha"] is not None
    assert all("reference_energy" in r for r in anchored["ranked"])

    harness = build_gqe_harness()
    assert isinstance(harness, GQEHarness)
    setup = harness.fixed_setup()
    assert setup["proposer"] == "sequence_log_bilinear_v1"
    assert setup["eval_gate_passed"] is True
    seq = harness.propose(["h"])
    assert len(seq) == 2


def test_ml_step_unblocked_with_real_dataset(tmp_path: Path) -> None:
    payload = json.dumps({
        "task": "failure_probability",
        "records": _sample_ml_records("lab-ml"),
        "registry_dir": str(tmp_path / "ml-reg"),
    })
    m = Mission(
        mission_id="mis_ml_01",
        session_id="sess-ml-1",
        objective="Train calibrated advisory failure predictor",
        domain="ml",
        success=SuccessCriteria(kind="metric", value=payload),
        constraints=Constraints(),
    )
    step = ml_step(m, object())  # type: ignore[arg-type]
    assert step.status == "completed"
    assert step.evidence["advisory_only"] is True
    assert step.evidence["model_card"]["model_id"].startswith("mdl_")
    assert step.evidence["dataset"]["dataset_id"].startswith("ds_")
