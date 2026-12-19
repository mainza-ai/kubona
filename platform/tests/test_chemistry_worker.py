"""C2.11 chemistry worker interface: bounded subprocess diagonalization + fail-closed caps."""

from __future__ import annotations

import time

import pytest

from kubona.chemistry import (
    LocalChemistryWorker,
    MAX_WORKER_DIM,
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
