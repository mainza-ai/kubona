package evals

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// Shared bounded live-eval helpers used by both the CLI (`kubonad eval-llm`)
// and the operator-gated API bootstrap. Keeping checkpoint/probability parsing
// in one package prevents the CLI and API paths from drifting apart.

var liveCheckpointUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// LiveCheckpointPath returns the deterministic per-(role,provider,model)
// checkpoint path in the eval store directory.
func LiveCheckpointPath(dir, role, provider, model string) string {
	key := role + "\x00" + provider + "\x00" + model
	sum := kcrypto.HashSHA256([]byte(key))
	safe := func(v string) string {
		v = liveCheckpointUnsafe.ReplaceAllString(strings.TrimSpace(v), "_")
		if len(v) > 48 {
			v = v[:48]
		}
		return v
	}
	return filepath.Join(dir, fmt.Sprintf(".live-checkpoint-%s-%s-%s-%s.json",
		safe(role), safe(provider), safe(model), hex.EncodeToString(sum[:4])))
}

// WriteLiveCheckpoint atomically persists completed predictions (0600).
func WriteLiveCheckpoint(path string, input PredictionFile) error {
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

// ReadLiveCheckpoint loads a checkpoint when it exists. Identity fields are
// compared by the caller against the requested eval.
func ReadLiveCheckpoint(path string) (PredictionFile, bool, error) {
	var out PredictionFile
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, false, fmt.Errorf("resume checkpoint is unreadable: %w", err)
	}
	return out, true, nil
}

// ParseProbabilityObject extracts and validates the closed three-label
// probability object from a model response. It tolerates a fenced JSON block
// and refuses missing labels or malformed JSON.
func ParseProbabilityObject(text string) (map[string]float64, error) {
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
	for _, label := range AllowedLabels {
		value, ok := raw[label]
		if !ok {
			return nil, fmt.Errorf("model omitted %q", label)
		}
		out[label] = value
	}
	return out, nil
}

// StructuredResponseFormat is the strict JSON response schema used when
// structured output is requested; unsupported providers return a typed error
// instead of silently ignoring it.
func StructuredResponseFormat() map[string]any {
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
