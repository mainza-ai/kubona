package api

// Publication pipeline HTTP surface (R1/R2/R5).
//
// Division of labour: this file owns identity, tenancy, persistence, evidence
// resolution against the ledger, and signoff. The Python bridge
// (ComposeManuscript) owns prose composition, peer review, and the LaTeX
// build; it never decides whether evidence is real.
//
// Invariants enforced here:
//   * a manuscript belongs to one session/tenant; cross-tenant reads 404;
//   * a draft is built from the stored campaign projection, never from a
//     client-supplied template of numbers;
//   * a build/re-review recomposes from the stored snapshot and refuses when
//     the resulting source hash differs from the signed content hash;
//   * signoff requires the operator bearer and signs the exact content hash;
//   * deposit staging requires an ACCEPT review and a valid, unexpired signoff.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/experimentresult"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/prov"
	"github.com/mainza-ai/kubona/core/pkg/safety"
	"github.com/mainza-ai/kubona/core/pkg/verify"
	pb "github.com/mainza-ai/kubona/core/proto"
)

const (
	maxManuscriptBodyBytes = 16 * 1024 * 1024
	maxManuscriptFigures   = 8
	maxManuscriptExpiry    = 365 * 24 * time.Hour
)

var errManuscriptSourceChanged = errors.New("manuscript source changed since the draft was stored")

type manuscriptBridgeSection struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Latex string `json:"latex"`
}

type manuscriptBridgeResponse struct {
	OK               bool                       `json:"ok"`
	ErrorCode        string                     `json:"error_code"`
	Error            string                     `json:"error"`
	ManuscriptID     string                     `json:"manuscript_id"`
	Title            string                     `json:"title"`
	Abstract         string                     `json:"abstract"`
	Sections         []manuscriptBridgeSection  `json:"sections"`
	Bibtex           string                     `json:"bibtex"`
	FigureSHA        map[string]string          `json:"figure_sha256"`
	GeneratedFigures []map[string]any           `json:"generated_figures,omitempty"`
	Citations        []manuscriptCiteIn         `json:"citations"`
	Review           json.RawMessage            `json:"review"`
	Build            *manuscriptBridgeBuildMeta `json:"build"`
}

type manuscriptBridgeBuildMeta struct {
	BuildHash string `json:"build_hash"`
	PDFSHA256 string `json:"pdf_sha256"`
	Log       string `json:"log"`
}

// manuscriptRequest is the bridge JSON contract (not the HTTP body).
type manuscriptRequest struct {
	ManuscriptID      string            `json:"manuscript_id"`
	Title             string            `json:"title,omitempty"`
	SessionTitle      string            `json:"session_title,omitempty"`
	Subtitle          string            `json:"subtitle,omitempty"`
	DocumentType      string            `json:"document_type,omitempty"`
	LayoutProfile     string            `json:"layout_profile,omitempty"`
	ReviewTrack       string            `json:"review_track,omitempty"`
	AutoFigures       *bool             `json:"auto_figures,omitempty"`
	Authors           []string          `json:"authors"`
	StructuredAuthors []map[string]any  `json:"structured_authors,omitempty"`
	Abstract          string            `json:"abstract,omitempty"`
	SectionOverrides  map[string]string `json:"section_overrides,omitempty"`
	TargetSystem      string            `json:"target_system"`
	Campaign          json.RawMessage   `json:"campaign"`
	Evidence          map[string]any    `json:"evidence"`
	Citations         []map[string]any  `json:"citations,omitempty"`
	Figures           []map[string]any  `json:"figures,omitempty"`
	CircuitSamples    map[string]string `json:"circuit_samples,omitempty"`
	Build             bool              `json:"build"`
	SourceDateEpoch   int64             `json:"source_date_epoch"`
}

type manuscriptCreateBody struct {
	RequestID          string               `json:"request_id"`
	Title              string               `json:"title"`
	Subtitle           string               `json:"subtitle,omitempty"`
	DocumentType       string               `json:"document_type,omitempty"`
	LayoutProfile      string               `json:"layout_profile,omitempty"`
	ReviewTrack        string               `json:"review_track,omitempty"`
	AutoFigures        *bool                `json:"auto_figures,omitempty"`
	Authors            []string             `json:"authors"`
	StructuredAuthors  []map[string]any     `json:"structured_authors,omitempty"`
	Abstract           string               `json:"abstract"`
	SectionOverrides   map[string]string    `json:"section_overrides,omitempty"`
	ParentManuscriptID string               `json:"parent_manuscript_id,omitempty"`
	EvidenceRefs       []string             `json:"evidence_refs"`
	ProofHash          string               `json:"proof_hash"`
	CitationDistance   *float64             `json:"citation_distance"`
	Citations          []manuscriptCiteIn   `json:"citations"`
	Figures            []manuscriptFigureIn `json:"figures"`
	Scholarly          map[string]any       `json:"scholarly,omitempty"`
	Build              bool                 `json:"build"`
}

type manuscriptCiteIn struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Authors  string `json:"authors"`
	Year     string `json:"year"`
	DOI      string `json:"doi"`
	ClaimID  string `json:"claim_id"`
	SourceID string `json:"source_id"`
	// D-25: accept server-emitted read-only field on round-trip PUT; ignored on write.
	Verified *bool `json:"verified,omitempty"`
}

type manuscriptFigureIn struct {
	Name       string `json:"name"`
	ContentB64 string `json:"content_b64"`
	Caption    string `json:"caption,omitempty"`
}

func (s *Server) handleManuscriptRoute(w http.ResponseWriter, r *http.Request, sessionID, rest string) {
	sess, ok := s.authorizeKnownSession(w, r, sessionID)
	if !ok {
		return
	}
	if sess == nil {
		WriteAPIError(w, "not_found", "unknown session", nil)
		return
	}
	rest = strings.Trim(rest, "/")
	switch {
	case rest == "":
		switch r.Method {
		case http.MethodGet:
			s.handleManuscriptList(w, r, sessionID)
		case http.MethodPost:
			s.handleManuscriptCreate(w, r, sessionID, sess.TenantID)
		default:
			WriteAPIError(w, "method_not_allowed", "manuscripts support GET and POST", nil)
		}
		return
	}
	if ap, ok := manuscriptArtifactPath(rest); ok {
		s.handleManuscriptArtifact(w, r, sessionID, ap.manuscriptID, ap.artifact)
		return
	}
	if strings.HasSuffix(rest, "/build") {
		s.handleManuscriptBuild(w, r, sessionID, strings.TrimSuffix(rest, "/build"))
		return
	}
	if strings.HasSuffix(rest, "/reviews") {
		s.handleManuscriptReviews(w, r, sessionID, strings.TrimSuffix(rest, "/reviews"))
		return
	}
	if strings.HasSuffix(rest, "/signoff") {
		s.handleManuscriptSignoff(w, r, sessionID, strings.TrimSuffix(rest, "/signoff"))
		return
	}
	if strings.HasSuffix(rest, "/deposit/validate") {
		s.handleManuscriptDepositValidate(w, r, sessionID, strings.TrimSuffix(rest, "/deposit/validate"))
		return
	}
	if strings.HasSuffix(rest, "/deposit/execute") {
		s.handleManuscriptDepositExecute(w, r, sessionID, strings.TrimSuffix(rest, "/deposit/execute"))
		return
	}
	if strings.HasSuffix(rest, "/detached-signature") {
		s.handleManuscriptDetachedSignature(w, r, sessionID, strings.TrimSuffix(rest, "/detached-signature"))
		return
	}
	if strings.HasSuffix(rest, "/verify-signature") {
		s.handleManuscriptVerifySignature(w, r, sessionID, strings.TrimSuffix(rest, "/verify-signature"))
		return
	}
	if strings.HasSuffix(rest, "/deposit/bundle.zip") {
		s.handleManuscriptDepositBundle(w, r, sessionID, strings.TrimSuffix(rest, "/deposit/bundle.zip"))
		return
	}
	if strings.HasSuffix(rest, "/deposit") {
		s.handleManuscriptDeposit(w, r, sessionID, strings.TrimSuffix(rest, "/deposit"))
		return
	}
	if strings.HasSuffix(rest, "/diff") {
		s.handleManuscriptDiff(w, r, sessionID, strings.TrimSuffix(rest, "/diff"))
		return
	}
	if strings.HasSuffix(rest, "/citations") {
		s.handleManuscriptCitations(w, r, sessionID, strings.TrimSuffix(rest, "/citations"))
		return
	}
	if strings.HasSuffix(rest, "/paperena") {
		s.handleManuscriptPaperena(w, r, sessionID, strings.TrimSuffix(rest, "/paperena"))
		return
	}
	if strings.HasSuffix(rest, "/venue-readiness") {
		s.handleManuscriptVenueReadiness(w, r, sessionID, strings.TrimSuffix(rest, "/venue-readiness"))
		return
	}
	if strings.HasSuffix(rest, "/rebuttal") {
		s.handleManuscriptRebuttal(w, r, sessionID, strings.TrimSuffix(rest, "/rebuttal"))
		return
	}
	if strings.HasSuffix(rest, "/verify-bundle") {
		s.handleManuscriptVerifyBundle(w, r, sessionID, strings.TrimSuffix(rest, "/verify-bundle"))
		return
	}
	if strings.HasSuffix(rest, "/verify") {
		s.handleManuscriptVerification(w, r, sessionID, strings.TrimSuffix(rest, "/verify"))
		return
	}
	if strings.HasSuffix(rest, "/completeness") {
		s.handleManuscriptCompleteness(w, r, sessionID, strings.TrimSuffix(rest, "/completeness"))
		return
	}
	if strings.HasSuffix(rest, "/export") {
		s.handleManuscriptExport(w, r, sessionID, strings.TrimSuffix(rest, "/export"))
		return
	}
	if idx := strings.Index(rest, "/annotations"); idx > 0 {
		mid := rest[:idx]
		tail := strings.TrimPrefix(rest[idx:], "/annotations")
		if strings.Contains(mid, "/") || (tail != "" && !strings.HasPrefix(tail, "/")) {
			WriteAPIError(w, "not_found", "unknown manuscript route", nil)
			return
		}
		s.handleManuscriptAnnotations(w, r, sessionID, mid, strings.TrimPrefix(tail, "/"))
		return
	}
	if strings.Contains(rest, "/") {
		WriteAPIError(w, "not_found", "unknown manuscript route", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.writeManuscriptDetail(w, sessionID, rest, http.StatusOK)
	case http.MethodPut:
		s.handleManuscriptUpdate(w, r, sessionID, rest)
	case http.MethodDelete:
		s.handleManuscriptDelete(w, r, sessionID, rest)
	default:
		WriteAPIError(w, "method_not_allowed", "manuscript detail supports GET, PUT (draft), DELETE", nil)
	}
}

type artifactPath struct {
	manuscriptID string
	artifact     string
}

// manuscriptArtifactPath recognises "<mid>/artifacts/<name>" where <name> may
// be a nested project path such as "sections/results.tex" or
// "figures/plot.png". Every segment is validated: no traversal, no absolute
// path, no empty segment. A flat-only parser silently 404'd the section
// sources the build advertises.
func manuscriptArtifactPath(rest string) (artifactPath, bool) {
	parts := strings.SplitN(rest, "/artifacts/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return artifactPath{}, false
	}
	mid, name := parts[0], parts[1]
	if strings.Contains(mid, "/") || strings.Contains(mid, ".") {
		return artifactPath{}, false
	}
	if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return artifactPath{}, false
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return artifactPath{}, false
		}
	}
	return artifactPath{manuscriptID: mid, artifact: name}, true
}

// manuscriptSubpath splits "<session>/manuscripts[/rest]" without matching a
// session whose id merely contains "manuscripts".
func manuscriptSubpath(id string) (sessionID, rest string, ok bool) {
	idx := strings.Index(id, "/manuscripts")
	if idx <= 0 {
		return "", "", false
	}
	sessionID = id[:idx]
	rest = strings.TrimPrefix(id[idx:], "/manuscripts")
	if rest != "" && !strings.HasPrefix(rest, "/") {
		return "", "", false
	}
	return sessionID, strings.TrimPrefix(rest, "/"), true
}

func (s *Server) handleManuscriptList(w http.ResponseWriter, r *http.Request, sessionID string) {
	limit, offset := 50, 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 200 {
		limit = 200
	}
	if raw := r.URL.Query().Get("offset"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			offset = n
		}
	}
	items, hasMore, err := s.ledger.ListManuscriptsPage(sessionID, limit, offset)
	if err != nil {
		WriteAPIError(w, "internal", "manuscript list failed", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"manuscripts": items, "limit": limit, "offset": offset, "has_more": hasMore,
	})
}

// manuscriptWorkAllowed paces the CPU-bound manuscript operations (compose,
// build, re-review). Reads and the operator's signoff/deposit are not paced.
func (s *Server) manuscriptWorkAllowed(w http.ResponseWriter, r *http.Request) bool {
	if s.manuscriptLimiter == nil || s.manuscriptLimiter.allow(clientKey(r)) {
		return true
	}
	WriteAPIError(w, "rate_limited", "manuscript compose/build is CPU-bound: back off before retrying", nil)
	return false
}

