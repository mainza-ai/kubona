package research

import (
	"encoding/hex"
	"errors"
	"fmt"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"math/rand"
	"sort"
	"strings"
	"time"
)

// BenchmarkInstance is one generated evaluation case with provenance.
type BenchmarkInstance struct {
	ID         string    `json:"id"`
	Prompt     string    `json:"prompt"`
	Provenance string    `json:"provenance"`
	Split      string    `json:"split"`
	CreatedAt  time.Time `json:"created_at"`
	Exposed    bool      `json:"exposed"`
}

// GenerateBenchmark builds deterministic, seeded instances from templates.
// IDs hash the template and parameters, so re-generation is reproducible and
// an exposed instance can be recognized later.
func GenerateBenchmark(seed int64, n int, templates []string, createdAt time.Time) ([]BenchmarkInstance, error) {
	if n <= 0 || len(templates) == 0 {
		return nil, errors.New("benchmark: n and templates are required")
	}
	if n > 10000 {
		return nil, errors.New("benchmark: n exceeds the 10000-instance API cap")
	}
	rng := rand.New(rand.NewSource(seed))
	out := make([]BenchmarkInstance, 0, n)
	for i := 0; i < n; i++ {
		tpl := templates[rng.Intn(len(templates))]
		params := fmt.Sprintf("seed=%d;i=%d;draw=%d", seed, i, rng.Int63())
		h := kcrypto.HashSHA256([]byte(tpl + "\x00" + params))
		out = append(out, BenchmarkInstance{
			ID:         hex.EncodeToString(h[:8]),
			Prompt:     strings.ReplaceAll(tpl, "{{draw}}", fmt.Sprintf("%d", rng.Intn(1000))),
			Provenance: "generated:" + params,
			Split:      "holdout",
			CreatedAt:  createdAt.UTC(),
			Exposed:    false,
		})
	}
	return out, nil
}

// TemporalSplit assigns instances before cutoff to train and the rest to
// holdout. It refuses a cutoff after all instances (no holdout) and preserves
// the original order.
func TemporalSplit(instances []BenchmarkInstance, cutoff time.Time) (train, holdout []BenchmarkInstance, err error) {
	if len(instances) == 0 {
		return nil, nil, errors.New("benchmark: instances are required")
	}
	for _, in := range instances {
		if in.CreatedAt.Before(cutoff) {
			in.Split = "train"
			train = append(train, in)
		} else {
			in.Split = "holdout"
			holdout = append(holdout, in)
		}
	}
	if len(holdout) == 0 {
		return nil, nil, errors.New("benchmark: cutoff leaves no holdout instances")
	}
	return train, holdout, nil
}

// ContaminationReport lists generated IDs that were exposed to a model.
type ContaminationReport struct {
	Exposed int      `json:"exposed"`
	Clean   int      `json:"clean"`
	IDs     []string `json:"ids,omitempty"`
}

// CheckContamination compares exposed IDs with instances. An exposed holdout
// instance is contaminated and named, never silently dropped.
func CheckContamination(instances []BenchmarkInstance, exposed []string) ContaminationReport {
	set := map[string]bool{}
	for _, id := range exposed {
		set[id] = true
	}
	rep := ContaminationReport{}
	for _, in := range instances {
		if set[in.ID] {
			rep.Exposed++
			rep.IDs = append(rep.IDs, in.ID)
		} else {
			rep.Clean++
		}
	}
	sort.Strings(rep.IDs)
	return rep
}
