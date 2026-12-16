package keysource

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func writeSealedKey(t *testing.T, path, kid string, seed []byte) {
	t.Helper()
	sealed, err := kcrypto.SealSecretString(hex.EncodeToString(seed), keyRefAADPrefix+kid)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed, "enc:v2:") {
		t.Fatalf("expected sealed key, got %q", sealed)
	}
	if err := os.WriteFile(path, []byte(sealed), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newKeyRecord(t *testing.T, kid, purpose, privRef string, seed []byte) kcrypto.KeyRecord {
	t.Helper()
	priv, err := kcrypto.Ed25519PrivateKeyFromSeed(seed)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := kcrypto.Ed25519PublicKeyFromPrivate(priv)
	if err != nil {
		t.Fatal(err)
	}
	return kcrypto.KeyRecord{
		Kid: kid, Purpose: []string{purpose}, Alg: []string{kcrypto.AlgEd25519},
		Owner: "ops", PublicKeys: map[string]string{kcrypto.AlgEd25519: hex.EncodeToString(pub)},
		PrivateRef: privRef,
	}
}

func TestActiveEd25519SealedFileRotationAndVerifySet(t *testing.T) {
	t.Setenv("KUBONA_ENV", "")
	t.Setenv("KUBONA_SECRET_KEY", strings.Repeat("ab", 32))
	dir := t.TempDir()
	krPath := filepath.Join(dir, "keyring.json")
	kr := kcrypto.NewKeyring()
	seed1 := make([]byte, 32)
	seed2 := make([]byte, 32)
	for i := range seed1 {
		seed1[i] = byte(i + 1)
		seed2[i] = byte(i + 51)
	}
	key1 := filepath.Join(dir, "rev1.key")
	key2 := filepath.Join(dir, "rev2.key")
	writeSealedKey(t, key1, "rev-1", seed1)
	writeSealedKey(t, key2, "rev-2", seed2)
	if err := kr.Register(newKeyRecord(t, "rev-1", PurposeReviewer, "file:"+key1, seed1)); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	kid, pub, priv, err := ActiveEd25519(krPath, PurposeReviewer, Options{Production: true})
	if err != nil || kid != "rev-1" || len(pub) != 32 || len(priv) != 64 {
		t.Fatalf("active rev-1: kid=%q err=%v", kid, err)
	}
	wantPub, _ := kcrypto.Ed25519PublicKeyFromPrivate(priv)
	if hex.EncodeToString(wantPub) != hex.EncodeToString(pub) {
		t.Fatal("resolved keypair mismatch")
	}
	// Rotate: new key signs, old stays in verify set.
	if err := kr.Rotate("rev-1", newKeyRecord(t, "rev-2", PurposeReviewer, "file:"+key2, seed2)); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	kid, _, _, err = ActiveEd25519(krPath, PurposeReviewer, Options{Production: true})
	if err != nil || kid != "rev-2" {
		t.Fatalf("active after rotate = %q (%v)", kid, err)
	}
	keys, err := VerifyEd25519Keys(krPath, PurposeReviewer)
	if err != nil || len(keys) != 2 {
		t.Fatalf("verify keys after rotate = %d (%v)", len(keys), err)
	}
	if err := kr.Revoke("rev-2"); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ActiveEd25519(krPath, PurposeReviewer, Options{Production: true}); err == nil {
		t.Fatal("revoked active key must fail resolution")
	}
	keys, err = VerifyEd25519Keys(krPath, PurposeReviewer)
	if err != nil || len(keys) != 1 {
		t.Fatalf("verify keys should retain verify-only rev-1: %d (%v)", len(keys), err)
	}
}

func TestKeySourceFailClosedCases(t *testing.T) {
	t.Setenv("KUBONA_ENV", "production")
	t.Setenv("KUBONA_SECRET_KEY", strings.Repeat("cd", 32))
	dir := t.TempDir()
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = byte(i + 7)
	}
	priv, _ := kcrypto.Ed25519PrivateKeyFromSeed(seed)
	pub, _ := kcrypto.Ed25519PublicKeyFromPrivate(priv)
	pubHex := hex.EncodeToString(pub)
	// Unsealed file refused in production.
	rawPath := filepath.Join(dir, "raw.key")
	if err := os.WriteFile(rawPath, []byte(hex.EncodeToString(seed)), 0o600); err != nil {
		t.Fatal(err)
	}
	kr := kcrypto.NewKeyring()
	if err := kr.Register(newKeyRecord(t, "k1", PurposeReviewer, "file:"+rawPath, seed)); err != nil {
		t.Fatal(err)
	}
	krPath := filepath.Join(dir, "kr.json")
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ActiveEd25519(krPath, PurposeReviewer, Options{Production: true}); err == nil || !strings.Contains(err.Error(), "unsealed") {
		t.Fatalf("raw key in prod must refuse: %v", err)
	}
	// Sealed file but wrong recorded public key refuses.
	sealedPath := filepath.Join(dir, "sealed.key")
	writeSealedKey(t, sealedPath, "k2", seed)
	kr2 := kcrypto.NewKeyring()
	rec := newKeyRecord(t, "k2", PurposeReviewer, "file:"+sealedPath, seed)
	rec.PublicKeys[kcrypto.AlgEd25519] = strings.Repeat("00", 32)
	if err := kr2.Register(rec); err != nil {
		t.Fatal(err)
	}
	krPath2 := filepath.Join(dir, "kr2.json")
	if err := kr2.Save(krPath2); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ActiveEd25519(krPath2, PurposeReviewer, Options{Production: true}); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("public mismatch must refuse: %v", err)
	}
	// Unsafe file permissions refuse.
	if err := os.Chmod(sealedPath, 0o644); err != nil {
		t.Fatal(err)
	}
	kr3 := kcrypto.NewKeyring()
	if err := kr3.Register(newKeyRecord(t, "k2", PurposeReviewer, "file:"+sealedPath, seed)); err != nil {
		t.Fatal(err)
	}
	krPath3 := filepath.Join(dir, "kr3.json")
	if err := kr3.Save(krPath3); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ActiveEd25519(krPath3, PurposeReviewer, Options{Production: true}); err == nil || !strings.Contains(err.Error(), "unsafe permissions") {
		t.Fatalf("unsafe key perms must refuse: %v", err)
	}
	// env: ref refused in production without explicit break-glass, allowed with it.
	t.Setenv("TEST_SIGNING_SEED", hex.EncodeToString(seed))
	kr4 := kcrypto.NewKeyring()
	if err := kr4.Register(newKeyRecord(t, "k3", PurposeReviewer, "env:TEST_SIGNING_SEED", seed)); err != nil {
		t.Fatal(err)
	}
	krPath4 := filepath.Join(dir, "kr4.json")
	if err := kr4.Save(krPath4); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ActiveEd25519(krPath4, PurposeReviewer, Options{Production: true}); err == nil || !strings.Contains(err.Error(), "KUBONA_ALLOW_ENV_SIGNING_KEYS") {
		t.Fatalf("env ref in prod must require break-glass: %v", err)
	}
	if _, _, _, err := ActiveEd25519(krPath4, PurposeReviewer, Options{Production: true, AllowEnvKeys: true}); err != nil {
		t.Fatalf("env ref with break-glass failed: %v", err)
	}
	// Unsupported scheme refuses.
	kr5 := kcrypto.NewKeyring()
	rec5 := newKeyRecord(t, "k4", PurposeReviewer, "kms:unknown/key", seed)
	rec5.PublicKeys[kcrypto.AlgEd25519] = pubHex
	if err := kr5.Register(rec5); err != nil {
		t.Fatal(err)
	}
	krPath5 := filepath.Join(dir, "kr5.json")
	if err := kr5.Save(krPath5); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ActiveEd25519(krPath5, PurposeReviewer, Options{Production: true}); err == nil || !strings.Contains(err.Error(), "unsupported private_ref") {
		t.Fatalf("unsupported scheme must refuse: %v", err)
	}
}

