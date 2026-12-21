package api_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	"github.com/mainza-ai/kubona/core/pkg/api"
	"github.com/mainza-ai/kubona/core/pkg/cost"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/grants"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/mandates"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
	pb "github.com/mainza-ai/kubona/core/proto"
)

func setupTestRoutesServer(t *testing.T) (*api.Server, func()) {
	// Tests exercise the human-reviewer sign endpoint with an ephemeral key.
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	dbPath := "test_new_routes.db"
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("failed to open ledger: %v", err)
	}

	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)

	srv := api.NewServer(l, sm, jr, sup, wd)
	cleanup := func() {
		l.Close()
		os.Remove(dbPath)
		os.Remove(dbPath + ".lock")
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}
	return srv, cleanup
}

func TestPQCKeyAndVerifyEndpoints(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()

	// 1. GET /api/mandates/pqc-key
	req := httptest.NewRequest(http.MethodGet, "/api/mandates/pqc-key", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var keyResp struct {
		Fingerprint         string `json:"fingerprint"`
		EncapsulationKeyHex string `json:"encapsulation_key_hex"`
		Algorithm           string `json:"algorithm"`
	}
	if err := json.NewDecoder(w.Body).Decode(&keyResp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if keyResp.Fingerprint == "" || keyResp.EncapsulationKeyHex == "" {
		t.Fatalf("empty key response: %+v", keyResp)
	}

	// 2. Encapsulate a test mandate
	_, priv, _ := kcrypto.GenerateEd25519Key()
	pubHex := hex.EncodeToString(priv.Public().(kcrypto.Ed25519PublicKey))
	tenant := "tenant-pqc-1"
	jobHash := "job-hash-1"
	budget := 15.00
	expiry := time.Now().Add(1 * time.Hour).UTC()

	// W0.12: the mandate key must be the tenant admin key — register the
	// tenant with this key or verification refuses (self-signed spend).
	regBody, _ := json.Marshal(map[string]any{"id": tenant})
	regReq := httptest.NewRequest(http.MethodPost, "/api/tenants", bytes.NewReader(regBody))
	regW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(regW, regReq)
	if regW.Code != http.StatusCreated {
		t.Fatalf("register tenant: %d", regW.Code)
	}
	if _, err := srv.TenantManager().SetAdminKey(tenant, pubHex, nil); err != nil {
		t.Fatalf("bootstrap admin: %v", err)
	}

	m, err := mandates.SignMandate(priv, tenant, jobHash, budget, expiry)
	if err != nil {
		t.Fatalf("sign mandate failed: %v", err)
	}

	hybrid, err := mandates.EncapsulateMandate(srv.PQCKeypair().EncapsulationKey, m)
	if err != nil {
		t.Fatalf("encapsulate failed: %v", err)
	}

	// 3. POST /api/mandates/pqc-verify
	body, _ := json.Marshal(hybrid)
	vReq := httptest.NewRequest(http.MethodPost, "/api/mandates/pqc-verify", bytes.NewReader(body))
	vReq.Header.Set("Authorization", "Bearer op-token")
	vW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(vW, vReq)

	if vW.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", vW.Code, vW.Body.String())
	}
	var vResp struct {
		Valid bool `json:"valid"`
	}
	if err := json.NewDecoder(vW.Body).Decode(&vResp); err != nil || !vResp.Valid {
		t.Fatalf("admin-key mandate must verify valid: %+v %v", vResp, err)
	}

	// B-02 replay guard: replaying the exact same signed envelope must be
	// idempotent (replayed:true, same receipt) and never append a second event.
	replayReq := httptest.NewRequest(http.MethodPost, "/api/mandates/pqc-verify", bytes.NewReader(body))
	replayReq.Header.Set("Authorization", "Bearer op-token")
	replayW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(replayW, replayReq)
	var replayResp struct {
		Valid    bool   `json:"valid"`
		Replayed bool   `json:"replayed"`
		Receipt  string `json:"receipt"`
	}
	if err := json.NewDecoder(replayW.Body).Decode(&replayResp); err != nil || !replayResp.Valid || !replayResp.Replayed {
		t.Fatalf("PQC replay must be idempotent: %+v %v body=%s", replayResp, err, replayW.Body.String())
	}
	var pqcEvents int
	if err := srv.Ledger().DB().QueryRow(`SELECT COUNT(*) FROM ledger_events WHERE event_type = 'mandate_verified_pqc_mlkem768'`).Scan(&pqcEvents); err != nil || pqcEvents != 1 {
		t.Fatalf("PQC replay must not append a second event: count=%d err=%v", pqcEvents, err)
	}

	// W0.12: a mandate signed by a FOREIGN key for the same tenant refuses
	// (self-signed spend) even though the crypto is valid.
	_, evilPriv, _ := kcrypto.GenerateEd25519Key()
	evil, err := mandates.SignMandate(evilPriv, tenant, jobHash, budget, expiry)
	if err != nil {
		t.Fatalf("sign evil mandate: %v", err)
	}
	evilHybrid, err := mandates.EncapsulateMandate(srv.PQCKeypair().EncapsulationKey, evil)
	if err != nil {
		t.Fatalf("encapsulate evil: %v", err)
	}
	evilBody, _ := json.Marshal(evilHybrid)
	evilReq := httptest.NewRequest(http.MethodPost, "/api/mandates/pqc-verify", bytes.NewReader(evilBody))
	evilReq.Header.Set("Authorization", "Bearer op-token")
	evilW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(evilW, evilReq)
	var evilResp struct {
		Valid bool   `json:"valid"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(evilW.Body).Decode(&evilResp); err != nil || evilResp.Valid {
		t.Fatalf("foreign-key mandate must refuse: %+v %v", evilResp, err)
	}
}

func TestQIRCompileEndpoint(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()

	body := []byte(`{"qasm":"OPENQASM 2.0; include \"qelib1.inc\"; qreg q[2]; creg c[2]; h q[0]; cx q[0], q[1]; measure q -> c;"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/qir/compile", bytes.NewReader(body))
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var summary struct {
		NumQubits  int    `json:"num_qubits"`
		GateCount  int    `json:"gate_count"`
		QIRProfile string `json:"qir_profile"`
	}
	if err := json.NewDecoder(w.Body).Decode(&summary); err != nil {
		t.Fatalf("failed to decode summary: %v", err)
	}
	if summary.NumQubits != 2 || summary.GateCount != 4 || !strings.HasPrefix(summary.QIRProfile, "CustomProfile") {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	// R8: empty and whitespace-only QASM refuse with 400 — compiling
	// nothing must never come back looking like a result.
	for _, invalid := range []string{`{"qasm":""}`, `{"qasm":"  \n\t "}`, `{}`, `{"qasm":"qreg q[1]; foo q[0];"}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/qir/compile", bytes.NewReader([]byte(invalid)))
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("invalid QASM %q must 400, got %d", invalid, w.Code)
		}
	}
}

func TestKrylovAndMitigationEndpoints(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	// Spend-adjacent compute proxies: anonymous callers 401 before any
	// bridge state is touched.
	for _, path := range []string{"/api/krylov/solve", "/api/mitigation/apply"} {
		anon := httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(`{}`)))
		anonW := httptest.NewRecorder()
		srv.Handler().ServeHTTP(anonW, anon)
		if anonW.Code != http.StatusUnauthorized {
			t.Fatalf("bearerless %s must 401, got %d", path, anonW.Code)
		}
	}

	// Create a session: these proxies are now ledger-bound jobs, so an
	// unattributed call refuses before bridge work.
	sessBody, _ := json.Marshal(map[string]any{"title": "krylov mitigation drill"})
	sessReq := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(sessBody))
	sessReq.Header.Set("Authorization", "Bearer op-token")
	sessW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(sessW, sessReq)
	if sessW.Code != http.StatusCreated {
		t.Fatalf("session: %d %s", sessW.Code, sessW.Body.String())
	}
	var drillSess struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(sessW.Body).Decode(&drillSess); err != nil || drillSess.ID == "" {
		t.Fatalf("session decode: %v", err)
	}

	// 1. POST /api/krylov/solve with no bridge client must fail closed (503),
	// never return a canned energy as a measurement.
	kBody := []byte(`{"session_id":"` + drillSess.ID + `","molecule":"H2","bond_distance":0.7414,"subspace_dimension":4,"time_step":0.2}`)
	kReq := httptest.NewRequest(http.MethodPost, "/api/krylov/solve", bytes.NewReader(kBody))
	kReq.Header.Set("Authorization", "Bearer op-token")
	kW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(kW, kReq)

	if kW.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for krylov without bridge, got %d", kW.Code)
	}

	var kResp struct {
		Success         bool   `json:"success"`
		ResultComputed  bool   `json:"result_computed"`
		ErrorMessage    string `json:"error_message"`
		ClassicalAnchor struct {
			FCIEnergy float64 `json:"fci_energy_hartree"`
		} `json:"classical_anchor"`
	}
	if err := json.NewDecoder(kW.Body).Decode(&kResp); err != nil {
		t.Fatalf("failed to decode krylov response: %v", err)
	}
	if kResp.Success || kResp.ResultComputed || kResp.ErrorMessage == "" {
		t.Fatalf("krylov refusal must carry success:false, result_computed:false and an error: %+v", kResp)
	}
	if kResp.ClassicalAnchor.FCIEnergy != -1.13727 {
		t.Fatalf("krylov refusal must carry the labeled cached anchor: %+v", kResp)
	}

	// 2. POST /api/mitigation/apply with no bridge client must fail closed too.
	mBody := []byte(`{"session_id":"` + drillSess.ID + `","qasm":"OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0], q[1];","method":"ZNE","scale_factors":[1.0, 1.5, 2.0]}`)
	mReq := httptest.NewRequest(http.MethodPost, "/api/mitigation/apply", bytes.NewReader(mBody))
	mReq.Header.Set("Authorization", "Bearer op-token")
	mW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(mW, mReq)

	if mW.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for mitigation without bridge, got %d", mW.Code)
	}

	var mResp struct {
		Success        bool   `json:"success"`
		ResultComputed bool   `json:"result_computed"`
		MethodUsed     string `json:"method_used"`
	}
	if err := json.NewDecoder(mW.Body).Decode(&mResp); err != nil {
		t.Fatalf("failed to decode mitigation response: %v", err)
	}
	if mResp.Success || mResp.ResultComputed {
		t.Fatalf("mitigation refusal must carry success:false and result_computed:false: %+v", mResp)
	}
}

func TestMandateSignRefusesEphemeralByDefault(t *testing.T) {
	// Without KUBONA_ALLOW_EPHEMERAL_SIGNER the reviewer sign endpoint must
	// refuse (403): no silent signing with an unconfigured key.
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "")
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	signPayload := map[string]any{
		"tenant_id": "tenant QFile", "job_hash": "abc123", "max_budget_usd": 10.0, "ttl_seconds": 60,
	}
	body, _ := json.Marshal(signPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/mandates/sign", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer op-token")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for ephemeral signer without opt-in, got %d", w.Code)
	}
}

func TestPaymentSettleEndpoint(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	pm := srv.A2AServer().PaymentManager()
	ch, err := pm.GenerateChallenge("USDC", "0.25")
	if err != nil {
		t.Fatalf("challenge: %v", err)
	}

	pub, priv, _ := kcrypto.GenerateEd25519Key()
	msgHash := kcrypto.HashSHA256([]byte(ch.Payload))
	sig := kcrypto.Ed25519Sign(priv, msgHash[:])
	receipt := cost.PaymentReceipt{
		ChallengeID: ch.ChallengeID,
		Token:       ch.Token,
		Amount:      ch.Amount,
		PayerPubHex: hex.EncodeToString(pub),
		Signature:   hex.EncodeToString(sig),
		Timestamp:   time.Now().Unix(),
	}

	settle := func(body any, token string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/cost/settle", bytes.NewReader(raw))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		return w
	}

	// Bearerless settlement 401s before any challenge state is touched.
	if w := settle(map[string]any{"receipt": receipt, "network": "base-mainnet"}, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("bearerless settle must 401, got %d", w.Code)
	}

	body := map[string]any{
		"receipt": receipt, "network": "base-mainnet", "request_id": "settle-drill-1",
	}
	w := settle(body, "op-token")

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var sResp struct {
		Settled   bool   `json:"settled"`
		Simulated bool   `json:"simulated"`
		Reference string `json:"reference"`
		Network   string `json:"network"`
	}
	if err := json.NewDecoder(w.Body).Decode(&sResp); err != nil {
		t.Fatalf("failed to decode settle response: %v", err)
	}
	if !sResp.Settled || !sResp.Simulated || sResp.Reference == "" || sResp.Network != "base-mainnet" {
		t.Fatalf("settle must be explicit local-only: %+v", sResp)
	}

	// Same key + identical content replays the stored receipt byte-identical
	// (the challenge is single-use — without the rail this retry would fail
	// as already-settled instead of replaying success).
	replayW := settle(body, "op-token")
	if replayW.Code != http.StatusOK {
		t.Fatalf("idempotent replay must 200, got %d", replayW.Code)
	}
	if replayW.Header().Get("X-Idempotent-Replay") != "true" {
		t.Fatal("idempotent replay must carry X-Idempotent-Replay:true")
	}

	// x402 settlement must be a verifiable, dual-signed server-sealed ledger
	// event (not an external-opaque proof), and the chain must verify cleanly.
	row := srv.Ledger().DB().QueryRow(`SELECT signature_domain FROM ledger_events WHERE event_type = 'x402_payment_settled' ORDER BY id DESC LIMIT 1`)
	var domain string
	if err := row.Scan(&domain); err != nil {
		t.Fatalf("settlement ledger row missing: %v", err)
	}
	if domain == "external-opaque" || domain != "chain" {
		t.Fatalf("x402 settlement signature_domain = %q, want chain (verifiable)", domain)
	}
	var dualCount int
	if err := srv.Ledger().DB().QueryRow(`SELECT COUNT(*) FROM ledger_event_signatures s JOIN ledger_events e ON e.id = s.event_id WHERE e.event_type = 'x402_payment_settled'`).Scan(&dualCount); err != nil || dualCount != 1 {
		t.Fatalf("settlement dual signature row count=%d err=%v", dualCount, err)
	}
	if faults, ferr := srv.Ledger().VerifyChain("payment-settlement"); ferr != nil || len(faults) != 0 {
		t.Fatalf("settlement chain must verify: faults=%v err=%v", faults, ferr)
	}
	var replayResp struct {
		Settled   bool   `json:"settled"`
		Reference string `json:"reference"`
	}
	if err := json.NewDecoder(replayW.Body).Decode(&replayResp); err != nil {
		t.Fatalf("decode replay: %v", err)
	}
	if !replayResp.Settled || replayResp.Reference != sResp.Reference {
		t.Fatalf("replay must return the original receipt: %+v vs %+v", replayResp, sResp)
	}

	// Same key + different content 409s (never settles twice under one key).
	conflictBody := map[string]any{
		"receipt": receipt, "network": "base-other", "request_id": "settle-drill-1",
	}
	if w := settle(conflictBody, "op-token"); w.Code != http.StatusConflict {
		t.Fatalf("conflicting reuse of request_id must 409, got %d", w.Code)
	}
}

func TestHFHubEndpoints(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	// W2.1: HF routes are operator-gated (external fetch + disk writes).
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	authed := func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer op-token")
	}

	// 1. GET /api/hf/search
	req1 := httptest.NewRequest(http.MethodGet, "/api/hf/search?q=qwen&library=gguf&limit=5", nil)
	authed(req1)
	w1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w1, req1)

	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w1.Code)
	}

	var searchResp struct {
		OK     bool `json:"ok"`
		Models []struct {
			ID     string `json:"id"`
			Author string `json:"author"`
		} `json:"models"`
	}
	if err := json.NewDecoder(w1.Body).Decode(&searchResp); err != nil {
		t.Fatalf("failed to decode search resp: %v", err)
	}
	if !searchResp.OK || len(searchResp.Models) == 0 {
		t.Fatalf("expected models in search resp: %+v", searchResp)
	}

	// 2. GET /api/hf/models/Qwen/Qwen2.5-Coder-32B-Instruct-GGUF
	req2 := httptest.NewRequest(http.MethodGet, "/api/hf/models/Qwen/Qwen2.5-Coder-32B-Instruct-GGUF", nil)
	authed(req2)
	w2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w2, req2)

	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w2.Code)
	}

	// 3. POST /api/hf/download
	dBody := []byte(`{"repo_id":"Qwen/Qwen2.5-Coder-7B-Instruct-GGUF","filename":"model.gguf"}`)
	req3 := httptest.NewRequest(http.MethodPost, "/api/hf/download", bytes.NewReader(dBody))
	authed(req3)
	w3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w3, req3)

	if w3.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w3.Code)
	}

	// 4. GET /api/hf/downloads
	req4 := httptest.NewRequest(http.MethodGet, "/api/hf/downloads", nil)
	authed(req4)
	w4 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w4, req4)

	if w4.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w4.Code)
	}
}

func TestCustomAgentAndMeshRouteEndpoints(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	// K3: registry writes are operator mutations.
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	authed := func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer op-token")
	}

	// 1. GET /api/agents/custom
	req1 := httptest.NewRequest(http.MethodGet, "/api/agents/custom", nil)
	w1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w1, req1)

	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w1.Code)
	}

	// 2. POST /api/agents/custom
	createBody := []byte(`{
		"id": "agent_test_analyst",
		"name": "Test Science Analyst",
		"role": "disconfirmation_officer",
		"description": "Analyzes variational convergence",
		"system_prompt": "You are a test analyst",
		"avatar_emoji": "🔬",
		"badge_color": "purple",
		"capabilities": ["test"],
		"modalities": ["text"],
		"preferred_model": "local/qwen2.5-coder:32b",
		"mcp_tools": [],
		"spend_budget_usd": 1.0,
		"memory_scopes": ["session"]
	}`)
	req2 := httptest.NewRequest(http.MethodPost, "/api/agents/custom", bytes.NewReader(createBody))
	authed(req2)
	w2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w2, req2)

	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w2.Code)
	}

	// 3. POST /api/mesh/route
	routeBody := []byte(`{
		"prompt": "Optimize VQE ansatz for FeMoco",
		"items": [{"modality": "molecule_3d", "data": "H2"}],
		"spend_budget_usd": 5.0
	}`)
	req3 := httptest.NewRequest(http.MethodPost, "/api/mesh/route", bytes.NewReader(routeBody))
	w3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w3, req3)

	if w3.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w3.Code)
	}

	var rResp struct {
		OK       bool                   `json:"ok"`
		Decision map[string]interface{} `json:"decision"`
	}
	if err := json.NewDecoder(w3.Body).Decode(&rResp); err != nil {
		t.Fatalf("failed to decode mesh route resp: %v", err)
	}
	if !rResp.OK {
		t.Fatalf("route envelope must be ok:true, got %+v", rResp)
	}
	// No model configured anywhere: the router refuses instead of
	// inventing a default. ok:false lives on the decision, not the envelope.
	if rResp.Decision["ok"] != false {
		t.Fatalf("unconfigured routing must refuse, got %+v", rResp.Decision)
	}
	if _, ok := rResp.Decision["explanation"].(string); !ok {
		t.Fatalf("refusal must explain, got %+v", rResp.Decision)
	}

	// 3b. Explicit model routes with the model echoed, never substituted.
	routeBodyNamed := []byte(`{
		"prompt": "Optimize VQE ansatz for FeMoCo",
		"items": [{"modality": "molecule_3d", "data": "H2"}],
		"preferred_model": "local/test-model",
		"spend_budget_usd": 5.0
	}`)
	req3b := httptest.NewRequest(http.MethodPost, "/api/mesh/route", bytes.NewReader(routeBodyNamed))
	w3b := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w3b, req3b)
	if w3b.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w3b.Code)
	}
	var rResp2 struct {
		OK       bool                   `json:"ok"`
		Decision map[string]interface{} `json:"decision"`
	}
	if err := json.NewDecoder(w3b.Body).Decode(&rResp2); err != nil {
		t.Fatalf("failed to decode mesh route resp: %v", err)
	}
	if rResp2.Decision["ok"] != true || rResp2.Decision["model"] != "local/test-model" {
		t.Fatalf("explicit model must route verbatim, got %+v", rResp2.Decision)
	}
}

func TestLedgerAppendIssuesServerReceipt(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	// W2.1: ledger append is an operator-gated write (provenance forgery
	// rail) — bearer required; unauthenticated forging refuses.
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	authedPost := func(body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/ledger/append", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer op-token")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		return w
	}

	// Bearerless forgery refuses before any allowlist check.
	anonReq := httptest.NewRequest(http.MethodPost, "/api/ledger/append", bytes.NewReader([]byte(`{"session_id":"x","event_type":"tribunal_commit","payload":{}}`)))
	anonW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(anonW, anonReq)
	if anonW.Code != http.StatusUnauthorized {
		t.Fatalf("bearerless ledger append must 401, got %d", anonW.Code)
	}

	tribunalSID := createSession(t, srv, "default")
	body, _ := json.Marshal(map[string]any{
		"session_id": tribunalSID,
		"event_type": "tribunal_commit",
		"payload":    map[string]any{"hypothesis_id": "H-1", "quorum_percent": 95.2},
	})
	w := authedPost(body)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp struct {
		OK         bool   `json:"ok"`
		RecordHash string `json:"record_hash"`
		EventID    int64  `json:"event_id"`
		PrevHash   string `json:"prev_hash"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if !resp.OK || len(resp.RecordHash) != 64 || resp.EventID <= 0 {
		t.Fatalf("server-issued receipt malformed: %+v", resp)
	}

	// A second commit must chain (different hash, prev linked), proving hash linkage.
	body2, _ := json.Marshal(map[string]any{
		"session_id": tribunalSID,
		"event_type": "peer_review",
		"payload":    map[string]any{"score": 9},
	})
	w2 := authedPost(body2)
	var resp2 struct {
		RecordHash string `json:"record_hash"`
		PrevHash   string `json:"prev_hash"`
	}
	if err := json.NewDecoder(w2.Body).Decode(&resp2); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if resp2.RecordHash == resp.RecordHash || resp2.PrevHash != resp.RecordHash {
		t.Fatalf("ledger chaining broken: %+v vs %+v", resp2, resp)
	}

	// Non-allowlisted event types are refused, not recorded.
	badBody, _ := json.Marshal(map[string]any{
		"session_id": tribunalSID,
		"event_type": "forged_advantage_claim",
		"payload":    map[string]any{},
	})
	badW := authedPost(badBody)
	if badW.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-allowlisted event, got %d", badW.Code)
	}
}

func TestSupervisorAbortSettlesJobsFailed(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	// W2.1: abort is an operator kill-switch — bearer required.
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	// Real session first: dispatch is attributed to registered sessions.
	sessBody, _ := json.Marshal(map[string]any{"title": "abort drill"})
	sessReq := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(sessBody))
	sessW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(sessW, sessReq)
	if sessW.Code != http.StatusCreated {
		t.Fatalf("expected 201 for session, got %d", sessW.Code)
	}
	var sessResp struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(sessW.Body).Decode(&sessResp); err != nil {
		t.Fatalf("decode failed: %v", err)
	}

	// Queue a job (no workers running in tests, so it stays QUEUED).
	jobBody, _ := json.Marshal(map[string]any{
		"session_id": sessResp.ID, "qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "shots": 100,
	})
	jobReq := httptest.NewRequest(http.MethodPost, "/api/jobs", bytes.NewReader(jobBody))
	jobW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(jobW, jobReq)
	if jobW.Code != http.StatusCreated {
		t.Fatalf("expected 201 for job submit, got %d", jobW.Code)
	}

	abortBody, _ := json.Marshal(map[string]any{"session_id": sessResp.ID})
	// Bearerless kill-switch refuses before touching jobs.
	anonAbort := httptest.NewRequest(http.MethodPost, "/api/supervisor/abort", bytes.NewReader(abortBody))
	anonW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(anonW, anonAbort)
	if anonW.Code != http.StatusUnauthorized {
		t.Fatalf("bearerless abort must 401, got %d", anonW.Code)
	}
	abortReq := httptest.NewRequest(http.MethodPost, "/api/supervisor/abort", bytes.NewReader(abortBody))
	abortReq.Header.Set("Authorization", "Bearer op-token")
	abortW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(abortW, abortReq)
	if abortW.Code != http.StatusOK {
		t.Fatalf("expected 200 for abort, got %d", abortW.Code)
	}
	var abortResp struct {
		OK           bool   `json:"ok"`
		AbortedCount int    `json:"aborted_count"`
		AbortReceipt string `json:"abort_receipt"`
	}
	if err := json.NewDecoder(abortW.Body).Decode(&abortResp); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if !abortResp.OK || abortResp.AbortedCount != 1 || len(abortResp.AbortReceipt) != 64 {
		t.Fatalf("abort receipt malformed: %+v", abortResp)
	}

	// The queued job must now read back failed.
	listReq := httptest.NewRequest(http.MethodGet, "/api/jobs?session_id="+sessResp.ID, nil)
	listW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(listW, listReq)
	var listResp struct {
		Jobs []struct {
			Status     string `json:"status"`
			StatusCode int32  `json:"status_code"`
		} `json:"jobs"`
	}
	if err := json.NewDecoder(listW.Body).Decode(&listResp); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if len(listResp.Jobs) != 1 || listResp.Jobs[0].Status != "failed" || listResp.Jobs[0].StatusCode != int32(pb.JobStatus_JOB_STATUS_FAILED) {
		t.Fatalf("aborted job must read back failed: %+v", listResp)
	}
}

func edSignForTest(t *testing.T, priv []byte, msg []byte) []byte {
	t.Helper()
	if len(priv) != kcrypto.Ed25519PrivateKeySize {
		t.Fatalf("bad privkey size %d", len(priv))
	}
	return kcrypto.Ed25519Sign(kcrypto.Ed25519PrivateKey(priv), msg)
}

func signTenantAction(t *testing.T, priv []byte, pubHex, tenantID, action string, params any) tenants.AdminAction {
	t.Helper()
	hash, err := tenants.ParamsHashOf(params)
	if err != nil {
		t.Fatalf("params hash: %v", err)
	}
	a := tenants.AdminAction{
		TenantID:   tenantID,
		Action:     action,
		ParamsHash: hash,
		Expiry:     time.Now().UTC().Add(5 * time.Minute),
		PubkeyHex:  pubHex,
	}
	// Sign via the mandates-equivalent canonical encoding through tenants package helper.
	sig := edSignForTest(t, priv, a.CanonicalPayload())
	a.SignatureHex = hex.EncodeToString(sig)
	return a
}

func TestTenantRoutesLifecycle(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	// R4: tenant mutations sit behind the bearer rail.
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	// Register lab.
	createBody, _ := json.Marshal(map[string]any{"id": "lab-route", "display_name": "Route Lab"})
	req := httptest.NewRequest(http.MethodPost, "/api/tenants", bytes.NewReader(createBody))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", w.Code)
	}
	var created struct {
		ID            string  `json:"id"`
		AutonomyLevel string  `json:"autonomy_level"`
		SpendCeiling  float64 `json:"spend_ceiling_usd"`
	}
	if err := json.NewDecoder(w.Body).Decode(&created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.AutonomyLevel != "L1" || created.SpendCeiling != 150.0 {
		t.Fatalf("new lab must start L1/150: %+v", created)
	}

	// Bootstrap admin key (first write, no envelope).
	_, priv, _ := kcrypto.GenerateEd25519Key()
	pubHex := hex.EncodeToString(priv.Public().(kcrypto.Ed25519PublicKey))
	adminBody, _ := json.Marshal(map[string]any{"tenant_id": "lab-route", "new_admin_pubkey_hex": pubHex})
	req = httptest.NewRequest(http.MethodPost, "/api/tenants/admin-key", bytes.NewReader(adminBody))
	req.Header.Set("Authorization", "Bearer op-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin bootstrap, got %d: %s", w.Code, w.Body.String())
	}

	// Grant L2 with a bound envelope.
	grantAct := signTenantAction(t, priv, pubHex, "lab-route", "grant_autonomy", map[string]string{"level": "L2"})
	grantBody, _ := json.Marshal(map[string]any{"tenant_id": "lab-route", "level": "L2", "action": grantAct})
	req = httptest.NewRequest(http.MethodPost, "/api/tenants/autonomy", bytes.NewReader(grantBody))
	req.Header.Set("Authorization", "Bearer op-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for grant, got %d: %s", w.Code, w.Body.String())
	}

	// Mismatched params must refuse (envelope binds different level).
	badAct := signTenantAction(t, priv, pubHex, "lab-route", "grant_autonomy", map[string]string{"level": "L3"})
	badBody, _ := json.Marshal(map[string]any{"tenant_id": "lab-route", "level": "L2", "action": badAct})
	req = httptest.NewRequest(http.MethodPost, "/api/tenants/autonomy", bytes.NewReader(badBody))
	req.Header.Set("Authorization", "Bearer op-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for param-mismatched envelope, got %d", w.Code)
	}

	// Revoke drops to L0.
	revAct := signTenantAction(t, priv, pubHex, "lab-route", "revoke_autonomy", map[string]string{"reason": "drill"})
	revBody, _ := json.Marshal(map[string]any{"tenant_id": "lab-route", "reason": "drill", "action": revAct})
	req = httptest.NewRequest(http.MethodPost, "/api/tenants/revoke", bytes.NewReader(revBody))
	req.Header.Set("Authorization", "Bearer op-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for revoke, got %d: %s", w.Code, w.Body.String())
	}
	var revoked struct {
		AutonomyLevel string `json:"autonomy_level"`
	}
	if err := json.NewDecoder(w.Body).Decode(&revoked); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if revoked.AutonomyLevel != "L0" {
		t.Fatalf("revoke must drop to L0: %+v", revoked)
	}
}

