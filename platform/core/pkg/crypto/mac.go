package crypto

import (
	"crypto/hmac"
	"crypto/sha256"
	"hash"
)

// NewHMACSHA256 returns an HMAC-SHA256 hasher for key.
func NewHMACSHA256(key []byte) hash.Hash { return hmac.New(sha256.New, key) }

// HMACSHA256 returns the HMAC-SHA256 tag over msg under key.
func HMACSHA256(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(msg)
	return mac.Sum(nil)
}

// HMACSHA256Hex returns the lowercase hex HMAC-SHA256 tag over msg.
func HMACSHA256Hex(key, msg []byte) string {
	return HexEncode(HMACSHA256(key, msg))
}

// HMACEqual compares two MACs in constant time.
func HMACEqual(a, b []byte) bool { return hmac.Equal(a, b) }
