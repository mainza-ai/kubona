# Lean 4.36 migration runbook (2026-11-29)

Status: **opt-in, implemented; default remains 4.34.1**. The default rail stays
Lean **4.34.1** until the acceptance gate in §7 passes. This runbook records the
verified 4.36.0 facts and the concrete implementation path.

## 0. Implementation status (2026-11-29)

| Phase | Status | Artifact |
|---|---|---|
| **L1** opt-in image | **Implemented and built** | `platform/docker/Dockerfile.lean436`, `scripts/build-lean-sandbox-436.sh`; `kubona-lean:4.36.0` verified |
| **L2** corpus overlay | **Implemented** | `platform/lean436/` (`lean-toolchain`, `lakefile.toml`), `scripts/prepare-lean-436-corpus.py` |
| **L3** full corpus | **Measured: 405/405, 0 exclusions** | 405 statements on Mathlib `fc4f59e`; 18 patches in `platform/lean436/patches/`; see `docs/lean-4.36-corpus-results-2026-11-29.md` |
| **L4** comparator/check + export | **Implemented and live-tested** | `LeanSandboxConfig.from_env`, `lake comparator` source path, export builders, `verify_lean4_export`, CLI `--mode export`, `scripts/comparator-export-verify.py` |
| **L5** Lean Beam MCP | **Implemented (optional)** | `scripts/lean-beam-mcp.sh`; MCP `initialize`/`tools/list` live |
| **L6** default switch | **Blocked by gate** | 4.34.1 remains the default; the 4.36 dependency overlay reaches 18,303 jobs and the OAI source, with `RadialMoments` failing; full `lake build OAI` reached 171,722 jobs with 8,440 failures |
| **L7** rollback | **Implemented** | `KUBONA_LEAN_VERSION`, `KUBONA_LEAN_IMAGE`, `LeanSandboxConfig.from_env`; mission controller passes `--toolchain` |
| **L8** drift check | **Implemented** | `platform/kubona/eval/lean_release.py`, CI local-pin step; `--upstream` reports expected drift |

**Verification gate:** live 4.36 comparator/export/Beam runs passed; full
Python **1,519 passed / 0 skips**; Go green; Playwright **39/39**. Corpus:
**405/405, 0 documented exclusions**.

### Implemented commands

```bash
# L1: build the opt-in image
scripts/build-lean-sandbox-436.sh

# L2/L3: materialize the 4.36 statement overlay (Mathlib fc4f59e + patches)
scripts/prepare-lean-436-corpus.py --out /tmp/kubona-lean436-corpus --force
cd /tmp/kubona-lean436-corpus
lake update && lake exe cache get
# then run the 405 files (sequentially for reliable module-system companions)

# L4: two-stage export verification (build/export + hardened kernel replay)
PYTHONPATH=platform platform/.venv/bin/python scripts/comparator-export-verify.py \
  --lean-dir /tmp/lean436-proof --challenge Challenge --solution Solution \
  --theorems demo_add --image kubona-lean:4.36.0 --toolchain 4.36.0
# Relative --challenge-export/--solution-export paths resolve against --work-dir.
# The signed attestation records sandbox_mode, kernel_sandbox, sandbox_image, and
# isolation_note; export replay is container-isolated with the kernel sandbox
# disabled by design for NDJSON replay.

# L4: source-mode comparator (Linux userns host)
lake comparator --config ComparatorChallenges/<Name>.json --paranoid

# L5: optional Lean Beam MCP over stdio
scripts/lean-beam-mcp.sh

# L7: select the rail without editing code
export KUBONA_LEAN_VERSION=4.36.0
export KUBONA_LEAN_IMAGE=kubona-lean:4.36.0
# rollback: unset both or set KUBONA_LEAN_VERSION=4.34.1

# L8: local pin check; add --upstream for release/HEAD drift
PYTHONPATH=platform platform/.venv/bin/python -m kubona.eval.lean_release --root .
```

## 1. Verified facts

