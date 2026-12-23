"""Typed MCP tool output schemas for all Kubona MCP servers.

Every MCP tool returns a plain JSON-serializable dict at runtime. Annotating
tools with ``@with_config(ConfigDict(extra="allow"))`` ``TypedDict(..., total=False)``
gives MCP clients real per-tool JSON Schema ``properties`` in ``outputSchema``
while preserving ``additionalProperties: true`` and avoiding runtime stripping
of extra telemetry or error fields.
"""

from __future__ import annotations

from typing import Any, TypedDict

from pydantic import ConfigDict, with_config


@with_config(ConfigDict(extra="allow"))
class ToolResultBase(TypedDict, total=False):
    ok: bool
    error: str
    error_code: str
    authoritative_plane: str


# ---------------------------------------------------------------------------
# Compiler (3)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class TranspileCircuitResult(ToolResultBase, total=False):
    circuit_name: str
    num_qubits: int
    depth: int
    circuit_hash: str
    canonical_qasm: str


@with_config(ConfigDict(extra="allow"))
class LowerCircuitResult(ToolResultBase, total=False):
    engine: str
    circuit_name: str
    num_qubits: int
    qir_text: str
    native_gate_count: dict[str, int]
    warning: str


@with_config(ConfigDict(extra="allow"))
class CompileCircuitResult(ToolResultBase, total=False):
    target: str
    selected_passes: list[str]
    equivalence: dict[str, Any]
    receipt: dict[str, Any]
    compiled_qasm: str


# ---------------------------------------------------------------------------
# Control (7)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class LoopControlResult(ToolResultBase, total=False):
    loop_id: str
    status: str
    tenant: str


@with_config(ConfigDict(extra="allow"))
class LoopStepResult(ToolResultBase, total=False):
    loop_id: str
    status: str
    step: int
    should_run: bool


@with_config(ConfigDict(extra="allow"))
class LoopListResult(ToolResultBase, total=False):
    loops: list[dict[str, Any]]


@with_config(ConfigDict(extra="allow"))
class LoopStatusResult(ToolResultBase, total=False):
    loop_id: str
    status: str
    step: int
    heartbeat_at: str
    tenant: str


# ---------------------------------------------------------------------------
# Cost & Co-Design (15)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class SessionCreateResult(ToolResultBase, total=False):
    session_id: str
    budget_ceiling_usd: float
    authoritative: bool
    note: str


@with_config(ConfigDict(extra="allow"))
class CostEstimateResult(ToolResultBase, total=False):
    provider: str
    preflight_ok: bool
    estimate: dict[str, Any]
    reason: str


@with_config(ConfigDict(extra="allow"))
class ApprovalTransitionResult(ToolResultBase, total=False):
    approval_id: str
    state: str
    ledger_record_hash: str


@with_config(ConfigDict(extra="allow"))
class BurnRateResult(ToolResultBase, total=False):
    session_id: str
    spent_usd: float
    ceiling_usd: float
    burn_rate_usd_per_min: float


@with_config(ConfigDict(extra="allow"))
class PaymentQuoteResult(ToolResultBase, total=False):
    quote_id: str
    amount_usd: float
    currency: str
    expires_at: str


@with_config(ConfigDict(extra="allow"))
class PaymentVerifyResult(ToolResultBase, total=False):
    verified: bool
    quote_id: str
    receipt_hash: str


@with_config(ConfigDict(extra="allow"))
class CodesignSpecResult(ToolResultBase, total=False):
    spec_kind: str
    num_qubits: int
    inputs: int
    outputs: int
    ancillas: int
    exhaustive_domain_size: int


@with_config(ConfigDict(extra="allow"))
class CodesignRunResult(ToolResultBase, total=False):
    run_id: str
    request_id: str
    http_status: int
    verdict: str
    metrics: dict[str, Any]
    receipt: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class CodesignFrontierResult(ToolResultBase, total=False):
    pareto: list[dict[str, Any]]
    archive: list[dict[str, Any]]
    count: int


