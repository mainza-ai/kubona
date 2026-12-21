"""R5 conformance, Python rail: KubonaError codes are a subset of the
single-source CSV (Go asserts full identity); construction refuses
unknown codes; the taxonomy refusal is typed and non-retryable."""

import csv
from pathlib import Path

import pytest

from kubona.errors import ERROR_CATALOG, KubonaError
from kubona.provenance import Ledger

CONTRACT = Path(__file__).resolve().parents[1] / "contracts" / "error-catalog.csv"


def test_codes_match_contract():
    rows = list(csv.DictReader(CONTRACT.read_text().splitlines()))
    # P6 (observatory lens error mapping) added credits_unavailable +
    # spend_limit_exceeded (402) + task_not_entitled (404); the request-body
    # cap added request_too_large (413); workflow approvals added
    # approval_required (400). The 2026-11-14 Rails program added the
    # proposal lifecycle and steering codes below. `anchor_missing` carries
    # the typed need for accepting a verified claim without evidence. The
    # The count pins the contract size so silent catalog drift fails loudly.
    # 77 is the current catalog: the 2026-11-30 set (69) plus the research/
    # reproduction and local-runtime codes wired by the completion program
    # (runtime_not_configured among them), L-09 `needs_evaluation` for typed
    # LLM-route readiness, and the E-05/E-06 deposit + signature refusal codes.
    # The named set pins *which* codes the console/agent rails depend on.
    assert len(rows) == 77, f"catalog grew/shrank: {len(rows)} rows"
    assert {
        "credits_unavailable", "spend_limit_exceeded", "task_not_entitled",
        "anchor_missing", "revision_conflict", "precondition_required", "proposal_stale",
        "proposal_not_offered", "proposal_digest_mismatch",
        "proposal_unmintable", "loop_not_running", "delete_blocked",
        "external_worker", "runner_unavailable", "needs_evaluation",
        "deposit_not_configured", "deposit_validation_failed",
        "deposit_upstream_failed", "signature_invalid",
    } <= {r["code"] for r in rows}
    assert set(ERROR_CATALOG) == {r["code"] for r in rows}
    for code in ERROR_CATALOG:
        e = KubonaError(code, "probe")
        assert isinstance(e, ValueError)  # existing handlers keep working
        d = e.to_dict()
        assert d["code"] == code
        assert set(d) == {"code", "category", "message", "retryable", "remediation", "details"}


def test_unknown_code_refuses():
    with pytest.raises(ValueError, match="uncatalogued"):
        KubonaError("no_such_code", "x")


def test_taxonomy_refusal_is_typed(tmp_path):
    ledger = Ledger(path=str(tmp_path / "l.jsonl"))
    with pytest.raises(KubonaError) as exc:
        ledger.append("typo_kind_xyz", {"x": 1})
    assert exc.value.code == "bad_request"
    assert exc.value.retryable is False
    assert exc.value.details == {"kind": "typo_kind_xyz"}
    assert ledger.count() == 0
