package ledger

// C-12: durable P3 belief states and taste audits.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func (l *Ledger) SaveBeliefState(sessionID string, state any) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = l.DB().Exec(`INSERT INTO belief_states (session_id, state_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET state_json = excluded.state_json, updated_at = excluded.updated_at`,
		sessionID, string(raw), time.Now().UTC().Format(time.RFC3339))
	return err
}

func (l *Ledger) LoadBeliefState(sessionID string) (json.RawMessage, error) {
	var raw string
	err := l.DB().QueryRow(`SELECT state_json FROM belief_states WHERE session_id = ?`, sessionID).Scan(&raw)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return nil, nil
		}
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func (l *Ledger) SaveTasteAudit(sessionID string, report any) (string, error) {
	raw, err := json.Marshal(report)
	if err != nil {
		return "", err
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := "taste_" + hex.EncodeToString(b)
	_, err = l.DB().Exec(`INSERT INTO taste_audits (audit_id, session_id, report_json, created_at) VALUES (?, ?, ?, ?)`,
		id, sessionID, string(raw), time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return "", fmt.Errorf("save taste audit: %w", err)
	}
	return id, nil
}
