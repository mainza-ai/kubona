---
type: concept
name: Workbench, Mission Control and PDF preview audit (2026-12-03)
date: 2026-12-03
updated: 2026-12-03
tags: [console, workbench, mission, pdf, audit, ux, plan, provenance]
sources: [source-architecture-paper, source-frontier-repo-audit-2026]
status: tracked
---

# Workbench, Mission Control and PDF preview audit (2026-12-03)

Operator-reported defects on 2026-12-03: the Spatial Workbench's job count did
not match the job card, Mission Control's experiment step failed with an
ImportError, and the compiled PDF preview was blank. This page records the
findings, the fixes landed in the same pass, and the plan for the remaining
gaps. The operational detail and evidence live in
[`docs/workbench-mission-control-audit-2026-12-03.md`](../../docs/workbench-mission-control-audit-2026-12-03.md).

## Findings and fixes

| ID | Finding | Root cause | Disposition |
|---|---|---|---|
| **F-01** | `Jobs 1` chip beside a card reading `Runs 5 (4 folded)` | The chip counted **cards**; a folded repeat series is one card for N ledger runs. | Fixed: `Jobs 1 · 5 runs` (cards · ledger runs) plus a tooltip; `All` still counts visible cards. |
| **F-02** | `experiment failed: cannot import name 'run_vqe_experiment'` | The mission adapter named a function that has never existed; no test covered the `experiment` step domain. | Fixed: the adapter calls the real `run_vqe()` (local simulator, `$0.00`), validates the backend, and reports measured energy, FCI anchor, uncertainty, and claimability honestly. |
| **F-03** | Blank compiled-PDF pane after **Build PDF** | The preview delegated to the browser's native PDF plugin; without it the `blob:` frame navigation aborts silently (`net::ERR_ABORTED`, frame URL `''`). A rebuilt manuscript also kept the old blob. | Fixed: PDF.js renders same-origin canvases, every failure is a visible `role="alert"` with Retry/Download, and the preview resets on manuscript id/build hash. |
| **F-04** | Two more latent ImportErrors (`kubona.ml.dataset`, `kubona.ml.trainer`, `kubona.research.literature_kg`) and a wrong `ModelRegistry.register` call | Same class as F-02: adapters written against proposed module names/signatures, not the shipped ones. | Fixed: ML uses `datasets → predictors → registry` with the eval-gated promote; the Lacuna worker uses `LacunaClient` and fails closed with `refused:true`. |
| **F-05** | oMLX default model | Deployment env and persisted role fallbacks still named `Inkling-2-Mini-MLX-8bit`. | Changed to **`Inkling-2-Mini-Uncensored-MLX-oQ8`** in `.env`/.env.example/scripts and the live persisted settings (revision 22); `/api/llm/test` is `$0.00` and succeeds. |

The common thread is **register drift of a different kind**: not prose claiming
a prototype is production, but an adapter claiming a dependency it never had.
The fix class is to test the adapter path itself (bridge `domain=experiment`,
ML with records, Lacuna under air-gap), not only the happy-path helper it calls.

## Gaps (tracked, not yet implemented)

- **G-01 Mission continuity:** terminal (`aborted`/`failed`) missions cannot be
  cloned or retried from a checkpoint; the live failure stayed stuck after the
  code fix.
- **G-02 Ledger anchoring:** experiment/QEC mission steps run in-process and have
  no `job_id`; `stepHasMeasuredEvidence` accepts `measured:true` alone. A signed
  report can therefore describe evidence the job ledger cannot replay.
- **G-03 Step inputs:** the console cannot set molecule, shots, backend, budget,
  QEC distance/rounds, etc. "Run Step" uses defaults.
- **G-04 Step runtime:** the bridge call is capped at 60 s with no progress or
  cancel.
- **G-05 Mission events:** the SSE-capable events endpoint is not subscribed by
  the console; Refresh is manual.
- **G-06 Report inspection:** only a SHA-256 is shown; no viewer/download.
- **G-07 Spend/oversight semantics:** `measured —` vs `$0.00`, and human minutes
  derived from view time, are easy to misread.
- **G-08 Objective validation:** the live record preserved a malformed objective
  verbatim (`I4|` and an unbalanced parenthesis).
- **G-09 Blame → repair:** blame is advisory; no log link and no retry after a
  fix.
- **G-10 Count/pagination truth:** 50/160 job caps with no "showing N of M".
- **G-11 Folded card depth:** six run rows and a dense history line; no
  show-all/per-run link.
- **G-12 PDF accessibility:** canvas preview has no text layer or page controls;
  the HTML5 reader remains the accessible surface.
- **G-13 Build diagnostics:** raw LaTeX tail; no build-log viewer; `429` is
  generic.
- **G-14 Model drift:** env/persisted/catalogue model ids can diverge with no
  `/v1/models` validation.

## Plan

Phase 1 (mission continuity and provenance): clone/retry from checkpoint, real
job dispatch with a required `job_id`, typed step inputs, progress/cancel,
SSE subscription, report viewer, spend/oversight labels. Phase 2 (Workbench
truth): server totals + truncation notice, show-all runs, objective validation,
count semantics everywhere. Phase 3 (Publication): text layer/page controls,
build-log viewer, preview-failure telemetry. Phase 4 (models): `/v1/models`
validation and drift badges.

Acceptance criteria for each task are in the docs report; the first three phases
are ordinary correctness work, while Phase 1's ledger anchoring is the one that
protects a signed report from overclaiming.

## Execution update (2026-12-03)

The plan was executed after the audit commit `0b10494b`. Landed: mission
clone/retry-from-checkpoint (`POST /missions/{id}/clone`; terminal records stay
immutable), ledger-anchored experiment/QEC steps (`job_id` +
`evidence_mode:"ledger_job"`; the report carries `evidence_basis`), typed step
inputs, a live-tailing mission SSE endpoint plus console subscription, a report
viewer/download, explicit spend labels, job totals with a "Showing N of M"
notice, expandable run history, objective validation, PDF page navigation/zoom,
a build-log viewer, `429` build guidance, and a live-catalogue model-drift
warning. Deferred: PDF.js text layer (the HTML5 reader is the accessible text
surface) and server-side write-time model validation (a settings save must not
be blocked by an offline local engine; the warning appears on the next read).
