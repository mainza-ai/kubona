"""Typed MCP tool output schemas for all Kubona MCP servers.

Every MCP tool returns a plain JSON-serializable dict at runtime. Annotating
tools with ``@with_config(ConfigDict(extra="allow"))`` ``TypedDict(..., total=False)``
gives MCP clients real per-tool JSON Schema ``properties`` in ``outputSchema``
while preserving ``additionalProperties: true`` and avoiding runtime stripping
of extra telemetry or error fields.

Nullable fields and local-vs-Go union shapes (e.g. ``records`` returning JSONL
strings locally vs dicts from Go, ``jobs`` returning job-id strings locally vs
job dicts, ``providers`` returning a name-keyed mapping) are modeled faithfully
so FastMCP's runtime Pydantic validation never rejects a legitimate response.
"""

from __future__ import annotations

from typing import Any, TypedDict

from pydantic import ConfigDict, with_config


@with_config(ConfigDict(extra="allow"))
class ToolResultBase(TypedDict, total=False):
    ok: bool
    error: str | None
    error_code: str | None
    authoritative_plane: str | None


# ---------------------------------------------------------------------------
# Compiler (3)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class TranspileCircuitResult(ToolResultBase, total=False):
    circuit_name: str | None
    num_qubits: int | None
    depth: int | None
    circuit_hash: str | None
    canonical_qasm: str | None


@with_config(ConfigDict(extra="allow"))
class LowerCircuitResult(ToolResultBase, total=False):
    engine: str | None
    circuit_name: str | None
    num_qubits: int | None
    qir_text: str | None
    native_gate_count: dict[str, int] | int | None
    warning: str | None


@with_config(ConfigDict(extra="allow"))
class CompileCircuitResult(ToolResultBase, total=False):
    target: str | None
    selected_passes: list[str] | None
    equivalence: dict[str, Any] | None
    receipt: dict[str, Any] | None
    compiled_qasm: str | None


# ---------------------------------------------------------------------------
# Control (7)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class LoopControlResult(ToolResultBase, total=False):
    loop_id: str | None
    status: str | None
    tenant: str | None


@with_config(ConfigDict(extra="allow"))
class LoopStepResult(ToolResultBase, total=False):
    loop_id: str | None
    status: str | None
    step: int | None
    should_run: bool | None


@with_config(ConfigDict(extra="allow"))
class LoopListResult(ToolResultBase, total=False):
    loops: list[dict[str, Any] | str] | None


@with_config(ConfigDict(extra="allow"))
class LoopStatusResult(ToolResultBase, total=False):
    loop_id: str | None
    status: str | None
    step: int | None
    heartbeat_at: float | str | None
    tenant: str | None


# ---------------------------------------------------------------------------
# Cost & Co-Design (15)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class SessionCreateResult(ToolResultBase, total=False):
    session_id: str | None
    budget_ceiling_usd: float | None
    authoritative: bool | None
    note: str | None


@with_config(ConfigDict(extra="allow"))
class CostEstimateResult(ToolResultBase, total=False):
    provider: str | None
    preflight_ok: bool | None
    estimate: dict[str, Any] | None
    reason: str | None


@with_config(ConfigDict(extra="allow"))
class ApprovalTransitionResult(ToolResultBase, total=False):
    approval_id: str | None
    state: str | None
    ledger_record_hash: str | None


@with_config(ConfigDict(extra="allow"))
class BurnRateResult(ToolResultBase, total=False):
    session_id: str | None
    spent_usd: float | None
    ceiling_usd: float | None
    burn_rate_usd_per_min: float | None


@with_config(ConfigDict(extra="allow"))
class PaymentQuoteResult(ToolResultBase, total=False):
    quote_id: str | None
    amount_usd: float | None
    currency: str | None
    expires_at: float | str | None


@with_config(ConfigDict(extra="allow"))
class PaymentVerifyResult(ToolResultBase, total=False):
    verified: bool | None
    quote_id: str | None
    receipt_hash: str | None


@with_config(ConfigDict(extra="allow"))
class CodesignSpecResult(ToolResultBase, total=False):
    spec_kind: str | None
    num_qubits: int | None
    inputs: int | None
    outputs: int | None
    ancillas: int | None
    exhaustive_domain_size: int | None


@with_config(ConfigDict(extra="allow"))
class CodesignRunResult(ToolResultBase, total=False):
    run_id: str | None
    request_id: str | None
    http_status: int | None
    verdict: str | None
    metrics: dict[str, Any] | None
    receipt: dict[str, Any] | None


@with_config(ConfigDict(extra="allow"))
class CodesignFrontierResult(ToolResultBase, total=False):
    pareto: list[dict[str, Any]] | None
    archive: list[dict[str, Any]] | None
    count: int | None


@with_config(ConfigDict(extra="allow"))
class CodesignClaimResult(ToolResultBase, total=False):
    claim: dict[str, Any] | None
    claim_id: str | None
    tier: str | None


