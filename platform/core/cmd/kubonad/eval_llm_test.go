package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/evals"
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
