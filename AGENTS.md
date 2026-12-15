# Kubona Wiki — Maintainer Instructions (Schema)

> **Project name:** Kubona — Chitonga (Tonga, Zambia), *ku-bona*, "to see"
> (infinitive *ku-* + *-bona* "see, observe, perceive"). The repo/folder path `qagent/` is
> retained for stability.

This folder implements the "LLM Wiki" pattern. You are the permanent maintainer of
everything under `wiki/`. Read this file at the start of every session.

**What this wiki is for.** It is the **blueprint** for Kubona: the place where insight is
gathered, options compared, and decisions recorded *so that the platform can be shaped
correctly*. The code is not the point of the wiki and its state is not the state of the
design — `platform/` is a prototype scaffold written before most insights existed, and a
passing test there answers "is this mechanism feasible", never "is this the right design".
The work-list is `wiki/questions.md`, not a task tracker.

**Repo status (2026-10-26):** the repo lives at github.com/mainza-ai/kubona and is **public**
(GitHub API `private:false`). The earlier "private by decision" posture (Q-25) is superseded by
the actual visibility flip; the mechanical precondition (`dev-docs/` + `.obsidian/` residue in
history) was excised via `git filter-repo` on 2026-10-26 (Q-27 closed). Going public did **not**
make the platform production-ready: the Round-2 audit
([[production-readiness-audit-2026-10-26]]) found ten P0 blockers, the Round-3
re-audit (2026-10-28) plus the Phase-0/1/2 and deeds programs verified every
blocker fixed with the full gate green (see the audit page for the per-blocker
evidence; the reviewer key is commissioned). The repo is under constant
development — re-verify the gate on the exact commit before citing
"production-ready" as current fact. Do not cite "private" as current fact.

> ⚑ State correction (2026-11-01): the 20-job **push** gate is green at
> `c20f815` (runs `41260912331` on develop, `41260915191` on main; 20/20),
> with Console E2E green there too (`41260912335` develop, `41260915209`
> main). The **nightly thesis-scale** gate remains green at `c7d98f6`
> (`41041244412`: canary + slice60 composition + determinism); console-only
> commits after it did not rerun that nightly. P0 recovery landed: verified
> `kubonad restore`, scheduled backup profile, and pre-migration snapshots;
> SSE replay honors `Last-Event-ID`; the canvas restores the observatory
> camera; preflight gates rate/ledger/FK/backup; OpenAPI is generated for
> modeled console operations; contract drift reaches the banner and can
> fail closed with `KUBONA_STRICT_CONTRACTS=1`; structural/reduced-motion/
> axe WCAG a11y checks gate E2E. The paid E2E run found and fixed queued
> hardware status promotion, terminal/cancel usage settlement, cached Atlas
> assets, GCS image proxy, missing compose credentials, bridge state
> persistence, and Qiskit result serialization; the controlled
> `ibm_marrakesh` run settled 2 s / $3.20. Local-private runtime card now
> defaults to the reviewed list-price card. Historical IBM evidence is
> recorded but its monetary disposition remains operator-owned. See the
> paid-E2E and vendor-evidence records in git history (removed from `docs/` in
> the 2026-11-24 cleanup). The earlier
> red nightly runs (`40854405074`, `40666624246`, `40478035440`,
> `41000688966`, `41003185385`) are history, not current state; re-verify the
> exact commit before citing "green". The reviewer-key claim above is
> recorded as commissioned in this file and the 2026-10-29 log, but
> `wiki/concepts/remaining-work.md` still listed it open; verify
> `reviewer_key_configured=true` on the deployment host before citing it. The "first paid run" is **closed by operator confirmation on
> 2026-10-28**: the operator reports a paid QPU run. The local
> `~/.kubona/kubona.db` available on 2026-10-30 still contains only the
> 2026-10-29 free-plan `ibm_fez` probe (cancelled, settled `$0.00`), so the
> paid run's backend/run id/settlement must be attached from the deployment
> ledger before citing measured numbers. The configured IBM instance is
> **Open Plan** on 2026-10-30 (600 s/month, 20 s consumed), so this repo
> cannot prove a paid invoice from that instance; attach the paid instance/
> run id or invoice. IBM job `dbha28pq260s73busu70` is DONE/2 s while local
> job `39b5e6b832cd4ae3` recorded cancelled/$0.00; the cancel path now
> queries vendor status and settles measured usage (regression-tested), but
> the historical row is not rewritten. Counts are generated in
> `docs/repo-counts.md`; do not hand-maintain them in prose.
>
> ⚑ State update (2026-11-11): console UX, spatial workbench, and contract
> hardening landed over HEAD `e0fa6b2` (verified locally across static
> checks, unit/Go suites, and `kubona-live` Compose + Playwright; hosted CI
> status remains bound to the pushed commit). Highlights: semantic token
> ladder with `Dark graphite` / `Light paper` inversion, contrast, density,
> and reduced-motion axes (`platform/console/src/styles/tokens.css`,
> `axes.css`, `lib/appearance.ts`, `AppearanceSettings.tsx`), driving
> `scripts/console-token-lint.mjs` down to a `14`-occurrence baseline
> (`platform/contracts/console-token-baseline.json`); Spatial Workbench
> folding across pins (`REPEATABLE_JOB_TYPES`), hybrid orthogonal edges,
> single-select `NodeToolbar` vs multi-select `SelectionBar`, hover/focus-
> gated quick handles, trackpad pan / cursor-centered zoom, minimap toggle,
> Web Worker DAG layout (`proof-dag.worker.ts`), and `PUT/GET /api/workbench/view`
> viewport persistence (`pkg/api/server.go`, `route_policy.go`); unified
> non-blocking `Experiment & Discovery Lab` drawer (`Cmd+E`), direct
> `SpatialCanvas` molecule object view, in-Arena `Hardware QPU` view,
> queued `pendingRefresh` SSE invalidation (`resource-store.ts`), mount-only
> auth/config boot (`page.tsx`), isolated `ElapsedClock` timer ticks, and
> mobile `390×844` drawer ergonomics. Console contracts stand at `144`
> modeled / `14` client-only / `0` unmodeled across `131` OpenAPI paths and
> `123` schemas (`console-contract-inventory.py`, `console-openapi.mjs`),
> and `.github/workflows/console-e2e.yml` uploads Playwright traces on
> failure. Always check `docs/repo-counts.md` (`scripts/repo-counts.py --check`)
> for current counts rather than hand-maintaining numbers in prose.

> ⚑ State update (2026-11-15, `develop` working tree): the Zephium-insights
> program landed the remaining console/agent rails. Current generated counts
> are in `docs/repo-counts.md`: **154** HTTP routes, **41** Go packages,
> **1032** Go test functions, **185** Python test files, **155** console test
> files (**821** cases), **32** Rust tests, **6** MCP servers / **38** tools,
> **160** wiki pages. Console contracts: **173 modeled / 14 client-only /
> 0 unmodeled**, **149** schemas, **151** OpenAPI paths. Gates added: role-named
> Tailwind radius/type scales with a compiled-theme check, zero arbitrary
> colour-var utilities, real-Chromium component tests, a test-renderer ratchet,
> per-route bundle budgets, import boundaries, runtime skills
> (`pkg/skills`, body-free prompt, section-addressed `load_skill`), recorded
> decision evals (`pkg/evals`, `kubonad eval-llm`, Brier/ECE, opt-in
> `KUBONA_REQUIRE_LLM_EVAL` gate), and a zero-tolerance `transition-all` source
> scan. The raw-palette baseline is **0**. Re-verify the full gate on the
> pushed commit before citing “green”.

