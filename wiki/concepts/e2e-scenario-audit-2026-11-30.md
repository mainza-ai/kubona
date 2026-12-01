---
type: concept
name: End-to-end scenario audit (2026-11-30)
date: 2026-11-30
updated: 2026-11-30
tags: [audit, e2e, playwright, experiments, qec, missions, security, resilience]
sources: [source-architecture-paper]
status: tracked
---

# Kubona end-to-end scenario audit — 2026-11-30

> **Runner note (2026-11-30, supersedes the 1.1.0 references below):** the
> autoresearch sandbox was upgraded from `kubona-quantum-runner:1.1.0`
> (Qiskit 1.3.3) to **1.2.0** (Qiskit 2.6.2); the application already used
> 2.6.2. See [[framework-sdk-audit-2026-11-30]]. The historical 1.1.0 rows are
> kept as the audit trail.

**Type:** real end-to-end scenario audit (no unit tests)
**Environment:** local production compose stack (`kubona-prod`) on macOS, live console at
`http://localhost:3000`, live API at `http://127.0.0.1:8080`
**Repository HEAD at test time:** `895a672b` (2026-11-30T16:32:51Z)
**Deployed images:** `kubona/kubonad:prod` and `kubona/console:prod`, built
2026-11-30T02:25–02:26Z (see DEPLOY-01 — the deployment is older than HEAD)
**Data posture:** disposable labs, sessions, missions, QEC runs, claims, tasks, and
manuscripts were created. Existing ledger rows, sessions, backups, and volumes were not
deleted or rewritten. No hardware QPU job was dispatched. No push was performed.

---

## 1. Executive summary

Kubona's core experiment, evidence, QEC, claims, mission, publication, and formal-proof
rails work end to end against the live stack. The audit executed **nine scenario
families** and roughly **200 real assertions**, including **49 passing browser tests**
in CI mode (3 live-LLM-gated skips); with `E2E_LIVE_LLM=1`, **50 pass** and the
copilot empty-reply test fails on AGENT-01, a **26/26** full research pipeline, a **54/54** research
kernel run, and a **17-check** resilience run with **4 consistency gaps**.

The strongest measured results:

| Capability | Measured result |
|---|---|
| H2 VQE through the UI | `vqe_run` completed, `-1.120012 Ha`, Δ `17.258 mHa`, uncertainty `13.452 mHa` |
| BB(72,12,6) distance through the UI | `PROVED`, row persisted in the authoritative `qec_runs` ledger |
| BB(72,12,6) memory simulation | LER `0.0250` (Wilson `[0.0107, 0.0572]`), 200 shots, `bposd`, `19.4 ms/shot` |
| Campaign creation | created from the campaign menu and selected |
| Bitemporal claims | two disjoint-CI claims → automatic dispute → resolution → winner accepted, loser superseded |
| Manuscript | draft → verify → build PDF → Ed25519 sign-off → deposit staged, all in the UI |
| Mission Control | durable mission with signed report rendered |
| Copilot proposal → launch | launchable H2 proposal rendered; **Launch plan** created a real job in 1.0 min at `$0.00` |
| Mission runner (experiment) | real mission completed with a signed report and a minted claim |
| Formal Lean 4.36 export rail | valid proof `live_kernel_proven`; `sorryAx` rejected; statement mismatch rejected |
| Autoresearch loop | start/step/pause/resume/stop all respond — but every iteration crashes (AUTO-01) |
| Resilience | idempotent submit, 5 parallel jobs, signed export/import replay, tamper refusal, SSE cursor replay |

The audit also found **four P1 defects**, **eight P2 defects**, and **five P3 gaps**, described in §4. The
most important are:

1. **AGENT-01** — the copilot can persist an **empty assistant turn** and label it
   "applied · assistant reply stored". Measured **2 of 7** assistant turns across recent
   sessions, both from the UI agent path.
2. **AGENT-02** — the copilot has **no structured experiment tool**. Asked to "run a VQE
   on H2", it executed a raw `circuit_run` and refused to report an energy; its
   **Launch plan** proposal also produced a `circuit_run` with `energy: None`, while the
   UI Experiment Lab produced a full `vqe_run` with energy in ~4 seconds. The agent is materially less
   capable than the human rail.
3. **AUTO-01** — autoresearch is **unusable on this deployment**: the sandboxed quantum
   runner is not reachable from `kubonad`, so every iteration fails closed with
   "docker daemon not available … sandbox isolation is required". The loop still spends
   LLM tokens before failing.

