# Workbench, Mission Control and Publication preview audit (2026-12-03)

This page records the operator-reported defects of 2026-12-03, their root causes,
the fixes landed in the same pass, and the implementation plan for the remaining
gaps. It is the operational companion to
[`wiki/concepts/workbench-mission-control-audit-2026-12-03.md`](../wiki/concepts/workbench-mission-control-audit-2026-12-03.md).

**Evidence base.** Two operator screenshots (Spatial Workbench job card; Mission
Control failed step), the live local ledger (`kubona.db` copied read-only from
`kubona-prod-kubonad-1`), the live compose stack (`kubonad`, `bridge`, `console`,
`sandboxd` all healthy), and a Playwright run with the bundled Chromium build —
the environment that has **no native PDF viewer**. No QPU job was dispatched;
measured spend stayed `$0.00`.

## Executive summary

| # | Report | Root cause | Status |
|---|---|---|---|
| F-01 | "the # of jobs don't seem to be accurately displayed on the ui" | The **Jobs** filter chip counted job *cards*, while a folded repeat series is one card for N ledger runs. With 5 settled `vqe_run` rows the card said `Runs 5 (4 folded)` and the chip said `Jobs 1`. | **Fixed**: chip now reads `Jobs 1 · 5 runs` (card count · ledger-run count) with an explanatory tooltip; regression test added. |
| F-02 | "errors in mission control" — `experiment failed: cannot import name 'run_vqe_experiment' from 'experiments'` | The Wave-3 mission adapter imported `run_vqe_experiment`, a function that **has never existed** in `platform/bridge/experiments.py` (history search: no commit ever defined it). No test covered the `domain="experiment"` mission path. | **Fixed**: the adapter now calls the real `run_vqe()` used by the manual VQE rail, validates the local-only backend, and reports measured energy/anchor/uncertainty/claimable honestly. Regression test covers the bridge path; live mission step now completes. |
| F-03 | "pdf is blank after building pdf" | The PDF tab embedded the compiled PDF as a `blob:` URL in an `<iframe>` and delegated rendering to the browser's native PDF plugin. In Chromium without that plugin (and in hardened/embedded browsers) the navigation is **aborted silently** (`net::ERR_ABORTED`, frame URL `''`), leaving a blank pane with no error. The same effect had a second bug: a rebuilt or different manuscript kept the previous `pdfUrl` because the load effect returned while `pdfUrl !== null`. | **Fixed**: `PdfCanvasPreview` renders the fetched bytes with PDF.js onto same-origin canvases, reports every failure with `role="alert"` + Retry + Download, resets on `id`/`build_hash`, and offers "Open in new tab". Verified in plugin-less Chromium: 3 canvases, "3 pages rendered from the compiled PDF". |
| F-04 | (found while auditing F-02's class) | Two more mission/research paths imported modules that do not exist: `kubona.ml.dataset` / `kubona.ml.trainer` (the real modules are `datasets.py` / `predictors.py`) and `kubona.research.literature_kg` (the real path is `kubona.research.lacuna.LacunaClient`). The ML branch also called `ModelRegistry.register()` with the wrong signature. | **Fixed**: ML step now uses `build_experiment_dataset → train_advisory_predictor → ModelRegistry.register → promote` and reports the eval gate outcome; the Lacuna worker uses the reviewed client and returns a structured `refused` result under air-gap/disabled policy. Tests added for both. |
| F-05 | "use Inkling-2-Mini-Uncensored-MLX-oQ8 as default for omlx" | The live deployment had `OMLX_MODEL=Inkling-2-Mini-MLX-8bit` and the persisted LLM settings carried that model as every role's oMLX fallback. | **Changed**: repo `.env`, `.env.example` documentation, and `scripts/research_e2e.py` now name `Inkling-2-Mini-Uncensored-MLX-oQ8`; the live persisted settings were updated (revision 22) and the container recreated with the new `OMLX_MODEL`. `/api/llm/test` returns `success:true`, `$0.00`. |

## F-01 — Job counts are card counts, not run counts

The Workbench groups repeatable job types (`vqe_run`, `qaoa_run`, `spin_chain`,
`geometry_optimization`, `lattice_dynamics`, `conjecture_run`, …) into one card
so a repeat series does not flood the canvas. That folding is correct. The
counts, however, were computed by filtering **objects**:

```ts
jobs: filterWorkbenchObjects(visibleObjects, 'jobs').length
```

so a card that said `Runs 5 (4 folded)` sat next to a chip that said `Jobs 1`.
The SQLite ledger for the operator's session (`02b9c3aa…`, "Test 1") confirms
five `vqe_run` jobs at capture time (`5d056c98`, `d5298aab`, `ca091241`,
`73dc7350`, `ee390d3d`), and a sixth at `02:51:12` (`a239c2be`) after the
screenshot. The card's `Runs 5` was therefore correct; the chip was not.

**Fix.** The chip now reports both numbers when they differ and keeps the card
filter semantics:

```
All 12   Spine 9   Jobs 1 · 5 runs   Issues 2
```

The tooltip states "1 job cards folding 5 ledger runs; open a card to see every
run". `All` remains the number of visible cards (with a tooltip that says folded
runs count once on the canvas). Regression test:
`Workbench.component.test.tsx › counts folded repeat runs in the Jobs chip
instead of only the card`.

