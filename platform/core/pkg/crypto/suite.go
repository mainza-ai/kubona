// Package crypto is the single Go cryptographic boundary (CRYPTO_POLICY.md).
//
// Application code calls this facade instead of importing primitive packages
// directly. Every new envelope/signature carries explicit version, algorithm
// identifiers, and kid metadata; old formats stay readable through explicit
// legacy helpers in their owning packages.
package crypto

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	SuiteHybridV1 = "hybrid-x25519-mlkem768/hkdf-sha384/aes-256-gcm"
	KEMHybrid     = "X25519+ML-KEM-768"
	KDFHKDF384    = "HKDF-SHA384"
	AEADAES256GCM = "AES-256-GCM"
	AlgEd25519    = "Ed25519"
	AlgMLDSA65    = "ML-DSA-65"
	AlgSLHDSA128s = "SLH-DSA-SHA2-128s"
	AlgHMACSHA256 = "HMAC-SHA256"
)

// RandomBytes fills n bytes from the OS CSPRNG; any failure panics rather than
// returning predictable material (callers wrap in fail-closed boot paths).
func RandomBytes(n int) []byte {
	if n < 0 {
		panic("crypto: negative random length")
	}
	out := make([]byte, n)
	if _, err := randRead(out); err != nil {
		panic("crypto: CSPRNG unavailable: " + err.Error())
	}
	return out
}

// HashSHA256 returns the SHA-256 digest of b (legacy-compatible).
func HashSHA256(b []byte) [32]byte { return sha256.Sum256(b) }

// HashSHA384Domain computes a domain-separated SHA-384 digest.
func HashSHA384Domain(domain string, parts ...[]byte) [48]byte {
	h := sha512.New384()
	h.Write([]byte(domain))
	h.Write([]byte{0})
	for _, p := range parts {
		h.Write(p)
	}
	var out [48]byte
	copy(out[:], h.Sum(nil))
	return out
}

// CanonicalJSON marshals v with stable sorted-key compact JSON (Go's
// encoding/json sorts map keys and omits insignificant whitespace; structs
// keep declared field order). Numbers should be finite integers/strings.
func CanonicalJSON(v any) ([]byte, error) { return json.Marshal(v) }

// B64 encodes raw bytes using standard base64 (envelope fields).
func B64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// B64Decode decodes standard base64 with a uniform error.
func B64Decode(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid base64")
	}
	return b, nil
}

// HexEncode / HexDecode are the canonical hex helpers used by envelopes.
func HexEncode(b []byte) string { return hex.EncodeToString(b) }

func HexDecode(s string) ([]byte, error) {
	b, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid hex")
	}
	return b, nil
}