The deployed build is also **stale relative to HEAD** (DEPLOY-01), so the browser
evidence reflects the 02:25Z image, not the pushed 16:32Z commit.

---

> **Docker Desktop close-out (2026-11-30):** the stack was rebuilt on Docker
> Desktop (`1ecf9cc5`), the full UI suite passed **54/54**, research **54/54**,
> and the pipeline **26/26** after fixing a verifier false positive on short
> job IDs. The Colima UI 53/54 and research 52/54 results below are historical
> environment findings. See [[docker-desktop-e2e-2026-11-30]].

## 1a. Remediation status (2026-11-30, post-audit)

The plan was executed against a rebuilt stack (commit `fb458933-dirty`, `built_at`
recorded in `/api/health`). Code-level fixes and their live evidence:

| Finding | Change | Live evidence |
|---|---|---|
| AGENT-01 | `ensureAssistantText` + `chatOutcome` never store an empty assistant turn; tool-only turns get a deterministic summary | API probe stored a 785-char cited answer; live UI test rerun after the tool-schema fix |
| AGENT-02 | first-class `run_experiment` copilot tool (local-only, one dispatch/turn, 120 s bounded wait), nested-object schema validation, and an experiment-intent tool directive | API probe: `vqe_run` completed with energy **-1.12001 Ha**; live UI test rerun |
| AUTO-01 | `/api/autoresearch/start` refuses before spend when the runner is absent; `sandboxd` runc fallback fixed (`KUBONA_SANDBOX_ALLOW_RUNC=1`) | runner `available:true`; `ansatz-search` loop stepped twice with `decision: discard`, metrics 5.904/5.914, **no crashes** |
| DEPLOY-01 | `/api/health` carries `commit`/`built_at`; console status strip shows the short commit; images rebuilt | final stack health: `commit=2e2ddffe`, `built_at=2026-11-30T21:43:53Z`; capabilities 200 |
| SPEND-01 | missing budget defaults to 1.0; explicit zero is refused | resilience script: 21 passed, 0 failed, 0 gaps |
| MISSION-01 | `budget_committed_usd` vs `measured_spend_usd` from the session ledger | experiment mission: committed 1.0, measured 0.0, signed |
| MISSION-02 | real QEC adapter (two seeds, reproduction gate) and honest ML fail-closed | QEC mission: `reproduced`, LER 0.05/0.056, d_circ 5, signed; ML mission blocks with the exact missing adapter |
| AUTO-02 | release keeps `consumed_amount`; only the reservation is zeroed | code + unit tests; a local oMLX run has $0 measured spend |
| FORMAL-02 | relative export paths resolve against `--work-dir`; CLI surfaces the specific error | relative-path export replay accepted; missing input reports `export verification input missing` |
| FORMAL-03 | attestation carries `sandbox_mode`, `kernel_sandbox`, `sandbox_image`, `isolation_note` | signed export attestation: `container`/`disabled`/`kubona-lean:4.36.0` |
| QEC-01 | decoder runtime stored as `runtime_s`; ledger/UI label `simulation-only` above 1 ms/shot | QEC runs: 10.46 s / 9.18 s over 500 shots = 20.9 / 18.4 ms/shot |
| AUTH-01 | unknown sessions return `404 ghost_session` on every session-scoped read | resilience 0 gaps; complex 39 passed, 0 gaps |
| API-01 | job reads/errors use the JSON error envelope | code + contract tests |
| UI-01 | experiment result uses the shared status label | component/UI tests |
| DOC-01 | runbook notes workspace-relative export paths and attestation fields | docs updated |
| FORMAL-01 | 4.34.1 source build retried under Colima | **9051/9051 OAI modules built; `env comparator` → “Lean default kernel accepts the solution / Your solution is okay!”** on the default rail |
| BACKUP-01 / E2E-13 | off-host encrypted restore drill | **clean**: backup chain clean, age decrypt, restore applied, table counts match (sessions 71, jobs 51, events 849, claims 21) |

### Verification log (rebuilt stack)

* Go: `go test ./pkg/api` green (including the new ghost-session 404 and nested-schema
  tests); `go test ./pkg/tools` green.
* Python: `test_mission.py` 13 passed; `test_mission_adapters.py` 2 passed.
* Pipeline: **26 passed, 0 failed** in the rebuilt stack.
* Security/QEC/lab/SSE: **39 passed, 0 failed, 0 gaps** (multi-lab boundary explicitly
  provisioned by the scenario).
* Resilience: **22 passed, 0 failed, 0 gaps** (zero budget refused, ghost sessions 404,
  hardware mandate gate, JSON job errors, SSE cursor).
