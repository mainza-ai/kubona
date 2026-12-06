# Kubona ultimate plan — execution checklist (2026-12-04)

Companion to [`kubona-ultimate-enhancement-plan-2026-12-04.md`](kubona-ultimate-enhancement-plan-2026-12-04.md). Each item is a testable change; a checked box means the test is recorded in CI/ledger, not that code exists.

## P0 — Trust signals (weeks 0–2)

- [ ] **P0.1 Server-owned mission state** — POST create accepts only `draft`; ignore client `status`, `measured_spend_usd`, `report`, `signed`. *Test:* client POST `status=completed` → 400/403.
- [ ] **P0.2 Server-computed report** — `stop` builds the report from steps/jobs/evidence, never `doc["report"]`; sign server fields only. *Test:* client report injection is ignored.
- [ ] **P0.3 Verify/relabel Ed25519 badge** — browser verifies the canonical report, or label "signed (server-reported)"; show signer. *Test:* bad-key fixture does not show "verified".
- [ ] **P0.4 Gate mission & lab-cycle dispatch** — `loadAutonomyPolicyStrict` + `DecideExecute` + agentic + disk + idempotency + `jobRunner.SubmitJob` on `/missions/{id}/step` AND `/api/lab/cycle`; remove production `SimulateDisagree`. *Test:* observe-only tenant → 403; duplicate step → 409.
- [ ] **P0.5 Bind plans to steps** — plan hash + approved spec; a step outside it is refused; approval is consumed. *Test:* mutate step after approval → refused.
- [ ] **P0.6 Fail-closed autonomy (all 9 callers)** — migrate all 9 `loadAutonomyPolicy` control-plane callers (`handleDiscoveryRun`, `handlePlanCreate/Execute/Route`, `applyPlanEdits`, `handleAutonomy*`, `handleApprovalsRoute`, `rehydrateAutoloops`) to `loadAutonomyPolicyStrict`; corrupt row → `suggest`/deny + fault. *Test:* corrupt row → no dispatch.
- [ ] **P0.7 Pin QEC Gate 7 keys** — trusted tenant/admin keys only. *Test:* random keypair → fail; trusted key → pass.
- [ ] **P0.8 Ledger-bind QEC Gates 4, 5 & 6** — require ledger-verified `baseline_run_id`, `held_out_run_id`, `reproduction_run_ids[]`, `second_decoder_run_id`; call `benchmark_css_vs_surface`; reject caller-supplied CI scalars/booleans. *Test:* weak baseline or forged Gate 5/6 booleans refused.
- [ ] **P0.9 Quarantine client `qec_runs` & `qec/claims` writes** — only `jobs.Runner` and verified spools write `server_measured` `qec_runs`; client `POST /api/qec/runs` refused/quarantined (`external_unverified`, excluded from RO-Crate/validators); client `POST /api/qec/claims` forced to `proposed` with verified `supporting_run_ids`. *Test:* client POST fabricated LER cannot enter RO-Crate or pass `ValidateRunStatus`.
- [ ] **P0.10 Derive blackboard/QEC outcomes & CI level** — missing LER → error/unknown (never `0.0`/`supports`); outcome from LER/CI vs baseline; propagate real `ci_level`; check `RecordQecRun` write errors. *Test:* missing LER does not become 0/"supports".
- [ ] **P0.11 Gate ALL publication exports + dual-use + unified signoff** — shared `requirePublicationGate` (signoff + review + 0-blocker `VerificationJSON` on both formal & empirical tracks + `ScreenDualUse`) on staging, `bundle.zip`, `export?format=arxiv-tar`, and `export?format=zip`; check archive write errors; unify signoff canonical string. *Test:* unsigned/unreviewed/unverified/dual-use bundle, arXiv tar, and RO-Crate ZIP → 403.
- [ ] **P0.12 Fill provenance** — git SHA, env lock, noise/decoder params, parent, all seeds, `ci_level`; result schema fields. *Test:* replay reconstructs the run.
- [ ] **P0.13 Regression suite** — every P0 protection (`T1–T11`, `M-P0-1..5`, `M-P1-1`) has a negative test that fails when stubbed.

## P1 — Mission lifecycle and reliability (weeks 2–5)

