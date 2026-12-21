package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func chemAuthReq(method, path, body string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("Authorization", "Bearer chem-test-token")
	return r
}

func TestChemistryExportBundleArtifactCostProtocolRoutes(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "chem-test-token")
	fake := &fakeChemBridge{}
	srv, _ := setupChemDrill(t, fake)
	h := srv.Handler()

	// Anonymous access must be refused before bridge dispatch.
	anon := httptest.NewRequest(http.MethodPost, "/api/chemistry/export", strings.NewReader(`{}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, anon)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous export must 401, got %d: %s", w.Code, w.Body.String())
	}

	// Export: forwards internal kind + problem and returns export JSON.
	fake.runJSON = `{"success":true,"kind":"chemistry_export","format":"qcschema","content":"{}","content_sha256":"` + strings.Repeat("a", 64) + `"}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/export",
		`{"format":"qcschema","problem":{"schema":"kubona.chemistry.problem/v1"}}`))
	if w.Code != http.StatusOK {
		t.Fatalf("export must 200, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(fake.lastSpec, `"kind":"chemistry_export"`) || !strings.Contains(fake.lastSpec, `"format":"qcschema"`) {
		t.Fatalf("bridge did not receive the internal export spec: %s", fake.lastSpec)
	}
	// Refusal code mapping: artifact_corrupt -> 409.
	fake.runJSON = `{"success":false,"error_code":"artifact_corrupt","error":"tampered"}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/export", `{"problem":{}}`))
	if w.Code != http.StatusConflict {
		t.Fatalf("artifact_corrupt must map to 409, got %d: %s", w.Code, w.Body.String())
	}

	// Artifact retrieval decodes base64 and validates digest.
	sha := strings.Repeat("b", 64)
	payload := []byte{0x00, 0x01, 0x02, 'o', 'k'}
	fake.runJSON = `{"success":true,"kind":"chemistry_artifact_get","sha256":"` + sha + `","content_b64":"` + base64.StdEncoding.EncodeToString(payload) + `"}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodGet, "/api/chemistry/artifacts/"+sha, ""))
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), payload) {
		t.Fatalf("artifact bytes mismatch: code=%d body=%q", w.Code, w.Body.String())
	}
	if w.Header().Get("X-Kubona-Artifact-Sha256") != sha {
		t.Fatalf("artifact digest header missing: %q", w.Header().Get("X-Kubona-Artifact-Sha256"))
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodGet, "/api/chemistry/artifacts/not-a-digest", ""))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid digest must 400, got %d", w.Code)
	}
	fake.runJSON = `{"success":false,"error_code":"artifact_missing","error":"gone"}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodGet, "/api/chemistry/artifacts/"+sha, ""))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing artifact must 404, got %d: %s", w.Code, w.Body.String())
	}

	// Bundle requires manifest or result.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/bundle", `{}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty bundle must 400, got %d", w.Code)
	}
	fake.runJSON = `{"success":true,"kind":"chemistry_artifact_bundle","verified":true,"entry_count":1,"artifacts":[]}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/bundle", `{"manifest":[{"sha256":"abc"}]}`))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"verified":true`) {
		t.Fatalf("bundle must 200: %d %s", w.Code, w.Body.String())
	}

	// Cost requires inputs and forwards them.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/cost", `{"classical_cpu_seconds":1}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("incomplete cost request must 400, got %d", w.Code)
	}
	fake.runJSON = `{"success":true,"kind":"chemistry_cost","estimated":true}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/cost",
		`{"classical_cpu_seconds":3600,"qpu_shots":100,"qpu_seconds_per_shot":0.001}`))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"kind":"chemistry_cost"`) {
		t.Fatalf("cost must 200: %d %s", w.Code, w.Body.String())
	}

	// Protocol check returns 200 with ok=false envelope for an unapproved diff.
	fake.runJSON = `{"ok":false,"consistent":false,"allowed":false,"error_code":"protocol_diff_unapproved","protocol_diff":{"requires_approval":true}}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/protocol-check",
		`{"points":[{"active_space_policy_hash":"`+strings.Repeat("c", 64)+`"}]}`))
	if w.Code != http.StatusOK {
		t.Fatalf("protocol check envelope must 200, got %d: %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["ok"] != false || out["error_code"] != "protocol_diff_unapproved" {
		t.Fatalf("protocol refusal envelope not preserved: %s", w.Body.String())
	}
}

func TestChemistryOperationRoutesForwardInternalKinds(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "chem-test-token")
	fake := &fakeChemBridge{}
	srv, _ := setupChemDrill(t, fake)
	h := srv.Handler()
	cases := []struct {
		path string
		body string
		kind string
	}{
		{"/api/chemistry/qpe", `{"system":{},"method":{}}`, "chemistry_qpe"},
		{"/api/chemistry/qse", `{"system":{},"method":{},"n_roots":2}`, "chemistry_qse"},
		{"/api/chemistry/embedding", `{"system":{},"method":{},"fragment_atoms":[0]}`, "chemistry_embedding"},
		{"/api/chemistry/vibrational", `{"system":{},"method":{}}`, "chemistry_vibrational"},
		{"/api/chemistry/aimd", `{"system":{},"method":{}}`, "chemistry_aimd"},
		{"/api/chemistry/nmr", `{"system":{},"method":{}}`, "chemistry_nmr"},
		{"/api/chemistry/pbc-dft", `{"system":{},"method":{}}`, "chemistry_pbc_dft"},
		{"/api/chemistry/chem-bio", `{"structure":"x","ligand_smiles":"CCO"}`, "chemistry_chem_bio"},
		{"/api/chemistry/mlip-screen", `{"train_graphs":[{"id":"a"}],"train_energies":[-1.0]}`, "chemistry_mlip_screen"},
		{"/api/chemistry/harness", `{"plan":{"schema":"kubona.chemistry.draft_plan/v1","stages":[]}}`, "chemistry_harness"},
		{"/api/chemistry/qec", `{"code":"repetition","distance":3,"error_rate":0.02}`, "chemistry_qec"},
		{"/api/chemistry/sqdrift", `{"pauli_coefficients":{"Z":1},"n_qubits":1}`, "chemistry_sqdrift"},
		{"/api/chemistry/skqd", `{"system":{},"method":{},"shots":128}`, "chemistry_skqd"},
		{"/api/chemistry/circuit-audit", `{"qasm":"OPENQASM 2.0; qreg q[1];","pauli_coefficients":{"Z":1}}`, "chemistry_circuit_audit"},
	}
	for _, tc := range cases {
		fake.runJSON = `{"success":true,"kind":"` + tc.kind + `"}`
		w := httptest.NewRecorder()
		h.ServeHTTP(w, chemAuthReq(http.MethodPost, tc.path, tc.body))
		if w.Code != http.StatusOK {
			t.Fatalf("%s must 200, got %d: %s", tc.path, w.Code, w.Body.String())
		}
		if !strings.Contains(fake.lastSpec, `"kind":"`+tc.kind+`"`) {
			t.Fatalf("%s did not forward internal kind %s: %s", tc.path, tc.kind, fake.lastSpec)
		}
	}
	// Missing required fields refuse before bridge dispatch.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/chem-bio", `{"ligand_smiles":"CCO"}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("chem-bio without structure must 400, got %d", w.Code)
	}
	// Anonymous access refused.
	anon := httptest.NewRequest(http.MethodPost, "/api/chemistry/qse", strings.NewReader(`{}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, anon)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous chemistry op must 401, got %d", w.Code)
	}
}

func TestChemistryReplayRouteValidatesBodyAndForwards(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "chem-test-token")
	fake := &fakeChemBridge{}
	srv, _ := setupChemDrill(t, fake)
	h := srv.Handler()
	// Missing recorded_result refuses before bridge dispatch.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/replay", `{}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty replay must 400, got %d: %s", w.Code, w.Body.String())
	}
	fake.runJSON = `{"success":true,"kind":"chemistry_replay","ok":true,"exact_deterministic_hash_match":true,"kind":"chemistry_active_space"}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/replay", `{"recorded_result":{"kind":"chemistry_active_space","artifact_manifest":[]}}`))
	if w.Code != http.StatusOK || !strings.Contains(fake.lastSpec, `"kind":"chemistry_replay"`) {
		t.Fatalf("replay route did not forward: code=%d body=%s spec=%s", w.Code, w.Body.String(), fake.lastSpec)
	}
	// Refusal status mapping: replay_mismatch is 409 request_conflict.
	fake.runJSON = `{"success":false,"kind":"chemistry_replay","error_code":"replay_mismatch","error":"recorded energy changed"}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/replay", `{"recorded_result":{"kind":"chemistry_active_space"}}`))
	if w.Code != http.StatusConflict {
		t.Fatalf("replay mismatch must 409, got %d: %s", w.Code, w.Body.String())
	}
	// Real bridge shape: gRPC ok=false WITH typed result_json must preserve 409.
	fake.runNotOk = true
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/replay", `{"recorded_result":{"kind":"chemistry_active_space"}}`))
	fake.runNotOk = false
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "replay_mismatch") {
		t.Fatalf("bridge ok=false typed refusal must map 409, got %d: %s", w.Code, w.Body.String())
	}
}

