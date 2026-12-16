package agents

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

const (
	PrincipalStatusActive    = "active"
	PrincipalStatusSuspended = "suspended"
	PrincipalStatusRevoked   = "revoked"

	defaultPrincipalRatePerMinute = 60
	defaultPrincipalBurst         = 20
	defaultPrincipalDailyCalls    = 10000
)

// Principal is the durable owner-bound identity behind one or more opaque
// agent tokens. Tokens never carry authority themselves: live status, scopes,
// and limits are resolved from this record on every verification.
type Principal struct {
	ID               string     `json:"principal_id"`
	Name             string     `json:"name"`
	Owner            string     `json:"owner"`
	TenantID         string     `json:"tenant_id"`
	Role             string     `json:"role"`
	Scopes           []string   `json:"scopes"`
	Status           string     `json:"status"`
	RatePerMinute    float64    `json:"rate_per_minute"`
	Burst            int        `json:"burst"`
	DailyBudgetCalls int        `json:"daily_budget_calls"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	SuspendedAt      *time.Time `json:"suspended_at,omitempty"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
}

// PrincipalCreateRequest describes a new agent principal.
type PrincipalCreateRequest struct {
	ID               string
	Name             string
	Owner            string
	TenantID         string
	Role             string
	Scopes           []string
	RatePerMinute    float64
	Burst            int
	DailyBudgetCalls int
}

// PrincipalStore persists the versioned principal table as a 0600 JSON file
// and reloads before every read/write so CLI lifecycle actions take effect
// live without a daemon restart.
type PrincipalStore struct {
	mu   sync.Mutex
	path string
	byID map[string]*Principal
}

// NewPrincipalStore loads an existing store (if path non-empty) or creates an
// empty in-memory store. Corrupt files or unsafe permissions fail closed.
func NewPrincipalStore(path string) (*PrincipalStore, error) {
	s := &PrincipalStore{path: path, byID: map[string]*Principal{}}
	if err := s.Refresh(); err != nil {
		return nil, err
	}
	return s, nil
}

func validatePrincipalScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return nil, fmt.Errorf("principal requires explicit scopes")
	}
	out := make([]string, 0, len(scopes))
	seen := map[string]bool{}
	for _, sc := range scopes {
		sc = strings.TrimSpace(sc)
		if strings.Contains(sc, "*") || !tokenScopeRe.MatchString(sc) {
			return nil, fmt.Errorf("principal scope %q refused (explicit allowlist only)", sc)
		}
		if !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	return out, nil
}

func (s *PrincipalStore) refreshLocked() error {
	if s.path == "" {
		return nil
	}
	raw, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		s.byID = map[string]*Principal{}
		return nil
	}
	if err != nil {
		return err
	}
	if st, serr := os.Stat(s.path); serr == nil && st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("agent principal store %s has unsafe permissions %o", s.path, st.Mode().Perm())
	}
	var rows []*Principal
	if err := json.Unmarshal(raw, &rows); err != nil {
		return fmt.Errorf("agent principal store corrupt: %w", err)
	}
	byID := map[string]*Principal{}
	for _, p := range rows {
		if p == nil || p.ID == "" {
			continue
		}
		if p.Status == "" {
			p.Status = PrincipalStatusActive
		}
		byID[p.ID] = p
	}
	s.byID = byID
	return nil
}

// Refresh reloads principals from disk; missing file clears to empty.
func (s *PrincipalStore) Refresh() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refreshLocked()
}

func (s *PrincipalStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	ids := make([]string, 0, len(s.byID))
	for id := range s.byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	rows := make([]*Principal, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, s.byID[id])
	}
	raw, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Create validates and persists a new active principal. Limits must be finite
