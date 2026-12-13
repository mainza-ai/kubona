"""D-04: streaming experiment progress and mid-stream cancellation.

``StreamExperiment`` yields one frame per PES point from a worker thread, so a
client sees progress and can cancel between points. These tests use a fake
``run_pes``; no compute or vendor call happens.
"""

from __future__ import annotations

import sys
import threading
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
for path in (ROOT, ROOT / "bridge"):
    if str(path) not in sys.path:
        sys.path.insert(0, str(path))

import experiments  # noqa: E402
import server  # noqa: E402


class Req:
    spec_json = '{"kind":"pes","molecule":"H2","r_min":0.5,"r_max":1.5,"steps":3}'
    session_id = "s"


class Context:
    def __init__(self, active_checks=None):
        self.callbacks = []
        self.active_checks = active_checks
        self.checks = 0

    def add_callback(self, cb):
        self.callbacks.append(cb)

    def is_active(self):
        self.checks += 1
        if self.active_checks is None:
            return True
        return self.checks <= self.active_checks

    def abort(self, code, message):
        raise RuntimeError(message)


def test_stream_yields_started_points_and_completion(monkeypatch):
    def fake_run_pes(**kwargs):
        cb = kwargs["progress_cb"]
        cb({"stage": "started", "progress": 0.0})
        for i in range(3):
            cb({"stage": "point", "progress": (i + 1) / 3.0, "result_json": '{"energy": -1.1}'})
        return {
            "success": True,
            "kind": "pes",
            "result_version": "experiment-result-v1",
            "points": [{"bond_distance": 0.5, "energy": -1.1, "fci_exact_energy": -1.137}],
        }

    monkeypatch.setattr(experiments, "run_pes", fake_run_pes)
    events = list(server.QuantumBridgeServicer().StreamExperiment(Req(), Context()))
    stages = [e.stage for e in events]
    assert stages == ["started", "point", "point", "point", "completed"], stages
    assert [e.sequence for e in events] == [1, 2, 3, 4, 5]
    assert all(e.progress >= 0 for e in events)
    assert events[-1].result_json.startswith("{")


def test_stream_cancel_midway_sets_cooperative_event(monkeypatch):
    seen_cancel = {"set": False, "points": 0}

    def fake_run_pes(**kwargs):
        cb = kwargs["progress_cb"]
        cancel = kwargs["cancel_event"]
        cb({"stage": "started", "progress": 0.0})
        for i in range(10):
            if cancel is not None and cancel.is_set():
                seen_cancel["set"] = True
                raise experiments.ExperimentCancelled("cancelled")
            time.sleep(0.03)
            seen_cancel["points"] += 1
            cb({"stage": "point", "progress": (i + 1) / 10.0})
        return {"success": True, "result_version": "experiment-result-v1", "points": []}

    monkeypatch.setattr(experiments, "run_pes", fake_run_pes)
    # Two active checks are the pre-loop and first iteration; then the client
    # is treated as disconnected and the generator stops.
    context = Context(active_checks=2)
    events = list(server.QuantumBridgeServicer().StreamExperiment(Req(), context))
    assert len(events) < 11
    assert seen_cancel["set"] is True
