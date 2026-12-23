package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/evals"
	"github.com/mainza-ai/kubona/core/pkg/llm"
)

// Operator-gated bounded decision-eval bootstrap. The CLI remains the batch
// path; this route gives the Console an explicit confirm-gated way to run the
// same pinned scored fixtures, with persistent resumable checkpoints,
// per-fixture progress, and spend accounted through the existing
// llm_spend_estimated ledger events (no untracked spend path).

const (
	evalBootstrapMinTokens   = 1
	evalBootstrapMaxTokens   = 32768
	evalBootstrapMinTimeout  = 1
	evalBootstrapMaxTimeout  = 900
	evalBootstrapMaxBudget   = 1000.0
	evalBootstrapStatusRun   = "running"
	evalBootstrapStatusDone  = "completed"
	evalBootstrapStatusFail  = "failed"
	evalBootstrapStatusStop  = "cancelled"
	evalBootstrapStatusCance = "cancelling"
)

type evalBootstrapRequest struct {
	Role             string  `json:"role"`
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	MaxTokens        int     `json:"max_tokens"`
	TimeoutSec       int     `json:"timeout_s"`
	BudgetUSD        float64 `json:"budget_usd"`
	ReasoningEffort  string  `json:"reasoning_effort"`
	StructuredOutput bool    `json:"structured_output"`
	Confirm          bool    `json:"confirm"`
	Restart          bool    `json:"restart"`
}

type evalBootstrapRun struct {
	mu              sync.Mutex
	ID              string
	Role            string
	Provider        string
	Model           string
	Status          string
	Total           int
	Completed       int
	CurrentFixture  string
	CompletedIDs    []string
	Calls           int
	SpentUSD        float64
	MaxTokens       int
	TimeoutSec      int
	BudgetUSD       float64
	ReasoningEffort string
	Structured      bool
	StartedAt       string
	FinishedAt      string
	Error           string
	Report          *evals.Report
	Checkpoint      string
	cancel          context.CancelFunc
	done            chan struct{}
}

func (r *evalBootstrapRun) snapshot() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]any{
		"run_id":             r.ID,
		"role":               r.Role,
		"provider":           r.Provider,
		"model":              r.Model,
		"status":             r.Status,
		"total":              r.Total,
		"completed":          r.Completed,
		"completed_fixtures": append([]string(nil), r.CompletedIDs...),
		"current_fixture":    r.CurrentFixture,
		"calls":              r.Calls,
		"spent_usd":          r.SpentUSD,
		"max_tokens":         r.MaxTokens,
		"timeout_s":          r.TimeoutSec,
		"budget_usd":         r.BudgetUSD,
		"reasoning_effort":   r.ReasoningEffort,
		"structured_output":  r.Structured,
		"started_at":         r.StartedAt,
		"finished_at":        r.FinishedAt,
		"error":              r.Error,
		"resumable":          r.Status != evalBootstrapStatusDone && r.Checkpoint != "",
	}
	if r.Report != nil {
		out["report"] = r.Report
	}
	return out
}

func (s *Server) evalBootstrapSnapshotPath() string {
	dir := s.evalStoreDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "bootstrap-latest.json")
}

