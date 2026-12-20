---
type: concept
name: Live Audit Remediation Plan — 2026-12-20
date: 2026-12-20
updated: 2026-12-20
tags: [plan, audit, remediation, mcp, chemistry, deployment, local-first]
sources: [source-architecture-paper, source-gap-analysis-plan]
status: tracked
---

# Live Audit Remediation Plan — 2026-12-20

**Source report:** [[live-functional-audit-2026-12-20]]. This is the
implementation plan derived from that audit's live, non-mocked findings. It
supersedes no existing adopted decision; it adds the concrete work needed to
make the currently advertised production surfaces truthful and operable.

**Goal:** every live surface that claims to work either works end-to-end under
real production-mode conditions or fails closed with a clear typed reason.
No claim, test, or doc may be closed by weakening a check.

## 1. Priority and sequence

| Wave | Workstreams | Objective | Exit criteria |
|---|---|---|---|
| **A — Trust and availability** | L-01, L-02, L-03, L-04 | Make MCP tools usable, fix chemistry contract failures, restore a truthful deployment posture | Production-mode HTTP MCP tool calls pass with least-privilege scopes; token renewal survives >24 h; protocol-check and MLIP work through real HTTP; live deployment passes `local-deployment-check.sh --expect-single-lab` (or explicit recorded multi-lab decision) on a pinned green build |
| **B — Local-first and scientific truth** | L-05, L-06, L-07, L-08 | Align claim policy, local LLM path, OpenAPI contracts, and hardware fidelity reads | SQD/SKQD result semantics consistent across backend/Console/publication; host local LLM reachable in Compose; all chemistry routes in OpenAPI with CI coverage; `/api/fidelity` never ADMITs stale calibration and backend aliases resolve |
| **C — UX and enablement** | L-09, L-10 | Make fresh installs self-explanatory and quiet | Eval/routing readiness is explicit; anonymous local-private browser sweep has zero 401/console errors or one clean sign-in gate |
| **D — Existing external blockers** | (tracked in existing plans) | Keep honest boundaries | No work starts without operator approval/evidence; no QPU spend |

## 2. Work packages

### L-01 (P0) — Make production MCP gateway authorization match tool scopes

**Findings:** F-01. **Files:** `platform/kubona/mcp/outbound_auth.py`,
`platform/kubona/security/policy.py`, `platform/kubona/mcp/gateway.py`,
`platform/kubona/mcp/servers/_mount.py`, compose/env docs, tests.

**Changes.**

- Give the proxy service principal (or per-profile service principals) the
  least-privilege scopes actually required by mounted tools, e.g.
  `science:read`, `science:write`, `science:execute`, `crypto:read`,
  `execution:read`, `execution:submit`, `cost:read`, `cost:manage`,
  `providers:read`, `provenance:read`, `provenance:write`, `world:read`,
  `world:write`, `control:read`, `control:manage`, `literature:read`, or
  explicitly map the service role to the policy engine without weakening
  production wildcard rules for arbitrary tokens.
- Keep profile scoping (`science`, `read-only`, `governance`, `ops`, `world`,
  `all`) least-privilege where possible; do not grant broad scopes to an
  unauthenticated or unrelated caller.
- Add a real integration test that starts the production-mode gateway against
  the real SQLite token/principal store and invokes representative tools from
  every server profile (at least one read and one write/submit path per server),
  asserting success or an explicit expected refusal—not `lacks scope`.

**Acceptance.**

- Fresh production-mode `/mcp?profile=all` `tools/call` on
  `science/get_classical_anchor`, `science/screen_chemistry_safety`,
  `crypto_audit/policy_summary`, and `execution/list_provider_registry` succeeds
  with the auto-provisioned service credential.
- `tools/call` on a tool outside the chosen profile/scope still fails closed.
- Static-token production behavior stays disabled unless
  `KUBONA_ALLOW_STATIC_API_TOKEN=1` break-glass is explicitly set, and
  wildcard operator scopes remain refused by default production policy.

### L-02 (P0) — Add background MCP service-token rotation and renewal

**Findings:** F-01. **Files:** `platform/kubona/mcp/outbound_auth.py`,
`platform/kubona/run.py`, `platform/kubona/mcp/http_gateway.py`, health/ops
metrics, tests.

**Changes.**

