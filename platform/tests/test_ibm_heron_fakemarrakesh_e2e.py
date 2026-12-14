"""Zero-spend IBM Heron Hardware-in-the-Loop (FakeMarrakesh 156-qubit) E2E suite (IBM-17).

Exercises QiskitProvider, Qiskit Runtime v2 SamplerV2, SPL NoiseLearner accounting,
and QEC hardware execution directly against Qiskit's real 156-qubit FakeMarrakesh
heavy-hex backend at strictly $0.00 live QPU spend.
"""
from __future__ import annotations

import sys
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pytest
from qiskit import QuantumCircuit, qasm2
from qiskit.transpiler.preset_passmanagers import generate_preset_pass_manager
from qiskit_ibm_runtime import SamplerV2
from qiskit_ibm_runtime.fake_provider import FakeMarrakesh

from kubona.mitigation.spl_noise import run_estimator_spl_mitigation
from kubona.providers.base import ProviderError
from kubona.providers.qiskit_provider import (
    IBM_PAYG_LIST_USD_PER_SEC,
    QiskitProvider,
    _extract_pub_counts,
)
from kubona.schema import load_provider

PLATFORM_DIR = Path(__file__).resolve().parents[1]
BRIDGE_DIR = PLATFORM_DIR / "bridge"


BELL_QASM_CREG_C = """OPENQASM 2.0;
include "qelib1.inc";
qreg q[2];
creg c[2];
h q[0];
cx q[0], q[1];
measure q[0] -> c[0];
measure q[1] -> c[1];
"""

MULTI_REG_QASM = """OPENQASM 2.0;
include "qelib1.inc";
qreg q[2];
creg syn[1];
creg dat[1];
h q[0];
cx q[0], q[1];
measure q[0] -> syn[0];
measure q[1] -> dat[0];
"""

REP3_QEC_QASM = """OPENQASM 2.0;
include "qelib1.inc";
qreg q[3];
creg c[3];
cx q[0], q[1];
cx q[1], q[2];
measure q[0] -> c[0];
measure q[1] -> c[1];
measure q[2] -> c[2];
"""


class _FakeIBMService:
    """Zero-spend IBM Runtime service stub backed by real 156q FakeMarrakesh."""

    def __init__(
        self,
        *,
        instances: list[dict[str, Any]] | None = None,
        active_crn: str = "crn:v1:bluemix:public:quantum-computing:us-east:a/open::",
        usage_dict: dict[str, Any] | None = None,
    ) -> None:
        self._backend = FakeMarrakesh()
        self._instances = instances or [
            {"crn": active_crn, "name": "kubona-open", "plan": "open", "pricing_type": "free"},
        ]
        self._active_crn = active_crn
        self._usage = usage_dict if usage_dict is not None else {
            "usage_consumed_seconds": 12.0,
            "usage_limit_seconds": 600.0,
        }
        self._jobs: dict[str, Any] = {}

    def active_instance(self) -> str:
        return self._active_crn

    def instances(self) -> list[dict[str, Any]]:
        return list(self._instances)

    def usage(self) -> dict[str, Any]:
        return dict(self._usage)

    def backend(self, _name: str | None = None) -> FakeMarrakesh:
        return self._backend

    def least_busy(self, **_kwargs: Any) -> FakeMarrakesh:
        return self._backend

    def backends(self, **_kwargs: Any) -> list[FakeMarrakesh]:
        return [self._backend]

    def job(self, job_id: str) -> Any:
        return self._jobs[job_id]


def test_fakemarrakesh_non_meas_and_multi_register_counts() -> None:
    """IBM-03: SamplerV2(mode=FakeMarrakesh()) with creg c[2] & multi-reg never crashes on .meas."""
    backend = FakeMarrakesh()
    pm = generate_preset_pass_manager(backend=backend, optimization_level=1, seed_transpiler=7)
    sampler = SamplerV2(mode=backend)

    isa_c = pm.run(qasm2.loads(BELL_QASM_CREG_C))
    isa_multi = pm.run(qasm2.loads(MULTI_REG_QASM))
    res = sampler.run([isa_c, isa_multi], shots=256).result()

    assert not hasattr(res[0].data, "meas")
    counts_c = _extract_pub_counts(res[0])
    assert sum(counts_c.values()) == 256
    assert all(len(bs) == 2 for bs in counts_c)

    counts_multi = _extract_pub_counts(res[1])
    assert sum(counts_multi.values()) == 256
    assert all(len(bs) == 2 for bs in counts_multi)


