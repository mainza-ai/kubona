# Kubona Security Review Package

> **Re-baselined 2026-12-17** against the current tree (`HEAD = 471c1457` on
> `develop` and `main`): Go `platform/core`, Python mesh + bridge, Next.js console,
> digest-pinned containers and the local-private Compose stack. Every
> "implemented" claim names code or an executable gate; see the public
> [`docs/crypto/PQC_GUIDE.md`](../../docs/crypto/PQC_GUIDE.md) and
> [`docs/crypto/CRYPTO_POLICY.md`](../../docs/crypto/CRYPTO_POLICY.md) for the
> adopted cryptographic posture, and `wiki/concepts/security-and-pqc.md` for
> the design record.
>
> Prepared for the still-pending independent third-party security/cryptography
> review (roadmap P3). Suggested scoping yardstick: **OWASP ASVS Level 2 plus
> a cryptography track** (algorithm selection, key management, randomness,
> fail-closed defaults), with a **fix-reverification cycle** in the engagement
> terms.

## Threat model

1. **Credential theft / MCP compromise** — a compromised agent session can exfiltrate circuit/data IP and run up five/six-figure QPU bills.
2. **Harvest-now-decrypt-later (HNDL)** — encrypted traffic, backups and sensitive state captured today can be decrypted after a CRQC; scientific outputs/circuits are long-lived IP.
3. **Privilege escalation** — an agent (or agent-created agent) gains capabilities its owner never granted (delegation forgery, scope creep, token reuse, tool misuse).
4. **Tampering with provenance/evidence** — ledger, receipts, claims, manuscripts or release artifacts modified or re-signed without authority.
5. **Denial/abuse of governance** — approvals bypassed, ceilings evaded, replay, loops spawned/killed without authority.
6. **Supply-chain / third-party boundary** — provider/API compromise, metadata leakage, classical-only provider TLS, unvetted dependencies/containers.

## Controls implemented (map control → code / evidence)

