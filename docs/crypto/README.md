# Cryptography & Post-Quantum Readiness

- [`PQC_GUIDE.md`](PQC_GUIDE.md) — world-usable post-quantum implementation
  guide distilled from 2026 research and Kubona's rollout: standards/sizes,
  migration playbook, testing/ops runbooks, templates, and honest limitations.
- [`CRYPTO_POLICY.md`](CRYPTO_POLICY.md) — adopted policy: facade-only crypto,
  hybrid TLS/envelopes, dual signatures, key custody, deprecation schedule.
- [`provider-tls-matrix.md`](provider-tls-matrix.md) — zero-spend TLS 1.3
  capability probe results (hybrid `X25519MLKEM768` vs recorded classical
  downgrades), refreshed nightly by `scripts/provider-tls-probe.py`.
- [`jose-cose-evaluation.md`](jose-cose-evaluation.md) — RFC 9964 ML-DSA
  JOSE/COSE and composite-draft evaluation; decision to keep opaque agent
  tokens until a vetted library/rotation/interop criteria are met.
- [`qkd-qrng-assessment.md`](qkd-qrng-assessment.md) — QKD/QRNG assessment
  and decision: not required, CSPRNG-only, optional external hardware only.
- [`provider-boundary.md`](provider-boundary.md) — provider metadata scrub
  helpers, outbound allowlisted telemetry, and client-side encryption/HE decision.
- [`webauthn-evaluation.md`](webauthn-evaluation.md) — WebAuthn/passkey custody
  evaluation and decision (non-extractable WebCrypto remains primary).
- [`benchmarks-baseline.md`](benchmarks-baseline.md) — primitive sizes and
  timings that motivate the storage/protocol-overhead budgets.
- [`webauthn-evaluation.md`](webauthn-evaluation.md) — WebAuthn/passkey custody
  evaluation and decision.
- [`provider-boundary.md`](provider-boundary.md) — provider metadata scrub and
  client-side encryption/HE decision.
- [`provider-tls-matrix.md`](provider-tls-matrix.md) — nightly zero-spend
  provider TLS capability matrix.
- [`crypto-audit-agent.md`](crypto-audit-agent.md) — advisory deterministic
  audit agent (scanner/CLI/MCP/API/console, signed reports, fixture metrics).

## Facades

- Go: `platform/core/pkg/crypto` — hybrid envelopes, dual Ed25519 + ML-DSA-65
  signatures, Merkle transparency log with signed checkpoints, key registry,
  sealed secret fields (`enc:v2:`). Provider keys now write `enc:v2:` with AAD
  while legacy `enc:v1:` rows stay readable. CLI/preflight/backup/restore
  chain verification applies `KUBONA_TRUSTED_PUBKEYS` + commissioned keys +
  tenant/member keys as trust anchors when configured.
- Python: `platform/kubona/crypto` — parity implementations, cross-language
  vectors in `platform/contracts/crypto-vectors.json`, sealed secret fields,
  PBKDF2/AES-GCM recovery v2 helpers.
- TypeScript: `platform/console/src/lib/crypto` — canonical signature-envelope
  verification (WebCrypto Ed25519 + ML-DSA-65), recovery v2 sealing; legacy v1
  recovery remains in `platform/console/src/lib/recovery.ts`.

## Verification gates

- `scripts/cbom/generate_cbom.py --check` and `scripts/cbom/validate_cbom.py`
- `scripts/crypto-import-lint.py` (baseline in `scripts/crypto-import-baseline.json`)
- `platform/core`: `go test ./pkg/crypto ./pkg/ledger ./pkg/vault ./pkg/jobs ./pkg/api`
- `platform`: `pytest tests/test_crypto_facade.py tests/test_crypto_kat.py tests/test_crypto_audit_agent.py`
- `platform/.venv/bin/python scripts/crypto-bench.py` (Python facade budgets; CI smoke with `--runs 1`)
- `scripts/pqc-tls-negotiation-check.sh`
- `scripts/check-dockerfile-pins.sh` and `scripts/check-image-labels.sh`
- Go `kubonad agent-principal <create|list|get|suspend|resume|revoke> --store PATH`
  manages owner-bound agent principals (explicit scopes, per-minute rate/burst,
  UTC-day call budget; revoke is terminal). `kubonad agent-token
  issue|verify|revoke|list --store PATH [--principals-store PATH --principal ID]`
  manages the same hashed token format for Go and Python; linked tokens carry
  `principal_id` and are re-checked live against principal status, tenant, and
  scope intersection on every verification. `KUBONA_AGENT_REQUIRE_PRINCIPAL=1`
  refuses unlinked legacy tokens/issuance.
