"""Measure the served MCP surface (leanrea I1): every mounted tool as
{name, description, inputSchema} from live signatures, summed bytes.
Single source for bench/ctx.sh and the CI budget gate — one measurer,
never two copies that rot apart."""

from __future__ import annotations

import inspect
import json
import sys

# Surface budget: measured ~8 KB (2026-10-17) → 16 KB headroom → 18 KB
# (2026-10-29, deliberate raise, reviewed per-tool below — NOT drift).
# Growth past this fails CI (test_mcp_surface.py). Raise deliberately,
# with a reviewed per-tool justification (L5), never by drift.
#
# 2026-10-29 composition at 17,197 bytes (per-tool leaders): every paid or
# mutating tool now carries an injected `caller` identity param (Phase-1
# tenancy: submit_job 1873, cancel_job 1143, …), paid submits carry
# `approval_id` (Phase-0 gate: submit_job, submit_qubo_job 1543), and
# ownership gates added params to close_session + recall paths (Phase-2).
# All three growth drivers are security-required surface, each asserted by
# bypass-refusal tests — shrinking them would weaken the gates. The
# descriptions themselves were NOT trimmed here (agent-facing prose is a
# separate leanness pass, not a budget dodge). Ratchet still holds: any
# future growth past 18 KB fails until justified the same way.
# 2026-11-20 composition at 21,963 bytes (7 servers / 49 tools): added the
# `science` MCP server (11 tools: get_classical_anchor, run_experiment,
# plan_discovery, run_discovery, list_hypotheses, propose_hypothesis,
# get_research_graph, recall_memory, retain_memory, verify_manuscript,
# get_session_autonomy) so external MCP agents can reach Kubona's classical
# anchor, experiment, discovery, hypothesis, memory, publication, and autonomy
# rails. Context-flooding countermeasure: unified MCP server supports
# `--profile` / `?profile=` scoping (read-only, science, governance, ops, world).
# 2026-12-02 composition at 26,858 bytes (8 servers / 62 tools): added the
# `literature` MCP server (8 tools, 2,661 bytes: search_lacuna, get_hypothesis,
# get_direction, get_paper, get_direction_papers, sample_alien_hypotheses,
# get_research_map, verify_claim_against_literature) for sovereign default-off
# Lacuna literature research and Kubona's local Experiment Atoms + Alien
# Sampler. Profile scoping (`--profile` / `?profile=`) continues to prevent
# context flooding for focused agent roles.
# 2026-12-18 composition at 37,048 bytes (9 servers / 85 tools, deliberate
# raise from 28 KB): the approved chemistry program added 16 reviewed chemistry
# tools (7,931 bytes schema+doc surface) plus the expanded run_experiment kind
# list. Per-tool leaders: compare_chemistry_cost 716, estimate_chemistry_resources
# 704, run_qec_chemistry 664, run_sqdrift 609, run_chem_bio_lead 575,
# run_classical_challenger 549, select_active_space 553, screen_chemistry_safety
# 513, run_chemistry_qse 512; the rest are <= 435 bytes each. These are the
# governed chemistry entry points whose arguments/refusal semantics cannot be
# omitted from the MCP schema without breaking external agent callers; no
# existing tool description was inflated and the 38 KB ceiling keeps 840 bytes
# of headroom. Future growth still fails until deliberately justified.
# 2026-12-19 composition at 38,310 bytes (9 servers / 88 tools): added
# run_skqd, audit_chemistry_circuit, and replay_chemistry_result (1,262 bytes)
# to close the remaining circuit-sampling/adversarial/replay MCP gaps.
# 2026-12-19 composition at 40,227 bytes (9 servers / 93 tools, deliberate
# raise from 38 KB to 42 KB): added five reviewed chemistry tools exposing the
# new executable QPE, AIMD, k-point PBC DFT, publication build, and publication
# verification lanes (+1,917 bytes; no existing description inflated). These
# are the governed entry points for the new bounded research lanes, and the
# 42 KB ceiling left 2,781 bytes headroom. 2026-12-19 fifth continuation at
# 41,062 bytes (9 servers / 95 tools): added run_chemistry_worker_batch and
# run_chemistry_plane_wave_dft (+835 bytes; no existing description changed).
# Later chemistry continuations widened run_chemistry_aimd (PCM + adiabatic
# excited-state options), added run_chemistry_nmr (96 tools) and widened
# run_fragment_embedding for multi-fragment DMET (41,502 bytes, 1,506 bytes
# headroom) within the unchanged ceiling. Future growth still fails until
# deliberately justified.
SURFACE_BUDGET_BYTES = 42 * 1024


def _schema(fn) -> dict:
    sig = inspect.signature(fn)
    props, req = {}, []
    for n, p in sig.parameters.items():
        t = "string"
        ann = str(p.annotation)
        if p.annotation in (int,) or "int" in ann:
            t = "integer"
        elif p.annotation in (float,) or "float" in ann:
            t = "number"
        elif p.annotation in (bool,) or "bool" in ann:
            t = "boolean"
        props[n] = {"type": t}
        if p.default is inspect.Parameter.empty:
            req.append(n)
    return {"type": "object", "properties": props, "required": req}


def measure() -> tuple[list[dict], int]:
    """(tool_entries, total_bytes) over the production mount table.

    Derives from the LIVE gateway registry (never a hardcoded tool
    list — a hardcoded list undercounts new tools, failing open).
    """
    from kubona.mcp.servers._mount import build_gateway

    gw = build_gateway(require_auth=False)
    mounted = gw.mounted_tools()
    entries = []
    for server in sorted(mounted):
        for name in sorted(mounted[server]):
            fn = mounted[server][name]
            entries.append({
                "server": server,
                "name": name,
                "description": fn.__doc__ or "",
                "inputSchema": _schema(fn),
            })
    total = sum(len(json.dumps(e)) for e in entries)
    return entries, total


def main() -> int:
    budget = SURFACE_BUDGET_BYTES
    if "--budget" in sys.argv:
        budget = int(sys.argv[sys.argv.index("--budget") + 1])
    entries, total = measure()
    by_server: dict[str, int] = {}
    for e in entries:
        by_server[e["server"]] = by_server.get(e["server"], 0) + 1
    print(f"tools: {len(entries)} {by_server}")
    print(f"surface: {total} bytes (~{total // 4} tokens), budget: {budget}")
    if total > budget:
        print(f"OVER BUDGET by {total - budget} bytes: justify per tool (L5) or raise deliberately")
        return 1
    print("within budget")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
