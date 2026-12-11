package ledger

import (
	"errors"
	"testing"
)

func TestExperimentPlansAndHypothesesLifecycle(t *testing.T) {
	l := openTestLedgerForMissions(t)

	// Hypotheses CRUD + validation + score + novelty + collapse.
	if err := l.CreateHypothesis("s1", "lab-a", &Hypothesis{}); err == nil {
		t.Fatal("expected error for empty hypothesis")
	}
	if err := l.CreateHypothesis("s1", "lab-a", &Hypothesis{
		ID: "h_bad", Statement: "s", Falsifier: "f", Status: "bogus",
	}); err == nil {
		t.Fatal("expected error for invalid hypothesis status")
	}
	dist := 0.72
	h := &Hypothesis{
		ID:              "h1",
		Statement:       "BB(6,6) outperforms surface code at p=0.001",
		Rationale:       "higher rate",
		Falsifier:       "LER exceeds surface code",
		ExperimentKind:  "qec_memory_sim",
		Literature:      []string{"10.1038/s41586-024-07107-7"},
		SpecPatch:       map[string]any{"p": 0.001},
		NoveltyStatus:   "measured",
		NoveltyMethod:   "lexical",
		NoveltyDistance: &dist,
	}
	if err := l.CreateHypothesis("s1", "lab-a", h); err != nil {
		t.Fatalf("create hypothesis: %v", err)
	}
	if _, err := l.GetHypothesis("s1", "missing"); !errors.Is(err, ErrHypothesisNotFound) {
		t.Fatalf("expected ErrHypothesisNotFound, got %v", err)
	}
	gotH, err := l.GetHypothesis("s1", "h1")
	if err != nil || gotH.NoveltyDistance == nil || *gotH.NoveltyDistance != 0.72 {
		t.Fatalf("get hypothesis = %+v, err=%v", gotH, err)
	}
	listH, err := l.ListHypotheses("s1", 0)
	if err != nil || len(listH) != 1 {
		t.Fatalf("list hypotheses = %d, err=%v", len(listH), err)
	}
	if err := l.SetHypothesisScore("s1", "h1", 1.5); err == nil {
		t.Fatal("expected error for out-of-range score")
	}
	if err := l.SetHypothesisScore("s1", "missing", 0.5); !errors.Is(err, ErrHypothesisNotFound) {
		t.Fatalf("expected ErrHypothesisNotFound on score, got %v", err)
	}
	if err := l.SetHypothesisScore("s1", "h1", 0.85); err != nil {
		t.Fatalf("set score: %v", err)
	}
	if err := l.SetHypothesisNovelty("s1", "h1", "bogus", "", nil); err == nil {
		t.Fatal("expected error for bogus novelty status")
	}
	if err := l.SetHypothesisNovelty("s1", "h1", "measured", "", nil); err == nil {
		t.Fatal("expected error for measured novelty without distance/method")
	}
	if err := l.SetHypothesisNovelty("s1", "h1", "unmeasured", "", nil); err != nil {
		t.Fatalf("set unmeasured novelty: %v", err)
	}
	if err := l.SetHypothesisNovelty("s1", "h1", "measured", "vendi", &dist); err != nil {
		t.Fatalf("set measured novelty: %v", err)
	}
	if err := l.SetHypothesisStatus("s1", "h1", "bogus"); err == nil {
		t.Fatal("expected error for bogus hypothesis status")
	}
	if err := l.SetHypothesisStatus("s1", "h1", HypothesisShortlist); err != nil {
		t.Fatalf("shortlist hypothesis: %v", err)
	}
	if err := l.CollapseHypothesis("s1", "h1", ""); err == nil {
		t.Fatal("expected error when collapsing without claim id")
	}
	if err := l.CollapseHypothesis("s1", "h1", "claim_1"); err != nil {
		t.Fatalf("collapse hypothesis: %v", err)
	}

	// Experiment plans CRUD + CAS + deferral + review + result.
	if err := l.CreatePlan("s1", "lab-a", &ExperimentPlan{}); err == nil {
		t.Fatal("expected error for empty plan")
	}
	if err := l.CreatePlan("s1", "lab-a", &ExperimentPlan{ID: "p0", Statement: "s", Method: "m"}); err == nil {
		t.Fatal("expected error for missing observable/metric/stop_rule")
	}
	p := &ExperimentPlan{
		ID:               "plan_1",
		HypothesisID:     "h1",
		Statement:        "Measure BB(6,6) LER",
		Method:           "qec_memory_sim",
		Observable:       "logical_error_rate",
		AcceptanceMetric: "ler < 1e-4",
		Tolerance:        0.0001,
		StopRule:         "100k shots",
		BudgetUSD:        0,
		SpecJSON:         `{"code":"bb72"}`,
		SpecBasis:        []string{"campaign"},
		Risk:             "low",
		RiskReasons:      []string{"sim-only"},
		RiskCategories:   []string{"compute"},
	}
	if err := l.CreatePlan("s1", "lab-a", p); err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if _, err := l.GetPlan("s1", "missing"); !errors.Is(err, ErrPlanNotFound) {
		t.Fatalf("expected ErrPlanNotFound, got %v", err)
	}
	gotP, err := l.GetPlan("s1", "plan_1")
	if err != nil || gotP.SpecSHA256 == "" {
		t.Fatalf("get plan = %+v, err=%v", gotP, err)
	}
	listP, err := l.ListPlans("s1", 0)
	if err != nil || len(listP) != 1 {
		t.Fatalf("list plans = %d, err=%v", len(listP), err)
	}
	if err := l.SetPlanDeferral("s1", "plan_1", "2030-01-01T00:00:00Z", "wait"); err != nil {
		t.Fatalf("defer plan: %v", err)
	}
	gotP.ReviewFeedback = "tighten stop rule"
	gotP.ReviewedAt = nowUTC()
	if err := l.UpdatePlanReview("s1", gotP); err != nil {
		t.Fatalf("update plan review: %v", err)
	}
	if err := l.SetPlanStatus("s1", "plan_1", "bogus"); err == nil {
		t.Fatal("expected error for invalid plan status")
	}
	if err := l.SetPlanStatus("s1", "plan_1", PlanApproved); err != nil {
		t.Fatalf("approve plan: %v", err)
	}
	if err := l.UpdatePlanReview("s1", gotP); !errors.Is(err, ErrPlanNotPending) {
		t.Fatalf("expected ErrPlanNotPending after approve, got %v", err)
	}
	casOK, err := l.CASPlanRunning("s1", "plan_1")
	if err != nil || !casOK {
		t.Fatalf("CASPlanRunning = %v, err=%v", casOK, err)
	}
	casAgain, err := l.CASPlanRunning("s1", "plan_1")
	if err != nil || casAgain {
		t.Fatalf("second CASPlanRunning should fail, got %v", casAgain)
	}
	if err := l.SetPlanResult("s1", "plan_1", PlanCompleted, "job_1", `{"ler":0.0}`); err != nil {
		t.Fatalf("set plan result: %v", err)
	}
}