- Add a lightweight background renewal loop (or per-request refresh hook in the
  gateway's auth provider) that rotates `mcp_service_token.json` before its
  expiry margin (e.g. every 15 min or at 50% TTL), preserving 0600 permissions
  and atomic replace.
- Ensure the verifier/auth provider reads the current token file/principal
  store on each verification or reloads after rotation, so rotation does not
  invalidate the live process; revoked/suspended principals must still fail
  closed immediately and never be re-issued.
- Expose token expiry/principal health in `/api/ops` or gateway health (no
  secrets), and add a real clock-advance/timeout test (fake clock allowed only
  for clock control; real store/gateway) proving calls work beyond original TTL.
- Operational fix: after landing, restart the MCP service so the live expired
  token is replaced, and assert `tools/call` works on the running Compose
  stack without exposing the token.

**Acceptance.**

- A production-mode gateway process running with a short-TTL token rotates
  automatically, rejects the old token, and continues to authorize tools.
- A suspended/revoked principal causes fail-closed refusal, not auto-recreation.
- Live token age/expiry is observable; no default deployment expires into 401.

### L-03 (P0/P1) — Fix chemistry bridge response-envelope contracts

**Findings:** F-02. **Files:** `platform/bridge/server.py`,
`platform/kubona/chemistry/consistency.py`, `platform/kubona/chemistry/mlip.py`,
`platform/core/pkg/api/chemistry_artifacts.go`,
`platform/core/pkg/api/chemistry_operations.go`, MCP science tools, tests.

**Changes.**

- Make the bridge/Go contract explicit and uniform for chemistry internal
  results: either every chemistry runner returns a boolean `success`, or the
  bridge normalizes `ok`→`success` only for declared internal kinds with a
  closed allowlist. Do not silently infer success for unknown kinds.
- Return the documented `200` check envelope for `POST /api/chemistry/protocol-check`
  (consistent and inconsistent protocol results, `ok`/`consistent`/`allowed`/
  `protocol_diff`), while preserving auth/body/cap errors as 4xx. Ensure
  `fail-closed` protocol mismatch remains visible to callers.
- Make `POST /api/chemistry/mlip-screen` return a `200` result for valid
  requests, preserving `advisory_only`, `anchored=false`, `claimable=false`,
  model hash, predictions; typed invalid requests still map to `400`/`4xx`.
- Add a real bridge-process integration test (not a fake bridge): real gRPC/UDS
  `RunExperiment` → Go HTTP route → response for both endpoints, plus MCP tool
  calls through production-mode gateway after L-01/L-02.

**Acceptance.**

- Real `POST /api/chemistry/protocol-check` with consistent points returns 200
  with `ok:true`, `consistent:true`; inconsistent points return 200 with
  `ok:false`, `protocol_diff.requires_approval:true`.
- Real `POST /api/chemistry/mlip-screen` with valid H2 graphs returns 200 with
  predictions, `advisory_only:true`, `claimable:false`.
- MCP `check_active_space_consistency` and `fit_chemistry_mlip` pass through a
  real production-mode gateway.

### L-04 (P1) — Reconcile live deployment state and release to a green commit

**Findings:** F-03. **Files/ops:** live Compose state, `.env`, deployment docs,
release runbooks; no code changes required unless tests uncover drift.

**Changes.**

- Operator decision required: (a) clean single-lab reset via documented backup
  then `scripts/reset-compose-state.sh --yes` / reset procedure, or (b)
  explicit recorded acceptance of `multi_lab` with `--allow-multi-lab` and
  updated operator notes. Preferred local-private default is (a) after
  preserving any real operator data/publications off-volume.
- Pin and deploy a green current `develop` commit (or a reviewed release tag)
  with updated images; record exact commit in `/api/health`.
- Stop pointing any E2E/audit script at the live ledger; use
  `scripts/e2e-isolated.py` or an isolated Compose project/volume. Add a
  preflight warning/guard when the live ledger holds test-lab patterns or when
  `KUBONA_SINGLE_LAB=1` mismatches the store.
- After deployment run: `local-deployment-check.sh --expect-single-lab`,
  health/readiness, backup freshness, and a small zero-spend live smoke.

**Acceptance.**

- Live `/api/access` reports the declared mode accurately (`local_private` if
  single-lab), `/api/health/commit` matches the deployed reviewed commit, and
  `local-deployment-check.sh` exits 0 under the chosen documented policy.
- At least one fresh real user flow (lab create/login → VQE/chemistry →
  manuscript/bundle as applicable) passes on the updated stack.
- E2E never creates labs in the production state volume.

### L-05 (P1) — Unify offline SQD/SKQD claim policy and publication build checks

**Findings:** F-04. **Files:** `platform/kubona/chemistry/sqd_pipeline.py`,
`platform/kubona/chemistry/skqd.py`,
`platform/kubona/chemistry/publication.py`,
`platform/console/src/lib/chemistry.ts`,
`platform/console/src/components/surfaces/ChemistryStudio.tsx`,
schemas/tests/docs/skills.

**Changes.**

- Decide the evidence-class policy with the operator/maintainer: offline
  simulator SQD/SKQD results should be `measured:true` only if genuinely
  measured simulation and `claimable:false` until an independent/hardware or
  approved claim gate says otherwise. If a different rule is chosen, encode it
  in one shared policy source used by Python, Go, TS decoder, publication, and
  tests—never duplicate lists.
- Align backend outputs, Console decoder, publication verifier, experiment
  schema, skills, and plan docs to that single policy.
- Make `build_chemistry_publication_bundle` self-check the bundle with the same
  verifier or reject forbidden claimable results before returning; never mint
  a bundle that its own verifier rejects.
- Add a browser-level Chemistry Studio SQD flow (real backend result) proving
  the result renders and labels claim status correctly, and a publication
  build→verify test from the same real result.

**Acceptance.**

- Real `sqd_offline` H2 result through API → Chemistry Studio decoder →
  publication build → verify has one consistent claim status and succeeds or
  refuses at the first point with a typed reason, never an incoherent
  build-accepted/verify-rejected sequence.
- No duplicate advisory-kind lists drift between Python/TS; a shared contract
  test fails if they differ.

### L-06 (P1) — Make the local-first LLM path work in the Compose topology

**Findings:** F-05. **Files/ops:** `.env` defaults, `docs/local-deployment.md`,
`platform/core/pkg/llm/discover.go`, provider configs, Kubernetes/compose
network docs, maybe host-side Strata config not in repo.

**Changes.**

- Choose the supported Compose transport for the local engine: e.g. configure
  Strata/oMLX to accept container host-header/origin on an isolated interface,
  run a host-side loopback bridge/sidecar, or document/expose a host network
  endpoint with authentication. Do not silently weaken local security.
- Make `/api/llm/discover` probe configured provider base URLs (including
  `host.docker.internal` / custom ports) and report per-probe HTTP status/typed
  reason (e.g. `host_rejected_403_bad_host`) instead of an empty `servers: []`.
- Align `.env.example`/`docker compose` defaults: if the stock local engine is
  Strata at 47831, document it clearly; if oMLX is preferred on macOS, provide a
  reachable base URL and preflight check. Add doctor/preflight warning when the
  configured local provider is unreachable while cloud fallback is active.
- Add a real Compose + local-provider smoke test (no cloud LLM) and a fallback
  test proving fail-closed behavior when local is unreachable and cloud is not
  explicitly enabled.

**Acceptance.**

- On a supported local install, `/api/llm/discover` reports the live local
  engine and a local `/api/llm/test` call succeeds without cloud egress.
- In Compose, unreachable local provider yields a specific actionable
  diagnostic, not silence; configured supported local path succeeds.
- Cloud egress remains blocked when air-gapped and local outages fail closed
  transparently.

### L-07 (P2) — Publish all chemistry routes in OpenAPI and close the contract gate

**Findings:** F-06. **Files:** `platform/contracts/console-openapi.json`,
`platform/core/pkg/api/openapi` generator/handlers, route policy,
`platform/console/src/lib/generated/openapi.ts`,
`scripts/console-contract-inventory.py`, `scripts/console-openapi.mjs`,
`scripts/contract-surfaces-check.sh`, docs.

**Changes.**

- Add request/response JSON schemas and paths for all 25 registered chemistry
  operations (and keep `/api/chemistry/admet`), using the canonical
  `ChemistryProblem v1`/result envelope schemas where applicable. Distinguish
  bearer-gated compute routes from public reads/ADMET.
- Include dynamic `postChemistryJson` calls in console contract inventory (or
  replace them with generated operation wrappers) so `0 unmodeled` is truthful.
- Add CI gate comparing every registered bearer/public route in
  `route_policy.go` + `server.go` to served OpenAPI paths (with an explicit
  reviewed exemption list only for non-OpenAPI system routes such as metrics
  or websocket/SSE endpoints).
- Regenerate UI/client types/docs and refresh counts if paths/operations change.

**Acceptance.**

- Served `/api/openapi.json` and `platform/contracts/console-openapi.json`
  include every chemistry route with valid schemas.
- A deliberately omitted new chemistry route causes contract CI failure.
- Console contract inventory reports truthful counts with chemistry dynamic
  paths modeled; docs/repo-counts updated.

### L-08 (P2) — Make fidelity/admission reads and hardware names truthful

**Findings:** F-07. **Files:** `platform/core/pkg/api/server.go` fidelity
handler, `platform/core/pkg/fidelity`, `platform/core/pkg/api/quantum_settings.go`,
experiment preflight/hardware handlers, docs.

**Changes.**

- `/api/fidelity` must include calibration freshness, age, source, profile
  provenance, and effective admission decision; if calibration is stale/absent
  for a hardware device, do not return `ADMIT`/`Proceed to spend authorization`
  without a stale-calibration warning and explicit blocked/needs-calibration
  status consistent with `/api/fleet`.
- Reconcile catalog device naming (`ibm_heron` logical) with actual provider
  backend IDs (`ibm_fez`, `ibm_kingston`) and make preflight/launch resolve or
  return an alias hint; update UI labels/docs/tests.
- Keep zero-spend behavior; use live read-only IBM status/backends and local
  fixtures only for allowed non-network test paths, but add real dry-run
  preflight tests for valid backend names and stale refusal.

**Acceptance.**

- With stale live calibration, `/api/fidelity?device=ibm_heron` never reports
  unqualified ADMIT/Proceed; it reports stale/blocked consistent with
  `/api/fleet`.
- Hardware preflight accepts the real provider backend names and clearly
  rejects or aliases the logical catalog name.
- Zero QPU spend confirmed; IBM usage unchanged.

### L-09 (P2) — Make LLM role-routing readiness explicit and bootstrappable

**Findings:** F-08. **Files:** `platform/core/pkg/api` LLM evals/routes,
`platform/kubona` eval cards/CLI, onboarding checklist, docs/skills.

**Changes.**

- Decide whether a fresh install ships deterministic baseline eval cards for
  supported roles or exposes an explicit operator command/API to run a bounded
  eval; document the exact path.
- Return typed readiness (`needs_evaluation`, required role/provider/model,
  remediation) instead of bare 404; show it in onboarding/LLM settings without
  claiming routed readiness before evaluation.
- Add a real eval-generation smoke path using the cloud NVIDIA provider when
  opted in (or local provider when available) with cost bounded and no QPU
  spend.

**Acceptance.**

- On a fresh install, readiness clearly states eval requirement; after running
  the documented bounded eval, `/api/llm/route` returns a real measured route.
- No fake/seeded fabricated eval scores: cards come from real bounded runs or
  are clearly absent.

### L-10 (P2) — Quieten anonymous local-private Console fetches and cover the fresh boot

**Findings:** F-09. **Files:** `platform/console/src` data hooks/projections,
`e2e/anonymous.spec.ts`, `e2e/live-audit.spec.ts`, auth gating UI.

**Changes.**

- Gate auth-required background projections (`/api/loops`,
  `/api/obligations/open`, `/api/cost/summary`, `/api/sessions` where private,
  etc.) on a signed-in/operator-capable context, or surface one clear sign-in
  action; avoid repeated 401 fetches and console errors on fresh local-private
  boot.
- Ensure `/api/access` is fetched once and respected by panels; avoid
  duplicate unauthorized calls during hydration.
- Extend the real browser live-audit script to assert zero unexpected 401 /
  console errors on a fresh local-private stack (while allowing zero-error
  authenticated sweep), and keep manual/visual/a11y gates intact.

**Acceptance.**

- Fresh local-private anonymous browser sweep has zero unexpected 401/console
  errors and still renders all required surfaces/tabs with clear sign-in CTAs.
- Authenticated sweep remains 0 errors across all surfaces.

### L-11 (P2) — Doc/count drift cleanup and isolated-audit reproducibility

**Findings:** F-06/F-09 adjacent drift observed (e.g. `README.md` one section
says 69 MCP tools while the current catalog is 96; `docs/repo-counts.md` and
badges must be regenerated after this audit; `docs/README.md` dated-note policy
vs existing docs records). **Files:** `README.md`, `docs/repo-counts.md`,
`docs/README.md`/links, skills/contract docs.

**Changes.**

- Refresh generated counts (`python3 scripts/repo-counts.py --write`) after
  adding this report/plan; update README capability counts where historical
  text conflicts with current catalog.
- Keep audit scratch artifacts outside the repo; document how to reproduce
  with isolated state (`scripts/e2e-isolated.py` and real bridge/console).
- Ensure skills/docs describe the production MCP scope/rotation requirement
  after L-01/L-02.

**Acceptance.**

- `repo-counts --check`, `wiki-lint --strict`, `skill-lint --strict`,
  CBOM check, console contract/OpenAPI checks, toFixed/bundle budgets pass on
  the final commit.
- No conflicting tool/route counts in current docs.

## 3. Verification gate for landing

Every work package lands with tests that exercise the real path it changes,
plus the repository gates:

```bash
# Backend/Go/Python real-path integration
go test ./...                                  # in platform/core
pytest tests/...                               # real bridge/process tests for changed lanes
python3 scripts/repo-counts.py --check
python3 scripts/wiki-lint.py --strict
python3 scripts/skill-lint.py --strict
python3 scripts/cbom/generate_cbom.py --check
scripts/contract-surfaces-check.sh

# Console / browser
cd platform/console
pnpm exec tsc --noEmit
pnpm exec eslint --max-warnings=0 <changed files>
pnpm build
pnpm exec playwright test e2e/live-audit.spec.ts e2e/a11y.spec.ts \
  e2e/real-experiment.spec.ts
node scripts/console-bundle-budgets.mjs
node scripts/console-tofixed-ratchet.mjs --check
```

Production acceptance additionally requires:

1. Hosted CI and Console E2E green on the exact pushed `develop` commit.
2. Live Compose stack rebuilt/released to that commit and passing the chosen
   single-lab/multi-lab deployment policy.
3. Real production-mode MCP `tools/call` smoke (including after rotation).
4. Real browser fresh local-private + authenticated smoke with zero unexpected
   errors.
5. Zero QPU/cloud spend unless separately approved; IBM usage status recorded
   before/after.

## 4. Carried-forward external/operator blockers (do not close by coding alone)

- **R2 strict `≤1.6 mHa`** remains open at **0.193 mHa**; no new QPU spend
  without operator sign-off ([[hardware-validation-r2-2026-11-25]],
  [[ibm-heron-hardware-readiness-2026-12-14]]).
- **D-05 second hardware modality** remains deferred; only IBM is live-wired.
- **Optional chemistry adapters/datasets**: CASPT2/NEVPT2/SHCI/TrimCI/DMRG/AFQMC,
  TREXIO, qcelemental, QDK/Chemistry, upstream SQD/Fermions remain absent and
  fail closed; licensed external datasets/curated materials DB require operator
  approval and independent convergence validation.
- **True multi-node/network transport** and shared-filesystem scheduling remain
  external infrastructure; local subprocesses + HPC command adapter are the
  boundary.
- **PCM DMET, PCM/nonadiabatic excited-state gradients, state tracking,
  nuclear quantum/SQD sampling** remain fail-closed/unimplemented.
- **Visual-regression baselines, manual VoiceOver/NVDA sign-off**, external
  tier-2 benchmark publication, external signed-bundle deposit, and
  `N-01…N-06` independent evidence remain external/operator/evidence steps.
- **Public/tier-2 claims:** no “first-in-history” or quantum-advantage claim
  until evidence gates pass ([[quantum-advantage-realism]],
  [[production-completion-and-live-audit-2026-12-13]]).

## 5. Definition of done

The audit remediation is complete only when:

- L-01–L-10 acceptance tests are in the repository and green on hosted CI.
- The live production stack is on a reviewed commit whose posture matches the
  operator's declared mode, with zero test-lab pollution and working backup.
- A real production-mode MCP tool call and rotation test pass; all 96 tools are
  authorized per profile or explicitly least-privilege refused outside profile.
- The chemistry API envelope, SQD/SKQD claim policy, OpenAPI, fidelity reads,
  and Console fresh-boot behavior match this report.
- The carried-forward external blockers remain explicitly listed and
  unclaimed, with no QPU/cloud spend except operator-approved attempts.

## 6. Execution status (2026-12-20)

- **L-01/L-02 (MCP scopes + rotation):** `agp_mcp_gateway` receives core
  `api:read`/`api:write` plus the explicit union of `TOOL_SCOPES` (no
  wildcard); active legacy principals upgrade atomically, suspended/revoked
  fail closed; `kubona.run serve-gateway` starts the background token rotator
  and `/health` exposes non-secret expiry/status. Tests:
  `platform/tests/test_agent_principals.py`,
  `platform/tests/test_live_audit_gateway.py`.
- **L-03 (bridge chemistry envelopes):** real bridge returns `success:true`
  for completed protocol-check (matching and mismatch `protocol_diff`) and
  MLIP screening; malformed inputs remain typed refusals. Tests:
  `test_chemistry_bridge_live.py`, real-process Go
  `platform/core/pkg/api/chemistry_real_bridge_test.go`, and production
  gateway MCP calls in `test_live_audit_gateway.py`.
- **L-05 (claim policy/publication):** shared
  `platform/contracts/chemistry-claim-policy-v1.json` drives Python and the
  generated TS mirror; offline SQD/SKQD are `claimable:false`, publication
  builder self-verifies, real `run_offline_sqd` build→verify test passes.
- **L-06 (local LLM):** Go transport rewrites `Host` to `localhost:<port>`
  only for `host.docker.internal`; discovery reports per-probe
  `http_status`/`reason`; doctor probes the active local engine and reports
  unreachable/HTTP-403 details; cloud fallback remains opt-in fail-closed.
  Tests: `pkg/llm` alias/outage tests, `test_live_audit_local_llm.py`,
  `LLMSettings.component.test.tsx`.
- **L-07 (OpenAPI):** 27 chemistry routes plus server-only routes documented
  via reviewed manifests; `TestRegisteredRoutesCoveredByOpenAPI` enforces
  every registered route policy method and component schema reference.
- **L-08 (fidelity/calibration):** `/api/fidelity` resolves provider backend
  aliases (`ibm_fez`/`ibm_kingston` → `ibm_heron`), reports freshness/age/
  source/version and `admission_ready`, refuses stale calibration, treats
  simulators fresh; Python provider rejects logical `ibm_heron` with a
  concrete backend hint. Tests: `fidelity_freshness_test.go`,
  `test_qiskit_provider.py`.
- **L-09 (eval readiness):** `/api/llm/route` returns typed `409
  needs_evaluation` with bounded eval command; onboarding adds `llm_eval`;
  fixed live eval to call only scored fixtures; real local-HTTP live eval test
  in `cmd/kubonad/eval_llm_test.go`; UI shows readiness.
- **L-10 (anonymous console):** protected reads (obligations/loops) defer when
  unauthenticated without bearer; `live-audit.spec.ts` adds an anonymous
  fresh local-private sweep asserting zero 401/console/5xx errors and a sign-in
  CTA, while the authenticated sweep also asserts zero errors.
- **L-11 (docs/counts):** generated `docs/repo-counts.md`, CBOM, OpenAPI,
  console inventory, skills and wiki refreshed; isolated E2E guidance
  remains `scripts/e2e-isolated.py`.
- **L-04 (live deployment):** pre-remediation state preserved before reset
  (`/Users/mck/.kubona/reset-live-audit-20261220/kubona.db`, verified backup of
  the 861 MB ledger with clean chain; full state volume archived as
  `kubona-prod_kubona-state-archive-20261220T180939Z`). The reset script
  uncovered and fixed an archive-copy permission bug (`cp -a` ran as the image's
  non-root user into a fresh root-owned volume; now runs as `--user 0:0`).
  Live stack rebuilt from `534b9bb2ab8e02c030887f3bef4f193c986d856b` (all four
  images carry the commit label), reset to a clean single-lab ledger
  (`local_private`, one `default` tenant), and `.env` active local provider
  aligned to the running Strata engine/model (`strata` /
  `qwen4-35b-a3b-compact`; no secrets exposed). Live checks passed:
  `deploy-freshness.sh` ok, `local-deployment-check.sh --expect-single-lab`
  exit 0, `/api/access` single_lab true, onboarding `launch_ready:true` with
  `llm_eval` warn, OpenAPI 299 paths / 357 operations / 27 chemistry routes,
  `/api/fidelity?device=ibm_fez` alias→`ibm_heron` REFUSE stale,
  `/api/llm/discover` finds host Strata at 47831, gateway `/health` shows
  valid rotating service token (600, 22 scopes), live MCP `tools/call`
  succeeded for `check_active_space_consistency`, `fit_chemistry_mlip`,
  `get_classical_anchor` (real bridge), `screen_chemistry_safety`,
  `policy_summary`, and `list_provider_registry`, local `/api/llm/test`
  returned `200`/`OK` at `$0.00`, and a fresh lab create/login → session →
  measured VQE (receipt, measured=true, claimable=false) → chemistry
  protocol-check/anchor → manuscript → RO-Crate flow passed before a final
  reset removed smoke data. Archive of cleanup state:
  `kubona-prod_kubona-state-archive-20261220T181215Z` and
  `/Users/mck/.kubona/reset-20261220-smoke-cleanup/kubona.db`.
