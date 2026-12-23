package api

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBioStructuresCASUploadDedupAndHydrate(t *testing.T) {
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	srv, _, cleanup := replanHookTestServer(t, "test_bio_cas.db")
	defer cleanup()
	sess, err := srv.sessionMgr.CreateSession("bio-cas", 50, "")
	if err != nil {
		t.Fatal(err)
	}
	pdb := bioAlignTestPDB(20)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(pdb))
	_ = zw.Close()

	// 1) Upload gzip-encoded PDB to tenant CAS
	body, _ := json.Marshal(map[string]any{
		"session_id": sess.ID,
		"id":         "1mbo",
		"format":     "pdb",
		"gzip_b64":   base64.StdEncoding.EncodeToString(gz.Bytes()),
	})
	req := httptest.NewRequest(http.MethodPost, "/api/bio/structures", bytes.NewReader(body))
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /api/bio/structures = %d %s", w.Code, w.Body.String())
	}
	var created struct {
		Structure    BioStructureMeta `json:"structure"`
		Deduplicated bool             `json:"deduplicated"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Deduplicated || len(created.Structure.SHA256) != 64 {
		t.Fatalf("unexpected CAS response: %+v", created)
	}

	// 2) Second upload deduplicates cleanly
	req2 := httptest.NewRequest(http.MethodPost, "/api/bio/structures", bytes.NewReader(body))
	w2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w2, req2)
	var created2 struct {
		Deduplicated bool `json:"deduplicated"`
	}
	_ = json.Unmarshal(w2.Body.Bytes(), &created2)
	if !created2.Deduplicated {
		t.Fatalf("expected deduplicated=true on second upload")
	}

	// 3) Retrieve by SHA-256
	reqGet := httptest.NewRequest(http.MethodGet, "/api/bio/structures/"+created.Structure.SHA256+"?session_id="+sess.ID, nil)
	wGet := httptest.NewRecorder()
	srv.Handler().ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK || !strings.Contains(wGet.Body.String(), "ATOM") {
		t.Fatalf("GET /api/bio/structures/{sha}: %d %s", wGet.Code, wGet.Body.String())
	}

	// 4) Hydrate structure_ref in bio_align spec
	spec := map[string]any{
		"kind":   "bio_align",
		"query":  map[string]any{"structure_ref": created.Structure.SHA256},
		"target": map[string]any{"structure_ref": created.Structure.SHA256},
	}
	if err := srv.hydrateBioAlignStructureRefs(sess.TenantID, spec); err != nil {
		t.Fatalf("hydrate failed: %v", err)
	}
	qMap := spec["query"].(map[string]any)
	if !strings.Contains(qMap["data"].(string), "ATOM") {
		t.Fatalf("expected hydrated PDB data")
	}
}

func TestBioFetchFailClosedAndOptInLocalMock(t *testing.T) {
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	t.Setenv("KUBONA_API_TOKEN", "test-bio-token")
	srv, _, cleanup := replanHookTestServer(t, "test_bio_fetch.db")
	defer cleanup()
	sess, _ := srv.sessionMgr.CreateSession("bio-fetch", 50, "")

	// 1) Air-gapped default fails closed with 403
	body, _ := json.Marshal(map[string]any{
		"session_id": sess.ID, "source": "rcsb", "accession": "1MBO",
	})
	req0 := httptest.NewRequest(http.MethodPost, "/api/bio/fetch", bytes.NewReader(body))
	req0.Header.Set("Authorization", "Bearer test-bio-token")
	w0 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w0, req0)
	if w0.Code != http.StatusForbidden || !strings.Contains(w0.Body.String(), "air-gap") {
		t.Fatalf("expected air-gap 403: %d %s", w0.Code, w0.Body.String())
	}

	// 2) With air-gap released, default disabled still fails closed with 403
	if srv.llmSettings != nil {
		_, _, _ = srv.llmSettings.SetAirGapped(false, srv.ledger.DB())
	}
	t.Setenv("KUBONA_BIO_ALLOW_FETCH", "")
	req := httptest.NewRequest(http.MethodPost, "/api/bio/fetch", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-bio-token")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "disabled by default") {
		t.Fatalf("expected fail-closed 403 when disabled: %d %s", w.Code, w.Body.String())
	}

	// Opt-in enabled against local mock RCSB server
	mockPDB := bioAlignTestPDB(15)
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(mockPDB))
	}))
	defer mockSrv.Close()
	origRCSB := bioRCSBBaseURL
	bioRCSBBaseURL = mockSrv.URL
	defer func() { bioRCSBBaseURL = origRCSB }()
	t.Setenv("KUBONA_BIO_ALLOW_FETCH", "1")

	req2 := httptest.NewRequest(http.MethodPost, "/api/bio/fetch", bytes.NewReader(body))
	req2.Header.Set("Authorization", "Bearer test-bio-token")
	w2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK || !strings.Contains(w2.Body.String(), "ATOM") {
		t.Fatalf("expected 200 on opt-in mock fetch: %d %s", w2.Code, w2.Body.String())
	}
}

func TestBioConjectureLifecycleFailClosedAndDualUseScreen(t *testing.T) {
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	srv, _, cleanup := replanHookTestServer(t, "test_bio_conjecture.db")
	defer cleanup()
	sess, _ := srv.sessionMgr.CreateSession("bio-conj", 50, "")

	// 1) Dual-use screening refuses restricted pathogen design payload
	badBody, _ := json.Marshal(map[string]any{
		"session_id": sess.ID,
		"title":      "Enhance aerosol transmissibility",
		"hypothesis": "Test variola surface protein",
	})
	reqBad := httptest.NewRequest(http.MethodPost, "/api/bio/conjectures", bytes.NewReader(badBody))
	wBad := httptest.NewRecorder()
	srv.Handler().ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusForbidden || !strings.Contains(wBad.Body.String(), "biosecurity") {
		t.Fatalf("dual-use payload must be refused: %d %s", wBad.Code, wBad.Body.String())
	}

	// 2) Valid conjecture starts untested and non-claimable
	goodBody, _ := json.Marshal(map[string]any{
		"session_id": sess.ID,
		"title":      "TP53 DBD fold conservation",
		"hypothesis": "AF-P04637 Domain 1 structurally matches 2OCJ DNA-binding fold",
		"query_id":   "AF-P04637-F1",
		"target_id":  "2OCJ_A",
		"tm_score":   0.9614,
	})
	reqGood := httptest.NewRequest(http.MethodPost, "/api/bio/conjectures", bytes.NewReader(goodBody))
	wGood := httptest.NewRecorder()
	srv.Handler().ServeHTTP(wGood, reqGood)
	if wGood.Code != http.StatusCreated {
		t.Fatalf("POST /api/bio/conjectures = %d %s", wGood.Code, wGood.Body.String())
	}
	var created struct {
		Conjecture BioConjecture `json:"conjecture"`
	}
	_ = json.Unmarshal(wGood.Body.Bytes(), &created)
	if created.Conjecture.Status != "untested" || created.Conjecture.Claimable {
		t.Fatalf("expected untested/non-claimable: %+v", created.Conjecture)
	}

	// 3) Promoting to supported_in_vitro WITHOUT assay_protocol + evidence_hash + attestation FAILS CLOSED
	badPatch, _ := json.Marshal(map[string]any{
		"session_id": sess.ID,
		"status":     "supported_in_vitro",
	})
	reqP1 := httptest.NewRequest(http.MethodPatch, "/api/bio/conjectures/"+created.Conjecture.ID, bytes.NewReader(badPatch))
	wP1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(wP1, reqP1)
	if wP1.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unattested promotion: %d %s", wP1.Code, wP1.Body.String())
	}

	// 4) Promoting WITH signed wet-lab evidence succeeds and appends immutable history
	goodPatch, _ := json.Marshal(map[string]any{
		"session_id":           sess.ID,
		"status":               "supported_in_vitro",
		"assay_protocol":       "EMSA DNA-binding affinity assay (Kd=12 nM)",
		"evidence_hash":        strings.Repeat("b", 64),
		"operator_attestation": "PI-signed lab notebook entry #42",
	})
	reqP2 := httptest.NewRequest(http.MethodPatch, "/api/bio/conjectures/"+created.Conjecture.ID, bytes.NewReader(goodPatch))
	wP2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(wP2, reqP2)
	if wP2.Code != http.StatusOK {
		t.Fatalf("expected 200 on attested promotion: %d %s", wP2.Code, wP2.Body.String())
	}
	var updated struct {
		Conjecture BioConjecture `json:"conjecture"`
	}
	_ = json.Unmarshal(wP2.Body.Bytes(), &updated)
	if updated.Conjecture.Status != "supported_in_vitro" || len(updated.Conjecture.History) != 2 {
		t.Fatalf("unexpected updated conjecture: %+v", updated.Conjecture)
	}
}

func TestBioManuscriptOverclaimBlocksWithoutWetLabConfirmation(t *testing.T) {
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	srv, _, cleanup := replanHookTestServer(t, "test_bio_overclaim.db")
	defer cleanup()
	sess, err := srv.sessionMgr.CreateSession("bio-overclaim", 50, "")
	if err != nil {
		t.Fatal(err)
	}
	// Seed a bio_align job in this session
	if _, err := srv.jobRunner.SubmitJob(sess.ID, "bio_align", map[string]any{"kind": "bio_align", "max_cost_usd": 0.01}); err != nil {
		t.Fatal(err)
	}
	findings := srv.lintManuscriptBioOverclaims(sess.ID, "Our structural match proves biological function and confirmed homology.")
	if len(findings) == 0 {
		t.Fatalf("expected bio overclaim finding when no wet-lab confirmation exists")
	}
	// Clean computational-lead phrasing must produce 0 findings
	clean := srv.lintManuscriptBioOverclaims(sess.ID, "This structural similarity is a computational lead with experimental_validation=not_assessed.")
	if len(clean) != 0 {
		t.Fatalf("unexpected findings for clean phrasing: %+v", clean)
	}
}
