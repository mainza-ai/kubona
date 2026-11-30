---
type: source
name: External dependencies evidence (Lean 4, IBM QPU, ASB)
date: 2026-11-29
updated: 2026-11-29
tags: [source, lean4, qpu, asb, benchmarks, dependencies]
origin: "No single raw document: live repo/runtime probes on 2026-11-29 plus canonical GitHub/IBM links below."
status: source
---

# External dependencies evidence (Lean 4, IBM QPU, ASB)

## Lean 4 / math corpus

- Kubona `.gitmodules`: `submodules/math` → **https://github.com/openai/math**
  (Apache-2.0; public; default `main`).
- Pinned submodule commit: **`adc7f1241b42e322a6451854ab7e4b4c146bf78a`**
  (2026-10-06). Upstream `main` HEAD at probe: **`3344da59…`** (2026-11-25),
  so the subtree is stale.
- `submodules/math/lean/lean-toolchain`: `leanprover/lean4:v4.34.1`;
  `platform/contracts/lean-toolchain` matches.
- The math submodule contains a Lake project (`lakefile.lean`, `OAI.lean`,
  `ComparatorChallenges/`, pinned external Lean packages), not the Lean
  compiler itself.
- `platform/docker/Dockerfile.lean` builds `kubona-lean:4.34.1` from the
  **checksummed Lean release tarball** (amd64/arm64) plus the archived
  comparator v4.34.0 and lean4export; the image is present locally.
- No `lean`/`lake` binary on the host PATH; verification uses the Docker image
  or the host toolchain when installed.
- Latest upstream Lean release at probe: **v4.36.0** (2026-11-16).

## IBM Quantum

Live read-only `QiskitRuntimeService.usage()` on the configured instance:

```json
{
  "usage_consumed_seconds": 581,
  "usage_limit_seconds": 600,
  "usage_remaining_seconds": 19,
  "usage_consumed_ru": 9.615481,
  "usage_limit_ru": 10,
  "usage_remaining_ru": 0.384519,
  "usage_period": {"start_time": "2026-11-02T03:19:44Z",
                   "end_time": "2026-11-30T03:19:44Z"}
}
```

`/api/quantum/backends`: `ibm-qiskit` credential **ready**, `executable_now:true`,
telemetry **declared**, device `ibm_heron`. The current period has no meaningful
budget left for a new experiment.

## Autonomous Science Bench

- Canonical repo: **https://github.com/Open-SSI/autonomous-science-bench**
  (renamed from `Yibo-Wen/as-bench`), **Apache-2.0**, default `main`.
- Probe HEAD: `357dbed4e81d959f9c2d415042ef910d5f1c78e4` (2026-11-17),
  repo size ~9.7 MB.
- v0.1 is an **interactive benchmark, not a dataset**: budgeted
  design–build–test–learn campaigns with a lab sidecar (`runtime/asb_lab`),
  agent CLI (`asb`), verifier (`asb_verify`), Deno sandbox, Harbor tasks, and
  replay/twin/live backends. Discovery and learning gates are separate.
- Runtime can run without Docker for development (`tools/run_local.py`), or
  with Harbor + Docker.

## Other open-source lab/benchmark options

| Project | Repo | Licence | Fit / caveat |
|---|---|---|---|
| Autonomous Science Bench | Open-SSI/autonomous-science-bench | Apache-2.0 | **Best ASB match**; submodule + sidecar |
| MADSci | AD-SDL/MADSci | MIT (UChicago Argonne) | modular SDL orchestration; sidecar/reference |
| ARES OS 2.0 | AFRL-ARES/ARES | MIT | SDL orchestration; sidecar |
| Uni-Lab-OS | deepmodeling/Uni-Lab-OS | GPL-3.0 + proprietary device drivers | **not submodule-compatible** with Apache core |
| ScienceAgentBench | OSU-NLP-Group/ScienceAgentBench | MIT code; data CC-BY-4.0 (some upstream exceptions) | benchmark adapter |
| DiscoveryBench | allenai/discoverybench | ODC-By (database) | data/benchmark adapter |
| LAB-Bench | futurehouse/lab-bench (HF dataset) | CC-BY-SA-4.0 | data adapter; share-alike review |
| OpenScience | synthetic-sciences/openscience | Apache-2.0 | workbench/reference |
| autonomous-lab | albert-ying/autonomous-lab | Apache-2.0 | reference/experimental |
