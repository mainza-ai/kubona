package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func kubonaStateDir() string {
	dir := strings.TrimSpace(os.Getenv("KUBONA_STATE_DIR"))
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".kubona")
		}
	}
	if dir == "" {
		dir = os.TempDir()
	}
	return dir
}

// confineSpoolPath resolves rawPath strictly inside $KUBONA_STATE_DIR/spools
// after symlink evaluation, refusing traversal, symlinks escaping the spool
// directory, and directory targets.
func confineSpoolPath(rawPath string) (string, error) {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return "", errors.New("spool_path is required")
	}
	if strings.ContainsRune(rawPath, 0) {
		return "", errors.New("invalid spool_path")
	}
	baseDir, err := filepath.Abs(filepath.Join(kubonaStateDir(), "spools"))
	if err != nil {
		return "", fmt.Errorf("resolve spool base: %w", err)
	}
	if evalBase, err := filepath.EvalSymlinks(baseDir); err == nil {
		baseDir = evalBase
	}
	candidate := rawPath
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(baseDir, candidate)
	}
	candidate = filepath.Clean(candidate)
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Errorf("spool_path must refer to an existing file under %s", baseDir)
	}
	rel, err := filepath.Rel(baseDir, resolved)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("spool_path escapes server spool directory: refused")
	}
	info, err := os.Stat(resolved)
	if err != nil || info.IsDir() {
		return "", errors.New("spool_path must be a regular file inside the spool directory")
	}
	return resolved, nil
}

// handleQecRuns serves:
//
//	GET  /api/qec/runs          (structured query over qec_runs)
//	POST /api/qec/runs          (record an immutable experiment attempt)
//	GET  /api/qec/runs/{run_id} (fetch a single attempt)
func (s *Server) handleQecRuns(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/qec/runs")
	path = strings.TrimPrefix(path, "/")
	if path == "cards" {
		if r.Method != http.MethodGet {
			WriteAPIError(w, "method_not_allowed", "GET required for /api/qec/runs/cards", nil)
			return
		}
		s.writeQecRunCards(w, r, nil)
		return
	}
	if path != "" {
		if r.Method != http.MethodGet {
			WriteAPIError(w, "method_not_allowed", "GET required for /api/qec/runs/{run_id}", nil)
			return
		}
		if _, ok := s.ensureMultiLabCallerAuth(w, r); !ok {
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
		if !s.authorizeLabResourceOwner(w, r, rec.SessionID) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": rec})
		return
	}

	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		sid, ok := s.authorizeLabReadScope(w, r, q.Get("session_id"))
		if !ok {
			return
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		pMin, _ := strconv.ParseFloat(q.Get("p_min"), 64)
		pMax, _ := strconv.ParseFloat(q.Get("p_max"), 64)
		runs, err := s.ledger.QueryQecRuns(ledger.QecRunFilter{
			SessionID:         sid,
			CampaignID:        q.Get("campaign_id"),
			CodeCanonicalHash: q.Get("code_canonical_hash"),
			CodeFamily:        q.Get("code_family"),
			Kind:              q.Get("kind"),
			CodeName:          q.Get("code_name"),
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
		out := map[string]any{"ok": true, "count": len(runs), "runs": runs}
		if q.Get("cards") == "1" || q.Get("view") == "benchmark-cards" {
			out["cards"] = qecRunCards(runs)
		}
		writeJSON(w, http.StatusOK, out)

	case http.MethodPost:
		var rec ledger.QecRunRecord
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512*1024)).Decode(&rec); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid qec_run JSON: %v", err), nil)
			return
		}
		if _, ok := s.authorizeLabWrite(w, r, rec.SessionID); !ok {
			return
		}
		// M-P0-1: authoritative qec_runs must originate from server-executed jobs.
		// Direct client writes are refused with 403 unless KUBONA_ALLOW_EXTERNAL_QEC_RUNS=1
		// is explicitly set, in which case they are quarantined as external_unverified
		// and excluded from promotion/RO-Crate/claim validation.
		if os.Getenv("KUBONA_ALLOW_EXTERNAL_QEC_RUNS") != "1" {
			WriteAPIError(w, "forbidden", "direct client writes to /api/qec/runs are disabled; execute a QEC job via /api/jobs so the server records measured runs", map[string]any{
				"hint": "set KUBONA_ALLOW_EXTERNAL_QEC_RUNS=1 only to import quarantined external_unverified runs",
			})
			return
		}
		rec.ProvenanceTier = "external_unverified"
		rec.JobID = ""
		saved, err := s.ledger.RecordQecRun(rec)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"ok": true, "run": saved, "quarantine": "external_unverified",
			"claimable": false,
			"note":      "direct imports are quarantined external_unverified and excluded from promotion/RO-Crate/claim gates unless explicitly validated",
		})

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
	sid, ok := s.authorizeLabReadScope(w, r, req.SessionID)
	if !ok {
		return
	}
	req.SessionID = sid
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
		q := r.URL.Query()
		sid, ok := s.authorizeLabReadScope(w, r, q.Get("session_id"))
		if !ok {
			return
		}
		cid := strings.TrimSpace(q.Get("campaign_id"))
		if cid == "" {
			WriteAPIError(w, "bad_request", "campaign_id query parameter is required", nil)
			return
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		entries, err := s.ledger.ListNotebookEntriesForSession(sid, cid, limit)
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
		if _, ok := s.authorizeLabWrite(w, r, entry.SessionID); !ok {
			return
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
	if _, ok := s.authorizeLabWrite(w, r, req.SessionID); !ok {
		return
	}
	safePath, err := confineSpoolPath(req.SpoolPath)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	receipt, err := s.ledger.IngestPythonSpool(req.SessionID, req.RunID, safePath)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "receipt": receipt})
}

