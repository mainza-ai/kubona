package mandates

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// HybridSpendMandate v2 fields (added alongside the legacy v0 ML-KEM-only
// fields so old envelopes remain readable and verifiable).
const (
	HybridSpendMandateV2   = 2
	HybridSpendMandateType = "kubona.hybrid-spend-mandate"
	HybridRecipientSeedTag = "kubona-pqc-hybrid-v2"
	SpendMandateDualDomain = "kubona:spend-mandate-v1"
)

// SpendMandateDual is an inner mandate signed with both Ed25519 (legacy
// canonical payload) and a deterministically derived ML-DSA-65 key whose
// public key is bound into the dual-signature domain (prevents PQ component
// swapping). Legacy SpendMandate remains decodable by old clients.
type SpendMandateDual struct {
	Mandate        SpendMandate               `json:"mandate"`
	Alg            []string                   `json:"alg"`
	Kid            string                     `json:"kid"`
	MLDSAPubkeyHex string                     `json:"mldsa_pubkey_hex"`
	DualSignature  *kcrypto.SignatureEnvelope `json:"dual_signature"`
}

func dualMandateDomain(mlPubHex string) string {
	return SpendMandateDualDomain + ":" + strings.ToLower(strings.TrimSpace(mlPubHex))
}

// SignMandateDual creates the legacy Ed25519 mandate signature plus a bound
// Ed25519+ML-DSA-65 dual signature over the same canonical mandate payload.
func SignMandateDual(privKey ed25519.PrivateKey, tenantID, jobHash string, maxBudgetUSD float64, expiry time.Time) (*SpendMandateDual, error) {
	base, err := SignMandate(privKey, tenantID, jobHash, maxBudgetUSD, expiry)
	if err != nil {
		return nil, err
	}
	if base.DualSignature == nil || base.MLDSAPubkeyHex == "" || base.Kid == "" {
		return nil, fmt.Errorf("dual mandate signing unavailable")
	}
	return &SpendMandateDual{
		Mandate:        *base,
		Alg:            base.Alg,
		Kid:            base.Kid,
		MLDSAPubkeyHex: base.MLDSAPubkeyHex,
		DualSignature:  base.DualSignature,
	}, nil
}

// VerifyDual verifies the inner legacy Ed25519 mandate and, when dual
// metadata is present (required by VerifyDualMandate), both dual signatures.
func (d *SpendMandateDual) Verify(expectedTenantID, expectedJobHash string, requestedCostUSD float64) error {
	if d == nil {
		return fmt.Errorf("dual spend mandate is nil")
	}
	if err := d.Mandate.Verify(expectedTenantID, expectedJobHash, requestedCostUSD); err != nil {
		return err
	}
	if len(d.Alg) != 2 || d.Alg[0] != kcrypto.AlgEd25519 || d.Alg[1] != kcrypto.AlgMLDSA65 {
		return fmt.Errorf("dual spend mandate requires alg [Ed25519, ML-DSA-65], got %v", d.Alg)
	}
	if strings.TrimSpace(d.Kid) == "" || strings.TrimSpace(d.MLDSAPubkeyHex) == "" || d.DualSignature == nil {
		return fmt.Errorf("dual spend mandate missing kid/mldsa_pubkey_hex/dual_signature")
	}
	edPub, err := kcrypto.HexDecode(d.Mandate.PublicKeyHex)
	if err != nil || len(edPub) != ed25519.PublicKeySize {
		return fmt.Errorf("dual spend mandate invalid Ed25519 public key")
	}
	mlPub, err := kcrypto.HexDecode(d.MLDSAPubkeyHex)
	if err != nil || len(mlPub) == 0 {
		return fmt.Errorf("dual spend mandate invalid ML-DSA-65 public key")
	}
	wantDomain := dualMandateDomain(d.MLDSAPubkeyHex)
	if d.DualSignature.Domain != wantDomain {
		return fmt.Errorf("dual spend mandate signature domain mismatch")
	}
	if d.DualSignature.Kid != d.Kid {
		return fmt.Errorf("dual spend mandate kid mismatch")
	}
	if err := kcrypto.VerifyDualEnvelopeRaw(d.DualSignature, d.Mandate.CanonicalPayload(), edPub, mlPub); err != nil {
		return fmt.Errorf("dual spend mandate signature invalid: %w", err)
	}
	return nil
}