func TestCodesignRunsAndKnowledgeRegistry(t *testing.T) {
	l := openTestLedgerForMissions(t)

	// Codesign runs + ResolveLedgerRef + ResolveProofRef.
	if err := l.SaveCodesignRun(CodesignRunRecord{}); err == nil {
		t.Fatal("expected error for empty codesign run")
	}
	rec := CodesignRunRecord{
		RunID:              "cs_run_01",
		SessionID:          "s1",
		SpecKind:           "toffoli",
		Valid:              true,
		Toffoli:            1,
		PeakQubits:         3,
		TQ:                 3,
		EpsBound:           0.0,
		VerificationMethod: "exhaustive",
	}
	if err := l.SaveCodesignRun(rec); err != nil {
		t.Fatalf("save codesign run: %v", err)
	}
	if _, err := l.GetCodesignRun("s1", "missing"); !errors.Is(err, ErrCodesignRunNotFound) {
		t.Fatalf("expected ErrCodesignRunNotFound, got %v", err)
	}
	got, err := l.GetCodesignRun("s1", "cs_run_01")
	if err != nil || !got.Valid || got.TQ != 3 {
		t.Fatalf("get codesign run = %+v, err=%v", got, err)
	}
	runs, err := l.ListCodesignRuns("s1", 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("list codesign runs = %d, err=%v", len(runs), err)
	}
	if kind, ok := l.ResolveLedgerRef("ledger:run:cs_run_01"); !ok || kind != "codesign_run" {
		t.Fatalf("ResolveLedgerRef = (%q, %v)", kind, ok)
	}
	if kind, ok := l.ResolveProofRef("ledger:run:cs_run_01"); !ok || kind != "valid_codesign_run" {
		t.Fatalf("ResolveProofRef = (%q, %v)", kind, ok)
	}
	if _, ok := l.ResolveLedgerRef("nonexistent"); ok {
		t.Fatal("nonexistent ref should not resolve")
	}

	// Knowledge registry: publish, deduplicate confirmation bump, lookup, cross-tenant share.
	if _, err := l.PublishKnowledge(&KnowledgeEntry{}); err == nil {
		t.Fatal("expected error for empty knowledge entry")
	}
	k1, err := l.PublishKnowledge(&KnowledgeEntry{
		TenantID:  "lab-a",
		SessionID: "s1",
		Kind:      KnowledgeNegativeResult,
		Title:     "Shallow HEA fails on LiH",
		Statement: "Shallow depth-1 HEA ansatz fails to reach chemical accuracy on LiH",
		Evidence:  `{"delta_mha":18.4}`,
	})
	if err != nil || k1.Confirmations != 1 {
		t.Fatalf("publish knowledge 1 = %+v, err=%v", k1, err)
	}
	k2, err := l.PublishKnowledge(&KnowledgeEntry{
		TenantID:  "lab-a",
		SessionID: "s2",
		Kind:      KnowledgeNegativeResult,
		Title:     "Shallow HEA fails on LiH",
		Statement: "Shallow depth-1 HEA ansatz fails to reach chemical accuracy on LiH",
		Evidence:  `{"delta_mha":19.1}`,
	})
	if err != nil || k2.Confirmations != 2 {
		t.Fatalf("expected confirmations=2 on duplicate publish, got %+v, err=%v", k2, err)
	}
	listed, err := l.ListKnowledge("lab-a", KnowledgeNegativeResult, "LiH", 0)
	if err != nil || len(listed) != 1 {
		t.Fatalf("list knowledge = %d, err=%v", len(listed), err)
	}
	matches, err := l.LookupKnowledge("lab-a", "depth-1 HEA ansatz chemical accuracy LiH", 5)
	if err != nil || len(matches) != 1 || matches[0].Similarity <= 0 {
		t.Fatalf("lookup knowledge = %+v, err=%v", matches, err)
	}
	// Cross-tenant isolation before share.
	if _, err := l.GetKnowledge("lab-b", k1.ID); !errors.Is(err, ErrKnowledgeNotFound) {
		t.Fatalf("lab-b should not see unshared entry, got %v", err)
	}
	if _, err := l.ShareKnowledge("lab-a", k1.ID, "lab-a"); err == nil {
		t.Fatal("cannot share with self")
	}
	if _, err := l.ShareKnowledge("lab-b", k1.ID, "lab-c"); !errors.Is(err, ErrKnowledgeForbidden) {
		t.Fatalf("non-owner share expected ErrKnowledgeForbidden, got %v", err)
	}
	if _, err := l.ShareKnowledge("lab-a", k1.ID, "lab-b"); err != nil {
		t.Fatalf("share knowledge: %v", err)
	}
	shared, err := l.GetKnowledge("lab-b", k1.ID)
	if err != nil || shared.ID != k1.ID {
		t.Fatalf("lab-b read shared knowledge = %+v, err=%v", shared, err)
	}
}
