package api

import (
	"net/http"
	"strings"
)

func observationSubpath(id string) (sessionID, observationID string, ok bool) {
	idx := strings.Index(id, "/observations/")
	if idx <= 0 {
		return "", "", false
	}
	sid := id[:idx]
	obs := strings.Trim(id[idx+len("/observations/"):], "/")
	if sid == "" || strings.Contains(sid, "/") || obs == "" || strings.Contains(obs, "/") {
		return "", "", false
	}
	return sid, obs, true
}

// handleToolObservation serves GET /api/sessions/{id}/observations/{obsID}.
func (s *Server) handleToolObservation(w http.ResponseWriter, r *http.Request, sessionID, observationID string) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "observation detail is GET-only", nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	raw, tool, err := s.ledger.GetToolObservation(sessionID, observationID)
	if err != nil {
		WriteAPIError(w, "internal", "failed to read observation: "+err.Error(), nil)
		return
	}
	if raw == nil {
		WriteAPIError(w, "not_found", "unknown observation", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "session_id": sessionID, "observation_id": observationID,
		"tool": tool, "data": raw,
	})
}