* Research: **52 passed, 2 failed** — the two failures are the Docker-in-container
  reproduction checks (the bridge test container has no usable Docker socket); the
  product's host-side reproduction passed before the environment restart. Lacuna now
  passes after the operator released the air-gap.
* Missions: experiment `committed 1.0 / measured 0.0 / signed`; QEC `reproduced`,
  LER 0.05/0.056, d_circ 5, signed; ML fail-closed with the exact missing adapter.
* Autoresearch: runner `available:true` (sandboxd/runc), 2 iterations, `decision:
  discard`, metrics 5.904/5.914, **no crashes**.
* UI: **53 passed, 1 failed** in the full rerun; the one failure is the spin-chain
  hardware test (a test-order state issue: a $25 plan reaches the act gate). The same
  test passes alone with the budget pinned (`35.2 s`), and a clean API probe of
  `/api/experiments/spin-chain/hardware/prepare` returns **200** with a mandate binding.
  The three live agent tests pass (structured `vqe_run` 27.3 s, proposal 1.3 m,
  cited-job agent 44.7 s).
* Restore: `kubonad offhost-drill` clean — backup chain clean, age decrypt, restore
  applied, counts match (71 sessions / 51 jobs / 849 events / 21 claims).
* Deployment: `/api/health` returns `commit=fb458933-dirty`,
  `built_at=2026-11-30T21:20:12Z`; the console status strip renders the short commit.

---

## 2. Environment and method

### 2.1 Stack

```
kubona-prod-kubonad-1    kubona/kubonad:prod    healthy    127.0.0.1:8080
kubona-prod-console-1    kubona/console:prod    healthy    127.0.0.1:3000
kubona-prod-bridge-1     kubona/bridge:prod     healthy
kubona-prod-mcp-1        mcp                    healthy    127.0.0.1:8123
kubona-prod-backup-1     backup                 healthy
```

`preflight` exited 0 as designed. `qec-worker` is profile-gated and was not running.
The LLM path was live: NVIDIA `nemotron-3.5-super-vl-120b-a12b` for cloud roles with
the local oMLX fallback; `/api/llm/test` succeeded during the research scenario.

### 2.2 Method

* Browser work used **Playwright against the real console**, no route mocks.
* API work used the **real bearer-gated API**; each run created disposable labs and
  campaigns.
* The formal rail used the **real Lean 4.36 image** and the pinned export replay.
* Every result was read back from the server (job row, ledger row, claim table,
  manuscript record, mission document), never from client-side prose.
* No unit tests were run as evidence. (The repository has unit suites; they are out of
  scope for this audit.)

### 2.3 New executable artifacts

| Artifact | Purpose |
|---|---|
| `platform/console/e2e/real-experiment.spec.ts` | 9 browser scenarios: VQE, QEC distance, QEC memory, campaign UI, claims/disputes, publication, Mission Control, copilot proposal, live copilot |
| `platform/console/e2e/lab-surfaces.spec.ts` | Read-only QEC/Claims/Blackboard surface rendering (3 tests) |
| `scripts/scenario_e2e_complex.py` | Security, mission store, QEC, blackboard, SSE scenario (34 checks) |
| `scripts/scenario_e2e_resilience.py` | Idempotency, budget, export/import, SSE cursor, unknown-session reads (18 checks) |
| `[[e2e-remediation-plan-2026-11-30]]` | Phased remediation and acceptance plan |

---

## 3. Scenario families executed

| # | Family | How | Result |
|---|---|---|---|
| 1 | Human operator UI | Playwright | **49 passed, 2 skipped** (full console suite); new experiment suite 7 passed, 1 live-LLM-gated |
| 2 | Full research pipeline | `scripts/kubona_pipeline_e2e.py` | **26/26** |
| 3 | Research evidence kernel | `scripts/research_e2e.py` | **54/54** |
| 4 | Security / QEC / lab / SSE | `scripts/scenario_e2e_complex.py` | **34 passed, 0 failed, 3 gaps** |
| 5 | Resilience / consistency / spend gate | `scripts/scenario_e2e_resilience.py` | **17 passed, 0 failed, 4 gaps** |
| 6 | Mission runner | `kubona mission` CLI | experiment completed + signed; math/advantage fail closed; QEC/ML blocked after one step |
| 7 | Formal Lean rail | `comparator_cli --mode export` | valid accepted; `sorryAx` rejected; mismatch rejected |
| 8 | Autoresearch loop | Live API | start/step/pause/resume/stop OK; **every iteration crashed** |
| 9 | Backup / durability | Compose volume + logs | 4 encrypted daily backups, chain clean; no restore performed |

