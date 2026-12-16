package vault

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	ErrLeaseExpired  = errors.New("credential lease has expired")
	ErrLeaseNotFound = errors.New("credential lease not found or already consumed")
	// ErrSecretBrokerUnavailable refuses lease consumption in the durable
	// registry: no secret material is stored there. Real consumption lands
	// with the OpenBao broker (E-13); returning an empty secret as success
	// would be a lie.
	ErrSecretBrokerUnavailable = errors.New("secret broker unavailable: lease secrets are not consumable in this build")
)

type SecretLease struct {
	LeaseID   string    `json:"lease_id"`
	Scope     string    `json:"scope"`
	TenantID  string    `json:"tenant_id"`
	SessionID string    `json:"session_id,omitempty"`
	Secret    string    `json:"secret"`
	ExpiresAt time.Time `json:"expires_at"`
	Consumed  bool      `json:"consumed"`
	Revoked   bool      `json:"revoked"`
}

// VaultClient manages single-use short-lived credential leases (OpenBao sidecar pattern)
//
// Revocation durability (W2.7): the live lease map is memory-only, so a
// restart used to wipe revocations and resurrect revoked leases. Revocations
// are therefore ALSO recorded as tombstones in an append-only revocations
// file (one lease id per line) when the client is constructed with
// NewVaultClientWithPersistence. The tombstones load at boot; ConsumeLease
// and ValidateLease consult them before the live map, so a revoked lease
// stays revoked across restarts. NewVaultClient (no path) is dev/test-only:
// revocations in it do not survive restarts — documented, not silent.
type VaultClient struct {
	mu          sync.Mutex
	leases      map[string]*SecretLease
	revoked     map[string]bool
	persistPath string
	// db is the durable registry (A-01). When set it is the single source
	// of truth for issue/validate/revoke/list; the in-memory maps remain
	// the dev/test path. Secret material is never written to it.
	db *sql.DB
	// broker is the OpenBao KV-v2 secret store (E-13). Set from
	// KUBONA_OPENBAO_ADDR/TOKEN (or BAO_*) or explicitly for tests.
	broker *openBaoBroker
}

func NewVaultClient() *VaultClient {
	return &VaultClient{
		leases:  make(map[string]*SecretLease),
		revoked: make(map[string]bool),
	}
}

// NewVaultClientWithDB returns a client backed by the durable vault_leases
// table (ledger schema 26). Issue/validate/revoke read and write the table,
// so a restart neither resurrects a revoked lease nor 404s a valid one.
func NewVaultClientWithDB(db *sql.DB) *VaultClient {
	return &VaultClient{
		leases:  make(map[string]*SecretLease),
		revoked: make(map[string]bool),
		db:      db,
		broker:  newOpenBaoBrokerFromEnv(),
	}
}

// SetOpenBao configures the KV-v2 broker explicitly (tests or a host whose
// credentials arrive after construction). Empty addr/token clears it.
func (v *VaultClient) SetOpenBao(addr, token, prefix string) {
	addr = strings.TrimSpace(addr)
	token = strings.TrimSpace(token)
	if addr == "" || token == "" {
		v.mu.Lock()
		v.broker = nil
		v.mu.Unlock()
		return
	}
	if strings.TrimSpace(prefix) == "" {
		prefix = "secret/data/kubona/leases"
	}
	v.mu.Lock()
	v.broker = &openBaoBroker{
		addr: strings.TrimRight(addr, "/"), token: token,
		prefix: strings.Trim(strings.TrimSpace(prefix), "/"),
		client: &http.Client{Timeout: 5 * time.Second},
	}
	v.mu.Unlock()
}

