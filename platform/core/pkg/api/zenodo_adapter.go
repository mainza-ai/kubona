package api

// Opt-in external deposit adapter (E-05): local dry-run validation against
// DataCite 4.7 / Zenodo metadata rules, plus a sandbox-by-default Zenodo REST
// state machine (draft -> uploading -> uploaded -> published) that captures
// the DOI and seals every transition in the ledger. Disabled unless the
// operator explicitly configures KUBONA_ZENODO_ENABLED=1 + token; never auto-
// publishes during manuscript deposit staging.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

var (
	zenodoORCIDRE = regexp.MustCompile(`^https://orcid\.org/[0-9]{4}-[0-9]{4}-[0-9]{4}-[0-9]{3}[0-9X]$`)
	zenodoDateRE  = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

var zenodoUploadTypes = map[string]bool{
	"publication": true, "dataset": true, "image": true, "software": true,
	"lesson": true, "physicalobject": true, "other": true,
}

var zenodoAccessRights = map[string]bool{
	"open": true, "embargoed": true, "restricted": true, "closed": true,
}

type zenodoValidationError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// validateZenodoMetadata enforces the required Zenodo/DataCite fields. Returns
// structured errors and non-blocking warnings; never fabricates missing data.
func validateZenodoMetadata(meta map[string]any) (errors []zenodoValidationError, warnings []string) {
	errors = []zenodoValidationError{}
	warnings = []string{}
	addErr := func(field, code, msg string) {
		errors = append(errors, zenodoValidationError{Field: field, Code: code, Message: msg})
	}
	title, _ := meta["title"].(string)
	if strings.TrimSpace(title) == "" {
		addErr("title", "required", "title is required")
	} else if len([]rune(title)) > 1000 {
		addErr("title", "too_long", "title must be <= 1000 characters")
	}
	uploadType, _ := meta["upload_type"].(string)
	if strings.TrimSpace(uploadType) == "" {
		addErr("upload_type", "required", "upload_type is required (publication|dataset|image|software|...)")
	} else if !zenodoUploadTypes[strings.ToLower(strings.TrimSpace(uploadType))] {
		addErr("upload_type", "invalid_enum", "upload_type must be one of publication, dataset, image, software, lesson, physicalobject, other")
	}
	desc, _ := meta["description"].(string)
	if strings.TrimSpace(desc) == "" {
		addErr("description", "required", "description is required")
	}
	access, _ := meta["access_right"].(string)
	access = strings.ToLower(strings.TrimSpace(access))
	if access == "" {
		addErr("access_right", "required", "access_right is required (open|embargoed|restricted|closed)")
	} else if !zenodoAccessRights[access] {
		addErr("access_right", "invalid_enum", "access_right must be open, embargoed, restricted, or closed")
	}
	license, _ := meta["license"].(string)
	if strings.TrimSpace(license) == "" {
		if access == "" || access == "open" {
			addErr("license", "required", "license is required for open deposits")
		}
	}
	if rawDate, ok := meta["publication_date"]; ok && rawDate != nil {
		if date, ok := rawDate.(string); ok && strings.TrimSpace(date) != "" {
			if !zenodoDateRE.MatchString(strings.TrimSpace(date)) {
				addErr("publication_date", "invalid_date", "publication_date must be YYYY-MM-DD")
			} else if _, err := time.Parse("2006-01-02", strings.TrimSpace(date)); err != nil {
				addErr("publication_date", "invalid_date", "publication_date is not a valid calendar date")
			}
		}
	}

	creators, _ := meta["creators"].([]any)
	if len(creators) == 0 {
		if typed, ok := meta["creators"].([]map[string]any); ok && len(typed) > 0 {
			creators = make([]any, len(typed))
			for i, c := range typed {
				creators[i] = c
			}
		} else if typed, ok := meta["creators"].([]map[string]string); ok && len(typed) > 0 {
			creators = make([]any, len(typed))
			for i, c := range typed {
				creators[i] = c
			}
		}
	}
	if len(creators) == 0 {
		addErr("creators", "required", "creators is required (at least one named creator)")
	} else {
		hasORCID := false
		for i, raw := range creators {
			field := fmt.Sprintf("creators[%d]", i)
			c, ok := raw.(map[string]any)
			if !ok {
				// map[string]string conversion from tests/typed payloads
				if cs, ok2 := raw.(map[string]string); ok2 {
					c = map[string]any{}
					for k, v := range cs {
						c[k] = v
					}
				} else {
					addErr(field, "invalid_type", "creator entry must be an object")
					continue
				}
			}
			name, _ := c["name"].(string)
			if strings.TrimSpace(name) == "" {
				addErr(field+".name", "required", "creator name is required")
			}
			if rawORCID, ok := c["orcid"]; ok && rawORCID != nil {
				orcid, _ := rawORCID.(string)
				orcid = strings.TrimSpace(orcid)
				if orcid != "" {
					if !strings.HasPrefix(orcid, "https://orcid.org/") {
						orcid = "https://orcid.org/" + strings.TrimPrefix(orcid, "http://orcid.org/")
					}
					if !zenodoORCIDRE.MatchString(orcid) {
						addErr(field+".orcid", "invalid_orcid", "creator ORCID must match https://orcid.org/NNNN-NNNN-NNNN-NNNX")
					} else {
						hasORCID = true
					}
				}
			}
		}
		if !hasORCID {
			warnings = append(warnings, "creators: no ORCID declared (optional for Zenodo; recommended for FAIR attribution)")
		}
	}
	if rawRel, ok := meta["related_identifiers"]; ok && rawRel != nil {
		switch rel := rawRel.(type) {
		case []any:
			if len(rel) == 0 {
				warnings = append(warnings, "related_identifiers: empty (no related works declared)")
			}
			for i, item := range rel {
				field := fmt.Sprintf("related_identifiers[%d]", i)
				m, ok := item.(map[string]any)
				if !ok {
					addErr(field, "invalid_type", "related_identifier must be an object with relation and identifier")
					continue
				}
				relName, _ := m["relation"].(string)
				ident, _ := m["identifier"].(string)
				if strings.TrimSpace(relName) == "" {
					addErr(field+".relation", "required", "related identifier relation is required (e.g. cites, isSupplementTo)")
				}
				if strings.TrimSpace(ident) == "" {
					addErr(field+".identifier", "required", "related identifier value is required (DOI/URL/arXiv)")
				}
			}
		case []map[string]any:
			for i, m := range rel {
				field := fmt.Sprintf("related_identifiers[%d]", i)
				if strings.TrimSpace(fmt.Sprint(m["relation"])) == "" || m["relation"] == nil {
					addErr(field+".relation", "required", "related identifier relation is required")
				}
				if strings.TrimSpace(fmt.Sprint(m["identifier"])) == "" || m["identifier"] == nil {
					addErr(field+".identifier", "required", "related identifier value is required")
				}
			}
		default:
			addErr("related_identifiers", "invalid_type", "related_identifiers must be an array")
		}
	} else {
		warnings = append(warnings, "related_identifiers: none supplied (optional; add related works when available)")
	}
	if kw, ok := meta["keywords"]; ok && kw != nil {
		if _, ok := kw.([]any); !ok {
			if _, ok2 := kw.([]string); !ok2 {
				addErr("keywords", "invalid_type", "keywords must be an array of strings")
			}
		}
	}
	return errors, warnings
}

func (s *Server) handleManuscriptDepositValidate(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "deposit validation is POST-only (dry run)", nil)
		return
	}
	tenant, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		WriteAPIError(w, "forbidden", "deposit validation requires authentication (operator bearer or signed-in lab admin)", nil)
		return
	}
	if tenant != "" {
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if err != nil {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256*1024)
	var req struct {
		Track    string         `json:"track"`
		Metadata map[string]any `json:"metadata"`
		Zenodo   map[string]any `json:"zenodo"`
	}
	raw, _ := io.ReadAll(r.Body)
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			WriteAPIError(w, "bad_request", "invalid deposit validation JSON: "+err.Error(), nil)
			return
		}
	}
	meta := req.Metadata
	source := "request_metadata"
	if meta == nil {
		meta = req.Zenodo
	}
	if meta == nil {
		source = "stored_.zenodo.json"
		if rawMeta, _, gerr := s.ledger.GetManuscriptArtifact(sessionID, id, ".zenodo.json"); gerr == nil && len(rawMeta) > 0 {
			if jerr := json.Unmarshal(rawMeta, &meta); jerr != nil {
				WriteAPIError(w, "deposit_validation_failed", "stored .zenodo.json is not valid JSON: "+jerr.Error(), map[string]any{
					"valid": false, "errors": []zenodoValidationError{{Field: ".zenodo.json", Code: "invalid_json", Message: jerr.Error()}},
					"warnings": []string{},
				})
				return
			}
		}
	}
	if meta == nil {
		track := strings.TrimSpace(req.Track)
		if track == "" {
			track = inferManuscriptTrack(ms)
		}
		meta = buildZenodoMetadata(ms, track)
		source = "derived_from_manuscript"
	}
	errs, warns := validateZenodoMetadata(meta)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             len(errs) == 0,
		"valid":          len(errs) == 0,
		"dry_run":        true,
		"schema":         "kubona.zenodo.validate/v1",
		"datacite_rules": "4.7",
		"source":         source,
		"manuscript_id":  id,
		"session_id":     sessionID,
		"metadata":       meta,
		"errors":         errs,
		"warnings":       warns,
		"error_count":    len(errs),
		"warning_count":  len(warns),
	})
}

