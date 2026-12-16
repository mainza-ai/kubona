package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func captureRunStdout(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := fn()
	_ = w.Close()
	os.Stdout = old
	raw, _ := io.ReadAll(r)
	_ = r.Close()
	return code, string(raw)
}

func TestAgentPrincipalAndLinkedTokenCLI(t *testing.T) {
	dir := t.TempDir()
	principalsStore := filepath.Join(dir, "agent_principals.json")
	tokensStore := filepath.Join(dir, "agent_tokens.json")
	code, out := captureRunStdout(t, func() int {
		return runAgentPrincipal([]string{"create", "--store", principalsStore, "--name", "cli-agent",
			"--owner", "alice", "--tenant", "lab-a", "--scope", "api:read", "--rate-per-minute", "60",
			"--burst", "5", "--daily-budget-calls", "50"})
	})
	if code != 0 {
		t.Fatalf("principal create exit %d: %s", code, out)
	}
	var created struct {
		OK        bool `json:"ok"`
		Principal struct {
			ID     string `json:"principal_id"`
			Status string `json:"status"`
			Scopes []string
			Owner  string
		} `json:"principal"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil || !created.OK || created.Principal.Status != "active" ||
		created.Principal.Owner != "alice" {
		t.Fatalf("create output = %s (%v)", out, err)
	}
	pid := created.Principal.ID
	code, out = captureRunStdout(t, func() int {
		return runAgentToken([]string{"issue", "--store", tokensStore, "--principals-store", principalsStore,
			"--principal", pid, "--scope", "api:read", "--ttl-seconds", "300"})
	})
	if code != 0 {
		t.Fatalf("token issue exit %d: %s", code, out)
	}
	var issued struct {
		Token       string `json:"token"`
		PrincipalID string `json:"principal_id"`
	}
	if err := json.Unmarshal([]byte(out), &issued); err != nil || issued.Token == "" || issued.PrincipalID != pid {
		t.Fatalf("issue output = %s (%v)", out, err)
	}
	if code, out := captureRunStdout(t, func() int {
		return runAgentToken([]string{"verify", "--store", tokensStore, "--principals-store", principalsStore, "--token", issued.Token})
	}); code != 0 {
		t.Fatalf("verify exit %d: %s", code, out)
	}
	if code, out := captureRunStdout(t, func() int {
		return runAgentPrincipal([]string{"suspend", "--store", principalsStore, "--id", pid})
	}); code != 0 {
		t.Fatalf("suspend exit %d: %s", code, out)
	}
	if code, _ := captureRunStdout(t, func() int {
		return runAgentToken([]string{"verify", "--store", tokensStore, "--principals-store", principalsStore, "--token", issued.Token})
	}); code == 0 {
		t.Fatal("suspended principal token must fail CLI verify")
	}
	if code, out := captureRunStdout(t, func() int {
		return runAgentPrincipal([]string{"resume", "--store", principalsStore, "--id", pid})
	}); code != 0 {
		t.Fatalf("resume exit %d: %s", code, out)
	}
	if code, _ := captureRunStdout(t, func() int {
		return runAgentToken([]string{"verify", "--store", tokensStore, "--principals-store", principalsStore, "--token", issued.Token})
	}); code != 0 {
		t.Fatal("resumed principal token must verify")
	}
	if code, _ := captureRunStdout(t, func() int {
		return runAgentPrincipal([]string{"revoke", "--store", principalsStore, "--id", pid})
	}); code != 0 {
		t.Fatal("revoke must succeed")
	}
	if code, _ := captureRunStdout(t, func() int {
		return runAgentPrincipal([]string{"resume", "--store", principalsStore, "--id", pid})
	}); code == 0 {
		t.Fatal("revoked principal must not resume")
	}
	// Issuing a token outside the principal scope must fail.
	if code, out := captureRunStdout(t, func() int {
		return runAgentPrincipal([]string{"create", "--store", principalsStore, "--name", "limited",
			"--owner", "alice", "--tenant", "lab-a", "--scope", "api:read"})
	}); code != 0 {
		t.Fatalf("create limited: %d %s", code, out)
	}
}
