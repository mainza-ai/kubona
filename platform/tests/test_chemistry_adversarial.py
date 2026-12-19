"""C4 adversarial VQE/circuit-backdoor audit tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import audit_vqe_circuit_result


def _clean(**extra):
    spec = {
        "qasm": 'OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\nh q[0];\ncx q[0],q[1];\n',
        "pauli_coefficients": {"ZZ": -1.0, "ZI": 0.2, "IZ": 0.2},
        "energy": -1.3,
        "measured": True,
        "claimable": False,
    }
    spec.update(extra)
    return spec


def test_clean_circuit_is_allowed_with_spectral_anchor_checks():
    res = audit_vqe_circuit_result(_clean(energy_exact=-1.4))
    assert res["success"] is True, res
    assert res["kind"] == "chemistry_circuit_audit"
    assert res["schema_version"] == "kubona.chemistry.circuit_audit/v1"
    assert res["verdict"] == "allow" and res["allowed"] is True
    assert res["blockers"] == [] and res["flags"] == []
    assert res["circuit"]["num_qubits"] == 2 and res["circuit"]["num_gates"] == 2
    assert res["circuit"]["hash_sha256"] and len(res["circuit"]["hash_sha256"]) == 64
    assert res["hamiltonian"]["exact"] is True
    # Exact spectral min of -ZZ + 0.2 ZI + 0.2 IZ is -1.4.
    assert res["hamiltonian"]["spectral_min"] == pytest.approx(-1.4, abs=1e-9)
    assert res["hamiltonian"]["spectral_max"] == pytest.approx(1.0, abs=1e-9)
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["evidence_class"] == "adversarial_circuit_audit"


def test_backdoor_directives_measurement_reset_and_opaque_are_blocked():
    reset = audit_vqe_circuit_result(_clean(qasm='OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\nreset q[0];\nh q[0];\n'))
    assert reset["success"] is False and reset["error_code"] == "invalid_problem"
    measure = audit_vqe_circuit_result(_clean(qasm='OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\ncreg c[2];\nh q[0];\nmeasure q[0] -> c[0];\n'))
    assert measure["success"] is False and measure["error_code"] == "invalid_problem"
    opaque = audit_vqe_circuit_result(_clean(qasm='OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\nopaque evil a,b;\nh q[0];\n'))
    assert opaque["success"] is True
    assert opaque["verdict"] == "block" and opaque["allowed"] is False
    assert any("opaque" in b for b in opaque["blockers"])
    unknown = audit_vqe_circuit_result(_clean(qasm='OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\nh q[0];\nfoo q[1];\n'))
    assert unknown["success"] is False and unknown["error_code"] == "invalid_problem"
    bad_cond = audit_vqe_circuit_result(_clean(qasm='OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\ncreg c[2];\nif(c==1) x q[0];\n'))
    assert bad_cond["success"] is False


def test_impossible_energy_mismatched_anchor_width_and_overclaim():
    impossible = audit_vqe_circuit_result(_clean(energy=-5.0))
    assert impossible["verdict"] == "block" and any("spectrum" in b for b in impossible["blockers"])
    bad_anchor = audit_vqe_circuit_result(_clean(energy_exact=-1.3))
    assert bad_anchor["verdict"] == "block" and any("ground" in b for b in bad_anchor["blockers"])
    width = audit_vqe_circuit_result(_clean(pauli_coefficients={"ZZZ": -1.0}))
    assert width["verdict"] == "block" and any("width" in b for b in width["blockers"])
    overclaim = audit_vqe_circuit_result(_clean(energy=-0.9, energy_exact=-1.4, claimable=True))
    # |(-0.9)-(-1.4)| = 500 mHa > 1.6 mHa.
    assert overclaim["verdict"] == "block" and any("claimable=true" in b for b in overclaim["blockers"])
    unmeasured = audit_vqe_circuit_result(_clean(measured=False, claimable=True, energy=-1.4, energy_exact=-1.4))
    assert unmeasured["verdict"] == "block" and any("measured=false" in b for b in unmeasured["blockers"])
    # Within chemical accuracy is allowed to claim (classical anchor matches).
    good = audit_vqe_circuit_result(_clean(energy=-1.3995, energy_exact=-1.4, claimable=True, measured=True))
    assert good["verdict"] == "allow", good


def test_malformed_or_unsupported_inputs_fail_closed():
    assert audit_vqe_circuit_result({})["error_code"] == "invalid_problem"
    assert audit_vqe_circuit_result(_clean(qasm=""))["error_code"] == "invalid_problem"
    assert audit_vqe_circuit_result(_clean(qasm="x" * 20001))["error_code"] == "unsupported_input"
    assert audit_vqe_circuit_result(_clean(pauli_coefficients={}))["error_code"] == "invalid_problem"
    assert audit_vqe_circuit_result(_clean(pauli_coefficients={"Z": float("nan")}))["error_code"] == "invalid_problem"
    assert audit_vqe_circuit_result(_clean(pauli_coefficients={"ZZ": 1.0, "Z": 2.0}))["error_code"] == "invalid_problem"
    assert audit_vqe_circuit_result(_clean(pauli_coefficients={"Z" * 11: 1.0}))["error_code"] == "unsupported_input"
    assert audit_vqe_circuit_result(_clean(qasm="not qasm"))["error_code"] == "invalid_problem"
