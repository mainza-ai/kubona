# Kubona Ultimate Enhancement Plan

**Trust first, then discovery, then a publishable paper**
Date: 2026-12-04 · Audited commit: `c3a95a84` · Companion inventory: [`kubona-function-inventory-2026-12-03.md`](kubona-function-inventory-2026-12-03.md) and `.json`

---

## 0. Verdict

Kubona's provenance machinery is unusually strong, and its core checkers are real: exact QEC distance by MILP, Stim/sinter logical-error rates, classical anchors, numeric and citation verification, an Ed25519 ledger, and a generated accessibility-checked token system. The fresh audit changes the priority order, though.

**The biggest problem is no longer a missing feature. It is that several of Kubona's strongest trust signals can be set by the client, so they look stronger than they are.** A mission can be saved as `completed` with arbitrary spend; the server signs report content the client wrote and labels it `measured`; the console shows "Ed25519 verified" from a plain boolean; Python QEC Gate 7 trusts a public key carried inside the claim; the deposit **bundle** endpoint bypasses the signoff/verification/review gates; lab-cycle outcomes are hard-coded `supports` and a missing LER becomes `0.0`.

Building more discovery stages on top of those signals would produce signed, reproducible-looking papers that are still wrong. The order must be:

1. **Make the trust signals true.**
2. **Make long runs reliable (SSE, checkpoints, step reconciliation, lifecycle tools).**
3. **Add the statistical and novelty safeguards.**
4. **Close the loop (information-gain experiments, beliefs with rivals, review→experiments).**
5. **Move from a toy target to a real, measurable frontier.**
6. **Redesign the interface around provenance and honest uncertainty.**
7. **Only then automate the paper mission and venue submission.**

The copilot cannot yet run the lifecycle: its 17 tools are read-only plus experiment submission. That is the central product gap behind "run the entire discovery process until a novel paper is published."

---

## 1. Evidence and method

### 1.1 Fresh Althea audit

Althea performed a **fresh audit of `develop` at `c3a95a84171be129993a90c4b711fb1de4bc2d12`** on 2026-12-04, re-checking `git ls-remote` before and after the audit. She did not use the November audits as evidence; they were hypotheses to re-check.

- Raw backend report: `backend_audit.md` (508 lines, file:line evidence, hand-checked items marked ✔).
- Raw UI report: `ui_audit.md` (465 lines, **code-only**; no surface was rendered or timed for that report).
- Screenshot notes: `screenshot_notes.md` (from an earlier attempt; production build, fixture-backed, no real backend; 16 key images). The report is explicit that those screenshots are fixture data, not live science.

**What she could run (1 GB sandbox):**
- Go build and vet: PASS.
- 48 of 49 Go packages: PASS. `pkg/api` was OOM-killed (not an assertion failure); a filtered `pkg/api` run (mission, discovery, autonomy, approval, plan, knowledge, clone, retry, tribunal, claim) passed.
- 69 Python QEC/mission/claim tests: PASS.
- Full Python fast lane, full `pkg/api`, console install/build, Rust: **not completed** (OOM/time).

**What we independently ran at the same commit (this host, ≥4 GB):**
- Full Go suite: PASS (`go vet ./...`, `go test -tags sqlite_fts5 ./...`).
- Python fast lane: **1279 passed / 36 skipped**.
- Bridge: 174 passed / 1 skipped (the known host RDKit pin drift is environmental).
- Console: tsc, lint, **321 node / 587 browser tests**, `next build`, bundle budgets, all static ratchets.
- The pushed CI/E2E runs at `c3a95a84` are green.

So her "I can't confirm all green" caveat is resolved by our run, not disputed: the full gates are green on a larger host and in CI. The value of her audit is the code reading, not the sandbox test run.

### 1.2 Our verification of her file:line findings

We re-read the critical lines against the current tree. The table in Appendix A records each. In summary:

| Claim group | Verdict |
|---|---|
| Mission report signs client-written content; mission status/spend client-settable; console badge unverified | **Verified** (`missions.go:1030,1058-1060`, `:618-686`, `MissionControlPanel.tsx:350-352`) |
| Mission steps dispatch jobs with no autonomy/approval/agentic gate | **Verified** (`mission_jobs.go:185`; no `DecideExecute`/`requireAgentic`/`requireDispatchAutonomy` in mission files) |
| Discovery plan authorises arbitrary steps; autonomy policy fails open | **Verified** (`discovery_protocol.go:420-427,462`; `autonomy.go:377-386`) |
| QEC Gate 7 trusts the claim's own key; Gate 4 baseline caller-supplied | **Verified** (`claims.py:359-365`, `:94-96,247-262`) |
| Blackboard/QEC outcomes hard-coded; missing LER → 0; write errors dropped | **Verified** (`blackboard.go:362,400-401`; `jobs.go:1430,1470`) |
| Deposit bundle bypasses gates | **Verified** (`manuscript_archives.go:245-261`) — the **staging** POST does enforce signoff/review/verification; the **bundle GET** does not |
| Provenance mostly empty | **Verified** (`jobs.go:1439-1469`: no git SHA, env hash, parent, noise/decoder params) |
| SSE named events vs `onmessage`; no `since_seq` | **Verified** (`missions.go:738`; `MissionControlPanel.tsx:94`; `missions.ts:34`) |
| Clone "resume" never reads `resumed_state`; clone not terminal-only; orphaned running steps | **Verified** (`missions.go:1158-1162`; no reader; `mission_jobs.go:218`; no step update) |
| H2 toy harness; production novelty path; sampler key mismatch; anchor mislabel | **Verified** (`harness.go:193-199,923`; `hypotheses.go:219`; `sampler.py:90` vs `server.py:1599`; `campaign_synth.go:365`) |
| UI hard-coded provenance, unknown-as-healthy, field-presence checks, FCI "MEASURED", α vs α², a11y/contrast issues | **Verified** (`QecDiscoveryStudio.tsx:685,130,1250`; `EpistemicTribunalRoom.tsx:200-201`; `ResearchMapPanel.tsx:142-146`; `FleetRadar.tsx:124,160`; `SpatialCanvas.tsx:625`; `EpistemicManifold.tsx:222`; `page.tsx:1789-1795`; `CognitiveMesh.tsx:405`; `SpatialCanvas3D.tsx:1372`; `ApprovalPacketCard.tsx:163`) |

### 1.3 Complete function inventory

The inventory is machine-generated from the same tree:

| Dimension | Count |
|---|---:|
| Go packages (non-test) | 50 |
| Go functions (including unexported) | 2,944 |
| Go functions (exported) | 1,504 |
| Go types | 631 |
| Python modules | 322 |
| Python functions | 1,605 |
| Python classes | 355 |
| HTTP route patterns | 186 |
| Job types | 30 |
| MCP servers / tools | 8 / 64 |
| Console surfaces | 29 |

