"""Shared chemistry claim-policy contract and Console mirror drift tests."""

from __future__ import annotations

import json
from pathlib import Path

from kubona.chemistry.claim_policy import (
    NON_CLAIMABLE_KINDS,
    OFFLINE_CLAIMABLE,
    POLICY_VERSION,
    SCHEMA,
    contract_path,
    is_non_claimable_kind,
    load_policy,
)


def test_shared_claim_policy_contract_marks_offline_kinds_non_claimable():
    raw = load_policy()
    assert raw["schema"] == SCHEMA and OFFLINE_CLAIMABLE is False and POLICY_VERSION
    assert contract_path().name == "chemistry-claim-policy-v1.json"
    for kind in (
        "sqd_offline", "qse_offline", "chemistry_skqd", "chemistry_sqdrift",
        "chemistry_qpe", "chemistry_aimd", "chemistry_nmr", "chemistry_pbc_dft",
        "periodic_pbc_dft", "plane_wave_dft", "embedding_offline",
        "vibrational_analysis", "chemistry_active_space", "classical_challenger",
        "periodic_band_gap", "chem_bio_lead", "qec_chemistry", "chemistry_export",
    ):
        assert kind in NON_CLAIMABLE_KINDS and is_non_claimable_kind(kind)
    assert not is_non_claimable_kind("vqe")


def test_console_generated_mirror_matches_contract():
    root = Path(__file__).resolve().parents[2]
    contract = json.loads((root / "platform/contracts/chemistry-claim-policy-v1.json").read_text())
    ts = (root / "platform/console/src/lib/generated/chemistryClaimPolicy.ts").read_text()
    assert "CHEMISTRY_CLAIM_POLICY_VERSION" in ts
    assert f'export const CHEMISTRY_CLAIM_POLICY_VERSION = "{contract["policy_version"]}"' in ts
    for kind in contract["non_claimable_kinds"]:
        assert f'  "{kind}",' in ts
    # No stale extra kind in the generated mirror outside the contract.
    assert ts.count('"') >= len(contract["non_claimable_kinds"])
