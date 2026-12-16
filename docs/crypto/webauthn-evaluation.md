# WebAuthn / passkey custody evaluation

**Status:** evaluated 2026-12-16; not adopted as a dependency in this pass.

## Current custody posture

- Browser custody uses non-extractable WebCrypto Ed25519 keys and adds
  ML-DSA-65 custody where the browser exposes WebCrypto ML-DSA-65 (feature-
  detected; otherwise the Ed25519-compatible record is retained and reported),
  with sealed recovery envelopes v2 (`PBKDF2-SHA256` + AES-GCM) and v1
  backward compatibility. Signing is an explicit `crypto.subtle.sign` call;
  production refuses an in-memory key fallback.
- Session login uses Ed25519 challenge signing over an httpOnly cookie, and
  privileged admin actions can carry dual signatures.

## Evaluation

- A WebAuthn/passkey ceremony would add user-verification/attestation (e.g.
  platform authenticator, Touch ID) and optional hardware-bound credentials.
  It is an authentication/UX layer, **not** a replacement for the Ed25519 +
  ML-DSA-65 signing materials: Kubona needs deterministic signatures over
  canonical payloads and recoverable encrypted keys, while WebAuthn produces
  origin-bound assertions over a verifier challenge.
- Adopting passkeys safely requires server-side challenge storage/replay
  protection, RP ID/origin checks, credential-ID lookup and revocation, an
  attestation policy decision, and fallback/recovery UX for lost
  authenticators. Shipping a partial wrapper without those would create a
  false security claim.
- The current non-extractable WebCrypto custody already removes exportable
  private key bytes from JS; passkeys would primarily strengthen
  user-presence gating for admin operations.

## Decision

- Keep Ed25519 challenge login + non-extractable custody + dual signatures as
  the production rail.
- Treat passkey/WebAuthn user-verification as an optional future enhancement,
  gated on: vetted server challenge library, explicit origin/RP ID config,
  credential lifecycle/recovery design, and browser/Playwright coverage.
- Do not claim passkey support until those pieces are implemented and tested.
