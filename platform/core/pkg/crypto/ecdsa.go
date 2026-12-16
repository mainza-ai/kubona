package crypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
)

// ECDSAPrivateKey aliases ecdsa.PrivateKey for TLS/test certificate callers
// without direct crypto/ecdsa imports.
type ECDSAPrivateKey = ecdsa.PrivateKey

// GenerateECDSAP256Key creates a P-256 keypair with the OS CSPRNG (used by
// TLS listener/test certificate fixtures; classical certs are current policy).
func GenerateECDSAP256Key() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}