func TestMandateClampedToTenantCeiling(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	// R4: tenant mutations + verify sit behind the bearer rail.
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	// Lab with a $40 ceiling.
	createBody, _ := json.Marshal(map[string]any{"id": "lab-cap", "display_name": "Cap Lab"})
	req := httptest.NewRequest(http.MethodPost, "/api/tenants", bytes.NewReader(createBody))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", w.Code)
	}
	_, priv, _ := kcrypto.GenerateEd25519Key()
	pubHex := hex.EncodeToString(priv.Public().(kcrypto.Ed25519PublicKey))
	adminBody, _ := json.Marshal(map[string]any{"tenant_id": "lab-cap", "new_admin_pubkey_hex": pubHex})
	req = httptest.NewRequest(http.MethodPost, "/api/tenants/admin-key", bytes.NewReader(adminBody))
	req.Header.Set("Authorization", "Bearer op-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("bootstrap: %d", w.Code)
	}
	ceilAct := signTenantAction(t, priv, pubHex, "lab-cap", "set_ceiling", map[string]float64{"ceiling_usd": 40})
	ceilBody, _ := json.Marshal(map[string]any{"tenant_id": "lab-cap", "ceiling_usd": 40.0, "action": ceilAct})
	req = httptest.NewRequest(http.MethodPost, "/api/tenants/ceiling", bytes.NewReader(ceilBody))
	req.Header.Set("Authorization", "Bearer op-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("set ceiling: %d %s", w.Code, w.Body.String())
	}

	// Unknown tenant must refuse (no more session-id-as-tenant conflation).
	verify := func(tenant string, budget float64) bool {
		m, err := mandates.SignMandate(priv, tenant, "job-cap", budget, time.Now().UTC().Add(time.Hour))
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		body, _ := json.Marshal(m)
		r := httptest.NewRequest(http.MethodPost, "/api/mandates/verify", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer op-token")
		wr := httptest.NewRecorder()
		h.ServeHTTP(wr, r)
		var resp struct {
			Valid bool `json:"valid"`
		}
		if err := json.NewDecoder(wr.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return resp.Valid
	}
	if verify("no-such-lab", 10) {
		t.Fatalf("unknown tenant must refuse")
	}
	if !verify("lab-cap", 25) {
		t.Fatalf("$25 under $40 ceiling must verify")
	}
	if verify("lab-cap", 100) {
		t.Fatalf("$100 over $40 ceiling must refuse")
	}
}

func TestL0TenantRefusesDispatch(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	// R4: tenant mutations sit behind the bearer rail.
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	// Bootstrap default-tenant admin, then revoke the lab to L0.
	_, priv, _ := kcrypto.GenerateEd25519Key()
	pubHex := hex.EncodeToString(priv.Public().(kcrypto.Ed25519PublicKey))
	adminBody, _ := json.Marshal(map[string]any{"tenant_id": "default", "new_admin_pubkey_hex": pubHex})
	req := httptest.NewRequest(http.MethodPost, "/api/tenants/admin-key", bytes.NewReader(adminBody))
	req.Header.Set("Authorization", "Bearer op-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("bootstrap: %d %s", w.Code, w.Body.String())
	}
	revAct := signTenantAction(t, priv, pubHex, "default", "revoke_autonomy", map[string]string{"reason": "drill"})
	revBody, _ := json.Marshal(map[string]any{"tenant_id": "default", "reason": "drill", "action": revAct})
	req = httptest.NewRequest(http.MethodPost, "/api/tenants/revoke", bytes.NewReader(revBody))
	req.Header.Set("Authorization", "Bearer op-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", w.Code, w.Body.String())
	}

	// Dispatch must now refuse at the edge with 403 — against an explicit
	// default-tenant session, proving the refusal is the autonomy rule
	// (G7: missing ids 404 before autonomy is even consulted).
	sessBody, _ := json.Marshal(map[string]any{"title": "l0 drill"})
	sessReq := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(sessBody))
	sessW := httptest.NewRecorder()
	h.ServeHTTP(sessW, sessReq)
	var l0sess struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(sessW.Body).Decode(&l0sess); err != nil || l0sess.ID == "" {
		t.Fatalf("session setup: %v", err)
	}
	jobBody, _ := json.Marshal(map[string]any{"session_id": l0sess.ID, "qasm": "OPENQASM 2.0;\\nqreg q[1];\\ncreg c[1];\\n", "shots": 100})
	jobReq := httptest.NewRequest(http.MethodPost, "/api/jobs", bytes.NewReader(jobBody))
	jobW := httptest.NewRecorder()
	h.ServeHTTP(jobW, jobReq)
	if jobW.Code != http.StatusForbidden {
		t.Fatalf("L0 tenant dispatch must 403, got %d", jobW.Code)
	}

	// And a missing session id 404s (no unattributed dispatch).
	jobBody, _ = json.Marshal(map[string]any{"qasm": "OPENQASM 2.0;\\nqreg q[1];\\ncreg c[1];\\n", "shots": 100})
	jobReq = httptest.NewRequest(http.MethodPost, "/api/jobs", bytes.NewReader(jobBody))
	jobW = httptest.NewRecorder()
	h.ServeHTTP(jobW, jobReq)
	if jobW.Code != http.StatusNotFound {
		t.Fatalf("dispatch without session_id must 404, got %d", jobW.Code)
	}
}