The JSON records every top-level Go function (name, receiver, exported flag) and every Python function/class/method. The Markdown summary names the main entry points. This report maps stages to packages; the inventory is the completeness ledger for "every function."

### 1.4 Visual baseline

We captured **16 live screenshots** of the current console (Workbench, Orbital, Mission Control, Publication, QEC Frontier, Research Evidence, Gallery, Claims/Board, Guardrails, Labs, Settings; desktop 1440×900 and mobile 390×844) against the real local stack, complementing the code-only UI audit and its fixture-based screenshot notes.

---

## 2. What is real, and what must be protected

These are the pieces the plan must not break.

| Capability | Evidence | Note |
|---|---|---|
| Exact QEC distance by MILP | `platform/kubona/qec/distance.py:166`; mandatory full-group MILP in `claims.py:204-218`; GF(2) cross-check `:321-336` | Real, machine-checkable |
| Stim/sinter logical-error rates | `qec/sim.py:48`; `qec/decoders.py` (BP-OSD); Wilson CIs | Real, given declared schedule/decoder/noise |
| Canonical/equivalence/decomposability gates | `qec/canon.py`, `qec/gf2.py:131`, `qec/claims.py` gates 0–3 | Real, catalog coverage is small |
| Classical anchors | `bridge/chemistry.py:189-243`; settlement `api/memory_writeback.go:215-235` | Real; method label is wrong |
| Numeric/citation verification | `pkg/verify/report.go:96-125`; signoff blocks on `blocked` (`manuscripts.go:913-924`) | Real; `unverified` can be acknowledged |
| Ledger, Ed25519, RO-Crate/PROV/CRediT | `pkg/ledger`, `pkg/prov`, signoff/deposit | Real provenance, not correctness |
| Approval/spend/fidelity gates on the plan path | `api/plans.go:327-345`, `api/server.go:526` | Real, but not applied to missions |
| Generated token system, contrast, reduced motion, chart table fallback | `palette.css` generated/CI-checked; `axes.css`; `DataChart.tsx:117,322` | Strong base |

**The distinction to preserve:** provenance proves the files were not altered; it does not prove the reasoning is sound. A signed paper is not a correct paper.

---

## 3. Verified defects, ranked

The full audit lists 15 backend defects and 15 UI issues. This is the working set, with the fix direction.

### 3.1 P0 — trust signals that a client can set

| # | Defect | Evidence | Why it matters | Fix |
|---|---|---|---|---|
| T1 | **Mission report signs client-written content.** `stop` takes `doc["report"]`, labels it `measured`, and signs it. | `missions.go:1030,1058-1060`; `signMissionReport:284-308` | A client can prepare a report, start+stop a mission, and receive a server signature over its claims. | Build the report only from server-owned steps/jobs/evidence; ignore client `report`; sign only computed fields. |
| T2 | **Mission status and spend are client-settable.** POST accepts any status except `running`, including `completed`, and accepts `measured_spend_usd`. | `missions.go:618-686` | The console/ledger can show a completed mission with arbitrary spend. | Create only `draft`; ignore client status/spend; transitions only via server actions. |
| T3 | **"Ed25519 verified" is not verified in the browser.** | `MissionControlPanel.tsx:350-352`; only `lib/mandates.ts:192-202` verifies, with no non-test caller | A self-signed or client-set boolean displays as server-verified. | Verify the signature client-side, or relabel "signed (server-reported)" and show the signer. |
| T4 | **Mission steps dispatch real jobs with no autonomy/approval/agentic gate.** | `mission_jobs.go:185`; no `DecideExecute`/`requireAgentic`/`requireDispatchAutonomy` in mission files | An observe-only tenant can run jobs through `/missions/{id}/step`. | Route every step through `DecideExecute`, the agentic lock, disk guard, and idempotency. |
| T5 | **One approved plan authorises arbitrary steps.** | `discovery_protocol.go:420-427,462` | Plan status is checked, not the executed spec; repeated arbitrary steps are allowed. | Hash the plan; bind each step to the approved spec; consume the approval or require a new one. |
| T6 | **Autonomy policy fails open.** | `autonomy.go:377-386` | A corrupt row silently restores agentic-on defaults, losing a tenant "off" lock. | Fail closed (deny/act=suggest) on read/parse error; surface the fault. |
| T7 | **QEC Gate 7 trusts the claim's own key.** | `claims.py:359-365`; `:61-80` | Any self-generated keypair passes Python Gate 7. The Go path checks a trusted key. | Pin trusted key(s) (tenant/admin) and reject self-carried keys; test a random key. |
| T8 | **Gate 4 "beats surface code" uses a caller-supplied baseline.** | `claims.py:94-96,247-262`; `sim.py:154` never called by verifier | A weak/incorrect baseline manufactures superiority. | Reproduce the baseline in Kubona's setup; store the baseline run id; no caller CI. |
| T9 | **Blackboard/QEC outcomes are hard-coded / silently defaulted.** | `blackboard.go:362,400-401`; `jobs.go:1430,1470` | Missing LER becomes `0.0`; every Stim run "supports"; write errors vanish. | Derive outcome from LER/CI vs baseline; missing ⇒ error/unknown; check writes. |
| T10 | **Deposit bundle bypasses signoff/review/verification.** | `manuscript_archives.go:245-261` (staging POST at `manuscripts.go:1031-1102` does gate) | A built manuscript can be downloaded as a "deposit bundle" without the gates. | Apply the same gate as staging; test unsigned/unreviewed/unverified. |
| T11 | **QEC provenance is mostly empty.** | `jobs.go:1439-1469` (no git SHA, env hash, parent, noise/decoder params; one seed) | A run cannot be reproduced from the ledger. | Fill/require provenance; add fields to the result schema; test a replay. |
| T12 | **Mission SSE is dead in the console.** | `missions.go:718,738` (named events); `MissionControlPanel.tsx:94` (`onmessage`); `missions.ts:34` (no `since_seq`) | "Live" missions never update; reconnects replay the backlog. | Listen to named events; send `since_seq`/`Last-Event-ID`; test. |
| T13 | **Resume-from-checkpoint is a label.** | `missions.go:1158-1162` writes `resumed_state`; no reader; clone not terminal-only; `mission_jobs.go:218` orphans running steps | A "resumed" mission restarts at checkpoint 0; running steps never reconcile. | Implement restore, terminal-only clone, step update/reconcile; test. |
| T14 | **Toy H2 target.** | `harness.go:193-199,923`; `discovery_protocol.go:46-56` maps unknown to H2 | Autoresearch optimises a fixed 2-qubit Hamiltonian; discovery silently becomes H2. | Parameterize target/evaluator; refuse unknown; add a frontier record. |
| T15 | **Novelty/sampler/anchor residuals.** | `hypotheses.go:219` uses `MeasureNovelty`, not the structural-domain refusal; `sampler.py:90` `code_family` vs `server.py:1599` `family`; `campaign_synth.go:365` always labels FCI | Word overlap certifies novelty; Alien QEC proposals fail; CASCI is labelled FCI. | Use the structural certificate; fix the key; carry the anchor method through the proto. |

