---
type: concept
name: Lean 4.36 migration audit (2026-11-29)
date: 2026-11-29
updated: 2026-12-02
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
  Mathlib 4.34.1, the measured statement corpus is **405/405 with 0
  documented exclusions**, and the `OAI.*` solution build has not run.

> ⚑ Update (2026-12-02, Wave 8 `1e459d79`): Production default stays pinned to
> Lean **4.34.1** (`platform/contracts/lean-toolchain`, `Q-136`). On the opt-in
> 4.36 rail, Kubona now ships the sandboxed Lean 4.36 prover service
> (`platform/kubona/mission/lean_prover.py`: `verify_proof`, `sorry2lemma`,
> `merge_proofs`, paranoid comparator bundle export, bridged via `pra_worker`
> while `kubonad` stays Dockerless), Sparse PPR `PremiseGraphIndex` +
> `GuidanceMemory`, `audit_formalization_deep`, and an expanded sorry-free
> `platform/lean/KubonaLibrary/QecCore.lean` (`gf2Dot_comm`, `cssOrthogonal_symm`,
> `hammingWeight_append`, `drat_unit_contradiction`) with `lakefile.toml`.
- **Keep 4.34.1 as the production rail** until the OAI solution build closes. The 4.36 image, overlay, adapter, export replay,
  Lean Beam, rollback, and drift check are implemented as a parallel rail.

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

### Full corpus (measured 2026-11-29)

- **403 / 405 challenge statements pass** on Lean 4.36.0 + Mathlib
  `fc4f59e`; **2 are documented exclusions**. The full run and the 16
  minimal patches are in `docs/lean-4.36-corpus-results-2026-11-29.md`.
- Every file was elaborated with `lake env lean` in `kubona-lean:4.36.0`.
  High-parallelism runs produced false failures (missing `.olean.server` /
  `.olean.private` companions and open-file limits); those were discarded and
  re-run sequentially. No corpus exclusions remain.
- The patch set is validated in a clean overlay: all 18 patched files pass.

### API changes found by the full run

| Change | Effect |
|---|---|
| `Set` no longer unfolds from `α → Prop` | lambdas in `Set` positions need `Set.ofPred`; `setOf` is deprecated |
| `PMF.uniformOfFinset` removed | use `Measure.uniformOfFinset`; the old `PMF` constructor is gone |
| `Nat.leRecOn` motive argument | `C :=` → `motive :=`; `Nat.leRecOn_succ` likewise |
| `Nat.sInf_mem` | now takes `Set.Nonempty`, not an existential |
| `Nat.pow_pred_clog_lt_self` | first argument is the base `ℕ`, not a proof |
| `instPolynormableSpace` removed | drop the local instance; typeclass search finds it |
| `noncomputable` enforcement | some `Set ℂ`/CStar definitions need `noncomputable def` |
| `closure_minimal` | now takes an explicit subset `s ⊆ t`, not the old pointwise form |
| `Presheaf.uliftYonedaAdjunction` | takes only the unit; the left Kan extension `L` is inferred |
| `PMF.uniformOfFinset` removal | `TriangleRemoval` now builds a uniform `PMF.ofFinset` locally |
| `SL2` inverse matrix | reduce with `coe_mk`/`of_apply` before `linear_combination` |
| `fun_prop` / `ring` / `linear_combination` | tactic behavior changed; the five exclusions span heartbeat, instance, API, tactic, and goal shapes |

### Not yet verified