func (s *Server) handleManuscriptCreate(w http.ResponseWriter, r *http.Request, sessionID, tenantID string) {
	if !s.manuscriptWorkAllowed(w, r) {
		return
	}
	if blocked, reason := s.diskBlocked(); blocked {
		WriteAPIError(w, "storage_blocked", "storage is blocked: "+reason, nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxManuscriptBodyBytes)
	var body manuscriptCreateBody
	if err := decodeStrict(r, &body); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid manuscript request: %v", err), nil)
		return
	}
	if body.RequestID != "" {
		if err := ValidateRequestID(body.RequestID); err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		if existing, gerr := s.ledger.GetManuscriptByRequestID(sessionID, body.RequestID); gerr == nil {
			s.writeManuscriptDetail(w, sessionID, existing.ID, http.StatusOK)
			return
		} else if !errors.Is(gerr, ledger.ErrManuscriptNotFound) {
			WriteAPIError(w, "internal", "idempotency lookup failed", nil)
			return
		}
	}
	rawState, err := s.ledger.GetCampaignState(sessionID)
	if err != nil || len(rawState) == 0 {
		WriteAPIError(w, "campaign_missing", "no campaign projection exists for this session", nil)
		return
	}
	// N-02: hydrate the campaign snapshot with every completed experiment job
	// from the job ledger so deposited PDFs never omit settled measurements.
	rawState = s.enrichCampaignWithSettledJobs(sessionID, rawState)
	var campaign agents.CampaignState
	if err := json.Unmarshal(rawState, &campaign); err != nil {
		WriteAPIError(w, "campaign_invalid", "campaign projection is not decodable", nil)
		return
	}

	evidenceRefs := s.expandManuscriptPlanRefs(sessionID, body.EvidenceRefs, &campaign)
	resolved, unresolved := s.resolveManuscriptReceipts(&campaign, evidenceRefs)
	proofHash, proofOK := s.resolveManuscriptProof(sessionID, strings.TrimSpace(body.ProofHash))
	evidence := manuscriptEvidencePayload(resolved, unresolved, proofHash, proofOK)
	if len(body.Scholarly) > 0 {
		evidence["_scholarly"] = body.Scholarly
	}
	if body.CitationDistance != nil {
		if *body.CitationDistance < 0 || *body.CitationDistance > 100 {
			WriteAPIError(w, "bad_request", "citation_distance must be between 0 and 100", nil)
			return
		}
		evidence["citation_distance"] = *body.CitationDistance
	}
	// E-08 + AUD-03: saved bibliography entries join the composed references.bib
	// unless the caller already cited the same key, normalized DOI, arXiv ID, or title.
	if bibEntries, berr := s.listSessionBibliography(sessionID); berr == nil && len(bibEntries) > 0 {
		haveKey := map[string]bool{}
		haveDOI := map[string]bool{}
		haveArxiv := map[string]bool{}
		haveTitle := map[string]bool{}
		registerCite := func(c manuscriptCiteIn) {
			if k := strings.ToLower(strings.TrimSpace(c.Key)); k != "" {
				haveKey[k] = true
			}
			if d := normalizeCitationDOI(c.DOI); d != "" {
				haveDOI[d] = true
			}
			if a := extractCitationArxivID(c.Key, c.DOI, c.Title); a != "" {
				haveArxiv[a] = true
			}
			if t := normalizeCitationTitle(c.Title); t != "" {
				haveTitle[t] = true
			}
		}
		isDupCite := func(c manuscriptCiteIn) bool {
			if k := strings.ToLower(strings.TrimSpace(c.Key)); k != "" && haveKey[k] {
				return true
			}
			if d := normalizeCitationDOI(c.DOI); d != "" && haveDOI[d] {
				return true
			}
			if a := extractCitationArxivID(c.Key, c.DOI, c.Title); a != "" && haveArxiv[a] {
				return true
			}
			if t := normalizeCitationTitle(c.Title); t != "" && haveTitle[t] {
				return true
			}
			return false
		}
		for _, c := range body.Citations {
			registerCite(c)
		}
		for _, c := range bibliographyCitations(bibEntries) {
			if !isDupCite(c) {
				body.Citations = append(body.Citations, c)
				registerCite(c)
			}
		}
	}
	verifiedClaims := map[string]bool{}
	for _, c := range body.Citations {
		if c.ClaimID == "" {
			continue
		}
		claim, _, _, cerr := s.ledger.ClaimProvenance(sessionID, c.ClaimID)
		if cerr != nil || claim == nil {
			WriteAPIError(w, "bad_request",
				fmt.Sprintf("citation claim %q was not found in this session", c.ClaimID), nil)
			return
		}
		verifiedClaims[c.ClaimID] = true
	}
	citations := citePayload(body.Citations)
	figures, ok := figurePayload(w, body.Figures)
	if !ok {
		return
	}
	authors := cleanAuthors(body.Authors)
	if len(body.Authors) == 0 && len(body.StructuredAuthors) > 0 {
		derived := make([]string, 0, len(body.StructuredAuthors))
		for _, sa := range body.StructuredAuthors {
			if name, _ := sa["name"].(string); strings.TrimSpace(name) != "" {
				derived = append(derived, strings.TrimSpace(name))
			}
		}
		if len(derived) > 0 {
			authors = derived
		}
	}
	layoutProfile := strings.ToLower(strings.TrimSpace(body.LayoutProfile))
	if layoutProfile != "" && layoutProfile != "single" && layoutProfile != "twocolumn" {
		WriteAPIError(w, "bad_request", "layout_profile must be 'single' or 'twocolumn'", nil)
		return
	}
	reviewTrack := strings.ToLower(strings.TrimSpace(body.ReviewTrack))
	if reviewTrack == "" {
		reviewTrack = inferManuscriptReviewTrack(string(rawState), proofHash, len(resolved))
	}
	epoch := time.Now().UTC().Unix()
	id := newManuscriptID()

	req := manuscriptRequest{
		ManuscriptID:      id,
		Title:             strings.TrimSpace(body.Title),
		SessionTitle:      s.sessionTitleFor(sessionID),
		Subtitle:          strings.TrimSpace(body.Subtitle),
		DocumentType:      strings.TrimSpace(body.DocumentType),
		LayoutProfile:     layoutProfile,
		ReviewTrack:       reviewTrack,
		AutoFigures:       body.AutoFigures,
		Authors:           authors,
		StructuredAuthors: body.StructuredAuthors,
		Abstract:          strings.TrimSpace(body.Abstract),
		SectionOverrides:  body.SectionOverrides,
		TargetSystem:      campaign.TargetSystem,
		Campaign:          json.RawMessage(rawState),
		Evidence:          evidence,
		Citations:         citations,
		Figures:           figures,
		CircuitSamples:    s.collectRepresentativeCircuits(sessionID, string(rawState)),
		Build:             false,
		SourceDateEpoch:   epoch,
	}
	resp, _, err := s.callManuscriptBridge(r.Context(), req)
	if err != nil {
		writeBridgeUnavailable(w, "manuscript_compose", err.Error())
		return
	}
	if !resp.OK {
		WriteAPIError(w, manuscriptErrorCode(resp.ErrorCode), resp.Error, nil)
		return
	}

	// W4-01: merge bridge-generated auto-figures into the verified figure list
	// so Go cryptographically verifies every byte and persists them for build.
	if len(resp.GeneratedFigures) > 0 {
		haveFig := make(map[string]bool, len(figures))
		for _, f := range figures {
			if n, _ := f["name"].(string); n != "" {
				haveFig[n] = true
			}
		}
		for _, gf := range resp.GeneratedFigures {
			if n, _ := gf["name"].(string); n != "" && !haveFig[n] {
				figures = append(figures, gf)
				haveFig[n] = true
			}
		}
		req.Figures = figures
	}
	if err := verifyBridgeFigureHashes(figures, resp.FigureSHA); err != nil {
		WriteAPIError(w, bridgeErrorCode(err), err.Error(), nil)
		return
	}
	// W4-02 / P4-P5: persist composition options in evidence so storedManuscriptRequest
	// recomposes the exact same source and content_hash during build & re-review.
	if req.DocumentType != "" {
		evidence["_document_type"] = req.DocumentType
	}
	if req.Subtitle != "" {
		evidence["_subtitle"] = req.Subtitle
	}
	if req.LayoutProfile != "" {
		evidence["_layout_profile"] = req.LayoutProfile
	}
	if req.ReviewTrack != "" {
		evidence["_review_track"] = req.ReviewTrack
	}
	if len(req.StructuredAuthors) > 0 {
		evidence["_structured_authors"] = req.StructuredAuthors
	}
	if len(req.SectionOverrides) > 0 {
		evidence["_section_overrides"] = req.SectionOverrides
	}
	if parentID := strings.TrimSpace(body.ParentManuscriptID); parentID != "" {
		evidence["_parent_manuscript_id"] = parentID
	}
	evidence["_auto_figures"] = false
	// The bridge sanitizes and deduplicates BibTeX keys; store the effective
	// keys the PDF actually cites, not the caller's raw string.
	citationInput := body.Citations
	if len(resp.Citations) > 0 {
		citationInput = resp.Citations
	}
	storedCitations := manuscriptCitations(citationInput)
	for i := range storedCitations {
		storedCitations[i].Verified = storedCitations[i].ClaimID != "" && verifiedClaims[storedCitations[i].ClaimID]
	}
	hash := manuscriptContentHash(resp.Title, resp.Abstract, resp.Sections, storedCitations, figures, resp.FigureSHA)
	authorsJSON, _ := json.Marshal(authors)
	figuresJSON, _ := json.Marshal(figures)
	shaJSON, _ := json.Marshal(resp.FigureSHA)
	evidenceJSON, _ := json.Marshal(evidence)
	ms := &ledger.Manuscript{
		ID:              id,
		SessionID:       sessionID,
		TenantID:        tenantID,
		Title:           resp.Title,
		Abstract:        resp.Abstract,
		State:           ledger.ManuscriptStateDraft,
		RequestID:       body.RequestID,
		ContentHash:     hash,
		ReviewJSON:      nonEmptyJSON(resp.Review),
		CampaignJSON:    string(rawState),
		EvidenceJSON:    string(evidenceJSON),
		AuthorsJSON:     string(authorsJSON),
		FiguresJSON:     string(figuresJSON),
		FigureSHAJSON:   string(shaJSON),
		SourceDateEpoch: epoch,
		Sections:        manuscriptSections(resp.Sections),
		Citations:       storedCitations,
	}
	if err := s.ledger.CreateManuscript(ms); err != nil {
		// A concurrent create may have won the unique request-id index.
		if body.RequestID != "" {
			if existing, gerr := s.ledger.GetManuscriptByRequestID(sessionID, body.RequestID); gerr == nil {
				s.writeManuscriptDetail(w, sessionID, existing.ID, http.StatusOK)
				return
			}
		}
		WriteAPIError(w, "internal", "manuscript persistence failed: "+err.Error(), nil)
		return
	}
	if err := s.recordManuscriptEvent(sessionID, "manuscript_drafted", map[string]any{
		"manuscript_id": id, "content_hash": hash,
		"review": reviewRecommendation(ms.ReviewJSON),
	}); err != nil {
		WriteAPIError(w, "internal", "manuscript event failed: "+err.Error(), nil)
		return
	}
	s.recordManuscriptReview(sessionID, ms)

	if body.Build {
		if err := s.buildStoredManuscript(r.Context(), ms, false); err != nil {
			s.writeManuscriptError(w, err)
			return
		}
	}
	s.writeManuscriptDetail(w, sessionID, id, http.StatusCreated)
}

func (s *Server) writeManuscriptDetail(w http.ResponseWriter, sessionID, id string, status int) {
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	reviews, err := s.ledger.ListManuscriptReviews(id)
	if err != nil {
		WriteAPIError(w, "internal", "manuscript reviews read failed", nil)
		return
	}
	annotations, err := s.ledger.ListManuscriptAnnotations(sessionID, id)
	if err != nil {
		WriteAPIError(w, "internal", "manuscript annotations read failed", nil)
		return
	}
	open := 0
	for _, a := range annotations {
		if a.Status == ledger.AnnotationOpen {
			open++
		}
	}
	writeJSON(w, status, map[string]any{
		"manuscript":       manuscriptJSON(ms),
		"reviews":          reviews,
		"annotations":      annotations,
		"open_annotations": open,
	})
}

func manuscriptJSON(ms *ledger.Manuscript) map[string]any {
	sections := make([]map[string]any, 0, len(ms.Sections))
	for _, sec := range ms.Sections {
		sections = append(sections, map[string]any{
			"slug": sec.Slug, "title": sec.Title, "latex": sec.LaTeX, "position": sec.Position,
		})
	}
	citations := make([]map[string]any, 0, len(ms.Citations))
	for _, c := range ms.Citations {
		citations = append(citations, map[string]any{
			"key": c.Key, "title": c.Title, "authors": c.Authors, "year": c.Year, "doi": c.DOI,
			"claim_id": c.ClaimID, "source_id": c.SourceID, "verified": c.Verified,
		})
	}
	var authors []string
	if strings.TrimSpace(ms.AuthorsJSON) != "" {
		_ = json.Unmarshal([]byte(ms.AuthorsJSON), &authors)
	}
	if authors == nil {
		authors = []string{}
	}
	ev := parseManuscriptEvidence(ms.EvidenceJSON)
	docType, _ := ev["_document_type"].(string)
	subtitle, _ := ev["_subtitle"].(string)
	layoutProfile, _ := ev["_layout_profile"].(string)
	reviewTrack, _ := ev["_review_track"].(string)
	parentID, _ := ev["_parent_manuscript_id"].(string)
	scholarly, _ := ev["_scholarly"].(map[string]any)
	structuredAuthors, _ := ev["_structured_authors"].([]any)
	sectionOverrides, _ := ev["_section_overrides"].(map[string]any)

	out := map[string]any{
		"id":                   ms.ID,
		"session_id":           ms.SessionID,
		"title":                ms.Title,
		"subtitle":             subtitle,
		"document_type":        docType,
		"layout_profile":       layoutProfile,
		"review_track":         reviewTrack,
		"parent_manuscript_id": parentID,
		"authors":              authors,
		"structured_authors":   structuredAuthors,
		"scholarly":            scholarly,
		"section_overrides":    sectionOverrides,
		"abstract":             ms.Abstract,
		"state":                ms.State,
		"content_hash":         ms.ContentHash,
		"build_hash":           ms.BuildHash,
		"review":               json.RawMessage(nonEmptyJSON([]byte(ms.ReviewJSON))),
		"source_date_epoch":    ms.SourceDateEpoch,
		"created_at":           ms.CreatedAt,
		"updated_at":           ms.UpdatedAt,
		"sections":             sections,
		"citations":            citations,
		"artifacts":            ms.Artifacts,
	}
	if ms.Signoff != nil {
		out["signoff"] = signoffJSON(ms.Signoff)
	} else {
		out["signoff"] = nil
	}
	if strings.TrimSpace(ms.VerificationJSON) != "" {
		out["verification"] = json.RawMessage(ms.VerificationJSON)
	} else {
		out["verification"] = nil
	}
	return out
}