func TestChemistryMetricsExposeOperationCounters(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "chem-test-token")
	fake := &fakeChemBridge{}
	srv, _ := setupChemDrill(t, fake)
	h := srv.Handler()
	fake.runJSON = `{"success":true,"kind":"chemistry_qse","roots":[]}`
	w := httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/qse", `{"system":{},"method":{}}`))
	if w.Code != http.StatusOK {
		t.Fatalf("qse route = %d: %s", w.Code, w.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer chem-test-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	body := w.Body.String()
	if !strings.Contains(body, `kubona_chemistry_operations_total{kind="chemistry_qse",outcome="success"}`) {
		t.Fatalf("chemistry operation counter missing:\n%s", body)
	}
	// Error outcome also counted (bridge refusal).
	fake.runJSON = `{"success":false,"error_code":"invalid_problem","error":"bad spec"}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/qse", `{"system":{},"method":{}}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad qse route = %d: %s", w.Code, w.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer chem-test-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `kubona_chemistry_operations_total{kind="chemistry_qse",outcome="error"}`) {
		t.Fatalf("chemistry error counter missing:\n%s", w.Body.String())
	}
}

func TestChemistryRoutesInjectAuthenticatedTenantScope(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "chem-test-token")
	fake := &fakeChemBridge{}
	srv, _ := setupChemDrill(t, fake)

	// Operator bearer: no tenant scope marker is injected and any
	// caller-supplied marker is stripped (never trusted).
	fake.runJSON = `{"success":true,"kind":"chemistry_export","format":"qcschema","content":"{}","content_sha256":"` + strings.Repeat("a", 64) + `"}`
	w := httptest.NewRecorder()
	h := srv.Handler()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/export",
		`{"format":"qcschema","problem":{},"_kubona_tenant_id":"spoofed-tenant"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("operator export = %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(fake.lastSpec, "_kubona_tenant_id") {
		t.Fatalf("operator bearer must not carry tenant marker: %s", fake.lastSpec)
	}

	// Lab session: authenticated tenant id is injected and overrides spoof.
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	pubHex := hex.EncodeToString(pub)
	authTestSetup(t, srv, pubHex)
	nonce, _ := authChallenge(t, srv)
	loginW, cookie := authLogin(t, srv, "lab-auth", pubHex, priv, nonce)
	if loginW.Code != http.StatusOK || cookie == "" {
		t.Fatalf("login failed: %d %s", loginW.Code, loginW.Body.String())
	}
	fake.runJSON = `{"success":true,"kind":"chemistry_cost","estimated":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/chemistry/cost",
		strings.NewReader(`{"classical_cpu_seconds":10,"qpu_shots":100,"qpu_seconds_per_shot":0.001,"_kubona_tenant_id":"other-lab"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookie})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("session chemistry op = %d: %s", w.Code, w.Body.String())
	}
	var spec map[string]any
	if err := json.Unmarshal([]byte(fake.lastSpec), &spec); err != nil {
		t.Fatalf("bridge spec not JSON: %v (%s)", err, fake.lastSpec)
	}
	if spec["_kubona_tenant_id"] != "lab-auth" {
		t.Fatalf("session tenant marker = %v, want lab-auth (spec=%s)", spec["_kubona_tenant_id"], fake.lastSpec)
	}

	// Artifact GET also carries the same tenant marker.
	fake.runJSON = `{"success":true,"kind":"chemistry_artifact_get","sha256":"` + strings.Repeat("b", 64) + `","content_b64":"` + base64.StdEncoding.EncodeToString([]byte("x")) + `"}`
	req = httptest.NewRequest(http.MethodGet, "/api/chemistry/artifacts/"+strings.Repeat("b", 64), nil)
	req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookie})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("session artifact GET = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(fake.lastSpec, `"_kubona_tenant_id":"lab-auth"`) {
		t.Fatalf("artifact GET missing tenant marker: %s", fake.lastSpec)
	}
}

func TestChemistryWorkerBatchRouteValidatesAndForwards(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "chem-test-token")
	fake := &fakeChemBridge{}
	srv, _ := setupChemDrill(t, fake)
	h := srv.Handler()
	fake.runJSON = `{"success":true,"kind":"chemistry_worker_batch","ok":true,"count":1,"ok_count":1,"failed_count":0,"results":[{"ok":true,"energy_hartree":-1.1}]}`
	w := httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/worker-batch",
		`{"requests":[{"schema":"kubona.chemistry.worker/v1","operation":"diagonalize_active_space"}],"max_workers":2,"timeout_s":10,"worker_mode":"local"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("worker-batch = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(fake.lastSpec, `"kind":"chemistry_worker_batch"`) || !strings.Contains(fake.lastSpec, `"worker_mode":"local"`) {
		t.Fatalf("worker-batch spec missing fields: %s", fake.lastSpec)
	}
	// Invalid shapes refuse before bridge dispatch.
	for _, body := range []string{
		`{"requests":[]}`,
		`{"requests":"not-a-list"}`,
		`{"requests":[{}],"max_workers":0}`,
		`{"requests":[{}],"max_workers":9}`,
		`{"requests":[{}],"worker_mode":"bogus"}`,
		`{"requests":[{}],"timeout_s":0}`,
	} {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/worker-batch", body))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid worker-batch %s must 400, got %d: %s", body, w.Code, w.Body.String())
		}
	}
	// Batch cap refusal maps from bridge resource_constraint to 400.
	fake.runJSON = `{"success":false,"kind":"chemistry_worker_batch","ok":false,"error_code":"resource_constraint","error":"batch cap"}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/worker-batch", `{"requests":[{}]}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bridge batch refusal must 400, got %d: %s", w.Code, w.Body.String())
	}
	// Per-task all-failed batch keeps 200 + ordered results with explicit
	// batch_status/ok/success false (never masquerades as success).
	fake.runJSON = `{"success":false,"kind":"chemistry_worker_batch","ok":false,"batch_status":"all_failed","error_code":"invalid_request","error":"all 1 worker task(s) failed: bad","count":1,"ok_count":0,"failed_count":1,"results":[{"ok":false,"batch_index":0,"error_code":"invalid_request"}]}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/worker-batch", `{"requests":[{}]}`))
	if w.Code != http.StatusOK {
		t.Fatalf("all-failed per-task batch must stay 200 with explicit status, got %d: %s", w.Code, w.Body.String())
	}
	var batchOut map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &batchOut); err != nil {
		t.Fatalf("all-failed batch body unreadable: %v", err)
	}
	if batchOut["batch_status"] != "all_failed" || batchOut["success"] != false || batchOut["ok"] != false {
		t.Fatalf("all-failed batch status wrong: %v", batchOut)
	}
	rows, _ := batchOut["results"].([]any)
	if len(rows) != 1 {
		t.Fatalf("all-failed batch lost per-task results: %v", batchOut)
	}
	// Optional distributed matrix-free Lanczos mode forwards the flag and
	// requires exactly one base request; invalid shapes refuse before dispatch.
	fake.runJSON = `{"success":true,"kind":"chemistry_worker_batch","distributed":true,"ok":true,"energy_hartree":-1.2,"dim":4}`
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/worker-batch",
		`{"requests":[{"schema":"kubona.chemistry.worker/v1","operation":"diagonalize_active_space"}],"max_workers":1,"timeout_s":10,"worker_mode":"local","distributed_lanczos":true}`))
	if w.Code != http.StatusOK || !strings.Contains(fake.lastSpec, `"distributed_lanczos":true`) {
		t.Fatalf("distributed worker-batch must forward flag: code=%d body=%s spec=%s", w.Code, w.Body.String(), fake.lastSpec)
	}
	for _, body := range []string{
		`{"requests":[{}],"distributed_lanczos":"yes"}`,
		`{"requests":[{},{}],"distributed_lanczos":true}`,
	} {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/worker-batch", body))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid distributed worker-batch %s must 400, got %d: %s", body, w.Code, w.Body.String())
		}
	}
}

func TestChemistryPlaneWaveRouteValidatesAndForwards(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "chem-test-token")
	fake := &fakeChemBridge{}
	srv, _ := setupChemDrill(t, fake)
	h := srv.Handler()
	fake.runJSON = `{"success":true,"kind":"plane_wave_dft","band_gap_hartree":0.3,"converged":true,"total_energy_hartree":null}`
	w := httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/plane-wave-dft",
		`{"cell_angstrom":[[4,0,0],[0,4,0],[0,0,4]],"atoms":[{"charge":1,"fractional":[0,0,0]}],"cutoff_hartree":3,"n_electrons":2}`))
	if w.Code != http.StatusOK {
		t.Fatalf("plane-wave DFT = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(fake.lastSpec, `"kind":"chemistry_plane_wave_dft"`) || !strings.Contains(fake.lastSpec, `"cutoff_hartree":3`) {
		t.Fatalf("plane-wave spec missing fields: %s", fake.lastSpec)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/plane-wave-dft", `{}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty plane-wave body must 400, got %d", w.Code)
	}
}

func TestChemistryEmbeddingAcceptsFragmentGroupsAlternative(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "chem-test-token")
	fake := &fakeChemBridge{}
	srv, _ := setupChemDrill(t, fake)
	h := srv.Handler()
	fake.runJSON = `{"success":true,"kind":"embedding_offline","total_energy_hartree":-1.137}`
	w := httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/embedding",
		`{"system":{},"method":{},"fragment_groups":[[0],[1]]}`))
	if w.Code != http.StatusOK {
		t.Fatalf("embedding with fragment_groups = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(fake.lastSpec, `"kind":"chemistry_embedding"`) || !strings.Contains(fake.lastSpec, `"fragment_groups":[[0],[1]]`) {
		t.Fatalf("embedding groups not forwarded: %s", fake.lastSpec)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, chemAuthReq(http.MethodPost, "/api/chemistry/embedding", `{"system":{},"method":{}}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("embedding without fragment selector must 400, got %d: %s", w.Code, w.Body.String())
	}
}
