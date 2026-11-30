---
name: Lean 4
type: entity
tags: [entity, tool, formal-verification, theorem-prover, programming-language]
date: 2026-10-08
updated: 2026-11-29
status: adopted
sources: [source-openai-math-corpus, source-lean-4-36-release-2026-11-29]
---

# Lean 4

**Lean 4** is an interactive theorem prover and functional programming language developed by Leonardo de Moura and the Lean community. It is based on the calculus of inductive constructions (CIC) and features dependent type theory, meta-programming, and an optimizing ahead-of-time compiler.

- **Toolchain in `openai/math`:** `leanprover/lean4:v4.34.1` (current
  production pin; **4.36.0** is the audited migration target)
- **Package manager:** Lake (`lakefile.lean`)
- **Mathematical library:** Mathlib4 (and specialized external repos)
- **Role in Kubona:** Formal verification backend for automated proof validation and epistemic certainty in scientific discovery.

---

## Technical Characteristics

1. **Axiom Discipline:**
   The standard Lean 4 axiomatic foundation consists of:
   - `propext`: Propositional extensionality.
   - `Quot.sound`: Quotients.
   - `Classical.choice`: Axiom of choice.
   Proofs that rely on these three axioms are considered fully classical and sound. The use of `sorryAx` (unproven gaps) or arbitrary ad-hoc axioms is strictly tracked and rejected by verification tools like [[comparator]].

2. **Lake Package Management:**
   In `openai/math/lean/lakefile.lean`, Lake coordinates over 20 external community and research libraries, compiling them into a unified verification library (`OAI`).

3. **Memory and Scalability:**
   Large formal libraries can exhaust system memory mappings. Lean 4 provides options such as `-DMMAP=OFF` and `GLIBC_TUNABLES=glibc.malloc.mmap_max=0:glibc.malloc.arena_max=1` to operate reliably in containerized sandbox environments.

---

## Role in Kubona's Architecture

Within Kubona's [[epistemic-curvature]] and [[science-discovery]] stack:
- **Sandbox Execution:** Lean 4 runs inside isolated container sandboxes ([[secrets-and-workload-isolation]]), invoked by autonomous agents to verify lemmas before claim publication.
- **Epistemic Weight:** Claims accompanied by a verified Lean 4 proof achieve an epistemic confidence $\rho = 1.0$ on the [[claim-credibility-wavefunctions|credibility curve]], serving as immutable anchor points for scientific discovery campaigns.

See also [[comparator]], [[openai-math]], [[formal-proof-verification-lean-comparator]], [[claim-credibility-wavefunctions]].

> ⚑ Correction (2026-11-18): the earlier recipe used
> `FROM leanprover/lean4:v4.34.1`. Upstream does **not** publish an official
> `leanprover/lean4` Docker image — the Docker Hub repository returns 404, and
> the only community image (`leanprovercommunity/lean4`) is a stale 2024
> snapshot — so that base could never resolve. The image now installs the
> checksummed `lean-4.34.1-linux{,_aarch64}.tar.zst` release asset (SHA-256
> pinned per architecture; BuildKit `TARGETARCH` selects it, after the first
> build attempt caught an x86_64 binary on this Apple Silicon host).
> `scripts/build-lean-sandbox.sh` reads the vendored `lean-toolchain`, refuses a
> Dockerfile/version mismatch, and verifies `lean --version` and `lake --version`
> in the built image. See
> https://github.com/leanprover/lean4/releases/tag/v4.34.1 and
> https://lean-lang.org/install/manual/ (the official path is elan; no official
> container is documented).

## Resource containment (Q-31, closed 2026-10-10)

Sandbox execution above is now a mechanism, not an aspiration
(`platform/kubona/eval/comparator_eval.py`, `platform/docker/Dockerfile.lean`):