func (s *Server) handleManuscriptArtifact(w http.ResponseWriter, r *http.Request, sessionID, id, name string) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "artifact reads are GET-only", nil)
		return
	}
	if name == "main.pdf.sig" || name == "artifact-signatures.json" {
		ms, merr := s.ledger.GetManuscript(sessionID, id)
		if merr != nil {
			WriteAPIError(w, "not_found", "unknown manuscript", nil)
			return
		}
		sig, berr := s.buildDetachedArtifactSignature(sessionID, ms)
		if berr != nil {
			if strings.Contains(berr.Error(), "build_required") {
				WriteAPIError(w, "build_required", berr.Error(), nil)
				return
			}
			WriteAPIError(w, "reviewer_key_unconfigured", berr.Error(), nil)
			return
		}
		s.setFAIRSignpostingHeaders(w, sessionID, ms)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
		if name == "main.pdf.sig" {
			if _, psum, perr := s.ledger.GetManuscriptArtifact(sessionID, id, "main.pdf"); perr == nil {
				w.Header().Set("X-Kubona-Signed-Artifact", "main.pdf")
				w.Header().Set("X-Kubona-Signed-Artifact-SHA256", psum)
			}
		}
		writeJSON(w, http.StatusOK, sig)
		return
	}
	raw, sum, err := s.ledger.GetManuscriptArtifact(sessionID, id, name)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript artifact", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "artifact read failed: "+err.Error(), nil)
		return
	}
	w.Header().Set("Content-Type", manuscriptArtifactMIME(name))
	if ms, merr := s.ledger.GetManuscript(sessionID, id); merr == nil && ms != nil {
		s.setFAIRSignpostingHeaders(w, sessionID, ms)
		s.applyDetachedSignatureHeaders(w, sessionID, ms)
	}
	disp := "attachment"
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("disposition")), "inline") {
		disp = "inline"
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disp, name))
	w.Header().Set("X-Kubona-SHA256", sum)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) handleManuscriptBuild(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "build is POST-only", nil)
		return
	}
	if !s.manuscriptWorkAllowed(w, r) {
		return
	}
	if blocked, reason := s.diskBlocked(); blocked {
		WriteAPIError(w, "storage_blocked", "storage is blocked: "+reason, nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	if ms.State == ledger.ManuscriptStateSigned || ms.State == ledger.ManuscriptStateDepositReady || ms.Signoff != nil {
		WriteAPIError(w, "manuscript_immutable", "signed and deposit-ready manuscript artifacts are immutable; clone a revision to rebuild", nil)
		return
	}
	if len(ms.Sections) == 0 {
		WriteAPIError(w, "bad_request", "manuscript has no sections", nil)
		return
	}
	var buildReq struct {
		ResyncTemplate bool `json:"resync_template"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&buildReq)
	}
	if err := s.buildStoredManuscript(r.Context(), ms, buildReq.ResyncTemplate); err != nil {
		s.writeManuscriptError(w, err)
		return
	}
	s.writeManuscriptDetail(w, sessionID, id, http.StatusOK)
}

// buildStoredManuscript recomposes from the stored snapshot, refuses a
// changed source (unless resyncTemplate is explicitly requested on an unsigned
// draft), and installs the artifact set.
func (s *Server) buildStoredManuscript(ctx context.Context, ms *ledger.Manuscript, resyncTemplate bool) (err error) {
	started := time.Now()
	defer func() { s.observeManuscriptBuild(err, time.Since(started)) }()
	req, err := s.storedManuscriptRequest(ms, true)
	if err != nil {
		return err
	}
	resp, artifacts, err := s.callManuscriptBridge(ctx, req)
	if err != nil {
		return err
	}
	if !resp.OK {
		return &manuscriptRefusal{code: manuscriptErrorCode(resp.ErrorCode), message: resp.Error}
	}
	hash := manuscriptContentHash(resp.Title, resp.Abstract, resp.Sections, ms.Citations, req.Figures, resp.FigureSHA)
	if hash != ms.ContentHash {
		// Default stays strictly fail-closed so a drifted bridge cannot silently
		// mutate manuscript text. Only an explicit resync_template=true request
		// on an unsigned draft re-syncs stored sections and content hash (AUD-01).
		if resyncTemplate && ms.State == ledger.ManuscriptStateDraft && ms.Signoff == nil {
			ms.Title = resp.Title
			ms.Abstract = resp.Abstract
			ms.Sections = manuscriptSections(resp.Sections)
			ms.ContentHash = hash
			ms.ReviewJSON = nonEmptyJSON(resp.Review)
			if uerr := s.ledger.UpdateManuscriptDraft(ms); uerr != nil {
				return uerr
			}
		} else {
			return errManuscriptSourceChanged
		}
	}
	if resp.Build == nil {
		return &manuscriptRefusal{code: "build_failed", message: "bridge returned no build metadata"}
	}
	// Phase 1/3: stage QASM, counts, datasheet.json, jobs.csv, environment.json,
	// and completeness_report.json into ms.Artifacts for Zenodo + RO-Crate parity.
	s.attachSupplementArtifacts(ms.SessionID, ms, artifacts)
	if err := s.checkArtifactCeiling(ms, artifacts); err != nil {
		return err
	}
	if err := s.ledger.ReplaceManuscriptArtifacts(ms.SessionID, ms.ID, resp.Build.BuildHash, artifacts); err != nil {
		return err
	}
	if err := s.recordManuscriptEvent(ms.SessionID, "manuscript_built", map[string]any{
		"manuscript_id": ms.ID, "build_hash": resp.Build.BuildHash,
	}); err != nil {
		return err
	}
	// Auto-run verification-v1 right after building an unsigned manuscript so
	// every freshly built White Paper and Discovery Dossier immediately carries
	// its verified badge (BRW-15). Best-effort so transient verifier issues
	// never block a valid PDF build.
	if ms.Signoff == nil {
		if latest, lerr := s.ledger.GetManuscript(ms.SessionID, ms.ID); lerr == nil && latest != nil {
			if report, verr := s.verifyManuscript(ctx, ms.SessionID, latest); verr == nil {
				_ = s.ledger.SetManuscriptVerification(ms.SessionID, ms.ID, report.JSON())
				if len(report.Citations) > 0 {
					verifiedByKey := make(map[string]bool, len(report.Citations))
					for _, cf := range report.Citations {
						verifiedByKey[cf.Key] = cf.Status == verify.CitationVerifiedDOI || cf.Status == verify.CitationVerifiedTitle
					}
					_ = s.ledger.SetManuscriptCitationsVerified(ms.SessionID, ms.ID, verifiedByKey)
				}
			}
		}
	}
	return nil
}

func (s *Server) handleManuscriptReviews(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method == http.MethodGet {
		if _, err := s.ledger.GetManuscript(sessionID, id); errors.Is(err, ledger.ErrManuscriptNotFound) {
			WriteAPIError(w, "not_found", "unknown manuscript", nil)
			return
		} else if err != nil {
			WriteAPIError(w, "internal", "manuscript read failed", nil)
			return
		}
		reviews, err := s.ledger.ListManuscriptReviews(id)
		if err != nil {
			WriteAPIError(w, "internal", "review read failed", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"reviews": reviews})
		return
	}
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "reviews support GET and POST", nil)
		return
	}
	if !s.manuscriptWorkAllowed(w, r) {
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	req, err := s.storedManuscriptRequest(ms, false)
	if err != nil {
		WriteAPIError(w, "internal", "manuscript snapshot is unreadable", nil)
		return
	}
	resp, _, err := s.callManuscriptBridge(r.Context(), req)
	if err != nil {
		writeBridgeUnavailable(w, "manuscript_review", err.Error())
		return
	}
	if !resp.OK {
		WriteAPIError(w, manuscriptErrorCode(resp.ErrorCode), resp.Error, nil)
		return
	}
	if manuscriptContentHash(resp.Title, resp.Abstract, resp.Sections, ms.Citations, req.Figures, resp.FigureSHA) != ms.ContentHash {
		WriteAPIError(w, "source_changed", "the manuscript source changed; create a new draft", nil)
		return
	}
	if err := s.ledger.SetManuscriptReviewState(sessionID, id, nonEmptyJSON(resp.Review)); err != nil {
		WriteAPIError(w, "internal", "review state failed", nil)
		return
	}
	ms.ReviewJSON = nonEmptyJSON(resp.Review)
	s.recordManuscriptReview(sessionID, ms)
	if err := s.recordManuscriptEvent(sessionID, "manuscript_reviewed", map[string]any{
		"manuscript_id": id, "recommendation": reviewRecommendation(ms.ReviewJSON),
		"content_hash": ms.ContentHash,
	}); err != nil {
		WriteAPIError(w, "internal", "manuscript event failed: "+err.Error(), nil)
		return
	}
	s.writeManuscriptDetail(w, sessionID, id, http.StatusOK)
}

func (s *Server) handleManuscriptSignoff(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "signoff is POST-only", nil)
		return
	}
	// F-02: permit either the operator bearer (server reviewer key) OR an
	// authenticated lab admin of the manuscript's owning tenant signing with
	// their registered WebCrypto Ed25519 custody key bound to content_hash.
	tenant, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		WriteAPIError(w, "forbidden", "manuscript signoff requires authentication (operator bearer or signed-in lab admin)", nil)
		return
	}
	isOperator := tenant == ""
	signerPub, signerPriv, signerConfigured, signerErr := s.currentReviewerSigner()
	var sessTenant string
	if !isOperator {
		sess, ok := s.authorizeKnownSession(w, r, sessionID)
		if !ok {
			return
		}
		if sess != nil {
			sessTenant = sess.TenantID
		}
	}
	if isOperator && (signerErr != nil || (!signerConfigured && !ephemeralAllowed()) || len(signerPriv) == 0) {
		msg := "no commissioned reviewer key is configured"
		if signerErr != nil {
			msg = signerErr.Error()
		}
		WriteAPIError(w, "reviewer_key_unconfigured", msg, nil)
		return
	}
	var body struct {
		ContentHash           string                     `json:"content_hash"`
		Expiry                string                     `json:"expiry"`
		AcknowledgeUnverified bool                       `json:"acknowledge_unverified"`
		SignerPubkeyHex       string                     `json:"signer_pubkey_hex,omitempty"`
		SignatureHex          string                     `json:"signature_hex,omitempty"`
		Alg                   []string                   `json:"alg,omitempty"`
		Kid                   string                     `json:"kid,omitempty"`
		MLDSAPubkeyHex        string                     `json:"mldsa_pubkey_hex,omitempty"`
		DualSignature         *kcrypto.SignatureEnvelope `json:"dual_signature,omitempty"`
	}
	if err := decodeStrict(r, &body); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid signoff request: %v", err), nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	if body.ContentHash == "" || body.ContentHash != ms.ContentHash {
		WriteAPIError(w, "content_hash_mismatch", "signoff must name the manuscript's current content hash", nil)
		return
	}
	open, err := s.ledger.CountOpenAnnotations(sessionID, id)
	if err != nil {
		WriteAPIError(w, "internal", "annotation count failed", nil)
		return
	}
	if open > 0 {
		WriteAPIError(w, "annotations_open",
			fmt.Sprintf("%d open annotation(s) must be resolved before signoff", open), nil)
		return
	}
	// AG-5: verify against recorded evidence at the moment of signing. The
	// report is bound to this content hash and persisted before the gate.
	report, err := s.verifyManuscript(r.Context(), sessionID, ms)
	if err != nil {
		WriteAPIError(w, "internal", "verification failed: "+err.Error(), nil)
		return
	}
	if err := s.ledger.SetManuscriptVerification(sessionID, id, report.JSON()); err != nil {
		WriteAPIError(w, "internal", "verification persistence failed: "+err.Error(), nil)
		return
	}
	if report.Summary.Status == "blocked" {
		WriteAPIError(w, "evidence_verification_failed",
			fmt.Sprintf("%d finding(s) are unsupported by recorded evidence", report.Summary.Blocking),
			map[string]any{"summary": report.Summary, "findings": report.BlockingDetails()})
		return
	}
	if report.Summary.Status == "unverified" && !body.AcknowledgeUnverified {
		WriteAPIError(w, "verification_unavailable",
			"verification could not confirm every claim; pass acknowledge_unverified to sign anyway",
			map[string]any{"summary": report.Summary})
		return
	}
	// C-B + C-D: check scholarly metadata before signoff while the manuscript is
	// still in `reviewed` state (session-editable in Console), using the
	// dedicated HasSettledHardware helper.
	if verify.HasSettledHardware(ms.CampaignJSON) {
		if missing := verify.CheckScholarlyMetadata(ms.EvidenceJSON); len(missing) > 0 {
			WriteAPIError(w, "metadata_incomplete",
				"hardware manuscript signoff requires scholarly metadata: "+strings.Join(missing, ", "),
				map[string]any{"missing_fields": missing})
			return
		}
	}
	expiry, err := normalizeExpiry(body.Expiry)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	var pub, sigHex, kid, mlPubHex, dualJSON string
	if isOperator && strings.TrimSpace(body.SignatureHex) == "" {
		// M-P0-5: unify operator and lab-admin signoff payload to one canonical
		// domain-separated format so external verifiers need no split codepath.
		payload := canonicalManuscriptSignoffPayload(sessionID, id, ms.ContentHash, expiry)
		sig := kcrypto.Ed25519Sign(signerPriv, payload)
		pub = hex.EncodeToString(signerPub)
		sigHex = hex.EncodeToString(sig)
		mlPriv, derr := kcrypto.DeriveMLDSA65FromEd25519Seed(signerPriv.Seed())
		if derr != nil {
			WriteAPIError(w, "internal", "manuscript dual signer derivation failed: "+derr.Error(), nil)
			return
		}
		mlPubHex = strings.ToLower(hex.EncodeToString(mlPriv.PublicKey().Bytes()))
		kid = "ed25519:" + pub[:16]
		env, derr := kcrypto.SignDual(manuscriptSignoffDualDomain(mlPubHex), payload, kid, signerPriv, mlPriv)
		if derr != nil {
			WriteAPIError(w, "internal", "manuscript operator dual signing failed: "+derr.Error(), nil)
			return
		}
		rawEnv, merr := json.Marshal(env)
		if merr != nil {
			WriteAPIError(w, "internal", "manuscript operator dual signature encoding failed", nil)
			return
		}
		dualJSON = string(rawEnv)
	} else {
		pubHex := strings.ToLower(strings.TrimSpace(body.SignerPubkeyHex))
		sigStr := strings.ToLower(strings.TrimSpace(body.SignatureHex))
		if pubHex == "" || sigStr == "" {
			WriteAPIError(w, "bad_request", "lab-admin manuscript signoff requires signer_pubkey_hex and signature_hex over kubona:manuscript_signoff:v1:<session_id>:<manuscript_id>:<content_hash>:<expiry>", nil)
			return
		}
		if !isOperator {
			tid := sessTenant
			if tid == "" {
				tid = tenant
			}
			tRec, terr := s.tenantMgr.GetTenant(tid)
			if terr != nil || tRec == nil || !strings.EqualFold(strings.TrimSpace(tRec.AdminPubkeyHex), pubHex) {
				WriteAPIError(w, "forbidden", "signer_pubkey_hex does not match the owning lab's registered admin key", nil)
				return
			}
		}
		pubBytes, perr := hex.DecodeString(pubHex)
		sigBytes, serr := hex.DecodeString(sigStr)
		if perr != nil || len(pubBytes) != kcrypto.Ed25519PublicKeySize || serr != nil || len(sigBytes) != kcrypto.Ed25519SignatureSize {
			WriteAPIError(w, "bad_request", "invalid Ed25519 signer_pubkey_hex or signature_hex length", nil)
			return
		}
		canonical := canonicalManuscriptSignoffPayload(sessionID, id, ms.ContentHash, expiry)
		if !kcrypto.Ed25519Verify(kcrypto.Ed25519PublicKey(pubBytes), canonical, sigBytes) {
			WriteAPIError(w, "forbidden", "Ed25519 manuscript signoff signature verification failed", nil)
			return
		}
		if body.DualSignature != nil || body.MLDSAPubkeyHex != "" || body.Kid != "" || len(body.Alg) > 0 {
			if len(body.Alg) != 2 || body.Alg[0] != kcrypto.AlgEd25519 || body.Alg[1] != kcrypto.AlgMLDSA65 ||
				strings.TrimSpace(body.Kid) == "" || strings.TrimSpace(body.MLDSAPubkeyHex) == "" || body.DualSignature == nil {
				WriteAPIError(w, "bad_request", "incomplete dual manuscript signoff metadata", nil)
				return
			}
			mlPubHex = strings.ToLower(strings.TrimSpace(body.MLDSAPubkeyHex))
			mlPub, merr := kcrypto.HexDecode(mlPubHex)
			if merr != nil || len(mlPub) == 0 {
				WriteAPIError(w, "bad_request", "invalid ML-DSA-65 public key for manuscript signoff", nil)
				return
			}
			if body.DualSignature.Domain != manuscriptSignoffDualDomain(mlPubHex) || body.DualSignature.Kid != body.Kid {
				WriteAPIError(w, "forbidden", "manuscript signoff dual signature domain/kid mismatch", nil)
				return
			}
			if derr := kcrypto.VerifyDualEnvelopeRaw(body.DualSignature, canonical, pubBytes, mlPub); derr != nil {
				WriteAPIError(w, "forbidden", "manuscript signoff dual signature verification failed", nil)
				return
			}
			kid = body.Kid
			rawEnv, merr := json.Marshal(body.DualSignature)
			if merr != nil {
				WriteAPIError(w, "bad_request", "manuscript signoff dual signature encoding failed", nil)
				return
			}
			dualJSON = string(rawEnv)
		}
		pub = pubHex
		sigHex = sigStr
	}
	if err := s.ledger.SetManuscriptSignoff(sessionID, id, ledger.ManuscriptSignoff{
		SignerPubKey:      pub,
		Signature:         sigHex,
		ContentHash:       ms.ContentHash,
		Expiry:            expiry,
		Kid:               kid,
		MLDSAPubkeyHex:    mlPubHex,
		DualSignatureJSON: dualJSON,
	}); err != nil {
		WriteAPIError(w, "internal", "signoff persistence failed: "+err.Error(), nil)
		return
	}
	if _, err := s.ledger.AppendSignedEvent(sessionID, "manuscript_signed", map[string]any{
		"manuscript_id": id, "content_hash": ms.ContentHash, "signer_pubkey_hex": pub,
		"signer_role":             map[bool]string{true: "operator", false: "lab_admin"}[isOperator],
		"verification":            report.Summary.Status,
		"acknowledged_unverified": body.AcknowledgeUnverified && report.Summary.Status == "unverified",
	}, signerPriv); err != nil {
		WriteAPIError(w, "internal", "signoff event failed: "+err.Error(), nil)
		return
	}
	s.publishKnowledge(sessionID, ledger.KnowledgeReport,
		"Report: "+clipText(ms.Title, 160), ms.Title,
		map[string]any{
			"manuscript_id": id, "content_hash": ms.ContentHash,
			"verification": report.Summary.Status,
		})
	s.writeManuscriptDetail(w, sessionID, id, http.StatusOK)
}

func canonicalManuscriptSignoffPayload(sessionID, manuscriptID, contentHash, expiry string) []byte {
	return []byte("kubona:manuscript_signoff:v1:" + sessionID + ":" + manuscriptID + ":" + contentHash + ":" + expiry)
}

func manuscriptSignoffDualDomain(mlPubHex string) string {
	return "kubona:manuscript-signoff-v1:" + strings.ToLower(strings.TrimSpace(mlPubHex))
}

func verifyManuscriptSignoffSignature(sessionID string, ms *ledger.Manuscript) bool {
	if ms == nil || ms.Signoff == nil {
		return false
	}
	pubBytes, perr := hex.DecodeString(strings.TrimSpace(ms.Signoff.SignerPubKey))
	sigBytes, serr := hex.DecodeString(strings.TrimSpace(ms.Signoff.Signature))
	if perr != nil || len(pubBytes) != kcrypto.Ed25519PublicKeySize || serr != nil || len(sigBytes) != kcrypto.Ed25519SignatureSize {
		return false
	}
	canonical := canonicalManuscriptSignoffPayload(sessionID, ms.ID, ms.Signoff.ContentHash, ms.Signoff.Expiry)
	legacy := []byte("manuscript-signoff:" + ms.ID + ":" + ms.Signoff.ContentHash + ":" + ms.Signoff.Expiry)
	if !kcrypto.Ed25519Verify(kcrypto.Ed25519PublicKey(pubBytes), canonical, sigBytes) &&
		!kcrypto.Ed25519Verify(kcrypto.Ed25519PublicKey(pubBytes), legacy, sigBytes) {
		return false
	}
	// Optional dual Ed25519+ML-DSA-65 proof: required complete when any
	// dual field is present; legacy Ed25519-only signoffs remain valid.
	if ms.Signoff.Kid != "" || ms.Signoff.MLDSAPubkeyHex != "" || ms.Signoff.DualSignatureJSON != "" {
		if ms.Signoff.Kid == "" || ms.Signoff.MLDSAPubkeyHex == "" || ms.Signoff.DualSignatureJSON == "" {
			return false
		}
		var env kcrypto.SignatureEnvelope
		if err := json.Unmarshal([]byte(ms.Signoff.DualSignatureJSON), &env); err != nil {
			return false
		}
		if env.Domain != manuscriptSignoffDualDomain(ms.Signoff.MLDSAPubkeyHex) || env.Kid != ms.Signoff.Kid {
			return false
		}
		mlPub, err := kcrypto.HexDecode(ms.Signoff.MLDSAPubkeyHex)
		if err != nil || len(mlPub) == 0 {
			return false
		}
		if err := kcrypto.VerifyDualEnvelopeRaw(&env, canonical, pubBytes, mlPub); err != nil {
			return false
		}
	}
	return true
}

func inferManuscriptTrack(ms *ledger.Manuscript) string {
	if ms == nil {
		return "empirical"
	}
	if ev := parseManuscriptEvidence(ms.EvidenceJSON); ev != nil {
		if rt, _ := ev["_review_track"].(string); strings.EqualFold(rt, "formal") || strings.EqualFold(rt, "formal_proof") {
			return "formal"
		}
	}
	return "empirical"
}

func screenManuscriptDualUse(ms *ledger.Manuscript) (string, string) {
	if ms == nil {
		return "low", ""
	}
	parts := make([]string, 0, len(ms.Sections)+2)
	parts = append(parts, ms.Title, ms.Abstract)
	for _, sec := range ms.Sections {
		parts = append(parts, sec.Title, sec.LaTeX)
	}
	level, reason := safety.ScreenDualUse(strings.Join(parts, "\n"))
	dec := safety.ScoreDualUseDecomposed(strings.Join(parts, "\n"))
	if dec.Level == "prohibited" && level != "prohibited" {
		return "prohibited", strings.Join(dec.Reasons, "; ")
	}
	if dec.Level == "high" && level == "low" {
		return "high", strings.Join(dec.Reasons, "; ")
	}
	return level, reason
}

// requirePublicationGate enforces one fail-closed publication release gate across
// deposit staging, deposit bundle ZIP, arXiv tarball export, and RO-Crate ZIP export
// (P0.11 / M-P0-5):
//  1. Non-expired Ed25519 signoff matching ms.ContentHash with verified signature;
//  2. Dual-use safety screening (refuses prohibited manuscripts fail-closed);
//  3. Review & verification-v1 check on BOTH formal and empirical tracks (0 blockers);
//  4. Built artifacts present and publication completeness satisfied.
func (s *Server) requirePublicationGate(w http.ResponseWriter, sessionID string, ms *ledger.Manuscript, track, actionLabel string) bool {
	if ms == nil {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return false
	}
	if lvl, reason := screenManuscriptDualUse(ms); lvl == "prohibited" {
		WriteAPIError(w, "forbidden", actionLabel+" refused by dual-use safety gate: "+reason, map[string]any{"risk_level": lvl})
		return false
	}
	if ms.Signoff == nil {
		WriteAPIError(w, "signoff_required", actionLabel+" requires a signoff", nil)
		return false
	}
	if expiry, err := time.Parse(time.RFC3339, ms.Signoff.Expiry); err != nil || time.Now().UTC().After(expiry) {
		WriteAPIError(w, "signoff_expired", "signoff is expired or unreadable", nil)
		return false
	}
	if ms.Signoff.ContentHash != ms.ContentHash {
		WriteAPIError(w, "source_changed", "signoff no longer matches the manuscript content", nil)
		return false
	}
	if !verifyManuscriptSignoffSignature(sessionID, ms) {
		WriteAPIError(w, "forbidden", "manuscript signoff Ed25519 signature verification failed", nil)
		return false
	}
	empiricalTrack := strings.EqualFold(strings.TrimSpace(track), "empirical") ||
		strings.EqualFold(strings.TrimSpace(track), "empirical_measured")
	rec := reviewRecommendation(ms.ReviewJSON)
	if rec == "REJECT" {
		WriteAPIError(w, "review_not_accepted", actionLabel+" refused: review recommendation is REJECT", nil)
		return false
	}
	var vrep struct {
		Summary struct {
			Status   string `json:"status"`
			Blocking int    `json:"blocking"`
		} `json:"summary"`
	}
	hasVrep := strings.TrimSpace(ms.VerificationJSON) != "" && json.Unmarshal([]byte(ms.VerificationJSON), &vrep) == nil
	if rec != "ACCEPT" {
		if !empiricalTrack {
			WriteAPIError(w, "review_not_accepted", actionLabel+" requires an ACCEPT review (or explicit {\"track\":\"empirical\"} for verified empirical manuscripts); current review is "+rec, nil)
			return false
		}
		if !hasVrep || vrep.Summary.Status != "verified" || vrep.Summary.Blocking > 0 {
			WriteAPIError(w, "evidence_verification_failed", "empirical track requires a clean verification-v1 report with 0 blockers", nil)
			return false
		}
		if open, _ := s.ledger.CountOpenAnnotations(sessionID, ms.ID); open > 0 {
			WriteAPIError(w, "annotations_open", "empirical track requires 0 open annotations", nil)
			return false
		}
	} else if hasVrep && (vrep.Summary.Blocking > 0 || vrep.Summary.Status == "blocked" || vrep.Summary.Status == "failed") {
		// M-P0-5: even on formal track with ACCEPT review, blocking verification
		// findings (fabricated numbers or dead citations) fail closed.
		WriteAPIError(w, "evidence_verification_failed", actionLabel+" refused: verification-v1 report has blocking issues", map[string]any{
			"verification_status": vrep.Summary.Status, "blocking": vrep.Summary.Blocking,
		})
		return false
	}
	// C-14: Paperena is non-compensatory. A high value score can never buy a
	// manuscript with an unverified/blocked validity axis into deposit.
	if verdict := verify.EvaluatePaperena(s.manuscriptPaperena(sessionID, ms, 0)); !verdict.Valid {
		WriteAPIError(w, "paperena_invalid", actionLabel+" refused: "+strings.Join(verdict.Reasons, "; "), map[string]any{
			"paperena": verdict,
		})
		return false
	}
	if len(ms.Artifacts) == 0 {
		WriteAPIError(w, "build_required", actionLabel+" requires a built manuscript", nil)
		return false
	}
	artIndex := make(map[string]string, len(ms.Artifacts))
	for _, a := range ms.Artifacts {
		artIndex[a.Name] = a.SHA256
	}
	bibCount := 0
	if bbl, _, aerr := s.ledger.GetManuscriptArtifact(sessionID, ms.ID, "main.bbl"); aerr == nil {
		bibCount = bytes.Count(bbl, []byte(`\bibitem`))
	}
	comp := verify.CheckPublicationCompleteness(ms.CampaignJSON, ms.EvidenceJSON, len(ms.Citations), bibCount, artIndex)
	if !comp.Complete {
		WriteAPIError(w, "incomplete_manuscript",
			actionLabel+" refused: "+strings.Join(comp.Blocking, "; "),
			map[string]any{"completeness": comp})
		return false
	}
	if comp.HardwareJobs > 0 {
		if missing := verify.CheckScholarlyMetadata(ms.EvidenceJSON); len(missing) > 0 {
			WriteAPIError(w, "metadata_incomplete",
				"hardware publication requires scholarly metadata: "+strings.Join(missing, ", "),
				map[string]any{"missing_fields": missing})
			return false
		}
	}
	return true
}

func (s *Server) handleManuscriptDeposit(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "deposit staging is POST-only", nil)
		return
	}
	tenant, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		WriteAPIError(w, "forbidden", "deposit staging requires authentication (operator bearer or signed-in lab admin)", nil)
		return
	}
	if tenant != "" {
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	var depositReq struct {
		Track string `json:"track"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&depositReq)
	}
	empiricalTrack := strings.EqualFold(strings.TrimSpace(depositReq.Track), "empirical") ||
		strings.EqualFold(strings.TrimSpace(depositReq.Track), "empirical_measured")
	track := "formal"
	if empiricalTrack {
		track = "empirical"
	}
	if !s.requirePublicationGate(w, sessionID, ms, track, "deposit staging") {
		return
	}
	files := make([]map[string]string, 0, len(ms.Artifacts))
	artifacts := map[string][]byte{}
	for _, a := range ms.Artifacts {
		raw, _, gerr := s.ledger.GetManuscriptArtifact(sessionID, id, a.Name)
		if gerr != nil {
			WriteAPIError(w, "internal", "artifact read failed: "+gerr.Error(), nil)
			return
		}
		files = append(files, map[string]string{"name": a.Name, "sha256": a.SHA256})
		artifacts[a.Name] = raw
	}
	zenodoMeta := buildZenodoMetadata(ms, track)
	if zBytes, zerr := json.MarshalIndent(zenodoMeta, "", "  "); zerr == nil {
		artifacts[".zenodo.json"] = zBytes
	}
	manifest := map[string]any{
		"state":                 "staged-needs-human-upload",
		"track":                 track,
		"title":                 ms.Title,
		"description":           ms.Abstract,
		"manuscript_id":         ms.ID,
		"content_hash":          ms.ContentHash,
		"build_hash":            ms.BuildHash,
		"review":                json.RawMessage(nonEmptyJSON([]byte(ms.ReviewJSON))),
		"signoff":               signoffJSON(ms.Signoff),
		"zenodo_metadata":       zenodoMeta,
		"files":                 files,
		"requires_human_upload": true,
		"auto_publish":          false,
		"doi":                   nil,
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		WriteAPIError(w, "internal", "manifest encode failed", nil)
		return
	}
	artifacts["zenodo_deposit.json"] = raw
	if err := s.checkArtifactCeiling(ms, artifacts); err != nil {
		s.writeManuscriptError(w, err)
		return
	}
	if err := s.ledger.ReplaceManuscriptArtifacts(sessionID, id, ms.BuildHash, artifacts); err != nil {
		WriteAPIError(w, "internal", "deposit artifact persistence failed: "+err.Error(), nil)
		return
	}
	if err := s.ledger.SetManuscriptState(sessionID, id, ledger.ManuscriptStateDepositReady); err != nil {
		WriteAPIError(w, "internal", "deposit state failed: "+err.Error(), nil)
		return
	}
	if err := s.recordManuscriptEvent(sessionID, "manuscript_deposit_staged", map[string]any{
		"manuscript_id": id, "track": track, "content_hash": ms.ContentHash, "build_hash": ms.BuildHash,
	}); err != nil {
		WriteAPIError(w, "internal", "manuscript event failed: "+err.Error(), nil)
		return
	}
	s.setFAIRSignpostingHeaders(w, sessionID, ms)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "manifest": manifest})
}

