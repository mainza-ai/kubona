# Post-Quantum Cryptography Implementation Guide

**Practical guidance for migrating software, data, and provenance to post-quantum cryptography — grounded in 2026 standards/research and Kubona's implementation experience.**

- **Version:** 1.0 · **Date:** 2026-12-16
- **Audience:** engineers, security architects, operators, technical leads, and researchers who need to make real systems quantum-resistant without breaking existing data or trusting brittle shortcuts.
- **License:** documentation is CC-BY-4.0; code examples/references are from the Apache-2.0 Kubona repository.
- **Status of this guide:** engineering guidance, not legal advice, certification, or a guarantee. Standards, library support, and cryptanalysis evolve quickly; re-check primary sources before making procurement or compliance claims. See §13 for the primary sources and dated research used here.

> **Companion documents in this repository:** the concrete policy that enforces these practices is [`CRYPTO_POLICY.md`](CRYPTO_POLICY.md); the machinery is illustrated in [`README.md`](README.md), [`crypto-audit-agent.md`](crypto-audit-agent.md), [`provider-boundary.md`](provider-boundary.md), [`jose-cose-evaluation.md`](jose-cose-evaluation.md), and [`qkd-qrng-assessment.md`](qkd-qrng-assessment.md).

---

## 1. Executive brief

1. **Start with inventory and agility, not an algorithm swap.** The hard part of PQC migration is discovering where cryptography lives, changing formats safely, and proving compatibility. Put every cryptographic operation behind one facade per language, tag every ciphertext/signature/key with version + algorithm + key id (`kid`), and make an algorithm change a configuration/registry change.
2. **Protect long-lived confidentiality now with hybrid key establishment.** Harvest-now-decrypt-later (HNDL) makes today's captured traffic and backups a present-day risk. Use TLS 1.3 with `X25519MLKEM768` (RFC 10024) and hybrid `X25519 + ML-KEM-768` envelopes for data at rest and sharing.
3. **Migrate signatures with dual verification, not a flag day.** New records carry `Ed25519 + ML-DSA-65`; verifiers require both for new records while continuing to verify legacy Ed25519 records until their retention ends. This application-level dual-signature envelope is not the standardized "Composite ML-DSA" format — do not mislabel it.
4. **Hedge long-lived roots with hash-based signatures.** Co-sign long-term releases, archives, and transparency checkpoints with `SLH-DSA-SHA2-128s` (or `256s`) alongside `ML-DSA-65`. Do not make a lattice-only signature the sole root for decades-long evidence.
5. **Use vetted implementations only.** Never write your own ML-KEM/ML-DSA/SLH-DSA math, custom combiners, or custom JOSE "composite" formats. Prefer Go stdlib, `pyca/cryptography`/OpenSSL 3.5+, AWS-LC/rustls, and released vetted JOSE libraries. Validate with KAT/ACVP vectors, tamper/negative tests, old-format fixtures, and independent review.
6. **Keep symmetric cryptography.** AES-256-GCM, SHA-256/SHA-384, HMAC-SHA256/384, and HKDF remain appropriate. Use OS CSPRNGs; QKD and QRNG are not required and do not solve software, storage, API, or agent-security problems.
7. **Treat the 2026 module-lattice cryptanalysis results as a design constraint, not a stop sign.** The published quantum algorithms are asymptotic and not practical against deployed FIPS parameter sets; continue migration, keep ML-DSA-65 + SLH-DSA hedging, and monitor standards bodies.
8. **Prove it in CI and operations.** Enforce CBOM generation/validation, crypto-import lint, hybrid TLS negotiation/downgrade logging, old-format compatibility, cross-language vectors, key-custody checks, benchmarks, and restore drills.

---

## 2. Why now: threat model, assets, and deadlines

### 2.1 What quantum computing breaks — and what it does not

- **Broken by Shor's algorithm:** RSA, DSA, Diffie–Hellman, ECDSA, ECDH, EdDSA/X25519 key establishment and signatures. A future cryptographically relevant quantum computer (CRQC) can forge signatures and decrypt sessions/protected material.
- **Reduced, not broken, by Grover's algorithm:** symmetric ciphers and hashes. AES-256 retains an adequate quantum security margin (~128-bit effective) with 256-bit keys; SHA-256/SHA-384 remain usable for integrity within standard assumptions.
- **The immediate threat is HNDL:** an adversary can record encrypted network traffic, backups, or disk images today and decrypt them after a CRQC exists. Therefore **confidentiality/key-establishment migration is urgent now**, even though signatures are usually migrated on a slightly later timeline.
- **Data that is already plaintext at rest is not protected by TLS alone.** Backups, artifacts, sensitive metadata, and shared bundles need application-layer envelope encryption or full-disk/KMS encryption with hybrid key wrapping.

### 2.2 What to protect

Inventory data by **confidentiality lifetime** and **integrity lifetime**, not by system component:

| Asset class | Typical sensitivity | Recommended focus |
|---|---|---|
| Long-lived research/IP data (molecules, circuits, designs, datasets, agent logs, manuscripts) | Years to decades | Hybrid at-rest envelopes, hybrid transport, minimize third-party egress, client-side encryption where providers do not need plaintext |
| Backups, archives, exports, release artifacts | Decades | Hybrid envelope backups, offline/hybrid key custody, SLH-DSA + ML-DSA archival co-signatures |
| Provenance, audit logs, signatures, claims, releases | Must remain verifiable for years | Dual signatures, trust-anchored verification, Merkle transparency log with signed checkpoints, independent witness/anchor, hash-based archival hedge |
| Credentials, API keys, agent tokens, spend authority | Hours to years | Opaque scoped tokens with server-side hashed lookup, short-lived credentials/leases, sealed key storage, rotation/revocation, no static shared god-mode tokens |
| Third-party/provider traffic (QPU, LLM, storage, APIs) | Provider-dependent | Record provider TLS capability, prefer hybrid-capable edges, minimize/scrub metadata, encrypt payloads independently where the provider does not need them |

### 2.3 Planning deadlines (as of December 2026)

Use these as **external planning bounds**; adopt earlier internal targets where practical.

| Source | Key dates |
|---|---|
| **NIST IR 8547 (final, 27 Oct 2026)** | Quantum-vulnerable algorithms deprecated after **2030**, disallowed after **2035** (for NIST standards/guidelines) |
| **US EO 14412 / OMB M-26-15 (June 2026)** | Federal high-value assets/high-impact systems: PQC key establishment by **2030-12-31**, PQ digital signatures by **2031-12-31** |
| **UK NCSC PQC timelines** | Discovery/planning by **2028**, high-priority migration by **2031**, complete by **2035** |
| **Recommended internal targets (example)** | Hybrid TLS/envelopes and key custody in the current/next cycle; all new provenance signatures dual-signed; archival/release signatures SLH-DSA co-signed; legacy classical verification only for migration/retention until 2030–2035 review |

### 2.4 The 2026 module-lattice cryptanalysis context

On **30 November 2026**, Anthropic published theoretical quantum algorithms (with Lean formalizations) improving asymptotic attacks on module-lattice problems underlying ML-KEM, ML-DSA, and FN-DSA. Independent assessments (Trail of Bits, IBM Research, Cloudflare, CIRG) agree:

