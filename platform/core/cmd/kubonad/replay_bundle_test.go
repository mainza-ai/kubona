package main

// C-14 acceptance: `kubonad replay --bundle` verifies an offline artifact
// bundle with zero LLM/QPU work and rejects a tampered file.

import (
	"encoding/hex"
	"encoding/json"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"os"
	"path/filepath"
	"testing"
)

func TestReplayBundleOfflineCLI(t *testing.T) {
	dir := t.TempDir()
	content := []byte("deterministic artifact\n")
	if err := os.WriteFile(filepath.Join(dir, "artifact.txt"), content, 0o600); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	sum := kcrypto.HashSHA256(content)
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	pubHex := hex.EncodeToString(pub)
	payload := "kubona:manuscript_signoff:v1:ms_cli:lab_cli:" + hex.EncodeToString(sum[:])
	manifest := map[string]any{
		"manuscript_id":         "ms_cli",
		"manuscript_sha256":     hex.EncodeToString(sum[:]),
		"signoff_payload":       payload,
		"signoff_pubkey_hex":    pubHex,
		"signoff_signature_hex": hex.EncodeToString(kcrypto.Ed25519Sign(priv, []byte(payload))),
		"files":                 map[string]string{"artifact.txt": hex.EncodeToString(sum[:])},
	}
	raw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if code := runReplay([]string{"--bundle", dir, "--trusted-keys", pubHex}); code != 0 {
		t.Fatalf("clean bundle exit = %d, want 0", code)
	}
	if err := os.WriteFile(filepath.Join(dir, "artifact.txt"), []byte("tampered\n"), 0o600); err != nil {
		t.Fatalf("tamper: %v", err)
	}
	if code := runReplay([]string{"--bundle", dir, "--trusted-keys", pubHex}); code != 1 {
		t.Fatalf("tampered bundle exit = %d, want 1", code)
	}
}
