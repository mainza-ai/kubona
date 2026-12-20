---
type: concept
name: Kubona Live Functional Audit — 2026-12-20
date: 2026-12-20
updated: 2026-12-20
tags: [audit, live, functional, mcp, chemistry, local-first, bugs, plan]
sources: [source-architecture-paper, source-gap-analysis-plan]
status: tracked
---

# Kubona Live Functional Audit — 2026-12-20

**Scope.** Full live functional audit of Kubona on 2026-12-20: the running
production Compose stack, and a fresh isolated production-mode stack built from
the current `develop` HEAD (`b5362388`) with the real Python bridge, Go
orchestrator, SQLite ledger, Next.js console, and MCP HTTP gateway. Testing was
real runtime testing only — HTTP/API calls, real PySCF/Qiskit/Stim/RDKit
compute, real cloud NVIDIA inference, real Playwright browser sessions, real
Compose/MCP processes. No mock, stub, or unit test was counted as evidence.

**Posture.** Local-first is the default: `KUBONA_ENV=production`, loopback
bindings, fresh-stack `air_gapped=true` refused cloud LLM egress until the
operator explicitly opted in. The user asked to use the cloud NVIDIA LLM during
the audit; after the explicit `PATCH /api/llm/settings {"air_gapped":false}`
opt-in, the audit used `nvidia/nemotron-3.5-super-vl-120b-a12b` for chat,
hypotheses, and copilot flows. The local LLM was used only to verify the
local-first discovery path. No QPU or paid cloud compute spend occurred; IBM
usage was read-only (15 s / 0.326929 RU remaining).

**Companion implementation plan:**
[[live-audit-remediation-plan-2026-12-20]].

## 1. Baselines and environments

| Target | Commit / configuration | Purpose |
|---|---|---|
| Live production Compose stack | `39869a46` (`origin/main`, 39 commits behind `develop`), `KUBONA_ENV=production`, `KUBONA_SINGLE_LAB=1`, `KUBONA_LLM_CLOUD=1`, persisted active provider `nvidia` | Posture, deployed state, real user-facing browser sweep |
| Isolated production-mode stack | `b5362388` (`origin/develop` == HEAD), fresh SQLite ledger, real bridge process over UDS, `kubonad`, MCP HTTP gateway, Next.js console on `:13000` with explicit CORS origins | Functional compute, contracts, auth gates, MCP, browser E2E |
| Browser harness | Playwright + installed browser, real DOM/API, live sweep and `real-experiment.spec.ts` scenarios | UI/console real-runtime validation, WCAG 2 A/AA |

The live stack was left untouched; no maintenance, reset, upgrade, or spend was
performed on it. The isolated stack was disposable and torn down after testing.

## 2. What passed with real execution

### 2.1 End-to-end scientific pipeline

The live pipeline script ran **26/26 checks against the isolated real stack**:
session creation, measured H2 VQE job, campaign fold, NVIDIA cloud hypotheses
(`use_llm=true`), hypothesis shortlist, plan synthesis/approval/execution,
claim evidence/link/review/provenance, research graph, experiment export,
RO-Crate export, manuscript build/verify/completeness/review/signoff/deposit,
and signed PDF artifact download (`%PDF-` + SHA-256 header).

Core runtime probes also passed:

- `POST /api/qir/compile` produced QIR/LLVM IR for a real OpenQASM 2 circuit.
- `POST /api/jobs` ran a 2-qubit Bell circuit on the real Aer simulator
  (`counts: {"00":126,"11":130}`, `Meyer-Wallach=1.0`, measured execution time,
  dual-signed Ed25519+ML-DSA-65 receipt).
- `/api/research/run` executed conformal, selector, and mitigation presets and
  the Go-native QEC decoder lab.
- `/api/discovery/plan` selected an excited-state plan; `/api/discovery/run`
  executed a real VQE job after explicitly changing the session execute stage
  from `approve` to `act` (default `approve` correctly refused with
  `plan_not_approved`); `/api/discovery/pipeline` ran real ADMET candidate
  scoring.
