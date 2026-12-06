"""P0 Trust Gate regression tests for Python QEC claims & manuscript signoff (P0.8, P0.9, M-P0-4, M-P0-5)."""

from __future__ import annotations

from datetime import datetime, timedelta, timezone

import numpy as np
import pytest

from kubona.qec.claims import (
    DiscoveryClaim,
    evaluate_seven_gates,
    sign_discovery_claim_ed25519,
)
from kubona.science.manuscript import ManuscriptSignoff

try:
    import highspy  # noqa: F401
    _HAS_HIGHSPY = True
except ImportError:
    _HAS_HIGHSPY = False

_REQUIRES_HIGHSPY = pytest.mark.skipif(not _HAS_HIGHSPY, reason="highspy required for MILP Gate 1")


def _steane_H() -> np.ndarray:
    return np.array(
        [
            [1, 0, 1, 0, 1, 0, 1],
            [0, 1, 1, 0, 0, 1, 1],
            [0, 0, 0, 1, 1, 1, 1],
        ],
        dtype=np.uint8,
    )


def _valid_claim(**overrides) -> DiscoveryClaim:
    H = _steane_H()
    kwargs = dict(
        claim_id="cl-p0-test",
        code_name="novel_steane_stub",
        hx=H,
        hz=H,
        d=3,
        d_kind="proved",
        total_qubits=13,
        baseline_total_qubits=17,
        code_ci_high=0.002,
        baseline_ci_low=0.010,
        held_out_ci_high=0.003,
        held_out_baseline_ci_low=0.012,
        held_out_noise_is_held_out=True,
        reproduced=True,
        d_circ=3,
        reproduction_ler=0.0015,
        reproduction_ci_low=0.0010,
        reproduction_ci_high=0.0022,
        seeds=[7, 11],
        declared_noise_model="si1000",
        declared_decoder="bplsd",
    )
    kwargs.update(overrides)
    return DiscoveryClaim(**kwargs)


@_REQUIRES_HIGHSPY
def test_p08_gate7_rejects_random_untrusted_key_and_accepts_pinned_key():
    cl = _valid_claim()
    rep0 = evaluate_seven_gates(cl, catalog=[])
    assert rep0["all_deterministic_passed"] is True
    assert cl.status == "verified"

    attacker_priv = "aa" * 32
    attacker_pub, attacker_sig = sign_discovery_claim_ed25519(
        cl.claim_id, cl.artifact_sha256, cl.gates_digest, attacker_priv
    )
    operator_priv = "bb" * 32
    operator_pub, operator_sig = sign_discovery_claim_ed25519(
        cl.claim_id, cl.artifact_sha256, cl.gates_digest, operator_priv
    )

    # Attacker self-signs with a random key -> MUST NOT be claimed when operator key is pinned (or none pinned).
    cl.operator_pubkey_hex = attacker_pub
    cl.operator_signature_hex = attacker_sig
    rep_no_pin = evaluate_seven_gates(cl, catalog=[])
    assert rep_no_pin["claimed"] is False
    assert rep_no_pin["gates"]["gate7_frozen_signed"]["code"] == "no_trusted_pubkeys_configured"

    rep_wrong_pin = evaluate_seven_gates(cl, catalog=[], trusted_pubkeys_hex=[operator_pub])
    assert rep_wrong_pin["claimed"] is False
    assert rep_wrong_pin["gates"]["gate7_frozen_signed"]["code"] == "untrusted_operator_key"

    # Pinned operator key succeeds.
    cl.operator_pubkey_hex = operator_pub
    cl.operator_signature_hex = operator_sig
    rep_ok = evaluate_seven_gates(cl, catalog=[], trusted_pubkeys_hex=[operator_pub])
    assert rep_ok["claimed"] is True
    assert cl.status == "claimed"