| # | Control | Where | Status |
|---|---|---|---|
| 1 | Edge auth: browser session cookies (Ed25519 challenge + httpOnly, Origin/CSRF checks), opaque scoped `kbt_` agent tokens with owner-bound principals, hashed lookup, revocation, rate/UTC-day budgets, audit; static shared API token refused in production unless explicit `KUBONA_ALLOW_STATIC_API_TOKEN=1` break-glass | `pkg/api/{auth_session,edge_auth,agents_tokens}.go`, `kubona/security/opaque_tokens.py`, `kubona/mcp/{gateway,http_gateway}.py` | implemented + tested |
| 2 | Per-call identity-aware authorization (scopes, no wildcard prod, live revocation) | `kubona/security/policy.py`, Go route policy table, gateway | implemented + tested |
| 3 | Hybrid TLS 1.3 `X25519MLKEM768` support at Go edge/egress; optional digest-pinned Caddy `tls-proxy` profile for kubonad/console/MCP; Python gateway/console optional TLS listener pairs; downgrade telemetry; non-loopback plaintext refusal | `pkg/egress`, `compose.prod.yml` (`tls-proxy`), `kubona/tls_telemetry.py`, `cmd/kubonad` config tests, container OpenSSL 3.5 checks | implemented + tested; provider support recorded in `docs/crypto/provider-tls-matrix.md` |
| 4 | Crypto facade-only boundary with CI import/AST lint and zero exception baseline; versioned algorithm/kid metadata; legacy readers | `pkg/crypto`, `kubona/crypto`, `console/src/lib/crypto`, `scripts/crypto-import-lint.py` | implemented; baseline empty |
| 5 | Hybrid X25519+ML-KEM-768 / HKDF-SHA384 / AES-256-GCM envelopes for backups, experiment exports, manuscript artifacts/metadata fields; backup encryption required by default with explicit waiver; legacy `age`/plaintext readable | `kubonad envelope`, `pkg/crypto`, `backup-loop.sh`, schema 34 tables, `docs/backup-restore.md` | implemented + live `.kbenv` restore verified |
| 6 | Dual Ed25519+ML-DSA-65 signatures with trust-anchored verification for ledger events/checkpoints, job receipts, claims/mandates/grants/allowances/missions/manuscripts/approvals/audit reports; legacy Ed25519 verification retained | `pkg/crypto`, `pkg/ledger`, `kubonad`, Python/TS facades, schema 33 | implemented + negative/old-format tests |
| 7 | Merkle transparency log with durable leaves, signed checkpoints, inclusion/consistency proofs, anchor pinning, external witness service refusing rollback/equivocation; SLH-DSA-SHA2-128s archival/release/checkpoint co-signatures | `pkg/ledger`, `pkg/witness`, `pkg/archivalsign`, `kubonad transparency/witness/archive-verify`, schema 35 | implemented + tested |
| 8 | Key custody: sealed `enc:v2` keys (0600, AAD), atomic writes, keyring active/verify-only/revoked rotation, public-key cross-checks, keyring CLI for Ed25519/ML-DSA-65/HMAC, no ephemeral production fallback | `pkg/crypto`, `pkg/keysource`, `kubona/crypto/keyring.py`, `cmd/kubonad/keyring*.go`, preflight | implemented + tested |
| 9 | OAuth JWT via vetted JOSE: `PyJWT 2.15.1` for legacy EdDSA/`kid`, `jwskate 0.14.0` for RFC 9964 ML-DSA-65 dual-verify rollout (`KUBONA_OAUTH_JWT_ALG=ML-DSA-65`), RFC Appendix A.1 vector, alg-confusion/tamper/claims/revocation tests | `kubona/security/oauth.py`, `contracts/rfc9964-mldsa65-vector.json`, `tests/test_oauth_mldsa.py` | implemented + live verified |
| 10 | Browser custody: non-extractable WebCrypto Ed25519 (+ ML-DSA-65 where browser supports it), sealed recovery v2 + v1 compat, dual-sign flows, per-request script-nonce CSP with `style-src 'self'` + attribute-scoped inline style | `console/src/lib/{custody,recovery}.ts`, `src/proxy.ts` | implemented + browser tests |
| 11 | Provider boundary: metadata scrubbing/opaque job refs, LLM prompt scrub, outbound log allowlist, Atlas opt-in/prompt preview/purge/JWKS+webhook replay pinning, HTTPS URL validation, Go HF expected-sha256, short-lived OpenBao QPU credential leases | `kubona/safety/provider_boundary.py`, `pkg/egress`, `pkg/api/observatory_*`, `pkg/hf`, `pkg/vault`, `kubona/providers` | implemented + tests |
| 12 | Confidentiality labels (IFC lattice join, ledger labels, label-gated export, pre-serialization query filter) | `pkg/ifc`, `pkg/ledger`, `kubona/provenance/ledger.py` | implemented + tested |
| 13 | Spend/cost governance: budget holds/ceilings, two-stage approvals, replay-protected approvals, run allowances, signed mandates, dual-signed x402 settlement events, x402 disabled by default | `pkg/jobs`, `pkg/cost`, `pkg/session`, `kubona/cost`, `kubona/mcp/approval.py` | implemented + tested |
| 14 | Sandboxed execution: fail-closed Docker/`sandboxd` runner (read-only, network none, cap-drop ALL, resource limits); gVisor `runsc` host smoke + CI job; cross-platform Linux VM host profile (Lima/Colima macOS, WSL2 Windows) with `scripts/sandbox-host-check.sh`, explicit `runc` development fallback with no gVisor boundary | `pkg/sandbox`, `scripts/gvisor-host-smoke.sh`, `scripts/sandbox-host-check.sh`, `docs/local-deployment.md`, docker-smoke | implemented; host-dependent macOS degradation reported honestly; Windows WSL2 path documented for community validation |
| 15 | Secrets broker: optional production OpenBao profile (PebbleDB, AppRole, TLS config, KV-v2 leases); atomic single-use consume; lease HMAC verification | `compose.prod.yml` (`openbao`), `pkg/vault`, `docs/openbao-production.md` | implemented + smoke verified |
| 16 | CI/security assurance: CBOM 40 assets CycloneDX 1.7 validation, policy-pack parity, crypto import lint, provider TLS baseline regression, dependency audit, npm/Rust advisories, Trivy, Semgrep, secret scan, SAST, digest-pinned images, OCI labels, signed-tag release + ML-DSA/SLH-DSA release manifest co-sign | `.github/workflows/ci.yml`, `release.yml`, `scripts/*` | green on `main` (CI `49986085194` / Console E2E `49986085261`) and `develop` (`49984342741` / `49984342891`) at `471c1457`; release tag not cut |
| 17 | Advisory crypto audit agent: deterministic read-only scanner, CBOM diff, redaction, fixture corpus metrics, MCP/CLI/API/console, dual-signed report upload; never edits/executes/network | `scripts/crypto-audit-agent.py`, `kubona/crypto_audit`, `docs/crypto/crypto-audit-agent.md` | implemented + tested |
| 18 | Governance: production bar (real logic/fail-closed), DCO sign-off, public repo history scrub, dead-export/ratchet/test-integrity gates | `AGENTS.md`, `CONTRIBUTING.md`, `wiki/` | active |

## Review checklist (for the third-party pass)

