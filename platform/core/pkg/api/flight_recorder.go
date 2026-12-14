package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// handleCampaignRoute maps /api/campaigns/{id}/flight-recorder to the flight recorder handler
func (s *Server) handleCampaignRoute(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/campaigns/")
	if strings.HasSuffix(id, "/flight-recorder") {
		sessionID := strings.TrimSuffix(id, "/flight-recorder")
		s.handleCampaignFlightRecorder(w, r, sessionID)
		return
	}
	http.Error(w, "not found", http.StatusNotFound)
}

// handleCampaignFlightRecorder provides a unified 60-second cold-auditor flight recorder endpoint (B.1)
func (s *Server) handleCampaignFlightRecorder(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "flight recorder is GET-only", nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	sess, err := s.sessionMgr.GetSession(sessionID)
	if err != nil {
		WriteAPIError(w, "not_found", "session not found", nil)
		return
	}

	// 1. Terminal verdict and stop reason from claims or recent events.
	// Prefer the claim referenced by campaign.domain_best (or the most recent
	// verified claim) so a later low-shot noisy diagnostic run never overwrites
	// a certified claimable achievement (BRW-11).
	rawState, _ := s.ledger.GetCampaignState(sessionID)
	rawState = s.hydrateCampaignEpistemics(sessionID, rawState)
	var domainBest map[string]any
	domainBestClaimIDs := map[string]bool{}
	if len(rawState) > 0 {
		var cs map[string]any
		if json.Unmarshal(rawState, &cs) == nil {
			if db, ok := cs["domain_best"].(map[string]any); ok && len(db) > 0 {
				domainBest = db
				for _, entry := range db {
					if m, ok := entry.(map[string]any); ok {
						if cid, _ := m["claim_id"].(string); cid != "" {
							domainBestClaimIDs[cid] = true
						}
					}
				}
			}
		}
	}

	terminalVerdict := "IN_PROGRESS"
	stopReason := "Active"
	var terminalTime time.Time
	claims, _ := s.ledger.ListClaimRecords(sessionID, 25)
	if len(claims) > 0 {
		chosen := claims[0]
		foundBest := false
		for _, c := range claims {
			if domainBestClaimIDs[c.ID] {
				chosen = c
				foundBest = true
				break
			}
		}
		if !foundBest && strings.ToLower(chosen.Verdict) != "verified" {
			for _, c := range claims {
				if strings.ToLower(c.Verdict) == "verified" {
					chosen = c
					break
				}
			}
		}
		terminalVerdict = chosen.Verdict
		stopReason = chosen.Statement
		// Keep chosen claim first in last_claims so UI cards referencing last_claims[0]
		// align with terminal_verdict while preserving all other claims.
		if chosen.ID != claims[0].ID {
			reordered := make([]ledger.ClaimRecord, 0, len(claims))
			reordered = append(reordered, chosen)
			for _, c := range claims {
				if c.ID != chosen.ID {
					reordered = append(reordered, c)
				}
			}
			claims = reordered
		}
		if len(claims) > 5 {
			claims = claims[:5]
		}
	}

	// 2. Budget and spend metrics
	spentUSD := sess.CurrentSpendUSD
	spendLimitUSD := sess.SpendLimitUSD

	// E-10: exact SQL aggregates + filters. The page is served by an indexed
	// query; the verdict scan still reads the recent window.
	query := r.URL.Query()
	eventType := strings.TrimSpace(query.Get("event_type"))
	limit := 100
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		if parsed, perr := strconv.Atoi(raw); perr == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 1000 {
		limit = 1000
	}
	offset := 0
	if raw := strings.TrimSpace(query.Get("offset")); raw != "" {
		if parsed, perr := strconv.Atoi(raw); perr == nil && parsed > 0 {
			offset = parsed
		}
	}
	pageEvents, totalEvents, err := s.ledger.QueryEvents(sessionID, eventType, limit, offset)
	if err != nil {
		WriteAPIError(w, "internal", "failed to read flight recorder events", nil)
		return
	}
	stepCount, err := s.ledger.CountStepEvents(sessionID, []string{"tool_called", "tribunal_turn", "job_completed", "job_settled"})
	if err != nil {
		WriteAPIError(w, "internal", "failed to count flight recorder steps", nil)
		return
	}

	// Inspect session events oldest-to-newest (up to 5000) so terminal verdicts
	// remain accurate on long-running sessions.
	events, err := s.ledger.GetRecentEvents(sessionID, 5000)
	if err != nil {
		WriteAPIError(w, "internal", "failed to read flight recorder events", nil)
		return
	}
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.EventType == "tool_loop_capped" || e.EventType == "tool_loop_breaker" {
			terminalVerdict = "BUDGET_EXHAUSTED"
			stopReason = "Session spend ceiling or tool loop step bound reached"
			if t, perr := time.Parse(time.RFC3339, e.Timestamp); perr == nil {
				terminalTime = t
			}
		} else if e.EventType == "loop_diverged" {
			terminalVerdict = "DIVERGED"
			stopReason = "Loop diverged beyond tolerance"
			if t, perr := time.Parse(time.RFC3339, e.Timestamp); perr == nil {
				terminalTime = t
			}
		} else if e.EventType == "loop_killed" {
			terminalVerdict = "ABORTED"
			stopReason = "Loop explicitly aborted by operator or supervisor"
			if t, perr := time.Parse(time.RFC3339, e.Timestamp); perr == nil {
				terminalTime = t
			}
		}
	}

	endTime := time.Now()
	if !terminalTime.IsZero() && terminalTime.After(sess.CreatedAt) {
		endTime = terminalTime
	} else if len(events) > 0 && terminalVerdict != "IN_PROGRESS" {
		if t, perr := time.Parse(time.RFC3339, events[0].Timestamp); perr == nil && t.After(sess.CreatedAt) {
			endTime = t
		}
	}
	duration := endTime.Sub(sess.CreatedAt).Seconds()
	if duration < 0 {
		duration = 0
	}
	recentEvents := pageEvents
	if recentEvents == nil {
		recentEvents = []ledger.EventRecord{}
	}

	resp := map[string]any{
		"ok":               true,
		"session_id":       sessionID,
		"tenant_id":        sess.TenantID,
		"terminal_verdict": terminalVerdict,
		"spent_usd":        spentUSD,
		"spend_limit_usd":  spendLimitUSD,
		"duration_seconds": duration,
		"step_count":       stepCount,
		"total_events":     totalEvents,
		"limit":            limit,
		"offset":           offset,
		"event_type":       eventType,
		"has_more":         offset+len(pageEvents) < totalEvents,
		"stop_reason":      stopReason,
		"last_claims":      claims,
		"recent_events":    recentEvents,
		"campaign_state":   json.RawMessage(rawState),
	}
	if len(domainBest) > 0 {
		resp["domain_best"] = domainBest
	}
	writeJSON(w, http.StatusOK, resp)
}

