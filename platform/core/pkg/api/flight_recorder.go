package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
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

	// 1. Terminal verdict and stop reason from claims or recent events
	terminalVerdict := "IN_PROGRESS"
	stopReason := "Active"
	var terminalTime time.Time
	claims, _ := s.ledger.ListClaimRecords(sessionID, 5)
	if len(claims) > 0 {
		terminalVerdict = claims[0].Verdict
		stopReason = claims[0].Statement
	}

	// 2. Budget and spend metrics
	spentUSD := sess.CurrentSpendUSD
	spendLimitUSD := sess.SpendLimitUSD

	// Inspect session events oldest-to-newest (up to 5000) so step counts and
	// terminal verdicts remain accurate on long-running sessions.
	events, err := s.ledger.GetRecentEvents(sessionID, 5000)
	if err != nil {
		WriteAPIError(w, "internal", "failed to read flight recorder events", nil)
		return
	}
	stepCount := 0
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
		if e.EventType == "tool_called" || e.EventType == "tribunal_turn" || e.EventType == "job_completed" {
			stepCount++
		}
	}

	rawState, _ := s.ledger.GetCampaignState(sessionID)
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
	recentEvents := events
	if len(recentEvents) > 100 {
		recentEvents = recentEvents[:100]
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
		"stop_reason":      stopReason,
		"last_claims":      claims,
		"recent_events":    recentEvents,
		"campaign_state":   json.RawMessage(rawState),
	}
	writeJSON(w, http.StatusOK, resp)
}
