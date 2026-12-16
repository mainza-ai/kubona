package mandates

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

var (
	ErrMandateExpired   = errors.New("spend mandate has expired")
	ErrMandateExceeded  = errors.New("requested spend exceeds authorized budget ceiling")
	ErrInvalidSignature = errors.New("cryptographic signature verification failed")
	ErrTenantMismatch   = errors.New("tenant ID mismatch in spend mandate")
	ErrJobHashMismatch  = errors.New("job payload hash mismatch in spend mandate")
)

// SpendMandate represents a cryptographic AP2 authorization envelope
type SpendMandate struct {
	TenantID        string    `json:"tenant_id"`
	JobHash         string    `json:"job_hash"`
	MaxBudgetUSD    float64   `json:"max_budget_usd"`
	ExpiryTimestamp time.Time `json:"expiry_timestamp"`
	PublicKeyHex    string    `json:"public_key_hex"`
	SignatureHex    string    `json:"signature_hex"`
	// Optional dual Ed25519+ML-DSA-65 envelope over the same canonical
	// payload. Legacy mandates without these fields remain valid; new
	// SignMandate writes include them and Verify enforces them when present.
	Alg            []string                   `json:"alg,omitempty"`
	Kid            string                     `json:"kid,omitempty"`
	MLDSAPubkeyHex string                     `json:"mldsa_pubkey_hex,omitempty"`
	DualSignature  *kcrypto.SignatureEnvelope `json:"dual_signature,omitempty"`
}

// CanonicalPayload returns the deterministic bytes over which the signature is computed.
// W0.12 rounding note: %.4f means budgets within $0.00005 share canonical
// bytes (one signature covers both spellings). This is wire-stable by
// design (console + Python sign identical bytes, pinned by vector tests),
// and SAFE at enforcement: Verify and admission compare full-precision
// floats, so a rounded signature never authorizes a rounded-up spend.
func (m *SpendMandate) CanonicalPayload() []byte {
	return []byte(fmt.Sprintf("%s:%s:%.4f:%s",
		m.TenantID,
		m.JobHash,
		m.MaxBudgetUSD,
		m.ExpiryTimestamp.UTC().Format(time.RFC3339),
	))
}

// SignMandate creates an Ed25519 signature over the canonical mandate fields.
// The expiry is TRUNCATED to whole UTC seconds before signing AND the
// truncated value is what the mandate carries: CanonicalPayload formats
// expiry without fractions, so signing untruncated time would mint a
// mandate whose wire bytes can never verify on any rail (Python and the
// console verify the verbatim wire timestamp). Canonical form has
// whole-second expiry, enforced at the mint — never at verification
// (non-canonical wire input fails closed there).
func SignMandate(privKey kcrypto.Ed25519PrivateKey, tenantID, jobHash string, maxBudgetUSD float64, expiry time.Time) (*SpendMandate, error) {
	pubKey := privKey.Public().(kcrypto.Ed25519PublicKey)

	m := &SpendMandate{
		TenantID:        tenantID,
		JobHash:         jobHash,
		MaxBudgetUSD:    maxBudgetUSD,
		ExpiryTimestamp: expiry.UTC().Truncate(time.Second),
		PublicKeyHex:    hex.EncodeToString(pubKey),
	}

	sig := kcrypto.Ed25519Sign(privKey, m.CanonicalPayload())
	m.SignatureHex = hex.EncodeToString(sig)
	// Dual-sign new mandates with a deterministically derived ML-DSA-65 key;
	// the domain binds the ML-DSA public key so a component swap cannot
	// reuse the Ed25519 signature.
	if mlPriv, derr := kcrypto.DeriveMLDSA65FromEd25519Seed(privKey.Seed()); derr == nil {
		mlPubHex := hex.EncodeToString(mlPriv.PublicKey().Bytes())
		kid := "ed25519:" + hex.EncodeToString(pubKey)[:16]
		if dsig, serr := kcrypto.SignDual(dualMandateDomain(mlPubHex), m.CanonicalPayload(), kid, privKey, mlPriv); serr == nil {
			m.Alg = []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65}
			m.Kid = kid
			m.MLDSAPubkeyHex = mlPubHex
			m.DualSignature = dsig
		} else {
			return nil, serr
		}
	} else {
		return nil, derr
	}
	return m, nil
}

