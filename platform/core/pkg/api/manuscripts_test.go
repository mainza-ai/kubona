package api_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	"github.com/mainza-ai/kubona/core/pkg/api"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/experimentresult"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
	pb "github.com/mainza-ai/kubona/core/proto"
	"google.golang.org/grpc"
)

// fakeManuscriptBridge composes a deterministic draft from the request and,
// when asked, returns one PDF artifact. It never invents a verdict stronger
// than the evidence it was given, which is the contract under test.
type fakeManuscriptBridge struct {
	pb.QuantumBridgeServiceClient
	recommendation    string
	sectionLatex      string
	citationKeys      []string
	literature        []*pb.LiteratureRecord
	literatureErr     error
	literatureOutages map[string]string
	reverseSections   bool
	lastEvidence      map[string]any
	buildCalls        int
}

func (f *fakeManuscriptBridge) ComposeManuscript(_ context.Context, in *pb.ManuscriptRequest, _ ...grpc.CallOption) (*pb.ManuscriptResponse, error) {
	return f.compose(in)
}

func (f *fakeManuscriptBridge) compose(in *pb.ManuscriptRequest) (*pb.ManuscriptResponse, error) {
	var req struct {
		ManuscriptID string `json:"manuscript_id"`
		Title        string `json:"title"`
		Abstract     string `json:"abstract"`
		Build        bool   `json:"build"`
		Campaign     struct {
			Experiments []struct {
				JobID    string  `json:"job_id"`
				Energy   float64 `json:"energy"`
				Measured bool    `json:"measured"`
			} `json:"experiments"`
		} `json:"campaign"`
	}
	if err := json.Unmarshal([]byte(in.RequestJson), &req); err != nil {
		return &pb.ManuscriptResponse{Ok: false, ErrorCode: "invalid_request", ErrorMessage: err.Error()}, nil
	}
	var envelope struct {
		Evidence map[string]any `json:"evidence"`
	}
	_ = json.Unmarshal([]byte(in.RequestJson), &envelope)
	f.lastEvidence = envelope.Evidence
	title := req.Title
	if title == "" {
		title = "Composed manuscript"
	}
	abstract := req.Abstract
	if abstract == "" {
		abstract = "Composed from the stored campaign projection."
	}
	rec := f.recommendation
	if rec == "" {
		rec = "REVISE"
	}
	latex := f.sectionLatex
	if latex == "" {
		latex = "Measured rows only."
	}
	cites := make([]map[string]any, 0, len(f.citationKeys))
	for _, key := range f.citationKeys {
		cites = append(cites, map[string]any{"key": key, "title": key, "authors": "A", "year": "2024", "doi": ""})
	}
	sections := []map[string]any{
		{"slug": "results", "title": "Results", "latex": latex},
		{"slug": "methods", "title": "Methods", "latex": "Bridge-executed."},
	}
	if f.reverseSections {
		sections[0], sections[1] = sections[1], sections[0]
	}
	out := map[string]any{
		"ok":            true,
		"manuscript_id": req.ManuscriptID,
		"citations":     cites,
		"title":         title,
		"abstract":      abstract,
		"sections":      sections,
		"figure_sha256": map[string]string{},
		"review":        map[string]any{"recommendation": rec, "mean_score": 6.9, "hygiene": 4.0},
	}
	var artifacts []*pb.ManuscriptArtifact
	if req.Build {
		f.buildCalls++
		out["build"] = map[string]any{"build_hash": "build-hash-1", "pdf_sha256": "pdf-hash"}
		artifacts = append(artifacts,
			&pb.ManuscriptArtifact{
				Name: "main.pdf", Content: []byte("%PDF-1.4 fake"), Sha256: sha256HexTest([]byte("%PDF-1.4 fake")),
			},
			&pb.ManuscriptArtifact{
				Name: "sections/results.tex", Content: []byte("\\section{Results}"),
				Sha256: sha256HexTest([]byte("\\section{Results}")),
			},
		)
	}
	raw, _ := json.Marshal(out)
	return &pb.ManuscriptResponse{Ok: true, ResponseJson: string(raw), Artifacts: artifacts}, nil
}

func sha256HexTest(b []byte) string {
	sum := kcrypto.HashSHA256(b)
	return hex.EncodeToString(sum[:])
}

