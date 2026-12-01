---
type: concept
name: Framework and SDK modernisation plan (2026-11-30)
date: 2026-11-30
updated: 2026-11-30
tags: [plan, dependencies, qiskit, sdk, frameworks, upgrades]
sources: [source-architecture-paper]
status: tracked
---

# Framework and SDK modernisation plan — 2026-11-30

Source report: [[framework-sdk-audit-2026-11-30]]
Constraint: Lean **4.34.1** remains the production default. No QPU spend.

## Status matrix

| ID | Item | Status | Acceptance |
|---|---|---|---|
| U1 | `kubona-quantum-runner:1.2.0` on Qiskit 2.6.2 / aer 0.18.4 / runtime 0.52.1 / numpy 2.4.6 / scipy 1.15.3 / matplotlib 3.11.2 | **done** | import smoke; `go test ./pkg/autoresearch`; live loop metric 5.9139 with no error |
| U2 | Main Python patch pins (aer 0.18.4, numpy 2.5.5, pydantic 2.14.4, PyYAML 6.0.4, uvicorn 0.55.0, grpcio 1.86.0, httpx 0.29.0, pyscf 2.15.1, rdkit 2026.9.3, pulser 1.10.1, langgraph 1.2.24) | **done** | `uv lock`; bridge rebuild; pipeline 26/26; research worker checks |
| U3 | Node 24 LTS; @types/node 24; Vitest 5.1.2; axe 4.14.1; lucide 1.84.0; elkjs 0.12.2 | **done** | Node 24 image build; tsc/lint; 320 unit; 54 Playwright |
| U4 | Go x/crypto 0.59.0 (+ x/net 0.62, x/sys 0.50, x/text 0.44); Rust edition 2024 | **done** | `go test ./...`; both Rust crates test |
| U5 | Python 3.11.18 digest; Debian 13 trixie; uv 0.13.10 in image, pyproject, CI | **done** | bridge build; kubonad trixie health; resilience 22/0; CI pins updated |
| U6 | TypeScript 7.0.2 | **blocked** | `@typescript-eslint/parser@8.72.2` peer `typescript <6.1.0`; TS 7 `tsc` passes but lint parser unsupported. Re-attempt when the parser + `eslint-config-next` support 7 |
| U7 | ESLint 10.16.0 | **blocked** | `eslint-config-next@16.4.6` runtime load fails under ESLint 10 (`LINT` exit 2); keep 9.39.5 |
| U8 | pnpm 12.23.0 | **blocked** | native `@pnpm/exe` needs `libatomic.so.1` in `node:24-bookworm-slim`; lockfile major must be validated. Add `libatomic1` or use the JS fallback, then test `--frozen-lockfile` |
| U9 | Python 3.15.2 | **open** | first add a 3.13/3.14 CI+image lane; verify qiskit-aer, pyscf, rdkit, qldpc, pymatching, matplotlib wheels; then move the base |
| U10 | quimb 1.16.0 | **blocked upstream** | quimb >=1.16 needs `autoray>=0.10.0`; PennyLane 0.45.1 pins `autoray==0.8.4`; keep 1.10.0 until PennyLane relaxes |
| U11 | Wire the Qiskit HumanEval corpus and revalidate on 1.2.0 | **open** | add a loader (`reference`→solution, `task_id`→name), run the admitted tasks on 1.2.0, then update the corpus `verification` string |
| U12 | Automated dependency-freshness report | **open** | weekly job reports PyPI/npm/Go/Rust/Docker latest vs pins; non-zero only for policy violations; no auto-upgrade |
| U13 | CI build + smoke for runner 1.2.0 | **open** | image build, import smoke, `go test ./pkg/autoresearch`, a bounded live loop; no QPU |
| U14 | Remove stale 1.1.0/1.3.3 from living code/docs | **done** | Go/Python/compose/tests/docs use 1.2.0; historical audits remain historical |
| U15 | Base-image digest refresh | **open** | monthly digest refresh for Python/Node/Debian/Go/uv with build + smoke |
| U16 | Latest-major canary (TS/ESLint/pnpm) | **open** | non-blocking CI job installs latest majors and reports; promotion only after compatibility |

## Sequence

1. **U11 + U13** next: revalidate HumanEval on 1.2.0 and add the runner build/smoke
   to CI. This closes the remaining Qiskit-2 runner evidence gap.
2. **U12 + U15**: add the freshness/digest report so this audit does not have to be
   repeated by hand.
3. **U9**: Python 3.13 lane first; 3.15 follows when the chemistry/QEC wheel set is
   proven on Linux amd64/arm64.
4. **U8/U6/U7/U16**: package-manager and TypeScript/ESLint majors wait for upstream
   peer/runtime support; the canary job reports readiness.
5. **U10**: track PennyLane's `autoray` pin; bump quimb when the constraint relaxes.

## Guardrails

- **Do not** change the Lean default from 4.34.1; 4.36 remains opt-in.
- **Do not** replace the frozen sandbox pins with ranges; rebuild + smoke +
  revalidation are required.
- **Do not** upgrade a dependency and call it verified without the bridge
  pipeline, runner harness, or console suite that exercises it.
- **Do not** force TS 7/ESLint 10/pnpm 12 through peer conflicts; they are blocked
  by measurable upstream constraints.
- **No QPU spend** in any upgrade test.
