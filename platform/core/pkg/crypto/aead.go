package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	crand "crypto/rand"
	"fmt"
)

// randRead is an indirection for deterministic tests without exposing a
// settable global in production paths (tests use their own envelopes).
var randRead = crand.Read

// randReader is the OS CSPRNG reader for key generation.
var randReader = crand.Reader

// SealAEAD encrypts plaintext with AES-256-GCM using a fresh 96-bit nonce.
// It returns (nonce, ciphertextWithTag). AAD is mandatory by callers; pass nil
// only for legacy-compatible field sealing with an explicit domain.
func SealAEAD(key, plaintext, aad []byte) (nonce, ciphertext []byte, err error) {
	if len(key) != 32 {
		return nil, nil, fmt.Errorf("crypto: AES-256-GCM requires a 32-byte key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce = RandomBytes(gcm.NonceSize())
	ciphertext = gcm.Seal(nil, nonce, plaintext, aad)
	return nonce, ciphertext, nil
}

// OpenAEAD decrypts AES-256-GCM ciphertext; tamper/AAD mismatch fails closed.
func OpenAEAD(key, nonce, ciphertext, aad []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("crypto: AES-256-GCM requires a 32-byte key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("crypto: invalid nonce length")
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, fmt.Errorf("crypto: AEAD authentication failed")
	}
	return plain, nil
}

// SealAEADWithNonce encrypts with a caller-supplied nonce. Callers MUST use
// unique nonces per key (stream envelopes use a random prefix + counter).
func SealAEADWithNonce(key, nonce, plaintext, aad []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("crypto: AES-256-GCM requires a 32-byte key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("crypto: invalid nonce length")
	}
	return gcm.Seal(nil, nonce, plaintext, aad), nil
}