type zenodoConfig struct {
	Enabled   bool
	Token     string
	BaseURL   string
	Sandbox   bool
	Timeout   time.Duration
	UserAgent string
}

func zenodoAdapterConfig() (zenodoConfig, error) {
	cfg := zenodoConfig{
		Enabled:   envTruthy("KUBONA_ZENODO_ENABLED"),
		Token:     strings.TrimSpace(os.Getenv("KUBONA_ZENODO_TOKEN")),
		BaseURL:   strings.TrimRight(strings.TrimSpace(os.Getenv("KUBONA_ZENODO_BASE_URL")), "/"),
		Sandbox:   true,
		Timeout:   30 * time.Second,
		UserAgent: "Kubona/1.0 (external-deposit-adapter; opt-in)",
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://sandbox.zenodo.org"
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return cfg, fmt.Errorf("KUBONA_ZENODO_BASE_URL must be a valid http(s) URL")
	}
	host := strings.ToLower(u.Hostname())
	loopback := host == "127.0.0.1" || host == "localhost" || host == "::1"
	known := host == "sandbox.zenodo.org" || host == "zenodo.org"
	if !loopback && !known && !envTruthy("KUBONA_ZENODO_ALLOW_CUSTOM_HOST") {
		return cfg, fmt.Errorf("non-Zenodo host %q refused without KUBONA_ZENODO_ALLOW_CUSTOM_HOST=1", host)
	}
	if host == "zenodo.org" {
		if !envTruthy("KUBONA_ZENODO_PRODUCTION") {
			return cfg, fmt.Errorf("production zenodo.org refused unless KUBONA_ZENODO_PRODUCTION=1 is explicitly set (sandbox default)")
		}
		cfg.Sandbox = false
	}
	if !loopback {
		cfg.Sandbox = !strings.EqualFold(host, "zenodo.org")
	}
	if !cfg.Enabled {
		return cfg, fmt.Errorf("external deposit adapter disabled: set KUBONA_ZENODO_ENABLED=1 to opt in")
	}
	if cfg.Token == "" {
		return cfg, fmt.Errorf("KUBONA_ZENODO_TOKEN is required when the external deposit adapter is enabled")
	}
	return cfg, nil
}

