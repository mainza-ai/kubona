package qec

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// DiscoveryClaimStatus is the canonical four-state claim lifecycle enforced by
// Kubona's Go control plane (Phase 4 / P0-3).
type DiscoveryClaimStatus string

const (
	ClaimCandidate DiscoveryClaimStatus = "candidate"
	ClaimVerified  DiscoveryClaimStatus = "verified"
	ClaimClaimed   DiscoveryClaimStatus = "claimed"
	ClaimRetracted DiscoveryClaimStatus = "retracted"

	ClaimSignDomain = "kubona:discovery_claim:v1"
)

// DiscoveryClaimRecord mirrors the ledger-persisted state of a QEC or Circuit
// Codesign discovery claim (Schema 18 unified lifecycle).
type DiscoveryClaimRecord struct {
	ClaimID               string                     `json:"claim_id"`
	SessionID             string                     `json:"session_id,omitempty"`
	Kind                  string                     `json:"kind,omitempty"` // "qec_code" (default) | "circuit"
	CodeName              string                     `json:"code_name"`
	Status                DiscoveryClaimStatus       `json:"status"`
	EvidenceTier          string                     `json:"evidence_tier"`    // T1_VERIFIED | T3_SAMPLED
	CredibilityTier       string                     `json:"credibility_tier"` // L4 | L2 | L1
	ArtifactSHA256        string                     `json:"artifact_sha256"`
	GatesDigest           string                     `json:"gates_digest"`
	OperatorPubkeyHex     string                     `json:"operator_pubkey_hex,omitempty"`
	OperatorSignatureHex  string                     `json:"operator_signature_hex,omitempty"`
	Alg                   []string                   `json:"alg,omitempty"`
	Kid                   string                     `json:"kid,omitempty"`
	MLDSAPubkeyHex        string                     `json:"mldsa_pubkey_hex,omitempty"`
	OperatorDualSignature *kcrypto.SignatureEnvelope `json:"dual_signature,omitempty"`
	RetractionReason      string                     `json:"retraction_reason,omitempty"`
	Summary               string                     `json:"summary,omitempty"`
	GateReportJSON        string                     `json:"gate_report_json,omitempty"`
	Gates0To6Passed       bool                       `json:"gates_0_to_6_passed"`
}

// DiscoveryClaimSignoff carries optional dual Ed25519+ML-DSA-65 signoff fields.
type DiscoveryClaimSignoff struct {
	Alg            []string
	Kid            string
	MLDSAPubkeyHex string
	DualSignature  *kcrypto.SignatureEnvelope
}

func discoveryClaimDualDomain(mlPubHex string) string {
	return "kubona:discovery-claim-v1:" + strings.ToLower(strings.TrimSpace(mlPubHex))
}

// VerifyDiscoveryClaimSignoffDual verifies the optional dual proof when
// provided; legacy Ed25519-only signoffs remain valid when dual is nil.
func VerifyDiscoveryClaimSignoffDual(claimID, artifactSHA256, gatesDigest, pubkeyHex, sigHex string, dual *DiscoveryClaimSignoff) error {
	if err := VerifyDiscoveryClaimSignoff(claimID, artifactSHA256, gatesDigest, pubkeyHex, sigHex); err != nil {
		return err
	}
	if dual == nil {
		return nil
	}
	if len(dual.Alg) != 2 || dual.Alg[0] != kcrypto.AlgEd25519 || dual.Alg[1] != kcrypto.AlgMLDSA65 ||
		strings.TrimSpace(dual.Kid) == "" || strings.TrimSpace(dual.MLDSAPubkeyHex) == "" || dual.DualSignature == nil {
		return errors.New("incomplete discovery claim dual signoff metadata")
	}
	if dual.DualSignature.Domain != discoveryClaimDualDomain(dual.MLDSAPubkeyHex) || dual.DualSignature.Kid != dual.Kid {
		return errors.New("discovery claim dual signature domain/kid mismatch")
	}
	pubBytes, err := hex.DecodeString(strings.TrimSpace(pubkeyHex))
	if err != nil || len(pubBytes) != kcrypto.Ed25519PublicKeySize {
		return errors.New("invalid Ed25519 operator_pubkey_hex")
	}
	mlPub, err := kcrypto.HexDecode(dual.MLDSAPubkeyHex)
	if err != nil || len(mlPub) == 0 {
		return errors.New("invalid discovery claim ML-DSA-65 public key")
	}
	msg := CanonicalClaimSignMessage(claimID, artifactSHA256, gatesDigest)
	if err := kcrypto.VerifyDualEnvelopeRaw(dual.DualSignature, msg, pubBytes, mlPub); err != nil {
		return fmt.Errorf("discovery claim dual signature verification failed: %w", err)
	}
	return nil
}

