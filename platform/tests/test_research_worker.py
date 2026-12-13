"""Tests for the Python research worker (PRA-10/16/19/21/23)."""

from __future__ import annotations

import json

import httpx
import numpy as np
import pytest

from kubona.research.barren_plateau import gradient_variance
from kubona.research.lacuna import LacunaClient, LacunaRefused
from kubona.research.mlip import screen_candidates
from kubona.research.symbolic_regression import discover_law


def test_symbolic_regression_recovers_quadratic():
    x = np.linspace(-2, 2, 40)
    y = 2 * x + 3 * x**2
    out = discover_law(x, y, max_terms=3)
    assert out["status"] == "candidate"
    assert out["improved_over_mean"] is True
    assert out["holdout_rmse"] < 0.05
    assert "x1^2" in out["terms"]


def test_barren_plateau_is_finite_and_deterministic():
    a = gradient_variance(3, 2, samples=12, seed=7)
    b = gradient_variance(3, 2, samples=12, seed=7)
    assert a == b
    assert np.isfinite(a["gradient_variance"])
    assert a["gradient_variance"] >= 0
    assert a["measured"] is True and a["hardware"] is False


def test_mlip_screens_with_uncertainty_and_no_claim():
    rng = np.random.default_rng(7)
    train = rng.normal(size=(12, 4))
    energies = (train**2).sum(axis=1)
    cand = rng.normal(size=(5, 4))
    out = screen_candidates(train, energies, cand, top_k=3)
    assert len(out["ranked"]) == 3
    assert out["anchored"] is False
    assert "surrogate" in out["claim"]
    assert all(r["uncertainty"] >= 0 for r in out["ranked"])


def test_qec_lab_measures_surface_code():
    pytest.importorskip("stim")
    pytest.importorskip("pymatching")
    from kubona.research.qec_lab import run_decoder_lab

    out = run_decoder_lab([3], rounds=2, shots=20, physical_error=0.001, seed=7)
    assert out["measured"] is True and out["hardware"] is False
    row = out["rows"][0]
    assert row["distance"] == 3
    assert 0 <= row["logical_error"] <= 1
    assert row["decoder_latency_us"] >= 0


def test_research_cli_capabilities(capsys):
    from kubona.research.cli import main
    assert main(["capabilities"]) == 0
    out = capsys.readouterr().out
    assert "PRA-16" in out and "python" in out


def test_lacuna_client_rpc_cache_and_airgap(tmp_path):
    calls = {"n": 0}

    def handler(request: httpx.Request) -> httpx.Response:
        calls["n"] += 1
        payload = json.loads(request.content)
        if payload["method"] == "initialize":
            return httpx.Response(200, json={"jsonrpc": "2.0", "id": 1, "result": {"protocolVersion": "2025-06-18"}},
                                  headers={"mcp-session-id": "s1"})
        return httpx.Response(200, json={"jsonrpc": "2.0", "id": 1, "result": {
            "content": [{"type": "text", "text": json.dumps({"results": [{"title": "surface code"}]})}]
        }})

    cache = tmp_path / "lacuna.json"
    client = LacunaClient(cache_path=cache, transport=httpx.MockTransport(handler), allow_network=True)
    assert client.search("surface code", limit=1)["results"][0]["title"] == "surface code"
    before = calls["n"]
    assert client.search("surface code", limit=1)["results"][0]["title"] == "surface code"
    assert calls["n"] == before  # second call served from cache
    client.close()
    assert cache.exists()

    refused = LacunaClient(allow_network=False)
    with pytest.raises(LacunaRefused):
        refused.initialize()
    refused.close()

def test_graph_neural_mlip_screens_and_stays_unanchored():
    from kubona.research.gnn_mlip import screen_graphs

    train = [
        {"coords": [[0, 0, 0], [1.0 + i * 0.1, 0, 0]], "charges": [1, 1]}
        for i in range(8)
    ]
    out = screen_graphs(train, [float(i) for i in range(8)],
                        [{"coords": [[0, 0, 0], [1.2, 0, 0]], "charges": [1, 1]}])
    assert out["kind"] == "gnn_mlip_screening"
    assert out["anchored"] is False
    # B-13: the surrogate is labelled for what it is.
    assert out["surrogate"] == "random_feature_kernel"
    assert len(out["ranked"]) == 1
    assert out["ranked"][0]["uncertainty"] >= 0

def test_dynamic_benchmark_eval_scores_known_answers():
    from kubona.research.benchmark_eval import evaluate_tasks, generate_tasks

    tasks = generate_tasks(7, 6)
    out = evaluate_tasks(tasks, lambda _prompt: tasks[0]["answer"])
    assert out["n"] == 6
    assert 0 <= out["accuracy"] <= 1
    assert all("correct" in row for row in out["rows"])


def test_graph_neural_mlip_anchors_open_shell_hf():
    """B-13: an odd electron count uses ROHF, not an invalid closed-shell RHF."""
    pytest.importorskip("pyscf")
    from kubona.research.gnn_mlip import _pyscf_hf_energy

    # OH radical: 9 electrons. The old RHF path raised
    # "Electron number 9 and spin 0 are not consistent".
    energy = _pyscf_hf_energy([[0, 0, 0], [0, 0, 0.97]], [8, 1])
    assert energy < 0.0
