package jobs_test

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
)

func TestLoadResultSigningKeyUsesKeyringResultThenReviewerAndFailsClosed(t *testing.T) {
	t.Setenv("KUBONA_ENV", "")
	t.Setenv("KUBONA_SECRET_KEY", strings.Repeat("99", 32))
	dir := t.TempDir()
	kr := kcrypto.NewKeyring()
	privs := map[string][]byte{}
	for i, rec := range []struct{ kid, purpose string }{{"res-1", "result"}, {"rev-1", "reviewer"}} {
		seed := []byte(strings.Repeat(string(rune('a'+i)), 32))
		priv, err := kcrypto.Ed25519PrivateKeyFromSeed(seed)
		if err != nil {
			t.Fatal(err)
		}
		pub, _ := kcrypto.Ed25519PublicKeyFromPrivate(priv)
		sealed, err := kcrypto.SealSecretString(hex.EncodeToString(seed), "keyring:"+rec.kid)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, rec.kid+".key")
		if err := os.WriteFile(path, []byte(sealed), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := kr.Register(kcrypto.KeyRecord{
			Kid: rec.kid, Owner: "ops", Purpose: []string{rec.purpose}, Alg: []string{kcrypto.AlgEd25519},
			PublicKeys: map[string]string{kcrypto.AlgEd25519: hex.EncodeToString(pub)},
			PrivateRef: "file:" + path,
		}); err != nil {
			t.Fatal(err)
		}
		privs[rec.kid] = priv
	}
	krPath := filepath.Join(dir, "keyring.json")
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_KEYRING_PATH", krPath)
	key, ok := jobs.LoadResultSigningKey()
	if !ok || len(key) != 64 || hex.EncodeToString(key) != hex.EncodeToString(privs["res-1"]) {
		t.Fatalf("result key should be res-1: ok=%v", ok)
	}
	// Revoke result -> reviewer fallback.
	if err := kr.Revoke("res-1"); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	key, ok = jobs.LoadResultSigningKey()
	if !ok || hex.EncodeToString(key) != hex.EncodeToString(privs["rev-1"]) {
		t.Fatalf("reviewer fallback not used: ok=%v", ok)
	}
	// Corrupt keyring fails closed even when env fallback is present.
	t.Setenv("KUBONA_RESULT_SIGNING_KEY_HEX", strings.Repeat("11", 32))
	if err := os.WriteFile(krPath, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := jobs.LoadResultSigningKey(); ok {
		t.Fatal("corrupt keyring must not fall back to env signing seed")
	}
}
