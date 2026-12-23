package api

import (
	"context"
	"encoding/hex"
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
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	pb "github.com/mainza-ai/kubona/core/proto"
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
	if path == "proof-tools" {
		if r.Method != http.MethodGet {
			WriteAPIError(w, "method_not_allowed", "GET required for /api/qec/runs/proof-tools", nil)
			return
		}
		if _, ok := s.authorizeLabReadScope(w, r, r.URL.Query().Get("session_id")); !ok {
			return
		}
		s.writeQecProofTools(w, r)
		return
	}
	if strings.HasSuffix(path, "/verify-proof") {
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required for /api/qec/runs/{run_id}/verify-proof", nil)
			return
		}
		if _, ok := s.ensureMultiLabCallerAuth(w, r); !ok {
			return
		}
		runID := strings.TrimSuffix(path, "/verify-proof")
		rec, err := s.ledger.GetQecRun(runID)
		if err != nil {
			if errors.Is(err, ledger.ErrRunNotFound) {
				WriteAPIError(w, "not_found", err.Error(), nil)
				return
			}
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		sess, ok := s.authorizeLabWrite(w, r, rec.SessionID)
		if !ok {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2*1024*1024)
		var req struct {
			Bundle   map[string]any `json:"bundle"`
			TimeoutS int            `json:"timeout_s"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid proof verification JSON: "+err.Error(), nil)
			return
		}
		if req.Bundle == nil || strings.TrimSpace(chemistryString(req.Bundle["dimacs_cnf"])) == "" {
			WriteAPIError(w, "bad_request", "bundle with dimacs_cnf is required", nil)
			return
		}
		if rec.ProvenanceTier != "" && rec.ProvenanceTier != "server_measured" {
			WriteAPIError(w, "forbidden", "proof verification requires an authoritative server_measured qec_run (provenance_tier="+rec.ProvenanceTier+")", nil)
			return
		}
		recordedD := rec.DProved
		if recordedD <= 0 {
			recordedD = rec.DCirc
		}
		if recordedD <= 0 {
			WriteAPIError(w, "bad_request", "recorded run has no proved/computed distance to verify against", nil)
			return
		}
		bundleD, dOK := req.Bundle["d_proved"].(float64)
		if !dOK || int(bundleD) != recordedD {
			WriteAPIError(w, "bad_request", fmt.Sprintf("bundle d_proved=%v does not match recorded run distance=%d", req.Bundle["d_proved"], recordedD), nil)
			return
		}
		// Bind the caller-supplied bundle to the settled job's recorded DRAT
		// proof obligation. Without this check any arbitrary UNSAT CNF could
		// be solved and mislabeled as proof verification for this run.
		if rec.JobID == "" || s.jobRunner == nil {
			WriteAPIError(w, "bad_request", "recorded run has no settled job proof obligation to verify", nil)
			return
		}
		job, jerr := s.jobRunner.GetJob(rec.JobID)
		if jerr != nil || job == nil || job.Status != pb.JobStatus_JOB_STATUS_COMPLETED || len(job.ResultJSON) == 0 {
			WriteAPIError(w, "bad_request", "recorded run has no completed job result carrying a DRAT proof obligation", nil)
			return
		}
		var jobRes map[string]any
		if json.Unmarshal(job.ResultJSON, &jobRes) != nil || jobRes == nil {
			WriteAPIError(w, "bad_request", "recorded run job result is unreadable", nil)
			return
		}
		var obligation map[string]any
		for _, key := range []string{"drat_proof_obligation", "drat_certificate", "drat_bundle"} {
			if m, ok := jobRes[key].(map[string]any); ok && m != nil {
				obligation = m
				break
			}
		}
		if obligation == nil {
			WriteAPIError(w, "bad_request", "recorded run job result carries no DRAT proof obligation", nil)
			return
		}
		expectedCNF, _ := obligation["dimacs_cnf"].(string)
		submittedCNF, _ := req.Bundle["dimacs_cnf"].(string)
		if expectedCNF == "" || submittedCNF != expectedCNF {
			WriteAPIError(w, "bad_request", "bundle dimacs_cnf does not match the recorded job proof obligation", nil)
			return
		}
		if expD, ok := obligation["d_proved"].(float64); ok && int(expD) != recordedD {
			WriteAPIError(w, "bad_request", fmt.Sprintf("recorded job obligation d_proved=%v is inconsistent with qec_run distance=%d", expD, recordedD), nil)
			return
		}
		cnfSum := kcrypto.HashSHA256([]byte(submittedCNF))
		computedCNFHash := hex.EncodeToString(cnfSum[:])
		expectedCNFHash, _ := obligation["cnf_problem_sha256"].(string)
		if expectedCNFHash != "" && !strings.EqualFold(computedCNFHash, expectedCNFHash) {
			WriteAPIError(w, "bad_request", "bundle dimacs_cnf hash does not match the recorded job proof obligation", nil)
			return
		}
		for _, key := range []string{"cnf_problem_sha256", "cnf_z_problem_sha256"} {
			if expected, _ := obligation[key].(string); expected != "" {
				if supplied, _ := req.Bundle[key].(string); supplied != "" && !strings.EqualFold(supplied, expected) {
					WriteAPIError(w, "bad_request", fmt.Sprintf("bundle %s does not match the recorded job proof obligation", key), nil)
					return
				}
			}
		}
		if req.TimeoutS == 0 {
			req.TimeoutS = 30
		}
		if req.TimeoutS < 1 || req.TimeoutS > 120 {
			WriteAPIError(w, "bad_request", "timeout_s must be an integer in [1,120]", nil)
			return
		}
		bridge := s.bridgeClient()
		if bridge == nil {
			WriteAPIError(w, "bridge_unavailable", "quantum bridge unavailable for QEC proof verification", nil)
			return
		}
		verifyBundle := map[string]any{
			"schema":             "kubona-drat-proof-obligation-bundle-v2",
			"d_proved":           recordedD,
			"dimacs_cnf":         expectedCNF,
			"cnf_problem_sha256": computedCNFHash,
		}
		spec, _ := json.Marshal(map[string]any{"kind": "qec_verify_drat_proof", "bundle": verifyBundle, "timeout_s": req.TimeoutS})
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(2*req.TimeoutS+10)*time.Second)
		defer cancel()
		resp, berr := bridge.RunExperiment(ctx, &pb.ExperimentRequest{SpecJson: string(spec), SessionId: rec.SessionID})
		if berr != nil || resp == nil {
			msg := "proof verification bridge call failed"
			if berr != nil {
				msg = berr.Error()
			}
			WriteAPIError(w, "bridge_unavailable", msg, nil)
			return
		}
		var out map[string]any
		if len(resp.ResultJson) == 0 || json.Unmarshal([]byte(resp.ResultJson), &out) != nil || out == nil {
			msg := strings.TrimSpace(resp.ErrorMessage)
			if msg == "" {
				msg = "proof verification bridge returned an unparseable result"
			}
			WriteAPIError(w, "bad_request", msg, nil)
			return
		}
		if success, _ := out["success"].(bool); !success {
			WriteAPIError(w, "bad_request", strings.TrimSpace(chemistryString(out["error"])), map[string]any{"code": chemistryString(out["error_code"])})
			return
		}
		// Seal the verification attempt in the hash-chained provenance ledger.
		audit := map[string]any{
			"run_id": rec.RunID, "session_id": rec.SessionID, "job_id": rec.JobID,
			"proof_obligation_sha256": expectedCNFHash,
			"proof_verified":          out["proof_verified"], "status": out["status"],
			"proof_sha256": out["proof_sha256"], "cnf_sha256": out["cnf_sha256"],
			"solver": out["solver"], "checker": out["checker"],
		}
		tenantID := "default"
		if sess != nil && strings.TrimSpace(sess.TenantID) != "" {
			tenantID = sess.TenantID
		}
		prov, perr := s.ledger.AppendProvenanceRecord(tenantID, "qec_drat_proof_verification", audit, "", s.signingKeyOrNil())
		if perr != nil {
			WriteAPIError(w, "internal", "proof verification audit ledger write failed: "+perr.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "run_id": rec.RunID,
			"proof_verified": out["proof_verified"], "status": out["status"],
			"proof_sha256": out["proof_sha256"], "trimmed_proof_sha256": out["trimmed_proof_sha256"],
			"cnf_sha256": out["cnf_sha256"], "solver": out["solver"], "checker": out["checker"],
			"error": out["error"], "limitations": out["limitations"],
			"audit_record_id": prov.RecordID, "audit_record_hash": prov.RecordHash, "audit_event_id": prov.EventID,
		})
		return
	}
	if strings.HasSuffix(path, "/card") {
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required for /api/qec/runs/{run_id}/card", nil)
			return
		}
		if _, ok := s.ensureMultiLabCallerAuth(w, r); !ok {
			return
		}
		runID := strings.TrimSuffix(path, "/card")
		rec, err := s.ledger.GetQecRun(runID)
		if err != nil {
			if errors.Is(err, ledger.ErrRunNotFound) {
				WriteAPIError(w, "not_found", err.Error(), nil)
				return
			}
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		if _, ok := s.authorizeLabWrite(w, r, rec.SessionID); !ok {
			return
		}
		s.writeQecBenchmarkCard(w, *rec)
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

// writeQecProofTools reports the bridge-side availability of the optional
// CaDiCaL/Kissat + drat-trim toolchain so the UI can show obligation_only
// remediation before dispatching a proof verification attempt. Read-only and
// bounded: no solver runs, no network egress, no secrets.
func (s *Server) writeQecProofTools(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{
		"ok": true, "schema": "kubona.qec.proof_tools/v1",
		"solver_available": false, "checker_available": false, "proof_verification_available": false,
		"solver": nil, "checker": nil, "status": "bridge_unavailable",
		"required":    []string{"cadical or kissat", "drat-trim"},
		"missing":     []string{"cadical or kissat", "drat-trim"},
		"remediation": "Start the quantum bridge transport so proof tool availability can be reported; until then proofs remain obligation_only.",
		"error":       "",
	}
	bridge := s.bridgeClient()
	if bridge == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	resp, err := bridge.RunExperiment(ctx, &pb.ExperimentRequest{SpecJson: `{"kind":"qec_proof_tools"}`})
	if err != nil || resp == nil {
		msg := "proof tools probe bridge call failed"
		if err != nil {
			msg = err.Error()
		}
		out["status"] = "bridge_unavailable"
		out["error"] = msg
		writeJSON(w, http.StatusOK, out)
		return
	}
	var tools map[string]any
	if len(resp.ResultJson) == 0 || json.Unmarshal([]byte(resp.ResultJson), &tools) != nil || tools == nil {
		msg := strings.TrimSpace(resp.ErrorMessage)
		if msg == "" {
			msg = "proof tools probe returned an unparseable result"
		}
		out["status"] = "bridge_error"
		out["error"] = msg
		writeJSON(w, http.StatusOK, out)
		return
	}
	if success, _ := tools["success"].(bool); !success {
		out["status"] = "bridge_error"
		out["error"] = strings.TrimSpace(chemistryString(tools["error"]))
		writeJSON(w, http.StatusOK, out)
		return
	}
	for _, key := range []string{"schema", "solver_available", "checker_available", "proof_verification_available", "solver", "checker", "status", "required", "missing", "remediation"} {
		if v, ok := tools[key]; ok {
			out[key] = v
		}
	}
	writeJSON(w, http.StatusOK, out)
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
	claimTermRE := regexp.MustCompile(`(?i)\b(?:ler|logical[\s_]+error[\s_]+rate|threshold|distance|ci_low|ci_high)\b`)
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
	// Structured parsed claim spans + syntax suggestions make the linter's
	// accepted grammar machine-readable instead of leaving prose silently
	// unchecked. This pass is read-only and reuses the same regexes/run auth.
	type parsedClaim struct {
		Line     int    `json:"line"`
		Kind     string `json:"kind"`
		Field    string `json:"field"`
		Value    any    `json:"value"`
		Raw      string `json:"raw"`
		RunID    string `json:"run_id"`
		Verified bool   `json:"verified"`
		Reason   string `json:"reason,omitempty"`
	}
	type lintSuggestion struct {
		Line      int    `json:"line"`
		Text      string `json:"text"`
		Suggested string `json:"suggested"`
	}
	parsedClaims := []parsedClaim{}
	suggestions := []lintSuggestion{}
	firstNumberRE := regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?`)
	for idx, line := range strings.Split(req.ReportMarkdown, "\n") {
		trimmed := strings.TrimSpace(line)
		numMatch := reportNumericClaimRE.FindStringSubmatch(line)
		codeMatch := reportCodeParamRE.FindStringSubmatch(line)
		distMatch := reportDistClaimRE.FindStringSubmatch(line)
		threshMatch := reportThresholdClaimRE.FindStringSubmatch(line)
		if len(numMatch) < 2 && len(codeMatch) < 4 && len(distMatch) < 2 && len(threshMatch) < 2 {
			if claimTermRE.MatchString(line) && regexp.MustCompile(`[0-9]`).MatchString(line) {
				num := firstNumberRE.FindString(line)
				tmpl := "LER = <recorded value> run_id = <recorded qec_run_id>"
				if num != "" {
					tmpl = "LER = " + num + " run_id = <recorded qec_run_id>"
				}
				suggestions = append(suggestions, lintSuggestion{
					Line: idx + 1, Text: trimmed,
					Suggested: tmpl + " (or remove unsupported numeric QEC prose)",
				})
			}
			continue
		}
		refMatch := reportRunRefRE.FindStringSubmatch(line)
		runID := ""
		var rr ledger.QecRunRecord
		baseReason := ""
		if len(refMatch) >= 2 {
			runID = refMatch[1]
			if rec, rerr := s.ledger.GetQecRun(runID); rerr == nil && s.checkLabResourceOwnerSilent(r, rec.SessionID) && (sid == "" || rec.SessionID == sid) {
				rr = *rec
				if rr.ProvenanceTier != "" && rr.ProvenanceTier != "server_measured" {
					baseReason = "untrusted_provenance_tier:" + rr.ProvenanceTier
				}
			} else {
				baseReason = "unknown_run_id:" + runID
			}
		} else {
			baseReason = "missing_run_id_citation"
		}
		recordedD := rr.DProved
		if recordedD <= 0 {
			recordedD = rr.DCirc
		}
		if len(numMatch) >= 2 {
			pc := parsedClaim{Line: idx + 1, Kind: "ler", Field: "logical_error_rate", Raw: numMatch[0], RunID: runID}
			if v, perr := strconv.ParseFloat(numMatch[1], 64); perr != nil {
				pc.Value = numMatch[1]
				pc.Reason = "unparseable_numeric_claim"
			} else {
				pc.Value = v
				if baseReason == "" {
					tol := math.Max(1e-6, math.Abs(rr.LogicalErrorRate)*0.02)
					if math.Abs(v-rr.LogicalErrorRate) <= tol {
						pc.Verified = true
					} else {
						pc.Reason = "value_mismatch"
					}
				} else {
					pc.Reason = baseReason
				}
			}
			parsedClaims = append(parsedClaims, pc)
		}
		if len(codeMatch) >= 4 {
			rn, _ := strconv.Atoi(codeMatch[1])
			rk, _ := strconv.Atoi(codeMatch[2])
			rd, _ := strconv.Atoi(codeMatch[3])
			pc := parsedClaim{
				Line: idx + 1, Kind: "code_params", Field: "[[n,k,d]]",
				Value: map[string]int{"n": rn, "k": rk, "d": rd}, Raw: codeMatch[0], RunID: runID,
			}
			if baseReason != "" {
				pc.Reason = baseReason
			} else if (rr.N > 0 && rn != rr.N) || (rr.K > 0 && rk != rr.K) || (recordedD > 0 && rd != recordedD) {
				pc.Reason = "code_param_mismatch"
			} else {
				pc.Verified = true
			}
			parsedClaims = append(parsedClaims, pc)
		}
		if len(distMatch) >= 2 {
			rd, _ := strconv.Atoi(distMatch[1])
			pc := parsedClaim{Line: idx + 1, Kind: "distance", Field: "d", Value: rd, Raw: distMatch[0], RunID: runID}
			if baseReason != "" {
				pc.Reason = baseReason
			} else if recordedD <= 0 {
				pc.Reason = "no_recorded_distance"
			} else if rd != recordedD {
				pc.Reason = "distance_mismatch"
			} else {
				pc.Verified = true
			}
			parsedClaims = append(parsedClaims, pc)
		}
		if len(threshMatch) >= 2 {
			pc := parsedClaim{Line: idx + 1, Kind: "threshold", Field: "threshold", Raw: threshMatch[0], RunID: runID}
			if v, perr := strconv.ParseFloat(threshMatch[1], 64); perr != nil {
				pc.Value = threshMatch[1]
				pc.Reason = "unparseable_threshold_claim"
			} else {
				pc.Value = v
				if baseReason != "" {
					pc.Reason = baseReason
				} else if rr.Threshold <= 0 {
					pc.Reason = "no_recorded_threshold"
				} else {
					tol := math.Max(1e-6, math.Abs(rr.Threshold)*0.02)
					if math.Abs(v-rr.Threshold) <= tol {
						pc.Verified = true
					} else {
						pc.Reason = "threshold_mismatch"
					}
				}
			}
			parsedClaims = append(parsedClaims, pc)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                    len(violations) == 0,
		"claims_checked":        checked,
		"violation_count":       len(violations),
		"violations":            violations,
		"warnings":              warnings,
		"ignored_numeric_lines": ignoredNumeric,
		"parsed_claims":         parsedClaims,
		"suggestions":           suggestions,
	})
}

// qecRunCards projects authoritative qec_runs rows into benchmark cards with
// code hash, noise, decoder, CI, measurement/outcome and claimability.
func qecRunCards(runs []ledger.QecRunRecord) []map[string]any {
	cards := make([]map[string]any, 0, len(runs))
	for _, r := range runs {
		claimable, evidenceClass, limitations, policyVersion := ledger.ProjectQecRunClaimability(r)
		kind := strings.TrimSpace(r.Kind)
		if kind == "" {
			kind = "qec_run"
		}
		card := map[string]any{
			"run_id": r.RunID, "session_id": r.SessionID, "kind": kind,
			"code_name": r.CodeName, "code_family": r.CodeFamily,
			"code_canonical_hash": r.CodeCanonicalHash,
			"n":                   r.N, "k": r.K, "d": r.DProved, "d_proved": r.DProved, "d_kind": r.DKind, "d_circ": r.DCirc,
			"noise_model": r.NoiseModel, "noise_params": r.NoiseParamsJSON,
			"p_physical": r.PPhysical, "decoder": r.Decoder, "rounds": r.Rounds,
			"shots": r.Shots, "errors": r.Errors,
			"ci_level": r.CILevel, "execution_status": r.ExecutionStatus,
			"measurement_status": r.MeasurementStatus, "scientific_outcome": r.ScientificOutcome,
			"provenance_tier": r.ProvenanceTier, "claimable": claimable,
			"claim_policy_version": policyVersion,
			"evidence_class":       evidenceClass, "limitations": limitations,
			"job_id": r.JobID, "created_at": r.CreatedAt,
		}
		if r.ProvenanceTier == "external_unverified" {
			card["quarantine"] = "external_unverified"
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

// writeQecBenchmarkCard returns one portable, signed benchmark card for an
// authoritative QEC run. Ed25519 signing uses the configured reviewer signer;
// without a signer the card is explicitly unsigned (never falsely signed).
// The card binds claim policy, distance semantics, CI/LER and any proof fields
// recorded on the run's settled job result.
func (s *Server) writeQecBenchmarkCard(w http.ResponseWriter, rec ledger.QecRunRecord) {
	cards := qecRunCards([]ledger.QecRunRecord{rec})
	if len(cards) == 0 {
		WriteAPIError(w, "internal", "benchmark card projection failed", nil)
		return
	}
	card := cards[0]
	card["schema"] = "kubona.qec.benchmark_card/v1"
	card["generated_at"] = time.Now().UTC().Format(time.RFC3339)
	card["ledger_receipt"] = nil
	if rec.JobID != "" && s.jobRunner != nil {
		if job, err := s.jobRunner.GetJob(rec.JobID); err == nil && job != nil && len(job.ResultJSON) > 0 {
			var res map[string]any
			if json.Unmarshal(job.ResultJSON, &res) == nil {
				for _, k := range []string{"proof_status", "proof_verified", "proof_sha256", "proof_obligation_sha256"} {
					if v, ok := res[k]; ok {
						card[k] = v
					}
				}
				if proofObj, ok := res["drat_proof_obligation"].(map[string]any); ok {
					for _, k := range []string{"proof_status", "proof_verified", "proof_sha256", "cnf_problem_sha256", "cnf_z_problem_sha256"} {
						if v, ok := proofObj[k]; ok {
							card["drat_"+k] = v
						}
					}
					if h, _ := proofObj["cnf_problem_sha256"].(string); h != "" {
						card["proof_obligation_sha256"] = h
					}
				}
				if rcpt, ok := res["result_receipt"].(map[string]any); ok && rcpt != nil {
					card["result_receipt"] = rcpt
					if h, _ := rcpt["ledger_entry_hash"].(string); h != "" {
						card["ledger_receipt"] = h
					}
					if h, _ := rcpt["result_sha256"].(string); h != "" {
						card["result_sha256"] = h
					}
				}
			}
		}
	}
	raw, err := json.Marshal(card)
	if err != nil {
		WriteAPIError(w, "internal", "benchmark card encoding failed: "+err.Error(), nil)
		return
	}
	sum := kcrypto.HashSHA256(raw)
	cardSHA := hex.EncodeToString(sum[:])
	card["card_sha256"] = cardSHA
	signed := false
	pub, priv, configured, signerErr := s.currentReviewerSigner()
	if signerErr == nil && len(priv) == kcrypto.Ed25519PrivateKeySize && len(pub) > 0 && (configured || ephemeralAllowed()) {
		domain := "kubona:qec-benchmark-card:v1"
		msg := []byte(domain + ":" + cardSHA)
		sig := kcrypto.Ed25519Sign(priv, msg)
		card["signed"] = true
		card["signature_algorithm"] = "Ed25519"
		card["signature_domain"] = domain
		card["signer_pubkey_hex"] = hex.EncodeToString(pub)
		card["signature_hex"] = hex.EncodeToString(sig)
		signed = true
	}
	if !signed {
		card["signed"] = false
		card["signature_note"] = "unsigned: reviewer signing key unavailable or not configured"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "card": card})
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
