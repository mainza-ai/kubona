package research

import (
	"errors"
	"math"
	"sort"
	"time"
)

// MemoryTier is the closed tier vocabulary.
type MemoryTier string

const (
	TierEpisodic  MemoryTier = "episodic"
	TierSemantic  MemoryTier = "semantic"
	TierStrategic MemoryTier = "strategic"
)

// TieredMemoryItem is one memory with its provenance and age.
type TieredMemoryItem struct {
	ID         string     `json:"id"`
	Tier       MemoryTier `json:"tier"`
	Content    string     `json:"content"`
	Importance float64    `json:"importance"`
	CreatedAt  time.Time  `json:"created_at"`
	Provenance string     `json:"provenance,omitempty"`
}

// Consolidate moves old episodic items to semantic and old semantic items to
// strategic. It returns the moved IDs and never deletes content; provenance is
// preserved so consolidation is auditable.
func Consolidate(items []TieredMemoryItem, now time.Time, episodicAge, semanticAge time.Duration) ([]TieredMemoryItem, []string, error) {
	if episodicAge <= 0 || semanticAge <= 0 {
		return nil, nil, errors.New("memory: consolidation ages must be positive")
	}
	out := append([]TieredMemoryItem(nil), items...)
	var moved []string
	for i := range out {
		age := now.Sub(out[i].CreatedAt)
		if out[i].Tier == TierEpisodic && age >= episodicAge {
			out[i].Tier = TierSemantic
			moved = append(moved, out[i].ID)
		} else if out[i].Tier == TierSemantic && age >= semanticAge {
			out[i].Tier = TierStrategic
			moved = append(moved, out[i].ID)
		}
	}
	return out, moved, nil
}

// RecallTiered returns the highest-importance items across tiers, preserving
// tier labels so a strategic summary is never mistaken for raw evidence.
func RecallTiered(items []TieredMemoryItem, maxItems int) ([]TieredMemoryItem, error) {
	if maxItems <= 0 {
		return nil, errors.New("memory: max_items must be positive")
	}
	out := append([]TieredMemoryItem(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Importance != out[j].Importance {
			return out[i].Importance > out[j].Importance
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if len(out) > maxItems {
		out = out[:maxItems]
	}
	return out, nil
}

// LongHorizonSuccess is the compounding-error model: independent per-step
// reliability p over n steps.
func LongHorizonSuccess(stepProb float64, steps int) (float64, error) {
	if stepProb < 0 || stepProb > 1 || steps < 0 {
		return 0, errors.New("memory: step probability must be in [0,1] and steps non-negative")
	}
	return math.Pow(stepProb, float64(steps)), nil
}
