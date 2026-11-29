package api

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/literature"
)

// handleLiteratureSearch is the read-only Lacuna sidecar surface. It refuses
// under the sovereign air-gap and never forwards tenant data beyond the query.
func (s *Server) handleLiteratureSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.llmSettings != nil && s.llmSettings.GetPublicSnapshot().AirGapped {
		WriteAPIError(w, "forbidden", "literature search is blocked by the sovereign air-gap", nil)
		return
	}
	var req struct {
		Query      string `json:"query"`
		SearchType string `json:"search_type"`
		Limit      int    `json:"limit"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 16*1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || strings.TrimSpace(req.Query) == "" {
		WriteAPIError(w, "bad_request", "query is required", nil)
		return
	}
	if req.Limit <= 0 || req.Limit > 20 {
		req.Limit = 5
	}
	endpoint := strings.TrimSpace(os.Getenv("KUBONA_LACUNA_ENDPOINT"))
	client := literature.NewClient(endpoint)
	out, err := client.Search(r.Context(), req.Query, req.SearchType, req.Limit)
	if err != nil {
		WriteAPIError(w, "bridge_unavailable", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"query": req.Query, "search_type": req.SearchType, "limit": req.Limit,
		"source": "lacuna", "results": out,
	})
}