func TestActiveEd25519OpenBaoKVv2(t *testing.T) {
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = byte(i + 90)
	}
	priv, _ := kcrypto.Ed25519PrivateKeyFromSeed(seed)
	pub, _ := kcrypto.Ed25519PublicKeyFromPrivate(priv)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/secret/data/kubona/keys/reviewer-1" || r.Header.Get("X-Vault-Token") != "test-token" {
			http.Error(w, "bad path/token", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"data": map[string]any{"private_key_hex": hex.EncodeToString(seed)}},
		})
	}))
	defer ts.Close()
	t.Setenv("KUBONA_OPENBAO_ADDR", ts.URL)
	t.Setenv("KUBONA_OPENBAO_TOKEN", "test-token")
	t.Setenv("KUBONA_OPENBAO_ROLE_ID", "")
	t.Setenv("KUBONA_OPENBAO_SECRET_ID", "")
	dir := t.TempDir()
	kr := kcrypto.NewKeyring()
	if err := kr.Register(kcrypto.KeyRecord{
		Kid: "rev-bao", Purpose: []string{PurposeReviewer}, Alg: []string{kcrypto.AlgEd25519}, Owner: "ops",
		PublicKeys: map[string]string{kcrypto.AlgEd25519: hex.EncodeToString(pub)},
		PrivateRef: "openbao:secret/data/kubona/keys/reviewer-1",
	}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "kr.json")
	if err := kr.Save(path); err != nil {
		t.Fatal(err)
	}
	kid, gotPub, gotPriv, err := ActiveEd25519(path, PurposeReviewer, Options{Production: true})
	if err != nil || kid != "rev-bao" || hex.EncodeToString(gotPub) != hex.EncodeToString(pub) || len(gotPriv) != 64 {
		t.Fatalf("openbao resolve kid=%q err=%v", kid, err)
	}
}

