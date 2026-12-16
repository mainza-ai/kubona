package crypto

import "crypto/mlkem"

// Legacy ML-KEM-768 wrappers preserve the v0 HybridSpendMandate format while
// keeping mandates code off direct crypto/mlkem imports. New envelopes use
// RecipientKey/SealEnvelope (X25519+ML-KEM-768 hybrid).
type MLKEM768EncapsulationKey = mlkem.EncapsulationKey768
type MLKEM768DecapsulationKey = mlkem.DecapsulationKey768

func GenerateMLKEM768Key() (*mlkem.DecapsulationKey768, error) {
	return mlkem.GenerateKey768()
}

func NewMLKEM768EncapsulationKey(keyBytes []byte) (*mlkem.EncapsulationKey768, error) {
	return mlkem.NewEncapsulationKey768(keyBytes)
}

func NewMLKEM768DecapsulationKey(seed []byte) (*mlkem.DecapsulationKey768, error) {
	return mlkem.NewDecapsulationKey768(seed)
}