type zenodoHTTPResponse struct {
	Status int
	Body   []byte
	JSON   map[string]any
}

func zenodoRequest(cfg zenodoConfig, method, path string, payload any, contentType string, rawBody []byte) (zenodoHTTPResponse, error) {
	endpoint := cfg.BaseURL + path
	var body io.Reader
	if rawBody != nil {
		body = bytes.NewReader(rawBody)
	} else if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return zenodoHTTPResponse{}, err
		}
		body = bytes.NewReader(raw)
		if contentType == "" {
			contentType = "application/json"
		}
	}
	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return zenodoHTTPResponse{}, err
	}
	req.Header.Set("User-Agent", cfg.UserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := &http.Client{Timeout: cfg.Timeout}
	resp, err := client.Do(req)
	if err != nil {
		return zenodoHTTPResponse{}, fmt.Errorf("zenodo request failed: %w", err)
	}
	defer resp.Body.Close()
	limits := io.LimitReader(resp.Body, 2*1024*1024)
	raw, rerr := io.ReadAll(limits)
	if rerr != nil {
		return zenodoHTTPResponse{}, fmt.Errorf("zenodo response read failed: %w", rerr)
	}
	out := zenodoHTTPResponse{Status: resp.StatusCode, Body: raw}
	_ = json.Unmarshal(raw, &out.JSON)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out, fmt.Errorf("zenodo returned HTTP %d", resp.StatusCode)
	}
	return out, nil
}