- The attacks are **asymptotic/galactic**, require ring degrees far beyond deployed parameters (ML-KEM/ML-DSA use ring degree 256), and cost **far above 2^1000 quantum operations** — not practical against deployed FIPS 203/204 parameter sets.
- They do **not** weaken RSA/ECC/symmetric primitives or improve classical attacks; the practical urgency remains RSA/ECC migration.
- Expert consensus: **do not pause migration**; prioritize **cryptographic agility**, support diverse assumptions/hybrids (hash-based SLH-DSA, code-based HQC when standardized), and monitor standards-body updates.
- **Design implication:** make algorithms/parameters replaceable via a registry; tag every object; keep legacy verification paths explicit; use SLH-DSA archival co-signatures as a conservative hedge; do not deploy ML-DSA-only irreversible roots without a hash-based backup path.

---

## 3. Standards and algorithm quick reference

### 3.1 Standards map (December 2026)

| Area | Standard / status | What it gives you |
|---|---|---|
| KEM | **FIPS 203** (final Aug 2024) | ML-KEM-512/768/1024; ML-KEM-768 is the general-purpose default |
| Signatures | **FIPS 204** (final Aug 2024) | ML-DSA-44/65/87; ML-DSA-65 is the general-purpose replacement for Ed25519/ECDSA-P256-class signatures |
| Hash-based signatures | **FIPS 205** (final Aug 2024) | SLH-DSA (SHA2/SHAKE, 128/192/256, s/f); conservative hedge for infrequent archival/release roots |
| KEM guidance | **NIST SP 800-227** (final Sep 2025) | KEM usage, hybrid combiners, decapsulation-failure/side-channel guidance |
| Hybrid TLS | **RFC 10024** (Aug 2026) on **RFC 9954** framework + TLS 1.3 | `X25519MLKEM768` (0x11EC, recommended), `SecP256r1MLKEM768` (0x11EB), `SecP384r1MLKEM1024` (0x11ED) |
| ML-DSA in JOSE/COSE | **RFC 9964** (May 2026) | Pure ML-DSA JOSE/COSE with AKP key type; vetted library support is still maturing |
| ML-DSA in X.509 | **RFC 9881** (Oct 2025) | ML-DSA certificates; public web PKI adoption lags |
| Composite ML-DSA | **RFC 10073 / RFC 10082** (X.509/CMS) and **draft-ietf-jose-pq-composite-sigs-07** (JOSE/COSE, Nov 2026, not yet RFC) | Standardized composite formats exist for some protocols; do not invent a custom "composite" encoding |
| SSH | **RFC 10042** / OpenSSH 10+ default `mlkem768x25519-sha256` | Hybrid KEX for operator tunnels; host keys are still classical in the near term |
| Backup KEM | **HQC** selected by NIST (Mar 2025), standard in development | Diversity hedge only; not ready to require today |
| Crypto inventory | **CycloneDX 1.7 CBOM** | Machine-readable cryptographic asset inventory with `cryptographic-asset`, `cryptoProperties`, occurrences, quantum status |

### 3.2 Parameter sizes and performance intuition

| Algorithm | Public key | Signature / ciphertext | Notes |
|---|---:|---:|---|
| **ML-KEM-768** | 1,184 B | 1,088 B ciphertext / 32 B shared secret | Default hybrid TLS/envelope KEM; fast (sub-0.1 ms in Python `cryptography`) |
| ML-KEM-512 / 1024 | 800 B / 1,568 B | 768 B / 1,568 B ciphertext | Smaller/larger security levels |
| **ML-DSA-65** | 1,952 B | **3,309 B signature** | ~52× Ed25519 signature; CPU is sub-millisecond; storage/bandwidth dominates |
| ML-DSA-44 / 87 | 1,312 B / 2,592 B | 2,420 B / 4,627 B | Constrained vs high-security use |
| **SLH-DSA-SHA2-128s** | 32 B | **7,856 B signature** | Slow signing, small key; ideal for infrequent archival/release/checkpoint anchors |
| SLH-DSA-SHA2-256s | 64 B | **29,792 B** | Higher security archival option (up to ~49,856 B for 256f) |
| Ed25519 (legacy) | 32 B | 64 B | Fast and compact; quantum-vulnerable; keep for legacy verification/transitional dual sign |
| AES-256 / SHA-256 | — | 32 B key / 32–48 B digest | Symmetric layer remains appropriate; use OS CSPRNG and 96-bit random GCM nonces |

Measured locally on `pyca/cryptography 50.0.2` (Apple Silicon, warm microbenchmarks, 2026-12-15): ML-KEM-768 encapsulate ~0.011 ms, decapsulate ~0.017 ms; ML-DSA-65 sign ~0.37 ms, verify ~0.082 ms; Ed25519 sign ~0.024 ms, verify ~0.067 ms; AES-256-GCM 16 KiB ~0.0024 ms. **Plan for size, not CPU**: use key IDs instead of embedding public keys, sign digests/manifests rather than blobs repeatedly, and batch frequent events with Merkle checkpoints.

### 3.3 Recommended defaults by use

| Use | New writes / default | Transition/legacy | Notes |
|---|---|---|---|
| TLS edge/internal (non-loopback) | TLS 1.3 with `X25519MLKEM768` (`SecP256r1MLKEM768` for FIPS-bound contexts) | Classical TLS 1.2/1.3 only with explicit exception + downgrade telemetry | Keep classical server certificates for now; hybrid key exchange protects against HNDL without replacing trust stores |
| Application envelope / key wrapping | Hybrid `X25519 + ML-KEM-768` with HKDF-SHA384 combiner + AES-256-GCM; versioned header (`v`, `suite`, `kem`, `kdf`, `aead`, `kid`, AAD) | `age` (classical X25519) and legacy plaintext readers remain decrypt-only | PKCS#11/KMS/OpenBao/hardware-backed keys where available; random 256-bit DEK per object |
| General signatures / mandates / provenance | Dual `Ed25519 + ML-DSA-65`, both verified for new records; canonical domain separation; `kid` reference | Legacy Ed25519-only verification until retention ends | Do not call ad-hoc dual signatures "Composite ML-DSA" |
| Long-lived archives, releases, checkpoints | `ML-DSA-65 + SLH-DSA-SHA2-128s/256s` co-signature (+ Ed25519 transitional) | Legacy single/dual Ed25519+ML-DSA records remain verifiable | SLH-DSA is slow/large; use for roots/checkpoints, not every event |
| Agent/API credentials | Opaque random tokens with server-side hashed lookup, TTL, scopes, revocation | Static shared tokens only explicit break-glass; legacy EdDSA JWT dual-verify during rollout | Avoid wildcard scopes and PQ signatures in cookies/headers |
| Self-contained tokens / JOSE | Vetted library supporting RFC 9964 ML-DSA-65; keyring rotation/revocation | Legacy EdDSA JWT accepted via vetted library; no custom crypto | Composite JOSE/COSE remains draft; defer until stable vetted library and a real consumer exist |
| Password/recovery KDF | PBKDF2-HMAC-SHA256 ≥600k iterations or Argon2id/scrypt with reviewed parameters; versioned metadata | Keep old recovery envelopes readable | Pair with hybrid recipient/AEAD envelope for key backup |
| Randomness | OS CSPRNG (`crypto/rand`, `os.urandom`/`secrets`, WebCrypto `getRandomValues`) | Never `math/rand`/`random` for security | QRNG is optional hardware entropy at most; not required |

### 3.4 Explicit non-goals and cautions