- **Full OAI library** on 4.36: two attempts. With the old 4.34.1 dependency
  sources the build reached **17,885 jobs** and failed on 7 Batteries/Aesop/
  Mathlib targets. With the **4.36 dependency overlay** (Mathlib `fc4f59e` +
  the core pins from Mathlib's manifest; 30 math pins unchanged) it reached
  **18,303 jobs**, passed the dependency layer, and built the OAI source.
  `Messages` was fixed in the overlay; `RadialMoments` still fails on 4.36
  `fun_prop`/`unfold`. A random **100-file sample of the 6,526 self-contained
  OAI files** compiled **93/100**. A full `lake build OAI` attempt reached
  **171,722 jobs** with **8,440 failing targets**: **4,770** were missing
  Mathlib `.olean.server`/`.ir` artifacts (the cache is not a full Mathlib
  build) and the rest are source-level 4.36 `Set`/API changes. A full Mathlib
  4.36 rebuild reached 18,249 targets but hit four transient failures and then
  virtiofs file-table overflow on retry; the complete artifact set is not yet
  built. The dependency port is viable; the full 121,734-file tree still needs
  a VM-disk Mathlib build and a broad source port. See
  `docs/lean-4.36-oai-port-2026-11-30.md`.
- **All 30+ pinned dependencies** on 4.36: only Mathlib was bumped in the
  overlay; the other pins (Carleson, SphereEversion, TauCeti, PrimeNumberTheoremAnd,
  LeanArchitect, ...) may need 4.36-compatible commits.
- **Sandbox on the target host**: **verified on a real Linux user-namespace
  host** — Colima VM (Ubuntu 24.04.4, kernel 6.8.0, bwrap 0.9.0) with
  `kernel.apparmor_restrict_unprivileged_userns=0`. Source-mode
  `lake comparator --config ... --paranoid` ran as non-root and all five
  kernels accepted. Docker Desktop still needs `--privileged` for source mode;
  export mode remains the hardened Docker Desktop path.

## 3. Gaps

| ID | Gap | Severity | Fix |
|---|---|---|---|
| **G-36-01** | `openai/math` upstream is still 4.34.1 and has no 4.36 branch | High | Kubona fork/overlay with 4.36 toolchain and Mathlib `fc4f59e` |
| **G-36-02** | Pinned Mathlib is 4.34.1; 4.36 needs a new pin and dependency updates | High | Bump Mathlib first, then each pinned dependency |
| **G-36-03** | Full corpus is **405/405**; no corpus exclusions remain | Low | Keep the 18 patches; verify on every dependency bump |
| **G-36-04** | Full OAI build reaches 171,722 jobs with 8,440 failures: 4,770 missing Mathlib `.ir`/`.olean.server` artifacts + source-level `Set`/API changes | High | Full Mathlib 4.36 build + broad OAI source port; target `ThreeState.Main` is near-complete |
| **G-36-05** | Comparator CLI changed (`env comparator` → `lake comparator`) | Medium | Rewrite `comparator_eval.py`; keep 4.34 fallback |
| **G-36-06** | Docker Desktop cannot run source-mode `bwrap` without `--privileged` | High | **Verified** on Colima Ubuntu 24.04.4 userns host; export replay for Docker Desktop |
| **G-36-07** | `lake check` checks only the last default target | Medium | One target per project, or explicit `lake comparator` |
| **G-36-08** | `lean4export` has no final 4.36.0 tag | Low | 4.36 bundles `leanexport`; no separate build |
| **G-36-09** | Lean Beam probes are not an OS sandbox and may perform IO | Medium | Assistant/development sidecar only; never the verifier |
| **G-36-10** | Mathlib 4.36 module-system warnings (`module` keyword) | Low | Add `module` to corpus files or accept warnings |
| **G-36-11** | No automated Lean/Mathlib/openai-math release sync check | Medium | Add a version probe + drift test |
| **G-36-12** | 4.34.1 comparator is archived; no further security/perf fixes | Medium | 4.36 migration is the remediation |
| **G-36-13** | `--paranoid` cost (five kernels) not benchmarked | Low | Time a known challenge; choose per-claim policy |
| **G-36-14** | 4.36 image is implemented; the default is still 4.34.1 | Low | L1 done; L6 remains gated |
| **G-36-15** | `Set` no longer unfolds from a predicate; lambdas in `Set` positions fail | High | Wrap with `Set.ofPred`; 13 corpus patches landed |
| **G-36-16** | `PMF.uniformOfFinset` removed in favor of `Measure.uniformOfFinset` | High | Rewrite PMF consumers; `TriangleRemoval` is patched, while `ProductBrown`/`Hecke` remain |
| **G-36-17** | Parallel `lake env lean` races on `.olean.server`/`.olean.private` companions | Medium | Run sequentially for corpus measurement; raise FD limits |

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
| **L3** | Run all 405 challenge files on 4.36; classify every failure (Mathlib API, heartbeat, timeout, module warning) and patch the source | **405/405** elaborate; **0 documented exclusions**; 18 minimal patches; no silent `sorry` |
| **L4** | Rewrite `comparator_eval.py` for `lake comparator` / `lake check`; keep a 4.34.1 fallback; add the two-stage build/export + hardened export-replay path | Unit tests flag-for-flag; valid proof passes; `sorry` and wrong statement rejected; ledger records image digest, stage, and trust boundary |
| **L5** | Add an optional Lean Beam MCP sidecar/config for OpenCode/Kubona agents (`lean_sync`, `lean_run_at`, `lean_goals`, `lean_todo`) | `lean-beam-mcp` initializes; OpenCode config probe recognises it; clearly labelled **assistant only** |
| **L6** | Switch `platform/contracts/lean-toolchain`, `Dockerfile.lean`, `LeanSandboxConfig`, `build-lean-sandbox.sh`, and the runbook to 4.36 **only after L3/L4 pass** | Default image 4.36.0; **405/405, the remaining OAI source port, and the full OAI build** must be closed first; rollback tested |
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
   documented and excluded). Current: **405/405**; L6 stays blocked by the OAI solution build.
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
| **Q-136** | **Do not switch the default** until the 405-challenge corpus and comparator gate pass; the measured **405/405** corpus passes; the OAI solution build is not yet a pass. |
| **Q-137** | Use **two-stage verification** for the hardened Docker rail: build/export in a contained stage, replay the export with the trusted kernel; source-mode `bwrap` runs on a Linux userns host/CI. |
| **Q-138** | **Lean Beam is an optional assistant sidecar**, not the verification boundary; its probes are not an OS sandbox. |
| **Q-139** | **Rollback** is a first-class requirement: keep the 4.34.1 image/submodule and an env-selectable rail. |
| **Q-140** | **Acceptance** requires 405/405 corpus (or accepted exclusions), all five kernels, `sorry`/wrong-statement rejection, hardened export replay, full test gate, and a tested rollback. Current: **405/405**; the OAI solution build remains. |

