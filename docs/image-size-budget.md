# Container Image Size Budget

Measured on the prod Compose images (Docker 29.x, `linux/arm64`, 2026-12-16):

| Image | Size | Budget | Rationale |
|---|---:|---:|---|
| `kubona/kubonad:prod` | 296 MB | ≤ 512 MB | Go orchestrator + Rust QIR compiler + OpenSSL/age tooling |
| `kubona/console:prod` | 450 MB | ≤ 750 MB | Next.js standalone runtime + Node |
| `kubona/bridge:prod` | 4.27 GB | ≤ 5 GiB | Qiskit/Aer, PySCF, Stim, RDKit, PennyLane, quimb, pinned `uv.lock` compute stack, plus TeX Live for reproducible manuscript builds |

Decision (LB-P1-06): the bridge image size is **measured and budgeted**, not
silently growing. The MCP gateway (`kubona/mcp-*.yaml` compose service) reuses
the bridge image because it shares the same locked Python environment and tools;
splitting it into a separate slim image is a follow-up optimization that needs
its own dependency audit and smoke gate. `scripts/image-size-report.sh` prints
current sizes and fails when a budget is exceeded; CI `docker-smoke` runs it
after building the production images. Quantization/imagery: `qec-worker` and
runner images are separate and smaller (1–2 GB).