- Every Go API request carrying `Bearer kbt_` is rate/budget-gated per
  principal and audited to `agent_token_audit.jsonl` (default beside the
  ledger; `KUBONA_AGENT_AUDIT_PATH`) plus the ledger `agent_token_used` event
  with principal_id, agent_id, token_id, scopes, decision, reason, method,
  path, and status. Python MCP gateway accepts the same linked tokens from
  `KUBONA_AGENT_TOKENS_PATH` + `KUBONA_AGENT_PRINCIPALS_PATH` (hashed lookup,
  TTL, live principal scope/status, revocation) alongside OAuth tokens and
  records `principal_id` in gateway audit entries; approval replay nonces
  persist next to the audit log when an audit path is configured.
- Archive ingestion is bounded against traversal, symlinks, file-count and
  expanded-size bombs (`--archive`), never executing or networking scanned content.
- `scripts/pqc-sign-release.py` (ML-DSA-65 + SLH-DSA-SHA2-128s release manifest
  co-signatures; release workflow requires the signing secrets)

## Runtime TLS downgrade telemetry and TLS proxy

Outbound Go clients (alerts, Zenodo publish, OpenBao, LLM, Atlas webhooks)
use `pkg/egress.NewHTTPClient` / `TLSClientConfig`: TLS 1.2 floor, Go's
hybrid-capable defaults, and a `VerifyConnection` hook that records the
negotiated version/group and logs a structured warning on classical key
exchange (`TLS_X25519`/P-256) or pre-TLS 1.3. An optional `tls-proxy` compose
profile (digest-pinned Caddy, TLS 1.3 only, loopback ports, operator certs) is
documented in `docs/local-deployment.md`.

## UCAN grant dual envelopes

Cross-lab UCAN 1.0 delegation chains minted/attenuated by `kubonad grants`
are wrapped in a `kubona.ucan-grant` JSON envelope carrying Ed25519 +
ML-DSA-65 dual signatures over the exact sealed DAG-CBOR bytes. The Ed25519
key is checked against the UCAN issuer DID and the ML-DSA key is bound into
`kubona:ucan-grant-v1:<mlpub>`; tampered/missing dual metadata refuses.
Legacy raw UCAN envelopes remain verifiable by default; `VerifyOptions.RequireDual`
opts into strict new-envelope-only verification. Registered grants still
emit the schema-33 dual-signed `grant_issued` ledger event.

## At-rest manuscript artifacts

Manuscript artifact blobs are sealed at rest with the operator's persistent
hybrid X25519+ML-KEM-768 recipient key (`KUBONA_PQC_KEY_PATH`, default
`pqc_recipient_key.bin` beside the ledger; migrated to sealed `enc:v2` in
production). The schema-34 `manuscript_artifacts` row records
`encoding=kubona.envelope.v1`, `kid`, and `plain_size`; AAD binds
`purpose=manuscript-artifact`, manuscript id, artifact name, and plaintext
SHA-256. Reads transparently decrypt with the matching recipient and refuse
missing/wrong keys, AAD or ciphertext tamper, unknown encodings, and hash
mismatch. Legacy plaintext rows remain readable. `kubonad manuscript-export`
loads the same key (`--pqc-key-path` or `KUBONA_PQC_KEY_PATH`) to decrypt
artifacts before writing verified evidence.

## Manuscript metadata and sensitive text at rest

The same persistent hybrid recipient key seals sensitive manuscript text
fields at rest: manuscript title/abstract/review/campaign/evidence/authors/
figures/verification metadata, section titles and LaTeX, citation text,
review records (reviewer/recommendation/evidence), and annotation author/
anchor/body. Stored TEXT values carry the `kubona.envelope.v1:` prefix
followed by the JSON hybrid envelope; AAD binds
`purpose=manuscript-field`, manuscript id, and the exact field path (for
example `section:<slug>:latex`, `review:<id>:reviewer`). Legacy plaintext
fields remain readable, while missing/wrong keys, AAD/ciphertext tamper and
malformed envelopes fail closed. Listing/detail/export transparently decrypt,
and verification outcome metrics use the ledger's decrypted report reader
instead of scanning raw SQLite text.