// HybridRecipientKeypair is the X25519 + ML-KEM-768 recipient identity for
// hybrid spend-mandate envelopes (v2). Legacy ML-KEM-only envelopes can still
// be opened via Legacy() sharing the same ML-KEM private key.
type HybridRecipientKeypair struct {
	Key *kcrypto.RecipientKey
}

func GenerateHybridRecipientKeypair() (*HybridRecipientKeypair, error) {
	kid := "pqc-" + kcrypto.HexEncode(kcrypto.RandomBytes(8))
	key, err := kcrypto.GenerateRecipientKey(kid)
	if err != nil {
		return nil, err
	}
	return &HybridRecipientKeypair{Key: key}, nil
}

// NewHybridRecipientFromKey wraps a parsed hybrid key.
func NewHybridRecipientFromKey(key *kcrypto.RecipientKey) (*HybridRecipientKeypair, error) {
	if key == nil {
		return nil, fmt.Errorf("hybrid recipient key required")
	}
	return &HybridRecipientKeypair{Key: key}, nil
}

func (h *HybridRecipientKeypair) Public() kcrypto.RecipientPublic { return h.Key.Public() }
func (h *HybridRecipientKeypair) Kid() string                     { return h.Key.Kid }
func (h *HybridRecipientKeypair) Fingerprint() string             { return h.Key.Public().Fingerprint }

// Legacy returns an ML-KEM-only RecipientKeypair view over the same ML-KEM
// key so v0 envelopes remain decryptable after migration.
func (h *HybridRecipientKeypair) Legacy() *RecipientKeypair {
	if h == nil || h.Key == nil || h.Key.MLKEM == nil {
		return nil
	}
	ml := h.Key.MLKEM
	return &RecipientKeypair{DecapsulationKey: ml, EncapsulationKey: ml.EncapsulationKey()}
}

// MarshalSeed serializes the hybrid private key (kid + X25519 seed + ML-KEM
// seed) for sealed storage. Callers must seal this with enc:v2 in production.
func (h *HybridRecipientKeypair) MarshalSeed() []byte {
	x, ml := h.Key.MarshalSeeds()
	return []byte(HybridRecipientSeedTag + ":" + h.Key.Kid + ":" + hex.EncodeToString(x) + ":" + hex.EncodeToString(ml))
}

// ParseHybridRecipientKeypair parses the v2 hybrid seed format, or migrates a
// legacy 64-byte ML-KEM-768 seed by deterministically deriving its X25519
// companion (old v0 envelopes stay decryptable via Legacy()).
func ParseHybridRecipientKeypair(seed []byte) (*HybridRecipientKeypair, error) {
	s := strings.TrimSpace(string(seed))
	if strings.HasPrefix(s, HybridRecipientSeedTag+":") {
		parts := strings.Split(s, ":")
		if len(parts) != 4 {
			return nil, fmt.Errorf("malformed hybrid recipient seed")
		}
		xSeed, err := hex.DecodeString(parts[2])
		if err != nil {
			return nil, fmt.Errorf("invalid hybrid recipient X25519 seed: %w", err)
		}
		mlSeed, err := hex.DecodeString(parts[3])
		if err != nil {
			return nil, fmt.Errorf("invalid hybrid recipient ML-KEM seed: %w", err)
		}
		key, err := kcrypto.ParseRecipientKey(parts[1], xSeed, mlSeed)
		if err != nil {
			return nil, err
		}
		return &HybridRecipientKeypair{Key: key}, nil
	}
	if len(seed) == 64 {
		xSeed, err := kcrypto.DeriveX25519SeedFromMLKEM768Seed(seed)
		if err != nil {
			return nil, err
		}
		sum := kcrypto.HashSHA256(seed)
		kid := "pqc-legacy-" + kcrypto.HexEncode(sum[:4])
		key, err := kcrypto.ParseRecipientKey(kid, xSeed, seed)
		if err != nil {
			return nil, err
		}
		return &HybridRecipientKeypair{Key: key}, nil
	}
	return nil, fmt.Errorf("unsupported recipient seed length %d", len(seed))
}

