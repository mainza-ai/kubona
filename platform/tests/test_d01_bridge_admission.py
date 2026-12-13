"""D-01: bounded, non-blocking compute admission.

Under a burst of slow experiments the old blocking semaphore parked every
gRPC worker thread, so status/cancel/control RPCs queued behind compute. The
contract is: admission never blocks; excess calls fail fast with
RESOURCE_EXHAUSTED (Go edge -> 429 + Retry-After), and control paths stay
responsive while every compute slot is busy.
"""

from __future__ import annotations

import sys
import threading
import time
from pathlib import Path

import grpc
import pytest

ROOT = Path(__file__).resolve().parents[1]
for path in (ROOT, ROOT / "bridge"):
    if str(path) not in sys.path:
        sys.path.insert(0, str(path))

import server  # noqa: E402


@pytest.fixture
def small_sem(monkeypatch):
    sem = threading.Semaphore(2)
    monkeypatch.setattr(server, "_HEAVY_COMPUTE_SEM", sem)
    return sem


def test_admission_rejects_excess_without_blocking(small_sem):
    assert server._acquire_compute(None, "a") is True
    assert server._acquire_compute(None, "b") is True
    started = time.perf_counter()
    assert server._acquire_compute(None, "c") is False
    elapsed = time.perf_counter() - started
    assert elapsed < 0.05, elapsed
    small_sem.release()
    small_sem.release()
    assert server._acquire_compute(None, "d") is True
    small_sem.release()


def test_admission_aborts_with_resource_exhausted(small_sem):
    class Abort(Exception):
        def __init__(self, code, message):
            self.code = code
            self.message = message

    class Context:
        def abort(self, code, message):
            raise Abort(code, message)

    assert server._acquire_compute(None, "a") is True
    assert server._acquire_compute(None, "b") is True
    with pytest.raises(Abort) as excinfo:
        server._acquire_compute(Context(), "c")
    assert excinfo.value.code == grpc.StatusCode.RESOURCE_EXHAUSTED
    assert "retry after" in excinfo.value.message
    small_sem.release()
    small_sem.release()


def test_admit_decorator_releases_on_success_and_error(small_sem):
    @server._admit_compute
    def ok(self, request, context):
        return "ok"

    @server._admit_compute
    def boom(self, request, context):
        raise ValueError("boom")

    assert ok(None, None, None) == "ok"
    with pytest.raises(ValueError):
        boom(None, None, None)
    # Both slots are free again after success and after an exception.
    assert small_sem.acquire(blocking=False) is True
    assert small_sem.acquire(blocking=False) is True
    assert small_sem.acquire(blocking=False) is False
    small_sem.release()
    small_sem.release()


def test_run_experiment_fails_fast_when_saturated(small_sem):
    servicer = server.QuantumBridgeServicer()

    class Req:
        spec_json = '{"kind": "vqe", "molecule": "H2"}'
        session_id = ""

    assert small_sem.acquire(blocking=False) is True
    assert small_sem.acquire(blocking=False) is True
    started = time.perf_counter()
    res = servicer.RunExperiment(Req(), None)
    elapsed = time.perf_counter() - started
    assert res.ok is False
    assert "saturated" in res.error_message
    assert elapsed < 0.05, elapsed
    small_sem.release()
    small_sem.release()


def test_control_latency_stays_low_under_24_slow_compute_calls(small_sem):
    """Mirror of the acceptance probe: 24 slow calls, control p99 < 50 ms."""
    small_sem.release()
    small_sem.release()  # let the test own admission through _admission only
    gate = threading.Barrier(72)
    latencies: list[float] = []
    lock = threading.Lock()

    def slow_compute():
        gate.wait()
        try:
            with server._admission(None, "RunExperiment"):
                # A slow experiment keeps the slot for 400 ms.
                time.sleep(0.4)
        except server.ComputeSaturated:
            return

    servicer = server.QuantumBridgeServicer()

    class StatusReq:
        job_id = "missing-job"
        caller_session_id = ""
        caller_tenant_id = ""

    # Warm the persisted job-store cache exactly as a live daemon has before a
    # burst (the first read parses the JSONL log; the contract is steady-state).
    servicer.QuantumJobStatus(StatusReq(), None)

    def control_probe():
        gate.wait()
        started = time.perf_counter()
        # A real control RPC: read-only status must not queue behind compute.
        servicer.QuantumJobStatus(StatusReq(), None)
        elapsed = time.perf_counter() - started
        with lock:
            latencies.append(elapsed)

    compute_threads = [threading.Thread(target=slow_compute) for _ in range(24)]
    control_threads = [threading.Thread(target=control_probe) for _ in range(48)]
    for t in compute_threads + control_threads:
        t.start()
    for t in compute_threads + control_threads:
        t.join(2)
    # 4 of 24 compute calls got the two slots at a time; the rest failed fast
    # at the barrier-free admission and completed immediately.
    latencies.sort()
    p99 = latencies[int(len(latencies) * 0.99) - 1]
    assert p99 < 0.05, p99
