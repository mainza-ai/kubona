package qec

import (
	"encoding/hex"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestDiscoveryClaimDualSignoffTransition(t *testing.T) {
	edPub, edPriv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(edPriv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	mlPubHex := hex.EncodeToString(mlPriv.PublicKey().Bytes())
	const claimID, artifactSha, gatesDigest = "dc_dual", "artifact-sha", "gates-digest"
	msg := CanonicalClaimSignMessage(claimID, artifactSha, gatesDigest)
	pubHex, sigHex, err := SignDiscoveryClaim(claimID, artifactSha, gatesDigest, edPriv)
	if err != nil {
		t.Fatal(err)
	}
	kid := "ed25519:" + hex.EncodeToString(edPub)[:16]
	env, err := kcrypto.SignDual(discoveryClaimDualDomain(mlPubHex), msg, kid, edPriv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	dual := DiscoveryClaimSignoff{
		Alg: []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65},
		Kid: kid, MLDSAPubkeyHex: mlPubHex, DualSignature: env,
	}
	rec := &DiscoveryClaimRecord{
		ClaimID: claimID, SessionID: "sess_dual", CodeName: "code", Status: ClaimCandidate,
		EvidenceTier: "T1_VERIFIED", CredibilityTier: "L4",
		ArtifactSHA256: artifactSha, GatesDigest: gatesDigest, Gates0To6Passed: true,
	}
	if err := TransitionDiscoveryClaim(rec, ClaimVerified, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := TransitionDiscoveryClaim(rec, ClaimClaimed, pubHex, sigHex, "", dual); err != nil {
		t.Fatalf("valid dual claim transition failed: %v", err)
	}
	if rec.MLDSAPubkeyHex != mlPubHex || rec.OperatorDualSignature == nil {
		t.Fatalf("dual fields not stored: %+v", rec)
	}
	if err := VerifyDiscoveryClaimRecordSignoff(rec); err != nil {
		t.Fatalf("stored dual record must verify: %v", err)
	}
	// Tampered dual signature refuses.
	bad := *rec
	badEnv := *rec.OperatorDualSignature
	badEnv.Kid = "other"
	bad.OperatorDualSignature = &badEnv
	if err := VerifyDiscoveryClaimRecordSignoff(&bad); err == nil {
		t.Fatal("tampered dual discovery claim must refuse")
	}
	// Incomplete dual metadata refuses at transition.
	rec2 := &DiscoveryClaimRecord{
		ClaimID: "dc_inc", SessionID: "sess_dual", CodeName: "code", Status: ClaimCandidate,
		ArtifactSHA256: "a", GatesDigest: "g", Gates0To6Passed: true,
	}
	_ = TransitionDiscoveryClaim(rec2, ClaimVerified, "", "", "")
	incomplete := DiscoveryClaimSignoff{Kid: kid}
	if err := TransitionDiscoveryClaim(rec2, ClaimClaimed, pubHex, sigHex, "", incomplete); err == nil {
		t.Fatal("incomplete dual metadata must refuse")
	}
	// Legacy Ed25519-only flow remains valid.
	rec3 := &DiscoveryClaimRecord{
		ClaimID: claimID, SessionID: "sess_dual", CodeName: "code", Status: ClaimCandidate,
		ArtifactSHA256: artifactSha, GatesDigest: gatesDigest, Gates0To6Passed: true,
	}
	_ = TransitionDiscoveryClaim(rec3, ClaimVerified, "", "", "")
	if err := TransitionDiscoveryClaim(rec3, ClaimClaimed, pubHex, sigHex, ""); err != nil {
		t.Fatalf("legacy Ed25519 discovery claim must pass: %v", err)
	}
	if rec3.OperatorDualSignature != nil {
		t.Fatal("legacy transition must not invent dual metadata")
	}
}
