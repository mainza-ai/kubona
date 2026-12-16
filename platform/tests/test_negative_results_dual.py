"""Dual Ed25519+ML-DSA-65 negative result records (legacy Ed25519 readability)."""
from __future__ import annotations

import json

from kubona.ledger.negative_results import NegativeResultsLedger


def _record(led: NegativeResultsLedger, attributor="pi"):
    return led.record_refutation(
        "vqe_ground_state", "H2", "UCCSD", "BUDGET_EXHAUSTED", -1.0, -1.07,
        attributor=attributor, objective_direction="min",
    )


def test_new_signed_record_carries_dual_signature_and_verifies(tmp_path):
    seed = bytes(range(32))
    led = NegativeResultsLedger(storage_dir=str(tmp_path), signing_key=seed)
    rec = _record(led)
    assert rec.signing_mode == "ed25519-signed"
    assert rec.signature_hex and rec.signer_pubkey_hex
    assert rec.mldsa_pubkey_hex and len(rec.mldsa_pubkey_hex) == 2 * 1952
    assert isinstance(rec.dual_signature, dict)
    assert rec.dual_signature["alg"] == ["Ed25519", "ML-DSA-65"]
    assert rec.dual_signature["domain"] == f"kubona:negative-result-v1:{rec.mldsa_pubkey_hex}"
    ok, msg = led.verify_chain()
    assert ok, msg

    # Tampering the ML-DSA signature fails closed.
    raw = json.loads(json.dumps(rec.to_dict()))
    raw["dual_signature"]["sigs"]["ML-DSA-65"] = "AAAA"
    led.ledger_path.write_text(json.dumps(raw, sort_keys=True) + "\n")
    ok, msg = led.verify_chain()
    assert not ok and "bad signature" in msg


def test_legacy_ed25519_record_without_dual_fields_still_verifies(tmp_path):
    seed = bytes(range(32))
    led = NegativeResultsLedger(storage_dir=str(tmp_path), signing_key=seed)
    rec = _record(led)
    raw = rec.to_dict()
    raw.pop("mldsa_pubkey_hex")
    raw.pop("dual_signature")
    led.ledger_path.write_text(json.dumps(raw, sort_keys=True) + "\n")
    ok, msg = led.verify_chain()
    assert ok, msg
    # Loading the legacy line works (new fields default to None).
    loaded, skipped = led.load()
    assert skipped == 0 and loaded[0].dual_signature is None
