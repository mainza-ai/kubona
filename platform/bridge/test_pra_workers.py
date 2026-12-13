"""Regression tests for Python PRA research workers via gRPC RunExperiment (E2E-05)."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from types import SimpleNamespace

import pytest

BRIDGE_DIR = Path(__file__).resolve().parent
if str(BRIDGE_DIR) not in sys.path:
    sys.path.insert(0, str(BRIDGE_DIR))

import server  # noqa: E402


def _run_pra(worker_kind: str, payload: dict) -> tuple[bool, dict, str]:
    svc = server.QuantumBridgeServicer()
    spec = {
        "kind": "pra_worker",
        "worker_kind": worker_kind,
        "payload": payload,
    }
    req = SimpleNamespace(spec_json=json.dumps(spec), session_id="")
    resp = svc.RunExperiment(req, None)
    parsed = json.loads(resp.result_json) if resp.result_json else {}
    return bool(resp.ok), parsed, resp.error_message


@pytest.mark.parametrize(
    ("worker_kind", "payload", "expected_key"),
    [
        (
            "qec_lab",
            {"distances": [3, 5], "rounds": 2, "shots": 64, "physical_error": 0.003, "decoder": "pymatching", "seed": 7},
            "rows",
        ),
        (
            "qec_lab",
            {"distance": 3, "rounds": 2, "shots": 64, "p": 0.003, "decoder": "pymatching", "seed": 7},
            "rows",
        ),
        (
            "barren_plateau",
            {"n_qubits": 4, "depth": 2, "samples": 8, "seed": 7},
            "gradient_variance",
        ),
        (
            "barren_plateau",
            {"n_qubits": 4, "layers": 2, "samples": 8, "seed": 7},
            "gradient_variance",
        ),
        (
            "mlip",
            {
                "train_graphs": [
                    {"id": "h2_060", "coords": [[0, 0, 0], [0, 0, 0.6]], "charges": [1, 1]},
                    {"id": "h2_074", "coords": [[0, 0, 0], [0, 0, 0.74]], "charges": [1, 1]},
                    {"id": "h2_100", "coords": [[0, 0, 0], [0, 0, 1.0]], "charges": [1, 1]},
                    {"id": "h2_140", "coords": [[0, 0, 0], [0, 0, 1.4]], "charges": [1, 1]},
                ],
                "train_energies": [-1.116, -1.137, -1.101, -1.015],
                "candidates": [
                    {"id": "h2_080", "coords": [[0, 0, 0], [0, 0, 0.8]], "charges": [1, 1]},
                    {"id": "h2_120", "coords": [[0, 0, 0], [0, 0, 1.2]], "charges": [1, 1]},
                ],
                "top_k": 2,
                "hidden": 16,
            },
            "ranked",
        ),
        (
            "symbolic_regression",
            {
                "x": [0.2, 0.4, 0.6, 0.8, 1.0, 1.2, 1.4, 1.6, 1.8, 2.0],
                "y": [0.04, 0.16, 0.36, 0.64, 1.0, 1.44, 1.96, 2.56, 3.24, 4.0],
                "max_terms": 3,
                "threshold": 0.05,
                "holdout": 0.25,
            },
            "equation",
        ),
    ],
)
def test_pra_worker_presets_return_ok(worker_kind: str, payload: dict, expected_key: str) -> None:
    ok, result, err = _run_pra(worker_kind, payload)
    assert ok, f"{worker_kind} failed: err={err!r} result={result!r}"
    assert result.get("success") is True
    assert expected_key in result, f"{worker_kind} missing {expected_key!r}: {result!r}"


def test_mlip_worker_anchors_when_asked() -> None:
    """B-13: anchor:true routes to anchor_screen_graphs (real reference MAE)."""
    payload = {
        "train_graphs": [
            {"id": "h2_060", "coords": [[0, 0, 0], [0, 0, 0.6]], "charges": [1, 1]},
            {"id": "h2_074", "coords": [[0, 0, 0], [0, 0, 0.74]], "charges": [1, 1]},
            {"id": "h2_100", "coords": [[0, 0, 0], [0, 0, 1.0]], "charges": [1, 1]},
            {"id": "h2_140", "coords": [[0, 0, 0], [0, 0, 1.4]], "charges": [1, 1]},
        ],
        "train_energies": [-1.116, -1.137, -1.101, -1.015],
        "candidates": [
            {"id": "h2_080", "coords": [[0, 0, 0], [0, 0, 0.8]], "charges": [1, 1]},
            {"id": "h2_120", "coords": [[0, 0, 0], [0, 0, 1.2]], "charges": [1, 1]},
        ],
        "anchor": True,
        "reference_energies": [-1.1365, -1.062],
        "top_k": 2,
    }
    ok, result, err = _run_pra("mlip", payload)
    assert ok, err
    assert result["anchored"] is True, result
    assert result["mae_mha"] is not None, result
