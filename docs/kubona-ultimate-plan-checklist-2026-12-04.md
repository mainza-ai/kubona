# Kubona ultimate plan — execution checklist (2026-12-04)

Companion to [`kubona-ultimate-enhancement-plan-2026-12-04.md`](kubona-ultimate-enhancement-plan-2026-12-04.md). Each item is a testable change; a checked box means the test is recorded in CI/ledger, not that code exists.

## P0 — Trust signals (weeks 0–2)

- [ ] **P0.1 Server-owned mission state** — POST create accepts only `draft`; ignore client `status`, `measured_spend_usd`, `report`, `signed`. *Test:* client POST `status=completed` → 400/403.
- [ ] **P0.2 Server-computed report** — `stop` builds the report from steps/jobs/evidence, never `doc["report"]`; sign server fields only. *Test:* client report injection is ignored.
- [ ] **P0.3 Verify/relabel Ed25519 badge** — browser verifies the canonical report, or label "signed (server-reported)"; show signer. *Test:* bad-key fixture does not show "verified".
- [ ] **P0.4 Gate mission dispatch** — `DecideExecute` + agentic + disk + idempotency on every step. *Test:* observe-only tenant → 403; duplicate step → 409.
- [ ] **P0.5 Bind plans to steps** — plan hash + approved spec; a step outside it is refused; approval is consumed. *Test:* mutate step after approval → refused.
- [ ] **P0.6 Fail-closed autonomy** — corrupt/unreadable policy returns `suggest`/deny + fault, never agentic-on. *Test:* corrupt row → no dispatch.
- [ ] **P0.7 Pin QEC Gate 7 keys** — trusted tenant/admin keys only. *Test:* random keypair → fail; trusted key → pass.
- [ ] **P0.8 Reproduce Gate 4 baseline** — baseline CI from a Kubona run id; call `benchmark_css_vs_surface`. *Test:* weak baseline cannot be substituted.
- [ ] **P0.9 Derive blackboard/QEC outcomes** — missing LER → error/unknown; outcome from LER/CI vs baseline; check writes. *Test:* missing LER does not become 0/"supports".
- [ ] **P0.10 Gate deposit bundle** — same signoff/review/verification gates as staging. *Test:* unsigned/unreviewed/unverified bundle → 403.
- [ ] **P0.11 Fill provenance** — git SHA, env lock, noise/decoder params, parent, all seeds; result schema fields. *Test:* replay reconstructs the run.
- [ ] **P0.12 Regression suite** — every P0 protection has a test that fails when stubbed.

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
- [ ] **P2.3 Alpha wealth** — LORD/SAFFRON per lab; confirmatory claim needs alpha; else exploratory.
- [ ] **P2.4 Multiple comparisons** — family counting + Holm/FWER; report the correction.
- [ ] **P2.5 `baseline_reproduce`** — baseline run id required for superiority claims.
- [ ] **P2.6 `novelty_certificate`** — canonical + archive equivalence + decomposability + facet search + nearest prior/distance.
- [ ] **P2.7 Adaptive-inference validity** — sequential/FDR-aware intervals; label exploratory when assumptions fail.

## P3 — Close the loop (weeks 6–12)

- [ ] **P3.1 `next_experiment`** — EIG over rival explanations / cost; cheap→expensive; successive halving; stop rule.
- [ ] **P3.2 Belief state** — posterior/uncertainty, rivals, evidence links, "what would change my mind".
- [ ] **P3.3 Contradiction → experiment** — negative/contradiction creates a discriminating job.
- [ ] **P3.4 `review_to_tasks`** — objections become typed experiments; claim reopens.
- [ ] **P3.5 Reviewer calibration** — multi-family, code+logs, known accept/reject set; agreement reported.
- [ ] **P3.6 `taste_audit`** — Elo vs settled outcome; cut compute if ρ≈0.
- [ ] **P3.7 `frontier_map`** — current best, metric, source, date, evaluator, open problem; campaign admission.

## P4 — Real target and external evaluation (weeks 8–16)

- [ ] **P4.1 Parameterize harness** — no fixed H2; unknown target refuses; CASCI vs FCI carried.
- [ ] **P4.2 QEC co-design** — circuit-level LER + decoder + schedule + connectivity; surface baseline.
- [ ] **P4.3 External benchmarks** — Into the Unknown, ResearchClawBench, ASB, ExplorationBench, pre-2023 QEC rediscovery.
- [ ] **P4.4 Frontier dossier** — every campaign; public scorecard; cost-normalized success.

## P5 — Interface redesign (weeks 8–16, parallel)

### Truthfulness first
- [ ] Remove hard-coded provenance (`cal_8f65e57d6f49`, "0 sorryAx", "271/281").
- [ ] Tri-state unknown for network/fleet/MCP; never success tone.
- [ ] Field-presence badges require a boolean ("Indep GF(2) verified").
- [ ] FCI anchor is `COMPUTED`, not `MEASURED`.
- [ ] One α/α² label and power.
- [ ] Fix label-in-name, 3D canvas alternative, duplicate h1, colour-only dots, rose-600 contrast, unlabelled select.
- [ ] Per-surface ErrorBoundary; fail-closed contracts.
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

- [ ] Lifecycle tools with HTTP parity and skills.
- [ ] Venue profiles (scope, format, rubric, artifacts, deadline).
- [ ] Claim–evidence matrix; facet related work; novelty/importance framing.
- [ ] Calibrated reviewers, adversarial review, evidence-based rebuttal.
- [ ] arXiv/Zenodo submission where allowed; cover letter; artifact bundle; DOI tracking.
- [ ] Post-publication decision/rebuttal/correction/retraction/replication.

## P7 — Safety and operations (continuous)

- [ ] Dual-use review at publication.
- [ ] Oversight capacity (minutes, waits, alarms).
- [ ] Artifact replay without an LLM.
- [ ] Prompt-injection taint for literature/tools; model/tool allowlists.
- [ ] Backups/retention/restore drills/spend alarms.
- [ ] Red-team the trust fixes (client completed, self-signed, random Gate 7 key, missing LER, deposit bundle).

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
