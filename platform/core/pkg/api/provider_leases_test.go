package api_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/api"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/mandates"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
	pb "github.com/mainza-ai/kubona/core/proto"
	"google.golang.org/grpc"
)

type leaseCapturingBridge struct {
	pb.QuantumBridgeServiceClient
	mu         sync.Mutex
	lastSubmit *pb.QuantumSubmitRequest
	lastStatus *pb.QuantumJobStatusRequest
	lastCancel *pb.QuantumCancelRequest
	submitResp *pb.QuantumSubmitResponse
	statusResp *pb.QuantumJobStatusResponse
}

func (f *leaseCapturingBridge) QuantumSubmit(_ context.Context, in *pb.QuantumSubmitRequest, _ ...grpc.CallOption) (*pb.QuantumSubmitResponse, error) {
	f.mu.Lock()
	f.lastSubmit = in
	f.mu.Unlock()
	return f.submitResp, nil
}

func (f *leaseCapturingBridge) QuantumJobStatus(_ context.Context, in *pb.QuantumJobStatusRequest, _ ...grpc.CallOption) (*pb.QuantumJobStatusResponse, error) {
	f.mu.Lock()
	f.lastStatus = in
	f.mu.Unlock()
	if f.statusResp != nil {
		return f.statusResp, nil
	}
	return &pb.QuantumJobStatusResponse{Ok: true, JobId: in.JobId, Status: "completed"}, nil
}

func (f *leaseCapturingBridge) QuantumCancel(_ context.Context, in *pb.QuantumCancelRequest, _ ...grpc.CallOption) (*pb.QuantumCancelResponse, error) {
	f.mu.Lock()
	f.lastCancel = in
	f.mu.Unlock()
	return &pb.QuantumCancelResponse{Ok: true, JobId: in.JobId, ProviderRecallAttempted: true}, nil
}