**Residual (G-10).** The Workbench parses at most 160 jobs and the job list API
returns up to 50 by default; there is no "showing N of M" indicator. On a large
session the canvas can silently show fewer runs than the ledger holds. Plan:
surface the server total and a visible truncation notice.

## F-02 — Mission experiment step ImportError

Live record (`mis_mx6xy4h7`, session `02b9c3aa…`):

```
#1 · experiment — Server-orchestrated experiment step #1
experiment failed: cannot import name 'run_vqe_experiment' from 'experiments'
(/app/bridge/experiments.py)
blame: code_bug → patch_code     failed
```

The adapter at `platform/bridge/server.py` (`kind == "mission_step"`,
`domain == "experiment"`) called a function that does not exist. The blame
classifier was right: this was a code bug. The reason no gate caught it is that
the Wave-3 tests covered `ml`, `math`, `advantage`, and `qec` mission steps but
never `experiment`.

**Fix.** The adapter now calls the same validated entry point as the manual rail:

```python
from experiments import run_vqe
vqe_res = run_vqe(molecule=mol, bond_distance=bond, layers=layers,
                  shots=shots, seed=seed, max_iterations=max_iterations,
                  ansatz_family=...)
```

It refuses any non-local backend (`local_simulator`/`aer` only, `$0.00`),
rejects a non-success result instead of fabricating one, and reports
`energy_ha`, `exact_energy_ha`, `uncertainty_ha`, `ci95_mha`, `delta_mha`,
`claimable`, `shots`, `seed`, `layers`, `ansatz_family`, `backend`,
`hardware:false`, and the result SHA-256. It does **not** invent a `job_id`.

Live proof after rebuilding the bridge:

```
status  completed
summary Measured H2 VQE (R=0.735 A, 512 shots): E=-1.123091 Ha vs exact
        -1.137306 Ha (|Δ|=14.21 mHa, claimable=False)
evidence measured=true, backend=qiskit-aer-simulator, hardware=false,
         uncertainty_ha=0.01338, ci95_mha=26.23, result_sha256=1c6aacde…
job_id  (none)
```

The step is a measured result and an honest scientific verdict (`claimable`
false at this shot count), not a green badge for "chemical accuracy achieved".

**Residual (G-02, production bar).** Mission steps still run in-process in the
bridge. The evidence is measured but **not anchored to a ledger job row**: the
step has no `job_id`, and `stepHasMeasuredEvidence` accepts
`evidence.measured == true` as sufficient. A mission report can therefore claim
a measured step that `kubona replay`/the job ledger cannot reproduce. Plan:
dispatch mission experiments as real `vqe_run`/QEC jobs and require the job id
for a completed step in those domains.

