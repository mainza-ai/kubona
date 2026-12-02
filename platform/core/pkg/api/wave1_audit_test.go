package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/verify"
)

// TestHandleLLMRouteZeroEvalStoreDoesNotPanic pins AUD-04 (zero-value evalStore returns 404 cleanly).
func TestHandleLLMRouteZeroEvalStoreDoesNotPanic(t *testing.T) {
	srv := &Server{
		llmSettings: llm.DefaultSettings(),
	}
	req := httptest.NewRequest(http.MethodPost, "/api/llm/route", bytes.NewBufferString(`{"role":"copilot"}`))
	w := httptest.NewRecorder()
	srv.handleLLMRoute(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when no eval cards exist, got %d (%s)", w.Code, w.Body.String())
	}
}

// TestVerifyReportApplyLabChecksBlocksDisputesAndQecLint pins AUD-06 & F-05.
func TestVerifyReportApplyLabChecksBlocksDisputesAndQecLint(t *testing.T) {
	rep := verify.BuildReport("hash123", nil, nil, time.Now())
	if rep.Summary.Status != "verified" {
		t.Fatalf("base report expected verified, got %s", rep.Summary.Status)
	}
	atomic := verify.DecomposeAtomicClaims("H2 energy is -1.137 Ha.", []string{"job:1 -1.137 Ha"})
	rep.ApplyLabChecks(
		[]verify.DisputeFinding{{DisputeID: "disp_1", Subject: "bb18", Predicate: "ler", Reason: "disjoint CI"}},
		[]verify.QecLintFinding{{Line: 4, Reason: "missing_run_id_citation", Text: "ler=0.005"}},
		&atomic,
	)
	if rep.Summary.Status != "blocked" {
		t.Fatalf("expected blocked status after open dispute + lint violation, got %s", rep.Summary.Status)
	}
	if rep.Summary.Blocking != 2 || rep.Summary.OpenDisputes != 1 || rep.Summary.QecLintViolations != 1 {
		t.Fatalf("unexpected blocking counts: %+v", rep.Summary)
	}
	if rep.AtomicClaims == nil || len(rep.BlockingDetails()) != 2 {
		t.Fatalf("expected atomic claims attached and 2 blocking details, got %+v", rep.BlockingDetails())
	}
}
