package crypto

import (
	"crypto/sha256"
	"hash"
)

// SHA256Size is the digest size in bytes (facade for crypto/sha256.Size).
const SHA256Size = sha256.Size

// NewSHA256 returns a streaming SHA-256 hasher.
func NewSHA256() hash.Hash { return sha256.New() }

// SHA256Hex returns the lowercase hex SHA-256 digest of data.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return HexEncode(sum[:])
}
