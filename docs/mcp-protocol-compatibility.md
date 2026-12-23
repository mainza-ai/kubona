# MCP protocol compatibility matrix

Kubona MCP gateway is built on Python MCP SDK 2.3.0 and serves both protocol eras over Streamable HTTP (`/mcp` and profile routes; `/rpc` remains a thin authenticated RPC alias).

| Revision | Handshake | Tool/resource surface | Tasks extension | Kubona client guidance |
|---|---|---|---|---|
| `2025-11-25` and earlier (`2025-03-26`, `2025-06-18`) | `initialize` (server counter-offers a supported handshake version) | Full 96-tool catalog, profile-scoped, reviewed descriptions from `mcp-catalog.json` | Not required; Kubona exposes polling job tools | Existing clients continue unchanged. |
| `2026-07-28` | None: stateless per-request envelope (`params._meta` with `io.modelcontextprotocol/protocolVersion`, clientInfo, clientCapabilities) and `MCP-Protocol-Version`/`MCP-Method` headers; unknown/future versions return typing error `-32022 UNSUPPORTED_PROTOCOL_VERSION` | Same 96-tool catalog plus normalized result envelope (`kubona.mcp.result/v1`) and `kubona://health` capability discovery | Not part of the stateless core | Use stateless POST requests; for long chemistry/QEC jobs call `submit_job` with `wait=false`, poll `get_job_status`, and cancel with `cancel_job` (or `close_session` for session teardown). |

## Tasks evaluation (E-18)

MCP 2025-11-25 defined experimental task primitives, while the 2026-07-28 stateless core deliberately removes the tasks wire method. Kubona therefore treats job polling as normative across both eras:

1. `submit_job` (`wait=false`, or any paid hardware dispatch) returns the persisted Go `job_id` and ledger-backed status.
2. `get_job_status` polls the authoritative Go job row (never a Python-only in-memory job).
3. `cancel_job` applies the cooperative fence and provider recall where applicable.

This preserves the task lifecycle (`working -> completed|failed|cancelled`) with poll/cancel semantics and avoids a breaking client change. The `kubona://health` resource publishes sidecar availability, per-tool profiles/scopes/dependencies, supported revisions, and this compatibility policy.

## Result/error contract

Every MCP tool call returns `structuredContent` plus JSON text with `{ok, data|error:{code,message,remediation}, meta}` (legacy top-level fields preserved for compatibility). Authorization, validation, and operational/sidecar failures set MCP `isError:true`; never a success envelope carrying `ok:false`.

## Tool output schemas and audit linkage (2026-12-23)

- All 96 reviewed tools in `mcp-catalog.json` publish an object `outputSchema` in addition to `inputSchema`; the live served surface and checked-in catalog remain digest-pinned together. Normalized calls still return `structuredContent` with the `kubona.mcp.result/v1` envelope.
- Each gateway audit entry carries a unique `call_id`. When the authoritative Go plane is active (`KUBONA_MCP_PLANE=go` or explicit Go config in production), the gateway also appends an `mcp_tool_call` record to the Go provenance ledger (`/api/provenance/records` → `provenance_recorded` hash-chained events) and annotates the JSONL entry with `ledger_record_hash`, `ledger_record_id`, and `ledger_event_id`. A ledger-link failure is recorded as `ledger_error` and increments `audit_failures`; it is never silently hidden. The explicit local dev plane does not claim ledger linkage.

### Profile breadth rationale

The reviewed `science` experience profile spans research-oriented chemistry/quantum and provenance/crypto-audit tools because the invariant chain (classical anchor → governed experiment → immutable provenance → advisory crypto audit) is used together in evidence review; `crypto_audit` is read-only/advisory with secret-shaped findings redacted, and `provenance` writes only content-addressed ledger records under the same caller/tenant scope. Tool-level `profiles` and `optional_dependencies` are published by `kubona://health` (`tool_health`), so deployments can inspect or expose a narrower profile later without changing the checked-in catalog surface.
