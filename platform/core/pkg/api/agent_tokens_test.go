package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
)

func TestOpaqueAgentTokenScopesAndRevocationOnGoAPI(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "agent_tokens.json")
	store, err := agents.NewOpaqueTokenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	readToken, readRec, err := store.IssuePersisted(agents.IssueRequest{
		Subject: "agent-reader", TenantID: "default", Role: "agent",
		Scopes: []string{"api:read"}, TTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeToken, _, err := store.IssuePersisted(agents.IssueRequest{
		Subject: "agent-writer", TenantID: "default", Role: "agent",
		Scopes: []string{"api:read", "api:write"}, TTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(storePath, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_AGENT_TOKENS_PATH", storePath)
	t.Setenv("KUBONA_AGENT_AUDIT_PATH", filepath.Join(dir, "agent_token_audit.jsonl"))
	srv, _, cleanup := replanHookTestServer(t, "test_agent_tokens.db")
	defer cleanup()
	h := srv.Handler()

	// api:read token passes a bearer-gated GET and fails a write.
	req := httptest.NewRequest(http.MethodGet, "/api/ops/science", nil)
	req.Header.Set("Authorization", "Bearer "+readToken)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("read token on /api/ops/science = %d: %s", w.Code, w.Body.String())
	}
	req = httptest.NewRequest(http.MethodPost, "/api/memory/retain", nil)
	req.Header.Set("Authorization", "Bearer "+readToken)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "required scope") {
		t.Fatalf("read token on write route must 403 with scope reason, got %d: %s", w.Code, w.Body.String())
	}
	// Write token passes the scope check (handler validation may 400).
	req = httptest.NewRequest(http.MethodPost, "/api/memory/retain", nil)
	req.Header.Set("Authorization", "Bearer "+writeToken)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code == http.StatusForbidden || w.Code == http.StatusUnauthorized {
		t.Fatalf("write token must pass authz, got %d: %s", w.Code, w.Body.String())
	}
	// Operator-only route refuses a normal scoped agent token.
	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+writeToken)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("agent token on operator route must 403, got %d", w.Code)
	}
	// whoami identifies the scoped token principal.
	req = httptest.NewRequest(http.MethodGet, "/api/auth/whoami", nil)
	req.Header.Set("Authorization", "Bearer "+readToken)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("whoami token: %d", w.Code)
	}
	// CLI-style revocation takes effect on the next call via refresh.
	if err := store.RevokeByID(readRec.ID); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/ops/science", nil)
	req.Header.Set("Authorization", "Bearer "+readToken)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token must 401, got %d", w.Code)
	}
}