def test_active_instance_payg_vs_open_plan_billing(monkeypatch: pytest.MonkeyPatch) -> None:
    """IBM-02: Multi-instance accounts match active_instance(); PAYG bills $1.60/s, Open bills $0."""
    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-fake-token")
    open_crn = "crn:v1:bluemix:public:quantum-computing:us-east:a/open::"
    payg_crn = "crn:v1:bluemix:public:quantum-computing:us-east:a/payg::"
    instances = [
        {"crn": open_crn, "name": "open-inst", "plan": "open", "pricing_type": "free"},
        {"crn": payg_crn, "name": "payg-inst", "plan": "payg", "pricing_type": "per_second"},
    ]

    payg_svc = _FakeIBMService(instances=instances, active_crn=payg_crn)
    prov_payg = QiskitProvider(load_provider("ibm-qiskit"), backend_name="fake_marrakesh")
    prov_payg._detect_plan(payg_svc)
    assert prov_payg._plan == "payg"
    assert prov_payg._actual_usd(10.0) == pytest.approx(10.0 * IBM_PAYG_LIST_USD_PER_SEC)

    open_svc = _FakeIBMService(instances=instances, active_crn=open_crn)
    prov_open = QiskitProvider(load_provider("ibm-qiskit"), backend_name="fake_marrakesh")
    prov_open._detect_plan(open_svc)
    assert prov_open._plan == "open"
    assert prov_open._actual_usd(10.0) == 0.0

    # Zero-spend account_status reports live plan, quota, and FakeMarrakesh backend.
    status = prov_payg.account_status(service_factory=lambda _t: payg_svc)
    assert status["ok"] is True
    assert status["plan"] == "payg"
    assert status["is_free_plan"] is False
    assert status["per_second_usd"] == pytest.approx(IBM_PAYG_LIST_USD_PER_SEC)
    assert status["usage_remaining_seconds"] == pytest.approx(588.0)
    assert any(b["name"] == "fake_marrakesh" for b in status["backends"])


def test_submit_batch_quota_dry_run_and_session_guards(monkeypatch: pytest.MonkeyPatch) -> None:
    """IBM-04, IBM-14, IBM-19: Quota guard fails closed, dry_run=True spends $0, Open Plan refuses Session."""
    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-fake-token")
    prov = QiskitProvider(load_provider("ibm-qiskit"), backend_name="fake_marrakesh")

    # 1. Quota exhausted -> fail closed BEFORE any QPU submission
    low_quota_svc = _FakeIBMService(
        usage_dict={"usage_consumed_seconds": 599.5, "usage_limit_seconds": 600.0},
    )
    with pytest.raises(ProviderError, match="IBM_QUOTA_EXCEEDED"):
        prov.submit_batch(
            [BELL_QASM_CREG_C],
            shots=512,
            seed=7,
            service_factory=lambda _t: low_quota_svc,
        )

    # 2. Zero-spend ISA dry_run=True succeeds even on low quota and returns ISA telemetry
    dry = prov.submit_batch(
        [BELL_QASM_CREG_C],
        shots=512,
        seed=7,
        dry_run=True,
        service_factory=lambda _t: low_quota_svc,
    )
    assert dry["dry_run"] is True
    assert dry["backend"] == "fake_marrakesh"
    assert dry["isa_two_qubit_gates"] >= 1
    assert dry["isa_depth"] >= 1
    assert isinstance(dry["physical_layout"], list) and len(dry["physical_layout"]) == 2
    assert dry["actual_usd"] == 0.0

    # 3. Open Plan strictly refuses Session mode (IBM-19)
    open_svc = _FakeIBMService()
    with pytest.raises(ProviderError, match="Session mode is forbidden on Open Plan"):
        prov.submit_batch(
            [BELL_QASM_CREG_C],
            shots=256,
            seed=7,
            use_session=True,
            service_factory=lambda _t: open_svc,
        )


def test_run_qec_hardware_on_fakemarrakesh(monkeypatch: pytest.MonkeyPatch) -> None:
    """IBM-10: run_qec_hardware executes syndrome circuit on FakeMarrakesh and returns Wilson CI."""
    if str(BRIDGE_DIR) not in sys.path:
        sys.path.insert(0, str(BRIDGE_DIR))
    import experiments

    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-fake-token")
    svc = _FakeIBMService()
    real_submit = QiskitProvider.submit_batch

    def _submit_with_fake(self: QiskitProvider, *args: Any, **kwargs: Any) -> dict[str, Any]:
        kwargs["service_factory"] = lambda _t: svc
        return real_submit(self, *args, **kwargs)

    monkeypatch.setattr(QiskitProvider, "submit_batch", _submit_with_fake)

    out = experiments.run_qec_hardware(
        code_name="rep_3_1_3",
        n=3,
        k=1,
        d=3,
        rounds=2,
        shots=512,
        seed=11,
        decoder="pymatching",
        backend="fake_marrakesh",
        qasm=REP3_QEC_QASM,
        deferred=False,
    )
    assert out["success"] is True
    assert out["kind"] == "qec_hardware"
    assert out["hardware"] is True
    assert out["shots"] == 512
    assert 0.0 <= out["logical_error_rate"] <= 1.0
    assert out["ci_low"] <= out["logical_error_rate"] <= out["ci_high"]
    assert out["actual_usd"] == 0.0


