"""Offline tests for Wave 6: Lacuna Sidecar Policy/Cache/Reranker, MCP Literature Server,
Experiment Atoms, and Kubona's Own Althea-Inspired Alien Sampler (ATM-01..ATM-07).
"""

from __future__ import annotations

import json
import sys
from pathlib import Path
from types import SimpleNamespace

import pytest

BRIDGE_DIR = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE_DIR) not in sys.path:
    sys.path.insert(0, str(BRIDGE_DIR))

from kubona.literature import (  # noqa: E402
    CircuitBreaker,
    LacunaCache,
    LacunaDisabledError,
    LacunaSidecarClient,
    is_lacuna_enabled,
    quantum_domain_rerank,
    redact_query,
)
from kubona.sampler import (  # noqa: E402
    TenantIsolationError,
    compare_sampler_vs_baseline,
    evaluate_temporal_holdout,
    extract_experiment_atoms,
    sample_alien_hypotheses,
    vendi_score,
)


SAMPLE_RECORDS = [
    {"id": "r1", "tenant_id": "lab-alpha", "source_kind": "qec_run", "code_family": "bb_72_12_6", "decoder": "bposd", "noise_model": "si1000", "backend": "stim", "status": "completed"},
    {"id": "r2", "tenant_id": "lab-alpha", "source_kind": "qec_run", "code_family": "weight5_bb", "decoder": "bposd", "noise_model": "si1000", "backend": "stim", "status": "completed"},
    {"id": "r3", "tenant_id": "lab-alpha", "source_kind": "qec_run", "code_family": "surface_d3", "decoder": "mwpm", "noise_model": "si1000", "backend": "stim", "status": "completed"},
    {"id": "r4", "tenant_id": "lab-alpha", "source_kind": "qec_run", "code_family": "weight5_bb", "decoder": "coset_ensemble", "noise_model": "depolarizing", "backend": "stim", "status": "completed"},
    {"id": "r5", "tenant_id": "lab-alpha", "source_kind": "vqe_run", "molecule": "H2", "ansatz": "givens_1cz", "mitigation": "isa_rz_cdr", "backend": "qiskit_aer", "status": "completed"},
    {"id": "r6", "tenant_id": "lab-alpha", "source_kind": "vqe_run", "molecule": "H2", "ansatz": "hea", "mitigation": "zne", "backend": "ibm_fez", "status": "failed", "failure_mode": "non_increasing_zne_axis", "reason": "idle_slot_leakage caused bias"},
    {"id": "r7", "tenant_id": "lab-alpha", "source_kind": "vqe_run", "molecule": "LiH", "ansatz": "lucj", "mitigation": "vd_m3", "backend": "qiskit_aer", "status": "completed"},
    {"id": "r8", "tenant_id": "lab-alpha", "source_kind": "claim", "statement": "McWeeny 1-RDM purification stabilizes LiH givens_1cz on qiskit_aer", "verdict": "verified"},
    {"id": "r9", "tenant_id": "lab-alpha", "source_kind": "claim", "statement": "CSS orthogonality theorem_family verified for weight5_bb", "theorem_family": "css_orthogonality", "verdict": "verified"},
]


