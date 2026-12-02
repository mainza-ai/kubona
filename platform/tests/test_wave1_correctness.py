"""Wave 1 P0 mathematical, SDK, QEC, and Mission runner correctness pins."""

from __future__ import annotations

import numpy as np
import pytest

from kubona.mission.controller import OWNER, _success, qec_step, run_mission
from kubona.mission.models import Constraints, Mission, MissionStep, SuccessCriteria
from kubona.mission.store import MissionStore
from kubona.qec.codes import build_pbb_code
from kubona.qec.formal import export_drat_distance_certificate
from kubona.qec.magic_state import (
    reed_muller_15_1_3_factory,
    search_magic_state_parity_matrix,
    verify_triorthogonal,
)


def test_p0_08_ibm_runtime_0_52_sampler_and_noise_learner_signatures():
    """Verify real installed qiskit-ibm-runtime accepts our SamplerV2(mode=) and NoiseLearner(mode=) calls."""
    from qiskit.providers.fake_provider import GenericBackendV2
    from qiskit_ibm_runtime import NoiseLearner
    from kubona.providers.qiskit_provider import QiskitProvider

    backend = GenericBackendV2(num_qubits=5)
    sampler = QiskitProvider._make_sampler_v2(backend)
    assert sampler is not None
    # NoiseLearner accepts mode=backend (no TypeError) and cleanly rejects local-mode fake backends.
    with pytest.raises(ValueError, match="not currently supported in local mode"):
        NoiseLearner(mode=backend)


def test_p0_09_magic_state_triorthogonality_and_exact_distances():
    rm = reed_muller_15_1_3_factory()
    assert rm["verified"] is True
    assert rm["triorthogonal"] is True
    assert rm["d_x"] == 7
    assert rm["d_z"] == 3
    assert rm["k"] == 1

    # Non-triorthogonal arbitrary parity matrix must NOT claim verified=True for transversal T.
    rand_res = search_magic_state_parity_matrix(n=12, r=4, seed=7)
    assert rand_res["classical_distance_ge_3"] is True
    assert rand_res["triorthogonal"] is False
    assert rand_res["verified"] is False

    # Direct violation test: single odd-weight row in G_0 fails triorthogonality.
    bad = verify_triorthogonal(np.array([[1, 1, 1, 0]], dtype=np.uint8))
    assert bad["triorthogonal"] is False
    assert bad["even_g0_weights"] is False


def test_p1_10_pbb_fingerprint_and_real_drat_dimacs_cnf():
    pbb = build_pbb_code(3, 3, [(0, 0), (1, 0), (0, 1)], [(0, 0), (2, 0)], c_terms=[(0, 0)])
    assert pbb["symplectic_valid"] is True
    assert isinstance(pbb["symplectic_fingerprint"], str) and len(pbb["symplectic_fingerprint"]) == 64
    assert "local_s_equivalent" in pbb

    # Steane [[7,1,3]] CSS code (Hamming [7,4,3] self-dual parity checks)
    hx = np.array([[1, 0, 1, 0, 1, 0, 1], [0, 1, 1, 0, 0, 1, 1], [0, 0, 0, 1, 1, 1, 1]], dtype=np.uint8)
    hz = hx.copy()
    bundle = export_drat_distance_certificate(hx, hz, d_proved=3, claim_id="steane-d3")
    cnf = bundle["dimacs_cnf"]
    assert "p cnf " in cnf
    clause_lines = [ln for ln in cnf.splitlines() if ln and not ln.startswith(("c ", "p "))]
    assert len(clause_lines) == bundle["dimacs_num_clauses"]
    assert all(ln.endswith(" 0") for ln in clause_lines)


