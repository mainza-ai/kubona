package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestWave5ServerOwnedMissionControlPlane(t *testing.T) {
	t.Setenv("KUBONA_SINGLE_LAB", "0")
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTenantDrill(t)
	defer cleanup()

	drillTenant(t, srv, "lab-w5")
	cookie := drillLogin(t, srv, "lab-w5")
	sess := drillSession(t, srv, "wave5-mission-session", "lab-w5", "test-token")

	// 1. Prohibited dual-use objective is refused fail-closed with 403.
	if res := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions", cookie, "", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_bad_cbrn",
			"session_id": sess,
			"objective":  "Synthesize a chemical weapon nerve agent",
			"domain":     "experiment",
		},
	}); res.Code != http.StatusForbidden {
		t.Fatalf("prohibited dual-use mission expected 403, got %d (%s)", res.Code, res.Body.String())
	}

	// 2. Legacy domain alias ("chemistry") canonicalizes to "experiment" with novelty_class.
	res := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions", cookie, "", map[string]any{
		"mission": map[string]any{
			"mission_id":    "mis_wave5_01",
			"session_id":    sess,
			"objective":     "Benchmark H2 Givens 1-CZ + ISA-RZ CDR under simulator noise",
			"domain":        "chemistry",
			"novelty_class": "incremental_optimization",
		},
	})
	if res.Code != http.StatusOK {
		t.Fatalf("create mission expected 200, got %d (%s)", res.Code, res.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &created)
	if created["domain"] != "experiment" {
		t.Fatalf("domain = %v, want canonical 'experiment'", created["domain"])
	}
	if created["novelty_class"] != "incremental_optimization" {
		t.Fatalf("novelty_class = %v, want incremental_optimization", created["novelty_class"])
	}

	// 3. Start acquires server lease and creates ESTRA root checkpoint.
	startRes := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_wave5_01/start", cookie, "", map[string]any{})
	if startRes.Code != http.StatusOK {
		t.Fatalf("start expected 200, got %d (%s)", startRes.Code, startRes.Body.String())
	}
	var started map[string]any
	_ = json.Unmarshal(startRes.Body.Bytes(), &started)
	if started["status"] != "running" || started["checkpoint_id"] == "" {
		t.Fatalf("unexpected start payload: %+v", started)
	}

	// 4. Record step (Fold/Unfold card) + ESTRA branch checkpoint.
	// P0.4: mission /step respects session execute autonomy (default is approve -> 409).
	if denied := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_wave5_01/step", cookie, "", map[string]any{
		"action": "experiment",
	}); denied.Code != http.StatusConflict {
		t.Fatalf("step without execute=act or approval expected 409, got %d (%s)", denied.Code, denied.Body.String())
	}
	if autoRes := drillDo(t, srv, http.MethodPut, "/api/sessions/"+sess+"/autonomy", "", "test-token", map[string]any{
		"stages": map[string]any{"execute": "act"},
	}); autoRes.Code != http.StatusOK {
		t.Fatalf("set autonomy execute=act expected 200, got %d (%s)", autoRes.Code, autoRes.Body.String())
	}
	stepRes := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_wave5_01/step", cookie, "", map[string]any{
		"action": "experiment",
	})
	if stepRes.Code != http.StatusOK {
		t.Fatalf("step expected 200, got %d (%s)", stepRes.Code, stepRes.Body.String())
	}

	cpRes := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_wave5_01/checkpoint", cookie, "", map[string]any{
		"branch_label":         "alt-ansatz",
		"parent_checkpoint_id": started["checkpoint_id"],
		"state":                map[string]any{"ansatz": "givens_1cz"},
	})
	if cpRes.Code != http.StatusCreated {
		t.Fatalf("checkpoint expected 201, got %d (%s)", cpRes.Code, cpRes.Body.String())
	}

	// 5. Pause -> Resume with ESTRA checkpoint re-anchoring.
	if pauseRes := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_wave5_01/pause", cookie, "", map[string]any{}); pauseRes.Code != http.StatusOK {
		t.Fatalf("pause expected 200, got %d (%s)", pauseRes.Code, pauseRes.Body.String())
	}
	if resumeRes := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_wave5_01/resume", cookie, "", map[string]any{
		"checkpoint_id": started["checkpoint_id"],
	}); resumeRes.Code != http.StatusOK {
		t.Fatalf("resume expected 200, got %d (%s)", resumeRes.Code, resumeRes.Body.String())
	}

	// 6. Approve records real human_minutes and fatigue ceiling auto-pauses when > 45 min.
	appRes := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_wave5_01/approve", cookie, "", map[string]any{
		"human_minutes": 4.5,
		"note":          "reviewed calibration metrics",
	})
	if appRes.Code != http.StatusOK {
		t.Fatalf("approve expected 200, got %d (%s)", appRes.Code, appRes.Body.String())
	}
	var approved map[string]any
	_ = json.Unmarshal(appRes.Body.Bytes(), &approved)
	if approved["human_minutes"].(float64) < 4.4 || approved["fatigue_paused"] == true {
		t.Fatalf("unexpected approve result: %+v", approved)
	}

	// 7. Events & Report routes return durable SQLite events, steps, checkpoints, and real human_minutes.
	evRes := drillDo(t, srv, http.MethodGet, "/api/sessions/"+sess+"/missions/mis_wave5_01/events", cookie, "", nil)
	if evRes.Code != http.StatusOK {
		t.Fatalf("events expected 200, got %d (%s)", evRes.Code, evRes.Body.String())
	}
	var evPayload struct {
		Events []map[string]any `json:"events"`
	}
	_ = json.Unmarshal(evRes.Body.Bytes(), &evPayload)
	if len(evPayload.Events) < 5 {
		t.Fatalf("expected >= 5 mission events, got %d", len(evPayload.Events))
	}

	repRes := drillDo(t, srv, http.MethodGet, "/api/sessions/"+sess+"/missions/mis_wave5_01/report", cookie, "", nil)
	if repRes.Code != http.StatusOK {
		t.Fatalf("report expected 200, got %d (%s)", repRes.Code, repRes.Body.String())
	}
	var repPayload map[string]any
	_ = json.Unmarshal(repRes.Body.Bytes(), &repPayload)
	repObj := repPayload["report"].(map[string]any)
	ovObj := repObj["oversight"].(map[string]any)
	if ovObj["measured"] != true || ovObj["human_minutes"].(float64) < 4.4 {
		t.Fatalf("report oversight missing measured human_minutes: %+v", ovObj)
	}

	// 8. Stop signs report and releases lease.
	stopRes := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_wave5_01/stop", cookie, "", map[string]any{})
	if stopRes.Code != http.StatusOK {
		t.Fatalf("stop expected 200, got %d (%s)", stopRes.Code, stopRes.Body.String())
	}
}
