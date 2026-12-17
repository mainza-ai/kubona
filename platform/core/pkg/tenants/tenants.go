package tenants

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/money"
)

var (
	ErrTenantNotFound  = errors.New("tenant not found")
	ErrTenantSuspended = errors.New("tenant is suspended")
	ErrNotAdmin        = errors.New("not the tenant admin key")
	ErrActionExpired   = errors.New("admin action expired")
	ErrInvalidLevel    = errors.New("unknown autonomy level")
	ErrCeilingExceeded = errors.New("amount exceeds tenant spend ceiling")
	ErrInvalidAmount   = errors.New("spend amount must be a finite number >= 0: negative/NaN/Inf refuse")
	ErrAdminKeySet     = errors.New("admin key already set: rotation requires current admin signature")
)

// Autonomy levels. L0 observe/suggest only; L1 simulator-only auto-approved;
// L2 capped QPU with a signed mandate per job; L3 pre-approved program
// envelope with burn-rate kill-switch. New tenants default to L1.
const (
	LevelL0 = "L0"
	LevelL1 = "L1"
	LevelL2 = "L2"
	LevelL3 = "L3"
)

// DefaultCeilingUSD is the hard ceiling for a new lab tenant (Q-15 rail).
const DefaultCeilingUSD = 150.0

// DefaultTenantID is the single-operator lab present before multi-tenant use.
const DefaultTenantID = "default"

// Fingerprint returns the 16-hex-char audit identity for an admin public
// key (first 64 bits of its SHA-256). Stable per key, compact in ledger
// payloads and audit trails; not a secret (public keys are public).
func Fingerprint(pubkeyHex string) string {
	sum := kcrypto.HashSHA256([]byte(strings.ToLower(strings.TrimSpace(pubkeyHex))))
	return hex.EncodeToString(sum[:])[:16]
}

// Tenant is a lab: the billing, credential, and ceiling boundary. Members
// (Phase 4+) join tenants; agents never are tenants.
type Tenant struct {
	ID              string    `json:"id"`
	DisplayName     string    `json:"display_name"`
	AdminPubkeyHex  string    `json:"admin_pubkey_hex"`
	AutonomyLevel   string    `json:"autonomy_level"`
	SpendCeilingUSD float64   `json:"spend_ceiling_usd"`
	SpentUSD        float64   `json:"spent_usd"`
	Status          string    `json:"status"` // "active" | "suspended"
	CreatedAt       time.Time `json:"created_at"`
}

// AdminAction is a tenant-admin mutation envelope. The admin signs
// TenantID|Action|ParamsHash|Expiry over ed25519; the server verifies the
// admin key matches the tenant row and the action is unexpired. The 5-minute
// default TTL bounds replay.
type AdminAction struct {
	TenantID     string    `json:"tenant_id"`
	Action       string    `json:"action"`
	ParamsHash   string    `json:"params_hash"`
	Expiry       time.Time `json:"expiry"`
	PubkeyHex    string    `json:"pubkey_hex"`
	SignatureHex string    `json:"signature_hex"`
	// Optional dual Ed25519+ML-DSA-65 envelope over CanonicalPayload; when
	// any dual field is present, both signatures are required.
	Alg            []string                   `json:"alg,omitempty"`
	Kid            string                     `json:"kid,omitempty"`
	MLDSAPubkeyHex string                     `json:"mldsa_pubkey_hex,omitempty"`
	DualSignature  *kcrypto.SignatureEnvelope `json:"dual_signature,omitempty"`
	// ViaSession is set only by the API after it validates an httpOnly
	// lab-admin session cookie (fingerprint == tenant admin key). It is
	// never accepted from JSON (json:"-"), so a request cannot forge it.
	ViaSession bool `json:"-"`
}

// CanonicalPayload returns the deterministic bytes the admin signs.
func (a *AdminAction) CanonicalPayload() []byte {
	return []byte(fmt.Sprintf("%s|%s|%s|%s",
		a.TenantID, a.Action, a.ParamsHash, a.Expiry.UTC().Format("2006-01-02T15:04:05Z")))
}

// ParamsHashOf hashes action parameters so the signature binds them.
func ParamsHashOf(params any) (string, error) {
	data, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	sum := kcrypto.HashSHA256(data)
	return hex.EncodeToString(sum[:]), nil
}

