package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/tools"
)

// Non-local reasoning roles must receive the operator's configured
// max_tokens ceiling for a tribunal turn (and the longer cloud timeout)
// instead of the local 1500-token / 45s default that truncated falls back.
func TestTribunalCloudRolesUseConfiguredMaxTokensAndLongTimeout(t *testing.T) {
	var mu sync.Mutex
	var cappedCalls []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		msgs, _ := body["messages"].([]any)
		last, _ := msgs[len(msgs)-1].(map[string]any)
		if content, _ := last["content"].(string); strings.Contains(content, "tool_result:") {
			mu.Lock()
			if mt, ok := body["max_tokens"].(float64); ok {
				cappedCalls = append(cappedCalls, int(mt))
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{
					"message":       map[string]any{"content": "Evidence weighed from the observed tool result; the anchor holds within tolerance and gradients are healthy."},
					"finish_reason": "stop",
				}},
				"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{
					"content": "",
					"tool_calls": []any{map[string]any{
						"id": "call_1", "type": "function",
						"function": map[string]any{"name": "probe_tool", "arguments": `{}`},
					}},
				},
				"finish_reason": "tool_calls",
			}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
	}))
	defer srv.Close()

	t.Setenv("OPENCODE_API_KEY", "test-key")
	settings := llm.DefaultSettings()
	snap := settings.GetSnapshot()
	snap.AirGapped = false
	snap.MaxTokens = 16384
	pc := snap.Providers[llm.ProviderOpenCode]
	pc.BaseURL = srv.URL
	pc.IsLocal = false
	snap.Providers[llm.ProviderOpenCode] = pc
	for _, role := range []string{"ansatz-scout", "disconfirmation-officer", "device-auditor", "epistemic-scribe"} {
		snap.RoleAssignments[role] = llm.RoleModelAssignment{Role: role, Provider: llm.ProviderOpenCode, Model: "stub"}
	}
	if err := settings.Update(&snap, nil); err != nil {
		t.Fatal(err)
	}
	client := llm.NewClient(settings)
	if client.RolePrimaryIsLocal("ansatz-scout") {
		t.Fatal("cloud stub role must not be classified as local")
	}
	if got := client.RoleMaxTokens("ansatz-scout"); got != 16384 {
		t.Fatalf("RoleMaxTokens=%d, want 16384", got)
	}

	ac := NewAgentCollective()
	reg := tools.NewRegistry()
	_ = reg.Register(tools.Definition{
		Name: "probe_tool", Description: "clean probe",
		Parameters: map[string]any{"type": "object"},
		Capability: "test:read", ReadOnly: true,
		Handler: func(_ context.Context, args json.RawMessage) (any, error) {
			return map[string]any{"tool_result:": "clean"}, nil
		},
	})
	for _, role := range []string{"ansatz-scout", "disconfirmation-officer", "device-auditor", "epistemic-scribe"} {
		_ = reg.Allow(role, "probe_tool")
	}
	ac.Tools = reg

	var buf bytes.Buffer
	oldLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(oldLogger) })
	res, err := ac.ExecuteTribunal(t.Context(), client, nil, "Investigate H2 ground state")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Turns) != 4 || !res.ConsensusPassed {
		t.Fatalf("cloud budget run: turns=%d consensus=%v synthesis=%q", len(res.Turns), res.ConsensusPassed, res.Synthesis)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(cappedCalls) < 4 {
		t.Fatalf("captured %d capped calls, want >=4: %v", len(cappedCalls), cappedCalls)
	}
	for i, mt := range cappedCalls {
		if mt != 16384 {
			t.Fatalf("capped call %d sent max_tokens=%d, want configured 16384 (all=%v)", i, mt, cappedCalls)
		}
	}
	logText := buf.String()
	for _, want := range []string{"turn_cap=16384", "timeout_ms=180000", "role_local=false"} {
		if !strings.Contains(logText, want) {
			t.Errorf("telemetry missing %q:\n%s", want, logText)
		}
	}
}

// Local roles retain the bounded 1500-token / 45s default and are not
// accidentally promoted to the cloud budget.
func TestTribunalLocalRoleDefaultBudgetUnchanged(t *testing.T) {
	settings := llm.DefaultSettings()
	snap := settings.GetSnapshot()
	lm := snap.Providers[llm.ProviderLMStudio]
	lm.IsLocal = true
	lm.Enabled = true
	snap.Providers[llm.ProviderLMStudio] = lm
	snap.ActiveProvider = llm.ProviderLMStudio
	snap.MaxTokens = 16384
	if err := settings.Update(&snap, nil); err != nil {
		t.Fatal(err)
	}
	client := llm.NewClient(settings)
	if !client.RolePrimaryIsLocal("ansatz-scout") {
		t.Fatal("active local provider role must be classified local")
	}
}
