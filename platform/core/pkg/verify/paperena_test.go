package verify

import (
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/discovery"
)

func TestPaperenaNonCompensatoryValidityAndVenueProfiles(t *testing.T) {
	// High value (0.98) MUST NOT compensate for low validity (0.60).
	bad := EvaluatePaperena(PaperenaInput{
		ValidityScore: 0.60,
		ValueScore:    0.98,
	})
	if bad.Valid || bad.Decision != "reject_invalid" {
		t.Fatalf("expected reject_invalid despite high value, got %+v", bad)
	}

	// Active blocker fails closed even if numeric ValidityScore is high.
	blocked := EvaluatePaperena(PaperenaInput{
		ValidityScore:    0.95,
		ValueScore:       0.92,
		ValidityBlockers: []string{"unverified citation DOI 10.9999/fake"},
	})
	if blocked.Valid || blocked.Decision != "reject_invalid" {
		t.Fatalf("expected reject_invalid on validity blocker, got %+v", blocked)
	}

	good := EvaluatePaperena(PaperenaInput{
		ValidityScore: 0.88,
		ValueScore:    0.82,
	})
	if !good.Valid || good.Decision != "accept" {
		t.Fatalf("expected accept, got %+v", good)
	}

	profiles := DefaultVenueProfiles()
	prx := profiles["prx_quantum"]
	rep := CheckVenueReadiness(prx, VenueSubmissionCheck{
		PageCount:       12,
		SectionsPresent: []string{"Abstract", "Introduction", "Methods", "Results", "Discussion"},
		HasArtifactZip:  true,
		DualUsePassed:   true,
		HasPreregOrExp:  true,
		Paperena:        good,
	})
	if !rep.Ready || len(rep.Blockers) != 0 {
		t.Fatalf("expected PRX Quantum ready, got %+v", rep)
	}

	// Missing dual-use & over page limit must block NeurIPS readiness.
	neurips := profiles["neurips"]
	notReady := CheckVenueReadiness(neurips, VenueSubmissionCheck{
		PageCount:       14,
		SectionsPresent: []string{"Abstract", "Introduction"},
		HasArtifactZip:  false,
		DualUsePassed:   false,
		HasPreregOrExp:  true,
		Paperena:        good,
	})
	if notReady.Ready || len(notReady.Blockers) < 4 {
		t.Fatalf("expected multiple NeurIPS blockers, got %+v", notReady)
	}

	// Rebuttal draft separates factual PremiseCheck rebuttals from experiments.
	tasks := discovery.ReviewToTasks([]discovery.ReviewCritique{
		{CritiqueID: "R1-1", Section: "Results", Severity: "major", CitedMetric: "d_proved", ReviewerAsserted: "4", ActualLedgerVal: "6"},
		{CritiqueID: "R2-1", Section: "Methods", Severity: "major", Text: "Run baseline decoder ablation"},
	})
	rebuttal := GenerateRebuttalDraft(tasks)
	if len(rebuttal) != 2 || rebuttal[0].Category != "factual_rebuttal" || rebuttal[1].Category != "experiment_added" {
		t.Fatalf("unexpected rebuttal entries: %+v", rebuttal)
	}
}