func mockOpenBaoLeaseServer(t *testing.T) (*httptest.Server, map[string]string, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	store := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/v1/secret/data/kubona/leases/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		rawID := strings.TrimPrefix(r.URL.Path, prefix)
		id, err := url.PathUnescape(rawID)
		if err != nil {
			http.Error(w, "bad id", http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPost, http.MethodPut:
			var body struct {
				Data map[string]string `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Data["secret"] == "" {
				http.Error(w, "missing secret", http.StatusBadRequest)
				return
			}
			store[id] = body.Data["secret"]
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"data":{}}`)
		case http.MethodGet:
			secret, ok := store[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": map[string]any{"secret": secret}}})
		case http.MethodDelete:
			delete(store, id)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "method", http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, store, &mu
}

func TestQuantumDispatchIssuesAndCleansProviderLeases(t *testing.T) {
	bao, store, mu := mockOpenBaoLeaseServer(t)
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_API_TOKEN", "test-token")
	t.Setenv("KUBONA_LEASE_HMAC_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("KUBONA_OPENBAO_ADDR", bao.URL)
	t.Setenv("KUBONA_OPENBAO_TOKEN", "bao-test-token")
	t.Setenv("KUBONA_OPENBAO_SECRET_PREFIX", "secret/data/kubona/leases")
	t.Setenv("KUBONA_IBM_QISKIT_TOKEN", "super-secret-ibm-token")
	t.Setenv("KUBONA_PROVIDER_LEASE_TTL_SECONDS", "60")

	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "provider-leases.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fb := &leaseCapturingBridge{}
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, fb, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	srv := api.NewServer(l, sm, jr, sup, wd)
	optOutAirGap(t, srv)
	h := srv.Handler()

	if code, _, _ := idemPost(t, h, "/api/tenants", map[string]any{"id": "lab-lease", "display_name": "Lease Lab"}); code != http.StatusCreated {
		t.Fatalf("create tenant: %d", code)
	}
	adminPub, adminPriv, _ := kcrypto.GenerateEd25519Key()
	adminHex := hex.EncodeToString(adminPub)
	if _, err := srv.TenantManager().SetAdminKey("lab-lease", adminHex, nil); err != nil {
		t.Fatal(err)
	}
	sess, err := sm.CreateSession("lease-exp", 50.0, "lab-lease")
	if err != nil {
		t.Fatal(err)
	}
	qasm := "OPENQASM 2.0;\nqreg q[1];\nh q[0];"
	mandate, err := mandates.SignMandate(adminPriv, "lab-lease",
		mandates.CanonicalJobBinding("circuit_run", sess.ID, qasm), 1.0,
		time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	mandateJSON, _ := json.Marshal(mandate)
	fb.submitResp = &pb.QuantumSubmitResponse{
		Ok: true, JobId: "qjob-lease-1", Queued: true, SessionId: sess.ID,
		EstimateJson: `{"estimated_usd":0,"provider":"ibm-qiskit"}`, FidelityJson: `{"admitted":true}`,
	}
	postJob := func() (int, map[string]any) {
		raw, _ := json.Marshal(map[string]any{
			"session_id": sess.ID, "qasm": qasm, "provider": "ibm-qiskit", "shots": 16,
			"idempotency_key": "lease-idem-1", "mandate_ref": string(mandateJSON),
		})
		req := httptest.NewRequest(http.MethodPost, "/api/quantum/jobs", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer test-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	code, out := postJob()
	if code != http.StatusOK {
		t.Fatalf("dispatch: %d %v", code, out)
	}
	leaseID := fb.lastSubmit.GetProviderLeaseId()
	if leaseID == "" || !strings.HasPrefix(leaseID, "lease_provider:ibm-qiskit_") {
		t.Fatalf("expected provider lease id in submit request, got %q", leaseID)
	}
	mu.Lock()
	stored := store[leaseID]
	mu.Unlock()
	if stored != "super-secret-ibm-token" {
		t.Fatalf("broker stored %q, want provider secret", stored)
	}
	var scope, tenant, sessionID string
	var consumedAt, revokedAt *time.Time
	if err := l.DB().QueryRow(`SELECT scope, tenant_id, session_id, consumed_at, revoked_at FROM vault_leases WHERE lease_id = ?`,
		leaseID).Scan(&scope, &tenant, &sessionID, &consumedAt, &revokedAt); err != nil {
		t.Fatalf("lease row: %v", err)
	}
	if scope != "provider:ibm-qiskit" || tenant != "lab-lease" || sessionID != sess.ID || consumedAt != nil || revokedAt != nil {
		t.Fatalf("lease row mismatch: scope=%q tenant=%q session=%q consumed=%v revoked=%v", scope, tenant, sessionID, consumedAt, revokedAt)
	}

	// A status poll mints a fresh lease, forwards it, and releases it after
	// the synchronous RPC completes.
	req := httptest.NewRequest(http.MethodGet, "/api/quantum/jobs/qjob-lease-1", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status: %d %s", w.Code, w.Body.String())
	}
	statusLease := fb.lastStatus.GetProviderLeaseId()
	if statusLease == "" || statusLease == leaseID {
		t.Fatalf("status must carry a fresh lease, got %q", statusLease)
	}
	var statusRevoked *time.Time
	if err := l.DB().QueryRow(`SELECT revoked_at FROM vault_leases WHERE lease_id = ?`, statusLease).Scan(&statusRevoked); err != nil {
		t.Fatalf("status lease row: %v", err)
	}
	if statusRevoked == nil {
		t.Fatalf("status poll lease %s must be released after the RPC", statusLease)
	}

	// Cancel also forwards a fresh lease and releases it.
	cReq := httptest.NewRequest(http.MethodPost, "/api/quantum/jobs/qjob-lease-1/cancel", strings.NewReader(`{}`))
	cReq.Header.Set("Authorization", "Bearer test-token")
	cW := httptest.NewRecorder()
	h.ServeHTTP(cW, cReq)
	if cW.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", cW.Code, cW.Body.String())
	}
	cancelLease := fb.lastCancel.GetProviderLeaseId()
	if cancelLease == "" || cancelLease == statusLease {
		t.Fatalf("cancel must carry a fresh lease, got %q", cancelLease)
	}
	var cancelRevoked *time.Time
	if err := l.DB().QueryRow(`SELECT revoked_at FROM vault_leases WHERE lease_id = ?`, cancelLease).Scan(&cancelRevoked); err != nil {
		t.Fatalf("cancel lease row: %v", err)
	}
	if cancelRevoked == nil {
		t.Fatalf("cancel lease %s must be released after the RPC", cancelLease)
	}

	// Idempotent replay does not leave an unconsumed lease dangling.
	fb.submitResp = &pb.QuantumSubmitResponse{
		Ok: true, JobId: "qjob-lease-1", SessionId: sess.ID,
		EstimateJson: `{"estimated_usd":0,"provider":"ibm-qiskit"}`, IdempotentReplay: true,
	}
	code, out = postJob()
	if code != http.StatusOK {
		t.Fatalf("replay: %d %v", code, out)
	}
	replayLease := fb.lastSubmit.GetProviderLeaseId()
	if replayLease == "" {
		t.Fatal("replay should have carried a lease before cleanup")
	}
	var replayRevoked *time.Time
	if err := l.DB().QueryRow(`SELECT revoked_at FROM vault_leases WHERE lease_id = ?`, replayLease).Scan(&replayRevoked); err != nil {
		t.Fatalf("replay lease row: %v", err)
	}
	if replayRevoked == nil {
		t.Fatalf("replay lease %s must be revoked", replayLease)
	}
}
