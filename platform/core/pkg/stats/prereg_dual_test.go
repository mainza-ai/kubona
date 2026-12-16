package stats

import (
	"encoding/hex"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestPreregistrationDualSigningAndLegacyVerification(t *testing.T) {
	_, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	p := &Preregistration{
		ID: "prereg_dual", SessionID: "sess-1",
		PrimaryEndpoint: "logical_error_rate", NullHypothesis: "no advantage",
		AlphaBudget: 0.05, SampleSizeRule: "fixed", StopRule: "fixed",
		ProtocolSpec: map[string]any{"shots": float64(1024)},
	}
	if err := SignPreregistration(p, priv); err != nil {
		t.Fatal(err)
	}
	if !VerifyPreregistrationSignature(*p) {
		t.Fatal("valid dual preregistration must verify")
	}
	if p.MLDSAPubkeyHex == "" || p.DualSignature == nil || p.Kid == "" {
		t.Fatalf("dual metadata missing: %+v", p)
	}
	// Tampered dual signature refuses.
	bad := *p
	env := *p.DualSignature
	env.Kid = "other"
	bad.DualSignature = &env
	if VerifyPreregistrationSignature(bad) {
		t.Fatal("tampered preregistration dual signature must refuse")
	}
	// Incomplete dual metadata refuses.
	inc := *p
	inc.MLDSAPubkeyHex = ""
	if VerifyPreregistrationSignature(inc) {
		t.Fatal("incomplete preregistration dual metadata must refuse")
	}
	// Legacy Ed25519-only preregistration remains valid.
	pub := priv.Public().(kcrypto.Ed25519PublicKey)
	msg := []byte("kubona:prereg:v1:" + p.SessionID + ":" + p.ID + ":" + p.SpecHash + ":" + p.CommittedAt)
	sig, _ := kcrypto.SignEd25519(priv, msg)
	legacy := *p
	legacy.Alg, legacy.Kid, legacy.MLDSAPubkeyHex, legacy.DualSignature = nil, "", "", nil
	legacy.SignerPubkeyHex = hex.EncodeToString(pub)
	legacy.SignatureHex = hex.EncodeToString(sig)
	if !VerifyPreregistrationSignature(legacy) {
		t.Fatal("legacy Ed25519 preregistration must verify")
	}
	// Tampered spec hash refuses.
	legacy.SpecHash = "00"
	if VerifyPreregistrationSignature(legacy) {
		t.Fatal("tampered preregistration spec must refuse")
	}
}
