---
name: kubona-connect
description: Connect external AI agents to Kubona over MCP Streamable HTTP (/mcp), unified stdio (serve-mcp), legacy /rpc, Go HTTP API (:8080), or A2A (/api/a2a/v1), including authentication and client configs.
---

# kubona-connect: Transport, Auth & Client Setup

Version 2026-12-20. Use this skill when configuring an AI agent host (Claude
Code, Claude Desktop, Cursor, Codex, Antigravity, or custom HTTP/A2A clients)
to connect to Kubona.

## Transport Matrix
| Transport | Endpoint / Command | Protocol | Auth | Best For |
|---|---|---|---|---|
| **MCP Streamable HTTP** (recommended) | `http://127.0.0.1:8123/mcp?profile=science` | Standard MCP JSON-RPC 2.0 (`stateless_http`, `json_response`) | `Authorization: Bearer <token>` | Shared Docker stack, multi-agent setups, Claude Code / Cursor / Antigravity |
| **MCP Unified stdio** | `platform/.venv/bin/python -m kubona.run serve-mcp --profile science` | Standard MCP over stdio | `KUBONA_MCP_TOKEN` or `KUBONA_API_TOKEN` (or `--no-auth` local dev) | Local single-agent IDE sessions |
| **Legacy HTTP RPC** | `POST http://127.0.0.1:8123/rpc` | `{server, tool, args}` or `{envelope}` (X25519+ML-KEM) | `Authorization: Bearer <token>` | Custom scripts or post-quantum hybrid envelope callers |
| **Go HTTP + SSE API** | `http://127.0.0.1:8080/api/...` | REST JSON + SSE `/api/events/stream` (`Last-Event-ID`) | Reads public (rate-limited); writes require session cookie, opaque `kbt_` agent token, or explicit bearer (static token is production break-glass) | Full OpenAPI 3.1 surface (299 paths / 357 operations; `/api/openapi.json` is authoritative), console parity, streaming |
| **A2A Delegation** | `POST http://127.0.0.1:8080/api/a2a/v1` | Agent-to-Agent + x402 payment proof | `X-Kubona-A2A-Token` / Bearer + `GET /api/a2a/v1/challenge` | Inter-agent delegated paid tasks |

## Context-Flooding Profiles
Pass `?profile=<name>` on `/mcp` or `--profile <name>` on `serve-mcp`:
- `read-only` — strictly non-mutating inspection, cost estimates, anchors, and memory recall.
- `science` — `compiler/*`, `execution/*`, `science/*`, cost estimates/sessions, provenance.
- `governance` — `cost/*`, `control/*`, `provenance/*`, session autonomy, cancel/close.
- `ops` — `control/*`, job status/cancel, provider registry, burn rate, provenance read.
- `world` — `world/*` Observatory tools + provenance read.
- `all` — all 96 tools across all 9 servers (`compiler`, `control`, `cost`, `crypto_audit`, `execution`, `provenance`, `science`, `world`, `literature`).
- Crypto audit/inventory tools live on the `crypto_audit` server under scope `crypto:read`; OAuth2 JWTs accept legacy EdDSA and RFC 9964 ML-DSA-65 (dual-verify rollout), while opaque `kbt_` tokens remain the primary agent credential.

Unknown profile names fail closed with HTTP `400`.

## Generate Client Configs (Zero Secret Leakage)
Run from the repo root to emit copy-pasteable configs with `${KUBONA_API_TOKEN}` placeholders:
```sh
platform/.venv/bin/python -m kubona.run mcp-config --client claude-code --transport http --profile science
platform/.venv/bin/python -m kubona.run mcp-config --client cursor --transport http --profile science
platform/.venv/bin/python -m kubona.run mcp-config --client codex --transport http --profile science
platform/.venv/bin/python -m kubona.run mcp-config --client antigravity --transport http --profile science
```

## Runtime Discovery Endpoints (`kubonad :8080`)
- `GET /llms.txt` — plain-text agent entrypoint with live links.
- `GET /api/openapi.json` — full OpenAPI 3.1 contract for all modeled routes.
- `GET /api/capabilities` — runtime state: flags, thresholds, harness catalog, catalog digest.
- `GET /api/research/capabilities` — authoritative research-evidence operation catalogue (public read).
- `GET /.well-known/agent.json` — A2A Agent Card advertising `/api/a2a/v1`, MCP resources, and HTTP discovery.
- `GET /api/skills` — body-free in-app copilot skill catalogue; bodies load only through the tool-gated `load_skill`.
- `GET /health` on `:8123` — minimal gateway liveness probe (`{"ok": true, "service": "kubona-http-gateway"}`).

## Coverage Boundary (MCP vs HTTP)
The MCP gateway exposes **96 reviewed tools across 9 servers**. Several newer
rails are HTTP-only today: the research-evidence kernel (`/api/research/*`),
QEC/lab evidence (`/api/qec/*`, `/api/lab/*`), server-owned missions
(`/api/sessions/{sessionId}/missions`), and the literature sidecar. Call them
over HTTP with the bearer token; do not assume an MCP tool exists for them.
The `kubona-experiments` and `kubona-research` skills carry the exact routes.

## MCP-Native Onboarding Primitives
Every unified MCP connection exposes:
- **Resources:** `kubona://skills` (index), `kubona://skills/{name}` (one full SKILL.md body), `kubona://contracts/error-catalog`, `kubona://contracts/mcp-catalog`, `kubona://contracts/experiment-kinds`, `kubona://contracts/rate-cards`.
- Read `kubona://skills` before `kubona://skills/kubona-*`: the index is small, and each body is loaded only when that domain applies.
- **Prompts:** `vqe-with-anchor`, `hardware-readiness-check`, `cost-governed-submit`, `audit-session-provenance`, `debug-failed-job`.

## Auth Traps
- Missing or invalid `Authorization: Bearer <token>` on `/mcp` or `/rpc` returns `401` (`unauthorized`).
- On `kubonad :8080`, writes require a logged-in session cookie, opaque `kbt_` agent token, or configured bearer; production refuses the static `KUBONA_API_TOKEN` unless `KUBONA_ALLOW_STATIC_API_TOKEN=1` break-glass is set. Reads stay public behind rate limiters (`429` `rate_limited`).
- Never pass a client-forged `caller` argument to MCP tools — `KubonaGateway` overwrites `caller` server-side from the verified token (`platform/kubona/mcp/gateway.py:121`).
- In production Compose the gateway auto-provisions the fixed opaque service principal `agp_mcp_gateway` with `api:read` + `api:write` plus the explicit union of every reviewed tool scope (no wildcard), keeps its 24h token rotated in the 0600 `mcp_service_token.json` state file (`KUBONA_MCP_SERVICE_AUTO=1`), and exposes only non-secret expiry/status in `/health`. Suspended/revoked principals fail closed; static `KUBONA_API_TOKEN` stays disabled unless `KUBONA_ALLOW_STATIC_API_TOKEN=1` break-glass.
- In Docker Compose (`platform/docker/compose.prod.yml`), the `mcp` service reaches `kubonad` via `KUBONA_CORE_URL=http://kubonad:8080`; local stdio reaches `http://127.0.0.1:8080`.