func setupManuscriptServer(t *testing.T, bridge pb.QuantumBridgeServiceClient) (*api.Server, func()) {
	t.Helper()
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	dbPath := filepath.Join(t.TempDir(), "manuscripts_api.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, bridge, 1)
	jr.Start()
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	srv := api.NewServer(l, sm, jr, sup, wd)
	return srv, func() {
		jr.Stop()
		l.Close()
		os.Remove(dbPath)
	}
}

func doJSON(t *testing.T, srv *api.Server, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

func seedCampaign(t *testing.T, srv *api.Server, sessionID string) {
	t.Helper()
	state := agents.CampaignState{
		SessionID:    sessionID,
		TargetSystem: "H2",
		Experiments: []agents.CampaignExperiment{{
			JobID: "job-1", Kind: "vqe", Energy: ptr(1.2), Measured: true, Backend: "aer",
		}},
		ResultReceipts: []agents.CampaignResultRef{{
			JobID: "job-1",
			Receipt: &experimentresult.Receipt{
				Algorithm: "ed25519", ResultSHA256: "abc123", Signed: true, Signature: "sig",
			},
		}},
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Ledger().SaveCampaignState(sessionID, raw); err != nil {
		t.Fatalf("save campaign: %v", err)
	}
}

func ptr(v float64) *float64 { return &v }

func createSession(t *testing.T, srv *api.Server, tenant string) string {
	t.Helper()
	if tenant != "default" {
		if _, err := srv.Ledger().DB().Exec(
			`INSERT OR IGNORE INTO tenants (id, display_name, created_at) VALUES (?, ?, ?)`,
			tenant, tenant, time.Now().UTC().Format(time.RFC3339)); err != nil {
			t.Fatalf("register tenant: %v", err)
		}
	}
	sess, err := srv.SessionManager().CreateSession("manuscript drill", 10, tenant)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	return sess.ID
}

func TestManuscriptRouteRequiresCampaignAndStoresDraft(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()

	sid := createSession(t, srv, "default")
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{})
	if w.Code != http.StatusConflict {
		t.Fatalf("no campaign = %d, want 409: %s", w.Code, w.Body.String())
	}

	seedCampaign(t, srv, sid)
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{
		"title": "Measured H2 results", "authors": []string{"Operator"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d, want 201: %s", w.Code, w.Body.String())
	}
	var created struct {
		Manuscript struct {
			ID          string `json:"id"`
			State       string `json:"state"`
			ContentHash string `json:"content_hash"`
			Sections    []struct {
				Slug string `json:"slug"`
			} `json:"sections"`
			Review struct {
				Recommendation string `json:"recommendation"`
			} `json:"review"`
			Artifacts []any `json:"artifacts"`
		} `json:"manuscript"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	ms := created.Manuscript
	if ms.ID == "" || ms.State != ledger.ManuscriptStateDraft || ms.ContentHash == "" {
		t.Fatalf("draft not stored: %+v", ms)
	}
	if len(ms.Sections) != 2 || ms.Review.Recommendation != "REVISE" {
		t.Fatalf("unexpected draft: %+v", ms)
	}
	if len(ms.Artifacts) != 0 {
		t.Fatalf("draft should not carry artifacts: %+v", ms.Artifacts)
	}

	// A second session cannot read it.
	other := createSession(t, srv, "other")
	w = doJSON(t, srv, http.MethodGet, "/api/sessions/"+other+"/manuscripts/"+ms.ID, "", nil)
	// The tenant gate may refuse before the existence lookup (401) or the
	// manuscript may be absent for that session (404). Either way the body
	// must not leak the draft.
	if w.Code != http.StatusUnauthorized && w.Code != http.StatusNotFound {
		t.Fatalf("cross-session read = %d, want 401/404", w.Code)
	}
	if strings.Contains(w.Body.String(), "Measured H2 results") {
		t.Fatal("cross-session read leaked the manuscript body")
	}
}

func TestManuscriptBuildSignoffAndDeposit(t *testing.T) {
	bridge := &fakeManuscriptBridge{recommendation: "ACCEPT"}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()

	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{
		"title": "Measured H2 results", "build": true,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create+build = %d: %s", w.Code, w.Body.String())
	}
	var detail struct {
		Manuscript struct {
			ID          string `json:"id"`
			ContentHash string `json:"content_hash"`
			State       string `json:"state"`
			BuildHash   string `json:"build_hash"`
			Artifacts   []struct {
				Name   string `json:"name"`
				SHA256 string `json:"sha256"`
			} `json:"artifacts"`
		} `json:"manuscript"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	ms := detail.Manuscript
	if ms.BuildHash != "build-hash-1" || len(ms.Artifacts) != 6 {
		t.Fatalf("build not installed: %+v", ms)
	}
	names := map[string]bool{}
	for _, a := range ms.Artifacts {
		names[a.Name] = true
	}
	if !names["main.pdf"] || !names["sections/results.tex"] ||
		!names["supplement/datasheet.json"] || !names["supplement/jobs.csv"] ||
		!names["supplement/environment.json"] || !names["supplement/completeness_report.json"] {
		t.Fatalf("artifact set = %+v", names)
	}

	// Artifact download carries the bytes and their recorded hash.
	req := httptest.NewRequest(http.MethodGet,
		"/api/sessions/"+sid+"/manuscripts/"+ms.ID+"/artifacts/main.pdf", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("artifact download = %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Kubona-SHA256") == "" {
		t.Fatal("artifact download lacks its hash header")
	}

	// Signoff requires the operator bearer.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+ms.ID+"/signoff", "",
		map[string]any{"content_hash": ms.ContentHash})
	if w.Code != http.StatusForbidden {
		t.Fatalf("anonymous signoff = %d, want 403", w.Code)
	}
	// Wrong hash refuses.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+ms.ID+"/signoff", "op-token",
		map[string]any{"content_hash": "not-the-hash"})
	if w.Code != http.StatusConflict {
		t.Fatalf("mismatched signoff = %d, want 409: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+ms.ID+"/signoff", "op-token",
		map[string]any{"content_hash": ms.ContentHash,
			"expiry": time.Now().UTC().Add(30 * 24 * time.Hour).Format(time.RFC3339)})
	if w.Code != http.StatusOK {
		t.Fatalf("signoff = %d: %s", w.Code, w.Body.String())
	}
	var signed struct {
		Manuscript struct {
			Signoff *struct {
				SignerPubKey string `json:"signer_pubkey_hex"`
				Signature    string `json:"signature_hex"`
				ContentHash  string `json:"content_hash"`
				Expiry       string `json:"expiry"`
			} `json:"signoff"`
		} `json:"manuscript"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &signed); err != nil {
		t.Fatal(err)
	}
	sig := signed.Manuscript.Signoff
	if sig == nil || sig.ContentHash != ms.ContentHash {
		t.Fatalf("signoff missing: %+v", sig)
	}
	pub, _ := hex.DecodeString(sig.SignerPubKey)
	signature, _ := hex.DecodeString(sig.Signature)
	payload := []byte("kubona:manuscript_signoff:v1:" + sid + ":" + ms.ID + ":" + ms.ContentHash + ":" + sig.Expiry)
	if !kcrypto.Ed25519Verify(pub, payload, signature) {
		t.Fatal("signoff signature does not verify over the canonical v1 payload")
	}

	// Deposit manifest is staged from built artifacts, never auto-published.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+ms.ID+"/deposit", "op-token", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("deposit = %d: %s", w.Code, w.Body.String())
	}
	var deposit struct {
		Manifest struct {
			State       string              `json:"state"`
			AutoPublish bool                `json:"auto_publish"`
			DOI         any                 `json:"doi"`
			Files       []map[string]string `json:"files"`
		} `json:"manifest"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &deposit); err != nil {
		t.Fatal(err)
	}
	if deposit.Manifest.State != "staged-needs-human-upload" || deposit.Manifest.AutoPublish || deposit.Manifest.DOI != nil {
		t.Fatalf("manifest is not a human-upload staging record: %+v", deposit.Manifest)
	}
	w = doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/manuscripts/"+ms.ID, "", nil)
	if !strings.Contains(w.Body.String(), `"state":"deposit_ready"`) {
		t.Fatalf("deposit did not mark the manuscript deposit_ready: %s", w.Body.String())
	}
}

func TestManuscriptDepositRefusesWithoutAcceptReview(t *testing.T) {
	bridge := &fakeManuscriptBridge{recommendation: "REVISE"}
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
			ID          string `json:"id"`
			ContentHash string `json:"content_hash"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &detail)
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+detail.Manuscript.ID+"/signoff", "op-token",
		map[string]any{"content_hash": detail.Manuscript.ContentHash})
	if w.Code != http.StatusOK {
		t.Fatalf("signoff = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+detail.Manuscript.ID+"/deposit", "op-token", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "review_not_accepted") {
		t.Fatalf("deposit with REVISE = %d %s", w.Code, w.Body.String())
	}
}

func TestManuscriptBuildRefusesChangedSource(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{"title": "draft"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var detail struct {
		Manuscript struct {
			ID string `json:"id"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &detail)

	// The stored campaign snapshot is unchanged, but a composer that now
	// returns different prose would produce a PDF the signoff does not
	// describe. That must refuse rather than silently rebuild.
	bridge.sectionLatex = "A different source."
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+detail.Manuscript.ID+"/build", "", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "source_changed") {
		t.Fatalf("changed source build = %d %s", w.Code, w.Body.String())
	}
}

func TestManuscriptSignoffRejectsPastExpiry(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d", w.Code)
	}
	var detail struct {
		Manuscript struct {
			ID          string `json:"id"`
			ContentHash string `json:"content_hash"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &detail)
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+detail.Manuscript.ID+"/signoff", "op-token",
		map[string]any{"content_hash": detail.Manuscript.ContentHash, "expiry": "2020-01-01T00:00:00Z"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "future") {
		t.Fatalf("past expiry = %d %s", w.Code, w.Body.String())
	}
}

func TestManuscriptArtifactDownloadAcceptsNestedProjectPaths(t *testing.T) {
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
	json.Unmarshal(w.Body.Bytes(), &detail)

	for _, path := range []string{
		"/api/sessions/" + sid + "/manuscripts/" + detail.Manuscript.ID + "/artifacts/sections/results.tex",
		"/api/sessions/" + sid + "/manuscripts/" + detail.Manuscript.ID + "/artifacts/sections%2Fresults.tex",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Results") {
			t.Fatalf("nested artifact %q = %d %q", path, rec.Code, rec.Body.String())
		}
	}

	for _, bad := range []string{"../secret", "sections/../secret", "/etc/passwd"} {
		req := httptest.NewRequest(http.MethodGet,
			"/api/sessions/"+sid+"/manuscripts/"+detail.Manuscript.ID+"/artifacts/"+bad, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		// net/http cleans the path before the handler (307/301); the cleaned
		// path is no longer an artifact route, so the only requirement is that
		// the traversal never yields artifact bytes.
		if rec.Code == http.StatusOK {
			t.Fatalf("traversal %q = 200 (%q)", bad, rec.Body.String())
		}
	}
}

func TestManuscriptStoresBridgeEffectiveCitationKeys(t *testing.T) {
	bridge := &fakeManuscriptBridge{citationKeys: []string{"10_1_x"}}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{
		"citations": []map[string]any{{"key": "10.1/x", "title": "T", "authors": "A", "year": "2024"}},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var detail struct {
		Manuscript struct {
			Citations []struct {
				Key string `json:"key"`
			} `json:"citations"`
			ContentHash string `json:"content_hash"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &detail)
	if len(detail.Manuscript.Citations) != 1 || detail.Manuscript.Citations[0].Key != "10_1_x" {
		t.Fatalf("stored citations = %+v", detail.Manuscript.Citations)
	}
}

func TestManuscriptWorkIsRateLimited(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	statuses := []int{}
	for i := 0; i < 6; i++ {
		w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{})
		statuses = append(statuses, w.Code)
		if w.Code == http.StatusTooManyRequests {
			break
		}
	}
	sawLimit := false
	for _, code := range statuses {
		if code == http.StatusTooManyRequests {
			sawLimit = true
		}
	}
	if !sawLimit {
		t.Fatalf("no rate limit after %v", statuses)
	}
}

func TestManuscriptHashCoversSectionOrder(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var detail struct {
		Manuscript struct {
			ID string `json:"id"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &detail)

	// Same text, same hashes, different order: the rendered document differs,
	// so the signoff hash must differ (and the build must refuse).
	bridge.reverseSections = true
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+detail.Manuscript.ID+"/build", "", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "source_changed") {
		t.Fatalf("reordered sections = %d %s", w.Code, w.Body.String())
	}
}

func TestManuscriptAnnotationsGateSignoff(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{"title": "review me"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var detail struct {
		Manuscript struct {
			ID          string `json:"id"`
			ContentHash string `json:"content_hash"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &detail)
	mid := detail.Manuscript.ID

	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/annotations", "",
		map[string]any{"anchor": "results", "body": "Explain the discrepancy."})
	if w.Code != http.StatusCreated {
		t.Fatalf("annotation = %d: %s", w.Code, w.Body.String())
	}
	var ann struct {
		Annotation struct {
			ID string `json:"id"`
		} `json:"annotation"`
	}
	json.Unmarshal(w.Body.Bytes(), &ann)

	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/signoff", "op-token",
		map[string]any{"content_hash": detail.Manuscript.ContentHash})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "annotations_open") {
		t.Fatalf("signoff with open note = %d %s", w.Code, w.Body.String())
	}

	w = doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/manuscripts/"+mid, "", nil)
	if !strings.Contains(w.Body.String(), `"open_annotations":1`) {
		t.Fatalf("detail open count missing: %s", w.Body.String())
	}

	w = doJSON(t, srv, http.MethodPatch,
		"/api/sessions/"+sid+"/manuscripts/"+mid+"/annotations/"+ann.Annotation.ID, "",
		map[string]any{"status": "addressed"})
	if w.Code != http.StatusOK {
		t.Fatalf("resolve = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/signoff", "op-token",
		map[string]any{"content_hash": detail.Manuscript.ContentHash})
	if w.Code != http.StatusOK {
		t.Fatalf("signoff after resolve = %d: %s", w.Code, w.Body.String())
	}

	// A second lab cannot read the notes.
	other := createSession(t, srv, "other")
	w = doJSON(t, srv, http.MethodGet, "/api/sessions/"+other+"/manuscripts/"+mid+"/annotations", "", nil)
	if w.Code == http.StatusOK {
		t.Fatalf("cross-tenant annotations = 200: %s", w.Body.String())
	}
}

