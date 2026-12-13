package api_test

// A-01: vault leases are durable and tenant-bound. Threat: revoke reads an
// in-memory map while list reads the ledger, so (a) any authenticated lab
// can revoke another lab's lease, and (b) after a restart list says a lease
// is valid while revoke says 404. Sessionless mints are also attributed to
// the default tenant instead of the authenticated caller's lab.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/api"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
)

func setupLeaseDrill(t *testing.T) (*api.Server, *ledger.Ledger) {
	t.Helper()
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_API_TOKEN", "test-token")
	t.Setenv("KUBONA_LEASE_HMAC_KEY", testLeaseKey)
	l, err := ledger.OpenLedger(t.TempDir() + "/lease-tenant.db")
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	return newLeaseDrillServer(l), l
}

// newLeaseDrillServer builds a fresh Server over an existing ledger. A
// second call on the same ledger is the restart: the lease registry (like
// every in-process map) starts empty while the database persists.
func newLeaseDrillServer(l *ledger.Ledger) *api.Server {
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	return api.NewServer(l, sm, jr, sup, wd)
}

func leasePostAs(t *testing.T, h http.Handler, path string, body any, cookie string) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookie})
	} else {
		req.Header.Set("Authorization", "Bearer test-token")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	out["_raw"] = w.Body.String()
	return w.Code, out
}

func leaseListAs(t *testing.T, h http.Handler, cookie string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/vault/leases", nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookie})
	} else {
		req.Header.Set("Authorization", "Bearer test-token")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func twoLabDrill(t *testing.T) (srv *api.Server, l *ledger.Ledger, cookieA, cookieB, sidA string) {
	t.Helper()
	srv, l = setupLeaseDrill(t)
	drillTenant(t, srv, "lab-a")
	drillTenant(t, srv, "lab-b")
	cookieA = drillLogin(t, srv, "lab-a")
	cookieB = drillLogin(t, srv, "lab-b")
	sidA = drillSession(t, srv, "A session", "lab-a", "test-token")
	return srv, l, cookieA, cookieB, sidA
}

func TestLeaseCrossTenantRevokeRefused(t *testing.T) {
	srv, _, cookieA, cookieB, sidA := twoLabDrill(t)
	h := srv.Handler()

	code, out := leasePostAs(t, h, "/api/vault/leases", map[string]any{"scope": "provider:qpu", "session_id": sidA}, cookieA)
	if code != http.StatusOK {
		t.Fatalf("mint as A: %d %v", code, out)
	}
	lid, _ := out["lease_id"].(string)
	if lid == "" {
		t.Fatalf("mint returned no lease_id: %v", out)
	}

	code, out = leasePostAs(t, h, "/api/vault/leases/revoke", map[string]any{"lease_id": lid}, cookieB)
	if code != http.StatusForbidden {
		t.Fatalf("lab B revoking lab A's lease must 403, got %d %v", code, out)
	}

	// The owner and the operator can still revoke it.
	code, out = leasePostAs(t, h, "/api/vault/leases/revoke", map[string]any{"lease_id": lid}, cookieA)
	if code != http.StatusOK || out["revoked"] != true {
		t.Fatalf("owner revoke: %d %v", code, out)
	}
}

func TestLeaseSurvivesRestart(t *testing.T) {
	srv, l, cookieA, _, sidA := twoLabDrill(t)
	h := srv.Handler()
	code, out := leasePostAs(t, h, "/api/vault/leases", map[string]any{"scope": "provider:qpu", "session_id": sidA}, cookieA)
	if code != http.StatusOK {
		t.Fatalf("mint: %d %v", code, out)
	}
	lid, _ := out["lease_id"].(string)

	// Restart: a fresh Server over the same ledger. The in-process registry
	// is empty; only the database persists.
	restarted := newLeaseDrillServer(l)
	h2 := restarted.Handler()

	code, list := leaseListAs(t, h2, cookieA)
	if code != http.StatusOK {
		t.Fatalf("list after restart: %d %v", code, list)
	}
	found := false
	if rows, ok := list["leases"].([]any); ok {
		for _, r := range rows {
			m, _ := r.(map[string]any)
			if m["lease_id"] == lid {
				found = true
				if m["valid"] != true {
					t.Fatalf("lease %s must be valid after restart, got %v", lid, m)
				}
			}
		}
	}
	if !found {
		t.Fatalf("lease %s missing from list after restart: %v", lid, list)
	}

	code, out = leasePostAs(t, h2, "/api/vault/leases/revoke", map[string]any{"lease_id": lid}, cookieA)
	if code != http.StatusOK || out["revoked"] != true {
		t.Fatalf("revoke after restart must succeed, got %d %v", code, out)
	}
}

func TestLeaseSessionlessMintAttributedToCaller(t *testing.T) {
	srv, _, cookieA, _, _ := twoLabDrill(t)
	h := srv.Handler()

	code, out := leasePostAs(t, h, "/api/vault/leases", map[string]any{"scope": "provider:qpu"}, cookieA)
	if code != http.StatusOK {
		t.Fatalf("sessionless mint: %d %v", code, out)
	}
	if out["tenant_id"] != "lab-a" {
		t.Fatalf("sessionless mint by lab A must be attributed to lab A, got %v", out["tenant_id"])
	}
}
