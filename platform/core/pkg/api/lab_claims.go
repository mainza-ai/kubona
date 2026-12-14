package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// M3 HTTP handlers for Layer-2 bitemporal structured claims and scientific disputes.
//
//	GET  /api/qec/claims         — status-filtered active claims (0 superseded/retracted leakage by default)
//	POST /api/qec/claims         — write-time relation classification & claim recording
//	GET  /api/qec/disputes       — list open/resolved disputes
//	POST /api/qec/disputes/{id}  — resolve an open dispute (supersedes losing claim)
func (s *Server) handleQecClaims(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		sid, ok := s.authorizeLabReadScope(w, r, q.Get("session_id"))
		if !ok {
			return
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		claims, err := s.ledger.ListActiveClaims(ledger.LabClaimFilter{
			SessionID:         sid,
			CampaignID:        q.Get("campaign_id"),
			Subject:           q.Get("subject"),
			Predicate:         q.Get("predicate"),
			IncludeProposed:   q.Get("include_proposed") == "1" || q.Get("include_proposed") == "true",
			IncludeHistorical: q.Get("include_historical") == "1" || q.Get("include_historical") == "true",
			Limit:             limit,
		})
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(claims), "claims": claims})

	case http.MethodPost:
		rawBody := json.RawMessage{}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024))
		dec.UseNumber()
		if err := dec.Decode(&rawBody); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid lab_claim JSON: %v", err), nil)
			return
		}
		var claim ledger.LabClaim
		if err := json.Unmarshal(rawBody, &claim); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid lab_claim JSON: %v", err), nil)
			return
		}
		// G-02: infer HasValue / HasCI from JSON key presence so HTTP callers
		// passing value/ci_low/ci_high without redundant boolean flags still
		// trigger disjoint-CI and scalar contradiction checks.
		var rawFields map[string]json.RawMessage
		if json.Unmarshal(rawBody, &rawFields) == nil {
			if v, ok := rawFields["value"]; ok && string(v) != "null" {
				claim.HasValue = true
			}
			if lo, ok1 := rawFields["ci_low"]; ok1 && string(lo) != "null" {
				if hi, ok2 := rawFields["ci_high"]; ok2 && string(hi) != "null" {
					claim.HasCI = true
				}
			}
		}
		if _, ok := s.authorizeLabWrite(w, r, claim.SessionID); !ok {
			return
		}
		// M-P0-2: clients cannot self-certify lab claims as accepted/reproduced/executed
		// or cite nonexistent/external/cross-session evidence_run_ids. Force client-submitted
		// claims to status="proposed" + provenance_tier="client_proposed" and validate every
		// cited run against server_measured qec_runs owned by this session.
		reqStatus := strings.ToLower(strings.TrimSpace(claim.Status))
		if reqStatus != "" && reqStatus != "proposed" {
			WriteAPIError(w, "forbidden", fmt.Sprintf("client POST /api/qec/claims cannot set status=%q; client claims must enter as 'proposed'", claim.Status), map[string]any{
				"requested_status": claim.Status,
			})
			return
		}
		claim.Status = "proposed"
		claim.ProvenanceTier = "client_proposed"
		// AUD-22: Refuse storing an unbounded conformal PRA output (no CI bounds)
		// as a positive numeric claim.
		if strings.EqualFold(strings.TrimSpace(claim.Polarity), "positive") {
			predL := strings.ToLower(strings.TrimSpace(claim.Predicate))
			if unb, ok := claim.Conditions["unbounded"].(bool); ok && unb {
				WriteAPIError(w, "bad_request", "unbounded conformal/PRA intervals (unbounded=true) cannot be stored as positive numeric claims", nil)
				return
			}
			if strings.Contains(predL, "conformal") && !claim.HasCI {
				WriteAPIError(w, "bad_request", "conformal claims with polarity='positive' require finite ci_low and ci_high bounds", nil)
				return
			}
		}
		verifiedRuns := make([]string, 0, len(claim.EvidenceRunIDs))
		for _, rid := range claim.EvidenceRunIDs {
			rid = strings.TrimSpace(rid)
			if rid == "" {
				continue
			}
			runRec, rerr := s.ledger.GetQecRun(rid)
			if rerr == nil && runRec != nil {
				if claim.SessionID != "" && runRec.SessionID != "" && runRec.SessionID != claim.SessionID {
					WriteAPIError(w, "forbidden", fmt.Sprintf("evidence_run_id %q belongs to another session", rid), map[string]any{"run_id": rid})
					return
				}
				if runRec.ProvenanceTier != "server_measured" {
					WriteAPIError(w, "bad_request", fmt.Sprintf("evidence_run_id %q is %q (only server_measured runs can back claims)", rid, runRec.ProvenanceTier), map[string]any{"run_id": rid, "provenance_tier": runRec.ProvenanceTier})
					return
				}
				verifiedRuns = append(verifiedRuns, rid)
				continue
			}
			// Also allow citing completed server-settled ledger jobs (VQE, PES, QAOA, TFIM, QEC)
			// owned by the same session.
			if s.ledger != nil && s.ledger.DB() != nil {
				var jobSessionID, jobStatus string
				jerr := s.ledger.DB().QueryRow(`SELECT session_id, status FROM jobs WHERE id = ? LIMIT 1`, rid).Scan(&jobSessionID, &jobStatus)
				if jerr == nil {
					if claim.SessionID != "" && jobSessionID != "" && jobSessionID != claim.SessionID {
						WriteAPIError(w, "forbidden", fmt.Sprintf("evidence_run_id %q belongs to another session", rid), map[string]any{"run_id": rid})
						return
					}
					upperSt := strings.ToUpper(strings.TrimSpace(jobStatus))
					if upperSt != "COMPLETED" && upperSt != "JOB_STATUS_COMPLETED" {
						WriteAPIError(w, "bad_request", fmt.Sprintf("evidence_run_id %q is in status %q (only completed jobs can back claims)", rid, jobStatus), map[string]any{"run_id": rid, "status": jobStatus})
						return
					}
					verifiedRuns = append(verifiedRuns, rid)
					continue
				}
			}
			WriteAPIError(w, "bad_request", fmt.Sprintf("evidence_run_id %q does not exist in qec_runs or completed session jobs", rid), map[string]any{"run_id": rid})
			return
		}
		claim.VerifiedRunIDs = verifiedRuns
		if len(verifiedRuns) > 0 {
			// AUD-22: Promote provenance_tier to ledger_verified when every cited
			// run/job resolved against server-settled ledger records (status stays proposed).
			claim.ProvenanceTier = "ledger_verified"
		}
		res, err := s.ledger.ClassifyAndRecordClaim(claim)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "result": res})

	default:
		WriteAPIError(w, "method_not_allowed", "GET or POST required for /api/qec/claims", nil)
	}
}