- Memory retain/recall, typed lab board post/list, lab task enqueue/lease,
  QEC `have-we-tried`, tasks, literature query (live arXiv records), and
  `/api/llm/test` with NVIDIA (`success:true`, real completion, cost recorded)
  all passed.
- Cloud LLM chat returned the exact requested token `KUBONA_AUDIT_OK`, with the
  stored assistant turn and user history verified.
- `KUBONA_LACUNA_ENABLED` unset returned `403` (default-off sidecar fail-closed).
- Hardware dry-run preflight succeeded for real IBM backend names `ibm_fez` and
  `ibm_kingston` (`dry_run:true`, `counts:[]`, zero spend); unknown logical
  name `ibm_heron` was refused (`400`), see F-07.

### 2.2 Guided experiment matrix

All **22/22** guided experiment kinds submitted through `POST /api/experiments`
completed and produced real results through the ledger/job rail:

`vqe`, `vqe_repeats`, `pes`, `excited_state`, `reaction`,
`geometry_optimization`, `qaoa`, `spin_chain`, `thermodynamic_limit`,
`lattice_dynamics`, `conjecture`, `bio_align`, `classical_challenger`,
`chemistry_active_space`, `periodic_band_gap`, `sqd_offline`, `qec_code_eval`,
`qec_distance`, `qec_memory_sim`, `qec_campaign_a`, `qec_campaign_b`,
`qec_magic_state_search`.

Evidence included real exact anchors and diagnostics: H2 VQE
`-1.1279197` vs active-space FCI `-1.1296272`; DMRG finite-size scaling;
QEC distances/LE R/CI outputs; `sqd_offline` H2 `Δ = 4.44e-13 mHa`; QEC
campaign A/B outputs; BioAlign TM-score 1.0 alignment. F-04 records the SQD
claim inconsistency exposed by this matrix.

### 2.3 Chemistry route and artifact surface

Real calls through `POST /api/chemistry/*` passed for:

- anchor (PySCF RHF + FCI), FCIDUMP and QCSchema exports, TREXIO explicit
  refusal (`unsupported_method`, no mislabeled file), content-addressed
  artifact download, bundle verification (QSE manifest), deterministic cost
  comparison;
- QPE circuit execution/Aer sampling and exact CASCI anchor;
- QSE multi-root spectrum; Boys fragment embedding; DMET self-consistent CCSD
  embedding; vibrational Hessian; NVE AIMD; GIAO-RHF NMR shielding tensor;
  k-point Gaussian-basis PBC DFT/HF; plane-wave LDA/LSDA total energy;
- chem-bio contact context + heuristic ADMET profile with binding claim locked;
  QEC-chemistry repetition simulation; SqDRIFT trajectories; SKQD sampling;
  adversarial circuit audit; deterministic harness;
- publication bundle build/verify, operator detached Ed25519+ML-DSA-65 signing
  and signed-bundle verification;
- deterministic replay exact match and tamper refusal (`409`, `replay_mismatch`);
- local parallel worker batch, distributed row-block Lanczos diagonalization
  matching CASCI within `<1e-8 Ha`, and absent HPC adapter refusal
  (`worker_unavailable`);
- harness hazardous-goal refusal (`safety_blocked`) and replay tamper conflict.

Two routes failed despite the feature being implemented, and one policy
contradiction was found: **F-02** and **F-04** below.

### 2.4 Browser / Console real-runtime tests

- Authenticated `live-audit.spec.ts` sweep: **22/22** primary surface/tab URLs,
  **935 buttons**, **259 inputs**, **0** error-boundary hits, **0** page errors,
  **0** server errors, **0** 4xx/5xx API responses, **0** console errors.
- Fresh local-private anonymous sweep: **0** error-boundary/page/server errors,
  but **48 auth 401s / 71 console errors** from unauthenticated background
  fetches (F-09).