func signoffJSON(s *ledger.ManuscriptSignoff) map[string]any {
	out := map[string]any{
		"signer_pubkey_hex": s.SignerPubKey,
		"signature_hex":     s.Signature,
		"content_hash":      s.ContentHash,
		"expiry":            s.Expiry,
		"signed_at":         s.SignedAt,
	}
	if s.DualSignatureJSON != "" {
		out["alg"] = []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65}
		out["kid"] = s.Kid
		out["mldsa_pubkey_hex"] = s.MLDSAPubkeyHex
		var env any
		if err := json.Unmarshal([]byte(s.DualSignatureJSON), &env); err == nil {
			out["dual_signature"] = env
		}
	}
	return out
}

// storedManuscriptRequest reconstructs the bridge request from the persisted
// snapshot. This is what makes a rebuild verify the same source the signoff
// binds, rather than trusting the current campaign (which may have moved).
func (s *Server) storedManuscriptRequest(ms *ledger.Manuscript, build bool) (manuscriptRequest, error) {
	if strings.TrimSpace(ms.CampaignJSON) == "" || ms.CampaignJSON == "{}" {
		return manuscriptRequest{}, fmt.Errorf("stored campaign snapshot is empty")
	}
	var authors []string
	if ms.AuthorsJSON != "" {
		if err := json.Unmarshal([]byte(ms.AuthorsJSON), &authors); err != nil {
			return manuscriptRequest{}, err
		}
	}
	var figures []map[string]any
	if ms.FiguresJSON != "" {
		if err := json.Unmarshal([]byte(ms.FiguresJSON), &figures); err != nil {
			return manuscriptRequest{}, err
		}
	}
	evidence := map[string]any{}
	if ms.EvidenceJSON != "" {
		if err := json.Unmarshal([]byte(ms.EvidenceJSON), &evidence); err != nil {
			return manuscriptRequest{}, err
		}
	}
	var target string
	var campaign agents.CampaignState
	if err := json.Unmarshal([]byte(ms.CampaignJSON), &campaign); err == nil {
		target = campaign.TargetSystem
	}
	citations := make([]map[string]any, 0, len(ms.Citations))
	for _, c := range ms.Citations {
		citations = append(citations, map[string]any{
			"key": c.Key, "title": c.Title, "authors": c.Authors, "year": c.Year, "doi": c.DOI,
			"claim_id": c.ClaimID, "source_id": c.SourceID, "verified": c.Verified,
		})
	}
	docType, _ := evidence["_document_type"].(string)
	subtitle, _ := evidence["_subtitle"].(string)
	layoutProfile, _ := evidence["_layout_profile"].(string)
	reviewTrack, _ := evidence["_review_track"].(string)
	var structuredAuthors []map[string]any
	if rawSA, ok := evidence["_structured_authors"].([]any); ok && len(rawSA) > 0 {
		for _, item := range rawSA {
			if m, ok := item.(map[string]any); ok {
				structuredAuthors = append(structuredAuthors, m)
			}
		}
	}
	var sectionOverrides map[string]string
	if rawSO, ok := evidence["_section_overrides"].(map[string]any); ok && len(rawSO) > 0 {
		sectionOverrides = make(map[string]string, len(rawSO))
		for k, v := range rawSO {
			if s, ok := v.(string); ok {
				sectionOverrides[k] = s
			}
		}
	}
	var autoFigs *bool
	if v, ok := evidence["_auto_figures"].(bool); ok {
		autoFigs = &v
	}
	return manuscriptRequest{
		ManuscriptID:      ms.ID,
		Title:             ms.Title,
		SessionTitle:      s.sessionTitleFor(ms.SessionID),
		Subtitle:          subtitle,
		DocumentType:      docType,
		LayoutProfile:     layoutProfile,
		ReviewTrack:       reviewTrack,
		AutoFigures:       autoFigs,
		Authors:           authors,
		StructuredAuthors: structuredAuthors,
		Abstract:          ms.Abstract,
		SectionOverrides:  sectionOverrides,
		TargetSystem:      target,
		Campaign:          json.RawMessage(ms.CampaignJSON),
		Evidence:          evidence,
		Citations:         citations,
		Figures:           figures,
		CircuitSamples:    s.collectRepresentativeCircuits(ms.SessionID, ms.CampaignJSON),
		Build:             build,
		SourceDateEpoch:   ms.SourceDateEpoch,
	}, nil
}