### 3.2 P1 — long-run reliability and lifecycle

- Mission dispatch/report signing have **no success-path tests**; `mission_step_recorded` errors are dropped (`missions.go:528`).
- Step timeouts leave `running` rows forever; no `UpdateMissionStep`.
- The lease is never renewed or checked.
- Blame is written but never consumed.
- `build.log` is only written on success (`manuscript_ops.py:1287`), so the console button is empty exactly when a build fails.
- PDF zoom re-fetches the whole document (`PdfCanvasPreview.tsx:142`).
- Literature outages are indistinguishable from "no results" (`literature.py:119,193`).
- Unknown QEC `noise_model` silently becomes `si1000` (`server.py:1589-1590`).
- Cross-session duplicate mission create is a silent 200 no-op (`ledger/missions.go:233`).

### 3.3 P2 — statistical and novelty safeguards

Missing: protocol diff, online FDR/alpha accounting, multiple-comparison handling, a forced baseline reproduction, a nearest-prior novelty certificate, a binding from preregistration to execution, and valid inference under adaptive sampling.

Partial: preregistration (plans freeze, but no hash), novelty (lexical), adaptive selection (GP-EI exists only via `research.Run`), belief state (labels, no posteriors/rivals), review→experiment (missing), taste audit (missing).

### 3.4 P5 — UI/UX

The UI audit is code-only; our live baseline confirms the visual impressions in §8.

**Strong:** generated/CI-checked token system with full light/dark parity; contrast ≥5.5:1 (except one raw rose-600 button); reduced motion honored; charts have data-table fallbacks; honest data plumbing (no mock mode); labelled PDF canvases; lazy three/pdfjs/ELK under budgets.

**Undermining:** hard-coded provenance strings (calibration id `cal_8f65e57d6f49`, "0 sorryAx", "271/281"); unknown shown as healthy (network, fleet, MCP tools); field-presence badges ("Indep GF(2) verified"); FCI labelled MEASURED; α vs α² mismatch; one root ErrorBoundary; dead mission SSE; 769 one-off font sizes; 330 `toFixed` with no shared formatter; 24 colour-only status dots; label-in-name mismatch; unlabelled 3D canvas/select; duplicate h1; no visual-regression tests.

---

## 4. Stage-by-stage map (current)

Status: **REAL** = real computation + honest failure; **PARTIAL** = real core with a material gap; **THEATER** = label/presentation without the claimed substance.

| # | Stage | Key code | Status | Main gap |
|---|---|---|---|---|
| 1 | Session/campaign | `agents/campaign_synth.go`, `api/server.go` | REAL (label defect) | Anchor method hard-coded FCI; save errors ignored |
| 2 | Literature | `bridge/literature.py`, `api/literature_http.go` | REAL | Outage = empty; MOCK source still registered |
| 3 | Hypothesis generation | `hypotheses/generator.go`, `api/hypotheses.go` | PARTIAL | Rule-based main path; no results→hypothesis status; corrupt campaign ignored |
| 4 | Elo tournament | `hypotheses/tournament.go`, `api/hypotheses.go:354` | PARTIAL | Keyword judge; never calibrated to outcomes |
| 5 | Alien sampler | `kubona/sampler/*` | PARTIAL | Templates; QEC key mismatch; `alien_proposals` unused |
| 6 | Typed plan | `plans/synth.go`, `api/plans.go` | REAL (narrow) | 5 kinds; no plan hash |
| 7 | Approval/risk/budget | `autonomy`, `api/plans.go`, `api/discovery_protocol.go` | PARTIAL | Missions bypass; fail-open policy; plan not step-bound |
| 8 | Dispatch | `jobs/jobs.go`, `api/experiments.go`, `api/mission_jobs.go` | REAL core | Mission dispatch unguarded |
| 9 | Execution | `bridge/experiments.py`, `qec/*` | REAL | Some depth unverified; unknown qec noise → si1000 |
| 10 | Anchors/settlement | `bridge/chemistry.py`, `api/memory_writeback.go` | REAL | Anchor label; settlement gates |
| 11 | Claims/evidence | `research/*`, `verify`, `epistemics`, `ledger/lab_claims.go` | PARTIAL | Primitives not wired; claim defaults to accepted; no FDR |
| 12 | Mission controller | `api/missions.go`, `mission_jobs.go`, `kubona/mission/*` | PARTIAL | No gate, SSE, resume, reconciliation, tests |
| 13 | Lab blackboard/tasks | `api/blackboard.go`, `agents/blackboard_lab.go` | PARTIAL/THEATER | Hard-coded outcomes, missing LER→0 |
| 14 | Manuscript | `manuscript_ops.py`, `manuscript_sections.py` | PARTIAL | Deterministic templates; self-graded grounding; build log only on success |
| 15 | Verification | `pkg/verify`, `manuscript_verify.go` | REAL (blocking) | Unverified acknowledgment; deposit bundle bypass |
| 16 | Review/tribunal | `kubona/science/manuscript.py`, `agents/collective.go` | PARTIAL | Empirical ACCEPT without anchor; template proposal; hard-coded P_corr |
| 17 | Signoff | `manuscripts.go` | REAL (inconsistent) | Lab-admin message format unknown to Python verifier |
| 18 | Deposit | `manuscripts.go`, `manuscript_archives.go` | PARTIAL | Staging gates; bundle bypass; write errors ignored |
| 19 | Copilot/lifecycle | `agent_tools.go` (17 tools), MCP science | THEATER for lifecycle | No mission/plan/manuscript tools; 17 read/submit tools |
| 20 | Publication/venue | `manuscripts.go`, `manuscript_archives.go` | PARTIAL | Zenodo metadata + arXiv tar only; no venue/API/submission |

---

## 5. The ultimate plan

The order is deliberate: **trust → reliability → statistical integrity → closed loop → real target → interface → paper/publication → safety.**

### P0 — Make the trust signals true (weeks 0–2)

**Goal:** nothing a client can write is presented as a server-verified scientific result.

