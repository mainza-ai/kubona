package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrincipalLifecyclePersistenceAndTokenLinking(t *testing.T) {
	dir := t.TempDir()
	principalsPath := filepath.Join(dir, "agent_principals.json")
	tokensPath := filepath.Join(dir, "agent_tokens.json")
	ps, err := NewPrincipalStore(principalsPath)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ps.Create(PrincipalCreateRequest{
		Name: "research-agent", Owner: "alice", TenantID: "lab-a", Role: "agent",
		Scopes: []string{"api:read", "api:write"}, RatePerMinute: 120, Burst: 5, DailyBudgetCalls: 100,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasPrefix(p.ID, "agp_") || p.Status != PrincipalStatusActive || p.Owner != "alice" || len(p.Scopes) != 2 {
		t.Fatalf("principal = %+v", p)
	}
	// Bad requests refuse.
	for _, req := range []PrincipalCreateRequest{
		{Name: "x", Owner: "alice", TenantID: "lab-a", Scopes: []string{"*"}},                          // wildcard
		{Name: "x", Owner: "", TenantID: "lab-a", Scopes: []string{"api:read"}},                        // missing owner
		{Name: "x", Owner: "alice", TenantID: "lab-a", Role: "operator", Scopes: []string{"api:read"}}, // reserved role
		{Name: "x", Owner: "alice", TenantID: "lab-a", Scopes: nil},                                    // no scopes
		{Name: "x", Owner: "alice", TenantID: "lab-a", Scopes: []string{"api:read"}, RatePerMinute: -1},
	} {
		if _, err := ps.Create(req); err == nil {
			t.Fatalf("invalid principal request accepted: %+v", req)
		}
	}
	// Reload from disk.
	ps2, err := NewPrincipalStore(principalsPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ps2.Get(p.ID)
	if err != nil || got.Name != "research-agent" || got.DailyBudgetCalls != 100 {
		t.Fatalf("reloaded principal = %+v (%v)", got, err)
	}
	if st, _ := os.Stat(principalsPath); st.Mode().Perm() != 0o600 {
		t.Fatalf("principal store perms = %o", st.Mode().Perm())
	}
	ts, err := NewOpaqueTokenStore(tokensPath)
	if err != nil {
		t.Fatal(err)
	}
	ts.SetPrincipals(ps2)
	plain, rec, err := ts.IssuePersisted(IssueRequest{PrincipalID: p.ID, Scopes: []string{"api:read"}, TTL: time.Minute})
	if err != nil {
		t.Fatalf("issue linked: %v", err)
	}
	if rec.PrincipalID != p.ID || rec.Subject != "research-agent" || rec.TenantID != "lab-a" || rec.Role != "agent" {
		t.Fatalf("linked token = %+v", rec)
	}
	if _, _, err := ts.IssuePersisted(IssueRequest{PrincipalID: p.ID, Scopes: []string{"operator:admin"}, TTL: time.Minute}); err == nil {
		t.Fatal("scope outside principal must refuse")
	}
	if _, _, err := ts.IssuePersisted(IssueRequest{PrincipalID: p.ID, TenantID: "lab-b", Scopes: []string{"api:read"}, TTL: time.Minute}); err == nil {
		t.Fatal("tenant mismatch must refuse")
	}
	if _, err := ts.Verify(plain); err != nil {
		t.Fatalf("verify linked: %v", err)
	}
	// Suspend is live for token verification.
	if err := ps2.Suspend(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Verify(plain); err == nil || !strings.Contains(err.Error(), "suspended") {
		t.Fatalf("suspended principal token must refuse: %v", err)
	}
	if err := ps2.Resume(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Verify(plain); err != nil {
		t.Fatalf("resumed principal token must verify: %v", err)
	}
	// Revoke is terminal.
	if err := ps2.Revoke(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := ps2.Resume(p.ID); err == nil {
		t.Fatal("revoked principal must not resume")
	}
	if _, err := ts.Verify(plain); err == nil {
		t.Fatal("revoked principal token must refuse")
	}
	// Require-principal mode refuses unlinked minting and verification.
	ts.SetRequirePrincipal(true)
	if _, _, err := ts.Issue(IssueRequest{Subject: "legacy", TenantID: "lab-a", Scopes: []string{"api:read"}, TTL: time.Minute}); err == nil {
		t.Fatal("unlinked issue must refuse when principal is required")
	}
}

func TestPrincipalGateRateAndDailyBudget(t *testing.T) {
	g := NewPrincipalGate()
	p := &Principal{ID: "agp_x", Status: PrincipalStatusActive, RatePerMinute: 60, Burst: 2, DailyBudgetCalls: 3}
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	if ok, reason := g.Allow(p, now); !ok {
		t.Fatalf("first request refused: %s", reason)
	}
	if ok, reason := g.Allow(p, now); !ok {
		t.Fatalf("second request refused: %s", reason)
	}
	if ok, reason := g.Allow(p, now); ok || reason != "rate_limited" {
		t.Fatalf("burst exhaust = ok=%v reason=%s", ok, reason)
	}
	// One minute later refills to burst (60/min = 1/sec, after 60s -> 2 tokens).
	later := now.Add(60 * time.Second)
	if ok, reason := g.Allow(p, later); !ok {
		t.Fatalf("refilled request refused: %s", reason)
	}
	// Daily budget now exhausted (3 allowed today) even with fresh bucket.
	if ok, reason := g.Allow(p, later.Add(60*time.Second)); ok || reason != "daily_budget_exceeded" {
		t.Fatalf("daily budget = ok=%v reason=%s", ok, reason)
	}
	// Next UTC day resets daily budget (and new bucket).
	nextDay := now.Add(24 * time.Hour)
	if ok, reason := g.Allow(p, nextDay); !ok {
		t.Fatalf("next-day request refused: %s", reason)
	}
}

func TestPrincipalStoreRefusesUnsafePermissionsAndCorruption(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent_principals.json")
	ps, err := NewPrincipalStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Create(PrincipalCreateRequest{Name: "a", Owner: "o", TenantID: "t", Scopes: []string{"api:read"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewPrincipalStore(path); err == nil || !strings.Contains(err.Error(), "unsafe permissions") {
		t.Fatalf("unsafe permissions must refuse: %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewPrincipalStore(path); err == nil {
		t.Fatal("corrupt principal store must fail closed")
	}
}
