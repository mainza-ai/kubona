package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// BibliographyEntry is a session-persisted literature reference stored via
// append-only ledger events (bibliography_saved / bibliography_removed).
type BibliographyEntry struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	Authors         string   `json:"authors,omitempty"`
	PublicationYear int      `json:"publication_year,omitempty"`
	Year            string   `json:"year,omitempty"`
	DOI             string   `json:"doi,omitempty"`
	URL             string   `json:"url,omitempty"`
	Source          string   `json:"source,omitempty"`
	Abstract        string   `json:"abstract,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	Notes           string   `json:"notes,omitempty"`
	SavedAt         string   `json:"saved_at,omitempty"`
}

func bibliographySubpath(id string) (sessionID, entryID string, ok bool) {
	if strings.HasSuffix(id, "/bibliography") {
		sid := strings.TrimSuffix(id, "/bibliography")
		if sid != "" && !strings.Contains(sid, "/") {
			return sid, "", true
		}
		return "", "", false
	}
	idx := strings.Index(id, "/bibliography/")
	if idx <= 0 {
		return "", "", false
	}
	sid := id[:idx]
	rest := strings.Trim(id[idx+len("/bibliography/"):], "/")
	if sid == "" || strings.Contains(sid, "/") || rest == "" {
		return "", "", false
	}
	return sid, rest, true
}

func (s *Server) listSessionBibliography(sessionID string) ([]BibliographyEntry, error) {
	events, err := s.ledger.GetEventsByTypes(sessionID, []string{"bibliography_saved", "bibliography_removed"}, 1000)
	if err != nil {
		return nil, err
	}
	// Events return newest-first; iterate oldest-first to fold saved/removed cleanly.
	entries := map[string]BibliographyEntry{}
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		if ev.EventType == "bibliography_saved" {
			var e BibliographyEntry
			if err := json.Unmarshal(ev.Payload, &e); err == nil && strings.TrimSpace(e.ID) != "" {
				if e.SavedAt == "" {
					e.SavedAt = ev.Timestamp
				}
				entries[e.ID] = e
			}
		} else if ev.EventType == "bibliography_removed" {
			var p struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(ev.Payload, &p); err == nil && strings.TrimSpace(p.ID) != "" {
				delete(entries, p.ID)
			}
		}
	}
	out := make([]BibliographyEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SavedAt != out[j].SavedAt {
			return out[i].SavedAt > out[j].SavedAt
		}
		return out[i].Title < out[j].Title
	})
	return out, nil
}

func (s *Server) handleSessionBibliography(w http.ResponseWriter, r *http.Request, sessionID, entryID string) {
	sess, ok := s.authorizeKnownSession(w, r, sessionID)
	if !ok {
		return
	}
	if sess == nil {
		WriteAPIError(w, "not_found", "unknown session", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		entries, err := s.listSessionBibliography(sessionID)
		if err != nil {
			WriteAPIError(w, "internal", "bibliography read failed: "+err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"session_id": sessionID,
			"count":      len(entries),
			"entries":    entries,
			"total":      len(entries),
		})
	case http.MethodPost:
		var req BibliographyEntry
		if err := decodeStrict(r, &req); err != nil {
			WriteAPIError(w, "bad_request", "invalid bibliography entry: "+err.Error(), nil)
			return
		}
		req.ID = strings.TrimSpace(req.ID)
		req.Title = strings.TrimSpace(req.Title)
		req.Year = strings.TrimSpace(req.Year)
		if req.PublicationYear == 0 && req.Year != "" {
			if y, err := strconv.Atoi(req.Year); err == nil && y > 0 {
				req.PublicationYear = y
			}
		} else if req.PublicationYear > 0 && req.Year == "" {
			req.Year = strconv.Itoa(req.PublicationYear)
		}
		if req.ID == "" {
			req.ID = strings.TrimSpace(req.DOI)
		}
		if req.ID == "" || req.Title == "" {
			WriteAPIError(w, "bad_request", "id (or doi) and title are required", nil)
			return
		}
		if err := s.ledger.AppendEvent(sessionID, "bibliography_saved", req); err != nil {
			WriteAPIError(w, "internal", "failed to save bibliography entry: "+err.Error(), nil)
			return
		}
		entries, _ := s.listSessionBibliography(sessionID)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"entry":   req,
			"count":   len(entries),
			"entries": entries,
			"total":   len(entries),
		})
	case http.MethodDelete:
		targetID := strings.TrimSpace(entryID)
		if targetID == "" {
			targetID = strings.TrimSpace(r.URL.Query().Get("entry_id"))
		}
		if targetID == "" {
			targetID = strings.TrimSpace(r.URL.Query().Get("id"))
		}
		if targetID == "" {
			WriteAPIError(w, "bad_request", "bibliography entry id is required", nil)
			return
		}
		if err := s.ledger.AppendEvent(sessionID, "bibliography_removed", map[string]any{"id": targetID}); err != nil {
			WriteAPIError(w, "internal", "failed to remove bibliography entry: "+err.Error(), nil)
			return
		}
		entries, _ := s.listSessionBibliography(sessionID)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"entry_id": targetID,
			"deleted":  true,
			"removed":  targetID,
			"count":    len(entries),
			"entries":  entries,
			"total":    len(entries),
		})
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		WriteAPIError(w, "method_not_allowed", "bibliography supports GET, POST, DELETE", nil)
	}
}