> ⚑ State update (2026-11-18, performance & memory close, local commits
> `74776c9f`…`8511301f`): the PERF-01…PERF-15 and MEM-01…MEM-22 programs are
> closed. Current generated counts: **156** HTTP route patterns, **48** Go
> packages / **1166** Go test functions, **189** Python test files, **159**
> console test files / **850** cases, **32** Rust tests, **6** MCP servers /
> **38** tools, **168** wiki pages; contracts **191 modeled / 16 client-only /
> 0 unmodeled** across **166** OpenAPI paths / **165** schemas; ledger schema
> **16**. Landed: `Content-Length` + gzip (pooled), bearer-only pprof, process/
> cgroup/bridge/store metrics, one-poll-per-session SSE fan-out, schema-16
> ordering indexes + bounded SQLite pool + WAL-once + retention/vacuum,
> cgroup-budgeted Aer with MPS and `max_memory_mb`, chemistry LRU, configurable
> transpile level, parallel read-only tool calls, Streamable-HTTP MCP compose
> service, global memory budget/fair-share eviction, decay + hybrid recall,
> automatic recall + extractive compaction, dedupe, temporal validity, int8
> vectors, embedding cache, sparse PPR, and `scripts/perf-gate.sh` in CI.
> React Compiler is annotation-only (default `infer` measured +94.4 KiB and was
> reverted); JSON v2 is a recorded no-adoption decision. Code-addressable
> backlog is closed; operator evidence is tracked in `wiki/concepts/risks.md` (the dated
> register was removed from `docs/` on 2026-11-24). Re-verify the gate on the exact
> pushed commit before citing “green”.

> ⚑ State update (2026-11-18, `develop`): the agentic-science program landed
> AG-1…AG-9 in local commits `8defdb3f`…`7f0bb04e`. The platform now has: a
> real end-to-end benchmark (`platform/bench_agentic`, 13 Kubona-domain tasks,
> 11/13 disposable-stack baseline) with a nightly workflow;
> a persisted hypothesis engine with a strict-JSON LLM proposer, Elo tournament,
> measured lexical novelty, and evidence-gated collapse; typed pre-registered
> plans with automatic spec synthesis from campaign facts + a relative
> `spec_patch`; a byte-budgeted research-graph summary with a `since_seq` resume
> cursor; numeric/citation verification that blocks signoff on fabricated
> numbers or dead citations (calibration 12/12 against maintainer labels);
> RO-Crate + W3C PROV-JSON + CRediT export; session stage autonomy
> (suggest/approve/act) with a v1 risk classifier and an operator halt; science
> telemetry at `/api/ops/science` plus Prometheus gauges; and a tenant-scoped
> lab-knowledge registry that gates repeated negative results. Ledger schema is
> **11**; each bump took a verified pre-migration snapshot. Counts are generated
> in `docs/repo-counts.md`; do not hand-maintain them here. Honest limits
> recorded with the program: the runtime LLM path was exercised through a real
> provider failure and, once Strata was reachable, produced 4 model proposals
> merged alongside diagnostics (the proposer timeout/cap are configurable);
> failures always fall back to diagnostics with `llm.error`; the verification calibration labels are maintainer-authored, not
> an independent human study; human minutes are not recorded and stay `null`;
> and the Lean comparator has now run a live kernel proof:
> `ThreeStateSupercritical` was built, exported, and accepted by the Lean kernel
> on 2026-11-18 (`live_kernel_proven`; axioms propext, Quot.sound,
> Classical.choice; 0 `sorryAx`), and the API accepted its signed attestation
> (event 780, proof hash `4762a59c…`). The image builds from the checksummed
> pinned release tarball; a live run needs a standard Linux kernel with working
> landrun (Colima virtiofs, a Linux host, or CI), because Docker Desktop's
> linuxkit kernel cannot run landrun. The 2026-11-18 accuracy investigation
> (git history) fixed a QAOA simulator
> bit-order bug (p=2 0.788 → 0.891) and an Inspector header overlap, and
> separated the TFIM gap into optimizer and depth causes; AG-11…AG-16 carry the
> remaining work. The agentic workflow is now a user-controlled session mode
> (`agentic_enabled`, with an operator `agentic_locked` halt): off pauses loops
> and blocks agent execution while the manual experiment rail stays open.
> Research and the oversight plan (AG-17…AG-24) are recorded in git history;
> AG-18…AG-24 and the oversight
> follow-ups are implemented (global mode chip, approval inbox with reviewer
> edits and durable rejection feedback, notify digest with a console panel,
> one-time per-tool approvals bound to the argument digest, fatigue metrics,
> receipts/undo, tenant default/history/rollback). The risk classifier is a
> persisted v2 taxonomy (bio/chem/radiological/cyber, human-subjects/animal/
> environmental, hardware, budget) and notify-mode executions reach the
> notification inbox. Ledger schema is **15**. Re-verify the full gate on the
> exact pushed commit before citing "green".

> ⚑ State update (2026-11-25, R2 ZNE audit; `96a3ca2f` / `a2640825`): the
> Phase-4B hardware subset consumed the prior **1.4 RU** (Open Plan, `$0`
> settled) and **R2 is not achieved**. H₂ ZNE came in at **2.743 mHa** with a
> **±11.037 mHa** interval against raw **9.999 mHa (±6.803)**; the independent
> difference CI is **±12.965 mHa**, so the improvement is not separated. The
> offline audit found the scale axis, not the fixed asymptote, was the primary
> blocker: odd integer scales used global all-gate folding while other scales
> used local 2Q-only folding, mapping nominal `[1,2,3,4]` to total-gate ratios
> `[1.0,1.2,3.0,1.6]`. More shots cannot fix it (the lack-of-fit floor is
> ±6.96 mHa at 95%). The prototype now uses one barrier-protected all-gate
> local mechanism, records the measured total-gate/calibration-weighted axis,
> refuses a non-increasing or duplicate axis before dispatch, retains
> per-scale/per-term histograms, and reports model spread, `chi2_red`,
> lack-of-fit p, and the raw-minus-ZNE difference CI. G6 fails closed on an
> invalid axis, `chi2_red > 1.5`, model spread beyond the interval, an
> overlapping difference CI, or `|Δ| > 1.6 mHa`. The corrected axis has since
> run on hardware (see the 2026-11-26 update); the old 2.743 mHa result is
> historical, not a valid claim.
> Record: [[hardware-validation-r2-2026-11-25]].