func (s *Server) persistEvalBootstrapSnapshot(snap map[string]any) {
	path := s.evalBootstrapSnapshotPath()
	if path == "" || snap == nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func (s *Server) loadPersistedEvalBootstrapSnapshot(wantRunID string) map[string]any {
	path := s.evalBootstrapSnapshotPath()
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var snap map[string]any
	if err := json.Unmarshal(raw, &snap); err != nil || snap == nil {
		return nil
	}
	if wantRunID != "" {
		if id, _ := snap["run_id"].(string); id != wantRunID {
			return nil
		}
	}
	// If the daemon restarted mid-run, the prior in-memory goroutine is gone;
	// report it honestly as interrupted with resumability derived from the
	// actual checkpoint file on disk.
	status, _ := snap["status"].(string)
	if status == evalBootstrapStatusRun || status == evalBootstrapStatusCance {
		snap["status"] = "interrupted"
		snap["current_fixture"] = ""
		role, _ := snap["role"].(string)
		provider, _ := snap["provider"].(string)
		model, _ := snap["model"].(string)
		cp := evals.LiveCheckpointPath(s.evalStoreDir(), role, provider, model)
		_, statErr := os.Stat(cp)
		snap["resumable"] = statErr == nil
	}
	return snap
}

func (s *Server) evalStoreDir() string {
	if strings.TrimSpace(s.evalStore.Dir) != "" {
		return s.evalStore.Dir
	}
	return evals.DefaultDir()
}

// pruneEvalRunsLocked keeps recent metadata bounded without touching active
// runs. Caller holds evalRunsMu.
func (s *Server) pruneEvalRunsLocked(keepID string) {
	for id, old := range s.evalRuns {
		if len(s.evalRuns) <= 24 {
			break
		}
		old.mu.Lock()
		terminal := old.Status != evalBootstrapStatusRun && old.Status != evalBootstrapStatusCance
		old.mu.Unlock()
		if terminal && id != keepID {
			delete(s.evalRuns, id)
		}
	}
}

func (s *Server) activeEvalRunLocked() *evalBootstrapRun {
	for _, r := range s.evalRuns {
		r.mu.Lock()
		active := r.Status == evalBootstrapStatusRun || r.Status == evalBootstrapStatusCance
		r.mu.Unlock()
		if active {
			return r
		}
	}
	return nil
}

func (s *Server) handleEvalBootstrap(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		runID := strings.TrimSpace(r.URL.Query().Get("run_id"))
		s.evalRunsMu.Lock()
		var run *evalBootstrapRun
		if runID != "" {
			run = s.evalRuns[runID]
		} else if s.evalRuns != nil {
			run = s.evalRuns[strings.TrimSpace(s.evalActiveRunID)]
			if run == nil {
				// deterministic latest by StartedAt string fallback
				var latest string
				for _, candidate := range s.evalRuns {
					candidate.mu.Lock()
					started := candidate.StartedAt
					candidate.mu.Unlock()
					if run == nil || started > latest {
						run, latest = candidate, started
					}
				}
			}
		}
		s.evalRunsMu.Unlock()
		if run == nil {
			if persisted := s.loadPersistedEvalBootstrapSnapshot(runID); persisted != nil {
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "active": false, "run": persisted})
				return
			}
			if runID != "" {
				WriteAPIError(w, "not_found", "unknown eval bootstrap run_id", nil)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "active": false, "run": nil})
			return
		}
		snap := run.snapshot()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "active": snap["status"] == evalBootstrapStatusRun || snap["status"] == evalBootstrapStatusCance, "run": snap})
		return
	case http.MethodDelete:
		runID := strings.TrimSpace(r.URL.Query().Get("run_id"))
		s.evalRunsMu.Lock()
		run := s.evalRuns[runID]
		if run == nil && runID == "" {
			run = s.activeEvalRunLocked()
		}
		s.evalRunsMu.Unlock()
		if run == nil {
			WriteAPIError(w, "not_found", "no active eval bootstrap run to cancel", nil)
			return
		}
		run.mu.Lock()
		if run.Status != evalBootstrapStatusRun {
			snap := run.snapshotLocked()
			run.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cancelled": false, "run": snap})
			return
		}
		run.Status = evalBootstrapStatusCance
		cancel := run.cancel
		run.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "cancelled": true, "run": run.snapshot()})
		return
	case http.MethodPost:
		// handled below
	default:
		WriteAPIError(w, "method_not_allowed", "eval bootstrap supports GET, POST and DELETE", nil)
		return
	}

	if s.refuseIfDiskBlocked(w) {
		return
	}
	if s.llmSettings == nil || s.llmClient == nil {
		WriteAPIError(w, "server_misconfigured", "LLM settings/client unavailable: bounded eval bootstrap cannot run", nil)
		return
	}
	if s.ledger == nil {
		WriteAPIError(w, "server_misconfigured", "ledger unavailable: spend cannot be accounted; refusing eval bootstrap", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var req evalBootstrapRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid eval bootstrap JSON: "+err.Error(), nil)
		return
	}
	if !req.Confirm {
		WriteAPIError(w, "bad_request", "explicit confirmation required: pass {\"confirm\":true} to start a bounded eval run", nil)
		return
	}
	req.Role = strings.TrimSpace(req.Role)
	if req.Role == "" {
		req.Role = "copilot"
	}
	req.Provider = strings.TrimSpace(req.Provider)
	req.Model = strings.TrimSpace(req.Model)
	if req.Provider == "" || req.Model == "" {
		WriteAPIError(w, "bad_request", "provider and model are required (no implicit active model)", nil)
		return
	}
	if req.MaxTokens == 0 {
		req.MaxTokens = 512
	}
	if req.MaxTokens < evalBootstrapMinTokens || req.MaxTokens > evalBootstrapMaxTokens {
		WriteAPIError(w, "bad_request", fmt.Sprintf("max_tokens must be in [%d,%d]", evalBootstrapMinTokens, evalBootstrapMaxTokens), nil)
		return
	}
	if req.TimeoutSec == 0 {
		req.TimeoutSec = 120
	}
	if req.TimeoutSec < evalBootstrapMinTimeout || req.TimeoutSec > evalBootstrapMaxTimeout {
		WriteAPIError(w, "bad_request", fmt.Sprintf("timeout_s must be in [%d,%d]", evalBootstrapMinTimeout, evalBootstrapMaxTimeout), nil)
		return
	}
	if math.IsNaN(req.BudgetUSD) || math.IsInf(req.BudgetUSD, 0) || req.BudgetUSD < 0 || req.BudgetUSD > evalBootstrapMaxBudget {
		WriteAPIError(w, "bad_request", fmt.Sprintf("budget_usd must be in [0,%g]", evalBootstrapMaxBudget), nil)
		return
	}
	req.ReasoningEffort = strings.ToLower(strings.TrimSpace(req.ReasoningEffort))
	switch req.ReasoningEffort {
	case "", "none", "low", "medium", "high":
	default:
		WriteAPIError(w, "bad_request", "reasoning_effort must be one of none|low|medium|high", nil)
		return
	}
	set, err := evals.Load(req.Role)
	if err != nil {
		WriteAPIError(w, "bad_request", "eval fixtures unavailable: "+err.Error(), nil)
		return
	}
	snap := s.llmSettings.GetSnapshot()
	pc, ok := snap.Providers[llm.ProviderType(req.Provider)]
	if !ok {
		WriteAPIError(w, "bad_request", "unknown LLM provider "+req.Provider, nil)
		return
	}
	if !pc.Enabled {
		WriteAPIError(w, "bad_request", "LLM provider "+req.Provider+" is disabled; enable it before running an eval", nil)
		return
	}
	if snap.AirGapped && !pc.IsLocal {
		WriteAPIError(w, "forbidden", "Sovereign Air-Gap active: cloud provider "+req.Provider+" refused for eval bootstrap", nil)
		return
	}
	if !pc.IsLocal && req.BudgetUSD <= 0 {
		WriteAPIError(w, "bad_request", "cloud eval bootstrap requires a positive per-run budget_usd", nil)
		return
	}
	if err := s.checkLLMBudget(); err != nil {
		WriteAPIError(w, "budget_exceeded", err.Error(), nil)
		return
	}
	// One active bounded eval per daemon: prevents overlapping runs from
	// multiplying spend/checkpoint races. Active check, rate limiter,
	// checkpoint validation and registration all happen under evalRunsMu so
	// two simultaneous starts cannot both pass the check or mutate one
	// checkpoint concurrently.
	storeDir := s.evalStoreDir()
	if storeDir == "" {
		WriteAPIError(w, "server_misconfigured", "eval store directory is unavailable", nil)
		return
	}
	checkpoint := evals.LiveCheckpointPath(storeDir, req.Role, req.Provider, req.Model)
	runID := fmt.Sprintf("evalboot_%d", time.Now().UnixNano())
	ctx, cancel := context.WithCancel(context.Background())
	run := &evalBootstrapRun{
		ID: runID, Role: req.Role, Provider: req.Provider, Model: req.Model,
		Status: evalBootstrapStatusRun, Total: set.ScoredCount(),
		MaxTokens: req.MaxTokens, TimeoutSec: req.TimeoutSec, BudgetUSD: req.BudgetUSD,
		ReasoningEffort: req.ReasoningEffort, Structured: req.StructuredOutput,
		StartedAt: time.Now().UTC().Format(time.RFC3339), Checkpoint: checkpoint,
		cancel: cancel, done: make(chan struct{}),
	}
	s.evalRunsMu.Lock()
	if active := s.activeEvalRunLocked(); active != nil {
		active.mu.Lock()
		id := active.ID
		active.mu.Unlock()
		s.evalRunsMu.Unlock()
		cancel()
		WriteAPIError(w, "request_in_progress", "an eval bootstrap run is already active ("+id+"); wait for it to finish or cancel it", nil)
		return
	}
	if req.Restart {
		if err := os.Remove(checkpoint); err != nil && !os.IsNotExist(err) {
			s.evalRunsMu.Unlock()
			cancel()
			WriteAPIError(w, "internal", "restart could not clear checkpoint: "+err.Error(), nil)
			return
		}
	} else if cp, exists, rerr := evals.ReadLiveCheckpoint(checkpoint); rerr != nil {
		s.evalRunsMu.Unlock()
		cancel()
		WriteAPIError(w, "bad_request", rerr.Error(), nil)
		return
	} else if exists && (cp.Role != req.Role || cp.Provider != req.Provider || cp.Model != req.Model) {
		s.evalRunsMu.Unlock()
		cancel()
		WriteAPIError(w, "bad_request", "existing eval checkpoint identity does not match role/provider/model", nil)
		return
	}
	if s.evalBootstrapLimiter != nil && !s.evalBootstrapLimiter.allow(clientKey(r)) {
		s.evalRunsMu.Unlock()
		cancel()
		WriteAPIError(w, "rate_limited", "eval bootstrap start rate limit exceeded: wait before starting another bounded run", nil)
		return
	}
	if s.evalRuns == nil {
		s.evalRuns = map[string]*evalBootstrapRun{}
	}
	s.evalRuns[run.ID] = run
	s.evalActiveRunID = run.ID
	s.pruneEvalRunsLocked(run.ID)
	s.evalRunsMu.Unlock()
	s.persistEvalBootstrapSnapshot(run.snapshot())
	go func() {
		defer close(run.done)
		defer cancel()
		s.runEvalBootstrap(ctx, run, &req, set, evals.Store{Dir: storeDir}, checkpoint)
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "run": run.snapshot()})
}

