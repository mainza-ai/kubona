"""Wave 5 red-team regression tests: QEC code_n vs circuit_qubits, k=0 gating, magic-state triorthogonality."""

from __future__ import annotations

import json
from types import SimpleNamespace

from bridge.server import QuantumBridgeServicer


def _run_spec(spec: dict) -> dict:
    svc = QuantumBridgeServicer()
    resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps(spec), session_id="w5-qec"), None)
    assert resp.ok, resp.error_message
    return json.loads(resp.result_json)


def test_rt15_qec_memory_sim_separates_code_n_and_circuit_qubits_and_family():
    out = _run_spec({
        "kind": "qec_memory_sim",
        "family": "rotated_surface",
        "distance": 3,
        "rounds": 2,
        "shots": 128,
        "physical_error_rate": 0.005,
    })
    assert out["code_family"] == "rotated_surface"
    assert out["n"] == 9 and out["code_n"] == 9
    assert out["circuit_qubits"] > out["n"]
    assert out["total_qubits"] == out["circuit_qubits"]
    assert out["k"] == 1


def test_rt19_and_new_p1_5_magic_state_emits_triorthogonality_in_both_branches():
    rm = _run_spec({"kind": "qec_magic_state_search", "code_name": "reed_muller_15_1_3"})
    assert rm["verified"] is True
    assert rm["triorthogonal"] is True
    assert isinstance(rm["triorthogonality"], dict)
    assert rm["d_kind"] == "proved"
    assert rm["scientific_outcome"] == "supports"

    rand_ms = _run_spec({"kind": "qec_magic_state_search", "n": 7, "r": 3, "seed": 7})
    assert "triorthogonal" in rand_ms
    assert isinstance(rand_ms["triorthogonality"], dict)
    assert rand_ms["verified"] is False
    assert rand_ms["triorthogonal"] is False
    assert rand_ms["d"] is None
    assert rand_ms["scientific_outcome"] == "inconclusive"


def test_qec_campaign_a_seed42_promotes_and_unpromoted_is_invalid_degenerate():
    out = _run_spec({
        "kind": "qec_campaign_a",
        "ell": 3, "m": 3, "generations": 1, "population": 2,
        "max_weight": 5, "seed": 42, "shots": 64, "rounds": 2,
    })
    assert out["success"] is True
    assert out["degenerate"] is False
    assert out["n"] > 0 and out["k"] > 0 and out["d"] is not None
    assert out["promoted"]
    assert out["measurement_status"] == "valid"
    assert out["scientific_outcome"] != "degenerate_k0"
    # A parameter regime with no valid candidate promoted must fail closed as
    # degenerate/invalid rather than reporting success (RPC ok=false).
    svc = QuantumBridgeServicer()
    spec = {
        "kind": "qec_campaign_a",
        "ell": 4, "m": 4, "generations": 1, "population": 2,
        "max_weight": 5, "seed": 42, "shots": 64, "rounds": 2,
    }
    resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps(spec), session_id="w5-qec"), None)
    empty = json.loads(resp.result_json)
    if not empty.get("promoted"):
        assert resp.ok is False
        assert empty["success"] is False
        assert empty["degenerate"] is True
        assert empty["n"] == 0 and empty["k"] == 0 and empty["d"] is None
        assert empty["measurement_status"] == "invalid"
        assert empty["scientific_outcome"] == "degenerate_k0"


def test_new_p0_3_degenerate_k0_code_tagged_invalid_and_degenerate():
    # BB(2,2) with trivial full-rank checks yields k=0 (or custom CSS with k=0)
    # 2x2 identity Hx and empty Hz gives rank(Hx)=2, n=2 -> k=0
    out = _run_spec({
        "kind": "qec_code_eval",
        "hx": [[1, 0], [0, 1]],
        "hz": [[0, 0]],
        "prove_distance": False,
    })
    assert out["k"] == 0
    assert out["degenerate"] is True
    assert out["scientific_outcome"] == "degenerate_k0"
    assert out["measurement_status"] == "invalid"
    assert out["d"] is None