> ⚑ State update (2026-11-26, R2 corrected-axis hardware run): the all-gate axis
> ran on `ibm_kingston` (`[149, 150]`) and `ibm_fez` (`[142, 143]`) (three 5-scale,
> 8192-shot jobs; **3.799795 RU** consumed, **6.200205 RU / 369 s** remain). **R2 is
> still not achieved**: ZNE points were **7.365 mHa (±6.924)**, **0.483 mHa
> (±9.111)**, and **5.595 mHa (±10.028)**; every run failed model adequacy or the
> paired difference CI. **Correction (post-run raw-count audit):** `_fold_local_all`
> tail-slicing jumped `logical_2q` `2 → 4` at `s=1.5` and stayed `4` at `s=2.0`,
> causing a `+5.8–7.0 mHa` kink; raw `⟨IZ⟩`/`⟨ZI⟩` were `+0.93..+0.96` (`−0.38 Ha`
> was weighted `c_IZ⟨IZ⟩`); the `F1`/`F2` `5.112 mHa` ZNE spread (`0.74σ`) was
> shot-noise-consistent and 8192-shot scale-1 baselines agreed to `0.665 mHa`
> (`0.20σ`); and `baseline_energy` already included diagonal TREX (`~11 mHa` below
> unmitigated raw). `_fold_local_all` now uses stratified proportional 1Q/2Q folding
> with a duplicate-2Q/divergence guard and dual raw/TREX baselines. **No further ZNE
> shots**; the Phase-6 same-batch **QWC + live 4×4 readout + `Z2` symmetry + ODR CDR**
> pipeline ran four times on `ibm_fez` (`[142, 143]`; **`0.384519 RU / 19 s` remain**):
> baseline (`44806e0f`, `83 s / 1.375 RU`) C1 (`dc42qqanj2vs73dj9vv0`) passed **40/40**
> (`−0.195 ± 5.981 mHa`, `χ²_red=1.147`, `6.4σ`) and C2 (`dc42sleq4uuc73a7vo1g`) passed
> 38/40 (`−5.554 ± 5.660 mHa`, `χ²_red=0.426`, `7.9σ`); c-optimal + statevector Neyman
> (`61a56d8e`, `92 s / 1.533 RU`, halving `fit_se` to `1.23–1.41 mHa`) C3
> (`dc43a05hdvas73bott6g`) passed **40/40** (`−1.182 ± 3.381 mHa`, `χ²_red=1.232`,
> `12.1σ`) and C4 (`dc43bi6q4uuc73a80r50`) passed 38/40 (`−1.793 ± 3.086 mHa`,
> `χ²_red=0.828`, `12.8σ`, `C4−C3 = −0.610 mHa` / `0.26σ`, C3+C4 pooled
> `|Δ| = 1.515 ± 2.280 mHa`, 4-run pooled `−1.869 ± 1.994 mHa`, `Cochran Q = 2.09`).
> Model adequacy (`4/4`) and raw separation (`6.4–12.8σ`) are solved and reproduced,
> while strict consecutive single-job `≤ 1.6 mHa` reproduction remains `0.193 mHa` open
> (see [[hardware-validation-r2-2026-11-25]]). Following the 2026-11-26 forensic
> bitstring autopsy (`99.6%` of post-`Z2` bias traced to the dead Layer 1 of `layers=2`
> HEA + `opt_level=2` idle-slot leakage + `+64%` depth bloat from `lock_cdr_native_slots`),
> Kubona landed the full Frontier QEM upgrade (`$0.00` QPU spend): 1-CZ Givens H₂ +
> `ParityMapper`/`Z2Symmetries` tapering + LUCJ, Compile-Once ISA Virtual-`RZ` CDR
> (100% 4-way parity, zero bloat, CPTP contractive slope, per-group CDR, `vnCDR`),
> general `N`-qubit Transversal Virtual Distillation (`VD`) + `M3`, Echo Verification
> (`EV`) + `M3`, Matrix-Free `M3` + `CVaR` QAOA, IBM Runtime `NoiseLearnerV3` SPL
> `PEA`/`PEC` (Job Mode), `SQD` (S-CORE), `QSE`, McWeeny 1-RDM & 2-RDM purification,
> universal QWC across all hardware paths, and the Pre-Dispatch Statistical Power Gate
> & Autonomous Advisor (`mitigation="AUTO"`). Offline 20-seed realistic Heron non-unital
> stress passed 18/20 (90%) with Givens 1-CZ + ISA-RZ CDR (`mean |Δ| = 0.818 mHa` vs
> `14.294 mHa` raw) and `VD + M3` suppressed deep 13-CX error 11.6× (`+38.6 → +3.33 mHa`).

> ⚑ State update (2026-11-28, autonomous QEC/lab rail + live hardening): the M1–M4
> lab infrastructure and Q1–Q5 console surfaces are landed on ledger schema **22**.
> **M1** authoritative `qec_runs` with deterministic `experiment_key`, staged
> `have_we_tried`, append-only notebook, CAS search checkpoints, content-addressed
> artifacts/`RunManifest`, read-only `kubonad replay`, and air-gapped JSONL spool
> anchoring. **M2** BPE-calibrated token estimation, per-model context windows,
> cache-safe prompt assembly, verbatim `CONSTRAINTS`, three-stage compaction with
> ledger-validated checkpoints, and a 10-checkpoint restart drill. **M3** bitemporal
> `lab_claims`/`lab_disputes` with write-time contradiction classification,
> status-filtered retrieval, and feedback-gated Hindsight lesson
> promotion/retirement. **M4** durable leased `lab_tasks`, typed Blackboard
> envelopes, blinded coordinator cycles, Scribe digest, and W3C `traceparent`
> propagation. Console: **Blackboard Lab**, **QEC Discovery Studio**, **Lab Claims
> Studio**, typed **Research Pipeline** graph, lab-admin WebCrypto manuscript
> signoff, immutable signed manuscripts with editable drafts, and a copilot
> settled-jobs context summary. The 2026-11-27 live sweep closed 18 W1–W4 findings.
> Current generated counts: **179** HTTP route patterns, **208** OpenAPI paths
> (**245** operations), **48** Go packages / **1237** Go test functions, **212**
> Python test files, **168** console test files / **900** cases, **34** Rust tests,
> **7** MCP servers / **54** tools, **171** wiki pages. QEM: ZNE remains invalid;
> four CDR runs solved model adequacy and raw separation, `C1`/`C3` passed 40/40,
> strict single-job `≤ 1.6 mHa` reproduction is 0.193 mHa open, and
> **0.384519 RU / 19 s remain** (no further QPU spend this period). Full records:
> [[autonomous-qec-discovery-and-lab-infrastructure]],
> [[hardware-validation-r2-2026-11-25]], `docs/lab-and-qec-discovery.md`.

> ⚑ State update (2026-12-14, `151f6710`): IBM Quantum Heron Hardware Readiness
> (`IBM-01`–`IBM-20`; `41fa6a00`..`151f6710`) and the post-fix browser audit
> (`5e53a3c5`) are landed on ledger schema **32** with hosted push CI green on both
> `develop` and `main` (`ci.yml` `49394024318`/`49394032632`; `console-e2e.yml`
> `49394024341`/`49394032550`). Highlights (`$0.00` live QPU spend): register-agnostic
> `SamplerV2` count extraction (`_extract_pub_counts` + `join_data()`), active-instance
> PAYG `$1.60/s` vs Open `$0/s` billing, `submit_batch` `max_execution_time` +
> `service.usage()` `IBM_QUOTA_EXCEEDED` pre-spend guard, paid-only Session guard, SPL
> `PEC_OVERHEAD_EXCEEDED` usage preservation, non-blocking deferred hardware polling,
> in-memory calibration hot-reload (`UpdateContractDevice`), zero-spend
> `GET /api/quantum/ibm/status` and `POST /api/experiments/hardware/preflight`, governed
> `qec_hardware` with Wilson CI, unlocked `N2`/custom/full-space VQE and PES/Spin/QAOA
> Frontier QEM, `run_allowance_id` parity, multi-tier IBM QPU rate cards, OpenBao
> brokered credential posture, Console Hardware QPU cockpit upgrades, 18 refreshed
> Linux mobile visual baselines, and the 6-test 156-qubit `FakeMarrakesh` E2E CI suite.
> Live zero-spend `/api/quantum/ibm/status` probe on `kubona-prod` verified `plan: open`,
> `15 s / 0.327 RU` remaining, and operational `ibm_fez`, `ibm_marrakesh`, `ibm_kingston`.
> README (`aeac0c91`) states Kubona's early-stage (`v0`) foundation posture alongside
> its universal long-term goal (any quantum problem, every hardware modality). Always
> read generated counts from `docs/repo-counts.md`. Full records:
> [[ibm-heron-hardware-readiness-2026-12-14]], `docs/ibm-hardware-readiness.md`.

