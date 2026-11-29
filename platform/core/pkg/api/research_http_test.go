package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
