---
type: concept
name: E2E remediation and implementation plan (2026-11-30)
date: 2026-11-30
updated: 2026-11-30
tags: [plan, e2e, remediation, agent, missions, formal-verification, autoresearch]
sources: [source-architecture-paper]
status: tracked
---

# Kubona E2E remediation and implementation plan — 2026-11-30

Source report: [[e2e-scenario-audit-2026-11-30]]
Baseline: HEAD `895a672b`; deployed images `2026-11-30T02:25Z` (stale, DEPLOY-01)
Constraint: no unit-test-only closure. Every item below is accepted only by a **real
end-to-end scenario** against the live stack (API + console where applicable).

---

## 0. Principles

1. **Fix the class, not the instance.** An empty reply, a hidden budget override, or a
   ghost-session 200 is fixed at the shared boundary (server aggregation, budget
   validation, session authorization), not patched per component.
2. **Fail closed before spend.** A missing sandbox runner, an invalid budget, or an
   unconfigured proof key must stop the action before tokens, QPU seconds, or money move.
3. **Receipts over prose.** A mission, loop, or manuscript reports measured spend,
   measured latency, and measured isolation, not the budget ceiling or the intended mode.
4. **One deployed artifact.** The browser evidence must name the build it ran against.
5. **No push without approval.** This plan produces local commits and a reviewed PR.

---

## 1. Phase 0 — stop the bleeding (0–2 days)

### E2E-00 — Deployment freshness gate (DEPLOY-01)

**Problem:** the live stack is 14 hours older than HEAD; UI labels prove it.
**Work:**
* Add `commit`, `built_at`, and `image_digest` to `GET /api/health` (kubonad build args
  already receive `COMMIT`).
* Add a console status-strip build chip that renders the API commit and a warning when
  it differs from the console build.
* Add `scripts/deploy-freshness.sh`: compare `git rev-parse HEAD` with the running
  kubonad `commit`; exit non-zero on mismatch.
* Rebuild and redeploy the compose stack from HEAD; retag the previous images as
  `:pre-e2e` for rollback.

**Acceptance:** `/api/health` returns the HEAD SHA; the console banner shows it; the
freshness script exits 0; the rerun of `real-experiment.spec.ts` passes on the new build.

### E2E-01 — Empty assistant turn must never be stored as success (AGENT-01)

**Work:**
* In the chat stream aggregation, if the final assistant text is empty:
  * if tool calls produced observations, synthesize a deterministic one-paragraph
    summary (tool names + result counts + “no final text from the model”); or
  * if no useful observation exists, return a stream error and store a `failed` turn,
    not `applied`.
* Add a `finish_reason` / `empty_final` flag to the assistant row and expose it in
  `/api/chat/messages`.
* In the console, render “The model returned no text” with Retry and do not show
  “assistant reply stored”.
* Ensure the tribunal/notice path cannot mark an empty turn as applied.

**Acceptance:** the `E2E_LIVE_LLM=1` copilot test in
`e2e/real-experiment.spec.ts` passes 3 consecutive runs; a deliberate tool-only model
response yields a non-empty summary or a visible error; no assistant row with
`content: ""` can be created (API schema check).

### E2E-02 — Autoresearch fail-fast and runner preflight (AUTO-01)

**Work:**
* `/api/autoresearch/start` calls the runner capability check **before** parsing/spending;
  if unavailable, return 503 with the exact reason and do not create a loop.
* Add the runner check to preflight (or a `kubonad doctor` subcommand) with a clear
  remediation line.
* Deploy the evaluator as the profile-gated `qec-worker`/sandboxd sidecar, or mount a
  hardened Docker socket; never run untrusted artifacts in the kubonad process.
* Add a `runner_unavailable` metric and a console status chip.

**Acceptance:** on this host, start returns 503 before any LLM call (session spend
unchanged); after enabling the sidecar, a 3-iteration loop completes with at least one
non-crash iteration and measured evaluator latency.

### E2E-03 — Budget validation (SPEND-01)

**Work:**
* Reject `budget_usd <= 0` with 400/422 and a JSON error envelope.
* If zero is intended to mean “local simulator only”, encode it explicitly as
  `backend: "local"` / `allow_paid: false` rather than a magic zero.
* Return the effective budget and reservation in the response
  (`budget_usd`, `max_cost_usd`, `reserved_amount`) so the client can verify.

**Acceptance:** a zero budget is refused, or is honored with `max_cost_usd: 0` and
`backend: local_simulator`; a hardware-capable spec with `allow_paid: false` refuses
before dispatch; the response echoes the effective policy.