def test_p0_05_mission_lease_loss_does_not_clobber_and_pause_persists(tmp_path):
    store = MissionStore(tmp_path)
    m = Mission(
        mission_id="mis_lease_test",
        session_id="sess_1",
        objective="measure H2",
        domain="experiment",
        success=SuccessCriteria(kind="plan_completed"),
        constraints=Constraints(budget_usd=5.0, max_steps=3),
        status="running",
    )
    store.save(m)
    assert store.acquire(m.mission_id, "other-owner", ttl_seconds=120)

    # Second runner fails lease -> must NOT clobber saved mission to blocked!
    m2 = Mission.from_dict(m.to_dict())
    m2.status = "draft"
    out = run_mission(m2, store=store)
    assert out.status == "blocked"
    assert store.load(m.mission_id).status == "running"

    # Release and test external pause preservation + $0.00 -> $1.50 spend delta!
    store.release(m.mission_id, "other-owner")

    class StubClient:
        def __init__(self):
            self.calls = 0

        def session(self, sid):
            self.calls += 1
            return {"current_spend_usd": 0.0 if self.calls == 1 else 1.50}

        def generate_hypotheses(self, sid, obj):
            # Simulate operator pausing the mission externally before step 1 finishes
            cur = store.load(m.mission_id)
            cur.status = "paused"
            store.save(cur)
            return 201, {"hypotheses": [{"id": "h1", "statement": "s", "spec_patch": {"kind": "vqe"}}]}

        def tournament(self, sid, rounds=3):
            return {"ranking": [{"id": "h1"}]}

        def shortlist(self, sid, hid):
            return None

        def create_plan(self, sid, hid, budget):
            return 201, {"plan": {"id": "p1"}}

        def execute_plan(self, sid, pid):
            return 200, {"ok": True}

        def wait_plan(self, sid, pid):
            return {"status": "completed", "job_id": "j1"}

        def claims(self, sid):
            return []

    m_pause = Mission(
        mission_id="mis_pause_test",
        session_id="sess_1",
        objective="pause check",
        domain="experiment",
        success=SuccessCriteria(kind="verified_claim"),
        constraints=Constraints(budget_usd=5.0, max_steps=3),
        status="draft",
    )
    store.save(m_pause)

    # Pre-mark paused on second iteration via a second mission whose step 1 runs and pauses before step 2
    class PauseBeforeStep2Client(StubClient):
        def generate_hypotheses(self, sid, obj):
            return 201, {"hypotheses": [{"id": "h1", "statement": "s", "spec_patch": {"kind": "vqe"}}]}

        def claims(self, sid):
            cur = store.load("mis_pause_test")
            cur.status = "paused"
            store.save(cur)
            return []

    res = run_mission(m_pause, store=store, client=PauseBeforeStep2Client())
    assert res.status == "paused"
    assert store.load("mis_pause_test").status == "paused"
    assert res.measured_spend_usd == pytest.approx(1.50)


def test_p2_03_mission_metric_success_and_qec_missing_ci_fails_closed():
    m = Mission(
        mission_id="mis_metric",
        session_id="sess_1",
        objective="reach low LER",
        domain="qec",
        success=SuccessCriteria(kind="metric", value=0.01),
        constraints=Constraints(budget_usd=4.0, max_steps=2),
    )
    m.steps.append(MissionStep(index=1, action="qec", status="completed", evidence={"metric": {"name": "ler", "value": 0.005}}))
    ok, why = _success(m)
    assert ok is True
    assert "0.005" in why

    # Missing ci_low/ci_high must NOT silently coerce to 0.0 and mark reproduced=True
    class MissingCIClient:
        def __init__(self):
            self.n = 0

        def experiment(self, sid, spec, ceiling):
            self.n += 1
            return 201, {"job": {"id": f"j{self.n}"}}

        def wait_job(self, sid, jid):
            return {"status": "completed", "result": {"ler": 0.005, "d_circ": 3, "seed": 7 if jid == "j1" else 11}}

        def qec_run(self, rid):
            return {}

        def qec_claim(self, sid, body):
            return 201, {"result": {"claim": {"claim_id": "cl_1"}}}

    step = qec_step(m, MissingCIClient())
    assert step.evidence["reproduced"] is False
    assert step.evidence["claim_status"] == "executed"
    assert step.evidence["budget_committed_usd"] == pytest.approx(2.0)
