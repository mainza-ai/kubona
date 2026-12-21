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