// inferManuscriptReviewTrack selects the appropriate peer-review rubric when
// the caller does not specify review_track explicitly (P-12).
func inferManuscriptReviewTrack(campaignJSON, proofHash string, resolvedReceipts int) string {
	if strings.TrimSpace(proofHash) != "" {
		return "formal_proof"
	}
	if verify.HasSettledHardware(campaignJSON) {
		return "empirical_hardware"
	}
	var camp map[string]any
	if json.Unmarshal([]byte(campaignJSON), &camp) == nil && camp != nil {
		if qr, ok := camp["qec_runs"].([]any); ok && len(qr) > 0 {
			return "qec_code_study"
		}
		if exps, ok := camp["experiments"].([]any); ok && len(exps) > 0 {
			hasQEC := false
			for _, item := range exps {
				if m, ok := item.(map[string]any); ok {
					k, _ := m["kind"].(string)
					if strings.HasPrefix(strings.ToLower(k), "qec_") {
						hasQEC = true
					}
				}
			}
			if hasQEC {
				return "qec_code_study"
			}
			return "empirical_simulation"
		}
	}
	if resolvedReceipts > 0 {
		return "empirical_simulation"
	}
	return ""
}

// sessionTitleFor supplies the campaign/session title to the manuscript
// composer so multi-domain drafts are titled from the session rather than a
// single target-molecule fallback.
func (s *Server) sessionTitleFor(sessionID string) string {
	if s == nil || s.sessionMgr == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	sess, err := s.sessionMgr.GetSession(sessionID)
	if err != nil || sess == nil {
		return ""
	}
	return strings.TrimSpace(sess.Title)
}

func (s *Server) callManuscriptBridge(ctx context.Context, req manuscriptRequest) (*manuscriptBridgeResponse, map[string][]byte, error) {
	client := s.bridgeClient()
	if client == nil {
		return nil, nil, fmt.Errorf("bridge unavailable: no gRPC client")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	pbResp, err := client.ComposeManuscript(callCtx, &pb.ManuscriptRequest{
		SessionId:   "",
		RequestJson: string(raw),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("ComposeManuscript RPC failed: %w", err)
	}
	var resp manuscriptBridgeResponse
	if err := json.Unmarshal([]byte(pbResp.ResponseJson), &resp); err != nil {
		return nil, nil, fmt.Errorf("manuscript response is not decodable: %w", err)
	}
	if !pbResp.Ok && resp.Error == "" {
		resp.Error = pbResp.ErrorMessage
		resp.ErrorCode = pbResp.ErrorCode
	}
	artifacts := map[string][]byte{}
	for _, a := range pbResp.Artifacts {
		if a.Name == "" || len(a.Content) == 0 {
			continue
		}
		sum := kcrypto.HashSHA256(a.Content)
		if a.Sha256 != "" && a.Sha256 != hex.EncodeToString(sum[:]) {
			return nil, nil, fmt.Errorf("artifact %q failed the bridge hash", a.Name)
		}
		artifacts[a.Name] = a.Content
	}
	return &resp, artifacts, nil
}

type manuscriptRefusal struct {
	code    string
	message string
}

func (e *manuscriptRefusal) Error() string { return e.message }

func (s *Server) writeManuscriptError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errManuscriptSourceChanged):
		WriteAPIError(w, "source_changed", "the manuscript source changed since the draft; create a new draft", nil)
	case errors.As(err, new(*manuscriptRefusal)):
		var ref *manuscriptRefusal
		errors.As(err, &ref)
		WriteAPIError(w, ref.code, ref.message, nil)
	default:
		writeBridgeUnavailable(w, "manuscript", err.Error())
	}
}

func manuscriptErrorCode(code string) string {
	switch code {
	case "invalid_request":
		return "bad_request"
	case "build_unavailable", "build_failed":
		return code
	case "":
		return "bad_request"
	default:
		return code
	}
}

func manuscriptSections(in []manuscriptBridgeSection) []ledger.ManuscriptSection {
	out := make([]ledger.ManuscriptSection, 0, len(in))
	for i, sec := range in {
		out = append(out, ledger.ManuscriptSection{
			Slug: sec.Slug, Title: sec.Title, LaTeX: sec.Latex, Position: i,
		})
	}
	return out
}

func manuscriptCitations(in []manuscriptCiteIn) []ledger.ManuscriptCitation {
	out := make([]ledger.ManuscriptCitation, 0, len(in))
	for _, c := range in {
		out = append(out, ledger.ManuscriptCitation{
			Key: c.Key, Title: c.Title, Authors: c.Authors, Year: c.Year, DOI: c.DOI,
			ClaimID: c.ClaimID, SourceID: c.SourceID,
		})
	}
	return out
}

// manuscriptContentHash is the Go-side canonical source hash. It deliberately
// does not depend on Python formatting, but it IS order-sensitive: section
// order, citation order (the introduction cites in order), and figure order
// all change the rendered document, so they must change the hash. Sorting
// would let a reordered paper share a signoff hash.
func manuscriptContentHash(title, abstract string, sections []manuscriptBridgeSection,
	citations []ledger.ManuscriptCitation, figures []map[string]any, figureSHA map[string]string) string {
	var b strings.Builder
	b.WriteString("kubona-manuscript-v2\n")
	b.WriteString(title)
	b.WriteString("\n")
	b.WriteString(abstract)
	b.WriteString("\n")
	for i, sec := range sections {
		fmt.Fprintf(&b, "section:%d\n%s\n%s\n%s\n", i, sec.Slug, sec.Title, sec.Latex)
	}
	for i, c := range citations {
		fmt.Fprintf(&b, "cite:%d\n%s\n%s\n%s\n%s\n%s\n",
			i, c.Key, c.Title, c.Authors, c.Year, c.DOI)
	}
	for i, f := range figures {
		name, _ := f["name"].(string)
		fmt.Fprintf(&b, "figure:%d\n%s\n%s\n", i, name, figureSHA[name])
	}
	sum := kcrypto.HashSHA256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func newManuscriptID() string {
	sum := kcrypto.HashSHA256([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
	return "ms_" + hex.EncodeToString(sum[:8])
}

// enrichCampaignWithSettledJobs merges every COMPLETED experiment job from the
// session's job ledger into campaign["experiments"] (deduped by job_id) so the
// synthesized manuscript table reports all settled runs, not just a truncated
// projection (N-02).
func (s *Server) enrichCampaignWithSettledJobs(sessionID string, rawState []byte) []byte {
	if s.jobRunner == nil {
		return rawState
	}
	allJobs, err := s.jobRunner.ListAllSessionJobs(sessionID)
	if err != nil || len(allJobs) == 0 {
		return rawState
	}
	var doc map[string]any
	if err := json.Unmarshal(rawState, &doc); err != nil || doc == nil {
		return rawState
	}
	var exps []any
	if existing, ok := doc["experiments"].([]any); ok {
		exps = existing
	}
	existingByID := make(map[string]map[string]any, len(exps))
	for _, item := range exps {
		if m, ok := item.(map[string]any); ok {
			if jid, _ := m["job_id"].(string); jid != "" {
				existingByID[jid] = m
			}
		}
	}
	richKeys := []string{
		"molecule", "atom", "basis", "charge", "spin", "layers",
		"ansatz_depth", "two_qubit_gate_count", "shots", "ci95_mha",
		"ci95_upper_delta_mha", "converged", "optimizer_status", "optimizer_budget_reached",
		"chemical_accuracy", "chemical_accuracy_point_estimate", "chemical_accuracy_statistically_bounded",
		"energy", "energy_exact", "exact_energy", "fci_exact_energy", "active_space_fci_energy",
		"ground_energy", "ground_energy_exact", "ground_state_energy",
		"reaction_energy", "reaction_energy_exact",
		"measured_cut", "cut_value_exact", "optimal_cut", "approximation_ratio",
		"delta_mha", "delta",
		"energy_initial", "times", "quench_field",
		"energy_per_site", "exact_energy_per_site", "max_bond_dim", "sizes",
		"finite_size", "thermodynamic_limit", "anisotropy", "bond_dim",
		"points", "status", "verdict", "law", "expression", "best_law", "laws", "candidates", "candidate_laws", "novelty_status", "holdout_verified",
		"mitigated", "hardware", "actual_usd", "usage_seconds",
		"seed", "layout", "layout_quality", "transpile", "readout_mitigation", "error_suppression", "zne_scales", "raw_energy", "mitigated_energy", "optimizer_iterations",
		"backend", "requested_backend", "model",
		"hardware_job_id", "vendor_ref",
		"calibration", "calibration_fresh", "calibration_checked_at", "calibration_snapshot_id",
		// F-05: QEC & magic-state provenance and measured metrics.
		"n", "k", "d", "d_kind", "fom", "ler", "ci_low", "ci_high", "d_circ",
		"decoder", "decoder_latency_us", "code_name", "code_family",
		"best_schedule", "p_physical", "physical_error_rate", "noise_model",
		"gamma", "verified", "evaluations", "archive_size", "decomposable", "catalog_known",
	}
	for _, j := range allJobs {
		if j == nil || j.Status != pb.JobStatus_JOB_STATUS_COMPLETED || len(j.ResultJSON) == 0 {
			continue
		}
		var res map[string]any
		if err := json.Unmarshal(j.ResultJSON, &res); err != nil || res == nil {
			continue
		}
		// W4-01b: if the campaign replanner already stored a stripped summary row
		// for this job_id, merge all missing rich fields (times, approximation_ratio,
		// calibration, vendor_ref, layers, points, etc.) so figure renderers and
		// tables always see the full settled payload.
		if existing, ok := existingByID[j.ID]; ok {
			for _, k := range richKeys {
				if v, has := res[k]; has && v != nil {
					if cur, exists := existing[k]; !exists || cur == nil {
						existing[k] = v
					}
				}
			}
			if _, ok := existing["vendor_ref"]; !ok && j.VendorRef != "" {
				existing["vendor_ref"] = j.VendorRef
			}
			enrichJobFromParams(existing, j.ParamsJSON, j.ResultJSON)
			continue
		}
		kind, _ := res["kind"].(string)
		if kind == "" {
			kind = j.JobType
		}
		// Include every settled scientific experiment result (VQE, ZNE hardware,
		// PES, QAOA, spin-chain, Krylov, 2D lattice dynamics, DMRG thermodynamic
		// limit, QEC, circuit codesign, and symbolic conjecture — W3-01 / N-02 / W4-09).
		kindLower := strings.ToLower(strings.TrimSpace(kind))
		jobTypeLower := strings.ToLower(strings.TrimSpace(j.JobType))
		isKnownScientificKind := kindLower == "krylov" ||
			kindLower == "hardware_pes" ||
			kindLower == "lattice_dynamics" ||
			kindLower == "thermodynamic_limit" ||
			kindLower == "qec_code_eval" ||
			kindLower == "qec_distance" ||
			kindLower == "qec_memory_sim" ||
			kindLower == "qec_campaign_b" ||
			kindLower == "qec_campaign_a" ||
			kindLower == "qec_magic_state_search" ||
			kindLower == "codesign_run" ||
			strings.Contains(kindLower, "conjecture") ||
			strings.Contains(jobTypeLower, "conjecture")
		if isKnownScientificKind && strings.Contains(jobTypeLower, "conjecture") && kindLower == "" {
			kind = "conjecture"
		}
		if !isKnownScientificKind {
			_, hasEnergy := res["energy"]
			_, hasGround := res["ground_energy"]
			_, hasGroundState := res["ground_state_energy"]
			_, hasRxn := res["reaction_energy"]
			_, hasCut := res["measured_cut"]
			_, hasPts := res["points"]
			_, hasInit := res["energy_initial"]
			_, hasSite := res["energy_per_site"]
			if !hasEnergy && !hasGround && !hasGroundState && !hasRxn && !hasCut && !hasPts && !hasInit && !hasSite {
				continue
			}
		}
		row := map[string]any{
			"job_id":    j.ID,
			"kind":      kind,
			"measured":  true,
			"claimable": res["claimable"],
		}
		for _, k := range richKeys {
			if v, ok := res[k]; ok && v != nil {
				row[k] = v
			}
		}
		if _, ok := row["vendor_ref"]; !ok && j.VendorRef != "" {
			row["vendor_ref"] = j.VendorRef
		}
		if _, hasMeasured := res["measured"]; hasMeasured {
			row["measured"] = res["measured"]
		}
		if _, ok := row["backend"]; !ok && j.VendorRef != "" {
			row["backend"] = "ibm-qiskit"
		}
		enrichJobFromParams(row, j.ParamsJSON, j.ResultJSON)
		exps = append(exps, row)
		existingByID[j.ID] = row
	}
	doc["experiments"] = exps
	// Hydrate persisted campaign hypotheses (including Elo ratings), M1
	// authoritative qec_runs, and M3 structured lab_claims/lab_disputes so the
	// manuscript synthesizes the complete M1-M4 ledger picture (P-15).
	if s.ledger != nil {
		if hyps, herr := s.ledger.ListHypotheses(sessionID, 50); herr == nil && len(hyps) > 0 {
			doc["hypotheses"] = hyps
		}
		if qecRuns, qerr := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sessionID, Limit: 100}); qerr == nil && len(qecRuns) > 0 {
			doc["qec_runs"] = qecRuns
		}
		if labClaims, cerr := s.ledger.ListActiveClaims(ledger.LabClaimFilter{
			SessionID: sessionID, IncludeProposed: true, Limit: 100,
		}); cerr == nil && len(labClaims) > 0 {
			doc["lab_claims"] = labClaims
		}
		if disputes, derr := s.ledger.ListLabDisputes(ledger.LabDisputeFilter{
			SessionID: sessionID, Limit: 50,
		}); derr == nil && len(disputes) > 0 {
			doc["lab_disputes"] = disputes
		}
		if preregs, perr := s.ledger.ListPreregistrations(sessionID, 50); perr == nil && len(preregs) > 0 {
			doc["preregistrations"] = preregs
		}
		if plans, plerr := s.ledger.ListPlans(sessionID, 50); plerr == nil && len(plans) > 0 {
			doc["plans"] = plans
		}
		if _, hasTrib := doc["tribunal"]; !hasTrib {
			if claims, clerr := s.ledger.ListClaimRecords(sessionID, 50); clerr == nil {
				for _, cl := range claims {
					if strings.EqualFold(strings.TrimSpace(cl.TurnKind), "tribunal") {
						verdict := strings.TrimSpace(cl.Verdict)
						if verdict == "" {
							verdict = "recorded"
						}
						doc["tribunal"] = map[string]any{
							"consensus": verdict,
							"verdict":   verdict,
							"statement": cl.Statement,
							"claim_id":  cl.ID,
						}
						break
					}
				}
			}
		}
	}
	enriched, err := json.Marshal(doc)
	if err != nil {
		return rawState
	}
	return enriched
}

func nonEmptyJSON(raw []byte) string {
	if len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return "{}"
	}
	return string(raw)
}

