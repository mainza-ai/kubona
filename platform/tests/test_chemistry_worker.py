"""C2.11 chemistry worker interface: bounded subprocess diagonalization + fail-closed caps."""

from __future__ import annotations

import pytest

from kubona.chemistry import (
    HpcCommandWorker,
    LocalChemistryWorker,
    MAX_PARALLEL_WORKERS,
    MAX_WORKER_BATCH_REQUESTS,
    MAX_WORKER_DIM,
    ParallelChemistryWorker,
    WORKER_ERROR_CODES,
    WORKER_SCHEMA,
)


def _n2_request():
    pytest.importorskip("pyscf")
    from pyscf import ao2mo, gto, mcscf, scf

    mol = gto.M(atom="N 0 0 0; N 0 0 1.1", basis="sto-3g", verbose=0)
    mf = scf.RHF(mol).run()
    cas = mcscf.CASCI(mf, 2, 2)
    eref = float(cas.kernel()[0])
    h1, ecore = cas.get_h1eff()
    eri = ao2mo.restore(1, cas.get_h2eff(), 2)
    return {
        "schema": WORKER_SCHEMA,
        "operation": "diagonalize_active_space",
        "job_id": "n2-casci-worker",
        "h1e": h1.tolist(),
        "eri": eri.tolist(),
        "e_core": float(ecore),
        "ncas": 2,
        "n_elec": 2,
        "spin": 0,
    }, eref


def test_local_worker_diagonalizes_n2_and_matches_casci():
    req, eref = _n2_request()
    worker = LocalChemistryWorker()
    res = worker.submit_diagonalization(req, timeout_s=20.0)
    assert res["ok"] is True, res
    assert res["schema"] == WORKER_SCHEMA
    assert res["dim"] == 4
    assert res["energy_hartree"] == pytest.approx(eref, abs=1e-8)
    assert len(res["eigenvalues_lowest"]) == 4


def test_local_worker_caps_and_refusals_fail_closed(monkeypatch):
    req, _ = _n2_request()
    worker = LocalChemistryWorker()
    bad_op = dict(req, operation="arbitrary_code")
    res = worker.submit_diagonalization(bad_op)
    assert res["ok"] is False and res["error_code"] == "invalid_request"
    too_big = dict(req, ncas=5)
    res = worker.submit_diagonalization(too_big)
    assert res["ok"] is False and res["error_code"] == "invalid_request"
    nan_h1 = dict(req, h1e=[[float("nan"), 0.0], [0.0, 0.0]])
    res = worker.submit_diagonalization(nan_h1)
    assert res["ok"] is False and res["error_code"] == "invalid_request"
    # Dimension cap in worker-side solve (4 spatial, 4 electrons -> C(4,2)^2=36 <=64;
    # 6 spatial not accepted by ncas cap; force too many electrons in validate fails).
    # Invalid timeout refuses before spawork.
    res = worker.submit_diagonalization(req, timeout_s=0.0)
    assert res["ok"] is False and res["error_code"] == "invalid_request"
    # Tiny timeout kills the subprocess deterministically and reports timeout.
    res = worker.submit_diagonalization(req, timeout_s=0.001)
    assert res["ok"] is False and res["error_code"] == "timeout"
    # Nonexistent interpreter is reported as worker_unavailable, not a crash.
    unavailable = LocalChemistryWorker(python_executable="/nonexistent/kubona-worker-python")
    res = unavailable.submit_diagonalization(req)
    assert res["ok"] is False and res["error_code"] == "worker_unavailable"
    assert WORKER_ERROR_CODES >= {"invalid_request", "resource_constraint", "timeout", "worker_unavailable", "worker_failed"}
    assert MAX_WORKER_DIM == 64


