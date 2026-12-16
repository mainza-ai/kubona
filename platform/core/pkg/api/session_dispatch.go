package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
)

// handleSessionByID routes /api/sessions/{id} and all session-scoped sub-resources.
func (s *Server) handleSessionByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
	if sid, ok := experimentExportPath(id); ok {
		s.handleExperimentExport(w, r, sid)
		return
	}
	if strings.HasSuffix(id, "/rocrate") {
		s.handleSessionROCrate(w, r, strings.TrimSuffix(id, "/rocrate"))
		return
	}
	if sid, rest, ok := manuscriptSubpath(id); ok {
		s.handleManuscriptRoute(w, r, sid, rest)
		return
	}
	if sid, entryID, ok := bibliographySubpath(id); ok {
		s.handleSessionBibliography(w, r, sid, entryID)
		return
	}
	if sid, rest, ok := hypothesisSubpath(id); ok {
		s.handleHypothesisRoute(w, r, sid, rest)
		return
	}
	if sid, rest, ok := planSubpath(id); ok {
		s.handlePlanRoute(w, r, sid, rest)
		return
	}
	if sid, planID, ok := approvalSubpath(id); ok {
		s.handleApprovalsRoute(w, r, sid, planID)
		return
	}
	if sid, approvalID, ok := toolApprovalSubpath(id); ok {
		s.handleToolApprovalsRoute(w, r, sid, approvalID)
		return
	}
	if sid, rest, ok := autonomySubpath(id); ok {
		s.handleAutonomyRoute(w, r, sid, rest)
		return
	}
	if sid, rest, ok := receiptSubpath(id); ok {
		s.handleReceiptsRoute(w, r, sid, rest)
		return
	}
	if sid, ok := agenticDigestSubpath(id); ok {
		s.handleAgenticDigest(w, r, sid)
		return
	}
	if sid, ok := agenticModeSubpath(id); ok {
		s.handleAgenticModeRoute(w, r, sid)
		return
	}
	if sid, rest, ok := labKnowledgeSubpath(id); ok {
		s.handleLabKnowledgeRoute(w, r, sid, rest)
		return
	}
	if sid, ok := researchGraphSubpath(id); ok {
		s.handleResearchGraph(w, r, sid)
		return
	}
	if sid, rest, ok := discoveryClaimsSubpath(id); ok {
		s.handleDiscoveryClaimsRoute(w, r, sid, rest)
		return
	}
	if sid, rest, ok := missionSubpath(id); ok {
		s.handleMissionRoute(w, r, sid, rest)
		return
	}
	if sid, rest, ok := statsSubpath(id); ok {
		s.handleStatsRoute(w, r, sid, rest)
		return
	}
	if sid, rest, ok := discoveryLoopSubpath(id); ok {
		s.handleDiscoveryLoopRoute(w, r, sid, rest)
		return
	}
	if strings.HasSuffix(id, "/formal-verifications") {
		s.handleFormalVerification(w, r, strings.TrimSuffix(id, "/formal-verifications"))
		return
	}
	if sid, jobID, annotationID, ok := jobAnnotationSubpath(id); ok {
		s.handleJobAnnotationsRoute(w, r, sid, jobID, annotationID)
		return
	}
	if sid, obsID, ok := observationSubpath(id); ok {
		s.handleToolObservation(w, r, sid, obsID)
		return
	}
	if strings.HasSuffix(id, "/frontier-dossier") {
		s.handleFrontierDossier(w, r, strings.TrimSuffix(id, "/frontier-dossier"))
		return
	}
	if strings.HasSuffix(id, "/messages") {
		s.handleSessionMessages(w, r, strings.TrimSuffix(id, "/messages"))
		return
	}
	if strings.HasSuffix(id, "/campaign/synthesize") {
		s.handleSessionCampaignSynthesize(w, r, strings.TrimSuffix(id, "/campaign/synthesize"))
		return
	}
	if strings.HasSuffix(id, "/workflows") {
		s.handleSessionWorkflows(w, r, strings.TrimSuffix(id, "/workflows"))
		return
	}
	if strings.Contains(id, "/claims/") {
		parts := strings.SplitN(id, "/claims/", 2)
		if s.handleSessionClaimSubresource(w, r, parts[0], parts[1]) {
			return
		}
	}
	if strings.HasSuffix(id, "/claims") {
		s.handleSessionClaimsList(w, r, strings.TrimSuffix(id, "/claims"))
		return
	}
	if strings.HasSuffix(id, "/campaign/versions") {
		s.handleSessionCampaignVersions(w, r, strings.TrimSuffix(id, "/campaign/versions"))
		return
	}
	if strings.HasSuffix(id, "/campaign") {
		s.handleSessionCampaign(w, r, strings.TrimSuffix(id, "/campaign"))
		return
	}
	if strings.HasSuffix(id, "/campaign/flight-recorder") || strings.HasSuffix(id, "/flight-recorder") {
		sessionID := strings.TrimSuffix(strings.TrimSuffix(id, "/campaign/flight-recorder"), "/flight-recorder")
		s.handleCampaignFlightRecorder(w, r, sessionID)
		return
	}
	if strings.HasSuffix(id, "/loops/settle") {
		s.handleLoopSettle(w, r, strings.TrimSuffix(id, "/loops/settle"))
		return
	}
	if id == "" {
		WriteAPIError(w, "bad_request", "missing session id", nil)
		return
	}
	switch r.Method {
	case http.MethodPatch:
		s.handleSessionPatch(w, r, id)
	case http.MethodDelete:
		s.handleSessionDelete(w, r, id)
	default:
		s.handleSessionGet(w, r, id)
	}
}

