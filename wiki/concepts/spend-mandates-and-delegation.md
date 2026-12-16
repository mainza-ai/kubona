---
type: concept
name: Spend Mandates & Inter-Agent Delegation
date: 2026-10-03
updated: 2026-12-16
tags: [governance, ap2, a2a, security, delegation, mandates, trust-boundary]
sources: [source-agent-protocol-landscape-2026, source-gap-analysis-plan]
status: settled
---

# Spend Mandates & Inter-Agent Delegation

The cryptographic governance mechanisms securing autonomous financial transactions and
inter-agent task delegation across the Kubona platform (source-agent-protocol-landscape-2026).

## The Authorization Deficit in Autonomous Agents

Standard agentic tool protocols ([[mcp-and-context-flooding|MCP]]) permit an agent holding an API
bearer token to invoke functions on an MCP server. However, an ambient token cannot prove to a
quantum provider, accounting ledger, or auditor whether a specific expensive hardware job was
explicitly authorized by the human operator, or resulted from an LLM hallucination or prompt
injection attack.

Kubona resolves this via two interlocking standards:

### 1. Spend Mandates via AP2
Borrowing from the [[ap2|Agent Payments Protocol (AP2)]] specification, Kubona models the
[[cost-governance|two-stage approval gate]] as a **cryptographic spend mandate**:
- When estimated circuit execution cost exceeds a tenant's autonomy ceiling (e.g. >$50.00),
  the cost server issues an authorization challenge.
- The human operator signs a structured mandate specifying: `{tenant_id, job_hash, max_budget_usd, expiry_timestamp}`.
- In the production console (`platform/console/src/lib/custody.ts` + `lib/mandates.ts`), the browser keeps a non-extractable WebCrypto `CryptoKey` in IndexedDB (`CustodyBackend 'webcrypto' | 'noble-memory'`). Mandates are signed client-side over a SHA-256 canonical hash string.
- The Go execution orchestrator (`platform/core/pkg/api/server.go:/api/mandates/verify`) cryptographically validates the signature via Go `crypto/ed25519.Verify` before dispatching to any provider queue.
- The signed mandate is permanently stored in the [[provenance-and-reproducibility|content-addressed audit ledger]],
  providing non-repudiable proof of human authorization.

### 2. Inter-Agent Delegation Boundaries via A2A
When research agents author or delegate tasks to specialized child agents ([[workflows-and-agent-authoring]]),
exposing internal tool credentials violates the principle of least privilege. Under [[a2a|A2A]]:
- Subagents publish capability "Agent Cards" rather than raw tool schemas.
- Tasks are delegated asynchronously using formal state transitions (`submitted` → `working` → `input-required` → `completed`).
- **Autonomy Inheritance:** A child agent does not inherit the parent's spend ceiling; it receives
  an explicitly bounded sub-mandate that cannot exceed the parent's authorized budget.

## Delegation chain rules (Q-12, closed 2026-10-09)

Budget was already bounded (above); the remaining semantics are now decided and implemented
(`platform/core/pkg/agents/a2a.go`, `platform/core/pkg/jobs/jobs.go`):

1. **Scope narrowing only.** A child's scopes must be a subset of its parent's scopes
   (server-resolved from the stored parent task, never client-claimed). Widening refuses.
   Root delegations start with the collective's advertised capabilities.
2. **Depth cap 2.** Root = depth 0, child = 1, grandchild = 2; deeper chains refuse.
   Chains, not just edges, are bounded.
3. **Revocation propagates.** `RevokeTask` settles queued/running tasks as revoked (completed
   history is immutable); children of revoked/failed parents cannot be created; in-flight runs
   fence on the flag. Tenant autonomy revocation (`POST /api/tenants/revoke`) additionally
   aborts every unsettled job in the tenant's sessions (`CancelTenantJobs`) and L0 tenants
   refuse all new dispatch (checked live in `runTask`, `handleJobs`, `handleChatLaunch` —
   no cached grants).
4. **Tenant attribution.** Delegated execution runs in a per-tenant `a2a-delegation-<tenant>`
   session derived from the parent mandate's tenant, so spend and autonomy resolve against
   the delegating lab — never a shared pseudo-session.

## PQC mandate & delegation update (2026-12-16)

- **Dual signatures:** Go/Python spend mandates, browser custody mandates,
  tenant admin actions, tenant grants/revocations, run allowances, workflow
  approvals and obligation closes carry optional/required dual Ed25519+ML-DSA-65
  signatures with domain binding and `kid`; legacy Ed25519 records remain
  verifiable. `HybridSpendMandate` v2 wraps the dual-signed mandate in a
  versioned hybrid X25519+ML-KEM-768 envelope (legacy v0 still readable);
  `/api/mandates/pqc-key` publishes the recipient key and `/api/mandates/pqc-verify`
  verifies hybrid envelopes.
- **Cross-lab UCAN grants:** sealed DAG-CBOR grant chains are wrapped in a
  `kubona.ucan-grant` dual Ed25519+ML-DSA-65 envelope bound to issuer DID and
  ML-DSA key; raw legacy envelopes remain verifiable and `RequireDual` opts
  into strict new-format verification.
- **Credentials:** agents use opaque owner-bound `kbt_` principals/tokens with
  hashed lookup, TTL/scopes, per-principal rate/UTC-day budgets, audit and
  immediate revocation; static shared tokens are production break-glass only.
- **Trust anchors & transparency:** mandate/grant/allowance verification is
  trust-anchored; ledger events/checkpoints are Merkle-logged with witness and
  SLH-DSA archival co-signatures. See [[post-quantum-cryptography-guide]].

## Cumulative spend (shipped 2026-10-10): ceilings are billing boundaries

The ceiling was per-job-only (ten $149 jobs against a $150 ceiling) — now
cumulative: admission **reserves** `MaxCostUSD` against the bound lab via an
atomic compare-and-set (`UPDATE ... WHERE spent+amount <= ceiling`, no
read-check-write race across workers), persisted on the job row. Completed
jobs keep the reservation (the authorized amount *is* the spend; provider
true-ups out of scope). Every terminal-failed path — `failJob`,
mid-flight abort, tenant/session cancels — **releases** it (idempotent via
row zeroing; releases floor at zero). Ceiling reductions freeze the lab,
even for $0 jobs. Session-level `spend_limit_usd` enforces on the same rail
(same day: atomic reserve, uncapped when ≤0 so legacy sessions keep working,
released alongside the tenant share) — tenant first, session second, tenant
unwound if the session refuses. The tenant remains the billing boundary;
the session is the tighter inner rail.

> ⚑ Landed (2026-10-17, S1): content-bound idempotency keys on the four
> session-scoped spend mutations (jobs dispatch, chat launch, tribunal,
> autoresearch start). Same `(session, request_id, content-hash)` replays
> the stored receipt byte-identical (`X-Idempotent-Replay`); same ID with
> different content 409s `request_conflict`; ghosts 404 before any key is
> stored; crash-orphaned `IN_PROGRESS` claims are reclaimable after
> rail thresholds (5 min job / 60 min slow). Receipts are audit (no TTL).
> Launch additionally accepts the full jobs field set (mandate / grants /
> jurisdictions — hardware launch was previously a dead path). Metasearch
> apply needed no key: its applied-state gate already refuses double-apply
> (`TestMetaSearchDoubleApplyRefused`). See [[cloudroom-adoption-plan]] S1.

Related: [[cost-governance]] · [[protocol-strategy]] · [[user-identity-and-profiles]] · [[workflows-and-agent-authoring]]