def test_parallel_worker_batch_isolates_failures_and_preserves_order():
    req, eref = _n2_request()
    req2 = dict(req, job_id="n2-second")
    bad = dict(req, operation="arbitrary_code")
    pool = ParallelChemistryWorker(max_workers=2)
    out = pool.submit_batch([req2, bad, req], timeout_s=20.0, max_workers=2)
    assert out["ok"] is True and out["count"] == 3
    assert out["ok_count"] == 2 and out["failed_count"] == 1
    assert [r["batch_index"] for r in out["results"]] == [0, 1, 2]
    assert out["results"][0]["ok"] is True and out["results"][0]["job_id"] == "n2-second"
    assert out["results"][0]["energy_hartree"] == pytest.approx(eref, abs=1e-8)
    assert out["results"][1]["ok"] is False and out["results"][1]["error_code"] == "invalid_request"
    assert out["results"][2]["ok"] is True and out["results"][2]["job_id"] == req["job_id"]
    # Structural refusals.
    assert pool.submit_batch([])["error_code"] == "invalid_request"
    assert pool.submit_batch([req] * (MAX_WORKER_BATCH_REQUESTS + 1))["error_code"] == "resource_constraint"
    assert pool.submit_batch([req], timeout_s=0.0)["error_code"] == "invalid_request"
    assert pool.submit_batch([req], max_workers=0)["error_code"] == "invalid_request"
    assert pool.submit_batch(["not-object"])["results"][0]["error_code"] == "invalid_request"
    with pytest.raises(ValueError):
        ParallelChemistryWorker(max_workers=0)
    with pytest.raises(ValueError):
        ParallelChemistryWorker(max_workers=MAX_PARALLEL_WORKERS + 1)


def test_hpc_command_worker_absent_present_and_malformed_fail_closed(monkeypatch, tmp_path):
    import json
    import sys
    req, eref = _n2_request()
    monkeypatch.delenv("KUBONA_CHEMISTRY_HPC_WORKER_CMD", raising=False)
    absent = HpcCommandWorker()
    out = absent.submit_diagonalization(req)
    assert out["ok"] is False and out["error_code"] == "worker_unavailable"
    # Present command adapter: fake "remote" worker echoes a valid typed response.
    script = tmp_path / "hpc_worker.py"
    script.write_text(
        "import json,sys\n"
        "req=json.load(sys.stdin)\n"
        "assert req['schema']=='kubona.chemistry.worker/v1'\n"
        "print(json.dumps({'ok':True,'schema':'kubona.chemistry.worker/v1','job_id':req.get('job_id',''),"
        "'energy_hartree':-1.25,'dim':4}))\n",
        encoding="utf-8",
    )
    monkeypatch.setenv("KUBONA_CHEMISTRY_HPC_WORKER_CMD", f"{sys.executable} {script}")
    present = HpcCommandWorker()
    res = present.submit_diagonalization(req, timeout_s=10.0)
    assert res["ok"] is True and res["energy_hartree"] == -1.25 and res["dim"] == 4
    assert present.submit_diagonalization(dict(req, operation="bad"))["error_code"] == "invalid_request"
    assert present.submit_diagonalization(req, timeout_s=0.0)["error_code"] == "invalid_request"
    # Nonzero exit -> worker_failed; malformed JSON -> worker_failed; missing binary -> worker_unavailable.
    bad_exit = HpcCommandWorker(command=[sys.executable, "-c", "import sys; sys.exit(7)"])
    assert bad_exit.submit_diagonalization(req)["error_code"] == "worker_failed"
    bad_json = HpcCommandWorker(command=[sys.executable, "-c", "print('not json')"])
    assert bad_json.submit_diagonalization(req)["error_code"] == "worker_failed"
    missing = HpcCommandWorker(command="/nonexistent/hpc-worker")
    assert missing.submit_diagonalization(req)["error_code"] == "worker_unavailable"
    # Parallel batch through the HPC adapter preserves typed results.
    pool = ParallelChemistryWorker(max_workers=2, worker_factory=lambda: HpcCommandWorker())
    batch = pool.submit_batch([req, req], timeout_s=10.0, max_workers=2)
    assert batch["ok"] is True and batch["ok_count"] == 2
    assert all(r["energy_hartree"] == -1.25 for r in batch["results"])
    # Bridge dispatch for a local worker batch round-trips typed results.
    import os
    from pathlib import Path
    import json as _json
    from types import SimpleNamespace
    bridge_dir = Path(__file__).resolve().parents[1] / "bridge"
    if str(bridge_dir) not in sys.path:
        sys.path.insert(0, str(bridge_dir))
    import server
    svc = server.QuantumBridgeServicer()
    resp = svc.RunExperiment(SimpleNamespace(spec_json=_json.dumps({
        "kind": "chemistry_worker_batch", "requests": [req], "max_workers": 1,
        "timeout_s": 20.0, "worker_mode": "local",
    }), session_id="worker-batch-test"), None)
    payload = json.loads(resp.result_json or "{}")
    assert resp.ok is True and payload.get("success") is True and payload.get("ok") is True
    assert payload["results"][0]["ok"] is True
    assert payload["results"][0]["energy_hartree"] == pytest.approx(eref, abs=1e-8)
    assert os.environ.get("KUBONA_CHEMISTRY_HPC_WORKER_CMD")