func TestLedgerExportGate(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	// Own session with own-tenant records exports fine.
	sessBody, _ := json.Marshal(map[string]any{"title": "export drill"})
	sessReq := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(sessBody))
	sessW := httptest.NewRecorder()
	h.ServeHTTP(sessW, sessReq)
	var sessResp struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(sessW.Body).Decode(&sessResp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	expBody, _ := json.Marshal(map[string]any{"session_id": sessResp.ID, "format": "markdown"})
	expReq := httptest.NewRequest(http.MethodPost, "/api/ledger/export", bytes.NewReader(expBody))
	expW := httptest.NewRecorder()
	h.ServeHTTP(expW, expReq)
	if expW.Code != http.StatusOK {
		t.Fatalf("own-tenant export must pass, got %d: %s", expW.Code, expW.Body.String())
	}

	// Unknown session refuses (no oracle for session existence + labels).
	badBody, _ := json.Marshal(map[string]any{"session_id": "ghost", "format": "json"})
	badReq := httptest.NewRequest(http.MethodPost, "/api/ledger/export", bytes.NewReader(badBody))
	badW := httptest.NewRecorder()
	h.ServeHTTP(badW, badReq)
	if badW.Code != http.StatusForbidden {
		t.Fatalf("unknown session export must 403, got %d", badW.Code)
	}
}

func TestA2AHarnessAndQIRDelegation(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	a2a := srv.A2AServer()

	submit := func(taskType, payload string) string {
		t.Helper()
		// W0.5: delegation names its scope + budget (default-deny roots).
		params, _ := json.Marshal(map[string]any{
			"task_type": taskType, "payload": json.RawMessage(payload),
			"scopes": []string{taskType}, "max_budget_usd": 5.0,
		})
		resp := a2a.HandleRequest(&agents.JSONRPCRequest{JSONRPC: "2.0", ID: 1, Method: "a2a.SubmitTask", Params: params})
		if resp.Error != nil {
			t.Fatalf("submit %s: %+v", taskType, resp.Error)
		}
		task, _ := resp.Result.(*agents.A2ATask)
		return task.ID
	}
	poll := func(id string) *agents.A2ATask {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"task_id": id})
		for i := 0; i < 150; i++ {
			resp := a2a.HandleRequest(&agents.JSONRPCRequest{JSONRPC: "2.0", ID: 2, Method: "a2a.GetTaskStatus", Params: params})
			if resp.Error != nil {
				t.Fatalf("status: %+v", resp.Error)
			}
			task, _ := resp.Result.(*agents.A2ATask)
			if task.Status == agents.TaskStatusCompleted || task.Status == agents.TaskStatusFailed {
				return task
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("task %s never settled", id)
		return nil
	}

	// QIR lowering executes locally with a ledger receipt (offline-safe).
	qirID := submit("qir_llvm_lowering", `{"qasm":"OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0], q[1];"}`)
	qirTask := poll(qirID)
	if qirTask.Status != agents.TaskStatusCompleted {
		t.Fatalf("qir delegation must complete: %+v", qirTask)
	}
	if qirTask.Result["compiler_used"] == "" || qirTask.Result["ledger_receipt"] == "" {
		t.Fatalf("qir result must carry backend label + receipt: %+v", qirTask.Result)
	}

	// Invalid harness artifact refuses before compute (no sandbox needed).
	badID := submit("variational_ansatz_optimization", `{"harness_id":"ansatz-search","artifact":"print(1)"}`)
	badTask := poll(badID)
	if badTask.Status != agents.TaskStatusFailed {
		t.Fatalf("invalid artifact must fail: %+v", badTask)
	}

	// Unknown harness refuses.
	unknownID := submit("variational_ansatz_optimization", `{"harness_id":"nope","artifact":"x"}`)
	unknownTask := poll(unknownID)
	if unknownTask.Status != agents.TaskStatusFailed {
		t.Fatalf("unknown harness must fail: %+v", unknownTask)
	}
}

func TestCrossTenantGrantFlow(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	// R4: grants mutations sit behind the bearer rail.
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	post := func(path string, body any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer op-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out map[string]any
		_ = json.NewDecoder(w.Body).Decode(&out)
		return w.Code, out
	}

	// Two labs with bootstrapped admins.
	_, privA, _ := kcrypto.GenerateEd25519Key()
	pubAHex := hex.EncodeToString(privA.Public().(kcrypto.Ed25519PublicKey))
	_, privB, _ := kcrypto.GenerateEd25519Key()
	pubBHex := hex.EncodeToString(privB.Public().(kcrypto.Ed25519PublicKey))
	for _, lab := range []string{"lab-grantor", "lab-grantee"} {
		if code, _ := post("/api/tenants", map[string]any{"id": lab}); code != http.StatusCreated {
			t.Fatalf("register %s: %d", lab, code)
		}
	}
	mkAdmin := func(lab, pub string) {
		t.Helper()
		code, _ := post("/api/tenants/admin-key", map[string]any{"tenant_id": lab, "new_admin_pubkey_hex": pub})
		if code != http.StatusOK {
			t.Fatalf("bootstrap %s: %d", lab, code)
		}
	}
	mkAdmin("lab-grantor", pubAHex)
	mkAdmin("lab-grantee", pubBHex)

	didB, err := grants.DIDForAdminPubkey(pubBHex)
	if err != nil {
		t.Fatalf("did: %v", err)
	}
	privAHex := hex.EncodeToString(privA) // 64-byte ed25519 private key
	rootSealed, _, err := grants.MintGrant(
		privAHex, didB, "lab-grantor", "lab-grantee", "qpu/submit",
		[]string{grants.ScopeQPUSubmit, grants.ScopeRead}, 60.0, time.Hour)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	chain := grants.EncodeChainB64([][]byte{rootSealed})

	// Register the chain.
	code, reg := post("/api/grants/register", map[string]any{"chain": chain})
	if code != http.StatusOK || reg["ok"] != true {
		t.Fatalf("register: %d %+v", code, reg)
	}
	rootCID, _ := reg["root_cid"].(string)
	if rootCID == "" {
		t.Fatalf("no root cid: %+v", reg)
	}

	// Session in the grantee lab.
	sessBody, _ := json.Marshal(map[string]any{"title": "grant drill", "tenant_id": "lab-grantee"})
	sessReq := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(sessBody))
	sessReq.Header.Set("Authorization", "Bearer op-token") // T-09b: fixtures mint as operator
	sessW := httptest.NewRecorder()
	h.ServeHTTP(sessW, sessReq)
	var sessResp struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(sessW.Body).Decode(&sessResp); err != nil {
		t.Fatalf("session: %v", err)
	}

	// QPU job citing the grant: admitted (201, queued — no workers in tests).
	qpu := map[string]any{"session_id": sessResp.ID, "qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n",
		"backend": "ibm_brisbane", "shots": 100, "budget_usd": 25.0, "grant_chain": chain,
		"caller_jurisdictions": []string{"US"}}
	rawQ, _ := json.Marshal(qpu)
	dbgReq := httptest.NewRequest(http.MethodPost, "/api/jobs", bytes.NewReader(rawQ))
	dbgW := httptest.NewRecorder()
	h.ServeHTTP(dbgW, dbgReq)
	code = dbgW.Code
	if code != http.StatusCreated {
		t.Fatalf("granted QPU job must admit, got %d", code)
	}

	// Foreign-tenant input label covered by the read grant: admitted.
	qpu["input_labels"] = []string{"tenant/lab-grantor"}
	code, _ = post("/api/jobs", qpu)
	if code != http.StatusCreated {
		t.Fatalf("grant-covered foreign label must admit, got %d", code)
	}

	// Revoke as the granting admin; both paths now refuse.
	revAct := signTenantAction(t, privA, pubAHex, "lab-grantor", "revoke_grant",
		map[string]string{"root_cid": rootCID, "reason": "drill"})
	code, _ = post("/api/grants/revoke", map[string]any{"root_cid": rootCID, "reason": "drill", "action": revAct})
	if code != http.StatusOK {
		t.Fatalf("revoke: %d", code)
	}
	code, _ = post("/api/jobs", qpu)
	if code == http.StatusCreated {
		t.Fatalf("revoked grant must refuse dispatch")
	}
}

