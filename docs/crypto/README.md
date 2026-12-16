# Cryptography & Post-Quantum Readiness

- [`CRYPTO_POLICY.md`](CRYPTO_POLICY.md) — adopted policy: facade-only crypto,
  hybrid TLS/envelopes, dual signatures, key custody, deprecation schedule.
- [`provider-tls-matrix.md`](provider-tls-matrix.md) — zero-spend TLS 1.3
  capability probe results (hybrid `X25519MLKEM768` vs recorded classical
  downgrades), refreshed nightly by `scripts/provider-tls-probe.py`.
- [`benchmarks-baseline.md`](benchmarks-baseline.md) — primitive sizes and
  timings that motivate the storage/protocol-overhead budgets.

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
- `platform`: `pytest tests/test_crypto_facade.py tests/test_crypto_audit_agent.py`
- `scripts/pqc-tls-negotiation-check.sh`
- `scripts/check-dockerfile-pins.sh` and `scripts/check-image-labels.sh`
- Python MCP gateway accepts opaque `kbt_` agent tokens from
  `KUBONA_AGENT_TOKENS_PATH` (hashed lookup, TTL, scopes, revocation) alongside
  OAuth tokens; approval replay nonces persist next to the audit log when an
  audit path is configured.
- `scripts/pqc-sign-release.py` (ML-DSA-65 + SLH-DSA-SHA2-128s release manifest
  co-signatures; release workflow requires the signing secrets)

## Advisory crypto audit agent (MVP)

`scripts/crypto-audit-agent.py --path <repo> --out report.json [--markdown report.md]`
runs a deterministic, read-only scanner, diffs discovered algorithms against
the tracked CBOM, redacts secret-shaped evidence, and can dual-sign the report
(Ed25519 + ML-DSA-65) from 32-byte seed files. It is advisory only: it never
edits or executes the scanned tree and makes no network requests.