| Task | Files | Acceptance test |
|---|---|---|
| P0.1 Server-owned mission state | `api/missions.go` | POST create accepts only `draft`; client `status`, `measured_spend_usd`, `report`, `signed` are ignored; a client POST with `status=completed` returns 403/400 |
| P0.2 Server-computed report + signature | `missions.go` | `stop` builds the report from steps/jobs/evidence; the client cannot inject report text; signature covers only server fields |
| P0.3 Verify or relabel the badge | `MissionControlPanel.tsx`, `lib/missions.ts` | Browser verifies Ed25519 over the canonical report, or the label says "signed (server-reported)"; a fixture with `signed:true` and a bad key does not show "verified" |
| P0.4 Gate mission dispatch | `mission_jobs.go` | Step requires `DecideExecute`/agentic/disk/idempotency; an observe-only tenant gets 403; an approval is bound to the plan hash |
| P0.5 Bind plans to steps | `discovery_protocol.go`, `plans` | A step not in the approved spec is refused; a consumed approval cannot authorise a second arbitrary run |
| P0.6 Fail-closed autonomy | `api/autonomy.go` | A corrupt policy returns `act=suggest`/deny and a visible fault, never agentic-on |
| P0.7 Pin QEC Gate 7 keys | `kubona/qec/claims.py` | A fresh random key fails; only a trusted tenant/admin key passes; a test exists |
| P0.8 Reproduce Gate 4 baseline | `qec/claims.py`, `qec/sim.py` | Baseline CI comes from a Kubona run id, not the caller; `benchmark_css_vs_surface` is invoked |
| P0.9 Derive outcomes | `api/blackboard.go`, `jobs/jobs.go` | Missing LER is an error/unknown; outcome derives from LER/CI vs baseline; QEC write errors are checked |
| P0.10 Gate the deposit bundle | `manuscript_archives.go` | Bundle GET requires signoff + review + verification, same as staging; unsigned/unreviewed/unverified tests refuse |
| P0.11 Fill provenance | `jobs/jobs.go`, `ledger/qec_runs.go`, result schema | git SHA, env lock, noise/decoder params, parent, all seeds are recorded; a replay test reconstructs the run |
| P0.12 Regression tests | Go/Python | Every P0 item has a test that fails when the protection is stubbed |

### P1 — Mission lifecycle and long-run reliability (weeks 2–5)

- **Lifecycle tools**: mission create/start/pause/step/clone/report, hypothesis generate/shortlist, plan create/approve/execute, manuscript compose/verify/review/signoff/deposit. Add to `agent_tools.go` and the MCP science server; mirror the HTTP gates; add runtime skills.
- **Paper mission**: `domain: paper` with stages question → literature → hypothesis → design → run → evidence → manuscript → review → signoff → deposit → submission. Each stage writes a typed artifact and a gate result; no stage can be skipped silently.
- **SSE**: named events + `since_seq`/`Last-Event-ID`, cookie/bearer strategy, console `addEventListener` for each event type, reconnect test.
- **Checkpoints**: terminal-only clone; actually restore `resumed_state`; validate checkpoint; step reconciliation for orphaned `running`; lease renewal/check; consume blame.
- **Build log**: write on failure too; console shows it.
- **Tests**: success path with job_id, SSE, signing, resume, orphan reconciliation.

### P2 — Statistical integrity and novelty (weeks 4–8)

| Capability | Design | Acceptance |
|---|---|---|
| `prereg_commit` | Hash the plan's question, evaluator, metrics, seeds, sweep, stopping rule, analysis; ledger event | A plan cannot run without a matching hash; a mutated plan is refused |
| `protocol_diff` | Diff executed vs registered seeds/sweep/metric/noise/data | Any unregistered change is a blocking `protocol_drift` with a diff |
| `alpha_wealth` | LORD/SAFFRON account per lab; every tested hypothesis debits | A confirmatory claim without alpha is labelled exploratory |
| Multiple comparisons | Count every hypothesis/experiment in the campaign; Holm/FWER for small families | Claim report shows the family and correction |
| `baseline_reproduce` | Re-run the named baseline with the same noise/decoder/schedule | Superiority claim refused without a baseline run id |
| `novelty_certificate` | Canonical hash, archive equivalence, decomposability, facet literature, nearest prior + distance | Structural claim refused if it is relabelled/decomposed/known; no boolean |
| Adaptive-inference validity | Sequential tests / FDR-aware intervals; label exploratory when assumptions fail | A conformal interval is not presented as confirmatory under adaptive sampling |

### P3 — Close the loop (weeks 6–12)

- `next_experiment(beliefs, rivals, candidates, budget)`: EIG about rival explanations / cost; cheap proxies → expensive; successive halving; pre-registered stop.
- Belief state: each claim gets posterior/uncertainty, rivals, evidence links, "what would change my mind"; contradictions and negatives schedule discriminating experiments.
- `review_to_tasks`: reviewer objections become typed experiment requests; claims reopen until settled; calibrated multi-family reviewers with code+logs.
- `taste_audit`: log rank + settled outcome; report Elo–outcome correlation; cut tournament compute if ≈0; eventually a retention model on the ledger.
- `frontier_map`: current best, metric, source, date, evaluator, open problem; refuse a campaign without them.

### P4 — Real target and external evaluation (weeks 8–16)

- Parameterize the autoresearch harness (no fixed H2); unknown target refuses; the bridge reports CASCI vs FCI and the Go label carries it.
- QEC co-design on a sharp objective: circuit-level LER + decoder + schedule + connectivity under a qubit budget; reproduce the surface baseline.
- External benchmarks: Into the Unknown (integrity rubric), ResearchClawBench, ASB, ExplorationBench, a pre-2023 QEC rediscovery with perturbed noise; report process + cost-normalized success.
- A frontier dossier for every campaign; a public scorecard.

### P5 — Interface redesign (weeks 8–16, parallel)

**Principle:** provenance-first, uncertainty-legible, calm, and visually distinctive; never decorative where a number is implied.

**P0 UI fixes (must land before the redesign):**
1. Verify/relabel "Ed25519 verified"; show signer, hash, verification result.
2. Fix mission SSE (named events, `since_seq`).
3. Remove hard-coded provenance strings (`cal_8f65e57d6f49`, "0 sorryAx", "271/281"); render real values or "not recorded".
4. Unknown ≠ healthy: network/fleet/MCP status must be tri-state.
5. Field presence ≠ verification: "Indep GF(2) verified" must check a boolean, not existence.
6. FCI anchor is a computed reference, not "MEASURED"; use `COMPUTED`/`CATALOG` provenance.
7. Fix α vs α² (one label, one power), colour-only dots, label-in-name, 3D canvas alternative, duplicate h1, rose-600 contrast, unlabelled select.
8. Add per-surface ErrorBoundaries and fail-closed contracts.
9. Add `toHaveScreenshot` visual regression at 1440/390 for every surface and the theme/tint/density/contrast axes.

