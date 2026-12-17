package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func setupCryptoAuditTestEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	policy := map[string]any{
		"v": 1, "type": "kubona.crypto-policy-pack",
		"policy_path":       "docs/crypto/CRYPTO_POLICY.md",
		"policy_sha256":     "sha256:abc123",
		"approved":          map[string]any{"signatures": []string{"Ed25519", "ML-DSA-65"}},
		"forbidden":         []string{"MD5", "SHA-1"},
		"metadata_required": []string{"v", "alg", "kid"},
		"migration_targets": map[string]any{"classical_signature_disallowed_after": "2030"},
	}
	raw, _ := json.Marshal(policy)
	policyPath := filepath.Join(dir, "crypto-policy.v1.json")
	if err := os.WriteFile(policyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cbom := map[string]any{
		"bomFormat": "CycloneDX", "specVersion": "1.7", "serialNumber": "urn:uuid:test",
		"components": []map[string]any{{
			"type": "cryptographic-asset", "bom-ref": "crypto-alg-ed25519", "name": "Ed25519",
			"cryptoProperties": map[string]any{
				"assetType":           "algorithm",
				"algorithmProperties": map[string]any{"primitive": "signature", "algorithmFamily": "EdDSA"},
			},
			"properties": []map[string]any{{"name": "kubona:quantumStatus", "value": "quantum-vulnerable"}},
		}},
	}
	cbomRaw, _ := json.Marshal(cbom)
	cbomPath := filepath.Join(dir, "kubona-cbom.cdx.json")
	if err := os.WriteFile(cbomPath, cbomRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_CRYPTO_POLICY_PATH", policyPath)
	t.Setenv("KUBONA_CBOM_PATH", cbomPath)
	t.Setenv("KUBONA_CRYPTO_AUDIT_REPORTS_PATH", filepath.Join(dir, "crypto_audit_reports.json"))
	t.Setenv("KUBONA_API_TOKEN", "test-token")
	return dir
}

func testAuditReport() map[string]any {
	return map[string]any{
		"report_version": 1,
		"advisory_only":  true,
		"tool": map[string]any{
			"name": "kubona-crypto-audit", "version": "0.1.0",
			"policy_sha256": "abc123", "cbom_sha256": "def456",
		},
		"input":   map[string]any{"path": "/tmp/fixture", "file_count": 1, "content_sha256": "aa"},
		"summary": map[string]any{"critical": 0, "high": 1, "medium": 0, "low": 0, "info": 0, "findings_total": 1, "coverage_gaps": 0, "scanned_files": 1},
		"cbom_diff": map[string]any{
			"discovered_algorithms": []string{"Ed25519"},
			"unregistered_in_cbom":  []string{},
		},
		"findings": []map[string]any{{
			"id": "CA-0001", "rule_id": "CA003", "rule": "signature.classical-only",
			"severity": "high", "location": map[string]any{"file": "app.go", "line": 7},
			"evidence": "ed25519.Verify(...)", "confidence": 0.9,
			"remediation": "Dual-sign with ML-DSA-65", "policy_ref": "docs/crypto/CRYPTO_POLICY.md",
		}},
		"coverage_gaps": []string{},
	}
}

func postAuditReport(t *testing.T, h http.Handler, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/crypto/audit/reports", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestCryptoPolicyAndAuditReportsAPI(t *testing.T) {
	setupCryptoAuditTestEnv(t)
	srv, l, cleanup := replanHookTestServer(t, filepath.Join(t.TempDir(), "crypto_audit.db"))
	defer cleanup()
	h := srv.Handler()

	// Public policy + CBOM posture read.
	req := httptest.NewRequest(http.MethodGet, "/api/crypto/policy", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("policy GET = %d: %s", w.Code, w.Body.String())
	}
	var policyResp struct {
		OK     bool           `json:"ok"`
		Policy map[string]any `json:"policy"`
		CBOM   struct {
			Available      bool           `json:"available"`
			ComponentCount int            `json:"component_count"`
			QuantumStatus  map[string]int `json:"quantum_status"`
		} `json:"cbom"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &policyResp); err != nil {
		t.Fatal(err)
	}
	if !policyResp.OK || !policyResp.CBOM.Available || policyResp.CBOM.ComponentCount != 1 ||
		policyResp.CBOM.QuantumStatus["quantum-vulnerable"] != 1 {
		t.Fatalf("unexpected policy/CBOM response: %s", w.Body.String())
	}
	var policyWire struct {
		CBOM struct {
			Assets []map[string]any `json:"assets"`
		} `json:"cbom"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &policyWire); err != nil || len(policyWire.CBOM.Assets) != 1 {
		t.Fatalf("decode CBOM assets: %v / %s", err, w.Body.String())
	}
	for _, key := range []string{"ref", "name", "asset_type", "primitive", "quantum_status"} {
		if _, present := policyWire.CBOM.Assets[0][key]; !present {
			t.Errorf("CBOM asset omitted stable contract field %q: %s", key, w.Body.String())
		}
	}

	// Reports require bearer auth.
	req = httptest.NewRequest(http.MethodGet, "/api/crypto/audit/reports", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth reports GET = %d, want 401", w.Code)
	}

	// Unsigned advisory report persists + seals a signed ledger event.
	report := testAuditReport()
	w = postAuditReport(t, h, "test-token", map[string]any{"report": report})
	if w.Code != http.StatusCreated {
		t.Fatalf("report POST = %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		OK     bool           `json:"ok"`
		Report map[string]any `json:"report"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if !created.OK || created.Report["signature_verified"] != false || created.Report["report_id"] == "" {
		t.Fatalf("unexpected created report: %s", w.Body.String())
	}
	if _, ok := created.Report["ledger_event_id"]; !ok {
		t.Fatalf("created report must include ledger event id: %s", w.Body.String())
	}

	// Duplicate content is idempotent (same digest -> dedup path).
	w = postAuditReport(t, h, "test-token", map[string]any{"report": report})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"dedup":true`) {
		t.Fatalf("duplicate report POST = %d: %s", w.Code, w.Body.String())
	}

	// GET list exposes latest findings.
	req = httptest.NewRequest(http.MethodGet, "/api/crypto/audit/reports", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "CA-0001") {
		t.Fatalf("reports GET = %d: %s", w.Code, w.Body.String())
	}

	// Dual-signed report: verification over exact canonical bytes succeeds.
	signedReport := testAuditReport()
	signedReport["input"].(map[string]any)["path"] = "/tmp/signed-fixture"
	canonical, _ := json.Marshal(signedReport)
	edPub, edPriv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	mlPriv, mlPub, err := kcrypto.GenerateMLDSA65Key()
	if err != nil {
		t.Fatal(err)
	}
	env, err := kcrypto.SignDual("kubona:crypto-audit-report:v1", canonical, "auditor-go", edPriv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	sigRaw, _ := json.Marshal(env)
	w = postAuditReport(t, h, "test-token", map[string]any{
		"report":           signedReport,
		"report_canonical": string(canonical),
		"signature":        json.RawMessage(sigRaw),
		"signer": map[string]any{
			"ed25519_pubkey_hex": kcrypto.HexEncode(edPub),
			"mldsa65_pubkey_hex": kcrypto.HexEncode(mlPub.Bytes()),
		},
	})
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"signature_verified":true`) {
		t.Fatalf("signed report POST = %d: %s", w.Code, w.Body.String())
	}

	// Tampered canonical content is refused (no ledger write).
	tampered := string(canonical) + " "
	w = postAuditReport(t, h, "test-token", map[string]any{
		"report":           signedReport,
		"report_canonical": tampered,
		"signature":        json.RawMessage(sigRaw),
		"signer": map[string]any{
			"ed25519_pubkey_hex": kcrypto.HexEncode(edPub),
			"mldsa65_pubkey_hex": kcrypto.HexEncode(mlPub.Bytes()),
		},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("tampered signed report = %d, want 400: %s", w.Code, w.Body.String())
	}

	// Invalid shape is refused.
	bad := testAuditReport()
	bad["advisory_only"] = false
	w = postAuditReport(t, h, "test-token", map[string]any{"report": bad})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("non-advisory report = %d, want 400", w.Code)
	}

	// Ledger event is signed and verified with the server reviewer key.
	faults, err := l.VerifyChainWithTrust("", []string{kcrypto.HexEncode(srv.signerPubKey)})
	if err != nil || len(faults) != 0 {
		t.Fatalf("ledger after audit report must verify: faults=%v err=%v", faults, err)
	}
}

func TestCryptoAuditSignedPythonReportVerifiesCrossLanguage(t *testing.T) {
	setupCryptoAuditTestEnv(t)
	srv, _, cleanup := replanHookTestServer(t, filepath.Join(t.TempDir(), "crypto_audit_cross.db"))
	defer cleanup()
	h := srv.Handler()
	raw, err := os.ReadFile(filepath.Join("testdata", "crypto_audit_python_signed.json"))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/crypto/audit/reports", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"signature_verified":true`) {
		t.Fatalf("cross-language signed report POST = %d: %s", w.Code, w.Body.String())
	}
}

func TestCryptoPolicyUnavailableCBOMEmitsStableContractFields(t *testing.T) {
	dir := t.TempDir()
	policy := map[string]any{
		"v": 1, "type": "kubona.crypto-policy-pack",
		"policy_path": "docs/crypto/CRYPTO_POLICY.md", "policy_sha256": "sha256:abc123",
		"approved":  map[string]any{"signatures": []string{"Ed25519"}},
		"forbidden": []string{"MD5"}, "metadata_required": []string{"v", "alg"},
		"migration_targets": map[string]any{"classical_signature_disallowed_after": "2030"},
	}
	raw, _ := json.Marshal(policy)
	policyPath := filepath.Join(dir, "crypto-policy.v1.json")
	if err := os.WriteFile(policyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_CRYPTO_POLICY_PATH", policyPath)
	t.Setenv("KUBONA_CBOM_PATH", filepath.Join(dir, "missing-cbom.cdx.json"))
	srv, _, cleanup := replanHookTestServer(t, filepath.Join(t.TempDir(), "crypto_contract.db"))
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/api/crypto/policy", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("policy GET = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		OK   bool           `json:"ok"`
		CBOM map[string]any `json:"cbom"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.CBOM["available"] != false {
		t.Fatalf("expected unavailable CBOM posture, got %s", w.Body.String())
	}
	for _, key := range []string{"available", "error", "bom_format", "spec_version", "serial_number", "component_count", "quantum_status", "asset_types", "assets"} {
		if _, present := resp.CBOM[key]; !present {
			t.Errorf("unavailable CBOM posture omitted required key %q: %s", key, w.Body.String())
		}
	}
	if assets, ok := resp.CBOM["assets"].([]any); !ok || len(assets) != 0 {
		t.Errorf("unavailable CBOM assets must be an empty array, got %#v", resp.CBOM["assets"])
	}
}
