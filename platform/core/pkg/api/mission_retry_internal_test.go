package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestMissionRetryCreatesNewMissionFromLastCheckpoint(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	row := ledger.MissionRow{
		MissionID: "mis_failed_src", SessionID: sid, TenantID: "default",
		Objective: "Measure H2", Domain: "experiment", Status: "failed",
		NoveltyClass: "reproduction", RiskLevel: "low",
	}
	if err := srv.ledger.UpsertMission(row); err != nil {
		t.Fatalf("upsert mission: %v", err)
	}
	if err := srv.saveMissionDoc(row, map[string]any{
		"mission_id": "mis_failed_src", "session_id": sid, "objective": "Measure H2",
		"domain": "experiment", "status": "failed", "novelty_class": "reproduction",
	}); err != nil {
		t.Fatalf("save doc: %v", err)
	}
	for _, cp := range []ledger.MissionCheckpointRow{
		{CheckpointID: "cp_1", MissionID: "mis_failed_src", StepIndex: 1, State: json.RawMessage(`{"a":1}`)},
		{CheckpointID: "cp_3", MissionID: "mis_failed_src", StepIndex: 3, State: json.RawMessage(`{"b":2}`)},
	} {
		if err := srv.ledger.SaveMissionCheckpoint(cp); err != nil {
			t.Fatalf("save checkpoint: %v", err)
		}
	}

	res := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_failed_src/retry", "op-token", map[string]any{
		"mission_id": "mis_failed_retry",
	})
	if res.Code != http.StatusOK {
		t.Fatalf("retry = %d %s", res.Code, res.Body.String())
	}
	var body struct {
		MissionID             string `json:"mission_id"`
		ClonedFrom            string `json:"cloned_from"`
		ResumedFromCheckpoint string `json:"resumed_from_checkpoint"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.MissionID != "mis_failed_retry" || body.ClonedFrom != "mis_failed_src" || body.ResumedFromCheckpoint != "cp_3" {
		t.Fatalf("retry payload = %+v", body)
	}
	// The original mission is untouched (still failed).
	if original, err := srv.ledger.GetMission(sid, "mis_failed_src"); err != nil || original == nil || original.Status != "failed" {
		t.Fatalf("original changed: %+v err=%v", original, err)
	}
	newDoc := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/missions/mis_failed_retry", "op-token", nil)
	if newDoc.Code != http.StatusOK || !jsonContains(newDoc.Body.String(), `"resumed_state"`) {
		t.Fatalf("retry mission missing resumed state: %d %s", newDoc.Code, newDoc.Body.String())
	}
}