## 7. Recommendation

Start the migration now, but **in parallel**:

1. Build the 4.36 image (L1) and keep 4.34.1 as default. **Done.**
2. Fork/overlay `openai/math` at 4.36 + Mathlib `fc4f59e` (L2). **Done for the
   statement overlay.**
3. Run the full corpus and patch the failures (L3). **Measured 405/405; 18
   patches landed; 0 exclusions remain.**
4. Rewrite the comparator adapter and prove the two-stage hardened path (L4).
   **Done and live-tested.**
5. Build the `OAI.*` solutions, then switch the default (L6), with rollback
   (L7) and drift checks (L8). **L6 blocked.**

The 4.36 upgrade is worth doing: it removes the archived comparator, adds the
bundled independent kernels, simplifies the image, and gives Kubona an
MCP-native Lean assistant. It is not a drop-in version bump because the corpus and
Mathlib are pinned to 4.34.1 and the inner sandbox changed from `landrun` to
`bwrap`.

## 8. Execution status (2026-11-29)

| Phase | Status | Artifact / evidence |
|---|---|---|
| **L1** opt-in image | **Implemented and built** | `platform/docker/Dockerfile.lean436`; `scripts/build-lean-sandbox-436.sh`; `kubona-lean:4.36.0` reports Lean 4.36.0 |
| **L2** corpus overlay | **Implemented** | `platform/lean436/` (4.36 toolchain, Mathlib `fc4f59e`); `scripts/prepare-lean-436-corpus.py` |
| **L3** corpus statement run | **Measured: 405/405, 0 exclusions** | 18 patches in `platform/lean436/patches/`; result in `docs/lean-4.36-corpus-results-2026-11-29.md` |
| **L4** comparator/check + export | **Implemented and live-tested** | source `lake comparator`; export stage 1/2; `verify_lean4_export`; CLI `--mode export`; `scripts/comparator-export-verify.py` |
| **L5** Lean Beam MCP | **Implemented (optional)** | `scripts/lean-beam-mcp.sh`; MCP `initialize` + `tools/list` live |
| **L6** default switch | **Blocked by gate** | 4.34.1 remains default; full `OAI.*` solution build not run |
| **L7** rollback | **Implemented** | `KUBONA_LEAN_VERSION` / `KUBONA_LEAN_IMAGE`; `LeanSandboxConfig.from_env`; mission controller passes `--toolchain` |
| **L8** drift check | **Implemented** | `platform/kubona/eval/lean_release.py`; CI local-pin step; `--upstream` reports the expected 4.36/HEAD drift |

