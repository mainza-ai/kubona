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

func TestResearchRunConsoleGoPresetsAllReturn200(t *testing.T) {
	s := &Server{}
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "conformal",
			body: `{"kind":"conformal","payload":{"residuals":[0.12,0.18,0.09,0.21,0.15,0.11,0.14,0.19,0.13,0.16,0.10,0.17,0.12,0.15,0.18,0.11,0.14,0.16,0.13,0.12],"predictions":[-1.137],"alpha":0.05}}`,
			want: `"intervals"`,
		},
		{
			name: "selector",
			body: `{"kind":"selector","payload":{"observations":[{"x":[0.6],"y":-1.11,"cost":1.0},{"x":[0.74],"y":-1.137,"cost":1.0},{"x":[1.0],"y":-1.10,"cost":1.0}],"candidates":[{"id":"r_068","x":[0.68],"cost":1.0},{"id":"r_075","x":[0.75],"cost":1.0},{"id":"r_085","x":[0.85],"cost":1.0}],"cost_weight":0.1,"maximize":false}}`,
			want: `"expected_improvement"`,
		},
		{
			name: "mitigation",
			body: `{"kind":"mitigation","payload":{"two_qubit_error":0.008,"readout_error":0.02,"drift":0.03,"depth":18}}`,
			want: `"cdr"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/research/run", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			s.handleResearchRun(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d body=%s", tc.name, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("%s missing %s in body=%s", tc.name, tc.want, rec.Body.String())
			}
		})
	}
}

func TestResearchCapabilitiesDetailExposesSchemasExamplesDependenciesAndArtifactRoot(t *testing.T) {
	state := t.TempDir()
	t.Setenv("KUBONA_STATE_DIR", state)
	t.Setenv("KUBONA_ARTIFACTS_DIR", filepath.Join(state, "custom-artifacts"))
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/api/research/capabilities?detail=1", nil)
	rec := httptest.NewRecorder()
	s.handleResearchCapabilities(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["detail"] != true {
		t.Fatalf("detail flag missing: %v", out["detail"])
	}
	caps, _ := out["capabilities"].([]any)
	if len(caps) < 24 {
		t.Fatalf("detail must include all capabilities, got %d", len(caps))
	}
	for _, raw := range caps {
		c, _ := raw.(map[string]any)
		for _, field := range []string{"id", "run_kinds", "input_schema", "example_payload", "dependencies"} {
			if _, ok := c[field]; !ok {
				t.Fatalf("detailed capability %v missing %s", c["id"], field)
			}
		}
		if kinds, _ := c["run_kinds"].([]any); len(kinds) == 0 {
			t.Fatalf("capability %v has no run kind", c["id"])
		}
		if deps, _ := c["dependencies"].([]any); len(deps) == 0 {
			t.Fatalf("capability %v has no dependency metadata", c["id"])
		}
	}
	ar, _ := out["artifact_root"].(map[string]any)
	if ar["env"] != "KUBONA_ARTIFACTS_DIR" || ar["resolved"] != filepath.Join(state, "custom-artifacts") {
		t.Fatalf("artifact root metadata wrong: %v", ar)
	}
	if !strings.Contains(string(rec.Body.Bytes()), "KUBONA_ARTIFACTS_DIR") || !strings.Contains(string(rec.Body.Bytes()), "input_schema") {
		t.Fatalf("detail response missing required contract fields: %s", rec.Body.String())
	}
}

func TestLiteratureMapStatusUsesDynamicReviewedLiteratureToolCount(t *testing.T) {
	s := &Server{llmSettings: llm.DefaultSettings()}
	req := httptest.NewRequest(http.MethodGet, "/api/literature/map/status", nil)
	rec := httptest.NewRecorder()
	s.handleLiteratureMapStatus(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["mcp_literature_tools"] != float64(10) {
		t.Fatalf("mcp_literature_tools must equal the 10 mounted literature tools, got %v (%s)", out["mcp_literature_tools"], rec.Body.String())
	}
	if out["lacuna_available"] != false || out["disabled_reason"] == "" || out["enablement_steps"] == nil {
		t.Fatalf("disabled literature sidecar must expose availability/reason/steps: %s", rec.Body.String())
	}
}