// NewVaultClientWithPersistence returns a client whose revocations survive
// restarts via an append-only file at path (loaded at boot). A missing file
// means first boot (not an error); IO failures ARE errors (fail-closed: an
// undurable revocation must not report success). W2.20: path must be
// absolute — a CWD-relative revocations file would fork durability across
// working directories (one daemon's tombstones invisible to another's).
func NewVaultClientWithPersistence(path string) (*VaultClient, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("vault persistence requires a non-empty revocations path")
	}
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("vault persistence path must be absolute (got %q): refusing CWD-relative durability", path)
	}
	v := &VaultClient{
		leases:      make(map[string]*SecretLease),
		revoked:     make(map[string]bool),
		persistPath: path,
	}
	if err := v.loadRevocations(); err != nil {
		return nil, err
	}
	return v, nil
}

// loadRevocations reads tombstones written by earlier processes. Caller must
// hold no lock (construction-time only).
func (v *VaultClient) loadRevocations() error {
	data, err := os.ReadFile(v.persistPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("vault revocations unreadable at %s: %w", v.persistPath, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if id := strings.TrimSpace(line); id != "" {
			v.revoked[id] = true
		}
	}
	return nil
}

// appendRevocationLocked durably records one revocation. Caller holds v.mu.
func (v *VaultClient) appendRevocationLocked(leaseID string) error {
	if err := os.MkdirAll(filepath.Dir(v.persistPath), 0o700); err != nil {
		return fmt.Errorf("vault revocations dir unwritable: %w", err)
	}
	f, err := os.OpenFile(v.persistPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("vault revocations unappendable at %s: %w", v.persistPath, err)
	}
	defer f.Close()
	if _, err := f.WriteString(leaseID + "\n"); err != nil {
		return fmt.Errorf("vault revocation write failed: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("vault revocation fsync failed: %w", err)
	}
	return nil
}

// RevokedCount reports durable tombstones (introspection/testing).
func (v *VaultClient) RevokedCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.revoked)
}

// BrokerConfigured reports whether an OpenBao KV-v2 broker is configured to
// store single-use lease secrets. The durable registry never stores secret
// material, so callers that must hand a secret to a consumer require this.
func (v *VaultClient) BrokerConfigured() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.broker != nil
}

// IssueLease creates a single-use credential lease with strict TTL.
func (v *VaultClient) IssueLease(scope, tenantID, secretValue string, ttl time.Duration) (*SecretLease, error) {
	return v.IssueLeaseForWithSecret(scope, tenantID, "", secretValue, ttl)
}

// IssueLeaseForWithSecret creates a tenant/session-bound single-use lease and
// stores its secret in the OpenBao broker (or the dev memory registry when no
// DB is configured). A durable registry without a broker refuses a non-empty
// secret up front instead of minting a lease nobody can consume.
func (v *VaultClient) IssueLeaseForWithSecret(scope, tenantID, sessionID, secretValue string, ttl time.Duration) (*SecretLease, error) {
	if strings.TrimSpace(secretValue) != "" && v.db != nil && v.broker == nil {
		return nil, ErrSecretBrokerUnavailable
	}
	lease, err := v.IssueLeaseFor(scope, tenantID, sessionID, ttl)
	if err != nil {
		return nil, err
	}
	if v.broker != nil && strings.TrimSpace(secretValue) != "" {
		if err := v.broker.put(lease.LeaseID, secretValue); err != nil {
			// The lease row exists but has no usable secret: revoke it so it
			// cannot be consumed as an empty credential later.
			_ = v.RevokeLease(lease.LeaseID)
			return nil, fmt.Errorf("store lease secret in openbao: %w", err)
		}
	}
	if v.db == nil {
		// Dev/test memory registry only: the durable registry never holds
		// secret material (ConsumeLease refuses there).
		v.mu.Lock()
		lease.Secret = secretValue
		v.mu.Unlock()
	}
	return lease, nil
}