- **No hand-rolled primitives, combiners, or non-standard JWT `alg` strings.** Only high-level envelope framing/key management around vetted primitives is in scope — and even that needs vectors, negative tests, and cryptographic review.
- **QKD/QRNG are not prerequisites for software PQC.** QKD requires specialized links/trusted relays and authenticated classical channels; it does not protect stored data, APIs, agents, or backups. Treat it as an optional future hardware research integration, not a substitute for PQC.
- **Do not rely on `age` alone for long-term backup confidentiality.** `age` v1 uses classical X25519; wrap backups in a hybrid envelope (or KMS/OpenBao transit with hybrid-wrapped keys) and keep `age` as a legacy decrypt path.
- **Do not assume browser WebCrypto supports ML-KEM/ML-DSA everywhere.** Keep server-side signing/verification authoritative; feature-detect browser PQ capabilities and retain legacy compatibility until the target browser matrix is verified.
- **AI-assisted code generation does not replace cryptographic verification.** `PQCImplement-Bench` found LLM patches can pass repository tests yet fail NIST ACVP vectors (~46.5% in one case) and vice versa; other studies show agent-written tests miss malformed-input/key-custody mutants. Use AI for scaffolding/explanation only, with independent vectors, mutation/negative controls, and human review.

---

## 4. Decision matrix by component

| Component / question | Choose | Why / guardrails |
|---|---|---|
| Where do I put crypto calls? | One facade per language (Go/Python/TypeScript), no direct primitive imports elsewhere | Makes migration a registry change; CI import lint prevents drift |
| How do I represent formats? | Versioned envelope metadata with explicit `v`, `alg`, `kid`, AAD/context | Unknown/removed algorithms fail closed; enables rotation without re-parsing ambiguity |
| Where do public keys live? | Key registry/CBOM keyed by `kid`; publish public keys once | Avoids embedding ~2 KB ML-DSA public keys in every JSON record/header |
| How do I migrate existing data? | Dual-read, new-write; legacy decoder isolated and timestamped | Never silently weaken new writes; keep tests for old formats |
| How do I migrate signatures? | Dual-sign new records; verify both; legacy-verify old records until retention | Avoids flag day and preserves verifiability across rollout |
| What about long-term proof? | Merkle transparency log + signed checkpoints + independent witness/anchor; SLH-DSA archival co-signature | Per-record signatures alone lack public consistency evidence; hash-based hedge protects decades-long roots |
| How do I handle third-party APIs? | Probe negotiated TLS group/version, record in provider matrix/CBOM, minimize metadata, encrypt payloads independently where possible | You cannot force providers to enable hybrid TLS or PQ webhooks; treat provider as untrusted network |
| How do I handle agent auth? | Short-lived scoped opaque tokens with server-side hashing/revocation and principal records | Symmetric/hash lookup avoids JWT alg bloat and supports immediate revocation; prevents god-mode shared tokens |
| How do I prove it works? | CBOM drift check, import lint, negotiation/downgrade tests, KATs, negative/old-format tests, cross-language vectors, benchmarks, restore drills | Tests are the migration specification; green must mean the security checks ran |

---

## 5. Reference architecture

### 5.1 The crypto boundary (facade pattern)

- **One logical API per language** (e.g., Go `pkg/crypto`, Python `kubona/crypto`, TypeScript `lib/crypto`).
- Facade owns: algorithm registry/suite names, random bytes, hashing/domain separation, AEAD, hybrid KEM/envelope codec, dual-signature envelope, key registry resolution, legacy decoders.
- Application code imports only the facade. A CI import/AST lint fails any new direct import of raw primitive libraries (`crypto/aes`, `crypto/ed25519`, `cryptography.hazmat.*`, `@noble/ed25519`, etc.) outside allowlisted facade/test locations; keep an explicit baseline and ratchet it down to zero.
- Every facade operation takes/returns algorithm-tagged structures. Unknown version/algorithm/kid or AAD mismatch fails closed with a uniform error (no oracle leak).

### 5.2 Algorithm metadata (minimum)

Every encrypted blob or signature should carry at least:

```json
{
  "v": 1,
  "type": "kubona.envelope",
  "suite": "hybrid-x25519-mlkem768/hkdf-sha384/aes-256-gcm",
  "kem": "X25519+ML-KEM-768",
  "kdf": "HKDF-SHA384",
  "aead": "AES-256-GCM",
  "sig": ["Ed25519", "ML-DSA-65"],
  "kid": "lab-key-2026-12"
}
```

Use exact standard names (`ML-KEM-768`, `ML-DSA-65`, `SLH-DSA-SHA2-128s`, `X25519MLKEM768` for the TLS group; `X25519+ML-KEM-768` for the application envelope combiner — document that it is not the RFC 10024 wire group name).

### 5.3 Key establishment and transport

- **TLS 1.3 hybrid:** deploy a TLS terminator/proxy or server with a hybrid-capable library (Go 1.27 defaults include `X25519MLKEM768`; OpenSSL 3.5+ supports it; modern browsers negotiate it automatically). Verify actual negotiation with `openssl s_client -groups X25519MLKEM768` and inspect server logs.
- **Downgrade telemetry:** record negotiated TLS version/cipher/group per outbound connection where your runtime exposes it (Python 3.15 `ssl` group APIs or platform-specific getters; if unavailable on an older runtime, report capability as unavailable rather than inventing a value). Log/alert on classical-only fallback in policy-enforced modes.
- **Config gates:** refuse non-loopback plaintext by default; require explicit `KUBONA_ALLOW_PLAINTEXT=1`-style break-glass for local development. Test ClientHello size/middlebox behavior (hybrid ClientHello grows ~1.2–1.5 KB) through every proxy/LB/firewall.
- **Internal hops:** Unix-domain sockets with filesystem permissions + per-service tokens/HMAC assertions are acceptable for local-private single-host deployments; if TCP, use TLS 1.3 hybrid + authentication. Keep bridge/gateway bearer tokens separate from MAC keys and never log them.
- **Provider matrix:** probe provider endpoints (TLS handshake only, zero API calls/credentials) nightly; record group/protocol/cipher per host and fail/alert on unexpected regressions. Real-world measurement shows most third-party origins remain classical-only; plan payload-layer protections where the provider does not need plaintext.

### 5.4 At-rest envelopes and sharing

Use a per-object random 256-bit data-encryption key (DEK):

1. Encrypt payload with AES-256-GCM (random 96-bit nonce, mandatory AAD binding version/type/kid/tenant/purpose/object ID).
2. Wrap the DEK per recipient using hybrid KEM: recipient ML-KEM-768 encapsulation + ephemeral X25519 ECDH → combined secrets via HKDF-SHA384 with transcript/context binding (per SP 800-227 principles) → per-recipient KEK → AES-256-GCM wrap.
3. Store only metadata/ciphertexts in the envelope; keep private keys 0600/0700 in sealed form (KEK/KMS/OpenBao/browser non-extractable custody). Never fall back to ephemeral keypairs in production.
4. For multi-recipient sharing: recipient list with `kid`/fingerprint, sender signature over the canonical envelope, expiry/rotation policy; audit encrypt/decrypt/export events.
5. Keep legacy decoders (`enc:v1`, old ML-KEM-only mandate envelopes, `age` backups, plaintext legacy rows) explicit, read-only, and fixture-tested; migrate/re-wrap on read or batch job with audit.

### 5.5 Signatures, provenance, and transparency

**Dual-signature envelope:**

