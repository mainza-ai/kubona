package api

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestWorkflowApprovalDualInternalAndLegacyVerification(t *testing.T) {
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{signerPubKey: pub, signerPrivKey: priv, reviewerKeyConfigured: true}
	token, payload, err := srv.signWorkflowApproval("sess-dual", "wf-hash", "operator", time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(strings.Split(token, ".")) != 3 {
		t.Fatalf("new workflow approval must be three-part dual-signed: %q", token)
	}
	got, err := srv.verifyWorkflowApproval(token, "sess-dual", "wf-hash")
	if err != nil || got.Kid == "" || len(got.Alg) != 2 {
		t.Fatalf("dual workflow approval verify failed: %+v %v", got, err)
	}
	// Tamper dual signature part -> refused.
	parts := strings.Split(token, ".")
	bad := parts[0] + "." + parts[1] + "." + parts[2][:len(parts[2])-2] + "AA"
	if _, err := srv.verifyWorkflowApproval(bad, "sess-dual", "wf-hash"); err == nil {
		t.Fatal("tampered dual workflow approval must refuse")
	}
	// Legacy two-part Ed25519 token without dual fields remains readable.
	legacyPayload := workflowApprovalPayload{
		Version: 1, SessionID: "sess-dual",
		WorkflowSHA256: payload.WorkflowSHA256, ExpiresAt: payload.ExpiresAt, ApprovedBy: payload.ApprovedBy,
	}
	raw, _ := json.Marshal(legacyPayload)
	sig, _ := kcrypto.SignEd25519(priv, raw)
	legacy := base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(sig)
	if _, err := srv.verifyWorkflowApproval(legacy, "sess-dual", "wf-hash"); err != nil {
		t.Fatalf("legacy two-part workflow approval must remain readable: %v", err)
	}
}
