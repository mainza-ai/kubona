package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestExperimentExportIncludesCampaignJobsAndPayloadDigest(t *testing.T) {
	srv, l, cleanup := replanHookTestServer(t, "test_experiment_export.db")
	defer cleanup()
	sess, err := srv.sessionMgr.CreateSession("export drill", 50, "")
	if err != nil {
		t.Fatal(err)
	}
	state, err := agents.BuildCampaignProposal(context.Background(), sess.ID, "H2 ground state VQE", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	stateBytes, _ := json.Marshal(state)
	if err := l.SaveCampaignStateWithTrigger(sess.ID, stateBytes, "session-create"); err != nil {
		t.Fatal(err)
	}
	result := `{"success":true,"kind":"spin_chain","result_version":"experiment-result-v1","model":"tfim","n_sites":4,"energy":-3.2,"energy_exact":-3.21,"uncertainty":0.004,"gap":0.8,"claimable":false,"measured":true}`
	if _, err := srv.jobRunner.AdoptExternalJob(sess.ID, "job-export-1", "spin_chain", []byte(result)); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sess.ID+"/experiment-export", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("export status %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK      bool `json:"ok"`
		Payload struct {
			ExportVersion string `json:"export_version"`
			Campaign      any    `json:"campaign"`
			Jobs          []struct {
				JobID        string `json:"job_id"`
				ResultSHA256 string `json:"result_sha256"`
			} `json:"jobs"`
		} `json:"payload"`
		Envelope struct {
			PayloadSHA256 string `json:"payload_sha256"`
			Signed        bool   `json:"signed"`
		} `json:"envelope"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Payload.ExportVersion != "experiment-export-v1" || len(out.Payload.Jobs) != 1 {
		t.Fatalf("export payload wrong: %+v", out)
	}
	if out.Payload.Jobs[0].JobID != "job-export-1" || out.Payload.Jobs[0].ResultSHA256 == "" {
		t.Fatalf("export job wrong: %+v", out.Payload.Jobs[0])
	}
	if out.Envelope.PayloadSHA256 == "" {
		t.Fatal("payload digest missing")
	}
	if out.Payload.Campaign == nil {
		t.Fatal("campaign must be included")
	}
}

func TestExperimentExportEncryptedHybridEnvelopeAndDualSignature(t *testing.T) {
	srv, l, cleanup := replanHookTestServer(t, "test_experiment_export_enc.db")
	defer cleanup()
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	sess, err := srv.sessionMgr.CreateSession("export encrypted drill", 50, "")
	if err != nil {
		t.Fatal(err)
	}
	state, err := agents.BuildCampaignProposal(context.Background(), sess.ID, "H2 ground state VQE", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	stateBytes, _ := json.Marshal(state)
	if err := l.SaveCampaignStateWithTrigger(sess.ID, stateBytes, "session-create"); err != nil {
		t.Fatal(err)
	}
	result := `{"success":true,"kind":"spin_chain","result_version":"experiment-result-v1","model":"tfim","n_sites":4,"energy":-3.2,"measured":true}`
	if _, err := srv.jobRunner.AdoptExternalJob(sess.ID, "job-export-enc-1", "spin_chain", []byte(result)); err != nil {
		t.Fatal(err)
	}
	// GET export now carries dual signature metadata as well.
	getReq := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sess.ID+"/experiment-export", nil)
	getW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(getW, getReq)
	if getW.Code != http.StatusOK || !strings.Contains(getW.Body.String(), `"dual_signed":true`) {
		t.Fatalf("GET export dual signing missing: %d %s", getW.Code, getW.Body.String())
	}

	recipient, err := kcrypto.GenerateRecipientKey("export-recipient-1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"recipient": recipient.Public()})
	req := httptest.NewRequest(http.MethodPost, "/api/sessions/"+sess.ID+"/experiment-export", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST encrypted export = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		OK        bool             `json:"ok"`
		Encrypted bool             `json:"encrypted"`
		Envelope  kcrypto.Envelope `json:"envelope"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || !resp.Encrypted || resp.Envelope.KEM != "X25519+ML-KEM-768" || resp.Envelope.KDF != "HKDF-SHA384" {
		t.Fatalf("encrypted response wrong: %s", w.Body.String())
	}
	plain, err := kcrypto.OpenEnvelope(&resp.Envelope, recipient)
	if err != nil {
		t.Fatalf("recipient decrypt failed: %v", err)
	}
	var wrapper struct {
		ExportVersion string                     `json:"export_version"`
		Payload       json.RawMessage            `json:"payload"`
		PayloadSHA256 string                     `json:"payload_sha256"`
		Signature     *kcrypto.SignatureEnvelope `json:"signature"`
	}
	if err := json.Unmarshal(plain, &wrapper); err != nil {
		t.Fatal(err)
	}
	if wrapper.ExportVersion != "experiment-export-v2" || len(wrapper.Payload) == 0 || wrapper.Signature == nil {
		t.Fatalf("decrypted wrapper incomplete: %s", string(plain))
	}
	pub := srv.signerPubKey
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(srv.signerPrivKey.Seed())
	if err != nil {
		t.Fatal(err)
	}
	if err := kcrypto.VerifyDual(wrapper.Signature, wrapper.Payload, pub, mlPriv.PublicKey()); err != nil {
		t.Fatalf("dual signature over decrypted payload failed: %v", err)
	}
	// Wrong recipient cannot decrypt; tampering fails.
	other, _ := kcrypto.GenerateRecipientKey("other")
	if _, err := kcrypto.OpenEnvelope(&resp.Envelope, other); err == nil {
		t.Fatal("wrong recipient must fail decrypt")
	}
	var evCount int
	if err := l.DB().QueryRow(`SELECT COUNT(*) FROM ledger_events WHERE event_type='experiment_exported' AND session_id=?`, sess.ID).Scan(&evCount); err != nil || evCount != 2 {
		t.Fatalf("expected 2 export events, got %d err=%v", evCount, err)
	}
}
