package crypto

import "crypto/ed25519"

// Type aliases/constants let application packages work with Ed25519 keys
// through the facade without importing crypto/ed25519 directly.
type Ed25519PrivateKey = ed25519.PrivateKey
type Ed25519PublicKey = ed25519.PublicKey

const (
	Ed25519SeedSize       = ed25519.SeedSize
	Ed25519PublicKeySize  = ed25519.PublicKeySize
	Ed25519PrivateKeySize = ed25519.PrivateKeySize
	Ed25519SignatureSize  = ed25519.SignatureSize
)
