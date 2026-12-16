package main

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestKeygenSealedOutAndKeyringAddEd25519Rotate(t *testing.T) {
	t.Setenv("KUBONA_SECRET_KEY", strings.Repeat("ef", 32))
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "sealed-reviewer.key")
	code, out := captureRunStdout(t, func() int {
		return runKeygen([]string{"--kind", "reviewer", "--sealed-out", keyPath, "--kid", "rev-1"})
	})
	if code != 0 || !strings.Contains(out, "private_ref: file:"+keyPath) {
		t.Fatalf("keygen sealed exit %d: %s", code, out)
	}
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), "enc:v2:") {
		t.Fatalf("key file not sealed: %q", string(raw)[:min(20, len(raw))])
	}
	if st, _ := os.Stat(keyPath); st.Mode().Perm() != 0o600 {
		t.Fatalf("key file perms = %o", st.Mode().Perm())
	}
	// Refuses overwrite and missing secret key.
	if code, _ := captureRunStdout(t, func() int {
		return runKeygen([]string{"--kind", "reviewer", "--sealed-out", keyPath, "--kid", "rev-1"})
	}); code == 0 {
		t.Fatal("sealed-out overwrite must refuse")
	}
	t.Setenv("KUBONA_SECRET_KEY", "")
	otherPath := filepath.Join(dir, "nosecret.key")
	if code, _ := captureRunStdout(t, func() int {
		return runKeygen([]string{"--kind", "reviewer", "--sealed-out", otherPath, "--kid", "x"})
	}); code == 0 {
		t.Fatal("sealed-out without KUBONA_SECRET_KEY must refuse")
	}
	if _, err := os.Stat(otherPath); !os.IsNotExist(err) {
		t.Fatalf("failed sealed-out left a file: %v", err)
	}

	// keyring add-ed25519 creates sealed file + register; rotate replaces active.
	t.Setenv("KUBONA_SECRET_KEY", strings.Repeat("ef", 32))
	krPath := filepath.Join(dir, "keyring.json")
	if code, out := captureRunStdout(t, func() int {
		return runKeyring([]string{"init", "--path", krPath})
	}); code != 0 {
		t.Fatalf("init: %d %s", code, out)
	}
	code, out = captureRunStdout(t, func() int {
		return runKeyring([]string{"add-ed25519", "--path", krPath, "--kid", "rev-a", "--purpose", "reviewer", "--owner", "ops"})
	})
	if code != 0 {
		t.Fatalf("add-ed25519 exit %d: %s", code, out)
	}
	var added struct {
		OK         bool   `json:"ok"`
		KID        string `json:"kid"`
		PrivateRef string `json:"private_ref"`
		PublicKey  string `json:"public_key"`
	}
	if err := json.Unmarshal([]byte(out), &added); err != nil || !added.OK || added.KID != "rev-a" ||
		!strings.HasPrefix(added.PrivateRef, "file:") || len(added.PublicKey) != 64 {
		t.Fatalf("add-ed25519 output: %s (%v)", out, err)
	}
	keyFile := strings.TrimPrefix(added.PrivateRef, "file:")
	sealedRaw, err := os.ReadFile(keyFile)
	if err != nil || !strings.HasPrefix(string(sealedRaw), "enc:v2:") {
		t.Fatalf("add-ed25519 key file unsealed: %v", err)
	}
	kr, err := kcrypto.LoadKeyring(krPath)
	if err != nil {
		t.Fatal(err)
	}
	if kr.Keys["rev-a"].PublicKeys[kcrypto.AlgEd25519] != added.PublicKey {
		t.Fatal("recorded public key mismatch")
	}
	// Rotate using add-ed25519 --rotate-old.
	code, out = captureRunStdout(t, func() int {
		return runKeyring([]string{"add-ed25519", "--path", krPath, "--kid", "rev-b", "--purpose", "reviewer", "--rotate-old", "rev-a"})
	})
	if code != 0 || !strings.Contains(out, `"rotated_from": "rev-a"`) {
		t.Fatalf("rotate add-ed25519 exit %d: %s", code, out)
	}
	kr, _ = kcrypto.LoadKeyring(krPath)
	if kr.Keys["rev-a"].Status != "verify-only" || kr.Keys["rev-b"].Status != "active" {
		t.Fatalf("rotation statuses: rev-a=%s rev-b=%s", kr.Keys["rev-a"].Status, kr.Keys["rev-b"].Status)
	}
	// Stored sealed seed decrypts with kid AAD.
	sealedText, _ := os.ReadFile(keyFile)
	plain, err := kcrypto.OpenSecretString(string(sealedText), "keyring:rev-a")
	if err != nil || len(plain) != 64 {
		t.Fatalf("unseal rev-a: len=%d err=%v", len(plain), err)
	}
	if _, err := hex.DecodeString(plain); err != nil {
		t.Fatalf("unsealed seed not hex: %v", err)
	}
	// Import an existing env seed into a sealed keyring record (env-seed rotation).
	envSeed := make([]byte, 32)
	for i := range envSeed {
		envSeed[i] = byte(i + 3)
	}
	envPriv, _ := kcrypto.Ed25519PrivateKeyFromSeed(envSeed)
	envPub, _ := kcrypto.Ed25519PublicKeyFromPrivate(envPriv)
	t.Setenv("TEST_IMPORT_SEED", hex.EncodeToString(envSeed))
	code, out = captureRunStdout(t, func() int {
		return runKeyring([]string{"add-ed25519", "--path", krPath, "--kid", "rev-c", "--purpose", "reviewer", "--from-env", "TEST_IMPORT_SEED"})
	})
	if code != 0 {
		t.Fatalf("import from env exit %d: %s", code, out)
	}
	var imported struct {
		OK         bool   `json:"ok"`
		PrivateRef string `json:"private_ref"`
		PublicKey  string `json:"public_key"`
	}
	if err := json.Unmarshal([]byte(out), &imported); err != nil || !imported.OK || imported.PublicKey != hex.EncodeToString(envPub) {
		t.Fatalf("import output: %s (%v)", out, err)
	}
	sealedImported, err := os.ReadFile(strings.TrimPrefix(imported.PrivateRef, "file:"))
	if err != nil || !strings.HasPrefix(string(sealedImported), "enc:v2:") {
		t.Fatalf("imported key not sealed: %v", err)
	}
	if plain, err := kcrypto.OpenSecretString(string(sealedImported), "keyring:rev-c"); err != nil || plain != hex.EncodeToString(envSeed) {
		t.Fatalf("imported seed mismatch: %q %v", plain, err)
	}
	// HMAC secret keyring entry (lease/import) generated + sealed.
	code, out = captureRunStdout(t, func() int {
		return runKeyring([]string{"add-hmac", "--path", krPath, "--kid", "lease-1", "--purpose", "lease"})
	})
	if code != 0 || !strings.Contains(out, `"alg": "HMAC-SHA256"`) {
		t.Fatalf("add-hmac exit %d: %s", code, out)
	}
	var hm struct {
		OK         bool   `json:"ok"`
		PrivateRef string `json:"private_ref"`
	}
	if err := json.Unmarshal([]byte(out), &hm); err != nil || !hm.OK {
		t.Fatalf("add-hmac output: %s (%v)", out, err)
	}
	hmSealed, err := os.ReadFile(strings.TrimPrefix(hm.PrivateRef, "file:"))
	if err != nil || !strings.HasPrefix(string(hmSealed), "enc:v2:") {
		t.Fatalf("hmac key file not sealed: %v", err)
	}
	if plain, err := kcrypto.OpenSecretString(string(hmSealed), "keyring:lease-1"); err != nil || len(plain) < 32 {
		t.Fatalf("hmac unseal failed: len=%d err=%v", len(plain), err)
	}
}
