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
		sid := strings.TrimSpace(q.Get("session_id"))
		if sid != "" {
			if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
				return
			}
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
		var claim ledger.LabClaim
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024))
		dec.UseNumber()
		if err := dec.Decode(&claim); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid lab_claim JSON: %v", err), nil)
			return
		}
		if claim.SessionID != "" {
			if _, ok := s.authorizeKnownSession(w, r, claim.SessionID); !ok {
				return
			}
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
		if req.SessionID != "" {
			if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
				return
			}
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
	sid := strings.TrimSpace(q.Get("session_id"))
	if sid != "" {
		if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
			return
		}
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
