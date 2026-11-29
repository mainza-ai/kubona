package research

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// federatedFile is the on-disk shape.
type federatedFile struct {
	Claims []SiloClaim `json:"claims"`
	Grants []Grant     `json:"grants"`
}

// FederatedStore persists tenant claims and explicit grants.
type FederatedStore struct {
	mu   sync.Mutex
	path string
}

// NewFederatedStore opens a federated index store.
func NewFederatedStore(path string) (*FederatedStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("federated store: path is required")
	}
	return &FederatedStore{path: path}, nil
}

// FederatedStorePath is the server-owned default.
func FederatedStorePath() string { return statePath("federated.json") }

func (s *FederatedStore) load() (federatedFile, error) {
	var f federatedFile
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &f); err != nil {
			return f, err
		}
	}
	return f, nil
}

func (s *FederatedStore) write(f federatedFile) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".federated-*.json")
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

// AddClaim persists one claim. Duplicate (tenant, claim_id, hash) is idempotent.
func (s *FederatedStore) AddClaim(c SiloClaim) (SiloClaim, error) {
	if c.Tenant == "" || c.ClaimID == "" {
		return SiloClaim{}, errors.New("federated store: tenant and claim_id are required")
	}
	if c.Hash == "" {
		idx := NewFederatedIndex()
		var err error
		c, err = idx.AddClaim(c)
		if err != nil {
			return SiloClaim{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return SiloClaim{}, err
	}
	for _, existing := range f.Claims {
		if existing.Tenant == c.Tenant && existing.ClaimID == c.ClaimID && existing.Hash == c.Hash {
			return existing, nil
		}
	}
	// Store only the commitment; raw text never persists across silos.
	c.Text = ""
	f.Claims = append(f.Claims, c)
	if err := s.write(f); err != nil {
		return SiloClaim{}, err
	}
	return c, nil
}

// Grant persists one explicit grant.
func (s *FederatedStore) Grant(g Grant) error {
	if g.From == "" || g.To == "" || g.Scope == "" || g.From == g.To {
		return errors.New("federated store: invalid grant")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	for _, existing := range f.Grants {
		if existing == g {
			return nil
		}
	}
	f.Grants = append(f.Grants, g)
	return s.write(f)
}

// Check returns hashed matches visible to requester.
func (s *FederatedStore) Check(requester, scope, hash string) ([]SiloClaim, error) {
	if requester == "" || scope == "" || hash == "" {
		return nil, errors.New("federated store: requester, scope, and hash are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	grants := map[string]bool{}
	for _, g := range f.Grants {
		grants[g.From+"\x00"+g.To+"\x00"+g.Scope] = true
	}
	var out []SiloClaim
	for _, c := range f.Claims {
		visible := c.Tenant == requester || grants[c.Tenant+"\x00"+requester+"\x00"+scope]
		if visible && c.Hash == hash {
			out = append(out, SiloClaim{Tenant: c.Tenant, ClaimID: c.ClaimID, Hash: c.Hash})
		}
	}
	return out, nil
}