## Three layers

- `dev-docs/` — local working copies of source documents. **Never committed to git, never pushed —
  ever** (see `.gitignore`; enforced by a local `.git/hooks/pre-commit` guard that refuses any staged
  `dev-docs/` or `.obsidian/` path). Only `raw/` is ingested and versioned. Treat every `dev-docs/…`
  path as unresolvable for anyone reading the public repo — cite the live URL instead.
- `raw/` — immutable source documents. **Read-only. Never edit.** You ingest from here.
- `wiki/` — LLM-owned markdown. You create, update, and cross-link everything here.
- `AGENTS.md` — this file. The operating rules. Co-evolve it with the human.

## Directory conventions

- `wiki/entities/` — named things: platforms, providers, tools, orgs, people.
- `wiki/concepts/` — mechanisms, ideas, and recurring patterns.
- `wiki/sources/` — one summary page per ingested source (linked as an entity).
- `wiki/overview.md` — the synthesis: "what Kubona is and where the design stands."
- `wiki/questions.md` — **the work-list**: ranked open questions and design forks. Every
  `status: open-question` page must have a row here. This is where a session starts.
- `wiki/roadmap.md` — phases read as **acceptance criteria**, mirrored to sources; a gate
  proven only by a prototype test is marked as such, not as a milestone.
- `wiki/index.md` — catalog of every page + the layer map + the status legend.
- `wiki/log.md` — append-only chronological record with parseable entries:
  `## [YYYY-MM-DD] ingest | <title>` (also `question |`, `verification |`, `decision |`,
  `cleanup |`)

## Page conventions

- YAML frontmatter on every page: `type`, `tags`, `date`, `updated`, `status`, `sources`.
- `status` describes **how decided** something is — never how finished. Controlled
  vocabulary (full definitions in `wiki/index.md` §Status legend):
  `settled` · `adopted` · `open-question` · `candidate` · `tracked` · `reference` ·
  `source` · `living`. Do not invent new values; if a page seems to need one, that is a
  sign the taxonomy is wrong — raise it here instead.
- `sources` lists **canonical source-page basenames only**
  (`source-architecture-paper`, `source-gap-analysis-plan`, `source-cloudflare-economy`,
  `source-frontier-repo-audit-2026`). Inline prose citations use the same keys, e.g.
  `(source-architecture-paper)`. `(repo-audit-2026)` is the accepted short form of
  `source-frontier-repo-audit-2026` and marks a weaker evidence class.
- **Exemptions:** `type: source` pages do not list `sources` (they *are* sources) — they carry
  `raw:` (the immutable document path they summarise) or `origin:` (why no `raw/` document
  exists). `index.md` and `log.md` are meta and carry no `sources`.
- Use `[[wikilinks]]` for cross-references (Obsidian-compatible). Link to the page
  basename, e.g. `[[qiskit]]` resolves to `entities/qiskit.md`.
- Keep pages concise, precise, and factual. Every claim must trace to a source.
- **Separate the two registers.** A sentence about what the *design* says and a sentence
  about what the *prototype* does must be distinguishable without reading twice. Prefer
  "the plan specifies X" / "the prototype demonstrates X, on a simulator" over a bare
  "X is implemented".
- **Cite repositories by live URL, never by clone path.** Write `owner/repo`
  (→ `https://github.com/owner/repo`) plus the HEAD date/SHA and a `path:line` anchor.
  `dev-docs/` clones (including `dev-docs/submodules/`, which are read mirrors of live GitHub URLs)
  are scratch, gitignored and deleted when development ends — so a `dev-docs/…` path can never be
  the durable evidence for a claim.
- When re-verification contradicts an earlier claim on a page, keep the superseded claim visible in a
  `> ⚑ Correction:` block rather than silently deleting it, and link the source that settled it.
- On contradiction between sources: keep both claims, flag with a
  `> ⚑ Conflict:` warning block, and link both sources. Never silently pick one.
- Update `overview.md` whenever an ingest changes the overall picture.

## Workflows

### Ingest
1. Move the new document into `raw/` verbatim (never altered).
2. Read it fully.
3. Write a `wiki/sources/` summary page.
4. Create/update the entity + concept pages it touches (typically 10–15 pages). Assign each
   a `status` from the controlled vocabulary and place it on the `index.md` layer map.
5. **Update `questions.md`** — every insight narrows some question and opens others. An
   ingest that changes no question and closes none was probably not worth ingesting.
6. Refresh `overview.md` and, if the plan changed, `roadmap.md`.
7. Update `index.md`.
8. Append to `log.md`: `## [YYYY-MM-DD] ingest | <title>`.

### Question closed
1. Write the answer on the concept page it belongs to (not in `questions.md`).
2. Flip that page's `status` → `adopted`, or `settled` if it is now a constraint others obey.
3. Move the row in `questions.md` to `## Closed` with date + one-line answer + link.
4. Append `## [YYYY-MM-DD] question | Q-NN — <one line>` to `log.md`.

### Query
- Answer questions against wiki pages, citing sources. When the answer is a durable
  artifact (a comparison, an analysis, a connection), file it as a new page and index it
  so explorations compound instead of disappearing into chat history.

### Lint (periodic)
- Check for: contradictions between pages, stale claims superseded by newer sources,
  orphan pages with no inbound links, important concepts lacking a page, missing
  cross-references, and data gaps that a web search could fill. Report findings as a
  list; fix low-risk items directly.