// W0.8: leaf revocation is surgical end-to-end — revoking the exact
// envelope kills chains containing it while the root-only chain still
// admits (the grantee's other delegations keep working).
func TestGrantLeafRevokeSurgical(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	post := func(path string, body any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer op-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out map[string]any
		_ = json.NewDecoder(w.Body).Decode(&out)
		return w.Code, out
	}
	_, privA, _ := kcrypto.GenerateEd25519Key()
	pubAHex := hex.EncodeToString(privA.Public().(kcrypto.Ed25519PublicKey))
	_, privB, _ := kcrypto.GenerateEd25519Key()
	pubBHex := hex.EncodeToString(privB.Public().(kcrypto.Ed25519PublicKey))
	for _, lab := range []string{"lab-leaf-grantor", "lab-leaf-grantee"} {
		if code, _ := post("/api/tenants", map[string]any{"id": lab}); code != http.StatusCreated {
			t.Fatalf("register %s: %d", lab, code)
		}
	}
	mkAdmin := func(lab, pub string) {
		t.Helper()
		if code, _ := post("/api/tenants/admin-key", map[string]any{"tenant_id": lab, "new_admin_pubkey_hex": pub}); code != http.StatusOK {
			t.Fatalf("bootstrap %s: %d", lab, code)
		}
	}
	mkAdmin("lab-leaf-grantor", pubAHex)
	mkAdmin("lab-leaf-grantee", pubBHex)
	didB, err := grants.DIDForAdminPubkey(pubBHex)
	if err != nil {
		t.Fatalf("did: %v", err)
	}
	_, agentPriv, _ := kcrypto.GenerateEd25519Key()
	didAg, err := grants.DIDForAdminPubkey(hex.EncodeToString(agentPriv.Public().(kcrypto.Ed25519PublicKey)))
	if err != nil {
		t.Fatalf("did: %v", err)
	}
	rootSealed, _, err := grants.MintGrant(
		hex.EncodeToString(privA), didB, "lab-leaf-grantor", "lab-leaf-grantee", "qpu/submit",
		[]string{grants.ScopeQPUSubmit, grants.ScopeRead}, 60.0, time.Hour)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	// Grantee narrows to the agent leaf (issuer == parent audience).
	leafSealed, _, err := grants.AttenuateGrant(rootSealed, hex.EncodeToString(privB), didAg,
		"qpu/submit", []string{grants.ScopeQPUSubmit}, 25.0, 10*time.Minute)
	if err != nil {
		t.Fatalf("attenuate: %v", err)
	}
	leafChain := grants.EncodeChainB64([][]byte{rootSealed, leafSealed})
	code, reg := post("/api/grants/register", map[string]any{"chain": leafChain})
	if code != http.StatusOK || reg["ok"] != true {
		t.Fatalf("register leaf chain: %d %+v", code, reg)
	}
	leafCID, _ := reg["leaf_cid"].(string)
	if leafCID == "" {
		t.Fatalf("no leaf cid: %+v", reg)
	}
	sessBody, _ := json.Marshal(map[string]any{"title": "leaf drill", "tenant_id": "lab-leaf-grantee"})
	sessReq := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(sessBody))
	sessReq.Header.Set("Authorization", "Bearer op-token") // T-09b: fixtures mint as operator
	sessW := httptest.NewRecorder()
	h.ServeHTTP(sessW, sessReq)
	var sessResp struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(sessW.Body).Decode(&sessResp); err != nil {
		t.Fatalf("session: %v", err)
	}
	leafJob := map[string]any{"session_id": sessResp.ID, "qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n",
		"backend": "ibm_brisbane", "shots": 100, "budget_usd": 10.0, "grant_chain": leafChain,
		"caller_jurisdictions": []string{"US"}}
	if code, _ := post("/api/jobs", leafJob); code != http.StatusCreated {
		t.Fatalf("leaf chain must admit before revocation, got %d", code)
	}
	// Revoke by leaf CID; the exact envelope dies...
	leafAct := signTenantAction(t, privA, pubAHex, "lab-leaf-grantor", "revoke_grant",
		map[string]string{"leaf_cid": leafCID, "reason": "leaf drill"})
	if code, _ := post("/api/grants/revoke", map[string]any{"leaf_cid": leafCID, "reason": "leaf drill", "action": leafAct}); code != http.StatusOK {
		t.Fatalf("leaf revoke: %d", code)
	}
	if code, _ := post("/api/jobs", leafJob); code == http.StatusCreated {
		t.Fatalf("leaf-revoked chain must refuse dispatch")
	}
	// ...while the root-only chain (no revoked envelope inside) still admits.
	rootJob := map[string]any{"session_id": sessResp.ID, "qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n",
		"backend": "ibm_brisbane", "shots": 100, "budget_usd": 10.0,
		"grant_chain":          grants.EncodeChainB64([][]byte{rootSealed}),
		"caller_jurisdictions": []string{"US"}}
	if code, _ := post("/api/jobs", rootJob); code != http.StatusCreated {
		t.Fatalf("root-only chain must survive leaf revocation, got %d", code)
	}
	// Both CIDs at once is not an operation.
	bothAct := signTenantAction(t, privA, pubAHex, "lab-leaf-grantor", "revoke_grant",
		map[string]string{"root_cid": "x", "leaf_cid": leafCID, "reason": "both"})
	if code, _ := post("/api/grants/revoke", map[string]any{"root_cid": "x", "leaf_cid": leafCID, "reason": "both", "action": bothAct}); code != http.StatusBadRequest {
		t.Fatalf("dual-CID revoke must 400, got %d", code)
	}
}

func TestTenantsListForLabsView(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	post := func(body map[string]any) int {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/tenants", bytes.NewReader(raw))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	if code := post(map[string]any{"id": "lab-a", "display_name": "Lab A"}); code != http.StatusCreated {
		t.Fatalf("create lab-a, got %d", code)
	}
	if code := post(map[string]any{"id": "lab-b", "display_name": "Lab B"}); code != http.StatusCreated {
		t.Fatalf("create lab-b, got %d", code)
	}

	anon := httptest.NewRequest(http.MethodGet, "/api/tenants", nil)
	anonW := httptest.NewRecorder()
	h.ServeHTTP(anonW, anon)
	if anonW.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous multi-lab tenant list must 401, got %d", anonW.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/tenants", nil)
	req.Header.Set("Authorization", "Bearer op-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/tenants, got %d", w.Code)
	}
	var resp struct {
		Tenants []struct {
			ID              string  `json:"id"`
			DisplayName     string  `json:"display_name"`
			AutonomyLevel   string  `json:"autonomy_level"`
			SpendCeilingUSD float64 `json:"spend_ceiling_usd"`
			SpentUSD        float64 `json:"spent_usd"`
			Status          string  `json:"status"`
		} `json:"tenants"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Tenants) < 3 { // default + lab-a + lab-b
		t.Fatalf("expected at least 3 labs, got %d", len(resp.Tenants))
	}
	for _, lab := range resp.Tenants {
		if lab.AutonomyLevel == "" || lab.Status == "" {
			t.Fatalf("lab row must carry autonomy + status: %+v", lab)
		}
	}
}

func TestLiteratureRouteGuards(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	// Missing query: 400, never a bridge call.
	req := httptest.NewRequest(http.MethodGet, "/api/literature", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("queryless literature request must 400, got %d", w.Code)
	}

	// Wrong method: 405.
	req = httptest.NewRequest(http.MethodPost, "/api/literature?query=vqe", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST literature must 405, got %d", w.Code)
	}

	// Nil bridge test double: honest 503, never silent data.
	req = httptest.NewRequest(http.MethodGet, "/api/literature?query=vqe&limit=3", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("bridgeless literature must 503, got %d", w.Code)
	}
}

func TestCampaignVersionsEndpoint(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()

	sessBody, _ := json.Marshal(map[string]any{"title": "versions drill"})
	sessReq := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(sessBody))
	sessW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(sessW, sessReq)
	if sessW.Code != http.StatusCreated {
		t.Fatalf("expected 201 for session, got %d", sessW.Code)
	}
	var sessResp struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(sessW.Body).Decode(&sessResp); err != nil {
		t.Fatal(err)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sessResp.ID+"/campaign/versions?limit=10", nil)
	getW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(getW, getReq)
	if getW.Code != http.StatusOK {
		t.Fatalf("expected 200 for versions, got %d", getW.Code)
	}
	var out struct {
		Versions []struct {
			Version int64  `json:"version"`
			Trigger string `json:"trigger"`
		} `json:"versions"`
	}
	if err := json.NewDecoder(getW.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Versions) != 1 || out.Versions[0].Trigger != "session-create" {
		t.Errorf("expected single session-create version, got %+v", out.Versions)
	}

	// Unknown session: empty list, never an error shell.
	missReq := httptest.NewRequest(http.MethodGet, "/api/sessions/missing/campaign/versions", nil)
	missW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(missW, missReq)
	if missW.Code != http.StatusNotFound {
		t.Fatalf("expected 404 ghost_session for unknown session versions, got %d", missW.Code)
	}
}

// K1: exec-backed chemistry endpoints label demo defaults and name their
// interpreter; failures are 503 with cause, never silent. RDKit is absent
// in CI (chemistry extra not installed) — skip with reason there, assert
// fully where the backend exists.
func rdkitAvailable() bool {
	// Test CWD is pkg/api: ../../../.venv is platform/.venv.
	for _, py := range []string{"../../../.venv/bin/python3", "python3"} {
		cmd := exec.Command(py, "-c", "import rdkit")
		if err := cmd.Run(); err == nil {
			return true
		}
	}
	return false
}

func TestChemistryADMETDefaultLabeled(t *testing.T) {
	if !rdkitAvailable() {
		t.Skip("rdkit absent: ADMET backend cannot run here")
	}
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	// No SMILES: Aspirin default, labeled + interpreter named.
	req := httptest.NewRequest(http.MethodGet, "/api/chemistry/admet", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("default ADMET must answer 200, got %d: %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.NewDecoder(w.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out["defaulted_smiles"] != true {
		t.Errorf("default SMILES must be labeled, got %v", out["defaulted_smiles"])
	}
	if _, ok := out["evaluated_by"].(string); !ok {
		t.Errorf("response must name the interpreter, got %v", out["evaluated_by"])
	}
	if out["molecular_weight"] == nil {
		t.Errorf("default evaluation must still compute, got %v", out)
	}

	// Explicit SMILES: same shape, not marked defaulted.
	req = httptest.NewRequest(http.MethodGet, "/api/chemistry/admet?smiles=CCO", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("explicit ADMET must answer 200, got %d: %s", w.Code, w.Body.String())
	}
	out = nil
	if err := json.NewDecoder(w.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out["defaulted_smiles"] != false {
		t.Errorf("explicit SMILES must not be marked defaulted, got %v", out["defaulted_smiles"])
	}

	// SMILES with hydrogen / inorganic fragments that trigger RDKit stderr warnings
	req = httptest.NewRequest(http.MethodGet, "/api/chemistry/admet?smiles=%5BLi%2B%5D.%5BH-%5D", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("LiH ADMET must answer 200 despite RDKit stderr warnings, got %d: %s", w.Code, w.Body.String())
	}
	var lihOut map[string]any
	if err := json.NewDecoder(w.Body).Decode(&lihOut); err != nil {
		t.Fatalf("failed to decode LiH response: %v", err)
	}
	if lihOut["smiles"] != "[Li+].[H-]" {
		t.Errorf("expected smiles [Li+].[H-], got %v", lihOut["smiles"])
	}
}

func TestDiscoveryPipelineDefaultsLabeled(t *testing.T) {
	if !rdkitAvailable() {
		t.Skip("rdkit absent: discovery backend cannot run here")
	}
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	post := func(body any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/discovery/pipeline", bytes.NewReader(raw))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out map[string]any
		_ = json.NewDecoder(w.Body).Decode(&out)
		return w.Code, out
	}

	// Empty body: demo target + candidates, both labeled.
	code, out := post(map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("default pipeline must answer 200, got %d: %v", code, out)
	}
	if out["defaulted_target"] != true || out["defaulted_candidates"] != true {
		t.Errorf("demo defaults must be labeled, got target=%v candidates=%v",
			out["defaulted_target"], out["defaulted_candidates"])
	}
	if out["total_evaluated"] != float64(3) {
		t.Errorf("demo set must evaluate 3 candidates, got %v", out["total_evaluated"])
	}

	// Explicit target + candidates: computed, unmarked.
	code, out = post(map[string]any{
		"target":     "test-target",
		"candidates": []any{map[string]any{"name": "Ethanol", "smiles": "CCO"}},
	})
	if code != http.StatusOK {
		t.Fatalf("explicit pipeline must answer 200, got %d: %v", code, out)
	}
	if out["defaulted_target"] != false || out["defaulted_candidates"] != false {
		t.Errorf("explicit inputs must not be marked defaulted, got %v", out)
	}
	if out["total_evaluated"] != float64(1) {
		t.Errorf("must evaluate exactly the 1 given candidate, got %v", out)
	}
}

// K2: GET /api/loops accepts session_id scope. Unfiltered keeps the
// global view; filtered counts only that session's loops (the console
// header was counting the fleet's loops as the session's).
func TestLoopsSessionScope(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	mkLoop := func(sess string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"session_id": sess, "max_steps": 5})
		req := httptest.NewRequest(http.MethodPost, "/api/loops", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer op-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("register loop in %s: %d", sess, w.Code)
		}
	}
	sessA := createSession(t, srv, "default")
	sessB := createSession(t, srv, "default")
	mkLoop(sessA)
	mkLoop(sessA)
	mkLoop(sessB)

	get := func(qs string) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/loops"+qs, nil)
		req.Header.Set("Authorization", "Bearer op-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out struct {
			Loops []any `json:"loops"`
		}
		_ = json.NewDecoder(w.Body).Decode(&out)
		return len(out.Loops)
	}
	if n := get(""); n != 3 {
		t.Errorf("unfiltered must list all loops, got %d", n)
	}
	if n := get("?session_id=" + sessA); n != 2 {
		t.Errorf("sess-A scope must list 2, got %d", n)
	}
	if n := get("?session_id=" + sessB); n != 1 {
		t.Errorf("sess-B scope must list 1, got %d", n)
	}
	if n := get("?session_id=ghost"); n != 0 {
		t.Errorf("unknown session must list 0, got %d", n)
	}
}

// Audit 2026-10-21: domain validation refusals must be 400, never 500.
// POST /api/loops with no/invalid spend bound and POST /api/hf/download
// with missing fields both returned HTTP 500 with a validation message.
// The message was right; the status lied (500 = our bug, retryable; 400 =
// caller error, fix the shape). Pins the corrected contract.
func TestValidationRefusalsAre400Not500(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	h := srv.Handler()

	post := func(path, token string, body any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}

	if code, body := post("/api/loops", "op-token", map[string]any{}); code != http.StatusBadRequest {
		t.Errorf("POST /api/loops {} must 400, got %d (%s)", code, body)
	} else if !strings.Contains(body, "maxSteps") {
		t.Errorf("POST /api/loops {} 400 must name maxSteps, got %s", body)
	}
	s1 := createSession(t, srv, "default")
	if code, body := post("/api/loops", "op-token", map[string]any{"session_id": s1}); code != http.StatusBadRequest {
		t.Errorf("POST /api/loops without max_steps must 400, got %d (%s)", code, body)
	}
	if code, body := post("/api/hf/download", "op-token", map[string]any{}); code != http.StatusBadRequest {
		t.Errorf("POST /api/hf/download {} must 400, got %d (%s)", code, body)
	} else if !strings.Contains(body, "repo_id and filename are required") {
		t.Errorf("POST /api/hf/download {} 400 must name the missing fields, got %s", body)
	}
	if code, body := post("/api/hf/download", "op-token", map[string]any{"repo_id": "a/b"}); code != http.StatusBadRequest {
		t.Errorf("POST /api/hf/download without filename must 400, got %d (%s)", code, body)
	}
}

// T-11: over-threshold fetches without confirmed:true refuse with a
// named 400 (no download starts); the same body with confirmed:true
// passes the gate (network may still fail downstream — the gate, not
// the fetch, is what's pinned). Small/unknown sizes pass ungated.
func TestHFDownloadSizeConfirmGate(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	h := srv.Handler()

	post := func(body any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/hf/download", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer op-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}

	big := map[string]any{"repo_id": "a/b", "filename": "model.gguf", "size_bytes": 4_360_000_000}
	if code, body := post(big); code != http.StatusBadRequest {
		t.Errorf("4.36 GB unconfirmed fetch must 400, got %d (%s)", code, body)
	} else if !strings.Contains(body, "confirmed:true") {
		t.Errorf("400 must name the confirmed:true remedy, got %s", body)
	}
	small := map[string]any{"repo_id": "a/b", "filename": "tiny.gguf", "size_bytes": 1024}
	if code, _ := post(small); code == http.StatusBadRequest {
		t.Errorf("1 KiB fetch must pass the gate, got %d", code)
	}
	unknown := map[string]any{"repo_id": "a/b", "filename": "mystery.gguf"}
	if code, _ := post(unknown); code == http.StatusBadRequest {
		t.Errorf("unknown-size fetch must pass the gate, got %d", code)
	}
}

// Audit 2026-10-21: an empty job list serialized as "jobs":null, forcing
// every consumer to null-guard. Empty reads as [] on the wire.
func TestEmptyJobsListIsArray(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	sessBody, _ := json.Marshal(map[string]any{"title": "empty jobs drill"})
	sessReq := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(sessBody))
	sessW := httptest.NewRecorder()
	h.ServeHTTP(sessW, sessReq)
	if sessW.Code != http.StatusCreated {
		t.Fatalf("expected 201 for session, got %d", sessW.Code)
	}
	var sessResp struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(sessW.Body).Decode(&sessResp); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	listReq := httptest.NewRequest(http.MethodGet, "/api/jobs?session_id="+sessResp.ID, nil)
	listW := httptest.NewRecorder()
	h.ServeHTTP(listW, listReq)
	if listW.Code != http.StatusOK {
		t.Fatalf("expected 200 for jobs list, got %d", listW.Code)
	}
	if !strings.Contains(listW.Body.String(), `"jobs":[]`) {
		t.Errorf("empty jobs list must serialize as [], got %s", listW.Body.String())
	}

	// Same null-vs-[] class on the sessions list (fresh daemon reads null).
	listSess := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	listSessW := httptest.NewRecorder()
	h.ServeHTTP(listSessW, listSess)
	if listSessW.Code != http.StatusOK {
		t.Fatalf("expected 200 for sessions list, got %d", listSessW.Code)
	}
	// A fresh test server has sessions; assert shape, not emptiness: the
	// list must be a JSON array, never null.
	var sessList struct {
		Sessions []any `json:"sessions"`
	}
	if err := json.NewDecoder(listSessW.Body).Decode(&sessList); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if sessList.Sessions == nil {
		t.Errorf("sessions list must serialize as [], never null: %s", listSessW.Body.String())
	}
}

// Audit 2026-10-26: empty autoresearch loop list serialized as
// "loops":null (same null-list class as jobs/sessions). Empty reads [].
func TestEmptyAutoloopsListIsArray(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/api/autoresearch/loops", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for loops list, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"loops":[]`) {
		t.Errorf("empty autoloops list must serialize as [], got %s", w.Body.String())
	}
}

