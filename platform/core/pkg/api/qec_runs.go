package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// handleQecRuns serves:
//
//	GET  /api/qec/runs          (structured query over qec_runs)
//	POST /api/qec/runs          (record an immutable experiment attempt)
//	GET  /api/qec/runs/{run_id} (fetch a single attempt)
func (s *Server) handleQecRuns(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/qec/runs")
	path = strings.TrimPrefix(path, "/")
	if path != "" {
		if r.Method != http.MethodGet {
			WriteAPIError(w, "method_not_allowed", "GET required for /api/qec/runs/{run_id}", nil)
			return
		}
		rec, err := s.ledger.GetQecRun(path)
		if err != nil {
			if errors.Is(err, ledger.ErrRunNotFound) {
				WriteAPIError(w, "not_found", err.Error(), nil)
				return
			}
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		if rec.SessionID != "" {
			if _, ok := s.authorizeKnownSession(w, r, rec.SessionID); !ok {
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": rec})
		return
	}

	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		sid := strings.TrimSpace(q.Get("session_id"))
		if sid != "" {
			if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
				return
			}
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		pMin, _ := strconv.ParseFloat(q.Get("p_min"), 64)
		pMax, _ := strconv.ParseFloat(q.Get("p_max"), 64)
		runs, err := s.ledger.QueryQecRuns(ledger.QecRunFilter{
			SessionID:         sid,
			CampaignID:        q.Get("campaign_id"),
			CodeCanonicalHash: q.Get("code_canonical_hash"),
			CodeFamily:        q.Get("code_family"),
			ScheduleID:        q.Get("schedule_id"),
			NoiseModel:        q.Get("noise_model"),
			Decoder:           q.Get("decoder"),
			ExecutionStatus:   q.Get("execution_status"),
			MeasurementStatus: q.Get("measurement_status"),
			ScientificOutcome: q.Get("scientific_outcome"),
			ExperimentKey:     q.Get("experiment_key"),
			TextQuery:         q.Get("q"),
			PMin:              pMin,
			PMax:              pMax,
			Limit:             limit,
		})
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(runs), "runs": runs})

	case http.MethodPost:
		var rec ledger.QecRunRecord
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512*1024)).Decode(&rec); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid qec_run JSON: %v", err), nil)
			return
		}
		if rec.SessionID != "" {
			if _, ok := s.authorizeKnownSession(w, r, rec.SessionID); !ok {
				return
			}
		}
		saved, err := s.ledger.RecordQecRun(rec)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "run": saved})

	default:
		WriteAPIError(w, "method_not_allowed", "GET or POST required", nil)
	}
}

// POST /api/qec/have-we-tried — staged exact -> structured near -> text lookup.
func (s *Server) handleQecHaveWeTried(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	var req ledger.HaveWeTriedQuery
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid have-we-tried JSON: %v", err), nil)
		return
	}
	if req.SessionID != "" {
		if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
			return
		}
	}
	res, err := s.ledger.HaveWeTried(req)
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// GET/POST /api/qec/notebook — append-only typed campaign notebook.
func (s *Server) handleQecNotebook(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cid := strings.TrimSpace(r.URL.Query().Get("campaign_id"))
		if cid == "" {
			WriteAPIError(w, "bad_request", "campaign_id query parameter is required", nil)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		entries, err := s.ledger.ListNotebookEntries(cid, limit)
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "campaign_id": cid, "entries": entries})

	case http.MethodPost:
		var entry ledger.NotebookEntry
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&entry); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid notebook entry JSON: %v", err), nil)
			return
		}
		if entry.SessionID != "" {
			if _, ok := s.authorizeKnownSession(w, r, entry.SessionID); !ok {
				return
			}
		}
		saved, err := s.ledger.AppendNotebookEntry(entry)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "entry": saved})

	default:
		WriteAPIError(w, "method_not_allowed", "GET or POST required", nil)
	}
}

// POST /api/qec/spool/ingest — verify & anchor air-gapped Python JSONL spool into Go ledger_events.
func (s *Server) handleQecSpoolIngest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	var req struct {
		SessionID string `json:"session_id"`
		RunID     string `json:"run_id"`
		SpoolPath string `json:"spool_path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid spool ingest JSON: %v", err), nil)
		return
	}
	if req.SessionID != "" {
		if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
			return
		}
	}
	receipt, err := s.ledger.IngestPythonSpool(req.SessionID, req.RunID, req.SpoolPath)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "receipt": receipt})
}

var reportNumericClaimRE = regexp.MustCompile(`(?i)\b(?:ler|logical_error_rate)\s*[=:]\s*([0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?)\b`)
var reportRunRefRE = regexp.MustCompile(`(?i)\brun_id\s*[=:]\s*([A-Za-z0-9_.-]+)\b`)

// POST /api/qec/report-lint — deterministic M1 report lint verifying every
// reported LER line cites a real qec_runs.run_id and matches the stored value.
func (s *Server) handleQecReportLint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	var req struct {
		ReportMarkdown string `json:"report_markdown"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512*1024)).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid report-lint JSON: %v", err), nil)
		return
	}
	type violation struct {
		Line   int    `json:"line"`
		Reason string `json:"reason"`
		Text   string `json:"text"`
	}
	var violations []violation
	checked := 0
	for idx, line := range strings.Split(req.ReportMarkdown, "\n") {
		numMatch := reportNumericClaimRE.FindStringSubmatch(line)
		if len(numMatch) < 2 {
			continue
		}
		checked++
		reportedVal, err := strconv.ParseFloat(numMatch[1], 64)
		if err != nil {
			violations = append(violations, violation{Line: idx + 1, Reason: "unparseable_numeric_claim", Text: strings.TrimSpace(line)})
			continue
		}
		refMatch := reportRunRefRE.FindStringSubmatch(line)
		if len(refMatch) < 2 {
			violations = append(violations, violation{Line: idx + 1, Reason: "missing_run_id_citation", Text: strings.TrimSpace(line)})
			continue
		}
		runRec, err := s.ledger.GetQecRun(refMatch[1])
		if err != nil {
			violations = append(violations, violation{Line: idx + 1, Reason: "unknown_run_id:" + refMatch[1], Text: strings.TrimSpace(line)})
			continue
		}
		relTol := math.Max(1e-6, math.Abs(runRec.LogicalErrorRate)*0.02)
		if math.Abs(reportedVal-runRec.LogicalErrorRate) > relTol {
			violations = append(violations, violation{
				Line:   idx + 1,
				Reason: fmt.Sprintf("value_mismatch (reported=%g, recorded=%g, run_id=%s)", reportedVal, runRec.LogicalErrorRate, runRec.RunID),
				Text:   strings.TrimSpace(line),
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               len(violations) == 0,
		"claims_checked":   checked,
		"violation_count":  len(violations),
		"violations":       violations,
	})
}