@with_config(ConfigDict(extra="allow"))
class CodesignClaimResult(ToolResultBase, total=False):
    claim: dict[str, Any]
    claim_id: str
    tier: str


# ---------------------------------------------------------------------------
# Crypto Audit (5)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class CryptoScanResult(ToolResultBase, total=False):
    report: dict[str, Any]
    findings_count: int


@with_config(ConfigDict(extra="allow"))
class CryptoVerifyReportResult(ToolResultBase, total=False):
    verified: bool
    alg: str
    report_sha256: str


@with_config(ConfigDict(extra="allow"))
class CryptoPolicySummaryResult(ToolResultBase, total=False):
    policy_path: str
    policy_sha256: str
    current_policy_matches: bool
    approved: list[str]
    forbidden: list[str]
    metadata_required: list[str]


@with_config(ConfigDict(extra="allow"))
class CryptoCBOMResult(ToolResultBase, total=False):
    cbom_path: str
    cbom_sha256: str
    component_count: int
    cbom: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class CryptoExplainFindingResult(ToolResultBase, total=False):
    finding_id: str
    explanation: str
    remediation: str
    llm_enriched: bool


# ---------------------------------------------------------------------------
# Execution (9)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class JobSubmitResult(ToolResultBase, total=False):
    job_id: str
    session_id: str
    provider: str
    status: str
    reserved_usd: float
    fidelity_gate: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class JobStatusResult(ToolResultBase, total=False):
    job_id: str
    session_id: str
    status: str
    provider: str
    settled_usd: float


@with_config(ConfigDict(extra="allow"))
class JobResultPayload(ToolResultBase, total=False):
    job_id: str
    status: str
    result: dict[str, Any]
    counts: dict[str, int]
    settled: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class SessionStatusResult(ToolResultBase, total=False):
    session_id: str
    status: str
    spent_usd: float
    budget_ceiling_usd: float
    jobs: list[dict[str, Any]]


@with_config(ConfigDict(extra="allow"))
class ProviderRegistryResult(ToolResultBase, total=False):
    providers: list[dict[str, Any]]
    count: int


@with_config(ConfigDict(extra="allow"))
class ZNEJobResult(ToolResultBase, total=False):
    job_id: str
    extrapolated_value: float
    raw_value: float
    scales: list[float]
    claimable: bool


# ---------------------------------------------------------------------------
# Literature (10)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class LiteratureSearchResult(ToolResultBase, total=False):
    source: str
    query: str
    cached: bool
    results: list[dict[str, Any]]
    provenance: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class LiteratureRecordResult(ToolResultBase, total=False):
    source: str
    cached: bool
    record: dict[str, Any]
    provenance: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class LiteratureListResult(ToolResultBase, total=False):
    source: str
    cached: bool
    items: list[dict[str, Any]]
    provenance: dict[str, Any]


# ---------------------------------------------------------------------------
# Provenance (2)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class ProvenanceWriteResult(ToolResultBase, total=False):
    record_id: str
    entry_hash: str
    prev_hash: str
    event_id: int


@with_config(ConfigDict(extra="allow"))
class ProvenanceQueryResult(ToolResultBase, total=False):
    records: list[dict[str, Any]]
    count: int


# ---------------------------------------------------------------------------
# Science & Chemistry (37)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class ClassicalAnchorResult(ToolResultBase, total=False):
    molecule: str
    basis: str
    rhf_energy: float
    fci_energy: float
    anchor_source: str


@with_config(ConfigDict(extra="allow"))
class ExperimentRunResult(ToolResultBase, total=False):
    job_id: str
    session_id: str
    kind: str
    status: str
    claimable: bool
    measured: bool
    hardware: bool
    result: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class DiscoveryPlanResult(ToolResultBase, total=False):
    session_id: str
    plan_id: str
    steps: list[dict[str, Any]]
    status: str