// and positive; defaults are applied when zero-valued.
func (s *PrincipalStore) Create(req PrincipalCreateRequest) (*Principal, error) {
	name := strings.TrimSpace(req.Name)
	owner := strings.TrimSpace(req.Owner)
	tenant := strings.TrimSpace(req.TenantID)
	if name == "" || owner == "" || tenant == "" {
		return nil, fmt.Errorf("agent principal requires name, owner, and tenant")
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = "agent"
	}
	if role == "owner" || role == "operator" {
		return nil, fmt.Errorf("agent principal role %q is reserved", role)
	}
	if strings.ContainsAny(owner, "\n\r\t") {
		return nil, fmt.Errorf("agent principal owner contains control characters")
	}
	scopes, err := validatePrincipalScopes(req.Scopes)
	if err != nil {
		return nil, err
	}
	rate := req.RatePerMinute
	if rate == 0 {
		rate = defaultPrincipalRatePerMinute
	}
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate <= 0 || rate > 100000 {
		return nil, fmt.Errorf("agent principal rate_per_minute must be in (0, 100000]")
	}
	burst := req.Burst
	if burst == 0 {
		burst = defaultPrincipalBurst
	}
	if burst < 0 || burst > 100000 {
		return nil, fmt.Errorf("agent principal burst must be in [1, 100000]")
	}
	daily := req.DailyBudgetCalls
	if daily == 0 {
		daily = defaultPrincipalDailyCalls
	}
	if daily < 0 || daily > 100000000 {
		return nil, fmt.Errorf("agent principal daily_budget_calls must be in [1, 100000000]")
	}
	now := time.Now().UTC()
	p := &Principal{
		ID:   "agp_" + kcrypto.HexEncode(kcrypto.RandomBytes(12)),
		Name: name, Owner: owner, TenantID: tenant, Role: role,
		Scopes: scopes, Status: PrincipalStatusActive,
		RatePerMinute: rate, Burst: burst, DailyBudgetCalls: daily,
		CreatedAt: now, UpdatedAt: now,
	}
	if strings.TrimSpace(req.ID) != "" {
		p.ID = strings.TrimSpace(req.ID)
		if strings.ContainsAny(p.ID, "/\\ \t\r\n") {
			return nil, fmt.Errorf("agent principal id contains unsafe characters")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(); err != nil {
		return nil, err
	}
	if _, exists := s.byID[p.ID]; exists {
		return nil, fmt.Errorf("agent principal %q already exists", p.ID)
	}
	s.byID[p.ID] = p
	if err := s.saveLocked(); err != nil {
		delete(s.byID, p.ID)
		return nil, err
	}
	cp := *p
	cp.Scopes = append([]string{}, p.Scopes...)
	return &cp, nil
}

// Get returns a fresh copy of one principal or an error when absent.
func (s *PrincipalStore) Get(id string) (*Principal, error) {
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(); err != nil {
		return nil, err
	}
	p, ok := s.byID[id]
	if !ok {
		return nil, fmt.Errorf("agent principal %q not found", id)
	}
	cp := *p
	cp.Scopes = append([]string{}, p.Scopes...)
	return &cp, nil
}

// List returns all principals sorted by id.
func (s *PrincipalStore) List() ([]Principal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(s.byID))
	for id := range s.byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Principal, 0, len(ids))
	for _, id := range ids {
		cp := *s.byID[id]
		cp.Scopes = append([]string{}, cp.Scopes...)
		out = append(out, cp)
	}
	return out, nil
}

// Suspend marks an active principal suspended; its tokens stop verifying
// immediately. Revoked principals cannot be resumed.
func (s *PrincipalStore) Suspend(id string) error {
	return s.setStatus(id, PrincipalStatusSuspended)
}

// Resume returns a suspended principal to active. Revoked is terminal.
func (s *PrincipalStore) Resume(id string) error {
	return s.setStatus(id, PrincipalStatusActive)
}

// Revoke permanently disables a principal; it cannot be resumed.
func (s *PrincipalStore) Revoke(id string) error {
	return s.setStatus(id, PrincipalStatusRevoked)
}

