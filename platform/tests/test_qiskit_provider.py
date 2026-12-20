"""Qiskit/Aer as a development provider — open-source, no credentials.

Answers the maintainer direction: "we can test with Qiskit while we're
developing." Runs the governed chain (session -> preflight -> submit -> result
-> provenance) over the QiskitProvider (AerSimulator), the same path a real
IBM backend will take once credentials exist.
"""

import json
import os
import sys

import pytest

qiskit = pytest.importorskip("qiskit")

from kubona.circuits import parse_qasm2
from kubona.providers import get_provider
from kubona.schema import load_all_providers


def test_qiskit_provider_submits_bell():
    provider = get_provider("qiskit-aer-simulator")
    circuit = parse_qasm2("OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0],q[1];")
    res = provider.submit(circuit, shots=2048, seed=42)
    assert set(res["counts"]) <= {"00", "11"}
    assert sum(res["counts"].values()) == 2048


def test_qiskit_provider_in_registry():
    caps = load_all_providers()
    assert caps["qiskit-aer-simulator"].status == "GA"
    assert caps["qiskit-aer-simulator"].pricing.model == "free"


@pytest.mark.asyncio
async def test_gateway_chain_over_qiskit():
    """The P1-style chain (cost -> execution -> provenance) on the Qiskit provider.

    NOTE: mcp 2.0's stdio client hangs when closing one of several concurrently
    open sessions (upstream quirk); tests use one session at a time, and the
    execution server is held open only for submit + get_result (its job store is
    per-process, mirroring the stateless-server/session model).
    """
    from mcp import ClientSession, StdioServerParameters
    from mcp.client.stdio import stdio_client

    ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    BELL = "OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0],q[1];"

    async def one_call(module, tool, args):
        params = StdioServerParameters(command=sys.executable, args=["-m", module],
                                       cwd=ROOT, env={**os.environ, "PYTHONPATH": ROOT})
        async with stdio_client(params) as (read, write):
            async with ClientSession(read, write) as session:
                await session.initialize()
                result = await session.call_tool(tool, args)
                return json.loads(result.content[0].text)

    async def exec_chain(calls):
        """Multiple calls on ONE execution-server session (per-process job state)."""
        params = StdioServerParameters(command=sys.executable, args=["-m", "kubona.mcp.servers.execution"],
                                       cwd=ROOT, env={**os.environ, "PYTHONPATH": ROOT})
        client = stdio_client(params)
        read, write = await client.__aenter__()
        session = ClientSession(read, write)
        await session.__aenter__()
        await session.initialize()
        try:
            out = []
            for tool, args in calls:
                result = await session.call_tool(tool, args)
                out.append(json.loads(result.content[0].text))
            return out
        finally:
            await session.__aexit__(None, None, None)
            await client.__aexit__(None, None, None)

    async def exec_chain_submit_result(bell: str, sid: str):
        """submit_job then get_result on the same execution-server session."""
        params = StdioServerParameters(command=sys.executable, args=["-m", "kubona.mcp.servers.execution"],
                                       cwd=ROOT, env={**os.environ, "PYTHONPATH": ROOT})
        client = stdio_client(params)
        read, write = await client.__aenter__()
        session = ClientSession(read, write)
        await session.__aenter__()
        await session.initialize()
        try:
            r1 = await session.call_tool("submit_job", {
                "circuit_qasm": bell, "provider": "qiskit-aer-simulator", "shots": 2048,
                "session_id": sid, "seed": 42})
            job = json.loads(r1.content[0].text)
            r2 = await session.call_tool("get_result", {"job_id": job["job_id"]})
            return job, json.loads(r2.content[0].text)
        finally:
            await session.__aexit__(None, None, None)
            await client.__aexit__(None, None, None)

    # 1. cost server: create session + preflight (one-shot)
    sess = await one_call("kubona.mcp.servers.cost", "create_session",
                          {"name": "qiskit-dev", "owner": "researcher", "budget_ceiling_usd": 100.0})
    est = await one_call("kubona.mcp.servers.cost", "estimate_cost",
                         {"circuit_qasm": BELL, "provider": "qiskit-aer-simulator", "shots": 2048,
                          "session_id": sess["session_id"]})
    assert est["preflight_ok"] is True

    # 2. execution server: submit + get_result on ONE session (job store is per-process)
    job, result = await exec_chain_submit_result(BELL, sess["session_id"])
    assert job["ok"] and job["status"] == "completed", job
    assert result["ok"] and set(result["result"]["counts"]) <= {"00", "11"}

    # 3. provenance server: record + chain check (one-shot)
    rec = await one_call("kubona.mcp.servers.provenance", "write_record", {
        "kind": "experiment",
        "payload": {"job_id": job["job_id"], "circuit_hash": job["circuit_hash"],
                    "provider": "qiskit-aer-simulator", "shots": 2048,
                    "results": result["result"]["counts"], "cost_usd": 0.0}})
    assert rec["chain_ok"] is True


