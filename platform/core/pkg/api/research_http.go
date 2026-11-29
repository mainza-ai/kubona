package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
		"python": []string{"PRA-10", "PRA-16", "PRA-19", "PRA-21", "PRA-23"},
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
