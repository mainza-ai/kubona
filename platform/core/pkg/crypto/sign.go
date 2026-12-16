package crypto

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/mldsa"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
)

// SignatureEnvelope is the versioned, algorithm-tagged signature format
// (CRYPTO_POLICY.md §3.3).
type SignatureEnvelope struct {
	V      int               `json:"v"`
	Type   string            `json:"type"`
	Domain string            `json:"domain"`
	Digest string            `json:"digest"`
	Alg    []string          `json:"alg"`
	Kid    string            `json:"kid"`
	Sigs   map[string]string `json:"sigs"`
}

// SignatureMessage is the exact domain-separated byte string signed by both
// algorithms: "kubona:" domain || 0x00 || SHA-384(payload).
func signatureMessage(domain string, payload []byte) []byte {
	sum := HashSHA384Domain("kubona-signature-v1:"+domain, payload)
	msg := make([]byte, 0, len(domain)+1+len(sum))
	msg = append(msg, []byte(domain)...)
	msg = append(msg, 0)
	msg = append(msg, sum[:]...)
	return msg
}

// GenerateEd25519Key generates a fresh Ed25519 keypair via the facade.
func GenerateEd25519Key() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(randReader)
}

// GenerateMLDSA65Key generates an ML-DSA-65 keypair.
func GenerateMLDSA65Key() (*mldsa.PrivateKey, *mldsa.PublicKey, error) {
	sk, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, nil, err
	}
	return sk, sk.PublicKey(), nil
}

// MLDSA65FromSeed reconstructs an ML-DSA-65 key from its 32-byte seed.
func MLDSA65FromSeed(seed []byte) (*mldsa.PrivateKey, error) {
	return mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
}

// SignDual produces an Ed25519 + ML-DSA-65 dual signature. Both signatures
// are mandatory for new records.
func SignDual(domain string, payload []byte, kid string, edPriv ed25519.PrivateKey, mlPriv *mldsa.PrivateKey) (*SignatureEnvelope, error) {
	if len(edPriv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("crypto: Ed25519 private key required")
	}
	if mlPriv == nil {
		return nil, fmt.Errorf("crypto: ML-DSA-65 private key required")
	}
	if domain == "" {
		return nil, fmt.Errorf("crypto: signature domain required")
	}
	msg := SignatureMessage(domain, payload)
	edSig := ed25519.Sign(edPriv, msg)
	mlSig, err := mlPriv.SignDeterministic(msg, nil)
	if err != nil {
		return nil, err
	}
	d := HashSHA384Domain("kubona-payload-v1:"+domain, payload)
	return &SignatureEnvelope{
		V: 1, Type: "kubona.signature", Domain: domain,
		Digest: "sha384:" + HexEncode(d[:]),
		Alg:    []string{AlgEd25519, AlgMLDSA65},
		Kid:    kid,
		Sigs: map[string]string{
			AlgEd25519: B64(edSig),
			AlgMLDSA65: B64(mlSig),
		},
	}, nil
}

// VerifyDual verifies both signatures listed for a new envelope. Legacy
// Ed25519-only envelopes are NOT accepted here; call VerifyLegacyEd25519.
func VerifyDual(env *SignatureEnvelope, payload []byte, edPub ed25519.PublicKey, mlPub *mldsa.PublicKey) error {
	if env == nil || env.V != 1 || env.Type != "kubona.signature" {
		return fmt.Errorf("crypto: unsupported signature envelope")
	}
	if env.Domain == "" {
		return fmt.Errorf("crypto: signature envelope missing domain")
	}
	d := HashSHA384Domain("kubona-payload-v1:"+env.Domain, payload)
	wantDigest := "sha384:" + HexEncode(d[:])
	if env.Digest != wantDigest {
		return fmt.Errorf("crypto: payload digest mismatch")
	}
	hasEd, hasML := false, false
	for _, a := range env.Alg {
		switch a {
		case AlgEd25519:
			hasEd = true
		case AlgMLDSA65:
			hasML = true
		default:
			return fmt.Errorf("crypto: unknown signature algorithm %q", a)
		}
	}
	if !hasEd || !hasML {
		return fmt.Errorf("crypto: dual Ed25519+ML-DSA-65 signatures required")
	}
	if len(edPub) != ed25519.PublicKeySize || mlPub == nil {
		return fmt.Errorf("crypto: verification keys required")
	}
	msg := SignatureMessage(env.Domain, payload)
	edSig, ok := env.Sigs[AlgEd25519]
	if !ok {
		return fmt.Errorf("crypto: missing Ed25519 signature")
	}
	mlSig, ok := env.Sigs[AlgMLDSA65]
	if !ok {
		return fmt.Errorf("crypto: missing ML-DSA-65 signature")
	}
	edBytes, err := B64Decode(edSig)
	if err != nil || len(edBytes) != ed25519.SignatureSize || !ed25519.Verify(edPub, msg, edBytes) {
		return fmt.Errorf("crypto: Ed25519 signature does not verify")
	}
	mlBytes, err := B64Decode(mlSig)
	if err != nil || mldsa.Verify(mlPub, msg, mlBytes, nil) != nil {
		return fmt.Errorf("crypto: ML-DSA-65 signature does not verify")
	}
	return nil
}

