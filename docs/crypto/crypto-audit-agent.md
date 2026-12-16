# Advisory crypto audit agent

Kubona ships a deterministic, read-only cryptographic inventory scanner and
advisory audit flow. It is **advisory engineering evidence**: not a
certification, remediation service, or proof that a repository is
cryptographically safe.

## Inputs and safety boundaries

- Local directory (`--path`) or uploaded zip/tar archive (`--archive`). Archive
  extraction is confined to a temp directory with traversal, symlink/special
  member, file-count, per-file, and expanded-size caps; scanned files are never
  executed and the scanner makes no network requests.
- Rule catalog + policy pack: `platform/kubona/crypto_audit/scanner.py` rules
  and `platform/contracts/crypto-policy.v1.json` (parity-checked against
  `docs/crypto/CRYPTO_POLICY.md` by `scripts/crypto-policy-pack.py --check`).
- Findings include stable IDs, redacted evidence, severity, confidence,
  policy references, and remediation. Secret-shaped evidence is redacted before
  the report is written; coverage gaps (binary/unreadable/large files) are
  reported explicitly rather than silently skipped.

## Surfaces

| Surface | Entry point | Notes |
|---|---|---|
| CLI | `scripts/crypto-audit-agent.py --path DIR --out report.json [--markdown report.md]` | Deterministic JSON + Markdown; optional dual signature via `--ed25519-seed-file` + `--mldsa-seed-file --kid`. |
| CLI upload | add `--upload-url http://127.0.0.1:8080/api/crypto/audit/reports` | Requires `$KUBONA_API_TOKEN` (env name overridable with `--token-env`); HTTPS required except loopback. Sends report + canonical bytes + optional signature/signer keys. |
| CLI metrics | `scripts/crypto-audit-agent.py --metrics` | Runs the tracked fixture corpus (`platform/contracts/crypto-audit-fixtures.json`) and prints precision/recall/F1 + per-case results. |
| MCP | `crypto_audit` server (`scan_repo`, `verify_report`, `policy_summary`, `export_cbom`, `explain_finding`) | Read-only, scope `crypto:read`; in read-only/science/all profiles. `explain_finding` is deterministic by default; local-LLM enrichment is opt-in via `KUBONA_CRYPTO_AUDIT_LLM=1` + `KUBONA_LLM_BASE_URL`/`KUBONA_LLM_MODEL` and falls back with explicit `llm_error` on failure. |
| HTTP API | `GET /api/crypto/policy` (public read); `GET,POST /api/crypto/audit/reports` (bearer) | Policy returns tracked policy pack + CBOM risk breakdown. POST validates advisory scanner shape, optional dual Ed25519+ML-DSA-65 signature over `report_canonical`, persists reports (0600, bounded 50) beside the ledger, and seals a signed `crypto_audit_report` ledger event. |
| Console | Settings → Readiness → **Crypto policy & advisory audit posture** | Shows policy algorithms/forbidden list, CBOM quantum-status breakdown/assets, latest report findings table, signature status, coverage gaps, and JSON download. |
| Operator checklist | Settings → Readiness → **First-boot go-live checklist** (`GET /api/onboarding/checklist`) | Live status of API token, secret key, reviewer key, rate card, backup recipient/freshness, OpenBao, sandbox capability, and single/multi-lab posture. Never returns secret values. |

## Signed report format

`sign_report` uses the shared facade envelope domain
`kubona:crypto-audit-report:v1` over the exact canonical JSON bytes written to
the report file (`sort_keys=True`, compact separators, trailing newline). The
API verifies the dual signature over `report_canonical` using the supplied
`signer.ed25519_pubkey_hex` and `signer.mldsa65_pubkey_hex`; a tampered body or
canonical text is refused before any state change. Offline verification is
available through the MCP `verify_report` tool.

## Fixture corpus metrics

`platform/contracts/crypto-audit-fixtures.json` pins one or more synthetic
cases per deterministic rule plus a clean loopback case. `evaluate_fixture_corpus()`
(and `--metrics`) reports cases, expected/detected findings, false positives,
precision/recall/F1, and per-case missed/extra rules; CI tests assert recall =
precision = 1.0 and zero false positives. Fixtures are small public strings,
never live secrets.

## Known limits

- Rule coverage is intentionally small and deterministic; unknown patterns are
  not invented and absence of findings is not proof of safety.
- No automatic edits, commits, or codemod execution are performed.
- Deterministic report bytes are unaffected by the optional local-LLM
explainer; LLM text is advisory enrichment returned only by `explain_finding`
and never enters the signed report.