```json
{
  "v": 1,
  "type": "kubona.signature",
  "domain": "kubona:run-manifest:v1",
  "digest": "sha256:<hex-of-canonical-payload>",
  "alg": ["Ed25519", "ML-DSA-65"],
  "kid": "reviewer-2026-12",
  "sigs": {
    "Ed25519": "<base64>",
    "ML-DSA-65": "<base64>"
  }
}
```

- **Canonicalize deterministically** (sorted keys, UTF-8, documented number/encoding rules) and domain-separate every signature purpose.
- **Verify both signatures for new records**; reject if either is missing/invalid. Legacy Ed25519-only verification stays available only for records/tokens covered by migration/retention.
- **Trust anchors are external/authoritative** (key registry/configured trust store/tenant keys), never a public key embedded by the record itself. A hash chain without trust-anchored signatures is tamper-evidence, not authentication.
- **Transparency log:** append signed manifest/commit digests to a Merkle log (`transparency_leaves`), sign checkpoints (Ed25519 + ML-DSA-65), support inclusion/consistency proofs, pin checkpoint anchors, and support an independent witness that refuses rollback/equivocation. For archival roots/releases/manuscripts, add SLH-DSA co-signature over the deterministic archive manifest.
- **Batch/derive** per-event inclusion from Merkle leaves and signed checkpoints instead of signing every high-frequency event with full ML-DSA + SLH-DSA; keep `kid` references instead of full public keys.
- **Release provenance:** keep registry-native cosign/SLSA/SBOM attestations, but add independent ML-DSA-65 + SLH-DSA signatures over a deterministic release manifest (version, commit, image digests, CBOM digest). Verify the release tag signature and require the commit be on the protected release branch with green CI.

### 5.6 Agent and credential model

- **Opaque tokens are the simplest PQ-safe bearer rail:** random ≥256-bit tokens, stored server-side as hashes, short TTL, explicit scopes, immediate revocation, bound to owner/tenant/principal records, per-principal rate/usage budgets, and audit events on every use. Do not put PQ signatures in cookies/headers.
- **Owner-bound principals:** token issuance/verification resolves live principal status/scopes; require linked principals (`KUBONA_AGENT_REQUIRE_PRINCIPAL=1` style) once migrated. Static shared tokens are explicit break-glass only in production.
- **Self-contained JWT/OAuth:** delegate to released vetted JOSE libraries; support RFC 9964 ML-DSA-65 via a library that passes the official Appendix A vector; carry `kid`, pin algorithm/key family and claims, reject cross-alg relabeling/tampering/unknown-revoked kids, and dual-verify legacy EdDSA during rollout. Defer composite JOSE/COSE until an RFC + vetted library exist.
- **Key ring lifecycle:** `kid`, purpose, algorithm(s), owner, status (`active`/`verify-only`/`revoked`/`retired`), created/rotated/expiry, public key(s), private storage reference. Active signs new writes; verify-only continues verification/decryption during rotation; revoke is terminal. Cross-check recorded public key material against derived private keys; fail closed on corrupt/unreadable/mismatched keyrings, missing active keys, or unsealed production key files.

### 5.7 Key custody checklist

- Private keys 0600 in 0700 directories; atomic creation (`O_EXCL`/temp+rename), no race; sealed at rest under KEK/KMS/OpenBao (e.g., versioned AES-GCM envelope with AAD `keyring:<kid>`).
- No keys/seeds/private material in logs, errors, telemetry, URLs, crash dumps, or repo history; no default/hardcoded keys; no ephemeral identity keys in production.
- Separate keys by purpose (signing, token, HMAC, AEAD, provider credential, OAuth, witness) — never reuse across contexts/domains.
- Rotation at least annually and on suspicion/compromise; overlap verify-only windows; audit rotation/revocation; incident plan for re-signing/rewrapping.
- Provider credentials: short-lived scoped leases from a broker (single-use read+delete, TTL/cache bounds, fail-closed scope/provider checks) instead of static env keys where feasible.

---

## 6. Migration playbook

### Phase 0 — Baseline, inventory, and policy (highest leverage)

- [ ] **Inventory cryptography** across source, config, containers, IaC, dependencies, protocols, keys, certificates, and third-party endpoints. Generate a **CycloneDX 1.7 CBOM** from real evidence (`path:line` anchors) and validate against the official schema in CI.
- [ ] **Write an adopted crypto policy** naming approved algorithms/parameters, forbidden primitives, metadata requirements, key custody, rotation, deprecation dates, exception process (owner/reason/scope/compensating control/expiry ≤120 days), and review triggers. Keep it machine-checked (policy pack parity).
- [ ] **Fix baseline trust defects before adding PQC:** trust-anchored signature verification, no ephemeral production keys, HTTPS-only non-loopback overrides, atomic secret consumption, key permissions, replay protection, role-aware auth, unsigned/placeholder refusal.
- [ ] **Adopt a crypto facade + import lint** per language and drive the legacy direct-import baseline to zero.
- [ ] **Raise the Python/Go/Rust/Node TLS runtime** to hybrid-capable versions (Go 1.27+, OpenSSL 3.5+, Node with OpenSSL 3.5+, modern OpenSSH) and assert it in CI/containers.

**Exit criteria:** CBOM valid/current in CI; policy enforced; facade exists; import lint fails new violations; non-loopback plaintext refused; baseline defects have negative tests.

### Phase 1 — Transport and key custody

- [ ] Enable TLS 1.3 hybrid groups at every non-loopback edge (proxy or app server), test negotiation, log/alert downgrades, document operator tunnels (SSH 10+ / VPN) and certificate posture.
- [ ] Build keyring lifecycle (`kid`, rotation/revocation/verify-only, sealed storage/OpenBao/KMS/browser custody) and migrate env/file raw keys to sealed storage; cross-check public keys; fail closed on missing/plaintext production keys.
- [ ] Add provider TLS capability matrix/probe (nightly, zero spend) and record results in CBOM; enforce HTTPS/allowlist/redaction/air-gap on all Python + Go egress paths.

### Phase 2 — Data at rest and sharing

- [ ] Implement versioned hybrid envelopes (`X25519+ML-KEM-768` + HKDF-SHA384 + AES-256-GCM) with per-object DEK, AAD, `kid`, multi-recipient support, and strict legacy decoders.
- [ ] Make backups encrypted by default (required unless explicit dated waiver), verify decrypt/authentication in health checks (not just a filename suffix), run restore drills on the actual backup volume, and migrate long-lived backups to hybrid envelopes while keeping legacy `age`/plaintext readable only through explicit paths.
- [ ] Seal sensitive artifacts/metadata/settings at rest with AAD-bound envelopes; keep legacy rows readable and fail closed on wrong key/AAD/tamper.
- [ ] Use recipient hybrid envelopes for cross-team/cross-lab exports; never share plaintext bundles via email/shared storage; rotate recipients and audit export/decrypt.

### Phase 3 — Signatures and provenance

- [ ] Add dual `Ed25519 + ML-DSA-65` signature envelopes with `kid`/domain separation; require both for new records; preserve legacy Ed25519 verification paths with fixtures.
- [ ] Fix trust anchors and signer resolution: ledger/config/registry roots, not embedded keys; verify external proofs or quarantine them explicitly; sign all commit-class events/receipts; reject unsigned production receipts.
- [ ] Replace hand-rolled JWT/OAuth crypto with vetted JOSE libraries; support RFC 9964 ML-DSA-65 dual-verify where needed; keep opaque tokens primary.
- [ ] Add a Merkle transparency log with durable leaves, signed checkpoints, inclusion/consistency proofs, anchor pinning, and an independent witness service (rollback/equivocation refusal, dual-signed receipts).
- [ ] Add SLH-DSA-SHA2-128s co-signatures over deterministic release/archive/manuscript manifests and checkpoints; verify offline with pinned public keys; keep legacy checkpoint/archive verification working.

