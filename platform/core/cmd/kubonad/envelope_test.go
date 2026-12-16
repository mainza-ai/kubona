package main

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEnvelopeCLIRoundTripAndTamper(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBONA_SECRET_KEY", "abababababababababababababababababababababababababababababababab")
	priv := filepath.Join(dir, "backup.key.json")
	pub := filepath.Join(dir, "backup.recipients.json")
	if code := runEnvelope([]string{"keygen", "--kid", "backup-1", "--key-file", priv, "--recipients-file", pub}); code != 0 {
		t.Fatalf("keygen exit %d", code)
	}
	st, err := os.Stat(priv)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("private key perms = %v err=%v", st, err)
	}
	rawPriv, _ := os.ReadFile(priv)
	if bytes.Contains(rawPriv, []byte("x25519_seed")) {
		t.Fatal("private key seeds must be sealed, not plaintext")
	}
	plainPath := filepath.Join(dir, "plain.db")
	plain := make([]byte, 300*1024)
	if _, err := rand.Read(plain); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plainPath, plain, 0o600); err != nil {
		t.Fatal(err)
	}
	encPath := filepath.Join(dir, "plain.db.backup-20261216T000000Z.kbenv")
	if code := runEnvelope([]string{"encrypt", "--in", plainPath, "--out", encPath, "--recipients-file", pub, "--purpose", "backup"}); code != 0 {
		t.Fatalf("encrypt exit %d", code)
	}
	if code := runEnvelope([]string{"encrypt", "--in", plainPath, "--out", encPath, "--recipients-file", pub}); code == 0 {
		t.Fatal("encrypt must refuse overwriting output without --force")
	}
	outPath := filepath.Join(dir, "out.db")
	if code := runEnvelope([]string{"decrypt", "--in", encPath, "--out", outPath, "--key-file", priv}); code != 0 {
		t.Fatalf("decrypt exit %d", code)
	}
	got, _ := os.ReadFile(outPath)
	if !bytes.Equal(got, plain) {
		t.Fatal("decrypted payload differs")
	}
	// Wrong key refuses and does not install output.
	otherPriv := filepath.Join(dir, "other.key.json")
	otherPub := filepath.Join(dir, "other.recipients.json")
	if code := runEnvelope([]string{"keygen", "--kid", "backup-2", "--key-file", otherPriv, "--recipients-file", otherPub}); code != 0 {
		t.Fatalf("keygen2 exit %d", code)
	}
	badOut := filepath.Join(dir, "bad.db")
	if code := runEnvelope([]string{"decrypt", "--in", encPath, "--out", badOut, "--key-file", otherPriv}); code == 0 {
		t.Fatal("wrong key must refuse")
	}
	if _, err := os.Stat(badOut); !os.IsNotExist(err) {
		t.Fatal("failed decrypt must not leave output")
	}
	// Tampered envelope refuses (already covered in crypto tests; CLI wiring).
	raw, _ := os.ReadFile(encPath)
	idx := bytes.Index(raw, []byte("KUBONAENV2\n")) + 50
	raw[idx] ^= 0xFF
	if err := os.WriteFile(encPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if code := runEnvelope([]string{"decrypt", "--in", encPath, "--out", badOut, "--key-file", priv, "--force"}); code == 0 {
		t.Fatal("tampered envelope must refuse")
	}
	// Unsealed/unsafe private key permissions refuse.
	if err := os.Chmod(priv, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runEnvelope([]string{"decrypt", "--in", encPath, "--out", badOut, "--key-file", priv, "--force"}); code == 0 {
		t.Fatal("unsafe key permissions must refuse")
	}
}

func TestBackupStatusHybridEnvelopeAndDecryptVerify(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBONA_SECRET_KEY", "abababababababababababababababababababababababababababababababab")
	priv := filepath.Join(dir, "backup.key.json")
	pub := filepath.Join(dir, "backup.recipients.json")
	if code := runEnvelope([]string{"keygen", "--kid", "backup-1", "--key-file", priv, "--recipients-file", pub}); code != 0 {
		t.Fatalf("keygen exit %d", code)
	}
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("hybrid-backed-up-ledger"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format("20060102T150405Z")
	enc := filepath.Join(dir, "kubona.db.backup-"+now+".kbenv")
	if code := runEnvelope([]string{"encrypt", "--in", plain, "--out", enc, "--recipients-file", pub}); code != 0 {
		t.Fatalf("encrypt exit %d", code)
	}
	sum, _, err := fileSHA256(enc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(enc+".sha256", []byte(sum+"  "+filepath.Base(enc)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := inspectBackups(dir, 26*time.Hour)
	if !st.Fresh || !st.Encrypted || st.Format != "hybrid" || !st.Verified {
		t.Fatalf("hybrid status = %+v", st)
	}
	t.Setenv("KUBONA_BACKUP_REQUIRE_INTEGRITY", "1")
	if err := verifyNewestBackup(st, "", priv); err != nil {
		t.Fatalf("hybrid decrypt verify: %v", err)
	}
	if err := verifyNewestBackup(st, "", ""); err == nil {
		t.Fatal("hybrid decrypt verify without key file must refuse")
	}
}