| Fact | Value |
|---|---|
| Lean 4.36.0 release | 2026-11-16 |
| 4.36.0 changes | 222 (66 features, 84 fixes, 11 refactors, 30 performance) |
| 4.34.1 release | 2026-09-24 |
| 4.35.0 release | 2026-10-12 (comparator merged into core) |
| 4.37.0-rc1 | 2026-11-18 (release candidate; not the target) |
| 4.36.0 linux amd64 SHA-256 | `2b7ab1ed8b92d2e6abfaf41344823b510064dbc9c0260cac73eb496ab2dea6eb` |
| 4.36.0 linux arm64 SHA-256 | `35471998152191ef809418ce5bf61f8fc5f209e5e3be05b48bdc4949fdb3e726` |
| 4.34.1 linux amd64 SHA-256 | `47bf4bbd78f70c2e9670598ab7124d92b6efb7330ff33e5fbb4030f6fd72e4e4` |
| 4.34.1 linux arm64 SHA-256 | `fdb974c2cdb4627e090d5d4007b913e09d13c4868720fb5594e22808b3de9e37` |
| Mathlib 4.36.0 pin | `fc4f59e577feb1a4956671bc04ac18aaaf8cd842` (2026-11-16) |
| `openai/math` pin | `adc7f1241b42e322a6451854ab7e4b4c146bf78a` (2026-10-06, still 4.34.1) |
| `openai/math` upstream HEAD | `3344da59991ed94f9ba711217b29c1d760badfa6` (2026-11-25, still 4.34.1) |
| Mathlib pin inside `openai/math` | `d13f23b723b8a846827a245b89c10fc7d3f11612` (4.34.1) |
| Corpus size | 10 GB total; 8.8 GB `.lake`; 121,734 OAI `.lean` files; 405 challenge files |

## 2. What changes in the image

The 4.36 toolchain tarball already contains the comparator and kernel stack:

```
lean  lake  lean-beam  lean-beam-mcp  leanexport  leanchecker-paranoid
lean4lean  nanoda_bin  con-leche  con-ron  leanir  leantar  ...
```

So the 4.36 image does **not** need:

- a clone and build of `leanprover/comparator` (archived);
- a separate `lean4export` build;
- `landrun` (the sandbox is now `bwrap`).

It **does** need:

- `bubblewrap` (bwrap) for source-mode `lake comparator`;
- a writable `/run/user` directory (bwrap mounts a tmpfs there);
- the checksummed release tarball selected by `TARGETARCH`.

### Reference Dockerfile (opt-in)

Save as `platform/docker/Dockerfile.lean436` and build only when testing the
4.36 rail. Do not replace `Dockerfile.lean` until the acceptance gate passes.

```dockerfile
FROM debian:trixie-slim

ARG TARGETARCH
ARG LEAN_VERSION=4.36.0
ARG LEAN_LINUX_AMD64_SHA256=2b7ab1ed8b92d2e6abfaf41344823b510064dbc9c0260cac73eb496ab2dea6eb
ARG LEAN_LINUX_ARM64_SHA256=35471998152191ef809418ce5bf61f8fc5f209e5e3be05b48bdc4949fdb3e726

LABEL org.opencontainers.image.title="kubona-lean"
LABEL org.opencontainers.image.description="Lean 4.36.0 comparator/proof sandbox (opt-in)"
LABEL org.opencontainers.image.version="${LEAN_VERSION}"

ENV MALLOC_ARENA_MAX=2 \
    PATH="/opt/lean/bin:/usr/local/bin:${PATH}"

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        bubblewrap ca-certificates curl gcc git libc6-dev libgmp-dev libgmp10 zstd \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /run/user \
    && chmod 1777 /run/user

RUN set -eu; \
    case "${TARGETARCH:-amd64}" in \
      amd64) A=""; S="${LEAN_LINUX_AMD64_SHA256}" ;; \
      arm64) A="_aarch64"; S="${LEAN_LINUX_ARM64_SHA256}" ;; \
      *) echo "unsupported TARGETARCH='${TARGETARCH}'" >&2; exit 1 ;; \
    esac; \
    curl -fsSL -o /tmp/lean.tar.zst \
      "https://github.com/leanprover/lean4/releases/download/v${LEAN_VERSION}/lean-${LEAN_VERSION}-linux${A}.tar.zst"; \
    echo "${S}  /tmp/lean.tar.zst" | sha256sum -c -; \
    mkdir -p /opt/lean; \
    tar --zstd -xf /tmp/lean.tar.zst -C /opt/lean --strip-components=1; \
    rm /tmp/lean.tar.zst; \
    lean --version; \
    lake --version

RUN useradd --create-home --shell /bin/bash lean \
    && mkdir -p /workspace \
    && chown lean:lean /workspace

USER lean
WORKDIR /workspace
ENTRYPOINT ["lake"]
CMD ["--version"]
```