func (s *Server) recordDepositState(sessionID string, payload map[string]any) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := kcrypto.HashSHA256(raw)
	payload["payload_sha256"] = hex.EncodeToString(sum[:])
	ev, err := s.ledger.AppendSignedEvent(sessionID, "manuscript_deposit_state", payload, s.signingKeyOrNil())
	if err != nil {
		return "", err
	}
	if ev == nil {
		return "", fmt.Errorf("deposit state ledger event was not recorded")
	}
	return ev.EntryHash, nil
}

func uploadZenodoFile(cfg zenodoConfig, links map[string]any, filename string, data []byte) error {
	bucket, _ := links["bucket"].(string)
	if bucket != "" {
		bucketURL := strings.TrimRight(bucket, "/")
		_, err := zenodoRequest(cfg, http.MethodPut, strings.TrimPrefix(bucketURL, cfg.BaseURL)+"/"+url.PathEscape(filename), nil, "application/octet-stream", data)
		if err != nil {
			return err
		}
		return nil
	}
	// Legacy files endpoint accepts multipart/form-data upload.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return err
	}
	if _, err := part.Write(data); err != nil {
		return err
	}
	if err := mw.Close(); err != nil {
		return err
	}
	_, err = zenodoRequest(cfg, http.MethodPost, "/api/deposit/depositions/files", nil, mw.FormDataContentType(), buf.Bytes())
	return err
}