### Phase 4 — Archival hedge, agent governance, and third-party boundary

- [ ] Migrate agent credentials to owner-bound opaque principals with scopes, TTL, revocation, per-principal budgets, hash lookup, and audit; retire shared static tokens to explicit break-glass.
- [ ] Add provider metadata scrubbing/opaque job references, outbound log allowlist metadata, prompt/query redaction, HF/model hash verification, webhook `kid`/alg pinning + replay protection, and opt-in/purge for external lenses.
- [ ] Co-sign releases/archives with ML-DSA-65 + SLH-DSA; verify signed tags and green CI before release; pin builder/runtime images by digest and emit OCI revision/version/created/source labels.
- [ ] Offer a deterministic advisory crypto audit agent/CLI grounded in the CBOM and protected test oracles (no autonomous crypto rewriting, no network/execution during scanning, secret-shaped evidence redacted, signed reports).

### Phase 5 — Operations, assurance, and continuous review

- [ ] Run CI gates on every push: CBOM `--check`/schema validation, task/import lint, hybrid TLS negotiation + downgrade logging test, old-format compatibility fixtures, cross-language vectors, KAT/ACVP vectors, tamper/negative controls, benchmarks/budgets, secret scan/preflight, dependency/container scans, policy-pack check, wiki/doc link checks.
- [ ] Add benchmark/storage budgets (envelope seal/open latency; bytes per signed event; DB growth estimates; TLS handshake latency/error rate; backup throughput) and track regressions.
- [ ] Practice key rotation and crypto incident response; record owner/runbooks; preserve audit logs.
- [ ] Review policy/CBOM at least every 6 months and on any NIST/RFC change, cryptanalysis result, provider TLS change, or library advisory. Re-run provider probes and restore/off-host drills periodically.

---

## 7. Engineering and organizational checklist

### 7.1 Architecture / code

- [ ] Single crypto facade per language; import lint + AST checks fail new direct primitive imports.
- [ ] Algorithm IDs, versions, `kid`, and AAD/context on every ciphertext/signature; unknown → fail closed; uniform error messages.
- [ ] Deterministic canonical JSON/serialization documented and pinned by cross-language vectors (Go/Python/TS).
- [ ] Old-format readers isolated in one legacy module per language with fixtures and removal/retention dates.
- [ ] No custom crypto math/combiners; no `InsecureSkipVerify`/`verify=False`; no `alg:none`/token-driven alg negotiation; no wildcard production scopes.
- [ ] Secret/settings sealing + 0600/0700 files + atomic writes; no plaintext provider keys or PQC seeds in production state.

### 7.2 Data / product

- [ ] Classify data by confidentiality and integrity lifetime; know which fields/artifacts need hybrid envelopes and which only need transport/hash.
- [ ] Backups/exports/artifacts sealed by default; legacy readable via explicit path; restore proof on the actual backup artifact.
- [ ] Provenance/claims/manifests dual-signed; long-lived roots SLH-DSA co-signed; Merkle checkpoints/witness configured where trust matters.
- [ ] Export/sharing uses recipient envelopes; deletion/retention policy covers old keys/ciphertexts.

### 7.3 Operations / governance

- [ ] Keys registered with `kid`, purpose, owner, status, timestamps, storage reference; rotation/revocation exercised.
- [ ] TLS negotiation and provider matrix monitored; downgrade alerting/policy documented.
- [ ] Exceptions recorded with owner, justification, scope, compensating controls, expiry ≤120 days; reviewed by security owner.
- [ ] Incident runbook for key compromise, downgrade anomaly, verification failure, and standards/cryptanalysis change.
- [ ] External security/cryptography review scheduled before major public deployment; track library FIPS/audit certifications without claiming compliance you do not hold.

---

## 8. Testing and verification

A PQC migration is only real if tests prove both **new behavior** and **backward compatibility**. Minimum test matrix:

| Category | What it proves | Practical examples |
|---|---|---|
| **CBOM freshness/schema** | Inventory matches code and evidence anchors resolve; valid CycloneDX 1.7 | `scripts/cbom/generate_cbom.py --check`, `validate_cbom.py` |
| **Import/facade lint** | No direct primitive imports outside facades; no forbidden algorithms | `scripts/crypto-import-lint.py`, baseline empty/ratcheted |
| **Algorithm negotiation** | Hybrid group actually negotiated and config fails closed on non-loopback plaintext; downgrade is logged/alerted | Go TLS test asserting `X25519MLKEM768`; `openssl s_client -groups X25519MLKEM768`; container `ssl.OPENSSL_VERSION` check |
| **Old-format compatibility** | Legacy ciphertexts/signatures/ledgers/backups still verify/decrypt | `enc:v1`/`enc:v2`; ledger v1/v2; ML-KEM-only mandate v0; recovery v1; old EdDSA/kid-less JWT; `age` backup restore; legacy approval/allowance paths |
| **New-format roundtrip + tamper** | Envelopes/signatures work and reject wrong key/kid/AAD/truncation/unknown alg/replay | Go/Python/TS facade tests + browser component tests |
| **Cross-language vectors** | Canonicalization and codecs agree byte-for-byte across Go/Python/TS | `platform/contracts/crypto-vectors.json` |
| **KAT/ACVP/library vectors** | Primitive correctness and pinned library behavior | Curated NIST/RFC vectors (AES-GCM, Ed25519, hashes, FIPS 203/204 sizes), RFC 9964 Appendix A.1 ML-DSA vector; rely on library suites for full ACVP |
| **Negative/mutation controls** | Tests fail when security checks are removed | Forged trust anchor, duplicate webhook, missing key-custody check, downgraded suite, malformed lengths; mutation testing/formal checks for high-assurance envelopes |
| **Benchmarks/budgets** | Overhead stays within capacity/storage budgets | Go benchmarks + Python timing script; TLS handshake p95/error rate; bytes/signature growth |
| **Transparency/witness** | Inclusion/consistency proofs, checkpoint anchor pinning, witness rollback/equivocation refusal | Merkle tests + pinned receipt verification + tamper tests |
| **Backup/restore** | Encrypted backup decrypts/authenticates and restores chain-clean | `backup-status --verify-decrypt`, restore drill on actual volume incl. hybrid `.kbenv` + legacy `.age` |
| **Secret/key hygiene** | Keys sealed/0600, no plaintext production fallback, no secrets in logs/tree | Preflight, secret scan, key-perm tests, negative missing/corrupt keyring tests |

**CI/gate tips**

- Keep action SHAs/images digest-pinned; use deterministic test-only keys/seeds, never real secrets.
- Run fast lint/CBOM/unit gates on every push; run provider TLS probes/benchmarks/restore drills nightly or scheduled.
- Keep a small curated KAT set in-repo and rely on pinned library test suites for broad algorithm coverage; do not implement primitives to satisfy a test.
- Treat test changes as security changes: never weaken a negative/tamper assertion to make migration pass; record intentional behavior changes with evidence.

---

## 9. Operations runbook

### 9.1 Key rotation

