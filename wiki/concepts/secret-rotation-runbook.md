---
type: concept
name: Secret Rotation Runbook
date: 2026-10-11
updated: 2026-12-16
tags: [security, secrets, operations, rotation, pqc, keyring]
sources: [source-gap-analysis-plan]
status: adopted
---

# Secret Rotation Runbook

Procedure only — **no secret values live on this page, in the wiki, or in
the repo, ever.** Each entry: where the secret is configured, what breaks
if it leaks, how to rotate, how to verify. Rotate in the order listed
(spend authority first). Current implementation posture (2026-12-16):
keyring `kid`-based active/verify-only/revoked rotation, sealed `enc:v2` files
(0600, atomic, AAD), optional OpenBao KV-v2 refs, and fail-closed production
requirements. See `docs/crypto/CRYPTO_POLICY.md`, `docs/crypto/PQC_GUIDE.md`,
and [[post-quantum-cryptography-guide]].

## Principles

- Secrets are operator config (environment) or sealed keyring/OpenBao refs,
  never code. The tree has contained hardcoded secrets before (lease HMAC, PG
  password); tests pin their absence (`TestVaultLeaseRequiresKey`,
  `DefaultPostgresStoreConfig` with empty default).
- Every gate fails closed on missing/bad config (503/403/refusal), never open.
- **Rotation = introduce new `kid` → mark active → verify new writes → keep old
  `verify-only` through retention → revoke old key.** Never reuse a value or
  `kid` across purposes/secrets; no ephemeral production key fallback.
- Private keys live 0600 in 0700 dirs, sealed at rest (`enc:v2`/KMS/OpenBao);
  no key material in logs, errors, URLs, crash dumps, or telemetry.
- `.env` is gitignored and pre-commit-guarded alongside `dev-docs/`/`.obsidian/`,
  but hooks live in `.git/hooks/` (unversioned, lost on re-clone). Keep `.env`
  out of backups, screenshots, and dotfile repos.

## Inventory

