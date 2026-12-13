package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestToolObservationsPersistOnMessagesAndFetchByID(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()
	if err := srv.ledger.SaveToolObservation(sid, "o1", "get_anchor", map[string]any{"ok": true, "data": map[string]any{"energy": -1.1}}); err != nil {
		t.Fatalf("save observation: %v", err)
	}
	msg, err := srv.sessionMgr.AddMessage(sid, "assistant", "answer", nil)
	if err != nil {
		t.Fatalf("message: %v", err)
	}
	if err := srv.sessionMgr.AttachToolCalls(msg.ID, []map[string]any{{"observation_id": "o1", "tool": "get_anchor", "ok": true}}); err != nil {
		t.Fatalf("attach: %v", err)
	}
	msgs := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/messages", "op-token", nil)
	if msgs.Code != http.StatusOK {
		t.Fatalf("messages = %d %s", msgs.Code, msgs.Body.String())
	}
	var payload struct {
		Messages []struct {
			ID        string          `json:"id"`
			ToolCalls json.RawMessage `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(msgs.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	found := false
	for _, m := range payload.Messages {
		if m.ID == msg.ID && len(m.ToolCalls) > 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("tool_calls not persisted on the message: %s", msgs.Body.String())
	}
	obs := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/observations/o1", "op-token", nil)
	if obs.Code != http.StatusOK || !jsonContains(obs.Body.String(), "-1.1") {
		t.Fatalf("observation = %d %s", obs.Code, obs.Body.String())
	}
}