## Keyring live signing keys and rotation

`kubonad keyring add-ed25519 --path KEYRING --kid KID --purpose reviewer --owner OPS [--rotate-old OLD] [--from-env VAR]`
generates (or imports an existing env seed for env-seed rotation) an Ed25519
key, seals the seed as `enc:v2` with AAD `keyring:<kid>` in a 0600 file, and
registers/rotates the keyring record. `kubonad keyring add-hmac` does the same
for HMAC-SHA256 keys (`lease`/`import` purposes). Private material resolves from
`file:<abs sealed path>`, `openbao:<KV-v2 path>` (`private_key_hex`/`seed_hex`/`secret`/`value`),
or explicit `env:VAR` (refused in production unless
`KUBONA_ALLOW_ENV_SIGNING_KEYS=1`).

When `KUBONA_KEYRING_PATH` is set, the Go server and job runner resolve the
active `reviewer` / `result` key through the keyring on every signature
(no restart needed), cross-check the recorded public key, and keep
`verify-only` keys valid for verification until revoked. Lease lease-signing
HMAC (`purpose=lease`) and session-import HMAC (`purpose=import`) resolve active
+ verify-only keys from the same keyring; Python `kubona.crypto.keyring`
resolves `operator`/`reviewer` Ed25519 seeds (public-key cross-check) for spend
approval and mission signing. Corrupt/unreadable keyrings, missing/revoked
active keys, unsealed production files, or public-key mismatches fail closed;
there is no silent fallback to env seeds.

### OAuth JWT keyring and JOSE adapters

The Python gateway OAuth JWTs (`platform/kubona/security/oauth.py`) use
vetted released JOSE libraries: `PyJWT==2.15.1` for legacy EdDSA/RFC 8037
tokens and `jwskate==0.14.0` (MIT) for RFC 9964 AKP/ML-DSA-65 tokens.
`KUBONA_OAUTH_JWT_ALG=ML-DSA-65` opts new tokens into ML-DSA-65 (default
remains `EdDSA` for rollout); verification is dual during the rollout window,
accepting old EdDSA tokens (including kid-less legacy tokens) and ML-DSA-65
tokens while pinning `alg`/`kid`/`typ`/`iss`/`aud` and rejecting cross-alg
relabeling, tampering, unknown/revoked `kid`s, and invalid claims.

When `KUBONA_KEYRING_PATH` is set, register keys with `--purpose oauth`:
`kubonad keyring add-ed25519 --path KEYRING --kid oauth-ed-2026 --purpose oauth`
for legacy Ed25519 or
`kubonad keyring add-mldsa65 --path KEYRING --kid oauth-ml-2026 --purpose oauth`
for ML-DSA-65 (both support `--rotate-old`/`--from-env`, sealed `enc:v2`
private files, public-key cross-checks, verify-only rotation windows and
revocation). Without a keyring, the legacy sealed `signing-key.pem` supplies
EdDSA verification/issuance and a sealed `enc:v2` `oauth-mldsa-key.json`
(0600, atomic, AAD `oauth-mldsa-key:v1:<kid>`) supplies ML-DSA-65; production
requires `KUBONA_SECRET_KEY` and refuses plaintext ML-DSA keys. The official
RFC 9964 Appendix A.1 ML-DSA-65 interop vector is pinned in
`platform/contracts/rfc9964-mldsa65-vector.json`; composite ML-DSA JOSE/COSE
remains deferred (not an RFC; no standardized vetted library). See
[`jose-cose-evaluation.md`](jose-cose-evaluation.md).

## Archival SLH-DSA co-signatures

- `pkg/archivalsign` wraps the OpenSSL 3.5+ CLI (never custom crypto) for
  standardized `ML-DSA-65` + `SLH-DSA-SHA2-128s`: sign/verify bundles,
  mandatory self-verification, `0600` private-key hygiene, and deterministic
  archive manifests (symlink/traversal refused).
