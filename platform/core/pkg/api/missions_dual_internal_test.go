package api

import (
	"encoding/json"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestMissionReportDualSigningAndLegacyVerification(t *testing.T) {
	_, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{signerPrivKey: priv}
	rep := map[string]any{"mission_id": "mis_dual", "status": "completed", "measured_steps": 2}
	srv.signMissionReport(rep)
	if rep["mldsa_pubkey_hex"] == nil || rep["dual_signature"] == nil || rep["kid"] == nil {
		t.Fatalf("signed mission report must carry dual metadata: %v", rep)
	}
	if err := verifyMissionReportSignature(map[string]any{"report": rep}); err != nil {
		t.Fatalf("valid dual mission report must verify: %v", err)
	}
	// Verify the JSON-roundtripped form as stored/returned over HTTP.
	wire := map[string]any(rep)
	rawWire, _ := json.Marshal(wire)
	var wireRep map[string]any
	if err := json.Unmarshal(rawWire, &wireRep); err != nil {
		t.Fatal(err)
	}
	if err := verifyMissionReportSignature(map[string]any{"report": wireRep}); err != nil {
		t.Fatalf("roundtripped dual mission report must verify: %v", err)
	}
	// Tampered dual envelope refuses.
	rawDual, ok := wireRep["dual_signature"].(map[string]any)
	if !ok {
		t.Fatalf("dual_signature type = %T", wireRep["dual_signature"])
	}
	sigs, ok := rawDual["sigs"].(map[string]any)
	if !ok {
		t.Fatalf("dual sigs type = %T", rawDual["sigs"])
	}
	orig := sigs[kcrypto.AlgMLDSA65]
	sigs[kcrypto.AlgMLDSA65] = "AAAA"
	if err := verifyMissionReportSignature(map[string]any{"report": wireRep}); err == nil {
		t.Fatal("tampered mission report dual signature must refuse")
	}
	sigs[kcrypto.AlgMLDSA65] = orig
	// Incomplete dual metadata refuses.
	wireRep["kid"] = ""
	if err := verifyMissionReportSignature(map[string]any{"report": wireRep}); err == nil {
		t.Fatal("incomplete dual mission report metadata must refuse")
	}
	// Legacy Ed25519-only report remains verifiable.
	legacyRep := map[string]any{"mission_id": "mis_legacy", "status": "completed"}
	material := []byte(`{"mission_id":"mis_legacy","status":"completed"}`)
	sig, _ := kcrypto.SignEd25519(priv, material)
	pubHex, _ := kcrypto.Ed25519PublicKeyHex(priv)
	legacyRep["signed"] = true
	legacyRep["signer_pubkey_hex"] = pubHex
	legacyRep["signature_hex"] = hexEncode(sig)
	if err := verifyMissionReportSignature(map[string]any{"report": legacyRep}); err != nil {
		t.Fatalf("legacy Ed25519 mission report must verify: %v", err)
	}
}

func hexEncode(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = digits[v>>4]
		out[i*2+1] = digits[v&0x0f]
	}
	return string(out)
}