type Manager struct {
	ledger *ledger.Ledger
	signer kcrypto.Ed25519PrivateKey
}

func NewManager(l *ledger.Ledger) *Manager {
	return &Manager{ledger: l}
}

// SetSigner configures the Ed25519 signing key used for commit-class ledger
// events emitted by the tenant manager (grant_issued, grant_revoked — D-01).
func (m *Manager) SetSigner(priv kcrypto.Ed25519PrivateKey) {
	if len(priv) == kcrypto.Ed25519PrivateKeySize {
		m.signer = priv
	}
}

func validLevel(level string) bool {
	return level == LevelL0 || level == LevelL1 || level == LevelL2 || level == LevelL3
}

func validTenantID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// CreateTenant registers a lab tenant at L1 with the default ceiling.
func (m *Manager) CreateTenant(id, displayName string) (*Tenant, error) {
	if !validTenantID(id) {
		return nil, fmt.Errorf("invalid tenant id %q", id)
	}
	t := &Tenant{
		ID:              id,
		DisplayName:     displayName,
		AdminPubkeyHex:  "",
		AutonomyLevel:   LevelL1,
		SpendCeilingUSD: DefaultCeilingUSD,
		Status:          "active",
		CreatedAt:       time.Now().UTC(),
	}
	ceilingMicro, cerr := money.FromUSD(t.SpendCeilingUSD)
	if cerr != nil {
		return nil, fmt.Errorf("tenant ceiling: %w", cerr)
	}
	_, err := m.ledger.DB().Exec(
		`INSERT INTO tenants (id, display_name, admin_pubkey_hex, autonomy_level, spend_ceiling_micro_usd, spent_micro_usd, status, created_at) VALUES (?, ?, ?, ?, ?, 0, ?, ?)`,
		t.ID, t.DisplayName, t.AdminPubkeyHex, t.AutonomyLevel, int64(ceilingMicro), t.Status, t.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create tenant: %w", err)
	}
	m.ledger.AppendEvent(id, "tenant_created", t)
	return t, nil
}

// validateAdminPubkeyHex validates a hex-encoded Ed25519 admin public key.
func validateAdminPubkeyHex(pubkeyHex string) (string, error) {
	pubkeyHex = strings.TrimSpace(pubkeyHex)
	rawPub, err := hex.DecodeString(pubkeyHex)
	if err != nil || len(rawPub) != kcrypto.Ed25519PublicKeySize {
		return "", fmt.Errorf("invalid pubkey hex: expected %d-byte Ed25519 public key", kcrypto.Ed25519PublicKeySize)
	}
	return pubkeyHex, nil
}

// CreateTenantWithAdmin registers a lab tenant and its first admin public key
// in one atomic INSERT. Bootstrap never leaves an orphan lab with an empty
// admin key; rotation after creation still requires the current admin's
// signed action through SetAdminKey.
func (m *Manager) CreateTenantWithAdmin(id, displayName, adminPubkeyHex string) (*Tenant, error) {
	if !validTenantID(id) {
		return nil, fmt.Errorf("invalid tenant id %q", id)
	}
	adminPubkeyHex, err := validateAdminPubkeyHex(adminPubkeyHex)
	if err != nil {
		return nil, err
	}
	t := &Tenant{
		ID:              id,
		DisplayName:     displayName,
		AdminPubkeyHex:  adminPubkeyHex,
		AutonomyLevel:   LevelL1,
		SpendCeilingUSD: DefaultCeilingUSD,
		Status:          "active",
		CreatedAt:       time.Now().UTC(),
	}
	ceilingMicro, cerr := money.FromUSD(t.SpendCeilingUSD)
	if cerr != nil {
		return nil, fmt.Errorf("tenant ceiling: %w", cerr)
	}
	_, err = m.ledger.DB().Exec(
		`INSERT INTO tenants (id, display_name, admin_pubkey_hex, autonomy_level, spend_ceiling_micro_usd, spent_micro_usd, status, created_at) VALUES (?, ?, ?, ?, ?, 0, ?, ?)`,
		t.ID, t.DisplayName, t.AdminPubkeyHex, t.AutonomyLevel, int64(ceilingMicro), t.Status, t.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create tenant: %w", err)
	}
	m.ledger.AppendEvent(id, "tenant_created", t)
	m.ledger.AppendEvent(id, "tenant_admin_bootstrapped", map[string]string{
		"tenant_id": id, "admin_pubkey_hex": adminPubkeyHex, "admin_fp": Fingerprint(adminPubkeyHex),
	})
	return t, nil
}

