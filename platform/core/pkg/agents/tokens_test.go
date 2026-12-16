package agents

import (
	"strings"
	"testing"
	"time"
)

func TestOpaqueTokenLifecycle(t *testing.T) {
	store, err := NewOpaqueTokenStore("")
	if err != nil {
		t.Fatal(err)
	}
	plain, rec, err := store.Issue(IssueRequest{Subject: "agent-1", TenantID: "lab-a", Role: "agent", Scopes: []string{"execution:submit", "cost:read"}, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, "kbt_") || len(plain) < 40 || strings.Contains(rec.TokenHash, plain) {
		t.Fatalf("token issuance must return plaintext once and store only hash: %q %+v", plain, rec)
	}
	got, err := store.Verify(plain)
	if err != nil || got.Subject != "agent-1" || got.TenantID != "lab-a" || len(got.Scopes) != 2 {
		t.Fatalf("verify: %+v %v", got, err)
	}
	if _, err := store.Verify("kbt_" + strings.Repeat("x", 43)); err == nil {
		t.Fatal("unknown token must refuse")
	}
	if err := store.Revoke(rec.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Verify(plain); err == nil {
		t.Fatal("revoked token must refuse")
	}
	// Wildcard and empty scopes refuse at issuance.
	for _, scopes := range [][]string{{"*"}, {"execution:*"}, {}} {
		if _, _, err := store.Issue(IssueRequest{Subject: "a", TenantID: "t", Scopes: scopes, TTL: time.Minute}); err == nil {
			t.Fatalf("scopes %v must refuse", scopes)
		}
	}
	if _, _, err := store.Issue(IssueRequest{Subject: "a", TenantID: "t", Scopes: []string{"cost:read"}, TTL: 48 * time.Hour}); err == nil {
		t.Fatal("TTL above 24h must refuse")
	}
}

func TestOpaqueTokenExpiryAndPersistence(t *testing.T) {
	path := t.TempDir() + "/tokens.json"
	store, err := NewOpaqueTokenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	plain, rec, err := store.Issue(IssueRequest{Subject: "agent-2", TenantID: "lab-b", Scopes: []string{"science:read"}, TTL: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewOpaqueTokenStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, err := reloaded.Verify(plain); err != nil {
		t.Fatalf("persisted token must verify: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if _, err := reloaded.Verify(plain); err == nil {
		t.Fatal("expired token must refuse")
	}
	_ = rec
}