func (s *Server) handleQecDisputes(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/qec/disputes")
	id = strings.TrimPrefix(id, "/")
	if id != "" {
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required to resolve /api/qec/disputes/{id}", nil)
			return
		}
		if _, ok := s.ensureMultiLabCallerAuth(w, r); !ok {
			return
		}
		var req struct {
			SessionID      string `json:"session_id,omitempty"`
			Resolution     string `json:"resolution"`
			WinningClaimID string `json:"winning_claim_id"`
			ResolvedBy     string `json:"resolved_by"`
		}
		if err := decodeStrict(r, &req); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid dispute resolution JSON: %v", err), nil)
			return
		}
		dispute, err := s.ledger.GetLabDispute(id)
		if err != nil {
			if errors.Is(err, ledger.ErrDisputeNotFound) {
				WriteAPIError(w, "not_found", err.Error(), nil)
				return
			}
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		if !s.authorizeLabResourceOwner(w, r, dispute.SessionID) {
			return
		}
		if strings.TrimSpace(req.SessionID) != "" && dispute.SessionID != "" && strings.TrimSpace(req.SessionID) != dispute.SessionID {
			WriteAPIError(w, "forbidden", "dispute belongs to another session", nil)
			return
		}
		if strings.TrimSpace(req.Resolution) == "" {
			WriteAPIError(w, "bad_request", "resolution is required", nil)
			return
		}
		if err := s.ledger.ResolveLabDispute(id, req.Resolution, req.WinningClaimID, req.ResolvedBy); err != nil {
			if errors.Is(err, ledger.ErrDisputeNotFound) {
				WriteAPIError(w, "not_found", err.Error(), nil)
				return
			}
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dispute_id": id, "status": "resolved"})
		return
	}

	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "GET required for /api/qec/disputes", nil)
		return
	}
	q := r.URL.Query()
	sid, ok := s.authorizeLabReadScope(w, r, q.Get("session_id"))
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	disputes, err := s.ledger.ListLabDisputes(ledger.LabDisputeFilter{
		SessionID:  sid,
		CampaignID: q.Get("campaign_id"),
		Status:     q.Get("status"),
		Limit:      limit,
	})
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(disputes), "disputes": disputes})
}

// handleQecClaimStatus serves POST /api/qec/claims/{id}/status with an
// explicit promote/supersede/retract transition.
func (s *Server) handleQecClaimStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "claim status is POST-only", nil)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/qec/claims/")
	claimID := strings.TrimSuffix(path, "/status")
	if claimID == "" || strings.Contains(claimID, "/") {
		WriteAPIError(w, "not_found", "unknown claim status path", nil)
		return
	}
	existing, err := s.ledger.GetLabClaim(claimID)
	if err != nil || existing == nil {
		WriteAPIError(w, "not_found", "unknown claim", nil)
		return
	}
	if _, ok := s.authorizeLabWrite(w, r, existing.SessionID); !ok {
		return
	}
	var req struct {
		Status       string `json:"status"`
		Reason       string `json:"reason"`
		SupersededBy string `json:"superseded_by"`
		Actor        string `json:"actor"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid claim status JSON: "+err.Error(), nil)
		return
	}
	updated, err := s.ledger.SetLabClaimStatus(claimID, req.Status, req.Reason, req.SupersededBy, req.Actor)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "claim": updated})
}
