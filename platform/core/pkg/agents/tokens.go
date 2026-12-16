package agents

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// OpaqueToken is the stored (hashed-only) form of a scoped agent bearer.
// The plaintext token is returned once at issuance and never persisted.
type OpaqueToken struct {
	ID          string     `json:"id"`
	TokenHash   string     `json:"token_hash"`
	Subject     string     `json:"subject"`
	TenantID    string     `json:"tenant_id"`
	Role        string     `json:"role"`
	Scopes      []string   `json:"scopes"`
	PrincipalID string     `json:"principal_id,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
}

// OpaqueTokenStore issues/validates/revokes server-side hashed opaque tokens
// with TTL and explicit scopes (PQC policy: no wildcard god-mode in prod).
type OpaqueTokenStore struct {
	mu           sync.Mutex
	path         string
	byHash       map[string]*OpaqueToken
	byID         map[string]*OpaqueToken
	principals   *PrincipalStore
	requirePrinc bool
}

var tokenScopeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9:._-]{1,63}$`)

// NewOpaqueTokenStore loads an existing store (if path non-empty) or creates
// an in-memory store. Invalid/corrupt files fail closed.
func NewOpaqueTokenStore(path string) (*OpaqueTokenStore, error) {
	s := &OpaqueTokenStore{path: path, byHash: map[string]*OpaqueToken{}, byID: map[string]*OpaqueToken{}}
	if path == "" {
		return s, nil
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if st, serr := os.Stat(path); serr == nil && st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("opaque token store %s has unsafe permissions %o", path, st.Mode().Perm())
	}
	var rows []*OpaqueToken
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("opaque token store corrupt: %w", err)
	}
	for _, r := range rows {
		if r == nil || r.ID == "" || r.TokenHash == "" {
			continue
		}
		s.byHash[r.TokenHash] = r
		s.byID[r.ID] = r
	}
	return s, nil
}

func (s *OpaqueTokenStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	rows := make([]*OpaqueToken, 0, len(s.byID))
	for _, r := range s.byID {
		rows = append(rows, r)
	}
	raw, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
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

// SetPrincipals attaches the principal table used to validate linked tokens.
func (s *OpaqueTokenStore) SetPrincipals(p *PrincipalStore) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.principals = p
	s.mu.Unlock()
}

// SetRequirePrincipal refuses unlinked tokens when enabled (production
// hardening). Default false keeps legacy unlinked tokens readable during
// migration; new tokens should always carry a principal_id.
func (s *OpaqueTokenStore) SetRequirePrincipal(require bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.requirePrinc = require
	s.mu.Unlock()
}

func (s *OpaqueTokenStore) getPrincipals() *PrincipalStore {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.principals
}

func (s *OpaqueTokenStore) requiresPrincipal() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requirePrinc
}

// Refresh reloads the persisted token store so a CLI-issued or revoked token
// takes effect without restarting the daemon. Missing file clears to empty.
func (s *OpaqueTokenStore) Refresh() error {
	if s.path == "" {
		return nil
	}
	raw, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		s.mu.Lock()
		s.byHash = map[string]*OpaqueToken{}
		s.byID = map[string]*OpaqueToken{}
		s.mu.Unlock()
		return nil
	}
	if err != nil {
		return err
	}
	if st, serr := os.Stat(s.path); serr == nil && st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("opaque token store %s has unsafe permissions %o", s.path, st.Mode().Perm())
	}
	var rows []*OpaqueToken
	if err := json.Unmarshal(raw, &rows); err != nil {
		return fmt.Errorf("opaque token store corrupt: %w", err)
	}
	byHash := map[string]*OpaqueToken{}
	byID := map[string]*OpaqueToken{}
	for _, r := range rows {
		if r == nil || r.ID == "" || r.TokenHash == "" {
			continue
		}
		byHash[r.TokenHash] = r
		byID[r.ID] = r
	}
	s.mu.Lock()
	s.byHash = byHash
	s.byID = byID
	s.mu.Unlock()
	return nil
}