### 3.1 Human operator UI (Playwright)

The new `real-experiment.spec.ts` drives the console exactly as an operator would: create a
lab and campaign, open the **Experiment & Discovery Lab**, submit jobs, wait for the
ledger result, then navigate to the evidence surfaces.

| Scenario | Evidence |
|---|---|
| H2 VQE | job `…` completed; UI read `-1.120012 Ha ± 13.452 mHa · Δ 17.258 mHa`; energy < −1.0 Ha asserted |
| BB(72,12,6) exact distance | `BB(72,12,6)` and `PROVED` in the panel; `distance proof` and `BB(72,12,6)` in the authoritative ledger |
| BB(72,12,6) memory | `LER 0.0250`, Wilson interval, decoder badge, then a `… (x/200)` row in the ledger |
| Campaign menu | `New` → `Create Research Campaign` → selected, title in the campaign switcher |
| Claims/disputes | two claims recorded through the form; `Contradiction Disputes Queue (1)`; winner selected; `Confirm Resolution` → `Winner:` |
| Publication | `New draft` → `Verify numbers & citations` → `Build PDF` → `Sign off (Ed25519)` → `Stage empirical deposit` → `Staged Zenodo deposit manifest` |
| Copilot proposal | `LAUNCHABLE PROPOSAL` card with target/anchor; `Launch plan` → new `circuit_run` job, `$0` spend |
| Mission Control | durable mission document and `signed report` visible |

The full console suite (all existing specs plus the new ones) passed **49 tests with 3
skips** in 1.9 minutes in CI mode; the skips are the live-LLM gates (`E2E_LIVE_LLM`).
With the live gate enabled, the research LLM and proposal tests pass and the copilot
empty-reply test fails on AGENT-01.

### 3.2 Full pipeline

`scripts/kubona_pipeline_e2e.py` passed **26/26** against the live stack:

session → measured H2 VQE → campaign fold → LLM hypotheses with executable spec patch →
shortlist → synthesized plan → approval → execution → claim → evidence/review →
provenance → research graph → experiment export → RO-Crate → manuscript build → verify →
completeness → peer review → Ed25519 sign-off → deposit → PDF artifact.

### 3.3 Research kernel

`scripts/research_e2e.py` passed **54/54**, including all 24 Go operations, 6 Python
operations, persistent causal/federated/twin/negative stores, containerized reproduction,
session→retain→tier consolidation, Lacuna CLI and API, and live primary + local fallback
inference. The live role-route refusal without eval cards is also covered.

### 3.4 Security, QEC, lab, and SSE

`scripts/scenario_e2e_complex.py` passed **34** checks with **3 consistency gaps**:

* auth is required for session reads and writes; an invalid bearer is refused;
* malformed JSON is refused;
* mission `../evil` path traversal and a session/tenant mismatch are refused;
* a mission written for one session is invisible to another;
* QEC run → list → read → `have-we-tried` exact → notebook → claim → dispute list →
  report lint;
* Blackboard typed envelope accepted, unknown type refused, task enqueue → list → lease →
  heartbeat → complete, coordinator cycle;
* anonymous SSE refused; authenticated SSE opens and replays.

The three gaps are authenticated ghost-session reads on `/missions`, `/claims`, and
`/messages`; see AUTH-01 for the nuance (anonymous probes are **401**, so this is not an
anonymous leak).

### 3.5 Resilience and consistency

`scripts/scenario_e2e_resilience.py` passed **17** checks with **4 gaps**:

* the same `request_id` returns the same job and creates one row (idempotency);
* five parallel VQE submissions produce five distinct jobs and all complete in ~1 s with
  `$0` session spend;
* export → import replays the existing session (`replayed: true`);
* a tampered manifest is refused (`manifest digest mismatch`);
* an unsigned manifest is refused in production (`unsigned manifest refused`);
* SSE opens, emits cursor ids, and a `Last-Event-ID` cursor does not re-deliver the
  consumed event;
* unknown experiment kind is refused; zero budget is **not** refused (SPEND-01);
* hardware prepare returns a binding and `mandate_required: true`, and launching without a
  signed mandate is refused before any QPU dispatch.

### 3.6 Mission runner

