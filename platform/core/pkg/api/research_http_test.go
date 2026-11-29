package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/llm"
)

func TestResearchRunDispatchesGoEvidenceKernel(t *testing.T) {
	s := &Server{}
	body := `{"kind":"conformal","payload":{"residuals":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20],"alpha":0.1,"predictions":[10]}}`
	req := httptest.NewRequest(http.MethodPost, "/api/research/run", strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.handleResearchRun(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["quantile"].(float64) != 19 {
		t.Fatalf("out = %+v", out)
	}
}

func TestResearchRunRefusesPythonWorkerKind(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodPost, "/api/research/run", strings.NewReader(`{"kind":"qec_lab","payload":{}}`))
	rec := httptest.NewRecorder()
	s.handleResearchRun(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "external_worker") {
		t.Fatalf("missing external_worker: %s", rec.Body.String())
	}
}

func TestResearchNegativesPathIsServerOwned(t *testing.T) {
	state := t.TempDir()
	t.Setenv("KUBONA_STATE_DIR", state)
	s := &Server{}
	body := `{"kind":"negatives_add","payload":{"path":"/tmp/kubona-evil.jsonl","item":{"cause":"other","summary":"drill"}}}`
	req := httptest.NewRequest(http.MethodPost, "/api/research/run", strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.handleResearchRun(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	want := filepath.Join(state, "research", "negative-results.jsonl")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("server-owned registry not written: %v", err)
	}
}

func TestResearchCapabilitiesAndMethodGuard(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/api/research/capabilities", nil)
	rec := httptest.NewRecorder()
	s.handleResearchCapabilities(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "PRA-01") {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/research/run", nil)
	rec = httptest.NewRecorder()
	s.handleResearchRun(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestLiteratureSearchAirGapRefusesBeforeNetwork(t *testing.T) {
	s := &Server{llmSettings: llm.DefaultSettings()}
	req := httptest.NewRequest(http.MethodPost, "/api/research/lacuna", strings.NewReader(`{"query":"surface code"}`))
	rec := httptest.NewRecorder()
	s.handleLiteratureSearch(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
