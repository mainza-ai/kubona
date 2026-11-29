package research

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// TwinRecord is the current snapshot plus the immediately previous one.
type TwinRecord struct {
	Current  TwinState  `json:"current"`
	Previous *TwinState `json:"previous,omitempty"`
}

// TwinStore persists backend calibration snapshots as one atomically-replaced
// JSON file. It is deliberately small and process-local; a database store can
// replace it without changing the API shape.
type TwinStore struct {
	mu   sync.Mutex
	path string
}

// NewTwinStore opens (or creates) a twin store at path.
func NewTwinStore(path string) (*TwinStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("twin store: path is required")
	}
	return &TwinStore{path: path}, nil
}

// TwinStorePath is the server-owned default under KUBONA_STATE_DIR.
func TwinStorePath() string {
	dir := strings.TrimSpace(os.Getenv("KUBONA_STATE_DIR"))
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".kubona")
		}
	}
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "research", "twins.json")
}

func (s *TwinStore) loadLocked() (map[string]TwinRecord, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]TwinRecord{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]TwinRecord{}
	if len(data) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *TwinStore) writeLocked(out map[string]TwinRecord) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".twins-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.path)
}

// Save records a snapshot and returns the new current/previous pair.
func (s *TwinStore) Save(state TwinState) (TwinRecord, error) {
	if state.Backend == "" || len(state.Metrics) == 0 {
		return TwinRecord{}, errors.New("twin store: backend and metrics are required")
	}
	for k, v := range state.Metrics {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return TwinRecord{}, errors.New("twin store: metric " + k + " is not finite")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadLocked()
	if err != nil {
		return TwinRecord{}, err
	}
	rec := TwinRecord{Current: state}
	if old, ok := all[state.Backend]; ok {
		prev := old.Current
		rec.Previous = &prev
	}
	all[state.Backend] = rec
	if err := s.writeLocked(all); err != nil {
		return TwinRecord{}, err
	}
	return rec, nil
}

// Get returns one backend's current/previous record.
func (s *TwinStore) Get(backend string) (TwinRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadLocked()
	if err != nil {
		return TwinRecord{}, err
	}
	rec, ok := all[backend]
	if !ok {
		return TwinRecord{}, errors.New("twin store: backend is not tracked")
	}
	return rec, nil
}

// Drift returns the maximum shared-metric relative change for a record.
func (r TwinRecord) Drift() (float64, error) {
	if r.Previous == nil {
		return 0, errors.New("twin store: no previous snapshot")
	}
	max := 0.0
	shared := 0
	for k, v := range r.Current.Metrics {
		old, ok := r.Previous.Metrics[k]
		if !ok || old == 0 {
			continue
		}
		shared++
		d := abs((v - old) / old)
		if d > max {
			max = d
		}
	}
	if shared == 0 {
		return 0, errors.New("twin store: no shared metrics")
	}
	return max, nil
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