// Audit 2026-10-21: supervisor "loop not found" errors surfaced as HTTP
// 500 (same class as the loops/hf-download validation 500s) — including
// for DB-persisted sleeping loops after a restart dropped the in-memory
// registry. Unknown ids are 404; only execution failures stay 500.
func TestUnknownLoopIDIs404(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	for _, action := range []string{"kill", "pause", "step"} {
		req := httptest.NewRequest(http.MethodPost, "/api/loops/no-such-loop/"+action, nil)
		req.Header.Set("Authorization", "Bearer op-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("POST /api/loops/no-such-loop/%s must 404, got %d (%s)", action, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "loop not found") {
			t.Errorf("404 must name the missing loop, got %s", w.Body.String())
		}
	}
}

// Audit 2026-10-21: bare "iq3_s" (the Strata default) classified as cloud
// and refused for spend — the default model could not route. The handler
// qualifies exact settings matches ("strata/iq3_s"), which routes local.
func TestMeshRouteQualifiesBareDefaultModel(t *testing.T) {
	t.Setenv("KUBONA_LLM_PROVIDER", "strata")
	t.Setenv("STRATA_MODEL", "iq3_s")
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	raw, _ := json.Marshal(map[string]any{"prompt": "route this", "preferred_model": "iq3_s"})
	req := httptest.NewRequest(http.MethodPost, "/api/mesh/route", bytes.NewReader(raw))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var out struct {
		Decision struct {
			OK       bool    `json:"ok"`
			Provider string  `json:"provider"`
			IsLocal  bool    `json:"is_local"`
			Cost     float64 `json:"estimated_cost_usd"`
		} `json:"decision"`
	}
	if err := json.NewDecoder(w.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !out.Decision.OK || !out.Decision.IsLocal || out.Decision.Provider != "strata" {
		t.Errorf("bare default model must route local via strata, got %+v", out.Decision)
	}
	if out.Decision.Cost != 0 {
		t.Errorf("local route must cost 0, got %v", out.Decision.Cost)
	}
}

// Audit 2026-10-21: hex-decode-then-length-check wrapped a possibly-nil err
// with %w, leaking "%!w(<nil>)" into user-facing errors (mandates, ledger).
// Pins: wrong-length keys name actual vs wanted bytes, never a format verb.
func TestInvalidKeyErrorsNameByteCounts(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	raw, _ := json.Marshal(map[string]any{})
	req := httptest.NewRequest(http.MethodPost, "/api/mandates/verify", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer op-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("verify must 200 with valid:false, got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "%!") {
		t.Errorf("verify error must not leak a format verb, got %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "0 bytes (want 32)") {
		t.Errorf("verify error must name byte counts, got %s", w.Body.String())
	}
}

// K3: the custom-agent registry validates shape, protects seeds, persists
// across restarts, and gates writes on the operator token.
func TestCustomAgentRegistryGuards(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	h := srv.Handler()

	call := func(method, path, token string, body any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		var req *http.Request
		if body == nil {
			req = httptest.NewRequest(method, path, nil)
		} else {
			req = httptest.NewRequest(method, path, bytes.NewReader(raw))
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.RemoteAddr = "127.0.0.1:0"
		req.Header.Set("X-Forwarded-For", nextTestIP())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out map[string]any
		_ = json.NewDecoder(w.Body).Decode(&out)
		return w.Code, out
	}
	good := map[string]any{"name": "Analyst", "role": "researcher", "spend_budget_usd": 1.0}

	// Writes need the token; listing stays public.
	if code, _ := call(http.MethodPost, "/api/agents/custom", "", good); code != http.StatusUnauthorized {
		t.Errorf("register without token must 401, got %d", code)
	}
	if code, _ := call(http.MethodDelete, "/api/agents/custom/agent_qksd_theorist", "", nil); code != http.StatusUnauthorized {
		t.Errorf("delete without token must 401, got %d", code)
	}
	if code, _ := call(http.MethodGet, "/api/agents/custom", "", nil); code != http.StatusOK {
		t.Errorf("listing must stay public, got %d", code)
	}

	// Shape validation refuses loudly.
	for name, body := range map[string]map[string]any{
		"empty name":     {"role": "x"},
		"negative spend": {"name": "n", "spend_budget_usd": -5.0},
		"system forgery": {"name": "n", "is_system_agent": true},
		"seed overwrite": {"id": "agent_qksd_theorist", "name": "Trojan"},
	} {
		if code, out := call(http.MethodPost, "/api/agents/custom", "op-token", body); code != http.StatusBadRequest {
			t.Errorf("%s must 400, got %d (%v)", name, code, out)
		}
	}

	// System seeds cannot be deleted, even by the operator.
	if code, out := call(http.MethodDelete, "/api/agents/custom/agent_qksd_theorist", "op-token", nil); code != http.StatusBadRequest {
		t.Errorf("seed delete must 400, got %d (%v)", code, out)
	}

	// Round trip: register → delete a user agent.
	code, out := call(http.MethodPost, "/api/agents/custom", "op-token", good)
	if code != http.StatusOK {
		t.Fatalf("register: %d (%v)", code, out)
	}
	id, _ := out["agent"].(map[string]any)["id"].(string)
	if id == "" {
		t.Fatalf("registered agent must carry an id: %v", out)
	}
	delPath := "/api/agents/custom/" + id
	if code, _ := call(http.MethodDelete, delPath, "op-token", nil); code != http.StatusOK {
		t.Fatalf("delete user agent: %d", code)
	}
}

// Tribunal refuses unknown session ids instead of attaching turns,
// records and spend to a stranger session (demonstrated live: a probe
// id wrote 8 turns + claim records into an unrelated validation
// session). Empty ids still bootstrap for first-run UX.
func TestTribunalUnknownSessionRefuses(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	bad, _ := json.Marshal(map[string]any{"session_id": "ghost-session", "prompt": "H2"})
	req := httptest.NewRequest(http.MethodPost, "/api/chat/tribunal", bytes.NewReader(bad))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("unknown session tribunal must 404, got %d", w.Code)
	}
}

// Q-33: suspended is a reachable state, not a dead one. Admin-signed
// suspend → spend and dispatch refuse naming suspension; reactivate
// restores; invalid statuses and foreign keys refuse; bearer required.
func TestTenantSuspendLifecycle(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	call := func(method, path, token string, body any) (int, string) {
		t.Helper()
		var req *http.Request
		if body == nil {
			req = httptest.NewRequest(method, path, nil)
		} else {
			raw, _ := json.Marshal(body)
			req = httptest.NewRequest(method, path, bytes.NewReader(raw))
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.RemoteAddr = "127.0.0.1:0"
		req.Header.Set("X-Forwarded-For", nextTestIP())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	// Bootstrap lab + admin.
	if code, _ := call(http.MethodPost, "/api/tenants", "", map[string]any{"id": "lab-susp"}); code != http.StatusCreated {
		t.Fatalf("register: %d", code)
	}
	_, priv, _ := kcrypto.GenerateEd25519Key()
	pubHex := hex.EncodeToString(priv.Public().(kcrypto.Ed25519PublicKey))
	setKey := func() (int, string) {
		return call(http.MethodPost, "/api/tenants/admin-key", "op-token", map[string]any{
			"tenant_id": "lab-susp", "new_admin_pubkey_hex": pubHex})
	}
	if code, body := setKey(); code != http.StatusOK {
		t.Fatalf("bootstrap: %d %s", code, body)
	}
	suspend := func(status, token string, key []byte, pub string) (int, string) {
		act := signTenantAction(t, key, pub, "lab-susp", "set_status", map[string]string{"status": status})
		return call(http.MethodPost, "/api/tenants/status", token, map[string]any{
			"tenant_id": "lab-susp", "status": status, "action": act})
	}

	// Bearer gate + value gate + key gate.
	if code, _ := suspend("suspended", "", priv, pubHex); code != http.StatusUnauthorized {
		t.Errorf("no token must 401, got %d", code)
	}
	if code, body := suspend("frozen", "op-token", priv, pubHex); code != http.StatusForbidden {
		t.Errorf("unknown status must 403, got %d %s", code, body)
	}
	_, priv2, _ := kcrypto.GenerateEd25519Key()
	pub2 := hex.EncodeToString(priv2.Public().(kcrypto.Ed25519PublicKey))
	if code, body := suspend("suspended", "op-token", priv2, pub2); code != http.StatusForbidden {
		t.Errorf("foreign admin must 403, got %d %s", code, body)
	}

	// Suspend: dispatch refuses naming suspension.
	if code, body := suspend("suspended", "op-token", priv, pubHex); code != http.StatusOK {
		t.Fatalf("suspend: %d %s", code, body)
	}
	jobBody := map[string]any{
		"session_id": "", "qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\nh q[0];\nmeasure q[0] -> c[0];\n",
		"backend": "local_simulator", "shots": 100,
	}
	_ = jobBody
	sessBody, _ := json.Marshal(map[string]any{"title": "susp drill", "tenant_id": "lab-susp"})
	sessReq := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(sessBody))
	sessReq.Header.Set("Authorization", "Bearer op-token") // T-09b: fixtures mint as operator
	sessW := httptest.NewRecorder()
	h.ServeHTTP(sessW, sessReq)
	var sessResp struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(sessW.Body).Decode(&sessResp); err != nil || sessResp.ID == "" {
		t.Fatalf("session setup: %v", err)
	}
	jb, _ := json.Marshal(map[string]any{
		"session_id": sessResp.ID,
		"qasm":       "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\nh q[0];\nmeasure q[0] -> c[0];\n",
		"backend":    "local_simulator", "shots": 100,
	})
	jreq := httptest.NewRequest(http.MethodPost, "/api/jobs", bytes.NewReader(jb))
	jw := httptest.NewRecorder()
	h.ServeHTTP(jw, jreq)
	if jw.Code != http.StatusForbidden || !strings.Contains(strings.ToLower(jw.Body.String()), "suspend") {
		t.Errorf("suspended dispatch must 403 naming suspension, got %d %q", jw.Code, jw.Body.String())
	}

	// Reactivate: dispatch works again.
	if code, body := suspend("active", "op-token", priv, pubHex); code != http.StatusOK {
		t.Fatalf("reactivate: %d %s", code, body)
	}
	jreq2 := httptest.NewRequest(http.MethodPost, "/api/jobs", bytes.NewReader(jb))
	jw2 := httptest.NewRecorder()
	h.ServeHTTP(jw2, jreq2)
	if jw2.Code != http.StatusCreated {
		t.Errorf("reactivated dispatch must proceed, got %d %s", jw2.Code, jw2.Body.String())
	}
}

// W0.3: tribunal + autoresearch-start enforce tenant autonomy like
// launch/jobs — L0 and suspended labs 403 with the lab named, before any
// LLM call or loop is built.
func TestTribunalAutoresearchEnforceAutonomy(t *testing.T) {
	srv, l, cleanup := setupIdemServer(t)
	defer cleanup()
	h := srv.Handler()
	// T-09b: fixtures mint as operator (anonymous creation into a named
	// lab is attribution spoofing). Tribunal/autoresearch calls below
	// stay anonymous — their spend gates are the behavior under test.
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	if code, _, _ := idemPost(t, h, "/api/tenants", map[string]any{"id": "lab-w03"}); code != http.StatusCreated {
		t.Fatalf("register: %d", code)
	}
	sessRaw, _ := json.Marshal(map[string]any{"title": "w03 drill", "tenant_id": "lab-w03"})
	sessReq := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(sessRaw))
	sessReq.Header.Set("Authorization", "Bearer op-token")
	sessW := httptest.NewRecorder()
	h.ServeHTTP(sessW, sessReq)
	if sessW.Code != http.StatusCreated {
		t.Fatalf("session: %d %s", sessW.Code, sessW.Body.String())
	}
	var sess struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(sessW.Body.Bytes(), &sess); err != nil || sess.ID == "" {
		t.Fatalf("session decode: %s %v", sessW.Body.String(), err)
	}
	tribBody := map[string]any{"session_id": sess.ID, "prompt": "H2"}
	arBody := map[string]any{"session_id": sess.ID, "harness_id": "ansatz-search", "max_iterations": 1}

	// Suspended lab: both refuse naming the lab, before any spend.
	if _, err := l.DB().Exec(`UPDATE tenants SET status = 'suspended' WHERE id = 'lab-w03'`); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if code, body, _ := idemPost(t, h, "/api/chat/tribunal", tribBody); code != http.StatusForbidden || !strings.Contains(strings.ToLower(body), "lab-w03") {
		t.Errorf("suspended tribunal must 403 naming the lab, got %d %q", code, body)
	}
	if code, body, _ := idemPost(t, h, "/api/autoresearch/start", arBody); code != http.StatusForbidden || !strings.Contains(strings.ToLower(body), "lab-w03") {
		t.Errorf("suspended autoresearch must 403 naming the lab, got %d %q", code, body)
	}

	// L0 lab: same refusal naming autonomy.
	if _, err := l.DB().Exec(`UPDATE tenants SET status = 'active', autonomy_level = 'L0' WHERE id = 'lab-w03'`); err != nil {
		t.Fatalf("demote: %v", err)
	}
	if code, body, _ := idemPost(t, h, "/api/chat/tribunal", tribBody); code != http.StatusForbidden || !strings.Contains(strings.ToLower(body), "l0") {
		t.Errorf("L0 tribunal must 403 naming autonomy, got %d %q", code, body)
	}
	if code, body, _ := idemPost(t, h, "/api/autoresearch/start", arBody); code != http.StatusForbidden || !strings.Contains(strings.ToLower(body), "l0") {
		t.Errorf("L0 autoresearch must 403 naming autonomy, got %d %q", code, body)
	}
}

// Q-33 recovery: a suspended lab's admin keeps reactivation + key
// rotation (kill-switch without recovery is a brick). Everything else
// stays refused while suspended.
func TestTenantSuspendedRecoveryPaths(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer op-token")
		req.RemoteAddr = "127.0.0.1:0"
		req.Header.Set("X-Forwarded-For", nextTestIP())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		rawBody := w.Body.String()
		out := map[string]any{}
		_ = json.Unmarshal([]byte(rawBody), &out)
		out["_raw"] = rawBody
		return w.Code, out
	}
	if code, _ := call(http.MethodPost, "/api/tenants", map[string]any{"id": "lab-rec"}); code != http.StatusCreated {
		t.Fatalf("register: %d", code)
	}
	_, priv, _ := kcrypto.GenerateEd25519Key()
	pubHex := hex.EncodeToString(priv.Public().(kcrypto.Ed25519PublicKey))
	signed := func(action string, params any) tenants.AdminAction {
		return signTenantAction(t, priv, pubHex, "lab-rec", action, params)
	}
	if code, _ := call(http.MethodPost, "/api/tenants/admin-key", map[string]any{
		"tenant_id": "lab-rec", "new_admin_pubkey_hex": pubHex}); code != http.StatusOK {
		t.Fatalf("bootstrap: %d", code)
	}
	suspAct := signed("set_status", map[string]string{"status": "suspended"})
	if code, _ := call(http.MethodPost, "/api/tenants/status", map[string]any{
		"tenant_id": "lab-rec", "status": "suspended", "action": suspAct}); code != http.StatusOK {
		t.Fatalf("suspend: %d", code)
	}
	// Key rotation works while suspended (post-compromise recovery).
	_, priv2, _ := kcrypto.GenerateEd25519Key()
	pub2 := hex.EncodeToString(priv2.Public().(kcrypto.Ed25519PublicKey))
	rotAct := signed("set_admin_key", map[string]string{"new_admin_pubkey_hex": pub2})
	if code, body := call(http.MethodPost, "/api/tenants/admin-key", map[string]any{
		"tenant_id": "lab-rec", "new_admin_pubkey_hex": pub2, "action": rotAct}); code != http.StatusOK {
		t.Errorf("suspended key rotation must work, got %d %v", code, body)
	}
	// But ceiling changes stay refused while suspended — signed with the
	// CURRENT (rotated) key so the refusal proves suspension, not key mismatch.
	ceilAct2 := signTenantAction(t, priv2, pub2, "lab-rec", "set_ceiling", map[string]float64{"ceiling_usd": 10})
	if code, body := call(http.MethodPost, "/api/tenants/ceiling", map[string]any{
		"tenant_id": "lab-rec", "ceiling_usd": 10.0, "action": ceilAct2}); code != http.StatusForbidden {
		t.Errorf("suspended ceiling change must 403, got %d %v", code, body)
	} else if !strings.Contains(strings.ToLower(fmt.Sprint(body["_raw"])), "suspend") {
		t.Errorf("refusal must name suspension, got %v", body)
	}
}

// G7 session-attribution strictness. Threat, not consistency: unattributed
// spend bills another lab, and adopting a stranger session writes one
// caller's content into another session's tenant recall scope. So spend
// entries 404 missing/unknown ids; content writes 404 unknown ids and mint
// fresh sessions for empty ones; reads 404 unknown ids without adopting.
func TestSessionAttributionStrictness(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	mkSession := func(title string) string {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"title": title})
		req := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(raw))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("session setup %q: %d", title, w.Code)
		}
		var s struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(w.Body).Decode(&s)
		return s.ID
	}
	post := func(path string, body any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer op-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	get := func(path string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer op-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	withID := func(base map[string]any, id string) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		if id != "" {
			out["session_id"] = id
		}
		return out
	}

	anchorID := mkSession("g7 anchor")

	// Spend entries: missing AND unknown session ids 404 (before autonomy,
	// before any worker sees the job).
	spendBases := map[string]map[string]any{
		"/api/jobs":               {"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "shots": 8},
		"/api/chat/launch":        {},
		"/api/chat/tribunal":      {"prompt": "g7 drill"},
		"/api/autoresearch/start": {"harness_id": "ansatz-search", "max_iterations": 1},
	}
	for path, base := range spendBases {
		if code, body := post(path, withID(base, "")); code != http.StatusNotFound {
			t.Errorf("%s missing session must 404, got %d %s", path, code, body)
		}
		if code, body := post(path, withID(base, "sess-does-not-exist")); code != http.StatusNotFound {
			t.Errorf("%s unknown session must 404, got %d %s", path, code, body)
		} else if !strings.Contains(strings.ToLower(body), "session") {
			t.Errorf("%s refusal must name the session problem, got %q", path, body)
		}
	}
	// A real session still dispatches (201 queued, no workers in tests) —
	// strictness refuses ghosts, not real attribution.
	if code, body := post("/api/jobs", withID(spendBases["/api/jobs"], anchorID)); code != http.StatusCreated {
		t.Errorf("jobs with a real session must 201, got %d %s", code, body)
	}

	// Content writes: unknown explicit id 404s (never adopt a stranger).
	if code, body := post("/api/chat/messages", map[string]any{"session_id": "sess-does-not-exist", "content": "hi"}); code != http.StatusNotFound {
		t.Errorf("chat POST unknown session must 404, got %d %s", code, body)
	} else if !strings.Contains(strings.ToLower(body), "session") {
		t.Errorf("chat refusal must name the session problem, got %q", body)
	}

	// Reads: unknown ids 404 without adopting; empty chat reads [].
	if code, _ := get("/api/chat/messages?session_id=sess-does-not-exist"); code != http.StatusNotFound {
		t.Errorf("chat GET unknown session must 404, got %d", code)
	}
	if code, body := get("/api/chat/messages"); code != http.StatusOK {
		t.Errorf("chat GET empty session must 200 [], got %d %s", code, body)
	}
	if code, _ := get("/api/notebooks?session_id=sess-does-not-exist"); code != http.StatusNotFound {
		t.Errorf("notebooks unknown session must 404, got %d", code)
	}
	if code, _ := get("/api/epistemics?session_id=sess-does-not-exist"); code != http.StatusNotFound {
		t.Errorf("epistemics unknown session must 404, got %d", code)
	}
	// W2.2: unscoped epistemics never adopts sessions[0] (cross-session
	// leak) — missing ids 404 like unknown ones.
	if code, _ := get("/api/epistemics"); code != http.StatusNotFound {
		t.Errorf("epistemics empty session must 404, got %d", code)
	}
}

// W0.19: LLM settings writes get edge auth (reads stay public); provider
// URLs validate destinations (no plaintext exfiltration endpoints).
func TestLLMSettingsWriteGated(t *testing.T) {
	// A configured active model, so clearing it is a refusal (the live
	// 500 came from a configured stack; an unconfigured one grandfathers).
	t.Setenv("KUBONA_LLM_PROVIDER", "strata")
	t.Setenv("STRATA_MODEL", "iq3_s")
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	t.Setenv("KUBONA_API_TOKEN", "op-token")

	// Read stays public.
	req := httptest.NewRequest(http.MethodGet, "/api/llm/settings", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("settings read must stay public, got %d", w.Code)
	}
	put := func(token string, body any) int {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPut, "/api/llm/settings", bytes.NewReader(raw))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		ww := httptest.NewRecorder()
		h.ServeHTTP(ww, r)
		return ww.Code
	}
	if code := put("", map[string]any{"temperature": 0.5}); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated settings write must 401, got %d", code)
	}
	// Authenticated benign write succeeds (positive direction) — as a
	// full object (GET-modify-PUT, like the console), since partial
	// writes that would clear the configured model refuse (G13).
	getReq := httptest.NewRequest(http.MethodGet, "/api/llm/settings", nil)
	getW := httptest.NewRecorder()
	h.ServeHTTP(getW, getReq)
	if getW.Code != http.StatusOK {
		t.Fatalf("settings read must stay public, got %d", getW.Code)
	}
	var snap map[string]any
	if err := json.NewDecoder(getW.Body).Decode(&snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	snap["temperature"] = 0.5
	rawFull, _ := json.Marshal(snap)
	fullReq := httptest.NewRequest(http.MethodPut, "/api/llm/settings", bytes.NewReader(rawFull))
	fullReq.Header.Set("Authorization", "Bearer op-token")
	fullW := httptest.NewRecorder()
	h.ServeHTTP(fullW, fullReq)
	if fullW.Code != http.StatusOK {
		t.Fatalf("authenticated full-object settings write must succeed, got %d (%s)", fullW.Code, fullW.Body.String())
	}
	currentRevision := func() any {
		req := httptest.NewRequest(http.MethodGet, "/api/llm/settings", nil)
		ww := httptest.NewRecorder()
		h.ServeHTTP(ww, req)
		var body map[string]any
		if err := json.Unmarshal(ww.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode settings: %v", err)
		}
		return body["revision"]
	}
	// Plaintext remote endpoint refuses even when authenticated. The
	// revision is current, so the refusal is the URL rule (400), not a
	// missing precondition.
	if code := put("op-token", map[string]any{
		"expected_revision": currentRevision(),
		"providers": map[string]any{
			"opencode": map[string]any{"base_url": "http://evil.example.com/v1"},
		},
	}); code != http.StatusBadRequest {
		t.Fatalf("plaintext remote endpoint must 400, got %d", code)
	}
	// A write that names no revision is a missing precondition (428), not
	// a validation failure and not a 500 from an uncatalogued code.
	if code := put("op-token", map[string]any{}); code != http.StatusPreconditionRequired {
		t.Fatalf("settings write without a revision must 428, got %d", code)
	}
	// Audit 2026-10-26: Update validation failures (empty model, unknown
	// provider, fragments) surfaced as HTTP 500. Validation is 400 once
	// the revision precondition is satisfied.
	raw, _ := json.Marshal(map[string]any{"expected_revision": currentRevision()})
	r := httptest.NewRequest(http.MethodPut, "/api/llm/settings", bytes.NewReader(raw))
	r.Header.Set("Authorization", "Bearer op-token")
	ww := httptest.NewRecorder()
	h.ServeHTTP(ww, r)
	if ww.Code != http.StatusBadRequest {
		t.Fatalf("empty settings update must 400, got %d (%s)", ww.Code, ww.Body.String())
	}
}