## F-03 — Blank PDF preview

Reproduction with the bundled Playwright Chromium against the live console:
clicking **Build PDF** succeeded (`200`), the artifact fetch succeeded (`200`,
`application/pdf`), the iframe received the correct `blob:` URL — and the frame
stayed at URL `''`:

```
iframe attrs { src: 'blob:http://localhost:3000/…', srcdocLen: 0 }
reqfail: blob:http://localhost:3000/… net::ERR_ABORTED
frames: [ 'http://localhost:3000/?surface=proofs&tab=manuscripts', '' ]
```

The same bytes rendered in desktop Chrome, where the frame list includes
`chrome-extension://mhjfbmdgcfjbbpaeojofohoefgiehjai/index.html` (Chrome's
built-in PDF viewer). The blank pane is therefore an environment-dependent
silent failure: the app asked the browser to render the document and never
checked whether it did. The existing CSP is not the cause (`frame-src 'self'
blob:` allows the blob; the PDF plugin frame loads in Chrome).

**Fix.** `platform/console/src/components/surfaces/PdfCanvasPreview.tsx`:

- fetches `main.pdf` through the existing authenticated artifact helper,
- dynamic-imports `pdfjs-dist` only when the PDF tab opens,
- renders every page to a same-origin `<canvas>` at the container width (DPR
  capped at 2), with an `aria-label` per page,
- shows an explicit `role="alert"` panel with the error text, **Retry preview**
  and **Download PDF** on any failure — never a blank rectangle,
- resets when the manuscript id or `build_hash` changes (the old effect kept the
  previous blob, which could show a stale document after a rebuild),
- offers "Open in new tab" from the fetched blob and keeps the existing
  **Download PDF** action.