func (s *PrincipalStore) setStatus(id, status string) error {
	id = strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(); err != nil {
		return err
	}
	p, ok := s.byID[id]
	if !ok {
		return fmt.Errorf("agent principal %q not found", id)
	}
	now := time.Now().UTC()
	switch status {
	case PrincipalStatusSuspended:
		if p.Status == PrincipalStatusRevoked {
			return fmt.Errorf("agent principal %q is revoked: terminal state", id)
		}
		if p.Status != PrincipalStatusSuspended {
			p.Status = PrincipalStatusSuspended
			p.SuspendedAt = &now
			p.UpdatedAt = now
		}
	case PrincipalStatusActive:
		if p.Status == PrincipalStatusRevoked {
			return fmt.Errorf("agent principal %q is revoked: cannot resume", id)
		}
		if p.Status != PrincipalStatusActive {
			p.Status = PrincipalStatusActive
			p.SuspendedAt = nil
			p.UpdatedAt = now
		}
	case PrincipalStatusRevoked:
		if p.Status != PrincipalStatusRevoked {
			p.Status = PrincipalStatusRevoked
			p.RevokedAt = &now
			p.UpdatedAt = now
		}
	default:
		return fmt.Errorf("unknown principal status %q", status)
	}
	return s.saveLocked()
}

// EffectiveScopesToVerify returns the copy of token scopes permitted by the
// principal, or false when the intersection is empty or the principal cannot
// currently authenticate tokens.
func (p *Principal) EffectiveScopesToVerify(tokenScopes []string) ([]string, bool) {
	if p == nil || p.Status != PrincipalStatusActive {
		return nil, false
	}
	allowed := map[string]bool{}
	for _, sc := range p.Scopes {
		allowed[sc] = true
	}
	out := make([]string, 0, len(tokenScopes))
	for _, sc := range tokenScopes {
		if allowed[sc] {
			out = append(out, sc)
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// PrincipalGate enforces per-principal token-bucket request rate and UTC-day
// call budget. It is process-local by design (matching the existing limiter
// rail); budgets reset at UTC midnight and revocation is authoritative via
// the principal store before this gate is consulted.
type PrincipalGate struct {
	mu      sync.Mutex
	buckets map[string]*principalBucket
	daily   map[string]*principalDaily
	now     func() time.Time
}

type principalBucket struct {
	tokens float64
	last   time.Time
}

type principalDaily struct {
	day   string
	count int
}

func NewPrincipalGate() *PrincipalGate {
	return &PrincipalGate{
		buckets: map[string]*principalBucket{},
		daily:   map[string]*principalDaily{},
		now:     func() time.Time { return time.Now().UTC() },
	}
}

// Allow consumes one request from the principal's rate bucket and daily call
// budget. Denials do not consume quota and return a machine reason.
func (g *PrincipalGate) Allow(p *Principal, now time.Time) (bool, string) {
	if g == nil || p == nil {
		return false, "principal_required"
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rate := p.RatePerMinute
	if rate <= 0 {
		rate = defaultPrincipalRatePerMinute
	}
	burst := p.Burst
	if burst <= 0 {
		burst = defaultPrincipalBurst
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	day := now.UTC().Format("2006-01-02")
	if p.DailyBudgetCalls > 0 {
		d := g.daily[p.ID]
		if d == nil || d.day != day {
			d = &principalDaily{day: day}
			g.daily[p.ID] = d
		}
		if d.count >= p.DailyBudgetCalls {
			return false, "daily_budget_exceeded"
		}
		b := g.buckets[p.ID]
		if b == nil {
			b = &principalBucket{tokens: float64(burst), last: now}
			g.buckets[p.ID] = b
		}
		elapsed := now.Sub(b.last).Seconds()
		if elapsed > 0 {
			b.tokens += elapsed * rate / 60.0
			if b.tokens > float64(burst) {
				b.tokens = float64(burst)
			}
			b.last = now
		}
		if b.tokens < 1.0 {
			return false, "rate_limited"
		}
		b.tokens -= 1.0
		d.count++
		return true, ""
	}
	return false, "daily_budget_exceeded"
}