// VerifyLegacyEd25519 verifies an old Ed25519-only signature over raw bytes.
// Callers must check the signer key against a trust anchor.
func VerifyLegacyEd25519(pub ed25519.PublicKey, msg, sig []byte) error {
	if len(pub) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("crypto: malformed legacy Ed25519 signature or key")
	}
	if !ed25519.Verify(pub, msg, sig) {
		return fmt.Errorf("crypto: legacy Ed25519 signature does not verify")
	}
	return nil
}

// SignEd25519 signs msg with Ed25519 (legacy-compatible helper).
func SignEd25519(priv ed25519.PrivateKey, msg []byte) ([]byte, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("crypto: Ed25519 private key required")
	}
	return ed25519.Sign(priv, msg), nil
}

// DigestSHA384 returns a domain-separated SHA-384 hex digest.
func DigestSHA384(domain string, payload []byte) string {
	h := sha512.New384()
	h.Write([]byte(domain))
	h.Write([]byte{0})
	h.Write(payload)
	return hex.EncodeToString(h.Sum(nil))
}

// Ed25519PublicKeyHex returns the hex public key for a valid Ed25519 private
// key (facade helper so callers do not import crypto/ed25519 directly).
func Ed25519PublicKeyHex(priv ed25519.PrivateKey) (string, bool) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", false
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return "", false
	}
	return HexEncode(pub), true
}

// DeriveMLDSA65FromEd25519Seed deterministically derives an independent
// ML-DSA-65 signing key from an Ed25519 seed with domain separation
// (HKDF-SHA384, separate purpose). Used for transitional dual-signing of
// existing Ed25519 authorities without an extra key-management step. Never
// reuse the derived key for another protocol purpose.
func DeriveMLDSA65FromEd25519Seed(seed []byte) (*mldsa.PrivateKey, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("crypto: Ed25519 seed must be 32 bytes")
	}
	mlSeed, err := hkdf.Key(sha512.New384, seed, []byte("kubona-mldsa65-key-v1"), "ledger-dual-signing", 32)
	if err != nil {
		return nil, err
	}
	return mldsa.NewPrivateKey(mldsa.MLDSA65(), mlSeed)
}

// SignMLDSA65Deterministic signs msg with ML-DSA-65 deterministic mode.
func SignMLDSA65Deterministic(priv *mldsa.PrivateKey, msg []byte) ([]byte, error) {
	if priv == nil {
		return nil, fmt.Errorf("crypto: ML-DSA-65 private key required")
	}
	return priv.SignDeterministic(msg, nil)
}

// VerifyMLDSA65 verifies an ML-DSA-65 signature against raw public-key bytes.
func VerifyMLDSA65(pubBytes, msg, sig []byte) error {
	if len(pubBytes) == 0 || len(sig) == 0 {
		return fmt.Errorf("crypto: ML-DSA-65 public key and signature required")
	}
	pub, err := mldsa.NewPublicKey(mldsa.MLDSA65(), pubBytes)
	if err != nil {
		return fmt.Errorf("crypto: invalid ML-DSA-65 public key")
	}
	if err := mldsa.Verify(pub, msg, sig, nil); err != nil {
		return fmt.Errorf("crypto: ML-DSA-65 signature does not verify")
	}
	return nil
}

// SignatureMessage exposes the canonical domain-separated message bytes for
// callers that need to verify signatures at the facade boundary.

// VerifyDualEnvelopeRaw verifies a dual signature envelope with raw public
// key bytes (avoids primitive imports outside the facade).
func VerifyDualEnvelopeRaw(env *SignatureEnvelope, payload, edPubRaw, mlPubRaw []byte) error {
	if len(edPubRaw) != ed25519.PublicKeySize {
		return fmt.Errorf("crypto: invalid Ed25519 public key")
	}
	if len(mlPubRaw) == 0 {
		return fmt.Errorf("crypto: ML-DSA-65 public key required")
	}
	mlPub, err := mldsa.NewPublicKey(mldsa.MLDSA65(), mlPubRaw)
	if err != nil {
		return fmt.Errorf("crypto: invalid ML-DSA-65 public key")
	}
	return VerifyDual(env, payload, ed25519.PublicKey(edPubRaw), mlPub)
}

// SignatureMessage is the canonical domain-separated message bytes.
func SignatureMessage(domain string, payload []byte) []byte { return signatureMessage(domain, payload) }