@_REQUIRES_HIGHSPY
def test_p09_and_mp04_ledger_bound_gates_reject_external_runs_and_same_noise_held_out():
    run_store = {
        "cand_1": {
            "execution_status": "completed",
            "measurement_status": "valid",
            "provenance_tier": "server_measured",
            "circuit_qubits": 13,
            "logical_error_rate": 0.0015,
            "ci_low": 0.001,
            "ci_high": 0.002,
            "noise_model": "si1000",
            "seeds": [7],
            "d_circ": 3,
        },
        "base_1": {
            "execution_status": "completed",
            "measurement_status": "valid",
            "provenance_tier": "server_measured",
            "circuit_qubits": 17,
            "logical_error_rate": 0.015,
            "ci_low": 0.010,
            "ci_high": 0.020,
            "noise_model": "si1000",
            "seeds": [7],
            "d_circ": 3,
        },
        "ext_base": {
            "execution_status": "completed",
            "measurement_status": "valid",
            "provenance_tier": "external_unverified",
            "circuit_qubits": 17,
            "ci_low": 0.050,
            "ci_high": 0.060,
        },
        "ho_same_noise": {
            "execution_status": "completed",
            "measurement_status": "valid",
            "provenance_tier": "server_measured",
            "ci_low": 0.001,
            "ci_high": 0.002,
            "noise_model": "si1000",  # Same as declared_noise_model!
        },
        "ho_cand": {
            "execution_status": "completed",
            "measurement_status": "valid",
            "provenance_tier": "server_measured",
            "ci_low": 0.002,
            "ci_high": 0.003,
            "noise_model": "sd6",
        },
        "ho_base": {
            "execution_status": "completed",
            "measurement_status": "valid",
            "provenance_tier": "server_measured",
            "ci_low": 0.012,
            "ci_high": 0.018,
            "noise_model": "sd6",
        },
        "repro_1": {
            "execution_status": "completed",
            "measurement_status": "valid",
            "provenance_tier": "server_measured",
            "logical_error_rate": 0.0016,
            "ci_low": 0.0011,
            "ci_high": 0.0022,
            "seeds": [11],
            "d_circ": 3,
        },
        "repro_2": {
            "execution_status": "completed",
            "measurement_status": "valid",
            "provenance_tier": "server_measured",
            "logical_error_rate": 0.0017,
            "ci_low": 0.0012,
            "ci_high": 0.0023,
            "seeds": [19],
            "d_circ": 3,
        },
    }

    # 1. External unverified baseline rejected at Gate 4.
    cl_ext = _valid_claim(candidate_run_id="cand_1", baseline_run_id="ext_base")
    rep_ext = evaluate_seven_gates(cl_ext, catalog=[], run_store=run_store, require_ledger_binding=True)
    assert rep_ext["failed_gate"] == "gate4_frontier"
    assert rep_ext["failure_code"] == "unverified_run_binding"

    # 2. Held-out run with same noise model as training rejected at Gate 5 even if caller passed held_out_noise_is_held_out=True.
    cl_same_ho = _valid_claim(
        candidate_run_id="cand_1",
        baseline_run_id="base_1",
        held_out_run_id="ho_same_noise",
        held_out_baseline_run_id="base_1",
        held_out_noise_is_held_out=True,
    )
    rep_ho = evaluate_seven_gates(cl_same_ho, catalog=[], run_store=run_store, require_ledger_binding=True)
    assert rep_ho["failed_gate"] == "gate5_held_out"
    assert rep_ho["failure_code"] == "held_out_failed"

    # 3. Full server_measured ledger binding across Gates 4, 5, 6 passes.
    cl_ok = _valid_claim(
        candidate_run_id="cand_1",
        baseline_run_id="base_1",
        held_out_run_id="ho_cand",
        held_out_baseline_run_id="ho_base",
        reproduction_run_ids=["repro_1", "repro_2"],
        reproduced=False,  # Ignored when ledger-bound; derived from server_measured repro runs!
    )
    rep_ok = evaluate_seven_gates(cl_ok, catalog=[], run_store=run_store, require_ledger_binding=True)
    assert rep_ok["all_deterministic_passed"] is True
    assert rep_ok["gates"]["gate4_frontier"]["ledger_bound"] is True
    assert rep_ok["gates"]["gate5_held_out"]["ledger_bound"] is True
    assert rep_ok["gates"]["gate6_reproduced"]["ledger_bound"] is True


def test_mp05_manuscript_signoff_verifies_canonical_v1_payload():
    from nacl.signing import SigningKey

    sk = SigningKey(bytes.fromhex("33" * 32))
    pk_hex = sk.verify_key.encode().hex()
    expiry = (datetime.now(timezone.utc) + timedelta(days=1)).isoformat().replace("+00:00", "Z")
    sid = "sess-v1"
    ms_id = "ms-v1"
    content_hash = "deadbeef"
    payload = f"kubona:manuscript_signoff:v1:{sid}:{ms_id}:{content_hash}:{expiry}".encode()
    sig_hex = sk.sign(payload).signature.hex()

    signoff = ManuscriptSignoff(
        manuscript_id=ms_id,
        content_hash=content_hash,
        signer_pubkey_hex=pk_hex,
        signature_hex=sig_hex,
        expiry=expiry,
    )
    assert signoff.verify(expiry, session_id=sid) is True
    assert signoff.verify(expiry, session_id="wrong-session") is False