- `a11y.spec.ts`: WCAG 2.1 A/AA automated audit passed across core surfaces,
  including Chemistry Studio and its 3D/orbitals and PBC/plane-wave tabs.
- `real-experiment.spec.ts`: real UI H2 VQE, BB 72,12,6 distance proof
  landing in the QEC ledger, and Mission Control signed-report scenario passed.
  With `E2E_LIVE_LLM=1`, all three live copilot tests passed: structured
  `run_experiment` tool VQE, launchable proposal followed by real launched job,
  and agent chat experiment citing the job. All used the real NVIDIA cloud
  model and real ledger.

### 2.5 MCP surface and auth gates

- `initialize`, `tools/list`, `resources/list`, and `prompts/list` succeeded
  over HTTP `/mcp?profile=all`: **96 tools**, **5 resources**, **5 prompts**.
- Auth gates on the live production stack failed closed for anonymous and
  static-token writes: anonymous `/api/sessions`, tenants, loops, and
  obligations returned 401/403; production static `KUBONA_API_TOKEN` was
  rejected on `/api/llm/settings` and `/metrics`; `/metrics` and bearer writes
  require a session/opaque token.
- MCP tool **calls** were not usable with the default production credentials:
  see **F-01**.

### 2.6 Deployment/security/backup observations

- Live Compose published ports are loopback-only (`127.0.0.1:8080`,
  `127.0.0.1:3000`, `127.0.0.1:8123`); `/api/health`, `/api/ready`, and
  `/api/crypto/policy` (40-asset CycloneDX 1.7 CBOM) passed.
- Live encrypted backups: 7 artifacts, newest hybrid `.kbenv` backup
  `20261219T210702Z` about **18 h 25 m** old (within 26 h max-age), status
  reports `hybrid-envelope-encrypted`.
- Live database state is **not** fresh single-lab state: 426 tenants, 651
  sessions, 2,785 jobs; many test-generated labs remain. `local-deployment-check
  --expect-single-lab` failed on the single-lab mismatch (F-03).

## 3. Findings

Severity: **P0** blocks production use of an advertised surface or corrupts
trust/contracts; **P1** breaks a core workflow or deployment posture; **P2**
degrades UX/operability or readiness.

### F-01 (P0) — Production MCP gateway cannot execute tools with default credentials; token expires without rotation

**Evidence.**

- Fresh isolated production-mode gateway auto-provisioned the fixed service
  principal `agp_mcp_gateway` with scopes `["api:read","api:write"]`
  (`platform/kubona/mcp/outbound_auth.py:30,102`; state file
  `mcp_service_token.json`). `TOOL_SCOPES` in
  `platform/kubona/security/policy.py` requires per-domain scopes:
  `science:read` for `science/get_classical_anchor`,
  `crypto:read` for `crypto_audit/policy_summary`,
  `providers:read` for `execution/list_provider_registry`, etc.
- Real `tools/call` requests for those tools, using the fresh auto token,
  returned structured errors: `kubona-mcp-gateway lacks 'science:read' ...`,
  `... lacks 'crypto:read' ...`, `... lacks 'providers:read' ...`. The static
  operator token is also rejected in production because wildcard `*` is
  intentionally disabled in `PolicyEngine.decide` (`policy.py:168-170`), so
  even break-glass static bearer gets `kubona-api-operator lacks 'science:read'`.
- Live production `mcp_service_token.json` expired **35.4 h** before the audit
  (`expires_at=1797653021` vs current ~1797780486). `ensure_service_token()`
  runs only at gateway boot (`platform/kubona/run.py:150`) with a 1 h renewal
  margin; there is no background refresh while the process stays up. Live HTTP
  `/mcp` returned `401 unauthorized: Bearer <token>` for the stored token and
  no token. Compose leaves `KUBONA_MCP_TOKEN` empty.
- `tools/list` and discovery work because they do not require per-tool scope
  authorization; this masks the failure in surface-only checks.