func cleanAuthors(in []string) []string {
	out := make([]string, 0, len(in))
	for _, a := range in {
		a = strings.TrimSpace(a)
		if a != "" {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		out = []string{"Kubona Operator"}
	}
	return out
}

func citePayload(in []manuscriptCiteIn) []map[string]any {
	out := make([]map[string]any, 0, len(in))
	for _, c := range in {
		out = append(out, map[string]any{
			"key": c.Key, "title": c.Title, "authors": c.Authors, "year": c.Year, "doi": c.DOI,
		})
	}
	return out
}

// figurePayload validates names and decodes base64 before the bridge sees
// them; a malformed figure is a 400 here, not a build failure later.
func figurePayload(w http.ResponseWriter, in []manuscriptFigureIn) ([]map[string]any, bool) {
	if len(in) > maxManuscriptFigures {
		WriteAPIError(w, "bad_request", fmt.Sprintf("at most %d figures", maxManuscriptFigures), nil)
		return nil, false
	}
	out := make([]map[string]any, 0, len(in))
	for _, f := range in {
		if strings.TrimSpace(f.Name) == "" || strings.Contains(f.Name, "..") || strings.Contains(f.Name, "/") {
			WriteAPIError(w, "bad_request", "figure names must be plain file names", nil)
			return nil, false
		}
		if _, err := base64.StdEncoding.DecodeString(f.ContentB64); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("figure %q is not valid base64", f.Name), nil)
			return nil, false
		}
		entry := map[string]any{"name": f.Name, "content_b64": f.ContentB64}
		if cap := strings.TrimSpace(f.Caption); cap != "" {
			entry["caption"] = cap
		}
		out = append(out, entry)
	}
	return out, true
}

// expandManuscriptPlanRefs turns a one-click plan handoff reference
// (`plan:<id>`) into the completed plan job's signed evidence reference. A
// plan that is not completed, has no settled job, or lacks a valid signed
// result_receipt stays unresolved (fail-closed: no fabricated evidence credit).
func (s *Server) expandManuscriptPlanRefs(sessionID string, refs []string, campaign *agents.CampaignState) []string {
	if len(refs) == 0 || campaign == nil {
		return refs
	}
	out := make([]string, 0, len(refs))
	for _, raw := range refs {
		trimmed := strings.TrimSpace(raw)
		if !strings.HasPrefix(trimmed, "plan:") {
			out = append(out, raw)
			continue
		}
		planID := strings.TrimSpace(strings.TrimPrefix(trimmed, "plan:"))
		if planID == "" || s.ledger == nil || s.jobRunner == nil {
			out = append(out, trimmed)
			continue
		}
		plan, err := s.ledger.GetPlan(sessionID, planID)
		if err != nil || plan == nil || plan.Status != ledger.PlanCompleted || strings.TrimSpace(plan.JobID) == "" {
			out = append(out, trimmed)
			continue
		}
		job, jerr := s.jobRunner.GetJob(plan.JobID)
		if jerr != nil || job == nil || job.Status != pb.JobStatus_JOB_STATUS_COMPLETED || len(job.ResultJSON) == 0 {
			out = append(out, trimmed)
			continue
		}
		receipt := experimentresult.ReceiptFromJSON(job.ResultJSON)
		if receipt == nil || !receipt.Signed || strings.TrimSpace(receipt.Signature) == "" || strings.TrimSpace(receipt.ResultSHA256) == "" {
			out = append(out, trimmed)
			continue
		}
		// Bind the plan's settled result receipt into the in-memory campaign
		// evidence index used for this manuscript's evidence projection.
		found := false
		for i := range campaign.ResultReceipts {
			if campaign.ResultReceipts[i].JobID == plan.JobID {
				campaign.ResultReceipts[i].Kind = plan.Method
				campaign.ResultReceipts[i].ResultVersion = experimentresult.Version
				campaign.ResultReceipts[i].Receipt = receipt
				found = true
				break
			}
		}
		if !found {
			campaign.ResultReceipts = append(campaign.ResultReceipts, agents.CampaignResultRef{
				JobID: plan.JobID, Kind: plan.Method, ResultVersion: experimentresult.Version, Receipt: receipt,
			})
		}
		out = append(out, "job:"+plan.JobID)
	}
	return out
}

// resolveManuscriptReceipts maps caller references onto the campaign's signed
// receipts. Empty refs means "the campaign's own receipts"; the campaign is
// the evidence set, not the caller's assertion. A reference that does not map
// to a signed receipt with a result hash is unresolved and earns no credit.
func (s *Server) resolveManuscriptReceipts(campaign *agents.CampaignState, refs []string) (resolved, unresolved []string) {
	type receiptRef struct {
		jobID  string
		signed bool
	}
	index := map[string]receiptRef{}
	for _, r := range campaign.ResultReceipts {
		if r.Receipt == nil {
			continue
		}
		signed := r.Receipt.Signed && r.Receipt.Signature != "" && r.Receipt.ResultSHA256 != ""
		ref := receiptRef{jobID: r.JobID, signed: signed}
		if r.JobID != "" {
			index["job:"+r.JobID] = ref
			index[r.JobID] = ref
		}
		if r.Receipt.ResultSHA256 != "" {
			index["sha256:"+r.Receipt.ResultSHA256] = ref
			index[r.Receipt.ResultSHA256] = ref
		}
	}
	if len(refs) == 0 {
		seen := map[string]bool{}
		for _, ref := range index {
			if !ref.signed || seen[ref.jobID] {
				continue
			}
			seen[ref.jobID] = true
			resolved = append(resolved, "job:"+ref.jobID)
		}
		sort.Strings(resolved)
		return resolved, nil
	}
	seen := map[string]bool{}
	for _, raw := range refs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		ref, ok := index[raw]
		if !ok || !ref.signed {
			unresolved = append(unresolved, raw)
			continue
		}
		token := "job:" + ref.jobID
		if !seen[token] {
			seen[token] = true
			resolved = append(resolved, token)
		}
	}
	sort.Strings(resolved)
	sort.Strings(unresolved)
	return resolved, unresolved
}

// resolveManuscriptProof searches the session's recent events for a
// comparator record that names this hash and attests a kernel proof with zero
// sorryAx. No production producer exists yet, so a supplied hash stays
// unverified — the honest outcome, not a bug.
func (s *Server) resolveManuscriptProof(sessionID, hash string) (string, bool) {
	if hash == "" {
		return "", false
	}
	events, err := s.ledger.GetRecentEvents(sessionID, 500)
	if err != nil {
		return hash, false
	}
	for _, e := range events {
		switch e.EventType {
		case "formal_verification", "comparator_verification", "lean_verification":
		default:
			continue
		}
		var payload map[string]any
		if json.Unmarshal(e.Payload, &payload) != nil {
			continue
		}
		candidate := strings.TrimSpace(fmt.Sprint(payload["proof_hash"]))
		if candidate == "" {
			candidate = strings.TrimSpace(fmt.Sprint(payload["lean4_hash"]))
		}
		if candidate != hash {
			continue
		}
		if v, _ := payload["verdict"].(string); v != "live_kernel_proven" {
			continue
		}
		if n, ok := payload["sorry_ax_count"].(float64); !ok || n != 0 {
			continue
		}
		if clean, ok := payload["axioms_clean"].(bool); ok && !clean {
			continue
		}
		return hash, true
	}
	return hash, false
}

func manuscriptEvidencePayload(resolved, unresolved []string, proofHash string, proofOK bool) map[string]any {
	out := map[string]any{
		"resolved_receipts":   resolved,
		"unresolved_receipts": unresolved,
	}
	if proofHash != "" {
		out["lean_proof_hash"] = proofHash
	}
	if proofOK {
		out["lean_proof_verified"] = true
		out["comparator_verdict"] = "live_kernel_proven"
		out["sorry_ax_count"] = 0
	}
	return out
}

func (s *Server) recordManuscriptReview(sessionID string, ms *ledger.Manuscript) {
	rec := reviewRecommendation(ms.ReviewJSON)
	mean, hygiene := reviewScores(ms.ReviewJSON)
	_ = s.ledger.AddManuscriptReview(sessionID, ms.ID, ledger.ManuscriptReviewRecord{
		ID:             newManuscriptID() + "-review",
		Reviewer:       "automated_peer_review",
		Recommendation: rec,
		Acceptable:     rec == "ACCEPT",
		MeanScore:      mean,
		Hygiene:        hygiene,
		EvidenceJSON:   nonEmptyJSON([]byte(ms.ReviewJSON)),
		ContentHash:    ms.ContentHash,
	})
}

func reviewRecommendation(reviewJSON string) string {
	var r struct {
		Recommendation string `json:"recommendation"`
	}
	if json.Unmarshal([]byte(nonEmptyJSON([]byte(reviewJSON))), &r) != nil || r.Recommendation == "" {
		return "REVISE"
	}
	return r.Recommendation
}

func reviewScores(reviewJSON string) (mean, hygiene float64) {
	var r struct {
		MeanScore float64 `json:"mean_score"`
		Hygiene   float64 `json:"hygiene"`
	}
	_ = json.Unmarshal([]byte(nonEmptyJSON([]byte(reviewJSON))), &r)
	return r.MeanScore, r.Hygiene
}

func normalizeExpiry(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Now().UTC().Add(30 * 24 * time.Hour).Format(time.RFC3339), nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return "", fmt.Errorf("expiry must be RFC3339")
	}
	now := time.Now().UTC()
	if !t.After(now) {
		return "", fmt.Errorf("expiry must be in the future")
	}
	if t.After(now.Add(maxManuscriptExpiry)) {
		return "", fmt.Errorf("expiry must be within %s", maxManuscriptExpiry)
	}
	return t.UTC().Format(time.RFC3339), nil
}

// handleManuscriptAnnotations serves review notes. `tail` is "" for the
// collection and the annotation id for a status change.
func (s *Server) handleManuscriptAnnotations(w http.ResponseWriter, r *http.Request, sessionID, manuscriptID, tail string) {
	if tail == "" {
		switch r.Method {
		case http.MethodGet:
			annotations, err := s.ledger.ListManuscriptAnnotations(sessionID, manuscriptID)
			if errors.Is(err, ledger.ErrManuscriptNotFound) {
				WriteAPIError(w, "not_found", "unknown manuscript", nil)
				return
			}
			if err != nil {
				WriteAPIError(w, "internal", "annotation read failed", nil)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"annotations": annotations})
		case http.MethodPost:
			var body struct {
				Anchor string `json:"anchor"`
				Body   string `json:"body"`
			}
			if err := decodeStrict(r, &body); err != nil {
				WriteAPIError(w, "bad_request", fmt.Sprintf("invalid annotation: %v", err), nil)
				return
			}
			if strings.TrimSpace(body.Body) == "" {
				WriteAPIError(w, "bad_request", "annotation body is required", nil)
				return
			}
			annotation := ledger.ManuscriptAnnotation{
				ID:     "ann_" + newManuscriptID()[3:],
				Author: s.callerActor(r),
				Anchor: strings.TrimSpace(body.Anchor),
				Body:   strings.TrimSpace(body.Body),
				Status: ledger.AnnotationOpen,
			}
			if err := s.ledger.AddManuscriptAnnotation(sessionID, manuscriptID, annotation); err != nil {
				if errors.Is(err, ledger.ErrManuscriptNotFound) {
					WriteAPIError(w, "not_found", "unknown manuscript", nil)
					return
				}
				WriteAPIError(w, "internal", "annotation persistence failed: "+err.Error(), nil)
				return
			}
			if err := s.recordManuscriptEvent(sessionID, "manuscript_annotated", map[string]any{
				"manuscript_id": manuscriptID, "annotation_id": annotation.ID,
				"anchor": annotation.Anchor,
			}); err != nil {
				WriteAPIError(w, "internal", "annotation event failed: "+err.Error(), nil)
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{"annotation": annotation})
		default:
			WriteAPIError(w, "method_not_allowed", "annotations support GET and POST", nil)
		}
		return
	}
	if strings.Contains(tail, "/") {
		WriteAPIError(w, "not_found", "unknown annotation route", nil)
		return
	}
	if r.Method != http.MethodPatch && r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "annotation status is PATCH-only", nil)
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeStrict(r, &body); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid status: %v", err), nil)
		return
	}
	if strings.EqualFold(strings.TrimSpace(body.Status), "resolved") {
		body.Status = ledger.AnnotationAddressed
	}
	if err := s.ledger.SetManuscriptAnnotationStatus(sessionID, manuscriptID, tail, body.Status); err != nil {
		if errors.Is(err, ledger.ErrManuscriptNotFound) {
			WriteAPIError(w, "not_found", "unknown annotation", nil)
			return
		}
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	if err := s.recordManuscriptEvent(sessionID, "manuscript_annotation_resolved", map[string]any{
		"manuscript_id": manuscriptID, "annotation_id": tail, "status": body.Status,
	}); err != nil {
		WriteAPIError(w, "internal", "annotation event failed: "+err.Error(), nil)
		return
	}
	s.writeManuscriptDetail(w, sessionID, manuscriptID, http.StatusOK)
}

// recordManuscriptEvent appends an informational publication event with the
// durable spool fallback. A failure means neither the ledger nor the spool
// accepted it, so the caller refuses instead of leaving silent state.
func (s *Server) recordManuscriptEvent(sessionID, eventType string, payload map[string]any) error {
	// Commit-class events (e.g. manuscript_deleted) MUST be Ed25519-signed so
	// VerifyChain stays clean across future schema migrations.
	if commitKey := s.signingKeyOrNil(); ledger.CommitEventTypes[eventType] && len(commitKey) == kcrypto.Ed25519PrivateKeySize {
		_, err := s.ledger.AppendSignedEvent(sessionID, eventType, payload, commitKey)
		return err
	}
	// A spooled event is durable and replays on the next open; only a failure
	// of BOTH the ledger and the spool refuses the request.
	_, err := s.ledger.AppendEventWithSpool(sessionID, eventType, payload)
	return err
}

// observeManuscriptBuild records one build outcome. Metrics are observational:
// they never change the build result.
func (s *Server) observeManuscriptBuild(err error, elapsed time.Duration) {
	result := "success"
	if err != nil {
		result = "failure"
	}
	s.manuscriptMu.Lock()
	defer s.manuscriptMu.Unlock()
	if s.manuscriptBuilds == nil {
		s.manuscriptBuilds = map[string]int64{}
	}
	s.manuscriptBuilds[result]++
	s.manuscriptBuildSeconds += elapsed.Seconds()
	s.manuscriptBuildCount++
}

