package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	maxBioCASBytes     = 10 * 1024 * 1024 // 10 MiB per stored structure
	maxBioFetchBytes   = 10 * 1024 * 1024 // 10 MiB per fetched structure
	maxBioPAEFetchByte = 20 * 1024 * 1024 // 20 MiB per fetched PAE matrix
)

var (
	bioSHA256RE   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	rcsbPDBIDRE   = regexp.MustCompile(`^[0-9][A-Za-z0-9]{3}$`)
	afdbUniProtRE = regexp.MustCompile(`^[A-Za-z0-9]{4,16}$`)
	// Deterministic dual-use biosecurity screening patterns for sequence-design payloads.
	bioDualUseRE = regexp.MustCompile(`(?i)\b(variola|ebola|marburg|lassa|smallpox|ricin|botulinum\s+neurotoxin|saxitoxin|anthrax|bacillus\s+anthracis|yersinia\s+pestis|francisella\s+tularensis|gain[\s-]+of[\s-]+function|aerosol\s+transmissibility|bioweapon)\b`)
)

// BioStructureMeta describes one content-addressed structure stored in the tenant CAS.
type BioStructureMeta struct {
	SHA256          string `json:"sha256"`
	TenantID        string `json:"tenant_id"`
	SessionID       string `json:"session_id,omitempty"`
	ID              string `json:"id"`
	Format          string `json:"format"`
	Source          string `json:"source,omitempty"`
	Accession       string `json:"accession,omitempty"`
	Bytes           int    `json:"bytes"`
	CompressedBytes int    `json:"compressed_bytes"`
	StoredAt        string `json:"stored_at"`
}

// BioConjectureTransition records one immutable state change in a conjecture's history.
type BioConjectureTransition struct {
	From                string `json:"from"`
	To                  string `json:"to"`
	At                  string `json:"at"`
	Actor               string `json:"actor,omitempty"`
	Note                string `json:"note,omitempty"`
	AssayProtocol       string `json:"assay_protocol,omitempty"`
	EvidenceHash        string `json:"evidence_hash,omitempty"`
	OperatorAttestation string `json:"operator_attestation,omitempty"`
}

// BioConjecture models a typed computational-to-experimental biological hypothesis.
// Status starts as "untested" and can only move to "supported_in_vitro" or
// "confirmed_in_vivo" with an explicit assay protocol, evidence hash, and attestation.
type BioConjecture struct {
	ID                     string                    `json:"id"`
	TenantID               string                    `json:"tenant_id"`
	SessionID              string                    `json:"session_id"`
	BioAlignJobID          string                    `json:"bio_align_job_id,omitempty"`
	Title                  string                    `json:"title"`
	Hypothesis             string                    `json:"hypothesis"`
	QueryID                string                    `json:"query_id,omitempty"`
	TargetID               string                    `json:"target_id,omitempty"`
	TMScore                *float64                  `json:"tm_score,omitempty"`
	LDDTCA                 *float64                  `json:"lddt_ca,omitempty"`
	Status                 string                    `json:"status"`
	Claimable              bool                      `json:"claimable"`
	ExperimentalValidation string                    `json:"experimental_validation"`
	BiosecurityScreen      string                    `json:"biosecurity_screen"`
	NullResultPreserved    bool                      `json:"null_result_preserved"`
	CreatedAt              string                    `json:"created_at"`
	UpdatedAt              string                    `json:"updated_at"`
	History                []BioConjectureTransition `json:"history"`
}

var (
	bioStoreMu     sync.Mutex
	bioHTTPClient  = &http.Client{Timeout: 20 * time.Second}
	bioRCSBBaseURL = "https://files.rcsb.org/download"
	bioAFDBBaseURL = "https://alphafold.ebi.ac.uk/files"
)

func bioTenantBucket(tenantID string) string {
	t := strings.TrimSpace(tenantID)
	if t == "" {
		t = "default"
	}
	sum := sha256.Sum256([]byte("kubona-bio-tenant-v1|" + t))
	return hex.EncodeToString(sum[:16])
}

func (s *Server) bioCASDir(tenantID string) string {
	return filepath.Join(kubonaStateDir(), "bio_cas", bioTenantBucket(tenantID))
}

func (s *Server) bioConjectureDir(tenantID string) string {
	return filepath.Join(kubonaStateDir(), "bio_conjectures", bioTenantBucket(tenantID))
}

