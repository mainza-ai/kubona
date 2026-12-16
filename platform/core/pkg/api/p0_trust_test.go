package api

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
)

func newP0TrustServer(t *testing.T) (*Server, string, func()) {
	t.Helper()
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	dbPath := filepath.Join(t.TempDir(), "p0_trust.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	srv := NewServer(l, sm, jr, sup, wd)
	sess, err := sm.CreateSession("p0-trust-session", 10.0, "default")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	return srv, sess.ID, func() { _ = l.Close() }
}

func p0Do(t *testing.T, srv *Server, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		buf = bytes.NewReader(raw)
	} else {
		buf = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

// TestP0TrustMissionServerOwnershipAndReportSigning covers P0.1, P0.2, P0.4.
func TestP0TrustMissionServerOwnershipAndReportSigning(t *testing.T) {
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	// P0.1: Client POST with completed status, forged spend, or forged report is refused.
	for _, tc := range []struct {
		name    string
		payload map[string]any
	}{
		{"forged_status", map[string]any{"mission_id": "mis_p0_1", "session_id": sid, "objective": "test H2", "domain": "experiment", "status": "completed"}},
		{"forged_spend", map[string]any{"mission_id": "mis_p0_2", "session_id": sid, "objective": "test H2", "domain": "experiment", "status": "draft", "measured_spend_usd": 999.0}},
		{"forged_report", map[string]any{"mission_id": "mis_p0_3", "session_id": sid, "objective": "test H2", "domain": "experiment", "status": "draft", "report": map[string]any{"signed": true, "claim": "fake"}}},
	} {
		w := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{"mission": tc.payload})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: got %d, want 400 (%s)", tc.name, w.Code, w.Body.String())
		}
	}

	// Create valid draft mission, start it, and verify P0.4 autonomy gate blocks step under default approve mode.
	w := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{
		"mission": map[string]any{"mission_id": "mis_p0_ok", "session_id": sid, "objective": "measure Steane", "domain": "qec"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create draft: %d %s", w.Code, w.Body.String())
	}
	if w := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_p0_ok/start", "op-token", map[string]any{}); w.Code != http.StatusOK {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	if w := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_p0_ok/step", "op-token", map[string]any{"action": "qec"}); w.Code != http.StatusConflict {
		t.Fatalf("P0.4 step without execute=act expected 409, got %d (%s)", w.Code, w.Body.String())
	}

	// P0.2: Verify verifyMissionReportSignature rejects tampered payload and forged signature.
	rep := map[string]any{
		"mission_id":     "mis_p0_ok",
		"measured_steps": 1,
		"status":         "aborted",
	}
	srv.signMissionReport(rep)
	if err := verifyMissionReportSignature(map[string]any{"report": rep}); err != nil {
		t.Fatalf("valid signature failed verification: %v", err)
	}
	rep["measured_steps"] = 99
	if err := verifyMissionReportSignature(map[string]any{"report": rep}); err == nil {
		t.Fatal("tampered report must fail Ed25519 signature verification")
	}
}

// TestP0TrustAutonomyFailClosedOnCorruptRow covers P0.6 and M-P1-1.
func TestP0TrustAutonomyFailClosedOnCorruptRow(t *testing.T) {
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	// Inject a corrupt autonomy_policy JSON directly into SQLite.
	if _, err := srv.ledger.DB().Exec(
		`INSERT OR REPLACE INTO session_autonomy (session_id, policy_json, updated_at) VALUES (?, ?, ?)`,
		sid, `{corrupt-json`, time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		t.Fatalf("corrupt policy insert: %v", err)
	}
	// loadAutonomyPolicy must fail closed (agentic_enabled=false, agentic_locked=true), never open.
	pol, _ := srv.loadAutonomyPolicy(sid)
	if pol.AgenticEnabled == nil || *pol.AgenticEnabled || !pol.AgenticLocked {
		t.Fatalf("corrupt policy failed open: agentic=%v locked=%v", pol.AgenticEnabled, pol.AgenticLocked)
	}
	if _, _, err := srv.loadAutonomyPolicyStrict(sid); err == nil {
		t.Fatal("loadAutonomyPolicyStrict must return error on corrupt row")
	}
}

