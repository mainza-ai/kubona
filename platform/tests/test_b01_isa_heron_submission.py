"""B-01: pre-compiled hardware circuits must be submitted as valid Heron ISA.

The vnCDR rail compiles once into a logical-width virtual-RZ template and
serialises it through QASM2 (``sx`` -> ``rx(pi/2)``). Before this contract the
provider forwarded that QASM verbatim with ``already_transpiled=True``: the
sampler received a 2/4-qubit non-ISA circuit (wrong width, ``rx`` instead of
``sx``) and the vendor rejected it. These tests pin the completed contract with
a mock 156-qubit Heron ``BackendV2``-style target; no vendor call happens.
"""

from __future__ import annotations

import math
import sys
import types

import pytest
from qiskit import QuantumCircuit, qasm2
from qiskit.circuit.library import CZGate, RZGate, SXGate, XGate
from qiskit.transpiler import Target

from kubona.providers.base import ProviderError
from kubona.providers.qiskit_provider import QiskitProvider
from kubona.schema import load_provider

HERON_QUBITS = 156
HERON_OPS = {"cz", "sx", "x", "rz", "barrier", "measure"}
LAYOUT = [10, 11, 12, 13]


def _heron_backend():
    target = Target(num_qubits=HERON_QUBITS)
    target.add_instruction(SXGate(), {(i,): None for i in range(HERON_QUBITS)})
    target.add_instruction(XGate(), {(i,): None for i in range(HERON_QUBITS)})
    target.add_instruction(RZGate(0.0), {(i,): None for i in range(HERON_QUBITS)})
    target.add_instruction(
        CZGate(), {(i, i + 1): None for i in range(HERON_QUBITS - 1)}
    )
    return types.SimpleNamespace(
        name="ibm_heron_mock",
        num_qubits=HERON_QUBITS,
        target=target,
        properties=lambda: None,
    )


@pytest.fixture
def heron_runtime(monkeypatch):
    """Stub Runtime whose sampler records the exact PUBs submitted."""
    captured: dict[str, object] = {"pubs": []}
    backend = _heron_backend()

    def _service(**kwargs):
        return types.SimpleNamespace(
            backend=lambda name: backend,
            instances=lambda: [],
        )

    def _sampler(mode=None, backend=None):
        def run(circuits, shots=None):
            captured["pubs"].append(list(circuits))
            captured["shots"] = shots

            class Pub:
                def get_counts(self):
                    return {"0000": 64, "1111": 64}

            def result():
                return tuple(
                    types.SimpleNamespace(data=types.SimpleNamespace(meas=Pub()))
                    for _ in circuits
                )

            class Job:
                def job_id(self):
                    return "ibm-mock-b01"

                def result(self):
                    return result()

            return Job()

        return types.SimpleNamespace(run=run)

    mod = types.ModuleType("qiskit_ibm_runtime")
    mod.QiskitRuntimeService = _service
    mod.SamplerV2 = _sampler
    exec_mod = types.ModuleType("qiskit_ibm_runtime.executor_sampler")
    exec_mod.Sampler = lambda mode=None, backend=None: _sampler(mode=mode, backend=backend)
    mod.executor_sampler = exec_mod
    monkeypatch.setitem(sys.modules, "qiskit_ibm_runtime", mod)
    monkeypatch.setitem(sys.modules, "qiskit_ibm_runtime.executor_sampler", exec_mod)
    monkeypatch.setenv("KUBONA_IBM_QISKIT_TOKEN", "test-token")
    return captured


def _rz_template(theta: float) -> str:
    qc = QuantumCircuit(len(LAYOUT))
    qc.rx(math.pi / 2, 0)
    qc.rz(theta, 0)
    qc.cz(0, 1)
    qc.rz(0.25, 1)
    qc.rx(math.pi / 2, 2)
    qc.cz(2, 3)
    qc.rz(-0.1, 3)
    qc.barrier()
    qc.measure_all()
    return qasm2.dumps(qc)


def _counts(circuit) -> tuple[int, int, int]:
    ops = circuit.count_ops()
    two_q = sum(1 for inst in circuit.data if len(inst.qubits) == 2)
    one_q = int(ops.get("sx", 0) + ops.get("x", 0))
    return int(circuit.depth()), two_q, one_q