func TestManuscriptCreateIsIdempotentByRequestID(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	body := map[string]any{"request_id": "ms-create-1", "title": "Once"}
	first := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", body)
	if first.Code != http.StatusCreated {
		t.Fatalf("first create = %d: %s", first.Code, first.Body.String())
	}
	second := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", body)
	if second.Code != http.StatusOK {
		t.Fatalf("replay = %d: %s", second.Code, second.Body.String())
	}
	var a, b struct {
		Manuscript struct {
			ID string `json:"id"`
		} `json:"manuscript"`
	}
	json.Unmarshal(first.Body.Bytes(), &a)
	json.Unmarshal(second.Body.Bytes(), &b)
	if a.Manuscript.ID == "" || a.Manuscript.ID != b.Manuscript.ID {
		t.Fatalf("replay created a second draft: %q vs %q", a.Manuscript.ID, b.Manuscript.ID)
	}
	list := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/manuscripts", "", nil)
	if !strings.Contains(list.Body.String(), `"id":"`+a.Manuscript.ID+`"`) || strings.Count(list.Body.String(), `"id":"`) != 1 {
		t.Fatalf("idempotent create persisted duplicates: %s", list.Body.String())
	}
}

func TestManuscriptDraftEditResetsReview(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{"title": "Before"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var detail struct {
		Manuscript struct {
			ID          string `json:"id"`
			ContentHash string `json:"content_hash"`
			Review      any    `json:"review"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &detail)
	mid := detail.Manuscript.ID

	w = doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/manuscripts/"+mid, "", map[string]any{
		"title": "After", "abstract": "Edited before review.",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("edit = %d: %s", w.Code, w.Body.String())
	}
	var edited struct {
		Manuscript struct {
			Title       string `json:"title"`
			ContentHash string `json:"content_hash"`
			Review      any    `json:"review"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &edited)
	if edited.Manuscript.Title != "After" || edited.Manuscript.ContentHash == detail.Manuscript.ContentHash {
		t.Fatalf("edit did not apply: %+v", edited.Manuscript)
	}
	if review, _ := edited.Manuscript.Review.(map[string]any); len(review) != 0 {
		t.Fatalf("edit left a stale review: %+v", review)
	}

	// After a review the draft is immutable.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/reviews", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("review = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/manuscripts/"+mid, "", map[string]any{"title": "Nope"})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "manuscript_immutable") {
		t.Fatalf("edit after review = %d %s", w.Code, w.Body.String())
	}
}

func TestScholarlyMetadataReopensReviewedDraftAndBuilds(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{"title": "Metadata Gate"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		Manuscript struct {
			ID string `json:"id"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &created)
	mid := created.Manuscript.ID

	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/reviews", "", nil); w.Code != http.StatusOK {
		t.Fatalf("review = %d: %s", w.Code, w.Body.String())
	}
	// A title-only edit is still refused after review.
	if w := doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/manuscripts/"+mid, "", map[string]any{"title": "Nope"}); w.Code != http.StatusConflict {
		t.Fatalf("title edit after review = %d: %s", w.Code, w.Body.String())
	}
	// A scholarly correction reopens the draft and clears stale review/artifacts.
	w = doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/manuscripts/"+mid, "", map[string]any{
		"scholarly": map[string]any{
			"affiliation": "Kubona Research", "corresponding_author": "Op <op@kubona.ai>",
			"competing_interests": "None", "funding": "Internal", "license": "CC-BY-4.0",
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("scholarly edit after review = %d: %s", w.Code, w.Body.String())
	}
	var detail struct {
		Manuscript struct {
			State       string         `json:"state"`
			Review      map[string]any `json:"review"`
			Signoff     any            `json:"signoff"`
			Artifacts   []any          `json:"artifacts"`
			ContentHash string         `json:"content_hash"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &detail)
	if detail.Manuscript.State != "draft" || len(detail.Manuscript.Review) != 0 ||
		detail.Manuscript.Signoff != nil || len(detail.Manuscript.Artifacts) != 0 {
		t.Fatalf("scholarly edit did not reset the manuscript: %+v", detail.Manuscript)
	}
	// And the reopened draft builds from the recomposed source.
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/build", "", nil); w.Code != http.StatusOK {
		t.Fatalf("build after scholarly edit = %d: %s", w.Code, w.Body.String())
	}
	if bridge.buildCalls == 0 {
		t.Fatalf("expected the bridge to be called for the build")
	}
}

func TestManuscriptDeleteRequiresOperatorForEvidence(t *testing.T) {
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
	json.Unmarshal(w.Body.Bytes(), &detail)

	w = doJSON(t, srv, http.MethodDelete, "/api/sessions/"+sid+"/manuscripts/"+detail.Manuscript.ID, "", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("anonymous delete of built = %d", w.Code)
	}
	w = doJSON(t, srv, http.MethodDelete, "/api/sessions/"+sid+"/manuscripts/"+detail.Manuscript.ID, "op-token", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("operator delete = %d: %s", w.Code, w.Body.String())
	}
	list := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/manuscripts", "", nil)
	if strings.Contains(list.Body.String(), detail.Manuscript.ID) {
		t.Fatalf("deleted manuscript still listed: %s", list.Body.String())
	}
}

func TestManuscriptListPagination(t *testing.T) {
	t.Setenv("KUBONA_RATE_MANUSCRIPT", "100,100")
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	for i := 0; i < 3; i++ {
		w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{"title": "draft"})
		if w.Code != http.StatusCreated {
			t.Fatalf("create %d = %d: %s", i, w.Code, w.Body.String())
		}
	}
	w := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/manuscripts?limit=2&offset=0", "", nil)
	var page struct {
		Manuscripts []map[string]any `json:"manuscripts"`
		HasMore     bool             `json:"has_more"`
	}
	json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Manuscripts) != 2 || !page.HasMore {
		t.Fatalf("page 1 = %d items has_more=%v", len(page.Manuscripts), page.HasMore)
	}
	w = doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/manuscripts?limit=2&offset=2", "", nil)
	json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Manuscripts) != 1 || page.HasMore {
		t.Fatalf("page 2 = %d items has_more=%v", len(page.Manuscripts), page.HasMore)
	}
}

