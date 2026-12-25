# Kubona Platform

Production-hardened, local-private foundation for quantum computing, AI-assisted scientific discovery, and governed agent execution.

- **Repository:** <https://github.com/mainza-ai/kubona> (public)
- **Status:** early-stage (`v0`) local-private foundation; live generated counts are in [`../docs/repo-counts.md`](../docs/repo-counts.md) — do not hard-code numbers in prose.
- **Operator docs:** [`../docs/README.md`](../docs/README.md), [`../docs/local-deployment.md`](../docs/local-deployment.md), [`../docs/testing.md`](../docs/testing.md), [`../docs/crypto/PQC_GUIDE.md`](../docs/crypto/PQC_GUIDE.md), [`../docs/crypto/CRYPTO_POLICY.md`](../docs/crypto/CRYPTO_POLICY.md)
- **Blueprint wiki:** [`../wiki/overview.md`](../wiki/overview.md), [`../wiki/roadmap.md`](../wiki/roadmap.md), [`../wiki/index.md`](../wiki/index.md)

> Hosted CI is authoritative for a pushed commit. See `.github/workflows/ci.yml` and `console-e2e.yml`; run the same gates locally before landing changes.

## Runtime topology

```
Browser (:3000 console, loopback)
   │ HTTP/SSE (cookie session or explicit break-glass token; optional TLS proxy)
   ▼
Go orchestrator `kubonad` (:8080, 127.0.0.1 default)
   ├─ SQLite WAL ledger (schema 37: hash chain, dual signatures, Merkle transparency,
   │  at-rest envelope metadata, optional SLH-DSA checkpoint co-signatures, normalized QEC runs)
   ├─ jobs/admission, cost governance, mandates, tenants/grants/UCAN, agents, A2A,
   │  research kernel, QEC/lab/mission rails, LLM/atlas provider boundary
   ├─ gRPC over Unix-domain socket (bearer token + HMAC session assertion)
   │     ▼
   │  Python bridge `platform/bridge` — Qiskit 2.6.2 / Aer 0.18.4 / Runtime 0.53.0,
   │  PySCF 2.15.0, PennyLane, Stim, RDKit, quimb, manuscript/TeX pipeline
   ├─ HTTP (loopback; optional TLS listeners/proxy)
   │     ▼
   │  Python MCP gateway (:8123, 9 servers / 96 tools; unified stdio + Streamable HTTP /mcp + legacy /rpc)
   └─ HTTPS egress → IBM/other QPU providers, LLM APIs (opt-in BYOK), Atlas (opt-in),
      Hugging Face, Zenodo, OpenAlex/EPO/Lacuna sidecars, alert webhooks
```

Rust crates in `platform/crates` provide the zero-dependency QIR compiler core (`qir-core`), information-flow lattice primitives (`ifc-core`), and protein structural alignment accelerator (`bioalign-core`). `platform/console` is the Next.js 16 / React 19 Sovereign Observatory Console.

## Repository layout

| Path | Role |
|---|---|
| `core/` | Go orchestrator `kubonad` (`pkg/api`, `pkg/ledger`, `pkg/crypto`, `pkg/jobs`, `pkg/research`, `pkg/skills`, `pkg/evals`, `pkg/agents`, `pkg/llm`, `pkg/sandbox`, `pkg/vault`, `pkg/grants`, `pkg/witness`, `cmd/kubonad`) |
| `kubona/` | Python runtime: MCP gateway/servers, `crypto` facades, providers, QEC/lab/mission/research, ML self-reliance spine, sampler, crypto audit agent, governance, identity |
| `bridge/` | Python gRPC compute bridge (simulators, Qiskit Runtime/QEM, PySCF anchors, QEC/Stim, lattice/DMRG, manuscripts) |
| `console/` | Next.js + React + Tailwind Sovereign Console with WebCrypto custody, workbench, results/pipeline/publication/mission surfaces, crypto posture/audit panel |
| `crates/` | Rust `qir-core` (OpenQASM→QIR LLVM/JSON lowering), `ifc-core` (confidentiality lattice), and `bioalign-core` (BioAlign v2 C-alpha structural alignment accelerator) |
| `contracts/` | Shared JSON contracts: experiment results, OpenAPI/inventory snapshots, rate cards, MCP catalog, event taxonomy, crypto vectors/policy pack/CBOM link, provider TLS baseline, dependency-audit exceptions |
| `docker/` | Production Compose stack (`compose.prod.yml`), optional profiles (`backup`, `openbao`, `tls-proxy`, `sandbox`, `qec-worker`), `compose.sandbox.yml` overlay, dormant separate Hindsight pgvector compose file, digest-pinned Dockerfiles |
| `docs/` | Public engineering/governance docs (`contribution-governance.md`, `security-review.md`) |
| `scripts/` | Local CI helpers (`platform/scripts/ci.sh`), proto generation, etc. |
| `tests/`, `bridge/tests` | Pytest suites; `core/**/*_test.go`; `console/src/**/*.test.ts(x)` and Playwright E2E |