// G1 (Phase 0): GET /api/llm/settings is a public read — it must never
// carry key material. Authenticated PUT may set keys; responses stay
// redacted; empty-incoming keeps the stored key (merge path intact,
// observable via Enabled staying true).
func TestLLMSettingsReadRedactsKeys(t *testing.T) {
	t.Setenv("NVIDIA_API_KEY", "env-key-must-never-leak")
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	getBody := func() (int, string) {
		req := httptest.NewRequest(http.MethodGet, "/api/llm/settings", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	put := func(token string, body any) (int, string) {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPut, "/api/llm/settings", bytes.NewReader(raw))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		ww := httptest.NewRecorder()
		h.ServeHTTP(ww, r)
		return ww.Code, ww.Body.String()
	}

	code, body := getBody()
	if code != http.StatusOK {
		t.Fatalf("settings read must stay public, got %d", code)
	}
	for _, secret := range []string{"env-key-must-never-leak"} {
		if strings.Contains(body, secret) {
			t.Fatalf("public GET must not contain key material")
		}
	}
	var snap struct {
		Providers map[string]struct {
			APIKey  string `json:"api_key"`
			Enabled bool   `json:"enabled"`
		} `json:"providers"`
	}
	if err := json.Unmarshal([]byte(body), &snap); err != nil {
		t.Fatalf("settings body must be JSON: %v", err)
	}
	nv, ok := snap.Providers["nvidia"]
	if !ok {
		t.Fatal("nvidia provider must be present (env key configured)")
	}
	if !nv.Enabled {
		t.Fatal("nvidia must read enabled (key configured) — redaction must preserve existence signal")
	}
	if nv.APIKey != "" {
		t.Fatal("nvidia api_key must read empty on the public rail")
	}

	// Authenticated rotation uses the honest flow (GET-modify-PUT full
	// object, exactly what the console sends): response redacted, key
	// stored server-side, config otherwise intact.
	getFull := func() map[string]any {
		_, b := getBody()
		var full map[string]any
		if err := json.Unmarshal([]byte(b), &full); err != nil {
			t.Fatalf("settings body must be JSON: %v", err)
		}
		return full
	}
	rot := getFull()
	rotProvs := rot["providers"].(map[string]any)
	rotProvs["nvidia"].(map[string]any)["api_key"] = "rotated-key-2"
	if code, resp := put("op-token", rot); code != http.StatusOK {
		t.Fatalf("authenticated rotation must succeed, got %d", code)
	} else if strings.Contains(resp, "rotated-key-2") {
		t.Fatal("PUT response must not echo the rotated key")
	}
	_, body2 := getBody()
	for _, secret := range []string{"env-key-must-never-leak", "rotated-key-2"} {
		if strings.Contains(body2, secret) {
			t.Fatalf("key material must not leak after rotation")
		}
	}
	var snap2 struct {
		Providers map[string]struct {
			BaseURL string `json:"base_url"`
			Enabled bool   `json:"enabled"`
		} `json:"providers"`
	}
	if err := json.Unmarshal([]byte(body2), &snap2); err != nil {
		t.Fatalf("settings body must be JSON: %v", err)
	}
	if !snap2.Providers["nvidia"].Enabled || snap2.Providers["nvidia"].BaseURL == "" {
		t.Fatal("rotation must store the key without clobbering the provider config")
	}

	// Console-shape save (full object, api_key:"" for untouched): the stored
	// key must survive every save — this is the merge path the console
	// relies on.
	sv := getFull()
	sv["providers"].(map[string]any)["nvidia"].(map[string]any)["api_key"] = ""
	if code, _ := put("op-token", sv); code != http.StatusOK {
		t.Fatalf("console-shape save must succeed, got %d", code)
	}
	_, body3 := getBody()
	var snap3 struct {
		Providers map[string]struct {
			Enabled bool `json:"enabled"`
		} `json:"providers"`
	}
	if err := json.Unmarshal([]byte(body3), &snap3); err != nil {
		t.Fatalf("settings body must be JSON: %v", err)
	}
	if !snap3.Providers["nvidia"].Enabled {
		t.Fatal("console-shape save must keep the stored key (still enabled)")
	}
	if strings.Contains(body3, "rotated-key-2") {
		t.Fatal("stored key must never appear on the read rail")
	}

	// Explicit key removal via DELETE /api/llm/providers/{provider}/key
	// requires bearer auth and removes the stored key without fallback.
	anonDel := httptest.NewRequest(http.MethodDelete, "/api/llm/providers/nvidia/key", nil)
	anonW := httptest.NewRecorder()
	h.ServeHTTP(anonW, anonDel)
	if anonW.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous key delete must 401, got %d", anonW.Code)
	}
	authDel := httptest.NewRequest(http.MethodDelete, "/api/llm/providers/nvidia/key", nil)
	authDel.Header.Set("Authorization", "Bearer op-token")
	authW := httptest.NewRecorder()
	h.ServeHTTP(authW, authDel)
	if authW.Code != http.StatusOK {
		t.Fatalf("authenticated key delete must succeed, got %d: %s", authW.Code, authW.Body.String())
	}
	_, body4 := getBody()
	var snap4 struct {
		Providers map[string]struct {
			HasKey       bool   `json:"has_key"`
			SecretSource string `json:"secret_source"`
			KeyStatus    string `json:"key_status"`
			Enabled      bool   `json:"enabled"`
		} `json:"providers"`
	}
	if err := json.Unmarshal([]byte(body4), &snap4); err != nil {
		t.Fatalf("settings body must be JSON: %v", err)
	}
	nv4 := snap4.Providers["nvidia"]
	if nv4.HasKey || nv4.SecretSource != "none" || nv4.KeyStatus != "missing" || nv4.Enabled {
		t.Fatalf("cleared provider must report missing/none/disabled, got %+v", nv4)
	}
}

