---
type: concept
name: Docker Desktop E2E close-out (2026-11-30)
date: 2026-11-30
updated: 2026-12-17
tags: [audit, e2e, docker, research, autoresearch, manuscript, plan]
sources: [source-architecture-paper]
status: tracked
---

# Docker Desktop E2E close-out — 2026-11-30

> ⚑ **Runner update (supersedes the 1.3.3 references below):** the autoresearch
> runner was upgraded from `kubona-quantum-runner:1.1.0` (Qiskit 1.3.3) to
> **1.2.0** (Qiskit 2.6.2) in the subsequent framework/SDK audit. See
> [[framework-sdk-audit-2026-11-30]]. The 1.1.0 rows remain the historical
> Docker Desktop audit trail.
>
> ⚑ **Cross-platform update (2026-12-17):** the `runc` fallback on direct
> Docker Desktop still stands as an explicit development-only path, but the
> supported macOS/Windows isolation profile now runs the same Compose stack in
> a Linux VM (Lima/Colima on macOS, dedicated WSL2 on Windows) with Docker
> Engine + gVisor `runsc`. See [[cross-platform-sandbox-hosts]] and
> `scripts/sandbox-host-check.sh`.

> **Scope.** Finish the end-to-end verification on Docker Desktop after the earlier
> Colima run, with RAM-safe operation; investigate the research 52/54
> Docker-in-container checks and the `pkg/autoresearch` host-fallback test; identify
> gaps and update the implementation plan. No QPU spend; no push.

## 1. Environment and RAM

| Item | Value |
|---|---|
| Docker Desktop | 29.9.3, Linux 29.5.x VM, **10.4 GB** memory limit |
| Host RAM | 137 GB |
| Colima VM before stop | **50.7 GB resident** (39.6% of host); `colima` CLI was unusable because the host `mck` passwd record is missing (uid 506) |
| Action | stopped the Colima VM/hostagent/usernet; free pages recovered; Docker Desktop left running |
| Stack | rebuilt on Docker Desktop from HEAD `1ecf9cc5`; final kubonad after the verifier/harness fixes is `eb594baf` |
| Health | `commit=eb594baf`, `built_at=2026-11-30T23:05:28Z`, status healthy; capabilities 200 |
| Sandbox | `sandboxd` + `runc` development fallback, read-only/net-none/cap-drop container; reported honestly as `runtime=runc`, not gVisor |

Docker Desktop BuildKit could not resolve `auth.docker.io` and the macOS
`desktop` credential helper returned `-50`. The working build path was the
**legacy builder** (`DOCKER_BUILDKIT=0`) with a clean `DOCKER_CONFIG` (copy of
`~/.docker/config.json` with `credsStore`/`credHelpers` removed) and
`--network host`. The console build succeeded; kubonad and bridge were rebuilt
with this path.

## 2. Results on Docker Desktop

| Gate | Result |
|---|---|
| Full Playwright UI suite | **54 passed / 0 failed** (5.2 min), including the live agent tests |
| Research kernel | **54 passed / 0 failed / 0 skipped** (host runner) |
| Full research pipeline | **26 passed / 0 failed** (after the verifier fix) |
| Security / QEC / lab / SSE | **39 passed / 0 failed / 0 gaps** |
| Resilience / spend gate | **22 passed / 0 failed / 0 gaps** |
| `go test ./pkg/autoresearch` | pass (36 s, sandbox image) |
| Autoresearch live loop | runner `available:true`; 2 steps; `decision: discard`, metrics 5.9139; **consumed $0.0013998 preserved after stop**; no crashes |
| QEC mission | `reproduced` (LER 0.05/0.056, d_circ 5), signed report |
| Experiment mission | `committed 1.0 / measured 0.0`, signed report |
| Manuscript | verify 24/24 numbers, 0 blocking; signoff 200; deposit staged |
| Health / capabilities | healthy; capabilities 200 |

The Docker Desktop UI run is the first **54/54** full-suite result; the earlier
Colima run was 53/54 with an order-dependent spin-chain failure. The
spin-chain test passes on Docker Desktop; test-order isolation remains a
guardrail item.

## 3. Root causes and fixes

### 3.1 Research 52/54 was a test-runner issue, not a product failure

The two failing checks (`artifact hash verification`, `containerized
reproduction execution`) call the host `docker` CLI and `docker exec`. The
earlier run executed the research script **inside a bridge container without
a Docker socket/CLI**. On the Docker Desktop host the same script passes
**54/54**: the API verifies the in-container artifact hash and the Python
worker runs the reproduction container.

`scripts/research_e2e.py` now detects a missing Docker CLI and **skips** those
two checks with a clear reason instead of failing; the host/CI runner must
have Docker. The API `reproduce_run` gate remains optional and fail-closed by
design.

### 3.2 Autoresearch host-fallback test: Docker is the prerequisite