func (s *Server) handleSessionMessages(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "GET, DELETE")
		WriteAPIError(w, "method_not_allowed", "messages supports GET and DELETE", nil)
		return
	}
	// T-09b: known session — bind caller to session tenant. Ghosts
	// keep legacy behavior; the clear-chat DELETE is destruction,
	// so it takes the same gate as the read.
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	if r.Method == http.MethodDelete {
		// Operator "clear chat": messages gone, session + campaign +
		// ledger history survive, erasure sealed as an event.
		n, err := s.sessionMgr.ClearMessages(sessionID)
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"cleared": true, "deleted": n, "session_id": sessionID})
		return
	}
	msgs, err := s.sessionMgr.GetMessages(sessionID)
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

func (s *Server) handleSessionCampaignSynthesize(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		WriteAPIError(w, "method_not_allowed", "campaign/synthesize supports POST", nil)
		return
	}
	var req struct {
		Prompt string `json:"prompt"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	// T-09b: known session — bind caller to session tenant (this
	// endpoint also writes campaign state, so the gate covers both).
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	sess, err := s.sessionMgr.GetSession(sessionID)
	if err != nil {
		WriteAPIError(w, "not_found", "session not found", nil)
		return
	}
	prompt := req.Prompt
	if prompt == "" {
		prompt = sess.Title
	}
	if rawState, gerr := s.ledger.GetCampaignState(sessionID); gerr == nil && len(rawState) > 0 {
		var existing agents.CampaignState
		if json.Unmarshal(rawState, &existing) == nil &&
			(existing.Epistemics != nil || existing.Notebook != nil || len(existing.Trajectory) > 0) {
			WriteAPIError(w, "revision_conflict", "campaign already carries measured evidence; a new proposal cannot overwrite it", nil)
			return
		}
	}
	state, err := agents.BuildCampaignProposal(r.Context(), sessionID, prompt, "", s.bridgeClient())
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	stateBytes, _ := json.Marshal(state)
	s.ledger.SaveCampaignStateWithTrigger(sessionID, stateBytes, triggerLabel("synthesize", prompt))
	s.ledger.AppendEvent(sessionID, "campaign_synthesized", map[string]any{
		"target": state.TargetSystem,
		"prompt": prompt,
	})
	writeJSON(w, http.StatusOK, state)
}

// handleSessionWorkflows returns the newest-first workflow journal for a session.
// A repair_required row means an executor was interrupted; it is never presented as completed.
func (s *Server) handleSessionWorkflows(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		WriteAPIError(w, "method_not_allowed", "workflows supports GET", nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	runs, err := s.ledger.ListWorkflowRuns(sessionID, limit)
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	if runs == nil {
		runs = []ledger.WorkflowRun{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflows": runs})
}

func (s *Server) handleSessionClaimSubresource(w http.ResponseWriter, r *http.Request, sessionID, rest string) bool {
	if strings.HasSuffix(rest, "/evidence") {
		s.handleClaimEvidence(w, r, sessionID, strings.TrimSuffix(rest, "/evidence"))
		return true
	}
	if strings.HasSuffix(rest, "/provenance") {
		s.handleClaimProvenance(w, r, sessionID, strings.TrimSuffix(rest, "/provenance"))
		return true
	}
	claimID := strings.TrimSuffix(strings.TrimSuffix(rest, "/reviews"), "/review")
	if claimID != "" && (strings.HasSuffix(rest, "/reviews") || strings.HasSuffix(rest, "/review")) {
		s.handleClaimReviews(w, r, sessionID, claimID, rest)
		return true
	}
	return false
}

// handleClaimEvidence records one typed evidence link (B4). Measured rows are derived
// from the job row (id + result digest); the client cannot state its own digest.
func (s *Server) handleClaimEvidence(w http.ResponseWriter, r *http.Request, sessionID, claimID string) {
	if claimID == "" || strings.Contains(claimID, "/") {
		WriteAPIError(w, "bad_request", "evidence path is /claims/{claim_id}/evidence", nil)
		return
	}
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "claim evidence is POST-only", nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	claim, cerr := s.ledger.GetClaimRecord(sessionID, claimID)
	if cerr != nil {
		WriteAPIError(w, "internal", "claim read failed", nil)
		return
	}
	if claim == nil {
		WriteAPIError(w, "not_found", "unknown claim for this session", nil)
		return
	}
	var req struct {
		Kind             string `json:"kind"`
		JobID            string `json:"job_id"`
		SourceRef        string `json:"source_ref"`
		ReceiptEntryHash string `json:"receipt_entry_hash"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid evidence request: %v", err), nil)
		return
	}
	ev := ledger.ClaimEvidence{Kind: strings.TrimSpace(req.Kind), SourceRef: strings.TrimSpace(req.SourceRef), ReceiptEntryHash: req.ReceiptEntryHash}
	switch ev.Kind {
	case "job_result", "classical_anchor":
		if s.jobRunner == nil {
			WriteAPIError(w, "server_misconfigured", "job runner unavailable: measured evidence cannot be linked", nil)
			return
		}
		job, jerr := s.jobRunner.GetJob(strings.TrimSpace(req.JobID))
		if jerr != nil || job == nil || job.SessionID != sessionID {
			WriteAPIError(w, "not_found", "unknown job for this session", nil)
			return
		}
		ev.JobID = job.ID
		ev.ResultSHA256 = ledger.ResultDigest(job.ResultJSON)
	}
	if err := s.ledger.AddClaimEvidence(sessionID, claimID, ev); err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "claim_id": claimID, "evidence": ev})
}