def test_vncdr_isas_are_full_width_and_parity_preserved(heron_runtime):
    provider = QiskitProvider(load_provider("ibm-qiskit"), backend_name="ibm_heron_mock")
    qasms = [_rz_template(t) for t in (0.1, 0.3, 0.5, 0.7)]

    out = provider.submit_batch(
        qasms, shots=128, seed=7, already_transpiled=True, initial_layout=LAYOUT
    )

    assert out["hardware_job_id"] == "ibm-mock-b01"
    assert len(out["counts"]) == len(qasms)
    pubs = heron_runtime["pubs"][0]
    assert len(pubs) == len(qasms)
    parities = set()
    for circuit in pubs:
        assert circuit.num_qubits == HERON_QUBITS
        names = {str(inst.operation.name) for inst in circuit.data}
        assert names <= HERON_OPS, names
        # Every operation stayed on the compiled physical layout (no routing).
        used = {circuit.find_bit(q).index for inst in circuit.data for q in inst.qubits}
        assert used <= set(LAYOUT), used
        parities.add(_counts(circuit))
    # 4-way structural parity: depth, 2Q and 1Q pulses identical for the target
    # and every training circuit — the whole point of the ISA-RZ template.
    assert len(parities) == 1, parities
    assert out["layout"]["physical_qubits"] == LAYOUT


def test_already_transpiled_refuses_non_native_gates(heron_runtime):
    provider = QiskitProvider(load_provider("ibm-qiskit"), backend_name="ibm_heron_mock")
    qc = QuantumCircuit(2)
    qc.h(0)
    qc.cx(0, 1)
    qc.measure_all()
    with pytest.raises(ProviderError, match="non-ISA operation"):
        provider.submit_batch(
            [qasm2.dumps(qc)], shots=128, already_transpiled=True, initial_layout=[0, 1]
        )


def test_already_transpiled_requires_a_layout_for_smaller_circuits(heron_runtime):
    provider = QiskitProvider(load_provider("ibm-qiskit"), backend_name="ibm_heron_mock")
    with pytest.raises(ProviderError, match="needs initial_layout"):
        provider.submit_batch([_rz_template(0.1)], shots=128, already_transpiled=True)


def test_vncdr_passes_the_compiled_layout_to_the_batch(monkeypatch):
    """The vnCDR rail must hand the exact template layout to the provider.

    Without this the provider cannot embed the logical-width ISA template and
    fails closed; the assertion is on the batch call, not on a vendor result.
    """
    import numpy as np

    import experiments

    captured: dict[str, object] = {}

    def fake_batch(qasm_list, shots, seed, backend=None, **_kw):
        captured["qasms"] = list(qasm_list)
        captured.update(_kw)
        rng = np.random.default_rng(seed)
        counts = []
        for _ in qasm_list:
            bits = "".join(str(int(b)) for b in rng.integers(0, 2, 4))
            counts.append({bits: shots})
        return {
            "counts": counts,
            "backend": "ibm_heron_mock",
            "hardware_job_id": "hw-b01",
            "layout": {"physical_qubits": LAYOUT},
            "calibration": {
                "per_qubit": {str(q): {"readout_error": 0.01} for q in LAYOUT},
                "readout_error": 0.02,
            },
        }

    monkeypatch.setattr(
        experiments, "_hardware_backend_and_layout", lambda qc, name: (None, LAYOUT[: int(qc.num_qubits)])
    )
    monkeypatch.setattr(experiments, "_hardware_batch", fake_batch)
    h4, fci, _ = experiments.h2_hamiltonian(0.735)
    coeffs = experiments.pauli_coefficients(h4)
    experiments.run_vqe_hardware(
        theta=[0.1] * 8,
        pauli_coefficients=coeffs,
        layers=2,
        shots=512,
        seed=7,
        bond_distance=0.735,
        fci_exact_energy=fci,
        backend="ibm_heron_mock",
        mitigation="vnCDR",
        mitigation_scales=[1, 2],
        cdr_training_circuits=6,
        enforce_power_gate=False,
    )
    assert captured.get("already_transpiled") is True
    assert captured.get("initial_layout") == LAYOUT[:2]
    assert len(captured["qasms"]) > 2
