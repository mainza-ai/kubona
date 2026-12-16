package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestImportHMACKeysKeyringActiveAndVerifySet(t *testing.T) {
	t.Setenv("KUBONA_ENV", "")
	t.Setenv("KUBONA_SECRET_KEY", strings.Repeat("55", 32))
	t.Setenv("KUBONA_IMPORT_HMAC_KEYS", "")
	t.Setenv("KUBONA_IMPORT_HMAC_KEY", "")
	t.Setenv("KUBONA_API_TOKEN", "")
	dir := t.TempDir()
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
	secret1 := "import-hmac-secret-one-0123456789abcdef"
	secret2 := "import-hmac-secret-two-fedcba9876543210"
	mk := func(kid, secret string) kcrypto.KeyRecord {
		return kcrypto.KeyRecord{
			Kid: kid, Purpose: []string{"import"}, Alg: []string{kcrypto.AlgHMACSHA256},
			Owner: "ops", PrivateRef: seal(kid, secret), PublicKeys: map[string]string{},
		}
	}
	kr := kcrypto.NewKeyring()
	if err := kr.Register(mk("imp-1", secret1)); err != nil {
		t.Fatal(err)
	}
	krPath := filepath.Join(dir, "keyring.json")
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_KEYRING_PATH", krPath)
	if kid, key := activeImportKey(); kid != "imp-1" || key != secret1 {
		t.Fatalf("active import key = %q/%q", kid, key)
	}
	// Rotate: active signs new exports; old verify-only key stays readable.
	if err := kr.Rotate("imp-1", mk("imp-2", secret2)); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	if kid, key := activeImportKey(); kid != "imp-2" || key != secret2 {
		t.Fatalf("rotated active import key = %q/%q", kid, key)
	}
	keys := importHMACKeys()
	if len(keys) != 2 || keys["imp-1"] != secret1 || keys["imp-2"] != secret2 {
		t.Fatalf("import keyring verify set = %+v", keys)
	}
	// Revoke active -> active signing refuses fail-closed; old verify key remains.
	if err := kr.Revoke("imp-2"); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(krPath); err != nil {
		t.Fatal(err)
	}
	if kid, key := activeImportKey(); kid != "" || key != "" {
		t.Fatalf("revoked active import key must fail closed: %q", kid)
	}
	keys = importHMACKeys()
	if len(keys) != 1 || keys["imp-1"] != secret1 {
		t.Fatalf("post-revoke verify set = %+v", keys)
	}
	// Corrupt keyring yields no keys (fail closed), not env fallback.
	t.Setenv("KUBONA_IMPORT_HMAC_KEY", "env-fallback-should-not-be-used-0123456789")
	if err := os.WriteFile(krPath, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if kid, key := activeImportKey(); kid != "" || key != "" {
		t.Fatalf("corrupt keyring must fail closed, got %q", kid)
	}
	if keys := importHMACKeys(); len(keys) != 0 {
		t.Fatalf("corrupt keyring verify set must be empty: %+v", keys)
	}
}