- **Register drift:** any page that describes prototype code in design language ("X is
  implemented", "we have X") without saying it is the prototype. This is the failure mode
  most likely to make the blueprint lie.
- **Machine-verifiable checks:** `python3 scripts/wiki-lint.py --strict` (repo root). Covers
  frontmatter fields, `status` inside the controlled vocabulary, canonical `sources` keys,
  dangling wikilinks, pages absent from `index.md`/`questions.md`, `type: source` pages
  missing `raw:`/`origin:`, and `path:line` anchors that resolve into `dev-docs/` scratch
  instead of a live URL. Clean (exit 0) as of 2026-09-27; checks were negative-tested against
  a deliberately broken page. **Wired into CI on 2026-09-27** as a *Wiki structural lint* step in
  `ci.yml`'s `python-tests` job. Honest history: the pipeline was green 2026-09-29..2026-10-17,
  then red at `da800ea` (Python catalog, console lint, Docker boot, and two thesis-scale slices);
  branch protection was off. The 2026-10-26 Round-2 pass repaired the code-level causes and moved
  the thesis-scale slices to nightly. **Do not claim "green since 2026-09-29"** — claim green only
  after a full protected run, and name the run id. The lint is text-only over `wiki/**`.

## Production bar (settled 2026-10-12)

Kubona is built for production, not demo. Simplification now means redo
later, which is not productive — so every implementation is held to this
bar before it lands. "Works" is necessary and insufficient.

- **Real logic or fail-closed refusal.** No invented `success:true`, no
  arithmetic standing in for measurement, no verification without a
  measured result. Thresholds are v1 heuristics and say so.
- **No scope-dodging.** A fix that leaves the same fiction class alive in
  an adjacent branch is incomplete (the notebooks template success path
  kept claiming an un-run VQE while its fallback branch was fixed — the
  line audit caught it). Fix the class, not the instance.
- **Threat analysis over consistency.** Every auth/gating change carries a
  threat argument: what breaks, for whom, reader-vs-writer
  classification. "Consistency" is never the argument (gating a pure
  read-only check broke the console display flow for zero gain — reverted
  in the audit). Reads stay public behind limiters; writes get edge auth.
- **No weakened tests.** A test updated for new behavior must assert the
  corrected behavior with equal or greater strength. Red going green by
  asserting less is falsification, not verification.
- **Drift-proof shared values.** Any literal a second file depends on
  (match/strip string pairs, weight sets, source labels) lives in one
  shared const — never two copies that can rot apart.
- **One Python resolution.** `platform/uv.lock` is the only resolved
  dependency set for local runs, CI, and the bridge image. Change
  `platform/pyproject.toml`, run `uv lock`, and commit both; the CI
  `uv-lock` job fails when the two drift apart.
- **Line audit before landing.** Re-read the full diff line by line before
  every slice lands: check edge cases, error paths, float-bit and
  ordering subtleties, and every caller that could break. Then prove it
  live in both directions wherever behavior branches, and record
  reversals in the wiki so nobody re-applies them.

## Current state (2026-11-14)

**Purpose:** the wiki is Kubona's **blueprint** — insight gathered so the platform can be
shaped before it is implemented. Implementation is held strictly to the 2026-10-12 Production
Bar (real logic or fail-closed refusal, no theater, line audit before landing).

**Contents:** 18 source pages (see `wiki/log.md`), **202** pages (`wiki-lint.py --strict`
clean) — overview/roadmap/questions/index/log, 49 entities, 130 concepts (Sections A–G
settled; Sections H/I answered **Q-69…Q-92** for the literature and ML self-reliance
programs). Historical audit baseline: the 2026-10-26 Round-2 audit
read all 831 in-scope source files across Go core, Rust crates, Python runtime, Bridge,
Console, Contracts, Docker, and CI and found ten P0 blockers; the 2026-10-28 Round-3
re-audit plus Phase-0/1/2 and deeds programs closed those blockers with evidence (tracked in
[[production-readiness-audit-2026-10-26]]). Subsequent `2026-11-10`..`2026-11-11` platform work
added `GET/PUT /api/workbench/view`, campaign-scoped replan filtering (`pkg/agents/replan.go`),
the warm-graphite/light-paper semantic design-token axes, spatial workbench folding and Web
Worker DAG layout, non-blocking Experiment Lab drawer (`Cmd+E`), SSE `pendingRefresh`
queuing, and expanded Console E2E runtime/a11y/mobile gates. Treat `docs/repo-counts.md` as
the authoritative count snapshot and re-verify the gate on the exact commit before citing
status. Prior "production polish" claims remain superseded.

**Domain:** an open-source, MCP-native quantum-computing **and AI-enhanced science-discovery
platform** for autonomous AI agents. The fourth source, [[source-frontier-repo-audit-2026]],
audited 25 repositories (remote · HEAD · licence · `path:line`) and produced the two
cross-cutting policies now wired through the wiki:
[[integration-topology-and-licence-discipline]] (submodule / sidecar / blueprint / reference —
"submodule" is a shipping decision, not a compliment) and [[quantum-advantage-realism]]
(record the backend that ran, always compute a classical anchor, never claim advantage).

**Where the next layers should go:** [[questions]] sections A–B. The method/epistemics layer
(claim vocabulary, credibility, the loop model, meta-loop bounds) is the most differentiating
and the least grounded, and Q-01 — what the prototype is *for* — gates how every other
question may be answered.

**Hygiene (tracked in [[risks]]):** the `ghp_…` PAT in a scratch clone is verified dead (401);
`credential.helper=store` was dropped globally (macOS keychain / `gh auth git-credential` only);
historical `dev-docs/` and `.obsidian/` residue was completely excised via `git filter-repo` on 2026-10-26 (Q-27 closed). Citation provenance (URL + SHA + line) must stay honest. The audited own-repos
(`chickensoup`, `milimoquantum`, `Milimo-QDD`) are **insight material, not supply** — unfinished
personal WIP mined for method; there is no licence task, only a release-time check if a derived
artefact ever ships inside the Apache-2.0 core. Prototype note: the hosted `ci.yml` push pipeline had **never**
passed (all 17 recorded runs failed) while `scripts/ci.sh` was green locally — fixed 2026-09-29,
first green in the pipeline's history, by collapsing the duplicated gate rule into one function
(`release_gate()`) that both CI paths call; that fix is also what unblocked the wiki lint there.
The same investigation found CI triggering only on `main`, which this repo advances by
fast-forwarding develop onto it — so no commit was ever gated as it landed, and `develop` +
`workflow_dispatch` were added as triggers. See [[implementation-gaps]].

> ⚑ State update (2026-11-29, Preview Gallery): the audit's M0–M4 plan landed.
> The gallery is a read-only receipt catalog (measured claim + signed receipt,
> per-job rows incl. six QEC kinds, authoritative `qec_runs`, recorded OpenQASM,
> comparator receipts) with a spend card that routes to the Action Gate instead
> of signing. Views are URL-addressable (`?widget=`) with `aria-pressed`, the
> mobile header is 238 px at 390×844, and Q-62…Q-68 are answered. Counts:
> **168** console test files / **900** cases; E2E 17/17; axe 0. Residuals:
> shadow/manifold stay honest empty states (Q-65); manual Quantum Dispatch keeps
> its explicit signer (Q-68). Re-verify the gate on the pushed commit.

> ⚑ State update (2026-11-29, literature map & availability): Lacuna is adopted as
> a **sidecar** map, not nested MCP. Track A adds a Kubona `literature` MCP
> server/bridge client over Lacuna's public API (cache, air-gap refusal, source
> receipts, domain filtering). Track B starts an in-house Alien sampler on
> Kubona's measured data (846 jobs, 23 types, 111 hypotheses, 91 QEC runs).
> Live Lacuna probes found **318 quantum directions**, 2,961 QEC papers, quantum
> concepts and proposals — the ML-only framing was wrong and is corrected in
> [[lacuna-quantum-coverage-2026-11-29]]. Plan/decisions:
> [[lacuna-alien-space-integration-audit-2026-11-29]]; counts 188 pages / 15
> sources / Q-69…Q-92 answered. Re-verify the gate on the pushed commit.

> ⚑ State update (2026-11-29, ML/AI self-reliance): the audit found the
> inference plumbing exists but the learning layer does not — 0/9 LLM roles
> local in the deployment, lexical embeddings by default, no training/dataset/
> registry/eval rail, GQE an n-gram stand-in, no torch/sklearn. Host probe:
> M3 Max/128 GB, Ollama (Qwen3.6 23B, Granite 3B, Llama 3.2 3B, nomic-embed-v2),
> MLX; local 3B answer 9.2 s, 768-d embeddings. Plan R0–R7 (R0 policy/data →
> R1 local default ∥ R2 dataset/eval/registry → R3 tabular → R4 embeddings →
> R5 adapters → R6 RLVR → R7 lifecycle); Q-83…Q-92 answered. See
> [[kubona-ml-self-reliance-audit-2026-11-29]] and
> [[local-ai-self-reliance]].

