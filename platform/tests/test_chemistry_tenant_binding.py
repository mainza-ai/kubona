"""Route-injected tenant binding for chemistry artifact store (bridge side)."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from types import SimpleNamespace

import pytest

BRIDGE = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE) not in sys.path:
    sys.path.insert(0, str(BRIDGE))


def _call(spec):
    import server
    svc = server.QuantumBridgeServicer()
    resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps(spec), session_id="tenant-test"), None)
    return json.loads(resp.result_json or "{}")


def test_chemistry_export_and_artifact_get_are_tenant_scoped(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    root = tmp_path / "artifacts"
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(root))
    problem = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "vqe", "basis": "sto-3g"},
    }
    out_a = _call({"kind": "chemistry_export", "format": "qcschema", "problem": problem,
                   "_kubona_tenant_id": "lab-a"})
    assert out_a["success"] is True, out_a
    sha = out_a["content_sha256"]
    # Artifact lands in the tenant-A namespace, not the global base root.
    assert (root / "tenants" / "lab-a" / sha[:2] / sha).exists()
    assert not any((root / d).is_dir() for d in [sha[:2]]) or not (root / sha[:2] / sha).exists()

    # Same tenant can read it; another tenant cannot (artifact_missing).
    ok_a = _call({"kind": "chemistry_artifact_get", "sha256": sha, "_kubona_tenant_id": "lab-a"})
    assert ok_a["success"] is True and ok_a["sha256"] == sha
    denied_b = _call({"kind": "chemistry_artifact_get", "sha256": sha, "_kubona_tenant_id": "lab-b"})
    assert denied_b["success"] is False and denied_b["error_code"] == "artifact_missing"
    # Global/operator namespace is isolated from tenant namespace too.
    denied_global = _call({"kind": "chemistry_artifact_get", "sha256": sha})
    assert denied_global["success"] is False and denied_global["error_code"] == "artifact_missing"

    # Traversal/invalid tenant marker is refused before any store access.
    import server
    svc = server.QuantumBridgeServicer()
    bad_resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps({
        "kind": "chemistry_export", "format": "qcschema", "problem": problem,
        "_kubona_tenant_id": "../escape",
    }), session_id="tenant-test"), None)
    assert bad_resp.ok is False and "tenant" in bad_resp.error_message
