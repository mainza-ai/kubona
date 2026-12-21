package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/evals"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
)

func TestEvalLLMRecordsCompletePredictionsAndRefusesIncomplete(t *testing.T) {
	set, err := evals.Load("copilot")
	if err != nil {
		t.Fatal(err)
	}
	input := evals.PredictionFile{
		Role: "copilot", Provider: "local", Model: "test-model", FixturesSHA256: set.SHA256,
	}
	for _, fixture := range set.Fixtures {
		if fixture.Trust == evals.TrustUnscored {
			continue
		}
		probs := map[string]float64{}
		for _, label := range set.Labels {
			probs[label] = 0
		}
		probs[fixture.Label] = 1
		input.Predictions = append(input.Predictions, evals.Prediction{ID: fixture.ID, Probabilities: probs})
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "predictions.json")
	body, _ := json.Marshal(input)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runEvalLLM([]string{"--role", "copilot", "--predictions", path, "--dir", filepath.Join(dir, "reports")}); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	status := (evals.Store{Dir: filepath.Join(dir, "reports")}).Status(set, "copilot", "local", "test-model")
	if status.Status != evals.StatusEvaluated || status.Evaluated != 10 || status.Brier == nil || *status.Brier >= 1e-9 {
		t.Fatalf("status = %+v", status)
	}

	incomplete := input
	incomplete.Model = "incomplete"
	incomplete.Predictions = incomplete.Predictions[:1]
	body, _ = json.Marshal(incomplete)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runEvalLLM([]string{"--role", "copilot", "--predictions", path, "--dir", filepath.Join(dir, "reports")}); code == 0 {
		t.Fatal("incomplete predictions must refuse")
	}
}

func TestEvalLLMLiveRequiresExplicitTarget(t *testing.T) {
	if code := runEvalLLM([]string{"--role", "copilot", "--live"}); code != 2 {
		t.Fatalf("live without provider/model must be a usage error, got %d", code)
	}
}

func TestParseProbabilityObjectRefusesIncompleteJSON(t *testing.T) {
	got, err := parseProbabilityObject("```json\n{\"supported\":0.7,\"refuted\":0.2,\"unverified\":0.1}\n```")
	if err != nil || got["supported"] != 0.7 || got["unverified"] != 0.1 {
		t.Fatalf("parse = %+v err=%v", got, err)
	}
	if _, err := parseProbabilityObject(`{"supported":1}`); err == nil {
		t.Fatal("missing labels must refuse")
	}
	if _, err := parseProbabilityObject("no json here"); err == nil {
		t.Fatal("non-JSON must refuse")
	}
}

