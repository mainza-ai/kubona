---
type: concept
name: Framework and SDK currency audit (2026-11-30)
date: 2026-11-30
updated: 2026-11-30
tags: [audit, dependencies, qiskit, sdk, frameworks, node, go, rust, docker, plan]
sources: [source-architecture-paper]
status: tracked
---

# Framework and SDK currency audit — 2026-11-30

> **The short answer to “why Qiskit 1.3.3?”** The platform's application Python
> rail has used **Qiskit 2.6.2** (latest) since the 2026-10-12 suite-verified
> pin. The **only** 1.3.3 pin was the separate hardened **autoresearch quantum
> runner image** (`Dockerfile.quantum-runner`), frozen on 2026-10-10 for
> sandbox reproducibility. It was not the bridge, the pipeline, the console, or
> the research worker. That image has now been upgraded to
> `kubona-quantum-runner:1.2.0` on **Qiskit 2.6.2**, and the harness/live loop
> were revalidated.

## 1. Why the 1.3.3 mentions existed

| Rail | Image / package source | Qiskit before | Evidence |
|---|---|---|---|
| Bridge / pipeline / research worker | `platform/pyproject.toml` + `platform/uv.lock`; `Dockerfile.bridge` `uv sync` | **2.6.2** | lock file; bridge import smoke |
| Host dev venv | `platform/.venv` | **2.6.2** | `platform/.venv/bin/python -c 'import qiskit'` |
| Autoresearch / code-execution sandbox | `Dockerfile.quantum-runner` → `kubona-quantum-runner:1.1.0` | **1.3.3** | the only `qiskit==1.3.3` literal in source |
| QEC runner | `Dockerfile.qec-runner` (no Qiskit) | n/a | Qiskit is not installed there |

The 1.1.0 runner was built 2026-10-10 for the LLM code-execution harness with
pins measured from that image; the comment explicitly called it a frozen
sandbox set. When the platform moved to Qiskit 2.x, the runner was not moved
with it. The Go `DefaultRunnerImage` and the Python `SANDBOX_IMAGE_DEFAULT`
both pointed at 1.1.0, so the sandbox rails (and the host-fallback harness
test) exercised 1.3.3 even though the application did not.

## 2. Changes landed in this audit

### 2.1 Quantum runner 1.1.0 → 1.2.0 (Qiskit 2.6.2)

`platform/docker/Dockerfile.quantum-runner` now pins:

| Package | Before | After | Latest |
|---|---|---|---|
| qiskit | 1.3.3 | **2.6.2** | 2.6.2 |
| qiskit-aer | 0.16.4 | **0.18.4** | 0.18.4 |
| qiskit-algorithms | 0.4.0 | 0.4.0 | 0.4.0 |
| qiskit-ibm-runtime | 0.36.1 | **0.52.1** | 0.52.1 |
| pennylane | 0.45.1 | 0.45.1 | 0.45.1 |
| numpy | 2.0.2 | **2.4.6** | 2.4.6 is latest 2.4.x (Python 3.11) |
| scipy | 1.14.1 | **1.15.3** | 1.15.3 is latest for Python 3.11 |
| matplotlib | 3.11.2 | **3.11.2** | 3.11.2 |

The QASM/Statevector/state-fidelity harness paths were executed under
Qiskit 2.6.2 before the bump (`remove_final_measurements`, `qasm2`,
`Statevector`, `state_fidelity` all work). The Go const, Python sandbox const,
compose default, docs, and tests were updated to `1.2.0`. Live evidence:

```
runner import: qiskit 2.6.2, aer 0.18.4, algorithms 0.4.0,
               runtime 0.52.1, pennylane 0.45.1, numpy 2.4.6,
               scipy 1.15.3, matplotlib 3.11.2
go test ./pkg/autoresearch: ok (34.8s)
live ansatz-search loop: step completed, metric 5.9139, no error
```

### 2.2 Main Python pins (uv.lock regenerated with uv 0.13.10)