- `kubonad manuscript-export --mldsa-key FILE --slhdsa-key FILE [--archival-kid KID]`
  writes `archive-manifest.json` (sorted relative paths + SHA-256 + size) and
  `archive-signatures.json`; verify offline with
  `kubonad archive-verify --dir DIR [--mldsa-pub FILE --slhdsa-pub FILE]`.
  HTTP RO-Crate ZIP and Zenodo deposit bundle responses include the same
  manifest/signature sidecar when both `KUBONA_ARCHIVAL_MLDSA_KEY` and
  `KUBONA_ARCHIVAL_SLHDSA_KEY` are configured (one key alone fails closed).
- `kubonad transparency --checkpoint --slhdsa-key FILE [--anchor-out FILE]`
  attaches an SLH-DSA co-signature to the canonical checkpoint payload
  (persisted in schema-35 `slhdsa_cosig_json`); `--anchor-check --slhdsa-pub FILE`
  requires and pins it. Legacy Ed25519+ML-DSA checkpoints without the optional
  SLH-DSA co-signature remain verifiable.

## External transparency witness

`kubonad witness serve --state /abs/witness-state.json [--listen 127.0.0.1:8099] [--keyring FILE]`
runs an independent witness trust domain. It verifies each submitted
checkpoint's self-contained dual Ed25519+ML-DSA-65 signature (and optional
SLH-DSA co-signature), persists the latest observed size/root in a 0600 state
file, refuses rollback, same-size equivocation, and checkpoint growth without
a valid Merkle consistency proof, then returns a dual-signed
`kubona.witness-receipt`. `kubonad transparency --db DB --checkpoint
--witness-url URL --witness-pub HEX --witness-receipt-out FILE` fetches the
witness anchor, derives the consistency proof locally when growing, submits
the checkpoint, and verifies the dual-signed receipt against the pinned
witness key (wrong/unpinned keys and tampered receipts refuse).

## Short-lived QPU provider credential leases

For hardware QPU dispatch, Go Core (`POST /api/quantum/jobs`, status polls and
cancel) mints a single-use short-lived lease bound to tenant, session and
`provider:<provider>` when the provider credential is present in
`KUBONA_IBM_QISKIT_TOKEN`/`KUBONA_QUANTINUUM_API_KEY`/`KUBONA_RIGETTI_QCS_TOKEN`/
`KUBONA_IONQ_API_KEY`/`KUBONA_DWAVE_ANNEALING_LEAP_TOKEN` and the OpenBao
KV-v2 lease broker (`KUBONA_OPENBAO_*`) is configured. The secret is stored
only in OpenBao; the bridge receives the lease id (never persisted in job
results), consumes it read+delete, caches the short-lived value in process
memory only for the lease TTL/cache window, and fails closed instead of
falling back to static env credentials if consumption fails or the lease
scope/provider mismatches. Set `KUBONA_PROVIDER_LEASE_TTL_SECONDS`
(default 120, 10–600s), `KUBONA_PROVIDER_LEASE_CACHE_SECONDS` (bridge,
default 120), and `KUBONA_REQUIRE_PROVIDER_LEASES=1` to refuse hardware
dispatch when no broker is configured. Refused/replayed/dry-run requests
release the lease; status/cancel leases are released after the synchronous
RPC; unconsumed leases expire at TTL.

## Hybrid backups and durable provenance

- `kubonad envelope keygen --kid KID --key-file PRIV --recipients-file PUB`
  creates a sealed recipient key (`enc:v2`, 0600) and a public recipients JSON.
- `kubonad envelope encrypt --in PLAIN --out OUT.kbenv --recipients-file PUB`
  streams X25519+ML-KEM-768/AES-256-GCM chunked envelopes (bounded memory).
  Set `KUBONA_BACKUP_HYBRID_RECIPIENTS` (file path or inline JSON) on the
  `backup` service to make hybrid envelopes the default instead of `age`;
  `KUBONA_BACKUP_ENVELOPE_KEY` enables `backup-status --verify-decrypt`.
