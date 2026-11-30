package api

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"net/http"
)

var missionIDRe = regexp.MustCompile(`^mis_[A-Za-z0-9_-]{1,64}$`)

func missionSubpath(id string) (sessionID, rest string, ok bool) {
	idx := strings.Index(id, "/missions")
	if idx <= 0 {
		return "", "", false
	}
	rest = strings.TrimPrefix(id[idx:], "/missions")
	if rest != "" && !strings.HasPrefix(rest, "/") {
		return "", "", false
	}
	return id[:idx], strings.TrimPrefix(rest, "/"), true
}

func missionStateDir() string {
	dir := strings.TrimSpace(os.Getenv("KUBONA_MISSION_DIR"))
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv("KUBONA_STATE_DIR"))
		if dir == "" {
			if home, err := os.UserHomeDir(); err == nil {
				dir = filepath.Join(home, ".kubona")
			}
		}
		if dir != "" {
			dir = filepath.Join(dir, "missions")
		}
	}
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "kubona-missions")
	}
	return dir
}

func missionPath(sessionID, missionID string) (string, error) {
	if !missionIDRe.MatchString(missionID) {
		return "", errors.New("invalid mission id")
	}
	return filepath.Join(missionStateDir(), missionID+".json"), nil
}

// handleMissionRoute stores server-owned mission documents posted by the
// mission runner. The mission is not executed here; this is the durable
// control-plane view used by the console and auditors.
func (s *Server) handleMissionRoute(w http.ResponseWriter, r *http.Request, sessionID, rest string) {
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	dir := missionStateDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		WriteAPIError(w, "internal", "mission state directory unavailable", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if rest == "" {
			entries, err := os.ReadDir(dir)
			if err != nil {
				WriteAPIError(w, "internal", "mission list failed", nil)
				return
			}
			out := make([]map[string]any, 0)
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
					continue
				}
				var m map[string]any
				raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err != nil || json.Unmarshal(raw, &m) != nil {
					continue
				}
				if sid, _ := m["session_id"].(string); sid == sessionID {
					out = append(out, m)
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"session_id": sessionID, "missions": out})
			return
		}
		path, err := missionPath(sessionID, rest)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			WriteAPIError(w, "not_found", "mission not found", nil)
			return
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			WriteAPIError(w, "internal", "mission document unreadable", nil)
			return
		}
		if sid, _ := m["session_id"].(string); sid != sessionID {
			WriteAPIError(w, "not_found", "mission not found", nil)
			return
		}
		writeJSON(w, http.StatusOK, m)
	case http.MethodPost:
		var req struct {
			Mission json.RawMessage `json:"mission"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		if err := dec.Decode(&req); err != nil || len(req.Mission) == 0 {
			WriteAPIError(w, "bad_request", "mission document is required", nil)
			return
		}
		var m map[string]any
		if err := json.Unmarshal(req.Mission, &m); err != nil {
			WriteAPIError(w, "bad_request", "mission document is not JSON", nil)
			return
		}
		mid, _ := m["mission_id"].(string)
		if !missionIDRe.MatchString(mid) {
			WriteAPIError(w, "bad_request", "invalid mission_id", nil)
			return
		}
		if sid, _ := m["session_id"].(string); sid != sessionID {
			WriteAPIError(w, "bad_request", "mission session_id does not match route", nil)
			return
		}
		if obj, _ := m["objective"].(string); strings.TrimSpace(obj) == "" {
			WriteAPIError(w, "bad_request", "mission objective is required", nil)
			return
		}
		path, _ := missionPath(sessionID, mid)
		tmp, err := os.CreateTemp(dir, ".mission-*.json")
		if err != nil {
			WriteAPIError(w, "internal", "mission write failed", nil)
			return
		}
		name := tmp.Name()
		defer os.Remove(name)
		if _, err := tmp.Write(req.Mission); err != nil {
			tmp.Close()
			WriteAPIError(w, "internal", "mission write failed", nil)
			return
		}
		if err := tmp.Close(); err != nil {
			WriteAPIError(w, "internal", "mission write failed", nil)
			return
		}
		if err := os.Rename(name, path); err != nil {
			WriteAPIError(w, "internal", "mission store failed", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mission_id": mid})
	default:
		WriteAPIError(w, "method_not_allowed", "missions support GET and POST", nil)
	}
}
