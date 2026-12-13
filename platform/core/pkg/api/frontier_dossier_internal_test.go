package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestFrontierDossierSignsAndExcludesExternalQEC(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	for _, run := range []ledger.QecRunRecord{
		{RunID: "run_measured", SessionID: sid, CodeFamily: "surface", N: 9, K: 1, DProved: 3, Seeds: []int{7}, ProvenanceTier: "server_measured", Shots: 100, Errors: 1, LogicalErrorRate: 0.01},
		{RunID: "run_external", SessionID: sid, CodeFamily: "surface", N: 9, K: 1, DProved: 3, Seeds: []int{7}, ProvenanceTier: "external_unverified", Shots: 100, Errors: 2, LogicalErrorRate: 0.02},
	} {
		if _, err := srv.ledger.RecordQecRun(run); err != nil {
			t.Fatalf("record %s: %v", run.RunID, err)
		}
	}
	res := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/frontier-dossier", "op-token", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("dossier = %d %s", res.Code, res.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["signed"] != true || body["signature_hex"] == "" || body["report_sha256"] == "" {
		t.Fatalf("dossier must be signed: %+v", body)
	}
	runs, _ := body["qec_runs"].([]any)
	if len(runs) != 1 {
		t.Fatalf("qec_runs = %d, want only the measured run: %+v", len(runs), runs)
	}
	first, _ := runs[0].(map[string]any)
	if first["run_id"] != "run_measured" {
		t.Fatalf("external_unverified leaked into dossier: %+v", first)
	}
	if body["evidence_basis"] != "ledger_measured_only" {
		t.Fatalf("evidence basis = %v", body["evidence_basis"])
	}
}
