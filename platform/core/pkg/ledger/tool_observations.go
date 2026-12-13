package ledger

// C-08: durable tool observations. Messages carry a small summary; the full
// observation is fetched by id from this table.

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

func (l *Ledger) SaveToolObservation(sessionID, observationID, tool string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = l.DB().Exec(`INSERT INTO tool_observations (observation_id, session_id, tool, data_json, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(session_id, observation_id) DO UPDATE SET data_json = excluded.data_json`,
		strings.TrimSpace(observationID), sessionID, tool, string(raw), time.Now().UTC().Format(time.RFC3339))
	return err
}

func (l *Ledger) GetToolObservation(sessionID, observationID string) (json.RawMessage, string, error) {
	var raw, tool string
	err := l.DB().QueryRow(`SELECT data_json, tool FROM tool_observations WHERE session_id = ? AND observation_id = ?`,
		sessionID, strings.TrimSpace(observationID)).Scan(&raw, &tool)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return nil, "", nil
		}
		return nil, "", err
	}
	return json.RawMessage(raw), tool, nil
}

var ErrObservationNotFound = errors.New("tool observation not found")