| Package | Before | After | Latest | Note |
|---|---|---|---|---|
| qiskit | 2.6.2 | 2.6.2 | 2.6.2 | already latest |
| qiskit-aer | 0.18.2 | **0.18.4** | 0.18.4 | |
| qiskit-ibm-runtime | 0.52.1 | 0.52.1 | 0.52.1 | |
| qiskit-nature / -pyscf | 0.8.0 / 0.4.0 | same | 0.8.0 / 0.4.0 | |
| numpy (3.12+) | 2.5.3 | **2.5.5** | 2.5.5 | |
| numpy (3.11) | 2.4.6 | 2.4.6 | 2.4.6 | latest 2.4.x |
| scipy | 1.18.1 / 1.15.3 | same | 1.18.1 / 1.15.3 | marker split |
| pydantic | 2.14.3 | **2.14.4** | 2.14.4 | |
| PyYAML | 6.0.3 | **6.0.4** | 6.0.4 | |
| uvicorn | 0.54.0 | **0.55.0** | 0.55.0 | |
| grpcio | 1.85.1 | **1.86.0** | 1.86.0 | |
| httpx | 0.28.1 | **0.29.0** | 0.29.0 | |
| pyscf | 2.15.0 | **2.15.1** | 2.15.1 | |
| rdkit | 2026.9.2 | **2026.9.3** | 2026.9.3 | ADMET fixtures re-measured on 2026.09.3 (aspirin MW 180.159, cLogP 1.3101, SA 2.494, no PAINS, Soluble/High, Lipinski 0 violations; top lead Ibuprofen 0.5818) — unchanged, so `RDKIT_PINNED_VERSION` bumped |
| pulser | 1.10.0 | **1.10.1** | 1.10.1 | |
| langgraph | 1.2.22 | **1.2.24** | 1.2.24 | |
| quimb | 1.10.0 | 1.10.0 | 1.16.0 | **blocked** (see §3) |
| mcp, starlette, protobuf, pytket, pyquil, dimod, qldpc, stim, pymatching, highspy, rustworkx, pytest stack | current | current | current | latest verified |

The bridge image was rebuilt with the new lock; **pipeline 26/26** and the
research worker's 52 non-Docker checks pass (the 2 Docker-CLI checks are
skipped in a Docker-less bridge container; the host run was 54/54).

### 2.3 Console / Node

| Item | Before | After | Latest | Note |
|---|---|---|---|---|
| Node base | 22.23.5 | **24.22.3 LTS** | 26.13.1 current / 24 LTS | production LTS choice; CI `node-version` 24 |
| next / react / react-dom | 16.4.6 / 19.3.1 | same | same | latest |
| @playwright/test | 1.65.1 | same | 1.65.1 | |
| vitest / vitest browser / coverage | 5.1.0 | **5.1.2** | 5.1.2 | |
| @axe-core/playwright | 4.14.0 | **4.14.1** | 4.14.1 | |
| lucide-react | 1.72.0 | **1.84.0** | 1.84.0 | |
| elkjs | 0.12.1 | **0.12.2** | 0.12.2 | |
| @types/node | 22 | **24** | 26 types | matches Node 24 runtime |
| tailwindcss | 4.3.5 | same | 4.3.5 | |
| typescript | 5.9.3 | 5.9.3 | 7.0.2 | **blocked** (see §3) |
| eslint | 9.39.5 | 9.39.5 | 10.16.0 | **blocked** (see §3) |
| pnpm | 11.18.0 | 11.18.0 | 12.23.0 | **blocked** (see §3) |

Verification: Node 24 console image builds; `tsc` and lint pass; **320/320**
unit tests; **54/54** Playwright E2E against the live stack.

### 2.4 Go, Rust, Docker, CI

| Item | Before | After | Latest | Evidence |
|---|---|---|---|---|
| Go toolchain | 1.27.4 | 1.27.4 | 1.27.4 | latest stable |
| x/crypto | 0.57.0 | **0.59.0** | 0.59.0 | |
| x/net / x/sys / x/text | 0.60 / 0.48 / 0.42 | **0.62 / 0.50 / 0.44** | current | `go test ./...` green |
| Rust edition | 2021 | **2024** | 2024 | 34 tests green (25 qir-core, 9 ifc-core); edition 2024 enabled let-chains, so clippy `collapsible_if` flagged four nested `if let` blocks in `qir-core::parse` — collapsed to `if let … && …`, clippy `-D warnings` green |
| Python base | 3.11.17 digest | **3.11.18 digest** | 3.15.2 | 3.11 is supported; 3.15 plan |
| Node base | 22 | **24 LTS** | 24 LTS / 26 current | |
| Debian runtime | bookworm 12 | **trixie 13** | trixie 13 | kubonad healthy; resilience 22/0 |
| uv | 0.11.28 | **0.13.10** | 0.13.10 | bridge + CI updated |
| QEC runner | Python 3.11.17 digest | **3.11.18 digest** | 3.15.2 | optional profile image built and import-smoked |
| Go/Rust builder | floating current | same | current | |

CI uv pins were updated from 0.11.28 to 0.13.10 (all `ci.yml` and
`nightly-canary.yml` jobs); the bridge `uv` image is
`ghcr.io/astral-sh/uv:0.13.10@sha256:a3ea…`.

