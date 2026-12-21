package ledger

// External repository deposit state records (E-05). The manuscript row stays
// deposit_ready until a REAL repository response seals a later state; each
// transition is an append-only ledger event so idempotent retries can replay
// the last deposit id and never double-publish.

import "encoding/json"

const ManuscriptDepositStateEvent = "manuscript_deposit_state"

// GetLatestDepositState finds the newest deposit-state payload for one
// manuscript content hash (empty map when none recorded).
func (l *Ledger) GetLatestDepositState(sessionID, manuscriptID, contentHash string) (map[string]any, error) {
	events, err := l.GetEventsByTypes(sessionID, []string{ManuscriptDepositStateEvent}, 200)
	if err != nil {
		return nil, err
	}
	for _, ev := range events {
		var payload map[string]any
		if json.Unmarshal(ev.Payload, &payload) != nil {
			continue
		}
		if payload["manuscript_id"] != manuscriptID {
			continue
		}
		if contentHash != "" && payload["content_hash"] != contentHash {
			continue
		}
		return payload, nil
	}
	return map[string]any{}, nil
}