// hydrateCampaignEpistemics backfills negative sentinel (-1) epistemic
// amplitudes on campaign_state from the matching ledger ClaimRecord (BRW-06),
// so Epistemic Manifold, Workbench Hypothesis, and Inspector Evidence agree
// with evaluated claim amplitudes without mutating historical snapshots.
func (s *Server) hydrateCampaignEpistemics(sessionID string, rawState []byte) []byte {
	if s.ledger == nil || len(rawState) == 0 {
		return rawState
	}
	var doc map[string]any
	if err := json.Unmarshal(rawState, &doc); err != nil {
		return rawState
	}
	epi, ok := doc["epistemics"].(map[string]any)
	if !ok || epi == nil {
		return rawState
	}
	alphaVal, hasAlpha := epi["alpha_corroborated"].(float64)
	if hasAlpha && alphaVal >= 0 {
		return rawState
	}
	claims, err := s.ledger.ListClaimRecords(sessionID, 50)
	if err != nil || len(claims) == 0 {
		return rawState
	}
	// Collect referenced job IDs from epistemics.sources (e.g. "bridge:vqe_run:<job_id>").
	wantJobs := map[string]bool{}
	if srcs, ok := epi["sources"].([]any); ok {
		for _, item := range srcs {
			if str, ok := item.(string); ok {
				parts := strings.Split(str, ":")
				if len(parts) > 0 {
					last := strings.TrimSpace(parts[len(parts)-1])
					if len(last) >= 8 {
						wantJobs[last] = true
					}
				}
			}
		}
	}
	var picked *ledger.ClaimRecord
	for i := range claims {
		c := &claims[i]
		if c.Alpha < 0 || c.Beta < 0 || c.Gamma < 0 {
			continue
		}
		if len(wantJobs) > 0 && c.Evidence != "" {
			for jid := range wantJobs {
				if strings.Contains(c.Evidence, jid) {
					picked = c
					break
				}
			}
			if picked != nil {
				break
			}
		}
	}
	if picked == nil {
		for i := range claims {
			c := &claims[i]
			if c.Alpha >= 0 && c.Beta >= 0 && c.Gamma >= 0 && strings.EqualFold(c.Verdict, "verified") {
				picked = c
				break
			}
		}
	}
	if picked == nil {
		for i := range claims {
			c := &claims[i]
			if c.Alpha >= 0 && c.Beta >= 0 && c.Gamma >= 0 {
				picked = c
				break
			}
		}
	}
	if picked == nil {
		return rawState
	}
	epi["alpha_corroborated"] = picked.Alpha
	epi["beta_contested"] = picked.Beta
	epi["gamma_unverified"] = picked.Gamma
	epi["p_correlated"] = picked.Alpha * picked.Alpha
	doc["epistemics"] = epi
	if out, merr := json.Marshal(doc); merr == nil {
		return out
	}
	return rawState
}