**Impact.** The advertised 9-server / 96-tool Streamable-HTTP MCP gateway is
effectively read-metadata-only in production; every tool call fails, and after
24 h the gateway authentication itself fails until restart/rotation. External
agents cannot use the primary machine interface.

**Root cause / remediation.** See plan L-01/L-02: grant the gateway service
principal the least-privilege tool scopes required by its profile (or
explicitly map gateway service role to policy scopes), provide background token
renewal/refresh and health metric, and add a real gateway `tools/call`
regression test in production mode (not mocked auth).

### F-02 (P1) — Two chemistry routes and their MCP tools fail due to bridge envelope mismatch

**Evidence.**

- `POST /api/chemistry/protocol-check` with two consistent valid points (same
  `active_space_policy_hash`) returned `400 {"code":"bad_request","message":"chemistry
  bridge refused the request"}`. Inconsistent points returned `400` with the
  inconsistency message, contrary to `platform/core/pkg/api/chemistry_artifacts.go`
  which documents a valid `200` check envelope with `ok=false` and
  `protocol_diff`.
- `POST /api/chemistry/mlip-screen` with valid H2 graphs/energies returned
  `400 "chemistry bridge refused the request"`.
- Root cause: `check_active_space_consistency` and
  `fit_and_predict_chem_mlip` return `{"ok": ...}` objects without a
  `success` key; the bridge RPC returns
  `ok=bool(result.get("success"))` (`platform/bridge/server.py:3389-3391`), so
  both are treated as bridge refusals before the Go envelope can inspect the
  typed result. `platform/core/pkg/api` and `platform/tests` tests exercise Go
  with a fake bridge or Python functions directly, missing the real
  Go↔Python response contract.
- MCP `science/check_active_space_consistency` and
  `science/fit_chemistry_mlip` proxy these HTTP routes and fail for the same
  reason. The underlying Python computations are implemented and present.

**Impact.** Two advertised chemistry capabilities and their MCP tools are
unusable through the real API; active-space protocol consistency cannot be
checked over the governance rail, and MLIP screening always refuses valid
requests.

**Remediation.** Plan L-03: normalize these internal results to include
`success` (or make the bridge/Go contract canonical for chemistry envelopes),
return the documented 200/ok-false protocol envelope, preserve typed refusal
mapping, and add a real bridge process/HTTP integration test (no fake bridge).

### F-03 (P1) — Live deployment is stale and contradicts declared single-lab local-first posture

**Evidence.**

- Live Compose built/running commit `39869a46` (2026-12-18) while `develop` HEAD
  is `b5362388` (2026-12-20), 39 commits ahead (latest chemistry/console/MCP
  work is absent from the live stack).
- `scripts/local-deployment-check.sh --expect-single-lab` exits `1`:
  `access mode=multi_lab single_lab=false declared=true mismatch=true`.
  `/api/access` reports `mode:"multi_lab"`, `campaign_create:false`,
  `auth_required:true`, `anonymous_chat:false`.
- Live ledger counts: 426 tenants, 651 sessions, 2,785 jobs, including many
  `e2e-*`, `exp-*`, and `remaining-*` labs from prior test/perf sweeps.
- `docs/local-deployment.md` explicitly says not to point E2E at the live
  ledger and offers reset/archive or `--allow-multi-lab`; the live volume shows
  the mismatch is unresolved.

**Impact.** The local-first single-lab default does not hold on the running
deployment; anonymous local campaign/chat paths documented for
`KUBONA_SINGLE_LAB=1` are disabled, and the running code lacks current fixes.
Fresh test/lab data coexists with operator data.

**Remediation.** Plan L-04: operator-approved backup/archive/reset to a clean
single-lab ledger (or explicit recorded `multi_lab` decision), deploy a
pinned build of the current green commit, re-run
`local-deployment-check.sh --expect-single-lab`, and keep E2E on
`scripts/e2e-isolated.py`.