| Secret | Configured | Blast radius if leaked | Rotate | Verify |
|---|---|---|---|---|
| Keyring signing keys (reviewer/result/operator OAuth/HMAC) | `KUBONA_KEYRING_PATH` (versioned JSON, sealed `enc:v2` private files; file/OpenBao/env refs; `kubonad keyring init/register/rotate/revoke/add-ed25519/add-mldsa65/add-hmac`) | Forges spend mandates, job receipts, ledger commit signatures, OAuth JWTs, lease/import HMACs | Add new `kid` (sealed, 0600, public-key cross-check), mark active, keep old `verify-only` through retention, then revoke. Go/Python resolve live on every signature/verification. | Corrupt/missing/mismatched/revoked active key → fail closed; old-key records verify only while `verify-only`; `/api/mandates/sign` old-key-era mandates fail after revoke |
| Legacy reviewer key env | `KUBONA_REVIEWER_PRIVKEY_HEX` (transitional only; production refuses env signing keys unless `KUBONA_ALLOW_ENV_SIGNING_KEYS=1`) | Mints spend mandates via `/api/mandates/sign` (also needs admin envelope + bearer) | Import into keyring (`--from-env VAR` rotation) or generate new key; move to sealed keyring record | Old env unset; keyring active `kid` signs/verifies; mismatch/plaintext production fails preflight |
| OAuth JWT keys | Keyring `purpose=oauth` (`add-ed25519` legacy EdDSA / `add-mldsa65` RFC 9964 ML-DSA-65); without keyring: sealed `signing-key.pem` + sealed `enc:v2` `oauth-mldsa-key.json` (0600, production requires `KUBONA_SECRET_KEY`); `KUBONA_OAUTH_JWT_ALG=ML-DSA-65` opts new tokens | Impersonates operators/agents with self-contained tokens; old EdDSA tokens may be forgeable post-CRQC | Rotate via keyring `purpose=oauth` with `--rotate-old` (keep old verify-only for token TTL/rollout), revoke terminal; dual-verify accepts legacy EdDSA and ML-DSA-65 | New tokens carry new `kid`/alg; old kid accepted only while verify-only; unknown/revoked/alg-confused/tampered tokens refuse; RFC 9964 Appendix A.1 vector green |
| Opaque agent tokens / principals | `kubonad agent-principal create/list/get/suspend/resume/revoke --store PATH`, `agent-token issue/verify/revoke/list --store PATH`; `KUBONA_AGENT_REQUIRE_PRINCIPAL=1` refuses unlinked tokens | Agent impersonation/spend/read within scopes | Revoke terminal token/principal; issue replacement with least scopes; link token to owner-bound principal; per-principal rate/UTC-day budgets + `agent_token_used` ledger/JSONL audit | Revoked/suspended/expired/out-of-scope token refuses; linked principal status checked live; audit row records principal/token/decision |
| Operator API token | `KUBONA_API_TOKEN` (daemon env) + machine/CI `Authorization` header | Bearer-gated routes for non-session callers (`/api/mandates/sign`, grants, tenant mutations, metasearch, etc.) | Set new value both sides; restart daemon. **Production refuses static `KUBONA_API_TOKEN` unless `KUBONA_ALLOW_STATIC_API_TOKEN=1` explicit break-glass** — prefer session cookie or opaque `kbt_` tokens. | Sign without cookie/header → 401; wrong bearer → 401; production unset/refused without break-glass |
| Lease/import HMAC keys | Keyring `purpose=lease`/`import` (`add-hmac`, sealed `enc:v2` with AAD `keyring:<kid>`); legacy `KUBONA_LEASE_HMAC_KEY` (min 32 chars) transitional only | Forges vault lease receipts / session-import manifests | Add new `kid`, verify-only window, revoke old; rotate via keyring | Missing/short key refuses; HMAC verified on lease/import; key never enters logs/payloads |
| PQC recipient / backup keys | Hybrid X25519+ML-KEM-768 recipient keypair: public recipients JSON in state volume (public material only), sealed private key off-host 0600 (`~/.kubona/backup-hybrid-1.key.json`, `kubonad envelope keygen`, `KUBONA_BACKUP_HYBRID_RECIPIENTS`/`KUBONA_BACKUP_ENVELOPE_KEY`); legacy `age` identity off-host 0600 | Decrypts backups/artifacts/exports sealed to that recipient | Generate new recipient (`envelope keygen --kid`), update public recipients JSON/inline env, keep old private key offline for legacy decrypt/rewrap, rotate/revoke after retention | `backup-status --verify-decrypt --envelope-key-file ...`; `backup-restore-check.sh` decrypts `.kbenv` and restores chain-clean; wrong key/tamper/AAD mismatch refuses |
| Archival SLH-DSA + ML-DSA keys | `KUBONA_ARCHIVAL_MLDSA_KEY` / `KUBONA_ARCHIVAL_SLHDSA_KEY` (0600 PEM paths; both required together, one alone fails closed); CLI `--mldsa-key`/`--slhdsa-key`; `KUBONA_ARCHIVAL_KID` | Forges archival/release/checkpoint co-signatures | Generate/rotate both keys via OpenSSL 3.5+; update sealed refs; re-sign new archives/checkpoints; keep old public keys for offline verification | `kubonad archive-verify --dir ... --mldsa-pub ... --slhdsa-pub ...`; `transparency --anchor-check ... --slhdsa-pub ...`; partial config returns 500/fail-closed |
| OpenBao AppRole | `KUBONA_OPENBAO_*` (`BAO_ADDR`, `BAO_ROLE_ID`, `BAO_SECRET_ID`; `BAO_TOKEN` dev override only); production `--profile openbao` PebbleDB + loopback/TLS | Provider credentials/leases via `SecretStore`/broker | Rotate `secret_id` on schedule; old id fails closed at login; rotate root/unseal material offline | Wrong/missing creds fail closed (no silent env fallback for brokered lease paths); atomic single-use consume; QPU provider leases verified/revoked |
| Cloud LLM API keys | `.env` `NVIDIA_API_KEY`, `OPENCODE_API_KEY`, `OPENAI_API_KEY`, `ANTHROPIC_API_KEY` (never committed); provider keys sealed `enc:v2` with AAD (`KUBONA_SECRET_KEY`) | LLM spend on operator's account | Regenerate at provider; update sealed store/env; restart daemon | Funded-model completion succeeds; 402 surfaces honestly; sealed `enc:v1` rows remain readable/migrate on write |
| Cloud-LLM dollar cap | `KUBONA_LLM_BUDGET_USD` (optional) | Uncapped tribunal/chat cloud spend | Set dollars; restart daemon | Over-cap entries 429; spend visible in `llm_spend_estimated` ledger events (heuristic rates) |
| Console token | `NEXT_PUBLIC_KUBONA_CONSOLE_TOKEN` | Client-visible: NOT a secret — dev convenience only; production build refuses it (unless explicit dev override); browser operators use Ed25519 challenge `kubona_session` (`httpOnly`) | Leave unset in production; use session login or opaque tokens | Production build fail-closed warning; session cookie auth works without token |
| Postgres DSN | `KUBONA_PG_DSN` (consumer env) | Full memory-store read/write | Rotate in Postgres; update env; restart consumers | Empty default refuses connection (no silent fallback) |
| Tenant admin keys & operator sessions | Per-tenant `admin_pubkey_hex` via `/api/tenants/admin-key` (current-admin-signed rotation); browser `kubona_session` `httpOnly` cookie (`KUBONA_SESSION_TTL`, default 12h) | Authorizes spend/ceiling/autonomy per tenant and mints cookies via `/api/auth/login` | Current admin signs rotation to new pubkey (`SetAdminKey`, invalidates old-key admin actions by fingerprint) or `/api/auth/revoke`; browser recovery v2 restores Ed25519+ML-DSA-65 keys | Old-key signed admin envelope → 403; existing session cookie authenticated until logout/expiry/revoke (Q-56); browser login dual-signs where ML-DSA-65 WebCrypto is available |
| Git credential helper | `~/.git-credentials` (see [[risks]]) | Repo push as operator | Revoke stale grant; drop `store` helper | Helper absent from gitconfig |

## Notes

- The console's `NEXT_PUBLIC_*` values ship to browsers. Treat every one as
  public by construction; the server's bearer gate and production build checks
  document this (`pkg/api/edge_auth.go`, `platform/console/src/lib/api.ts`).
- Lease HMAC signatures are verified by the current vault/lease paths and the
  keyring resolves active/verify-only keys; rotation of the HMAC key is still
  distinct from access revocation (use lease revoke/tombstones for revocation).
- Tenant admin rotation is first-write bootstrap then signed rotation; a tenant
  with no admin key cannot sign (403), by design.
- Keyring rotation/revocation is audited; a compromised key incident includes
  revoking sessions/tokens/grants, rotating affected provider credentials, and
  re-signing/rewrapping affected artifacts per `CRYPTO_POLICY.md` §6.
