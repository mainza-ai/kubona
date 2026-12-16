package api

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// Crypto posture + advisory audit report persistence.
//
// GET  /api/crypto/policy         public read: tracked crypto policy pack +
//                                 CBOM risk/coverage breakdown (no secrets).
// GET  /api/crypto/audit/reports  bearer: persisted audit report metadata +
//                                 the newest report (advisory findings).
// POST /api/crypto/audit/reports  bearer: store a scanner report produced by
//                                 scripts/crypto-audit-agent.py, optionally
//                                 dual-signature verified, and seal a signed
//                                 ledger event (crypto_audit_report).
//
// Reports are advisory only; this rail never executes scanned code and never
// accepts raw source content beyond what the deterministic scanner emitted.

const maxCryptoAuditReportBytes = 8 << 20
const maxStoredCryptoAuditReports = 50

type cryptoAuditMigTargets struct {
	ClassicalKeyExchangeDisallowedAfter string `json:"classical_key_exchange_disallowed_after"`
	ClassicalSignatureDisallowedAfter   string `json:"classical_signature_disallowed_after"`
	LegacyVerifySupportUntil            string `json:"legacy_verify_support_until"`
}

type cryptoPolicyPack struct {
	V                int                   `json:"v"`
	Type             string                `json:"type"`
	PolicyPath       string                `json:"policy_path"`
	PolicySHA256     string                `json:"policy_sha256"`
	Approved         map[string][]string   `json:"approved"`
	Forbidden        []string              `json:"forbidden"`
	MetadataRequired []string              `json:"metadata_required"`
	MigrationTargets cryptoAuditMigTargets `json:"migration_targets"`
}

type cryptoCBOMSummary struct {
	Available         bool              `json:"available"`
	Error             string            `json:"error,omitempty"`
	BOMFormat         string            `json:"bom_format,omitempty"`
	SpecVersion       string            `json:"spec_version,omitempty"`
	SerialNumber      string            `json:"serial_number,omitempty"`
	ComponentCount    int               `json:"component_count"`
	QuantumStatus     map[string]int    `json:"quantum_status"`
	AssetTypes        map[string]int    `json:"asset_types"`
	AlgorithmFamilies map[string]int    `json:"algorithm_families,omitempty"`
	Assets            []cryptoCBOMAsset `json:"assets"`
}

type cryptoCBOMAsset struct {
	Ref           string `json:"ref,omitempty"`
	Name          string `json:"name"`
	AssetType     string `json:"asset_type,omitempty"`
	Primitive     string `json:"primitive,omitempty"`
	QuantumStatus string `json:"quantum_status"`
}

type cryptoAuditSigner struct {
	Ed25519PubkeyHex string `json:"ed25519_pubkey_hex"`
	MLDSA65PubkeyHex string `json:"mldsa65_pubkey_hex"`
}

type cryptoAuditReportRequest struct {
	Report          json.RawMessage    `json:"report"`
	ReportCanonical string             `json:"report_canonical,omitempty"`
	Signature       json.RawMessage    `json:"signature,omitempty"`
	Signer          *cryptoAuditSigner `json:"signer,omitempty"`
}

type storedCryptoAuditReport struct {
	ReportID          string             `json:"report_id"`
	CreatedAt         string             `json:"created_at"`
	ReportSHA256      string             `json:"report_sha256"`
	Report            json.RawMessage    `json:"report"`
	Signature         json.RawMessage    `json:"signature,omitempty"`
	Signer            *cryptoAuditSigner `json:"signer,omitempty"`
	SignatureVerified bool               `json:"signature_verified"`
	SignatureKid      string             `json:"signature_kid,omitempty"`
	LedgerEventID     int64              `json:"ledger_event_id,omitempty"`
}

type cryptoAuditReportStore struct {
	V       int                       `json:"v"`
	Reports []storedCryptoAuditReport `json:"reports"`
}