@with_config(ConfigDict(extra="allow"))
class HypothesisListResult(ToolResultBase, total=False):
    session_id: str
    hypotheses: list[dict[str, Any]]
    count: int


@with_config(ConfigDict(extra="allow"))
class HypothesisRecordResult(ToolResultBase, total=False):
    session_id: str
    hypothesis: dict[str, Any]
    hypothesis_id: str


@with_config(ConfigDict(extra="allow"))
class ResearchGraphResult(ToolResultBase, total=False):
    session_id: str
    nodes: list[dict[str, Any]]
    edges: list[dict[str, Any]]
    next_seq: int


@with_config(ConfigDict(extra="allow"))
class MemoryRecallResult(ToolResultBase, total=False):
    session_id: str
    memories: list[dict[str, Any]]
    count: int


@with_config(ConfigDict(extra="allow"))
class MemoryRetainResult(ToolResultBase, total=False):
    session_id: str
    memory_id: str
    stored: bool


@with_config(ConfigDict(extra="allow"))
class ManuscriptVerifyResult(ToolResultBase, total=False):
    manuscript_id: str
    verified: bool
    issues: list[dict[str, Any]]
    checks: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class SessionAutonomyResult(ToolResultBase, total=False):
    session_id: str
    autonomy: dict[str, Any]
    pending_approvals: list[dict[str, Any]]


@with_config(ConfigDict(extra="allow"))
class ChemistryRunResult(ToolResultBase, total=False):
    success: bool
    kind: str
    provenance_schema: str
    problem_hash: str
    claimable: bool
    measured: bool
    hardware: bool
    evidence_class: str
    result: dict[str, Any]
    data: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class ChemistryExportResult(ToolResultBase, total=False):
    format: str
    content_sha256: str
    problem_hash: str
    artifact_id: str
    data: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class ChemistryBundleResult(ToolResultBase, total=False):
    verified: bool
    manifest_sha256: str
    bundle_b64: str
    data: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class ChemistrySafetyResult(ToolResultBase, total=False):
    allowed: bool
    verdict: str
    reasons: list[str]
    data: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class ChemistryResourceEstimateResult(ToolResultBase, total=False):
    logical_qubits: int
    t_count: int
    estimated_runtime_s: float
    classical_sufficient: bool
    data: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class ChemistryPublicationResult(ToolResultBase, total=False):
    bundle_sha256: str
    ro_crate_profile: str
    signed: bool
    self_verified: bool
    data: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class ChemistryPublicationVerifyResult(ToolResultBase, total=False):
    verified: bool
    signature_valid: bool
    bundle_sha256: str
    data: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class ChemistryCircuitAuditResult(ToolResultBase, total=False):
    passed: bool
    findings: list[dict[str, Any]]
    circuit_sha256: str


# ---------------------------------------------------------------------------
# World / Spatial (7)
# ---------------------------------------------------------------------------


@with_config(ConfigDict(extra="allow"))
class WorldLookResult(ToolResultBase, total=False):
    session_id: str
    records: list[dict[str, Any]]
    camera: dict[str, Any]
    data: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class WorldProbeResult(ToolResultBase, total=False):
    session_id: str
    target_system: str
    task_type: str
    estimated_cost_usd: float
    will_execute: bool
    requires: list[str]


@with_config(ConfigDict(extra="allow"))
class WorldWriteResult(ToolResultBase, total=False):
    session_id: str
    recorded: bool
    event_id: int
    data: dict[str, Any]


@with_config(ConfigDict(extra="allow"))
class WorldSummonResult(ToolResultBase, total=False):
    session_id: str
    suppressed: bool
    reason: str


@with_config(ConfigDict(extra="allow"))
class WorldReplayResult(ToolResultBase, total=False):
    session_id: str
    count: int
    trajectory: list[dict[str, Any]]
