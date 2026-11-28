package memory

import (
	"testing"
)

func TestM3FeedbackGatedLessonPromotionAndRetirement(t *testing.T) {
	store := NewHindsightStore()
	bad := store.RetainScoped("default", "agent", BankExperiences, "bad heuristic: skip BP-LSD postprocessing on high-weight codes", 0.7, nil)
	good := store.RetainScoped("default", "agent", BankExperiences, "good heuristic: prefilter BB candidates with DEM-proximity before sinter", 0.7, nil)

	// Record 3 negative outcomes on bad lesson -> auto-retire.
	for i := 0; i < 3; i++ {
		if err := store.FeedbackScoped("default", bad.ID, false); err != nil {
			t.Fatalf("negative feedback %d: %v", i, err)
		}
	}
	retired := store.RetireHarmfulLessons("default", 3)
	if len(retired) != 1 || retired[0] != bad.ID {
		t.Fatalf("expected bad lesson %s to be retired, got %v", bad.ID, retired)
	}
	// Verify retired lesson never re-enters recall.
	hits := store.SemanticRecallScoped("", "skip BP-LSD postprocessing", 500, 0.1, "default", []string{"default"})
	for _, h := range hits {
		if h.Item.ID == bad.ID {
			t.Fatalf("retired harmful lesson leaked into recall: %+v", h.Item)
		}
	}

	// Record 2 positive outcomes on good lesson -> promote to BankMentalModels and supersede original experience.
	for i := 0; i < 2; i++ {
		if err := store.FeedbackScoped("default", good.ID, true); err != nil {
			t.Fatalf("positive feedback %d: %v", i, err)
		}
	}
	promoted := store.PromoteValidatedLessons("default", 2)
	if len(promoted) != 1 {
		t.Fatalf("expected 1 promoted mental model, got %v", promoted)
	}
	modelHits := store.SemanticRecallScoped(BankMentalModels, "prefilter BB candidates DEM-proximity", 500, 0.1, "default", []string{"agent"})
	if len(modelHits) == 0 {
		t.Fatalf("promoted validated lesson not found in BankMentalModels")
	}
}