## Quick start (local-private Docker stack)

Prerequisites: Docker Compose v2; host tooling for native development is listed in the root [`README.md`](../README.md).

```bash
cp .env.example .env
chmod 600 .env
# Set KUBONA_API_TOKEN, KUBONA_SECRET_KEY; generate a reviewer mandate key if needed:
#   (cd platform/core && go run ./cmd/kubonad keygen)
docker compose --env-file .env -f platform/docker/compose.prod.yml up --build -d
curl -fsS http://127.0.0.1:8080/api/health
curl -fsS http://127.0.0.1:8080/api/ready
scripts/local-deployment-check.sh
```

Open `http://localhost:3000`. Production binds loopback only (`127.0.0.1:8080`, `:3000`, `:8123`); any remote exposure requires an operator TLS/hybrid proxy (`--profile tls-proxy`) or trusted tunnel. See [`docs/local-deployment.md`](../docs/local-deployment.md) for environment, OpenBao, backup, sandbox and rate-card details.

**Sandbox isolation on macOS/Windows:** run Docker Engine + Compose + gVisor `runsc` inside a Linux VM (Lima/Colima on macOS; dedicated WSL2 on Windows), then run this Compose stack there. Check the host with `scripts/sandbox-host-check.sh --smoke`; Docker Desktop direct without a Linux VM with `runsc` is an explicit development `runc` fallback only (no gVisor kernel boundary). The WSL2 path awaits Windows-user validation and reports. See [`docs/local-deployment.md`](../docs/local-deployment.md#cross-platform-hosts-macos--windows) and [`wiki/concepts/cross-platform-sandbox-hosts.md`](../wiki/concepts/cross-platform-sandbox-hosts.md).

### Native development

```bash
cd platform
uv sync --locked --extra dev --extra qiskit --extra chemistry --extra qec
.venv/bin/python -m kubona.run doctor --env-file ../.env
```

- `uv.lock` is the single resolved Python dependency set for local runs, CI, and images (`uv 0.13.10+`; CI pins Python 3.11).
- Go: `cd platform/core && go test ./... -count=1`.
- Console: `cd platform/console && pnpm install --frozen-lockfile && pnpm exec tsc --noEmit && pnpm lint && pnpm test` (browser: `pnpm test:browser`; runtime budget/coverage: `pnpm test:coverage`, Playwright).
- Python: fast lane `KUBONA_STATE_DIR="$(mktemp -d)" .venv/bin/python -m pytest -q -rs --ignore-glob='*/test_codesign_slice*.py' --durations=20`; full serial `pytest tests/` includes exhaustive paper-scale slices and is slow by design. CI splits `test_codesign_slice*.py` across path-based slow shards (slice 60 nightly) — see [`../docs/testing.md`](../docs/testing.md).

## MCP and external agents

Kubona mounts **9 reviewed MCP servers / 96 tools** (`contracts/mcp-catalog.json`): `compiler`, `execution`, `cost`, `provenance`, `control`, `science`, `world`, `crypto_audit`, and default-off read-only `literature`.

- Standard Streamable HTTP: `http://127.0.0.1:8123/mcp?profile=science` (`read-only|science|governance|ops|world|all`).
- Unified stdio: `platform/.venv/bin/python -m kubona.run serve-mcp --profile science`.
- Legacy HTTP RPC: `POST http://127.0.0.1:8123/rpc` (`{server,tool,args}` or hybrid encrypted `{envelope}`).
- MCP Resources (`kubona://skills`, `kubona://contracts/*`), server `instructions`, and 5 guided Prompts.
- Six external skills under `../skills/kubona*`, validated in CI by `scripts/skill-lint.py --strict`; install with `scripts/install-skills.sh <host>`.

## Security and post-quantum cryptography

- Adopted policy: [`../docs/crypto/CRYPTO_POLICY.md`](../docs/crypto/CRYPTO_POLICY.md). Public field guide: [`../docs/crypto/PQC_GUIDE.md`](../docs/crypto/PQC_GUIDE.md). Overview: [`../docs/crypto/README.md`](../docs/crypto/README.md).
- Facade-only crypto: Go `core/pkg/crypto`, Python `kubona/crypto`, TypeScript `console/src/lib/crypto`; direct primitive imports outside facades fail CI.
- Hybrid TLS 1.3 (`X25519MLKEM768`) with optional Caddy `tls-proxy`, Go/Python downgrade telemetry, and provider TLS capability matrix/probe.
- Hybrid X25519+ML-KEM-768 envelopes for backups/artifacts/sensitive manuscript fields/experiment exports; legacy plaintext/`age` rows remain readable.
- Dual Ed25519+ML-DSA-65 signatures with trust-anchored verification, schema-33 Merkle transparency log/checkpoints, external witness service, and SLH-DSA-SHA2-128s archival/release/checkpoint co-signatures; schema 36–37 make non-shot `qec_runs` LER/CI nullable and normalize `qec_runs` kind/code metadata.
- Keyring lifecycle (`kubonad keyring`) with sealed `enc:v2` keys (0600), active/verify-only/revoked rotation, public-key cross-check.
- Opaque owner-bound `kbt_` agent principals/tokens with per-principal rate and UTC-day budgets + audit; OAuth JWTs delegate to vetted PyJWT (legacy EdDSA) and jwskate (RFC 9964 ML-DSA-65) with dual-verify rollout.
- Optional OpenBao profile for secrets and short-lived QPU provider credential leases; advisory deterministic crypto audit agent (`crypto_audit` MCP, CLI, API, Console panel).

## Verification and CI gates

Public commands (see `.github/workflows/ci.yml` for the full matrix):

```bash
python3 scripts/wiki-lint.py --strict
python3 scripts/repo-counts.py --check
python3 scripts/skill-lint.py --strict
bash scripts/secret-scan.sh
python3 scripts/crypto-policy-pack.py --check
python3 scripts/crypto-import-lint.py
python3 scripts/cbom/generate_cbom.py --check
python3 scripts/cbom/validate_cbom.py
python3 scripts/console-contract-inventory.py --check
node scripts/console-openapi.mjs --check
bash scripts/release-dry-run.sh
```

CI runs Go (test/gofmt/race), Python (ruff + pytest), Rust, console (tsc/lint/unit/browser/build/bundle/scale/color/ratchets), crypto/CBOM/policy/import-lint, provider/dependency/container scans, Trivy/Semgrep, gVisor host smoke, Docker production build/health/backup/release dry-run, and Console Playwright E2E against a real Compose stack.

## Documentation map

- Root [`../README.md`](../README.md) — product overview and capability matrix.
- [`../docs/README.md`](../docs/README.md) — operator guides and labelled dated records.
- [`../docs/crypto/PQC_GUIDE.md`](../docs/crypto/PQC_GUIDE.md) — public PQC implementation guide.
- [`../wiki/index.md`](../wiki/index.md) — living blueprint, decisions, and source trail.
- [`../AGENTS.md`](../AGENTS.md), [`../CONTRIBUTING.md`](../CONTRIBUTING.md), [`../SECURITY.md`](../SECURITY.md) — maintainer, contribution, and vulnerability-reporting rules.

Historical phase narratives and dated audits live in the wiki [`../wiki/log.md`](../wiki/log.md) and `../wiki/sources/`; they are not current operator documentation.
