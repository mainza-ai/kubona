"""Regression tests for Wave 2 Frontier & McWeeny RDM bridge wiring (AUD-02, AUD-07)."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from types import SimpleNamespace

BRIDGE_DIR = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE_DIR) not in sys.path:
    sys.path.insert(0, str(BRIDGE_DIR))

import server  # noqa: E402
from kubona.mitigation.power_gate import advise_mitigation  # noqa: E402


def _call_pra(worker_kind: str, payload: dict) -> dict:
    svc = server.QuantumBridgeServicer()
    req = SimpleNamespace(
        spec_json=json.dumps({"kind": "pra_worker", "worker_kind": worker_kind, "payload": payload}),
        session_id="",
    )
    resp = svc.RunExperiment(req, None)
    assert resp.ok, f"{worker_kind} failed: {resp.error_message}"
    return json.loads(resp.result_json)


def test_pra_worker_frontier_and_mcweeny_kinds() -> None:
    blame = _call_pra("mission_blame", {"reason": "request timed out after 30s"})
    assert blame["layer"] == "execution_fault" and blame["action"] == "retry_with_backoff"
    assert blame["should_mutate_code"] is False and blame["should_retry_identical"] is True

    cp = _call_pra(
        "circuit_prover",
        {
            "informal": "For all x in Real, x <= x",
            "lean_source": "theorem refl_real (x : Real) : forall _ : Unit, x <= x := by intro _; exact le_rfl",
        },
    )
    assert cp["pass_audit"] is True

    coset = _call_pra("coset_ensemble", {"distance": 3, "rounds": 2, "shots": 64, "physical_error": 0.003, "seed": 7})
    assert coset["success"] is True

    rdm1 = _call_pra("mcweeny_purify", {"mode": "1rdm", "rdm1": [[0.95, 0.05], [0.05, 0.05]], "n_electrons": 1})
    assert rdm1["mode"] == "1rdm" and len(rdm1["purified"]) == 2

    adj = [[0, 1, 0, 0], [1, 0, 1, 0], [0, 1, 0, 1], [0, 0, 1, 0]]
    train = [
        {"node_features": [[i + 1, 1, 0.01, 0.02]] * 4, "adjacency": adj, "noisy_expectation": 0.1 * i, "ideal_expectation": 0.12 * i}
        for i in range(1, 6)
    ]
    cut = _call_pra(
        "cut_gnn_qem",
        {
            "train_samples": train,
            "eval_samples": [{"node_features": [[2, 1, 0.01, 0.02]] * 4, "adjacency": adj, "noisy_expectation": 0.25}],
        },
    )
    assert len(cut["predictions"]) == 1


def test_power_gate_recommends_cut_gnn_and_mcweeny() -> None:
    r_cut = advise_mitigation(problem_kind="chemistry", n_qubits=8, circuit_cut_fragments=2)
    assert r_cut["recommended_mitigation"] == "CUT_GNN"

    r_rdm = advise_mitigation(problem_kind="chemistry", n_qubits=4, purify_rdm=True)
    assert r_rdm["recommended_mitigation"] == "MCWEENY"