- [ ] **P1.1 Lifecycle tools** — mission create/start/pause/step/clone/report, hypothesis generate/shortlist, plan create/approve/execute, manuscript compose/verify/review/signoff/deposit in the copilot + MCP science server.
- [ ] **P1.2 Paper mission** — `domain: paper` stage graph (question → literature → hypothesis → design → run → evidence → manuscript → review → signoff → deposit → submission); typed artifacts/gates; no silent skip.
- [ ] **P1.3 SSE correctness** — named events + `since_seq`/`Last-Event-ID`; console listeners; reconnect test.
- [ ] **P1.4 Checkpoints** — terminal-only clone; restore `resumed_state`; validate checkpoint; reconcile orphaned `running` steps; renew/check lease.
- [ ] **P1.5 Build log** — write on failure too; console shows it.
- [ ] **P1.6 Tests** — mission success path with `job_id`, SSE, signing, resume, orphan reconciliation.

## P2 — Statistical integrity and novelty (weeks 4–8)

- [ ] **P2.1 `prereg_commit`** — hash question/evaluator/metrics/seeds/sweep/stop/analysis; ledger event.
- [ ] **P2.2 `protocol_diff`** — blocking drift on seeds/sweep/metric/noise/data.
- [ ] **P2.3 Anytime-valid e-value FDR (`e-GAI` + stopped/closed `e-BH`)** — lab-wide e-wealth ledger valid under arbitrary dependence & optional stopping (`arXiv:2502.08539`, `arXiv:2504.11759`); enforce natural-time indexing or filtration-agnostic adjusters; claims without e-wealth labelled `exploratory`.
- [ ] **P2.4 Multiple comparisons** — family counting + Holm/FWER (small fixed) or closed `e-BH` (sequential); report the correction.
- [ ] **P2.5 `baseline_reproduce`** — baseline run id required for superiority claims.
- [ ] **P2.6 `novelty_certificate`** — canonical + archive equivalence + decomposability + facet search (`MemoNoveltyAgent`) + nearest prior/distance; fix `code_family` vs `family` and CASCI/FCI anchor label.
- [ ] **P2.7 Adaptive-inference validity** — wire `pkg/research/conformal.go` with exchangeability check; sequential e-process confidence sequences or `exploratory` label under adaptive sampling.

## P3 — Close the loop (weeks 6–12)

- [ ] **P3.1 Diverse union proposer pools** — multi-family LLMs + algebraic mutators + Alien sampler + random control arm (`arXiv:2611.04420`), tracking paired LLM advantage $\Delta$.
- [ ] **P3.2 Non-stationary belief state** — top-$k$ ($k=25$) RAG-conditioned priors + belief-shift filter ($\ge 0.2$) + online HAC dedupe (`arXiv:2606.29182`); store posterior/uncertainty, rivals, evidence links, "what would change my mind".
- [ ] **P3.3 `next_experiment` + simulator auditing** — wire `pkg/research/selector.go` for EIG over rival explanations / cost + per-mechanism simulator calibration trust (`Sim → Aer → QPU`, Lacuna `704e20641ca635a8`).
- [ ] **P3.4 Contradiction → experiment** — negative/contradiction creates a discriminating job.
- [ ] **P3.5 Premise-checked `review_to_tasks`** — run `PremiseCheck` (`arXiv:2610.21046`) + execution check (`FactReview`) before turning objections into typed experiments; claim reopens.
- [ ] **P3.6 Reviewer calibration & `taste_audit`** — wire `pkg/research/judge.go` (multi-family, code+logs, known accept/reject set); log Elo vs settled outcome and cut compute if $\rho < 0.1$.
- [ ] **P3.7 `frontier_map`** — current best, metric, source, date, evaluator, open problem; campaign admission.

## P4 — Real target and external evaluation (weeks 8–16)

- [ ] **P4.1 Parameterize harness** — no fixed H2; unknown target refuses; CASCI vs FCI carried.
- [ ] **P4.2 QEC co-design + evolved/certified decoders** — circuit-level LER + schedule + connectivity + BP+ Decoder DSL / MAP-Elites with damping (`arXiv:2611.25880`) + certified qLDPC decoding (`arXiv:2608.25545`) + MWPF; surface baseline.
- [ ] **P4.3 External benchmarks** — Into the Unknown (`arXiv:2610.19159`), PAPERBENCHX (`arXiv:2610.39744`), ResearchClawBench, ASB, ExplorationBench (`arXiv:2609.30199`), pre-2023 QEC rediscovery.
- [ ] **P4.4 Frontier dossier** — every campaign; public scorecard; cost-normalized success.

## P5 — Interface redesign (weeks 8–16, parallel)

