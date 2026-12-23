"""I-04: DRAT runs only when the solver exists; GF(2) Lean proof is real."""

from __future__ import annotations

import sys
from pathlib import Path

import numpy as np

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from kubona.qec.formal import export_gf2_orthogonality_lean, run_distance_certificate  # noqa: E402


def test_solver_absence_fails_closed():
    out = run_distance_certificate({"dimacs_cnf": "p cnf 1 1\n1 0\n"})
    assert out["ok"] is False
    assert out["status"] in {"solver_unavailable", "solver_refused", "proof_rejected"}


def test_gf2_orthogonality_lean_is_a_kernel_computation():
    hx = np.array([[1, 1, 0], [0, 1, 1]], dtype=np.int64)
    hz = np.array([[1, 1, 1]], dtype=np.int64)
    out = export_gf2_orthogonality_lean(hx, hz, claim_id="c1")
    src = out["lean_source"]
    assert "theorem hx_hz_orthogonal" in src
    assert "native_decide" in src
    assert "dotMod2" in src
    assert "[[1, 1, 0], [0, 1, 1]]" in src
    assert len(out["lean_sha256"]) == 64



def test_bridge_qec_verify_drat_proof_is_honest_when_solver_absent(monkeypatch):
    import json
    from types import SimpleNamespace

    bridge_dir = str(ROOT / "bridge")
    if bridge_dir not in sys.path:
        sys.path.insert(0, bridge_dir)
    import server
    import kubona.qec.formal as formal
    monkeypatch.setattr(formal, "run_distance_certificate", lambda bundle, timeout_seconds=30: {
        "ok": False, "status": "solver_unavailable", "error": "solver absent",
    })
    svc = server.QuantumBridgeServicer()
    req = SimpleNamespace(spec_json=json.dumps({
        "kind": "qec_verify_drat_proof",
        "bundle": {"dimacs_cnf": "p cnf 1 1\n1 0\n"},
        "timeout_s": 1,
    }), session_id="s1")
    resp = svc.RunExperiment(req, None)
    out = json.loads(resp.result_json or "{}")
    assert out.get("success") is True and out.get("kind") == "qec_verify_drat_proof"
    assert out.get("proof_verified") is False and out.get("status") == "solver_unavailable"
    assert "optional external" in out.get("limitations", "")

    bad = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps({
        "kind": "qec_verify_drat_proof", "bundle": {"schema": "x"}, "timeout_s": 1,
    }), session_id="s1"), None)
    bad_out = json.loads(bad.result_json or "{}")
    assert bad_out.get("success") is False and bad_out.get("error_code") == "invalid_problem"


def test_proof_tools_availability_is_honest_and_shared(monkeypatch):
    import shutil
    import kubona.qec.formal as formal

    monkeypatch.setattr(shutil, "which", lambda name: None)
    missing = formal.proof_tools_availability()
    assert missing["solver_available"] is False and missing["checker_available"] is False
    assert missing["proof_verification_available"] is False
    assert missing["status"] == "solver_unavailable"
    assert "obligation_only" in missing["remediation"]
    assert missing["missing"] == ["cadical or kissat", "drat-trim"]

    def present(name):
        return {"cadical": "/usr/local/bin/cadical", "drat-trim": "/usr/local/bin/drat-trim"}.get(name)

    monkeypatch.setattr(shutil, "which", present)
    found = formal.proof_tools_availability()
    assert found["solver_available"] is True and found["checker_available"] is True
    assert found["proof_verification_available"] is True and found["status"] == "available"
    assert found["solver"] == "cadical" and found["checker"] == "drat-trim"
    assert found["remediation"] == "" and found["missing"] == []


def test_bridge_qec_proof_tools_reports_toolchain_availability():
    import json
    from types import SimpleNamespace

    bridge_dir = str(ROOT / "bridge")
    if bridge_dir not in sys.path:
        sys.path.insert(0, bridge_dir)
    import server

    svc = server.QuantumBridgeServicer()
    resp = svc.RunExperiment(SimpleNamespace(
        spec_json=json.dumps({"kind": "qec_proof_tools"}), session_id="s1",
    ), None)
    out = json.loads(resp.result_json or "{}")
    assert out.get("success") is True and out.get("kind") == "qec_proof_tools"
    assert out.get("schema") == "kubona.qec.proof_tools/v1"
    assert isinstance(out.get("proof_verification_available"), bool)
    assert isinstance(out.get("solver_available"), bool)
    assert isinstance(out.get("checker_available"), bool)
    if not out["proof_verification_available"]:
        assert "obligation_only" in (out.get("remediation") or "")