// resolveCryptoContractPath resolves a tracked contract file from explicit
// override, KUBONA_CONTRACTS_DIR, container paths, or repo-relative paths.
func resolveCryptoContractPath(envName, filename string, extra ...string) string {
	candidates := []string{}
	if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
		candidates = append(candidates, v)
	}
	if dir := strings.TrimSpace(os.Getenv("KUBONA_CONTRACTS_DIR")); dir != "" {
		candidates = append(candidates, filepath.Join(dir, filename))
	}
	candidates = append(candidates, extra...)
	candidates = append(candidates,
		filepath.Join("/contracts", filename),
		filepath.Join("contracts", filename),
		filepath.Join("../contracts", filename),
		filepath.Join("../../contracts", filename),
		filepath.Join("platform/contracts", filename),
	)
	for _, p := range candidates {
		if p == "" {
			continue
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func loadCryptoPolicyPack() (*cryptoPolicyPack, error) {
	path := resolveCryptoContractPath("KUBONA_CRYPTO_POLICY_PATH", "crypto-policy.v1.json")
	if path == "" {
		return nil, fmt.Errorf("crypto policy pack not found (set KUBONA_CRYPTO_POLICY_PATH or KUBONA_CONTRACTS_DIR)")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("crypto policy pack unreadable: %w", err)
	}
	var pack cryptoPolicyPack
	if err := json.Unmarshal(raw, &pack); err != nil {
		return nil, fmt.Errorf("crypto policy pack malformed: %w", err)
	}
	if pack.V != 1 || pack.Type != "kubona.crypto-policy-pack" || pack.PolicySHA256 == "" {
		return nil, fmt.Errorf("unsupported crypto policy pack (v=%d type=%q)", pack.V, pack.Type)
	}
	return &pack, nil
}

func loadCryptoCBOMSummary() cryptoCBOMSummary {
	out := cryptoCBOMSummary{
		QuantumStatus:     map[string]int{},
		AssetTypes:        map[string]int{},
		AlgorithmFamilies: map[string]int{},
		Assets:            []cryptoCBOMAsset{},
	}
	path := resolveCryptoContractPath("KUBONA_CBOM_PATH", "kubona-cbom.cdx.json",
		filepath.Join("/contracts", "kubona-cbom.cdx.json"),
		filepath.Join("scripts", "cbom", "kubona-cbom.cdx.json"),
		filepath.Join("../../scripts/cbom", "kubona-cbom.cdx.json"),
		filepath.Join("../scripts/cbom", "kubona-cbom.cdx.json"),
	)
	if path == "" {
		out.Error = "CBOM not found (mount scripts/cbom/kubona-cbom.cdx.json or set KUBONA_CBOM_PATH)"
		return out
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		out.Error = "CBOM unreadable: " + err.Error()
		return out
	}
	var doc struct {
		BOMFormat    string `json:"bomFormat"`
		SpecVersion  string `json:"specVersion"`
		SerialNumber string `json:"serialNumber"`
		Components   []struct {
			BOMRef           string `json:"bom-ref"`
			Type             string `json:"type"`
			Name             string `json:"name"`
			CryptoProperties struct {
				AssetType           string `json:"assetType"`
				AlgorithmProperties struct {
					Primitive       string `json:"primitive"`
					AlgorithmFamily string `json:"algorithmFamily"`
				} `json:"algorithmProperties"`
			} `json:"cryptoProperties"`
			Properties []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"properties"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		out.Error = "CBOM malformed: " + err.Error()
		return out
	}
	out.Available = true
	out.BOMFormat = doc.BOMFormat
	out.SpecVersion = doc.SpecVersion
	out.SerialNumber = doc.SerialNumber
	out.ComponentCount = len(doc.Components)
	for _, c := range doc.Components {
		status := "unknown"
		for _, p := range c.Properties {
			if p.Name == "kubona:quantumStatus" && strings.TrimSpace(p.Value) != "" {
				status = strings.TrimSpace(p.Value)
				break
			}
		}
		assetType := c.CryptoProperties.AssetType
		if assetType == "" {
			assetType = c.Type
		}
		out.QuantumStatus[status]++
		if assetType != "" {
			out.AssetTypes[assetType]++
		}
		if fam := c.CryptoProperties.AlgorithmProperties.AlgorithmFamily; fam != "" {
			out.AlgorithmFamilies[fam]++
		}
		out.Assets = append(out.Assets, cryptoCBOMAsset{
			Ref: c.BOMRef, Name: c.Name, AssetType: assetType,
			Primitive:     c.CryptoProperties.AlgorithmProperties.Primitive,
			QuantumStatus: status,
		})
	}
	sort.Slice(out.Assets, func(i, j int) bool { return out.Assets[i].Name < out.Assets[j].Name })
	return out
}

func (s *Server) handleCryptoPolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		WriteAPIError(w, "method_not_allowed", "method not allowed", nil)
		return
	}
	pack, err := loadCryptoPolicyPack()
	if err != nil {
		WriteAPIError(w, "server_misconfigured", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"policy": pack,
		"cbom":   loadCryptoCBOMSummary(),
	})
}

func cryptoAuditReportsPath(s *Server) string {
	if p := strings.TrimSpace(os.Getenv("KUBONA_CRYPTO_AUDIT_REPORTS_PATH")); p != "" {
		return p
	}
	if s != nil && s.ledger != nil {
		if db := strings.TrimSpace(s.ledger.DBPath()); db != "" && db != ":memory:" && !strings.HasPrefix(db, "file::memory:") {
			return filepath.Join(filepath.Dir(db), "crypto_audit_reports.json")
		}
	}
	return ""
}

func loadCryptoAuditReportStore(path string) (cryptoAuditReportStore, error) {
	store := cryptoAuditReportStore{V: 1, Reports: []storedCryptoAuditReport{}}
	if path == "" {
		return store, nil
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return store, nil
	}
	if err != nil {
		return store, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return store, nil
	}
	if err := json.Unmarshal(raw, &store); err != nil {
		return store, fmt.Errorf("audit report store malformed: %w", err)
	}
	if store.V != 1 {
		return store, fmt.Errorf("unsupported audit report store version %d", store.V)
	}
	if store.Reports == nil {
		store.Reports = []storedCryptoAuditReport{}
	}
	return store, nil
}

func saveCryptoAuditReportStore(path string, store cryptoAuditReportStore) error {
	if path == "" {
		return fmt.Errorf("audit report store path unavailable")
	}
	raw, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".crypto-audit-reports-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return os.Chmod(path, 0o600)
}

type parsedCryptoAuditReport struct {
	ReportVersion int              `json:"report_version"`
	AdvisoryOnly  bool             `json:"advisory_only"`
	Tool          map[string]any   `json:"tool"`
	Input         map[string]any   `json:"input"`
	Summary       map[string]any   `json:"summary"`
	CBOMDiff      map[string]any   `json:"cbom_diff"`
	Findings      []map[string]any `json:"findings"`
	CoverageGaps  []string         `json:"coverage_gaps"`
}

func validateCryptoAuditReport(raw json.RawMessage) (*parsedCryptoAuditReport, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("report is required")
	}
	if len(raw) > maxCryptoAuditReportBytes {
		return nil, fmt.Errorf("report exceeds %d byte limit", maxCryptoAuditReportBytes)
	}
	var rep parsedCryptoAuditReport
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&rep); err != nil {
		return nil, fmt.Errorf("report is not valid JSON: %w", err)
	}
	if rep.ReportVersion != 1 {
		return nil, fmt.Errorf("report_version must be 1")
	}
	if !rep.AdvisoryOnly {
		return nil, fmt.Errorf("report must declare advisory_only=true: this rail accepts advisory scanner reports only")
	}
	if name, _ := rep.Tool["name"].(string); name != "kubona-crypto-audit" {
		return nil, fmt.Errorf("report tool.name must be kubona-crypto-audit")
	}
	if rep.Findings == nil {
		return nil, fmt.Errorf("report findings array is required")
	}
	if total, ok := intFromAny(rep.Summary["findings_total"]); !ok || total != len(rep.Findings) {
		return nil, fmt.Errorf("report summary.findings_total must equal len(findings)")
	}
	for i, f := range rep.Findings {
		for _, key := range []string{"id", "rule_id", "severity", "location", "remediation"} {
			if _, ok := f[key]; !ok {
				return nil, fmt.Errorf("finding[%d] missing %s", i, key)
			}
		}
		loc, ok := f["location"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("finding[%d].location must be an object", i)
		}
		if _, ok := loc["file"].(string); !ok {
			return nil, fmt.Errorf("finding[%d].location.file must be a string", i)
		}
	}
	return &rep, nil
}

