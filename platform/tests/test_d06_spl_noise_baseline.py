"""D-06: SPL noise learning is deferrable and PEC has a real raw baseline.

The estimator ran only one PUB (mitigated), so PEC's ``raw_unmitigated_energy``
was always None and no paired difference CI existed; ``.result()`` also blocked
the RPC on both vendor jobs. This test injects deterministic factories only.
"""

from __future__ import annotations

import sys
from pathlib import Path

from qiskit import QuantumCircuit

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from kubona.mitigation.spl_noise import run_estimator_spl_mitigation  # noqa: E402


class _Opts:
    def __init__(self):
        self.default_precision = None
        self.dynamical_decoupling = type("DD", (), {"enable": False, "sequence_type": "", "scheduling_method": ""})()
        self.twirling = type(
            "TW", (), {"enable_gates": False, "enable_measure": False, "num_randomizations": 0, "strategy": ""}
        )()
        self.resilience = type(
            "RES",
            (),
            {
                "pec_mitigation": False,
                "zne_mitigation": False,
                "measure_mitigation": False,
                "layer_noise_model": None,
                "pec": type("PEC", (), {"max_overhead": 0.0})(),
                "zne": type(
                    "ZNE", (), {"amplifier": "", "noise_factors": [], "extrapolator": []}
                )(),
            },
        )()


class _Pub:
    def __init__(self, evs, stds):
        self.data = type("Data", (), {"evs": evs, "stds": stds})()
        self.metadata = {}


class _Job:
    def __init__(self, job_id, pub, state):
        self._id = job_id
        self._pub = pub
        self._state = state
        self.result_called = False

    def job_id(self):
        return self._id

    def result(self):
        self.result_called = True
        self._state["results"] += 1
        return [_Pub(*self._pub)]


class _Estimator:
    def __init__(self, state):
        self.options = _Opts()
        self._state = state

    def run(self, pubs):
        self._state["runs"] += 1
        pec = bool(getattr(self.options.resilience, "pec_mitigation", False))
        evs, stds = (0.5, 0.02) if pec else (1.0, 0.01)
        return _Job(f"est-{self._state['runs']}", (evs, stds), self._state)


def _run(**kwargs):
    state = {"results": 0, "runs": 0}

    class NLJob:
        def __init__(self):
            self.result_called = False

        def job_id(self):
            return "nl-1"

        def result(self):
            self.result_called = True
            state["results"] += 1
            layer = type(
                "Layer",
                (),
                {"error": type("Err", (), {"gamma": lambda self: 1.2, "rates": [0.001]})()},
            )()
            return [layer]

    class Learner:
        def __init__(self, backend):
            self.job = NLJob()

        def run(self, circuits):
            return self.job

    qc = QuantumCircuit(2)
    qc.h(0)
    qc.cx(0, 1)
    coeffs = {"II": 0.0, "ZZ": 1.0}
    out = run_estimator_spl_mitigation(
        qc,
        coeffs,
        method="PEC",
        noise_learner_factory=Learner,
        estimator_factory=lambda backend: _Estimator(state),
        service_factory=lambda: type(
            "Svc", (), {"backend": lambda self, name: type("B", (), {"name": "ibm_mock"})()}
        )(),
        **kwargs,
    )
    return out, state


def test_pec_has_explicit_raw_baseline_and_paired_ci():
    out, state = _run()
    assert out["ok"] is True
    assert out["raw_unmitigated_energy"] == 1.0
    assert out["raw_unmitigated_uncertainty"] == 0.01
    # Two estimator jobs: baseline plus mitigated.
    assert state["runs"] == 2
    assert out["baseline_estimator_job_id"] == "est-1"
    assert out["estimator_job_id"] == "est-2"
    assert out["difference_ha"] == -0.5
    assert out["difference_ci95_ha"] > 0
    assert out["difference_significant"] is True
    assert out["hardware_job_ids"] == ["nl-1", "est-1", "est-2"]


def test_deferred_returns_after_noise_learning_without_blocking():
    out, state = _run(deferred=True)
    assert out["deferred"] is True
    assert out["stage"] == "noise_learning"
    assert out["noise_learner_job_id"] == "nl-1"
    # Only the noise-learner job was submitted; no result was read.
    assert state["runs"] == 0
