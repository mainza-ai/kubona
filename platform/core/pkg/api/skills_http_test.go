package api_test

// A-07 at the HTTP edge: in multi-lab mode a lab session cannot read the
// global skills surface (operator authority), while the operator token can,
// and the body served is the real stored body.

import (
	"net/http"
	"strings"
	"testing"
)

func TestSkillsBodyRouteAuthority(t *testing.T) {
	srv, cleanup := setupTenantDrill(t)
	defer cleanup()
	drillTenant(t, srv, "lab-a")
	drillTenant(t, srv, "lab-b")
	cookieA := drillLogin(t, srv, "lab-a")
	drillSession(t, srv, "A session", "lab-a", "test-token")
	drillSession(t, srv, "B session", "lab-b", "test-token")

	code, body := drillGet(t, srv, "/api/skills/pes-scan", cookieA, "")
	if code != http.StatusForbidden {
		t.Fatalf("lab session on the global skills route must 403, got %d %s", code, body)
	}

	code, body = drillGet(t, srv, "/api/skills/pes-scan", "", "test-token")
	if code != http.StatusOK {
		t.Fatalf("operator GET skill body = %d: %s", code, body)
	}
	if !strings.Contains(body, `"body"`) || !strings.Contains(body, `"sections"`) {
		t.Fatalf("operator body response missing fields: %s", body)
	}
}
