package crypto

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/mlkem"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// EnvelopeRecipient is one recipient wrap in a hybrid envelope v1.
type EnvelopeRecipient struct {
	Kid           string `json:"kid"`
	Alg           string `json:"alg"`
	EKFingerprint string `json:"ek_fingerprint"`
	CT            string `json:"ct"`          // ML-KEM-768 ciphertext (base64)
	WrappedDEK    string `json:"wrapped_dek"` // AES-256-GCM wrapped DEK (base64)
	WrapNonce     string `json:"wrap_nonce"`  // 12-byte nonce (base64)
}

// Envelope is the versioned hybrid-encrypted payload/bundle envelope v1.
type Envelope struct {
	V                 int                 `json:"v"`
	Type              string              `json:"type"`
	Suite             string              `json:"suite"`
	KEM               string              `json:"kem"`
	KDF               string              `json:"kdf"`
	AEAD              string              `json:"aead"`
	ID                string              `json:"id"`
	Kid               string              `json:"kid"`
	Recipients        []EnvelopeRecipient `json:"recipients"`
	EphemeralX25519PK string              `json:"ephemeral_x25519_pk"`
	Nonce             string              `json:"nonce"`
	AAD               map[string]string   `json:"aad"`
	Ciphertext        string              `json:"ciphertext"`
	Sig               *SignatureEnvelope  `json:"sig,omitempty"`
	CreatedAt         string              `json:"created_at"`
}

type envelopeAAD struct {
	V     int               `json:"v"`
	Type  string            `json:"type"`
	Suite string            `json:"suite"`
	ID    string            `json:"id"`
	AAD   map[string]string `json:"aad"`
}

func envelopeAADBytes(env *Envelope) ([]byte, error) {
	return json.Marshal(envelopeAAD{V: env.V, Type: env.Type, Suite: env.Suite, ID: env.ID, AAD: env.AAD})
}

func envelopeWrapAAD(envID, kid string) []byte {
	return []byte("kubona-envelope-wrap-v1|" + envID + "|" + kid)
}