`TestCorrectnessRegressionHarnessEvaluation` uses the correctness harness,
which imports **qiskit 1.3.3** from the pinned runner image. When Docker is
unavailable the runner falls back to the host Python; this host's venv has
qiskit 2.6.2 and the parse stage emits no fenced payload. With Docker Desktop
running, the test uses the pinned image and **passes** (3.9 s); the whole
`pkg/autoresearch` package passes in 36 s. The test now **skips with the exact
reason** when Docker is unavailable, instead of reporting a false failure.
Host fallback with qiskit 2.x remains unsupported; the sandbox is the
production path.

### 3.3 New defect: short job IDs were parsed as scientific numbers

The pipeline's manuscript cited job short IDs in `\texttt{533693e9}` and full
UUIDs in provenance receipts. The number verifier treated `533693e9` as
`5.33693e14` (scientific notation) and produced **5 blocking findings**;
`verify` returned a report but signoff refused (`evidence_verification_failed`).
This was a real verifier false positive, not a manuscript fabrication.

Fix in `pkg/verify/numbers.go`:
- remove `\texttt{...}`, `\seqsplit{...}`, and `\verb{...}` contents before
  extracting numbers (identifiers/code, not measured prose);
- skip bare 8+ character hex tokens that contain a letter and no decimal point
  (`533693e9`, `eaa01dc3`), while still accepting decimal scientific values
  such as `5.33693e14`;
- regression tests for both cases.

Result: verify **24 checked / 24 matched / 0 blocking**; signoff and deposit
pass; pipeline **26/26**. The pipeline's verification gate now also asserts
`summary.blocking == 0`, so a future verifier false positive fails earlier.

### 3.4 New honesty defect: harness API advertised gVisor while running runc

`/api/autoresearch/harnesses` hardcoded `sandboxd/gVisor runsc` even when the
sidecar ran the documented `runc` development fallback. The response now
reports the actual `runtime` and a `security` string that says
`sandboxd/runc development fallback ... no gVisor kernel boundary`. The
kubonad service receives `KUBONA_SANDBOX_RUNTIME` from the sandbox overlay.

### 3.5 Docker Desktop Playwright requires a localhost proxy

The macOS host cannot run Playwright: Node's `os.userInfo()` fails with
`uv_os_get_passwd ENOENT` because the host user record is missing. A
Playwright container can reach the console, but its browser's
`http://host.docker.internal:8080` is rejected by the API's **host
allowlist** (403). The working pattern is:

1. console runtime config `KUBONA_CONSOLE_API_URL=http://localhost:8080`;
2. a tiny Node proxy in the Playwright container listening on
   `127.0.0.1:3000` and `127.0.0.1:8080`, forwarding to
   `host.docker.internal` while **preserving the original `Host` header**
   (`localhost:...`);
3. run the suite with `KUBONA_CONSOLE_URL=http://localhost:3000`.

This produced the 54/54 run. The proxy command should become
`scripts/playwright-docker.sh`.

## 4. Gaps, missing functionality, and enhancements

| ID | Gap | Severity | Improvement |
|---|---|---|---|
| D1 | Docker build depends on a manual legacy-builder + clean-config workaround (BuildKit DNS / `desktop` credential helper) | P2 | Add `scripts/docker-build.sh` that builds kubonad/bridge/console with `DOCKER_BUILDKIT=0`, a clean config, `--network host`, and injected `COMMIT`/`BUILT_AT`; CI/build docs use it |
| D2 | Colima VM can hold ~50 GB and its CLI can fail (host uid 506 passwd missing); no guard | P1 (operational) | Add a RAM/VM guard: detect `limactl`/`Virtualization.VirtualMachine` and stop Colima before Docker Desktop; document the recovery commands |
| D3 | Playwright cannot run on the macOS host (Node userInfo ENOENT) and `host.docker.internal` hits the API host allowlist | P2 | Add `scripts/playwright-docker.sh` with the localhost proxy and `--add-host`; document the host-allowlist reason |
| D4 | Research Docker-dependent checks have no runner guard | P2 | Done: skip with a reason when Docker is absent; document that the host/CI runner needs Docker; API reproduction remains optional/fail-closed |
| D5 | Autoresearch host fallback requires qiskit 1.3.3; qiskit 2.6 fails the harness | P2 | Done: skip guard with the exact reason; production sandbox path is the requirement. Optionally make the harness qiskit-2 compatible |
| D6 | Verifier false positive on short hex/job IDs | P1 | Done: code-command scrub + hex-ID filter + regression tests; pipeline gate asserts `blocking == 0` |
| D7 | Harness API overclaimed gVisor while running runc | P2 | Done: actual `runtime` + honest `security` string |
| D8 | No secure product-path containerized reproduction through `sandboxd` | P3 | Add a `sandboxd`-backed reproduction executor (the API path is optional today); keep host-worker path documented |
| D9 | Nightly scenario gate and hardware canary | P2 / blocked | Wire the nightly Docker Desktop suite; hardware remains QPU-spend blocked |
| D10 | UI full-suite order dependence (Colima spin-chain) | P3 | Keep the test's budget pin; add a clean-lab/session reset or serialized fixture so the suite is order-independent |
| D11 | Docker Desktop 10.4 GB VM is tight for a no-cache bridge build | P3 | Document a 12–16 GB build headroom or build on Colima with a RAM guard |