# ---------------------------------------------------------------------------
# Crypto Audit (5)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class CryptoScanResult(ToolResultBase, total=False):
    report: dict[str, Any] | None
    findings_count: int | None


@with_config(ConfigDict(extra="allow"))
class CryptoVerifyReportResult(ToolResultBase, total=False):
    verified: bool | None
    alg: str | None
    report_sha256: str | None


@with_config(ConfigDict(extra="allow"))
class CryptoPolicySummaryResult(ToolResultBase, total=False):
    policy_path: str | None
    policy_sha256: str | None
    current_policy_matches: bool | None
    approved: list[Any] | dict[str, Any] | None
    forbidden: list[Any] | dict[str, Any] | None
    metadata_required: list[Any] | dict[str, Any] | None


@with_config(ConfigDict(extra="allow"))
class CryptoCBOMResult(ToolResultBase, total=False):
    cbom_path: str | None
    cbom_sha256: str | None
    component_count: int | None
    cbom: dict[str, Any] | None


@with_config(ConfigDict(extra="allow"))
class CryptoExplainFindingResult(ToolResultBase, total=False):
    finding_id: str | None
    explanation: str | None
    remediation: str | None
    llm_enriched: bool | None


# ---------------------------------------------------------------------------
# Execution (9)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class JobSubmitResult(ToolResultBase, total=False):
    job_id: str | None
    session_id: str | None
    provider: str | None
    status: str | None
    reserved_usd: float | None
    fidelity_gate: dict[str, Any] | None


@with_config(ConfigDict(extra="allow"))
class JobStatusResult(ToolResultBase, total=False):
    job_id: str | None
    session_id: str | None
    status: str | None
    provider: str | None
    settled_usd: float | None


@with_config(ConfigDict(extra="allow"))
class JobResultPayload(ToolResultBase, total=False):
    job_id: str | None
    status: str | None
    result: dict[str, Any] | None
    counts: dict[str, int] | None
    settled: dict[str, Any] | bool | None


@with_config(ConfigDict(extra="allow"))
class SessionStatusResult(ToolResultBase, total=False):
    session_id: str | None
    status: str | None
    spent_usd: float | None
    budget_ceiling_usd: float | None
    jobs: list[dict[str, Any] | str] | None


@with_config(ConfigDict(extra="allow"))
class ProviderRegistryResult(ToolResultBase, total=False):
    providers: dict[str, Any] | list[dict[str, Any]] | None
    count: int | None


@with_config(ConfigDict(extra="allow"))
class ZNEJobResult(ToolResultBase, total=False):
    job_id: str | None
    extrapolated_value: float | None
    raw_value: float | None
    scales: list[float] | None
    claimable: bool | None


# ---------------------------------------------------------------------------
# Literature (10)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class LiteratureSearchResult(ToolResultBase, total=False):
    source: str | None
    query: str | None
    cached: bool | None
    results: list[dict[str, Any]] | None
    provenance: dict[str, Any] | None


@with_config(ConfigDict(extra="allow"))
class LiteratureRecordResult(ToolResultBase, total=False):
    source: str | None
    cached: bool | None
    record: dict[str, Any] | None
    provenance: dict[str, Any] | None


@with_config(ConfigDict(extra="allow"))
class LiteratureListResult(ToolResultBase, total=False):
    source: str | None
    cached: bool | None
    items: list[dict[str, Any]] | None
    provenance: dict[str, Any] | None


# ---------------------------------------------------------------------------
# Provenance (2)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class ProvenanceWriteResult(ToolResultBase, total=False):
    record_id: str | None
    record_hash: str | None
    content_hash: str | None
    entry_hash: str | None
    prev_hash: str | None
    event_id: int | None
    chain_ok: bool | None
    label: str | None


@with_config(ConfigDict(extra="allow"))
class ProvenanceQueryResult(ToolResultBase, total=False):
    records: list[dict[str, Any] | str] | None
    count: int | None
    returned: int | None
    offset: int | None
    limit: int | None
    truncated: bool | None


# ---------------------------------------------------------------------------
# Science & Chemistry (37)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class ClassicalAnchorResult(ToolResultBase, total=False):
    molecule: str | None
    basis: str | None
    rhf_energy: float | None
    fci_energy: float | None
    anchor_source: str | None


@with_config(ConfigDict(extra="allow"))
class ExperimentRunResult(ToolResultBase, total=False):
    job_id: str | None
    session_id: str | None
    kind: str | None
    status: str | None
    claimable: bool | None
    measured: bool | None
    hardware: bool | None
    result: dict[str, Any] | None


@with_config(ConfigDict(extra="allow"))
class DiscoveryPlanResult(ToolResultBase, total=False):
    session_id: str | None
    plan_id: str | None
    steps: list[dict[str, Any]] | None
    status: str | None


