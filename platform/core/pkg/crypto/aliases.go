package crypto

import (
	"crypto/ed25519"
	"fmt"
)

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

// Ed25519PrivateKeyFromSeed builds a private key from a 32-byte seed so
// application packages never import crypto/ed25519 directly.
func Ed25519PrivateKeyFromSeed(seed []byte) (ed25519.PrivateKey, error) {
	if len(seed) != Ed25519SeedSize {
		return nil, fmt.Errorf("crypto: Ed25519 seed must be %d bytes, got %d", Ed25519SeedSize, len(seed))
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// Ed25519PrivateKeyFromBytes accepts a 32-byte seed or a 64-byte private key.
func Ed25519PrivateKeyFromBytes(raw []byte) (ed25519.PrivateKey, error) {
	switch len(raw) {
	case Ed25519SeedSize:
		return Ed25519PrivateKeyFromSeed(raw)
	case Ed25519PrivateKeySize:
		return ed25519.PrivateKey(append([]byte(nil), raw...)), nil
	default:
		return nil, fmt.Errorf("crypto: Ed25519 private key must be %d-byte seed or %d-byte key, got %d", Ed25519SeedSize, Ed25519PrivateKeySize, len(raw))
	}
}

// Ed25519PublicKeyFromPrivate derives the public half of a private key.
func Ed25519PublicKeyFromPrivate(priv ed25519.PrivateKey) (ed25519.PublicKey, error) {
	if len(priv) != Ed25519PrivateKeySize {
		return nil, fmt.Errorf("crypto: Ed25519 private key required")
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || len(pub) != Ed25519PublicKeySize {
		return nil, fmt.Errorf("crypto: Ed25519 public key derivation failed")
	}
	return pub, nil
}

// NewEd25519PrivateKeyFromSeed mirrors crypto/ed25519.NewKeyFromSeed panic
// semantics for legacy call sites while keeping application code on the facade.
func NewEd25519PrivateKeyFromSeed(seed []byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(seed)
}

// Ed25519Sign signs msg with Ed25519 using stdlib panic-on-bad-key semantics
// for call sites that previously used crypto/ed25519.Sign directly.
func Ed25519Sign(priv ed25519.PrivateKey, msg []byte) []byte {
	return ed25519.Sign(priv, msg)
}

// Ed25519Verify reports whether sig is a valid Ed25519 signature over msg.
func Ed25519Verify(pub ed25519.PublicKey, msg, sig []byte) bool {
	return ed25519.Verify(pub, msg, sig)
}