func (s *Server) resolveBioTenant(w http.ResponseWriter, r *http.Request, sessionID string) (string, bool) {
	if strings.TrimSpace(sessionID) != "" {
		sess, ok := s.authorizeKnownSession(w, r, strings.TrimSpace(sessionID))
		if !ok {
			return "", false
		}
		return sess.TenantID, true
	}
	if hasNoCredentials(r) {
		if s.singleTenantStore() {
			return "default", true
		}
		WriteAPIError(w, "unauthorized", "multi-lab store: log in or present the operator token", nil)
		return "", false
	}
	tenant, ok := s.checkCallerAuth(w, r)
	if !ok {
		return "", false
	}
	if tenant == "" {
		return "default", true
	}
	return tenant, true
}

func decodeBioInputPayload(data, gzipB64 string, maxBytes int) ([]byte, error) {
	if strings.TrimSpace(gzipB64) != "" {
		rawGz, err := base64.StdEncoding.DecodeString(strings.TrimSpace(gzipB64))
		if err != nil {
			return nil, fmt.Errorf("gzip_b64 is not valid base64: %w", err)
		}
		if len(rawGz) > maxBytes {
			return nil, fmt.Errorf("gzip_b64 exceeds %d bytes", maxBytes)
		}
		zr, err := gzip.NewReader(bytes.NewReader(rawGz))
		if err != nil {
			return nil, fmt.Errorf("gzip_b64 is not a valid gzip stream: %w", err)
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, int64(maxBytes)+1))
		if err != nil {
			return nil, fmt.Errorf("gzip_b64 decompression failed: %w", err)
		}
		if len(out) > maxBytes {
			return nil, fmt.Errorf("decompressed structure exceeds %d bytes", maxBytes)
		}
		if len(bytes.TrimSpace(out)) == 0 {
			return nil, fmt.Errorf("decompressed structure is empty")
		}
		return out, nil
	}
	if strings.TrimSpace(data) == "" {
		return nil, fmt.Errorf("data or gzip_b64 must be non-empty")
	}
	b := []byte(data)
	if len(b) > maxBytes {
		return nil, fmt.Errorf("structure is %d bytes; limit is %d bytes", len(b), maxBytes)
	}
	return b, nil
}

func detectBioFormat(data []byte, hint string) string {
	h := strings.ToLower(strings.TrimSpace(hint))
	if h == "pdb" || h == "cif" || h == "mmcif" {
		if h == "cif" {
			return "mmcif"
		}
		return h
	}
	head := string(data)
	if len(head) > 4096 {
		head = head[:4096]
	}
	if strings.Contains(head, "_atom_site.") || strings.HasPrefix(strings.TrimSpace(head), "data_") {
		return "mmcif"
	}
	return "pdb"
}

func (s *Server) storeBioCAS(tenantID, sessionID, id, format, source, accession string, raw []byte) (BioStructureMeta, bool, error) {
	if len(raw) == 0 || len(raw) > maxBioCASBytes {
		return BioStructureMeta{}, false, fmt.Errorf("structure size %d out of range (1..%d)", len(raw), maxBioCASBytes)
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	dir := s.bioCASDir(tenantID)

	bioStoreMu.Lock()
	defer bioStoreMu.Unlock()

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return BioStructureMeta{}, false, err
	}
	blobPath := filepath.Join(dir, digest+".gz")
	metaPath := filepath.Join(dir, digest+".meta.json")
	if existingMetaBytes, err := os.ReadFile(metaPath); err == nil {
		var existing BioStructureMeta
		if json.Unmarshal(existingMetaBytes, &existing) == nil && existing.SHA256 == digest {
			return existing, true, nil
		}
	}

	var gzBuf bytes.Buffer
	zw := gzip.NewWriter(&gzBuf)
	if _, err := zw.Write(raw); err != nil {
		return BioStructureMeta{}, false, err
	}
	if err := zw.Close(); err != nil {
		return BioStructureMeta{}, false, err
	}
	compressed := gzBuf.Bytes()
	if err := os.WriteFile(blobPath, compressed, 0o600); err != nil {
		return BioStructureMeta{}, false, err
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		cleanID = digest[:12]
	}
	if len(cleanID) > 128 {
		cleanID = cleanID[:128]
	}
	meta := BioStructureMeta{
		SHA256:          digest,
		TenantID:        tenantID,
		SessionID:       strings.TrimSpace(sessionID),
		ID:              cleanID,
		Format:          detectBioFormat(raw, format),
		Source:          strings.TrimSpace(source),
		Accession:       strings.TrimSpace(accession),
		Bytes:           len(raw),
		CompressedBytes: len(compressed),
		StoredAt:        time.Now().UTC().Format(time.RFC3339),
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return BioStructureMeta{}, false, err
	}
	if err := os.WriteFile(metaPath, metaBytes, 0o600); err != nil {
		return BioStructureMeta{}, false, err
	}
	return meta, false, nil
}

