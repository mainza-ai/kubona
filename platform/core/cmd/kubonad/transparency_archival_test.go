package main

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestTransparencyCheckpointSLHDSACosignAndPinnedAnchorVerify(t *testing.T) {
	requireArchivalCLIOpenSSL(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "transparency.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.AppendSignedEvent("s1", "chat_cleared", map[string]any{"n": 1}, priv); err != nil {
		t.Fatal(err)
	}
	l.Close()
	slhKey := filepath.Join(dir, "slh.key")
	if out, err := exec.Command("openssl", "genpkey", "-algorithm", "SLH-DSA-SHA2-128s", "-out", slhKey).CombinedOutput(); err != nil {
		t.Fatalf("genpkey: %v %s", err, out)
	}
	if err := os.Chmod(slhKey, 0o600); err != nil {
		t.Fatal(err)
	}
	slhPub := filepath.Join(dir, "slh.pub")
	if out, err := exec.Command("openssl", "pkey", "-in", slhKey, "-pubout", "-out", slhPub).CombinedOutput(); err != nil {
		t.Fatalf("pubout: %v %s", err, out)
	}
	t.Setenv("KUBONA_RESULT_SIGNING_KEY_HEX", hex.EncodeToString(priv.Seed()))
	t.Setenv("KUBONA_REVIEWER_PRIVKEY_HEX", "")
	t.Setenv("KUBONA_REVIEWER_PUBKEY_HEX", hex.EncodeToString(pub))
	anchor := filepath.Join(dir, "anchor.json")
	if code := runTransparency([]string{"--db", dbPath, "--checkpoint", "--slhdsa-key", slhKey, "--anchor-out", anchor}); code != 0 {
		t.Fatalf("checkpoint exit %d", code)
	}
	raw, err := os.ReadFile(anchor)
	if err != nil {
		t.Fatal(err)
	}
	var cp ledger.TransparencyCheckpoint
	if err := json.Unmarshal(raw, &cp); err != nil {
		t.Fatal(err)
	}
	if cp.SLHDSACosig == nil || cp.SLHDSACosig.Alg != "SLH-DSA-SHA2-128s" || cp.SLHDSACosig.Kid != cp.Kid {
		t.Fatalf("missing/invalid SLH-DSA cosig: %+v", cp.SLHDSACosig)
	}
	// Verify DB persisted the cosignature in the schema-35 column.
	l2, err := ledger.OpenLedgerReadOnly(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := l2.DB().QueryRow(`SELECT slhdsa_cosig_json FROM transparency_checkpoints ORDER BY id DESC LIMIT 1`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	l2.Close()
	if !strings.Contains(stored, "SLH-DSA-SHA2-128s") {
		t.Fatalf("checkpoint cosig not persisted: %q", stored)
	}
	if code := runTransparency([]string{"--db", dbPath, "--anchor-check", anchor, "--slhdsa-pub", slhPub}); code != 0 {
		t.Fatalf("anchor check pinned exit %d", code)
	}
	// Wrong pinned key must refuse.
	other := filepath.Join(dir, "other.key")
	if out, err := exec.Command("openssl", "genpkey", "-algorithm", "SLH-DSA-SHA2-128s", "-out", other).CombinedOutput(); err != nil {
		t.Fatalf("genpkey other: %v %s", err, out)
	}
	if err := os.Chmod(other, 0o600); err != nil {
		t.Fatal(err)
	}
	otherPub := filepath.Join(dir, "other.pub")
	if out, err := exec.Command("openssl", "pkey", "-in", other, "-pubout", "-out", otherPub).CombinedOutput(); err != nil {
		t.Fatalf("pubout other: %v %s", err, out)
	}
	if code := runTransparency([]string{"--db", dbPath, "--anchor-check", anchor, "--slhdsa-pub", otherPub}); code == 0 {
		t.Fatal("wrong pinned SLH-DSA public key must refuse")
	}
	// Tampered cosignature must refuse even without pinned key.
	cp.SLHDSACosig.SignatureB64 = "AAAA" + cp.SLHDSACosig.SignatureB64
	tampered, _ := json.MarshalIndent(&cp, "", "  ")
	tamperedAnchor := filepath.Join(dir, "tampered.json")
	if err := os.WriteFile(tamperedAnchor, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	if code := runTransparency([]string{"--db", dbPath, "--anchor-check", tamperedAnchor}); code == 0 {
		t.Fatal("tampered SLH-DSA cosignature must refuse")
	}
}