// SealEnvelope encrypts plaintext once with a fresh DEK/AES-256-GCM and wraps
// the DEK to each hybrid recipient (X25519 + ML-KEM-768, HKDF-SHA384).
func SealEnvelope(plaintext []byte, aad map[string]string, recipients []RecipientPublic) (*Envelope, error) {
	if len(recipients) == 0 {
		return nil, fmt.Errorf("crypto: envelope requires at least one recipient")
	}
	if aad == nil {
		aad = map[string]string{}
	}
	envID := HexEncode(RandomBytes(16))
	ephemeral, err := ecdh.X25519().GenerateKey(randReader)
	if err != nil {
		return nil, err
	}
	dek := RandomBytes(32)
	env := &Envelope{
		V: 1, Type: "kubona.envelope", Suite: SuiteHybridV1, KEM: KEMHybrid, KDF: KDFHKDF384,
		AEAD: AEADAES256GCM, ID: envID, Recipients: []EnvelopeRecipient{},
		EphemeralX25519PK: B64(ephemeral.PublicKey().Bytes()),
		AAD:               aad, CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	aadBytes, err := envelopeAADBytes(env)
	if err != nil {
		return nil, err
	}
	nonce, ct, err := SealAEAD(dek, plaintext, aadBytes)
	if err != nil {
		return nil, err
	}
	env.Nonce = B64(nonce)
	env.Ciphertext = B64(ct)
	salt := HashSHA256([]byte("kubona-envelope-v1|" + envID))
	for _, r := range recipients {
		if r.Kid == "" {
			return nil, fmt.Errorf("crypto: recipient kid required")
		}
		xpk, mpk, err := ParseRecipientPublic(r)
		if err != nil {
			return nil, err
		}
		ssML, mlCT := mpk.Encapsulate()
		ssX, err := ephemeral.ECDH(xpk)
		if err != nil {
			return nil, err
		}
		info := HybridKEMInfo(envID, r.Kid, ephemeral.PublicKey().Bytes(), xpk.Bytes(), mpk.Bytes(), ct)
		kek, err := HybridKEMCombine(ssML, ssX, salt[:], info)
		if err != nil {
			return nil, err
		}
		wrapNonce, wrapped, err := SealAEAD(kek, dek, envelopeWrapAAD(envID, r.Kid))
		if err != nil {
			return nil, err
		}
		fp := HashSHA256(append(append([]byte{}, xpk.Bytes()...), mpk.Bytes()...))
		env.Recipients = append(env.Recipients, EnvelopeRecipient{
			Kid: r.Kid, Alg: "ML-KEM-768",
			EKFingerprint: hex.EncodeToString(fp[:]),
			CT:            B64(mlCT), WrappedDEK: B64(wrapped), WrapNonce: B64(wrapNonce),
		})
	}
	env.Kid = recipients[0].Kid
	return env, nil
}

// OpenEnvelope decrypts an envelope for the named recipient key. Wrong
// kid/key, header/AAD tamper, or ciphertext tamper fails closed.
func OpenEnvelope(env *Envelope, recipient *RecipientKey) ([]byte, error) {
	if env == nil || env.V != 1 || env.Type != "kubona.envelope" {
		return nil, fmt.Errorf("crypto: unsupported envelope version/type")
	}
	if env.Suite != SuiteHybridV1 || env.KEM != KEMHybrid || env.KDF != KDFHKDF384 || env.AEAD != AEADAES256GCM {
		return nil, fmt.Errorf("crypto: unsupported envelope suite")
	}
	if recipient == nil {
		return nil, fmt.Errorf("crypto: recipient key required")
	}
	var rec *EnvelopeRecipient
	for i := range env.Recipients {
		if env.Recipients[i].Kid == recipient.Kid {
			rec = &env.Recipients[i]
			break
		}
	}
	if rec == nil {
		return nil, fmt.Errorf("crypto: no recipient wrap for kid %q", recipient.Kid)
	}
	if rec.Alg != "ML-KEM-768" {
		return nil, fmt.Errorf("crypto: unsupported recipient wrap alg %q", rec.Alg)
	}
	pub := recipient.Public()
	wantFP := pub.Fingerprint
	if !strings.EqualFold(rec.EKFingerprint, wantFP) {
		return nil, fmt.Errorf("crypto: recipient key fingerprint mismatch")
	}
	ephPK, err := B64Decode(env.EphemeralX25519PK)
	if err != nil || len(ephPK) != 32 {
		return nil, fmt.Errorf("crypto: invalid ephemeral X25519 key")
	}
	ephPub, err := ecdh.X25519().NewPublicKey(ephPK)
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid ephemeral X25519 key")
	}
	ctML, err := B64Decode(rec.CT)
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid ML-KEM ciphertext")
	}
	ssML, err := recipient.MLKEM.Decapsulate(ctML)
	if err != nil {
		return nil, fmt.Errorf("crypto: ML-KEM decapsulation failed")
	}
	ssX, err := recipient.X25519.ECDH(ephPub)
	if err != nil {
		return nil, fmt.Errorf("crypto: X25519 ECDH failed")
	}
	ctBytes, err := B64Decode(env.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid ciphertext")
	}
	salt := HashSHA256([]byte("kubona-envelope-v1|" + env.ID))
	info := HybridKEMInfo(env.ID, recipient.Kid, ephPK, recipient.X25519.PublicKey().Bytes(), recipient.MLKEM.EncapsulationKey().Bytes(), ctBytes)
	kek, err := HybridKEMCombine(ssML, ssX, salt[:], info)
	if err != nil {
		return nil, err
	}
	wrapNonce, err := B64Decode(rec.WrapNonce)
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid wrap nonce")
	}
	wrapped, err := B64Decode(rec.WrappedDEK)
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid wrapped DEK")
	}
	dek, err := OpenAEAD(kek, wrapNonce, wrapped, envelopeWrapAAD(env.ID, recipient.Kid))
	if err != nil {
		return nil, fmt.Errorf("crypto: DEK unwrap failed")
	}
	nonce, err := B64Decode(env.Nonce)
	if err != nil {
		return nil, fmt.Errorf("crypto: invalid payload nonce")
	}
	aadBytes, err := envelopeAADBytes(env)
	if err != nil {
		return nil, err
	}
	plain, err := OpenAEAD(dek, nonce, ctBytes, aadBytes)
	if err != nil {
		return nil, fmt.Errorf("crypto: payload decryption failed")
	}
	return plain, nil
}

// SealEnvelopeWithSignature seals and dual-signs the canonical envelope
// header+ciphertext (authenticated sender).
func SealEnvelopeWithSignature(plaintext []byte, aad map[string]string, recipients []RecipientPublic, kid string, edPriv ed25519.PrivateKey, mlPriv *mldsa.PrivateKey) (*Envelope, error) {
	env, err := SealEnvelope(plaintext, aad, recipients)
	if err != nil {
		return nil, err
	}
	msg, err := EnvelopeSigningBytes(env)
	if err != nil {
		return nil, err
	}
	sig, err := SignDual("kubona.envelope.v1", msg, kid, edPriv, mlPriv)
	if err != nil {
		return nil, err
	}
	env.Sig = sig
	return env, nil
}

// VerifyEnvelopeSignature verifies an attached dual signature envelope over
// the canonical envelope bytes (excluding sig).
func VerifyEnvelopeSignature(env *Envelope, edPub ed25519.PublicKey, mlPub *mldsa.PublicKey) error {
	if env == nil || env.Sig == nil {
		return fmt.Errorf("crypto: envelope is unsigned")
	}
	msg, err := EnvelopeSigningBytes(env)
	if err != nil {
		return err
	}
	if env.Sig.Domain != "kubona.envelope.v1" {
		return fmt.Errorf("crypto: envelope signature domain mismatch")
	}
	return VerifyDual(env.Sig, msg, edPub, mlPub)
}

// EnvelopeSigningBytes returns canonical JSON of the envelope without Sig,
// which is the signed payload for sender authentication.
func EnvelopeSigningBytes(env *Envelope) ([]byte, error) {
	cp := *env
	cp.Sig = nil
	return json.Marshal(&cp)
}

// MLKEMCTSize is the ML-KEM-768 ciphertext length.
const MLKEMCTSize = mlkem.CiphertextSize768