// SealMandateV2 encrypts a dual-signed mandate inside a hybrid
// X25519+ML-KEM-768 / HKDF-SHA384 / AES-256-GCM envelope with kid/alg metadata.
func SealMandateV2(pub kcrypto.RecipientPublic, dual *SpendMandateDual) (*HybridSpendMandate, error) {
	if dual == nil {
		return nil, fmt.Errorf("dual spend mandate required")
	}
	if err := dual.Verify(dual.Mandate.TenantID, dual.Mandate.JobHash, dual.Mandate.MaxBudgetUSD); err != nil {
		return nil, fmt.Errorf("refusing to seal invalid dual mandate: %w", err)
	}
	plain, err := json.Marshal(dual)
	if err != nil {
		return nil, err
	}
	aad := map[string]string{
		"purpose":  "spend-mandate",
		"tenant":   dual.Mandate.TenantID,
		"job_hash": dual.Mandate.JobHash,
		"kid":      pub.Kid,
	}
	env, err := kcrypto.SealEnvelope(plain, aad, []kcrypto.RecipientPublic{pub})
	if err != nil {
		return nil, err
	}
	return &HybridSpendMandate{
		V: HybridSpendMandateV2, Type: HybridSpendMandateType,
		Kid:      pub.Kid,
		Alg:      []string{kcrypto.KEMHybrid, kcrypto.AlgEd25519, kcrypto.AlgMLDSA65},
		Envelope: env,
	}, nil
}

// OpenMandateV2 decrypts and verifies a v2 hybrid mandate. Legacy v0 input
// is refused here (call DecapsulateAndVerify for v0); wrong recipient,
// tamper, AAD mismatch, or invalid dual signature fails closed.
func (h *HybridRecipientKeypair) OpenMandateV2(hy *HybridSpendMandate, expectedTenantID, expectedJobHash string, requestedCostUSD float64) (*SpendMandateDual, error) {
	if h == nil || h.Key == nil {
		return nil, fmt.Errorf("hybrid recipient key required")
	}
	if hy == nil || hy.V != HybridSpendMandateV2 || hy.Type != HybridSpendMandateType {
		return nil, fmt.Errorf("unsupported hybrid spend mandate envelope version/type")
	}
	if hy.Envelope == nil {
		return nil, fmt.Errorf("hybrid spend mandate missing envelope")
	}
	if hy.Kid != "" && hy.Kid != h.Key.Kid {
		return nil, ErrRecipientMismatch
	}
	plain, err := kcrypto.OpenEnvelope(hy.Envelope, h.Key)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDecryptionFailed, err)
	}
	var dual SpendMandateDual
	if err := json.Unmarshal(plain, &dual); err != nil {
		return nil, fmt.Errorf("hybrid spend mandate payload malformed: %w", err)
	}
	if expectedTenantID != "" && dual.Mandate.TenantID != expectedTenantID {
		return nil, ErrTenantMismatch
	}
	if expectedJobHash != "" && dual.Mandate.JobHash != expectedJobHash {
		return nil, ErrJobHashMismatch
	}
	if err := dual.Verify(expectedTenantID, expectedJobHash, requestedCostUSD); err != nil {
		return nil, err
	}
	return &dual, nil
}