def test_calibration_snapshot_parsing_skips_missing_and_measurement():
    from types import SimpleNamespace
    from datetime import datetime, timezone
    from kubona.providers.qiskit_provider import _snapshot_from_properties

    class Props:
        qubits = [None, None]
        last_update_date = datetime(2026, 10, 27, 12, 0, tzinfo=timezone.utc)
        gates = [
            SimpleNamespace(name="sx0", qubits=[0], parameters=[SimpleNamespace(value=0.0002)]),
            SimpleNamespace(name="x1", qubits=[1], parameters=[SimpleNamespace(value=0.0004)]),
            SimpleNamespace(name="xslow0", qubits=[0], parameters=[SimpleNamespace(value=0.9)]),
            SimpleNamespace(name="measure0", qubits=[0], parameters=[SimpleNamespace(value=0.9)]),
            SimpleNamespace(name="cz0_1", qubits=[0, 1], parameters=[SimpleNamespace(value=0.003)]),
        ]

        def t1(self, q):
            return {0: 100e-6, 1: 200e-6}[q]

        def t2(self, q):
            if q == 1:
                raise RuntimeError("missing T2")
            return 90e-6

        def readout_error(self, q):
            return 0.01

    snap = _snapshot_from_properties(Props(), "ibm_fez")
    assert snap["t1_us"] == 150.0  # median over available
    assert snap["t2_us"] == 90.0
    assert snap["single_qubit_error"] == pytest.approx(0.0003)
    assert snap["two_qubit_error"] == pytest.approx(0.003)
    assert snap["source"] == "backend-properties:ibm_fez"
    assert snap["calibrated_at"].startswith("2026-10-27T12:00:00")


def test_max_execution_time_is_bounded(monkeypatch):
    from kubona.providers import get_provider
    p = get_provider("ibm-qiskit")
    monkeypatch.delenv("KUBONA_IBM_MAX_EXECUTION_SECONDS", raising=False)
    assert p._max_execution_seconds() == 600
    monkeypatch.setenv("KUBONA_IBM_MAX_EXECUTION_SECONDS", "0")
    assert p._max_execution_seconds() == 1
    monkeypatch.setenv("KUBONA_IBM_MAX_EXECUTION_SECONDS", "999999")
    assert p._max_execution_seconds() == 10800
    monkeypatch.setenv("KUBONA_IBM_MAX_EXECUTION_SECONDS", "nonsense")
    assert p._max_execution_seconds() == 600


def test_ibm_job_limits_are_checked_locally():
    from types import SimpleNamespace
    from qiskit import QuantumCircuit
    from kubona.providers import get_provider

    p = get_provider("ibm-qiskit")
    backend = SimpleNamespace(num_qubits=2, name="ibm_fez")
    qc = QuantumCircuit(3)
    qc.measure_all()
    try:
        p._validate_job_limits(qc, 100, backend)
    except Exception as exc:
        assert "qubits" in str(exc)
    else:
        raise AssertionError("over-capacity circuit must be refused")
    p._validate_job_limits(QuantumCircuit(2), 100, backend)


def test_ibm_transpile_produces_isa_circuit():
    from qiskit import QuantumCircuit
    from qiskit_ibm_runtime.fake_provider import FakeManilaV2
    from kubona.providers import get_provider

    qc = QuantumCircuit(2)
    qc.h(0)
    qc.cx(0, 1)
    qc.measure_all()
    isa = get_provider("ibm-qiskit")._transpile_for_backend(qc, FakeManilaV2())
    assert "measure" in isa.count_ops()
    assert set(isa.count_ops()) - {"barrier"} <= set(FakeManilaV2().operation_names)


def test_layout_summary_records_logical_to_physical():
    from qiskit import QuantumCircuit
    from qiskit_ibm_runtime.fake_provider import FakeManilaV2
    from kubona.providers import get_provider

    qc = QuantumCircuit(2)
    qc.h(0)
    qc.cx(0, 1)
    qc.measure_all()
    p = get_provider("ibm-qiskit")
    isa = p._transpile_for_backend(qc, FakeManilaV2())
    layout = p._layout_summary(qc, isa)
    assert layout and set(layout["initial"]) == {"0", "1"}
    assert all(isinstance(v, int) for v in layout["initial"].values())


def test_calibrated_layout_avoids_bad_readout_pair():
    from types import SimpleNamespace
    from qiskit import QuantumCircuit
    from kubona.providers import get_provider

    class Props:
        def readout_error(self, q):
            return {0: 0.30, 1: 0.157, 2: 0.003, 3: 0.004}[q]

        def gate_error(self, gate, qubits):
            return 0.004

    backend = SimpleNamespace(
        name="ibm_test", num_qubits=4, coupling_map=[[0, 1], [1, 2], [2, 3]],
        properties=lambda: Props(),
    )
    layout = get_provider("ibm-qiskit")._calibrated_initial_layout(
        QuantumCircuit(2), backend)
    assert set(layout) == {2, 3}
    quality = get_provider("ibm-qiskit")._layout_quality(layout, backend)
    assert quality["max_readout_error"] == pytest.approx(0.004)
    assert quality["suspicious"] is False