- **Image:** `kubona-lean:4.34.1` built on `debian:trixie-slim` (glibc for
  landrun) from the checksummed `lean-4.34.1-linux{,_aarch64}.tar.zst` GitHub
  release asset, plus comparator v4.34.0, `lean4export` v4.34.0, and landrun
  v0.1.17; unprivileged user, `MALLOC_ARENA_MAX=2`; source stays vendored and
  is mounted at runtime. Build cache must be warmed at
  image-build time — runtime runs `--network none`, so an unwarmed first build
  would fail offline.
- **Caps on every run** (`LeanSandboxConfig`, unit-tested flag-for-flag):
  `--read-only`, `--network none`, `--cap-drop ALL`, `--memory/--memory-swap 4g`,
  `--cpus 2.0`, `--pids-limit 256`, `--tmpfs /tmp`, 600s timeout.
- **Precedence:** containerized lake → host lake → fail-closed AST containment
  with the reason recorded. Infra breakdowns (daemon/image/runtime) fall back;
  genuine proof failures NEVER degrade into a passing AST result (masked-failure
  guard on docker-level markers) — verified by test.
- **Host prerequisites (operator):** raise `vm.max_map_count` on Linux hosts
  (containers cannot raise it themselves); image build + one warm run before
  any production verification.
- **Build evidence (2026-11-18):** `kubona-lean:4.34.1` built on arm64 from the
  `linux_aarch64` release asset — `Lean (version 4.34.1,
  aarch64-unknown-linux-gnu, commit 5045d005…)`, `Lake version
  5.0.0-src+5045d00`; the hardened `--network none --read-only --cap-drop ALL`
  run reports the same Lean version. Manifest
  `sha256:e5effcbce273f8fc835b7608831b8f43f8fc32ce541bc72cab3b953e2a5e3a06`.
  The Mathlib warm (8,908 cache files) and a live challenge
  (`ThreeStateSupercritical`, `live_kernel_proven`, 0 `sorryAx`, signed
  attestation event 780) ran on 2026-11-18.

## Lean 4.36 (audited 2026-11-29)

Lean **4.36.0** shipped **2026-11-16** and is the latest stable release
(4.37.0-rc1 is a release candidate). It is a consolidation/performance release:
Mathlib builds roughly **12% faster**, Mathlib import time drops by ~6%, and the
toolchain now bundles `lake comparator`, `lake check`, `leanexport`,
`leanchecker-paranoid`, `lean4lean`, `nanoda`, `con-leche`, `con-ron`,
`lean-beam`, and `lean-beam-mcp`.

| Fact | Value |
|---|---|
| Current production pin | `leanprover/lean4:v4.34.1` (2026-09-24) |
| Migration target | `leanprover/lean4:v4.36.0` (2026-11-16) |
| Archived comparator | `leanprover/comparator` archived; last tag `v4.35.0`; merged into core at 4.35 |
| Sandbox | 4.34 uses `landrun`; 4.36 `lake comparator` uses `bwrap` |
| Mathlib 4.36 pin | `fc4f59e577feb1a4956671bc04ac18aaaf8cd842` |
| `openai/math` pin | still 4.34.1 (`adc7f12…`; upstream `3344da5…`, no 4.36 branch) |
| Corpus run | **400/405** challenge statements elaborate on 4.36; **5 documented exclusions** |

The full migration plan (L1–L8), rollback, acceptance gate, and the tested
4.36 image recipe (`Dockerfile.lean436` in the runbook) are in
[[lean-4-36-migration-audit-2026-11-29]] and
`docs/lean-4.36-migration-runbook-2026-11-29.md`. The default remains 4.34.1
until the 5 exclusions and the `OAI.*` solution build close; the measured
statement corpus is 400/405.

> ⚑ Correction (2026-11-29): the earlier external-dependency audit said
> "keep 4.34.1 until comparator/LeanArchitect support 4.36". Comparator support
> **already exists**: `lake comparator` and `lake check` are in core since
> 4.35.0 and bundled in 4.36.0. The real blockers are the `openai/math`/Mathlib
> 4.34.1 pin, the 400/405 corpus result (5 exclusions), the unbuilt OAI solutions, and the
> `landrun` → `bwrap` sandbox change. See
> [[lean-4-36-migration-audit-2026-11-29]].