`pdfjs-dist` 6.5.438 is Apache-2.0 (compatible with the repo's Apache-2.0 core)
and its only optional dependency (`@napi-rs/canvas`) is not used by the browser
build.

The renderer worker is copied from the installed package by
`platform/console/scripts/copy-pdf-worker.mjs` (run by `dev` and `build`) to
`public/pdf.worker.min.mjs`; the file is gitignored, so the worker version can
never drift from the library. PDF.js is lazy: it is recorded as a 459 KiB lazy
chunk in `platform/contracts/console-bundle-budgets.json`, and first load stays
inside the budget (1211.1 KiB raw / 352.1 KiB gzip).

Verified in the plugin-less browser: the preview paints 3 canvases and reads
"3 pages rendered from the compiled PDF"; the Chrome path still works.

**Residual (G-12/G-13).** The canvas preview is visual only (no text layer or
selection); the HTML5 reader remains the accessible text surface. Build failures
still surface a raw LaTeX tail with no inline "open build log" control.

## F-04 — The same import-error class in two more rails

A static audit of every `ImportFrom` in `platform/bridge/server.py` against the
installed modules found three more breakages:

| Import (before) | Reality | Effect |
|---|---|---|
| `kubona.ml.dataset` | `kubona/ml/datasets.py` | ML mission step with ≥4 records always ImportError'd. |
| `kubona.ml.trainer` | `kubona/ml/predictors.py` (`train_advisory_predictor` returns `(model, metrics)`) | same. |
| `kubona.research.literature_kg` | `kubona/research/lacuna.py` (`LacunaClient.search`) | `pra_worker` / `lacuna` always ImportError'd. |

The ML branch also called `ModelRegistry.register(trained, promote=…)`, but the
real signature is keyword-only and `promote(task, model_id, …)` is a separate
eval-gated call. It now builds the tenant-scoped dataset, trains the calibrated
advisory model, registers the card, attempts promotion with the registry's own
gates, and records `promoted` plus the refusal reason in the step evidence.

A third wiring gap surfaced live while verifying the fix: the Go mission step
spec did not pass `tenant_id`, so the bridge defaulted to `"default"` and the
dataset builder correctly refused non-default labs as a cross-tenant leak
("expected 'default', got 'mk-labs'"). The Go spec now sends the server-owned
`row.TenantID`; the dataset builder keeps its fail-closed tenant check. The
Lacuna worker now goes through the reviewed client (redaction, cache, circuit
breaker, air-gap refusal) and returns `{"success": false, "refused": true, …}`
instead of raising. Tests: `test_rt02_ml_mission_step_uses_the_real_dataset_registry_rail`,
`test_lacuna_worker_fails_closed_without_network_policy`.

A repeat of the AST audit now reports **0** missing local imports.

## F-05 — oMLX default model

Requested model: `Inkling-2-Mini-Uncensored-MLX-oQ8`. It is present on the live
oMLX host (`GET :8787/v1/models`).

Changed:

- `.env` (local, gitignored): `OMLX_MODEL=Inkling-2-Mini-Uncensored-MLX-oQ8`.
- `.env.example`: documents the new default and the requirement to use the exact
  id from `/v1/models`.
- `scripts/research_e2e.py`: reads `OMLX_MODEL` and defaults to the new model.
- Live persisted LLM settings (revision 21 → 22): `providers.omlx.default_model`
  and all nine role fallbacks now point at the new model.
- The `kubonad` container was recreated with the new `OMLX_MODEL` (verified via
  `docker exec … env`).

Live proof:

```json
{"success": true, "provider": "omlx",
 "model": "Inkling-2-Mini-Uncensored-MLX-oQ8",
 "reply": "kubona-uncensored-ok", "cost_usd": 0}
```

NVIDIA remains the cloud primary while `KUBONA_LLM_CLOUD=1`; oMLX is the local
fallback, so the change takes effect when the cloud is disabled or a fallback
fires.

## Gaps, missing functionality and enhancements

Ordered by the risk they pose to a truthful operator view.

| ID | Gap | Why it matters | Proposed disposition |
|---|---|---|---|
| **G-01** | Terminal missions cannot be reopened or retried. `missionAllowedTransitions` makes `aborted`/`failed`/`completed` immutable, and the console offers no "clone mission" or "retry from checkpoint". | The exact defect in this report left `mis_mx6xy4h7` permanently stuck even after the code was fixed. | Phase 1: add `clone` (new mission id, same objective/domain, fresh steps) and `retry-from-checkpoint` for `failed`/`aborted`; both produce a new auditable mission, never a silent status rewrite. |
| **G-02** | Mission steps are measured in-process but not ledger-anchored (`job_id` empty; `stepHasMeasuredEvidence` accepts `measured=true`). | A report can claim a measured step that the job ledger/replay cannot reproduce. | Phase 1: dispatch experiment/QEC steps through the real job runner and require `job_id` for `completed`; keep in-process runs only as `evidence_mode:"in_process"` and never sign them as ledger-backed. |
| **G-03** | The console cannot set step inputs. "Run Step" sends `{action: domain}`; molecule, bond distance, shots, layers, seed, backend, budget, QEC distance/rounds are not editable. | Operators cannot reproduce a specific claim or bound spend from the UI. | Phase 1: typed per-domain step form with defaults from the mission constraints and a visible "uses the real job rail" note. |
| **G-04** | The bridge call has a hard 60 s context and no per-step progress. A long step appears only when it finishes; there is no step cancel. | A slow VQE/QEC step can time out with no partial state. | Phase 1: progress events from the bridge, a longer bounded per-step deadline, and a cancel that records a terminal step reason. |
| **G-05** | Mission events exist (`GET …/missions/{id}/events`, SSE-capable) but the console never subscribes; the operator must press Refresh. | Step status and approvals look stale while work is running. | Phase 1: subscribe with `Last-Event-ID`, invalidate the mission list/step timeline on `mission_step_recorded` / `mission_waiting_approval`. |
| **G-06** | The report is shown as a SHA-256 only. No report viewer/download, no signature verification detail, no "unverified_empty" explanation beyond a badge. | The signed report is the durable artifact; an operator cannot inspect it in the console. | Phase 1: report viewer + download (`report.json`), signature status (signer, hash, step count, verification status). |
| **G-07** | Spend/oversight semantics are easy to misread: `measured —` when `measured_spend_usd` is `null` (vs `$0.00`), `committed` from the plan, `basis unstarted`, and `human_minutes` derived from console view time. | An operator can read `—` as "no spend" or as "unknown"; the oversight minutes are a heuristic, not a measurement. | Phase 1: label unknown vs zero explicitly (`not measured` / `$0.00`), show per-step reserved/settled amounts, and mark human minutes as `estimated` until a measured source exists. |
| **G-08** | No objective validation. The live record stores `Verify H2 chemical accuracy (I4| ≤ 1.6 mHa` (literal `I4`, missing `)`), and the UI displays it verbatim. | A malformed objective silently becomes the mission's scientific question. | Phase 2: length/format validation, a visible character count, and a warning when the objective has unbalanced parentheses; keep the raw value for audit. |
| **G-09** | Blame is advisory only: `code_bug → patch_code` is displayed but there is no link to the failing log/code, no repair action, and no retry after a fix. | The operator sees the diagnosis but cannot act on it. | Phase 1 (with G-01): link the step's `job_id`/bridge error to the build log, add "retry from checkpoint" after a repair, and keep the blame record on the new attempt. |
| **G-10** | Counts and pagination: the Workbench parses at most 160 jobs and the job API returns 50; no "showing N of M". `All`/`Spine` count cards. | Large sessions undersell or oversell what is on screen. | Phase 2: server total + visible truncation notice, "show all runs" from a folded card, and explicit card vs run counts on every count surface. |
| **G-11** | The folded run card is dense: `Latest … · +N older runs · Recent: …` plus `Runs N (N-1 folded)` and a six-row slice. | The operator cannot see every run or jump to a specific job. | Phase 2: a "show all N runs" expansion with per-run job links and timestamps. |
| **G-12** | PDF preview has no text layer, selection, page navigation, or zoom controls (continuous canvas scroll only). | The visual proof is not searchable/selectable; accessibility depends on the HTML5 reader. | Phase 3: optional text layer, page jump/zoom, and a clear "HTML5 Reader is the accessible text surface" note. |
| **G-13** | Build failures show a raw LaTeX tail; the `build.log` artifact exists but has no viewer. Rate limiting (`429`) is surfaced as a generic failure. | Operators cannot diagnose a failed build from the UI. | Phase 3: build-log viewer, structured failure classes, and a retry hint for `429`. |
| **G-14** | Model ids are deployment-specific and can drift between env, persisted settings, and scripts; the UI has no `/v1/models` validation for the chosen oMLX id. | A typo silently disables local inference or a fallback. | Phase 4: validate the active/fallback model against `GET /v1/models` and surface a drift badge in LLM settings. |

## Implementation plan

### Phase 0 — this pass (landed, verified)

1. F-01 chip counts + regression test.
2. F-02 experiment mission adapter + regression test.
3. F-03 PDF.js preview + explicit failure/retry + live plugin-less proof.
4. F-04 ML/Lacuna import and API fixes + tests.
5. F-05 oMLX default model (repo + persisted settings + live container).
6. This report and the wiki record.

**Acceptance evidence:** console `321` node / `584` browser tests, `next build`,
bundle budgets, all static ratchets; Python fast lane `1279 passed / 36 skipped`;
bridge `174 passed` (one known host RDKit pin-drift failure); live mission step
`completed` with measured evidence; live PDF preview `3` canvases; oMLX test
`success:true` at `$0.00`.

### Phase 1 — mission continuity and provenance (next)

| Task | Acceptance criteria | Test |
|---|---|---|
| P1.1 Mission clone/reopen | `aborted`/`failed` missions expose `clone`; the clone keeps objective/domain/budget, starts in `draft`, and links `cloned_from`. No terminal status is rewritten. | Go API test + console test: clone an aborted mission, start, step. |
| P1.2 Retry from checkpoint | A failed/aborted mission can start a new attempt from the last checkpoint; the new step keeps the prior blame and evidence. | Go test: terminal mission + retry = new mission, old rows unchanged. |
| P1.3 Ledger-anchored step | Experiment/QEC mission steps create a real job row; `completed` requires `job_id`; in-process evidence is labelled `in_process` and cannot be signed as ledger-backed. | Bridge + Go integration: step → job row → replay. |
| P1.4 Typed step inputs | Per-domain form (molecule/bond/shots/layers/seed/backend; QEC distance/rounds/p/noise; math source; advantage instance) with budget bounds. | Console browser test + API contract. |
| P1.5 Mission SSE | Console subscribes to `/events` with `Last-Event-ID`; step/approval events update the timeline without Refresh. | Playwright: event arrives, timeline updates, reconnect resumes. |
| P1.6 Report viewer | Inline report JSON, signer/hash/verification status, download. | Console test + live download. |
| P1.7 Spend/oversight clarity | `not measured` vs `$0.00`, per-step reserved/settled, `estimated` human minutes. | Snapshot/browser tests for all three states. |

### Phase 2 — Workbench truthfulness

1. Server total + truncation notice (`showing 50 of N jobs`), and a "show all
   runs" expansion per folded card with per-run links.
2. Objective validation hints (length, balanced parentheses) on mission drafts.
3. Count semantics documented on every surface (cards vs runs).
4. Workbench list view parity with the canvas chip counts.

### Phase 3 — Publication polish

1. Optional PDF text layer, page jump/zoom, and an accessibility note pointing
   to the HTML5 reader.
2. Build-log viewer + structured failure classes (including `429` retry hints).
3. A "preview failed, artifact still downloadable" path is already present; add
   a telemetry counter for preview failures so an operator can see the rate.

### Phase 4 — Model and operations

1. Validate the selected oMLX model against `/v1/models` at settings-write time.
2. Surface env/persisted/model-catalogue drift in LLM settings.
3. Keep the oQ8 default documented in `.env.example` and the wiki; keep the
   8-bit model as a measured fallback.

## Execution update (2026-12-03, post-plan)

The plan above was executed in phases after the audit commit (`0b10494b`). The
mission work is the substantive part; the remaining deferrals are stated
explicitly.

| Item | Status | What landed |
|---|---|---|
| P1.1/P1.2 clone / retry from checkpoint | **Landed** | `POST /missions/{id}/clone` creates a new `draft` that links `cloned_from` and optionally `resumed_from_checkpoint`; terminal missions stay immutable. The console offers "Retry as new mission" / "Clone mission". Go tests cover source immutability, duplicate ids, and unknown checkpoints. |
| P1.3 ledger-anchored steps | **Landed** (experiment/QEC) | `runMissionExperimentJob` derives a local-only spec, submits through the real job runner, waits bounded for completion, and records the job id + `evidence_mode:"ledger_job"`. The report now carries `evidence_basis` (`ledger_jobs`/`mixed`/`in_process`/`none`). QEC in-process evidence is labelled and no longer masquerades as a `job_id`. A nil/unconfigured bridge fails closed immediately. |
| P1.4 typed step inputs | **Landed** | Mission Control exposes molecule/bond/shots/layers/iterations for experiment and distance/rounds/shots/physical error for QEC; math/advantage/ML get a JSON payload field. The step sends the payload it shows. |
| P1.5 mission SSE | **Landed** | `/events` streams the backlog and then tails new rows (2-minute idle window); the console subscribes with `EventSource` while an active mission is expanded and refreshes the timeline. |
| P1.6 report viewer | **Landed** | "Report" fetches the server report bundle, shows the signed/unverified badge, verification status, evidence basis, and JSON, and downloads `report.json`. |
| P1.7 spend/oversight labels | **Landed** | `measured spend not measured` vs `$0.00`, `committed not committed`, and `(estimated)` on human minutes. |
| P2.1 job totals / show all runs | **Landed** | `/api/jobs` returns `total`; the Workbench shows "Showing N of M jobs" when capped, and a folded card can expand every run (not just six). |
| P2.2 objective validation | **Landed** (hints + cap) | The form warns on unbalanced parentheses and caps at 500 characters; the server rejects >500. |
| P3.1 PDF navigation / zoom | **Landed** (text layer deferred) | The preview has page Prev/Next, a live page indicator, and 75–150% zoom. A selectable text layer is deferred: the HTML5 reader is already the accessible text surface, and layering PDF.js text over canvas is extra weight for no provenance gain. |
| P3.2 build diagnostics | **Landed** | "Build log" fetches and shows `build.log` with a download action; rate-limit failures explain the `429` and the unchanged source. |
| P4.1/P4.2 model drift | **Landed** (client) | The LLM settings surface warns when a provider's default model is absent from the live catalogue. Write-time server validation is deferred so a settings save is never blocked by a temporarily offline local engine; the warning is visible on the next read. |

The live tests after the rebuild are the acceptance evidence. Mission
`mis_anchor_1796273726` (two experiment steps) produced ledger jobs
`cb136064-…` and `33d91796-…`, both `vqe_run`, and each step carried `job_id` +
`evidence_mode:"ledger_job"`. The stopped report was Ed25519-signed with
`measured_steps:2` and `evidence_basis:"ledger_jobs"`. The SSE stream delivered
the `mission_step_recorded` event while the second step ran. Cloning from the
latest checkpoint created `mis_anchor_1796273726_r1` as a draft with
`cloned_from` and `resumed_from_checkpoint`; a duplicate id returned `409`. A
live Playwright pass rendered the Mission Control report badge, "Retry as new
mission", the PDF at 5 pages with page/zoom controls, and the build log. See the
execution log entry in `wiki/log.md` for the exact run.

## Verification commands

```bash
# console
cd platform/console
npx tsc --noEmit
npx eslint src/components/surfaces/PdfCanvasPreview.tsx \
  src/components/surfaces/PublicationPreview.tsx \
  src/components/workbench/Workbench.tsx
npx vitest run                                   # 321 passed
npx vitest run --config vitest.browser.config.ts # 584 passed
KUBONA_ALLOW_DEV_TOKEN=1 pnpm build
node ../../scripts/console-bundle-budgets.mjs

# python
cd platform
KUBONA_STATE_DIR=$(mktemp -d) .venv/bin/python -m pytest -q \
  --ignore-glob='*/test_codesign_slice*.py'      # 1279 passed / 36 skipped
KUBONA_STATE_DIR=$(mktemp -d) .venv/bin/python -m pytest bridge -q
# 174 passed / 1 skipped; the one failure is the host RDKit 2026.09.2 vs
# pinned 2026.9.3 drift in test_molecular_admet_profiling, not this change.

# live
# mission: POST save -> start -> step (experiment) -> completed with measured
# evidence; PDF tab: 3 canvases in plugin-less Chromium; oMLX: success $0.00.
```

## Caveats

- The `Jobs 1 · 5 runs` label is a card-vs-run disclosure, not a redesign of
  folding. A future count change must keep both numbers visible.
- PDF.js adds a lazy 459 KiB chunk. It is recorded in the bundle contract and is
  absent from first load; any future change that pulls it into first load fails
  the budget gate.
- The `technical_report` build hit the build rate limiter once (`429`) during the
  audit; it succeeded after the window. That rate limit is deliberate, but the
  console should classify it (G-13).
- No QPU spend was created: `actual_usd` stayed `$0.000000`, usage
  `1176.0 s` unchanged, and the vendor-job max timestamp stayed
  `2026-11-26 13:35:52`.
