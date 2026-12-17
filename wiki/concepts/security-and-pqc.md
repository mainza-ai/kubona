---
type: concept
name: Security & PQC
date: 2026-08-16
updated: 2026-12-17
tags: [security, pqc, oauth, mcp, cryptography, migration]
sources: [source-gap-analysis-plan, source-architecture-paper]
status: adopted
---

# Security Model & Post-Quantum Transport

> ⚑ **Implementation update (2026-12-16):** the adopted crypto policy, the
> world-usable implementation guide, and the rollout record are
> [`docs/crypto/CRYPTO_POLICY.md`](../../docs/crypto/CRYPTO_POLICY.md),
> [`docs/crypto/PQC_GUIDE.md`](../../docs/crypto/PQC_GUIDE.md), and
> [[post-quantum-cryptography-guide]]. The design model below is the original
> 2026 gap-analysis position; the dated sections at the bottom record how the
> prototype actually evolved and supersedes the early "wire is plain HTTP"
> transport decision:
>
> - **Facade-only crypto** in Go (`pkg/crypto`), Python (`kubona/crypto`), and
>   TypeScript (`console/src/lib/crypto`), with CI CBOM (40 assets, CycloneDX
>   1.7), policy-pack parity, and zero-exception import lint.
> - **Hybrid TLS 1.3 (`X25519MLKEM768`)** via Go defaults, optional Caddy
>   `tls-proxy`, Python optional TLS listeners, outbound downgrade telemetry,
>   and container OpenSSL 3.5 assertions.
> - **Hybrid X25519+ML-KEM-768/HKDF-SHA384/AES-256-GCM envelopes** for backups
>   (live `.kbenv` migrated + restore-proven, legacy `age` readable), manuscript
>   artifacts/metadata, and experiment exports.
> - **Dual Ed25519+ML-DSA-65 signatures** with trust-anchored verification,
>   schema-33 Merkle transparency leaves/checkpoints, independent witness
>   (rollback/equivocation refusal), and schema-35 SLH-DSA archival/release/
>   checkpoint co-signatures; schema-36 makes non-shot `qec_runs` LER/CI
>   nullable; legacy Ed25519 verification retained.
> - **Key custody:** sealed `enc:v2` keys (0600, atomic, AAD), keyring rotation
>   with active/verify-only/revoked states and public-key cross-checks; OpenBao
>   provider credential leases; sealed browser recovery v2.
> - **Credentials:** opaque owner-bound `kbt_` agent principals/tokens with
>   server-side hashed lookup, TTL/scopes, per-principal rate/UTC-day budgets,
>   audit, and production static-token break-glass gates; RFC 9964 ML-DSA-65 OAuth
>   JWTs via vetted `jwskate 0.14.0` with legacy EdDSA `PyJWT 2.15.1`
>   dual-verify.
> - **Boundary/audit:** provider metadata scrubbing, HTTPS/air-gap/redaction
>   gates, webhook `kid`/alg/replay pinning, HF hash pin, and an advisory
>   deterministic crypto audit agent (CLI/MCP/API/console, signed reports).
> - **Honest residuals:** composite ML-DSA JOSE/COSE deferred (non-RFC, no
>   vetted library); QKD/QRNG not required; some providers classical-only;
>   Python 3.11 stdlib lacks a negotiated TLS group getter; core ledger tables
>   rely on host/volume controls while backups/artifacts/sensitive fields are
>   envelope-sealed; independent third-party security review remains open (P3).
>
> This supersedes the 2026-10-12 "plain HTTP with envelope-only mandates"
> transport decision; see the dated decision below for history.

The gap analysis upgrades the architecture paper's "RBAC + secrets manager" to a
2026-adequate model, because MCP servers holding live cloud-QPU credentials are now a
**documented attack target class** — a compromised session can exfiltrate proprietary
circuit IP and run up five/six-figure QPU bills before anyone notices
(source-gap-analysis-plan).

## The concrete model

- **OAuth 2.1 + scoped, short-lived tokens** replacing static API keys in every MCP
  handshake (table stakes, not aspirational).
- **Per-call, identity-aware authorization** — agent A may call `qiskit_simulator` but not
  `submit_production_qpu_job`; not coarse role buckets.
- **Hybrid post-quantum transport** — ML-KEM alongside classical TLS on the gateway, with
  *cryptographic agility* (swappable suites) from day one.
- **Immutable, append-only audit log** of every tool call, credential use, and dollar spent
  (doubles as the [[cost-governance]] ledger).
- **Sandboxed circuit-execution boundary** that rate-limits and financially caps *before* a
  job reaches a paid queue — not just RBAC on the tool call.

## Why PQC is non-negotiable for *this* platform

**Harvest-now-decrypt-later:** the platform's own outputs (optimized circuits, algorithm
results, potentially cryptographically sensitive computations) are exactly what an
adversary sitting on encrypted traffic today wants to decrypt once fault-tolerant hardware
exists. The transport is designed swappable in Phase 0, hardened with ML-KEM in Phase 3.

## Reconciliation with the wider wiki

The narrowest-scope reading of [[mcp-and-context-flooding]]'s "code-execution mode" also
requires this guardrail — a Python sandbox executing agent code is a prime target.

Related: [[mcp-and-context-flooding]] · [[cost-governance]] ·
[[provenance-and-reproducibility]] · [[kubona]]

## Transport decision (2026-10-12, E-1e — historical; superseded 2026-12-16)

Measured state: mandate-envelope ML-KEM-768 is live and tested
(`pkg/mandates/pqc.go`, parameter sizes + tamper + wrong-key pinned);
the Go gateway and console API run plain HTTP behind edge TLS, while the
Go↔bridge hop runs over a 0600 Unix domain socket (gRPC) in the shipped
compose stack, with non-loopback TCP bridge targets token-gated.
"Hybrid post-quantum transport" above describes the envelope layer,
**not** the wire — claiming otherwise would be the kind of fiction this
wiki exists to prevent.

Decision: TLS termination at the deployment edge (operator-owned certs,
documented in the runbook) carries confidentiality and server identity;
ML-KEM-768 mandate envelopes stay the PQC layer for spend authority;
KEMTLS is deferred until a mature Go implementation exists to evaluate.
Rejected: rolling custom transport crypto (no-bespoke-crypto rule), and
treating the Python `hybrid_transport` demo as production (it is
explicitly a stand-in).

Done looks like: every gateway/bridge/console HTTP surface behind TLS
in every non-loopback deployment, verified by a config test asserting
non-local binds refuse without TLS material; envelope-only mandate
transport (no bare mandates on any transport). Until then the posture is:
loopback-only dev, envelope-protected mandates, plain-HTTP LAN segments
declared — never implied secure.