## 3. Compatibility blockers (deliberately not forced)

| ID | Item | Blocker | Decision |
|---|---|---|---|
| U6 | TypeScript 7.0.2 | `@typescript-eslint/parser@8.72.2` (via `eslint-config-next@16.4.6`) declares `typescript >=4.8.4 <6.1.0`; TS 7 compiles (`tsc` 0 with a full tree) but the ESLint TS parser is outside its supported peer range | keep 5.9.3; upgrade after the parser + Next config ship TS-7 support |
| U7 | ESLint 10.16.0 | `eslint-config-next@16.4.6` loads a module incompatible with ESLint 10 at runtime (verified: `LINT` exits 2), despite its `>=9` peer text | keep 9.39.5 |
| U8 | pnpm 12.23.0 | the native `@pnpm/exe` binary requires `libatomic.so.1`, absent from `node:24-bookworm-slim`; lockfile major/format must be validated | keep 11.18.0; plan libatomic1 + lock migration |
| U9 | Python 3.15.2 | wheels for pyscf/rdkit/qldpc/pymatching/matplotlib/qiskit-aer on 3.15 are not established for this stack; CI is 3.11 | keep 3.11.18 (supported to Oct 2027); plan a 3.13/3.14/3.15 lane |
| U10 | quimb 1.16.0 | quimb >=1.16 requires `autoray>=0.10.0`; PennyLane 0.45.1 (latest) pins `autoray==0.8.4`; resolver conflict | keep quimb 1.10.0 until PennyLane relaxes the pin |
| U11 | strawberryfields 0.23.0 | archived final release; no newer version exists | keep as a fail-closed provider; retirement plan |
| — | qiskit-algorithms 0.4.0 | latest published; depends on `qiskit>=1.0` and works with 2.6.2 | keep |

## 4. Gaps, missing functionality, and enhancements

| ID | Gap | Severity | Enhancement |
|---|---|---|---|
| U1 | Runner image was frozen on Qiskit 1.3.3 | P1 | **Done**: 1.2.0/Qiskit 2.6.2 + harness/live-loop revalidation |
| U2 | Main patch pins lagged (aer, numpy, pydantic, etc.) | P2 | **Done**: pins + lock + bridge/pipeline/research verification |
| U3 | Node 22 base and console dev-dep patches | P2 | **Done**: Node 24 + Vitest/axe/lucide/elkjs/types; 320 unit + 54 E2E |
| U4 | Go x/crypto and Rust edition lag | P3 | **Done**: x/crypto 0.59; Rust 2024; full Go/Rust tests |
| U5 | Base images/uv/CI tool versions lag | P2 | **Done**: Python 3.11.18 digest, Debian trixie, uv 0.13.10, Node 24 |
| U6 | TypeScript 7 blocked by `@typescript-eslint` | P2 | Track parser TS-7 peer; re-attempt when supported |
| U7 | ESLint 10 incompatible with Next's config | P2 | Track `eslint-config-next`; re-attempt |
| U8 | pnpm 12 native binary needs libatomic and a lock major | P3 | Add `libatomic1` to the build image or use the JS fallback; validate lockfile |
| U9 | Python 3.11, not 3.15 | P2 | Add a 3.13/3.14 lane first; revalidate chemistry/QEC wheels; then 3.15 |
| U10 | quimb/PennyLane autoray conflict | P3 | Track upstream; do not force a split env |
| U11 | The Qiskit HumanEval corpus is **not wired to the codeexec runner** (it stores `reference`/`tests`/`prompt`; the runner expects `solution`/`tests`/`name`) and its evidence is 1.1.0 | P1 (missing functionality) | Add a loader/adapter, run the admitted tasks on 1.2.0, and update the corpus verification string; or remove the dead corpus |
| U12 | No automated dependency-freshness gate | P2 | Add a weekly `uv lock --check`, `pnpm outdated`, `go list -m -u`, npm/PyPI latest report; fail only on policy violations, report drift |
| U13 | Runner image build/smoke is manual | P2 | Add CI build + import smoke + harness test for `kubona-quantum-runner:1.2.0` |
| U14 | Stale 1.1.0/1.3.3 mentions in living docs and Python defaults | P3 | **Done for code** (Go/Python/compose/tests/docs); living wiki pages updated; historical audits left as history |
| U15 | Docker base digests age silently | P3 | Monthly digest refresh job (Python/Node/Debian/Go/uv) with build+smoke |
| U16 | pnpm/TS/ESLint majors are not in CI | P3 | Add a canary job that installs latest majors and reports (non-blocking) |