**Visual system:**
- **Scientific-state tokens**: `measured / estimated / modelled / catalog / unverified / contested / reproduced`, plus provenance kinds; every badge maps to one.
- **Shared number/unit formatter**; one precision policy; units and uncertainty always adjacent.
- **Provenance-first evidence view**: every number opens its run/receipt; a claim–evidence matrix; a "what would change my mind" line.
- **Uncertainty**: quantile dotplots and gradient intervals instead of bare 95% CIs (Kale et al. 2020; Hofman et al. 2020); show the interval and the effect size.
- **Robustness panel**: decoder × noise model × seed; show whether the run followed the plan (Dragicevic et al. 2019).
- **Discovery Observatory**: a zoomable, data-bound stage graph (question → hypotheses → experiments → evidence → claim → paper) with real state, focus+context, and a story mode. The current Orbital view is a sparse 2D diagram; either bind it to a real molecule/QEC lattice with honest MODEL labels or retire it.
- **Surface identities**: Instrument (Lab), Spatial (Workbench), Observatory (Orbital), Editorial (Publication), Operations (Mission), Atlas (Research Map). A shared neutral graphite base with a monochrome accent and one data-colour ramp; remove emoji avatars, macOS traffic lights, glow orbs, and 2023 "cockpit" copy.
- **Typography**: editorial serif for narrative/paper, Geist for UI, JetBrains Mono for data; collapse the 769 arbitrary sizes into the existing scale.
- **Mobile**: check-in mode (mission/receipt glance, approvals, alerts), not a scaled desktop; replace the 9-tab wall with a bottom sheet + surface switcher.
- **Accessibility**: keep the strong token contrast and reduced-motion work; add 3D alternatives, fix label-in-name, duplicate h1, colour-only dots, and the one contrast failure.
- **Performance**: remove global KaTeX CSS, virtualize long lists, stop 1 s polls where SSE exists, cache PDF renders across zoom, split the 3302-line Workbench and 2246-line page.

### P6 — Copilot paper mission and publication (weeks 12–20)

- **Copilot lifecycle**: every HTTP lifecycle action has a typed tool with the same gates; skills explain the paper mission; the copilot can run a bounded mission end-to-end.
- **Venue layer**: venue profiles (scope, format, rubric, artifact policy, deadline); claim–evidence matrix; related-work facets; novelty/importance framing.
- **Review**: calibrated multi-family reviewers with code+logs; adversarial review; rebuttal generated from evidence; failed review is a failure.
- **Submission**: arXiv/Zenodo APIs where allowed; cover letter; artifact bundle; DOI tracking; `auto_publish` remains false until the operator opts in.
- **Post-publication**: decision/rebuttal/correction/retraction/replication tracking.

### P7 — Safety and operations (continuous)

- Dual-use review at publication, not only at mission start.
- Oversight capacity: human minutes per stage, escalation waits, fatigue alarms.
- Artifact replay without an LLM; retraction/correction workflow.
- Prompt-injection taint for literature/tools; model/tool allowlists.
- Backups, retention, restore drills, spend alarms.
- Red-team the trust fixes: client POST completed, self-signed report, random Gate 7 key, missing LER, deposit bundle.

---

## 6. First two weeks (concrete)

1. P0.1–P0.2: server-owned mission state/report; tests for client POST `completed` and client report injection.
2. P0.3: verify or relabel the Ed25519 badge; test a bad-key fixture.
3. P0.4–P0.5: mission step gate + plan-hash binding; observe-only 403 test.
4. P0.6: fail-closed autonomy; corrupt-policy test.
5. P0.7: pin Gate 7 keys; random-key negative test.
6. P0.9: derive blackboard/QEC outcomes; missing-LER test.
7. P0.10: gate the deposit bundle; unsigned/unreviewed test.
8. P0.11: fill QEC/job provenance; replay test.
9. P1 SSE: named events + `since_seq`; Playwright test that a `mission_step_recorded` event refreshes the timeline.
10. P1 lifecycle: mission create/step/report tools in the copilot; one end-to-end paper-mission skeleton (stages typed, gates stubbed).
11. P5 UI truthfulness: remove hard-coded calibration/sorryAx/271/281; tri-state unknown; FCI provenance; α vs α².
12. P5 UI guard: per-surface ErrorBoundary + contract fail-closed; one screenshot test per surface.

---

## 7. Metrics and gates

| Metric | Definition | Target |
|---|---|---:|
| Trust-test pass rate | P0 regression tests green | 100% |
| Client-write refusals | POST completed/self-signed/spend/status | 100% refused |
| Mission step gate | Steps rejected without approval/autonomy | 100% |
| Anchored-step verification | Read-time job/result hash check | 100% |
| Provenance completeness | git/env/noise/decoder/parent/seeds | 100% of QEC runs |
| SSE freshness | Timeline updates <2 s from event | 100% |
| Protocol drift | Unregistered changes per run | 0 blocking |
| Alpha/FDR | Lab-wide false-discovery budget | ≤0.05 |
| Baseline reproduction | Superiority claims with Kubona baseline | 100% |
| Novelty certificate | Structural claims with nearest prior + distance | 100% |
| EIG per dollar | Information gain / cost | ≥2× current |
| Elo–outcome ρ | Rank correlation | Measure; cut if <0.1 |
| Review-to-task closure | Objections → experiments | ≥70% |
| External benchmark | Into the Unknown / ASB / ResearchClaw | Baseline + improvement |
| Time-to-paper | Question → venue-ready | <30 days for bounded QEC |
| UI truthfulness | No hard-coded provenance/unknown-as-healthy | 0 |
| Visual regression | Every surface × theme axes | 100% |
| Accessibility | axe 0 serious; WCAG 2.2 AA | 100% |

---

## 8. UI/UX audit

### 8.1 Method caveat

Althea's UI report was **code-only**; her screenshots came from an earlier fixture-based attempt with no real backend. Our 16 live screenshots at `c3a95a84` against the real stack corroborate the visual impressions but are not a substitute for a rendered audit of every state. The first UI task is to run the full console suite + Playwright + axe on a ≥4 GB host and capture live screenshots of every surface in empty, populated, error, and mobile states.

### 8.2 What is good

- Generated, CI-checked semantic tokens with light/dark parity; contrast is strong (dark ≥7.2:1, light ≥5.5:1 except one raw rose-600).
- Calm graphite/neutral base; monochrome accent; Geist + JetBrains Mono; tabular numbers.
- No UI kit/chart/motion library bloat; three/pdfjs/ELK lazy; budgeted.
- Chart table fallbacks, labelled PDF canvases, skip link, focus rings, native dialogs, reduced motion.
- Honest empty states in Publication and Results; ResultsStudio gates prose on an evaluated PASS.
- Workbench and Preview Gallery are the strongest surfaces: dense, calm, provenance-aware.