1. Generate new key in KMS/OpenBao/keyring (`kid`, purpose, alg list); seal at rest; mark active.
2. Publish new public key in registry/CBOM; keep old key `verify-only` until retention/contract end.
3. New writes sign/encrypt with the new active key (dual-sign during migration); old data decrypts with old `kid`; re-wrap/re-encrypt on read or batch with audit.
4. Revoke/retire old private material after verification; update CBOM/key registry; retain legacy decrypt capability offline where required.

### 9.2 Backup and restore

- Require encryption in production; fail closed unless a hybrid recipient or explicitly waived legacy recipient is configured.
- Backup: consistent DB snapshot → trust-anchored chain verification → hybrid envelope encrypt → write `.sha256` receipt; never leave plaintext on shared storage.
- Health: verify newest artifact freshness + integrity + decrypt/authentication (not just filename suffix).
- Restore drills: decrypt, restore into scratch/isolated target, verify chain/FK/row counts; test actual scheduled artifact, including legacy `.age`/plaintext paths during migration.

### 9.3 TLS / proxy and downgrade response

- Verify hybrid negotiation through every proxy/LB/firewall, including ClientHello fragmentation/middlebox cases; keep a non-hybrid fallback only with logged telemetry and exception.
- On unexpected classical downgrade: capture endpoint/group/logs, inspect proxy/TLS config, block or alert per policy, record in CBOM/provider matrix; do not retry with weaker crypto for verification failures.

### 9.4 Crypto incident response (quick rules)

- **Suspected key compromise:** revoke/rotate key via registry, invalidate sessions/tokens/grants, rotate provider credentials, re-sign/re-wrap from last known-good if needed, preserve logs, disclose per security policy.
- **Verification failure:** fail closed with uniform error; do not downgrade or retry weaker; investigate tamper vs key mismatch; log detail internally without secrets.
- **Cryptanalysis/standards change:** convene review; adjust registry/parameters via config; keep old verify paths during transition; update policy/CBOM/tests; communicate.

### 9.5 Provider onboarding / change

For every new QPU/LLM/storage/API endpoint: classify data sent vs required, credential storage/rotation, client TLS stack, negotiated group probe, retention/terms, SSRF/DNS/URL validation, air-gap/egress allowlist, metadata scrub, and payload-layer encryption options. Record results in the provider matrix and CBOM; add contract/mock tests; review before enabling.

---

## 10. Common pitfalls

- **Treating TLS alone as "quantum-safe".** Data at rest, backups, exports, and provider payloads need their own protection; TLS protects only the hop.
- **Embedding full PQ public keys/signatures in every record/header/cookie.** Use `kid` + key registry; batch/Merkle anchor; keep cookies opaque.
- **Calling ad-hoc dual signatures "Composite ML-DSA".** Composite formats (RFC 10073/10082, JOSE/COSE draft) have precise encodings/labels and key-reuse rules; label custom envelopes as dual signatures.
- **Flag-day rollout without dual-read/dual-verify.** Old records/backups/tokens must remain verifiable/readable under explicit legacy paths; tests must pin them.
- **Trusting embedded public keys in a hash chain.** Signatures are meaningless without an external trust anchor; verify chain against configured/registered keys.
- **Relying on hand-rolled JOSE/JWT or custom hybrid handshakes.** Use vetted RFC 9964/compliant libraries and audited TLS; do not ship a demo protocol as wire security.
- **Letting an LLM implement or approve its own crypto tests.** AI can help with local edits/explanations, but completeness and security need independent vectors/oracles, mutation/negative controls, and human review.
- **Overlooking operational costs until late.** ML-DSA-65 signatures ~3.3 KB, SLH-DSA 7.9–49 KB, hybrid ClientHello +~1.2 KB; measure storage, DB growth, proxy compatibility, and backup throughput early.
- **Assuming QKD/QRNG solves software security.** Neither replaces PQC/TLS/envelopes/key management; QRNG is optional entropy at most.
- **Claiming compliance/certification from library choice.** Track FIPS/audit certificates where relevant; this guide is engineering practice, not certification.

---

## 11. Kubona implementation case study

Kubona (an open-source local-first quantum/AI scientific discovery platform) applied this guide end-to-end across Go, Python, TypeScript, Docker, and CI. The implementation is tracked in the repository and was verified through hosted CI and live deployment on 2026-12-16; the public operator docs and code are the durable evidence.

### What exists in the reference tree

| Capability | Where to look | Lesson |
|---|---|---|
| Adopted policy + CI policy pack | `docs/crypto/CRYPTO_POLICY.md`, `platform/contracts/crypto-policy.v1.json`, `scripts/crypto-policy-pack.py` | Policy must be testable/enforced, not prose only |
| 40-asset CycloneDX 1.7 CBOM with anchors | `scripts/cbom/kubona-cbom.cdx.json`, `scripts/cbom/generate_cbom.py --check`, `validate_cbom.py` | Inventory initially missing; generating from real anchors + schema validation made drift visible |
| Facade-only crypto + zero import baseline | `platform/core/pkg/crypto`, `platform/kubona/crypto`, `platform/console/src/lib/crypto`, `scripts/crypto-import-lint.py` | Import lint turns "use the facade" from advice into an invariant |
| Hybrid TLS + optional TLS proxy + downgrade telemetry | Go `pkg/egress`, compose `tls-proxy` profile (Caddy), Python `kubona.tls_telemetry`, container OpenSSL 3.5 checks | Proxy-first gave zero-app-change hybrid TLS; Go defaults negotiated `X25519MLKEM768` out of the box; Python 3.11 stdlib lacks a runtime group getter (reported honestly, supported via Python 3.15 `group()`/`get_negotiated_group()` when available) |
| Hybrid backup envelopes + live migration | `kubonad envelope *`, `scripts/backup-loop.sh`, `scripts/backup-restore-check.sh`, `docs/backup-restore.md` | Migrated live backups from `age` `.age` to `.kbenv` without deleting volume; decrypt/restore drill proved the actual artifact; legacy path retained |
| Manuscript/artifact/metadata at-rest envelopes + legacy readers | schema 34 tests (`manuscript_artifacts_encrypted_test.go`, `manuscripts_encrypted_test.go`), AAD-bound `kubona.envelope.v1:` | Selective field encryption with AAD and legacy plaintext read keeps migrations incremental |
| Dual signatures + trust anchors + Merkle transparency/witness + SLH-DSA | schema 33/35, `pkg/crypto`, `pkg/ledger`, `pkg/witness`, `pkg/archivalsign`, `kubonad transparency/archive-verify/witness serve` | Dual signatures alone were not enough; trust anchors, Merkle checkpoints, independent witness, and SLH-DSA co-signatures closed the long-term provenance story |
| Vetted JOSE + RFC 9964 ML-DSA-65 OAuth rollout | `platform/kubona/security/oauth.py`, `platform/tests/test_oauth_mldsa.py`, `platform/contracts/rfc9964-mldsa65-vector.json` | Replaced hand-rolled EdDSA JWT serialization with PyJWT, then added RFC 9964 via jwskate with official Appendix A.1 vector and dual-verify rollout; composite JOSE/COSE deferred rather than hand-rolled |
| Keyring lifecycle + sealed custody + HMAC/Ed25519/ML-DSA rotation | `kubonad keyring` CLI, `pkg/crypto`/`pkg/keysource`, sealed `enc:v2` files | Rotation/verify-only windows and public-key cross-check made key management operationally real; fail-closed on corrupt/mismatched/plaintext production keys |
| Opaque agent principals/tokens + provider leases + metadata scrub | `kubonad agent-principal/agent-token`, Go/Python linked-token checks, OpenBao QPU leases, `kubona/safety/provider_boundary.py` | Opaque hashed tokens avoided JWT/header bloat and gave immediate revocation; leases removed static env credentials from hardware dispatch |
| Crypto audit agent + CBOM fixture metrics | `scripts/crypto-audit-agent.py`, `docs/crypto/crypto-audit-agent.md`, MCP/API/Console surfaces | Advisory-only scanner with redaction/no network, dual-signed reports, protected fixture oracle (precision=recall=1.0) — LLMs explain, never rewrite crypto |
| Tests/CI gates | Go/Python/TS crypto tests, cross-language vectors, KATs, negative/tamper/old-format tests, benchmarks, release dry-run, gVisor smoke | Each gate caught real gaps (e.g., trusted keys, old-format compatibility, downgrade logs, release PQ secrets) before rollout |