- [ ] Verify crypto facade boundaries and exception baseline (currently empty); confirm no direct primitive imports or forbidden algorithms.
- [ ] Review hybrid envelope framing/AAD/key-wrapping (X25519+ML-KEM-768, HKDF-SHA384, AES-256-GCM) and cross-language canonicalization/vectors; assess key-commitment/transcript-binding decisions against SP 800-227 principles.
- [ ] Review dual-signature envelope domains, trust-anchor resolution (`VerifyChain`/CLI/API), Merkle inclusion/consistency proofs, witness rollback/equivocation logic, and SLH-DSA co-signature coverage.
- [ ] Verify every auth path invokes live scope/tenant/principal checks; test forgery, replay, revocation immediacy, static-token break-glass behavior, rate/UTC-day budgets, and CSRF/CORS/Origin handling.
- [ ] Validate OAuth RFC 9964 ML-DSA-65 + legacy EdDSA dual-verify behavior (alg/kid pinning, claims, key rotation/revocation, sealed key fail-closed).
- [ ] Validate hybrid TLS negotiation through proxy/containers and that classical fallback is logged/alerted, not silent; test ClientHello size/middlebox behavior against supported proxies.
- [ ] Verify backups/artifacts/metadata envelopes reject wrong key/kid/AAD/tamper/truncation and that legacy plaintext/`age` paths are explicit, bounded and fail closed.
- [ ] Check sandbox isolation assumptions (Docker/`runsc`, network none, cap-drop/read-only, socket broker) and host-dependent degradation reporting.
- [ ] Check secret handling: no keys/tokens/secrets in logs, errors, URLs, browser bundles, repo history or telemetry; seal/permissions/preflight checks.
- [ ] Review provider boundary controls (metadata scrub, URL/SSRF checks, webhook replay/JWKS pinning, leases, HF hash pin) and record provider TLS posture.
- [ ] Validate rate limiting/auth-failure handling, resource/disk guards, retention/backup/restore runbooks and incident-response procedures.
- [ ] Run adversarial/mutation checks on high-assurance crypto envelopes/key custody (KATs alone are insufficient — see `docs/crypto/PQC_GUIDE.md` §8).

## Known gaps (deferred, documented)

- **Independent third-party security/cryptography review** (roadmap P3) has not yet been performed; this package is the scoping input and should be re-baselined before sending.
- **Composite ML-DSA JOSE/COSE** is deferred: not an RFC, no standardized vetted library in the pinned dependencies. Application dual-signature envelopes are intentionally labeled dual signatures, not composite. No COSE consumer exists.
- **Provider TLS is not universally hybrid:** some third-party origins (e.g., NVIDIA NIM, GitHub API at probe time) negotiate classical-only; recorded in the provider matrix and mitigated via minimization/payload envelopes, not forced.
- **Python 3.11 stdlib lacks a negotiated TLS group getter:** outbound telemetry records version/cipher/downgrade and reports group availability honestly; upgrade runtime to gain group logging.
- **Application-layer ledger state is selectively encrypted:** backups, artifacts, sensitive manuscript fields, exports and credentials are hybrid-sealed; core SQLite ledger tables are hash-chained/signed and rely on host/volume controls + protected keys. Insider/disk-theft threat should evaluate full ledger encryption/KMS transit.
- **Browser ML-DSA WebCrypto availability is uneven:** custody feature-detects ML-DSA-65 and falls back to Ed25519-compatible records where unavailable; server-side signing/verification is authoritative.
- **QKD/QRNG** are not integrated or required; any future hardware integration would need separate review. See `docs/crypto/qkd-qrng-assessment.md`.
- **FIPS 140-3/Common Criteria certification** is not claimed; track library/provider certifications where contracts require them.
- **Windows/WSL2 sandbox validation is pending:** the supported cross-platform profile requires Docker Engine + Compose + gVisor `runsc` inside a Linux VM. macOS Lima/Colima was live-verified (rootless wrapper `runsc --ignore-cgroups`), but Windows WSL2 has only been documented from the Linux VM requirements; Windows users are expected to test and report issues. Docker Desktop direct `runc` fallback is explicit development-only and provides no gVisor kernel boundary.

## Outreach brief (models, ranked)

1. **Boutique audit firm, 2–3 week time-box** (Trail-of-Bits pattern): scoping call → threat model → code review → **fix verification included in terms** (negotiate upfront). Send this package, the PQC guide/policy, architecture one-pager, cross-language crypto vectors, and the gate suite.
2. **Academic security lab**: slower, cheaper, deeper on IFC lattice, mandate/grant semantics, UCAN revocation, transparency/witness and PQC envelope design.
3. **Quantum-provider security team**: narrow scope to provider credential/lease handling, metadata boundary, and job dispatch.

Time outreach **after** current implementation batches merge so reviewers read the real system; re-baseline this package against the target commit before sending.