func TestManuscriptArtifactCeilingRefusesOversizedSession(t *testing.T) {
	t.Setenv("KUBONA_MANUSCRIPT_ARTIFACT_CEILING_BYTES", "10")
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{"build": true})
	if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "artifact_ceiling_exceeded") {
		t.Fatalf("ceiling = %d %s", w.Code, w.Body.String())
	}
}

func TestManuscriptCitationClaimMustExist(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{
		"citations": []map[string]any{{"key": "10.1/x", "title": "T", "claim_id": "clm-missing"}},
	})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "clm-missing") {
		t.Fatalf("unknown claim = %d %s", w.Code, w.Body.String())
	}

	claim, err := srv.Ledger().MintClaimRecord(sid, "measurement", "Measured H2", 0.9, 0.05, 0.05, "supported", "{}")
	if err != nil {
		t.Fatalf("mint claim: %v", err)
	}
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{
		"citations": []map[string]any{{"key": "10.1/x", "title": "T", "claim_id": claim.ID}},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("valid claim = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"verified":true`) {
		t.Fatalf("claim-bound citation not marked verified: %s", w.Body.String())
	}
}

func TestFormalVerificationRequiresKeyAndSignature(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)

	payload := map[string]any{
		"kind": "formal_verification", "session_id": sid, "challenge": "Heisenberg",
		"proof_hash": strings.Repeat("a", 64), "verdict": "live_kernel_proven",
		"sorry_ax_count": 0, "axioms_clean": true,
		"axioms_used": []any{"propext", "Quot.sound"}, "theorem_names": []any{"Demo.theorem"},
		"lean_toolchain": "4.34.1", "challenge_digest": "digest",
	}
	// Unconfigured: refuse before any verification.
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/formal-verifications", "", map[string]any{
		"payload": payload, "signature_hex": strings.Repeat("0", 128), "pubkey_hex": strings.Repeat("0", 64),
	})
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "comparator_unconfigured") {
		t.Fatalf("unconfigured = %d %s", w.Code, w.Body.String())
	}

	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_COMPARATOR_PUBKEY_HEX", hex.EncodeToString(pub))
	canonical, err := canonicalTestJSON(payload)
	if err != nil {
		t.Fatal(err)
	}
	sig := kcrypto.Ed25519Sign(priv, canonical)

	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/formal-verifications", "", map[string]any{
		"payload": payload, "signature_hex": hex.EncodeToString(sig), "pubkey_hex": hex.EncodeToString(pub),
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("attestation = %d %s", w.Code, w.Body.String())
	}
	events, err := srv.Ledger().GetRecentEvents(sid, 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.EventType == "formal_verification" {
			found = true
		}
	}
	if !found {
		t.Fatal("formal_verification event missing")
	}

	// A tampered signature refuses.
	bad := append([]byte(nil), sig...)
	bad[0] ^= 0xff
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/formal-verifications", "", map[string]any{
		"payload": payload, "signature_hex": hex.EncodeToString(bad), "pubkey_hex": hex.EncodeToString(pub),
	})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("tampered = %d %s", w.Code, w.Body.String())
	}

	// The manuscript resolver sees the attested proof.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{
		"proof_hash": payload["proof_hash"],
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create with proof = %d: %s", w.Code, w.Body.String())
	}
	if bridge.lastEvidence == nil || bridge.lastEvidence["lean_proof_verified"] != true {
		t.Fatalf("proof was not resolved into the bridge evidence: %+v", bridge.lastEvidence)
	}
}

func canonicalTestJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(buf.Bytes()), nil
}

func TestSessionDeleteRequiresPublicationAcknowledgement(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{"build": true})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}

	w = doJSON(t, srv, http.MethodDelete, "/api/sessions/"+sid, "", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("anonymous session delete = %d, want 403", w.Code)
	}
	w = doJSON(t, srv, http.MethodDelete, "/api/sessions/"+sid, "op-token", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "publication_evidence_present") {
		t.Fatalf("unacknowledged delete = %d %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodDelete, "/api/sessions/"+sid+"?acknowledge_publication_loss=1", "op-token", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("acknowledged delete = %d: %s", w.Code, w.Body.String())
	}
}

func TestReopeningBuiltManuscriptRequiresOperatorBearer(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{"title": "Built Custody"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		Manuscript struct {
			ID string `json:"id"`
		} `json:"manuscript"`
	}
	json.Unmarshal(w.Body.Bytes(), &created)
	mid := created.Manuscript.ID
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/reviews", "", nil); w.Code != http.StatusOK {
		t.Fatalf("review = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/build", "", nil); w.Code != http.StatusOK {
		t.Fatalf("build = %d: %s", w.Code, w.Body.String())
	}
	scholarly := map[string]any{"scholarly": map[string]any{
		"affiliation": "Kubona Research", "corresponding_author": "Op <op@kubona.ai>",
		"competing_interests": "None", "funding": "Internal", "license": "CC-BY-4.0",
	}}
	// A session caller cannot reopen built evidence.
	if w := doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/manuscripts/"+mid, "", scholarly); w.Code != http.StatusForbidden {
		t.Fatalf("session reopen of built = %d, want 403: %s", w.Code, w.Body.String())
	}
	// The operator bearer can.
	if w := doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/manuscripts/"+mid, "op-token", scholarly); w.Code != http.StatusOK {
		t.Fatalf("operator reopen of built = %d: %s", w.Code, w.Body.String())
	}
}

