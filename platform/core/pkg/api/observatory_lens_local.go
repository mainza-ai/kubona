package api

// E-05: serve a locally cached Atlas lens frame by operation id. The frame is
// only ever read from the server-owned artifacts directory; traversal and
// unknown operations refuse. When no local frame exists the endpoint says so
// instead of proxying an arbitrary URL.

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func (s *Server) handleObservatoryLensLocalFrame(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "GET required for local lens frames", nil)
		return
	}
	opID := strings.TrimSpace(r.URL.Query().Get("operation_id"))
	frameRaw := strings.TrimSpace(r.URL.Query().Get("frame"))
	if !validAtlasOperationID(opID) {
		WriteAPIError(w, "bad_request", "operation_id is missing or invalid", nil)
		return
	}
	frame, err := strconv.Atoi(frameRaw)
	if err != nil || frame < 0 || frame > 63 {
		WriteAPIError(w, "bad_request", "frame must be an integer in 0..63", nil)
		return
	}
	owner, _, _, ok := s.ledger.GetLensOperation(opID)
	if !ok || owner == "" {
		WriteAPIError(w, "not_found", "unknown lens operation", nil)
		return
	}
	if !s.authorizeLabResourceOwner(w, r, owner) {
		return
	}
	dir, err := artifactsDir()
	if err != nil {
		WriteAPIError(w, "storage_blocked", "artifact directory is unavailable", nil)
		return
	}
	root := filepath.Join(dir, opID)
	name := filepath.Join(root, "frame-"+strconv.Itoa(frame)+".png")
	// The operation id is validated and the frame is an integer, but keep the
	// containment check anyway: this path must never escape the artifact root.
	cleanRoot, _ := filepath.Abs(root)
	cleanName, _ := filepath.Abs(name)
	if !strings.HasPrefix(cleanName, cleanRoot+string(os.PathSeparator)) {
		WriteAPIError(w, "forbidden", "frame path escapes the operation directory", nil)
		return
	}
	raw, err := os.ReadFile(cleanName)
	if err != nil {
		WriteAPIError(w, "not_found", "frame is not cached locally for this operation", nil)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}