> ⚑ State update (2026-11-29, R1a local inference + OpenCode Lacuna MCP): the
> inference half of R1 is live. `pkg/llm/config.go` now picks the default local
> engine by platform when `KUBONA_LLM_PROVIDER` is unset — **oMLX/MLX on
> macOS**, **Ollama/llama.cpp on Windows/Linux**, Strata fallback when the
> preferred engine has no model; explicit provider wins. `OMLX_BASE_URL` /
> `OLLAMA_BASE_URL` / `LMSTUDIO_BASE_URL` are overridable, and compose points
> them at `host.docker.internal` (Docker Desktop) or `host-gateway` (Linux).
> The live deployment runs **oMLX
> `Inkling-2-Mini-MLX-8bit`** (1M context, host `:8787`): **9/9 roles local**,
> `/api/llm/test` `success:true`, `0 USD`, 2.3 s, 41.49 tok/s. oQ4e
> (43.89 tok/s) and Ternary-Bonsai (27B, 15.9 tok/s) are measured fallbacks. Unit tests cover macOS/Windows/Linux/fallback and the
> base-URL overrides. Neural embeddings (R1b), training/eval/registry, and the
> offline smoke remain open. The repo now carries `opencode.json` with the
> **`lacuna-research` remote MCP** (`https://lacuna.tiptreesystems.com/api/mcp`,
> OAuth off) so planning/implementation sessions can query the map directly;
> `opencode mcp list` reports it connected. See
> [[kubona-ml-self-reliance-audit-2026-11-29]].

> ⚑ State update (2026-11-29, Lacuna platform research audit): the full platform
> was crossed against 58 live Lacuna searches (46 directions, 12 hypotheses).
> The audit opened **PRA-01…PRA-24** and closed **Q-93…Q-100**. Kubona's strength
> is measured execution + governance; the missing layer is scientific inference:
> conformal intervals, blind judge calibration, adaptive shot allocation,
> wired Bayesian/active experiment selection, causal experiment graphs, negative-result
> atoms, role capability routing, process/test-time evaluation, artifact
> reproduction, dynamic benchmarks, QEC decoder/latency + end-to-end resource
> estimation, and an anchored MLIP/GNN screening worker. Phase A (2–4 weeks) is
> the evidence-validity slice. Full report:
> [[kubona-platform-research-audit-2026-11-29]]. Live model remains
> `Inkling-2-Mini-MLX-8bit` (1M context, 9/9 roles, 41.49 tok/s, $0).

> ⚑ State update (2026-11-29, PRA execution): the platform-research plan is
> implemented as working primitives. Go `pkg/research` (19 operations) is served
> by `GET /api/research/capabilities` and `POST /api/research/run`; Python
> `kubona.research` (5 numerical operations) has a CLI. Coverage: conformal
> intervals, judge calibration, adaptive precision, GP-EI selection,
> role-capability routing, process/best-of-N, context placement, negative-result
> registry, causal DAG, hypothesis gate, debate budget, tiered memory, artifact
> verification, dynamic benchmarks, QEC decoder lab, end-to-end resource
> estimate, routing overhead, barren-plateau diagnostics, mitigation selection,
> MLIP screening, calibration twin, symbolic regression, federated claim check,
> and the Lacuna client. Tests: `pkg/research`, `pkg/api`,
> `tests/test_research_worker.py`. Later the same day the production wiring
> landed; see the next update.

> ⚑ State update (2026-11-29, PRA production wiring + live scenario): the plan
> is now wired through the product, not just the library. Added live eval-card
> role routing (`POST /api/llm/route`), failed-job negative atoms, a native Go
> Lacuna sidecar (`POST /api/research/lacuna`, air-gap refusal), persisted
> Hindsight tiers + `/api/memory/consolidate`, persistent twin state with drift,
> and a sandboxed Docker reproduction executor behind
> `KUBONA_RESEARCH_REPRO_ENABLE=1`. Rebuilt the local `kubonad` image and ran
> `scripts/research_e2e.py` against it: **54/54 checks pass**, including all 24
> PRA operations, persistent causal/federated stores, six Python worker
> commands (incl. GNN-MLIP and containerized reproduction), session→retain→tier
> consolidation, twin save/get, negative add/list, Lacuna CLI+API, artifact
> verification + real container execution, and live local inference at $0. The
> live Playwright research suite passes; full Playwright is 37/37 with zero
> skips. PRA-04 shadow promotion, PRA-15 eval-runner wiring, and the read-only
> Research Evidence console surface are now closed.

> ⚑ State update (2026-11-29, hybrid inference): the operator opted into cloud
> reasoning. NVIDIA `nemotron-3.5-super-vl-120b-a12b` is the primary for all
> nine roles when `KUBONA_LLM_CLOUD=1`, with oMLX `Inkling-2-Mini-MLX-8bit`
> as a per-role local fallback; the local-only profile remains the air-gap
> mode. Local Ollama `nomic-embed-text-v2-moe` serves **768-d** embeddings via
> `KUBONA_EMBEDDING_URL`; lexical fallback remains. Hybrid live suite passes
> **54/54** checks (real job, LLM hypotheses, tool-cited chat, LLM tribunal, shadow backtest,
> cloud primary + $0 local fallback); cloud-backed Playwright research suite
> passes.

> ⚑ State update (2026-11-29, full pipeline + `/goal` fix): the no-skip
> pipeline `scripts/kubona_pipeline_e2e.py` passes **26/26** (session → measured
> H2 VQE → campaign → LLM hypotheses → shortlist → plan → approval → execution
> → claim evidence/review → provenance → research graph → experiment export →
> RO-Crate → manuscript build/verify/review/signoff/deposit/PDF). Hybrid
> inference is live (NVIDIA primary + oMLX fallback; local 768-d embeddings);
> research scenario **54/54**, full pipeline **26/26**, full Playwright **38/38 with zero skips** (`KUBONA_PERF=1`).
> The goal plugin now runs tool-only (`registerCommand:false`) so the Markdown
> `~/.config/opencode/commands/goal.md` is the real `/goal` prompt, with a
> `goal_set` bootstrap for auto-continue.

> ⚑ State update (2026-11-29, red-team audit): full-tree audit opened
> **RT-01…RT-12** and closed **Q-102**. Fixed: `/goal` command shadowing
> (plugin tool-only + Markdown command), caller-controlled negative-registry
> path, reproduction output/cap verification, nondeterministic causal order,
> non-finite twin metrics, and uncovered research dispatch/persistence branches.
> Coverage of the new kernel rose 62%→**78.6%**; dead code removed, the Research
> Evidence panel is live, and Phase D is closed: the three optional-SDK tests
> pass after `uv sync --all-extras`. Evidence:
> [[red-team-audit-2026-11-29]]. No push.

> ⚑ State update (2026-11-29, autonomous scientific mission mode): the autonomy
> audit found bounded rails but no mission controller. Live probes: mission
> routes **404**, autonomy/agentic routes 200, formal verification is
> **attestation-only**, autoresearch is harness-bound. Report **AS-01…AS-20** and
> plan **M0–M5** define the durable mission object, controller loop, experiment/
> QEC/math/advantage adapters, signed report, console, and long-horizon eval.
> Math proof requires a kernel-checked proof; quantum advantage requires a
> classical anchor + boundary benchmark or returns `blocked`. No mission code
> landed in this pass. See
> [[autonomous-scientific-mission-mode-2026-11-29]].