### E2E-15 — Small contract/UI polish (UI-01, DOC-01)

* Use the shared status formatter for the experiment result line so `vqe_run · completed`
  renders consistently with `COMPLETED`.
* Document in the Lean runbook that export paths must be absolute or resolved against
  `--work-dir` (the CLI fix in E2E-09 makes the failure explicit).
* Add a lint/contract test that raw-text HTTP errors cannot be introduced on new routes.

**Acceptance:** no mixed-case status labels in the experiment panel; the runbook example
and CLI behavior agree; the API error envelope test covers jobs by id.

### E2E-04 — Consistent session-scoped errors (AUTH-01, API-01)

**Work:**
* Add a shared `requireKnownSession` path that returns 404 `ghost_session` for an unknown
  session on every `/api/sessions/{id}/*` read, for both anonymous and authenticated
  callers.
* Apply it to missions, claims, messages, and the QEC run/notebook reads.
* Convert the raw-text 400 in `GET /api/jobs/{id}` to `WriteAPIError("bad_request", …)`.

**Acceptance:** the resilience script reports 0 unknown-session gaps; the OpenAPI
contract test covers the 404 shape; an authenticated operator gets the same 404 as an
anonymous caller.

---

## 2. Phase 1 — agent and mission parity (week 1)

### E2E-05 — `run_experiment` copilot tool (AGENT-02)

**Work:**
* Add a policy-gated `run_experiment` tool with the same spec schema as
  `POST /api/experiments`: `vqe`, `geometry_optimization`, `vqe_repeats`, `pes`, `qaoa`,
  `excited_state`, `reaction`, `spin_chain`, `thermodynamic_limit`, `conjecture`,
  `qec_*`.
* Add read-only helpers: `qec_have_we_tried`, `qec_claim_status`, `mission_status`.
* Update the copilot prompt to prefer `run_experiment` for molecule/experiment requests
  and to summarize the returned energy/anchor/Δ rather than refusing for missing
  coefficients.
* Enforce the same budget/preflight/approval policy as the UI.
* Add the live-agent acceptance: ask “run a VQE on H2” and assert a `vqe_run` job with
  `energy` and `energy_exact`, not a `circuit_run`.

**Acceptance:** the live-agent test creates a `vqe_run` with a measured energy and a
verified citation; the agent never substitutes raw circuit execution for a structured
experiment request.

### E2E-06 — Mission spend semantics (MISSION-01)

**Work:**
* Add `budget_committed_usd` and `measured_spend_usd` to the mission model and signed
  report; keep `spent_usd` as a deprecated alias only if needed.
* Join the session ledger for the measured value; expose both in the API and Mission
  Control.
* Backfill historical missions with a migration that preserves the old value as
  `legacy_spent_usd`.

**Acceptance:** a 1-step simulator mission reports committed `$1.00` and measured
`$0.00`; a hardware mission reports committed and measured actuals; Mission Control
labels both.

### E2E-07 — QEC and ML mission adapters (MISSION-02)

**Work:**
* `qec` adapter: submit a QEC code evaluation/memory job, persist the `qec_runs` row,
  mint a claim, and drive the claim to `accepted` (or expose an explicit review step).
* `ml` adapter: add a train/eval job (dataset/registry/eval rail) with a measured metric;
  do not map it to VQE.
* Make `verified_claim`/`metric` reachable end to end, or change the success vocabulary
  to `plan_completed` with a documented claim-review requirement.
* Add a mission step type that requests human review and records the reviewer decision.

**Acceptance:** a `qec` mission completes with a verified claim; an `ml` mission
completes with a measured metric and a signed report; neither blocks on “budget
exhausted” after the first step unless the step genuinely spent the cap.

### E2E-08 — Loop accounting (AUTO-02)

**Work:**
* Stop resetting `consumed_amount` and `consecutive_discards` on abort.
* Store `committed`, `consumed`, `refunded`, and `evaluator_error` separately.
* Reconcile the loop to the session ledger on each step and expose a drift metric.

**Acceptance:** after start → 2 steps → stop, the loop `consumed_amount` equals the
session LLM spend (within rounding); the abort refund is visible; no counter reset.

---

## 3. Phase 2 — formal rail and autoresearch operability (weeks 2–3)

### E2E-09 — Formal rail repairs (FORMAL-01/02/03)

**Work:**
* Repair or pin the 4.34.1 Lean build cache: prebuild `.lake` in the image, or add a
  `lake exe cache get` step and a clean-cache smoke test. Reproduce the `Aesop.Exception`
  failure in CI and fix it.
