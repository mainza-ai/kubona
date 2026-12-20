package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/evals"
	"github.com/mainza-ai/kubona/core/pkg/llm"
)

func TestLLMRouteUsesPersistedEvalCards(t *testing.T) {
	t.Setenv("OMLX_MODEL", "m1")
	t.Setenv("KUBONA_LLM_PROVIDER", "omlx")
	store := evals.Store{Dir: t.TempDir()}
	if err := store.Write(evals.Report{Role: "critic", Provider: "omlx", Model: "m1",
		FixturesSHA256: "abc", Total: 10, Brier: 0.10, ECE: 0.05}); err != nil {
		t.Fatal(err)
	}
	s := &Server{llmSettings: llm.DefaultSettings(), evalStore: store}
	req := httptest.NewRequest(http.MethodPost, "/api/llm/route", strings.NewReader(`{"role":"critic","min_score":0.6}`))
	rec := httptest.NewRecorder()
	s.handleLLMRoute(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"model":"m1"`) {
		t.Fatalf("route body=%s", rec.Body.String())
	}
}

func TestLLMRouteRefusesWithoutEvalCards(t *testing.T) {
	s := &Server{llmSettings: llm.DefaultSettings(), evalStore: evals.Store{Dir: t.TempDir()}}
	req := httptest.NewRequest(http.MethodPost, "/api/llm/route", strings.NewReader(`{"role":"critic"}`))
	rec := httptest.NewRecorder()
	s.handleLLMRoute(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"code":"needs_evaluation"`) ||
		!strings.Contains(rec.Body.String(), `"command":"kubonad eval-llm --role critic`) {
		t.Fatalf("typed readiness body=%s", rec.Body.String())
	}
}