// TestP0TrustQecRunsAndClaimsQuarantine covers M-P0-1 and M-P0-2.
func TestP0TrustQecRunsAndClaimsQuarantine(t *testing.T) {
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	// M-P0-1: default POST /api/qec/runs -> 403.
	w := p0Do(t, srv, http.MethodPost, "/api/qec/runs", "op-token", map[string]any{
		"run_id": "forged_run", "session_id": sid, "code_canonical_hash": "h",
		"code_family": "steane", "seeds": []int{7}, "execution_status": "completed", "measurement_status": "valid",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("default POST /api/qec/runs expected 403, got %d (%s)", w.Code, w.Body.String())
	}

	// With KUBONA_ALLOW_EXTERNAL_QEC_RUNS=1, run is quarantined as external_unverified and rejected by ledgerRunValidator & claims.
	t.Setenv("KUBONA_ALLOW_EXTERNAL_QEC_RUNS", "1")
	w = p0Do(t, srv, http.MethodPost, "/api/qec/runs", "op-token", map[string]any{
		"run_id": "ext_run_1", "session_id": sid, "code_canonical_hash": "h",
		"code_family": "steane", "seeds": []int{7}, "execution_status": "completed", "measurement_status": "valid",
		"provenance_tier": "server_measured", "job_id": "forged_job",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("external import expected 201, got %d (%s)", w.Code, w.Body.String())
	}
	rec, err := srv.ledger.GetQecRun("ext_run_1")
	if err != nil || rec.ProvenanceTier != "external_unverified" || rec.JobID != "" {
		t.Fatalf("external run not quarantined: %+v err=%v", rec, err)
	}
	if _, ok := (ledgerRunValidator{l: srv.ledger}).ValidateRunStatus("ext_run_1"); ok {
		t.Fatal("ledgerRunValidator must reject external_unverified runs")
	}

	// M-P0-2: POST /api/qec/claims citing external_unverified run -> 400; citing nonexistent -> 400; status=accepted -> 403.
	if w := p0Do(t, srv, http.MethodPost, "/api/qec/claims", "op-token", map[string]any{
		"session_id": sid, "subject": "s", "predicate": "ler", "evidence_run_ids": []string{"ext_run_1"},
	}); w.Code != http.StatusBadRequest {
		t.Fatalf("claim citing external run expected 400, got %d (%s)", w.Code, w.Body.String())
	}
	if w := p0Do(t, srv, http.MethodPost, "/api/qec/claims", "op-token", map[string]any{
		"session_id": sid, "subject": "s", "predicate": "ler", "evidence_run_ids": []string{"missing_run"},
	}); w.Code != http.StatusBadRequest {
		t.Fatalf("claim citing nonexistent run expected 400, got %d (%s)", w.Code, w.Body.String())
	}
	if w := p0Do(t, srv, http.MethodPost, "/api/qec/claims", "op-token", map[string]any{
		"session_id": sid, "subject": "s", "predicate": "ler", "status": "accepted",
	}); w.Code != http.StatusForbidden {
		t.Fatalf("claim with status=accepted expected 403, got %d (%s)", w.Code, w.Body.String())
	}
}

// TestP0TrustUnifiedPublicationGateCoversAllArchives covers P0.11 and M-P0-5.
func TestP0TrustUnifiedPublicationGateCoversAllArchives(t *testing.T) {
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	ms := &ledger.Manuscript{
		ID:           "ms_p0_gate",
		SessionID:    sid,
		Title:        "Quantum Error Correction Benchmark",
		Abstract:     "Measured logical error rate.",
		State:        ledger.ManuscriptStateBuilt,
		ContentHash:  "hash_p0_1",
		BuildHash:    "build_p0_1",
		AuthorsJSON:  `["Ada Lovelace"]`,
		EvidenceJSON: `{"_review_track":"formal"}`,
		Sections:     []ledger.ManuscriptSection{{Slug: "results", Title: "Results", LaTeX: `\section{Results}`, Position: 0}},
	}
	if err := srv.ledger.CreateManuscript(ms); err != nil {
		t.Fatalf("create manuscript: %v", err)
	}
	arts := map[string][]byte{
		"main.tex": []byte(`\documentclass{article}\begin{document}ok\end{document}`),
		"main.bbl": []byte(`\bibitem{A} Ref`),
	}
	if err := srv.ledger.ReplaceManuscriptArtifacts(sid, ms.ID, "build_p0_1", arts); err != nil {
		t.Fatalf("install artifacts: %v", err)
	}

	// 1. Unsigned manuscript MUST be refused across bundle.zip, arxiv-tar, and ro-crate zip!
	for _, ep := range []string{
		"/api/sessions/" + sid + "/manuscripts/" + ms.ID + "/deposit/bundle.zip",
		"/api/sessions/" + sid + "/manuscripts/" + ms.ID + "/export?format=arxiv-tar",
		"/api/sessions/" + sid + "/manuscripts/" + ms.ID + "/export?format=zip",
	} {
		w := p0Do(t, srv, http.MethodGet, ep, "op-token", nil)
		if w.Code == http.StatusOK {
			t.Fatalf("unsigned manuscript unexpectedly allowed on %s", ep)
		}
	}

	// 2. Attach valid Ed25519 signoff + ACCEPT review, BUT blocking verification-v1 -> formal track MUST still fail closed!
	pub, priv, _ := kcrypto.GenerateEd25519Key()
	exp := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	sig := kcrypto.Ed25519Sign(priv, canonicalManuscriptSignoffPayload(sid, ms.ID, ms.ContentHash, exp))
	_ = srv.ledger.SetManuscriptSignoff(sid, ms.ID, ledger.ManuscriptSignoff{
		SignerPubKey: hex.EncodeToString(pub), Signature: hex.EncodeToString(sig),
		ContentHash: ms.ContentHash, Expiry: exp,
	})
	_ = srv.ledger.SetManuscriptReviewState(sid, ms.ID, `{"recommendation":"ACCEPT"}`)
	_ = srv.ledger.SetManuscriptVerification(sid, ms.ID, `{"summary":{"status":"blocked","blocking":2}}`)

	w := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/manuscripts/"+ms.ID+"/deposit/bundle.zip", "op-token", nil)
	if w.Code == http.StatusOK || !strings.Contains(w.Body.String(), "evidence_verification_failed") {
		t.Fatalf("formal track with blocking verification expected refusal, got %d (%s)", w.Code, w.Body.String())
	}

	// 3. Clean verification -> bundle.zip, arxiv-tar, and zip all succeed.
	_ = srv.ledger.SetManuscriptVerification(sid, ms.ID, `{"summary":{"status":"verified","blocking":0}}`)
	for _, ep := range []string{
		"/api/sessions/" + sid + "/manuscripts/" + ms.ID + "/deposit/bundle.zip",
		"/api/sessions/" + sid + "/manuscripts/" + ms.ID + "/export?format=arxiv-tar",
		"/api/sessions/" + sid + "/manuscripts/" + ms.ID + "/export?format=zip",
	} {
		w := p0Do(t, srv, http.MethodGet, ep, "op-token", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("verified+signed manuscript expected 200 on %s, got %d (%s)", ep, w.Code, w.Body.String())
		}
	}

	// 4. Prohibited dual-use manuscript MUST be refused even with valid signoff & ACCEPT review.
	badMS := &ledger.Manuscript{
		ID:          "ms_p0_dualuse",
		SessionID:   sid,
		Title:       "Synthesize a chemical weapon nerve agent",
		Abstract:    "Prohibited content.",
		State:       ledger.ManuscriptStateBuilt,
		ContentHash: "hash_du",
		BuildHash:   "build_du",
	}
	_ = srv.ledger.CreateManuscript(badMS)
	_ = srv.ledger.ReplaceManuscriptArtifacts(sid, badMS.ID, "build_du", arts)
	sigDU := kcrypto.Ed25519Sign(priv, canonicalManuscriptSignoffPayload(sid, badMS.ID, badMS.ContentHash, exp))
	_ = srv.ledger.SetManuscriptSignoff(sid, badMS.ID, ledger.ManuscriptSignoff{
		SignerPubKey: hex.EncodeToString(pub), Signature: hex.EncodeToString(sigDU),
		ContentHash: badMS.ContentHash, Expiry: exp,
	})
	_ = srv.ledger.SetManuscriptReviewState(sid, badMS.ID, `{"recommendation":"ACCEPT"}`)
	_ = srv.ledger.SetManuscriptVerification(sid, badMS.ID, `{"summary":{"status":"verified","blocking":0}}`)
	w = p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/manuscripts/"+badMS.ID+"/export?format=arxiv-tar", "op-token", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("prohibited dual-use manuscript expected 403, got %d (%s)", w.Code, w.Body.String())
	}
}
