# Kubona ultimate plan — execution checklist (2026-12-04)

Companion to [`kubona-ultimate-enhancement-plan-2026-12-04.md`](kubona-ultimate-enhancement-plan-2026-12-04.md). Each item is a testable change; a checked box means the test is recorded in CI/ledger, not that code exists.

## P0 — Trust signals (weeks 0–2)

- [x] **P0.1 Server-owned mission state** — POST create accepts only `draft`; ignore client `status`, `measured_spend_usd`, `report`, `signed`. *Verified (`60cd70d2`):* client POST `status=completed` → 403 (`TestP0TrustGates`).
- [x] **P0.2 Server-computed report** — `stop` builds the report from steps/jobs/evidence, never `doc["report"]`; sign server fields only. *Verified (`60cd70d2`):* client report injection ignored.
- [x] **P0.3 Verify/relabel Ed25519 badge** — browser verifies the canonical report via `@noble/ed25519` pinned against `capabilities.signer_pubkey_hex`. *Verified (`60cd70d2`):* `verifyMissionReportLocally` rejects bad/unpinned keys.
- [x] **P0.4 Gate mission & lab-cycle dispatch** — `loadAutonomyPolicyStrict` + `DecideExecute` + agentic + disk + idempotency + `jobRunner.SubmitJob` on `/missions/{id}/step` AND `/api/lab/cycle`; removed production `SimulateDisagree`. *Verified (`60cd70d2`).*
- [x] **P0.5 Bind plans to steps** — plan hash + approved spec; a step outside it is refused; approval is consumed via CAS (`discovery_protocol.go`). *Verified (`60cd70d2`).*
- [x] **P0.6 Fail-closed autonomy (all 9 callers)** — migrated all callers to `loadAutonomyPolicyStrict`; corrupt row → `suggest`/deny + fault. *Verified (`60cd70d2`).*
- [x] **P0.7 Pin QEC Gate 7 keys** — trusted tenant/admin keys (`trusted_pubkeys_hex` / `KUBONA_TRUSTED_QEC_PUBKEYS_HEX`) only. *Verified (`60cd70d2`, `test_p0_qec_trust.py`).*
- [x] **P0.8 Ledger-bind QEC Gates 4, 5 & 6** — require ledger-verified `baseline_run_id`, `held_out_run_id`, `reproduction_run_ids[]`, `second_decoder_run_id`; reject caller-supplied CI scalars/booleans. *Verified (`60cd70d2`).*
- [x] **P0.9 Quarantine client `qec_runs` & `qec/claims` writes** — default `403` on client `POST /api/qec/runs` (opt-in quarantined as `external_unverified`, rejected by `ValidateRunStatus`, excluded from RO-Crate); `POST /api/qec/claims` forced to `proposed` with verified `server_measured` runs. *Verified (`60cd70d2`).*
- [x] **P0.10 Derive blackboard/QEC outcomes & CI level** — missing LER → `unknown` (never `0.0`/`supports`); outcome derived vs baseline; `RecordQecRun` errors logged+spooled. *Verified (`60cd70d2`).*
- [x] **P0.11 Gate ALL publication exports + dual-use + unified signoff** — shared `requirePublicationGate` across staging, `bundle.zip`, `export?format=arxiv-tar`, and `export?format=zip`; canonical `kubona:manuscript_signoff:v1:...` unified across Go & Python. *Verified (`60cd70d2`).*
- [x] **P0.12 Fill provenance** — git SHA, env lock, noise/decoder params, parent, all seeds, `ci_level`, `provenance_tier`, `job_id`, `baseline_run_id` (schema 24). *Verified (`60cd70d2`).*
- [x] **P0.13 Regression suite** — negative tests in `p0_trust_test.go` and `test_p0_qec_trust.py`. *Verified (`60cd70d2`).*

## P1 — Mission lifecycle and reliability (weeks 2–5)

- [x] **P1.1 Lifecycle tools** — 9 typed copilot mission/hypothesis/plan/manuscript tools registered under HTTP autonomy/dual-use gates + FIDES `externalTainted` IFC guard + regenerated `tool-catalog.json` & `catalog_digest.go`. *Verified (`736549ff`).*
- [x] **P1.2 Paper mission** — 11-stage `domain: paper` stage graph (`mission_jobs.go`). *Verified (`736549ff`).*
- [x] **P1.3 SSE correctness** — `Last-Event-ID` / `since_seq` replay + all 12 named mission SSE listeners in `MissionControlPanel.tsx`. *Verified (`736549ff`).*
- [x] **P1.4 Checkpoints** — terminal-only clone (`409` on active), `resumed_state` checkpoint restore, lease renewal, startup `ReconcileOrphanMissionSteps`. *Verified (`736549ff`).*
- [x] **P1.5 Build log** — scrubbed `build.log` written on `pdflatex` failure (`manuscript_ops.py`); upstream literature outage tracking + unknown QEC `noise_model` refusal. *Verified (`736549ff`).*
- [x] **P1.6 Tests** — `p1_lifecycle_test.go` + Python bridge tests. *Verified (`736549ff`).*

