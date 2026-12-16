package main

import (
	"encoding/hex"
	"encoding/json"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyArtifactManifest(t *testing.T) {
	dir := t.TempDir()
	runDir := filepath.Join(dir, "run_test_1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := []byte("shots=1000,errors=3\n")
	if err := os.WriteFile(filepath.Join(runDir, "counts.csv"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	fsum := kcrypto.HashSHA256(payload)
	mfBytes, _ := json.Marshal(runManifestFile{
		Files: map[string]string{"counts.csv": hex.EncodeToString(fsum[:])},
	})
	if err := os.WriteFile(filepath.Join(runDir, "manifest.json"), mfBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	msum := kcrypto.HashSHA256(mfBytes)
	wantHash := hex.EncodeToString(msum[:])

	// Empty hash means no manifest recorded (legacy compatible).
	if ok, status := verifyArtifactManifest(dir, "run_test_1", ""); !ok || status != "none_recorded" {
		t.Fatalf("empty hash expected ok/none_recorded, got %v/%s", ok, status)
	}
	// Valid manifest + matching artifact passes.
	if ok, status := verifyArtifactManifest(dir, "run_test_1", wantHash); !ok || status != "verified" {
		t.Fatalf("valid manifest expected ok/verified, got %v/%s", ok, status)
	}
	// Wrong manifest hash fails closed.
	if ok, status := verifyArtifactManifest(dir, "run_test_1", "deadbeef"); ok || status != "manifest_hash_mismatch" {
		t.Fatalf("wrong hash expected manifest_hash_mismatch, got %v/%s", ok, status)
	}
	// Tampered artifact file fails closed even with valid manifest hash.
	if err := os.WriteFile(filepath.Join(runDir, "counts.csv"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, status := verifyArtifactManifest(dir, "run_test_1", wantHash); ok || status != "artifact_hash_mismatch:counts.csv" {
		t.Fatalf("tampered artifact expected artifact_hash_mismatch, got %v/%s", ok, status)
	}
	// Missing manifest fails closed.
	if ok, status := verifyArtifactManifest(dir, "missing_run", wantHash); ok || status != "manifest_not_found" {
		t.Fatalf("missing manifest expected manifest_not_found, got %v/%s", ok, status)
	}
}