| Domain | Outcome |
|---|---|
| `experiment` | completed; 1 step; signed report; claim `clm-5d1c1281-0001`; `spent_usd` 1.0 |
| `qec` | 1 step completed; claim `clm-01b5cc5b-0001` **contested**; then **blocked: mission budget exhausted**; signed report |
| `ml` | same shape as `qec`; claim `clm-d85802b8-0001` contested; blocked budget exhausted |
| `math` | fail-closed: `proof synthesis/attestation is unavailable: KUBONA_COMPARATOR_PRIVKEY_HEX not set` |
| `advantage` | fail-closed: `no advantage certifier/classical challenger is configured; refusing to claim advantage` |

The `qec` and `ml` missions used the **generic experiment adapter** (a VQE job), not a
domain-specific adapter. Their `verified_claim` / `metric` success criteria are therefore
unreachable without a human review step. See MISSION-01/02.

### 3.7 Formal Lean rail

The 4.36 **export replay** rail was exercised with a disposable signing key:

| Case | Result |
|---|---|
| Valid `Challenge`/`Solution` (`demo_add`) | `live_kernel_proven`; proof hash `177e546c099f…`; axioms `Classical.choice`, `Quot.sound`, `propext`; 128-hex signature |
| `sorryAx` solution | refused: `Illegal axiom detected: 'sorryAx'` |
| Wrong statement | refused: `Challenge and solution theorem statement do not match: 'demo_add'` |

The default **4.34.1 source-mode** comparator could not build on this checkout:
`lake build ComparatorChallenges.Heisenberg` failed at `Aesop.Exception` after
`979/8924` targets, and an earlier run reported `permission denied … lakefile.lean`.
The formal rail therefore works through the 4.36 export path, not the default source
path, on this host. See FORMAL-01.

### 3.8 Autoresearch

`/api/autoresearch/harnesses` reports:

```json
"docker_runner": {
  "available": false,
  "image": "kubona-quantum-runner:1.1.0",
  "mode": "container",
  "reason": "Docker daemon/image not available and no sandboxd sidecar is configured"
}
```

A real `ansatz-search` loop started (`loop-ansatz-search-1cad8342`), stepped twice, and
both iterations ended `decision: "crash"` with the same error. Pause → resume → stop all
returned 200. The session ledger recorded **$0.002027** of LLM spend, but the loop record
reported `consumed_amount: 0` after abort. See AUTO-01/AUTO-02.

### 3.9 Backup / durability

The backup service logs show a daily encrypted snapshot with a clean hash chain:

```
2026-11-25T21:42:12Z  148.9M
2026-11-27T16:53:15Z  163.3M
2026-11-28T19:46:25Z  163.3M
2026-11-29T19:49:03Z  225.3M
```

Each `.age` file has a `.sha256` sidecar. No restore was performed (non-destructive
constraint); the restore path remains unverified in this audit.

---

## 4. Findings

Severity: **P0** data loss / security breach / incorrect charge; **P1** major feature
unusable or misleadingly reports success; **P2** correctness/contract/operational gap
with a workaround; **P3** consistency/UX/docs.

### P1

#### AGENT-01 — Empty assistant turns are stored and presented as successful replies

**Observed:** In two UI copilot runs, the assistant row was persisted with
`content: ""`, `duration_ms: 1036/1178`, `completion_tokens: 124/123`, while the console
showed `applied · assistant reply stored`. Measured **2 empty of 7** assistant turns in
the last 40 sessions. Direct SSE calls in the same period produced 831–1,200-character
answers, so this is an intermittent final-text failure, not a transport failure.
**Impact:** a user can wait minutes for a blank answer with no error and no retry prompt;
the “assistant reply stored” label actively asserts success.
**Likely cause:** the model ends after tool calls without emitting final text, and the
server persists the empty aggregate instead of synthesizing a tool-result summary or
refusing the turn.
**Fix:** (a) server: never persist an empty final assistant message — synthesize a
deterministic tool-result summary, or store an explicit `empty_final` error and return a
non-2xx/stream error; (b) client: render “the model returned no text” with Retry;
(c) add the `E2E_LIVE_LLM` regression that already exists in
`e2e/real-experiment.spec.ts`.

#### AGENT-02 — The copilot cannot run the structured experiment rail

