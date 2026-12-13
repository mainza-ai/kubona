package tenants

// E-01: lab members and roles. The tenant row keeps the single admin key;
// members are additional Ed25519 identities with a bounded role. A member
// session is invalidated the moment the member is revoked.

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	RoleOwner      = "owner"
	RoleAdmin      = "admin"
	RoleReviewer   = "reviewer"
	RoleResearcher = "researcher"
	RoleViewer     = "viewer"
)

var ErrMemberNotFound = errors.New("tenant member not found")

type Member struct {
	ID        string `json:"member_id"`
	TenantID  string `json:"tenant_id"`
	PubkeyHex string `json:"pubkey_hex"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	InvitedBy string `json:"invited_by,omitempty"`
	CreatedAt string `json:"created_at"`
	RevokedAt string `json:"revoked_at,omitempty"`
}

func ValidRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case RoleOwner, RoleAdmin, RoleReviewer, RoleResearcher, RoleViewer:
		return true
	}
	return false
}

func (m *Manager) AddMember(tenantID, pubkeyHex, role, invitedBy string) (*Member, error) {
	tenantID = strings.TrimSpace(tenantID)
	pubkeyHex = strings.ToLower(strings.TrimSpace(pubkeyHex))
	role = strings.ToLower(strings.TrimSpace(role))
	if tenantID == "" || pubkeyHex == "" {
		return nil, fmt.Errorf("tenant_id and pubkey_hex are required")
	}
	if !ValidRole(role) {
		return nil, fmt.Errorf("role must be owner|admin|reviewer|researcher|viewer")
	}
	if _, err := m.GetTenant(tenantID); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	id := "mem_" + hex.EncodeToString(rnd[:])
	_, err := m.ledger.DB().Exec(
		`INSERT INTO tenant_members (tenant_id, member_id, pubkey_hex, role, status, invited_by, created_at)
		 VALUES (?, ?, ?, ?, 'active', ?, ?)`,
		tenantID, id, pubkeyHex, role, invitedBy, now)
	if err != nil {
		return nil, fmt.Errorf("member insert failed: %w", err)
	}
	_ = m.ledger.AppendEvent(tenantID, "tenant_member_added", map[string]any{
		"tenant_id": tenantID, "member_id": id, "pubkey_hex": pubkeyHex,
		"role": role, "invited_by": invitedBy,
	})
	return &Member{ID: id, TenantID: tenantID, PubkeyHex: pubkeyHex, Role: role,
		Status: "active", InvitedBy: invitedBy, CreatedAt: now}, nil
}

func (m *Manager) ListMembers(tenantID string) ([]Member, error) {
	rows, err := m.ledger.DB().Query(
		`SELECT tenant_id, member_id, pubkey_hex, role, status, COALESCE(invited_by, ''),
		        created_at, COALESCE(revoked_at, '')
		 FROM tenant_members WHERE tenant_id = ? ORDER BY created_at ASC`, strings.TrimSpace(tenantID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var x Member
		if err := rows.Scan(&x.TenantID, &x.ID, &x.PubkeyHex, &x.Role, &x.Status,
			&x.InvitedBy, &x.CreatedAt, &x.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (m *Manager) FindMember(tenantID, pubkeyHex string) (*Member, error) {
	var x Member
	err := m.ledger.DB().QueryRow(
		`SELECT tenant_id, member_id, pubkey_hex, role, status, COALESCE(invited_by, ''),
		        created_at, COALESCE(revoked_at, '')
		 FROM tenant_members WHERE tenant_id = ? AND lower(pubkey_hex) = lower(?) AND status = 'active'`,
		strings.TrimSpace(tenantID), strings.TrimSpace(pubkeyHex)).
		Scan(&x.TenantID, &x.ID, &x.PubkeyHex, &x.Role, &x.Status, &x.InvitedBy, &x.CreatedAt, &x.RevokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMemberNotFound
	}
	if err != nil {
		return nil, err
	}
	return &x, nil
}

// RevokeMember marks the member revoked and invalidates every auth session
// minted for that key in the tenant.
func (m *Manager) RevokeMember(tenantID, memberID string) (*Member, error) {
	var x Member
	err := m.ledger.DB().QueryRow(
		`SELECT tenant_id, member_id, pubkey_hex, role, status, COALESCE(invited_by, ''),
		        created_at, COALESCE(revoked_at, '')
		 FROM tenant_members WHERE tenant_id = ? AND member_id = ?`,
		strings.TrimSpace(tenantID), strings.TrimSpace(memberID)).
		Scan(&x.TenantID, &x.ID, &x.PubkeyHex, &x.Role, &x.Status, &x.InvitedBy, &x.CreatedAt, &x.RevokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMemberNotFound
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := m.ledger.DB().Exec(
		`UPDATE tenant_members SET status = 'revoked', revoked_at = ? WHERE tenant_id = ? AND member_id = ?`,
		now, x.TenantID, x.ID); err != nil {
		return nil, err
	}
	fp := Fingerprint(x.PubkeyHex)
	_, _ = m.ledger.DB().Exec(
		`UPDATE auth_sessions SET revoked = 1 WHERE tenant_id = ? AND pubkey_fp = ?`,
		x.TenantID, fp)
	_ = m.ledger.AppendEvent(x.TenantID, "tenant_member_revoked", map[string]any{
		"tenant_id": x.TenantID, "member_id": x.ID, "pubkey_fp": fp, "revoked_at": now,
	})
	x.Status = "revoked"
	x.RevokedAt = now
	return &x, nil
}