func (s *Server) loadBioCAS(tenantID, digest string) (BioStructureMeta, []byte, error) {
	d := strings.ToLower(strings.TrimSpace(digest))
	if !bioSHA256RE.MatchString(d) {
		return BioStructureMeta{}, nil, fmt.Errorf("invalid structure sha256 digest")
	}
	dir := s.bioCASDir(tenantID)
	metaPath := filepath.Join(dir, d+".meta.json")
	blobPath := filepath.Join(dir, d+".gz")

	bioStoreMu.Lock()
	metaBytes, merr := os.ReadFile(metaPath)
	gzBytes, berr := os.ReadFile(blobPath)
	bioStoreMu.Unlock()

	if merr != nil || berr != nil {
		return BioStructureMeta{}, nil, os.ErrNotExist
	}
	var meta BioStructureMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return BioStructureMeta{}, nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return BioStructureMeta{}, nil, err
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, int64(maxBioCASBytes)+1))
	if err != nil {
		return BioStructureMeta{}, nil, err
	}
	return meta, raw, nil
}

// hydrateBioAlignStructureRefs resolves any structure_ref SHA-256 digests in a
// bio_align experiment spec from the caller's tenant-scoped CAS store before
// forwarding to the stateless Python bridge.
func (s *Server) hydrateBioAlignStructureRefs(tenantID string, spec map[string]any) error {
	hydrateOne := func(raw any, label string) error {
		m, ok := raw.(map[string]any)
		if !ok || m == nil {
			return nil
		}
		refStr, _ := m["structure_ref"].(string)
		refStr = strings.ToLower(strings.TrimSpace(refStr))
		if refStr == "" {
			return nil
		}
		if d, _ := m["data"].(string); strings.TrimSpace(d) != "" {
			return nil
		}
		meta, rawBytes, err := s.loadBioCAS(tenantID, refStr)
		if err != nil {
			return fmt.Errorf("%s.structure_ref %s not found in tenant structure store", label, refStr)
		}
		m["data"] = string(rawBytes)
		if fmtStr, _ := m["format"].(string); strings.TrimSpace(fmtStr) == "" {
			m["format"] = meta.Format
		}
		if idStr, _ := m["id"].(string); strings.TrimSpace(idStr) == "" {
			m["id"] = meta.ID
		}
		return nil
	}
	if err := hydrateOne(spec["query"], "query"); err != nil {
		return err
	}
	if err := hydrateOne(spec["target"], "target"); err != nil {
		return err
	}
	if targets, ok := spec["targets"].([]any); ok {
		for i, t := range targets {
			if err := hydrateOne(t, fmt.Sprintf("targets[%d]", i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// GET/POST /api/bio/structures — tenant-scoped content-addressed structure store.
func (s *Server) handleBioStructures(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
		tenantID, ok := s.resolveBioTenant(w, r, sessionID)
		if !ok {
			return
		}
		dir := s.bioCASDir(tenantID)
		bioStoreMu.Lock()
		entries, err := os.ReadDir(dir)
		bioStoreMu.Unlock()
		items := make([]BioStructureMeta, 0)
		if err == nil {
			for _, ent := range entries {
				if !strings.HasSuffix(ent.Name(), ".meta.json") {
					continue
				}
				raw, rerr := os.ReadFile(filepath.Join(dir, ent.Name()))
				if rerr != nil {
					continue
				}
				var m BioStructureMeta
				if json.Unmarshal(raw, &m) == nil {
					if sessionID != "" && m.SessionID != "" && m.SessionID != sessionID {
						continue
					}
					items = append(items, m)
				}
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i].StoredAt > items[j].StoredAt })
		writeJSON(w, http.StatusOK, map[string]any{
			"count":      len(items),
			"structures": items,
		})
	case http.MethodPost:
		if s.refuseIfDiskBlocked(w) {
			return
		}
		var req struct {
			SessionID string `json:"session_id"`
			ID        string `json:"id"`
			Format    string `json:"format"`
			Source    string `json:"source"`
			Accession string `json:"accession"`
			Data      string `json:"data"`
			GzipB64   string `json:"gzip_b64"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid structure upload body: "+err.Error(), nil)
			return
		}
		tenantID, ok := s.resolveBioTenant(w, r, req.SessionID)
		if !ok {
			return
		}
		raw, err := decodeBioInputPayload(req.Data, req.GzipB64, maxBioCASBytes)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		meta, dedup, err := s.storeBioCAS(tenantID, req.SessionID, req.ID, req.Format, req.Source, req.Accession, raw)
		if err != nil {
			WriteAPIError(w, "internal", "failed to store structure: "+err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"structure":    meta,
			"deduplicated": dedup,
		})
	default:
		WriteAPIError(w, "method_not_allowed", "GET or POST required", nil)
	}
}

// GET /api/bio/structures/{sha256} — fetch a stored structure from the tenant CAS.
func (s *Server) handleBioStructureByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "GET required", nil)
		return
	}
	digest := strings.TrimPrefix(r.URL.Path, "/api/bio/structures/")
	digest = strings.TrimSpace(strings.TrimSuffix(digest, "/"))
	if !bioSHA256RE.MatchString(digest) {
		WriteAPIError(w, "bad_request", "structure identifier must be a 64-character lowercase hex sha256", nil)
		return
	}
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	tenantID, ok := s.resolveBioTenant(w, r, sessionID)
	if !ok {
		return
	}
	meta, raw, err := s.loadBioCAS(tenantID, digest)
	if err != nil {
		WriteAPIError(w, "not_found", "structure not found in tenant store", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"structure": meta,
		"data":      string(raw),
	})
}

// POST /api/bio/fetch — opt-in, air-gap-gated RCSB PDB / AlphaFold DB fetch.
// Fails closed unless KUBONA_BIO_ALLOW_FETCH=1 and sovereign air-gap is off.
func (s *Server) handleBioFetch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	if s.isAirGapped() {
		WriteAPIError(w, "forbidden", "external PDB/AlphaFold fetch blocked by sovereign air-gap; upload structures locally instead", nil)
		return
	}
	if !envTruthyValue(os.Getenv("KUBONA_BIO_ALLOW_FETCH")) {
		WriteAPIError(w, "forbidden", "external PDB/AlphaFold fetch is disabled by default (fail-closed); set KUBONA_BIO_ALLOW_FETCH=1 to enable opt-in accession fetch", nil)
		return
	}
	var req struct {
		SessionID  string `json:"session_id"`
		Source     string `json:"source"`
		Accession  string `json:"accession"`
		Format     string `json:"format"`
		IncludePAE bool   `json:"include_pae"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid fetch request: "+err.Error(), nil)
		return
	}
	tenantID, ok := s.resolveBioTenant(w, r, req.SessionID)
	if !ok {
		return
	}
	source := strings.ToLower(strings.TrimSpace(req.Source))
	acc := strings.ToUpper(strings.TrimSpace(req.Accession))
	if source == "" {
		if rcsbPDBIDRE.MatchString(acc) {
			source = "rcsb"
		} else {
			source = "alphafold"
		}
	}

	var fetchURLs []string
	var paeURLs []string
	fmtHint := strings.ToLower(strings.TrimSpace(req.Format))
	switch source {
	case "rcsb", "pdb":
		source = "rcsb"
		if !rcsbPDBIDRE.MatchString(acc) {
			WriteAPIError(w, "bad_request", "RCSB PDB accession must match ^[0-9][A-Za-z0-9]{3}$ (e.g. 1MBO, 2OCJ)", nil)
			return
		}
		if fmtHint == "pdb" {
			fetchURLs = []string{fmt.Sprintf("%s/%s.pdb", bioRCSBBaseURL, acc)}
		} else {
			fmtHint = "mmcif"
			fetchURLs = []string{
				fmt.Sprintf("%s/%s.cif", bioRCSBBaseURL, acc),
				fmt.Sprintf("%s/%s.pdb", bioRCSBBaseURL, acc),
			}
		}
	case "alphafold", "afdb":
		source = "alphafold"
		if !afdbUniProtRE.MatchString(acc) {
			WriteAPIError(w, "bad_request", "AlphaFold DB UniProt accession must match ^[A-Za-z0-9]{4,16}$ (e.g. P04637, P00533)", nil)
			return
		}
		fmtHint = "pdb"
		fetchURLs = []string{
			fmt.Sprintf("%s/AF-%s-F1-model_v6.pdb", bioAFDBBaseURL, acc),
			fmt.Sprintf("%s/AF-%s-F1-model_v4.pdb", bioAFDBBaseURL, acc),
		}
		if req.IncludePAE {
			paeURLs = []string{
				fmt.Sprintf("%s/AF-%s-F1-predicted_aligned_error_v6.json", bioAFDBBaseURL, acc),
				fmt.Sprintf("%s/AF-%s-F1-predicted_aligned_error_v4.json", bioAFDBBaseURL, acc),
			}
		}
	default:
		WriteAPIError(w, "bad_request", "source must be 'rcsb' or 'alphafold'", nil)
		return
	}

	fetchOne := func(ctx context.Context, urls []string, capBytes int) ([]byte, string, error) {
		var lastErr error
		for _, u := range urls {
			hreq, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if err != nil {
				lastErr = err
				continue
			}
			hreq.Header.Set("User-Agent", "Kubona-BioAlign/2.0")
			resp, err := bioHTTPClient.Do(hreq)
			if err != nil {
				lastErr = err
				continue
			}
			body, rerr := io.ReadAll(io.LimitReader(resp.Body, int64(capBytes)+1))
			resp.Body.Close()
			if rerr != nil {
				lastErr = rerr
				continue
			}
			if resp.StatusCode != http.StatusOK {
				lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, u)
				continue
			}
			if len(body) > capBytes {
				return nil, u, fmt.Errorf("fetched payload exceeds %d bytes", capBytes)
			}
			if len(bytes.TrimSpace(body)) == 0 {
				lastErr = fmt.Errorf("empty response from %s", u)
				continue
			}
			return body, u, nil
		}
		return nil, "", lastErr
	}

	raw, resolvedURL, err := fetchOne(r.Context(), fetchURLs, maxBioFetchBytes)
	if err != nil {
		WriteAPIError(w, "bad_gateway", fmt.Sprintf("failed to fetch %s/%s: %v", source, acc, err), nil)
		return
	}
	meta, dedup, err := s.storeBioCAS(tenantID, req.SessionID, acc, fmtHint, source, acc, raw)
	if err != nil {
		WriteAPIError(w, "internal", "fetched structure could not be cached: "+err.Error(), nil)
		return
	}
	var paeJSON string
	if len(paeURLs) > 0 {
		if paeRaw, _, perr := fetchOne(r.Context(), paeURLs, maxBioPAEFetchByte); perr == nil {
			paeJSON = string(paeRaw)
		}
	}
	resp := map[string]any{
		"structure":    meta,
		"deduplicated": dedup,
		"resolved_url": resolvedURL,
		"data":         string(raw),
	}
	if paeJSON != "" {
		resp["pae_json"] = paeJSON
	}
	writeJSON(w, http.StatusOK, resp)
}

func screenBioDualUse(texts ...string) (bool, string) {
	for _, t := range texts {
		if m := bioDualUseRE.FindString(t); m != "" {
			return true, m
		}
	}
	return false, ""
}

func (s *Server) saveBioConjecture(c BioConjecture) error {
	dir := s.bioConjectureDir(c.TenantID)
	bioStoreMu.Lock()
	defer bioStoreMu.Unlock()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, c.ID+".json"), b, 0o600)
}

func (s *Server) loadBioConjecture(tenantID, id string) (BioConjecture, error) {
	cleanID := filepath.Base(strings.TrimSpace(id))
	if cleanID == "" || cleanID == "." || cleanID == ".." || strings.ContainsAny(cleanID, `/\`) {
		return BioConjecture{}, fmt.Errorf("invalid conjecture id")
	}
	bioStoreMu.Lock()
	raw, err := os.ReadFile(filepath.Join(s.bioConjectureDir(tenantID), cleanID+".json"))
	bioStoreMu.Unlock()
	if err != nil {
		return BioConjecture{}, err
	}
	var c BioConjecture
	if err := json.Unmarshal(raw, &c); err != nil {
		return BioConjecture{}, err
	}
	return c, nil
}

func (s *Server) listBioConjectures(tenantID, sessionID string) []BioConjecture {
	dir := s.bioConjectureDir(tenantID)
	bioStoreMu.Lock()
	entries, err := os.ReadDir(dir)
	bioStoreMu.Unlock()
	out := make([]BioConjecture, 0)
	if err != nil {
		return out
	}
	for _, ent := range entries {
		if !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(dir, ent.Name()))
		if rerr != nil {
			continue
		}
		var c BioConjecture
		if json.Unmarshal(raw, &c) == nil {
			if sessionID != "" && c.SessionID != sessionID {
				continue
			}
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

// GET/POST /api/bio/conjectures — typed biological conjecture lifecycle with
// immutable null-result preservation and deterministic dual-use screening.
func (s *Server) handleBioConjectures(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
		tenantID, ok := s.resolveBioTenant(w, r, sessionID)
		if !ok {
			return
		}
		items := s.listBioConjectures(tenantID, sessionID)
		writeJSON(w, http.StatusOK, map[string]any{
			"count":       len(items),
			"conjectures": items,
		})
	case http.MethodPost:
		if s.refuseIfDiskBlocked(w) {
			return
		}
		var req struct {
			SessionID        string   `json:"session_id"`
			BioAlignJobID    string   `json:"bio_align_job_id"`
			Title            string   `json:"title"`
			Hypothesis       string   `json:"hypothesis"`
			QueryID          string   `json:"query_id"`
			TargetID         string   `json:"target_id"`
			TMScore          *float64 `json:"tm_score"`
			LDDTCA           *float64 `json:"lddt_ca"`
			DesignedSequence string   `json:"designed_sequence"`
			Protocol         string   `json:"protocol"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid bio conjecture request: "+err.Error(), nil)
			return
		}
		if strings.TrimSpace(req.SessionID) == "" {
			WriteAPIError(w, "bad_request", "session_id is required", nil)
			return
		}
		if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Hypothesis) == "" {
			WriteAPIError(w, "bad_request", "title and hypothesis are required", nil)
			return
		}
		sess, ok := s.authorizeKnownSession(w, r, strings.TrimSpace(req.SessionID))
		if !ok {
			return
		}
		if flagged, hit := screenBioDualUse(req.Title, req.Hypothesis, req.DesignedSequence, req.Protocol); flagged {
			WriteAPIError(w, "forbidden", fmt.Sprintf("biosecurity dual-use screening blocked conjecture payload (matched restricted indicator %q)", hit), map[string]any{
				"biosecurity_screen": "flagged",
			})
			return
		}
		now := time.Now().UTC().Format(time.RFC3339)
		c := BioConjecture{
			ID:                     "bioc_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
			TenantID:               sess.TenantID,
			SessionID:              sess.ID,
			BioAlignJobID:          strings.TrimSpace(req.BioAlignJobID),
			Title:                  strings.TrimSpace(req.Title),
			Hypothesis:             strings.TrimSpace(req.Hypothesis),
			QueryID:                strings.TrimSpace(req.QueryID),
			TargetID:               strings.TrimSpace(req.TargetID),
			TMScore:                req.TMScore,
			LDDTCA:                 req.LDDTCA,
			Status:                 "untested",
			Claimable:              false,
			ExperimentalValidation: "not_assessed",
			BiosecurityScreen:      "passed",
			NullResultPreserved:    true,
			CreatedAt:              now,
			UpdatedAt:              now,
			History: []BioConjectureTransition{
				{From: "", To: "untested", At: now, Note: "Registered from computational BioAlign observation"},
			},
		}
		if err := s.saveBioConjecture(c); err != nil {
			WriteAPIError(w, "internal", "failed to save bio conjecture: "+err.Error(), nil)
			return
		}
		if s.ledger != nil {
			_ = s.ledger.AppendEvent(sess.ID, "bio_conjecture_created", map[string]any{
				"conjecture_id": c.ID, "bio_align_job_id": c.BioAlignJobID,
				"title": c.Title, "status": c.Status, "claimable": false,
			})
		}
		writeJSON(w, http.StatusCreated, map[string]any{"conjecture": c})
	default:
		WriteAPIError(w, "method_not_allowed", "GET or POST required", nil)
	}
}

