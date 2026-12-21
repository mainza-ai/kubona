package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// handleProvenanceRecords is the authoritative Go plane for MCP
// provenance/write_record + query_records (E-01). Records are sealed into the
// same hash-chained ledger_events table under the closed `provenance_recorded`
// event type and therefore covered by /api/ledger/verify.
func (s *Server) handleProvenanceRecords(w http.ResponseWriter, r *http.Request) {
	tenant, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		WriteAPIError(w, "unauthorized", "provenance records require a bearer token", nil)
		return
	}
	if tenant == "" {
		tenant = "default"
	}
	switch r.Method {
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 128*1024)
		var req struct {
			Kind    string         `json:"kind"`
			Payload map[string]any `json:"payload"`
			Label   string         `json:"label"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid provenance record JSON: %v", err), nil)
			return
		}
		label := strings.TrimSpace(req.Label)
		if label != "" && label != "public" && label != "tenant/"+tenant {
			WriteAPIError(w, "forbidden", "cross-tenant provenance label refused", nil)
			return
		}
		rec, err := s.ledger.AppendProvenanceRecord(tenant, req.Kind, req.Payload, label, s.signingKeyOrNil())
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "record_id": rec.RecordID, "record_hash": rec.RecordHash,
			"content_hash": rec.ContentHash, "chain_ok": true, "label": rec.Label,
			"kind": rec.Kind, "event_id": rec.EventID, "authoritative_plane": "go",
		})
	case http.MethodGet:
		q := r.URL.Query()
		includePublic := q.Get("include_public") == "1" || tenant == "default"
		limit := 100
		offset := 0
		if _, err := fmt.Sscanf(q.Get("limit"), "%d", &limit); err != nil {
			limit = 100
		}
		if _, err := fmt.Sscanf(q.Get("offset"), "%d", &offset); err != nil {
			offset = 0
		}
		records, total, err := s.ledger.QueryProvenanceRecords(tenant, strings.TrimSpace(q.Get("kind")), includePublic, limit, offset)
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		if records == nil {
			records = make([]ledger.ProvenanceRecord, 0)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "count": total, "returned": len(records), "offset": offset,
			"limit": limit, "truncated": offset+len(records) < total, "records": records,
		})
	default:
		WriteAPIError(w, "method_not_allowed", "GET or POST required", nil)
	}
}