## 5. Implementation plan (D1–D11)

### D1 — Reproducible Docker build (0–1 day)
Create `scripts/docker-build.sh`:
- `COMMIT=$(git rev-parse --short HEAD)`, `BUILT_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)`;
- copy `~/.docker/config.json` to a temp `DOCKER_CONFIG`, remove
  `credsStore`/`credHelpers`, set `currentContext` from `DOCKER_CONTEXT`;
- `DOCKER_BUILDKIT=0 docker build --network host ...` for kubonad, console,
  bridge; fail on any non-zero exit.
**Acceptance:** clean build from HEAD on Docker Desktop and Colima; health
shows the injected commit; documented in `docs/local-deployment.md`.

### D2 — RAM/VM guard (0–1 day)
Add `scripts/ensure-docker-ram.sh` / documented commands:
- detect Colima VM (`limactl`, `com.apple.Virtualization.VirtualMachine`) and
  stop it before Docker Desktop; verify free memory;
- never kill Docker Desktop's VM; never delete volumes.
**Acceptance:** running the guard with both environments leaves Docker Desktop
healthy and frees the Colima VM; volumes remain.

### D3 — Playwright Docker runner (0–1 day)
Add `scripts/playwright-docker.sh` with the localhost proxy (preserve `Host`),
`--add-host`, `KUBONA_CONSOLE_API_URL=http://localhost:8080`, and the
`E2E_OPERATOR_TOKEN`/`E2E_LIVE_LLM` envs.
**Acceptance:** 54/54 on Docker Desktop from a cold container; no host
Playwright requirement.

### D4 — Research runner guidance (0–1 day)
Document the host/CI Docker requirement; keep the Docker-less skip guards.
**Acceptance:** 54/54 on a Docker host; a Docker-less run reports **0 failed,
2 skipped** with the exact reason.

### D5 — Autoresearch test guard (done)
Skip when Docker is absent; keep the sandboxed test as the production check.
**Acceptance:** `go test ./pkg/autoresearch` passes with Docker and skips with
a reason without it.

### D6 — Verifier identifier fix (done)
Code-command scrub, hex-ID filter, regression tests, pipeline `blocking == 0`.
**Acceptance:** 24/24 numbers, signoff/deposit, pipeline 26/26.

### D7 — Harness runtime honesty (done)
Actual `runtime` and `security` in `/api/autoresearch/harnesses`.
**Acceptance:** Docker Desktop runc shows the fallback string; runsc shows gVisor.

### D8 — Sandboxd reproduction executor (1–2 weeks, optional)
Route `KUBONA_RESEARCH_REPRO_ENABLE=1` reproductions through the sandboxd
sidecar instead of the Docker socket in kubonad.
**Acceptance:** API reproduction runs in a read-only, net-none, cap-drop
container with an explicit manifest; no Docker socket in kubonad.

### D9 — Nightly gate / hardware (ongoing)
Add a nightly Docker Desktop workflow for the 54-test UI + 26 pipeline + 54
research + 39 complex + 22 resilience; hardware canary stays blocked until
QPU spend is approved.

### D10 — UI test isolation (1 day)
Run the spin-chain test with a fresh lab and a pinned session autonomy policy
(or reset it in the fixture) so the full suite is order-independent.
**Acceptance:** repeated full suite runs are 54/54 regardless of order.

### D11 — Build headroom (documentation)
Document 12–16 GB Docker Desktop memory for a no-cache bridge build, or use
Colima with the D2 guard.

## 6. Verification evidence

```
UI (Docker Desktop, proxy):        54 passed (5.2m)
research_e2e.py (host):            54 passed, 0 failed, 0 skipped
kubona_pipeline_e2e.py:            26 passed, 0 failed
scenario_e2e_complex.py:           39 passed, 0 failed, 0 gaps
scenario_e2e_resilience.py:        22 passed, 0 failed, 0 gaps
go test ./pkg/autoresearch:        ok (36s)
go test ./pkg/verify:              ok
QEC mission:                       reproduced, signed
Experiment mission:                committed 1.0 / measured 0.0, signed
Autoresearch loop:                 2 steps, metric 5.9139, consumed $0.0013998 preserved
Health:                            eb594baf / 2026-11-30T23:05:28Z, healthy; capabilities 200
```

Known limits: no QPU spend; full OAI Lean 4.36 tree / `RadialMoments` remains a
separate program; the Docker Desktop UI run used the localhost-proxy container
pattern; the API research reproduction path stays optional and fail-closed.
