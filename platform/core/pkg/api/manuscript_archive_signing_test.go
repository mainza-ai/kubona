package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/archivalsign"
)

func requireArchiveSignOpenSSL(t *testing.T) {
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

func generateArchiveTestKeys(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	paths := map[string]string{}
	for alg, name := range map[string]string{archivalsign.AlgMLDSA65: "mldsa.key", archivalsign.AlgSLHDSA128s: "slh.key"} {
		path := filepath.Join(dir, name)
		if out, err := exec.Command("openssl", "genpkey", "-algorithm", alg, "-out", path).CombinedOutput(); err != nil {
			t.Fatalf("genpkey %s: %v %s", alg, err, out)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		paths[alg] = path
	}
	return paths[archivalsign.AlgMLDSA65], paths[archivalsign.AlgSLHDSA128s]
}

func extractZipEntries(t *testing.T, body []byte, dir string) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("zip open: %v", err)
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, rerr := io.ReadAll(rc)
		_ = rc.Close()
		if rerr != nil {
			t.Fatal(rerr)
		}
		out[f.Name] = raw
		if dir != "" {
			target := filepath.Join(dir, filepath.FromSlash(f.Name))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out
}

func verifySignedArchive(t *testing.T, entries map[string][]byte, dir string) {
	t.Helper()
	manifest, ok := entries["archive-manifest.json"]
	if !ok {
		t.Fatal("missing archive-manifest.json")
	}
	bundleRaw, ok := entries["archive-signatures.json"]
	if !ok {
		t.Fatal("missing archive-signatures.json")
	}
	if _, err := archivalsign.VerifyManifest(dir, manifest); err != nil {
		t.Fatalf("manifest verification: %v", err)
	}
	var bundle archivalsign.Bundle
	if err := json.Unmarshal(bundleRaw, &bundle); err != nil {
		t.Fatalf("bundle JSON: %v", err)
	}
	if err := archivalsign.VerifyBundle(&bundle, manifest, nil); err != nil {
		t.Fatalf("bundle verification: %v", err)
	}
	if err := archivalsign.VerifyBundle(&bundle, append(append([]byte{}, manifest...), ' '), nil); err == nil {
		t.Fatal("mutated manifest must fail bundle verification")
	}
}

func TestROCrateZIPAndDepositBundleIncludeArchivalSignaturesWhenConfigured(t *testing.T) {
	requireArchiveSignOpenSSL(t)
	mlKey, slhKey := generateArchiveTestKeys(t)
	t.Setenv("KUBONA_ARCHIVAL_MLDSA_KEY", mlKey)
	t.Setenv("KUBONA_ARCHIVAL_SLHDSA_KEY", slhKey)
	t.Setenv("KUBONA_ARCHIVAL_KID", "archive-http-test")

	srv, sessionID, id := archiveFixture(t)
	ms, err := srv.ledger.GetManuscript(sessionID, id)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	srv.serveROCrateZIP(rec, sessionID, ms, map[string]any{"@context": "https://w3id.org/ro/crate/1.1/context"}, map[string]any{"@graph": []any{}}, map[string]any{"roles": []string{"writing"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("rocrate status = %d: %s", rec.Code, rec.Body.String())
	}
	dir := t.TempDir()
	entries := extractZipEntries(t, rec.Body.Bytes(), dir)
	if _, ok := entries["artifacts/main.tex"]; !ok {
		t.Fatal("rocrate artifact missing")
	}
	verifySignedArchive(t, entries, dir)

	// Deposit bundle endpoint gets the same signed sidecar.
	req := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sessionID+"/manuscripts/"+id+"/deposit/bundle.zip", nil)
	depRec := httptest.NewRecorder()
	srv.handleManuscriptDepositBundle(depRec, req, sessionID, id)
	if depRec.Code != http.StatusOK {
		t.Fatalf("deposit status = %d: %s", depRec.Code, depRec.Body.String())
	}
	dir2 := t.TempDir()
	entries2 := extractZipEntries(t, depRec.Body.Bytes(), dir2)
	verifySignedArchive(t, entries2, dir2)

	// Partial key configuration fails closed rather than silently skipping.
	t.Setenv("KUBONA_ARCHIVAL_SLHDSA_KEY", "")
	rec3 := httptest.NewRecorder()
	srv.serveROCrateZIP(rec3, sessionID, ms, map[string]any{"@context": "https://w3id.org/ro/crate/1.1/context"}, map[string]any{"@graph": []any{}}, map[string]any{"roles": []string{"writing"}})
	if rec3.Code == http.StatusOK {
		t.Fatal("partial archival key config must fail closed")
	}
}
