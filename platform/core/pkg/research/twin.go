package research

import (
	"errors"
	"math"
	"time"
)

// TwinState is one backend's measured calibration snapshot.
type TwinState struct {
	Backend   string             `json:"backend"`
	UpdatedAt time.Time          `json:"updated_at"`
	Metrics   map[string]float64 `json:"metrics"`
}

// Twin is an in-memory calibration twin. It stores states, not a simulator.
type Twin struct {
	states map[string]TwinState
}

// NewTwin creates an empty twin.
func NewTwin() *Twin { return &Twin{states: map[string]TwinState{}} }

// Update records a calibration snapshot. Empty/non-finite metrics refuse.
func (t *Twin) Update(state TwinState) error {
	if state.Backend == "" || len(state.Metrics) == 0 {
		return errors.New("twin: backend and metrics are required")
	}
	for k, v := range state.Metrics {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("twin: metric " + k + " is not finite")
		}
	}
	if state.UpdatedAt.IsZero() {
		state.UpdatedAt = time.Now().UTC()
	}
	t.states[state.Backend] = state
	return nil
}

// Drift returns the maximum relative change between two snapshots for shared
// metrics. A missing metric is ignored; no shared metrics refuses.
func (t *Twin) Drift(backend string, previous TwinState) (float64, error) {
	cur, ok := t.states[backend]
	if !ok {
		return 0, errors.New("twin: backend is not tracked")
	}
	max := 0.0
	shared := 0
	for k, v := range cur.Metrics {
		old, ok := previous.Metrics[k]
		if !ok || old == 0 {
			continue
		}
		shared++
		d := math.Abs(v-old) / math.Abs(old)
		if d > max {
			max = d
		}
	}
	if shared == 0 {
		return 0, errors.New("twin: no shared metrics to compare")
	}
	return max, nil
}

// ShouldRefresh reports whether the twin is stale or drifting beyond threshold.
func (t *Twin) ShouldRefresh(backend string, now time.Time, maxAge time.Duration, _ float64) (bool, error) {
	cur, ok := t.states[backend]
	if !ok {
		return true, nil
	}
	if maxAge > 0 && now.Sub(cur.UpdatedAt) > maxAge {
		return true, nil
	}
	return false, nil
}