func TestHardwareManuscriptSignoffChecksScholarlyMetadata(t *testing.T) {
	bridge := &fakeManuscriptBridge{recommendation: "ACCEPT"}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	state := agents.CampaignState{
		SessionID:    sid,
		TargetSystem: "H2",
		Experiments: []agents.CampaignExperiment{{
			JobID: "hw-1", Kind: "vqe_hardware", Energy: ptr(-1.137), Measured: true, Backend: "ibm_fez",
		}},
		ResultReceipts: []agents.CampaignResultRef{{
			JobID: "hw-1",
			Receipt: &experimentresult.Receipt{
				Algorithm: "ed25519", ResultSHA256: "abc123", Signed: true, Signature: "sig",
			},
		}},
	}
	raw, _ := json.Marshal(state)
	if err := srv.Ledger().SaveCampaignState(sid, raw); err != nil {
		t.Fatalf("save campaign: %v", err)
	}
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{"title": "Hardware Signoff Gate"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		Manuscript struct {
			ID          string `json:"id"`
			ContentHash string `json:"content_hash"`
		} `json:"manuscript"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	mid := created.Manuscript.ID
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/reviews", "", nil); w.Code != http.StatusOK {
		t.Fatalf("review = %d: %s", w.Code, w.Body.String())
	}
	// C-B: signoff refuses 422 metadata_incomplete while still in `reviewed` state.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/signoff", "op-token", map[string]any{
		"content_hash":           created.Manuscript.ContentHash,
		"acknowledge_unverified": true,
	})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "metadata_incomplete") {
		t.Fatalf("hardware signoff without scholarly = %d, want 422 metadata_incomplete: %s", w.Code, w.Body.String())
	}
	// Because signoff refused before signing, a session caller can still edit scholarly metadata.
	scholarly := map[string]any{"scholarly": map[string]any{
		"affiliation": "Kubona Research", "corresponding_author": "Op <op@kubona.ai>",
		"competing_interests": "None", "funding": "Internal", "license": "CC-BY-4.0",
	}}
	w = doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/manuscripts/"+mid, "", scholarly)
	if w.Code != http.StatusOK {
		t.Fatalf("session scholarly update on reviewed = %d: %s", w.Code, w.Body.String())
	}
	var updated struct {
		Manuscript struct {
			ContentHash string `json:"content_hash"`
		} `json:"manuscript"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &updated)
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/reviews", "", nil); w.Code != http.StatusOK {
		t.Fatalf("re-review = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/"+mid+"/signoff", "op-token", map[string]any{
		"content_hash":           updated.Manuscript.ContentHash,
		"acknowledge_unverified": true,
	}); w.Code != http.StatusOK {
		t.Fatalf("hardware signoff with scholarly = %d: %s", w.Code, w.Body.String())
	}
}