### F-04 (P1) — Offline SQD claim policy contradicts Console decoder and publication verifier; publication build does not self-verify

**Evidence.**

- Real `sqd_offline` H2 experiment returned `claimable: true`
  (`platform/kubona/chemistry/sqd_pipeline.py:406-408`, uncertainty accepted),
  `delta_mha=4.44e-13`.
- Console decoder explicitly rejects `claimable=true` for `sqd_offline`
  (`platform/console/src/lib/chemistry.ts:142-151`), and Chemistry Studio's
  `runExperimentJob` sends `sqd_offline` results through that decoder
  (`ChemistryStudio.tsx:136-160`). A successful SQD run would surface an
  `sqd_offline overclaim rejected` error instead of the result.
- Publication build accepted that SQD result and returned a bundle, but
  verifying the same bundle immediately returned `400`:
  `claimable=true is not supported by the declared evidence class`
  (`publication.py:145,166`). Build does not run the verifier before
  returning.
- `chemistry_skqd` likewise sets `claimable=true` when within 1.6 mHa
  (`skqd.py:366`), while the console decoder and publication verifier treat
  it differently (decoder allows; publication forbidden list omits SKQD).
  Policy must be explicit and consistent.

**Impact.** A valid offline SQD result cannot be displayed or published through
the governed bundle path; bundles can be minted in an invalid state; evidence
class semantics are ambiguous.

**Remediation.** Plan L-05: decide and enforce one claim taxonomy (likely
offline/simulated SQD/SKQD `claimable:false`, measured simulation only),
align backend/console/publication/OpenAPI/tests/UI labels, have publication
build validate its own output or fail closed before signing, and add a real
browser SQD flow test.

### F-05 (P1) — Local-first Compose cannot discover/use the host local LLM

**Evidence.**

- Isolated host-process stack `/api/llm/discover` found the live local Strata
  provider on `127.0.0.1:47831` (`qwen4-35b-a3b-compact`).
- Live Compose `/api/llm/discover` returned `servers: []` with all probe ports
  listed. From inside the live `kubonad` container,
  `curl http://host.docker.internal:47831/v1/models` returned
  `403 {"error":"Open the local Strata app to use host controls.","code":"bad-host"}`.
- Live `.env` sets `KUBONA_LLM_PROVIDER=omlx`,
  `OMLX_MODEL=Inkling-2-Mini-Uncensored-MLX-oQ8`,
  `OMLX_BASE_URL=http://host.docker.internal:8787/v1`, but oMLX is not running;
  the working local service is Strata on 47831. Live persisted settings have
  active `nvidia`, whose cloud opt-in worked, but local fallback cannot reach
  the host engine.
- `README`/docs promise local-first offline LLM behavior and discovery of host
  engines via `host.docker.internal`.

**Impact.** The supported Compose production topology cannot actually use the
running local LLM; local fallback fails unless an operator manually fixes
networking/provider configuration. The audit used NVIDIA cloud per the user's
instruction, so this does not invalidate cloud tests, but it is a local-first
deployment gap.

**Remediation.** Plan L-06: define supported host-LLM transport for Compose
(host header/loopback binding or explicitly documented tunnel/sidecar),
update discovery/type diagnostics to surface HTTP 403/bad-host reasons instead
of empty results, align `.env` defaults and doctor/preflight checks with the
configured local engine, and verify with a real local provider smoke test.

### F-06 (P2) — Published OpenAPI omits 25 chemistry routes; contract inventory reports zero unmodeled

**Evidence.**