func TestActiveSecretVerifySecretsAndRotation(t *testing.T) {
	t.Setenv("KUBONA_ENV", "")
	t.Setenv("KUBONA_SECRET_KEY", strings.Repeat("77", 32))
	dir := t.TempDir()
	secret1 := "lease-hmac-secret-one-0123456789abcdef"
	secret2 := "lease-hmac-secret-two-fedcba9876543210"
	path1 := filepath.Join(dir, "lease1.key")
	path2 := filepath.Join(dir, "lease2.key")
	seal := func(path, kid, secret string) {
		sealed, err := kcrypto.SealSecretString(secret, keyRefAADPrefix+kid)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(sealed), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seal(path1, "lease-1", secret1)
	seal(path2, "lease-2", secret2)
	kr := kcrypto.NewKeyring()
	mk := func(kid, path string) kcrypto.KeyRecord {
		return kcrypto.KeyRecord{
			Kid: kid, Purpose: []string{PurposeLease}, Alg: []string{kcrypto.AlgHMACSHA256},
			Owner: "ops", PrivateRef: "file:" + path, PublicKeys: map[string]string{},
		}
	}
	if err := kr.Register(mk("lease-1", path1)); err != nil {
		t.Fatal(err)
	}
	krPath := filepath.Join(dir, "kr.json")
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	kid, secret, err := ActiveSecret(krPath, PurposeLease, kcrypto.AlgHMACSHA256, 32, Options{Production: true})
	if err != nil || kid != "lease-1" || secret != secret1 {
		t.Fatalf("active secret = %q/%q (%v)", kid, secret, err)
	}
	if _, _, err := ActiveSecret(krPath, PurposeLease, kcrypto.AlgHMACSHA256, 128, Options{Production: true}); err == nil {
		t.Fatal("short-secret floor must refuse")
	}
	if err := kr.Rotate("lease-1", mk("lease-2", path2)); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	kid, secret, err = ActiveSecret(krPath, PurposeLease, kcrypto.AlgHMACSHA256, 32, Options{Production: true})
	if err != nil || kid != "lease-2" || secret != secret2 {
		t.Fatalf("rotated secret = %q (%v)", kid, err)
	}
	all, err := VerifySecrets(krPath, PurposeLease, kcrypto.AlgHMACSHA256, 32, Options{Production: true})
	if err != nil || len(all) != 2 || all["lease-1"] != secret1 || all["lease-2"] != secret2 {
		t.Fatalf("verify secrets = %+v (%v)", all, err)
	}
	if err := kr.Revoke("lease-2"); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ActiveSecret(krPath, PurposeLease, kcrypto.AlgHMACSHA256, 32, Options{Production: true}); err == nil {
		t.Fatal("revoked active secret must fail")
	}
	all, err = VerifySecrets(krPath, PurposeLease, kcrypto.AlgHMACSHA256, 32, Options{Production: true})
	if err != nil || len(all) != 1 || all["lease-1"] != secret1 {
		t.Fatalf("verify-only secret set = %+v (%v)", all, err)
	}
}
