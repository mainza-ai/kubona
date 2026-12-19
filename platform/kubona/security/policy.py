"""Per-call identity-aware authorization (\u00a74.7) — Phase 3.

Replaces coarse role buckets: every tool maps to the fine-grained scope it
requires, and every principal (user or agent) carries exactly the scopes it
holds (agents via owner delegation, Phase-2 identity registry). A call is
authorized iff the principal's scopes cover the tool's required scope — checked
per call at the gateway, with delegation revocation taking effect immediately.
"""

from __future__ import annotations

from dataclasses import dataclass

from kubona.mcp.auth import Principal
from kubona.config import is_production
from kubona.identity import IdentityRegistry

# -- fine-grained scopes (tool -> required scope) ---------------------------
TOOL_SCOPES: dict[str, str] = {
    # compiler
    "compiler/transpile_circuit": "compiler:read",
    "compiler/lower_circuit": "compiler:read",
    "compiler/compile_circuit": "compiler:read",
    # execution
    "execution/submit_job": "execution:submit",
    "execution/submit_qubo_job": "execution:submit",
    "execution/get_job_status": "execution:read",
    "execution/get_result": "execution:read",
    "execution/run_zne_job": "execution:submit",
    "execution/cancel_job": "execution:override",
    "execution/session_status": "execution:read",
    "execution/close_session": "execution:submit",
    "execution/list_provider_registry": "providers:read",
    # cost governance
    "cost/codesign_rerun": "cost:manage",
    "cost/codesign_spec": "cost:read",
    "cost/codesign_evaluate": "cost:read",
    "cost/codesign_frontier": "cost:read",
    "cost/codesign_verify": "cost:read",
    "cost/codesign_claim": "cost:manage",
    "cost/create_session": "cost:manage",
    "cost/estimate_cost": "cost:read",
    "cost/request_approval": "cost:manage",
    "cost/hold_approval": "cost:approve",
    "cost/approve_approval": "cost:approve",
    "cost/reject_approval": "cost:approve",
    "cost/session_burn_rate": "cost:read",
    "cost/quote_payment": "cost:read",
    "cost/verify_payment": "cost:read",
    # provenance
    "provenance/write_record": "provenance:write",
    "provenance/query_records": "provenance:read",
    # observatory world players (P5): reads observe, writes append only
    "world/world_look": "world:read",
    "world/world_probe": "world:read",
    "world/world_replay": "world:read",
    "world/world_anchor": "world:write",
    "world/world_gaze": "world:write",
    "world/world_summon": "world:write",
    "world/world_handoff": "world:write",
    # control plane
    "control/register_loop": "control:manage",
    "control/step_loop": "control:manage",
    "control/list_loops": "control:read",
    "control/loop_status": "control:read",
    "control/pause_loop": "control:override",
    "control/resume_loop": "control:override",
    "control/kill_loop": "control:override",
    # science & discovery (kubonad bridge rail)
    "science/get_classical_anchor": "science:read",
    "science/run_experiment": "science:execute",
    "science/plan_discovery": "science:read",
    "science/run_discovery": "science:execute",
    "science/list_hypotheses": "science:read",
    "science/propose_hypothesis": "science:write",
    "science/get_research_graph": "science:read",
    "science/recall_memory": "science:read",
    "science/retain_memory": "science:write",
    "science/verify_manuscript": "science:read",
    "science/get_session_autonomy": "science:read",
    "science/run_classical_challenger": "science:execute",
    "science/select_active_space": "science:read",
    "science/export_chemistry": "science:read",
    "science/get_chemistry_bundle": "science:read",
    "science/compare_chemistry_cost": "science:read",
    "science/check_active_space_consistency": "science:read",
    "science/estimate_chemistry_resources": "science:read",
    "science/screen_chemistry_safety": "science:read",
    "science/run_chemistry_qse": "science:read",
    "science/run_fragment_embedding": "science:read",
    "science/run_vibrational_analysis": "science:read",
    "science/run_chem_bio_lead": "science:read",
    "science/fit_chemistry_mlip": "science:read",
    "science/run_chemistry_harness": "science:read",
    "science/run_qec_chemistry": "science:read",
    "science/run_sqdrift": "science:read",
    "science/run_skqd": "science:read",
    "science/audit_chemistry_circuit": "science:read",
    "science/replay_chemistry_result": "science:read",
    "science/run_chemistry_qpe": "science:read",
    "science/run_chemistry_worker_batch": "science:read",
    "science/run_chemistry_aimd": "science:read",
    "science/run_chemistry_nmr": "science:read",
    "science/run_chemistry_pbc_dft": "science:read",
    "science/run_chemistry_plane_wave_dft": "science:read",
    "science/build_chemistry_publication": "science:read",
    "science/verify_chemistry_publication": "science:read",
    # literature sidecar (Lacuna read-only, default-off under air-gap, Q-70)
    "crypto_audit/scan_repo": "crypto:read",
    "crypto_audit/verify_report": "crypto:read",
    "crypto_audit/policy_summary": "crypto:read",
    "crypto_audit/export_cbom": "crypto:read",
    "crypto_audit/explain_finding": "crypto:read",
    "literature/literature_search": "literature:read",
    "literature/literature_get_paper": "literature:read",
    "literature/literature_get_direction": "literature:read",
    "literature/literature_get_direction_papers": "literature:read",
    "literature/literature_get_hypothesis": "literature:read",
    "literature/literature_get_resource": "literature:read",
    "literature/literature_get_author_context": "literature:read",
    "literature/literature_search_benchmarks": "literature:read",
    "literature/literature_get_benchmark_results": "literature:read",
    "literature/literature_get_paper_benchmarks": "literature:read",
}

# Operator's default full scope set (dev principal).
OPERATOR_SCOPES = ("*",)

# A "submit-only researcher agent" example used by tests/docs:
AGENT_RESEARCHER_SCOPES = (
    "compiler:read", "execution:submit", "execution:read", "cost:read",
    "providers:read", "provenance:write", "provenance:read", "control:read",
    "science:read", "science:write", "science:execute", "literature:read",
)


@dataclass
class Decision:
    allowed: bool
    reason: str


class PolicyEngine:
    """Resolves a call to a decision based on the principal's effective scopes."""

    def __init__(self, identities: IdentityRegistry | None = None):
        self.identities = identities or IdentityRegistry()

    def effective_scopes(self, principal: Principal) -> tuple[str, ...]:
        """A user's scopes come from their (issuer-signed) token; a
        registered agent's from a LIVE owner delegation only (W0.13):
        revocation is immediate — a revoked/expired agent resolves to NO
        scopes even when its bearer still carries some. Unknown subs fall
        back to token scopes (the issuer is the trust root there, and
        issuer-minted scopes are validated at issuance)."""
        if self.identities is not None:
            ident = self.identities.get(principal.sub)
            if ident is not None and ident.kind == "agent":
                agent_scopes = self.identities.access(principal.sub)
                return agent_scopes if agent_scopes is not None else ()
        return principal.scopes

    def decide(self, principal: Principal, tool_path: str) -> Decision:
        required = TOOL_SCOPES.get(tool_path)
        if required is None:
            return Decision(False, f"no scope mapping for {tool_path}")
        scopes = self.effective_scopes(principal)
        # Wildcard god-mode is dev-only; production requires explicit scopes.
        if required in scopes or ("*" in scopes and not is_production()):
            return Decision(True, f"{principal.sub} authorized for {tool_path}")
        return Decision(False, f"{principal.sub} lacks {required!r} for {tool_path}")