def _fake_poll_service(status_name: str, usage_seconds, error="boom"):
    """Minimal Qiskit Runtime service/job double for poll_hardware_job."""
    from types import SimpleNamespace

    class _Job:
        def status(self):
            return SimpleNamespace(name=status_name)

        def usage(self):
            if isinstance(usage_seconds, Exception):
                raise usage_seconds
            return usage_seconds

        def error_message(self):
            return error

    class _Service:
        def job(self, hardware_job_id):
            assert hardware_job_id == "hw-1"
            return _Job()

    return lambda token: _Service()


def test_poll_failure_carries_vendor_usage(monkeypatch):
    """A failed vendor job still reports its meter: usage_seconds + priced
    actual_usd ride the failure envelope so settlement can reconcile."""
    import os

    from kubona.providers import get_provider

    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-token")
    p = get_provider("ibm-qiskit")
    out = p.poll_hardware_job("hw-1", service_factory=_fake_poll_service("Error", 120.0))
    assert out["status"] == "failed", out
    assert out["usage_seconds"] == 120.0, out
    # per-second pricing ($1.60/s, 1s minimum): 120s prices deterministically.
    assert out["actual_usd"] == round(max(1.0, 120.0) * 1.6, 6), out


def test_poll_cancel_carries_vendor_usage(monkeypatch):
    from kubona.providers import get_provider

    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-token")
    p = get_provider("ibm-qiskit")
    out = p.poll_hardware_job("hw-1", service_factory=_fake_poll_service("Cancelled", 30.0))
    assert out["status"] == "cancelled", out
    assert out["usage_seconds"] == 30.0, out
    assert out["actual_usd"] == round(max(1.0, 30.0) * 1.6, 6), out


def test_poll_failure_without_meter_reports_unknown(monkeypatch):
    """An unreadable meter leaves the envelope without usage (unknown), never
    a fabricated zero — settlement keeps the estimate loudly instead."""
    from kubona.providers import get_provider

    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-token")
    p = get_provider("ibm-qiskit")
    out = p.poll_hardware_job(
        "hw-1", service_factory=_fake_poll_service("Error", RuntimeError("meter down")))
    assert out["status"] == "failed", out
    assert "usage_seconds" not in out, out
    assert "actual_usd" not in out, out
    assert out["error"] != "", out


def test_poll_completed_result_is_json_serializable(monkeypatch):
    """Backend objects must not leak into the job store: the Go/bridge
    settlement path json-encodes the status result."""
    import json
    from types import SimpleNamespace

    from kubona.providers import get_provider

    class _Job:
        def status(self):
            return SimpleNamespace(name="DONE")

        def usage(self):
            return 2.0

        def backend(self):
            return SimpleNamespace(name="ibm_marrakesh")

        def result(self):
            meas = SimpleNamespace(get_counts=lambda: {"00": 61, "11": 39})
            return [SimpleNamespace(data=SimpleNamespace(meas=meas))]

    class _Service:
        def job(self, hardware_job_id):
            return _Job()

    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-token")
    out = get_provider("ibm-qiskit").poll_hardware_job("hw-1", service_factory=lambda token: _Service())
    assert out["status"] == "completed", out
    assert out["result"]["backend"] == "ibm_marrakesh", out
    json.dumps(out)  # must not raise (IBMBackend was not serializable)


def test_poll_open_plan_prices_free_usage_at_zero(monkeypatch):
    """Open Plan QPU time is free; the local meter must not invent $3.20."""
    from types import SimpleNamespace

    from kubona.providers import get_provider

    class _Job:
        def status(self):
            return SimpleNamespace(name="DONE")

        def usage(self):
            return 2.0

        def backend(self):
            return SimpleNamespace(name="ibm_marrakesh")

        def result(self):
            meas = SimpleNamespace(get_counts=lambda: {"00": 61, "11": 39})
            return [SimpleNamespace(data=SimpleNamespace(meas=meas))]

    class _Service:
        def instances(self):
            return [{"plan": "open", "pricing_type": "free"}]

        def job(self, hardware_job_id):
            return _Job()

    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-token")
    p = get_provider("ibm-qiskit")
    out = p.poll_hardware_job("hw-1", service_factory=lambda token: _Service())
    assert out["status"] == "completed", out
    assert out["result"]["usage_seconds"] == 2.0, out
    assert out["result"]["actual_usd"] == 0.0, out


def test_logical_catalog_device_name_is_rejected_with_real_backend_hint(monkeypatch):
    from types import SimpleNamespace
    from kubona.providers import get_provider
    from kubona.providers.base import ProviderError

    provider = get_provider("ibm-qiskit")
    # Constructor/attribute override: call resolution directly with a logical name.
    monkeypatch.setattr(provider, "_backend_name", "ibm_heron")
    try:
        provider._resolve_backend(service=SimpleNamespace(backend=lambda n: (_ for _ in ()).throw(RuntimeError("must not dial"))))
    except ProviderError as exc:
        msg = str(exc)
    else:
        raise AssertionError("logical ibm_heron catalog device must not be dialed as a provider backend")
    assert "logical fidelity catalog name" in msg
    assert "ibm_fez" in msg and "ibm_kingston" in msg
