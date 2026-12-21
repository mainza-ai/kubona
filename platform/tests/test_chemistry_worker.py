"""C2.11 chemistry worker interface: bounded subprocess diagonalization + fail-closed caps."""

from __future__ import annotations

import pytest

from kubona.chemistry import (
    DistributedChemistryDiagonalizer,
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
    assert out["ok"] is True and out["success"] is True and out["batch_status"] == "partial"
    assert out["count"] == 3
    assert out["ok_count"] == 2 and out["failed_count"] == 1
    assert [r["batch_index"] for r in out["results"]] == [0, 1, 2]
    assert out["results"][0]["ok"] is True and out["results"][0]["job_id"] == "n2-second"
    assert out["results"][0]["energy_hartree"] == pytest.approx(eref, abs=1e-8)
    assert out["results"][1]["ok"] is False and out["results"][1]["error_code"] == "invalid_request"
    assert out["results"][2]["ok"] is True and out["results"][2]["job_id"] == req["job_id"]
    all_ok = pool.submit_batch([req, req2], timeout_s=20.0, max_workers=2)
    assert all_ok["ok"] is True and all_ok["success"] is True and all_ok["batch_status"] == "all_ok"
    all_failed = pool.submit_batch([bad, dict(bad, job_id="bad-2")], timeout_s=20.0, max_workers=2)
    assert all_failed["ok"] is False and all_failed["success"] is False
    assert all_failed["batch_status"] == "all_failed"
    assert all_failed["ok_count"] == 0 and all_failed["failed_count"] == 2
    assert all_failed["error_code"] == "invalid_request" and "all 2 worker task(s) failed" in all_failed["error"]
    assert [r["batch_index"] for r in all_failed["results"]] == [0, 1]
    assert all(r["ok"] is False for r in all_failed["results"])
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
    assert payload.get("batch_status") == "all_ok" and payload.get("success") is True
    bad_resp = svc.RunExperiment(SimpleNamespace(spec_json=_json.dumps({
        "kind": "chemistry_worker_batch", "requests": [dict(req, operation="arbitrary_code")],
        "max_workers": 1, "timeout_s": 10.0, "worker_mode": "local",
    }), session_id="worker-batch-test"), None)
    bad_payload = json.loads(bad_resp.result_json or "{}")
    assert bad_resp.ok is False and bad_payload.get("success") is False and bad_payload.get("ok") is False
    assert bad_payload.get("batch_status") == "all_failed"
    assert bad_payload["results"][0]["ok"] is False and bad_payload["results"][0]["error_code"] == "invalid_request"
    assert os.environ.get("KUBONA_CHEMISTRY_HPC_WORKER_CMD")


def test_distributed_lanczos_matches_casci_local_and_remote_adapter(monkeypatch, tmp_path):
    import json
    import sys
    from pathlib import Path

    req, eref = _n2_request()
    single = LocalChemistryWorker().submit_diagonalization(req, timeout_s=20.0)
    assert single["ok"] is True
    diag = DistributedChemistryDiagonalizer(max_workers=2)
    res = diag.diagonalize(req, timeout_s=20.0, max_workers=2, seed=7)
    assert res["ok"] is True, res
    assert res["schema"] == WORKER_SCHEMA
    assert res["operation"] == "distributed_lanczos_active_space"
    assert res["energy_hartree"] == pytest.approx(eref, abs=1e-8)
    assert res["eigenvalues_lowest"] == pytest.approx(single["eigenvalues_lowest"], abs=1e-10)
    assert res["dim"] == 4 and res["iterations"] == 4 and res["iterations_requested"] == 4
    assert res["exact_full_spectrum"] is True and res["breakdown"] in (False, True)
    assert res["row_blocks"] == 2 and res["max_workers"] == 2
    assert res["matvec_calls"] >= 4 and res["residual_norm"] < 1e-10
    assert res["transport"] == "local_subprocess_or_hpc_command_adapter"
    # Direct block-matvec worker request and validation refusals.
    block = LocalChemistryWorker().submit_diagonalization(
        {**req, "operation": "block_matvec_active_space",
         "vector": [1.0, 0.0, 0.0, 0.0], "row_indices": [0, 1]},
        timeout_s=20.0,
    )
    assert block["ok"] is True and block["operation"] == "block_matvec_active_space"
    assert block["row_indices"] == [0, 1] and len(block["matvec_block"]) == 2
    block_base = {**req, "operation": "block_matvec_active_space", "vector": [0.0] * 4, "row_indices": [0]}
    for bad in (
        {**block_base, "vector": [0.0, 0.0, 0.0]},
        {**block_base, "row_indices": [0, 0]},
        {**block_base, "row_indices": [4]},
        {**block_base, "row_indices": []},
        {**block_base, "vector": [float("nan")] * 4},
        {**block_base, "row_indices": [True]},
    ):
        out = LocalChemistryWorker().submit_diagonalization(bad, timeout_s=5.0)
        assert out["ok"] is False and out["error_code"] == "invalid_request", (bad, out)
    # Distributed refusals: non-converged budget, invalid config, wrong operation.
    nonconv = diag.diagonalize(req, timeout_s=20.0, max_iterations=1)
    assert nonconv["ok"] is False and nonconv["error_code"] == "worker_failed"
    assert "did not converge" in nonconv["error"]
    assert diag.diagonalize({**req, "operation": "block_matvec_active_space"})["error_code"] == "invalid_request"
    assert diag.diagonalize(req, max_iterations=99)["error_code"] == "invalid_request"
    assert diag.diagonalize(req, max_workers=0)["error_code"] == "invalid_request"
    assert diag.diagonalize(req, seed=True)["error_code"] == "invalid_request"
    assert diag.diagonalize(req, residual_tolerance=0.0)["error_code"] == "invalid_request"
    with pytest.raises(ValueError):
        DistributedChemistryDiagonalizer(max_workers=0)

    # Present HPC command adapter runs the real block-matvec worker protocol.
    platform_root = Path(__file__).resolve().parents[1]
    monkeypatch.setenv("PYTHONPATH", str(platform_root))
    monkeypatch.setenv("KUBONA_CHEMISTRY_HPC_WORKER_CMD", f"{sys.executable} -m kubona.chemistry.worker")
    hpc = DistributedChemistryDiagonalizer(
        max_workers=1, worker_factory=lambda: HpcCommandWorker(),
    ).diagonalize(req, timeout_s=20.0, max_workers=1, seed=7)
    assert hpc["ok"] is True, hpc
    assert hpc["energy_hartree"] == pytest.approx(eref, abs=1e-8)
    assert hpc["exact_full_spectrum"] is True and hpc["row_blocks"] == 1
    # Absent HPC adapter fails closed.
    monkeypatch.delenv("KUBONA_CHEMISTRY_HPC_WORKER_CMD", raising=False)
    missing = DistributedChemistryDiagonalizer(
        max_workers=1, worker_factory=lambda: HpcCommandWorker(),
    ).diagonalize(req, timeout_s=10.0)
    assert missing["ok"] is False and missing["error_code"] == "worker_unavailable"

    # Bridge exposes the distributed mode through the existing worker-batch route.
    from types import SimpleNamespace
    bridge_dir = platform_root / "bridge"
    if str(bridge_dir) not in sys.path:
        sys.path.insert(0, str(bridge_dir))
    import server
    svc = server.QuantumBridgeServicer()
    resp = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps({
        "kind": "chemistry_worker_batch", "requests": [req], "max_workers": 1,
        "timeout_s": 20.0, "worker_mode": "local", "distributed_lanczos": True,
    }), session_id="distributed-test"), None)
    payload = json.loads(resp.result_json or "{}")
    assert resp.ok is True and payload.get("success") is True, payload
    assert payload.get("distributed") is True and payload.get("worker_mode") == "local"
    assert payload.get("energy_hartree") == pytest.approx(eref, abs=1e-8)
    assert payload.get("exact_full_spectrum") is True
    resp_bad = svc.RunExperiment(SimpleNamespace(spec_json=json.dumps({
        "kind": "chemistry_worker_batch", "requests": [req, req], "max_workers": 2,
        "timeout_s": 20.0, "worker_mode": "local", "distributed_lanczos": True,
    }), session_id="distributed-test"), None)
    payload_bad = json.loads(resp_bad.result_json or "{}")
    assert payload_bad.get("success") is False and payload_bad.get("error_code") == "invalid_problem"
