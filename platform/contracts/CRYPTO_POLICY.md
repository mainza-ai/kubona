# Kubona Cryptographic Policy (`CRYPTO_POLICY.md`)

> **Status:** adopted policy (tracked at `docs/crypto/CRYPTO_POLICY.md`; enforced by CI crypto gates).
> **Version:** 1.0 (adopted) · **Date:** 2026-12-16 · **Owner:** Security/Crypto maintainers · **Review cadence:** at least every 6 months and on any NIST/standards change or cryptanalytic development (e.g., 2026 module-lattice results).
> **Normative basis:** NIST FIPS 203/204/205, NIST SP 800-227, NIST IR 8547 (final Oct 2026), RFC 10024/RFC 9954 (TLS hybrid), RFC 9964 and RFC 10073/10082 (JOSE/COSE/X.509 ML-DSA & composite), RFC 9881 (X.509 ML-DSA), NIST SP 800-56Cr2/HKDF; public implementation guidance and threat analysis in [`docs/crypto/PQC_GUIDE.md`](https://github.com/mainza-ai/kubona/blob/develop/docs/crypto/PQC_GUIDE.md).

---

## 1. Scope and principles

This policy applies to all Kubona code, configuration, data, deployments, CI/release pipelines, agents and third-party integrations in this repository and downstream deployments.

1. **One crypto boundary:** all cryptographic operations go through the `kubona.crypto` facade for the language (Go `pkg/crypto`, Python `kubona/crypto`, TS `lib/crypto`). Direct primitive imports/calls elsewhere are prohibited (CI-enforced). New primitives or protocols require architectural/security review and policy update.
2. **Algorithm-agile by construction:** every ciphertext, signature, key record and envelope carries explicit version + algorithm identifiers + key id (`kid`). Unknown/removed algorithms fail closed; no implicit/fallback suite.
3. **Hybrid during transition:** new transport/key exchange uses hybrid classical+PQ; new at-rest key wrapping uses hybrid KEM; new provenance signatures use dual Ed25519 + ML-DSA-65 with both verified; long-term archives/releases add SLH-DSA.
4. **Encrypt long-lived data now:** HNDL makes confidentiality of discoveries, molecule/material structures, circuits, agent logs and backups a present-day requirement. Default-local; cloud/QPU/Atlas egress is explicit opt-in with minimization.
5. **No hand-rolled primitives:** only audited/FIPS-track implementations; no custom ML-KEM/ML-DSA math, no custom parameter sets, no non-standard JWT crypto. Only high-level envelope/key-management framing is in scope for our code, with vectors/negative tests/review.
6. **Fail closed, log downgrades:** missing keys, parse failures, unknown algorithms, tampered data, disallowed fallback and messy key files fail closed; TLS downgrade/fallback is logged and alerted, never silent.
7. **Old formats stay readable:** migration is dual-read/new-write; legacy verification/decryption remains until policy retirement dates; tests pin old formats.

---

## 2. Approved algorithms and parameters

### 2.1 Key establishment / transport
| Use | Approved (new writes) | Status | Notes |
|---|---|---|---|
| TLS 1.3 edge/transport | **X25519MLKEM768** (RFC 10024 group 0x11EC) with TLS 1.3; `SecP256r1MLKEM768` (0x11EB)/`SecP384r1MLKEM1024` for FIPS-bound deployments | **Required/Preferred** | Server/Client TLS config must include hybrid groups; classical-only TLS 1.2/1.3 with X25519/P-256 etc. is **transitional/legacy** only, must be logged/dated; `MinVersion=TLS1.3` (or TLS1.2 only for explicit legacy compatibility with exception). Browsers/Go 1.27/OpenSSL 3.5+/OpenSSH 10 defaults acceptable. |
| Application envelope KEM/key wrapping | **X25519 + ML-KEM-768 hybrid** with **HKDF-SHA384** combiner and transcript/context binding | **Approved new** | Use vetted primitives; follow SP 800-227 hybrid combiner principles; include both public keys, ciphertexts, recipient/sender kids and context in KDF info; bind AAD; review with cryptographer before broad rollout. |
| Pure ML-KEM-768 | ML-KEM-768 (FIPS 203) | **Transitional only** | Existing Go `HybridSpendMandate` v0 decrypt accepted as legacy; new payloads use hybrid. Pure ML-KEM allowed only where hybrid infeasible, with exception + expiry. |
| SSH | OpenSSH ≥10 default `mlkem768x25519-sha256` (RFC 10042) | Approved for operator tunnels | Host keys classical until PQ SSH key support; verify negotiated KEX. |
| Symmetric AEAD | **AES-256-GCM** (96-bit random nonce per key, AAD mandatory) | **Approved** | 256-bit keys; no custom modes; nonce reuse forbidden; rekey/limit per application. |
| KDF | **HKDF-SHA384** (new envelopes); HKDF-SHA256 legacy accepted | Approved | Domain-separated info strings; salt = transcript/ephemeral or random. |
| Password KDF/recovery | PBKDF2-HMAC-SHA256 ≥600,000 iterations (current recovery v1) or Argon2id/scrypt with vetted params when supported | Approved transitional | Keep KDF metadata in envelope; upgrade path versioned. |
| `age` v1 backup encryption | X25519 recipient + ChaCha20-Poly1305 | **Legacy/transitional** | Decrypt old backups; new backups must use hybrid envelope (or overall policy exception) by Phase 1. |

### 2.2 Signatures
| Use | Approved (new writes) | Status | Notes |
|---|---|---|---|
| General signatures (mandates, admin actions, grants/UCAN, OAuth tokens, login challenges, ledger commit events, job receipts, run manifests, claims, manuscript signoffs, missions, webhooks verification) | **Dual `Ed25519` + `ML-DSA-65` (FIPS 204)**; both MUST verify for new records; algorithm-tagged signature envelope with `kid`; legacy Ed25519-only verification retained for old records/tokens | **Approved target** | During transition, new writes include both signatures; reject if either missing/invalid for new envelopes; do not call ad-hoc dual signatures “Composite ML-DSA” (RFC 10073) without implementing that standard. |
| Long-term archives, releases, transparency-log checkpoints, manuscript/RO-Crate archival roots | **ML-DSA-65 + SLH-DSA-SHA2-128s or SHA2-256s** (FIPS 205) co-signature; legacy Ed25519 optional | **Approved target** | Infrequent signing; SLH-DSA signatures 7,856–29,792 B; store offline/alongside; hash-based conservative hedge. |
| ML-DSA parameters | ML-DSA-65 default; ML-DSA-44 only for constrained/size-limited with review; ML-DSA-87 for high-security (CNSA-style) where supported | Approved | Private key: prefer 32-byte seed handling per RFC 9964 where JOSE/COSE; expanded keys same protection; no key reuse across composite contexts. |
| Pure ML-DSA JOSE/COSE tokens | RFC 9964 ML-DSA-65 (`AKP`, 32-byte seed, `alg` registered) | **Approved / opt-in rollout** | Implemented via vetted `jwskate 0.14.0` (MIT) behind `KUBONA_OAUTH_JWT_ALG=ML-DSA-65` with keyring `purpose=oauth` kid/rotation/revocation, dual-verify legacy EdDSA tokens, and official RFC 9964 Appendix A interop + alg-confusion/tamper tests (`test_oauth_mldsa.py`). Opaque server-side `kbt_` tokens remain the primary agent credential rail. Composite JOSE/COSE `draft-ietf-jose-pq-composite-sigs` is not RFC — monitor; do not ship custom crypto. COSE has no consumer yet. |
| Classical Ed25519/ECDSA/RSA/DH | Ed25519 for legacy verify + dual component during transition; RSA/ECDSA/DH only in external TLS/PKI/cosign stacks | **Deprecated after 2030 / Disallowed after 2035** (NIST IR 8547 planning bounds) | Federal HVA targets are earlier: PQC key establishment by 2030-12-31, signatures by 2031-12-31; Kubona internal targets are earlier (see §4). Do not create new classical-only signature roots. |
| Hash-based / code-based hedges | SLH-DSA (FIPS 205) primary hedge; HQC as future backup KEM when standardized; XMSS/LMS only for specialized stateful offline roots with state management | SLH-DSA approved archival; HQC track only | Monitor 2026 affine/module-lattice cryptanalysis; do not deploy unstandardized HQC. |

### 2.3 Hash / MAC / symmetric
| Use | Approved | Notes |
|---|---|---|
| Hashing/digests | SHA-256 legacy; **SHA-384** for new envelope/signature digests where design allows; SHA-512 accepted; SHAKE256 as internal to ML-DSA/SLH-DSA | SHA-256 collision/preimage remains adequate for compatibility; new designs may use SHA-384. |
| MACs | HMAC-SHA256 / HMAC-SHA384 | Symmetric PQ-safe; separate keys by purpose; enforce min entropy (≥256-bit random or derived via HKDF/KMS); add `kid`/rotation. |
| Message authentication for approvals/manifests | HMAC-SHA256 with key derived from keyring via HKDF, min entropy, persistent replay nonce store | No raw env password as MAC key; no eviction of live nonces. |
| Hash chains/Merkle | SHA-256 (legacy chain) / SHA-384 (new checkpoints optional) + Ed25519+ML-DSA-65 checkpoints | Hash chains alone are tamper-evidence, not authentication; protect with trust-anchored signatures and Merkle log. |
| Randomness | OS CSPRNG only: Go `crypto/rand`, Python `secrets`/`os.urandom`, WebCrypto `crypto.getRandomValues`; nonce/key sizes per algorithm; no `math/rand`/`random` for security | QRNG not required and not a substitute for CSPRNG. |

### 2.4 Explicitly forbidden
- MD5, SHA-1 (except non-security stable IDs with `usedforsecurity=False` allowlisted), DES/3DES, RC2/RC4, Blowfish, ECB, PKCS#1 v1.5 encryption, raw RSA, small-key RSA/DSA/DH (<2048/112-bit) in application code, static IVs, nonce reuse, custom ciphers/KEMs/signatures, string-concatenated signature payloads without canonicalization/domain separation, accepting `alg:none`/untrusted header algorithms, unverified `alg` downsizing, `InsecureSkipVerify`/`verify=False`/disabled cert verification, plaintext non-loopback transport, secrets in URLs/logs, placeholders as production keys.
- Unpinned `KUBONA_SECRET_KEY`/raw seed file in production; ephemeral keypair fallback in production; `signed:false` receipts for production critical results; wildcard `*` scopes for agents; god-mode static shared tokens in production except explicit break-glass.

---

## 3. Envelope, key, and identifier standards

### 3.1 Required metadata (every encrypted blob or signature)
Minimum algorithm metadata (JSON or binary header; exact codec per `kubona.crypto`, versioned):
```json
{
  "v": 1,
  "kem": "X25519+ML-KEM-768",
  "kdf": "HKDF-SHA384",
  "aead": "AES-256-GCM",
  "sig": ["Ed25519", "ML-DSA-65"],
  "kid": "lab-key-2026-12"
}
```
- Envelopes also carry `type`, `suite`, `nonce`, `aad` (or AAD fields), `ciphertext`, per-recipient `kid`/alg/ciphertext, `created_at`, and optional `sig` envelope.
- Signatures carry `v`, `domain`, `alg` list, `kid`, per-alg signature values, digest/canonical payload version.
- Unknown algorithm/version/kid ⇒ refuse with uniform error; never downgrade or treat as legacy without explicit migration flag.

### 3.2 Key management requirements
- Every key has a **key registry record**: `kid`, purpose, algorithms, owner/tenant, status (active/verify-only/retired/revoked), created/rotated/expiry timestamps, public keys, storage reference.
- **Custody requirements:** private keys never in logs/errors/telemetry; files 0600 in 0700 dirs; atomic creation (O_EXCL/temp+rename, no races); encrypted/sealed at rest under KEK/KMS/OpenBao/browser non-extractable key; env seeds accepted only as transitional explicitly documented deployment mode; no default/hardcoded keys/secrets; no ephemeral keys for persistent identities in production.
- **Rotation:** at least annually and on compromise; support overlapping verify keys; old keys retained for verification until retention end then retired; rotation/revocation audited; compromised key incident runbook includes re-signing/rewrap where needed.
- **Provider/API keys:** short-lived scoped leases/credentials preferred; long-lived keys sealed, rotated, never exposed to clients/agents; OpenBao/KMS with TLS; separate keys per service/purpose (bearer vs HMAC vs AEAD vs signing) — no key reuse.
- **Third-party TLS:** record provider/endpoint, client TLS stack, negotiated version/group, support status in CBOM; test nightly; cannot force provider → minimize data/egress and client-side encrypt where applicable.

### 3.3 Transparency log and archival provenance
- Every run manifest (circuit hash, backend + calibration snapshot, seeds, parameters, output hashes, agent versions) is canonicalized and dual-signed (Ed25519+ML-DSA-65), appended to a tamper-evident Merkle transparency log with signed checkpoints (optional independent witness/anchor).
- Long-term archives/releases/manuscript RO-Crate packages carry SLH-DSA co-signature over their manifest/checkpoint; verify both ML-DSA and SLH-DSA offline.
- Deployment/CI must verify checkpoint consistency; witness/anchor failures fail closed for archival acceptance.

---

## 4. Deprecation and migration schedule

**External planning bounds (reference only):** NIST IR 8547 final (Oct 2026): quantum-vulnerable algorithms deprecated after **2030**, disallowed after **2035** (NIST standards/guidelines); US EO 14412/OMB M-26-15: federal HVAs/high-impact systems PQC key establishment by **2030-12-31**, PQ digital signatures by **2031-12-31**; UK NCSC: discovery/plan by **2028**, high-priority migration by **2031**, complete by **2035**. Kubona adopts earlier internal targets:

| Milestone | Internal target (adopted) | Criteria |
|---|---|---|
| **P0 — Baseline & quick wins** | 2027-Q1 | CBOM/CI/policy adopted; Go TLS hybrid verification/proxy config; Python image OpenSSL ≥3.5 or TLS terminator; all URL overrides HTTPS; baseline defects B-01..B-08 fixed; backup encryption default required; provider TLS matrix/probe. |
| **P1 — Crypto facade & new-write PQC** | Landed 2026-12-16 (schedule was 2027-Q2/Q3) | `kubona.crypto` facades + import lint; key registry + sealed key storage; hybrid envelope for new backups/bundles/sensitive artifacts; dual-held signatures for new provenance/manifests/ledger/commit events; opaque agent tokens; MCP/console/OpenBao TLS. |
| **P2 — Full migration & archival hedge** | Landed 2026-12-16 except composite JOSE/COSE + external review (schedule was 2027-Q4 – 2028) | Sensitive state/backups/bundles hybrid-encrypted by default; all new signatures dual Ed25519+ML-DSA-65 (trust-anchored, Merkle log); SLH-DSA release/archive co-signatures; ML-DSA browser custody/recovery v2 evaluated; self-contained tokens RFC 9964/composite evaluated; classic-only TLS off where policy requires. |
| **Transitional legacy verify** | Until 2030-12-31 (planning), review earlier (active rollout) | Ed25519-only legacy records, `enc:v1`, old ML-KEM envelope, age backups, EdDSA tokens verified with explicit legacy readers; no new classical-only writes after P1 target; exception register required. |
| **Deprecation of classical signatures/key exchange in Kubona** | 2030 (new use) / 2035 (legacy verify/support) aligned with NIST IR 8547 | Classical-only Ed25519/ECDSA/RSA/DH/X25519 not used for new protection after 2030; legacy verification only where retention/contracts require; complete migration/archival review by 2035; federal/partner contracts may require earlier (2030/2031). |
| **Algorithm review triggers** | Ongoing | Any NIST FIPS/IR change, RFC publication (composite JOSE/COSE, HQC, FN-DSA), cryptanalysis result, provider TLS change, CVE/library advisory, or at least every 6 months. 2026 module-lattice results → monitor NIST/standards response; keep ML-DSA-65+SLH-DSA hedge and agility. |

Exceptions to this policy must be recorded in the repository (owner, justification, scope, compensating controls, expiry ≤120 days under dependency-audit style rules) and reviewed by security maintainers.

---

## 5. Roles, responsibilities, and verification

- **Maintainers/security owner:** own policy, CBOM, key registry design, exception approvals, review-cadence; ensure CI gates.
- **Feature developers:** use only `kubona.crypto`; add vectors/old-format/negative tests for every crypto change; update CBOM entries & docs with path anchors.
- **Operators/deployers:** run preflight; enable TLS/hybrid at edge; set backup encryption required; store/pin keys per runbook; rotate; monitor downgrade/TLS telemetry; never expose plaintext non-loopback.
- **CI (required gates):** CBOM freshness/validation; crypto import/AST lint; algorithm negotiation + downgrade logging test; old-format decryption/verification; cross-language vectors; ACVP/library vectors and tamper/negative/mutation controls; benchmarks/budgets; secret scan/preflight; dependency/container scan; release dual-signature. (Detailed test commands in `08-testing-ops-policy.md`.)
- **Audit cadence:** internal crypto review each release for crypto-affecting diffs; external security/cryptography review before major production/public deployment (roadmap P3); periodic CBOM review against SBOM/AI-BOM and provider/protocol changes.

---

## 6. Incident response quick rules

- Suspected key compromise: revoke/rotate via key registry, invalidate sessions/tokens/grants, rotate affected provider keys, re-sign/rewrap from last known-good if needed, preserve audit logs; disclose per SECURITY.md.
- Downgrade/TLS anomaly: capture endpoint/negotiated group/logs, block non-compliant egress or raise alert, inspect proxy config, update CBOM/provider matrix.
- Cryptographic verification failure: fail closed, do not retry with weaker algorithm; uniform error to caller, detailed internal log without secrets; investigate tamper vs key mismatch.
- Post-quantum cryptanalysis/standards change: convene review, decide whether to change parameter sets/suites via registry (config change), keep old verify paths, update policy/CBOM and tests.

---

*This policy is tracked at `docs/crypto/CRYPTO_POLICY.md` and checked by CI (`crypto-cbom`).*