// VerifyDiscoveryClaimRecordSignoff verifies the stored signoff and optional
// dual metadata on a discovered claim record.
func VerifyDiscoveryClaimRecordSignoff(rec *DiscoveryClaimRecord) error {
	if rec == nil {
		return errors.New("discovery claim record is nil")
	}
	var dual *DiscoveryClaimSignoff
	if len(rec.Alg) > 0 || rec.Kid != "" || rec.MLDSAPubkeyHex != "" || rec.OperatorDualSignature != nil {
		dual = &DiscoveryClaimSignoff{
			Alg: rec.Alg, Kid: rec.Kid, MLDSAPubkeyHex: rec.MLDSAPubkeyHex,
			DualSignature: rec.OperatorDualSignature,
		}
	}
	return VerifyDiscoveryClaimSignoffDual(
		rec.ClaimID, rec.ArtifactSHA256, rec.GatesDigest,
		rec.OperatorPubkeyHex, rec.OperatorSignatureHex, dual,
	)
}

// CanonicalClaimSignMessage builds the exact domain-separated byte string
// signed by Ed25519 for Gate 7 (identical to Python claims.py).
func CanonicalClaimSignMessage(claimID, artifactSHA256, gatesDigest string) []byte {
	return []byte(fmt.Sprintf("%s:%s:%s:%s", ClaimSignDomain, claimID, artifactSHA256, gatesDigest))
}

// SignDiscoveryClaim signs a claim bundle with an Ed25519 private key and
// returns (pubkeyHex, signatureHex).
func SignDiscoveryClaim(claimID, artifactSHA256, gatesDigest string, priv kcrypto.Ed25519PrivateKey) (string, string, error) {
	if len(priv) != kcrypto.Ed25519PrivateKeySize {
		return "", "", fmt.Errorf("invalid Ed25519 private key length %d", len(priv))
	}
	pub := priv.Public().(kcrypto.Ed25519PublicKey)
	sig, err := kcrypto.SignEd25519(priv, CanonicalClaimSignMessage(claimID, artifactSHA256, gatesDigest))
	if err != nil {
		return "", "", err
	}
	return hex.EncodeToString(pub), hex.EncodeToString(sig), nil
}

// VerifyDiscoveryClaimSignoff verifies an Ed25519 Gate-7 operator signature.
func VerifyDiscoveryClaimSignoff(claimID, artifactSHA256, gatesDigest, pubkeyHex, sigHex string) error {
	if strings.TrimSpace(claimID) == "" || strings.TrimSpace(artifactSHA256) == "" || strings.TrimSpace(gatesDigest) == "" {
		return errors.New("claim_id, artifact_sha256, and gates_digest are required for Gate-7 signature verification")
	}
	pubBytes, err := hex.DecodeString(strings.TrimSpace(pubkeyHex))
	if err != nil || len(pubBytes) != kcrypto.Ed25519PublicKeySize {
		return errors.New("invalid Ed25519 operator_pubkey_hex (32-byte hex required)")
	}
	sigBytes, err := hex.DecodeString(strings.TrimSpace(sigHex))
	if err != nil || len(sigBytes) != kcrypto.Ed25519SignatureSize {
		return errors.New("invalid Ed25519 operator_signature_hex (64-byte hex required)")
	}
	msg := CanonicalClaimSignMessage(claimID, artifactSHA256, gatesDigest)
	if err := kcrypto.VerifyLegacyEd25519(kcrypto.Ed25519PublicKey(pubBytes), msg, sigBytes); err != nil {
		return errors.New("Ed25519 Gate-7 operator signature verification failed")
	}
	return nil
}

