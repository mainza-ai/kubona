package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/archivalsign"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func requireArchivalCLIOpenSSL(t *testing.T) {
	t.Helper()
	out, err := exec.Command("openssl", "list", "-signature-algorithms").CombinedOutput()
	if err != nil {
		t.Skipf("openssl unavailable: %v", err)
	}
	for _, alg := range []string{archivalsign.AlgMLDSA65, archivalsign.AlgSLHDSA128s} {
		if !strings.Contains(string(out), alg) {
			t.Skipf("openssl lacks %s", alg)
		}
	}
}

func TestManuscriptExportArchivalSignaturesAndOfflineVerify(t *testing.T) {
	requireArchivalCLIOpenSSL(t)
	dir := t.TempDir()
	mlKey := filepath.Join(dir, "mldsa.key")
	slhKey := filepath.Join(dir, "slh.key")
	for alg, path := range map[string]string{archivalsign.AlgMLDSA65: mlKey, archivalsign.AlgSLHDSA128s: slhKey} {
		if out, err := exec.Command("openssl", "genpkey", "-algorithm", alg, "-out", path).CombinedOutput(); err != nil {
			t.Fatalf("genpkey %s: %v %s", alg, err, out)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dbPath := filepath.Join(dir, "archive.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.CreateManuscript(&ledger.Manuscript{ID: "ms-a", SessionID: "s1", TenantID: "default", Title: "Archive", ContentHash: "h1"}); err != nil {
		t.Fatal(err)
	}
	if err := l.ReplaceManuscriptArtifacts("s1", "ms-a", "b1", map[string][]byte{"main.tex": []byte("\\section{Archive}")}); err != nil {
		t.Fatal(err)
	}
	l.Close()
	outDir := filepath.Join(dir, "export")
	if code := runManuscriptExport([]string{"--db", dbPath, "--session", "s1", "--out", outDir,
		"--mldsa-key", mlKey, "--slhdsa-key", slhKey, "--archival-kid", "archive-test"}); code != 0 {
		t.Fatalf("export exit %d", code)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(outDir, "archive-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	bundleRaw, err := os.ReadFile(filepath.Join(outDir, "archive-signatures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var bundle archivalsign.Bundle
	if err := json.Unmarshal(bundleRaw, &bundle); err != nil {
		t.Fatal(err)
	}
	if bundle.Kid != "archive-test" || len(bundle.Alg) != 2 {
		t.Fatalf("bundle: %+v", bundle)
	}
	mlPub := filepath.Join(dir, "mldsa.pub")
	slhPub := filepath.Join(dir, "slh.pub")
	if err := os.WriteFile(mlPub, []byte(bundle.PublicKeys[archivalsign.AlgMLDSA65]), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(slhPub, []byte(bundle.PublicKeys[archivalsign.AlgSLHDSA128s]), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := runArchiveVerify([]string{"--dir", outDir, "--mldsa-pub", mlPub, "--slhdsa-pub", slhPub}); code != 0 {
		t.Fatalf("verify pinned exit %d", code)
	}
	// Mutating manifest bytes must fail verification.
	if err := os.WriteFile(filepath.Join(outDir, "archive-manifest.json"), append(manifestBytes, ' '), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := runArchiveVerify([]string{"--dir", outDir}); code == 0 {
		t.Fatal("mutated manifest must fail archive verify")
	}
	// Restore manifest and mutate a file -> manifest verification fails.
	if err := os.WriteFile(filepath.Join(outDir, "archive-manifest.json"), manifestBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "ms-a", "artifacts", "main.tex"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := runArchiveVerify([]string{"--dir", outDir}); code == 0 {
		t.Fatal("tampered archive file must fail archive verify")
	}
	// Missing key flag pairing refuses export.
	if code := runManuscriptExport([]string{"--db", dbPath, "--session", "s1", "--out", filepath.Join(dir, "bad"),
		"--mldsa-key", mlKey}); code == 0 {
		t.Fatal("export with only ML-DSA key must refuse")
	}
}