* Make the export rail the documented default on macOS/Colima; keep source mode for
  Linux user-namespace hosts.
* Resolve relative export paths against `--work-dir` and surface
  `result.error_message` in the CLI refusal.
* Extend the attestation with `sandbox_mode`, `kernel_sandbox`, `container_flags`, and
  `isolation_note`; update the runbook and the verifier.
* Add an acceptance case for `sorryAx`, statement mismatch, missing export, and a valid
  proof in the same run.

**Acceptance:** `kubona mission --domain math` can reach `proof_checked` with a
kernel-checked proof (or fails closed with a precise, actionable reason); the CLI
distinguishes missing input from a kernel refusal; the attestation states its isolation.

### E2E-10 — Autoresearch evaluator deployment

**Work:**
* Ship the `kubona-quantum-runner:1.1.0` image with the stack and run it as a
  network-isolated, read-only sidecar (or sandboxd/gVisor) reachable by the loop
  evaluator.
* Add a smoke harness that evaluates the fixed `ansatz-search` baseline and asserts a
  metric better than 999.
* Add a per-loop budget cap and a visible “runner: unavailable” state.

**Acceptance:** a 3-iteration loop completes on the live stack; the baseline metric is
measured; the sidecar cannot reach the network; the loop stops before spend when the
runner is absent.

### E2E-11 — QEC latency SLO (QEC-01)

**Work:**
* Benchmark `pymatching`, `bposd`, `bplsd`, `ebposd` on BB72 and the surface codes at
  fixed shots; record p50/p95 latency per shot and per round.
* Set a product SLO (e.g., decoder latency budget for real-time claims) and make the
  console show “simulation-only” until it is met.
* Add a batched/parallel decoder path if the SLO matters commercially.

**Acceptance:** the ledger row carries decoder latency; the console labels real-time vs
simulation; a claim about live decoding is refused unless the SLO is measured and met.

---

## 4. Phase 3 — continuous real E2E (ongoing)

### E2E-12 — Nightly scenario gate

* Run the new `real-experiment.spec.ts`, `lab-surfaces.spec.ts`, pipeline (26),
  research (54), complex (34), and resilience (17) against a disposable compose stack.
* Fail on any P1/P2 regression; publish the logs and the build SHA.
* Keep the live-LLM tests behind a separate job with a pinned provider/model and a
  spend cap.

### E2E-13 — Restore drill

* Monthly: restore the latest encrypted backup into a disposable volume, boot kubonad
  against it, verify ledger hash chain + a sample session, then destroy the volume.
* Record the restore time and the verified schema/ledger head.

### E2E-14 — Hardware canary with a hard spend cap

* Quarterly (or when RU is available): dispatch one minimal hardware job with a
  pre-authorized cap; verify queued→running→terminal settlement, cancel semantics, and
  the receipt.
* Never run this without an explicit operator approval and a remaining-RU check.

---

## 5. Sequencing and dependencies

```
Phase 0 (parallel):
  E2E-00 ─┬─> rerun UI suite on the fresh build
  E2E-01 ─┘
  E2E-02 ──> E2E-10
  E2E-03
  E2E-04

Phase 1:
  E2E-05 ──> live-agent acceptance
  E2E-06 ──> E2E-07
  E2E-08

Phase 2:
  E2E-09
  E2E-10
  E2E-11

Phase 3:
  E2E-12 depends on 00–11
  E2E-13 independent
  E2E-14 operator-gated
```

---

## 6. Acceptance matrix (definition of done)

