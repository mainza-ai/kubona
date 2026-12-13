"""D-05: non-blocking hardware batch submission + multi-PUB poll merge.

``submit_batch`` used to block on ``job.result()`` inside the RPC. The
deferred mode returns the vendor handle so the Go runner owns polling, and a
DONE poll must merge every PUB (expanded shot replication) back onto its
logical circuit instead of reading only ``result[0]``.
"""

from __future__ import annotations

import sys
import types
from pathlib import Path

import pytest
from qiskit import QuantumCircuit, qasm2

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from kubona.providers.qiskit_provider import QiskitProvider  # noqa: E402
from kubona.schema import load_provider  # noqa: E402


def _bell_qasm() -> str:
    qc = QuantumCircuit(2)
    qc.h(0)
    qc.cx(0, 1)
    qc.measure_all()
    return qasm2.dumps(qc)


def _pub(bits: str, count: int):
    class Pub:
        def get_counts(self):
            return {bits: count}

    return types.SimpleNamespace(data=types.SimpleNamespace(meas=Pub()))


class FakeJob:
    def __init__(self, pubs, status_name="DONE"):
        self.pubs = pubs
        self.status_name = status_name
        self.result_called = False

    def job_id(self):
        return "ibm-deferred-1"

    def status(self):
        return types.SimpleNamespace(name=self.status_name)

    def result(self):
        self.result_called = True
        return tuple(self.pubs)

    def backend(self):
        return types.SimpleNamespace(name="ibm_heron_mock")


@pytest.fixture
def runtime(monkeypatch, tmp_path):
    monkeypatch.setenv("KUBONA_STATE_DIR", str(tmp_path))
    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-token")
    state = {"job": None}

    def _service(**kwargs):
        return types.SimpleNamespace(
            backend=lambda name: types.SimpleNamespace(name=name, num_qubits=156),
            instances=lambda: [],
            job=lambda job_id: state["job"],
        )

    def _sampler(mode=None, backend=None):
        def run(circuits, shots=None):
            return state["job"]

        return types.SimpleNamespace(run=run)

    mod = types.ModuleType("qiskit_ibm_runtime")
    mod.QiskitRuntimeService = _service
    mod.SamplerV2 = _sampler
    exec_mod = types.ModuleType("qiskit_ibm_runtime.executor_sampler")
    exec_mod.Sampler = lambda mode=None, backend=None: _sampler(mode=mode, backend=backend)
    mod.executor_sampler = exec_mod
    monkeypatch.setitem(sys.modules, "qiskit_ibm_runtime", mod)
    monkeypatch.setitem(sys.modules, "qiskit_ibm_runtime.executor_sampler", exec_mod)
    return state


def test_deferred_submit_returns_handle_without_waiting(runtime):
    job = FakeJob([_pub("00", 64), _pub("11", 64)])
    runtime["job"] = job
    provider = QiskitProvider(load_provider("ibm-qiskit"), backend_name="ibm_heron_mock")

    out = provider.submit_batch([_bell_qasm()], shots=128, wait_for_result=False)

    assert out["deferred"] is True
    assert out["hardware_job_id"] == "ibm-deferred-1"
    assert out["counts"] == []
    assert out["pub_layout"]["n_circuits"] == 1
    assert job.result_called is False


def test_done_poll_merges_every_pub(runtime):
    # Two logical circuits; the first was replicated twice for shot ratios.
    job = FakeJob([_pub("00", 100), _pub("11", 100), _pub("01", 200)])
    runtime["job"] = job
    provider = QiskitProvider(load_provider("ibm-qiskit"), backend_name="ibm_heron_mock")

    # Deferred submission persists the PUB layout (reps [2, 1]).
    from kubona.hardware_pin import persist_vendor_batch

    persist_vendor_batch(
        "ibm-deferred-1",
        {"n_circuits": 2, "expanded_reps": [2, 1], "pub_base_shots": 100, "shots": 100},
    )

    polled = provider.poll_hardware_job("ibm-deferred-1")

    assert polled["status"] == "completed"
    result = polled["result"]
    assert len(result["pub_counts"]) == 3
    assert result["counts_per_circuit"][0] == {"00": 100, "11": 100}
    assert result["counts_per_circuit"][1] == {"01": 200}
    assert result["counts"]["00"] == 100
    assert result["counts"]["01"] == 200
    assert result["counts"]["11"] == 100
