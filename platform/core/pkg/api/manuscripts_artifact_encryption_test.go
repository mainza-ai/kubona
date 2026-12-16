package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestServerStoresManuscriptArtifactsHybridEncryptedAtRest(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{"build": true})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var detail struct {
		Manuscript struct {
			ID string `json:"id"`
		} `json:"manuscript"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	var encoding, kid string
	var plainSize int
	if err := srv.Ledger().DB().QueryRow(`SELECT content, encoding, kid, plain_size FROM manuscript_artifacts
		WHERE manuscript_id = ? AND name = ?`, detail.Manuscript.ID, "main.pdf").Scan(&raw, &encoding, &kid, &plainSize); err != nil {
		t.Fatal(err)
	}
	if encoding != ledger.ArtifactEncodingHybridEnvelopeV1 || kid == "" || plainSize != len("%PDF-1.4 fake") {
		t.Fatalf("stored metadata encoding=%q kid=%q plain_size=%d", encoding, kid, plainSize)
	}
	if strings.Contains(string(raw), "%PDF-1.4 fake") {
		t.Fatal("server stored manuscript artifact plaintext at rest")
	}
	var env kcrypto.Envelope
	if err := json.Unmarshal(raw, &env); err != nil || env.Type != "kubona.envelope" || env.V != 1 {
		t.Fatalf("stored artifact is not a hybrid envelope: %v %+v", err, env)
	}
	req := httptest.NewRequest(http.MethodGet,
		"/api/sessions/"+sid+"/manuscripts/"+detail.Manuscript.ID+"/artifacts/main.pdf", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "%PDF-1.4 fake" {
		t.Fatalf("download = %d %q", rec.Code, rec.Body.String())
	}
	// Mutating stored ciphertext must refuse rather than serve corrupted bytes.
	env.Ciphertext = "AAAA" + env.Ciphertext
	tampered, _ := json.Marshal(&env)
	if _, err := srv.Ledger().DB().Exec(`UPDATE manuscript_artifacts SET content = ? WHERE manuscript_id = ? AND name = ?`,
		tampered, detail.Manuscript.ID, "main.pdf"); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet,
		"/api/sessions/"+sid+"/manuscripts/"+detail.Manuscript.ID+"/artifacts/main.pdf", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("tampered artifact served 200: %q", rec.Body.String())
	}
}
