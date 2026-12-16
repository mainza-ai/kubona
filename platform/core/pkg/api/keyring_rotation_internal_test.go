package api

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func writeTestSealedKey(t *testing.T, dir, kid string, seed []byte) (string, string) {
	t.Helper()
	priv, err := kcrypto.Ed25519PrivateKeyFromSeed(seed)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := kcrypto.Ed25519PublicKeyFromPrivate(priv)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := kcrypto.SealSecretString(hex.EncodeToString(seed), "keyring:"+kid)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, kid+".key")
	if err := os.WriteFile(path, []byte(sealed), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, hex.EncodeToString(pub)
}

func TestKeyringLiveReviewerRotationAndVerifyOnlyWindow(t *testing.T) {
	t.Setenv("KUBONA_ENV", "")
	t.Setenv("KUBONA_SECRET_KEY", strings.Repeat("42", 32))
	dir := t.TempDir()
	seed1 := make([]byte, 32)
	seed2 := make([]byte, 32)
	for i := range seed1 {
		seed1[i] = byte(i + 1)
		seed2[i] = byte(i + 71)
	}
	key1, pub1 := writeTestSealedKey(t, dir, "rev-1", seed1)
	key2, pub2 := writeTestSealedKey(t, dir, "rev-2", seed2)
	kr := kcrypto.NewKeyring()
	add := func(kid, purpose, keyPath, pub string) {
		if err := kr.Register(kcrypto.KeyRecord{
			Kid: kid, Purpose: []string{purpose}, Alg: []string{kcrypto.AlgEd25519}, Owner: "ops",
			PublicKeys: map[string]string{kcrypto.AlgEd25519: pub}, PrivateRef: "file:" + keyPath,
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("rev-1", "reviewer", key1, pub1)
	krPath := filepath.Join(dir, "keyring.json")
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_KEYRING_PATH", krPath)
	srv, _, cleanup := replanHookTestServer(t, "test_keyring_rotation_api.db")
	defer cleanup()
	if got := srv.activeReviewerPubHex(); got != pub1 {
		t.Fatalf("active pub = %s want %s", got, pub1)
	}
	expires := time.Now().UTC().Add(time.Hour)
	token1, _, err := srv.signWorkflowApproval("sess-1", "wf-hash", "operator", expires)
	if err != nil {
		t.Fatalf("sign with rev-1: %v", err)
	}
	if _, err := srv.verifyWorkflowApproval(token1, "sess-1", "wf-hash"); err != nil {
		t.Fatalf("verify rev-1 token: %v", err)
	}
	if priv, ok := srv.currentResultSigner(); !ok || len(priv) != 64 {
		t.Fatalf("result signer fallback to reviewer failed")
	}
	// Live rotate to rev-2 (verify-only retained for rev-1).
	if err := kr.Rotate("rev-1", kcrypto.KeyRecord{
		Kid: "rev-2", Purpose: []string{"reviewer"}, Alg: []string{kcrypto.AlgEd25519}, Owner: "ops",
		PublicKeys: map[string]string{kcrypto.AlgEd25519: pub2}, PrivateRef: "file:" + key2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	if got := srv.activeReviewerPubHex(); got != pub2 {
		t.Fatalf("active pub after rotate = %s want %s", got, pub2)
	}
	token2, _, err := srv.signWorkflowApproval("sess-2", "wf-hash-2", "operator", expires)
	if err != nil {
		t.Fatalf("sign with rev-2: %v", err)
	}
	// Old token still verifies under verify-only key; new token verifies.
	if _, err := srv.verifyWorkflowApproval(token1, "sess-1", "wf-hash"); err != nil {
		t.Fatalf("old token after rotation must verify: %v", err)
	}
	if _, err := srv.verifyWorkflowApproval(token2, "sess-2", "wf-hash-2"); err != nil {
		t.Fatalf("new token after rotation must verify: %v", err)
	}
	// Revoke active rev-2: signing fails closed, rev-1 still verifies (verify-only).
	if err := kr.Revoke("rev-2"); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.signWorkflowApproval("sess-3", "wf-hash-3", "operator", expires); err == nil {
		t.Fatal("signing with revoked active key must fail")
	}
	if _, err := srv.verifyWorkflowApproval(token1, "sess-1", "wf-hash"); err != nil {
		t.Fatalf("verify-only rev-1 token must remain valid: %v", err)
	}
	if _, err := srv.verifyWorkflowApproval(token2, "sess-2", "wf-hash-2"); err == nil {
		t.Fatal("revoked rev-2 token must not verify")
	}
	// Revoke rev-1: no verification keys remain -> fail closed.
	if err := kr.Revoke("rev-1"); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.verifyWorkflowApproval(token1, "sess-1", "wf-hash"); err == nil {
		t.Fatal("revoked rev-1 token must not verify")
	}
	// Corrupt keyring fails closed (no silent static/env fallback).
	if err := os.WriteFile(krPath, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := srv.currentReviewerSigner(); err == nil || ok {
		t.Fatalf("corrupt keyring must fail closed: ok=%v err=%v", ok, err)
	}
}

func TestLeaseHMACKeyKeyringRotationAndFallback(t *testing.T) {
	t.Setenv("KUBONA_ENV", "")
	t.Setenv("KUBONA_SECRET_KEY", strings.Repeat("66", 32))
	dir := t.TempDir()
	secret1 := "lease-key-one-0123456789abcdefghijklmnop"
	secret2 := "lease-key-two-ponmlkjihgfedcba9876543210"
	seal := func(kid, secret string) string {
		sealed, err := kcrypto.SealSecretString(secret, "keyring:"+kid)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, kid+".key")
		if err := os.WriteFile(path, []byte(sealed), 0o600); err != nil {
			t.Fatal(err)
		}
		return "file:" + path
	}
	mk := func(kid, secret string) kcrypto.KeyRecord {
		return kcrypto.KeyRecord{
			Kid: kid, Purpose: []string{"lease"}, Alg: []string{"HMAC-SHA256"}, Owner: "ops",
			PrivateRef: seal(kid, secret), PublicKeys: map[string]string{},
		}
	}
	kr := kcrypto.NewKeyring()
	if err := kr.Register(mk("lease-1", secret1)); err != nil {
		t.Fatal(err)
	}
	krPath := filepath.Join(dir, "keyring.json")
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_KEYRING_PATH", krPath)
	srv := &Server{}
	if got, err := srv.leaseHMACKey(); err != nil || got != secret1 {
		t.Fatalf("lease key = %q (%v)", got, err)
	}
	if err := kr.Rotate("lease-1", mk("lease-2", secret2)); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	if got, err := srv.leaseHMACKey(); err != nil || got != secret2 {
		t.Fatalf("rotated lease key = %q (%v)", got, err)
	}
	if err := kr.Revoke("lease-2"); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.leaseHMACKey(); err == nil {
		t.Fatal("revoked active lease key must fail closed")
	}
	// Static env fallback when no keyring is configured.
	t.Setenv("KUBONA_KEYRING_PATH", "")
	t.Setenv("KUBONA_LEASE_HMAC_KEY", "env-lease-key-0123456789abcdefghij")
	if got, err := srv.leaseHMACKey(); err != nil || got != "env-lease-key-0123456789abcdefghij" {
		t.Fatalf("env lease key fallback = %q (%v)", got, err)
	}
}
