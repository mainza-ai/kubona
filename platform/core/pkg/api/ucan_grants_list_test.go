package api_test

// E-02: GET /api/grants lists registered UCAN chains folded from the ledger,
// scoped to the caller's lab, with revocations folded in.

import (
	"net/http"
	"strings"
	"testing"
)

func TestUcanGrantsListScopedAndFolded(t *testing.T) {
	srv, l := setupLeaseDrill(t)
	drillTenant(t, srv, "lab-a")
	drillTenant(t, srv, "lab-b")
	cookieA := drillLogin(t, srv, "lab-a")
	cookieB := drillLogin(t, srv, "lab-b")
	drillSession(t, srv, "A session", "lab-a", "test-token")
	drillSession(t, srv, "B session", "lab-b", "test-token")

	if err := l.AppendEvent("global", "grant_issued", map[string]any{
		"root_cid": "root-1", "leaf_cid": "leaf-A",
		"granting_tenant": "lab-a", "target_tenant": "lab-b",
		"max_budget_usd": 5.0, "scopes": []string{"read:qec"}, "command": "read",
	}); err != nil {
		t.Fatal(err)
	}
	if err := l.AppendEvent("global", "grant_issued", map[string]any{
		"root_cid": "root-2", "leaf_cid": "leaf-B",
		"granting_tenant": "lab-c", "target_tenant": "lab-c",
	}); err != nil {
		t.Fatal(err)
	}

	// A lab session sees only chains involving its lab.
	code, body := drillGet(t, srv, "/api/grants", cookieA, "")
	if code != http.StatusOK || !strings.Contains(body, "leaf-A") || strings.Contains(body, "leaf-B") {
		t.Fatalf("lab-a list = %d %s", code, body)
	}
	code, body = drillGet(t, srv, "/api/grants", cookieB, "")
	if code != http.StatusOK || !strings.Contains(body, "leaf-A") {
		t.Fatalf("lab-b list = %d %s", code, body)
	}
	// The operator sees every chain.
	code, body = drillGet(t, srv, "/api/grants", "", "test-token")
	if code != http.StatusOK || !strings.Contains(body, "leaf-A") || !strings.Contains(body, "leaf-B") {
		t.Fatalf("operator list = %d %s", code, body)
	}
	// Multi-lab anonymous refuses.
	if code, _ := drillGet(t, srv, "/api/grants", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("anonymous list must 401, got %d", code)
	}

	// A root revocation folds every leaf under it, with the actor recorded.
	if err := l.AppendEvent("global", "grant_revoked", map[string]any{
		"root_cid": "root-1", "reason": "drill", "revoked_by": "pk-1",
	}); err != nil {
		t.Fatal(err)
	}
	code, body = drillGet(t, srv, "/api/grants", cookieA, "")
	if code != http.StatusOK || !strings.Contains(body, "revoked") || !strings.Contains(body, "drill") || !strings.Contains(body, "pk-1") {
		t.Fatalf("revoked fold = %d %s", code, body)
	}
}