## 5. Verification evidence

```
Runner 1.2.0 import: qiskit 2.6.2, aer 0.18.4, algorithms 0.4.0,
                     runtime 0.52.1, pennylane 0.45.1, numpy 2.4.6,
                     scipy 1.15.3, matplotlib 3.11.2
go test ./pkg/autoresearch:                ok (34.8s)
live ansatz-search loop:                   step completed, metric 5.9139, no error
go test ./pkg/autoresearch ./pkg/verify:   after the runner/sandbox updates
bridge import:                             qiskit 2.6.2, aer 0.18.4, pyscf 2.15.1,
                                           rdkit 2026.9.3, httpx 0.29.0,
                                           pydantic 2.14.4, uvicorn 0.55.0,
                                           grpcio 1.86.0
pipeline:                                  26 passed, 0 failed
research (bridge container):               52 passed, 0 failed, 2 skipped (Docker CLI)
Python fast lane (new lock + dev extras):  1,212 passed, 0 failed, 41 skipped
                                           (optional SDK/container checks; slow
                                           codesign shards not rerun)
console full copy (Node 24):               tsc OK, lint OK, 320/320 tests
Playwright:                                54/54 (Node 24 console image)
go test ./... (host):                      pass
Rust edition 2024:                         qir-core + ifc-core tests pass; clippy
                                           -D warnings green after collapsing four
                                           nested if-lets (collapsible_if)
kubonad Debian 13:                         healthy; resilience 22 passed, 0 gaps
```

## 6. Plan

See [[framework-sdk-modernisation-plan-2026-11-30]] for U1–U16 ownership,
acceptance criteria, and the upgrade sequence. U1–U5 and U14 are closed with
the evidence above; U6–U13 are tracked enhancements/blockers.

### Hosted CI findings (round 1, 2026-12-01)

Pushing the audit to `develop`/`main` exercised the full hosted gate for the
first time in several local commits and found three real defects, each fixed
and re-verified:

| Finding | Cause | Fix | Evidence |
|---|---|---|---|
| `Cargo clippy (deny warnings)` failed | Rust **edition 2024** enables let-chains, so `collapsible_if` flagged four nested `if let` blocks in `qir-core::parse` | collapsed to `if let Some(..) = .. && <cond>` | qir-core clippy + 25 tests, ifc-core clippy + 9 tests |
| Bridge contract suite failed | `test_molecular_admet_profiling` pins the RDKit version; 2026.09.3 tripped the guard | re-measured the fixtures on 2026.09.3 (unchanged) and bumped `RDKIT_PINNED_VERSION` | bridge suite 143 passed, 1 skipped |
| Console E2E failed | the provenance spec (`real-experiment.spec.ts:103`) requires `/api/health` to carry a real commit, but `console-e2e.yml` never set `KUBONA_COMMIT`, so the compose build baked `unknown` | set `KUBONA_COMMIT: ${{ github.sha }}` in the job env; add a post-failure step that emits the failing specs as public check-run annotations (job logs are not public on a public repo) | CI-equivalent local stack: 48 passed / 6 skipped (exit 0) with `KUBONA_COMMIT` set |

Hosted gate runs, in order:

- `2fc78b3f`: CI `46568509452` (main) and `46568509644` (develop) success,
  22/22 jobs; Console E2E `46568509442` and `46568509646` success.
- `b6acdc4c` (documentation only): both Console E2E runs green, but main's
  dependency audit hit a transient `curl` 22 downloading the pinned cargo-deny
  release (develop's identical job passed) — infrastructure noise, not an
  advisory.
- `61e294fc` (retry hardening): CI `46573627205` (main) and `46573626627`
  (develop) success, 23/23 jobs; Console E2E `46573629679` and `46573626636`
  success. The Rust advisories download now retries five times; cargo-deny's
  own advisory-DB fetch still fails closed through `AuditFailure`, never as a
  false clean.

The E2E failure was reproduced locally by running Playwright in the
`mcr.microsoft.com/playwright:v1.65.1-noble` image with `--network host`
against a fresh `compose.prod.yml` project, which matches the CI origin
(`http://localhost:3000` → `http://localhost:8080`). Two apparent failures in
ad-hoc runs were environment artifacts, not product bugs: a stack missing
`KUBONA_REVIEWER_PRIVKEY_HEX` makes `POST /api/workflows/approve` return 503
(production refuses ephemeral signers), and a reused stack accumulates labs
so the session projection can bind an older session.

No QPU spend; no push in this audit.