// GetTenant loads a tenant by id.
func (m *Manager) GetTenant(id string) (*Tenant, error) {
	row := m.ledger.DB().QueryRow(
		`SELECT id, display_name, admin_pubkey_hex, autonomy_level, spend_ceiling_micro_usd, spent_micro_usd, status, created_at FROM tenants WHERE id = ?`, id)
	t, err := scanTenant(row)
	if err != nil {
		return nil, ErrTenantNotFound
	}
	return t, nil
}

// verifyAdmin checks the action envelope against the tenant's admin key.
func (m *Manager) verifyAdmin(action *AdminAction) (*Tenant, error) {
	t, err := m.GetTenant(action.TenantID)
	if err != nil {
		return nil, err
	}
	// Q-33: suspension freezes spend-affecting actions, but the lab admin
	// keeps the two recovery actions — reactivation and key rotation
	// (a kill-switch that bricks recovery, e.g. after a key compromise,
	// is a trap, not a control). Everything else refuses while suspended.
	if t.Status != "active" && action.Action != "set_status" && action.Action != "set_admin_key" {
		return nil, ErrTenantSuspended
	}
	if action.ViaSession {
		// The API already proved the cookie belongs to this tenant's admin
		// key (fingerprint match) and passed CSRF. Do not require a second
		// client-held signature: the session is the identity.
		return t, nil
	}
	if t.AdminPubkeyHex == "" || !strings.EqualFold(t.AdminPubkeyHex, action.PubkeyHex) {
		return nil, ErrNotAdmin
	}
	if time.Now().UTC().After(action.Expiry) {
		return nil, ErrActionExpired
	}
	pubBytes, err := hex.DecodeString(action.PubkeyHex)
	if err != nil || len(pubBytes) != kcrypto.Ed25519PublicKeySize {
		return nil, fmt.Errorf("invalid admin public key")
	}
	sigBytes, err := hex.DecodeString(action.SignatureHex)
	if err != nil || len(sigBytes) != kcrypto.Ed25519SignatureSize {
		return nil, fmt.Errorf("invalid admin signature format")
	}
	if !kcrypto.Ed25519Verify(kcrypto.Ed25519PublicKey(pubBytes), action.CanonicalPayload(), sigBytes) {
		return nil, fmt.Errorf("admin signature verification failed")
	}
	if err := verifyAdminDual(action, pubBytes); err != nil {
		return nil, err
	}
	switch action.Action {
	case "refund_spend", "session_refund_spend", "set_admin_key", "set_ceiling", "set_status", "revoke_autonomy", "grant_autonomy":
		if err := m.recordAdminActionReplay(action); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// recordAdminActionReplay enforces single-use on signed AdminAction envelopes
// within their TTL window so captured signed mutations (e.g. RefundSpend)
// cannot be replayed.
func (m *Manager) recordAdminActionReplay(action *AdminAction) error {
	if m.ledger == nil || m.ledger.DB() == nil {
		return nil
	}
	db := m.ledger.DB()
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS admin_action_replays (
		sig_hash TEXT PRIMARY KEY,
		expires_at TEXT NOT NULL
	)`)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.Exec(`DELETE FROM admin_action_replays WHERE expires_at < ?`, nowStr)
	sum := kcrypto.HashSHA256([]byte(strings.Join([]string{
		action.TenantID, action.Action, action.ParamsHash,
		action.Expiry.UTC().Format(time.RFC3339), strings.ToLower(strings.TrimSpace(action.SignatureHex)),
	}, "|")))
	res, err := db.Exec(
		`INSERT OR IGNORE INTO admin_action_replays (sig_hash, expires_at) VALUES (?, ?)`,
		hex.EncodeToString(sum[:]), action.Expiry.UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("admin replay guard failed: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("admin action replay detected: refused")
	}
	return nil
}

// VerifyAdminAction fully verifies an admin envelope (tenant match, active
// status, admin-key match, expiry, Ed25519 signature). Use it for any
// admin-gated action that does not fit the built-in mutators (e.g. grant
// revocation), after binding the envelope to the mutation parameters.
func (m *Manager) VerifyAdminAction(action *AdminAction) (*Tenant, error) {
	return m.verifyAdmin(action)
}

// SetAdminKey bootstraps (first write when empty) or rotates (current-admin
// signed) the tenant admin key.
func (m *Manager) SetAdminKey(tenantID, newPubkeyHex string, action *AdminAction) (*Tenant, error) {
	t, err := m.GetTenant(tenantID)
	if err != nil {
		return nil, err
	}
	newPubkeyHex, err = validateAdminPubkeyHex(newPubkeyHex)
	if err != nil {
		return nil, err
	}
	if t.AdminPubkeyHex == "" {
		// Bootstrap: atomic first-write-wins, sealed in the ledger.
		res, err := m.ledger.DB().Exec(`UPDATE tenants SET admin_pubkey_hex = ? WHERE id = ? AND admin_pubkey_hex = ''`, newPubkeyHex, tenantID)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, ErrAdminKeySet
		}
		m.ledger.AppendEvent(tenantID, "tenant_admin_bootstrapped", map[string]string{"tenant_id": tenantID, "admin_pubkey_hex": newPubkeyHex, "admin_fp": Fingerprint(newPubkeyHex)})
		return m.GetTenant(tenantID)
	}
	if action == nil {
		return nil, ErrAdminKeySet
	}
	if _, err := m.verifyAdmin(action); err != nil {
		return nil, err
	}
	tx, err := m.ledger.DB().Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE tenants SET admin_pubkey_hex = ? WHERE id = ?`, newPubkeyHex, tenantID); err != nil {
		return nil, err
	}
	// Revoke all existing auth_sessions minted under the rotated-out admin key.
	_, _ = tx.Exec(`UPDATE auth_sessions SET revoked = 1 WHERE tenant_id = ?`, tenantID)
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	m.ledger.AppendEvent(tenantID, "tenant_admin_rotated", map[string]string{"tenant_id": tenantID, "admin_fp": Fingerprint(action.PubkeyHex)})
	return m.GetTenant(tenantID)
}

// SetInitialCeiling applies a provisioning-time spend ceiling before an admin
// key is bound (caller is responsible for checking operator authority when
// ceilingUSD exceeds DefaultCeilingUSD).
func (m *Manager) SetInitialCeiling(tenantID string, ceilingUSD float64) (*Tenant, error) {
	if ceilingUSD <= 0 {
		return nil, fmt.Errorf("ceiling must be positive")
	}
	ceilingMicro, cerr := money.FromUSD(ceilingUSD)
	if cerr != nil {
		return nil, fmt.Errorf("ceiling: %w", cerr)
	}
	if _, err := m.ledger.DB().Exec(`UPDATE tenants SET spend_ceiling_micro_usd = ? WHERE id = ?`, int64(ceilingMicro), tenantID); err != nil {
		return nil, err
	}
	m.ledger.AppendEvent(tenantID, "tenant_ceiling_initialized", map[string]any{"tenant_id": tenantID, "spend_ceiling_usd": ceilingUSD})
	return m.GetTenant(tenantID)
}

// SetCeiling changes the tenant spend ceiling (admin-signed).
func (m *Manager) SetCeiling(action *AdminAction, ceilingUSD float64) (*Tenant, error) {
	t, err := m.verifyAdmin(action)
	if err != nil {
		return nil, err
	}
	if ceilingUSD <= 0 {
		return nil, fmt.Errorf("ceiling must be positive")
	}
	ceilingMicro, cerr := money.FromUSD(ceilingUSD)
	if cerr != nil {
		return nil, fmt.Errorf("ceiling: %w", cerr)
	}
	if _, err := m.ledger.DB().Exec(`UPDATE tenants SET spend_ceiling_micro_usd = ? WHERE id = ?`, int64(ceilingMicro), t.ID); err != nil {
		return nil, err
	}
	m.ledger.AppendEvent(t.ID, "tenant_ceiling_changed", map[string]any{"tenant_id": t.ID, "spend_ceiling_usd": ceilingUSD, "admin_fp": Fingerprint(action.PubkeyHex)})
	return m.GetTenant(t.ID)
}

// RefundSpend returns consumed spend to a lab's books (admin-signed,
// reasoned, ledger-sealed). This is the audited refund primitive:
// reservations already unwind on failure (releaseReservation), but
// CONSUMED spend (burnt LLM/QPU on a failed job) only moves here, with
// a who and a why on record. No automatic refunds exist by design — an
// auto-refund on failure would pay agents to fail (the policy stays
// operator-side; the mechanism is what this provides). Over-refund
// refuses with the same epsilon discipline as ReleaseSpend; empty
// reasons refuse (an unexplained money movement is a hole, not a refund).
func (m *Manager) RefundSpend(action *AdminAction, tenantID string, amountUSD float64, reason string) (*Tenant, error) {
	t, err := m.verifyAdmin(action)
	if err != nil {
		return nil, err
	}
	if tenantID != t.ID {
		return nil, fmt.Errorf("refund tenant %q does not match envelope tenant %q: refusing cross-tenant refund", tenantID, t.ID)
	}
	if err := validAmount(amountUSD); err != nil {
		return nil, err
	}
	if amountUSD == 0 {
		return nil, fmt.Errorf("zero refund refused: use an explicit amount or skip the call")
	}
	if reason == "" {
		return nil, fmt.Errorf("refund needs a reason: unexplained money movement refused")
	}
	amountMicro, cerr := money.FromUSD(amountUSD)
	if cerr != nil {
		return nil, ErrInvalidAmount
	}
	res, err := m.ledger.DB().Exec(
		`UPDATE tenants SET spent_micro_usd = spent_micro_usd - ? WHERE id = ? AND spent_micro_usd >= ?`,
		int64(amountMicro), tenantID, int64(amountMicro))
	if err != nil {
		return nil, fmt.Errorf("spend refund failed: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("spend refund failed: %w", err)
	}
	if n != 1 {
		m.ledger.AppendEvent(tenantID, "spend_refund_refused", map[string]any{
			"tenant_id": tenantID, "amount_usd": amountUSD, "reason": reason, "admin_fp": Fingerprint(action.PubkeyHex)})
		return nil, fmt.Errorf("refund of %.6f exceeds recorded spend: refusing (no negative books)", amountUSD)
	}
	m.ledger.AppendEvent(tenantID, "tenant_spend_refunded", map[string]any{
		"tenant_id": tenantID, "amount_usd": amountUSD, "reason": reason, "admin_fp": Fingerprint(action.PubkeyHex)})
	return m.GetTenant(tenantID)
}

// GrantAutonomy moves a tenant to a new level (admin-signed, ledger-sealed).
func (m *Manager) GrantAutonomy(action *AdminAction, level string) (*Tenant, error) {
	t, err := m.verifyAdmin(action)
	if err != nil {
		return nil, err
	}
	if !validLevel(level) {
		return nil, ErrInvalidLevel
	}
	from := t.AutonomyLevel
	if _, err := m.ledger.DB().Exec(`UPDATE tenants SET autonomy_level = ? WHERE id = ?`, level, t.ID); err != nil {
		return nil, err
	}
	m.ledger.AppendEvent(t.ID, "tenant_autonomy_granted", map[string]string{"tenant_id": t.ID, "from": from, "to": level, "admin_fp": Fingerprint(action.PubkeyHex)})
	return m.GetTenant(t.ID)
}

// RevokeAutonomy drops a tenant to L0 (observe/suggest only). Revocation is
// effective on next dispatch check (live, no cached grants).
func (m *Manager) RevokeAutonomy(action *AdminAction, reason string) (*Tenant, error) {
	t, err := m.verifyAdmin(action)
	if err != nil {
		return nil, err
	}
	from := t.AutonomyLevel
	if _, err := m.ledger.DB().Exec(`UPDATE tenants SET autonomy_level = ? WHERE id = ?`, LevelL0, t.ID); err != nil {
		return nil, err
	}
	m.ledger.AppendEvent(t.ID, "tenant_autonomy_revoked", map[string]string{"tenant_id": t.ID, "from": from, "reason": reason, "admin_fp": Fingerprint(action.PubkeyHex)})
	return m.GetTenant(t.ID)
}

// SetStatus flips a tenant between active and suspended (Q-33: the
// status field finally has a mutator). Suspended labs refuse spend and
// dispatch via ErrTenantSuspended, enforced live; the autonomy level is
// untouched, so reactivation restores exactly what was there. Only the
// tenant admin may suspend its own lab (self-serve kill-switch).
func (m *Manager) SetStatus(action *AdminAction, status string) (*Tenant, error) {
	t, err := m.verifyAdmin(action)
	if err != nil {
		return nil, err
	}
	if status != "active" && status != "suspended" {
		return nil, fmt.Errorf("unknown tenant status %q: want active or suspended", status)
	}
	from := t.Status
	if _, err := m.ledger.DB().Exec(`UPDATE tenants SET status = ? WHERE id = ?`, status, t.ID); err != nil {
		return nil, err
	}
	m.ledger.AppendEvent(t.ID, "tenant_status_changed", map[string]string{"tenant_id": t.ID, "from": from, "to": status, "admin_fp": Fingerprint(action.PubkeyHex)})
	return m.GetTenant(t.ID)
}

// ListTenants returns every registered lab tenant (used to build grant
// trust roots from admin keys).
func (m *Manager) ListTenants() ([]Tenant, error) {
	rows, err := m.ledger.DB().Query(
		`SELECT id, display_name, admin_pubkey_hex, autonomy_level, spend_ceiling_micro_usd, spent_micro_usd, status, created_at FROM tenants ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tenant
	for rows.Next() {
		t, err := scanTenant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// validAmount rejects negative/NaN/Inf spend (W0.7): NaN comparisons are
// all false, so an unvalidated NaN sails through every ceiling check and
// poisons spent_usd in SQL. Zero is a valid no-op probe (liveness only).
type rowScanner interface {
	Scan(dest ...any) error
}

func scanTenant(sc rowScanner) (*Tenant, error) {
	var t Tenant
	var ceilingMicro, spentMicro int64
	if err := sc.Scan(&t.ID, &t.DisplayName, &t.AdminPubkeyHex, &t.AutonomyLevel,
		&ceilingMicro, &spentMicro, &t.Status, &t.CreatedAt); err != nil {
		return nil, err
	}
	t.SpendCeilingUSD = money.MicroUSD(ceilingMicro).USD()
	t.SpentUSD = money.MicroUSD(spentMicro).USD()
	return &t, nil
}

func validAmount(amountUSD float64) error {
	if math.IsNaN(amountUSD) || math.IsInf(amountUSD, 0) || amountUSD < 0 {
		return ErrInvalidAmount
	}
	return nil
}

// CheckSpend refuses amounts above the tenant ceiling (live check at dispatch).
// Cumulative: already-reserved spend counts, so ten $14 jobs exhaust a $150
// ceiling — the ceiling is a billing boundary, not a per-job suggestion.
func (m *Manager) CheckSpend(tenantID string, amountUSD float64) error {
	if err := validAmount(amountUSD); err != nil {
		return err
	}
	t, err := m.GetTenant(tenantID)
	if err != nil {
		return err
	}
	if t.Status != "active" {
		return ErrTenantSuspended
	}
	if amountUSD > t.SpendCeilingUSD || t.SpentUSD+amountUSD > t.SpendCeilingUSD {
		return ErrCeilingExceeded
	}
	return nil
}

// ReserveSpend atomically reserves amountUSD against the tenant ceiling.
// The compare-and-set runs inside one UPDATE so concurrent dispatches cannot
// jointly overspend (no read-check-write race across workers). On success the
// reservation is sealed as a ledger event; the caller releases it when the
// job settles terminal-failed, and keeps it when the job completes (the
// authorized amount is the spend — provider true-ups are out of scope).
func (m *Manager) ReserveSpend(tenantID string, amountUSD float64) error {
	if err := validAmount(amountUSD); err != nil {
		return err
	}
	if amountUSD == 0 {
		return m.CheckSpend(tenantID, 0)
	}
	amountMicro, cerr := money.FromUSD(amountUSD)
	if cerr != nil {
		return ErrInvalidAmount
	}
	res, err := m.ledger.DB().Exec(
		`UPDATE tenants SET spent_micro_usd = spent_micro_usd + ? WHERE id = ? AND status = 'active' AND spent_micro_usd + ? <= spend_ceiling_micro_usd AND ? <= spend_ceiling_micro_usd`,
		int64(amountMicro), tenantID, int64(amountMicro), int64(amountMicro))
	if err != nil {
		return fmt.Errorf("spend reservation failed: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("spend reservation failed: %w", err)
	}
	if n == 0 {
		// Name the reason without leaking more than the refusal already does.
		if _, gerr := m.GetTenant(tenantID); gerr != nil {
			return gerr
		}
		t, _ := m.GetTenant(tenantID)
		if t.Status != "active" {
			return ErrTenantSuspended
		}
		return ErrCeilingExceeded
	}
	m.ledger.AppendEvent(tenantID, "tenant_spend_reserved", map[string]any{
		"tenant_id": tenantID, "amount_usd": amountUSD})
	return nil
}

// ReleaseSpend returns a reservation (terminal-failed jobs only). The
// compare-and-subtract runs in one UPDATE so concurrent releases cannot
// jointly drive the books negative, and an over-release — returning more
// than currently spent — refuses WITHOUT mutating (W0.7): the old
// unconditional MAX(0,...) floor silently destroyed legitimate outstanding
// reservations on a double-release. The 1e-9 epsilon and MAX(0,...) absorb
// float dust only (sub-nanodollar); real over-release refuses. The refusal
// seals a spend_release_refused audit event, so the caller bug can never
// hide. Unknown tenants refuse.
func (m *Manager) ReleaseSpend(tenantID string, amountUSD float64) error {
	if err := validAmount(amountUSD); err != nil {
		return err
	}
	if amountUSD == 0 {
		return nil
	}
	amountMicro, cerr := money.FromUSD(amountUSD)
	if cerr != nil {
		return ErrInvalidAmount
	}
	res, err := m.ledger.DB().Exec(
		`UPDATE tenants SET spent_micro_usd = spent_micro_usd - ? WHERE id = ? AND spent_micro_usd >= ?`,
		int64(amountMicro), tenantID, int64(amountMicro))
	if err != nil {
		return fmt.Errorf("spend release failed: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("spend release failed: %w", err)
	}
	if n == 1 {
		m.ledger.AppendEvent(tenantID, "tenant_spend_released", map[string]any{
			"tenant_id": tenantID, "amount_usd": amountUSD})
		return nil
	}
	if _, gerr := m.GetTenant(tenantID); gerr != nil {
		return ErrTenantNotFound
	}
	m.ledger.AppendEvent(tenantID, "spend_release_refused", map[string]any{
		"tenant_id": tenantID, "amount_usd": amountUSD,
		"reason": "release exceeds recorded spend: caller bug, books untouched",
	})
	return fmt.Errorf("spend release of %.4f exceeds recorded spend: refused, books untouched", amountUSD)
}

// VaultScope returns the per-tenant vault scope convention: provider
// credential leases for a tenant live under tenant/<id> and must never be
// issued outside it.
func VaultScope(tenantID string) string {
	return "tenant/" + tenantID
}

func adminActionDualDomain(mlPubHex string) string {
	return "kubona:admin-action-v1:" + strings.ToLower(strings.TrimSpace(mlPubHex))
}

// verifyAdminDual enforces the optional dual Ed25519+ML-DSA-65 envelope
// whenever any dual field is present; legacy Ed25519-only actions remain valid.
func verifyAdminDual(action *AdminAction, pubBytes []byte) error {
	hasAny := len(action.Alg) > 0 || action.Kid != "" || action.MLDSAPubkeyHex != "" || action.DualSignature != nil
	if !hasAny {
		return nil
	}
	if len(action.Alg) != 2 || action.Alg[0] != kcrypto.AlgEd25519 || action.Alg[1] != kcrypto.AlgMLDSA65 ||
		strings.TrimSpace(action.Kid) == "" || strings.TrimSpace(action.MLDSAPubkeyHex) == "" || action.DualSignature == nil {
		return fmt.Errorf("incomplete dual admin action metadata")
	}
	mlPub, err := kcrypto.HexDecode(action.MLDSAPubkeyHex)
	if err != nil || len(mlPub) == 0 {
		return fmt.Errorf("invalid admin action ML-DSA-65 public key")
	}
	if action.DualSignature.Domain != adminActionDualDomain(action.MLDSAPubkeyHex) || action.DualSignature.Kid != action.Kid {
		return fmt.Errorf("admin action dual signature domain/kid mismatch")
	}
	if err := kcrypto.VerifyDualEnvelopeRaw(action.DualSignature, action.CanonicalPayload(), pubBytes, mlPub); err != nil {
		return fmt.Errorf("admin action dual signature invalid: %w", err)
	}
	return nil
}