**Observed:** Asked “Run a small VQE experiment on H2 and report the energy”, the copilot
called `get_anchor`, `submit_local_sim`, `get_job`, and `circuit_run`. It completed a raw
1024-shot circuit and then stated it could not report a VQE energy because the H2
Hamiltonian coefficients were not provided. The UI Experiment Lab produced a full
`vqe_run` with `-1.120012 Ha` in ~4 seconds.
**Root cause (code-level):** the copilot tool registry in
`platform/core/pkg/api/agent_tools.go` exposes `get_anchor`, `get_campaign`, `list_jobs`,
`get_job`, `recent_events`, `query_literature`, `submit_local_sim`, `recall_memory`, and
`load_skill`. There is **no** `run_experiment`/VQE/PES/QEC tool.
**Impact:** the agent cannot perform the product's headline experiments; it can only run
raw circuits, and its honest refusal reads as a capability failure.
**Fix:** add a first-class, policy-gated `run_experiment` tool that accepts the same
`spec` schema as `POST /api/experiments`, plus `qec_run`/`qec_have_we_tried`; prompt the
copilot to prefer it for molecule/experiment requests; add the live-agent test as the
acceptance gate.

#### AUTO-01 — Autoresearch cannot evaluate on the deployed stack

**Observed:** `docker_runner.available: false`; every iteration fails with
`docker daemon not available: Docker daemon or required image 'kubona-quantum-runner:1.1.0' is not accessible and sandbox isolation is required`.
The image **does exist on the host** (`kubona-quantum-runner:1.1.0`), but `kubonad` has
no Docker socket and no sandboxd sidecar. Two iterations crashed; the loop still ran and
spent LLM budget.
**Impact:** the autoresearch feature is unusable; it wastes tokens and produces only
crash rows.
**Fix:** run the loop evaluator in the `qec-worker`/sandboxd sidecar (or mount a
hardened runner socket), and make `/api/autoresearch/start` **fail fast** with the
runner reason before any LLM call. Add a preflight check for the runner.

#### DEPLOY-01 — The running deployment is older than HEAD

**Observed:** console image `2026-11-30T02:25:46Z`, kubonad `02:26:05Z`; HEAD
`895a672b` committed `16:32:51Z`. The deployed UI still uses labels (`Ask Kubona`,
`Send to copilot`) that the current source has already renamed (`Chat message`,
`Send directive`).
**Impact:** the audit exercised the previous build; the latest console fixes are not
proven on the deployment, and users see a stale interface.
**Fix:** rebuild/redeploy after each push; expose the build commit in `/api/health` and a
console banner; add a deployment-freshness gate.

### P2

#### SPEND-01 — A zero budget is silently replaced by a $1 reservation

**Observed:** `POST /api/experiments` with `budget_usd: 0` returned **201** and created a
job with `max_cost_usd: 1`, `reserved_amount: 1`. The simulator job completed with
session spend `$0.00`, so no money was charged, but the explicit zero budget was ignored.
**Impact:** a client cannot express “do not spend”; the server reserves $1 anyway. On a
hardware path this could become a real overspend.
**Fix:** reject non-positive budgets with 400/422, or interpret zero as “no paid
backend” and force the local simulator; assert the chosen policy in the response.

#### MISSION-01 — Mission `spent_usd` is committed budget, not measured spend

**Observed:** the experiment mission reports `spent_usd: 1.0` in its signed report and
UI, while the ledger session spend is `$0.00`. QEC/ML missions do the same.
**Impact:** cost dashboards and reports overstate spend by the full budget cap.
**Fix:** split `budget_committed_usd` from `measured_spend_usd`, join the session ledger,
and label the UI accordingly.

#### MISSION-02 — `qec` and `ml` domains use the generic experiment adapter; success is unreachable

**Observed:** both missions executed a VQE job (`turn_kind: vqe_run`), minted a
`contested` claim, then blocked with `mission budget exhausted`; neither reached
`verified_claim` or `metric`.
**Impact:** the domain label is cosmetic; the controller cannot satisfy its own success
criteria without a human review step.
**Fix:** implement QEC and ML adapters (QEC code evaluation/memory; ML train/eval metric),
and add a review/settle step that can promote a claim, or map the success criterion to
`plan_completed` with an explicit caveat.

#### AUTO-02 — Loop `consumed_amount` resets to 0 after abort

**Observed:** the session ledger recorded `$0.002027` of LLM spend, but the loop record
shows `consumed_amount: 0` (and `consecutive_discards: 0`) after `stop`.
**Impact:** per-loop cost and failure counters under-report; audit reconciliation fails.
**Fix:** keep consumed spend and discard counts after abort; expose
`committed/consumed/refunded` separately and reconcile to the ledger.

#### FORMAL-01 — The default 4.34.1 source comparator cannot build on this checkout

