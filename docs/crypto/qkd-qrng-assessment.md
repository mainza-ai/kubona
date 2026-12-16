# QKD / QRNG assessment and decision

**Status:** assessed 2026-12-16; no hardware integration planned.

## Assessment

- Kubona's security requirements are classical-computable: hybrid key
  establishment (X25519 + ML-KEM-768), dual/hybrid signatures (Ed25519 +
  ML-DSA-65, SLH-DSA archival co-signs), symmetric AEAD/MAC/HKDF, and
  CSPRNG-sourced keys/nonces. These are addressed by standardized PQC and
  existing CSPRNGs, not quantum key distribution.
- **QKD** requires point-to-point quantum links/trusted relays, is not a
  drop-in replacement for TLS 0-RTT/mobile/browser connectivity, and cannot
  authenticate classical endpoints by itself. It would not replace any Kubona
  protocol and adds hardware/ops failure modes (detector side channels,
  authentication key management).
- **QRNG** produces randomness only; `docs/crypto/CRYPTO_POLICY.md` already
  mandates OS CSPRNGs (`crypto/rand`, `secrets`/`os.urandom`, WebCrypto
  `crypto.getRandomValues`) and forbids `math/rand`/`random` for security.
  A QRNG would be an optional entropy *source*, never a substitute for
  CSPRNG conditioning or a quantum-safety argument.

## Decision

- Do **not** add QKD or QRNG as required dependencies; platform security does
  not depend on either.
- If a future hardware partner supplies a QKD/QRNG appliance, evaluate it only
  as an opt-in external integration (never in the default local-private
  profile), requiring vendor security review, CSPRNG-mixing design, and
  explicit operator documentation.