// handleManuscriptUpdate edits a draft's title/abstract/scholarly metadata.
// The bridge is re-run so the stored sections and content hash match the
// recomposed source; a built/signed manuscript is reset to draft (its
// artifacts and signoff are cleared) so metadata can be corrected without
// recreating the manuscript. A deposit-ready manuscript is evidence and is
// refused.
func (s *Server) handleManuscriptUpdate(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	var body struct {
		Title             string               `json:"title"`
		Subtitle          string               `json:"subtitle,omitempty"`
		DocumentType      string               `json:"document_type,omitempty"`
		Authors           []string             `json:"authors,omitempty"`
		StructuredAuthors []map[string]any     `json:"structured_authors,omitempty"`
		LayoutProfile     string               `json:"layout_profile,omitempty"`
		ReviewTrack       string               `json:"review_track,omitempty"`
		Abstract          string               `json:"abstract"`
		SectionOverrides  map[string]string    `json:"section_overrides,omitempty"`
		Figures           []manuscriptFigureIn `json:"figures,omitempty"`
		Scholarly         map[string]any       `json:"scholarly,omitempty"`
	}
	if err := decodeStrict(r, &body); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid update: %v", err), nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	if ms.State == ledger.ManuscriptStateDepositReady {
		WriteAPIError(w, "manuscript_immutable",
			"a deposit-ready manuscript is staged evidence; create a new draft to change it", nil)
		return
	}
	// Only a scholarly-metadata correction may reopen a reviewed/signed/built
	// manuscript; a title/abstract/prose change still requires a new draft so a
	// reviewed document cannot be silently rewritten.
	if ms.State != ledger.ManuscriptStateDraft {
		// H5 / P-21: reopening signed evidence requires the operator bearer;
		// reopening an unsigned built draft permits either the operator bearer
		// OR an authenticated lab admin of the owning tenant (anonymous 403).
		if ms.Signoff != nil || ms.State == ledger.ManuscriptStateSigned {
			tenant, _, code := s.checkAuth(r)
			if code != http.StatusOK || tenant != "" {
				WriteAPIError(w, "forbidden", "reopening a signed manuscript requires the operator bearer", nil)
				return
			}
		} else if ms.State == ledger.ManuscriptStateBuilt {
			tenant, _, code := s.checkAuth(r)
			if code != http.StatusOK {
				WriteAPIError(w, "forbidden", "reopening a built manuscript requires authentication (operator bearer or signed-in lab admin)", nil)
				return
			}
			if tenant != "" {
				if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
					return
				}
			}
		}
		if len(body.Scholarly) == 0 {
			WriteAPIError(w, "manuscript_immutable",
				"only a draft can be edited; supply scholarly metadata to correct a reviewed manuscript", nil)
			return
		}
		if t := strings.TrimSpace(body.Title); t != "" && t != ms.Title {
			WriteAPIError(w, "manuscript_immutable", "a title change requires a new draft", nil)
			return
		}
		if a := strings.TrimSpace(body.Abstract); a != "" && a != ms.Abstract {
			WriteAPIError(w, "manuscript_immutable", "an abstract change requires a new draft", nil)
			return
		}
	}
	if title := strings.TrimSpace(body.Title); title != "" {
		ms.Title = title
	}
	if abstract := strings.TrimSpace(body.Abstract); abstract != "" {
		ms.Abstract = abstract
	}
	if len(body.Authors) > 0 {
		if rawA, merr := json.Marshal(cleanAuthors(body.Authors)); merr == nil {
			ms.AuthorsJSON = string(rawA)
		}
	} else if len(body.StructuredAuthors) > 0 {
		derived := make([]string, 0, len(body.StructuredAuthors))
		for _, sa := range body.StructuredAuthors {
			if name, _ := sa["name"].(string); strings.TrimSpace(name) != "" {
				derived = append(derived, strings.TrimSpace(name))
			}
		}
		if len(derived) > 0 {
			if rawA, merr := json.Marshal(derived); merr == nil {
				ms.AuthorsJSON = string(rawA)
			}
		}
	}
	// Update evidence metadata fields (scholarly, subtitle, layout, track,
	// structured authors, section overrides) cleanly.
	ev := parseManuscriptEvidence(ms.EvidenceJSON)
	evChanged := false
	if len(body.Scholarly) > 0 {
		existing, _ := ev["_scholarly"].(map[string]any)
		if existing == nil {
			existing = map[string]any{}
		}
		for k, v := range body.Scholarly {
			existing[k] = v
		}
		ev["_scholarly"] = existing
		evChanged = true
	}
	if sub := strings.TrimSpace(body.Subtitle); sub != "" {
		ev["_subtitle"] = sub
		evChanged = true
	}
	if dt := strings.ToLower(strings.TrimSpace(body.DocumentType)); dt != "" {
		switch dt {
		case "academic_preprint", "white_paper", "discovery_dossier", "technical_report":
			ev["_document_type"] = dt
			evChanged = true
		default:
			WriteAPIError(w, "bad_request", "document_type must be academic_preprint, white_paper, discovery_dossier, or technical_report", nil)
			return
		}
	}
	if body.Figures != nil {
		figs, ok := figurePayload(w, body.Figures)
		if !ok {
			return
		}
		if rawFigs, merr := json.Marshal(figs); merr == nil {
			ms.FiguresJSON = string(rawFigs)
		}
	}
	if lp := strings.ToLower(strings.TrimSpace(body.LayoutProfile)); lp != "" {
		if lp != "single" && lp != "twocolumn" {
			WriteAPIError(w, "bad_request", "layout_profile must be 'single' or 'twocolumn'", nil)
			return
		}
		ev["_layout_profile"] = lp
		evChanged = true
	}
	if rt := strings.ToLower(strings.TrimSpace(body.ReviewTrack)); rt != "" {
		ev["_review_track"] = rt
		evChanged = true
	}
	if len(body.StructuredAuthors) > 0 {
		ev["_structured_authors"] = body.StructuredAuthors
		evChanged = true
	}
	if body.SectionOverrides != nil {
		ev["_section_overrides"] = body.SectionOverrides
		evChanged = true
	}
	if evChanged {
		if rawEv, merr := json.Marshal(ev); merr == nil {
			ms.EvidenceJSON = string(rawEv)
		}
	}
	// Recompose from the stored campaign/evidence so the declarations section
	// and content hash reflect the edit. Hashing stale stored sections was the
	// source of the post-update 409 source_changed.
	req, reqErr := s.storedManuscriptRequest(ms, false)
	if reqErr != nil {
		WriteAPIError(w, "bad_request", "stored manuscript cannot be recomposed: "+reqErr.Error(), nil)
		return
	}
	resp, _, berr := s.callManuscriptBridge(r.Context(), req)
	if berr != nil {
		writeBridgeUnavailable(w, "manuscript_update", berr.Error())
		return
	}
	if !resp.OK {
		WriteAPIError(w, manuscriptErrorCode(resp.ErrorCode), resp.Error, nil)
		return
	}
	if err := verifyBridgeFigureHashes(req.Figures, resp.FigureSHA); err != nil {
		WriteAPIError(w, bridgeErrorCode(err), err.Error(), nil)
		return
	}
	// H2: capture pre-reopen state & content hash BEFORE overwriting ms.ContentHash.
	previousState, previousHash := ms.State, ms.ContentHash
	ms.Title = resp.Title
	ms.Abstract = resp.Abstract
	ms.Sections = manuscriptSections(resp.Sections)
	if len(resp.FigureSHA) > 0 {
		if rawSHA, merr := json.Marshal(resp.FigureSHA); merr == nil {
			ms.FigureSHAJSON = string(rawSHA)
		}
	}
	ms.ContentHash = manuscriptContentHash(resp.Title, resp.Abstract, resp.Sections, ms.Citations, req.Figures, resp.FigureSHA)
	ms.ReviewJSON = "{}"
	if previousState != ledger.ManuscriptStateDraft {
		if err := s.ledger.ResetManuscriptToDraft(sessionID, id); err != nil {
			WriteAPIError(w, "internal", "manuscript reset failed: "+err.Error(), nil)
			return
		}
		if err := s.recordManuscriptEvent(sessionID, "manuscript_reopened", map[string]any{
			"manuscript_id": id, "from_state": previousState, "previous_content_hash": previousHash,
		}); err != nil {
			WriteAPIError(w, "internal", "manuscript event failed: "+err.Error(), nil)
			return
		}
	}
	if err := s.ledger.UpdateManuscriptDraft(ms); err != nil {
		WriteAPIError(w, "internal", "manuscript update failed: "+err.Error(), nil)
		return
	}
	if err := s.recordManuscriptEvent(sessionID, "manuscript_updated", map[string]any{
		"manuscript_id": id, "content_hash": ms.ContentHash,
	}); err != nil {
		WriteAPIError(w, "internal", "manuscript event failed: "+err.Error(), nil)
		return
	}
	s.writeManuscriptDetail(w, sessionID, id, http.StatusOK)
}

// handleManuscriptDelete removes a manuscript and its artifacts. A draft can
// be deleted by a session caller; a signed/built/deposit_ready record is
// evidence and requires the operator bearer. The deletion itself is sealed
// with the hashes before the rows are removed.
func (s *Server) handleManuscriptDelete(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	evidence := ms.Signoff != nil || ms.State == ledger.ManuscriptStateSigned ||
		ms.State == ledger.ManuscriptStateBuilt || ms.State == ledger.ManuscriptStateDepositReady
	if evidence {
		tenant, _, code := s.checkAuth(r)
		if code != http.StatusOK || tenant != "" {
			WriteAPIError(w, "forbidden", "deleting a signed or built manuscript requires the operator bearer", nil)
			return
		}
	}
	if err := s.recordManuscriptEvent(sessionID, "manuscript_deleted", map[string]any{
		"manuscript_id": id, "content_hash": ms.ContentHash, "build_hash": ms.BuildHash,
	}); err != nil {
		WriteAPIError(w, "internal", "manuscript event failed: "+err.Error(), nil)
		return
	}
	if err := s.ledger.DeleteManuscript(sessionID, id); err != nil {
		WriteAPIError(w, "internal", "manuscript delete failed: "+err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": id})
}

const defaultManuscriptArtifactCeiling = 256 << 20 // 256 MiB per session

func manuscriptArtifactCeiling() int64 {
	if raw := strings.TrimSpace(os.Getenv("KUBONA_MANUSCRIPT_ARTIFACT_CEILING_BYTES")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return defaultManuscriptArtifactCeiling
}

// verifyBridgeFigureHashes recomputes submitted figure hashes so the content
// hash never depends on an unverified compute-plane assertion.
func verifyBridgeFigureHashes(figures []map[string]any, hashes map[string]string) error {
	for name, expected := range hashes {
		var raw []byte
		for _, f := range figures {
			if f["name"] == name {
				if b64, _ := f["content_b64"].(string); b64 != "" {
					raw, _ = base64.StdEncoding.DecodeString(b64)
				}
				break
			}
		}
		sum := kcrypto.HashSHA256(raw)
		if len(raw) == 0 || expected != hex.EncodeToString(sum[:]) {
			return fmt.Errorf("bridge figure hash does not match the submitted bytes")
		}
	}
	return nil
}

func artifactSetBytes(artifacts map[string][]byte) int64 {
	var total int64
	for _, raw := range artifacts {
		total += int64(len(raw))
	}
	return total
}

// checkArtifactCeiling bounds one session's stored artifact bytes. Replacing
// this manuscript's set counts its own previous bytes once.
func (s *Server) checkArtifactCeiling(ms *ledger.Manuscript, artifacts map[string][]byte) error {
	current, err := s.ledger.ManuscriptArtifactBytesForSession(ms.SessionID)
	if err != nil {
		return err
	}
	own, err := s.ledger.ManuscriptArtifactBytesForManuscript(ms.ID)
	if err != nil {
		return err
	}
	next := current - own + artifactSetBytes(artifacts)
	ceiling := manuscriptArtifactCeiling()
	if next > ceiling {
		return &manuscriptRefusal{
			code: "artifact_ceiling_exceeded",
			message: fmt.Sprintf("artifact set would use %d bytes, above the %d-byte session ceiling; delete old drafts or raise KUBONA_MANUSCRIPT_ARTIFACT_CEILING_BYTES",
				next, ceiling),
		}
	}
	return nil
}

// handleManuscriptCitations replaces a draft's reference list and recomposes
// the document (the introduction cites in order). Only drafts are editable;
// a claim-bound citation must resolve in this session.
func (s *Server) handleManuscriptCitations(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodPut {
		WriteAPIError(w, "method_not_allowed", "citations are PUT-only (replace the list)", nil)
		return
	}
	if !s.manuscriptWorkAllowed(w, r) {
		return
	}
	var body struct {
		Citations []manuscriptCiteIn `json:"citations"`
	}
	if err := decodeStrict(r, &body); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid citations: %v", err), nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	if ms.State != ledger.ManuscriptStateDraft {
		WriteAPIError(w, "manuscript_immutable",
			"only a draft can change references; create a new draft for changed content", nil)
		return
	}
	verifiedClaims := map[string]bool{}
	for _, c := range body.Citations {
		if c.ClaimID == "" {
			continue
		}
		claim, _, _, cerr := s.ledger.ClaimProvenance(sessionID, c.ClaimID)
		if cerr != nil || claim == nil {
			WriteAPIError(w, "bad_request",
				fmt.Sprintf("citation claim %q was not found in this session", c.ClaimID), nil)
			return
		}
		verifiedClaims[c.ClaimID] = true
	}
	req, err := s.storedManuscriptRequest(ms, false)
	if err != nil {
		WriteAPIError(w, "internal", "manuscript snapshot is unreadable", nil)
		return
	}
	req.Citations = citePayload(body.Citations)
	resp, _, err := s.callManuscriptBridge(r.Context(), req)
	if err != nil {
		writeBridgeUnavailable(w, "manuscript_citations", err.Error())
		return
	}
	if !resp.OK {
		WriteAPIError(w, manuscriptErrorCode(resp.ErrorCode), resp.Error, nil)
		return
	}
	if err := verifyBridgeFigureHashes(req.Figures, resp.FigureSHA); err != nil {
		WriteAPIError(w, bridgeErrorCode(err), err.Error(), nil)
		return
	}
	citationInput := body.Citations
	if len(resp.Citations) > 0 {
		citationInput = resp.Citations
	}
	storedCitations := manuscriptCitations(citationInput)
	for i := range storedCitations {
		storedCitations[i].Verified = storedCitations[i].ClaimID != "" && verifiedClaims[storedCitations[i].ClaimID]
	}
	ms.Title = resp.Title
	ms.Abstract = resp.Abstract
	ms.Sections = manuscriptSections(resp.Sections)
	ms.Citations = storedCitations
	ms.ContentHash = manuscriptContentHash(resp.Title, resp.Abstract, resp.Sections, storedCitations, req.Figures, resp.FigureSHA)
	ms.ReviewJSON = nonEmptyJSON(resp.Review)
	if err := s.ledger.UpdateManuscriptDraft(ms); err != nil {
		WriteAPIError(w, "internal", "citation update failed: "+err.Error(), nil)
		return
	}
	if err := s.recordManuscriptEvent(sessionID, "manuscript_updated", map[string]any{
		"manuscript_id": id, "content_hash": ms.ContentHash, "citations": len(storedCitations),
	}); err != nil {
		WriteAPIError(w, "internal", "manuscript event failed: "+err.Error(), nil)
		return
	}
	s.writeManuscriptDetail(w, sessionID, id, http.StatusOK)
}

func extractStructuredAuthors(evidenceJSON string) []prov.StructuredAuthor {
	ev := parseManuscriptEvidence(evidenceJSON)
	if ev == nil {
		return nil
	}
	raw, ok := ev["_structured_authors"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []prov.StructuredAuthor
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

func (s *Server) buildManuscriptProvBundle(sessionID string, ms *ledger.Manuscript) prov.Bundle {
	bundle := prov.Bundle{
		SessionID: sessionID, ManuscriptID: ms.ID, Title: ms.Title,
		ContentHash: ms.ContentHash, CreatedAt: ms.CreatedAt,
	}
	if strings.TrimSpace(ms.AuthorsJSON) != "" {
		_ = json.Unmarshal([]byte(ms.AuthorsJSON), &bundle.Authors)
	}
	bundle.StructuredAuthors = extractStructuredAuthors(ms.EvidenceJSON)
	if claims, err := s.ledger.ListClaimRecords(sessionID, 200); err == nil {
		for _, c := range claims {
			var ref struct {
				JobID string `json:"job_id"`
			}
			_ = json.Unmarshal([]byte(c.Evidence), &ref)
			bundle.Claims = append(bundle.Claims, prov.Claim{
				ID: c.ID, Statement: c.Statement, Verdict: c.Verdict,
				CreatedAt: c.CreatedAt, JobID: ref.JobID,
			})
		}
	}
	if jobsList, err := s.ledger.ListJobRecords(sessionID, 200); err == nil {
		for _, j := range jobsList {
			bundle.Jobs = append(bundle.Jobs, prov.Job{
				ID: j.ID, Type: j.JobType, Status: j.Status,
				CreatedAt: j.CreatedAt, CompletedAt: j.CompletedAt,
			})
		}
	}
	if hyps, err := s.ledger.ListHypotheses(sessionID, 200); err == nil {
		for _, h := range hyps {
			bundle.Hypotheses = append(bundle.Hypotheses, prov.Hypothesis{
				ID: h.ID, Statement: h.Statement, Status: h.Status,
				Source: h.Source, ClaimID: h.ClaimID,
			})
		}
	}
	if plansList, err := s.ledger.ListPlans(sessionID, 200); err == nil {
		for _, p := range plansList {
			bundle.Plans = append(bundle.Plans, prov.Plan{
				ID: p.ID, HypothesisID: p.HypothesisID, Status: p.Status, JobID: p.JobID,
			})
		}
	}
	if strings.TrimSpace(ms.VerificationJSON) != "" {
		var rep verify.Report
		if json.Unmarshal([]byte(ms.VerificationJSON), &rep) == nil {
			bundle.Verification = &prov.Verification{
				Status: rep.Summary.Status, CheckedAt: rep.CheckedAt,
			}
		}
	}
	if ms.Signoff != nil {
		signerRole := "operator"
		if len(s.reviewerVerifyKeys()) > 0 && !s.isReviewerPublicKey(ms.Signoff.SignerPubKey) {
			signerRole = "lab_admin"
		}
		bundle.Signoff = &prov.Signoff{
			Signer: ms.Signoff.SignerPubKey, SignerRole: signerRole,
			SignedAt: ms.Signoff.SignedAt, ContentHash: ms.Signoff.ContentHash,
		}
	}
	return bundle
}

// handleManuscriptExport serves a read-only RO-Crate 1.2 + W3C PROV-JSON +
// CRediT attribution bundle for a stored manuscript over HTTP so the Console
// and external archival tools have parity with `kubonad manuscript-export`.
func (s *Server) handleManuscriptExport(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "manuscript export is GET-only", nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript lookup failed", nil)
		return
	}
	bundle := s.buildManuscriptProvBundle(sessionID, ms)
	exportFmt := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if exportFmt == "arxiv-tar" {
		if !s.requirePublicationGate(w, sessionID, ms, inferManuscriptTrack(ms), "arXiv tarball export") {
			return
		}
		s.serveArxivTarGZ(w, sessionID, ms)
		return
	}
	provJSON := prov.BuildPROVJSON(bundle)
	credit := map[string]any{
		"version":      "credit-v1",
		"contributors": prov.Contributors(bundle),
	}
	artifactHashes := map[string]string{}
	artifactSizes := map[string]int64{}
	for _, a := range ms.Artifacts {
		if a.Name != "" {
			k := "artifacts/" + strings.TrimPrefix(a.Name, "/")
			artifactHashes[k] = a.SHA256
			artifactSizes[k] = a.Size
		}
	}
	ev := parseManuscriptEvidence(ms.EvidenceJSON)
	scholarly, _ := ev["_scholarly"].(map[string]any)
	licenseStr, _ := scholarly["license"].(string)
	if strings.TrimSpace(licenseStr) == "" {
		licenseStr = "https://creativecommons.org/licenses/by/4.0/"
	}
	authorRefs := []map[string]any{}
	for _, c := range prov.Contributors(bundle) {
		if c.Type == "declared-author" {
			authorRefs = append(authorRefs, map[string]any{"@id": c.ID})
		}
	}
	rootDataset := map[string]any{
		"@id":           "./",
		"@type":         "Dataset",
		"name":          ms.Title,
		"description":   ms.Abstract,
		"datePublished": ms.CreatedAt,
		"identifier":    ms.ID,
		"cite-as":       "urn:kubona:manuscript:" + ms.ID,
		"contentHash":   ms.ContentHash,
		"license":       normalizeLicenseForROCRate(licenseStr),
	}
	authorRefs, authorNodes := rocrateAuthorGraph(bundle)
	if len(authorRefs) > 0 {
		rootDataset["author"] = authorRefs
	}
	graph := []map[string]any{
		{
			"@id":        "ro-crate-metadata.json",
			"@type":      "CreativeWork",
			"conformsTo": map[string]any{"@id": ROCRateProfile1_2},
			"about":      map[string]any{"@id": "./"},
		},
		rootDataset,
	}
	graph = append(graph, authorNodes...)
	if ms.Signoff != nil {
		graph = append(graph, map[string]any{
			"@id": "#signoff", "@type": "EndorsementRating",
			"signer": ms.Signoff.SignerPubKey, "signature": ms.Signoff.Signature,
			"contentHash": ms.Signoff.ContentHash, "expiry": ms.Signoff.Expiry,
			"datePublished": ms.Signoff.SignedAt,
		})
	}
	names := make([]string, 0, len(artifactHashes))
	for name := range artifactHashes {
		names = append(names, name)
	}
	sort.Strings(names)
	hasPart := make([]map[string]any, 0, len(names)+1)
	for _, name := range names {
		hasPart = append(hasPart, map[string]any{"@id": name})
		base := name
		if idx := strings.LastIndex(name, "/"); idx >= 0 {
			base = name[idx+1:]
		}
		fileNode := map[string]any{
			"@id":            name,
			"@type":          "File",
			"name":           base,
			"encodingFormat": manuscriptArtifactMIME(base),
			"sha256":         artifactHashes[name],
		}
		if sz := artifactSizes[name]; sz > 0 {
			fileNode["contentSize"] = sz
		}
		graph = append(graph, fileNode)
	}
	if qecRuns, err := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sessionID, ProvenanceTier: "server_measured", Limit: 200}); err == nil {
		for _, qr := range qecRuns {
			eid := "#qec-run-" + qr.RunID
			hasPart = append(hasPart, map[string]any{"@id": eid})
			graph = append(graph, map[string]any{
				"@id":                eid,
				"@type":              "Dataset",
				"name":               fmt.Sprintf("QEC Run %s (%s [[%d,%d,%d]])", qr.RunID, qr.CodeFamily, qr.N, qr.K, qr.DProved),
				"kubona:codeHash":    qr.CodeCanonicalHash,
				"kubona:pPhysical":   qr.PPhysical,
				"kubona:ler":         qr.LogicalErrorRate,
				"kubona:ciLow":       qr.CILow,
				"kubona:ciHigh":      qr.CIHigh,
				"kubona:measurement": qr.MeasurementStatus,
			})
		}
	}
	if ms.Signoff != nil {
		hasPart = append(hasPart, map[string]any{"@id": "#signoff"})
	}
	graph[1]["hasPart"] = hasPart
	graph = append(graph, prov.ProvOGraph(bundle)...)
	roCrate := map[string]any{
		"@context": []any{
			"https://w3id.org/ro/crate/1.2/context",
			map[string]any{"prov": "http://www.w3.org/ns/prov#", "kubona": "https://kubona.ai/ns#"},
		},
		"@graph": graph,
	}
	s.setFAIRSignpostingHeaders(w, sessionID, ms)
	if exportFmt == "zip" {
		if !s.requirePublicationGate(w, sessionID, ms, inferManuscriptTrack(ms), "RO-Crate ZIP export") {
			return
		}
		s.serveROCrateZIP(w, sessionID, ms, roCrate, provJSON, credit)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"manuscript_id":    ms.ID,
		"session_id":       sessionID,
		"content_hash":     ms.ContentHash,
		"artifact_hashes":  artifactHashes,
		"ro_crate_profile": ROCRateProfile1_2,
		"ro_crate":         roCrate,
		"prov_json":        provJSON,
		"credit":           credit,
	})
}

