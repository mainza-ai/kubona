# Container Image Size Budget

Measured on the prod Compose images (Docker 29.x, `linux/arm64`, release dry-run at `994ebf84`, 2026-12-16):

| Image | Size | Budget | Rationale |
|---|---:|---:|---|
| `kubona/kubonad:prod` | 298 MB | ≤ 512 MB | Go orchestrator + Rust QIR compiler + OpenSSL/age tooling |
| `kubona/console:prod` | 451 MB | ≤ 750 MB | Next.js standalone runtime + Node |
| `kubona/bridge:prod` | 4.27 GB | ≤ 5 GiB | Qiskit/Aer, PySCF, Stim, RDKit, PennyLane, quimb, pinned `uv.lock` compute stack, plus TeX Live for reproducible manuscript builds |
| `kubona/mcp:prod` | 2.02 GB | ≤ 2.5 GiB | Slim gateway (`Dockerfile.mcp`): pinned base deps + Qiskit/Aer/Runtime execution extra, no chemistry/QEC extras or TeX Live; keeps the in-process execution tools working while dropping ~2.25 GB versus the bridge image |

Decision (LB-P1-06 / LB-P4-02): the bridge and MCP images are **split and
measured/budgeted**. The MCP gateway previously reused the full compute+TeX
bridge image; it now builds from `Dockerfile.mcp` with the exact same `uv.lock`
and Qiskit extras required by the in-process execution server, while chemistry,
QEC and TeX remain in the bridge image where those workflows execute. Both
budgets are enforced by `scripts/image-size-report.sh`; CI `docker-smoke`
builds all prod images, checks OCI labels, and runs the report. Quantization/
imagery: `qec-worker` and runner images are separate and smaller (1–2 GB).