> ⚑ State update (2026-11-29, autonomy frontier hardening): Lacuna + 2026 web
> research (REE, SCI-AGENT-EXAM, Autonomous Science Bench, AIRS-Bench,
> NatureBench, AstaBench, Into the Unknown, AI Scientist, Co-Scientist,
> AlphaProof Nexus, h1, IBM verifiable advantage, A-Lab, long-horizon safety)
> hardened the mission plan to **M0–M7**. Added integrity gates, dual
> discovery/learning gates, formalization audits, classical challengers,
> novelty-class/verification-budget fields, oversight-capacity metrics, and
> external benchmark enablement. Q-111…Q-118 answered. Evidence:
> [[source-autonomous-science-frontier-2026]] and
> [[autonomous-scientific-mission-mode-2026-11-29]]. No mission code landed; no push.

> ⚑ State update (2026-11-29, mission runner implementation): added
> `platform/kubona/mission` + `kubona mission` CLI. Durable contract/store/lease,
> bounded controller (budget/time/step/no-progress), experiment adapter through
> the real LLM-hypothesis → tournament → plan → act-risk-gate → job → claim rail,
> fail-closed math/advantage adapters, and Ed25519-signed reports. Live
> experiment mission completed with a signed report; math/advantage missions
> block with exact missing capabilities. Red-team fixes: mission-ID path guard,
> no plan auto-approval (act gate governs), no `shell=True`, atomic lease.
> Full red-team matrix: Python **1,482 passed / 0 skips**, Playwright **38/38**,
> full Go green. Remaining: Mission Control console/API, availability portfolio,
> oversight capacity, external benchmark gate, real proof/advantage adapters. No push.

> ⚑ State update (2026-11-29, mission honest limits): deep dive **HL-01…HL-21**
> separates external capabilities (Lean proof synthesis, quantum advantage) from
> buildable Kubona work (server mission API/console, availability portfolio,
> oversight capacity, external benchmark adapter). Plan **M8–M14**. Evidence:
> [[mission-mode-honest-limits-2026-11-29]]. No push.

> ⚑ State update (2026-11-29, M8–M14 execution): added host/CI Lean service + proof loop + formalization auditor, proof benchmark, advantage instance registry/classical challenger/certificate, server-owned mission API + Mission Control tab, availability portfolio, oversight-capacity measurement, and external benchmark gate CLI. Live: mission state fetched through server API, console tab passes Playwright, benchmark gate passes with versioned tasks; Lean/advantage remain fail-closed without external verifier/challenger. No push.

> ⚑ State update (2026-11-29, external dependencies): verified Lean 4 is the
> `openai/math` submodule (Apache-2.0) + `lean-toolchain`/`kubona-lean:4.34.1`
> image, **not** a Lean compiler submodule; submodule is stale (Oct 6 vs
> upstream Nov 25). Live IBM usage: **581/600 s, 19 s / 0.384519 RU remain**.
> ASB canonical repo is **Open-SSI/autonomous-science-bench** (Apache-2.0,
> `357dbed`) with replay/twin/live lab backends. Plan D1–D6: sync math corpus,
> keep 4.34.1, next-cycle/paid QPU gate, ASB submodule + sidecar, MIT/Apache
> sidecars only, licence-tagged benchmark data. Evidence:
> [[external-dependencies-audit-2026-11-29]]. No push.

> ⚑ State update (2026-11-29, Lean 4.36 audit): 4.36.0 (2026-11-16) is the
> latest stable release and the migration target (4.37.0-rc1 is an RC). It
> replaces the archived comparator with in-core `lake comparator`/`lake check`
> and bundles five independent kernels plus `lean-beam-mcp`; source-mode
> sandbox is now `bwrap`. Implemented: opt-in `kubona-lean:4.36.0` image;
> 4.36/Mathlib `fc4f59e` overlay; comparator/check + two-stage export replay;
> optional Lean Beam MCP; env-selectable rollback; release-sync drift check.
> Verified: valid proof accepted by all five kernels; `sorryAx`/mismatched
> statements rejected; export replay passed in a hardened container; full
> 405-statement corpus **405 pass / 0 exclusions** with 18 patches. An OAI
> 4.36 dependency overlay (Mathlib `fc4f59e` + core pins; 30 math pins
> unchanged) reached 18,303 jobs and built the OAI source; `Messages` fixed,
> `RadialMoments` remains. A 100-file self-contained sample passed 93/100. The
> full `lake build OAI` attempt reached 171,722 jobs with 8,440 failures,
> dominated by missing Mathlib `.olean.server`/`.ir` artifacts (4,770) plus
> source-level 4.36 `Set`/API changes.
> Source-mode bwrap is verified on a real Linux userns host (Colima Ubuntu
> 24.04.4, kernel 6.8.0, bwrap 0.9.0): non-root `lake comparator --paranoid`
> accepted under all five kernels.
> `openai/math` still pins 4.34.1 and the `OAI.*` solution build is not run, so
> **4.34.1 remains the default**. Full Python **1,519 passed / 0 skips**; Go
> green; Playwright **39/39**. Plan L1–L8 + rollback/acceptance in
> [[lean-4-36-migration-audit-2026-11-29]] and
> `docs/lean-4.36-migration-runbook-2026-11-29.md`; the earlier **D2** is
> superseded by L1–L8. No default switch; no push.

> ⚑ State update (2026-11-30, framework/SDK currency): the application Python
> rail is on **Qiskit 2.6.2** (latest); the only `qiskit==1.3.3` pin was the
> frozen `kubona-quantum-runner:1.1.0` autoresearch sandbox. The runner is now
> **1.2.0** (Qiskit 2.6.2, Aer 0.18.4, Runtime 0.52.1, numpy 2.4.6, scipy
> 1.15.3, matplotlib 3.11.2) and the harness + live loop were revalidated.
> Main Python patch pins and `uv.lock` were refreshed (Aer 0.18.4, numpy
> 2.5.5/3.12+, pydantic 2.14.4, PyYAML 6.0.4, uvicorn 0.55, grpcio 1.86,
> httpx 0.29, pyscf 2.15.1, rdkit 2026.9.3, pulser 1.10.1, langgraph 1.2.24);
> quimb stays 1.10.0 because PennyLane 0.45.1 pins `autoray==0.8.4`. Node is
> **24 LTS** with Vitest 5.1.2 / axe 4.14.1 / lucide 1.84 / elkjs 0.12.2; Go
> x/crypto is 0.59.0; Rust is edition 2024; Python base is 3.11.18, Debian is
> 13 trixie, and uv is 0.13.10 in the image, pyproject, and CI. Verification:
> pipeline **26/26**, Python fast lane **1,212 passed / 41 skipped**, console
> **320 unit / 54 Playwright**, full Go and Rust suites green, kubonad trixie
> healthy. Measured blockers (not forced): TypeScript 7 (`typescript-eslint`
> parser < 6.1), ESLint 10 (`eslint-config-next` runtime), pnpm 12
> (`libatomic.so.1` in the slim Node image + lock major), Python 3.15 (wheel
> set), quimb 1.16 (`autoray`), and the Qiskit HumanEval corpus is not wired to
> the codeexec runner (its evidence is 1.1.0). Report
> [[framework-sdk-audit-2026-11-30]]; plan U1–U16
> [[framework-sdk-modernisation-plan-2026-11-30]]. No QPU spend; push follows
> the docs/wiki/README close-out.