Build (BuildKit selects the host arch):

```bash
docker build --build-arg TARGETARCH=arm64 \
  -f platform/docker/Dockerfile.lean436 \
  -t kubona-lean:4.36.0 platform
```

Verify the toolchain and the bundled comparator:

```bash
docker run --rm --entrypoint lean kubona-lean:4.36.0 --version
docker run --rm --entrypoint lake kubona-lean:4.36.0 --version
docker run --rm --entrypoint lake kubona-lean:4.36.0 comparator --help
docker run --rm --entrypoint lake kubona-lean:4.36.0 check --help
```

Expected: `Lean (version 4.36.0, ...)`, `Lake version 5.0.0-src+...`, and both
command help texts.

## 3. Source-mode comparator (needs bwrap)

`lake comparator` requires a `lake-manifest.json` and builds/exports the
project inside a bwrap sandbox. It needs unprivileged user namespaces or a
setuid-root bwrap.

On a Linux host/CI with user namespaces:

```bash
docker run --rm --read-only --network none --cap-drop ALL \
  --memory 4g --memory-swap 4g --cpus 2 --pids-limit 256 \
  --user "$(id -u):$(id -g)" \
  --tmpfs /tmp -v "$PWD/submodules/math/lean:/workspace:rw" -w /workspace \
  --entrypoint bash kubona-lean:4.36.0 -c \
  'export HOME=/tmp; lake comparator --config ComparatorChallenges/<Name>.json --paranoid'
```

