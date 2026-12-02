package memory

import (
	"context"
	"sync/atomic"
	"testing"
)

type modelSwitchEmbedder struct {
	model string
	val   float32
	calls int64
}

func (e *modelSwitchEmbedder) Embed(_ context.Context, _ string) ([]float32, string, error) {
	atomic.AddInt64(&e.calls, 1)
	vec := make([]float32, 8)
	vec[0] = e.val
	vec[1] = 1.0 - e.val
	return vec, e.model, nil
}

func TestWave7SetEmbedderReindexesStaleModelVectors(t *testing.T) {
	store, _ := testStore(t, DefaultStoreConfig())
	e1 := &modelSwitchEmbedder{model: "embed-v1", val: 0.9}
	store.SetEmbedder(e1)
	it := store.RetainScoped("lab-a", "lab-a", BankExperiences, "givens 1cz ansatz stabilized h2", 0.8, nil)
	if it == nil {
		t.Fatal("expected retained memory")
	}
	store.mu.RLock()
	gotM1 := store.vectorModels[it.ID]
	store.mu.RUnlock()
	if gotM1 != "embed-v1" {
		t.Fatalf("initial model = %q, want embed-v1", gotM1)
	}

	// Switch embedding model: existing items must automatically reindex to embed-v2.
	e2 := &modelSwitchEmbedder{model: "embed-v2", val: 0.2}
	store.SetEmbedder(e2)
	store.mu.RLock()
	gotM2 := store.vectorModels[it.ID]
	store.mu.RUnlock()
	if gotM2 != "embed-v2" {
		t.Fatalf("post-switch model = %q, want embed-v2", gotM2)
	}
}
