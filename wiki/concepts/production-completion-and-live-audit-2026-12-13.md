---
type: concept
tags: [production, verification, audit, live-e2e, console, schema]
date: 2026-12-13
updated: 2026-12-16
status: living
sources: [source-architecture-paper]
---

# Production completion and live browser audit (2026-12-13)

> ⚑ **Correction (2026-12-17):** current generated counts/schema live in
> `docs/repo-counts.md`; at `471c1457` they are **200** routes, **234** OpenAPI
> paths / **280** operations, **60** Go packages / **1,553** Go tests, **235**
> console test files / **1,318** cases, **9** MCP servers / **69** tools, **211**
> wiki pages, ledger schema **36**. Hosted CI `49986085194` + Console E2E
> `49986085261` are green on `main` (develop `49984342741` / `49984342891` also
> green) at `471c1457`, and live `kubona-prod` was verified healthy there. The
> previous 2026-12-16 refresh text below is retained as history. See
> [[remaining-work]], [[implementation-gaps]], [[cross-platform-sandbox-hosts]],
> and [[post-quantum-cryptography-guide]].
>
> ⚑ **Dated record (2026-12-13; status refreshed 2026-12-16):** this page
> preserves the 2026-12-13 audit snapshot. Since then Wave K closed (K-06/K-07
> worker executors + per-type health, K-08 copilot retry, K-09 hosted live
> sweep, K-10 Linux visual authority), the PQC/security program completed, and
> generated counts/schema were refreshed at 994ebf84 (200 routes, 234 OpenAPI
> paths / 280 operations, 60 Go packages, 235 console test files / 1,315 cases,
> 9 MCP servers / 69 tools, 210 wiki pages, schema 35; hosted CI 49883522439 +
> Console E2E 49883522461 green on develop). The 2026-12-13 snapshot and
> 2026-12-16 refresh are historical; see the 2026-12-17 correction above.

This page records the state after the 170-item production-completion program
(145 original items + Wave J 15 + Wave K 10) and the first fully authenticated
live browser audit against the real compose stack. It supersedes earlier
"current state" prose where counts, schema, and partial-item status are
concerned; dated audit pages remain historical snapshots.

## Program state

- **145 original items:** 132 full items plus 13 recorded as partial.
- **Wave J (15 items):** closed all 13 partials by code, not relabeling:
  M3 readout for 5–10-qubit CDR and ISA `already_transpiled` (B-02); a durable
  background `lab_tasks` worker with heartbeat and health (C-10); claim summary
  plus G6/Gate 4–6 pickers (F-05); multi-output truth table and ledger pickers
  (F-06); all-settled-job evidence and domain conditions (F-09); measured EIG
  candidates/residuals and structured verdicts (F-10); shared DAG, QEC plan
  specs, and Lab Knowledge create/retract (F-13); shared molecule geometry and
  QEC LER terrain (F-15/F-16); tribunal rounds/expansion/rebuttal (F-18);
  circuit preview and server defaults (F-22); catalog confirmation (F-23);
  filtered fleet cards and N/A badges (F-24). Schema 32 adds the claim summary.
- **Wave K (10 items):** K-01…K-05 closed by the live audit pass; K-06…K-10
  remain open. The master plan therefore reads **165 `[x]`, 5 `[ ]`, 0 `[~]`**
  (170 total). See [[remaining-work]] for the open list.

## Live browser audit

Run at `dca1bda2` on the production compose stack with real Chrome and the
live API, after a verified pre-audit backup:

| Check | Result |
|---|---|
| Functional live E2E | **71 passed / 0 failed / 0 flaky**, 2 opt-in perf skipped |
| Authenticated surface sweep | **22/22** surface/tab URLs, 891 buttons, 262 inputs |
| Live errors | 0 page errors, 0 console errors, 0 4xx/5xx API responses |
| Workbench/observatory perf | 3/3 (60.6 fps, p95 16.7–16.8 ms at 101/329 objects) |
| Hosted CI / Console E2E | 23/23 and 133 passed on `develop` and `main` |

The pass found and fixed three product gaps (streaming copilot lacked the
server-fallback proposal; the proposal card hid the molecule; deep-linked
claims/blackboard issued unscoped reads) and two test-harness gaps (incomplete
mocks; unscoped job-detail read and ambiguous locator). The permanent
authenticated sweep is `platform/console/e2e/live-audit.spec.ts`.

Evidence: `docs/live-e2e-audit-2026-12-13.md`,
`docs/comprehensive-implementation-audit-2026-12-13.md`, and the local bundle
`dev-docs/live-e2e-audit-2026-12-13/` (raw logs, JSON, 22 screenshots).

## Open follow-ups

- **K-06** every enqueuable lab task type is registered or refused; unsupported
  rows fail/dead-letter with a reason so nothing sits queued forever.
- **K-07** per-task-type worker health and oldest-queued age.
- **K-08** copilot retry-final-answer after a tool-only turn.
- **K-09** run the authenticated live sweep in the hosted E2E lane (it already
  runs locally and in the current suite).
- **K-10** document CI-only visual baselines and suppress false local pixel
  comparisons.

The concrete live example is three `qec_schedule_rank` rows queued while the
worker registers only `review_followup`; the health route reported
`queued_tasks: 3` with zero completions. That is a queue-executor gap, not a
storage gap.

## Current generated counts

Use `docs/repo-counts.md`, not prose, as the authority. At this pass:
**193** HTTP route patterns, **221** OpenAPI paths / **264** operations,
**55** Go packages / **1,445** Go test functions, **252** Python test files
(+10 bridge), **227** console test files / **1,267** cases, **36** Rust tests,
**8** MCP servers / **64** tools, and **208** wiki pages; ledger schema **32**.

See [[platform-architecture-diagram]], [[overview]], [[roadmap]],
[[implementation-gaps]], and [[risks]] for the corrected current prose.