func intFromAny(v any) (int, bool) {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	case float64:
		if math.Trunc(n) != n {
			return 0, false
		}
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

func reportSummaryNumbers(rep *parsedCryptoAuditReport) map[string]int {
	out := map[string]int{}
	for _, k := range []string{"critical", "high", "medium", "low", "info", "coverage_gaps", "scanned_files", "findings_total"} {
		if n, ok := intFromAny(rep.Summary[k]); ok {
			out[k] = n
		}
	}
	return out
}

func parseStoredCryptoAuditReport(entry storedCryptoAuditReport) map[string]any {
	out := map[string]any{
		"report_id":          entry.ReportID,
		"created_at":         entry.CreatedAt,
		"report_sha256":      entry.ReportSHA256,
		"signature_verified": entry.SignatureVerified,
		"signed":             len(entry.Signature) > 0 && entry.Signature[0] != 'n',
	}
	if entry.SignatureKid != "" {
		out["signature_kid"] = entry.SignatureKid
	}
	if entry.LedgerEventID > 0 {
		out["ledger_event_id"] = entry.LedgerEventID
	}
	var rep parsedCryptoAuditReport
	if err := json.Unmarshal(entry.Report, &rep); err == nil {
		out["summary"] = reportSummaryNumbers(&rep)
		out["tool"] = rep.Tool
		out["input"] = rep.Input
		out["cbom_diff"] = rep.CBOMDiff
		out["findings"] = rep.Findings
		out["coverage_gaps"] = rep.CoverageGaps
	}
	return out
}

func (s *Server) handleCryptoAuditReports(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleCryptoAuditReportsList(w, r)
	case http.MethodPost:
		s.handleCryptoAuditReportUpload(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		WriteAPIError(w, "method_not_allowed", "method not allowed", nil)
	}
}

func (s *Server) handleCryptoAuditReportsList(w http.ResponseWriter, r *http.Request) {
	path := cryptoAuditReportsPath(s)
	s.cryptoAuditMu.Lock()
	store, err := loadCryptoAuditReportStore(path)
	s.cryptoAuditMu.Unlock()
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	metas := make([]map[string]any, 0, len(store.Reports))
	for i := len(store.Reports) - 1; i >= 0; i-- {
		metas = append(metas, parseStoredCryptoAuditReport(store.Reports[i]))
	}
	var latest any
	if len(store.Reports) > 0 {
		latest = metas[0]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"reports": metas,
		"latest":  latest,
	})
}

func (s *Server) handleCryptoAuditReportUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxCryptoAuditReportBytes+1<<20)
	var req cryptoAuditReportRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid JSON request: "+err.Error(), nil)
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		WriteAPIError(w, "bad_request", "invalid JSON request: trailing data", nil)
		return
	}
	rep, err := validateCryptoAuditReport(req.Report)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}

	// Resolve canonical bytes (the exact signed representation when supplied).
	canonical := []byte(req.ReportCanonical)
	hasSignature := len(req.Signature) > 0 && strings.TrimSpace(string(req.Signature)) != "null"
	if hasSignature && len(canonical) == 0 {
		WriteAPIError(w, "bad_request", "report_canonical is required when signature is supplied", nil)
		return
	}
	if hasSignature {
		if req.Signer == nil || req.Signer.Ed25519PubkeyHex == "" || req.Signer.MLDSA65PubkeyHex == "" {
			WriteAPIError(w, "bad_request", "signer.ed25519_pubkey_hex and signer.mldsa65_pubkey_hex are required with signature", nil)
			return
		}
		var canonicalAny any
		if err := json.Unmarshal(canonical, &canonicalAny); err != nil {
			WriteAPIError(w, "bad_request", "report_canonical is not valid JSON: "+err.Error(), nil)
			return
		}
		var reportAny any
		if err := json.Unmarshal(req.Report, &reportAny); err != nil {
			WriteAPIError(w, "bad_request", "report is not valid JSON: "+err.Error(), nil)
			return
		}
		if !reflect.DeepEqual(canonicalAny, reportAny) {
			WriteAPIError(w, "bad_request", "report_canonical does not match report content", nil)
			return
		}
	}
	if len(canonical) == 0 {
		var anyDoc any
		if err := json.Unmarshal(req.Report, &anyDoc); err == nil {
			canonical, _ = json.Marshal(anyDoc)
		}
		if len(canonical) == 0 {
			canonical = req.Report
		}
	}
	digest := kcrypto.HashSHA256(canonical)
	reportSHA := kcrypto.HexEncode(digest[:])

	entry := storedCryptoAuditReport{
		ReportID:     "car_" + reportSHA[:16],
		CreatedAt:    time.Now().UTC().Format(time.RFC3339),
		ReportSHA256: reportSHA,
		Report:       append(json.RawMessage(nil), req.Report...),
		Signature:    append(json.RawMessage(nil), req.Signature...),
		Signer:       req.Signer,
	}
	if len(entry.Signature) == 0 || strings.TrimSpace(string(entry.Signature)) == "null" {
		entry.Signature = nil
	}
	if hasSignature {
		var env kcrypto.SignatureEnvelope
		if err := json.Unmarshal(req.Signature, &env); err != nil {
			WriteAPIError(w, "bad_request", "signature envelope malformed: "+err.Error(), nil)
			return
		}
		edRaw, err := kcrypto.HexDecode(req.Signer.Ed25519PubkeyHex)
		if err != nil {
			WriteAPIError(w, "bad_request", "signer.ed25519_pubkey_hex invalid: "+err.Error(), nil)
			return
		}
		mlRaw, err := kcrypto.HexDecode(req.Signer.MLDSA65PubkeyHex)
		if err != nil {
			WriteAPIError(w, "bad_request", "signer.mldsa65_pubkey_hex invalid: "+err.Error(), nil)
			return
		}
		if err := kcrypto.VerifyDualEnvelopeRaw(&env, canonical, edRaw, mlRaw); err != nil {
			WriteAPIError(w, "bad_request", "signature verification failed: "+err.Error(), nil)
			return
		}
		entry.SignatureVerified = true
		entry.SignatureKid = env.Kid
	}

	path := cryptoAuditReportsPath(s)
	// Idempotent: the same report digest returns the existing entry.
	s.cryptoAuditMu.Lock()
	defer s.cryptoAuditMu.Unlock()
	store, err := loadCryptoAuditReportStore(path)
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	for _, existing := range store.Reports {
		if existing.ReportSHA256 == entry.ReportSHA256 {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"dedup":  true,
				"report": parseStoredCryptoAuditReport(existing),
			})
			return
		}
	}

	sum := reportSummaryNumbers(rep)
	signedFlag := hasSignature && entry.SignatureVerified
	payload := map[string]any{
		"report_id":          entry.ReportID,
		"report_sha256":      entry.ReportSHA256,
		"findings_total":     sum["findings_total"],
		"critical":           sum["critical"],
		"high":               sum["high"],
		"medium":             sum["medium"],
		"low":                sum["low"],
		"coverage_gaps":      sum["coverage_gaps"],
		"advisory_only":      true,
		"signed":             signedFlag,
		"signature_verified": entry.SignatureVerified,
	}
	ledgerRec, lerr := s.ledger.AppendSignedEvent("global", "crypto_audit_report", payload, s.signingKeyOrNil())
	if lerr != nil {
		WriteAPIError(w, "internal", "ledger event failed: "+lerr.Error(), nil)
		return
	}
	entry.LedgerEventID = ledgerRec.ID
	store.Reports = append(store.Reports, entry)
	if len(store.Reports) > maxStoredCryptoAuditReports {
		store.Reports = store.Reports[len(store.Reports)-maxStoredCryptoAuditReports:]
	}
	if err := saveCryptoAuditReportStore(path, store); err != nil {
		WriteAPIError(w, "internal", "audit report store write failed: "+err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":           true,
		"report":       parseStoredCryptoAuditReport(entry),
		"ledger_event": ledgerRec.ID,
	})
}