### Honest limitations / deferred items

- **Composite ML-DSA JOSE/COSE** is deferred: it is not an RFC and no standardized vetted library is in the pinned dependency set; Kubona keeps opaque tokens primary and RFC 9964 ML-DSA-65 dual-verify where self-contained JWTs are needed. Do not ship custom crypto to check a box.
- **Python 3.11 stdlib lacks negotiated TLS group getter:** telemetry records version/cipher/downgrade and reports group availability honestly; upgrade runtime to gain full group telemetry.
- **Provider TLS is not fully hybrid:** many third-party endpoints remain classical-only at probe time; record in the provider matrix, minimize egress/metadata, and use payload-layer envelopes where the provider does not need plaintext.
- **Application-layer state encryption is selective:** backups, artifacts, sensitive manuscript fields, exported bundles, and credentials are sealed; core SQLite ledger tables remain hash-chained/signed rather than fully encrypted at rest, relying on host/volume controls plus the protected-key boundary. Position disk encryption/KMS for the ledger and threat-model insider access accordingly.
- **SLH-DSA uses OpenSSL 3.5+ CLI** (vetted implementation, not custom crypto) for infrequent archival/release/checkpoint co-signatures; this is intentional cost/size management.

### Key lessons

1. **Inventory/CBOM + facade + import lint first** made every later change reviewable and reversible.
2. **Fix trust anchors and key custody before adding PQ:** dual signatures on a chain that trusts embedded keys or plaintext seeds would be theater.
3. **Proxy-first hybrid TLS** delivers immediate HNDL protection without rewriting every app; measure ClientHello/middlebox behavior.
4. **Dual-read/new-write + explicit legacy decoders** lets migration land continuously across live volumes/backups with restore proofs.
5. **Transparency log + witness + SLH-DSA hedge** closes the "decades-long provenance" gap that per-record signatures alone leave open.
6. **Test every claim in CI and on the live artifact**, and record reversals/limitations honestly.

---

## 12. Reusable templates

### 12.1 Policy clause checklist

- Scope, roles, review cadence, normative standards/versions.
- Approved algorithms/suites/parameters and forbidden list.
- Metadata requirement for every ciphertext/signature/key.
- Hybrid/dual-signature migration rules and legacy-verify retirement dates.
- Key registry/custody/rotation/revocation requirements.
- Exception register format + expiry ≤120 days + approver.
- Incident response quick rules + downgrade telemetry requirement.
- CI gates requiring CBOM, import lint, vectors, negative/old-format tests, benchmarks.

### 12.2 Key registry record

```json
{
  "kid": "oauth-ml-2026",
  "purpose": "oauth",
  "alg": ["ML-DSA-65"],
  "owner": "security",
  "status": "active",
  "created_at": "2026-12-16T00:00:00Z",
  "rotated_at": null,
  "not_after": "2027-12-16T00:00:00Z",
  "public_keys": {
    "ML-DSA-65": "<base64url or hex>"
  },
  "private": {
    "storage": "file|openbao|kms|browser-indexeddb",
    "ref": "sealed:oauth-mldsa-key.json"
  }
}
```

### 12.3 CBOM component sketch (CycloneDX 1.7)

```json
{
  "type": "cryptographic-asset",
  "bom-ref": "alg-ml-dsa-65",
  "name": "ML-DSA-65",
  "cryptoProperties": {
    "assetType": "algorithm",
    "algorithmProperties": {
      "primitive": "signature",
      "parameterSetIdentifier": "65",
      "executionEnvironment": "software-plain-ram",
      "implementationPlatform": "go-stdlib|pyca-cryptography|openssl|jwskate",
      "certificationLevel": [],
      "nistQuantumSecurityLevel": 3
    }
  },
  "evidence": [
    { "occurrences": [{ "location": "platform/core/pkg/crypto/...", "line": 1 }] }
  ]
}
```

### 12.4 Exception register row

| Field | Example |
|---|---|
| ID | EX-2026-01 |
| Owner | security-maintainers |
| Scope | legacy `age` backup decrypt path |
| Justification | compatibility with existing backups until migration complete |
| Compensating controls | read-only legacy path, offline key, monitored/no new writes |
| Expiry | 2027-03-31 (≤120 days from approval) |
| Review | security owner sign-off; renew with new justification |

### 12.5 Release co-signature flow (shape)

1. Build digest-qualified artifacts; generate deterministic manifest (version, commit, tags, image digests, CBOM digest).
2. Sign manifest with ML-DSA-65 and SLH-DSA-SHA2-128s via OpenSSL 3.5+ (vetted CLI/library), plus existing registry cosign/SLSA/SBOM attestations.
3. Publish manifest + signatures with the release; verify offline with pinned public keys.
4. Require signed release tag + green CI on the protected branch before publishing.

### 12.6 Protocol/feature rollout flags (safe defaults)

- New writes hybrid/dual-signed by default in production.
- Legacy verify/decrypt enabled during migration with explicit retirement tracking.
- Emergency fallback for verification compatibility only if logged/audited; never downgrade new ciphertext to classical-only.
- Unknown algorithm/version → refuse; never fall back to legacy silently.

---

## 13. Sources and further reading

### Primary standards, policy, and engineering sources

- **NIST FIPS 203 (ML-KEM), FIPS 204 (ML-DSA), FIPS 205 (SLH-DSA)** — https://csrc.nist.gov/projects/post-quantum-cryptography
- **NIST SP 800-227** (KEM recommendations, Sep 2025) — https://csrc.nist.gov/pubs/sp/800/227/final
- **NIST IR 8547** (transition guidelines, final Oct 2026) — https://csrc.nist.gov/pubs/ir/8547/final
- **NIST NCCoE Migration to PQC** — https://www.nccoe.nist.gov/applied-cryptography/migration-to-pqc
- **US EO 14412 / OMB M-26-15 (June 2026)** — https://whitehouse.gov/presidential-actions/2026/06/securing-the-nation-against-advanced-cryptographic-attacks · https://whitehouse.gov/wp-content/uploads/2026/06/M-26-15-Execution-of-the-Migration-to-Post-Quantum-Cryptography.pdf
- **UK NCSC PQC migration timelines** — https://ncsc.gov.uk/guidance/pqc-migration-timelines
- **RFC 10024** (`X25519MLKEM768` hybrid TLS group) — https://www.rfc-editor.org/rfc/rfc10024.html
- **RFC 9954** (hybrid TLS framework) — https://www.rfc-editor.org/rfc/rfc9954.html
- **RFC 9964** (ML-DSA JOSE/COSE) — https://www.rfc-editor.org/rfc/rfc9964.html
- **RFC 9881** (ML-DSA X.509) — https://www.rfc-editor.org/rfc/rfc9881.html
- **RFC 10073 / RFC 10082** (Composite ML-DSA) — https://www.rfc-editor.org/rfc/rfc10073.html · https://www.rfc-editor.org/rfc/rfc10082.html
- **draft-ietf-jose-pq-composite-sigs-07** — https://datatracker.ietf.org/doc/draft-ietf-jose-pq-composite-sigs/
- **OpenSSH 10.0 release notes / RFC 10042** — https://www.openssh.com/txt/release-10.0
- **CycloneDX 1.7 specification / CBOM guide** — https://cyclonedx.org/capabilities/cbom/ · https://cyclonedx.org/guides/OWASP_CycloneDX-Authoritative-Guide-to-CBOM-en.pdf
- **Go 1.27 release notes / crypto/tls defaults** — https://go.dev/doc/go1.27
- **OpenSSL 3.5 release notes** — https://openssl-library.org/news/openssl-3.5-notes/
- **NIST HQC selection (Mar 2025)** — https://www.nist.gov/news-events/news/2025/03/nist-selects-hqc-fifth-algorithm-post-quantum-encryption