// IssueLeaseFor creates a lease bound to a tenant and (optionally) the
// session that requested it. In the durable registry the row is written to
// SQLite before success is reported.
func (v *VaultClient) IssueLeaseFor(scope, tenantID, sessionID string, ttl time.Duration) (*SecretLease, error) {
	if strings.TrimSpace(tenantID) == "" {
		return nil, errors.New("lease requires a tenant: refusing an unscoped credential lease")
	}

	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("failed to generate lease id: %w", err)
	}
	leaseID := fmt.Sprintf("lease_%s_%s", scope, hex.EncodeToString(b))

	now := time.Now().UTC()
	lease := &SecretLease{
		LeaseID:   leaseID,
		Scope:     scope,
		TenantID:  tenantID,
		SessionID: sessionID,
		ExpiresAt: now.Add(ttl),
		Consumed:  false,
		Revoked:   false,
	}

	if v.db != nil {
		if _, err := v.db.Exec(
			`INSERT INTO vault_leases (lease_id, tenant_id, session_id, scope, expires_at, created_at)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			leaseID, tenantID, sessionID, scope, lease.ExpiresAt, now,
		); err != nil {
			return nil, fmt.Errorf("persist lease: %w", err)
		}
		return lease, nil
	}

	v.mu.Lock()
	v.leases[leaseID] = lease
	v.mu.Unlock()
	return lease, nil
}

// ConsumeLease retrieves the credential and marks the lease as consumed (single-use)
func (v *VaultClient) ConsumeLease(leaseID string) (string, error) {
	if v.broker != nil {
		// B-07: atomically CLAIM the lease before reading the broker secret.
		// The former GET→DELETE→UPDATE order let concurrent callers each read
		// the secret; now exactly one caller claims and reads, and any broker
		// error fails closed (the lease stays burned, never double-issued).
		now := time.Now().UTC()
		if v.db != nil {
			var revoked, consumed sql.NullTime
			var expires time.Time
			err := v.db.QueryRow(`SELECT expires_at, consumed_at, revoked_at FROM vault_leases WHERE lease_id = ?`, leaseID).
				Scan(&expires, &consumed, &revoked)
			if errors.Is(err, sql.ErrNoRows) {
				return "", ErrLeaseNotFound
			}
			if err != nil {
				return "", fmt.Errorf("read lease: %w", err)
			}
			if revoked.Valid || consumed.Valid {
				return "", ErrLeaseNotFound
			}
			if now.After(expires) {
				return "", ErrLeaseExpired
			}
			res, uerr := v.db.Exec(`UPDATE vault_leases SET consumed_at = ? WHERE lease_id = ? AND consumed_at IS NULL AND revoked_at IS NULL`,
				now, leaseID)
			if uerr != nil {
				return "", fmt.Errorf("claim lease: %w", uerr)
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return "", ErrLeaseNotFound
			}
			secret, err := v.broker.consume(leaseID)
			if err != nil {
				return "", err
			}
			return secret, nil
		}
		// Memory registry path: claim under lock before broker I/O.
		v.mu.Lock()
		if v.revoked[leaseID] {
			v.mu.Unlock()
			return "", ErrLeaseNotFound
		}
		lease, exists := v.leases[leaseID]
		if !exists || lease.Consumed || lease.Revoked {
			v.mu.Unlock()
			return "", ErrLeaseNotFound
		}
		if now.After(lease.ExpiresAt) {
			delete(v.leases, leaseID)
			v.mu.Unlock()
			return "", ErrLeaseExpired
		}
		lease.Consumed = true
		delete(v.leases, leaseID)
		v.mu.Unlock()
		return v.broker.consume(leaseID)
	}
	if v.db != nil {
		// The durable registry stores no secret material: refuse explicitly
		// instead of returning an empty string as if it were a credential.
		return "", ErrSecretBrokerUnavailable
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.revoked[leaseID] {
		return "", ErrLeaseNotFound
	}
	lease, exists := v.leases[leaseID]
	if !exists || lease.Consumed || lease.Revoked {
		return "", ErrLeaseNotFound
	}

	if time.Now().UTC().After(lease.ExpiresAt) {
		delete(v.leases, leaseID)
		return "", ErrLeaseExpired
	}

	lease.Consumed = true
	secret := lease.Secret
	delete(v.leases, leaseID)
	return secret, nil
}

// RevokeLease immediately revokes an active lease. It is idempotent: revoking
// an already-revoked (or already-consumed) id re-records the tombstone and
// succeeds, so retry-after-restart converges. An empty id REFUSES
// (fail-closed). When persistence is configured, a revocation that cannot be
// made durable returns an error instead of a hollow success.
func (v *VaultClient) RevokeLease(leaseID string) error {
	if strings.TrimSpace(leaseID) == "" {
		return errors.New("refusing to revoke an empty lease id")
	}
	if v.broker != nil {
		// A revoked lease must not keep a usable secret behind it.
		v.broker.delete(strings.TrimSpace(leaseID))
	}
	if v.db != nil {
		res, err := v.db.Exec(`UPDATE vault_leases SET revoked_at = ? WHERE lease_id = ? AND revoked_at IS NULL`,
			time.Now().UTC(), leaseID)
		if err != nil {
			return fmt.Errorf("revoke lease: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("revoke lease: %w", err)
		}
		if n == 0 {
			return ErrLeaseNotFound
		}
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	if lease, exists := v.leases[leaseID]; exists {
		lease.Revoked = true
		delete(v.leases, leaseID)
	}
	v.revoked[leaseID] = true
	if v.persistPath != "" {
		if err := v.appendRevocationLocked(leaseID); err != nil {
			return err
		}
	}
	return nil
}

// ValidateLease checks if a lease is currently active and unexpired
func (v *VaultClient) ValidateLease(leaseID string) (bool, string) {
	if v.db != nil {
		lease, err := v.GetLease(leaseID)
		if err != nil {
			return false, "lease not found"
		}
		if lease.Revoked {
			return false, "lease revoked"
		}
		if lease.Consumed {
			return false, "lease consumed"
		}
		if time.Now().UTC().After(lease.ExpiresAt) {
			return false, "lease expired"
		}
		return true, "valid"
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.revoked[leaseID] {
		return false, "lease revoked"
	}
	lease, exists := v.leases[leaseID]
	if !exists {
		return false, "lease not found"
	}
	if lease.Revoked {
		return false, "lease revoked"
	}
	if lease.Consumed {
		return false, "lease consumed"
	}
	if time.Now().UTC().After(lease.ExpiresAt) {
		return false, "lease expired"
	}
	return true, "valid"
}

// GetLease resolves one lease record. In the durable registry it is the
// tenant-binding read used by the API: the handler compares TenantID with
// the authenticated caller before allowing a revoke. Missing rows are
// ErrLeaseNotFound (never a zero-value lease).
func (v *VaultClient) GetLease(leaseID string) (*SecretLease, error) {
	if v.db == nil {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.revoked[leaseID] {
			return &SecretLease{LeaseID: leaseID, Revoked: true}, nil
		}
		lease, ok := v.leases[leaseID]
		if !ok {
			return nil, ErrLeaseNotFound
		}
		cp := *lease
		return &cp, nil
	}
	var (
		lease                 SecretLease
		expires               time.Time
		revokedAt, consumedAt sql.NullTime
	)
	err := v.db.QueryRow(
		`SELECT lease_id, tenant_id, session_id, scope, expires_at, revoked_at, consumed_at
		 FROM vault_leases WHERE lease_id = ?`, leaseID,
	).Scan(&lease.LeaseID, &lease.TenantID, &lease.SessionID, &lease.Scope, &expires, &revokedAt, &consumedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrLeaseNotFound
		}
		return nil, fmt.Errorf("read lease: %w", err)
	}
	lease.ExpiresAt = expires
	lease.Revoked = revokedAt.Valid
	lease.Consumed = consumedAt.Valid
	return &lease, nil
}