// handleManuscriptDepositExecute runs the opt-in external deposit state
// machine. It requires the operator bearer, explicit confirmation, and an
// enabled adapter; retries replay the persisted deposit id (never double-publish).
func (s *Server) handleManuscriptDepositExecute(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "external deposit execute is POST-only", nil)
		return
	}
	if !s.hasExplicitOperatorBearer(r) {
		WriteAPIError(w, "forbidden", "external deposit execution requires the operator bearer (not a lab session)", nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if err != nil {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if s.isAirGapped() {
		WriteAPIError(w, "forbidden", "Sovereign Air-Gap active: external repository deposit refused", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var req struct {
		Confirm  bool           `json:"confirm"`
		Publish  bool           `json:"publish"`
		Track    string         `json:"track"`
		Metadata map[string]any `json:"metadata"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid deposit execute JSON: "+err.Error(), nil)
		return
	}
	if !req.Confirm {
		WriteAPIError(w, "bad_request", "explicit operator confirmation required: pass {\"confirm\":true} to execute the external deposit", nil)
		return
	}
	track := strings.TrimSpace(req.Track)
	if track == "" {
		track = inferManuscriptTrack(ms)
	}
	if !s.requirePublicationGate(w, sessionID, ms, track, "external deposit execute") {
		return
	}
	meta := req.Metadata
	if meta == nil {
		meta = buildZenodoMetadata(ms, track)
	}
	errs, warns := validateZenodoMetadata(meta)
	if len(errs) > 0 {
		WriteAPIError(w, "deposit_validation_failed", fmt.Sprintf("deposit metadata has %d validation error(s)", len(errs)), map[string]any{
			"errors": errs, "warnings": warns, "metadata": meta,
		})
		return
	}
	cfg, cfgErr := zenodoAdapterConfig()
	if cfgErr != nil {
		WriteAPIError(w, "deposit_not_configured", cfgErr.Error(), map[string]any{
			"required_env":                   []string{"KUBONA_ZENODO_ENABLED=1", "KUBONA_ZENODO_TOKEN", "optional KUBONA_ZENODO_BASE_URL (default sandbox.zenodo.org)"},
			"operator_confirmation_required": true,
		})
		return
	}

	latest, _ := s.ledger.GetLatestDepositState(sessionID, ms.ID, ms.ContentHash)
	state, _ := latest["state"].(string)
	depositID, _ := latest["deposit_id"].(string)
	doi, _ := latest["doi"].(string)
	recordURL, _ := latest["record_url"].(string)
	if state == "published" && depositID != "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "state": "published", "replayed": true, "already_published": true,
			"manuscript_id": ms.ID, "content_hash": ms.ContentHash, "deposit_id": depositID,
			"doi": doi, "record_url": recordURL, "sandbox": cfg.Sandbox,
			"ledger_receipt": latest["payload_sha256"], "no_new_upload": true,
		})
		return
	}
	links, _ := latest["links"].(map[string]any)
	fail := func(stage string, uerr error) {
		payload := map[string]any{
			"manuscript_id": ms.ID, "content_hash": ms.ContentHash, "build_hash": ms.BuildHash,
			"state": state, "deposit_id": depositID, "doi": doi, "record_url": recordURL,
			"stage_failed": stage, "last_error": uerr.Error(), "updated_at": time.Now().UTC().Format(time.RFC3339),
			"ledger_event_id": 0,
		}
		if links != nil {
			payload["links"] = links
		}
		hash, rerr := s.recordDepositState(sessionID, payload)
		if rerr != nil {
			WriteAPIError(w, "internal", "deposit state ledger event failed: "+rerr.Error(), nil)
			return
		}
		WriteAPIError(w, "deposit_upstream_failed", fmt.Sprintf("%s failed: %v", stage, uerr), map[string]any{
			"stage": stage, "deposit_id": depositID, "state": state,
			"ledger_receipt": hash, "retry_idempotent": true,
		})
	}

	// 1. draft: create the deposition only when none exists for this content hash.
	if depositID == "" {
		state = "draft"
		resp, rerr := zenodoRequest(cfg, http.MethodPost, "/api/deposit/depositions", map[string]any{"metadata": meta}, "", nil)
		if rerr != nil {
			fail("draft", rerr)
			return
		}
		if idVal, ok := resp.JSON["id"]; ok && idVal != nil {
			depositID = strings.TrimSpace(fmt.Sprint(idVal))
		}
		if depositID == "" {
			fail("draft", fmt.Errorf("zenodo response did not include a deposition id"))
			return
		}
		if l, ok := resp.JSON["links"].(map[string]any); ok {
			links = l
		} else {
			links = map[string]any{}
		}
		payload := map[string]any{
			"manuscript_id": ms.ID, "content_hash": ms.ContentHash, "build_hash": ms.BuildHash,
			"state": "draft", "deposit_id": depositID, "links": links,
			"updated_at": time.Now().UTC().Format(time.RFC3339),
		}
		if _, rerr := s.recordDepositState(sessionID, payload); rerr != nil {
			WriteAPIError(w, "internal", "deposit state ledger event failed: "+rerr.Error(), nil)
			return
		}
	}

	// 2. uploading -> uploaded: upload the metadata sidecar (bounded payload).
	if state != "uploaded" && state != "published" {
		state = "uploading"
		payload := map[string]any{
			"manuscript_id": ms.ID, "content_hash": ms.ContentHash, "build_hash": ms.BuildHash,
			"state": "uploading", "deposit_id": depositID, "links": links,
			"updated_at": time.Now().UTC().Format(time.RFC3339),
		}
		if _, rerr := s.recordDepositState(sessionID, payload); rerr != nil {
			WriteAPIError(w, "internal", "deposit state ledger event failed: "+rerr.Error(), nil)
			return
		}
		metaBytes, _ := json.MarshalIndent(meta, "", "  ")
		if uerr := uploadZenodoFile(cfg, links, ".zenodo.json", metaBytes); uerr != nil {
			fail("upload", uerr)
			return
		}
		// Also upload a lightweight manifest tying the manuscript content/build hashes.
		manifest := map[string]any{
			"schema":        "kubona.external_deposit_manifest/v1",
			"manuscript_id": ms.ID, "title": ms.Title, "content_hash": ms.ContentHash,
			"build_hash": ms.BuildHash, "artifact_count": len(ms.Artifacts),
			"artifacts": ms.Artifacts, "track": track,
		}
		manifestBytes, _ := json.MarshalIndent(manifest, "", "  ")
		if uerr := uploadZenodoFile(cfg, links, "kubona-manifest.json", manifestBytes); uerr != nil {
			fail("upload", uerr)
			return
		}
		state = "uploaded"
		payload = map[string]any{
			"manuscript_id": ms.ID, "content_hash": ms.ContentHash, "build_hash": ms.BuildHash,
			"state": "uploaded", "deposit_id": depositID, "links": links,
			"metadata_sha256": func() string {
				s := sha256.Sum256(metaBytes)
				return hex.EncodeToString(s[:])
			}(),
			"updated_at": time.Now().UTC().Format(time.RFC3339),
		}
		if _, rerr := s.recordDepositState(sessionID, payload); rerr != nil {
			WriteAPIError(w, "internal", "deposit state ledger event failed: "+rerr.Error(), nil)
			return
		}
	}

	// 3. published: only when explicitly requested; captures DOI + record URL.
	if req.Publish {
		resp, perr := zenodoRequest(cfg, http.MethodPost, "/api/deposit/depositions/"+url.PathEscape(depositID)+"/actions/publish", map[string]any{}, "", nil)
		if perr != nil {
			fail("publish", perr)
			return
		}
		doi, _ = resp.JSON["doi"].(string)
		recordURL, _ = resp.JSON["record_url"].(string)
		if doi == "" {
			if metaObj, ok := resp.JSON["metadata"].(map[string]any); ok {
				doi, _ = metaObj["doi"].(string)
			}
		}
		if recordURL == "" {
			if l, ok := resp.JSON["links"].(map[string]any); ok {
				recordURL, _ = l["record"].(string)
			}
		}
		if doi == "" {
			fail("publish", fmt.Errorf("zenodo publish response did not include a DOI"))
			return
		}
		state = "published"
		sum := sha256.Sum256(resp.Body)
		payload := map[string]any{
			"manuscript_id": ms.ID, "content_hash": ms.ContentHash, "build_hash": ms.BuildHash,
			"state": "published", "deposit_id": depositID, "doi": doi, "record_url": recordURL,
			"response_sha256": hex.EncodeToString(sum[:]), "links": links,
			"sandbox": cfg.Sandbox, "updated_at": time.Now().UTC().Format(time.RFC3339),
		}
		receipt, rerr := s.recordDepositState(sessionID, payload)
		if rerr != nil {
			WriteAPIError(w, "internal", "deposit publish state ledger event failed: "+rerr.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "state": "published", "replayed": false,
			"manuscript_id": ms.ID, "content_hash": ms.ContentHash, "build_hash": ms.BuildHash,
			"deposit_id": depositID, "doi": doi, "record_url": recordURL,
			"sandbox": cfg.Sandbox, "ledger_receipt": receipt,
			"metadata": meta, "warnings": warns,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "state": "uploaded", "replayed": false,
		"manuscript_id": ms.ID, "content_hash": ms.ContentHash, "build_hash": ms.BuildHash,
		"deposit_id": depositID, "doi": doi, "record_url": recordURL,
		"sandbox": cfg.Sandbox, "metadata": meta, "warnings": warns,
		"note": "uploaded but not published: call again with publish=true + confirm=true (idempotent, no re-create)",
	})
}

// Ensure ledger import is used even if helpers change.
var _ = ledger.ManuscriptDepositStateEvent