// List returns token metadata (never plaintext or hashes).
type OpaqueTokenMeta struct {
	ID          string     `json:"token_id"`
	Subject     string     `json:"subject"`
	TenantID    string     `json:"tenant_id"`
	Role        string     `json:"role"`
	Scopes      []string   `json:"scopes"`
	PrincipalID string     `json:"principal_id,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
}

func (s *OpaqueTokenStore) List() []OpaqueTokenMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]OpaqueTokenMeta, 0, len(s.byID))
	for _, r := range s.byID {
		out = append(out, OpaqueTokenMeta{ID: r.ID, Subject: r.Subject, TenantID: r.TenantID,
			Role: r.Role, Scopes: append([]string{}, r.Scopes...), PrincipalID: r.PrincipalID,
			CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, RevokedAt: r.RevokedAt})
	}
	return out
}

// IssueFromStore is the CLI/persistence entrypoint used by `kubonad agent-token`.
func (s *OpaqueTokenStore) IssuePersisted(req IssueRequest) (string, *OpaqueToken, error) {
	if err := s.Refresh(); err != nil {
		return "", nil, err
	}
	plain, rec, err := s.Issue(req)
	if err != nil {
		return "", nil, err
	}
	return plain, rec, nil
}

// RevokeByID refreshes from disk first so a concurrently issued token is not
// lost when saving the revocation.
func (s *OpaqueTokenStore) RevokeByID(id string) error {
	if err := s.Refresh(); err != nil {
		return err
	}
	return s.Revoke(id)
}

// IssueRequest describes a scoped agent token.
type IssueRequest struct {
	Subject     string
	TenantID    string
	Role        string
	Scopes      []string
	TTL         time.Duration
	PrincipalID string
}

// Issue mints a token, stores only its SHA-256 hash, and returns plaintext
// once. Wildcard scopes are always refused.
func (s *OpaqueTokenStore) Issue(req IssueRequest) (string, *OpaqueToken, error) {
	req.PrincipalID = strings.TrimSpace(req.PrincipalID)
	if req.PrincipalID == "" && s.requiresPrincipal() {
		return "", nil, fmt.Errorf("opaque token requires principal_id (unlinked tokens refused)")
	}
	if req.TTL <= 0 || req.TTL > 24*time.Hour {
		return "", nil, fmt.Errorf("opaque token TTL must be within (0, 24h]")
	}
	if len(req.Scopes) == 0 {
		return "", nil, fmt.Errorf("opaque token requires explicit scopes")
	}
	scopes := make([]string, 0, len(req.Scopes))
	for _, sc := range req.Scopes {
		sc = strings.TrimSpace(sc)
		if strings.Contains(sc, "*") || !tokenScopeRe.MatchString(sc) {
			return "", nil, fmt.Errorf("opaque token scope %q refused (explicit allowlist only)", sc)
		}
		scopes = append(scopes, sc)
	}
	role := strings.TrimSpace(req.Role)
	subject := strings.TrimSpace(req.Subject)
	tenant := strings.TrimSpace(req.TenantID)
	if req.PrincipalID != "" {
		ps := s.getPrincipals()
		if ps == nil {
			return "", nil, fmt.Errorf("principal store required for linked token")
		}
		p, perr := ps.Get(req.PrincipalID)
		if perr != nil {
			return "", nil, perr
		}
		if p.Status != PrincipalStatusActive {
			return "", nil, fmt.Errorf("agent principal %q is %s: token issuance refused", p.ID, p.Status)
		}
		if tenant == "" {
			tenant = p.TenantID
		}
		if tenant != p.TenantID {
			return "", nil, fmt.Errorf("token tenant %q does not match principal tenant %q", tenant, p.TenantID)
		}
		if subject == "" {
			subject = p.Name
		}
		if role == "" {
			role = p.Role
		} else if role != p.Role {
			return "", nil, fmt.Errorf("token role %q must match principal role %q", role, p.Role)
		}
		allowed := map[string]bool{}
		for _, sc := range p.Scopes {
			allowed[sc] = true
		}
		for _, sc := range scopes {
			if !allowed[sc] {
				return "", nil, fmt.Errorf("scope %q is outside principal %q envelope", sc, p.ID)
			}
		}
	}
	if subject == "" || tenant == "" {
		return "", nil, fmt.Errorf("opaque token requires subject and tenant")
	}
	plain := "kbt_" + base64.RawURLEncoding.EncodeToString(kcrypto.RandomBytes(32))
	hash := kcrypto.HashSHA256([]byte(plain))
	now := time.Now().UTC()
	rec := &OpaqueToken{
		ID:        "agt_" + kcrypto.HexEncode(kcrypto.RandomBytes(12)),
		TokenHash: kcrypto.HexEncode(hash[:]), Subject: subject, TenantID: tenant,
		Role: role, Scopes: scopes, PrincipalID: req.PrincipalID,
		CreatedAt: now, ExpiresAt: now.Add(req.TTL),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byHash[rec.TokenHash] = rec
	s.byID[rec.ID] = rec
	if err := s.saveLocked(); err != nil {
		delete(s.byHash, rec.TokenHash)
		delete(s.byID, rec.ID)
		return "", nil, err
	}
	cp := *rec
	cp.Scopes = append([]string{}, rec.Scopes...)
	return plain, &cp, nil
}

// Verify looks up the presented token by hash (the raw token is never stored)
// and refuses unknown, revoked, or expired tokens.
func (s *OpaqueTokenStore) Verify(plain string) (*OpaqueToken, error) {
	if !strings.HasPrefix(plain, "kbt_") || len(plain) < 20 {
		return nil, fmt.Errorf("invalid opaque token")
	}
	h := kcrypto.HashSHA256([]byte(plain))
	sum := kcrypto.HexEncode(h[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.byHash[sum]
	if !ok || rec.RevokedAt != nil || !time.Now().UTC().Before(rec.ExpiresAt) {
		return nil, fmt.Errorf("opaque token unknown, revoked, or expired")
	}
	if rec.PrincipalID == "" {
		if s.requirePrinc {
			return nil, fmt.Errorf("opaque token is unlinked: principal required")
		}
		cp := *rec
		cp.Scopes = append([]string{}, rec.Scopes...)
		return &cp, nil
	}
	if s.principals == nil {
		return nil, fmt.Errorf("opaque token links principal %q but no principal store is configured", rec.PrincipalID)
	}
	p, perr := s.principals.Get(rec.PrincipalID)
	if perr != nil {
		return nil, fmt.Errorf("opaque token principal unavailable: %w", perr)
	}
	if p.Status != PrincipalStatusActive {
		return nil, fmt.Errorf("opaque token principal %q is %s", p.ID, p.Status)
	}
	if p.TenantID != rec.TenantID {
		return nil, fmt.Errorf("opaque token tenant differs from principal tenant")
	}
	eff, ok := p.EffectiveScopesToVerify(rec.Scopes)
	if !ok {
		return nil, fmt.Errorf("opaque token has no scopes permitted by principal %q", p.ID)
	}
	cp := *rec
	cp.Scopes = eff
	if strings.TrimSpace(p.Role) != "" {
		cp.Role = p.Role
	}
	return &cp, nil
}

// Revoke permanently disables a token by id.
func (s *OpaqueTokenStore) Revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.byID[id]
	if !ok {
		return fmt.Errorf("opaque token %q not found", id)
	}
	now := time.Now().UTC()
	rec.RevokedAt = &now
	return s.saveLocked()
}
