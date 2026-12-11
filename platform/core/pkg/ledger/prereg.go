package ledger

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Schema 25 (P2): durable pre-registrations (preregistrations) and per-session
// online e-GAI alpha-wealth ledgers (alpha_wealth).
const preregSchema = `
	CREATE TABLE IF NOT EXISTS preregistrations (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		plan_id TEXT NOT NULL DEFAULT '',
		hypothesis_id TEXT NOT NULL DEFAULT '',
		spec_hash TEXT NOT NULL,
		prereg_json TEXT NOT NULL,
		committed_at TEXT NOT NULL,
		signer_pubkey_hex TEXT NOT NULL DEFAULT '',
		signature_hex TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS idx_preregistrations_session ON preregistrations(session_id, committed_at DESC);

	CREATE TABLE IF NOT EXISTS alpha_wealth (
		session_id TEXT PRIMARY KEY,
		alpha_initial REAL NOT NULL DEFAULT 0.05,
		wealth_remaining REAL NOT NULL DEFAULT 0.05,
		tests_count INTEGER NOT NULL DEFAULT 0,
		rejections_count INTEGER NOT NULL DEFAULT 0,
		history_json TEXT NOT NULL DEFAULT '[]',
		updated_at TEXT NOT NULL
	);
`

// PreregRecord is the durable ledger row for a committed pre-registration.
type PreregRecord struct {
	ID              string `json:"id"`
	SessionID       string `json:"session_id"`
	PlanID          string `json:"plan_id,omitempty"`
	HypothesisID    string `json:"hypothesis_id,omitempty"`
	SpecHash        string `json:"spec_hash"`
	PreregJSON      string `json:"prereg_json"`
	CommittedAt     string `json:"committed_at"`
	SignerPubkeyHex string `json:"signer_pubkey_hex,omitempty"`
	SignatureHex    string `json:"signature_hex,omitempty"`
}

// AlphaWealthRow stores one session's sequential e-GAI alpha-wealth state.
type AlphaWealthRow struct {
	SessionID       string  `json:"session_id"`
	AlphaInitial    float64 `json:"alpha_initial"`
	WealthRemaining float64 `json:"wealth_remaining"`
	TestsCount      int     `json:"tests_count"`
	RejectionsCount int     `json:"rejections_count"`
	HistoryJSON     string  `json:"history_json"`
	UpdatedAt       string  `json:"updated_at"`
}

var ErrPreregNotFound = errors.New("preregistration not found")

func (l *Ledger) SavePreregistration(r PreregRecord) error {
	if l == nil || l.db == nil {
		return errors.New("ledger not initialized")
	}
	if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.SessionID) == "" || strings.TrimSpace(r.SpecHash) == "" {
		return errors.New("preregistration requires id, session_id, and spec_hash")
	}
	if r.CommittedAt == "" {
		r.CommittedAt = nowUTC()
	}
	_, err := l.db.Exec(`
		INSERT INTO preregistrations (
			id, session_id, plan_id, hypothesis_id, spec_hash, prereg_json,
			committed_at, signer_pubkey_hex, signature_hex
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.SessionID, r.PlanID, r.HypothesisID, r.SpecHash, r.PreregJSON,
		r.CommittedAt, r.SignerPubkeyHex, r.SignatureHex,
	)
	if err != nil {
		return fmt.Errorf("insert preregistration: %w", err)
	}
	return nil
}

func (l *Ledger) GetPreregistration(sessionID, id string) (*PreregRecord, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	var r PreregRecord
	err := l.db.QueryRow(`
		SELECT id, session_id, plan_id, hypothesis_id, spec_hash, prereg_json,
		       committed_at, signer_pubkey_hex, signature_hex
		FROM preregistrations WHERE session_id = ? AND id = ?`,
		sessionID, id,
	).Scan(&r.ID, &r.SessionID, &r.PlanID, &r.HypothesisID, &r.SpecHash, &r.PreregJSON,
		&r.CommittedAt, &r.SignerPubkeyHex, &r.SignatureHex)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPreregNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (l *Ledger) ListPreregistrations(sessionID string, limit int) ([]PreregRecord, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := l.db.Query(`
		SELECT id, session_id, plan_id, hypothesis_id, spec_hash, prereg_json,
		       committed_at, signer_pubkey_hex, signature_hex
		FROM preregistrations WHERE session_id = ? ORDER BY committed_at DESC LIMIT ?`,
		sessionID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PreregRecord{}
	for rows.Next() {
		var r PreregRecord
		if err := rows.Scan(&r.ID, &r.SessionID, &r.PlanID, &r.HypothesisID, &r.SpecHash, &r.PreregJSON,
			&r.CommittedAt, &r.SignerPubkeyHex, &r.SignatureHex); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (l *Ledger) GetOrInitAlphaWealth(sessionID string, defaultAlpha float64) (*AlphaWealthRow, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	if defaultAlpha <= 0 || defaultAlpha >= 1 {
		defaultAlpha = 0.05
	}
	var r AlphaWealthRow
	err := l.db.QueryRow(`
		SELECT session_id, alpha_initial, wealth_remaining, tests_count, rejections_count, history_json, updated_at
		FROM alpha_wealth WHERE session_id = ?`, sessionID,
	).Scan(&r.SessionID, &r.AlphaInitial, &r.WealthRemaining, &r.TestsCount, &r.RejectionsCount, &r.HistoryJSON, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		r = AlphaWealthRow{
			SessionID:       sessionID,
			AlphaInitial:    defaultAlpha,
			WealthRemaining: defaultAlpha,
			HistoryJSON:     "[]",
			UpdatedAt:       nowUTC(),
		}
		if _, ierr := l.db.Exec(`
			INSERT INTO alpha_wealth (session_id, alpha_initial, wealth_remaining, tests_count, rejections_count, history_json, updated_at)
			VALUES (?, ?, ?, 0, 0, '[]', ?)`,
			r.SessionID, r.AlphaInitial, r.WealthRemaining, r.UpdatedAt,
		); ierr != nil {
			return nil, ierr
		}
		return &r, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (l *Ledger) SaveAlphaWealth(r AlphaWealthRow) error {
	if l == nil || l.db == nil {
		return errors.New("ledger not initialized")
	}
	if strings.TrimSpace(r.HistoryJSON) == "" || !json.Valid([]byte(r.HistoryJSON)) {
		r.HistoryJSON = "[]"
	}
	r.UpdatedAt = nowUTC()
	_, err := l.db.Exec(`
		INSERT INTO alpha_wealth (session_id, alpha_initial, wealth_remaining, tests_count, rejections_count, history_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			alpha_initial = excluded.alpha_initial,
			wealth_remaining = excluded.wealth_remaining,
			tests_count = excluded.tests_count,
			rejections_count = excluded.rejections_count,
			history_json = excluded.history_json,
			updated_at = excluded.updated_at`,
		r.SessionID, r.AlphaInitial, r.WealthRemaining, r.TestsCount, r.RejectionsCount, r.HistoryJSON, r.UpdatedAt,
	)
	return err
}