- Served `/api/openapi.json` and `platform/contracts/console-openapi.json`
  contain only `/api/chemistry/admet`; all chemistry routes registered in
  `platform/core/pkg/api/server.go:974-1000` and documented in
  `route_policy.go:205-231` (anchor, export, artifacts, bundle, cost,
  protocol-check, qpe, worker-batch, pbc-dft, plane-wave-dft, publication/*,
  qse, embedding, vibrational, aimd, nmr, chem-bio, mlip-screen, harness, qec,
  sqdrift, skqd, circuit-audit, replay) are absent.
- `scripts/console-contract-inventory.py --check` reports `283 modeled, 18
  client-only, 0 unmodeled`; `scripts/contract-surfaces-check.sh` passes. The
  console uses dynamic `postChemistryJson` paths
  (`ChemistryStudio.tsx:216,227,275`) that are outside the generated operation
  inventory, so the gate does not see this gap.
- The route policy and route registrations themselves are present, so this is
  an external contract/discoverability and gate-coverage issue, not missing
  server routes.

**Impact.** External HTTP agents/OpenAPI consumers cannot discover chemistry
endpoints; schema drift can recur without CI failure; counts/docs claiming
full contract coverage are misleading.

**Remediation.** Plan L-07: add all chemistry routes and schemas to OpenAPI
(generated or explicitly maintained), update contract inventory to include
dynamic chemistry calls, add a route-policy/registration vs OpenAPI coverage
gate, and sync docs/counts.

### F-07 (P2) — Fidelity endpoint can say ADMIT for a stale calibration profile; backend naming mismatch

**Evidence.**

- Live `/api/fidelity` (default `ibm_heron`) returned `decision:"ADMIT"`,
  `predicted_fidelity:0.9767`, `recommended_action:"Proceed to spend
  authorization"`, while `/api/fleet` reports `ibm_heron` status
  `CALIBRATION_STALE`, `calibration_fresh:false`, `calibration_age_hours:1198.5`,
  `admission_ready:false`. Fresh isolated `/api/fidelity` similarly reports
  `ADMIT` with no live calibration.
- `handleFidelity` calls only `fidelityGate.EvaluateAdmissionFloorOnly`
  (`server.go:1500-1527`); it does not consult calibration freshness.
- `/api/quantum/backends` advertises provider `ibm-qiskit` device `ibm_heron`;
  live IBM account lists actual executable backends `ibm_fez` and
  `ibm_kingston`. `hardware/preflight` with `ibm_heron` returned `400
  requested IBM backend 'ibm_heron' is unavailable or unknown`, while
  `ibm_fez`/`ibm_kingston` passed dry-run.
- Live `/api/quantum/ibm/status` is honest and zero-spend:
  `plan:"open"`, `usage_consumed_seconds:585`, remaining 15 s / 0.326929 RU.

**Impact.** Operators or UI relying on `/api/fidelity` could believe a stale
device is admitted; copying the catalog device name into preflight fails with
a confusing error. Dispatch gates may still be protected elsewhere, but the
read surface is inconsistent with the actual admission posture.

**Remediation.** Plan L-08: include calibration freshness/profile provenance
in `/api/fidelity` and refuse/annotate ADMIT when stale; reconcile logical
device vs provider backend aliases and preflight resolution; test stale
profile + real backend names; keep all checks zero-spend.

### F-08 (P2) — No seeded LLM eval cards makes measured role routing unavailable on fresh installs

**Evidence.**

- `POST /api/llm/route` with `{"role":"copilot"}` returned `404 no evaluated
  model cards exist for this role; run an eval first`.
- `GET /api/evals/llm` requires `role, provider, model` and returns no cards
  by default; fresh onboarding checklist does not mention this as a required
  step or offer a bootstrap eval.
- `/api/llm/route` is registered and advertised as reading persisted eval
  cards (`route_policy.go:170`), but a fresh install cannot exercise it.

**Impact.** Role routing/decision-eval claim is not usable out of the box;
operators cannot tell how to enable it from onboarding; external agents get a
404 rather than a clear disabled/needs-eval state.

**Remediation.** Plan L-09: seed deterministic baseline eval cards or provide
an explicit onboarding/runbook/API to generate them, return a typed
`needs_evaluation` readiness state, and document it in the UI/readiness
checklist.

### F-09 (P2) — Anonymous local-private Console emits 48 unauthorized API errors / 71 console errors

**Evidence.**

- Fresh isolated production-mode stack (`local_private`, `auth_required:false`,
  `campaign_create:true`) anonymous live browser sweep: 22 surfaces rendered
  with 0 page errors/server errors, but **48 auth 401 responses** and **71
  browser console errors** (e.g. `/api/loops`, `/api/obligations/open`,
  `/api/cost/summary`, `/api/sessions`, `/api/access` under missing auth),
  plus failed-fetch stack traces.
- Same sweep after browser lab login: **0 console errors, 0 4xx/5xx**.
- Live multi-lab anonymous access is more restricted; local-private default
  should avoid noisy unauthorized background fetches or clearly prompt login.

**Impact.** Default local-first anonymous experience looks broken in devtools
and can mask real failures; console error hygiene gate in the live audit
would fail on a fresh local-private instance even though authenticated flows
are clean.

**Remediation.** Plan L-10: make background projections auth-aware/quiet when
not signed in, show one clear sign-in/create-lab CTA instead of repeated
401s, add browser assertion on console/network errors for fresh
local-private boot, and keep authenticated sweep clean.

## 4. Accepted boundaries and not-regressions

No QPU/cloud compute spend occurred. Known external/deferred boundaries remain
as recorded in `docs/quantum-chemistry-program.md` §8–9 and
[[production-completion-and-live-audit-2026-12-13]]:

- R2 strict `≤1.6 mHa` hardware target remains open at `0.193 mHa`; no new QPU
  spend without operator approval.
- D-05 second hardware modality remains deferred; only IBM live rail is wired.
- Optional chemistry adapters/packages (CASPT2/NEVPT2/SHCI/TrimCI/DMRG/AFQMC,
  TREXIO, qcelemental, QDK/Chemistry, upstream SQD/Fermions) remain absent and
  fail closed; no fake output.
- True multi-node cluster/network transport remains external; local subprocess
  workers + optional HPC command adapter are the boundary.
- PCM DMET, PCM/nonadiabatic excited-state gradients, state tracking, nuclear
  quantum/SQD sampling remain fail-closed.
- Visual-regression baseline approval and manual screen-reader sign-off remain
  operator/external; automated Playwright WCAG audit passed.
- No special-purpose `dev-docs/` evidence is cited here; the running test
  outputs were collected in disposable audit state outside the repository.

## 5. Verification commands (representative)

```bash
# Live posture (exit 1 expected due F-03)
bash scripts/local-deployment-check.sh --expect-single-lab

# Live backup freshness
docker exec kubona-prod-backup-1 kubonad backup-status --dir /backups --max-age 26h

# Isolated production-mode real stack
/tmp/kubona-audit/supervise.sh   # real bridge + kubonad + gateway + console

# Real pipeline and browser suites
KUBONA_BASE_URL=http://127.0.0.1:18080 KUBONA_API_TOKEN=... \
  platform/.venv/bin/python scripts/kubona_pipeline_e2e.py
cd platform/console && \
  LIVE_AUDIT_DIR=/tmp/kubona-audit/browser-auth \
  KUBONA_CONSOLE_URL=http://127.0.0.1:13000 E2E_OPERATOR_TOKEN=... \
  pnpm exec playwright test e2e/live-audit.spec.ts

# A11y and live copilot scenarios
KUBONA_CONSOLE_URL=http://127.0.0.1:13000 \
  pnpm exec playwright test e2e/a11y.spec.ts
KUBONA_CONSOLE_URL=http://127.0.0.1:13000 E2E_OPERATOR_TOKEN=... E2E_LIVE_LLM=1 \
  pnpm exec playwright test e2e/real-experiment.spec.ts \
  -g 'live copilot|operator runs an H2 VQE|operator proves a BB|Mission Control shows'

# Contract/structural gates on current tree (passed)
python3 scripts/repo-counts.py --check
python3 scripts/wiki-lint.py --strict
python3 scripts/skill-lint.py --strict
```