func (r *evalBootstrapRun) snapshotLocked() map[string]any {
	// Caller holds r.mu; duplicate snapshot without re-locking.
	out := map[string]any{
		"run_id": r.ID, "role": r.Role, "provider": r.Provider, "model": r.Model,
		"status": r.Status, "total": r.Total, "completed": r.Completed,
		"completed_fixtures": append([]string(nil), r.CompletedIDs...),
		"current_fixture":    r.CurrentFixture, "calls": r.Calls, "spent_usd": r.SpentUSD,
		"max_tokens": r.MaxTokens, "timeout_s": r.TimeoutSec, "budget_usd": r.BudgetUSD,
		"reasoning_effort": r.ReasoningEffort, "structured_output": r.Structured,
		"started_at": r.StartedAt, "finished_at": r.FinishedAt, "error": r.Error,
		"resumable": r.Status != evalBootstrapStatusDone && r.Checkpoint != "",
	}
	if r.Report != nil {
		out["report"] = r.Report
	}
	return out
}

func (s *Server) runEvalBootstrap(ctx context.Context, run *evalBootstrapRun, req *evalBootstrapRequest, set *evals.Set, store evals.Store, checkpoint string) {
	fail := func(msg string) {
		run.mu.Lock()
		run.Status = evalBootstrapStatusFail
		run.Error = msg
		run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		snap := run.snapshotLocked()
		run.mu.Unlock()
		s.persistEvalBootstrapSnapshot(snap)
	}
	finishCancel := func() {
		run.mu.Lock()
		run.Status = evalBootstrapStatusStop
		run.Error = "cancelled by operator"
		run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		snap := run.snapshotLocked()
		run.mu.Unlock()
		s.persistEvalBootstrapSnapshot(snap)
	}
	if s.ledger == nil {
		fail("ledger unavailable: spend cannot be accounted")
		return
	}
	var runSpentUSD float64
	var runUnmetered int
	out := evals.PredictionFile{
		Role: run.Role, Provider: run.Provider, Model: run.Model,
		FixturesSHA256: set.SHA256,
		Predictions:    make([]evals.Prediction, 0, set.ScoredCount()),
	}
	done := map[string]bool{}
	prior, exists, err := evals.ReadLiveCheckpoint(checkpoint)
	if err != nil {
		fail(err.Error())
		return
	}
	if exists {
		if prior.Role != run.Role || prior.Provider != run.Provider || prior.Model != run.Model || prior.FixturesSHA256 != set.SHA256 {
			fail("resume checkpoint identity does not match role/provider/model/fixtures")
			return
		}
		for _, p := range prior.Predictions {
			if done[p.ID] {
				fail(fmt.Sprintf("resume checkpoint has duplicate prediction for fixture %q", p.ID))
				return
			}
			done[p.ID] = true
			out.Predictions = append(out.Predictions, p)
			run.mu.Lock()
			run.CompletedIDs = append(run.CompletedIDs, p.ID)
			run.mu.Unlock()
		}
	}
	run.mu.Lock()
	run.Completed = len(out.Predictions)
	run.mu.Unlock()

	effort := req.ReasoningEffort
	if effort == "none" {
		effort = ""
	}
	for _, fixture := range set.Fixtures {
		if fixture.Trust == evals.TrustUnscored || done[fixture.ID] {
			continue
		}
		if ctx.Err() != nil {
			_ = evals.WriteLiveCheckpoint(checkpoint, out)
			finishCancel()
			return
		}
		if err := s.checkLLMBudget(); err != nil {
			_ = evals.WriteLiveCheckpoint(checkpoint, out)
			fail(err.Error())
			return
		}
		if req.BudgetUSD > 0 && runSpentUSD >= req.BudgetUSD {
			_ = evals.WriteLiveCheckpoint(checkpoint, out)
			fail(fmt.Sprintf("eval budget $%.6f exhausted (spent $%.6f); completed fixtures are checkpointed for resume", req.BudgetUSD, runSpentUSD))
			return
		}
		run.mu.Lock()
		run.CurrentFixture = fixture.ID
		run.SpentUSD = runSpentUSD
		run.mu.Unlock()
		var responseFormat map[string]any
		if req.StructuredOutput {
			responseFormat = evals.StructuredResponseFormat()
		}
		var callSpendMu sync.Mutex
		var callSpent float64
		var callUnmetered int
		callCtx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutSec)*time.Second)
		callCtx = llm.WithSpendObserver(callCtx, func(rec llm.SpendRecord) {
			payload := llm.BuildSpendEventPayload(s.llmSettings, rec)
			callSpendMu.Lock()
			defer callSpendMu.Unlock()
			if u, _ := payload["unmetered"].(bool); u {
				callUnmetered++
				return
			}
			switch v := payload["estimated_usd"].(type) {
			case float64:
				if !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 {
					callSpent += v
				}
			case nil:
				callUnmetered++
			}
		})
		text, _, _, cerr := s.llmClient.CompleteWithTargetOptions(callCtx, llm.ProviderType(req.Provider), req.Model, []llm.ChatMessage{
			{Role: "system", Content: "You are a deterministic scientific claim classifier. Return only the requested JSON object."},
			{Role: "user", Content: fixture.Prompt + "\n\nReturn ONLY a JSON object with keys supported, refuted, unverified. Values are probabilities that sum to 1. No prose, no code fence."},
		}, llm.TargetCompletionOptions{MaxTokens: req.MaxTokens, ReasoningEffort: effort, ResponseFormat: responseFormat})
		cancel()
		callSpendMu.Lock()
		runSpentUSD += callSpent
		runUnmetered += callUnmetered
		callSpendMu.Unlock()
		if ctx.Err() != nil {
			_ = evals.WriteLiveCheckpoint(checkpoint, out)
			finishCancel()
			return
		}
		if cerr != nil {
			_ = evals.WriteLiveCheckpoint(checkpoint, out)
			fail(fmt.Sprintf("fixture %s: %v", fixture.ID, cerr))
			return
		}
		probs, perr := evals.ParseProbabilityObject(text)
		if perr != nil {
			_ = evals.WriteLiveCheckpoint(checkpoint, out)
			fail(fmt.Sprintf("fixture %s: %v", fixture.ID, perr))
			return
		}
		out.Predictions = append(out.Predictions, evals.Prediction{ID: fixture.ID, Probabilities: probs})
		done[fixture.ID] = true
		if werr := evals.WriteLiveCheckpoint(checkpoint, out); werr != nil {
			fail(fmt.Sprintf("fixture %s checkpoint failed: %v", fixture.ID, werr))
			return
		}
		if runUnmetered > 0 {
			fail("unmetered cloud spend detected during eval bootstrap; refusing further fixtures")
			return
		}
		run.mu.Lock()
		run.Completed = len(out.Predictions)
		run.CompletedIDs = append(run.CompletedIDs, fixture.ID)
		run.Calls++
		run.SpentUSD = runSpentUSD
		run.CurrentFixture = ""
		progressSnap := run.snapshotLocked()
		run.mu.Unlock()
		s.persistEvalBootstrapSnapshot(progressSnap)
		if req.BudgetUSD > 0 && runSpentUSD > req.BudgetUSD {
			_ = evals.WriteLiveCheckpoint(checkpoint, out)
			fail(fmt.Sprintf("eval spend $%.6f exceeded budget_usd $%.6f; completed fixtures are checkpointed", runSpentUSD, req.BudgetUSD))
			return
		}
	}
	report, err := evals.Evaluate(set, out, time.Now())
	if err != nil {
		_ = evals.WriteLiveCheckpoint(checkpoint, out)
		fail(err.Error())
		return
	}
	if err := store.Write(report); err != nil {
		_ = evals.WriteLiveCheckpoint(checkpoint, out)
		fail("write eval report: " + err.Error())
		return
	}
	_ = os.Remove(checkpoint)
	run.mu.Lock()
	run.Status = evalBootstrapStatusDone
	run.Completed = len(out.Predictions)
	run.CurrentFixture = ""
	run.Report = &report
	run.SpentUSD = runSpentUSD
	run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	doneSnap := run.snapshotLocked()
	run.mu.Unlock()
	s.persistEvalBootstrapSnapshot(doneSnap)
}
