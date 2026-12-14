# Live end-to-end browser audit — 2026-12-13

**Audit baseline:** `87907a54` · **fixes:** `dca1bda2` · **Stack:** production compose (console, kubonad, bridge,
MCP, backup, sandboxd) · **Browser:** real Chrome via Playwright.

A full live audit was run against the real compose stack, not mocks. The
detailed evidence bundle (raw logs, JSON, 22 surface screenshots) lives in
`dev-docs/live-e2e-audit-2026-12-13/` on the operator machine.

## Results

| Check | Result |
|---|---|
| Functional live E2E | **71 passed, 0 failed, 0 flaky**, 2 opt-in perf skipped |
| Authenticated surface sweep | **22/22** surface/tab URLs, 891 buttons, 262 inputs |
| Errors during sweep | **0** page errors, 0 console errors, 0 4xx/5xx |
| Workbench/observatory perf | **3/3** (60.6 fps, p95 16.7–16.8 ms at 101 and 329 objects) |
| Live copilot proposal | passes after the streaming fallback fix |

Covered: shell/navigation, anonymous and multi-lab auth, workbench a11y/perf,
console journeys, blackboard/research/mission surfaces, research-live rails,
VQE and QEC experiments, claims/disputes, manuscript draft→verify→sign→deposit,
missions, copilot tools and agents, publication preview, streams, LLM settings,
runtime budgets.

## Gaps found

1. **Fixed:** the streaming copilot path lacked the non-streaming
   `fallbackProposal`; a tool-only model turn could return no proposal card.
2. **Fixed:** the proposal card rendered only `target` (often “VQE”), hiding the
   molecule.
3. **Fixed:** deep-linked claims/blackboard issued unscoped API reads and logged
   400s; both now show a select-a-campaign state.
4. **Fixed:** mock fixtures omitted `tool_approval.inbox`, `agents.custom`, and
   `jobs.list` shapes; live tests used an ambiguous proposal locator and an
   unscoped job read.
5. **Open (Wave K):** the durable lab queue contains `qec_schedule_rank` rows
   with no registered executor; worker health is aggregate rather than per type.
6. **Open (Wave K):** copilot has no one-click “retry final answer” after a
   tool-only turn.
7. **Documentation:** visual pixel baselines are CI-Linux authority; local
   macOS Chrome comparisons are not.

Follow-ups and acceptance criteria are recorded as Wave K in
`dev-docs/production-completion-plan-2026-12-12/IMPLEMENTATION-PLAN-2026-12-12.md`
(K-01…K-10). The plan now reads **165 `[x]`, 5 `[ ]`, 0 `[~]`**.

Hosted final gate at `dca1bda2`: `develop` CI 23/23 (`49191598546`),
Console E2E 133 passed including the live sweep (`49191598558`); `main` CI
23/23 (`49191598550`), Console E2E 133 passed (`49191598492`).