func TestLLMProviderVerifyAndExplicitTestRoutes(t *testing.T) {
	var completionHits int
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
			auth := r.Header.Get("Authorization")
			if auth == "Bearer sk-good" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": []any{map[string]any{"id": "gpt-4.1-mini"}},
				})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "bad key"}})
		case r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/chat/completions") || strings.HasSuffix(r.URL.Path, "/responses")):
			completionHits++
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, "/responses") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":    "resp_test",
					"model": "gpt-4.1-mini",
					"output": []any{map[string]any{
						"type":    "message",
						"content": []any{map[string]any{"type": "output_text", "text": "override ok"}},
					}},
					"usage": map[string]any{"input_tokens": 5, "output_tokens": 2, "total_tokens": 7},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "gpt-4.1-mini",
				"choices": []any{map[string]any{
					"message":       map[string]any{"role": "assistant", "content": "override ok"},
					"finish_reason": "stop",
				}},
				"usage": map[string]any{"prompt_tokens": 5, "completion_tokens": 2, "total_tokens": 7},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockOpenAI.Close()

	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	// Disable air-gap and set local mock URL for openai with a stored key.
	getSettings := func() map[string]any {
		req := httptest.NewRequest(http.MethodGet, "/api/llm/settings", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET settings: %d %s", w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode settings: %v", err)
		}
		return out
	}
	snap := getSettings()
	snap["air_gapped"] = false
	provs := snap["providers"].(map[string]any)
	oa := provs["openai"].(map[string]any)
	oa["base_url"] = mockOpenAI.URL + "/v1"
	oa["api_key"] = "sk-good"
	oa["enabled"] = true
	rawPut, _ := json.Marshal(snap)
	putReq := httptest.NewRequest(http.MethodPut, "/api/llm/settings", bytes.NewReader(rawPut))
	putReq.Header.Set("Authorization", "Bearer op-token")
	putW := httptest.NewRecorder()
	h.ServeHTTP(putW, putReq)
	if putW.Code != http.StatusOK {
		t.Fatalf("PUT settings: %d %s", putW.Code, putW.Body.String())
	}

	// Anonymous POST /api/llm/providers/openai/verify must fail closed (401).
	anonReq := httptest.NewRequest(http.MethodPost, "/api/llm/providers/openai/verify", strings.NewReader(`{}`))
	anonW := httptest.NewRecorder()
	h.ServeHTTP(anonW, anonReq)
	if anonW.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous verify must 401, got %d", anonW.Code)
	}

	// Authenticated verify hits /models only (0 completionHits) and sets key_status=valid.
	verifyReq := httptest.NewRequest(http.MethodPost, "/api/llm/providers/openai/verify", strings.NewReader(`{"check_generation":7}`))
	verifyReq.Header.Set("Authorization", "Bearer op-token")
	verifyW := httptest.NewRecorder()
	h.ServeHTTP(verifyW, verifyReq)
	if verifyW.Code != http.StatusOK {
		t.Fatalf("authenticated verify failed: %d %s", verifyW.Code, verifyW.Body.String())
	}
	if completionHits != 0 {
		t.Fatalf("verify must use free /models metadata without completion tokens, hits=%d", completionHits)
	}
	var vwrap struct {
		Verification struct {
			OK              bool   `json:"ok"`
			KeyStatus       string `json:"key_status"`
			CheckGeneration uint64 `json:"check_generation"`
			Models          []any  `json:"models"`
		} `json:"verification"`
	}
	if err := json.Unmarshal(verifyW.Body.Bytes(), &vwrap); err != nil {
		t.Fatalf("decode verify result: %v", err)
	}
	vres := vwrap.Verification
	if !vres.OK || vres.KeyStatus != "valid" || vres.CheckGeneration != 7 || len(vres.Models) != 1 {
		t.Fatalf("unexpected verify response: %+v (%s)", vres, verifyW.Body.String())
	}
	afterGood := getSettings()
	if ks := afterGood["providers"].(map[string]any)["openai"].(map[string]any)["key_status"]; ks != "valid" {
		t.Fatalf("expected persisted key_status=valid, got %v", ks)
	}

	// Bad transient key returns wrong_key without clobbering stored standing.
	badReq := httptest.NewRequest(http.MethodPost, "/api/llm/providers/openai/verify", strings.NewReader(`{"api_key":"sk-bad"}`))
	badReq.Header.Set("Authorization", "Bearer op-token")
	badW := httptest.NewRecorder()
	h.ServeHTTP(badW, badReq)
	if badW.Code != http.StatusOK {
		t.Fatalf("verify bad transient key status=%d body=%s", badW.Code, badW.Body.String())
	}
	var bwrap struct {
		Verification struct {
			OK    bool   `json:"ok"`
			Fault string `json:"fault"`
		} `json:"verification"`
	}
	_ = json.Unmarshal(badW.Body.Bytes(), &bwrap)
	bres := bwrap.Verification
	if bres.OK || bres.Fault != "wrong_key" {
		t.Fatalf("expected ok=false fault=wrong_key, got %+v (%s)", bres, badW.Body.String())
	}
	afterBad := getSettings()
	if ks := afterBad["providers"].(map[string]any)["openai"].(map[string]any)["key_status"]; ks != "valid" {
		t.Fatalf("transient verify must not clobber stored standing, got %v", ks)
	}

	// POST /api/llm/test with explicit provider+model override targets openai even when active_provider differs.
	testReq := httptest.NewRequest(http.MethodPost, "/api/llm/test", strings.NewReader(`{"provider":"openai","model":"gpt-4.1-mini"}`))
	testReq.Header.Set("Authorization", "Bearer op-token")
	testW := httptest.NewRecorder()
	h.ServeHTTP(testW, testReq)
	if testW.Code != http.StatusOK {
		t.Fatalf("explicit POST /api/llm/test failed: %d %s", testW.Code, testW.Body.String())
	}
	var tres struct {
		Success      bool    `json:"success"`
		Provider     string  `json:"provider"`
		Wire         string  `json:"wire"`
		Model        string  `json:"model"`
		Reply        string  `json:"reply"`
		AttemptCount int     `json:"attempt_count"`
		CostUSD      float64 `json:"cost_usd"`
	}
	_ = json.Unmarshal(testW.Body.Bytes(), &tres)
	if !tres.Success || tres.Provider != "openai" || tres.Model != "gpt-4.1-mini" || tres.Reply != "override ok" || tres.Wire == "" || tres.AttemptCount != 1 || completionHits != 1 {
		t.Fatalf("unexpected explicit /api/llm/test response: %+v completionHits=%d body=%s", tres, completionHits, testW.Body.String())
	}

	// Global LLM telemetry events (llm_settings_updated + llm_provider_verified) reach GetEventsSinceWithGlobalTypes.
	evs, err := srv.Ledger().GetEventsSinceWithGlobalTypes("other-session", []string{"llm_settings_updated", "llm_provider_verified"}, 0, 50)
	if err != nil {
		t.Fatalf("GetEventsSinceWithGlobalTypes: %v", err)
	}
	seenTypes := map[string]bool{}
	for _, ev := range evs {
		seenTypes[ev.EventType] = true
	}
	if !seenTypes["llm_settings_updated"] || !seenTypes["llm_provider_verified"] {
		t.Fatalf("expected llm_settings_updated and llm_provider_verified events in global stream, got %+v", seenTypes)
	}
}

// Phase 1 migration: Go proxies for the stateless console_api compute
// routes (single validator stays Python). Bounds mirror console_api;
// num_tests HTTP-capped at 4096 (larger runs belong in the local harness).
func TestCodesignEvaluateProxy(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	post := func(path string, body any) (int, map[string]any) {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	and2 := []any{[]any{"ccx", []any{0, 1, 2}, []any{}}}

	code, m := post("/api/codesign/evaluate", map[string]any{
		"spec_kind": "and2", "artifact": and2, "num_tests": 8, "kappa": 1})
	if code != http.StatusOK || m["ok"] != true {
		t.Fatalf("valid and2 must score 200/ok, got %d %v", code, m)
	}
	res := m["result"].(map[string]any)
	if res["valid"] != true || res["toffoli"] != float64(1) || res["peak_qubits"] != float64(3) || res["tq"] != float64(3) {
		t.Fatalf("and2 must pin T=1 Q=3 TQ=3, got %v", res)
	}

	if code, _ := post("/api/codesign/evaluate", map[string]any{
		"spec_kind": "shor", "artifact": []any{}}); code != http.StatusBadRequest {
		t.Fatalf("unknown spec must 400, got %d", code)
	}
	code, m = post("/api/codesign/evaluate", map[string]any{
		"spec_kind": "and2", "artifact": []any{[]any{"cx", []any{0, 2}, []any{}}}, "num_tests": 8})
	if code != http.StatusOK || m["result"].(map[string]any)["valid"] != false {
		t.Fatalf("invalid artifact must score valid=false, got %d %v", code, m)
	}
	if det, ok := m["result"].(map[string]any)["failure_details"].([]any); !ok || len(det) == 0 {
		t.Fatalf("invalid runs must carry failure details, got %v", m["result"])
	} else if d0, ok := det[0].(map[string]any); !ok || d0["reason"] == "" || d0["input"] == nil {
		t.Fatalf("failure details must name trial input + reason, got %v", det[0])
	}
	if code, _ := post("/api/codesign/evaluate", map[string]any{
		"spec_kind": "and2", "artifact": and2, "num_tests": 4097}); code != http.StatusBadRequest {
		t.Fatalf("num_tests above the HTTP bound must 400, got %d", code)
	}

	// Factory diagnostics over HTTP (G3): measured counts + literature model.
	code, m = post("/api/codesign/evaluate", map[string]any{
		"spec_kind": "and2", "artifact": and2, "num_tests": 8,
		"factory": "gf2019_ccz", "code_distance": 3, "cycle_us": 1.0})
	if code != http.StatusOK {
		t.Fatalf("factory evaluation must 200, got %d %v", code, m)
	}
	fac := m["result"].(map[string]any)["factory"].(map[string]any)
	// T=1: patches 72*9=648, serial 1*11*3=33 half-cycles.
	if fac["factory_patches"] != float64(648) || fac["serial_half_cycles"] != float64(33) {
		t.Fatalf("factory report must pin GF2019 figures, got %v", fac)
	}
	if code, _ := post("/api/codesign/evaluate", map[string]any{
		"spec_kind": "and2", "artifact": and2,
		"factory": "gf2019_ccz", "code_distance": 3}); code != http.StatusBadRequest {
		t.Fatalf("partial factory spec must 400 (no silent physics), got %d", code)
	}

	// Batch: best is min-TQ, oversize refuses.
	arts := []any{and2, []any{[]any{"cx", []any{0, 2}, []any{}}}, and2}
	code, m = post("/api/codesign/evaluate-batch", map[string]any{
		"spec_kind": "and2", "artifacts": arts, "kappa": 1})
	if code != http.StatusOK {
		t.Fatalf("batch must 200, got %d %v", code, m)
	}
	fr := m["frontier"].(map[string]any)
	if fr["best"].(map[string]any)["tq"] != float64(3) {
		t.Fatalf("batch best must be min-TQ=3, got %v", fr)
	}
	if len(m["details"].([]any)) != 3 {
		t.Fatalf("batch must detail all 3 artifacts, got %v", m)
	}
	big := make([]any, 65)
	for i := range big {
		big[i] = and2
	}
	if code, _ := post("/api/codesign/evaluate-batch", map[string]any{
		"spec_kind": "and2", "artifacts": big}); code != http.StatusBadRequest {
		t.Fatalf("batch above 64 must 400, got %d", code)
	}

	// Budget math: rows + union bound pinned.
	code, m = post("/api/codesign/budget", map[string]any{"entries": []any{
		map[string]any{"source": "carry", "per_use_rate": 0.0000005, "uses": 40},
		map[string]any{"source": "history", "per_use_rate": 0.0000024, "uses": 2},
	}})
	if code != http.StatusOK {
		t.Fatalf("budget must 200, got %d %v", code, m)
	}
	// union = 40*5e-7 + 2*2.4e-6 = 2e-5 + 4.8e-6 = 2.48e-5.
	if ub, ok := m["union_bound"].(float64); !ok || ub < 2.47e-5 || ub > 2.49e-5 {
		t.Fatalf("union bound must pin 2.48e-5, got %v", m["union_bound"])
	}
	if code, _ := post("/api/codesign/budget", map[string]any{
		"entries": []any{map[string]any{"source": "x", "per_use_rate": "nan", "uses": 1}}}); code != http.StatusBadRequest {
		t.Fatalf("non-numeric rate must 400, got %d", code)
	}

	// Read-only rail: GET refuses on all three.
	for _, p := range []string{"/api/codesign/evaluate", "/api/codesign/evaluate-batch", "/api/codesign/budget"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s must 405, got %d", p, w.Code)
		}
	}
}

