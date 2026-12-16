package crypto

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/mlkem"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
)

// RecipientKey is a hybrid recipient identity: X25519 + ML-KEM-768.
type RecipientKey struct {
	Kid    string
	X25519 *ecdh.PrivateKey
	MLKEM  *mlkem.DecapsulationKey768
}

// RecipientPublic is the public half serialized in key-registry/envelope form.
type RecipientPublic struct {
	Kid         string `json:"kid"`
	Alg         string `json:"alg"`
	X25519      string `json:"x25519_pk"`   // base64 raw 32 bytes
	MLKEM768    string `json:"mlkem768_pk"` // base64 raw 1184 bytes
	Fingerprint string `json:"fingerprint"`
}

// GenerateRecipientKey creates a fresh hybrid recipient keypair.
func GenerateRecipientKey(kid string) (*RecipientKey, error) {
	x, err := ecdh.X25519().GenerateKey(randReader)
	if err != nil {
		return nil, err
	}
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		return nil, err
	}
	if kid == "" {
		kid = "kid-" + HexEncode(RandomBytes(8))
	}
	return &RecipientKey{Kid: kid, X25519: x, MLKEM: dk}, nil
}

// Public returns the serializable public record.
func (r *RecipientKey) Public() RecipientPublic {
	x := r.X25519.PublicKey().Bytes()
	ml := r.MLKEM.EncapsulationKey().Bytes()
	fp := HashSHA256(append(append([]byte{}, x...), ml...))
	return RecipientPublic{
		Kid: r.Kid, Alg: KEMHybrid,
		X25519: B64(x), MLKEM768: B64(ml), Fingerprint: HexEncode(fp[:]),
	}
}

// MarshalSeeds returns raw private seeds for sealed key storage (X25519 32B,
// ML-KEM 64B) — callers must seal these, never write plainly in production.
func (r *RecipientKey) MarshalSeeds() (xSeed, mlkemSeed []byte) {
	return r.X25519.Bytes(), r.MLKEM.Bytes()
}

// ParseRecipientKey reconstructs a recipient key from its two raw seeds.
func ParseRecipientKey(kid string, xSeed, mlkemSeed []byte) (*RecipientKey, error) {
	x, err := ecdh.X25519().NewPrivateKey(xSeed)
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid X25519 seed")
	}
	dk, err := mlkem.NewDecapsulationKey768(mlkemSeed)
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid ML-KEM-768 seed")
	}
	return &RecipientKey{Kid: kid, X25519: x, MLKEM: dk}, nil
}

// ParseRecipientPublic validates a public registry record.
func ParseRecipientPublic(p RecipientPublic) (*ecdh.PublicKey, *mlkem.EncapsulationKey768, error) {
	xb, err := B64Decode(p.X25519)
	if err != nil || len(xb) != 32 {
		return nil, nil, fmt.Errorf("crypto: invalid X25519 public key")
	}
	xpk, err := ecdh.X25519().NewPublicKey(xb)
	if err != nil {
		return nil, nil, err
	}
	mb, err := B64Decode(p.MLKEM768)
	if err != nil {
		return nil, nil, fmt.Errorf("crypto: invalid ML-KEM-768 public key")
	}
	mpk, err := mlkem.NewEncapsulationKey768(mb)
	if err != nil {
		return nil, nil, err
	}
	return xpk, mpk, nil
}

// HybridKEMCombine derives a 32-byte key from both shared secrets with
// HKDF-SHA384 and transcript/context binding.
func HybridKEMCombine(mlkemSS, x25519SS []byte, salt []byte, info string) ([]byte, error) {
	if len(mlkemSS) != mlkem.SharedKeySize || len(x25519SS) != 32 {
		return nil, fmt.Errorf("crypto: invalid hybrid shared secret length")
	}
	secret := append(append([]byte{}, mlkemSS...), x25519SS...)
	return hkdf.Key(sha512.New384, secret, salt, info, 32)
}

// HybridKEMInfo builds the deterministic transcript-bound HKDF info string
// shared by Go and Python implementations.
func HybridKEMInfo(envelopeID string, recipientKid string, ephemeralX, recipientX, recipientMLKEM, ciphertext []byte) string {
	fp := HashSHA256(recipientMLKEM)
	eph := HashSHA256(ephemeralX)
	rx := HashSHA256(recipientX)
	ctHash := HashSHA256(ciphertext)
	return "kubona-envelope-v1|" + envelopeID + "|" + recipientKid + "|" +
		hex.EncodeToString(eph[:]) + "|" +
		hex.EncodeToString(rx[:]) + "|" +
		hex.EncodeToString(fp[:]) + "|" + hex.EncodeToString(ctHash[:])
}

// HybridKEMInfoStream is the transcript-bound HKDF info for chunked stream
// envelopes v2 (header can be authenticated without a whole-ciphertext hash).
func HybridKEMInfoStream(envelopeID, recipientKid string, ephemeralX, recipientX, recipientMLKEM []byte) string {
	fp := HashSHA256(recipientMLKEM)
	eph := HashSHA256(ephemeralX)
	rx := HashSHA256(recipientX)
	return "kubona-envelope-stream-v2|" + envelopeID + "|" + recipientKid + "|" +
		hex.EncodeToString(eph[:]) + "|" + hex.EncodeToString(rx[:]) + "|" + hex.EncodeToString(fp[:])
}

// DeriveX25519SeedFromMLKEM768Seed deterministically derives the companion
// X25519 seed for a legacy ML-KEM-only recipient key on migration to the
// hybrid X25519+ML-KEM-768 recipient format. Domain-separated HKDF-SHA384;
// the ML-KEM key itself is unchanged so legacy v0 envelopes still decrypt.
func DeriveX25519SeedFromMLKEM768Seed(mlkemSeed []byte) ([]byte, error) {
	if len(mlkemSeed) != 64 {
		return nil, fmt.Errorf("crypto: ML-KEM-768 seed must be 64 bytes")
	}
	out, err := hkdf.Key(sha512.New384, mlkemSeed, []byte("kubona-pqc-key-migrate-v2"), "x25519-from-mlkem768", 32)
	if err != nil {
		return nil, err
	}
	return out, nil
}
