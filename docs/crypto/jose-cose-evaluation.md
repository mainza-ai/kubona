# ML-DSA JOSE/COSE evaluation and decision

**Status:** implemented 2026-12-16; **legacy EdDSA JWT uses vetted PyJWT JOSE + keyring kid/rotation; RFC 9964 ML-DSA-65 JOSE is implemented via vetted `jwskate 0.14.0` (MIT) with dual-verify rollout, AKP/JWK interop vectors, keyring `add-mldsa65`, and alg-confusion/tamper tests.** Composite ML-DSA JOSE/COSE remains deferred (not an RFC; no standardized vetted library) and no COSE consumer exists yet.

## Current state

- Agent credentials use opaque, random `kbt_` tokens with server-side SHA-256
  hash lookup, TTL, explicit scopes, and immediate revocation. Both Go
  (`pkg/agents/tokens.go` + Go API) and Python (`kubona/security/opaque_tokens.py`
  + MCP gateway) read the same hashed store.
- The self-contained OAuth2-style JWT (`platform/kubona/security/oauth.py`)
  delegates JOSE compact serialization and signature verification to two
  vetted released libraries (no custom JWT/JOSE crypto):
  - **PyJWT 2.15.1** for legacy EdDSA/RFC 8037 tokens (`PyJWT[crypto]`), with
    kid propagation, legacy kid-less token readability, strict expiry/60s nbf
    skew, and alg-confusion/tamper tests (`platform/tests/test_oauth_jose.py`).
  - **jwskate 0.14.0 (MIT)** for RFC 9964 AKP/ML-DSA-65 tokens
    (`KUBONA_OAUTH_JWT_ALG=ML-DSA-65`, default remains EdDSA for rollout).
    AKP JWKs use the 32-byte seed `priv` and raw `pub`; the `kid` is the RFC
    9964 AKP JWK thumbprint for auto-generated keys or the keyring record id
    for operator-managed keys. Official RFC 9964 Appendix A.1 ML-DSA-65
    vector + thumbprint are pinned in
    `platform/contracts/rfc9964-mldsa65-vector.json` and
    `platform/tests/test_oauth_mldsa.py`.
- `KUBONA_KEYRING_PATH` purpose `oauth` supplies active/verify-only/revoked
  keys for both `Ed25519` and `ML-DSA-65` (`kubonad keyring add-mldsa65`),
  with public-key cross-checks and fail-closed corrupt/missing/mismatched
  records. Without a keyring, the legacy sealed `signing-key.pem` supplies
  EdDSA verification and a sealed `enc:v2` `oauth-mldsa-key.json` (0600,
  atomic) supplies ML-DSA-65; production refuses plaintext ML-DSA keys.
- Dual-verify rollout accepts both algorithm families during the transition
  while verifying only the pinned key family selected by the token's `alg`
  (unknown/revoked `kid`, cross-alg relabeling, tampering, invalid claims all
  fail closed).

## RFC 9964 / composite evaluation

- **RFC 9964 (ML-DSA for JOSE/COSE)** defines `alg` identifiers for ML-DSA
  signatures (`ML-DSA-65` etc.). Adopting it requires a vetted JOSE/COSE
  implementation that supports the algorithm, key import/export, and strict
  `alg`/`kid` pinning.
- **Composite ML-DSA JOSE draft** (`draft-ietf-jose-pq-composite-sigs-07`)
  is not yet an RFC and has no stable vetted dependency in the pinned
  dependency sets (`platform/uv.lock`, Go modules). Writing a custom
  composite JWE/JWS encoder is rejected by `docs/crypto/CRYPTO_POLICY.md`
  ("never custom crypto").
- Kubona's existing dual-signature envelopes (`pkg/crypto.SignDual` /
  `kubona.crypto.sign_dual`) are application envelopes, not JOSE/COSE
  composite signatures and must not be labeled as composite ML-DSA.

## Library selection

- `PyJWT 2.15.1`: vetted, widely deployed JOSE/JWT library; EdDSA/RFC 8037 is
  released, but ML-DSA/AKP PRs (`jpyjwt#1283`/`#1256`) are unreleased, so it
  is kept for the legacy EdDSA half only.
- `joserfc 1.8.0`: released, but ML-DSA/AKP PR `authlib/joserfc#129` is open;
  not used for ML-DSA.
- `jwcrypto 1.6.4`: released with RFC 9964 ML-DSA support, but its
  LGPL-3.0-or-later license conflicts with Kubona's permissive core policy.
- **`jwskate 0.14.0` (MIT)** selected: released 2026-12-11 with RFC 9964
  AKP/ML-DSA-44/65/87, RFC 9864 fully-specified algorithms, JWK thumbprints,
  and strict alg-parameter pinning; MIT license is compatible with the core.
  Its ML-DSA-65 implementation is pinned by the official RFC 9964 Appendix A
  vector in our tests.

## Decision

1. Keep **opaque server-side tokens as the primary production agent
   credential rail**; they are symmetric/hash-lookup, PQ-safe against Shor,
   revocable, and need no JOSE algorithm agility.
2. Keep legacy **EdDSA** JWT verification/issuance behind the vetted PyJWT
   adapter + keyring `purpose=oauth` kid/rotation for backward compatibility.
3. **RFC 9964 ML-DSA-65 JWT is implemented and available behind
   `KUBONA_OAUTH_JWT_ALG=ML-DSA-65`** (dual-verify rollout):
   - vetted released library in the pinned dependency set (`jwskate 0.14.0`)
     supports ML-DSA-65 with official RFC 9964 interop vector + AKP thumbprint;
   - keyring provides `kid` rotation/revocation for both Ed25519 and ML-DSA-65
     and the verifier pins `alg`/`kid`/`typ`/`iss`/`aud` with no token-driven
     algorithm negotiation;
   - dual-verify tests cover legacy EdDSA (kid + kid-less) and ML-DSA-65,
     unknown/revoked kid, cross-alg relabeling, tampering, claims and
     seal/key-file fail-closed paths.
4. **Composite ML-DSA JOSE/COSE (`draft-ietf-jose-pq-composite-sigs-07`)
   remains deferred:** it is not an RFC and no vetted released library
   supports it; writing a custom composite encoder is rejected by policy.
   Kubona's existing dual-signature envelopes are not JOSE/COSE composite
   signatures and are not labeled as such. COSE has no Kubona consumer;
   monitor standards and library support.
5. New external self-contained tokens should prefer ML-DSA-65 (or opaque
   tokens); EdDSA tokens are legacy-read only during the rollout window.

## References

- RFC 9964 (ML-DSA in JOSE/COSE, May 2026), Appendix A.1 ML-DSA-65 vector.
- `draft-ietf-jose-pq-composite-sigs-07` (Nov 2026, non-RFC).
- `platform/kubona/security/oauth.py`, `platform/kubona/crypto/keyring.py`,
  `platform/tests/test_oauth_mldsa.py`, `platform/tests/test_oauth_jose.py`,
  `platform/contracts/rfc9964-mldsa65-vector.json`,
  `platform/kubona/security/opaque_tokens.py`,
  `platform/core/pkg/agents/tokens.go`, `docs/crypto/CRYPTO_POLICY.md`.