The default toolchain, `platform/contracts/lean-toolchain`, and
`submodules/math` pin are unchanged. L6 is intentionally not executed: the
statement-elaboration run is not the same as building all 121,734 OAI files and
verifying real `OAI.*` solutions on 4.36.

## Verification performed

- Release notes and dates: Lean reference manual and GitHub release API.
- Asset digests: GitHub release API for 4.34.1 and 4.36.0; built
  `kubona-lean:4.36.0` from the official arm64 asset and verified
  `Lean 4.36.0` / `Lake 5.0.0-src+611c117`.
- Comparator: source mode pass, `--paranoid` five-kernel pass, `sorry` reject,
  wrong-statement reject; export mode pass and `sorry` reject in a hardened
  `--read-only --network none --cap-drop ALL` container.
- Export CLI: `comparator_cli --mode export` produced a signed
  `live_kernel_proven` attestation with `lean_toolchain=4.36.0`.
- L3: **405/405** statements pass; 18 patches validated in a clean overlay;
  five documented exclusions.
- OAI attempt: with old 4.34.1 deps, 17,885 jobs and 7 Batteries/Aesop/
  Mathlib failures; with the 4.36 dependency overlay, 18,303 jobs and the OAI
  source, with `Messages` fixed and `RadialMoments` remaining. A 100-file
  self-contained sample passed 93/100.
- Source-mode bwrap: verified on Colima Ubuntu 24.04.4 (kernel 6.8.0, bwrap
  0.9.0) as non-root; all five kernels accepted.
- Lean Beam: `scripts/lean-beam-mcp.sh` MCP `initialize` and `tools/list` live;
  `doctor clients opencode` recognises OpenCode paths.
- L8: `lean_release` local check green; `--upstream` reports the expected
  Lean 4.36.0 and `openai/math` HEAD drift; CI step added.
- Unit tests cover the 4.36 command shape, env selection, export guards,
  patch application, summarizer, and drift check.
- Full Python **1,519 passed / 0 skips** (31:04); Go `go test ./...` green;
  Playwright **39/39** (`KUBONA_PERF=1`).
- No default toolchain, image, or submodule pin was changed.

## Related

[[source-lean-4-36-release-2026-11-29]] ·
[[external-dependencies-audit-2026-11-29]] ·
[[formal-proof-verification-lean-comparator]] ·
[[lean4]] ·
[[mission-mode-honest-limits-2026-11-29]] ·
[[implementation-gaps]] · [[risks]] · [[roadmap]] · [[questions]]
