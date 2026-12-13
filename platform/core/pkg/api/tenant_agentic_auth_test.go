package api_test

// A-08: /api/tenants/agentic-default was wrapped in requireOperatorBearer even
// though its handler already scopes a lab session to its own tenant, so lab
// admins could not read or set their own tenant's default. The route now uses
// requireBearer; the handler's tenant check is the authority.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/api"
)

func drillJSONAs(t *testing.T, srv *api.Server, method, path, cookie string, body any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookie})
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestTenantAgenticDefaultLabAdminScoped(t *testing.T) {
	srv, cleanup := setupTenantDrill(t)
	defer cleanup()
	drillTenant(t, srv, "lab-a")
	drillTenant(t, srv, "lab-b")
	cookieA := drillLogin(t, srv, "lab-a")
	drillSession(t, srv, "A session", "lab-a", "test-token")
	drillSession(t, srv, "B session", "lab-b", "test-token")

	// Anonymous is refused at the edge.
	if code, _ := drillJSONAs(t, srv, http.MethodPut, "/api/tenants/agentic-default", "", map[string]any{"tenant_id": "lab-a", "enabled": true}); code != http.StatusUnauthorized {
		t.Fatalf("anonymous PUT must 401, got %d", code)
	}

	// Lab A's admin can manage Lab A...
	if code, body := drillJSONAs(t, srv, http.MethodPut, "/api/tenants/agentic-default", cookieA, map[string]any{"tenant_id": "lab-a", "enabled": true}); code != http.StatusOK {
		t.Fatalf("lab A admin PUT for lab A = %d: %s", code, body)
	}
	if code, body := drillJSONAs(t, srv, http.MethodGet, "/api/tenants/agentic-default?tenant_id=lab-a", cookieA, nil); code != http.StatusOK {
		t.Fatalf("lab A admin GET for lab A = %d: %s", code, body)
	}

	// ...and only Lab A.
	if code, body := drillJSONAs(t, srv, http.MethodPut, "/api/tenants/agentic-default", cookieA, map[string]any{"tenant_id": "lab-b", "enabled": true}); code != http.StatusForbidden {
		t.Fatalf("lab A admin PUT for lab B must 403, got %d: %s", code, body)
	}
	if code, body := drillJSONAs(t, srv, http.MethodGet, "/api/tenants/agentic-default?tenant_id=lab-b", cookieA, nil); code != http.StatusForbidden {
		t.Fatalf("lab A admin GET for lab B must 403, got %d: %s", code, body)
	}
}
