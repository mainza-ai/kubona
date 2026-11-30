---
type: concept
name: External dependencies audit — Lean 4, IBM QPU, ASB (2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [audit, dependencies, lean4, qpu, ibm, asb, benchmarks, plan]
sources: [source-external-dependencies-2026-11-29, source-autonomous-science-frontier-2026, source-architecture-paper]
status: tracked
---

# External dependencies audit — Lean 4, IBM QPU, ASB (2026-11-29)

> **Question.** Which of the mission-mode “honest limits” are truly external,
> which are already present in Kubona, and what concrete submodule/sidecar
> decisions should the plan make?

## Verdict

- **Lean 4 is already present — but not as the Lean compiler submodule.** Kubona
  vendors **`openai/math`** as `submodules/math` (Apache-2.0), a Lean 4
  formalization project with `ComparatorChallenges`, and pins the compiler via
  `lean-toolchain` + a checksummed `kubona-lean:4.34.1` image. The submodule is
  **stale** (Oct 6 vs upstream Nov 25), but the toolchain/image exists.
- **Do not add Lean 4 itself as a git submodule.** Lean is a compiler/toolchain;
  the standard reproducibility unit is `lean-toolchain` + elan/lake + a pinned
  image. Kubona already does this.
- **Quantum hardware is real and tested, but the current Open Plan period has
  only 19 s / 0.384519 RU left.** Verified live via `QiskitRuntimeService.usage()`
  (581/600 s, 9.615481/10 RU, period ends 2026-11-30). A new experiment needs the
  next cycle or a paid instance; it is a **spend/scheduling blocker**, not a
  missing code capability.
- **ASB is open source and a strong fit:** `Open-SSI/autonomous-science-bench`
  (formerly `Yibo-Wen/as-bench`), **Apache-2.0**, v0.1 interactive benchmark with
  replay/twin/live lab backends, discovery + learning gates, a lab sidecar and
  verifier. It is the best candidate for a pinned **submodule + sidecar**.

## 1. Lean 4 — what Kubona actually has

| Fact | Evidence |
|---|---|
| Math corpus submodule | `.gitmodules`: `submodules/math` → `https://github.com/openai/math` (Apache-2.0, public) |
| Pinned commit | `adc7f124…` (2026-10-06); upstream `main` HEAD `3344da59…` (2026-11-25) — **stale** |
| Lean project inside | `submodules/math/lean`: `lakefile.lean`, `OAI.lean`, `ComparatorChallenges/`, many pinned Lean deps |
| Toolchain pin | `lean-toolchain` = `leanprover/lean4:v4.34.1`; `platform/contracts/lean-toolchain` matches |
| Compiler image | `kubona-lean:4.34.1` present locally; built from checksummed Lean release tarballs (amd64/arm64) + archived comparator/lean4export |
| Host compiler | **no `lean`/`lake` on PATH**; verification uses the image or a host toolchain if installed |
| Latest Lean | v4.36.0 (2026-11-16) — not used because the vendored comparator is pinned to the 4.34 line |

### Gap

- **G-LEAN-01:** the math submodule is ~7 weeks stale versus upstream. New
  challenges/package pins are not in the tree.
- **G-LEAN-02:** no automated upstream-sync check for `submodules/math`.
- **G-LEAN-03:** compiler and comparator are coupled at 4.34.1; upgrading Lean
  to 4.36 before comparator support would break the formally verified rail.
- **G-LEAN-04:** proof synthesis still needs an external proof model; the
  compiler/image is not the missing piece.

### Decision

- **Do not add `leanprover/lean4` as a submodule.** Keep `lean-toolchain` +
  `kubona-lean` image as the compiler unit; add `submodules/math` update
  cadence. If a compiler source checkout is ever needed, use a sidecar/build
  cache, not a second submodule.
- **D1:** update `submodules/math` to a reviewed upstream commit (start with
  `3344da5`), run the comparator suite and a known challenge, and record the
  commit in `.gitmodules`/runbook.
- **D2:** keep 4.34.1 until comparator/LeanArchitect support 4.36; a 4.36 image
  is a separate toolchain experiment, never a silent swap.

## 2. IBM Quantum — real, tested, but nearly out of Open Plan budget

Live read-only probe:

```
usage_consumed_seconds = 581 / 600
usage_remaining_seconds = 19
usage_consumed_ru = 9.615481 / 10
usage_remaining_ru = 0.384519
period = 2026-11-02T03:19:44Z .. 2026-11-30T03:19:44Z
```

`/api/quantum/backends`: `ibm-qiskit` credential ready, executable now, device
`ibm_heron`, telemetry **declared**. Prior live evidence includes governed
`ibm_fez`/`ibm_marrakesh` runs with measured settlement; the historical paid/free
distinction remains operator-owned.

### Gap

- **G-QPU-01:** 19 s is insufficient for a meaningful R2/advantage run; no new
  hardware evidence can be produced this period.
- **G-QPU-02:** no mission-level “hardware spend envelope” that pre-registers
  shots/seconds/claims and refuses over-budget.
- **G-QPU-03:** the advantage adapter has no real hardware+classical challenger
  instance to consume; code is ready, evidence is not.

### Decision

- **D3:** require the next Open Plan cycle or a paid instance; pre-register the
  run (backend, layout, shots, metric, max seconds, claim gate) before dispatch;
  use `KUBONA_IBM_MAX_EXECUTION_SECONDS` and the existing mandate/settlement rail.
  Do not claim current hardware capability beyond recorded evidence.

## 3. ASB — the strongest open-source lab benchmark

- Repo: **https://github.com/Open-SSI/autonomous-science-bench**
  (renamed from `Yibo-Wen/as-bench`), **Apache-2.0**, HEAD `357dbed4…`.
- v0.1: budgeted, closed-loop campaigns with a lab sidecar (`runtime/asb_lab`),
  agent CLI (`asb`), verifier (`asb_verify`), Deno sandbox, Harbor tasks, and
  **replay / twin / live** backends.
- Two gates: **discovery** (did the agent measure good designs?) and
  **learning** (does its model rank held-out designs?); reward only if both pass.
- Runs without Docker for development (`tools/run_local.py`), or with Harbor +
  Docker.

### Integration options

| Option | Verdict |
|---|---|
| **Pinned submodule + sidecar** | **Adopt:** `submodules/asb` at `357dbed…` for tasks/runtime; run `asb-lab` as a compose profile (replay/twin first); Kubona mission adapter calls the lab API and verifier. Apache-2.0 is core-compatible; the sidecar keeps Harbor/Deno/Docker out of core. |
| Docker-only benchmark image | Viable but loses task provenance/versioning in-tree; prefer submodule. |
| Copy tasks into Kubona | Reject: forks upstream, breaks licence/attribution and updates. |
| Live lab backend | Defer until a physical lab partner; replay/twin first. |

### Other open-source options

| Project | Licence | Decision |
|---|---|---|
| **MADSci** (`AD-SDL/MADSci`) | MIT (UChicago Argonne) | Optional SDL sidecar/reference; not embedded |
| **ARES OS 2.0** (`AFRL-ARES/ARES`) | MIT | Optional SDL sidecar; not embedded |
| **Uni-Lab-OS** (`deepmodeling/Uni-Lab-OS`) | GPL-3.0 + proprietary device drivers | **No submodule**; reference only |
| **ScienceAgentBench** (`OSU-NLP-Group`) | MIT code; data CC-BY-4.0 with upstream exceptions | Benchmark adapter, licence-tagged per task |
| **DiscoveryBench** (`allenai`) | ODC-By database | Data/benchmark adapter |
| **LAB-Bench** (`futurehouse`, HF) | CC-BY-SA-4.0 | Data adapter; share-alike review |
| **OpenScience** (`synthetic-sciences`) | Apache-2.0 | Reference/workbench, optional sidecar |
| **autonomous-lab** (`albert-ying`) | Apache-2.0 | Reference/experimental |

### Decision

- **D4:** add **`submodules/asb` pinned to `357dbed…`** and an `asb-lab`
  sidecar profile (replay first, twin second, live last). Implement the Kubona
  `benchmark_gate` adapter against ASB Lab API v1; preserve task provenance and
  licence notices.
- **D5:** MADSci/ARES as optional MIT sidecars; Uni-Lab-OS excluded from
  submodules due GPL/proprietary drivers; ScienceAgentBench/DiscoveryBench/
  LAB-Bench as licence-tagged data adapters, not vendored code.

## 4. Concrete implementation plan

| Phase | Work | Acceptance |
|---|---|---|
| **D1** | Sync `submodules/math` to reviewed upstream commit; run comparator suite + one known challenge; record commit | Comparator green; commit pinned; no toolchain drift |
| **D2** | Keep 4.34.1 compiler/image; add a 4.36 compatibility spike only after comparator support | 4.34.1 remains default; 4.36 experiment isolated |
| **D3** | QPU spend gate: next-cycle/paid pre-registration, max seconds, claim gate, settlement | A small governed run is authorized, measured, and settled; no overrun |
| **D4** | Add `submodules/asb` + `asb-lab` replay sidecar + Kubona adapter | ASB replay campaign runs end to end; discovery/learning gates reported |
| **D5** | Optional MADSci/ARES sidecars; data adapters with licence metadata | Licence/provenance tests; no GPL/proprietary code in core |
| **D6** | Benchmark scorecard: version/date/cost/integrity; freeze anchors | External benchmark run is reproducible and versioned |

## 5. Decisions

| Q | Decision |
|---|---|
| **Q-127** | **Lean 4 compiler is not a submodule**; use `lean-toolchain` + pinned image. `submodules/math` is the formalization corpus and must be synced separately. |
| **Q-128** | Keep comparator/toolchain at **4.34.1** until upstream comparator support; a 4.36 image is a separate, reversible experiment. |
| **Q-129** | QPU experiments require **next-cycle or paid spend** with pre-registered seconds/claims; 19 s remaining is insufficient. |
| **Q-130** | Adopt **ASB** as pinned `submodules/asb` + `asb-lab` sidecar (replay/twin first). |
| **Q-131** | MADSci/ARES are optional **MIT sidecars**; Uni-Lab-OS is **not submodule-compatible** (GPL + proprietary drivers). |
| **Q-132** | Benchmark data keeps **licence/provenance per task**; no silent relicensing of CC-BY/CC-BY-SA/ODC-By content. |

## Verification performed

- Repo: `.gitmodules`, submodule status/commit, `lean-toolchain`, Lake config,
  Docker image presence, no host `lean`.
- Live IBM: `QiskitRuntimeService.usage()` 581/600 s and 19 s remaining;
  `/api/quantum/backends` ready/executable.
- ASB: canonical repo, Apache-2.0, HEAD, replay/twin/live architecture.
- Other repos: GitHub API licence/branch probes; MADSci/ARES MIT;
  Uni-Lab GPL/proprietary; ScienceAgentBench MIT + CC-BY; DiscoveryBench ODC-By;
  LAB-Bench CC-BY-SA.
- No code/submodule change landed in this pass; decisions are concrete.

## Related

[[mission-mode-honest-limits-2026-11-29]] ·
[[autonomous-scientific-mission-mode-2026-11-29]] ·
[[source-external-dependencies-2026-11-29]] ·
[[source-autonomous-science-frontier-2026]] ·
[[integration-topology-and-licence-discipline]] · [[roadmap]] · [[questions]]
