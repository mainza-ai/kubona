"""Wire the servers' tools into the gateway registry (shared by tests).

Single mount table (W2.14): `kubona.run.make_gateway` (production auth) and
every test build through this builder, so the tool surface cannot drift
between the dev/test gateway and the production one. `compile_circuit` is
mounted here — it is a real compiler-server tool, not an optional extra.
`world` exposes the Observatory agent-player tools (P5) backed by kubonad.
"""

from __future__ import annotations

from typing import Any

from kubona.mcp.gateway import KubonaGateway
from kubona.mcp.approval import approval_secret_from_env

from . import compiler, control, cost, crypto_audit, execution, literature, provenance, science, world


def build_gateway(*, require_auth: bool = True, auth: Any | None = None,
                  audit_path: str | None = None, ledger: Any | None = None) -> KubonaGateway:
    """Build a gateway with every MCP server mounted.

    `auth=None` keeps the gateway default (dev provider, local/CI smoke
    tests); production passes its OAuth2 issuer via `make_gateway`.
    """
    gw = KubonaGateway(auth=auth, require_auth=require_auth,
                       audit_path=audit_path, ledger=ledger)
    gw.mount("control", {
        "register_loop": control.register_loop,
        "step_loop": control.step_loop,
        "list_loops": control.list_loops,
        "loop_status": control.loop_status,
        "pause_loop": control.pause_loop,
        "resume_loop": control.resume_loop,
        "kill_loop": control.kill_loop,
    })
    gw.mount("compiler", {"transpile_circuit": compiler.transpile_circuit,
                          "lower_circuit": compiler.lower_circuit,
                          "compile_circuit": compiler.compile_circuit})
    gw.mount("execution", {
        "submit_job": execution.submit_job,
        "submit_qubo_job": execution.submit_qubo_job,
        "get_job_status": execution.get_job_status,
        "get_result": execution.get_result,
        "run_zne_job": execution.run_zne_job,
        "cancel_job": execution.cancel_job,
        "session_status": execution.session_status,
        "close_session": execution.close_session,
        "list_provider_registry": execution.list_provider_registry,
    })
    gw.mount("cost", {
        "codesign_rerun": cost.codesign_rerun,
        "codesign_spec": cost.codesign_spec,
        "codesign_evaluate": cost.codesign_evaluate,
        "codesign_frontier": cost.codesign_frontier,
        "codesign_verify": cost.codesign_verify,
        "codesign_claim": cost.codesign_claim,
        "create_session": cost.create_session,
        "estimate_cost": cost.estimate_cost,
        "request_approval": cost.request_approval,
        "hold_approval": cost.hold_approval,
        "approve_approval": cost.approve_approval,
        "reject_approval": cost.reject_approval,
        "session_burn_rate": cost.session_burn_rate,
        "quote_payment": cost.quote_payment,
        "verify_payment": cost.verify_payment,
    })
    gw.mount("provenance", {"write_record": provenance.write_record, "query_records": provenance.query_records})
    gw.mount("world", {
        "world_look": world.world_look,
        "world_probe": world.world_probe,
        "world_anchor": world.world_anchor,
        "world_gaze": world.world_gaze,
        "world_summon": world.world_summon,
        "world_handoff": world.world_handoff,
        "world_replay": world.world_replay,
    })
    gw.mount("science", {
        "get_classical_anchor": science.get_classical_anchor,
        "run_experiment": science.run_experiment,
        "plan_discovery": science.plan_discovery,
        "run_discovery": science.run_discovery,
        "list_hypotheses": science.list_hypotheses,
        "propose_hypothesis": science.propose_hypothesis,
        "get_research_graph": science.get_research_graph,
        "recall_memory": science.recall_memory,
        "retain_memory": science.retain_memory,
        "verify_manuscript": science.verify_manuscript,
        "get_session_autonomy": science.get_session_autonomy,
        "run_classical_challenger": science.run_classical_challenger,
        "select_active_space": science.select_active_space,
        "export_chemistry": science.export_chemistry,
        "get_chemistry_bundle": science.get_chemistry_bundle,
        "compare_chemistry_cost": science.compare_chemistry_cost,
        "check_active_space_consistency": science.check_active_space_consistency,
        "estimate_chemistry_resources": science.estimate_chemistry_resources,
        "screen_chemistry_safety": science.screen_chemistry_safety,
        "run_chemistry_qse": science.run_chemistry_qse,
        "run_fragment_embedding": science.run_fragment_embedding,
        "run_vibrational_analysis": science.run_vibrational_analysis,
        "run_chem_bio_lead": science.run_chem_bio_lead,
        "fit_chemistry_mlip": science.fit_chemistry_mlip,
        "run_chemistry_harness": science.run_chemistry_harness,
        "run_qec_chemistry": science.run_qec_chemistry,
        "run_sqdrift": science.run_sqdrift,
        "run_skqd": science.run_skqd,
        "audit_chemistry_circuit": science.audit_chemistry_circuit,
        "replay_chemistry_result": science.replay_chemistry_result,
        "run_chemistry_worker_batch": science.run_chemistry_worker_batch,
        "run_chemistry_qpe": science.run_chemistry_qpe,
        "run_chemistry_aimd": science.run_chemistry_aimd,
        "run_chemistry_nmr": science.run_chemistry_nmr,
        "run_chemistry_pbc_dft": science.run_chemistry_pbc_dft,
        "run_chemistry_plane_wave_dft": science.run_chemistry_plane_wave_dft,
        "build_chemistry_publication": science.build_chemistry_publication,
        "verify_chemistry_publication": science.verify_chemistry_publication,
    })
    gw.mount("crypto_audit", {
        "scan_repo": crypto_audit.scan_repo,
        "verify_report": crypto_audit.verify_report,
        "policy_summary": crypto_audit.policy_summary,
        "export_cbom": crypto_audit.export_cbom,
        "explain_finding": crypto_audit.explain_finding,
    })
    gw.mount("literature", {
        "literature_search": literature.literature_search,
        "literature_get_paper": literature.literature_get_paper,
        "literature_get_direction": literature.literature_get_direction,
        "literature_get_direction_papers": literature.literature_get_direction_papers,
        "literature_get_hypothesis": literature.literature_get_hypothesis,
        "literature_get_resource": literature.literature_get_resource,
        "literature_get_author_context": literature.literature_get_author_context,
        "literature_search_benchmarks": literature.literature_search_benchmarks,
        "literature_get_benchmark_results": literature.literature_get_benchmark_results,
        "literature_get_paper_benchmarks": literature.literature_get_paper_benchmarks,
    })
    # Phase-0 money rail: paid dispatches behind human approval. Free-tier
    # simulators auto-allow inside the builders; anything that can spend > 0
    # demands a packet sealed with KUBONA_APPROVAL_SECRET (unconfigured
    # deployments fail closed on paid paths, free paths unaffected).
    gw.require_approval("execution", "submit_job",
                        execution.submit_job_approval_builder,
                        secret=approval_secret_from_env())
    gw.require_approval("execution", "submit_qubo_job",
                        execution.submit_qubo_job_approval_builder,
                        secret=approval_secret_from_env())
    return gw