def test_spl_pec_overhead_exceeded_preserves_noise_learner_usage(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    """IBM-06: PEC_OVERHEAD_EXCEEDED preserves NoiseLearner job ID, usage_seconds, and actual_usd."""
    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-fake-token")
    payg_crn = "crn:v1:bluemix:public:quantum-computing:us-east:a/payg::"
    svc = _FakeIBMService(
        instances=[{"crn": payg_crn, "name": "payg", "plan": "payg", "pricing_type": "per_second"}],
        active_crn=payg_crn,
    )

    class _FakeNoiseLearnerJob:
        def job_id(self) -> str:
            return "nl-heron-test-001"

        def usage(self) -> float:
            return 4.5

        def result(self) -> list[Any]:
            # Single layer with high rates -> gamma >> max_overhead=2.0
            error = SimpleNamespace(rates=[0.9, 0.9, 0.9, 0.9])
            return [SimpleNamespace(error=error)]

    class _FakeNoiseLearner:
        def __init__(self, _backend: Any) -> None:
            self.options = SimpleNamespace(max_execution_time=None)

        def run(self, _circuits: list[Any]) -> _FakeNoiseLearnerJob:
            return _FakeNoiseLearnerJob()

    qc = QuantumCircuit(2)
    qc.h(0)
    qc.cx(0, 1)

    res = run_estimator_spl_mitigation(
        qc,
        {"II": -0.5, "ZZ": 0.25},
        method="PEC",
        backend_name="fake_marrakesh",
        max_overhead=2.0,
        service_factory=lambda: svc,
        noise_learner_factory=lambda b: _FakeNoiseLearner(b),
    )
    assert res["ok"] is False
    assert "PEC_OVERHEAD_EXCEEDED" in res["error"]
    assert res["hardware_job_id"] == "nl-heron-test-001"
    assert res["noise_learner_job_id"] == "nl-heron-test-001"
    assert res["usage_seconds"] == pytest.approx(4.5)
    assert res["actual_usd"] == pytest.approx(4.5 * IBM_PAYG_LIST_USD_PER_SEC)


def test_deferred_submit_and_poll_merges_counts(
    monkeypatch: pytest.MonkeyPatch,
    tmp_path: Path,
) -> None:
    """IBM-01: wait_for_result=False returns immediately with deferred=True and poll_hardware_job settles."""
    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-fake-token")
    monkeypatch.setenv("KUBONA_VENDOR_STATE_DIR", str(tmp_path))

    svc = _FakeIBMService()
    prov = QiskitProvider(load_provider("ibm-qiskit"), backend_name="fake_marrakesh")

    # Wrap FakeMarrakesh SamplerV2 job so service.job(jid) can resolve it on poll
    orig_run = SamplerV2.run

    def _capturing_run(self: Any, pubs: Any, *args: Any, **kwargs: Any) -> Any:
        job = orig_run(self, pubs, *args, **kwargs)
        svc._jobs[job.job_id()] = job
        return job

    monkeypatch.setattr(SamplerV2, "run", _capturing_run)

    deferred = prov.submit_batch(
        [BELL_QASM_CREG_C],
        shots=256,
        seed=13,
        wait_for_result=False,
        service_factory=lambda _t: svc,
    )
    assert deferred["deferred"] is True
    assert deferred["status"] == "queued"
    jid = deferred["hardware_job_id"]
    assert isinstance(jid, str) and len(jid) > 0

    # Wait deterministically for the async FakeMarrakesh background job to finish
    # without mutating/decoding its result (slow 2-core CI runners can exceed 15s
    # for 156q Aer backend simulation) before exercising poll_hardware_job.
    svc._jobs[jid].wait_for_final_state(timeout=60)

    polled = prov.poll_hardware_job(jid, service_factory=lambda _t: svc)
    assert polled["status"] == "completed"
    res_obj = polled["result"]
    counts_list = res_obj.get("counts_per_circuit") or res_obj.get("pub_counts")
    assert isinstance(counts_list, list) and len(counts_list) == 1
    assert sum(counts_list[0].values()) == 256
    assert sum(res_obj["counts"].values()) == 256