### 2026 research consulted (with canonical links)

- **2026 module-lattice cryptanalysis context** —Trail of Bits analysis: https://blog.trailofbits.com/2026/12/01/answering-your-questions-about-anthropics-lattice-cryptography-results/ · IBM Research: https://research.ibm.com/blog/anthropic-pqc-security · Cloudflare “PQC is still safe”: https://blog.cloudflare.com/pq-is-still-safe/ · CIRG preliminary assessment: https://cirg.org/statements/1
- **PQCImplement-Bench: Evaluating LLMs on Implementing NIST PQC Standards in Production Cryptographic Libraries** (Dip et al., arXiv:2612.03088, Dec 2026) — https://lacuna.tiptreesystems.com/work/pqcimplement-bench-evaluating-llms-on-implementing-nist
- **Can AI Migrate Us to the Post-Quantum Era? A Survey of Trustworthy Cryptographic Asset Discovery, Migration, and Security Assurance** (Anilkumar et al., arXiv:2612.11211, Dec 2026) — https://lacuna.tiptreesystems.com/work/can-ai-migrate-us-to-the-post-quantum
- **From FIPS to FPGA with LLM Agents: Measuring What Tests and Reviews Miss in Post-Quantum Cryptographic Hardware** (Park et al., arXiv:2611.25339, Nov 2026) — https://lacuna.tiptreesystems.com/work/from-fips-to-fpga-with-llm-agents-measuring
- **Empirical Assessment of Post-Quantum Cryptography Adoption Status in TLS** (Haque et al., arXiv:2611.09707, Nov 2026) — https://lacuna.tiptreesystems.com/work/empirical-assessment-of-post-quantum-cryptography-adoption
- **Empirical Study of Post-Quantum Cryptography Adoption Status in SSH Infrastructure** (Haque et al., arXiv:2611.09703, Nov 2026) — https://lacuna.tiptreesystems.com/work/empirical-study-of-post-quantum-cryptography-adoption-status
- **Operationalising Post Quantum TLS: Automated Configuration Profiling and Hybrid PQC Deployment in Financial Infrastructure** (Balaji et al., arXiv:2605.17955, May 2026) — https://lacuna.tiptreesystems.com/work/operationalising-post-quantum-tls-automated-configuration
- **Post-Quantum Cryptography (PQC) Network Instrument** (Sowa et al., arXiv:2408.00054, 2024) — https://lacuna.tiptreesystems.com/work/post-quantum-cryptography-pqc-network-instrument-measuring/version/art_712f11de979c48b2b1f274bfb770e059
- **MAGIQ: A Post-Quantum Multi-Agentic AI Governance System with Provable Security** (Avizheh et al., arXiv:2605.06933, May 2026) — https://lacuna.tiptreesystems.com/work/magiq-a-post-quantum-multi-agentic-ai-governance
- **Fault-Injection Attacks against NIST's Post-Quantum Cryptography Round 3 KEM Candidates** (Xagawa et al., ASIACRYPT 2021) — https://lacuna.tiptreesystems.com/work/fault-injection-attacks-against-nists-post-quantum/version/art_2825ced93d89407887a2dbf6e16ea6d7
- **Multiple-Valued Plaintext-Checking Side-Channel Attacks on Post-Quantum KEMs** (IACR TCHES 2023) — https://lacuna.tiptreesystems.com/work/multiple-valued-plaintext-checking-side-channel-attacks
- **Quantum resource estimates for computing elliptic curve discrete logarithms** (Roetteler et al., arXiv:1706.06752, 2017) — https://lacuna.tiptreesystems.com/work/quantum-resource-estimates-for-computing-elliptic-curve/version/art_9380414b9a40432ea2e8de0fd7bae5e7
- **Operationalising artificial intelligence bills of materials for verifiable AI provenance and lifecycle assurance** (Frontiers in Computer Science, 2026, DOI 10.3389/fcomp.2026.1735919) — https://lacuna.tiptreesystems.com/work/operationalising-artificial-intelligence-bills-of-materials
- **Agentic process evidence** (arXiv:2610.40071, Oct 2026) — https://lacuna.tiptreesystems.com/work/agentic-process-evidence
- **Proofs of Autonomy** (TAIG@ICML 2025) — https://lacuna.tiptreesystems.com/work/proofs-of-autonomy-scalable-and-practical-verification
- **PCM: A Proof-Carrying Message Protocol for Verifiable Multi-Agent Communication** (arXiv:2610.39109, 2026) — https://lacuna.tiptreesystems.com/work/pcm-a-proof-carrying-message-protocol-for-verifiable
- **QKD literature context** (detector side channels, hardware imperfections, finite-key security, authentication): direction links in the repo's research notes and the assessment in [`qkd-qrng-assessment.md`](qkd-qrng-assessment.md)

### Where to go next in this repository

- [`CRYPTO_POLICY.md`](CRYPTO_POLICY.md) — adopted Kubona policy with approved algorithms, forbidden primitives, deprecation schedule, roles, incident rules.
- [`README.md`](README.md) — crypto facade overview, CBOM/TLS/vector gates, keyring, envelopes, transparency, provider boundary.
- [`jose-cose-evaluation.md`](jose-cose-evaluation.md) — RFC 9964/composite JOSE evaluation and vetted library selection.
- [`provider-boundary.md`](provider-boundary.md) — provider metadata scrubbing and client-side encryption/HE decision.
- [`qkd-qrng-assessment.md`](qkd-qrng-assessment.md) — why QKD/QRNG are not required dependencies.
- [`webauthn-evaluation.md`](webauthn-evaluation.md) — browser custody/passkey evaluation.
- [`crypto-audit-agent.md`](crypto-audit-agent.md) — advisory, deterministic CBOM/policy audit workflow.
- [`docs/local-deployment.md`](../local-deployment.md), [`docs/backup-restore.md`](../backup-restore.md), [`docs/release.md`](../release.md) — operator runbooks for TLS/OpenBao, hybrid backups, signed releases/archives/witness.

---

*This guide is part of the Kubona documentation (CC-BY-4.0). It is updated as standards and the implementation evolve; check the repository history and `docs/crypto/CRYPTO_POLICY.md` for the latest enforced posture.*
