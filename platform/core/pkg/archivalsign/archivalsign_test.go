package archivalsign

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func requireArchivalOpenSSL(t *testing.T) {
	t.Helper()
	out, err := exec.Command("openssl", "list", "-signature-algorithms").CombinedOutput()
	if err != nil {
		t.Skipf("openssl CLI unavailable: %v", err)
	}
	for _, alg := range []string{AlgMLDSA65, AlgSLHDSA128s} {
		if !strings.Contains(string(out), alg) {
			t.Skipf("openssl lacks %s", alg)
		}
	}
}

func genKey(t *testing.T, dir, alg string) string {
	t.Helper()
	path := filepath.Join(dir, strings.ReplaceAll(strings.ToLower(alg), "-", "_")+".key")
	if out, err := exec.Command("openssl", "genpkey", "-algorithm", alg, "-out", path).CombinedOutput(); err != nil {
		t.Fatalf("genpkey %s: %v: %s", alg, err, out)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSignBundleAndVerifyWithPinnedKeys(t *testing.T) {
	requireArchivalOpenSSL(t)
	dir := t.TempDir()
	mlKey := genKey(t, dir, AlgMLDSA65)
	slhKey := genKey(t, dir, AlgSLHDSA128s)
	payload := []byte("canonical archival manifest bytes\n")
	b, err := SignBundle(payload, "archive-1", mlKey, slhKey)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if b.V != 1 || b.Type != BundleType || len(b.Alg) != 2 || b.Alg[0] != AlgMLDSA65 || b.Alg[1] != AlgSLHDSA128s {
		t.Fatalf("bundle metadata: %+v", b)
	}
	if !strings.HasPrefix(b.Digest, "sha256:") || b.Kid != "archive-1" || len(b.Signatures) != 2 || len(b.PublicKeys) != 2 {
		t.Fatalf("bundle incomplete: %+v", b)
	}
	if err := VerifyBundle(b, payload, nil); err != nil {
		t.Fatalf("verify embedded: %v", err)
	}
	pinned := map[string][]byte{
		AlgMLDSA65:    []byte(b.PublicKeys[AlgMLDSA65]),
		AlgSLHDSA128s: []byte(b.PublicKeys[AlgSLHDSA128s]),
	}
	if err := VerifyBundle(b, payload, pinned); err != nil {
		t.Fatalf("verify pinned: %v", err)
	}
	// Payload tamper.
	if err := VerifyBundle(b, []byte("tampered\n"), pinned); err == nil {
		t.Fatal("tampered payload must fail")
	}
	// Signature tamper on each algorithm.
	for _, alg := range b.Alg {
		bad := *b
		bad.Signatures = map[string]string{}
		for k, v := range b.Signatures {
			bad.Signatures[k] = v
		}
		bad.Signatures[alg] = "AAAA" + bad.Signatures[alg]
		if err := VerifyBundle(&bad, payload, nil); err == nil {
			t.Fatalf("tampered %s signature must fail", alg)
		}
	}
	// Wrong pinned key for SLH-DSA must fail.
	otherSlh := genKey(t, dir, AlgSLHDSA128s)
	pubPath := filepath.Join(dir, "other.pub")
	if out, err := exec.Command("openssl", "pkey", "-in", otherSlh, "-pubout", "-out", pubPath).CombinedOutput(); err != nil {
		t.Fatalf("pkey: %v %s", err, out)
	}
	otherPub, _ := os.ReadFile(pubPath)
	wrongPinned := map[string][]byte{
		AlgMLDSA65:    []byte(b.PublicKeys[AlgMLDSA65]),
		AlgSLHDSA128s: otherPub,
	}
	if err := VerifyBundle(b, payload, wrongPinned); err == nil {
		t.Fatal("wrong pinned SLH-DSA key must fail")
	}
	// Pinned key mismatch against embedded key must fail even if verification
	// would otherwise use PIN; embedded check is explicit.
	bad := *b
	bad.PublicKeys = map[string]string{}
	for k, v := range b.PublicKeys {
		bad.PublicKeys[k] = v
	}
	bad.PublicKeys[AlgSLHDSA128s] = string(otherPub)
	if err := VerifyBundle(&bad, payload, pinned); err == nil {
		t.Fatal("embedded/pinned mismatch must fail")
	}
}

func TestSignBundleRefusesWeakKeyPermissionsAndIncompleteAlgs(t *testing.T) {
	requireArchivalOpenSSL(t)
	dir := t.TempDir()
	mlKey := genKey(t, dir, AlgMLDSA65)
	slhKey := genKey(t, dir, AlgSLHDSA128s)
	if err := os.Chmod(mlKey, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SignBundle([]byte("x"), "k", mlKey, slhKey); err == nil || !strings.Contains(err.Error(), "unsafe permissions") {
		t.Fatalf("world-readable key must refuse: %v", err)
	}
	if _, err := SignBundle(nil, "k", mlKey, slhKey); err == nil {
		t.Fatal("empty payload must refuse")
	}
	if _, err := SignBundle([]byte("x"), "", mlKey, slhKey); err == nil {
		t.Fatal("empty kid must refuse")
	}
	bad := &Bundle{V: 1, Type: BundleType, Alg: []string{AlgMLDSA65}, Kid: "k", Digest: "sha256:x"}
	if err := VerifyBundle(bad, []byte("x"), nil); err == nil {
		t.Fatal("incomplete algorithm bundle must refuse")
	}
}

func TestManifestBuildVerifyAndTamper(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "artifacts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artifacts", "main.pdf"), []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "archive-signatures.json"), []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, m, err := BuildManifest(dir, "archive-manifest.json", "archive-signatures.json")
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}
	if len(m.Files) != 2 || m.Files[0].Path != "artifacts/main.pdf" || m.Files[1].Path != "metadata.json" {
		t.Fatalf("manifest files: %+v", m.Files)
	}
	if _, err := VerifyManifest(dir, raw); err != nil {
		t.Fatalf("verify manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artifacts", "main.pdf"), []byte("%PDF-tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyManifest(dir, raw); err == nil {
		t.Fatal("tampered file must fail manifest verification")
	}
	// Restore then test unsafe/traversal path and duplicate rejection.
	if err := os.WriteFile(filepath.Join(dir, "artifacts", "main.pdf"), []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	var tm Manifest
	if err := json.Unmarshal(raw, &tm); err != nil {
		t.Fatal(err)
	}
	tm.Files[0].Path = "../escape"
	badRaw, _ := json.Marshal(tm)
	if _, err := VerifyManifest(dir, badRaw); err == nil {
		t.Fatal("traversal path must refuse")
	}
	tm.Files[0].Path = "artifacts/main.pdf"
	tm.Files[1].Path = tm.Files[0].Path
	dupRaw, _ := json.Marshal(tm)
	if _, err := VerifyManifest(dir, dupRaw); err == nil {
		t.Fatal("duplicate manifest path must refuse")
	}
	// Symlinks are refused by manifest construction.
	if err := os.Symlink(filepath.Join(dir, "metadata.json"), filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := BuildManifest(dir); err == nil {
		t.Fatal("symlink must be refused in archive manifest")
	}
}
