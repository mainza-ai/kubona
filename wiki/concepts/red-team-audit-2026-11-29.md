---
type: concept
name: Kubona red-team audit (2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [audit, red-team, security, correctness, testing, plan]
sources: [source-architecture-paper, source-lacuna-research-map-2026, source-local-ai-stack-2026]
status: tracked
---

# Kubona red-team audit (2026-11-29)

> **Scope.** Full-tree audit of the implementation after the PRA program:
> Go core (`platform/core`, 50 packages), Python bridge/runtime, console,
> contracts, compose, and the new research kernel/worker. The audit combined
> `go vet ./...`, race tests, coverage, full Python tests, Playwright, live
> pipeline tests, adversarial API calls, and line-level review of every new
> PRA file. No push was made.

## Verdict

The PRA plan is implemented and live-tested, and the full Kubona pipeline now
passes end to end. The red-team pass found **four real implementation defects**
and **two coverage/dispatch gaps** in the new work; all six are fixed or
covered below. The remaining issues are explicitly scoped, documented product
limits (payment broadcast, vendor placeholders, Lean proof synthesis, one
console presentation), not hidden shortcuts.

## Evidence baseline

- **Go:** 50 packages; full `go test ./...` green; `go vet ./...` clean;
  race tests green on `research`, `literature`, `memory`, `hypotheses`, `api`.
- **Python:** full suite **1,436 passed / 39 skipped**; the 36 Docker/sandbox
  skips were then run explicitly with `KUBONA_SANDBOX_CONTAINER=1` and
  **94 sandbox/codeexec tests passed**. Only 3 optional-SDK tests
  (langgraph/pytket/pyquil) remain dependency-gated.
- **Playwright:** **37/37, zero skips** with `KUBONA_PERF=1`.
- **No-skip pipeline:** `scripts/kubona_pipeline_e2e.py` **26/26**.
- **Research scenario:** `scripts/research_e2e.py` **54/54**.
- **New kernel coverage:** 62% → **70%** after adversarial tests; literature
  61%; memory 73%; hypotheses 86%.

## Findings and remediation

| ID | Severity | Finding | Status |
|---|---|---|---|
| **RT-01** | Critical | `/goal` Markdown command was shadowed by the goal plugin's own registered command, so the supplied Autonomous Goal Protocol never ran. | **Fixed:** plugin set to `registerCommand:false`; `goal.md` is now the real `/goal`; `opencode api get /api/command` confirms it; `goal_set` bootstrap preserves auto-continue. |
| **RT-02** | High | `/api/research/run` accepted a caller-supplied path for `negatives_add/list`, an arbitrary-file-write primitive for any bearer. | **Fixed:** API overrides the path with `KUBONA_STATE_DIR/research/negative-results.jsonl`; library/CLI retain explicit paths. Regression test covers a hostile path. |
| **RT-03** | High | Reproduction executed a command but never checked expected output, and the Go executor omitted `--cap-drop ALL`. | **Fixed:** `expect_stdout_contains` is verified after execution; executor now drops all capabilities; tests cover both. |
| **RT-04** | Medium | Persistent twin store accepted `NaN`/`Inf` metrics, poisoning drift arithmetic. | **Fixed:** finite validation on save; regression test. |
| **RT-05** | Medium | `CausalGraph.TopologicalOrder` iterated a map, so the same DAG could return different orders. | **Fixed:** sorted node iteration; determinism test. |
| **RT-06** | Medium | New research/literature code had 61–62% coverage; `Run` dispatch, persistence paths, and several refusal branches were unexercised. | **Fixed:** adversarial tests for dispatch, persistence, invalid metrics, capacity errors, initialization, empty queries, and service paths; coverage 70%. |
| **RT-07** | Medium | PRA-04 stopped at GP-EI; no shadow promotion decision existed. | **Fixed:** forward selector backtest + `selector_backtest` API + promotion gate + live check. |
| **RT-08** | Medium | PRA-15 generated benchmarks but had no eval runner. | **Fixed:** seeded answer-bearing tasks evaluated through the live model; `benchmark-eval` CLI + live check. |
| **RT-09** | Medium | 39 Python skips could hide untested paths. | **Closed for this host:** 36 Docker/sandbox skips ran explicitly and passed (94 tests); only 3 optional-SDK tests remain dependency-gated. |
| **RT-10** | Medium | Playwright performance tests were opt-in and skipped by default. | **Closed for this run:** `KUBONA_PERF=1` executed 37/37 with zero skips (60.6 fps at 101/329 objects). |
| **RT-11** | Low | `SortObservations` and the legacy in-memory `Twin` are redundant/dead relative to the persistent store. | **Deferred:** harmless utility code; removal is a cleanup, not a correctness risk. |
| **RT-12** | Low | QEC formal module emits a Lean theorem *stub*; payment broadcast is still interface-only; IonQ capability rows remain placeholders. | **Documented:** do not cite these as completed capabilities; plan tracks them separately. |

## Adversarial checks performed

- Malformed/oversized research payloads, unknown kinds, Python-worker 501s.
- Hostile `negatives_add` path; server-owned storage verified.
- Empty/duplicate/cyclic causal graphs; deterministic order.
- Non-finite twin metrics; corrupt/missing persistence files.
- Federated claim without grant; raw claim text never persisted.
- Air-gapped literature search; Lacuna RPC init/session/content parsing.
- Empty/oversized benchmark requests; generated contaminated instances.
- Reproduction hash mismatch, disabled execution, expected-output mismatch.
- LLM route with no eval cards; route threshold refusal.
- Full job failure hook writes a research negative atom without changing job outcome.
- Hindsight tier consolidation, persisted tier, and session authorization.
- Cloud primary + local fallback inference; local 768-d embeddings.

## Remaining plan (Phase D — hardening)

1. **RT-11 cleanup:** remove `SortObservations` or move it to an internal test helper; retire the legacy `Twin` type in favor of `TwinStore`.
2. **RT-12 proof/payment:** wire the Lean kernel path or label the formal module "stub-only" in every API response; keep payment broadcast disabled until the Phase-5 rail.
3. **RT-12 vendor truth:** IonQ/other placeholders stay `status: planned` until a recorded live run; no capability claim from schema rows.
4. **RT-06 coverage:** raise research/literature to ≥75% with branch tests for JSON corruption, Docker failures, and HTTP error parsing.
5. **RT-09 environment:** run the Docker/sandbox and optional-SDK suites on a host with the runner image and extras; record pass/fail separately.
6. **PRA-06 console:** add a read-only Research Evidence panel for `process_eval`/`tribunal_consensus` (the API is already live).

## Relation to the plan

The PRA mechanisms, product wiring, hybrid inference, `/goal` command, and
no-skip pipeline are complete. Phase D is hardening/cleanup, not a missing
PRA implementation.

## Related

[[kubona-platform-research-audit-2026-11-29]] ·
[[kubona-ml-self-reliance-audit-2026-11-29]] · [[implementation-gaps]] ·
[[risks]] · [[questions]] · [[roadmap]]