On Docker Desktop the LinuxKit kernel does **not** allow the bwrap namespace
setup. The verified workaround is `--privileged`, which is unacceptable for
production. Use export mode (§4) there, or run the comparator on a Linux host.
For the supported cross-platform sandbox host profile (Linux VM with Docker
Engine + gVisor `runsc`: Lima/Colima on macOS, dedicated WSL2 on Windows), see
[`local-deployment.md` §Cross-platform hosts](local-deployment.md#cross-platform-hosts-macos--windows).

Observed on Docker Desktop:

| Flags | Result |
|---|---|
| default | `bwrap: No permissions to create a new namespace` |
| `--security-opt seccomp=unconfined` | bwrap starts, but `Can't mount proc on /proc` |
| `--security-opt apparmor=unconfined` | same proc-mount failure |
| `--cap-add SYS_ADMIN` | same proc-mount failure |
| `--privileged` | full comparator pass (not production-safe) |

### Verified Linux userns host (Colima, 2026-11-30)

A Colima VM was used as a real Linux host:

```bash
colima start --cpu 4 --memory 16 --disk 60
colima ssh -- sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0
# install the checksummed 4.36.0 aarch64 tarball into /opt/lean in the VM
colima ssh -- bash -lc '
  export PATH=/opt/lean/bin:$PATH
  cd /tmp/lean436-vm
  lake comparator --config comparator.json --paranoid
'
```

Verified environment: Ubuntu 24.04.4, kernel `6.8.0-117-generic`, bwrap 0.9.0,
Lean 4.36.0. `bwrap --dev-bind / / --unshare-all --die-with-parent /bin/true`
passes as non-root, and the source-mode comparator accepted the proof under
all five kernels. This is the non-privileged source-mode path; Docker Desktop
still needs the export-replay path in §4.

## 4. Export-mode comparator (hardened container)

This separates untrusted build/export from trusted kernel replay.

### Stage 1 — build and export

```bash
# The Mathlib cache must be warmed before this offline stage
# (lake update + lake exe cache get with network, then run this).
docker run --rm --network none \
  --memory 8g --memory-swap 8g --cpus 4 --pids-limit 512 \
  --user "$(id -u):$(id -g)" \
  -v "$PWD/submodules/math/lean:/workspace:rw" -w /workspace \
  --entrypoint bash kubona-lean:4.36.0 -c '
    export HOME=/tmp
    mkdir -p work
    lake build <ChallengeModule> <SolutionModule>
    # Replace <theorem_names> with the challenge theorem names.
    TARGETS=(propext Quot.sound Classical.choice Quot Quot.mk Quot.lift Quot.ind \
      Nat.add Nat.sub Nat.mul Nat.pow Nat.gcd Nat.div Nat.mod Nat.beq Nat.ble \
      Nat.land Nat.lor Nat.xor Nat.shiftLeft Nat.shiftRight String.ofList \
      Char.ofNat List eagerReduce Nat String String.mk Char optParam autoParam \
      semiOutParam outParam <theorem_names>)
    lake env leanexport <ChallengeModule> -- "${TARGETS[@]}" > work/Challenge.export
    lake env leanexport <SolutionModule> -- "${TARGETS[@]}" > work/Solution.export
  '
```

The export includes the theorem names and the standard dependency closure.
The build stage is untrusted; it must have no network and resource caps.

### Stage 2 — replay in a hardened container

```bash
docker run --rm --read-only --network none --cap-drop ALL \
  --memory 4g --memory-swap 4g --cpus 2 --pids-limit 256 \
  --tmpfs /tmp -v "$PWD/submodules/math/lean:/workspace:ro" -w /workspace \
  --entrypoint bash kubona-lean:4.36.0 -c '
    export HOME=/tmp
    lake comparator --config ComparatorChallenges/<Name>.json \
      --challenge-from-export work/Challenge.export \
      --solution-from-export work/Solution.export \
      --inadvisably-no-sandbox
  '
```

Why `--inadvisably-no-sandbox` is acceptable **only in this mode**:

- No project source is built or executed; only the NDJSON export is read.
- The only executable is the trusted Lean kernel/checker replay.
- The container is read-only, no-network, cap-drop ALL, and resource-capped.
- The trust boundary is the kernel/export parser, not the untrusted project.

Record in the ledger: `stage=build+export`, `stage=kernel_replay`,
`image_digest`, `toolchain=4.36.0`, `sandbox_mode=export_replay_no_bwrap`,
`trust_boundary=trusted_kernel_only`. Do not record a source-mode
`live_kernel_proven` result from export mode without the stage fields.

### Verified results

| Case | Result |
|---|---|
| Valid export | `Lean default kernel accepts the solution` / `Your solution is okay!`, exit 0 |
| `sorry` solution export | `Illegal axiom detected: 'sorryAx'`, exit 1 |
| Mismatched statement export | rejected (exit 1; the observed message was `Illegal axiom detected: 'sorryAx'`, less precise than the source-mode statement mismatch, but still a rejection) |

## 5. Mathlib 4.36 and the corpus

Minimal 4.36 project:

```toml
# lakefile.toml
name = "corpus436"
version = "0.1.0"

[[require]]
name = "mathlib"
git = "https://github.com/leanprover-community/mathlib4.git"
rev = "fc4f59e577feb1a4956671bc04ac18aaaf8cd842"
```

```bash
lake update
lake exe cache get   # 9,117 files in the verified run
lake env lean ComparatorChallenges/<Name>.lean
```

### Sample result

- 30 challenge files sampled from 405.
- **28 passed** elaboration (only the `sorry` warning).
- **2 failed (6.7%)**:
  - `CKSBondiPenrose.lean:2548` — `metric.symm` vs `inducedInner` type
    mismatch.
  - `IndividualStrongInfiniteness.lean:206` — heartbeat timeout at `whnf`
    (200,000) and missing algebra fields.
- A demo challenge + solution with Mathlib 4.36 built (18,255 jobs) and passed
  `lake comparator` under bwrap.
- Mathlib 4.36 emits a non-fatal warning when a file imports `Mathlib`
  without `module`: `consider adding module to the start of this file`.

The full run measured **405/405**, with **0 documented exclusions** and 18
minimal patches. Do not treat the statement run as the `OAI.*` solution build.

## 6. `lake check` gotcha

`lake check` checked the project's **last** default target when several were
configured (observed in 4.36.0):

- `defaultTargets = ["Challenge", "Solution"]` → checked `Solution`, accepted
  the project even though `Challenge` had `sorry`.
- `defaultTargets = ["Solution", "Challenge"]` → checked `Challenge`, rejected
  `sorryAx`.

For a proof gate, use one target per project or `lake comparator` with explicit
challenge/solution modules.

## 7. Migration plan and acceptance gate

### L1 — opt-in image

- Add `Dockerfile.lean436` (above).
- Keep `kubona-lean:4.34.1` and `Dockerfile.lean` as default.
- Add a test that the 4.36 digests are the official release-asset digests.

### L2 — corpus fork/overlay

- Fork `openai/math` (or add a `lean436/` overlay) with:
  - `lean-toolchain` = `leanprover/lean4:v4.36.0`;
  - Mathlib = `fc4f59e577…`;
  - each of the other 30+ pinned dependencies at a 4.36-compatible commit.
- Pin the fork in `.gitmodules` or the build script; do not edit the upstream
  submodule in place.

### L3 — full corpus

- Run all 405 challenge files on 4.36.
- Classify failures: Mathlib API, heartbeat, timeout, module warning.
- Patch minimally; no `sorry`; record each patch and its reason.
- Acceptance: **405/405** elaborate, or a documented exclusion list.
  Current: **405/405, 0 documented exclusions**.

### L4 — adapter

- Replace `env comparator ...` with `lake comparator --config ...`.
- Add `lake check` for single-target projects.
- Add the two-stage build/export + hardened replay path.
- Keep a 4.34.1 fallback selected by `KUBONA_LEAN_IMAGE`.
- Acceptance: valid proof passes; `sorry` and wrong statement rejected; ledger
  records image digest, stage, and trust boundary.

### L5 — Lean Beam

- Optional assistant sidecar/config for OpenCode/Kubona agents:
  `lean-beam-mcp` (stdio JSON-RPC, protocol 2025-11-25, tools `lean_sync`,
  `lean_run_at`, `lean_goals`, `lean_todo`, ...).
- Label it **assistant only**: probes are not an OS sandbox and may perform IO.
- Do not use it as the verification boundary.

### L6 — default switch

- Only after L3/L4 pass:
  - `platform/contracts/lean-toolchain` → 4.36.0;
  - `platform/docker/Dockerfile.lean` → 4.36.0 digests/tools;
  - `LeanSandboxConfig.image` → `kubona-lean:4.36.0`;
  - `scripts/build-lean-sandbox.sh` and the runbook updated.
- Run the full Python/Go/Playwright gate.

### L7 — rollback

- Keep the 4.34.1 image and submodule pin until L6 is green.
- Add `KUBONA_LEAN_VERSION` alongside `KUBONA_LEAN_IMAGE`; record both in the
  ledger/attestation.
- If any corpus challenge fails after L6, revert the default to 4.34.1; the
  4.36 image remains available for diagnosis. Old attestations stay valid
  because they record the image and proof hash.

### L8 — drift check

- Add a release-sync check for Lean, Mathlib, and `openai/math` pins.
- Fail when the pin is stale beyond a configured window or when the upstream
  toolchain changes.

### Acceptance gate (all required)

1. 405/405 challenge files elaborate on 4.36 (or documented exclusions).
   Current: **405/405, 0 documented exclusions**; L6 remains blocked. The OAI
   target still needs `RadialMoments`; the full `lake build OAI` reached
   171,722 jobs with 8,440 failures (4,770 missing Mathlib `.ir`/
   `.olean.server` artifacts plus source-level 4.36 `Set`/API changes).
2. A known challenge passes `lake comparator --paranoid` (all five kernels).
3. `sorry` and mismatched statements are rejected.
4. The hardened export-replay path passes a valid export and rejects `sorry`.
5. Full Python/Go/Playwright gate is green.
6. The ledger records image digest, toolchain pin, stage, and trust boundary.
7. Rollback to 4.34.1 is exercised and documented.

## 8. Rollback commands

```bash
# Keep using the 4.34.1 rail
export KUBONA_LEAN_IMAGE=kubona-lean:4.34.1
export KUBONA_LEAN_VERSION=4.34.1

# Verify the old rail
scripts/build-lean-sandbox.sh
docker run --rm --entrypoint lean kubona-lean:4.34.1 --version
python3 -m pytest platform/tests/test_lean_sandbox_pin.py -q
```

Do not rewrite historical ledger attestations; they record the image and proof
hash that actually ran.

## 9. References

- Lean 4.36.0 release:
  https://github.com/leanprover/lean4/releases/tag/v4.36.0
- Lean 4.36.0 release notes:
  https://lean-lang.org/doc/reference/latest/releases/v4.36.0/
- Comparator (archived):
  https://github.com/leanprover/comparator
- Comparator-from-export test:
  https://github.com/leanprover/lean4/tree/v4.36.0/tests/lake/tests/comparator-from-export
- Mathlib 4.36.0 bump:
  https://github.com/leanprover-community/mathlib4/commit/fc4f59e577feb1a4956671bc04ac18aaaf8cd842
- `openai/math`:
  https://github.com/openai/math
- Wiki report:
  `wiki/concepts/lean-4-36-migration-audit-2026-11-29.md`
