---
name: Cross-Platform Sandbox Hosts
type: concept
tags: [deployment, sandbox, gvisor, macos, windows, wsl2, lima, security]
date: 2026-12-17
updated: 2026-12-17
status: adopted
sources: [source-architecture-paper, source-frontier-repo-audit-2026]
---

# Cross-Platform Sandbox Hosts

**Decision (2026-12-17).** Kubona's production workload boundary remains the
hardened `sandboxd` sidecar launching Linux runner images under **gVisor
`runsc`** (source-architecture-paper), consistent with the prior-art workload
sandbox discipline (source-frontier-repo-audit-2026). Because gVisor and
Kubona's runner images are Linux-only, macOS and Windows hosts achieve the same
boundary by running the Docker Compose stack inside a **Linux VM**:
**Lima/Colima on macOS** and a dedicated **WSL2 Linux distribution on Windows**,
each with Docker Engine + Compose + `runsc`. Docker Desktop direct is an
explicit development-only `runc` fallback and never counts as production
isolation.

## Why a Linux VM host is required

- gVisor is a Linux userspace application kernel ([gVisor quick start](https://gvisor.dev/docs/user_guide/quick_start/docker/));
  it cannot run natively on macOS or Windows. Kubona's runner images are also
  Linux images, so Windows-native Hyper-V/process containers cannot replace it
  ([Microsoft Hyper-V container boundary](https://learn.microsoft.com/en-us/virtualization/windowscontainers/manage-containers/hyperv-container)).
- Docker Desktop for macOS/Windows runs a Linux VM but does not offer a
  supported user mechanism to persist custom Docker runtimes across updates
  ([Docker Desktop feedback #364](https://github.com/docker/desktop-feedback/issues/364)).
- Rootless Docker + `runsc` can hit a systemd/polkit cgroup failure
  (`Access denied as the requested operation requires interactive
  authentication`, [gVisor issue #11543](https://github.com/google/gvisor/issues/11543)).
  In a rootless Linux VM, register a wrapper that executes
  `/usr/local/bin/runsc --ignore-cgroups "$@"` as the Docker `runsc` runtime;
  rootful Docker inside the VM can use plain `runsc install`.
- Apple `container` / Containerization (macOS 26+, Apple Silicon) provides
  per-container lightweight VMs, but its own CLI/API is not a Docker Engine
  socket/Compose engine ([apple/container](https://github.com/apple/container));
  it is a candidate future `sandboxd` backend, not a drop-in today.

## Options evaluated

| Option | Platforms | Boundary | Compose/Docker compatibility | Verdict |
|---|---|---|---|---|
| Lima/Colima Linux VM + Docker + `runsc` | macOS; analogous Linux hosts | gVisor + VM | Full Docker Engine/Compose; Linux runner images unchanged | **Adopted primary macOS path** |
| Dedicated WSL2 distro + Docker Engine + `runsc` | Windows 10/11 | gVisor + WSL2 VM | Full inside WSL2 | **Adopted primary Windows path** (pending Windows-user live validation) |
| Docker Desktop + explicit `runc` fallback | macOS, Windows | namespaces/cgroups/seccomp/read-only/net-none, **no gVisor** | Full; already implemented (`KUBONA_SANDBOX_ALLOW_RUNC=1`) | Explicit development fallback only; always labelled degraded |
| Docker Desktop manual `runsc` injection | macOS workaround; Windows unsupported | gVisor inside Docker Desktop VM | Fragile/unsupported; may reset | Not production; not documented as a supported path |
| Apple `container` / Containerization | macOS 26+, Apple Silicon | lightweight VM per OCI container | Separate CLI/API, not Docker socket/Compose | Future backend candidate; no current integration |
| Kata Containers / microVM runtimes | Linux/KVM, nested VM on macOS/Windows | per-container VM | Possible inside a Linux VM; nested virt/heavier | Future option; not required for current rail |
| WASM / Pyodide / language AST sandbox | any | in-process language sandbox | Cannot run native Qiskit/PySCF/scipy stack | Not viable for full runner |

## Prototype implementation and evidence (2026-12-17)

- `docs/local-deployment.md#cross-platform-hosts-macos--windows` documents the
  macOS Lima/Colima and Windows WSL2 guidance, host scratch/volume/port
  caveats, and Docker Desktop fallback limits.
- `scripts/sandbox-host-check.sh [--mode runsc|runc] [--smoke] [--image IMAGE]`
  checks Docker runtime advertisement, prints OS-specific remediation (macOS
  Lima/Colima, Windows WSL2, Linux `runsc`), and optionally runs a hardened
  `--network none --read-only --cap-drop ALL --user 1000:1000` smoke.
- Verified on the maintainer's macOS host: `--mode runsc` fails closed on
  Docker Desktop with macOS remediation; `--mode runc --smoke` passes with the
  explicit weaker-fallback warning.
- Verified inside the maintainer's existing Lima VM (`kubona-gvisor`): the
  rootless `runsc --ignore-cgroups` wrapper made `runsc` advertised and the
  hardened smoke pass (`OK (gVisor runtime=runsc; smoke=1; os=Linux)`).
  `scripts/gvisor-host-smoke.sh` additionally exercises the real `sandboxd`
  `/health` and `/v1/run` rail under `runsc` in CI.
- The VM is stopped after the test; its local rootful/rootless Docker config is
  a host environment detail, not a repository prerequisite. No live Kubona
  volumes or Docker Desktop configuration were changed.
- **Open validation:** the Windows WSL2 path is documented from the Linux VM
  requirements but has not been live-tested on Windows in this tree yet.
  Windows users are expected to exercise it and report issues or fixes.

## Operational constraints

- Give the VM a writable shared scratch path for `KUBONA_SANDBOX_SCRATCH`
  (and make any bind-mounted repo path writable as needed); Lima's default
  `/Users/<user>` mount may be read-only.
- Docker Desktop and the VM daemon have separate image/volume stores; migrate
  state with the hybrid `.kbenv` backup/restore flow or start a fresh VM-hosted
  stack.
- Use Lima's loopback port forwarding or run Compose inside the VM; browser
  access remains `http://localhost:3000`.
- Never silently downgrade the runtime: `/health` and the harness API must
  report the actual runtime, and `runc` must carry the honest no-gVisor
  security string.

Related: [[secrets-and-workload-isolation]] · [[security-and-pqc]] ·
[[docker-desktop-e2e-2026-11-30]] · [[platform-architecture-diagram]] ·
[[risks]]
