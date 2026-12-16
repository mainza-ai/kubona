package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
)

type principalTestEnv struct {
	srv            *Server
	principals     *agents.PrincipalStore
	tokens         *agents.OpaqueTokenStore
	principalsPath string
	tokensPath     string
	auditPath      string
	cleanup        func()
}

func setupPrincipalTestServer(t *testing.T) *principalTestEnv {
	t.Helper()
	dir := t.TempDir()
	principalsPath := filepath.Join(dir, "agent_principals.json")
	tokensPath := filepath.Join(dir, "agent_tokens.json")
	auditPath := filepath.Join(dir, "agent_token_audit.jsonl")
	ps, err := agents.NewPrincipalStore(principalsPath)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := agents.NewOpaqueTokenStore(tokensPath)
	if err != nil {
		t.Fatal(err)
	}
	ts.SetPrincipals(ps)
	t.Setenv("KUBONA_AGENT_PRINCIPALS_PATH", principalsPath)
	t.Setenv("KUBONA_AGENT_TOKENS_PATH", tokensPath)
	t.Setenv("KUBONA_AGENT_AUDIT_PATH", auditPath)
	srv, _, cleanup := replanHookTestServer(t, "test_agent_principals.db")
	return &principalTestEnv{
		srv: srv, principals: ps, tokens: ts, principalsPath: principalsPath,
		tokensPath: tokensPath, auditPath: auditPath, cleanup: cleanup,
	}
}

func (e *principalTestEnv) issue(t *testing.T, req agents.PrincipalCreateRequest) (string, *agents.Principal, *agents.OpaqueToken) {
	t.Helper()
	p, err := e.principals.Create(req)
	if err != nil {
		t.Fatal(err)
	}
	plain, rec, err := e.tokens.IssuePersisted(agents.IssueRequest{
		PrincipalID: p.ID, Scopes: append([]string{}, p.Scopes...), TTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	return plain, p, rec
}

func (e *principalTestEnv) get(path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, req)
	return w
}

func (e *principalTestEnv) auditRecords(t *testing.T) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(e.auditPath)
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("audit line invalid: %v: %s", err, line)
		}
		out = append(out, m)
	}
	return out
}

func TestAgentPrincipalTokenUseAuditLifecycleAndLimits(t *testing.T) {
	e := setupPrincipalTestServer(t)
	defer e.cleanup()

	// 1. Valid linked token: allowed, audited in JSONL and ledger taxonomy.
	token, p, rec := e.issue(t, agents.PrincipalCreateRequest{
		Name: "reader-agent", Owner: "alice", TenantID: "lab-a",
		Scopes: []string{"api:read"}, RatePerMinute: 120, Burst: 5, DailyBudgetCalls: 100,
	})
	if w := e.get("/api/ops/science", token); w.Code != http.StatusOK {
		t.Fatalf("linked token GET = %d: %s", w.Code, w.Body.String())
	}
	lines := e.auditRecords(t)
	if len(lines) != 1 {
		t.Fatalf("audit lines = %d: %+v", len(lines), lines)
	}
	last := lines[0]
	if last["decision"] != "allowed" || last["principal_id"] != p.ID || last["agent_id"] != "reader-agent" ||
		last["token_id"] != rec.ID || last["status"].(float64) != 200 || last["method"] != "GET" || last["path"] != "/api/ops/science" {
		t.Fatalf("audit record = %+v", last)
	}
	if scopes, ok := last["scopes"].([]any); !ok || len(scopes) != 1 || scopes[0] != "api:read" {
		t.Fatalf("audit scopes = %+v", last["scopes"])
	}
	events, err := e.srv.Ledger().GetRecentEvents("global", 200)
	if err != nil {
		t.Fatal(err)
	}
	foundLedger := false
	for _, ev := range events {
		if ev.EventType == "agent_token_used" {
			var payload map[string]any
			if err := json.Unmarshal(ev.Payload, &payload); err != nil {
				t.Fatal(err)
			}
			if payload["principal_id"] == p.ID && payload["decision"] == "allowed" && payload["agent_id"] == "reader-agent" {
				foundLedger = true
			}
		}
	}
	if !foundLedger {
		t.Fatalf("ledger missing agent_token_used audit event: %+v", events)
	}

	// 2. Suspension is live for existing tokens; resume restores access.
	if err := e.principals.Suspend(p.ID); err != nil {
		t.Fatal(err)
	}
	if w := e.get("/api/ops/science", token); w.Code != http.StatusUnauthorized {
		t.Fatalf("suspended token GET = %d, want 401", w.Code)
	}
	lines = e.auditRecords(t)
	if len(lines) != 2 || lines[1]["decision"] != "denied" || !strings.Contains(lines[1]["reason"].(string), "suspended") {
		t.Fatalf("suspension audit = %+v", lines)
	}
	if err := e.principals.Resume(p.ID); err != nil {
		t.Fatal(err)
	}
	if w := e.get("/api/ops/science", token); w.Code != http.StatusOK {
		t.Fatalf("resumed token GET = %d", w.Code)
	}

	// 3. Per-minute rate limit: burst=1 -> immediate second call 429.
	rateToken, rp, _ := e.issue(t, agents.PrincipalCreateRequest{
		Name: "rate-agent", Owner: "alice", TenantID: "lab-a",
		Scopes: []string{"api:read"}, RatePerMinute: 1, Burst: 1, DailyBudgetCalls: 100,
	})
	if w := e.get("/api/ops/science", rateToken); w.Code != http.StatusOK {
		t.Fatalf("rate first GET = %d", w.Code)
	}
	w := e.get("/api/ops/science", rateToken)
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "rate_limited") {
		t.Fatalf("rate-limited GET = %d %s", w.Code, w.Body.String())
	}
	lines = e.auditRecords(t)
	found := false
	for _, l := range lines {
		if l["principal_id"] == rp.ID && l["decision"] == "denied" && l["reason"] == "rate_limited" && l["status"].(float64) == 429 {
			found = true
		}
	}
	if !found {
		t.Fatalf("rate-limit denial not audited: %+v", lines)
	}

	// 4. Daily call budget: daily=1 -> second call 429 daily_budget_exceeded.
	budgetToken, bp, _ := e.issue(t, agents.PrincipalCreateRequest{
		Name: "budget-agent", Owner: "bob", TenantID: "lab-a",
		Scopes: []string{"api:read"}, RatePerMinute: 600, Burst: 10, DailyBudgetCalls: 1,
	})
	if w := e.get("/api/ops/science", budgetToken); w.Code != http.StatusOK {
		t.Fatalf("budget first GET = %d", w.Code)
	}
	w = e.get("/api/ops/science", budgetToken)
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "daily_budget_exceeded") {
		t.Fatalf("budget-limited GET = %d %s", w.Code, w.Body.String())
	}
	lines = e.auditRecords(t)
	found = false
	for _, l := range lines {
		if l["principal_id"] == bp.ID && l["decision"] == "denied" && l["reason"] == "daily_budget_exceeded" && l["status"].(float64) == 429 {
			found = true
		}
	}
	if !found {
		t.Fatalf("daily-budget denial not audited: %+v", lines)
	}

	// Revocation is terminal for tokens and cannot be resumed.
	if err := e.principals.Revoke(bp.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.principals.Resume(bp.ID); err == nil {
		t.Fatal("revoked principal must not resume")
	}
	if w := e.get("/api/ops/science", budgetToken); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked principal token GET = %d, want 401", w.Code)
	}
}