> ⚑ State update (2026-12-01, agent-skill surface audit): every instruction
> surface an AI agent sees was checked against the implemented rails. The MCP
> `run_experiment` allowlist now equals the Go experiment switch including the
> six QEC kinds, pinned by a drift test that parses `experimentJobType`; the
> `/mcp` wire now serves each server's reviewed catalog description instead of
> the first docstring line (verified equal for all 54 tools). `/llms.txt` and
> the A2A agent card list `/api/capabilities`, the research-evidence kernel
> (`/api/research/capabilities|run|lacuna`), `/api/skills`, the QEC/lab rails,
> and `/api/sessions/{sessionId}/missions`. The six external skills cover the
> research kernel (PRA-01…PRA-24), QEC/lab, missions, and literature; stale
> counts (49 tools, 188 paths) were corrected to 54 tools / 208 OpenAPI paths.
> `skill-lint.py --strict` green; MCP Python suites 25 passed; `go test
> ./pkg/api ./pkg/skills` green; live QEC job
> `c539a4f3-f734-4f85-b6e5-8b5a4aa19b27` ran through the MCP tool. Remaining:
> research/QEC/mission/literature are HTTP-only (documented) and there is no
> QEC copilot seed. `opencode.json` registers `./skills`, so repository
> sessions now discover all six `kubona-*` skills (verified via `/api/skill`),
> while it still lists only the Lacuna MCP (the local Kubona MCP needs
> `KUBONA_API_TOKEN` in the host environment; `kubona.run mcp-config` is the
> supported path). No QPU spend.

> ⚑ State update (2026-12-03, Workbench/Mission/PDF audit): the operator
> reported three defects and the pass fixed all three plus the same class.
> (1) The Workbench **Jobs** chip counted cards only, so one folded repeat card
> read `Jobs 1` beside `Runs 5 (4 folded)`; it now reads `Jobs 1 · 5 runs` and
> the tooltip explains cards vs ledger runs. (2) Mission `experiment` steps
> failed with `cannot import name 'run_vqe_experiment'` — a function that never
> existed; the adapter now calls the real `run_vqe()` (local simulator, `$0.00`)
> and reports energy, FCI anchor, uncertainty, and `claimable` honestly. The
> same static audit found and fixed `kubona.ml.dataset`/`ml.trainer` (real:
> `datasets`/`predictors`, with the registry's separate eval-gated `promote`)
> and `kubona.research.literature_kg` (real: `LacunaClient`); the ML and Lacuna
> worker paths now have tests; the Go mission spec also passes the server-owned
> tenant so the ML dataset builder no longer defaults to `default` and refuses
> a real lab as a cross-tenant leak. (3) The compiled-PDF tab was blank in browsers
> without a native PDF plugin: the `blob:` iframe navigation aborts silently
> (`net::ERR_ABORTED`), and a rebuilt manuscript kept the old blob. PDF.js now
> renders same-origin canvases with an explicit error/Retry/Download state and
> resets on manuscript id/build hash; the worker is copied from the installed
> package at dev/build and gitignored, and the 459 KiB lazy chunk is recorded in
> the bundle contract. Live proof in plugin-less Chromium: 3 canvases. oMLX's
> default model is now **`Inkling-2-Mini-Uncensored-MLX-oQ8`** in `.env`,
> `.env.example`, the research E2E script, and the live persisted settings
> (revision 22; all nine role fallbacks), verified by `/api/llm/test`
> (`success:true`, `$0.00`). Residual gaps G-01…G-14 — mission clone/retry
> from checkpoint, ledger-anchored mission jobs, typed step inputs, mission
> SSE, report viewer, spend/oversight labels, objective validation, build-log
> viewer, model-catalogue drift — are in
> `docs/workbench-mission-control-audit-2026-12-03.md` and
> [[workbench-mission-control-audit-2026-12-03]]. Gates: console 321 node /
> 584 browser, `next build`, budgets and ratchets; Python fast lane 1279
> passed / 36 skipped; bridge 174 passed (one host RDKit pin-drift failure);
> live mission step completed with measured evidence; `$0.00` QPU spend.

> ⚑ State update (2026-12-13, production completion + live browser audit;
> `dca1bda2`): the 170-item production-completion program stands at **165
> `[x]`, 5 `[ ]`, 0 `[~]`**. Wave J closed all **13 items previously recorded
> as partial** with code and acceptance tests: B-02 M3 CDR for 5–10 qubits +
> ISA `already_transpiled`; C-10 background `lab_tasks` worker with heartbeat
> and `/api/ops/lab-worker`; F-05 claim summary (ledger schema **32**), G6
> badge, `qecRuns` + manual Gate 4–6 ids; F-06 multi-output truth tables and
> resolved ledger pickers; F-09 all settled jobs and domain-adaptive
> conditions; F-10 measured EIG candidates/residuals, run selector, structured
> verdicts; F-13 shared proof-DAG layout, QEC plan specs, Lab Knowledge
> create/retract; F-15/F-16 shared molecule geometry (built-in/XYZ/RDKit
> SMILES) and measured QEC LER-over-(p,d) terrain; F-18 tribunal rounds,
> expansion, rebuttal; F-22 circuit preview and server jurisdiction/export
> defaults; F-23 catalog-only confirmation; F-24 filtered continuum cards and
> N/A badges. The five opens are Wave K: **K-06** every enqueuable lab task
> type registered or refused (live evidence: three `qec_schedule_rank` rows
> queued with no executor), **K-07** per-type worker health/oldest-queued age,
> **K-08** copilot retry-final-answer, **K-09** hosted live sweep, **K-10**
> CI-only visual-baseline documentation.
>
> **Live audit:** the first fully authenticated browser sweep on the real
> compose stack passed **71/71 functional E2E** (0 failed, 0 flaky; 2 opt-in
> perf skipped), **22/22 surface/tab URLs** with zero page/console/4xx/5xx
> errors and 22 screenshots, and **3/3** perf (60.6 fps, p95 16.7–16.8 ms at
> 101/329 objects). It found and fixed the streaming-copilot fallback
> proposal, the proposal card's missing molecule, unscoped claims/blackboard
> deep links, and several test-harness defects. Hosted at the final SHA:
> `develop` CI 23/23 (`49191598546`) + Console E2E 133 passed
> (`49191598558`); `main` CI 23/23 (`49191598550`) + Console E2E 133 passed
> (`49191598492`).
>
> **Current generated counts** (`docs/repo-counts.md` is authority): **193**
> HTTP route patterns, **221** OpenAPI paths / **264** operations, **55** Go
> packages / **1,445** Go test functions, **252** Python test files (+10
> bridge), **227** console test files / **1,267** cases, **36** Rust tests,
> **8** MCP servers / **64** tools, **208** wiki pages; ledger schema **32**.
> Records: `docs/comprehensive-implementation-audit-2026-12-13.md`,
> `docs/live-e2e-audit-2026-12-13.md`,
> [[production-completion-and-live-audit-2026-12-13]]; local evidence bundle
> `dev-docs/live-e2e-audit-2026-12-13/`. This block supersedes the count and
> schema prose in earlier dated state updates; historical blocks remain as
> records.