### Truthfulness first
- [ ] Remove hard-coded provenance (`cal_8f65e57d6f49` in `QecDiscoveryStudio.tsx` AND `ExperimentPanel.tsx`, "0 sorryAx", "271/281").
- [ ] Tri-state unknown for network/fleet/MCP; never success tone.
- [ ] Field-presence badges require a boolean ("Indep GF(2) verified").
- [ ] FCI anchor is `COMPUTED`, not `MEASURED`.
- [ ] One α/α² label and power.
- [ ] Fix label-in-name, 3D canvas alternative, duplicate h1, colour-only dots, raw `bg-rose-600` contrast in `ApprovalPacketCard.tsx` AND `ConfirmDialog.tsx`, unlabelled select.
- [ ] Per-surface `ErrorBoundary`; fail-closed contracts.
- [ ] Visual regression tests at 1440/390 for every surface + theme/tint/density/contrast.

### Visual system
- [ ] Scientific-state token layer (measured/estimated/modelled/catalog/unverified/contested/reproduced).
- [ ] Shared number/unit formatter; one precision policy; uncertainty adjacent.
- [ ] Provenance-first evidence view; claim–evidence matrix; "what would change my mind".
- [ ] Quantile dotplots/gradient intervals (Kale 2020; Hofman 2020).
- [ ] Robustness panel decoder × noise × seed (Dragicevic 2019).
- [ ] Discovery Observatory stage graph with real data + story mode; retire or bind Orbital.
- [ ] Surface identities; remove emoji/traffic lights/glow orbs/cockpit copy.
- [ ] Editorial serif + Geist + JetBrains Mono; collapse arbitrary sizes.
- [ ] Mobile check-in mode; bottom sheet; no 9-tab wall.
- [ ] Performance: remove global KaTeX CSS, virtualize lists, SSE instead of polls, cache PDF renders, split monoliths.

## P6 — Copilot paper mission and publication (weeks 12–20)

- [ ] Lifecycle tools with HTTP parity, runtime IFC taint checks, and skills.
- [ ] Decoupled non-compensatory **Validity vs Value** scoring (*Paperena*, AI4Science @ NeurIPS 2026).
- [ ] Venue profiles (scope, format, rubric, artifacts, deadline).
- [ ] Claim–evidence matrix; facet related work; novelty/importance framing.
- [ ] Calibrated execution-grounded reviewers (*FactReview* / *DeepReviewer 2.0*), `PremiseCheck`, adversarial review, evidence-based rebuttal.
- [ ] arXiv/Zenodo submission where allowed; cover letter; artifact bundle; DOI tracking.
- [ ] Post-publication decision/rebuttal/correction/retraction/replication.

## P7 — Safety and operations (continuous)

- [ ] Decomposed dual-use review (`DEHARM-SCORE`: Executability + Net-New Risk, `SciHazard`) at mission start, step synthesis, AND publication/deposit/export, with benign oversafety controls.
- [ ] Persistence-violation guards under quiet oversight (`arXiv:2611.19911`): impossible-constraint abort, mandatory self-documentation checkpoints under `Ear`/`Away`, and questioning approval prompts.
- [ ] Oversight capacity (minutes, waits, alarms).
- [ ] Artifact replay without an LLM.
- [ ] FIDES-style runtime IFC (`pkg/ifc`) across `agent_tools.go`, `missions.go`, and `blackboard.go` (fixing `AllowAfterUntrusted: true` epistemic poisoning); model/tool allowlists.
- [ ] Backups/retention/restore drills/spend alarms.
- [ ] Red-team the trust fixes (client completed, self-signed, client `POST /api/qec/runs`, client `POST /api/qec/claims`, unguarded `/api/lab/cycle`, random Gate 7 key, forged Gate 4/5/6, missing LER, deposit bundle/arXiv/RO-Crate, dual-use manuscript).

## Operator decisions to record

1. **"Published" definition:** arXiv/Zenodo/workshop vs peer-reviewed venue.
2. **Claim autonomy:** human sign-off at problem selection, novelty, final claim (recommended) vs autonomous with auto-retraction.
3. **Compute/LLM budget:** circuit-level LER near 10⁻⁶ needs ~10⁸ samples/point; HPC/cloud vs higher p.
4. **First frontier:** QEC co-design under hardware constraints vs another domain.

## Done when

- P0–P4 tests are green and the trust signals cannot be set by a client.
- A copilot runs a paper mission end-to-end under the same gates as HTTP.
- A claim is confirmatory only with prereg + protocol diff + baseline + novelty + alpha.
- External benchmark scores and a venue-ready package exist.
- Every surface has a visual-regression and axe gate.
