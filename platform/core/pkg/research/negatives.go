package research

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// NegativeCause is the closed failure vocabulary. Negative results are data:
// every value here is admissible and must never be collapsed into "failed".
type NegativeCause string

const (
	CauseSimulation   NegativeCause = "simulation_error"
	CauseHardware     NegativeCause = "hardware_error"
	CauseBudget       NegativeCause = "budget_denied"
	CauseAdmission    NegativeCause = "admission_refused"
	CauseInconclusive NegativeCause = "inconclusive"
	CauseContested    NegativeCause = "contested_claim"
	CauseRetracted    NegativeCause = "retracted_claim"
	CauseOther        NegativeCause = "other"
)

var validCauses = map[NegativeCause]bool{
	CauseSimulation: true, CauseHardware: true, CauseBudget: true,
	CauseAdmission: true, CauseInconclusive: true, CauseContested: true,
	CauseRetracted: true, CauseOther: true,
}

// NegativeResult is one typed failure/rejection atom.
type NegativeResult struct {
	ID        string        `json:"id"`
	SessionID string        `json:"session_id,omitempty"`
	JobID     string        `json:"job_id,omitempty"`
	Cause     NegativeCause `json:"cause"`
	Summary   string        `json:"summary"`
	Evidence  string        `json:"evidence,omitempty"`
	CreatedAt time.Time     `json:"created_at"`
}

// NegativeRegistry is an append-only JSONL registry. It is safe for
// concurrent appends within one process.
type NegativeRegistry struct {
	mu    sync.Mutex
	path  string
	items []NegativeResult
}

// NewNegativeRegistry loads an existing JSONL registry (or starts empty).
func NewNegativeRegistry(path string) (*NegativeRegistry, error) {
	if path == "" {
		return nil, errors.New("negative registry: path is required")
	}
	r := &NegativeRegistry{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	for _, line := range splitLines(data) {
		if len(line) == 0 {
			continue
		}
		var item NegativeResult
		if err := json.Unmarshal(line, &item); err != nil {
			return nil, fmt.Errorf("negative registry: corrupt line: %w", err)
		}
		r.items = append(r.items, item)
	}
	return r, nil
}

// Add validates and appends one atom. The ID is derived from the content when
// absent, so the same failure recorded twice is visibly identical.
func (r *NegativeRegistry) Add(item NegativeResult) (NegativeResult, error) {
	if !validCauses[item.Cause] {
		return NegativeResult{}, fmt.Errorf("negative registry: unknown cause %q", item.Cause)
	}
	if item.Summary == "" {
		return NegativeResult{}, errors.New("negative registry: summary is required")
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}
	if item.ID == "" {
		h := kcrypto.HashSHA256([]byte(string(item.Cause) + "\x00" + item.SessionID + "\x00" + item.JobID + "\x00" + item.Summary))
		item.ID = hex.EncodeToString(h[:8])
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.items {
		if existing.ID == item.ID {
			return existing, nil // idempotent
		}
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return NegativeResult{}, err
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return NegativeResult{}, err
	}
	defer f.Close()
	raw, err := json.Marshal(item)
	if err != nil {
		return NegativeResult{}, err
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		return NegativeResult{}, err
	}
	r.items = append(r.items, item)
	return item, nil
}

// List returns a copy of all atoms, optionally filtered by cause.
func (r *NegativeRegistry) List(cause NegativeCause) []NegativeResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]NegativeResult, 0, len(r.items))
	for _, item := range r.items {
		if cause == "" || item.Cause == cause {
			out = append(out, item)
		}
	}
	return out
}

// Counts returns per-cause counts.
func (r *NegativeRegistry) Counts() map[NegativeCause]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[NegativeCause]int, len(r.items))
	for _, item := range r.items {
		out[item.Cause]++
	}
	return out
}

func splitLines(data []byte) [][]byte {
	var out [][]byte
	start := 0
	for i, b := range data {
		if b == '\n' {
			out = append(out, data[start:i])
			start = i + 1
		}
	}
	if start < len(data) {
		out = append(out, data[start:])
	}
	return out
}