func (s *Server) handleClaimProvenance(w http.ResponseWriter, r *http.Request, sessionID, claimID string) {
	if claimID == "" || strings.Contains(claimID, "/") {
		WriteAPIError(w, "bad_request", "provenance path is /claims/{claim_id}/provenance", nil)
		return
	}
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "claim provenance is GET-only", nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	claim, evidence, summary, err := s.ledger.ClaimProvenance(sessionID, claimID)
	if err != nil {
		WriteAPIError(w, "internal", "claim provenance read failed", nil)
		return
	}
	if claim == nil {
		WriteAPIError(w, "not_found", "unknown claim for this session", nil)
		return
	}
	if evidence == nil {
		evidence = []ledger.ClaimEvidence{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "claim": claim, "evidence": evidence, "summary": summary,
	})
}

func (s *Server) handleClaimReviews(w http.ResponseWriter, r *http.Request, sessionID, claimID, rest string) {
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	if r.Method == http.MethodGet || strings.HasSuffix(rest, "/reviews") {
		reviews, err := s.ledger.ListClaimReviews(sessionID, claimID, 50)
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		if reviews == nil {
			reviews = []ledger.ClaimReview{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"reviews": reviews})
		return
	}
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "method not allowed", nil)
		return
	}
	var req struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
		Evidence string `json:"evidence_json"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid review request: %v", err), nil)
		return
	}
	reviewer := s.callerActor(r)
	rec, err := s.ledger.MintClaimReviewSigned(sessionID, claimID, req.Decision, req.Reason, reviewer, req.Evidence, s.signingKeyOrNil())
	if err != nil {
		if errors.Is(err, ledger.ErrAnchorMissing) {
			WriteAPIError(w, "anchor_missing", err.Error(), nil)
			return
		}
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"review": rec})
}

func (s *Server) handleSessionClaimsList(w http.ResponseWriter, r *http.Request, sessionID string) {
	// T-09b: ghosts resolve to an empty list (documented contract);
	// known sessions bind caller to session tenant.
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 200 {
		limit = 200
	}
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			offset = n
		}
	}
	records, hasMore, err := s.ledger.ListClaimRecordsPage(sessionID, limit, offset)
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	if records == nil {
		records = []ledger.ClaimRecord{}
	}
	nextOffset := offset + len(records)
	writeJSON(w, http.StatusOK, map[string]any{
		"claims": records, "offset": offset, "limit": limit,
		"next_offset": nextOffset, "has_more": hasMore,
	})
}

func (s *Server) handleSessionCampaignVersions(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		WriteAPIError(w, "method_not_allowed", "campaign/versions supports GET", nil)
		return
	}
	// T-09b: ghosts resolve to an empty list (documented contract);
	// known sessions bind caller to session tenant.
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 200 {
		limit = 200
	}
	versions, err := s.ledger.GetCampaignVersions(sessionID, limit)
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	if versions == nil {
		versions = []ledger.CampaignVersion{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": versions})
}

func (s *Server) handleSessionCampaign(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		w.Header().Set("Allow", "GET, PUT")
		WriteAPIError(w, "method_not_allowed", "campaign supports GET and PUT", nil)
		return
	}
	// T-09b: known session — bind caller to session tenant. Ghosts
	// keep legacy behavior below (state serve or synthesize path).
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	if r.Method == http.MethodPut {
		s.putCampaignAtRevision(w, r, sessionID)
		return
	}
	rawState, rev, err := s.ledger.GetCampaignStateWithRevision(sessionID)
	if err == nil && len(rawState) > 0 {
		rawState = s.hydrateCampaignEpistemics(sessionID, rawState)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Campaign-Revision", strconv.FormatInt(rev, 10))
		w.WriteHeader(http.StatusOK)
		w.Write(rawState)
		return
	}
	sess, err := s.sessionMgr.GetSession(sessionID)
	if err != nil {
		WriteAPIError(w, "not_found", "session not found", nil)
		return
	}
	state, err := agents.BuildCampaignProposal(r.Context(), sessionID, sess.Title, "", s.bridgeClient())
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	stateBytes, _ := json.Marshal(state)
	s.ledger.SaveCampaignStateWithTrigger(sessionID, stateBytes, "campaign-fetch")
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleSessionPatch(w http.ResponseWriter, r *http.Request, id string) {
	sess, ok := s.authorizeKnownSession(w, r, id)
	if !ok {
		return
	}
	if sess == nil {
		WriteAPIError(w, "not_found", "session not found", nil)
		return
	}
	var req struct {
		Title         *string  `json:"title"`
		SpendLimitUSD *float64 `json:"spend_limit_usd"`
		Status        *string  `json:"status"`
		ResearchGoal  *string  `json:"research_goal"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", "invalid session patch body: "+err.Error(), nil)
		return
	}
	updated, err := s.sessionMgr.UpdateSession(id, req.Title, req.SpendLimitUSD, req.Status)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	if req.ResearchGoal != nil {
		if rawState, gerr := s.ledger.GetCampaignState(id); gerr == nil && len(rawState) > 0 {
			var st map[string]any
			if json.Unmarshal(rawState, &st) == nil && st != nil {
				st["research_goal"] = strings.TrimSpace(*req.ResearchGoal)
				if encoded, merr := json.Marshal(st); merr == nil {
					_ = s.ledger.SaveCampaignState(id, encoded)
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleSessionDelete(w http.ResponseWriter, r *http.Request, id string) {
	// T-09b: destruction binds caller to session tenant. Ghosts
	// keep the legacy not-found mapping below.
	if _, ok := s.authorizeKnownSession(w, r, id); !ok {
		return
	}
	if evidence, err := s.ledger.CountEvidenceManuscripts(id); err != nil {
		WriteAPIError(w, "internal", "publication evidence check failed", nil)
		return
	} else if evidence > 0 {
		tenant, _, code := s.checkAuth(r)
		if code != http.StatusOK || tenant != "" {
			WriteAPIError(w, "forbidden", "deleting a session with signed or built manuscripts requires the operator bearer", nil)
			return
		}
		if r.URL.Query().Get("acknowledge_publication_loss") != "1" {
			WriteAPIError(w, "publication_evidence_present",
				fmt.Sprintf("%d signed/built manuscript(s) are publication evidence; export them with `kubonad manuscript-export` first, then retry with ?acknowledge_publication_loss=1", evidence), nil)
			return
		}
	}
	if err := s.sessionMgr.DeleteSession(id, s.signingKeyOrNil()); err != nil {
		var blocked *session.DeleteBlockedError
		if errors.As(err, &blocked) {
			WriteAPIError(w, "delete_blocked", blocked.Error(), map[string]any{
				"session_id": blocked.SessionID,
				"blockers":   blocked.Blockers,
			})
			return
		}
		var receipt *session.DeleteReceiptError
		if errors.As(err, &receipt) {
			// The rows are gone; the audit receipt is not. A 200 with an
			// explicit warning is honest — a 500 would invite a retry that
			// can never succeed ("session not found").
			writeJSON(w, http.StatusOK, map[string]any{
				"deleted":       true,
				"session_id":    id,
				"receipt":       "failed",
				"receipt_error": receipt.Error(),
			})
			return
		}
		if strings.Contains(err.Error(), "session not found") {
			WriteAPIError(w, "not_found", err.Error(), nil)
		} else {
			WriteAPIError(w, "internal", err.Error(), nil)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "session_id": id, "receipt": "recorded"})
}

func (s *Server) handleSessionGet(w http.ResponseWriter, r *http.Request, id string) {
	sess, err := s.sessionMgr.GetSession(id)
	if err != nil {
		WriteAPIError(w, "not_found", "session not found", nil)
		return
	}
	// T-09b: known session — bind caller to session tenant (this also
	// covers the tenant_id field the single-session read discloses).
	if !s.authorizeSessionRead(w, r, sess) {
		return
	}
	writeJSON(w, http.StatusOK, sess)
}
