# ML-DSA JOSE/COSE evaluation and decision

**Status:** evaluated 2026-12-16; migration **not started** (criteria below).

## Current state

- Agent credentials use opaque, random `kbt_` tokens with server-side SHA-256
  hash lookup, TTL, explicit scopes, and immediate revocation. Both Go
  (`pkg/agents/tokens.go` + Go API) and Python (`kubona/security/opaque_tokens.py`
  + MCP gateway) read the same hashed store.
- The remaining self-contained OAuth2-style JWT is an internal, hand-rolled
  EdDSA token (`platform/kubona/security/oauth.py`): header `alg=EdDSA`,
  payload issuer/aud/role/scopes/tenant/iat/nbf/exp, max TTL 900s. Its signing
  PEM is sealed `enc:v2` with atomic `0600` writes, but it has no `kid`
  rotation/JWKS distribution and no ML-DSA algorithm.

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

## Decision

1. Keep **opaque server-side tokens as the production agent credential rail**;
   they are symmetric/hash-lookup, PQ-safe against Shor, revocable, and need
   no JOSE algorithm agility.
2. Keep the internal EdDSA JWT only for the local gateway adapter during the
   transition, with its sealed key and short TTL.
3. Migrate to ML-DSA JOSE/COSE only when all of the following hold:
   - a vetted library in the pinned dependency set supports **RFC 9964
     ML-DSA-65** and (when standardized) composite ML-DSA with interop
     vectors;
   - the keyring provides `kid` rotation/revocation and the verifier pins
     `alg`/`kid`/`typ`/`iss`/`aud` with no `alg` negotiation from the token;
   - dual-verify rollout (legacy EdDSA + ML-DSA) and explicit old-token
     legacy-read tests are in place.
4. Add interop vectors + negative alg-confusion/tamper tests before any
   external token is accepted.

## References

- RFC 9964 (ML-DSA in JOSE/COSE, May 2026).
- `draft-ietf-jose-pq-composite-sigs-07` (Nov 2026, non-RFC).
- `platform/kubona/security/oauth.py`, `platform/kubona/security/opaque_tokens.py`,
  `platform/core/pkg/agents/tokens.go`, `docs/crypto/CRYPTO_POLICY.md`.