- New signed ledger events carry both legacy Ed25519 digest signatures and a
  dual Ed25519 + ML-DSA-65 binding row (`ledger_event_signatures`), derived
  from a domain-separated ML-DSA key. Every event has a durable Merkle leaf
  (`transparency_leaves`); `kubonad transparency --db PATH [--checkpoint]`
  verifies leaves and signs/stores a dual-signed checkpoint; `--inclusion
  EVENT_ID`, `--consistency-old N`, `--anchor-out FILE` and `--anchor-check
  FILE` emit verified Merkle proofs and pin/check checkpoint anchors; the API
  supports `?inclusion_event_id=&consistency_old_size=` on `/api/ledger/verify`.
- Run allowances (Go admission + browser solvent pane) now carry optional dual
  Ed25519+ML-DSA-65 signatures over the canonical scope; legacy Ed25519-only
  allowances remain valid. `create_identity_sealed()` returns an `enc:v2`
  sealed identity PEM accepted by `delegate`.
- Go spend mandates now include a dual Ed25519+ML-DSA-65 envelope bound to
  the ML-DSA public key (legacy Ed25519 mandates remain verifiable); the
  `/api/mandates/pqc-key` endpoint publishes the X25519+ML-KEM-768 recipient
  key and `/api/mandates/pqc-verify` accepts v2 hybrid envelopes with
  dual-signed mandates (legacy v0 ML-KEM envelopes remain readable).
- Experiment exports are dual-signed; `POST
  /api/sessions/{id}/experiment-export` with a recipient public key returns a
  hybrid X25519+ML-KEM-768 encrypted envelope over the signed payload.
- `x402_payment_settled` ledger events are now server-signed dual-signature
  events (payer Ed25519 authorization remains verified and tenant-bound).
- `kubonad keyring init|register|rotate|revoke|active|list --path FILE`
  manages the versioned public key registry (`kid`, alg list, purpose,
  status, public keys; sealed private-ref metadata).
- Browser tenant-admin actions, run allowances, tenant grants/revocations,
  manuscript signoffs, workflow approval tokens, mission reports,
  preregistrations, discovery claims and negative-result records now carry
  optional dual Ed25519+ML-DSA-65 envelopes
  (domain-bound to the ML-DSA public key); legacy Ed25519-only records remain
  verifiable. Python outbound clients emit TLS version/cipher/downgrade
  telemetry through `kubona.tls_telemetry` (version/cipher/downgrade always; negotiated group via `get_negotiated_group()` or Python 3.15 `group()` when the runtime exposes it; Python 3.11 stdlib has no getter).
- Static `KUBONA_API_TOKEN` is refused in production unless
  `KUBONA_ALLOW_STATIC_API_TOKEN=1` is set as explicit break-glass; prefer
  session login or opaque `kbt_` agent tokens.
- Console CSP now uses a per-request script nonce (`src/proxy.ts`); script
  `unsafe-inline` and the stale `ws/wss` connect source are removed;
  `style-src` is self-only and React `style={{...}}` attributes are confined
  to the narrower `style-src-attr 'unsafe-inline'` directive.
- Machine-readable policy pack: `scripts/crypto-policy-pack.py --check`
  (tracked `platform/contracts/crypto-policy.v1.json`). CBOM now tracks 40
  cryptographic assets including ML-DSA-65, SLH-DSA and HKDF-SHA384.

## Advisory crypto audit agent (MVP)

`scripts/crypto-audit-agent.py --path <repo> --out report.json [--markdown report.md]`
runs a deterministic, read-only scanner, diffs discovered algorithms against
the tracked CBOM, redacts secret-shaped evidence, and can dual-sign the report
(Ed25519 + ML-DSA-65) from 32-byte seed files. It is advisory only: it never
edits or executes the scanned tree and makes no network requests. Pass
`--upload-url` (loopback HTTP or HTTPS; requires `$KUBONA_API_TOKEN`) to post
the report to `POST /api/crypto/audit/reports` for server-side signature
verification, ledger sealing (`crypto_audit_report`), and Console display
(Settings → Readiness → Crypto policy & advisory audit posture). See
[`crypto-audit-agent.md`](crypto-audit-agent.md).
- Identity delegations and spend mandates are dual-signed (Ed25519 + derived
  ML-DSA-65) and verified on every load/use; legacy Ed25519-only spend mandates
  are upgraded on read, and unsigned/legacy identity delegations remain
  readable but never authorize access until re-delegated with the owner key.
