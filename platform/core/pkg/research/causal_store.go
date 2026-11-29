package research

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// CausalStore persists named causal DAGs.
type CausalStore struct {
	mu   sync.Mutex
	path string
}

// NewCausalStore opens a causal graph store.
func NewCausalStore(path string) (*CausalStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("causal store: path is required")
	}
	return &CausalStore{path: path}, nil
}

// CausalStorePath is the server-owned default under KUBONA_STATE_DIR.
func CausalStorePath() string {
	return statePath("causal-graphs.json")
}

func (s *CausalStore) load() (map[string]CausalGraph, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]CausalGraph{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]CausalGraph{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *CausalStore) write(all map[string]CausalGraph) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".causal-*.json")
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

// Save validates and stores a graph under id.
func (s *CausalStore) Save(id string, nodes []string, edges []CauseEdge) (CausalGraph, error) {
	if strings.TrimSpace(id) == "" {
		return CausalGraph{}, errors.New("causal store: id is required")
	}
	g, err := NewCausalGraph(nodes, edges)
	if err != nil {
		return CausalGraph{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	if err != nil {
		return CausalGraph{}, err
	}
	all[id] = g
	if err := s.write(all); err != nil {
		return CausalGraph{}, err
	}
	return g, nil
}

// Get returns one graph.
func (s *CausalStore) Get(id string) (CausalGraph, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	if err != nil {
		return CausalGraph{}, err
	}
	g, ok := all[id]
	if !ok {
		return CausalGraph{}, errors.New("causal store: graph is not tracked")
	}
	return g, nil
}

// List returns sorted graph IDs.
func (s *CausalStore) List() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(all))
	for id := range all {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

func statePath(name string) string {
	dir := strings.TrimSpace(os.Getenv("KUBONA_STATE_DIR"))
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".kubona")
		}
	}
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "research", name)
}