// verifyOptionalDualMandate enforces dual metadata whenever any dual field is
// present (new writes); legacy mandates with none of the fields stay valid.
func (m *SpendMandate) verifyOptionalDualMandate(pubKeyBytes []byte) error {
	hasAny := len(m.Alg) > 0 || m.Kid != "" || m.MLDSAPubkeyHex != "" || m.DualSignature != nil
	if !hasAny {
		return nil
	}
	if len(m.Alg) != 2 || m.Alg[0] != kcrypto.AlgEd25519 || m.Alg[1] != kcrypto.AlgMLDSA65 ||
		strings.TrimSpace(m.Kid) == "" || strings.TrimSpace(m.MLDSAPubkeyHex) == "" || m.DualSignature == nil {
		return fmt.Errorf("%w: incomplete dual mandate metadata", ErrInvalidSignature)
	}
	mlPub, err := kcrypto.HexDecode(m.MLDSAPubkeyHex)
	if err != nil || len(mlPub) == 0 {
		return fmt.Errorf("%w: invalid ML-DSA-65 public key", ErrInvalidSignature)
	}
	wantDomain := dualMandateDomain(m.MLDSAPubkeyHex)
	if m.DualSignature.Domain != wantDomain || m.DualSignature.Kid != m.Kid {
		return fmt.Errorf("%w: dual mandate domain/kid mismatch", ErrInvalidSignature)
	}
	if err := kcrypto.VerifyDualEnvelopeRaw(m.DualSignature, m.CanonicalPayload(), pubKeyBytes, mlPub); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSignature, err)
	}
	return nil
}

// Verify verifies that the mandate is cryptographically authentic, unexpired, and covers the cost.
// W0.12 order: the SIGNATURE verifies first, then bindings. Checking
// tenant/job/expiry before crypto lets an attacker probe which field
// mismatches without a valid signature (mismatch oracle) — a forged
// envelope must fail closed on crypto before learning anything else.
func (m *SpendMandate) Verify(expectedTenantID, expectedJobHash string, requestedCostUSD float64) error {
	pubKeyBytes, err := hex.DecodeString(m.PublicKeyHex)
	if err != nil {
		return fmt.Errorf("invalid public key: %w", err)
	}
	if len(pubKeyBytes) != kcrypto.Ed25519PublicKeySize {
		return fmt.Errorf("invalid public key: %d bytes (want %d)", len(pubKeyBytes), kcrypto.Ed25519PublicKeySize)
	}

	sigBytes, err := hex.DecodeString(m.SignatureHex)
	if err != nil {
		return fmt.Errorf("invalid signature format: %w", err)
	}
	if len(sigBytes) != kcrypto.Ed25519SignatureSize {
		return fmt.Errorf("invalid signature format: %d bytes (want %d)", len(sigBytes), kcrypto.Ed25519SignatureSize)
	}

	if !kcrypto.Ed25519Verify(kcrypto.Ed25519PublicKey(pubKeyBytes), m.CanonicalPayload(), sigBytes) {
		return ErrInvalidSignature
	}
	if err := m.verifyOptionalDualMandate(pubKeyBytes); err != nil {
		return err
	}

	// Signature first (no mismatch oracle); only then refuse an unbound
	// mandate. A valid signature over an empty binding still has no job.
	if m.TenantID == "" || m.JobHash == "" {
		return fmt.Errorf("mandate is unbound: tenant_id and job_hash are required")
	}
	if math.IsNaN(m.MaxBudgetUSD) || math.IsInf(m.MaxBudgetUSD, 0) || m.MaxBudgetUSD < 0 {
		return fmt.Errorf("mandate budget must be finite and non-negative")
	}

	if expectedTenantID != "" && m.TenantID != expectedTenantID {
		return ErrTenantMismatch
	}

	if expectedJobHash != "" && m.JobHash != expectedJobHash {
		return ErrJobHashMismatch
	}

	if time.Now().UTC().After(m.ExpiryTimestamp) {
		return ErrMandateExpired
	}

	if math.IsNaN(requestedCostUSD) || math.IsInf(requestedCostUSD, 0) || requestedCostUSD < 0 ||
		math.IsNaN(m.MaxBudgetUSD) || math.IsInf(m.MaxBudgetUSD, 0) || m.MaxBudgetUSD <= 0 ||
		requestedCostUSD > m.MaxBudgetUSD {
		return ErrMandateExceeded
	}

	return nil
}

// CanonicalJobBinding binds a mandate receipt to the exact program in the
// exact session (W0.4). Format v1: hex(sha256("kubona-job-v1\n" + jobType +
// "\n" + sessionID + "\n" + qasm)). The console computes the identical
// string (mandates.ts canonicalJobBinding, pinned by the cross-language
// vector test on both sides); admission recomputes it from the submitted
// job and refuses a receipt bound to anything else. A mandate for one
// program cannot ride another — previously ANY covering mandate admitted
// ANY circuit.
func CanonicalJobBinding(jobType, sessionID, qasm string) string {
	sum := kcrypto.HashSHA256([]byte("kubona-job-v1\n" + jobType + "\n" + sessionID + "\n" + qasm))
	return hex.EncodeToString(sum[:])
}

// ComputeJobHash calculates the SHA-256 hash of a job specification
func ComputeJobHash(jobType string, params any) (string, error) {
	data, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("failed to marshal job params: %w", err)
	}
	hasher := kcrypto.NewSHA256()
	hasher.Write([]byte(jobType))
	hasher.Write([]byte(":"))
	hasher.Write(data)
	return hex.EncodeToString(hasher.Sum(nil)), nil
}
