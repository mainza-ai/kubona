package api_test

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestChemistryPublicationBuildVerifyRoutesForward(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "chem-test-token")
	fake := &fakeChemBridge{}
	srv, _ := setupChemDrill(t, fake)
	h := srv.Handler()

	fake.runJSON = `{"success":true,"kind":"chemistry_publication_build","bundle":{"schema":"kubona.chemistry.publication_bundle/v1","bundle_sha256":"` + strings.Repeat("d", 64) + `"},"bundle_sha256":"` + strings.Repeat("d", 64) + `"}`
	w := httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/publication/build",
		`{"result":{"success":true},"problem":{"schema":"kubona.chemistry.problem/v1"},"title":"H2 bundle"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("publication build = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(fake.lastSpec, `"kind":"chemistry_publication_build"`) || !strings.Contains(fake.lastSpec, `"title":"H2 bundle"`) {
		t.Fatalf("publication build spec missing fields: %s", fake.lastSpec)
	}
	// Missing result/problem refuses before dispatch.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/publication/build", `{"title":"x"}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("incomplete build must 400, got %d", w.Code)
	}
	// Verify forwards bundle.
	fake.runJSON = `{"success":true,"kind":"chemistry_publication_verify","ok":true,"verified":true,"bundle_sha256":"` + strings.Repeat("d", 64) + `","signed":false}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/publication/verify",
		`{"bundle":{"schema":"kubona.chemistry.publication_bundle/v1","bundle_sha256":"`+strings.Repeat("d", 64)+`"}}`))
	if w.Code != http.StatusOK || !strings.Contains(fake.lastSpec, `"kind":"chemistry_publication_verify"`) {
		t.Fatalf("publication verify = %d %s spec=%s", w.Code, w.Body.String(), fake.lastSpec)
	}
	// Tampered bundle verification refusal maps to 409.
	fake.runJSON = `{"success":false,"kind":"chemistry_publication_verify","error_code":"bundle_hash_mismatch","error":"bundle_sha256 mismatch"}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/publication/verify", `{"bundle":{"bundle_sha256":"bad"}}`))
	if w.Code != http.StatusConflict {
		t.Fatalf("bundle mismatch must map 409, got %d: %s", w.Code, w.Body.String())
	}
	// Verify requires a bundle/signed_bundle object.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/publication/verify", `{}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty verify must 400, got %d", w.Code)
	}
}

func TestChemistryPublicationSignUsesServerDualSignerAndLedger(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "chem-test-token")
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	fake := &fakeChemBridge{}
	srv, l := setupChemDrill(t, fake)
	h := srv.Handler()
	sha := strings.Repeat("e", 64)
	fake.runJSON = `{"success":true,"kind":"chemistry_publication_verify","ok":true,"verified":true,"bundle_sha256":"` + sha + `","signed":false}`
	body := `{"bundle":{"schema":"kubona.chemistry.publication_bundle/v1","bundle_sha256":"` + sha + `","sections":{}}}`
	w := httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/publication/sign", body))
	if w.Code != http.StatusOK {
		t.Fatalf("publication sign = %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		Success     bool                      `json:"success"`
		Kind        string                    `json:"kind"`
		BundleSHA   string                    `json:"bundle_sha256"`
		Domain      string                    `json:"signature_domain"`
		SignerEdHex string                    `json:"signer_ed25519_pubkey_hex"`
		SignerMLHex string                    `json:"signer_mldsa65_pubkey_hex"`
		Kid         string                    `json:"kid"`
		Signature   kcrypto.SignatureEnvelope `json:"signature"`
		Signed      map[string]any            `json:"signed_bundle"`
		EventID     int64                     `json:"ledger_event_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("sign response not JSON: %v (%s)", err, w.Body.String())
	}
	if !out.Success || out.Kind != "chemistry_signed_publication_bundle" || out.BundleSHA != sha || out.EventID == 0 {
		t.Fatalf("unexpected sign response: %s", w.Body.String())
	}
	edPub, err := hex.DecodeString(out.SignerEdHex)
	if err != nil {
		t.Fatalf("bad Ed25519 pubkey hex: %v", err)
	}
	mlPub, err := hex.DecodeString(out.SignerMLHex)
	if err != nil {
		t.Fatalf("bad ML-DSA pubkey hex: %v", err)
	}
	if out.Domain != "kubona.chemistry.publication.v1:"+out.SignerMLHex {
		t.Fatalf("domain does not bind ML-DSA key: %s", out.Domain)
	}
	payload := []byte("kubona:chemistry_publication:v1:" + sha)
	if err := kcrypto.VerifyDualEnvelopeRaw(&out.Signature, payload, edPub, mlPub); err != nil {
		t.Fatalf("returned dual signature invalid: %v", err)
	}
	// Tampered payload must fail verification.
	if err := kcrypto.VerifyDualEnvelopeRaw(&out.Signature, []byte("kubona:chemistry_publication:v1:"+strings.Repeat("f", 64)), edPub, mlPub); err == nil {
		t.Fatal("signature verified over tampered bundle hash")
	}
	// Signed envelope is wired and carries the signature/keys.
	if out.Signed["schema"] != "kubona.chemistry.signed_publication_bundle/v1" || out.Signed["bundle_sha256"] != sha {
		t.Fatalf("signed bundle envelope malformed: %+v", out.Signed)
	}
	events, err := l.GetRecentEvents("chemistry-publication", 10)
	if err != nil {
		t.Fatalf("ledger read failed: %v", err)
	}
	found := false
	for _, ev := range events {
		if ev.EventType == "chemistry_publication_signed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("chemistry_publication_signed ledger event missing")
	}
	// Lab session (non-operator) must be refused before bridge dispatch.
	pub, priv, _ := kcrypto.GenerateEd25519Key()
	pubHex := hex.EncodeToString(pub)
	authTestSetup(t, srv, pubHex)
	nonce, _ := authChallenge(t, srv)
	loginW, cookie := authLogin(t, srv, "lab-auth", pubHex, priv, nonce)
	if loginW.Code != http.StatusOK || cookie == "" {
		t.Fatalf("lab login failed: %d %s", loginW.Code, loginW.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, "/api/chemistry/publication/sign", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookie})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("lab session sign must 403, got %d: %s", w.Code, w.Body.String())
	}
}