// GET/PATCH /api/bio/conjectures/{id} — read or transition a biological conjecture.
// Promoting to supported_in_vitro or confirmed_in_vivo fails closed without an
// explicit assay_protocol, 64-hex evidence_hash, and operator_attestation.
func (s *Server) handleBioConjectureByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/bio/conjectures/")
	id = strings.TrimSpace(strings.TrimSuffix(id, "/"))
	if id == "" {
		WriteAPIError(w, "bad_request", "conjecture id is required", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
		tenantID, ok := s.resolveBioTenant(w, r, sessionID)
		if !ok {
			return
		}
		c, err := s.loadBioConjecture(tenantID, id)
		if err != nil {
			WriteAPIError(w, "not_found", "bio conjecture not found", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"conjecture": c})
	case http.MethodPatch:
		if s.refuseIfDiskBlocked(w) {
			return
		}
		var req struct {
			SessionID           string `json:"session_id"`
			Status              string `json:"status"`
			Note                string `json:"note"`
			AssayProtocol       string `json:"assay_protocol"`
			EvidenceHash        string `json:"evidence_hash"`
			OperatorAttestation string `json:"operator_attestation"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid transition request: "+err.Error(), nil)
			return
		}
		tenantID, ok := s.resolveBioTenant(w, r, req.SessionID)
		if !ok {
			return
		}
		c, err := s.loadBioConjecture(tenantID, id)
		if err != nil {
			WriteAPIError(w, "not_found", "bio conjecture not found", nil)
			return
		}
		if _, ok := s.authorizeKnownSession(w, r, c.SessionID); !ok {
			return
		}
		nextStatus := strings.ToLower(strings.TrimSpace(req.Status))
		switch nextStatus {
		case "untested", "in_progress", "supported_in_vitro", "refuted_in_vitro", "confirmed_in_vivo":
		default:
			WriteAPIError(w, "bad_request", "status must be one of untested, in_progress, supported_in_vitro, refuted_in_vitro, confirmed_in_vivo", nil)
			return
		}
		if nextStatus == "supported_in_vitro" || nextStatus == "confirmed_in_vivo" {
			if strings.TrimSpace(req.AssayProtocol) == "" ||
				!bioSHA256RE.MatchString(strings.ToLower(strings.TrimSpace(req.EvidenceHash))) ||
				strings.TrimSpace(req.OperatorAttestation) == "" {
				WriteAPIError(w, "bad_request", "promoting a biological conjecture to "+nextStatus+" requires non-empty assay_protocol, 64-hex evidence_hash, and operator_attestation (fail-closed)", nil)
				return
			}
		}
		if flagged, hit := screenBioDualUse(req.Note, req.AssayProtocol); flagged {
			WriteAPIError(w, "forbidden", fmt.Sprintf("biosecurity screening blocked transition payload (matched %q)", hit), nil)
			return
		}
		now := time.Now().UTC().Format(time.RFC3339)
		prev := c.Status
		c.Status = nextStatus
		c.UpdatedAt = now
		switch nextStatus {
		case "supported_in_vitro", "confirmed_in_vivo":
			c.ExperimentalValidation = nextStatus
		case "refuted_in_vitro":
			c.ExperimentalValidation = "refuted_in_vitro"
		case "in_progress":
			c.ExperimentalValidation = "in_progress"
		default:
			c.ExperimentalValidation = "not_assessed"
		}
		// BioAlign computational leads stay non-claimable until confirmed_in_vivo with signed evidence.
		c.Claimable = nextStatus == "confirmed_in_vivo"
		c.History = append(c.History, BioConjectureTransition{
			From:                prev,
			To:                  nextStatus,
			At:                  now,
			Note:                strings.TrimSpace(req.Note),
			AssayProtocol:       strings.TrimSpace(req.AssayProtocol),
			EvidenceHash:        strings.ToLower(strings.TrimSpace(req.EvidenceHash)),
			OperatorAttestation: strings.TrimSpace(req.OperatorAttestation),
		})
		if err := s.saveBioConjecture(c); err != nil {
			WriteAPIError(w, "internal", "failed to persist bio conjecture transition: "+err.Error(), nil)
			return
		}
		if s.ledger != nil {
			_ = s.ledger.AppendEvent(c.SessionID, "bio_conjecture_transition", map[string]any{
				"conjecture_id": c.ID, "from": prev, "to": nextStatus,
				"evidence_hash": strings.ToLower(strings.TrimSpace(req.EvidenceHash)),
				"claimable":     c.Claimable,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"conjecture": c})
	default:
		WriteAPIError(w, "method_not_allowed", "GET or PATCH required", nil)
	}
}
