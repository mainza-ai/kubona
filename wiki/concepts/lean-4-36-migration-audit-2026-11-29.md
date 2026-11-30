---
type: concept
name: Lean 4.36 migration audit (2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [audit, lean4, comparator, mathlib, toolchain, migration, plan]
sources: [source-lean-4-36-release-2026-11-29, source-external-dependencies-2026-11-29, source-openai-math-corpus, source-architecture-paper]
status: tracked
---

# Lean 4.36 migration audit (2026-11-29)

> **Question.** Kubona is pinned to Lean **4.34.1** (2026-09-24). Lean
> **4.36.0** shipped 2026-11-16 and is the latest stable release (4.37.0-rc1 is a
> release candidate). Should the platform move to 4.36, what actually blocks
> it, and what is the safe migration path?

## Verdict

- **4.36 is the right target.** It is the current stable release, it is a
  consolidation/performance release (Mathlib builds ~12% faster), and it
  replaces the archived comparator with the in-core `lake comparator` /
  `lake check` plus **five independent kernels**.
- **Lean itself is not a submodule.** The compiler stays a `lean-toolchain` +
  checksummed image; `submodules/math` is the `openai/math` corpus. 4.36 does
  not change that topology.
- **Do not switch the default yet.** The blocker is no longer comparator
  support; it is the **vendored corpus**: `openai/math` still pins 4.34.1 and
  Mathlib 4.34.1, has no 4.36 branch, and a 30-file sample found **2 failures**
  on 4.36. The full 405-challenge corpus has not been elaborated.
- **Keep 4.34.1 as the production rail** until the full corpus and comparator
  acceptance gate pass. Add 4.36 as a parallel, opt-in rail first.

## 1. What 4.36 changes for Kubona

| Area | 4.34.1 (current) | 4.36.0 (target) | Impact |
|---|---|---|---|
| Comparator | Archived `leanprover/comparator` v4.34.0 binary + `lean4export` built in the image | `lake comparator` + `lake check` in core; `leanexport` bundled | **Simplifies the image**; removes the archived-repo build |
| Independent kernels | Lean kernel + optional `nanoda` | `leanchecker-paranoid`, `lean4lean`, `nanoda`, `con-leche`, `con-ron` bundled | **Stronger assurance** with `--paranoid` |
| Sandbox | `landrun` v0.1.17 | `bwrap` (bubblewrap) | **Runtime requirement changes**; Docker Desktop only works privileged |
| Toolchain | Lean 4.34.1 | Lean 4.36.0 | Corpus/Mathlib rebuild required |
| Mathlib | `d13f23b` (4.34.1) | `fc4f59e` (4.36.0) | Dependency/API drift |
| Assistant surface | none | `lean-beam` + `lean-beam-mcp` | Optional MCP integration for agents |
| Image size | 5.04 GB | 4.79 GB (test image) | Slightly smaller |

### Breaking changes that matter

- `Float.min`/`max` NaN behavior changed.
- `withPtrEq` removed (`withPtrEqUnsafe` for unsafe code).
- `simp [← p]` is an error for simprocs/simp extensions.
- `leanArts` split into `elabArts`/`irArts`.
- `Std.Do` tactics deprecated in favor of `vcgen`; `Std.WP` names renamed.
- `String.data` removed; `String.toList` reimplemented.
- `Lean.toolchain` includes the `v` prefix.

These are large-surface changes for a 121,734-file OAI library and a 405-file
challenge corpus; they cannot be assumed away.

### Enhancements worth adopting

- **`lake comparator --paranoid`** gives five independent kernels instead of
  one kernel plus optional `nanoda`.
- **`lake check`** adds project-level kernel replay and non-permitted-axiom
  rejection without a separate comparator binary.
- **Lean Beam MCP** (`lean_sync`, `lean_run_at`, `lean_goals`, `lean_todo`)
  gives agents a live Lean workspace; it is assistant-only, not a verifier.
- **Faster Mathlib** (~12% build, ~6% import) directly reduces the cost of
  corpus and comparator runs.
- **`vcgen` `throws` clauses**, `bv_decide +uf`, and broader `grind` coverage
  are useful for QEC/contract-style obligations and bit-vector circuit proofs.

## 2. Compatibility status

### Verified

- **4.36.0 image builds on arm64** from the official GitHub release asset with
  its official SHA-256 digest; the amd64 digest was verified from the same
  release API (the amd64 build was not exercised).
- **`lake comparator` works** on a real challenge/solution pair:
  default kernel accepted; `--paranoid` accepted with all five kernels.
- **`lake comparator` rejects** a `sorry` solution (`Illegal axiom detected:
  'sorryAx'`) and a mismatched statement (`statement do not match`).
- **`lake check` rejects** `sorryAx` on a single target; in 4.36.0 it checked
  only the last `defaultTargets` entry when multiple targets were configured.
- **Mathlib 4.36** (`fc4f59e`) works: 9,117 cache files; a demo challenge +
  solution built (18,255 jobs) and passed `lake comparator` under `bwrap`.
- **Export-mode verification** works in a hardened
  `--read-only --network none --cap-drop ALL` container with
  `--inadvisably-no-sandbox`; the valid export passed, `sorry` was rejected.

### Not yet verified

- **Full corpus**: only 30 of 405 challenge files were elaborated on 4.36.
  **28 passed, 2 failed (6.7%)**:
  - `CKSBondiPenrose.lean:2548` — `metric.symm` vs `inducedInner` type
    mismatch (Mathlib API/definitional change).
  - `IndividualStrongInfiniteness.lean:206` — heartbeat timeout at `whnf`
    (200,000) and missing algebra fields.
- **Full OAI library** on 4.36: not attempted (121,734 files; 8.8 GB `.lake`
  built under 4.34.1). This is the largest unknown and the main migration cost.
- **All 30+ pinned dependencies** on 4.36: only Mathlib was bumped in the
  sample; the other pins (Carleson, SphereEversion, TauCeti, PrimeNumberTheoremAnd,
  LeanArchitect, ...) may need 4.36-compatible commits.
- **Sandbox on the target host**: Docker Desktop cannot run `bwrap` without
  `--privileged`; a Linux host/CI with unprivileged user namespaces is needed
  for source-mode comparator. Export mode avoids this but changes the trust
  boundary.

## 3. Gaps

| ID | Gap | Severity | Fix |
|---|---|---|---|
| **G-36-01** | `openai/math` upstream is still 4.34.1 and has no 4.36 branch | High | Kubona fork/overlay with 4.36 toolchain and Mathlib `fc4f59e` |
| **G-36-02** | Pinned Mathlib is 4.34.1; 4.36 needs a new pin and dependency updates | High | Bump Mathlib first, then each pinned dependency |
| **G-36-03** | 2/30 sampled challenges fail on 4.36 (6.7%) | High | Patch pass + classification (API vs heartbeat) |
| **G-36-04** | Full 405-challenge corpus not elaborated on 4.36 | High | Full corpus run; block default switch on 405/405 |
| **G-36-05** | Comparator CLI changed (`env comparator` → `lake comparator`) | Medium | Rewrite `comparator_eval.py`; keep 4.34 fallback |
| **G-36-06** | `bwrap` conflicts with the hardened Docker profile | High | Two-stage export verification, or Linux userns host/CI |
| **G-36-07** | `lake check` checks only the last default target | Medium | One target per project, or explicit `lake comparator` |
| **G-36-08** | `lean4export` has no final 4.36.0 tag | Low | 4.36 bundles `leanexport`; no separate build |
| **G-36-09** | Lean Beam probes are not an OS sandbox and may perform IO | Medium | Assistant/development sidecar only; never the verifier |
| **G-36-10** | Mathlib 4.36 module-system warnings (`module` keyword) | Low | Add `module` to corpus files or accept warnings |
| **G-36-11** | No automated Lean/Mathlib/openai-math release sync check | Medium | Add a version probe + drift test |
| **G-36-12** | 4.34.1 comparator is archived; no further security/perf fixes | Medium | 4.36 migration is the remediation |
| **G-36-13** | `--paranoid` cost (five kernels) not benchmarked | Low | Time a known challenge; choose per-claim policy |
| **G-36-14** | No 4.36 image in the repo yet (runbook exists) | Medium | Add `Dockerfile.lean436` (L1) |

## 4. Options

| Option | Description | Verdict |
|---|---|---|
| **A. Wait for `openai/math`** | Stay 4.34.1 until upstream bumps | **Reject as sole plan**: no 4.36 branch; upstream may stay on 4.34.1 for a long time; archived comparator remains a risk |
| **B. Kubona fork/overlay** | Fork `openai/math` (or overlay `lean/`) with 4.36 + Mathlib `fc4f59e` + dependency bumps; pin the fork | **Adopt**: the only way to control the migration and keep provenance |
| **C. Dual rail** | Keep 4.34.1 production; add a 4.36 image/rail for new proofs and development | **Adopt as the transition**: no default switch until the corpus is green |
| **D. Replace the corpus** | Drop `openai/math`; use Mathlib 4.36 + a small Kubona challenge set | **Reject for now**: loses 405 challenges and the openai/math provenance |
| **E. Lean Beam as verifier** | Use `lean-beam-mcp` for proof checking | **Reject**: experimental; probes are not an OS sandbox; it is an assistant surface |

## 5. Implementation plan — L1–L8

| Phase | Work | Acceptance |
|---|---|---|
| **L1** | Add an opt-in `kubona-lean:4.36.0` image (`Dockerfile.lean436`) from the official 4.36.0 digests; install `bubblewrap`; create `/run/user`; keep `kubona-lean:4.34.1` as default | Image builds; `lean --version` / `lake --version` match 4.36.0; `lake comparator --help` and `lake check --help` present; 4.34.1 image untouched |
| **L2** | Create a Kubona fork/overlay of `openai/math` with `lean-toolchain` 4.36.0 and Mathlib `fc4f59e577…`; bump the other pinned dependencies to 4.36-compatible commits | `lake update` resolves; a demo challenge + solution builds and passes `lake comparator` |
| **L3** | Run all 405 challenge files on 4.36; classify every failure (Mathlib API, heartbeat, timeout, module warning) and patch the source | **405/405** elaborate; each patch is minimal and recorded; no silent `sorry` |
| **L4** | Rewrite `comparator_eval.py` for `lake comparator` / `lake check`; keep a 4.34.1 fallback; add the two-stage build/export + hardened export-replay path | Unit tests flag-for-flag; valid proof passes; `sorry` and wrong statement rejected; ledger records image digest, stage, and trust boundary |
| **L5** | Add an optional Lean Beam MCP sidecar/config for OpenCode/Kubona agents (`lean_sync`, `lean_run_at`, `lean_goals`, `lean_todo`) | `lean-beam-mcp` initializes; OpenCode config probe recognises it; clearly labelled **assistant only** |
| **L6** | Switch `platform/contracts/lean-toolchain`, `Dockerfile.lean`, `LeanSandboxConfig`, `build-lean-sandbox.sh`, and the runbook to 4.36 **only after L3/L4 pass** | Default image 4.36.0; comparator and corpus green; rollback tested |
| **L7** | Rollback: keep the 4.34.1 image, submodule pin, and env-selectable rail (`KUBONA_LEAN_IMAGE`, `KUBONA_LEAN_VERSION`); ledger records the selected image | One-command revert; no data migration; old attestations remain valid |
| **L8** | Add a release-sync check for Lean, Mathlib, and `openai/math` pins; document the 4.36 image and acceptance gate | Drift test fails on a stale pin; runbook reproducible |

### Rollback

- The 4.34.1 image and the `submodules/math` pin remain in the tree until L6
  is green; do not delete them during L1–L5.
- `KUBONA_LEAN_IMAGE` already selects the sandbox image; add
  `KUBONA_LEAN_VERSION` for the toolchain contract and record both in the
  ledger/attestation.
- If any corpus challenge fails after L6, revert the default to 4.34.1 and
  keep the 4.36 image available for diagnosis. Old proofs remain valid because
  the attestation records the image and proof hash, not a floating toolchain.

### Acceptance gate (do not switch the default without all of these)

1. **405/405** challenge files elaborate on 4.36 (or every exception is
   documented and excluded with a reason).
2. A known challenge passes `lake comparator` with `--paranoid` (all five
   kernels accept).
3. A `sorry` solution is rejected (`sorryAx`), and a mismatched statement is
   rejected.
4. The hardened export-replay path passes a valid export and rejects `sorry`
   in `--read-only --network none --cap-drop ALL`.
5. The full Python/Go/Playwright gate is green on the changed code.
6. The ledger/attestation records the 4.36 image digest, the toolchain pin,
   and the trust boundary (`bwrap` vs export replay).
7. A rollback to 4.34.1 is exercised and documented.

## 6. Decisions

| Q | Decision |
|---|---|
| **Q-133** | **Lean 4.36.0 is the migration target**; 4.37.0-rc1 is not stable and is not adopted. |
| **Q-134** | The **archived comparator is retired**; use in-core `lake comparator` / `lake check` with the bundled kernels. |
| **Q-135** | **Mathlib `fc4f59e` (4.36.0)** is the first dependency pin; `openai/math` must be forked/overlaid because upstream is 4.34.1. |
| **Q-136** | **Do not switch the default** until the full 405-challenge corpus and comparator gate pass. |
| **Q-137** | Use **two-stage verification** for the hardened Docker rail: build/export in a contained stage, replay the export with the trusted kernel; source-mode `bwrap` runs on a Linux userns host/CI. |
| **Q-138** | **Lean Beam is an optional assistant sidecar**, not the verification boundary; its probes are not an OS sandbox. |
| **Q-139** | **Rollback** is a first-class requirement: keep the 4.34.1 image/submodule and an env-selectable rail. |
| **Q-140** | **Acceptance** requires 405/405 corpus, all five kernels, `sorry`/wrong-statement rejection, hardened export replay, full test gate, and a tested rollback. |

## 7. Recommendation

Start the migration now, but **in parallel**:

1. Build the 4.36 image (L1) and keep 4.34.1 as default.
2. Fork/overlay `openai/math` at 4.36 + Mathlib `fc4f59e` (L2).
3. Run the full corpus and patch the failures (L3). The 2/30 sample suggests a
   small but non-zero patch set; do not assume 405/405 until it is run.
4. Rewrite the comparator adapter and prove the two-stage hardened path (L4).
5. Only then switch the default (L6), with rollback (L7) and drift checks (L8).

The 4.36 upgrade is worth doing: it removes the archived comparator, adds the
bundled independent kernels, simplifies the image, and gives Kubona an
MCP-native Lean assistant. It is not a drop-in version bump because the corpus and
Mathlib are pinned to 4.34.1 and the inner sandbox changed from `landrun` to
`bwrap`.

## Verification performed

- Release notes and dates: Lean reference manual and GitHub release API.
- Asset digests: GitHub release API for 4.34.1 and 4.36.0; built a 4.36.0
  image and verified `lean`/`lake` versions.
- Comparator: source mode pass, `--paranoid` five-kernel pass, `sorry` reject,
  wrong-statement reject; export mode pass and `sorry` reject in a hardened
  container.
- Mathlib 4.36: 9,117 cache files; 30-file challenge sample (28 pass, 2 fail);
  demo challenge + solution comparator pass.
- `lake check`: single-target reject of `sorryAx`; multi-target last-only
  behavior reproduced in both orders.
- Lean Beam: MCP initialize and `tools/list`; `doctor clients opencode` probe.
- No default toolchain, image, or submodule pin was changed.

## Related

[[source-lean-4-36-release-2026-11-29]] ·
[[external-dependencies-audit-2026-11-29]] ·
[[formal-proof-verification-lean-comparator]] ·
[[lean4]] ·
[[mission-mode-honest-limits-2026-11-29]] ·
[[implementation-gaps]] · [[risks]] · [[roadmap]] · [[questions]]
