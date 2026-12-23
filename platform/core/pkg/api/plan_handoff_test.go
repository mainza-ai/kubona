package api

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
)

func TestExpandManuscriptPlanRefsRequiresCompletedSignedPlanResult(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "plan_handoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	sm := session.NewManager(l)
	sess, err := sm.CreateSession("plan handoff", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	runner := jobs.NewRunner(l, nil, 1)
	srv := &Server{ledger: l, jobRunner: runner}
	plan := &ledger.ExperimentPlan{
		ID: "plan_handoff_1", HypothesisID: "hyp_1", Statement: "Test H2 VQE",
		Method: "vqe", Observable: "energy", AcceptanceMetric: "fci_exact_energy",
		Tolerance: 0.01, StopRule: "one run", BudgetUSD: 0.1, Status: ledger.PlanProposed,
	}
	if err := l.CreatePlan(sess.ID, "default", plan); err != nil {
		t.Fatalf("create plan: %v", err)
	}
	// Proposed plan references remain unresolved (no job/receipt yet).
	campaign := &agents.CampaignState{}
	if refs := srv.expandManuscriptPlanRefs(sess.ID, []string{"plan:" + plan.ID}, campaign); len(refs) != 1 || refs[0] != "plan:plan_handoff_1" {
		t.Fatalf("proposed plan ref = %v", refs)
	}
	// Insert a completed plan job with a signed result receipt.
	resultJSON := `{"result_version":"experiment-result-v1","success":true,"kind":"vqe","energy":-1.137,"energy_exact":-1.137,"fci_exact_energy":-1.137,"measured":true,"hardware":false,"claimable":false,"result_receipt":{"algorithm":"ed25519","ledger_entry_hash":"h","result_sha256":"r","signed":true,"signature":"sig"}}`
	if _, err := l.DB().Exec(`INSERT INTO jobs (id, session_id, status, job_type, params_json, result_json, created_at, completed_at) VALUES ('job_plan_handoff_1', ?, 'JOB_STATUS_COMPLETED', 'vqe_run', '{}', ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, sess.ID, resultJSON); err != nil {
		t.Fatalf("insert plan job: %v", err)
	}
	if err := l.SetPlanResult(sess.ID, plan.ID, ledger.PlanCompleted, "job_plan_handoff_1", resultJSON); err != nil {
		t.Fatalf("complete plan: %v", err)
	}
	refs := srv.expandManuscriptPlanRefs(sess.ID, []string{"plan:" + plan.ID}, campaign)
	if len(refs) != 1 || refs[0] != "job:job_plan_handoff_1" {
		t.Fatalf("completed plan ref did not expand: %v", refs)
	}
	if len(campaign.ResultReceipts) != 1 || campaign.ResultReceipts[0].JobID != "job_plan_handoff_1" ||
		campaign.ResultReceipts[0].Receipt == nil || !campaign.ResultReceipts[0].Receipt.Signed {
		t.Fatalf("campaign receipt was not bound: %+v", campaign.ResultReceipts)
	}
	resolved, unresolved := srv.resolveManuscriptReceipts(campaign, refs)
	if len(unresolved) != 0 || len(resolved) != 1 || !strings.HasPrefix(resolved[0], "job:") {
		t.Fatalf("resolve plan evidence = resolved %v unresolved %v", resolved, unresolved)
	}
	// Unknown plan stays unresolved.
	if refs := srv.expandManuscriptPlanRefs(sess.ID, []string{"plan:missing"}, &agents.CampaignState{}); len(refs) != 1 || refs[0] != "plan:missing" {
		t.Fatalf("missing plan ref = %v", refs)
	}
	// Wrong session cannot resolve another session's completed plan and the
	// campaign is not mutated with its receipt.
	otherSess, err := sm.CreateSession("other session", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	otherCampaign := &agents.CampaignState{}
	if refs := srv.expandManuscriptPlanRefs(otherSess.ID, []string{"plan:" + plan.ID}, otherCampaign); len(refs) != 1 || refs[0] != "plan:"+plan.ID || len(otherCampaign.ResultReceipts) != 0 {
		t.Fatalf("cross-session plan ref = %v receipts=%+v", refs, otherCampaign.ResultReceipts)
	}
	// Completed plans whose job lacks a complete signed result receipt stay
	// unresolved: missing signature, missing result hash, or rejected status.
	cases := []struct {
		name       string
		planStatus string
		resultJSON string
	}{
		{"unsigned receipt", ledger.PlanCompleted, `{"result_version":"experiment-result-v1","success":true,"kind":"vqe","result_receipt":{"result_sha256":"r","signed":false,"signature":""}}`},
		{"missing result hash", ledger.PlanCompleted, `{"result_version":"experiment-result-v1","success":true,"kind":"vqe","result_receipt":{"result_sha256":"","signed":true,"signature":"sig"}}`},
		{"rejected plan", ledger.PlanRejected, resultJSON},
	}
	for idx, tc := range cases {
		pid := "plan_unresolved_" + string(rune('a'+idx))
		jid := "job_unresolved_" + string(rune('a'+idx))
		pl := &ledger.ExperimentPlan{
			ID: pid, HypothesisID: "hyp_1", Statement: "Test H2 VQE", Method: "vqe",
			Observable: "energy", AcceptanceMetric: "fci_exact_energy", Tolerance: 0.01,
			StopRule: "one run", BudgetUSD: 0.1, Status: ledger.PlanProposed,
		}
		if err := l.CreatePlan(sess.ID, "default", pl); err != nil {
			t.Fatalf("%s: create plan: %v", tc.name, err)
		}
		if _, err := l.DB().Exec(`INSERT INTO jobs (id, session_id, status, job_type, params_json, result_json, created_at, completed_at) VALUES (?, ?, 'JOB_STATUS_COMPLETED', 'vqe_run', '{}', ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, jid, sess.ID, tc.resultJSON); err != nil {
			t.Fatalf("%s: insert job: %v", tc.name, err)
		}
		if err := l.SetPlanResult(sess.ID, pid, tc.planStatus, jid, tc.resultJSON); err != nil {
			t.Fatalf("%s: set plan result: %v", tc.name, err)
		}
		campaign := &agents.CampaignState{}
		refs := srv.expandManuscriptPlanRefs(sess.ID, []string{"plan:" + pid}, campaign)
		if len(refs) != 1 || refs[0] != "plan:"+pid || len(campaign.ResultReceipts) != 0 {
			t.Fatalf("%s: ref unexpectedly resolved: refs=%v receipts=%+v", tc.name, refs, campaign.ResultReceipts)
		}
	}
}