// handleSessionROCrate serves a session-level RO-Crate 1.2 + W3C PROV-JSON +
// CRediT attribution bundle at GET /api/sessions/{id}/rocrate, covering the
// session's settled jobs, authoritative qec_runs, claims, hypotheses, plans,
// and latest manuscript (when present) without requiring a prior draft click.
func (s *Server) handleSessionROCrate(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "session RO-Crate export is GET-only", nil)
		return
	}
	sess, ok := s.authorizeKnownSession(w, r, sessionID)
	if !ok {
		return
	}
	if sess == nil {
		WriteAPIError(w, "not_found", "unknown session", nil)
		return
	}

	title := strings.TrimSpace(sess.Title)
	if title == "" {
		title = "Kubona Session " + sessionID
	}
	bundle := prov.Bundle{
		SessionID: sessionID,
		Title:     title,
		CreatedAt: sess.CreatedAt.UTC().Format(time.RFC3339),
	}

	var latestMS *ledger.Manuscript
	if msList, err := s.ledger.ListManuscripts(sessionID); err == nil && len(msList) > 0 {
		if full, gerr := s.ledger.GetManuscript(sessionID, msList[0].ID); gerr == nil && full != nil {
			latestMS = full
			bundle.ManuscriptID = full.ID
			bundle.ContentHash = full.ContentHash
			if strings.TrimSpace(full.Title) != "" {
				bundle.Title = full.Title
			}
			if strings.TrimSpace(full.AuthorsJSON) != "" {
				_ = json.Unmarshal([]byte(full.AuthorsJSON), &bundle.Authors)
			}
			bundle.StructuredAuthors = extractStructuredAuthors(full.EvidenceJSON)
			if full.Signoff != nil {
				bundle.Signoff = &prov.Signoff{
					Signer:      full.Signoff.SignerPubKey,
					SignedAt:    full.Signoff.SignedAt,
					ContentHash: full.Signoff.ContentHash,
				}
			}
		}
	}

	if claims, err := s.ledger.ListClaimRecords(sessionID, 200); err == nil {
		for _, c := range claims {
			var ref struct {
				JobID string `json:"job_id"`
			}
			_ = json.Unmarshal([]byte(c.Evidence), &ref)
			bundle.Claims = append(bundle.Claims, prov.Claim{
				ID: c.ID, Statement: c.Statement, Verdict: c.Verdict,
				CreatedAt: c.CreatedAt, JobID: ref.JobID,
			})
		}
	}
	if jobsList, err := s.ledger.ListJobRecords(sessionID, 200); err == nil {
		for _, j := range jobsList {
			bundle.Jobs = append(bundle.Jobs, prov.Job{
				ID: j.ID, Type: j.JobType, Status: j.Status,
				CreatedAt: j.CreatedAt, CompletedAt: j.CompletedAt,
			})
		}
	}
	if hyps, err := s.ledger.ListHypotheses(sessionID, 200); err == nil {
		for _, h := range hyps {
			bundle.Hypotheses = append(bundle.Hypotheses, prov.Hypothesis{
				ID: h.ID, Statement: h.Statement, Status: h.Status,
				Source: h.Source, ClaimID: h.ClaimID,
			})
		}
	}
	if plansList, err := s.ledger.ListPlans(sessionID, 200); err == nil {
		for _, p := range plansList {
			bundle.Plans = append(bundle.Plans, prov.Plan{
				ID: p.ID, HypothesisID: p.HypothesisID, Status: p.Status, JobID: p.JobID,
			})
		}
	}

	qecRuns, _ := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sessionID, ProvenanceTier: "server_measured", Limit: 200})

	provJSON := prov.BuildPROVJSON(bundle)
	credit := map[string]any{
		"version":      "credit-v1",
		"contributors": prov.Contributors(bundle),
	}

	graph := []map[string]any{
		{
			"@id":        "ro-crate-metadata.json",
			"@type":      "CreativeWork",
			"conformsTo": map[string]any{"@id": ROCRateProfile1_2},
			"about":      map[string]any{"@id": "./"},
		},
		{
			"@id":           "./",
			"@type":         "Dataset",
			"name":          bundle.Title,
			"datePublished": bundle.CreatedAt,
			"identifier":    sessionID,
			"cite-as":       "urn:kubona:session:" + sessionID,
			"license":       manuscriptLicense(latestMS),
		},
	}
	sessionAuthorRefs, sessionAuthorNodes := rocrateAuthorGraph(bundle)
	graph[1]["author"] = sessionAuthorRefs
	graph = append(graph, sessionAuthorNodes...)
	if bundle.ContentHash != "" {
		graph[1]["contentHash"] = bundle.ContentHash
	}
	hasPart := make([]map[string]any, 0, len(qecRuns)+1)
	for _, qr := range qecRuns {
		eid := "#qec-run-" + qr.RunID
		hasPart = append(hasPart, map[string]any{"@id": eid})
		graph = append(graph, map[string]any{
			"@id":                eid,
			"@type":              "Dataset",
			"name":               fmt.Sprintf("QEC Run %s (%s [[%d,%d,%d]])", qr.RunID, qr.CodeFamily, qr.N, qr.K, qr.DProved),
			"kubona:codeHash":    qr.CodeCanonicalHash,
			"kubona:pPhysical":   qr.PPhysical,
			"kubona:ler":         qr.LogicalErrorRate,
			"kubona:ciLow":       qr.CILow,
			"kubona:ciHigh":      qr.CIHigh,
			"kubona:measurement": qr.MeasurementStatus,
		})
	}
	if latestMS != nil && latestMS.Signoff != nil {
		hasPart = append(hasPart, map[string]any{"@id": "#signoff"})
		graph = append(graph, map[string]any{
			"@id":           "#signoff",
			"@type":         "EndorsementRating",
			"signer":        latestMS.Signoff.SignerPubKey,
			"signature":     latestMS.Signoff.Signature,
			"contentHash":   latestMS.Signoff.ContentHash,
			"datePublished": latestMS.Signoff.SignedAt,
		})
	}
	if len(hasPart) > 0 {
		graph[1]["hasPart"] = hasPart
	}
	graph = append(graph, prov.ProvOGraph(bundle)...)

	roCrate := map[string]any{
		"@context": []any{
			"https://w3id.org/ro/crate/1.2/context",
			map[string]any{"prov": "http://www.w3.org/ns/prov#", "kubona": "https://kubona.ai/ns#"},
		},
		"@graph": graph,
	}

	if latestMS != nil {
		s.setFAIRSignpostingHeaders(w, sessionID, latestMS)
	} else {
		w.Header().Set("X-Kubona-RO-Crate-Profile", ROCRateProfile1_2)
		w.Header().Add("Link", fmt.Sprintf("<%s>; rel=\"conformsTo\"", ROCRateProfile1_2))
		w.Header().Add("Link", fmt.Sprintf("<urn:kubona:session:%s>; rel=\"cite-as\"", sessionID))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":       sessionID,
		"manuscript_id":    bundle.ManuscriptID,
		"content_hash":     bundle.ContentHash,
		"jobs_count":       len(bundle.Jobs),
		"qec_runs_count":   len(qecRuns),
		"ro_crate_profile": ROCRateProfile1_2,
		"ro_crate":         roCrate,
		"prov_json":        provJSON,
		"credit":           credit,
	})
}

func normalizeCitationDOI(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, prefix := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"} {
		s = strings.TrimPrefix(s, prefix)
	}
	return strings.Trim(strings.TrimSpace(s), "/.")
}

func extractCitationArxivID(fields ...string) string {
	for _, raw := range fields {
		s := strings.ToLower(strings.TrimSpace(raw))
		if s == "" {
			continue
		}
		for _, marker := range []string{"arxiv.org/abs/", "arxiv.org/pdf/", "arxiv:", "10.48550/arxiv."} {
			if idx := strings.Index(s, marker); idx >= 0 {
				rest := strings.TrimSpace(s[idx+len(marker):])
				rest = strings.TrimSuffix(rest, ".pdf")
				// Strip trailing version suffix (v1, v2) so v1 and v2 deduplicate cleanly
				if vIdx := strings.LastIndex(rest, "v"); vIdx > 4 {
					allDigits := true
					for _, ch := range rest[vIdx+1:] {
						if ch < '0' || ch > '9' {
							allDigits = false
							break
						}
					}
					if allDigits && vIdx+1 < len(rest) {
						rest = rest[:vIdx]
					}
				}
				if rest != "" {
					return rest
				}
			}
		}
	}
	return ""
}

func normalizeCitationTitle(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}