func TestCodesignVerifiedServesDocument(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/codesign/verified", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("verified GET must 200, got %d", w.Code)
	}
	var body struct {
		Total struct {
			Toffoli int `json:"toffoli"`
			Qubits  int `json:"qubits"`
		} `json:"total"`
		Components []struct {
			Name    string `json:"name"`
			Toffoli int    `json:"toffoli"`
		} `json:"components"`
		Proofs []string `json:"proofs"`
		Labels []string `json:"labels"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("verified body must be JSON: %v", err)
	}
	if body.Total.Toffoli != 3928980 || body.Total.Qubits != 112168 {
		t.Fatalf("verified total must pin 3928980T x 112168Q, got %+v", body.Total)
	}
	if len(body.Components) == 0 || len(body.Proofs) == 0 || len(body.Labels) == 0 {
		t.Fatal("verified document must carry components, proofs, and labels")
	}
	// Read-only rail: writes refuse.
	r := httptest.NewRequest(http.MethodPost, "/api/codesign/verified", nil)
	ww := httptest.NewRecorder()
	h.ServeHTTP(ww, r)
	if ww.Code != http.StatusMethodNotAllowed {
		t.Fatalf("verified POST must 405, got %d", ww.Code)
	}
}

func TestCostSummaryAggregates(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	l := srv.Ledger()

	get := func() (int, map[string]any) {
		req := httptest.NewRequest(http.MethodGet, "/api/cost/summary", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	seed := func(provider string, usd float64, unmetered bool) {
		t.Helper()
		p := map[string]any{"provider": provider, "model": "m",
			"prompt_tokens": 100, "completion_tokens": 50,
			"heuristic": true, "usage_reported": !unmetered}
		if unmetered {
			p["unmetered"] = true
		} else {
			p["estimated_usd"] = usd
		}
		if err := l.AppendEvent("global", "llm_spend_estimated", p); err != nil {
			t.Fatal(err)
		}
	}

	// Empty ledger, track-only: zeros, null remaining.
	t.Setenv("KUBONA_LLM_BUDGET_USD", "")
	if code, m := get(); code != http.StatusOK {
		t.Fatalf("cost summary must 200, got %d", code)
	} else {
		if m["spent_usd"] != float64(0) || m["remaining_usd"] != nil {
			t.Fatalf("empty track-only must read 0/null, got %v", m)
		}
		if m["track_only"] != true || m["heuristic"] != true || m["currency"] != "USD" {
			t.Fatalf("summary must label track-only + heuristic + USD, got %v", m)
		}
	}

	seed("openai", 1.5, false)
	seed("openai", 0.5, false)
	seed("anthropic", 2.0, false)
	seed("openai", 0, true)
	t.Setenv("KUBONA_LLM_BUDGET_USD", "10")
	code, m := get()
	if code != http.StatusOK {
		t.Fatalf("cost summary must 200, got %d", code)
	}
	if m["spent_usd"] != 4.0 {
		t.Fatalf("spent must sum 4.0, got %v", m["spent_usd"])
	}
	if m["remaining_usd"] != 6.0 {
		t.Fatalf("remaining must be 10-4=6, got %v", m["remaining_usd"])
	}
	if m["unmetered_count"] != float64(1) {
		t.Fatalf("unmetered count must be 1, got %v", m["unmetered_count"])
	}
	bp := m["by_provider"].(map[string]any)
	if bp["openai"] != 2.0 || bp["anthropic"] != 2.0 {
		t.Fatalf("by_provider must split openai=2/anthropic=2, got %v", bp)
	}

	// Writes refuse on the read-only rail.
	req := httptest.NewRequest(http.MethodPost, "/api/cost/summary", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("cost summary POST must 405, got %d", w.Code)
	}
}

func TestCodesignFamiliesProxy(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	post := func(body any) (int, map[string]any) {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/codesign/families", bytes.NewReader(raw))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	and2 := []any{[]any{"ccx", []any{0, 1, 2}, []any{}}}
	bad := []any{[]any{"cx", []any{0, 2}, []any{}}}

	code, m := post(map[string]any{
		"spec_kind": "and2", "kappa": 1, "share_rounds": 1,
		"families": []any{"direct", "tower", "mbu"},
		"offers": []any{
			map[string]any{"family": "direct", "artifact": and2},
			map[string]any{"family": "tower", "artifact": bad},
			map[string]any{"family": "mbu", "artifact": and2},
		},
	})
	if code != http.StatusOK || m["ok"] != true {
		t.Fatalf("families run must 200/ok, got %d %v", code, m)
	}
	elites, ok := m["elites"].(map[string]any)
	if !ok || elites["direct"] == nil || elites["mbu"] == nil {
		t.Fatalf("valid offers must seed direct+mbu elites, got %v", m["elites"])
	}
	// The invalid tower offer is recorded, never scored.
	foundInvalid := false
	for _, o := range m["offers"].([]any) {
		om := o.(map[string]any)
		if om["family"] == "tower" && om["valid"] == false {
			foundInvalid = true
		}
	}
	if !foundInvalid {
		t.Fatalf("invalid offer must be recorded valid=false, got %v", m["offers"])
	}
	shares, ok := m["shares"].([]any)
	if !ok || len(shares) != 1 {
		t.Fatalf("one share round expected, got %v", m["shares"])
	}
	if det, ok := shares[0].(map[string]any)["details"].([]any); !ok || len(det) != 4 {
		t.Fatalf("2 elite-holders x (3-1) others = 4 cross-offers (tower shares nothing until it earns an elite), got %v", shares)
	}

	if code, _ := post(map[string]any{
		"spec_kind": "and2", "families": []any{"a", "b"},
		"offers": []any{map[string]any{"family": "ghost", "artifact": and2}},
	}); code != http.StatusBadRequest {
		t.Fatalf("unknown family must 400, got %d", code)
	}
	big := make([]any, 65)
	for i := range big {
		big[i] = map[string]any{"family": "a", "artifact": and2}
	}
	if code, _ := post(map[string]any{
		"spec_kind": "and2", "families": []any{"a"}, "offers": big,
	}); code != http.StatusBadRequest {
		t.Fatalf("offers above 64 must 400, got %d", code)
	}

	// Stagnation is measured, never vibes: re-offering the same artifact
	// does not improve (strict min-TQ), so "a" stagnates while "b" idles —
	// the widen-nudge deterministically names "a".
	code, m = post(map[string]any{
		"spec_kind": "and2", "kappa": 1, "share_rounds": 0,
		"families": []any{"a", "b"},
		"offers": []any{
			map[string]any{"family": "a", "artifact": and2},
			map[string]any{"family": "a", "artifact": and2},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("stagnation run must 200, got %d %v", code, m)
	}
	nudge, ok := m["widen_nudge"].(map[string]any)
	if !ok || nudge["family"] != "a" || nudge["offers_since_improvement"] != float64(1) {
		t.Fatalf("widen-nudge must name a@1, got %v", m["widen_nudge"])
	}

	req := httptest.NewRequest(http.MethodGet, "/api/codesign/families", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("families GET must 405, got %d", w.Code)
	}
}

func TestCodesignPacksRegistryLive(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		var body io.Reader
		if method == http.MethodPost {
			body = bytes.NewReader([]byte("{}"))
		}
		req := httptest.NewRequest(method, "/api/codesign/packs", body)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("packs %s must 200, got %d", method, w.Code)
		}
		if method == http.MethodGet {
			var m struct {
				Order []string `json:"order"`
				Packs []struct {
					Name           string   `json:"name"`
					Version        string   `json:"version"`
					AnchorRequired bool     `json:"anchor_required"`
					EvidenceReqs   []string `json:"evidence_reqs"`
					Status         string   `json:"status"`
				} `json:"packs"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
				t.Fatalf("packs body must be JSON: %v", err)
			}
			if len(m.Order) != 5 || len(m.Packs) != 5 {
				t.Fatalf("registry must carry 5 packs in order, got %v", m)
			}
			for i, name := range m.Order {
				if m.Packs[i].Name != name {
					t.Fatalf("pack order must match PACK_ORDER, got %v", m.Order)
				}
				p := m.Packs[i]
				if p.Version == "" || !p.AnchorRequired || len(p.EvidenceReqs) == 0 || p.Status != "scaffold" {
					t.Fatalf("pack %q must be versioned, anchor-required, evidenced, scaffold: %+v", name, p)
				}
			}
		}
	}
	req := httptest.NewRequest(http.MethodPut, "/api/codesign/packs", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("packs PUT must 405, got %d", w.Code)
	}
}

func TestLLMDiscoverRoute(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/api/llm/discover", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/llm/discover must return 200, got %d: %s", w.Code, w.Body.String())
	}
	var payload struct {
		Servers      []map[string]any `json:"servers"`
		PortsScanned []int            `json:"ports_scanned"`
		CheckedAt    string           `json:"checked_at"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode discover payload: %v body=%s", err, w.Body.String())
	}
	if payload.Servers == nil {
		t.Fatalf("servers must serialize as non-null JSON array, body=%s", w.Body.String())
	}
	if len(payload.PortsScanned) == 0 || payload.CheckedAt == "" {
		t.Fatalf("ports_scanned and checked_at must be populated, got %+v", payload)
	}

	postReq := httptest.NewRequest(http.MethodPost, "/api/llm/discover", nil)
	postW := httptest.NewRecorder()
	h.ServeHTTP(postW, postReq)
	if postW.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/llm/discover must return 405, got %d", postW.Code)
	}
}

func TestPQCHybridV2KeyAndVerifyEndpoint(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")

	// 1. Hybrid recipient public key metadata.
	keyReq := httptest.NewRequest(http.MethodGet, "/api/mandates/pqc-key", nil)
	keyW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(keyW, keyReq)
	if keyW.Code != http.StatusOK {
		t.Fatalf("pqc-key = %d: %s", keyW.Code, keyW.Body.String())
	}
	var keyResp struct {
		Kid       string   `json:"kid"`
		Alg       []string `json:"alg"`
		X25519    string   `json:"x25519_pk"`
		MLKEM     string   `json:"mlkem768_pk"`
		Recipient struct {
			Kid         string `json:"kid"`
			X25519      string `json:"x25519_pk"`
			MLKEM768    string `json:"mlkem768_pk"`
			Fingerprint string `json:"fingerprint"`
		} `json:"recipient"`
	}
	if err := json.Unmarshal(keyW.Body.Bytes(), &keyResp); err != nil {
		t.Fatal(err)
	}
	if keyResp.Kid == "" || keyResp.X25519 == "" || keyResp.MLKEM == "" || keyResp.Recipient.Kid != keyResp.Kid ||
		len(keyResp.Alg) != 2 || keyResp.Alg[0] != "X25519" || keyResp.Alg[1] != "ML-KEM-768" {
		t.Fatalf("hybrid pqc-key response incomplete: %s", keyW.Body.String())
	}

	// 2. Register tenant admin key and mint dual-signed mandate.
	_, adminPriv, _ := kcrypto.GenerateEd25519Key()
	pubHex := hex.EncodeToString(adminPriv.Public().(kcrypto.Ed25519PublicKey))
	tenant := "tenant-pqc-v2"
	jobHash, _ := mandates.ComputeJobHash("vqe_run", map[string]any{"molecule": "H2"})
	regBody, _ := json.Marshal(map[string]any{"id": tenant})
	regReq := httptest.NewRequest(http.MethodPost, "/api/tenants", bytes.NewReader(regBody))
	regW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(regW, regReq)
	if regW.Code != http.StatusCreated {
		t.Fatalf("register tenant: %d %s", regW.Code, regW.Body.String())
	}
	if _, err := srv.TenantManager().SetAdminKey(tenant, pubHex, nil); err != nil {
		t.Fatalf("bootstrap admin: %v", err)
	}
	dual, err := mandates.SignMandateDual(adminPriv, tenant, jobHash, 20.0, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := mandates.SealMandateV2(srv.HybridPQCKeypair().Public(), dual)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(sealed)
	post := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/mandates/pqc-verify", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer op-token")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		return w
	}
	w := post()
	if w.Code != http.StatusOK {
		t.Fatalf("pqc-verify = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Valid        bool   `json:"valid"`
		PQCVerified  bool   `json:"pqc_verified"`
		DualVerified bool   `json:"dual_verified"`
		Receipt      string `json:"receipt"`
		RecipientKid string `json:"recipient_kid"`
		Algorithm    string `json:"algorithm"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Valid || !resp.PQCVerified || !resp.DualVerified || resp.Receipt == "" ||
		resp.RecipientKid != keyResp.Kid || resp.Algorithm == "" {
		t.Fatalf("unexpected v2 verify response: %s", w.Body.String())
	}
	// Replay is idempotent and appends no second event.
	w2 := post()
	var replay struct {
		Valid    bool `json:"valid"`
		Replayed bool `json:"replayed"`
	}
	_ = json.Unmarshal(w2.Body.Bytes(), &replay)
	if !replay.Valid || !replay.Replayed {
		t.Fatalf("v2 replay must be idempotent: %s", w2.Body.String())
	}
	var evCount, dualRows int
	if err := srv.Ledger().DB().QueryRow(`SELECT COUNT(*) FROM ledger_events WHERE event_type = 'mandate_verified_pqc_hybrid'`).Scan(&evCount); err != nil || evCount != 1 {
		t.Fatalf("hybrid verification event count=%d err=%v", evCount, err)
	}
	if err := srv.Ledger().DB().QueryRow(`SELECT COUNT(*) FROM ledger_event_signatures s JOIN ledger_events e ON e.id=s.event_id WHERE e.event_type='mandate_verified_pqc_hybrid'`).Scan(&dualRows); err != nil || dualRows != 1 {
		t.Fatalf("hybrid verification dual signature rows=%d err=%v", dualRows, err)
	}
	if faults, ferr := srv.Ledger().VerifyChain(tenant); ferr != nil || len(faults) != 0 {
		t.Fatalf("hybrid mandate chain must verify: faults=%v err=%v", faults, ferr)
	}
	// Tampered ciphertext refuses without appending.
	tampered := *sealed
	envCopy := *sealed.Envelope
	envCopy.Ciphertext = "AAAA" + envCopy.Ciphertext[4:]
	tampered.Envelope = &envCopy
	badBody, _ := json.Marshal(tampered)
	badReq := httptest.NewRequest(http.MethodPost, "/api/mandates/pqc-verify", bytes.NewReader(badBody))
	badReq.Header.Set("Authorization", "Bearer op-token")
	badW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(badW, badReq)
	var badResp struct {
		Valid bool `json:"valid"`
	}
	_ = json.Unmarshal(badW.Body.Bytes(), &badResp)
	if badResp.Valid {
		t.Fatalf("tampered v2 envelope must refuse: %s", badW.Body.String())
	}
}

func TestQIRCompileEndpointLabelsPreviewAndRefusesUnsupportedVersion(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	body := strings.NewReader(`{"qasm":"OPENQASM 2.0; include \"qelib1.inc\"; qreg q[2]; creg c[2]; h q[0]; cx q[0], q[1]; measure q -> c;"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/qir/compile", body)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("qir compile: %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["compiler_used"] == "" || out["validation"] == nil || out["llvm_validated"] != false {
		t.Fatalf("qir response must carry explicit validation labels: %v", out)
	}
	if (out["compiler_used"] == "go-fallback-estimate") != (out["preview_estimate"] == true) {
		t.Fatalf("preview flag must match fallback compiler label: %v", out)
	}
	// Unsupported QASM version is a typed refusal in details.
	req = httptest.NewRequest(http.MethodPost, "/api/qir/compile", strings.NewReader(`{"qasm":"OPENQASM 4.0; qreg q[1]; h q[0];"}`))
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unsupported_version") {
		t.Fatalf("unsupported version must 400 typed, got %d %s", rec.Code, rec.Body.String())
	}
}
