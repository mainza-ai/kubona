package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/evals"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/rates"
)

// runEvalLLM scores recorded predictions by default. With --live it calls one
// explicitly named provider/model, parses a strict probability vector per
// fixture, and still refuses to write a report if any fixture is incomplete.
//
//	kubonad eval-llm --role copilot --predictions recorded.json [--dir DIR]
//	kubonad eval-llm --role copilot --live --provider openai --model gpt-4.1 [--db PATH]
func runEvalLLM(args []string) int {
	fs := flag.NewFlagSet("eval-llm", flag.ContinueOnError)
	role := fs.String("role", "copilot", "fixture role to evaluate")
	predictionsPath := fs.String("predictions", "", "recorded predictions JSON (required unless --live)")
	dir := fs.String("dir", "", "report directory (default: ~/.kubona/evals or KUBONA_EVALS_DIR)")
	live := fs.Bool("live", false, "call a model instead of reading a prediction file")
	provider := fs.String("provider", "", "live provider (required with --live)")
	model := fs.String("model", "", "live model id (required with --live)")
	dbPath := fs.String("db", "", "ledger path for live settings (default KUBONA_DB_PATH or ~/.kubona/kubona.db)")
	maxTokens := fs.Int("max-tokens", 512, "live completion token cap")
	timeoutSec := fs.Int("timeout", 300, "per-fixture live completion timeout in seconds")
	budgetUSD := fs.Float64("budget-usd", 0, "optional live eval spend cap in USD (0 = track-only, no cap)")
	resume := fs.Bool("resume", false, "resume a live eval from its checkpoint, skipping completed fixtures")
	onlyMissing := fs.Bool("only-missing", false, "alias for --resume: skip already-checkpointed fixtures")
	reasoningEffort := fs.String("reasoning-effort", "", "per-call reasoning effort profile (none|low|medium|high; provider-supported models only)")
	structuredOutput := fs.Bool("structured-output", false, "request provider-native structured JSON output (json_schema response_format) where supported")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *timeoutSec <= 0 {
		fmt.Fprintln(os.Stderr, "eval-llm: --timeout must be > 0 seconds")
		return 2
	}
	if *budgetUSD < 0 {
		fmt.Fprintln(os.Stderr, "eval-llm: --budget-usd must be >= 0")
		return 2
	}
	effort := strings.ToLower(strings.TrimSpace(*reasoningEffort))
	switch effort {
	case "", "none", "low", "medium", "high":
	default:
		fmt.Fprintln(os.Stderr, "eval-llm: --reasoning-effort must be one of none|low|medium|high")
		return 2
	}
	if *onlyMissing {
		*resume = true
	}
	set, err := evals.Load(*role)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	store := evals.Store{Dir: *dir}
	if store.Dir == "" {
		store.Dir = evals.DefaultDir()
	}
	var input evals.PredictionFile
	checkpoint := ""
	if *live {
		if strings.TrimSpace(*provider) == "" || strings.TrimSpace(*model) == "" {
			fmt.Fprintln(os.Stderr, "eval-llm --live requires --provider and --model (no implicit active model)")
			return 2
		}
		// Match the daemon's runtime pricing posture. Without this the CLI
		// keeps the embedded bootstrap card even when the operator supplied
		// KUBONA_RATE_CARD_PATH; production pricing then refuses and the
		// recorded spend ledger events carry no dollar estimate.
		if err := rates.ConfigureFromEnv(context.Background()); err != nil {
			fmt.Fprintf(os.Stderr, "error: rate card: %v\n", err)
			return 1
		}
		checkpoint = liveCheckpointPath(store.Dir, *role, *provider, *model)
		input, err = livePredictions(liveOptions{
			role: *role, provider: llm.ProviderType(*provider), model: *model,
			dbPath: *dbPath, maxTokens: *maxTokens, timeout: time.Duration(*timeoutSec) * time.Second,
			budgetUSD: *budgetUSD, resume: *resume, checkpoint: checkpoint, set: set,
			reasoningEffort: effort, structuredOutput: *structuredOutput,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: live eval: %v\n", err)
			if checkpoint != "" {
				fmt.Fprintf(os.Stderr, "completed fixtures are checkpointed at %s; rerun with --resume to continue\n", checkpoint)
			}
			return 1
		}
	} else {
		if *predictionsPath == "" {
			fmt.Fprintln(os.Stderr, "usage: kubonad eval-llm --role copilot --predictions recorded.json [--dir DIR]")
			return 2
		}
		input, err = evals.LoadPredictionFile(*predictionsPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: predictions: %v\n", err)
			return 1
		}
	}
	report, err := evals.Evaluate(set, input, time.Now())
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if err := store.Write(report); err != nil {
		fmt.Fprintf(os.Stderr, "error: writing report: %v\n", err)
		return 1
	}
	if checkpoint != "" {
		_ = os.Remove(checkpoint)
	}
	mode := "recorded"
	if *live {
		mode = "live"
	}
	fmt.Printf(
		"eval-llm (%s): %s %s/%s scored %d (+%d unscored), Brier %.4f, ECE %.4f, fixtures %s\n",
		mode, report.Role, report.Provider, report.Model, report.Total, report.Unscored,
		report.Brier, report.ECE, report.FixturesSHA256[:12],
	)
	return 0
}

func evalDBPath(explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	if env := strings.TrimSpace(os.Getenv("KUBONA_DB_PATH")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".kubona", "kubona.db")
}

var evalCheckpointUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func liveCheckpointPath(dir, role, provider, model string) string {
	key := role + "\x00" + provider + "\x00" + model
	sum := crypto.HashSHA256([]byte(key))
	safe := func(v string) string {
		v = evalCheckpointUnsafe.ReplaceAllString(strings.TrimSpace(v), "_")
		if len(v) > 48 {
			v = v[:48]
		}
		return v
	}
	return filepath.Join(dir, fmt.Sprintf(".live-checkpoint-%s-%s-%s-%s.json", safe(role), safe(provider), safe(model), hex.EncodeToString(sum[:4])))
}

type liveOptions struct {
	role             string
	provider         llm.ProviderType
	model            string
	dbPath           string
	maxTokens        int
	timeout          time.Duration
	budgetUSD        float64
	resume           bool
	checkpoint       string
	set              *evals.Set
	reasoningEffort  string
	structuredOutput bool
}

type liveSpendTracker struct {
	mu        sync.Mutex
	ledger    *ledger.Ledger
	settings  *llm.Settings
	sessionID string
	totalUSD  float64
	calls     int
	appendErr error
}

func (t *liveSpendTracker) observe(rec llm.SpendRecord) {
	payload := llm.BuildSpendEventPayload(t.settings, rec)
	if est, ok := payload["estimated_usd"].(float64); ok {
		t.totalUSD += est
	}
	t.calls++
	if t.ledger == nil {
		return
	}
	if _, err := t.ledger.AppendSignedEvent(t.sessionID, "llm_spend_estimated", payload, nil); err != nil && t.appendErr == nil {
		t.appendErr = err
	}
}

func writeLiveCheckpoint(path string, input evals.PredictionFile) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(input, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".eval-checkpoint-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(append(body, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func livePredictions(opts liveOptions) (evals.PredictionFile, error) {
	path := evalDBPath(opts.dbPath)
	if path == "" {
		return evals.PredictionFile{}, fmt.Errorf("ledger path is not configured")
	}
	db, err := sql.Open("sqlite3", "file:"+path+"?mode=ro")
	if err != nil {
		return evals.PredictionFile{}, err
	}
	settings, err := llm.LoadSettingsReadOnly(db)
	_ = db.Close()
	if err != nil {
		return evals.PredictionFile{}, fmt.Errorf("read LLM settings: %w", err)
	}
	client := llm.NewClient(settings)

	// CLI live eval must record metered spend in the same ledger event stream
	// the daemon's /api/cost/summary reads. The daemon owns the single-writer
	// lock, so the short-lived CLI uses the external audit writer scoped to a
	// unique per-invocation session chain (cannot fork daemon chains).
	auditWriter, auditErr := ledger.OpenExternalAuditWriter(path)
	tracker := &liveSpendTracker{
		ledger:    auditWriter,
		settings:  settings,
		sessionID: fmt.Sprintf("eval-llm:%d:%d", os.Getpid(), time.Now().UnixNano()),
	}
	if auditErr != nil {
		// Keep the run possible only when no metered spend will occur; a
		// metered call will fail closed below when the tracker cannot append.
		tracker.appendErr = fmt.Errorf("open ledger for spend accounting: %w", auditErr)
	}
	if auditWriter != nil {
		defer auditWriter.Close()
	}
	client.OnSpend = tracker.observe

	out := evals.PredictionFile{
		Role: opts.role, Provider: string(opts.provider), Model: opts.model,
		FixturesSHA256: opts.set.SHA256, Predictions: make([]evals.Prediction, 0, len(opts.set.Fixtures)),
	}
	done := map[string]bool{}
	if opts.resume && opts.checkpoint != "" {
		if raw, rerr := os.ReadFile(opts.checkpoint); rerr == nil {
			var prior evals.PredictionFile
			if jerr := json.Unmarshal(raw, &prior); jerr != nil {
				return out, fmt.Errorf("resume checkpoint is unreadable: %w", jerr)
			}
			if prior.Role != opts.role || prior.Provider != string(opts.provider) || prior.Model != opts.model || prior.FixturesSHA256 != opts.set.SHA256 {
				return out, fmt.Errorf("resume checkpoint identity does not match role/provider/model/fixtures")
			}
			for _, p := range prior.Predictions {
				if done[p.ID] {
					return out, fmt.Errorf("resume checkpoint has duplicate prediction for fixture %q", p.ID)
				}
				done[p.ID] = true
				out.Predictions = append(out.Predictions, p)
			}
		} else if !os.IsNotExist(rerr) {
			return out, fmt.Errorf("read resume checkpoint: %w", rerr)
		}
	}
	// If the daemon/app is not running and the provider is metered, still
	// refuse cleanly before dialing: without a writable ledger, spend would be
	// untracked. Local providers never emit spend records and are exempt.
	if settleSnap := settings.GetSnapshot(); !settleSnap.IsProviderLocal(opts.provider) {
		if auditErr != nil {
			return out, fmt.Errorf("cannot open ledger for metered CLI spend accounting: %w", auditErr)
		}
	}

	for _, fixture := range opts.set.Fixtures {
		// Unscored fixtures are deliberately excluded from the score; the
		// evaluator refuses predictions for them, so never spend a live call
		// on one (L-09 bounded eval: only the scored fixture set is called).
		if fixture.Trust == evals.TrustUnscored {
			continue
		}
		if done[fixture.ID] {
			continue
		}
		if opts.budgetUSD > 0 && tracker.totalUSD >= opts.budgetUSD {
			return out, fmt.Errorf("live eval budget $%.6f exhausted (spent $%.6f); rerun with --resume and a higher --budget-usd or no cap", opts.budgetUSD, tracker.totalUSD)
		}
		ctx, cancel := context.WithTimeout(context.Background(), opts.timeout)
		var responseFormat map[string]any
		if opts.structuredOutput {
			responseFormat = evalStructuredResponseFormat()
		}
		text, resp, _, err := client.CompleteWithTargetOptions(ctx, opts.provider, opts.model, []llm.ChatMessage{
			{Role: "system", Content: "You are a deterministic scientific claim classifier. Return only the requested JSON object."},
			{Role: "user", Content: fixture.Prompt + "\n\nReturn ONLY a JSON object with keys supported, refuted, unverified. Values are probabilities that sum to 1. No prose, no code fence."},
		}, llm.TargetCompletionOptions{
			MaxTokens: opts.maxTokens, ReasoningEffort: opts.reasoningEffort, ResponseFormat: responseFormat,
		})
		cancel()
		if err != nil {
			// Persist completed fixtures even when a later one times out.
			if werr := writeLiveCheckpoint(opts.checkpoint, out); werr != nil {
				return out, fmt.Errorf("fixture %s: %w (also failed to checkpoint: %v)", fixture.ID, err, werr)
			}
			if tracker.appendErr != nil {
				return out, fmt.Errorf("fixture %s: %w (spend accounting error: %v)", fixture.ID, err, tracker.appendErr)
			}
			return out, fmt.Errorf("fixture %s: %w", fixture.ID, err)
		}
		if tracker.appendErr != nil {
			return out, fmt.Errorf("fixture %s: spend accounting failed: %w", fixture.ID, tracker.appendErr)
		}
		probs, err := parseProbabilityObject(text)
		if err != nil {
			_ = writeLiveCheckpoint(opts.checkpoint, out)
			return out, fmt.Errorf("fixture %s: %w", fixture.ID, err)
		}
		out.Predictions = append(out.Predictions, evals.Prediction{ID: fixture.ID, Probabilities: probs})
		done[fixture.ID] = true
		if err := writeLiveCheckpoint(opts.checkpoint, out); err != nil {
			return out, fmt.Errorf("fixture %s: checkpoint failed: %w", fixture.ID, err)
		}
		if resp != nil && resp.Meta != nil {
			fmt.Fprintf(os.Stderr, "eval-llm fixture %s ok: %d prompt + %d completion tokens, %.2fs, $%.8f\n",
				fixture.ID, resp.Meta.PromptTokens, resp.Meta.CompletionTokens, float64(resp.Meta.DurationMS)/1000, resp.Meta.CostUSD)
		}
		if opts.budgetUSD > 0 && tracker.totalUSD > opts.budgetUSD {
			return out, fmt.Errorf("live eval spend $%.6f exceeded --budget-usd $%.6f; completed fixtures are checkpointed", tracker.totalUSD, opts.budgetUSD)
		}
	}
	if tracker.appendErr != nil {
		return out, fmt.Errorf("spend accounting failed: %w", tracker.appendErr)
	}
	fmt.Fprintf(os.Stderr, "eval-llm live spend tracked: %d call(s), $%.8f\n", tracker.calls, tracker.totalUSD)
	return out, nil
}

func parseProbabilityObject(text string) (map[string]float64, error) {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "```") {
		trimmed = strings.TrimPrefix(trimmed, "```json")
		trimmed = strings.TrimPrefix(trimmed, "```")
		trimmed = strings.TrimSuffix(trimmed, "```")
		trimmed = strings.TrimSpace(trimmed)
	}
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("model did not return a JSON object")
	}
	var raw map[string]float64
	if err := json.Unmarshal([]byte(trimmed[start:end+1]), &raw); err != nil {
		return nil, fmt.Errorf("model JSON is unreadable: %w", err)
	}
	out := map[string]float64{}
	for _, label := range evals.AllowedLabels {
		value, ok := raw[label]
		if !ok {
			return nil, fmt.Errorf("model omitted %q", label)
		}
		out[label] = value
	}
	return out, nil
}

// evalStructuredResponseFormat is the strict JSON schema requested when
// --structured-output is enabled: three probability numbers, closed object.
// Providers that support response_format enforce it; others return a typed
// upstream error (the probability parser below still validates the payload).
func evalStructuredResponseFormat() map[string]any {
	return map[string]any{
		"type": "json_schema",
		"json_schema": map[string]any{
			"name":   "kubona_eval_probabilities",
			"strict": true,
			"schema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"supported":  map[string]any{"type": "number"},
					"refuted":    map[string]any{"type": "number"},
					"unverified": map[string]any{"type": "number"},
				},
				"required": []string{"supported", "refuted", "unverified"},
			},
		},
	}
}
