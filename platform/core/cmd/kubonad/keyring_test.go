package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeyringCLILifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "keyring.json")
	run := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		all := append([]string{args[0], "--path", path}, args[1:]...)
		code := runKeyringTo(all, &out, &errOut)
		return code, out.String() + errOut.String()
	}
	if code, msg := run("init"); code != 0 {
		t.Fatalf("init: %d %s", code, msg)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("keyring permissions: %v %v", st, err)
	}
	if code, msg := run("register", "--kid", "rev-1", "--purpose", "sign,ledger", "--alg", "Ed25519,ML-DSA-65", "--owner", "operator", "--public", "Ed25519=aa", "--public", "ML-DSA-65=bb"); code != 0 {
		t.Fatalf("register: %d %s", code, msg)
	}
	if code, msg := run("register", "--kid", "rev-1", "--purpose", "sign", "--alg", "Ed25519"); code == 0 || !strings.Contains(msg, "already registered") {
		t.Fatalf("duplicate register must refuse: %d %s", code, msg)
	}
	if code, msg := run("active", "--purpose", "sign", "--alg", "Ed25519"); code != 0 || !strings.Contains(msg, `"kid": "rev-1"`) {
		t.Fatalf("active rev-1: %d %s", code, msg)
	}
	if code, msg := run("rotate", "--old-kid", "rev-1", "--kid", "rev-2", "--purpose", "sign", "--alg", "Ed25519,ML-DSA-65", "--owner", "operator", "--public", "Ed25519=cc"); code != 0 || !strings.Contains(msg, `"old_status": "verify-only"`) {
		t.Fatalf("rotate: %d %s", code, msg)
	}
	if code, msg := run("active", "--purpose", "sign", "--alg", "ML-DSA-65"); code != 0 || !strings.Contains(msg, `"kid": "rev-2"`) {
		t.Fatalf("active after rotate: %d %s", code, msg)
	}
	if code, msg := run("revoke", "--kid", "rev-2"); code != 0 || !strings.Contains(msg, `"status": "revoked"`) {
		t.Fatalf("revoke: %d %s", code, msg)
	}
	if code, _ := run("active", "--purpose", "sign", "--alg", "ML-DSA-65"); code == 0 {
		t.Fatal("revoked key must not be active")
	}
	code, listOut := run("list")
	if code != 0 {
		t.Fatalf("list: %d %s", code, listOut)
	}
	var parsed struct {
		OK   bool     `json:"ok"`
		Kids []string `json:"kids"`
	}
	if err := json.Unmarshal([]byte(listOut), &parsed); err != nil || !parsed.OK || len(parsed.Kids) != 2 {
		t.Fatalf("list output wrong: %v %s", err, listOut)
	}
}