**Observed:** `lake build ComparatorChallenges.Heisenberg` (in `kubona-lean:4.34.1` over
`submodules/math/lean`) failed at `Aesop.Exception` after `979/8924` targets; an earlier
run reported `permission denied … /workspace/lakefile.lean`. The 4.36 export replay
works.
**Impact:** the default proof rail cannot produce a live proof here; `kubona mission
--domain math` fails closed (also because the comparator private key is not configured on
this host).
**Fix:** repair/pin the Lean build cache, ship a prebuilt `.lake`/cache in the image, or
make the export rail the default for this deployment; document the exact build step.

#### FORMAL-02 — The comparator CLI hides the specific verification error

**Observed:** passing a **relative** `--challenge-export work/Solution.export` produced
`comparator mode 'verification_unavailable' is not a kernel proof` instead of
“export verification input missing”. With absolute paths the same proof passed.
**Impact:** path errors are undiagnosable and look like a kernel refusal.
**Fix:** surface `result.error_message` in the CLI refusal; resolve relative inputs
against `--work-dir`.

#### FORMAL-03 — `live_kernel_proven` is attested while the kernel prints “Sandbox disabled … not trustworthy”

**Observed:** the export replay emits `WARNING: Sandbox disabled, this run is not
trustworthy` because `--inadvisably-no-sandbox` is passed (the container is the
isolation). The attestation still says `live_kernel_proven` and has no sandbox field.
**Impact:** the receipt's strongest claim and its own runtime warning contradict each
other; a reviewer cannot tell which isolation was used.
**Fix:** add `sandbox_mode: "container"`, `kernel_sandbox: "disabled"`, and the container
flags to the attestation; state the trust boundary explicitly; use landrun where the
host supports it.

#### QEC-01 — Decoder latency is far above real-time QEC budgets

**Observed:** the BB(72,12,6) memory run measured `decoder_latency_us: 19377.853`
(≈19.4 ms/shot) with `bposd`.
**Impact:** the platform can simulate and score, but cannot claim real-time decoding at
this latency; any product statement about live QEC must carry this number.
**Fix:** benchmark per decoder, set a latency SLO, and add a fast-path decoder or a
batched/parallel implementation before claiming real-time operation.

### P3

#### AUTH-01 — Authenticated ghost-session reads are inconsistent

`/missions`, `/claims`, and `/messages` return **200** with an empty body for an
authenticated caller and an unknown session; `/plans`, `/autonomy`, `/approvals` return
**404**, and `/events` returns `ghost_session` 404. Anonymous probes are **401** on all
three, so this is **not** an anonymous enumeration leak — it is a contract inconsistency
for authenticated operators. Fix by returning a consistent 404/`ghost_session` for all
session-scoped reads.

#### API-01 — `GET /api/jobs/{id}` without `session_id` returns raw text

The response is `400 session_id is required: job reads are tenant-scoped\n` instead of
the standard JSON error envelope used by the rest of the API. Use `WriteAPIError` so
clients can parse it.

#### UI-01 — Job result line uses lowercase `completed`

The experiment result line prints the raw status (`vqe_run · completed`) while other
status displays are uppercase (`COMPLETED`). Cosmetic; align the formatter.

#### DOC-01 — Runbook relative export paths fail silently

The 4.36 runbook shows absolute export paths (correct); a relative path silently produces
FORMAL-02. Document that `--challenge-export`/`--solution-export` must be absolute or
resolved against `--work-dir`.

#### BACKUP-01 — No 2026-11-30 snapshot at test time

The latest encrypted backup is `2026-11-29T19:49:03Z`; the run was at ~18:50Z on
2026-11-30, before the daily slot. Not a defect, but the restore path was not exercised.

---

## 5. What passed (verified, not inferred)

* **Console UI:** 49 Playwright tests passed, 2 skipped (live-LLM gates); zero page
  errors in the boot test; WCAG A/AA workbench checks passed; performance budgets passed.
* **Experiments:** H2 VQE, BB distance, BB memory, campaign creation, claims/disputes,
  publication, and Mission Control all completed through the live UI.
* **Pipeline:** 26/26, including LLM hypotheses, plan approval, execution, claim review,
  provenance, RO-Crate, manuscript sign-off, deposit, and PDF bytes.
* **Research:** 54/54, including the 24 Go operations, 6 Python operations, memory,
  twins, negatives, Lacuna, and containerized reproduction.
* **Missions:** experiment completed with a signed report; math and advantage fail closed
  with exact blockers; QEC/ML are honest about their budget/claim state.
* **Formal:** 4.36 export replay accepted a valid proof and rejected `sorryAx` and a
  statement mismatch; the signed attestation has the three permitted axioms.