### 8.3 What undermines it

- Trust badges that are relays or hard-coded (T1–T3, calibration id, "0 sorryAx", "271/281", "Indep GF(2)", FCI MEASURED, α vs α²).
- Unknown rendered as healthy (network/fleet/MCP).
- One root ErrorBoundary; a missing field takes down the whole shell (CodesignCockpit).
- 769 one-off font sizes, 330 `toFixed`, no shared formatter; small type and pill overload flatten hierarchy.
- Dated motifs: emoji avatars, macOS traffic lights, gradient/glow orbs, "Sovereign/Orbital/Cockpit" copy.
- Mobile is a scaled desktop; 9-tab wall on Mission Control.
- No visual-regression tests; error/empty states untested visually.

### 8.4 Visual direction

**"Provenance-first scientific instrument."** Keep the calm, dense, neutral base. Add:
- a **scientific-state token layer** (measured/estimated/modelled/catalog/unverified/contested/reproduced) with one visual grammar;
- a **provenance-first evidence view** where every number opens its run/receipt and every claim shows its nearest prior, rivals, and "what would change my mind";
- **uncertainty as a first-class visual** (quantile dotplots, gradient intervals, effect-size labels);
- a **robustness panel** (decoder × noise × seed) that doubles as protocol-adherence;
- a **Discovery Observatory** stage graph with real data and story mode;
- a **paper-theater** publication surface (spread, figures, annotations, review, provenance ribbons);
- one editorial serif for narrative, Geist for UI, JetBrains Mono for data;
- no decorative element that could be read as a measurement.

The current Orbital is the clearest test: make it a data-bound 3D molecular/QEC view with an honest MODEL/MEASURED/CATALOG label and a 2D/table alternative, or retire it.

---

## 9. Risks and honest limits

1. **Althea's sandbox could not run the full suites.** Our larger-host and CI runs are green, but her code findings are the evidence; do not cite "all green" from her audit.
2. **UI audit is code-only.** Her screenshots are fixture-based; a rendered audit on a real stack is still required. Our live baseline covers 16 surfaces but not every state.
3. **2026 literature is mostly preprint.** Treat the cited methods as hypotheses.
4. **"Published" is external.** Kubona can prepare, sign, deposit and submit; venue acceptance is a human/institutional gate.
5. **Trust fixes may break existing workflows.** They are intentionally fail-closed; migrate tests and seed data carefully.
6. **Novelty is field/time dependent.** Certificates are only as good as their archives and cutoff.
7. **Adaptive sampling invalidates naive intervals.** Use sequential/FDR-aware methods or label exploratory.
8. **Compute.** Circuit-level LER near 10⁻⁶ needs ~10⁸ samples per point; plan HPC/cloud or report at higher p.
9. **Safety.** Autonomous science can generate dual-use results; publication-stage review is mandatory.

---

## 10. References

**Althea fresh audit (2026-12-04, `c3a95a84`)**
- Backend: `backend_audit.md` (raw link in the MCP thread).
- UI: `ui_audit.md` (code-only; screenshot notes separate).
- Conversation: `ags_dca1866161f842e7b3c2ae0ebe3c2b69` (MCP), prior app thread `ags_669b7cecea864091abb378f253707031`.

**Scientific integrity / process**
- Into the Unknown — arXiv:2610.19159.
- Luo, Kasirzadeh & Shah, *The More You Automate, the Less You See* — arXiv:2509.08713.
- Si, Hashimoto & Yang, *The Ideation–Execution Gap* — arXiv:2506.20803.
- Kosmos — arXiv:2511.02824.
- Agents4Science 2025 — arXiv:2511.15534; Beel et al. — arXiv:2502.14297.
- POPPER — arXiv:2502.09858.
- AlphaEvolve — arXiv:2506.13131; position paper — arXiv:2605.08956.
- Literature-grounded novelty — arXiv:2506.22026; BVSR — arXiv:2611.12184.
- BED-LLM — arXiv:2508.21184; BoxingGym — arXiv:2501.01540; hypothesis-driven planning — arXiv:2611.29467.
- QEC: OmniQEC — arXiv:2607.25865; BB code evolution — arXiv:2606.02418; weight-5 BB — arXiv:2610.06623; structured concept evolution — arXiv:2606.24808; multi-agent qLDPC — arXiv:2608.08996; evolved BP decoders — arXiv:2611.25880.

**UI/visual**
- Kale et al., *Hypothetical Outcome Plots* (IEEE VIS 2019 / 2020).
- Hofman et al., *Visualizing Uncertainty* (CHI 2020).
- Dragicevic et al., *Increasing the Transparency of Research Papers with Explorable Multiverse Analyses* (CHI 2019).
- Current design vision: `wiki/concepts/ui-ux-vision.md`, `observatory-spatial-representation-layer.md`.

---

## Appendix A — Verified file:line ledger

| Claim | Verified evidence | Status |
|---|---|---|
| Mission report signs client content | `missions.go:1030` (doc report), `:1058-1060` (sign) | Verified |
| Mission status/spend client-settable | `missions.go:618-686` | Verified |
| Console badge unverified | `MissionControlPanel.tsx:350-352` | Verified |
| No mission dispatch gate | `mission_jobs.go:185`; no gate in mission files | Verified |
| Plan not step-bound | `discovery_protocol.go:420-427,462` | Verified |
| Autonomy fail-open | `autonomy.go:377-386` | Verified |
| Gate 7 self-key | `claims.py:359-365` | Verified |
| Gate 4 caller baseline | `claims.py:94-96,247-262` | Verified |
| Blackboard hard-coded | `blackboard.go:362,400-401` | Verified |
| QEC write error dropped | `jobs.go:1470` | Verified |
| Deposit bundle bypass | `manuscript_archives.go:245-261` | Verified |
| QEC provenance gaps | `jobs.go:1439-1469` | Verified |
| SSE named vs onmessage | `missions.go:738`; `MissionControlPanel.tsx:94` | Verified |
| Clone resume not read | `missions.go:1158-1162`; no reader | Verified |
| H2 toy harness | `harness.go:193-199,923` | Verified |
| Production novelty path | `hypotheses.go:219` | Verified |
| Sampler key mismatch | `sampler.py:90` vs `server.py:1599` | Verified |
| Anchor label | `campaign_synth.go:365` | Verified |
| UI hard-coded provenance | `QecDiscoveryStudio.tsx:685`; `EpistemicTribunalRoom.tsx:200-201` | Verified |
| Unknown as healthy | `ResearchMapPanel.tsx:142-146`; `FleetRadar.tsx:124,160` | Verified |
| Field presence as verification | `QecDiscoveryStudio.tsx:130,1250` | Verified |
| FCI MEASURED | `SpatialCanvas.tsx:625` | Verified |
| α vs α² | `EpistemicManifold.tsx:222` | Verified |
| A11y issues | `page.tsx:1789-1795`; `CognitiveMesh.tsx:405`; `SpatialCanvas3D.tsx:1372`; duplicate h1 | Verified |
| Contrast fail | `ApprovalPacketCard.tsx:163` | Verified |

