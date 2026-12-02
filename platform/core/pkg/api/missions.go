package api

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	missionIDRe    = regexp.MustCompile(`^mis_[A-Za-z0-9_-]{1,64}$`)
	missionSessRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	validDomains   = map[string]bool{"": true, "experiment": true, "qec": true, "discovery": true, "math": true, "advantage": true, "ml": true, "research": true, "chemistry": true, "general": true}
	validStatuses  = map[string]bool{"draft": true, "running": true, "paused": true, "waiting_approval": true, "aborted": true, "completed": true, "failed": true, "blocked": true}
)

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

func missionSessionDir(sessionID string) (string, error) {
	sid := strings.TrimSpace(sessionID)
	if !missionSessRe.MatchString(sid) || strings.Contains(sid, "..") {
		return "", errors.New("invalid session id for mission storage")
	}
	return filepath.Join(missionStateDir(), sid), nil
}

func missionPath(sessionID, missionID string) (string, error) {
	if !missionIDRe.MatchString(missionID) {
		return "", errors.New("invalid mission id")
	}
	sdir, err := missionSessionDir(sessionID)
	if err != nil {
		return "", err
	}
	return filepath.Join(sdir, missionID+".json"), nil
}

// verifyMissionReportSignature checks that any mission report claiming
// signed=true carries a cryptographically valid Ed25519 signature over the
// canonical report body (and matches KUBONA_REVIEWER_PUBKEY_HEX when configured).
func verifyMissionReportSignature(m map[string]any) error {
	rawRep, exists := m["report"]
	if !exists || rawRep == nil {
		return nil
	}
	rep, ok := rawRep.(map[string]any)
	if !ok {
		return errors.New("mission report must be a JSON object")
	}
	signed, _ := rep["signed"].(bool)
	if !signed {
		return nil
	}
	sigHex, _ := rep["signature_hex"].(string)
	pubHex, _ := rep["signer_pubkey_hex"].(string)
	sigBytes, err := hex.DecodeString(strings.TrimSpace(sigHex))
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return errors.New("forged or malformed mission report signature_hex")
	}
	pubBytes, err := hex.DecodeString(strings.TrimSpace(pubHex))
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return errors.New("forged or malformed mission report signer_pubkey_hex")
	}
	if configuredPub := strings.TrimSpace(os.Getenv("KUBONA_REVIEWER_PUBKEY_HEX")); configuredPub != "" {
		if !strings.EqualFold(strings.TrimSpace(pubHex), configuredPub) {
			return errors.New("mission report signer_pubkey_hex does not match configured reviewer key")
		}
	}
	stripped := make(map[string]any, len(rep))
	for k, v := range rep {
		switch k {
		case "signed", "signature_hex", "signer_pubkey_hex", "report_sha256", "signature_error", "signature_verified":
			continue
		default:
			stripped[k] = v
		}
	}
	material, err := json.Marshal(stripped)
	if err != nil {
		return errors.New("failed to canonicalize mission report")
	}
	if wantHash, _ := rep["report_sha256"].(string); strings.TrimSpace(wantHash) != "" {
		sum := sha256.Sum256(material)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), strings.TrimSpace(wantHash)) {
			return errors.New("mission report_sha256 mismatch")
		}
	}
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), material, sigBytes) {
		return errors.New("mission report Ed25519 signature verification failed")
	}
	return nil
}

// handleMissionRoute stores server-owned mission documents posted by the
// mission runner. Missions are isolated per session directory so no tenant can
// overwrite another tenant's mission_id, and report signatures are verified.
func (s *Server) handleMissionRoute(w http.ResponseWriter, r *http.Request, sessionID, rest string) {
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	sdir, err := missionSessionDir(sessionID)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	if err := os.MkdirAll(sdir, 0o755); err != nil {
		WriteAPIError(w, "internal", "mission state directory unavailable", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if rest == "" {
			entries, err := os.ReadDir(sdir)
			if err != nil {
				WriteAPIError(w, "internal", "mission list failed", nil)
				return
			}
			out := make([]map[string]any, 0)
			seen := map[string]bool{}
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
					continue
				}
				var m map[string]any
				raw, err := os.ReadFile(filepath.Join(sdir, e.Name()))
				if err != nil || json.Unmarshal(raw, &m) != nil {
					continue
				}
				if sid, _ := m["session_id"].(string); sid == sessionID {
					mid, _ := m["mission_id"].(string)
					seen[mid] = true
					out = append(out, m)
				}
			}
			// Read-only legacy migration fallback for flat files matching this sessionID.
			if legacyEntries, lerr := os.ReadDir(missionStateDir()); lerr == nil {
				for _, e := range legacyEntries {
					if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
						continue
					}
					var m map[string]any
					raw, err := os.ReadFile(filepath.Join(missionStateDir(), e.Name()))
					if err != nil || json.Unmarshal(raw, &m) != nil {
						continue
					}
					if sid, _ := m["session_id"].(string); sid == sessionID {
						mid, _ := m["mission_id"].(string)
						if !seen[mid] {
							seen[mid] = true
							out = append(out, m)
						}
					}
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
		if errors.Is(err, os.ErrNotExist) {
			// Legacy flat fallback (read-only, strictly session-checked).
			raw, err = os.ReadFile(filepath.Join(missionStateDir(), rest+".json"))
		}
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
		domain, _ := m["domain"].(string)
		if !validDomains[strings.TrimSpace(domain)] {
			WriteAPIError(w, "bad_request", "invalid mission domain", nil)
			return
		}
		status, _ := m["status"].(string)
		if strings.TrimSpace(status) == "" {
			status = "draft"
		}
		if !validStatuses[strings.TrimSpace(status)] {
			WriteAPIError(w, "bad_request", "invalid mission status", nil)
			return
		}
		if err := verifyMissionReportSignature(m); err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		path, err := missionPath(sessionID, mid)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		tmp, err := os.CreateTemp(sdir, ".mission-*.json")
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