## P2 — Statistical integrity and novelty (weeks 4–8)

- [x] **P2.1 `prereg_commit`** — Ed25519-signed `Preregistration` persisted in schema 25 + `/api/sessions/{id}/preregistrations`. *Verified (`e2212bde`).*
- [x] **P2.2 `protocol_diff`** — `DiffProtocol` downgrading confirmatory → exploratory on major drift + `/stats/protocol-diff`. *Verified (`e2212bde`).*
- [x] **P2.3 Anytime-valid e-value FDR (`e-GAI` + stopped/closed `e-BH`)** — `AlphaWealthLedger` + `StoppedClosedEBH` persisted in schema 25 (`pkg/stats`, `/stats/alpha-wealth`, `/stats/ebh`). *Verified (`e2212bde`).*
- [x] **P2.4 Multiple comparisons** — `HolmBonferroni` + `StoppedClosedEBH`. *Verified (`e2212bde`).*
- [x] **P2.5 `baseline_reproduce`** — `VerifyConfirmatoryClaim` requires ledger-verified `server_measured` baseline run. *Verified (`e2212bde`).*
- [x] **P2.6 `novelty_certificate`** — structural `NoveltyCertificate` rejecting lexical-only novelty + `sampler.py` canonical `"family"` fix. *Verified (`e2212bde`).*
- [x] **P2.7 Adaptive-inference validity** — `pkg/research.SplitConformal` wired into confirmatory check alongside e-process gating. *Verified (`e2212bde`).*

## P3 — Close the loop (weeks 6–12)

- [x] **P3.1 Diverse union proposer pools** — `MergeUnionProposerPool` preserving pool provenance (`pkg/discovery/review_tasks.go`). *Verified (`d44f016c`).*
- [x] **P3.2 Non-stationary belief state** — `BeliefState` with structural dedupe, recency decay, and `server_measured`-only Bayes updates (`pkg/discovery/beliefs.go`). *Verified (`d44f016c`).*
- [x] **P3.3 `next_experiment` + simulator auditing** — `SelectDiscriminatingExperiment` naming explicit `(RivalA, RivalB)` + simulator calibration residual discounting (`pkg/discovery/eig.go`, `/discovery-loop/eig`). *Verified (`d44f016c`).*
- [x] **P3.4 Contradiction → experiment** — `SynthesizeContradictionExperiment` + `/discovery-loop/contradiction`. *Verified (`d44f016c`).*
- [x] **P3.5 Premise-checked `review_to_tasks`** — `ReviewToTasks` with `PremiseCheck` rebuttal routing + `/discovery-loop/review-tasks`. *Verified (`d44f016c`).*
- [x] **P3.6 Reviewer calibration & `taste_audit`** — `RunTasteAudit` wiring `pkg/research.CalibrateJudge` + `/discovery-loop/taste-audit`. *Verified (`d44f016c`).*
- [x] **P3.7 `frontier_map`** — strict `server_measured` Pareto frontier (`BuildFrontierMap`, `/discovery-loop/frontier`). *Verified (`d44f016c`).*

## P4 — Real target and external evaluation (weeks 8–16)

- [x] **P4.1 Parameterize harness** — `AnsatzTargetSpec` + `NewParameterizedAnsatzHarness` (`H2`, `HeH+`, `TFIM-4`, arbitrary Pauli specs) replacing hard-coded H2 (`pkg/autoresearch/harness.go`). *Verified (`ddc99ac8`).*
- [x] **P4.2 QEC co-design + evolved/certified decoders** — `DecoderGenome` BP+ DSL, `MapElitesDecoderArchive`, and `certify_ldpc_decoding` bounded-distance / zero-duality-gap certificates (`kubona/qec/decoder_dsl.py`). *Verified (`ddc99ac8`).*
- [x] **P4.3 External benchmarks** — local `$0.00`-QPU benchmark suite (`kubona/benchmarks/suite.py`: pre-2023 QEC rediscovery, ExplorationBench EIG, ASB injection resistance, PAPERBENCHX deterministic repro). *Verified (`ddc99ac8`).*
- [ ] **P4.4 Frontier dossier** — automated public campaign scorecard publishing (deferred to release ops).