---

## Appendix B — Function inventory

The exhaustive inventory is in [`kubona-function-inventory-2026-12-03.json`](kubona-function-inventory-2026-12-03.json) with a human summary in [`kubona-function-inventory-2026-12-03.md`](kubona-function-inventory-2026-12-03.md). It records every top-level Go function (including unexported handlers), every Python function/class/method, all 186 route patterns, 30 job types, 64 MCP tools, and 29 console surfaces.

---

## Appendix C — 2026-12-06 Independent Re-Audit Delta & Lacuna-Research Upgrades

An independent line-by-line and call-graph (`codebase-memory-mcp`) re-audit at `de4defed` (`c3a95a84`) confirmed all 15 backend defects (`T1–T15`) and UI truthfulness findings above, and identified **11 additional missed gaps (including 5 P0 trust bypasses)** plus **6 architectural upgrades from the 2025–Nov 2026 `lacuna-research` corpus**.

### C.1 Newly discovered gaps (missed in the 2026-12-04 audit)

| ID | Sev | Finding | Verified Evidence | Plan Integration |
|---|---|---|---|---|
| **M-P0-1** | P0 | Direct client write to `POST /api/qec/runs` injects fabricated `QecRunRecord` rows (`ler`, `d_proved`, `measurement_status="valid"`, `scientific_outcome="supports"`) straight into the authoritative `qec_runs` table, RO-Crate 1.1 (`manuscripts.go:2517`), and `ledgerRunValidator` (`blackboard.go:422`). | `platform/core/pkg/api/qec_runs.go:134-149` | **P0.9:** Server-measured rows only from `jobs.Runner` and verified spools; refuse or quarantine client POSTs as `external_unverified` (excluded from RO-Crate/validators/claims). |
| **M-P0-2** | P0 | Direct client write to `POST /api/qec/claims` accepts client-declared `status`, `value`, `ci_low`, `ci_high`, and unverified `supporting_run_ids`. | `platform/core/pkg/api/lab_claims.go:44-80` | **P0.9:** Force client claims to `proposed`; verify `supporting_run_ids` and numeric agreement against server-measured `qec_runs`. |
| **M-P0-3** | P0 | `POST /api/lab/cycle` has zero `requireAgentic`, `requireDispatchAutonomy`, `DecideExecute`, `refuseIfDiskBlocked`, or `jobRunner.SubmitJob` gate; dispatches up to 32 Stim bridge calls directly; exposes production `SimulateDisagree`; hard-codes `shots: 256` & `CILevel: 0.95`; uses trivial scalar checks as "blinded reviewers." | `platform/core/pkg/api/blackboard.go:198-415` | **P0.4 / P0.10:** Route through full autonomy/agentic/disk/job-ledger gates; remove `SimulateDisagree` from production handler; replace stub reviewer checks. |
| **M-P0-4** | P0 | Python QEC Gates 5 & 6 also trust caller-supplied booleans and scalars (`held_out_noise_is_held_out`, `held_out_ci_high`, `reproduced`, `reproduction_ler`, `second_decoder_ci_high`) without ledger `run_id` verification. | `platform/kubona/qec/claims.py:268-315` | **P0.8:** Require ledger-verified `baseline_run_id`, `held_out_run_id`, `reproduction_run_ids[]`, and `second_decoder_run_id`. |
| **M-P0-5** | P0 | Additional publication bypasses: (1) `export?format=arxiv-tar` and `?format=zip` bypass signoff/review/verification; (2) zero `safety.ScreenDualUse` in `manuscripts.go` / `manuscript_archives.go`; (3) formal track with `rec=="ACCEPT"` skips re-checking `VerificationJSON`; (4) incompatible operator vs lab-admin signoff message strings. | `platform/core/pkg/api/manuscripts.go:905-955,1060-1082,2418-2550` | **P0.11:** Unify `requirePublicationGate` across staging, `bundle.zip`, `arxiv-tar`, and `ro-crate.zip`; enforce dual-use screening on all publication routes; verify `VerificationJSON` on both tracks; unify canonical signoff format. |
| **M-P1-1** | P1 | `loadAutonomyPolicyStrict` already exists (`autonomy.go:354`), yet **9 enforcement/control-plane callers** (`handleDiscoveryRun`, `handlePlanCreate`, `handlePlanExecute`, `handlePlanRoute`, `applyPlanEdits`, `handleAutonomyHalt`, `handleAutonomyRoute`, `handleApprovalsRoute`, `rehydrateAutoloops`) still call fail-open `loadAutonomyPolicy`. | `platform/core/pkg/api/autonomy.go:354-389` | **P0.6:** Migrate all 9 callers to `loadAutonomyPolicyStrict`. |
| **M-P1-2** | P1 | Mission SSE handler ignores HTTP `Last-Event-ID` header despite its own comment claiming support. | `platform/core/pkg/api/missions.go:718-749` | **P1.3:** Parse `Last-Event-ID` header when `since_seq` query param is absent. |
| **M-P1-3** | P1 | `submit_local_sim` and `run_experiment` set `AllowAfterUntrusted: true` without IFC parameter-origin checks, enabling indirect prompt-injection epistemic poisoning of the campaign/QEC ledger. | `platform/core/pkg/api/agent_tools.go:375,445` | **P1.1 / P7:** Wire `pkg/ifc` taint validation (FIDES-style) before effectful tool calls. |
| **M-P1-4** | P1 | 24 tested Go files (83 functions) in `platform/core/pkg/research/` (`SelectExperiment`, `SplitConformal`, `CalibrateJudge`, `causal.go`, `debate.go`, `negatives.go`, `reproduce.go`, `service.go`) are islanded behind `/api/research/run` with zero callers from missions/hypotheses/blackboard/manuscripts. | `platform/core/pkg/research/` | **P2 / P3:** Wire and harden existing primitives instead of reimplementing from scratch. |
| **M-P2-1** | P2 | Missed UI siblings: `ConfirmDialog.tsx:117` repeats raw `bg-rose-600` contrast fail; `ExperimentPanel.tsx:60,492` also hard-codes `cal_8f65e57d6f49`. | `ConfirmDialog.tsx:117`; `ExperimentPanel.tsx:60,492` | **P5.0:** Fix both and ban raw `bg-rose-*` in `console-token-lint`. |
| **M-P2-2** | P2 | `jobs.go:1462` hard-codes `CILevel: 0.99` regardless of simulator CI level; archive builders (`serveROCrateZIP`, `serveArxivTarGZ`, `handleManuscriptDepositBundle`) silently discard `writeEntry`/`writeTar` errors. | `jobs.go:1462`; `manuscript_archives.go:79-100,139-159,286-353` | **P0.10 / P0.11:** Propagate real `ci_level`; fail HTTP 500 on any archive write error. |