// TransitionDiscoveryClaim enforces the strict lifecycle:
//
//	candidate -> verified -> claimed -> retracted
//	(verified -> retracted is also allowed on re-verification failure;
//	 retracted is terminal; skipping verified to enter claimed is refused;
//	 claimed requires a valid Ed25519 signature over (claim_id, artifact_sha256, gates_digest)).
func TransitionDiscoveryClaim(
	rec *DiscoveryClaimRecord,
	next DiscoveryClaimStatus,
	operatorPubkeyHex string,
	operatorSignatureHex string,
	retractReason string,
	dualOpt ...DiscoveryClaimSignoff,
) error {
	if rec == nil {
		return errors.New("discovery claim record is nil")
	}
	if len(dualOpt) > 1 {
		return errors.New("at most one dual signoff may be supplied")
	}
	if rec.Status == ClaimRetracted {
		return errors.New("discovery claim is already retracted (terminal state)")
	}
	switch next {
	case ClaimVerified:
		if rec.Status != ClaimCandidate {
			return fmt.Errorf("cannot transition claim from %q to %q", rec.Status, next)
		}
		if !rec.Gates0To6Passed {
			return errors.New("cannot promote claim to verified: deterministic gates 0-6 did not all pass")
		}
		if strings.TrimSpace(rec.ArtifactSHA256) == "" || strings.TrimSpace(rec.GatesDigest) == "" {
			return errors.New("cannot promote claim to verified: frozen artifact_sha256 and gates_digest are required")
		}
		rec.Status = ClaimVerified
		return nil
	case ClaimClaimed:
		if rec.Status != ClaimVerified {
			return fmt.Errorf("cannot promote claim to claimed from %q (must pass verified first)", rec.Status)
		}
		if !rec.Gates0To6Passed || strings.TrimSpace(rec.ArtifactSHA256) == "" || strings.TrimSpace(rec.GatesDigest) == "" {
			return errors.New("cannot promote claim to claimed: verified gates, artifact_sha256, and gates_digest required")
		}
		var dual *DiscoveryClaimSignoff
		if len(dualOpt) == 1 {
			d := dualOpt[0]
			dual = &d
		}
		if err := VerifyDiscoveryClaimSignoffDual(
			rec.ClaimID,
			rec.ArtifactSHA256,
			rec.GatesDigest,
			operatorPubkeyHex,
			operatorSignatureHex,
			dual,
		); err != nil {
			return fmt.Errorf("Gate-7 Ed25519 sign-off required: %w", err)
		}
		rec.OperatorPubkeyHex = strings.TrimSpace(operatorPubkeyHex)
		rec.OperatorSignatureHex = strings.TrimSpace(operatorSignatureHex)
		if dual != nil {
			rec.Alg = append([]string(nil), dual.Alg...)
			rec.Kid = dual.Kid
			rec.MLDSAPubkeyHex = strings.ToLower(strings.TrimSpace(dual.MLDSAPubkeyHex))
			rec.OperatorDualSignature = dual.DualSignature
		} else {
			rec.Alg, rec.Kid, rec.MLDSAPubkeyHex, rec.OperatorDualSignature = nil, "", "", nil
		}
		rec.Status = ClaimClaimed
		return nil
	case ClaimRetracted:
		if rec.Status != ClaimVerified && rec.Status != ClaimClaimed {
			return fmt.Errorf("cannot retract claim from %q (only verified or claimed records may be retracted)", rec.Status)
		}
		if strings.TrimSpace(retractReason) == "" {
			return errors.New("retraction requires a non-empty reason")
		}
		rec.RetractionReason = strings.TrimSpace(retractReason)
		rec.Status = ClaimRetracted
		return nil
	default:
		return fmt.Errorf("unsupported target discovery claim status %q", next)
	}
}
