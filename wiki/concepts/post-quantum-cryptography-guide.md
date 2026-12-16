---
type: concept
name: Post-Quantum Cryptography Guide
date: 2026-12-16
updated: 2026-12-16
tags: [security, pqc, cryptography, guide, standards, migration]
sources: [source-architecture-paper, source-gap-analysis-plan, source-agent-protocol-landscape-2026]
status: adopted
---

# Post-Quantum Cryptography Guide

A **world-usable implementation guide** for migrating software, data, and
provenance to post-quantum cryptography (PQC), derived from the 2026 standards
and research gathered for Kubona and from Kubona's own production rollout.
The public document lives at [`docs/crypto/PQC_GUIDE.md`](../../docs/crypto/PQC_GUIDE.md);
the enforced policy is [`docs/crypto/CRYPTO_POLICY.md`](../../docs/crypto/CRYPTO_POLICY.md).
This page records the durable design takeaways for the blueprint.

## Core guidance

1. **Inventory and agility first.** Put every cryptographic operation behind one
   facade per language, tag ciphertexts/signatures/keys with version + algorithm
   + `kid`, generate a valid CycloneDX 1.7 CBOM from real evidence, and enforce
   facade-only imports and policy-pack parity in CI.
2. **Hybrid key establishment now.** HNDL makes long-lived confidentiality a
   present risk. Use TLS 1.3 `X25519MLKEM768` (RFC 10024) and hybrid
   `X25519+ML-KEM-768` / HKDF-SHA384 / AES-256-GCM envelopes for backups,
   artifacts, sensitive metadata, and sharing; record provider TLS capability and
   log downgrades.
3. **Dual signatures, then archival hedge.** New provenance/mandates/records
   carry `Ed25519 + ML-DSA-65` with both verified and external trust anchors;
   legacy Ed25519 verification remains explicit for retention. Merkle
   transparency checkpoints (+ independent witness) and `SLH-DSA-SHA2-128s`
   archival/release co-signatures hedge decades-long roots. Ad-hoc dual
   signatures are **not** "Composite ML-DSA" (RFC 10073/10082/draft formats).
4. **Vetted implementations only.** Never hand-roll ML-KEM/ML-DSA/SLH-DSA,
   combiners, or custom JOSE. Use Go stdlib, `pyca/cryptography`/OpenSSL 3.5+,
   AWS-LC/rustls, vetted RFC 9964 JOSE libraries, and official KAT/ACVP/Appendix
   vectors plus negative/tamper/old-format tests.
5. **Agent credentials:** opaque, short-lived, scoped, owner-bound tokens with
   server-side hash lookup and revocation are the primary PQ-safe rail; RFC 9964
   ML-DSA-65 JWTs are a vetted dual-verify option; composite JOSE/COSE is
   deferred until RFC + vetted library exist.
6. **QKD/QRNG are not required**; OS CSPRNGs + symmetric AES-256/SHA-256/HMAC
   remain appropriate. QKD does not protect stored data, APIs, or agents.
7. **2026 lattice results do not change deployed FIPS 203/204 parameters** (the
   published module-lattice quantum algorithms are asymptotic/impractical); they
   reinforce agility, hybrid transition, and hash-based archival hedging rather
   than pausing migration.

## Migration phases

- **P0:** inventory + CycloneDX 1.7 CBOM + adopted policy + facade/import lint +
  baseline trust fixes + hybrid-capable TLS runtimes.
- **P1:** hybrid TLS edge + keyring custody/rotation + egress/redaction gates.
- **P2:** hybrid envelopes for backups/artifacts/metadata/sharing; default
  encrypted backups with verify-decrypt + restore drills.
- **P3:** dual signatures, trust anchors, Merkle transparency/witness, vetted
  JOSE OAuth rollout, SLH-DSA archival/release co-signatures.
- **P4:** owner-bound agent principals, provider metadata boundary/leases,
  signed releases, advisory crypto audit agent.
- **P5:** CI gates (CBOM/import/negotiation/vectors/KAT/negative/benchmarks),
  key-rotation/incident runbooks, 6-month/standards-triggered review.

## Kubona implementation record (2026-12-16)

Kubona implemented this guide across Go, Python, TypeScript, Docker, and CI;
the public guide's case-study section and [[security-and-pqc]] catalog the
concrete artifacts:

- 40-asset CycloneDX 1.7 CBOM, policy pack, zero-exception facade import lint;
- hybrid TLS defaults + optional Caddy `tls-proxy` + downgrade telemetry;
- hybrid `.kbenv` backup/artifact/manuscript envelopes with live restore proof;
- schema-33 dual signatures + Merkle transparency + external witness + schema-35
  SLH-DSA co-signatures; schema-34 at-rest envelope metadata;
- sealed `enc:v2` keyring rotation/revocation + OpenBao short-lived QPU leases;
- RFC 9964 ML-DSA-65 OAuth JWT via `jwskate 0.14.0` + legacy EdDSA dual-verify
  via `PyJWT 2.15.1`; opaque `kbt_` owner-bound agent tokens;
- deterministic advisory crypto audit agent + signed reports;
- hosted CI green on `develop` at `994ebf84` (run `49883522439`; Console E2E
  `49883522461`); main release tag intentionally not cut under the develop-only
  instruction.

**Honest limits:** composite ML-DSA JOSE/COSE deferred (no RFC/vetted library);
some providers classical-only at probe time; Python 3.11 stdlib lacks a
negotiated TLS group getter (reported honestly); core ledger tables rely on
host/volume controls plus protected keys while backups/artifacts/sensitive
fields are envelope-encrypted; independent third-party security review remains
open (roadmap P3). See [[security-and-pqc]] and [[risks]].

## Related

[[security-and-pqc]] · [[provenance-and-reproducibility]] · [[cost-governance]] ·
[[mcp-and-context-flooding]] · [[kubona]] · [[roadmap]] · [[openbao]]