* **Security:** auth required, invalid bearer refused, traversal/mismatch refused,
  cross-session mission hidden, signed manifest replay, tamper refused, unsigned import
  refused, anonymous SSE refused, SSE cursor replay correct.
* **Copilot proposal:** a launchable proposal rendered and **Launch plan** created a real
  job in 1.0 min at `$0.00` (the job was a `circuit_run`, see AGENT-02).
* **Resilience and spend gate:** idempotent submit, 5 parallel jobs, 1 s completion,
  `$0` spend, a signed-manifest export/import replay, a tamper refusal, and a hardware
  prepare that cannot launch without a mandate. A clean backup chain is present.

---

## 6. Not tested / limits

* **No hardware QPU dispatch.** The IBM Open Plan has limited remaining time; no job was
  submitted. Hardware promotion, queued-status promotion, cancel settlement, and
  hardware receipts remain unexercised in this audit.
* **Restore drill.** `kubonad offhost-drill` decrypted the age backup and applied it to a
  fresh SQLite file; row counts matched. The live state was not replaced.
* **Lean source mode on Linux.** The 4.36 source-mode comparator needs a Linux
  user-namespace host; this macOS host used the export replay. The default 4.34 source
  rail is broken here (FORMAL-01).
* **No adversarial multi-tenant key test.** Cross-session isolation was tested with a
  mission and an operator token, not with a second lab-admin key trying to read another
  lab.
* **No long-horizon mission/loop.** Missions ran 1 step; the autoresearch loop was
  stepped twice. Hours-long budget/deadline/no-progress behavior was not measured.
* **Model nondeterminism.** The empty-reply defect is intermittent (2 of 7); the exact
  probability needs a larger sample.
* **Stale deployment.** All browser evidence is from the 02:25Z images (DEPLOY-01).

---

## 7. Artifacts

| Artifact | Location |
|---|---|
| Browser scenarios | `platform/console/e2e/real-experiment.spec.ts`, `platform/console/e2e/lab-surfaces.spec.ts` |
| Security/QEC/lab scenario | `scripts/scenario_e2e_complex.py` |
| Resilience scenario | `scripts/scenario_e2e_resilience.py` |
| Pipeline log | `/tmp/final-pipeline.log` (26 passed) |
| Research log | `/tmp/final-research.log` (54 passed) |
| Complex log | `/tmp/final-complex.log` |
| Resilience log | `/tmp/scenario-resilience.log` |
| Playwright run | `npx playwright test` → 49 passed, 2 skipped |
| Implementation plan | `[[e2e-remediation-plan-2026-11-30]]` |

### Reproduction commands

```bash
# Full console suite
cd platform/console
E2E_OPERATOR_TOKEN=… KUBONA_CONSOLE_URL=http://localhost:3000 pnpm exec playwright test

# New experiment scenarios only
E2E_OPERATOR_TOKEN=… KUBONA_CONSOLE_URL=http://localhost:3000 \
  pnpm exec playwright test e2e/real-experiment.spec.ts

# Live copilot scenario (currently fails on AGENT-01)
E2E_LIVE_LLM=1 E2E_OPERATOR_TOKEN=… pnpm exec playwright test e2e/real-experiment.spec.ts -g "copilot agent"

# Pipeline / research / scenario harnesses
KUBONA_API_TOKEN=… KUBONA_REVIEWER_PRIVKEY_HEX=… platform/.venv/bin/python scripts/kubona_pipeline_e2e.py
KUBONA_API_TOKEN=… KUBONA_PYTHON=$(pwd)/platform/.venv/bin/python platform/.venv/bin/python scripts/research_e2e.py
KUBONA_API_TOKEN=… platform/.venv/bin/python scripts/scenario_e2e_complex.py
KUBONA_API_TOKEN=… platform/.venv/bin/python scripts/scenario_e2e_resilience.py

# Formal 4.36 export replay
KUBONA_COMPARATOR_PRIVKEY_HEX=… PYTHONPATH=platform platform/.venv/bin/python \
  -m kubona.eval.comparator_cli --mode export --work-dir /tmp/lean436-proof \
  --challenge Demo --challenge-export /tmp/lean436-proof/work/Challenge.export \
  --solution-export /tmp/lean436-proof/work/Solution.export \
  --image kubona-lean:4.36.0 --toolchain 4.36.0 --session scenario-formal

# Mission rails
KUBONA_API_TOKEN=… KUBONA_REVIEWER_PRIVKEY_HEX=… platform/.venv/bin/python -m kubona.mission \
  start --objective "…" --domain experiment --success plan_completed --budget 1 --max-steps 1 --json
```