func TestEvalLLMLiveBoundedLocalCallGeneratesRealReport(t *testing.T) {
	// Real HTTP local-model path: an OpenAI-compatible local stub answers
	// every scored fixture. The eval must call only the scored fixtures
	// (bounded), compute Brier/ECE from the returned vectors, and store a
	// report that /api/llm/route can then read (no fabricated scores).
	baseDir := t.TempDir()
	dbPath := filepath.Join(baseDir, "kubona.db")
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		// Return the same valid probability vector for every fixture. This is
		// a model response (real HTTP), not a shortcut around the evaluator.
		_ = body
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"supported\":0.7,\"refuted\":0.2,\"unverified\":0.1}"}}],"usage":{"prompt_tokens":10,"completion_tokens":8,"total_tokens":18}}`))
	}))
	defer srv.Close()

	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := llm.LoadSettings(db)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	snap := settings.GetSnapshot()
	snap.AirGapped = false
	snap.ActiveProvider = llm.ProviderLMStudio
	lm := snap.Providers[llm.ProviderLMStudio]
	lm.Enabled = true
	lm.BaseURL = srv.URL + "/v1"
	lm.DefaultModel = "local-eval-model"
	lm.IsLocal = true
	snap.Providers[llm.ProviderLMStudio] = lm
	if err := settings.Update(&snap, db); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reportsDir := filepath.Join(baseDir, "evals")
	t.Setenv("KUBONA_ENV", "")
	t.Setenv("KUBONA_LLM_CLOUD", "")
	code := runEvalLLM([]string{
		"--role", "copilot", "--live",
		"--provider", string(llm.ProviderLMStudio), "--model", "local-eval-model",
		"--db", dbPath, "--dir", reportsDir,
		"--max-tokens", "64",
	})
	if code != 0 {
		t.Fatalf("live local eval exit=%d", code)
	}
	set, err := evals.Load("copilot")
	if err != nil {
		t.Fatal(err)
	}
	if calls != set.ScoredCount() {
		t.Fatalf("live eval calls=%d, want scored fixture count %d (bounded)", calls, set.ScoredCount())
	}
	store := evals.Store{Dir: reportsDir}
	report, err := store.Read("copilot", string(llm.ProviderLMStudio), "local-eval-model")
	if err != nil {
		t.Fatalf("live eval did not store report: %v", err)
	}
	if report.Total != set.ScoredCount() || report.FixturesSHA256 != set.SHA256 {
		t.Fatalf("report identity mismatch: %+v", report)
	}
	// Constant vector (0.7,0.2,0.1) against 10 fixtures has a finite Brier
	// computed from real predictions; it must not be the zero-value default.
	if report.Brier <= 0 || report.Brier > 2 || report.ECE < 0 || report.ECE > 1 {
		t.Fatalf("unexpected scores: Brier=%v ECE=%v", report.Brier, report.ECE)
	}
	status := store.Status(set, "copilot", string(llm.ProviderLMStudio), "local-eval-model")
	if status.Status != evals.StatusEvaluated || status.Evaluated != set.ScoredCount() {
		t.Fatalf("stored eval not evaluated: %+v", status)
	}
}

func TestEvalLLMLiveMeteredSpendRecordedInLedger(t *testing.T) {
	const model = "nvidia/nemotron-3.5-super-vl-120b-a12b"
	baseDir := t.TempDir()
	dbPath := filepath.Join(baseDir, "kubona.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","model":"` + model + `","choices":[{"index":0,"message":{"role":"assistant","content":"{\"supported\":0.7,\"refuted\":0.2,\"unverified\":0.1}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150}}`))
	}))
	defer srv.Close()
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := llm.LoadSettings(db)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	snap := settings.GetSnapshot()
	snap.AirGapped = false
	snap.ActiveProvider = llm.ProviderNVIDIA
	nv := snap.Providers[llm.ProviderNVIDIA]
	nv.Enabled = true
	nv.BaseURL = srv.URL + "/v1"
	nv.DefaultModel = model
	nv.IsLocal = false
	nv.APIKey = "test-key"
	snap.Providers[llm.ProviderNVIDIA] = nv
	if err := settings.Update(&snap, db); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reportsDir := filepath.Join(baseDir, "evals")
	cardPath, err := filepath.Abs(filepath.Join("..", "..", "..", "contracts", "rate-cards.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_ENV", "production")
	t.Setenv("KUBONA_RATE_CARD_PATH", cardPath)
	t.Setenv("KUBONA_LLM_CLOUD", "1")
	code := runEvalLLM([]string{
		"--role", "copilot", "--live",
		"--provider", "nvidia", "--model", model,
		"--db", dbPath, "--dir", reportsDir,
		"--max-tokens", "16384", "--timeout", "5",
	})
	if code != 0 {
		t.Fatalf("metered live eval exit=%d", code)
	}
	set, err := evals.Load("copilot")
	if err != nil {
		t.Fatal(err)
	}
	if calls != set.ScoredCount() {
		t.Fatalf("calls=%d, want %d", calls, set.ScoredCount())
	}
	ro, err := ledger.OpenLedgerReadOnly(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	rows, err := ro.DB().Query(`SELECT payload FROM ledger_events WHERE event_type = 'llm_spend_estimated' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	events := 0
	total := 0.0
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var payload struct {
			Provider     string   `json:"provider"`
			EstimatedUSD *float64 `json:"estimated_usd"`
		}
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Provider != "nvidia" || payload.EstimatedUSD == nil || *payload.EstimatedUSD <= 0 {
			t.Fatalf("bad spend payload: %s", raw)
		}
		events++
		total += *payload.EstimatedUSD
	}
	if events != set.ScoredCount() || total <= 0 {
		t.Fatalf("spend events=%d total=%v, want %d positive", events, total, set.ScoredCount())
	}
	faults, err := ro.VerifyChain("")
	if err != nil || len(faults) != 0 {
		t.Fatalf("ledger chain verify after CLI spend: faults=%v err=%v", faults, err)
	}
}

func TestEvalLLMLiveTimeoutCheckpointAndResume(t *testing.T) {
	baseDir := t.TempDir()
	dbPath := filepath.Join(baseDir, "kubona.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	var calls atomic.Int32
	var slow atomic.Bool
	slow.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 2 && slow.Load() {
			select {
			case <-time.After(3 * time.Second):
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"{\"supported\":0.7,\"refuted\":0.2,\"unverified\":0.1}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":8,"total_tokens":18}}`))
	}))
	defer srv.Close()
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := llm.LoadSettings(db)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	snap := settings.GetSnapshot()
	snap.AirGapped = false
	snap.ActiveProvider = llm.ProviderLMStudio
	lm := snap.Providers[llm.ProviderLMStudio]
	lm.Enabled = true
	lm.BaseURL = srv.URL + "/v1"
	lm.DefaultModel = "local-eval-timeout-model"
	lm.IsLocal = true
	snap.Providers[llm.ProviderLMStudio] = lm
	if err := settings.Update(&snap, db); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reportsDir := filepath.Join(baseDir, "evals")
	t.Setenv("KUBONA_ENV", "")
	t.Setenv("KUBONA_LLM_CLOUD", "")
	baseArgs := []string{
		"--role", "copilot", "--live",
		"--provider", string(llm.ProviderLMStudio), "--model", "local-eval-timeout-model",
		"--db", dbPath, "--dir", reportsDir,
		"--max-tokens", "64", "--timeout", "1",
	}
	if code := runEvalLLM(baseArgs); code == 0 {
		t.Fatal("timed-out fixture must fail the run")
	}
	checkpoint := liveCheckpointPath(reportsDir, "copilot", string(llm.ProviderLMStudio), "local-eval-timeout-model")
	raw, err := os.ReadFile(checkpoint)
	if err != nil {
		t.Fatalf("checkpoint missing after timeout: %v", err)
	}
	var partial evals.PredictionFile
	if err := json.Unmarshal(raw, &partial); err != nil {
		t.Fatal(err)
	}
	if len(partial.Predictions) != 1 {
		t.Fatalf("checkpoint predictions=%d, want 1", len(partial.Predictions))
	}
	set, err := evals.Load("copilot")
	if err != nil {
		t.Fatal(err)
	}
	slow.Store(false)
	calls.Store(0)
	if code := runEvalLLM(append(baseArgs, "--resume")); code != 0 {
		t.Fatal("resume run must succeed")
	}
	if int(calls.Load()) != set.ScoredCount()-1 {
		t.Fatalf("resume calls=%d, want only missing %d fixtures", calls.Load(), set.ScoredCount()-1)
	}
	if _, err := os.Stat(checkpoint); !os.IsNotExist(err) {
		t.Fatalf("checkpoint should be removed after complete report, err=%v", err)
	}
}