def test_lacuna_default_off_and_airgap_override(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    monkeypatch.delenv("KUBONA_LACUNA_ENABLED", raising=False)
    monkeypatch.delenv("KUBONA_AIR_GAPPED", raising=False)
    assert is_lacuna_enabled() is False

    client = LacunaSidecarClient(cache=LacunaCache(tmp_path / "cache.db"))
    with pytest.raises(LacunaDisabledError):
        client.search_lacuna("bivariate bicycle qec")

    # Even with explicit opt-in, air-gap forces off.
    monkeypatch.setenv("KUBONA_LACUNA_ENABLED", "1")
    monkeypatch.setenv("KUBONA_AIR_GAPPED", "1")
    assert is_lacuna_enabled() is False


def test_lacuna_redaction_cache_reranker_and_breaker(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    monkeypatch.setenv("KUBONA_LACUNA_ENABLED", "1")
    monkeypatch.setenv("KUBONA_AIR_GAPPED", "0")

    redacted = redact_query("search for user@lab.edu token sk-secret123456789 sess_abc12345 /Users/mck/secret.txt qec bposd")
    assert "user@lab.edu" not in redacted
    assert "sk-secret123456789" not in redacted
    assert "sess_abc12345" not in redacted
    assert "/Users/mck" not in redacted
    assert "qec bposd" in redacted

    calls: list[tuple[str, dict]] = []

    def fake_transport(tool: str, args: dict):
        calls.append((tool, args))
        return [
            {"title": "Clinical trial oncology study on tumor biomarkers", "score": 0.9},
            {"title": "Bivariate bicycle quantum LDPC stabilizer code with BP-OSD decoder", "score": 0.6},
        ]

    cache = LacunaCache(tmp_path / "lit.db")
    client = LacunaSidecarClient(cache=cache, transport=fake_transport)
    first = client.search_lacuna("bivariate bicycle decoder")
    assert first["ok"] is True and first["cached"] is False
    assert "Bivariate bicycle" in first["data"][0]["title"]
    assert len(calls) == 1

    # Second call hits SQLite TTL cache (zero upstream calls).
    second = client.search_lacuna("bivariate bicycle decoder")
    assert second["cached"] is True
    assert len(calls) == 1

    # Circuit breaker opens after 3 failures.
    br = CircuitBreaker(threshold=3, reset_seconds=60.0)
    for _ in range(3):
        br.record_failure()
    assert br.allow() is False

    reranked = quantum_domain_rerank(
        [{"title": "Ecommerce recommender system"}, {"title": "VQE Givens ansatz with error mitigation"}],
        query="vqe ansatz",
    )
    assert "VQE" in reranked[0]["title"]


def test_experiment_atoms_tenant_isolation_and_negatives() -> None:
    atoms, docs = extract_experiment_atoms(SAMPLE_RECORDS, tenant_id="lab-alpha")
    assert len(atoms) >= 12
    assert any(a.is_negative for a in atoms), "failed job atoms must be retained"
    assert any(d.is_negative for d in docs), "negative episodes must be retained"

    mixed = list(SAMPLE_RECORDS) + [{"id": "evil", "tenant_id": "lab-beta", "molecule": "H2"}]
    with pytest.raises(TenantIsolationError):
        extract_experiment_atoms(mixed, tenant_id="lab-alpha")


def test_alien_sampler_vendi_holdout_and_bridge_rpc() -> None:
    out = sample_alien_hypotheses(SAMPLE_RECORDS, tenant_id="lab-alpha", k=5, beta=1.5, budget_usd=0.0)
    assert out["atom_count"] >= 12
    assert len(out["proposals"]) == 5
    assert out["vendi_diversity"] > 1.5
    for p in out["proposals"]:
        assert p["source"] == "alien"
        assert p["dual_use_status"] == "clear"
        assert p["spec_patch"] and p["falsifier"]
        assert 0.0 <= p["coherence"] <= 1.0
        assert 0.0 <= p["cognitive_availability"] <= 1.0
        assert 0.0 <= p["execution_availability"] <= 1.0

    # Vendi diversity sanity: identical sets -> 1.0, disjoint -> N
    assert vendi_score([{"a", "b"}, {"a", "b"}]) == pytest.approx(1.0, abs=1e-3)
    assert vendi_score([{"a"}, {"b"}, {"c"}]) == pytest.approx(3.0, abs=1e-3)

    holdout = evaluate_temporal_holdout(SAMPLE_RECORDS, tenant_id="lab-alpha", split_ratio=0.7, k=5)
    assert holdout["proposals_evaluated"] > 0

    cmp = compare_sampler_vs_baseline(SAMPLE_RECORDS, tenant_id="lab-alpha", k=5)
    assert cmp["alien_vendi"] > 1.0

    # End-to-end bridge pra_worker alien_sampler dispatch
    import server  # noqa: E402
    svc = server.QuantumBridgeServicer()
    req = SimpleNamespace(
        spec_json=json.dumps({
            "kind": "pra_worker",
            "worker_kind": "alien_sampler",
            "payload": {"tenant_id": "lab-alpha", "records": SAMPLE_RECORDS, "k": 4, "beta": 1.5},
        }),
        session_id="",
    )
    resp = svc.RunExperiment(req, None)
    assert resp.ok, resp.error_message
    body = json.loads(resp.result_json)
    assert len(body["proposals"]) == 4 and body["vendi_diversity"] > 1.2
