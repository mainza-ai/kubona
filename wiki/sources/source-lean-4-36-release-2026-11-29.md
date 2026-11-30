---
type: source
name: Lean 4.36 release and migration evidence
date: 2026-11-29
updated: 2026-11-29
tags: [source, lean4, comparator, mathlib, toolchain, migration]
origin: "No single raw document: live probes on 2026-11-29 against the Lean 4.36.0 release, the Lean reference manual, leanprover/comparator, leanprover-community/mathlib4, openai/math, and a locally built kubona-lean:4.36.0 test image."
status: source
---

# Lean 4.36 release and migration evidence

## Release facts

- **Lean 4.36.0** released **2026-11-16**
  (https://github.com/leanprover/lean4/releases/tag/v4.36.0;
  https://lean-lang.org/doc/reference/latest/releases/v4.36.0/).
- **222 changes**: 66 feature additions, 84 fixes, 11 refactorings, 1
  documentation improvement, 30 performance improvements, 3 test-suite
  improvements, 27 other.
- The release is described as a **consolidation release**. Highlights:
  - experimental `throws` clauses in `def` contracts and `vcgen` checks;
  - `bv_decide +uf` for uninterpreted functions;
  - `grind` coverage for more bit-vector, character, and `Fin` goals;
  - `Lean.Html` and its syntax;
  - `<` on `String` defined on UTF-8 bytes;
  - `Float.min`/`max` follow IEEE 754 (NaN handling changed);
  - type-class cache kept between commands; several quadratic slowdowns
    removed; **Mathlib builds roughly 12% faster**;
  - Mathlib import time reduced by ~6%;
  - **Lean Beam** (`lean-beam`, `lean-beam-mcp`, daemon, LSP plugin) included
    in Linux and macOS release toolchains;
  - Lake: `lake samply`, `lake shake --add-downstream`,
    `--add-public-downstream`; `leanArts` split into `elabArts`/`irArts`.
- Release-line dates: 4.34.1 **2026-09-24**, 4.35.0 **2026-10-12**,
  4.36.0 **2026-11-16**, 4.37.0-rc1 **2026-11-18** (release candidate, not the
  stable target).

### Breaking / migration-relevant changes

- `Float.min` / `Float.max` NaN behavior changes; use
  `Float.minimumNumber` / `Float.maximumNumber` where the old behavior mattered.
- `withPtrEq` is removed; unsafe code can use `withPtrEqUnsafe`.
- `simp [← p]` is an error when `p` is a simproc or simp extension.
- `leanArts` Lake facet is deprecated in favor of `elabArts` and `irArts`.
- `Lean.toolchain` now includes the `v` prefix for releases.
- `Std.Do` proof-mode tactics (`mintro`, `mspec`, ...) are deprecated in favor
  of `vcgen`; several `Std.WP` names are renamed with deprecated aliases.
- `EPred` is renamed to `EPosts` (deprecated argument aliases keep named uses
  compiling).
- `String.toList` is reimplemented and the long-deprecated `String.data` is
  removed.
- The `[deprecated]` attribute warning now expects a `since` date/version.

## Release assets and checksums

Official GitHub release-asset SHA-256 digests (GitHub API `digest` field):

| Release | Asset | SHA-256 |
|---|---|---|
| 4.36.0 | `lean-4.36.0-linux.tar.zst` | `2b7ab1ed8b92d2e6abfaf41344823b510064dbc9c0260cac73eb496ab2dea6eb` |
| 4.36.0 | `lean-4.36.0-linux_aarch64.tar.zst` | `35471998152191ef809418ce5bf61f8fc5f209e5e3be05b48bdc4949fdb3e726` |
| 4.34.1 | `lean-4.34.1-linux.tar.zst` | `47bf4bbd78f70c2e9670598ab7124d92b6efb7330ff33e5fbb4030f6fd72e4e4` |
| 4.34.1 | `lean-4.34.1-linux_aarch64.tar.zst` | `fdb974c2cdb4627e090d5d4007b913e09d13c4868720fb5594e22808b3de9e37` |

The existing `platform/docker/Dockerfile.lean` 4.34.1 digests match the official
release assets. A throwaway 4.36.0 image built from the 4.36.0 assets reports:

```
Lean (version 4.36.0, aarch64-unknown-linux-gnu,
      commit 611c117bfaf7b7ae1cfcf246ce6fba31e8f509e9, Release)
Lake version 5.0.0-src+611c117 (Lean version 4.36.0)
```

## Comparator and tooling

- `leanprover/comparator` is **archived** (last push 2026-10-14; last tag
  `v4.35.0`). Its README says it was merged into Lean core as of **v4.35.0**
  in the form of `lake comparator` and `lake check`
  (https://github.com/leanprover/comparator).
- Lean 4.36 ships `lake comparator` and `lake check` plus these bundled tools:
  `leanexport`, `leanchecker-paranoid`, `lean4lean`, `nanoda_bin`, `con-leche`,
  `con-ron`, `lean-beam`, `lean-beam-mcp`.
- `lake comparator --paranoid` runs the Lean default kernel, `leanchecker-paranoid`,
  `lean4lean`, `nanoda`, `con-leche`, and `con-ron`.
- `lake comparator` source mode:
  - requires a `lake-manifest.json`;
  - builds and exports the project inside a **bwrap** (bubblewrap) sandbox;
  - requires `bubblewrap` with unprivileged user namespaces or a setuid-root
    `bwrap`;
  - supports `--challenge-from-export` / `--solution-from-export` to judge
    pre-built NDJSON exports without rebuilding;
  - supports `--inadvisably-no-sandbox` (functional only; not trustworthy for
    adversarial source).
- `lake check` checks the project's default target(s) against the kernel and
  rejects non-permitted axioms (including `sorryAx`). **Gotcha (observed in
  4.36.0):** with multiple `defaultTargets`, it checked the last target only. A
  single-target project or explicit `lake comparator` is required for a proof
  gate.
- The Lean 4.36 tree contains the Lake test
  `tests/lake/tests/comparator-from-export`; its `test.sh` shows the intended
  `leanexport` → `comparator --challenge-from-export ... --solution-from-export`
  flow.

## Mathlib and openai/math pins

| Repository | Pin | Toolchain | Date |
|---|---|---|---|
| `openai/math` (Kubona `submodules/math`) | `adc7f1241b42e322a6451854ab7e4b4c146bf78a` | `leanprover/lean4:v4.34.1` | 2026-10-06 |
| `openai/math` upstream `main` | `3344da59991ed94f9ba711217b29c1d760badfa6` | `leanprover/lean4:v4.34.1` | 2026-11-25 |
| Mathlib pin inside `openai/math` | `d13f23b723b8a846827a245b89c10fc7d3f11612` | `leanprover/lean4:v4.34.1` | 2026-09-24 |
| Mathlib 4.36 bump | `fc4f59e577feb1a4956671bc04ac18aaaf8cd842` | `leanprover/lean4:v4.36.0` | 2026-11-16 |
| Mathlib current master probe | `31ce06eaad` | `leanprover/lean4:v4.37.0-rc1` | 2026-11-19 |

- `openai/math` has only a `main` branch; there is no 4.36 branch.
- The vendored corpus is **10 GB** with an **8.8 GB** `.lake` directory built
  under 4.34.1; the OAI library has **121,734** `.lean` files and the
  `ComparatorChallenges/` directory has **405** `.lean` files, all importing
  `Mathlib`.
- `lean4export` has a `v4.36.0-rc1` tag but no final `v4.36.0` tag; this does
  not block 4.36 because the 4.36 toolchain bundles `leanexport`.

## Empirical tests (2026-11-29)

### Comparator, source mode

A minimal project with `Challenge.lean` (`sorry`), `Solution.lean`
(`by decide`), and a `comparator.json` was built with the 4.36.0 test image.

- `lake comparator --inadvisably-no-sandbox`:
  `Lean default kernel accepts the solution` / `Your solution is okay!`.
- `lake comparator --inadvisably-no-sandbox --paranoid`: all five kernels
  accepted: Lean paranoid, `lean4lean` (467 declarations), `nanoda`,
  `con-leche` (466 declarations), `con-ron` (466 declarations).
- `lake comparator` with a solution that uses `sorry`: rejected with
  `Illegal axiom detected: 'sorryAx'`, exit 1.
- `lake comparator` with a mismatched statement: rejected with
  `Challenge and solution theorem statement do not match: 'demo_add'`, exit 1.
- `lake check` on a single target with a valid proof: exit 0, axioms
  `Classical.choice, propext, Quot.sound`.
- `lake check` on a single target with `sorry`: rejected with
  `Axiom 'sorryAx' is not permitted`, exit 1.
- `lake check` with `defaultTargets = ["Challenge", "Solution"]` accepted the
  project even though `Challenge` had `sorry`; reversing the order to
  `["Solution", "Challenge"]` rejected it. This confirms the last-target
  behavior and is a real gate-design hazard.

### Sandbox behavior on Docker Desktop

- The 4.36 `lake comparator` source path uses `bwrap` and failed in the default
  Docker Desktop container:
  `bwrap: No permissions to create a new namespace`.
- After creating `/run/user` in the image, it advanced to
  `bwrap: Can't mount proc on /proc: Operation not permitted`.
- `--security-opt seccomp=unconfined`, `--security-opt apparmor=unconfined`,
  and `--cap-add SYS_ADMIN` did not fix the proc mount; only `--privileged`
  allowed a full sandboxed comparator run.
- This is the same class of limitation previously recorded for `landrun`:
  Docker Desktop's LinuxKit kernel does not provide the namespace setup the
  inner sandbox needs. A standard Linux host/CI with unprivileged user
  namespaces is the intended environment.

### Export-based verification in a hardened container

The build/export and kernel-replay stages can be separated:

1. Build and export in a container with the 4.36 toolchain:
   `lake build Challenge Solution` then
   `lake env leanexport <Module> -- <targets> > work/<Module>.export`.
2. Verify the exports in a separate hardened container:
   `--read-only --network none --cap-drop ALL --memory 4g --cpus 2
   --pids-limit 256`, running
   `lake comparator --config ... --challenge-from-export ...
   --solution-from-export ... --inadvisably-no-sandbox`.

The valid export was accepted (`Your solution is okay!`, exit 0) in the
hardened container. A `sorry` export and a wrong solution export were rejected
with `Illegal axiom detected: 'sorryAx'`. No project code executes in the
verification stage; only the trusted kernel replays the NDJSON export. The
`--inadvisably-no-sandbox` warning is expected and must be recorded as a
two-stage trust boundary, not silently ignored.

### Corpus compatibility sample

A minimal 4.36 project required Mathlib at `fc4f59e577…`; `lake update` and
`lake exe cache get` fetched **9,117** cache files. Six initial challenge
files were elaborated, then a random sample was expanded to **30** files:

- **28 passed** elaboration (`sorry` warning only).
- **2 failed**:
  - `CKSBondiPenrose.lean:2548` — type mismatch between
    `metric.symm (immersion point) ...` and
    `inducedInner metric immersion point ...` (Mathlib definitional/API
    change).
  - `IndividualStrongInfiniteness.lean:206` — deterministic heartbeat timeout
    at `whnf` (200,000 heartbeats) and missing algebra fields
    (`left_distrib`, `right_distrib`, `zero_mul`, `mul_zero`, `mul_assoc`).
- The 4.36 project built a demo challenge + solution with Mathlib 4.36
  (18,255 jobs) and `lake comparator` accepted the solution under `bwrap`
  (`Your solution is okay!`).
- Mathlib 4.36 emits a non-fatal module-system warning:
  `imports Mathlib ... consider adding module to the start of this file`.

### Full corpus run (2026-11-29)

The full **405**-statement run was then measured on Lean 4.36.0 + Mathlib
`fc4f59e`:

- **400 passed**, **5 failed** (98.8%).
- Thirteen minimal statement-elaboration patches landed in
  `platform/lean436/patches/` (`Set.ofPred`, `Measure.uniformOfFinset`,
  `Nat.leRecOn` motive, `Nat.sInf_mem`, `Nat.pow_pred_clog_lt_self`,
  `noncomputable`, removed `instPolynormableSpace`, raised heartbeats,
  `Presheaf.uliftYonedaAdjunction`, `PMF.ofFinset`, `SL2` inverse simp).
- The 5 exclusions are genuine 4.36/Mathlib incompatibilities:
  `C1EntropyCounterexample`, `CKSBondiPenrose`, `CoarseAssembly`,
  `HeckeSevenEighths`, `ProductBrown`.
- High-parallelism runs produced false failures from missing
  `.olean.server`/`.olean.private` companions and open-file limits; those runs
  were discarded and re-measured sequentially. The final counts are from
  valid runs only.
- Full record: `docs/lean-4.36-corpus-results-2026-11-29.md`.

The 30-file sample was evidence of **compatibility**; the full run is the
measured 400/405 statement result. It still does **not** build the `OAI.*`
solution proofs.

## Lean Beam MCP

- `lean-beam-mcp` speaks MCP over newline-delimited JSON-RPC on stdio.
- Probe: `initialize` reports protocol `2025-11-25`, server
  `lean-beam-mcp 0.2.0`, tools including `lean_sync`, `lean_run_at`,
  `lean_run_at_handle`, `lean_goals`, `lean_todo`, `lean_hover`,
  `lean_definition`, `lean_references`, `lean_workspace_symbols`,
  `lean_code_action_resolve`, `lean_save`, `lean_close_save`, and
  `beam_feedback_report`.
- `lean-beam doctor clients opencode --json` recognises OpenCode
  configuration paths (`~/.config/opencode/opencode.json`, project
  `opencode.json`, `.opencode/...`) and reports the MCP/skill as
  `notConfigured` when absent.
- Tool descriptions explicitly say probes are **not an OS sandbox**: Lean code
  may perform IO. Lean Beam is an assistant/development surface, not the
  verification boundary.

## Verification commands used

```bash
# Build the 4.36 test image from the checksummed release asset
docker build --build-arg TARGETARCH=arm64 -t kubona-lean:4.36.0-test .

# Comparator (source mode; needs bwrap + user namespaces)
docker run --rm --privileged -v "$PWD:/workspace" -w /workspace \
  --entrypoint bash kubona-lean:4.36.0-test -c \
  'export PATH=/opt/lean/bin:/usr/local/bin:$PATH; lake comparator --config comparator.json'

# Export mode in a hardened container
docker run --rm --read-only --network none --cap-drop ALL \
  --memory 4g --memory-swap 4g --cpus 2 --pids-limit 256 \
  --tmpfs /tmp -v "$PWD:/workspace:ro" -w /workspace \
  --entrypoint bash kubona-lean:4.36.0-test -c \
  'export PATH=/opt/lean/bin:/usr/local/bin:$PATH; lake comparator \
   --config comparator.json \
   --challenge-from-export work/Challenge.export \
   --solution-from-export work/Solution.export \
   --inadvisably-no-sandbox'
```