var reportNumericClaimRE = regexp.MustCompile(`(?i)\b(?:ler|logical_error_rate)\s*[=:]\s*([0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?)\b`)
var reportCodeParamRE = regexp.MustCompile(`\[\[\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*\]\]`)
var reportDistClaimRE = regexp.MustCompile(`(?i)\bd\s*[=:]\s*(\d+)\b`)
var reportThresholdClaimRE = regexp.MustCompile(`(?i)\bthreshold\s*[=:]\s*([0-9]+(?:\.[0-9]+)?)`)
var reportRunRefRE = regexp.MustCompile(`(?i)\brun_id\s*[=:]\s*([A-Za-z0-9_.-]+)\b`)

// POST /api/qec/report-lint — deterministic M1 report lint verifying every
// reported LER, [[n,k,d]] code parameter, distance, or threshold line cites a
// real server-measured qec_runs.run_id and matches the stored values.
func (s *Server) handleQecReportLint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	var req struct {
		SessionID      string `json:"session_id,omitempty"`
		ReportMarkdown string `json:"report_markdown"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512*1024)).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid report-lint JSON: %v", err), nil)
		return
	}
	sid, ok := s.authorizeLabReadScope(w, r, req.SessionID)
	if !ok {
		return
	}
	type violation struct {
		Line   int    `json:"line"`
		Reason string `json:"reason"`
		Text   string `json:"text"`
	}
	var violations []violation
	var warnings []string
	checked := 0
	ignoredNumeric := 0
	claimTermRE := regexp.MustCompile(`(?i)\b(?:ler|logical_error_rate|threshold|distance|ci_low|ci_high)\b`)
	for idx, line := range strings.Split(req.ReportMarkdown, "\n") {
		numMatch := reportNumericClaimRE.FindStringSubmatch(line)
		codeMatch := reportCodeParamRE.FindStringSubmatch(line)
		distMatch := reportDistClaimRE.FindStringSubmatch(line)
		threshMatch := reportThresholdClaimRE.FindStringSubmatch(line)
		if len(numMatch) < 2 && len(codeMatch) < 4 && len(distMatch) < 2 && len(threshMatch) < 2 {
			if claimTermRE.MatchString(line) && regexp.MustCompile(`[0-9]`).MatchString(line) {
				ignoredNumeric++
			}
			continue
		}
		checked++
		refMatch := reportRunRefRE.FindStringSubmatch(line)
		if len(refMatch) < 2 {
			violations = append(violations, violation{Line: idx + 1, Reason: "missing_run_id_citation", Text: strings.TrimSpace(line)})
			continue
		}
		runRec, err := s.ledger.GetQecRun(refMatch[1])
		if err != nil || !s.checkLabResourceOwnerSilent(r, runRec.SessionID) || (sid != "" && runRec.SessionID != sid) {
			violations = append(violations, violation{Line: idx + 1, Reason: "unknown_run_id:" + refMatch[1], Text: strings.TrimSpace(line)})
			continue
		}
		if runRec.ProvenanceTier != "" && runRec.ProvenanceTier != "server_measured" {
			violations = append(violations, violation{
				Line:   idx + 1,
				Reason: fmt.Sprintf("untrusted_provenance_tier:%s (run_id=%s)", runRec.ProvenanceTier, runRec.RunID),
				Text:   strings.TrimSpace(line),
			})
		}
		if len(numMatch) >= 2 {
			reportedVal, err := strconv.ParseFloat(numMatch[1], 64)
			if err != nil {
				violations = append(violations, violation{Line: idx + 1, Reason: "unparseable_numeric_claim", Text: strings.TrimSpace(line)})
			} else {
				relTol := math.Max(1e-6, math.Abs(runRec.LogicalErrorRate)*0.02)
				if math.Abs(reportedVal-runRec.LogicalErrorRate) > relTol {
					violations = append(violations, violation{
						Line:   idx + 1,
						Reason: fmt.Sprintf("value_mismatch (reported=%g, recorded=%g, run_id=%s)", reportedVal, runRec.LogicalErrorRate, runRec.RunID),
						Text:   strings.TrimSpace(line),
					})
				}
			}
		}
		recordedD := runRec.DProved
		if recordedD <= 0 {
			recordedD = runRec.DCirc
		}
		if len(codeMatch) >= 4 {
			rn, _ := strconv.Atoi(codeMatch[1])
			rk, _ := strconv.Atoi(codeMatch[2])
			rd, _ := strconv.Atoi(codeMatch[3])
			if (runRec.N > 0 && rn != runRec.N) || (runRec.K > 0 && rk != runRec.K) || (recordedD > 0 && rd != recordedD) {
				violations = append(violations, violation{
					Line:   idx + 1,
					Reason: fmt.Sprintf("code_param_mismatch (reported=[[%d,%d,%d]], recorded=[[%d,%d,%d]], run_id=%s)", rn, rk, rd, runRec.N, runRec.K, recordedD, runRec.RunID),
					Text:   strings.TrimSpace(line),
				})
			}
		}
		if len(distMatch) >= 2 && recordedD > 0 {
			rd, _ := strconv.Atoi(distMatch[1])
			if rd != recordedD {
				violations = append(violations, violation{
					Line:   idx + 1,
					Reason: fmt.Sprintf("distance_mismatch (reported=%d, recorded=%d, run_id=%s)", rd, recordedD, runRec.RunID),
					Text:   strings.TrimSpace(line),
				})
			}
		}
		if len(threshMatch) >= 2 {
			reportedThr, perr := strconv.ParseFloat(threshMatch[1], 64)
			if perr != nil {
				violations = append(violations, violation{Line: idx + 1, Reason: "unparseable_threshold_claim", Text: strings.TrimSpace(line)})
			} else if runRec.Threshold <= 0 {
				warnings = append(warnings, fmt.Sprintf("line %d: threshold claim cites run %s with no recorded threshold field; not verified", idx+1, runRec.RunID))
			} else {
				tol := math.Max(1e-6, math.Abs(runRec.Threshold)*0.02)
				if math.Abs(reportedThr-runRec.Threshold) > tol {
					violations = append(violations, violation{
						Line:   idx + 1,
						Reason: fmt.Sprintf("threshold_mismatch (reported=%g, recorded=%g, run_id=%s)", reportedThr, runRec.Threshold, runRec.RunID),
						Text:   strings.TrimSpace(line),
					})
				}
			}
		}
	}
	if checked == 0 && ignoredNumeric > 0 {
		warnings = append(warnings, fmt.Sprintf("numeric QEC terms found on %d line(s) but no recognized ler/logical_error_rate/threshold=value claim pattern matched; claims_checked=0", ignoredNumeric))
	}
	if warnings == nil {
		warnings = []string{}
	}
	if violations == nil {
		violations = []violation{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                    len(violations) == 0,
		"claims_checked":        checked,
		"violation_count":       len(violations),
		"violations":            violations,
		"warnings":              warnings,
		"ignored_numeric_lines": ignoredNumeric,
	})
}

// qecRunCards projects authoritative qec_runs rows into benchmark cards with
// code hash, noise, decoder, CI, measurement/outcome and claimability.
func qecRunCards(runs []ledger.QecRunRecord) []map[string]any {
	cards := make([]map[string]any, 0, len(runs))
	for _, r := range runs {
		claimable := r.Shots > 0 && r.ExecutionStatus == "completed" &&
			r.MeasurementStatus == "valid" && r.ProvenanceTier == "server_measured" &&
			r.CodeCanonicalHash != "" && !math.IsNaN(r.LogicalErrorRate) &&
			r.LogicalErrorRate >= 0 && r.LogicalErrorRate <= 1
		kind := strings.TrimSpace(r.Kind)
		if kind == "" {
			kind = "qec_run"
		}
		evidenceClass := "qec_run_computation_non_shot"
		limitations := "Non-shot QEC computation; logical_error_rate/ci are null and claimable=false."
		if r.Shots > 0 {
			evidenceClass = "qec_run_simulated_memory"
			limitations = "Simulator-measured QEC memory run (hardware=false): conditional on recorded noise/decoder/shots."
		}
		if r.ProvenanceTier == "external_unverified" {
			claimable = false
			evidenceClass = "qec_run_external_unverified"
			limitations = "External unverified QEC row (quarantined)."
		}
		card := map[string]any{
			"run_id": r.RunID, "session_id": r.SessionID, "kind": kind,
			"code_name": r.CodeName, "code_family": r.CodeFamily,
			"code_canonical_hash": r.CodeCanonicalHash,
			"n":                   r.N, "k": r.K, "d": r.DProved, "d_kind": r.DKind,
			"noise_model": r.NoiseModel, "noise_params": r.NoiseParamsJSON,
			"p_physical": r.PPhysical, "decoder": r.Decoder, "rounds": r.Rounds,
			"shots": r.Shots, "errors": r.Errors,
			"ci_level": r.CILevel, "execution_status": r.ExecutionStatus,
			"measurement_status": r.MeasurementStatus, "scientific_outcome": r.ScientificOutcome,
			"provenance_tier": r.ProvenanceTier, "claimable": claimable,
			"evidence_class": evidenceClass, "limitations": limitations,
			"job_id": r.JobID, "created_at": r.CreatedAt,
		}
		if r.Shots > 0 {
			card["ler"] = r.LogicalErrorRate
			card["ci_low"] = r.CILow
			card["ci_high"] = r.CIHigh
		} else {
			card["ler"] = nil
			card["ci_low"] = nil
			card["ci_high"] = nil
		}
		cards = append(cards, card)
	}
	return cards
}

func (s *Server) writeQecRunCards(w http.ResponseWriter, r *http.Request, runs []ledger.QecRunRecord) {
	q := r.URL.Query()
	sid, ok := s.authorizeLabReadScope(w, r, q.Get("session_id"))
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if runs == nil {
		var err error
		runs, err = s.ledger.QueryQecRuns(ledger.QecRunFilter{
			SessionID: sid, Kind: q.Get("kind"), CodeFamily: q.Get("code_family"),
			NoiseModel: q.Get("noise_model"), Decoder: q.Get("decoder"),
			MeasurementStatus: q.Get("measurement_status"), Limit: limit,
		})
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
	}
	cards := qecRunCards(runs)
	if cards == nil {
		cards = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "schema": "kubona.qec.benchmark_cards/v1",
		"count": len(cards), "cards": cards,
	})
}
