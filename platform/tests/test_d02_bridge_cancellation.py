"""D-02: cooperative cancellation of long-running compute.

Before this contract the bridge only checked ``context.is_active()`` before a
job started; a 100-iteration VQE kept running (and kept its compute slot)
after the caller cancelled. These tests pin prompt abort and slot release.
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

import experiments  # noqa: E402
import server  # noqa: E402


class Abort(Exception):
    def __init__(self, code, message):
        self.code = code
        self.message = message


class CancellableContext:
    def __init__(self):
        self.callbacks = []
        self.aborted = None

    def add_callback(self, cb):
        self.callbacks.append(cb)

    def is_active(self):
        return True

    def abort(self, code, message):
        self.aborted = code
        raise Abort(code, message)

    def fire_cancel(self):
        for cb in list(self.callbacks):
            cb()


def test_vqe_optimizer_aborts_promptly_on_cancel():
    event = threading.Event()
    timer = threading.Timer(0.05, event.set)
    timer.start()
    started = time.perf_counter()
    try:
        with pytest.raises(experiments.ExperimentCancelled):
            experiments.run_vqe(
                molecule="H2", bond_distance=0.735, layers=2, shots=128,
                max_iterations=1000, cancel_event=event,
            )
    finally:
        timer.cancel()
    elapsed = time.perf_counter() - started
    assert elapsed < 0.5, elapsed


def test_run_experiment_aborts_cancelled_and_releases_slot(monkeypatch):
    sem = threading.Semaphore(1)
    monkeypatch.setattr(server, "_HEAVY_COMPUTE_SEM", sem)
    context = CancellableContext()

    class Req:
        spec_json = (
            '{"kind": "vqe", "molecule": "H2", "bond_distance": 0.735,'
            ' "layers": 2, "shots": 128, "max_iterations": 1000}'
        )
        session_id = ""

    timer = threading.Timer(0.05, context.fire_cancel)
    timer.start()
    started = time.perf_counter()
    try:
        with pytest.raises(Abort) as excinfo:
            server.QuantumBridgeServicer().RunExperiment(Req(), context)
    finally:
        timer.cancel()
    elapsed = time.perf_counter() - started
    assert excinfo.value.code == grpc.StatusCode.CANCELLED
    assert elapsed < 0.5, elapsed
    # The compute slot is released on the cancellation path.
    assert sem.acquire(blocking=False) is True
    sem.release()
