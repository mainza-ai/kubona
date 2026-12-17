---
type: concept
tags: [missions, autonomy, correction, verification]
date: 2026-12-13
updated: 2026-12-17
status: living
sources: [source-architecture-paper]
---

# Wave C correction pass (2026-12-13)

This page records what the production-completion Wave C actually changed and
which earlier claims are superseded. It is a correction register, not a
progress boast: every row names the landed behaviour and its test.

## Landed

| Item | Correction |
|---|---|
| C-01 | `/run` with `max_steps > 5` no longer clamps to five synchronous steps: it enqueues a leased background run and returns 202. One worker reloads the mission doc before every step, renews the lease, emits `mission_run_step`, and stops on pause/stop. Boot re-enqueues running missions and retries a still-live lease after 30 s. |
| C-04 | `budget_committed_usd` is committed (clamped to the session ceiling) and hydrated; `/step` and `/run` refuse `ceiling_exceeded` when spent + estimate exceeds it; settled job `actual_usd` accumulates into measured spend. |
| C-05 | Every tool call emits `tool_start` before dispatch, and the ask rung emits typed `tool_approval_required` with approval id/args hash/preview. |
| C-06 | Boolean taint is replaced by the `pkg/ifc` integrity lattice: lifecycle/ledger outputs are trusted, literature/web are external, and only external text blocks effectful tools (unknown read-all is external). |
| C-10 | `RunCycle` leases the exact task it enqueued, not the highest-priority task of that type. |
| C-12 | Belief states and taste audits persisted in schema 29 at that pass (current schema **36** as of 2026-12-17); getting beliefs folds newly settled `server_measured` QEC runs exactly once; `review-tasks` can enqueue durable lab tasks. |
| C-15 | Signed mission reports carry `summary.per_step`/outcomes/metrics/verification. |
| C-17 | Failed/aborted missions retry into a new mission from the highest-step checkpoint; completed missions refuse and the source is immutable. |
| C-18 | An unbalanced objective is stored raw with `objective_warning` instead of being silently blocked or rewritten. |

## Still open (honest)

C-02 paper-stage rails, C-03 math/ML/advantage job rows, C-08 persisted tool
cards, C-09 custom-agent execution, C-11 job-rail lab cycles, C-14 P6/P7
wiring, and the E-01 role model remain open. No claim in this page should be
read as those being finished.

## Superseded claims

> ⚑ Correction: earlier prose said `/run` was a "bounded multi-step loop
> (1..5 steps)". That is true only for the synchronous path; a larger budget is
> now a durable background run with a configurable cap.

> ⚑ Correction: earlier prose said mission spend columns were dead. They are
> now committed, hydrated, enforced and accumulated from settled job spend.