@with_config(ConfigDict(extra="allow"))
class HypothesisListResult(ToolResultBase, total=False):
    session_id: str | None
    hypotheses: list[dict[str, Any]] | None
    count: int | None


@with_config(ConfigDict(extra="allow"))
class HypothesisRecordResult(ToolResultBase, total=False):
    session_id: str | None
    hypothesis: dict[str, Any] | None
    hypothesis_id: str | None


@with_config(ConfigDict(extra="allow"))
class ResearchGraphResult(ToolResultBase, total=False):
    session_id: str | None
    nodes: list[dict[str, Any]] | None
    edges: list[dict[str, Any]] | None
    next_seq: int | None


@with_config(ConfigDict(extra="allow"))
class MemoryRecallResult(ToolResultBase, total=False):
    session_id: str | None
    memories: list[dict[str, Any]] | None
    count: int | None


@with_config(ConfigDict(extra="allow"))
class MemoryRetainResult(ToolResultBase, total=False):
    session_id: str | None
    memory_id: str | None
    stored: bool | None


@with_config(ConfigDict(extra="allow"))
class ManuscriptVerifyResult(ToolResultBase, total=False):
    manuscript_id: str | None
    verified: bool | None
    issues: list[dict[str, Any]] | None
    checks: dict[str, Any] | list[Any] | None


@with_config(ConfigDict(extra="allow"))
class SessionAutonomyResult(ToolResultBase, total=False):
    session_id: str | None
    autonomy: dict[str, Any] | None
    pending_approvals: list[dict[str, Any]] | None


@with_config(ConfigDict(extra="allow"))
class ChemistryRunResult(ToolResultBase, total=False):
    success: bool | None
    kind: str | None
    provenance_schema: str | None
    problem_hash: str | None
    claimable: bool | None
    measured: bool | None
    hardware: bool | None
    evidence_class: str | None
    result: dict[str, Any] | None
    data: dict[str, Any] | list[Any] | None


@with_config(ConfigDict(extra="allow"))
class ChemistryExportResult(ToolResultBase, total=False):
    format: str | None
    content_sha256: str | None
    problem_hash: str | None
    artifact_id: str | None
    data: dict[str, Any] | list[Any] | None


@with_config(ConfigDict(extra="allow"))
class ChemistryBundleResult(ToolResultBase, total=False):
    verified: bool | None
    manifest_sha256: str | None
    bundle_b64: str | None
    data: dict[str, Any] | list[Any] | None


@with_config(ConfigDict(extra="allow"))
class ChemistrySafetyResult(ToolResultBase, total=False):
    allowed: bool | None
    verdict: str | None
    reasons: list[str] | None
    data: dict[str, Any] | list[Any] | None


@with_config(ConfigDict(extra="allow"))
class ChemistryResourceEstimateResult(ToolResultBase, total=False):
    logical_qubits: int | None
    t_count: int | None
    estimated_runtime_s: float | None
    classical_sufficient: bool | None
    data: dict[str, Any] | list[Any] | None


@with_config(ConfigDict(extra="allow"))
class ChemistryPublicationResult(ToolResultBase, total=False):
    bundle_sha256: str | None
    ro_crate_profile: str | None
    signed: bool | None
    self_verified: bool | None
    data: dict[str, Any] | list[Any] | None


@with_config(ConfigDict(extra="allow"))
class ChemistryPublicationVerifyResult(ToolResultBase, total=False):
    verified: bool | None
    signature_valid: bool | None
    bundle_sha256: str | None
    data: dict[str, Any] | list[Any] | None


@with_config(ConfigDict(extra="allow"))
class ChemistryCircuitAuditResult(ToolResultBase, total=False):
    passed: bool | None
    findings: list[dict[str, Any]] | None
    circuit_sha256: str | None


# ---------------------------------------------------------------------------
# World / Spatial (7)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class WorldLookResult(ToolResultBase, total=False):
    session_id: str | None
    records: list[dict[str, Any]] | None
    camera: dict[str, Any] | None
    data: dict[str, Any] | list[Any] | None


@with_config(ConfigDict(extra="allow"))
class WorldProbeResult(ToolResultBase, total=False):
    session_id: str | None
    target_system: str | None
    task_type: str | None
    estimated_cost_usd: float | None
    will_execute: bool | None
    requires: list[str] | None


@with_config(ConfigDict(extra="allow"))
class WorldWriteResult(ToolResultBase, total=False):
    session_id: str | None
    recorded: bool | None
    event_id: int | None
    data: dict[str, Any] | list[Any] | None


@with_config(ConfigDict(extra="allow"))
class WorldSummonResult(ToolResultBase, total=False):
    session_id: str | None
    suppressed: bool | None
    reason: str | None


@with_config(ConfigDict(extra="allow"))
class WorldReplayResult(ToolResultBase, total=False):
    session_id: str | None
    count: int | None
    trajectory: list[dict[str, Any]] | None
