package api_test

// A-03: the Observatory lens leaked cross-tenant and never refunded failures.
//   - GET /api/observatory/lens?operation_id=... proxied any Atlas operation
//     to any authenticated caller (operation id as capability);
//   - a failed operation (webhook task.failed or a resolve error) returned
//     200 without persisting the failure or releasing the reserved lensCost,
//     so the session ceiling stayed consumed forever.
// This test drives the real webhook with a signed Ed25519 delivery against a
// mock Atlas, and the status poll with two lab cookies.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/api"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
)

const (
	a03FailOpID   = "op-a03-fail-1"
	a03StatusOpID = "op-a03-status-1"
)

func setupObservatoryDrill(t *testing.T) (*api.Server, *ledger.Ledger, *session.Manager, func()) {
	t.Helper()
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_API_TOKEN", "test-token")
	t.Setenv("WLT_API_KEY", "test-atlas-key")
	l, err := ledger.OpenLedger(t.TempDir() + "/obs.db")
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	return api.NewServer(l, sm, jr, sup, wd), l, sm, func() { l.Close() }
}

// mockAtlas serves the webhook JWKS and one operation. Returns its base URL.
func mockAtlas(t *testing.T, pub kcrypto.Ed25519PublicKey, opID string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []any{map[string]any{
				"kty": "OKP", "crv": "Ed25519",
				"x": base64.RawURLEncoding.EncodeToString(pub),
			}},
		})
	})
	mux.HandleFunc("/api/v2/operations/"+opID, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"done":false,"status":"running"}`))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	t.Setenv("WLT_JWKS_URL", ts.URL+"/jwks.json")
	t.Setenv("WLT_API_BASE_URL", ts.URL)
	return ts
}

func deliverAtlasEvent(t *testing.T, h http.Handler, priv kcrypto.Ed25519PrivateKey, id string, body []byte) map[string]any {
	t.Helper()
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	signed := fmt.Sprintf("%s.%s.", id, ts)
	sig := kcrypto.Ed25519Sign(priv, append([]byte(signed), body...))
	req := httptest.NewRequest(http.MethodPost, "/api/observatory/webhooks", bytes.NewReader(body))
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", ts)
	req.Header.Set("webhook-signature", "v1a,"+base64.StdEncoding.EncodeToString(sig))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("webhook delivery: %d %s", w.Code, w.Body.String())
	}
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func TestObservatoryFailureRefundsOnce(t *testing.T) {
	srv, l, sm, cleanup := setupObservatoryDrill(t)
	defer cleanup()
	pub, priv, _ := kcrypto.GenerateEd25519Key()
	mockAtlas(t, pub, a03FailOpID)
	drillTenant(t, srv, "lab-a")
	_ = drillLogin(t, srv, "lab-a")
	sid := drillSession(t, srv, "lens session", "lab-a", "test-token")

	const cost = 3.20
	if err := l.AppendEvent(sid, "annotation", map[string]any{
		"session_id": sid, "operation_id": a03FailOpID, "cost_usd": cost,
		"text": "World Labs Atlas lens dispatched",
	}); err != nil {
		t.Fatalf("seed dispatch annotation: %v", err)
	}
	if err := sm.ReserveSpend(sid, cost); err != nil {
		t.Fatalf("reserve spend: %v", err)
	}

	h := srv.Handler()
	body, _ := json.Marshal(map[string]any{
		"type": "task.failed",
		"data": map[string]any{"operationId": a03FailOpID, "state": "failed"},
	})
	first := deliverAtlasEvent(t, h, priv, "msg-1", body)
	if first["refunded"] != true {
		t.Fatalf("first delivery must refund, got %v", first)
	}
	// Atlas retries the same delivery: must not refund again, and the
	// response is the same settlement (idempotent).
	second := deliverAtlasEvent(t, h, priv, "msg-2", body)
	if second["refunded"] != true || second["refunded_usd"] != first["refunded_usd"] {
		t.Fatalf("second delivery must return the cached settlement, got %v vs %v", second, first)
	}

	var spend int64
	if err := l.DB().QueryRow(`SELECT current_spend_micro_usd FROM sessions WHERE id = ?`, sid).Scan(&spend); err != nil {
		t.Fatalf("read spend: %v", err)
	}
	if spend != 0 {
		t.Fatalf("spend must be refunded exactly once (0 left), got %d micro-USD", spend)
	}
	var events int
	if err := l.DB().QueryRow(`SELECT COUNT(*) FROM ledger_events WHERE session_id = ? AND event_type = 'observatory_lens_failed'`, sid).Scan(&events); err != nil {
		t.Fatalf("count failure events: %v", err)
	}
	if events != 1 {
		t.Fatalf("exactly one observatory_lens_failed event expected, got %d", events)
	}
}

func TestObservatoryStatusTenantBound(t *testing.T) {
	srv, l, _, cleanup := setupObservatoryDrill(t)
	defer cleanup()
	pub, _, _ := kcrypto.GenerateEd25519Key()
	mockAtlas(t, pub, a03StatusOpID)
	drillTenant(t, srv, "lab-a")
	drillTenant(t, srv, "lab-b")
	cookieA := drillLogin(t, srv, "lab-a")
	cookieB := drillLogin(t, srv, "lab-b")
	sidA := drillSession(t, srv, "A lens session", "lab-a", "test-token")
	drillSession(t, srv, "B lens session", "lab-b", "test-token")
	if err := l.AppendEvent(sidA, "annotation", map[string]any{
		"session_id": sidA, "operation_id": a03StatusOpID, "cost_usd": 1.0,
		"text": "World Labs Atlas lens dispatched",
	}); err != nil {
		t.Fatalf("seed dispatch annotation: %v", err)
	}

	path := "/api/observatory/lens?operation_id=" + a03StatusOpID
	// A fresh install is air-gapped by default (W0.19); release it so the
	// test reaches the ownership decision rather than the egress gate.
	patch := httptest.NewRequest(http.MethodPatch, "/api/llm/settings", bytes.NewReader([]byte(`{"air_gapped":false}`)))
	patch.Header.Set("Authorization", "Bearer test-token")
	patch.Header.Set("Content-Type", "application/json")
	pw := httptest.NewRecorder()
	srv.Handler().ServeHTTP(pw, patch)
	if pw.Code != http.StatusOK {
		t.Fatalf("release air-gap: %d %s", pw.Code, pw.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookieB})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("lab B polling lab A's operation must 403, got %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookieA})
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("lab A polling its own operation must 200, got %d %s", w.Code, w.Body.String())
	}
}