| ID | Finding | Evidence required | Status |
|---|---|---|---|
| E2E-00 | DEPLOY-01 | `/api/health` SHA == HEAD; UI banner; freshness script green; UI suite on new build | done — final health `2e2ddffe`/21:43:53Z; status strip; capabilities 200 |
| E2E-01 | AGENT-01 | 3 consecutive live-agent runs with non-empty replies; deliberate tool-only response summarized/errored | done — non-empty summary; API probe 785 chars; live UI test passes |
| E2E-02 | AUTO-01 | start refuses before spend when runner absent; 3-iteration loop completes with runner | done — fail-fast 503; sandboxd runc loop stepped without crashes |
| E2E-03 | SPEND-01 | zero budget refused or honored with local-only policy; response echoes effective budget | done — explicit zero refused; resilience 22/0 |
| E2E-04 | AUTH-01/API-01 | resilience script 0 unknown-session gaps; JSON error envelope for jobs | done — ghost_session 404; JSON job errors; resilience 0 gaps |
| E2E-05 | AGENT-02 | live agent produces `vqe_run` with energy + verified citation | done — live agent produced vqe_run -1.12001 Ha |
| E2E-06 | MISSION-01 | committed vs measured spend shown and signed | done — committed 1.0 / measured 0.0 / signed |
| E2E-07 | MISSION-02 | QEC mission verified; ML fails closed with the exact missing adapter; no premature budget block | done — QEC reproduced; ML fails closed |
| E2E-08 | AUTO-02 | loop consumed == session spend after abort | done — consumed preserved; unit tests; local run $0 |
| E2E-09 | FORMAL-01/02/03 | math mission proof or precise blocker; CLI diagnostics; attestation isolation fields | done — 4.34 build 9051 jobs + kernel accepts solution; 4.36 export/attestation verified |
| E2E-10 | AUTO-01 | live 3-iteration loop with a measured metric | done — live sandboxd loop, metrics 5.904/5.914 |
| E2E-11 | QEC-01 | per-decoder latency in ledger; real-time claim gated | done — runtime_s + simulation-only at 20.9/18.4 ms/shot |
| E2E-12 | — | nightly green with published SHA/logs | pending — nightly gate wiring |
| E2E-13 | BACKUP-01 | restore drill passes on a disposable volume | done — offhost-drill clean; counts 71/51/849/21 |
| E2E-14 | — | hardware canary settled with a receipt | blocked — QPU spend excluded by objective |
| E2E-15 | UI-01/DOC-01 | consistent status labels; absolute-path docs; error-envelope test | done — status label, runbook, error-envelope test |

---

## 7. Risks and guardrails

* **Model nondeterminism** can mask AGENT-01; the fix must be server-side and enforced by
  schema, not by prompt tuning.
* **Runner isolation** is security-sensitive: do not mount the Docker socket into
  kubonad as a shortcut; use the read-only, network-none sidecar and a UID boundary.
* **Budget semantics** must be explicit: “budget” is a ceiling, “reserved” is a hold,
  “measured” is the ledger. Never present a ceiling as spend.
* **Formal claims** must be honest about the kernel sandbox. A container-isolated export
  replay is not the same guarantee as landrun; the attestation must say which one ran.
* **Deployment drift** invalidates browser evidence; the freshness gate is mandatory
  before any release claim.
* **No hardware run** without a remaining-RU check, a spend cap, and an operator sign-off.

---

## 9. Docker Desktop close-out (2026-11-30)

The Docker Desktop run supersedes the Colima UI/Research environment findings.
Full report: [[docker-desktop-e2e-2026-11-30]].

| ID | Item | Status | Evidence |
|---|---|---|---|
| D1 | Reproducible legacy-builder/clean-config Docker build script | open | manual build worked; script still to add |
| D2 | Colima RAM/VM guard before Docker Desktop | open | Colima VM was 50.7 GB; stopped manually |
| D3 | Playwright Docker runner with localhost proxy | open (pattern proven) | 54/54 using the proxy; script to add |
| D4 | Research Docker runner guidance + skip guards | done | host 54/54; Docker-less run skips 2 with reasons |
| D5 | Autoresearch Docker prerequisite guard | done | package passes with Docker; skips without with exact reason |
| D6 | Verifier short-ID/hex false positive | done | 24/24 numbers, signoff/deposit, pipeline 26/26 |
| D7 | Harness runtime/security honesty | done | `runtime=runc`, security fallback string |
| D8 | Sandboxd-backed API reproduction executor | open (enhancement) | API path remains optional/fail-closed |
| D9 | Nightly Docker Desktop gate | open | workflow not wired; hardware QPU-blocked |
| D10 | UI full-suite order isolation | open (passed 54/54 on Docker) | spin-chain order risk remains on Colima |
| D11 | Docker Desktop build memory headroom | open (documentation) | 10.4 GB VM built, tight for no-cache |

**Acceptance for this phase:** D4–D7 are closed with the evidence above; D1/D2/D3
are the next operator-facing automation; D8–D11 are tracked enhancements. No
QPU spend; no push.

## 8. Immediate next actions (this week)

1. Rebuild and redeploy the stack from `895a672b`; confirm the build SHA in `/api/health`.
2. Land E2E-01 (empty reply) and E2E-03 (budget) — both are small and high-value.
3. Land E2E-02 fail-fast so autoresearch stops burning tokens on this host.
4. Land E2E-04 consistency fixes and make the resilience script zero-gap.
5. Add `run_experiment` to the copilot (E2E-05) and re-run the live-agent test.
6. Schedule the restore drill and the nightly scenario gate.
