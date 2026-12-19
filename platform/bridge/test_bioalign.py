"""Bridge dispatch tests for the governed bio_align experiment kind."""

from __future__ import annotations

import json
import math
import sys
from pathlib import Path
from types import SimpleNamespace

BRIDGE_DIR = Path(__file__).resolve().parent
if str(BRIDGE_DIR) not in sys.path:
    sys.path.insert(0, str(BRIDGE_DIR))

import server  # noqa: E402


def _helix_pdb(n: int = 16) -> str:
    lines = []
    for i in range(n):
        angle = i * math.radians(100.0)
        x, y, z = 2.3 * math.cos(angle), 2.3 * math.sin(angle), 1.5 * i
        lines.append(
            f"ATOM  {i + 1:5d}  CA  ALA A{i + 1:4d}    {x:8.3f}{y:8.3f}{z:8.3f}  1.00{20.0 + i:6.2f}           C"
        )
    lines.append("END")
    return "\n".join(lines) + "\n"


def _run(spec: dict):
    svc = server.QuantumBridgeServicer()
    resp = svc.RunExperiment(
        SimpleNamespace(spec_json=json.dumps(spec), session_id="test-session"),
        None,
    )
    return resp, (json.loads(resp.result_json) if resp.result_json else {})


def test_bridge_dispatches_bio_align_and_preserves_evidence_gate():
    pdb = _helix_pdb()
    resp, result = _run({
        "kind": "bio_align",
        "mode": "search",
        "query": {"id": "q", "data": pdb, "format": "pdb"},
        "targets": [
            {"id": "self", "data": pdb, "format": "pdb"},
            {"id": "shifted", "data": pdb.replace("ALA A", "GLY B"), "format": "pdb"},
        ],
    })
    assert resp.ok is True, resp.error_message
    assert result["result_version"] == "experiment-result-v1"
    assert result["kind"] == "bio_align" and result["mode"] == "search"
    assert result["claimable"] is False and result["measured"] is False
    assert result["evidence_class"] == "computational_structure_alignment"
    assert result["experimental_validation"] == "not_assessed"
    assert result["best"]["target_id"] in {"self", "shifted"}
    assert len(result["hits"]) >= 1


def test_bridge_refuses_invalid_bio_align_spec():
    resp, _ = _run({
        "kind": "bio_align",
        "mode": "align",
        "query": {"data": "not a structure"},
        "target": {"data": _helix_pdb()},
    })
    assert resp.ok is False
    assert "format" in resp.error_message.lower() or "structure" in resp.error_message.lower()
