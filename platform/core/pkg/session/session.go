package session

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/money"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
)

// ErrInvalidAmount refuses negative/NaN/Inf spend (W0.7, mirrored from the
// tenant manager: one rule, two books).
var ErrInvalidAmount = fmt.Errorf("spend amount must be a finite number >= 0: negative/NaN/Inf refuse")

// validAmount rejects negative/NaN/Inf spend: NaN comparisons are all
// false, so an unvalidated NaN sails through every limit check.
func validAmount(amountUSD float64) error {
	if math.IsNaN(amountUSD) || math.IsInf(amountUSD, 0) || amountUSD < 0 {
		return ErrInvalidAmount
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

// scanSession reads the authoritative micro columns and projects them to the
// USD wire fields. REAL columns exist only as a compatibility projection.
func scanSession(sc rowScanner) (*Session, error) {
	var s Session
	var limitMicro, spendMicro int64
	if err := sc.Scan(&s.ID, &s.Title, &s.TenantID, &s.CreatedAt, &s.UpdatedAt,
		&s.Status, &limitMicro, &spendMicro); err != nil {
		return nil, err
	}
	s.SpendLimitUSD = money.MicroUSD(limitMicro).USD()
	s.CurrentSpendUSD = money.MicroUSD(spendMicro).USD()
	if s.TenantID == "" {
		s.TenantID = "default"
	}
	return &s, nil
}

// ErrContentMismatch is returned when expected_content CAS fails (re-read
// and retry). Handlers map it to 409.
var ErrContentMismatch = fmt.Errorf("message changed since read: expected_content mismatch (concurrent edit — re-read and retry)")

type Session struct {
	ID              string    `json:"id"`
	Title           string    `json:"title"`
	TenantID        string    `json:"tenant_id"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	Status          string    `json:"status"` // "active", "idle", "archived"
	SpendLimitUSD   float64   `json:"spend_limit_usd"`
	CurrentSpendUSD float64   `json:"current_spend_usd"`
}

type ChatMessage struct {
	ID           string           `json:"id"`
	SessionID    string           `json:"session_id"`
	Role         string           `json:"role"` // "user", "assistant", "system"
	Content      string           `json:"content"`
	ProposalJSON *json.RawMessage `json:"proposal_json,omitempty"`
	// B1: the server-minted proposal for this message. Launch names these,
	// never a client-echoed circuit. Empty when no launchable proposal was
	// minted (unpriced hardware, unknown backend, or a plain reply).
	ProposalID     string `json:"proposal_id,omitempty"`
	ProposalDigest string `json:"proposal_digest,omitempty"`
	// B5: numeric-claim citation report (verified/unverified), persisted with
	// the turn so a reloaded reply cannot lose its provenance.
	Citations *json.RawMessage `json:"citations,omitempty"`
	CreatedAt time.Time        `json:"created_at"`
	// Measured generation cost, persisted when the serving path reports it
	// (streaming usage chunks / unary timing). Nil when unknown — never estimated.
	DurationMs *int64           `json:"duration_ms,omitempty"`
	UsageJSON  *json.RawMessage `json:"usage_json,omitempty"`
	// C-08: persisted tool-call summaries so a reloaded transcript keeps its
	// tool cards; full observation data is fetched by observation_id.
	ToolCalls *json.RawMessage `json:"tool_calls,omitempty"`
	// C-09: custom agent that produced this assistant turn (empty for copilot).
	AgentID string `json:"agent_id,omitempty"`
}

type Manager struct {
	ledger *ledger.Ledger
}

// DefaultBudgetUSD is the session spend limit when none is requested.
// Single const (production bar: drift-proof shared value) — the API layer
// also uses it as the ceiling for anonymous session creation, so an
// unauthenticated caller can never mint an above-default budget.
const DefaultBudgetUSD = 100.0

func NewManager(l *ledger.Ledger) *Manager {
	return &Manager{ledger: l}
}

func (m *Manager) CreateSession(title string, spendLimitUSD float64, tenantID string) (*Session, error) {
	if spendLimitUSD <= 0 {
		spendLimitUSD = DefaultBudgetUSD // Default budget mandate
	}
	return m.createSessionInternal(title, spendLimitUSD, tenantID)
}

// CreateSessionWithLimit preserves an explicit $0.00 zero-spend cap when limit
// is non-nil (only falling back to DefaultBudgetUSD when nil/omitted).
func (m *Manager) CreateSessionWithLimit(title string, spendLimitUSD *float64, tenantID string) (*Session, error) {
	limit := DefaultBudgetUSD
	if spendLimitUSD != nil {
		if *spendLimitUSD < 0 {
			return nil, fmt.Errorf("spend_limit_usd must be >= 0")
		}
		limit = *spendLimitUSD
	}
	return m.createSessionInternal(title, limit, tenantID)
}

func (m *Manager) createSessionInternal(title string, spendLimitUSD float64, tenantID string) (*Session, error) {
	if tenantID == "" {
		tenantID = "default"
	}
	var exists string
	if err := m.ledger.DB().QueryRow(`SELECT id FROM tenants WHERE id = ?`, tenantID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("unknown tenant %q: sessions must belong to a registered lab tenant", tenantID)
	}
	s := &Session{
		ID:              uuid.New().String(),
		Title:           title,
		TenantID:        tenantID,
		CreatedAt:       time.Now().UTC(),
		UpdatedAt:       time.Now().UTC(),
		Status:          "active",
		SpendLimitUSD:   spendLimitUSD,
		CurrentSpendUSD: 0.0,
	}

	limitMicro, err := money.FromUSD(s.SpendLimitUSD)
	if err != nil {
		return nil, fmt.Errorf("session spend limit: %w", err)
	}
	query := `INSERT INTO sessions (id, title, tenant_id, created_at, updated_at, status, spend_limit_micro_usd, current_spend_micro_usd) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
	_, err = m.ledger.DB().Exec(query, s.ID, s.Title, s.TenantID, s.CreatedAt, s.UpdatedAt, s.Status, int64(limitMicro), 0)
	if err != nil {
		return nil, fmt.Errorf("failed to create session: %w", err)
	}

	m.ledger.AppendEvent(s.ID, "session_created", s)
	return s, nil
}

// EnsureSessionWithID returns the session with the exact id, creating it
// under the given tenant when absent. Used for deterministic system sessions
// (e.g. per-tenant A2A delegation) whose ids are derived, not minted.
func (m *Manager) EnsureSessionWithID(id, title string, spendLimitUSD float64, tenantID string) (*Session, error) {
	if s, err := m.GetSession(id); err == nil {
		return s, nil
	}
	if spendLimitUSD <= 0 {
		spendLimitUSD = DefaultBudgetUSD
	}
	if tenantID == "" {
		tenantID = "default"
	}
	var exists string
	if err := m.ledger.DB().QueryRow(`SELECT id FROM tenants WHERE id = ?`, tenantID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("unknown tenant %q: sessions must belong to a registered lab tenant", tenantID)
	}
	now := time.Now().UTC()
	s := &Session{
		ID:              id,
		Title:           title,
		TenantID:        tenantID,
		CreatedAt:       now,
		UpdatedAt:       now,
		Status:          "active",
		SpendLimitUSD:   spendLimitUSD,
		CurrentSpendUSD: 0.0,
	}
	limitMicro, lerr := money.FromUSD(s.SpendLimitUSD)
	if lerr != nil {
		return nil, fmt.Errorf("session spend limit: %w", lerr)
	}
	query := `INSERT INTO sessions (id, title, tenant_id, created_at, updated_at, status, spend_limit_micro_usd, current_spend_micro_usd) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
	if _, err := m.ledger.DB().Exec(query, s.ID, s.Title, s.TenantID, s.CreatedAt, s.UpdatedAt, s.Status, int64(limitMicro), 0); err != nil {
		// Lost a creation race: re-read whatever is there now.
		if existing, rerr := m.GetSession(id); rerr == nil {
			return existing, nil
		}
		return nil, fmt.Errorf("failed to create session: %w", err)
	}
	m.ledger.AppendEvent(s.ID, "session_created", s)
	return s, nil
}

func (m *Manager) GetSession(id string) (*Session, error) {
	query := `SELECT id, title, tenant_id, created_at, updated_at, status, spend_limit_micro_usd, current_spend_micro_usd FROM sessions WHERE id = ?`
	s, err := scanSession(m.ledger.DB().QueryRow(query, id))
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("session not found: %s", id)
		}
		return nil, err
	}
	return s, nil
}

func (m *Manager) ListSessions(limit int) ([]Session, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `SELECT id, title, tenant_id, created_at, updated_at, status, spend_limit_micro_usd, current_spend_micro_usd FROM sessions ORDER BY updated_at DESC LIMIT ?`
	rows, err := m.ledger.DB().Query(query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []Session
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, *s)
	}
	return sessions, nil
}

// ListSessionsByTenant is the lab-scoped list for credentialed callers
// (T-09a). Same shape as ListSessions, filtered — the public list stays
// operator/anonymous-single-lab only.
func (m *Manager) ListSessionsByTenant(tenantID string, limit int) ([]Session, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `SELECT id, title, tenant_id, created_at, updated_at, status, spend_limit_micro_usd, current_spend_micro_usd FROM sessions WHERE tenant_id = ? ORDER BY updated_at DESC LIMIT ?`
	rows, err := m.ledger.DB().Query(query, tenantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	sessions := []Session{}
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, *s)
	}
	return sessions, nil
}

// ListSessionsFiltered supports search, status filtering, and pagination
// without the legacy 50-campaign ceiling.
func (m *Manager) ListSessionsFiltered(tenantID, search, status string, limit, offset int) ([]Session, int, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	var clauses []string
	var args []any
	if strings.TrimSpace(tenantID) != "" {
		clauses = append(clauses, "tenant_id = ?")
		args = append(args, strings.TrimSpace(tenantID))
	}
	if q := strings.TrimSpace(search); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		clauses = append(clauses, "(LOWER(title) LIKE ? OR LOWER(id) LIKE ?)")
		args = append(args, like, like)
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active", "archived":
		clauses = append(clauses, "status = ?")
		args = append(args, strings.ToLower(strings.TrimSpace(status)))
	case "all":
		// no status filter
	default:
		// By default show active sessions (and legacy non-archived statuses).
		clauses = append(clauses, "status != 'archived'")
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}
	var total int
	if err := m.ledger.DB().QueryRow(`SELECT COUNT(*) FROM sessions`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	qArgs := append(append([]any{}, args...), limit, offset)
	rows, err := m.ledger.DB().Query(
		`SELECT id, title, tenant_id, created_at, updated_at, status, spend_limit_micro_usd, current_spend_micro_usd FROM sessions`+where+` ORDER BY updated_at DESC LIMIT ? OFFSET ?`,
		qArgs...,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	sessions := []Session{}
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, 0, err
		}
		sessions = append(sessions, *s)
	}
	return sessions, total, nil
}

// UpdateSession updates a session's title, spend limit, and/or status
// ("active" | "archived") and records an audited session_updated ledger event.
func (m *Manager) UpdateSession(id string, title *string, spendLimitUSD *float64, status *string) (*Session, error) {
	sess, err := m.GetSession(id)
	if err != nil {
		return nil, err
	}
	nextTitle := sess.Title
	if title != nil {
		trimmed := strings.TrimSpace(*title)
		if trimmed == "" {
			return nil, fmt.Errorf("title cannot be empty")
		}
		if len(trimmed) > 200 {
			trimmed = trimmed[:200]
		}
		nextTitle = trimmed
	}
	nextLimit := sess.SpendLimitUSD
	if spendLimitUSD != nil {
		if *spendLimitUSD < 0 || *spendLimitUSD > 100000 {
			return nil, fmt.Errorf("spend_limit_usd must be between 0 and 100000")
		}
		nextLimit = *spendLimitUSD
	}
	nextStatus := sess.Status
	if status != nil {
		st := strings.ToLower(strings.TrimSpace(*status))
		if st != "active" && st != "archived" {
			return nil, fmt.Errorf("status must be active or archived")
		}
		nextStatus = st
	}
	limitMicro, err := money.FromUSD(nextLimit)
	if err != nil {
		return nil, fmt.Errorf("session spend limit: %w", err)
	}
	now := time.Now().UTC()
	if _, err := m.ledger.DB().Exec(
		`UPDATE sessions SET title = ?, spend_limit_micro_usd = ?, status = ?, updated_at = ? WHERE id = ?`,
		nextTitle, int64(limitMicro), nextStatus, now, id,
	); err != nil {
		return nil, err
	}
	sess.Title = nextTitle
	sess.SpendLimitUSD = nextLimit
	sess.Status = nextStatus
	sess.UpdatedAt = now
	m.ledger.AppendEvent(id, "session_updated", map[string]any{
		"title":           sess.Title,
		"spend_limit_usd": sess.SpendLimitUSD,
		"status":          sess.Status,
	})
	return sess, nil
}

// CountDistinctTenants backs single-lab open mode (D-09): anonymous
// session reads are allowed only while the store holds at most one lab,
// so the gate closes exactly when multi-tenancy begins.
func (m *Manager) CountDistinctTenants() (int, error) {
	var n int
	if err := m.ledger.DB().QueryRow(`SELECT COUNT(DISTINCT tenant_id) FROM sessions`).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

func (m *Manager) AddMessage(sessionID, role, content string, proposal *json.RawMessage) (*ChatMessage, error) {
	// W2.2: fail-closed ghost refusal — the chat_messages FK is declared
	// but SQLite does not enforce it unless PRAGMA foreign_keys=ON (off
	// by default), so enforce in code: unknown sessions refuse before any
	// row, ledger event, or updated_at touch. Ghost writes never mint.
	if _, err := m.GetSession(sessionID); err != nil {
		return nil, fmt.Errorf("unknown session %q: message refused (ghost write)", sessionID)
	}
	msg := &ChatMessage{
		ID:           uuid.New().String(),
		SessionID:    sessionID,
		Role:         role,
		Content:      content,
		ProposalJSON: proposal,
		CreatedAt:    time.Now().UTC(),
	}

	var propStr sql.NullString
	if proposal != nil {
		propStr = sql.NullString{String: string(*proposal), Valid: true}
	}

	query := `INSERT INTO chat_messages (id, session_id, role, content, proposal_json, created_at, tool_calls_json) VALUES (?, ?, ?, ?, ?, ?, NULL)`
	_, err := m.ledger.DB().Exec(query, msg.ID, msg.SessionID, msg.Role, msg.Content, propStr, msg.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("failed to insert chat message: %w", err)
	}

	m.ledger.DB().Exec(`UPDATE sessions SET updated_at = ? WHERE id = ?`, msg.CreatedAt, sessionID)
	m.ledger.AppendEvent(sessionID, "chat_message_appended", msg)
	return msg, nil
}

// AttachToolCalls stores the per-message tool summaries (small: id/tool/ok/
// error, never the full observation payload).
func (m *Manager) AttachToolCalls(messageID string, calls []map[string]any) error {
	if messageID == "" {
		return nil
	}
	raw, err := json.Marshal(calls)
	if err != nil {
		return err
	}
	_, err = m.ledger.DB().Exec(`UPDATE chat_messages SET tool_calls_json = ? WHERE id = ?`, string(raw), messageID)
	return err
}

// AttachAgent records which custom agent produced a turn.
func (m *Manager) AttachAgent(messageID, agentID string) error {
	if messageID == "" || strings.TrimSpace(agentID) == "" {
		return nil
	}
	_, err := m.ledger.DB().Exec(`UPDATE chat_messages SET agent_id = ? WHERE id = ?`, strings.TrimSpace(agentID), messageID)
	return err
}

// maxTranscriptRows bounds a single session read. The LLM prompt is capped at
// 40 messages / 48k chars anyway; loading an unbounded transcript to then
// throw most of it away is pure heap pressure. Newest N are loaded and
// reversed to chronological order.
const maxTranscriptRows = 1000

func (m *Manager) GetMessages(sessionID string) ([]ChatMessage, error) {
	query := `SELECT id, session_id, role, content, proposal_json, created_at, duration_ms, usage_json, proposal_id, proposal_digest, citations_json, tool_calls_json, agent_id FROM chat_messages WHERE session_id = ? ORDER BY created_at DESC LIMIT ?`
	rows, err := m.ledger.DB().Query(query, sessionID, maxTranscriptRows)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// An empty transcript is an empty list, never a nil slice that serializes as
	// JSON null. The console contract (and every list caller) expects [].
	msgs := make([]ChatMessage, 0)
	for rows.Next() {
		var msg ChatMessage
		var propStr sql.NullString
		var durMs sql.NullInt64
		var usageStr sql.NullString
		var citationStr sql.NullString
		var toolCallsStr sql.NullString
		if err := rows.Scan(&msg.ID, &msg.SessionID, &msg.Role, &msg.Content, &propStr, &msg.CreatedAt, &durMs, &usageStr,
			&msg.ProposalID, &msg.ProposalDigest, &citationStr, &toolCallsStr, &msg.AgentID); err != nil {
			return nil, err
		}
		if citationStr.Valid {
			raw := json.RawMessage(citationStr.String)
			msg.Citations = &raw
		}
		if propStr.Valid {
			raw := json.RawMessage(propStr.String)
			msg.ProposalJSON = &raw
		}
		if durMs.Valid {
			v := durMs.Int64
			msg.DurationMs = &v
		}
		if usageStr.Valid {
			raw := json.RawMessage(usageStr.String)
			msg.UsageJSON = &raw
		}
		if toolCallsStr.Valid {
			raw := json.RawMessage(toolCallsStr.String)
			msg.ToolCalls = &raw
		}
		msgs = append(msgs, msg)
	}
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, nil
}

// ClearMessages deletes every chat message in a session (operator "clear
// chat"). The session, campaign state, and ledger history survive; the clear
// itself is sealed as a ledger event so the erasure is auditable.
func (m *Manager) ClearMessages(sessionID string) (int64, error) {
	res, err := m.ledger.DB().Exec(`DELETE FROM chat_messages WHERE session_id = ?`, sessionID)
	if err != nil {
		return 0, fmt.Errorf("failed to clear chat messages: %w", err)
	}
	n, _ := res.RowsAffected()
	m.ledger.AppendEvent(sessionID, "chat_cleared", map[string]any{"deleted": n})
	return n, nil
}

// DropTrailingAssistant deletes assistant messages after the last user
// message and returns that user message's content. Powers regenerate
// without duplicating the user turn. Returns an error when no user message
// exists to regenerate from.
func (m *Manager) DropTrailingAssistant(sessionID string) (string, error) {
	msgs, err := m.GetMessages(sessionID)
	if err != nil {
		return "", err
	}
	lastUser := -1
	for i, msg := range msgs {
		if msg.Role == "user" {
			lastUser = i
		}
	}
	if lastUser == -1 {
		return "", fmt.Errorf("no user message to regenerate from")
	}
	if _, err := m.ledger.DB().Exec(
		`DELETE FROM chat_messages WHERE session_id = ? AND role = 'assistant' AND created_at > (SELECT created_at FROM chat_messages WHERE session_id = ? AND role = 'user' ORDER BY created_at DESC LIMIT 1)`,
		sessionID, sessionID); err != nil {
		return "", fmt.Errorf("failed to drop trailing assistant messages: %w", err)
	}
	return msgs[lastUser].Content, nil
}

// RewriteUserMessage replaces a user message's content and deletes every
// message after it (branching: the edited turn restarts the thread from
// that point). Only role='user' rows are rewritable; anything else refuses.
// expectedContent, when non-empty, is a compare-and-swap guard: mismatch
// 409s at the handler (concurrent edits last-writer-win silently otherwise).
// Returns the updated message.
func (m *Manager) RewriteUserMessage(sessionID, messageID, content, expectedContent string) (*ChatMessage, error) {
	if content == "" {
		return nil, fmt.Errorf("rewritten content must not be empty")
	}
	var role, created string
	var current string
	err := m.ledger.DB().QueryRow(
		`SELECT role, created_at, content FROM chat_messages WHERE id = ? AND session_id = ?`,
		messageID, sessionID).Scan(&role, &created, &current)
	if err != nil {
		return nil, fmt.Errorf("message not found in session")
	}
	if role != "user" {
		return nil, fmt.Errorf("only user messages can be rewritten")
	}
	if expectedContent != "" && current != expectedContent {
		return nil, ErrContentMismatch
	}
	tx, err := m.ledger.DB().Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// CAS lives in the UPDATE (not a pre-check): a concurrent edit between
	// the read and the write must lose, not silently last-writer-win.
	updateSQL := `UPDATE chat_messages SET content = ? WHERE id = ? AND session_id = ?`
	args := []any{content, messageID, sessionID}
	if expectedContent != "" {
		updateSQL += ` AND content = ?`
		args = append(args, expectedContent)
	}
	res, err := tx.Exec(updateSQL, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to rewrite message: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		if expectedContent != "" {
			return nil, ErrContentMismatch
		}
		return nil, fmt.Errorf("message not found in session")
	}
	// Positional truncation (not timestamp comparison: same-second inserts
	// share created_at granularity, so time comparison under-deletes).
	rows, err := tx.Query(`SELECT id FROM chat_messages WHERE session_id = ? ORDER BY created_at ASC, rowid ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var mid string
		if err := rows.Scan(&mid); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, mid)
	}
	rows.Close()
	if rerr := rows.Err(); rerr != nil {
		return nil, rerr
	}
	cut := false
	for _, mid := range ids {
		if mid == messageID {
			cut = true
			continue
		}
		if cut {
			if _, err := tx.Exec(`DELETE FROM chat_messages WHERE id = ?`, mid); err != nil {
				return nil, fmt.Errorf("failed to truncate thread: %w", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	m.ledger.AppendEvent(sessionID, "chat_rewritten", map[string]any{"message_id": messageID})
	var msg ChatMessage
	var propStr sql.NullString
	var durMs sql.NullInt64
	var usageStr sql.NullString
	err = m.ledger.DB().QueryRow(
		`SELECT id, session_id, role, content, proposal_json, created_at, duration_ms, usage_json FROM chat_messages WHERE id = ?`,
		messageID).Scan(&msg.ID, &msg.SessionID, &msg.Role, &msg.Content, &propStr, &msg.CreatedAt, &durMs, &usageStr)
	if err != nil {
		return nil, err
	}
	if propStr.Valid {
		raw := json.RawMessage(propStr.String)
		msg.ProposalJSON = &raw
	}
	return &msg, nil
}

// SetMessageUsage persists measured generation cost on a stored message.
// Duration of 0 / nil usage means "unknown" and stores NULL — never zeros
// presented as measurements.
func (m *Manager) SetMessageUsage(messageID string, durationMs int64, usage *json.RawMessage) error {
	var dur any
	if durationMs > 0 {
		dur = durationMs
	}
	var usageStr any
	if usage != nil {
		usageStr = string(*usage)
	}
	_, err := m.ledger.DB().Exec(
		`UPDATE chat_messages SET duration_ms = ?, usage_json = ? WHERE id = ?`,
		dur, usageStr, messageID)
	return err
}

// SetMessageCitations persists the numeric-claim report on a stored turn.
func (m *Manager) SetMessageCitations(messageID string, citations *json.RawMessage) error {
	var raw any
	if citations != nil {
		raw = string(*citations)
	}
	_, err := m.ledger.DB().Exec(`UPDATE chat_messages SET citations_json = ? WHERE id = ?`, raw, messageID)
	return err
}

func (m *Manager) DeleteSession(id string, signer kcrypto.Ed25519PrivateKey) error {
	// I4 fail-closed cascade (S5): refuse while live work or money trails
	// exist; else delete ALL session rows (previously only chat +
	// campaign_states + sessions, orphaning jobs/loops/events/claims/
	// versions/layouts/keys).
	if blockers, err := m.DeleteBlockers(id); err != nil {
		return err
	} else if len(blockers) > 0 {
		return &DeleteBlockedError{SessionID: id, Blockers: blockers}
	}
	tx, err := m.ledger.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// ledger_events is deliberately NOT deleted: the audit chain (and the
	// session_deleted receipt appended below) must outlive the content rows
	// it attests. The tenant is captured before the row disappears so the
	// receipt keeps its lab attribution.
	sess, err := m.GetSession(id)
	if err != nil {
		return fmt.Errorf("session not found: %s", id)
	}
	// Ordered by foreign-key dependency: children that point at another
	// session row are removed before their parent. Every table that gained a
	// session FK after the original cascade must be listed here — a missing
	// one makes deletion fail on a foreign-key constraint (workbench_views did
	// exactly that in production).
	for _, query := range []string{
		`DELETE FROM claim_evidence WHERE claim_id IN (SELECT id FROM claim_records WHERE session_id = ?)`,
		`DELETE FROM claim_reviews WHERE session_id = ?`,
		`DELETE FROM claim_records WHERE session_id = ?`,
		`DELETE FROM run_allowance_draws WHERE allowance_id IN (SELECT id FROM run_allowances WHERE session_id = ?)`,
		`DELETE FROM run_allowances WHERE session_id = ?`,
		`DELETE FROM workflow_steps WHERE run_id IN (SELECT id FROM workflow_runs WHERE session_id = ?)`,
		`DELETE FROM workflow_runs WHERE session_id = ?`,
		`DELETE FROM workflow_approvals WHERE session_id = ?`,
		`DELETE FROM loop_steers WHERE session_id = ?`,
		`DELETE FROM proposals WHERE session_id = ?`,
		`DELETE FROM tasks WHERE session_id = ?`,
		`DELETE FROM workbench_views WHERE session_id = ?`,
		`DELETE FROM workbench_layouts WHERE session_id = ?`,
		`DELETE FROM transcript_scores WHERE session_id = ?`,
		`DELETE FROM chat_feedback WHERE session_id = ?`,
		`DELETE FROM notification_states WHERE session_id = ?`,
		`DELETE FROM notification_prefs WHERE session_id = ?`,
		`DELETE FROM chat_messages WHERE session_id = ?`,
		`DELETE FROM campaign_states WHERE session_id = ?`,
		`DELETE FROM campaign_versions WHERE session_id = ?`,
		`DELETE FROM canvas_layouts WHERE session_id = ?`,
		`DELETE FROM jobs WHERE session_id = ?`,
		`DELETE FROM loops WHERE session_id = ?`,
		`DELETE FROM idempotency_keys WHERE session_id = ?`,
	} {
		if _, err := tx.Exec(query, id); err != nil {
			return fmt.Errorf("delete session %s: %w", id, err)
		}
	}
	res, err := tx.Exec(`DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	// Deleting nothing is not a deletion: callers (and the ledger receipt
	// below) must not report success for an id that never existed.
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return fmt.Errorf("session not found: %s", id)
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	if _, err := m.ledger.AppendEventWithTenant(id, sess.TenantID, "session_deleted", map[string]string{"id": id}, signer); err != nil {
		return &DeleteReceiptError{SessionID: id, Err: err}
	}
	return nil
}

// ReserveSpend atomically reserves amountUSD against the session's spend
// limit (same CAS discipline as the tenant ceiling). A limit <= 0 means
// uncapped — sessions created without a budget keep working exactly as
// before enforcement existed. Sealed as a ledger event on success.
func (m *Manager) ReserveSpend(sessionID string, amountUSD float64) error {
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
		`UPDATE sessions SET current_spend_micro_usd = current_spend_micro_usd + ? WHERE id = ? AND (spend_limit_micro_usd <= 0 OR current_spend_micro_usd + ? <= spend_limit_micro_usd)`,
		int64(amountMicro), sessionID, int64(amountMicro))
	if err != nil {
		return fmt.Errorf("session spend reservation failed: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("session spend reservation failed: %w", err)
	}
	if n == 0 {
		var exists string
		if err := m.ledger.DB().QueryRow(`SELECT id FROM sessions WHERE id = ?`, sessionID).Scan(&exists); err != nil {
			return fmt.Errorf("unknown session %q: dispatch refused", sessionID)
		}
		return fmt.Errorf("session %q spend limit exceeded: dispatch refused", sessionID)
	}
	m.ledger.AppendEvent(sessionID, "session_spend_reserved", map[string]any{
		"session_id": sessionID, "amount_usd": amountUSD})
	return nil
}

// RefundSpend returns consumed spend to a session's books (R-32
// mechanism, Go rail). Mirrors tenants.RefundSpend exactly: admin envelope
// binds tenant + session + amount + reason; cross-tenant refund refuses;
// zero/empty refuses; over-refund refuses without mutating (no negative
// books); every outcome seals a ledger event. ReleaseSpend stays the
// reservation-return path (terminal-failed jobs); RefundSpend is the
// audited money-back path (vendor error, duplicate dispatch).
func (m *Manager) RefundSpend(action *tenants.AdminAction, sessionID string, amountUSD float64, reason string) (*Session, error) {
	sess, err := m.GetSession(sessionID)
	if err != nil {
		return nil, fmt.Errorf("unknown session %q: refund refused", sessionID)
	}
	if action == nil || action.TenantID != sess.TenantID {
		tenant := ""
		if action != nil {
			tenant = action.TenantID
		}
		return nil, fmt.Errorf("refund tenant %q does not match session tenant %q: refusing cross-tenant refund", tenant, sess.TenantID)
	}
	if err := validAmount(amountUSD); err != nil {
		return nil, err
	}
	if amountUSD == 0 {
		return nil, fmt.Errorf("zero refund refused: use an explicit amount or skip the call")
	}
	if strings.TrimSpace(reason) == "" {
		return nil, fmt.Errorf("refund needs a reason: unexplained money movement refused")
	}
	amountMicro, cerr := money.FromUSD(amountUSD)
	if cerr != nil {
		return nil, ErrInvalidAmount
	}
	res, err := m.ledger.DB().Exec(
		`UPDATE sessions SET current_spend_micro_usd = current_spend_micro_usd - ? WHERE id = ? AND current_spend_micro_usd >= ?`,
		int64(amountMicro), sessionID, int64(amountMicro))
	if err != nil {
		return nil, fmt.Errorf("session spend refund failed: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("session spend refund failed: %w", err)
	}
	if n != 1 {
		m.ledger.AppendEvent(sessionID, "session_spend_refund_refused", map[string]any{
			"session_id": sessionID, "amount_usd": amountUSD, "reason": reason,
			"admin_fp": tenants.Fingerprint(action.PubkeyHex)})
		return nil, fmt.Errorf("refund of %.6f exceeds recorded spend: refusing (no negative books)", amountUSD)
	}
	m.ledger.AppendEvent(sessionID, "session_spend_refunded", map[string]any{
		"session_id": sessionID, "amount_usd": amountUSD, "reason": reason,
		"admin_fp": tenants.Fingerprint(action.PubkeyHex)})
	return m.GetSession(sessionID)
}

// ReleaseSpend returns a session reservation (terminal-failed jobs only).
// Same W0.7 discipline as the tenant book: atomic guarded subtract,
// over-release refuses without mutating (float-dust epsilon + MAX(0,...)
// absorb representation error only), refusal seals a
// session_spend_release_refused audit event. Unknown sessions refuse.
func (m *Manager) ReleaseSpend(sessionID string, amountUSD float64) error {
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
		`UPDATE sessions SET current_spend_micro_usd = current_spend_micro_usd - ? WHERE id = ? AND current_spend_micro_usd >= ?`,
		int64(amountMicro), sessionID, int64(amountMicro))
	if err != nil {
		return fmt.Errorf("session spend release failed: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("session spend release failed: %w", err)
	}
	if n == 1 {
		m.ledger.AppendEvent(sessionID, "session_spend_released", map[string]any{
			"session_id": sessionID, "amount_usd": amountUSD})
		return nil
	}
	var exists string
	if err := m.ledger.DB().QueryRow(`SELECT id FROM sessions WHERE id = ?`, sessionID).Scan(&exists); err != nil {
		return fmt.Errorf("unknown session %q: dispatch refused", sessionID)
	}
	m.ledger.AppendEvent(sessionID, "session_spend_release_refused", map[string]any{
		"session_id": sessionID, "amount_usd": amountUSD,
		"reason": "release exceeds recorded spend: caller bug, books untouched",
	})
	return fmt.Errorf("session spend release of %.4f exceeds recorded spend: refused, books untouched", amountUSD)
}
