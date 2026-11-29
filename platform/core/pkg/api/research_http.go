package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/research"
)

// handleResearchCapabilities lists the Go evidence kernel operations and the
// Python-worker operations. It is a read-only catalogue.
func (s *Server) handleResearchCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"go":     research.Capabilities(),
		"python": []string{"PRA-10", "PRA-14", "PRA-16", "PRA-19", "PRA-21", "PRA-23"},
	})
}

// handleResearchRun dispatches one pure evidence-kernel operation. It never
// executes experiments, writes the ledger, or spends: callers still go through
// the normal admission/settlement rail. Payloads are bounded to 1 MiB.
func (s *Server) handleResearchRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Kind    string          `json:"kind"`
		Payload json.RawMessage `json:"payload"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid research request", nil)
		return
	}
	if strings.TrimSpace(req.Kind) == "" {
		WriteAPIError(w, "bad_request", "kind is required", nil)
		return
	}
	// Storage-backed operations must never accept a caller-controlled path:
	// a bearer token would otherwise be an arbitrary-file-write primitive.
	if req.Kind == "negatives_add" || req.Kind == "negatives_list" {
		var fields map[string]any
		if err := json.Unmarshal(req.Payload, &fields); err != nil {
			WriteAPIError(w, "bad_request", "negatives payload must be an object", nil)
			return
		}
		fields["path"] = researchNegativesPath()
		raw, err := json.Marshal(fields)
		if err != nil {
			WriteAPIError(w, "internal", "could not encode research payload", nil)
			return
		}
		req.Payload = raw
	}
	out, err := research.Run(req.Kind, req.Payload)
	if err != nil {
		var ext *research.ExternalWorkerError
		if errors.As(err, &ext) {
			WriteAPIError(w, "external_worker", ext.Error(), map[string]any{"kind": ext.Kind})
			return
		}
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// researchNegativesPath is server-owned. The API never accepts a caller path
// for a write; explicit-path access remains available to the Go library/CLI.
func researchNegativesPath() string {
	dir := strings.TrimSpace(os.Getenv("KUBONA_STATE_DIR"))
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".kubona")
		}
	}
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "research", "negative-results.jsonl")
}