## P5 — Interface redesign (weeks 8–16, parallel)

### Truthfulness first
- [x] Remove hard-coded provenance (`cal_8f65e57d6f49` in `QecDiscoveryStudio.tsx` AND `ExperimentPanel.tsx`, "0 sorryAx", "271/281"). *Verified (`17cbeaff`).*
- [x] Tri-state unknown for network/fleet/MCP; never success tone. *Verified (`17cbeaff`).*
- [x] Field-presence badges require a boolean ("Indep GF(2) verified"). *Verified (`17cbeaff`).*
- [x] FCI anchor is `COMPUTED`, not `MEASURED`. *Verified (`17cbeaff`).*
- [x] One α/α² label and power. *Verified (`17cbeaff`).*
- [x] Fix raw `bg-rose-600` contrast in `ApprovalPacketCard.tsx` AND `ConfirmDialog.tsx` + `console-token-lint` ban (`0` baseline). *Verified (`17cbeaff`).*
- [x] Per-surface `ErrorBoundary` across workspace surfaces in `page.tsx`. *Verified (`17cbeaff`).*
- [x] Multi-viewport (`1440×900` / `390×844`) WCAG 2.1 AA axe + overflow E2E guard (`e2e/visual-and-a11y.spec.ts`). *Verified (`4c412338`).*

### Visual system
- [x] Scientific-state token layer (`ProvenanceBadge.tsx`: measured/computed/estimated/reproduced/contested/unverified/proposed/recorded/catalog/model). *Verified (`17cbeaff`).*
- [x] Shared number/unit formatter (`lib/format-science.ts` + unit tests). *Verified (`17cbeaff`).*
- [x] Quantile dotplots/gradient intervals (`components/data/QuantileDotplot.tsx` + Chromium test, wired in `QecDiscoveryStudio.tsx`). *Verified (`4c412338`).*
- [x] Robustness panel decoder × noise × seed (`components/data/RobustnessMatrix.tsx` + Chromium test, wired in `QecDiscoveryStudio.tsx`). *Verified (`4c412338`).*
- [x] Discovery Observatory stage graph with real data (`components/data/DiscoveryObservatory.tsx` + Chromium test, wired in `MissionControlPanel.tsx`). *Verified (`4c412338`).*
- [ ] Full editorial serif typography refresh, global KaTeX CSS removal, and dedicated mobile check-in bottom sheet (follow-up visual polish wave).

## P6 — Copilot paper mission and publication (weeks 12–20)

- [x] Lifecycle tools with HTTP parity and runtime IFC taint checks (`736549ff`).
- [x] Decoupled non-compensatory **Validity vs Value** scoring (`pkg/verify/paperena.go`: `EvaluatePaperena`). *Verified (Wave 7).*
- [x] Venue profiles (`PRX Quantum`, `Quantum`, `Nature Physics`, `NeurIPS`, `arXiv` in `pkg/verify/paperena.go`: `CheckVenueReadiness`). *Verified (Wave 7).*
- [x] Evidence-based rebuttal draft generation from `PremiseCheck` tasks (`pkg/verify/paperena.go`: `GenerateRebuttalDraft`). *Verified (Wave 7).*
- [ ] Live external arXiv/Zenodo API submission & post-publication DOI tracking (requires operator credentials/publishing approval).

## P7 — Safety and operations (continuous)

- [x] Decomposed dual-use review (`SciHazard` / `DEHARM-SCORE` in `pkg/safety/dualuse_decomposed.go`) with benign scientific oversafety control + publication gating. *Verified (Wave 7).*
- [x] Persistence-violation guards under quiet oversight (`pkg/autonomy/oversight_guard.go`: impossible-constraint abort, mandatory self-documentation checkpoints, questioning approval prompts). *Verified (Wave 7).*
- [x] Artifact replay without an LLM (`pkg/verify/zero_llm_replay.go`: deterministic offline SHA-256 + pinned Ed25519 signoff + server-measured run + preregistration seal verifier). *Verified (Wave 7).*
- [x] FIDES-style runtime IFC taint guard across copilot tools (`agent_tools.go`, `736549ff`).
- [x] Red-team trust regression tests covering client `completed`, self-signed reports, client `POST /api/qec/runs`, client `POST /api/qec/claims`, unguarded `/api/lab/cycle`, random Gate 7 keys, forged Gate 4–6, missing LER, deposit bundle/arXiv/RO-Crate, and dual-use manuscripts (`60cd70d2`).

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