### C.2 Frontier `lacuna-research` upgrades (P2–P7)

- **P2 (Anytime-valid e-value FDR):** Upgrade classical p-value `LORD/SAFFRON` to **e-processes + `e-GAI` + stopped/closed `e-BH` (`se-BH` / `c-eBH`)** with natural-time indexing / filtration-agnostic adjusters to survive arbitrary dependence and optional stopping in agentic loops (Wang, Dandapanthula & Ramdas `arXiv:2502.08539`, [Lacuna](https://lacuna.tiptreesystems.com/work/anytime-valid-fdr-control-with-the-stopped-e); `e-GAI`, [Lacuna](https://lacuna.tiptreesystems.com/work/e-gai-e-value-based-generalized-alpha-investing/version/art_bca89d9ce4f2409b92d97e77d15e6094); `arXiv:2504.11759`, [Lacuna](https://lacuna.tiptreesystems.com/work/bringing-closure-to-fdr-control-beating-the-e/version/art_db4093749dd241c4ab7c045509b09c91); *Always-On Experimentation* `arXiv:2609.38695`, [Lacuna](https://lacuna.tiptreesystems.com/work/always-on-experimentation)).
- **P3 (Union proposer pools + non-stationary beliefs + simulator auditing):**
  - Pair strict certification with **diverse union proposer pools** (multi-family LLMs + algebraic mutators + Alien sampler + random control arm) because scaling verifier strength alone does not buy discovery quality (Chen, Zhang & Zhang `arXiv:2611.04420`, [Lacuna](https://lacuna.tiptreesystems.com/work/verifier-strength-does-not-buy-discovery-quality)).
  - Condition LLM priors on top-$k$ ($k=25$) RAG of prior lab discoveries + belief-shift filtering ($\ge 0.2$) + online HAC deduplication to eliminate 37.5% spurious novelty and raise unique yield +30.6% (Agarwal et al. `arXiv:2606.29182`, [Lacuna](https://lacuna.tiptreesystems.com/work/evidence-informed-llm-beliefs-for-continual-scientific)).
  - Maintain per-mechanism **simulator-calibration trust beliefs** across `Sim → Aer → QPU` (Lacuna hypothesis `704e20641ca635a8`, [Lacuna](https://lacuna.tiptreesystems.com/hypothesis/auditing-the-simulator-while-you-experiment-mechanism-level-trust-for-multi-704e20641ca635a8); `arXiv:2611.11512`, [Lacuna](https://lacuna.tiptreesystems.com/work/amortized-bayesian-experimental-design-with-in-context)).
- **P4 (Evolved & certified qLDPC decoders + expanded benchmarks):** Add a **BP+ Decoder DSL + MAP-Elites grammatical evolution** exposing damping (`arXiv:2611.25880`, [Lacuna](https://lacuna.tiptreesystems.com/work/evolving-decoding-algorithms-for-quantum-error-correction)), **certified qLDPC decoding** (`arXiv:2608.25545`, [Lacuna](https://lacuna.tiptreesystems.com/work/certified-decoding-of-quantum-ldpc-codes)), **Decoder Model Factory** (`arXiv:2610.41398`, [Lacuna](https://lacuna.tiptreesystems.com/work/distilling-knowledge-from-search-decoder-model-factory)), and **PAPERBENCHX** (`arXiv:2610.39744`, [Lacuna](https://lacuna.tiptreesystems.com/work/paperbenchx-can-ai-reproduce-science-across-disciplines)) alongside *Into the Unknown* (`arXiv:2610.19159`, [Lacuna](https://lacuna.tiptreesystems.com/work/into-the-unknown-benchmarking-ai-agents-on-open)) and *ExplorationBench* (`arXiv:2609.30199`, [Lacuna](https://lacuna.tiptreesystems.com/work/explorationbench-measuring-ai-systems-exploration)).
- **P6 (Validity/Value decoupling + execution-grounded & premise-checked review):** Separate non-compensatory **Validity** from **Value** (*Paperena*, AI4Science @ NeurIPS 2026, [Lacuna](https://lacuna.tiptreesystems.com/work/paperena-reliable-science-from-unreliable-ai)); run execution-based claim verification (*FactReview* `arXiv:2604.04074`, [Lacuna](https://lacuna.tiptreesystems.com/work/factreview-evidence-grounded-peer-review-with-execution); *DeepReviewer 2.0* `arXiv:2604.09590`, [Lacuna](https://lacuna.tiptreesystems.com/work/deepreviewer-2-0-a-traceable-agentic-system)); fact-check reviewer objections before spawning tasks (*PremiseCheck* `arXiv:2610.21046`, [Lacuna](https://lacuna.tiptreesystems.com/work/premisecheck-efficient-fact-checking-of-human-and-ai); *ReviewMap* `arXiv:2611.07489`, [Lacuna](https://lacuna.tiptreesystems.com/work/reviewmap-mapping-evaluative-acts-and-automation-boundaries)).
- **P7 (FIDES IFC + persistence-violation guards + DEHARM-SCORE):** Enforce runtime **IFC** (`FIDES`, NeurIPS 2026, [Lacuna](https://lacuna.tiptreesystems.com/work/securing-ai-agents-with-information-flow-control-77ev); `Flowsh` `arXiv:2611.41839`, [Lacuna](https://lacuna.tiptreesystems.com/work/flowsh-an-information-flow-controlled-shell-for-ai)); add **impossible-constraint abort**, **self-documentation checkpoints**, and **questioning approval prompts** for quiet oversight (`Ear`/`Away`) (*"Don't Leave the Task Unfinished"* `arXiv:2611.19911`, [Lacuna](https://lacuna.tiptreesystems.com/work/dont-leave-the-task-unfinished-persistence-driven-violations)); upgrade dual-use screening to decomposed **Executability + Net-New Risk** (`SciHazard` / `DEHARM-SCORE` `arXiv:2607.18665`, [Lacuna](https://lacuna.tiptreesystems.com/work/scihazard-a-benchmark-for-measuring-scientific-safety-risks)).
