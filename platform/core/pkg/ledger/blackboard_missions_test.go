package ledger

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTestLedgerForMissions(t *testing.T) *Ledger {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	l, err := OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func TestBlackboardEnvelopesAndLeasedLabTasks(t *testing.T) {
	l := openTestLedgerForMissions(t)

	// ValidateBlackboardEnvelope fail-closed rules.
	badCases := []BlackboardEnvelope{
		{Type: "bogus", Author: "agent-1"},
		{Type: "proposal", Author: ""},
		{Type: "objection", Author: "rev-1"},
		{Type: "objection", Author: "rev-1", TargetID: "p1"},
		{Type: "review", Author: "rev-1"},
		{Type: "review", Author: "rev-1", TargetID: "p1"},
		{Type: "verdict", Author: "coord-1"},
		{Type: "verdict", Author: "coord-1", TargetID: "p1"},
	}
	for i, tc := range badCases {
		if err := ValidateBlackboardEnvelope(tc); err == nil {
			t.Fatalf("case %d (%+v): expected validation error, got nil", i, tc)
		}
	}

	// Valid envelopes across proposal, review, objection, verdict.
	prop, err := l.PostBlackboardMessage(BlackboardEnvelope{
		SessionID:  "sess-bb",
		CampaignID: "camp-1",
		Type:       "proposal",
		Author:     "scientist-a",
		Body:       map[string]any{"claim": "d=6"},
	})
	if err != nil || prop.MessageID == "" {
		t.Fatalf("post proposal: %v (%+v)", err, prop)
	}
	if _, err := l.PostBlackboardMessage(BlackboardEnvelope{
		SessionID:        "sess-bb",
		CampaignID:       "camp-1",
		Type:             "review",
		Author:           "reviewer-b",
		AuthorRole:       "independent_verifier",
		TargetID:         prop.MessageID,
		BlindedFirstPass: true,
	}); err != nil {
		t.Fatalf("post review: %v", err)
	}
	if _, err := l.PostBlackboardMessage(BlackboardEnvelope{
		SessionID:           "sess-bb",
		CampaignID:          "camp-1",
		Type:                "objection",
		Author:              "reviewer-c",
		TargetID:            prop.MessageID,
		EvidenceArtifactIDs: []string{"art_1"},
	}); err != nil {
		t.Fatalf("post objection: %v", err)
	}
	if _, err := l.PostBlackboardMessage(BlackboardEnvelope{
		SessionID:           "sess-bb",
		CampaignID:          "camp-1",
		Type:                "verdict",
		Author:              "coordinator",
		TargetID:            prop.MessageID,
		EvidenceArtifactIDs: []string{"art_1", "qec_run_1"},
		Reason:              "corroborated",
	}); err != nil {
		t.Fatalf("post verdict: %v", err)
	}

	allMsgs, err := l.ListBlackboardMessages("sess-bb", "", "", 50)
	if err != nil || len(allMsgs) != 4 {
		t.Fatalf("list all messages = %d, err=%v", len(allMsgs), err)
	}
	verdicts, err := l.ListBlackboardMessages("sess-bb", "camp-1", "verdict", 10)
	if err != nil || len(verdicts) != 1 || verdicts[0].TargetID != prop.MessageID {
		t.Fatalf("filtered verdicts = %+v, err=%v", verdicts, err)
	}

	// Durable leased lab_tasks lifecycle.
	if _, err := l.EnqueueLabTask(LabTask{}); err == nil {
		t.Fatal("expected error when task_type is empty")
	}
	lowTask, err := l.EnqueueLabTask(LabTask{
		SessionID:  "sess-bb",
		CampaignID: "camp-1",
		TaskType:   "qec_verify",
		Priority:   1,
		Payload:    map[string]any{"code": "steane"},
	})
	if err != nil {
		t.Fatalf("enqueue lowTask: %v", err)
	}
	highTask, err := l.EnqueueLabTask(LabTask{
		SessionID:  "sess-bb",
		CampaignID: "camp-1",
		TaskType:   "qec_verify",
		Priority:   10,
		Payload:    map[string]any{"code": "bb72"},
	})
	if err != nil {
		t.Fatalf("enqueue highTask: %v", err)
	}

	if _, err := l.GetLabTask("missing-task"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
	got, err := l.GetLabTask(highTask.TaskID)
	if err != nil || got.Priority != 10 {
		t.Fatalf("get highTask = %+v, err=%v", got, err)
	}

	// Lease returns highest-priority task first.
	if _, err := l.LeaseLabTask([]string{"qec_verify"}, "", time.Minute); err == nil {
		t.Fatal("expected error for empty lease owner")
	}
	leased, err := l.LeaseLabTaskForSession("sess-bb", []string{"qec_verify"}, "worker-1", time.Minute)
	if err != nil || leased == nil || leased.TaskID != highTask.TaskID || leased.AttemptCount != 1 {
		t.Fatalf("lease highTask = %+v, err=%v", leased, err)
	}

	// Heartbeat succeeds for owner and fails for another worker.
	if err := l.HeartbeatLabTask(highTask.TaskID, "worker-2", time.Minute); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("expected ErrLeaseNotOwned on wrong heartbeat owner, got %v", err)
	}
	if err := l.HeartbeatLabTask(highTask.TaskID, "worker-1", 2*time.Minute); err != nil {
		t.Fatalf("heartbeat owner: %v", err)
	}

	// Complete rejects invalid status & wrong owner, succeeds for owner.
	if err := l.CompleteLabTask(highTask.TaskID, "worker-1", "bogus", nil); err == nil {
		t.Fatal("expected error for invalid terminal status")
	}
	if err := l.CompleteLabTask(highTask.TaskID, "worker-2", "completed", nil); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("expected ErrLeaseNotOwned on wrong complete owner, got %v", err)
	}
	if err := l.CompleteLabTask(highTask.TaskID, "worker-1", "completed", map[string]any{"d": 6}); err != nil {
		t.Fatalf("complete highTask: %v", err)
	}

	// Lease next queued task (lowTask) via LeaseLabTask wrapper and list filters.
	leased2, err := l.LeaseLabTask([]string{"qec_verify"}, "worker-2", time.Minute)
	if err != nil || leased2 == nil || leased2.TaskID != lowTask.TaskID {
		t.Fatalf("lease lowTask = %+v, err=%v", leased2, err)
	}
	none, err := l.LeaseLabTask([]string{"qec_verify"}, "worker-2", time.Minute)
	if err != nil || none != nil {
		t.Fatalf("expected empty queue, got %+v, err=%v", none, err)
	}
	tasks, err := l.ListLabTasks("camp-1", "", 20)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("list lab tasks = %d, err=%v", len(tasks), err)
	}
	completed, err := l.ListLabTasksForSession("sess-bb", "camp-1", "completed", 20)
	if err != nil || len(completed) != 1 || completed[0].TaskID != highTask.TaskID {
		t.Fatalf("list completed tasks = %+v, err=%v", completed, err)
	}
}

func TestMissionsLeasesStepsEventsCheckpointsAndQecPrefix(t *testing.T) {
	l := openTestLedgerForMissions(t)

	row := MissionRow{
		MissionID:            "mis_test_01",
		SessionID:            "sess-m1",
		TenantID:             "lab-a",
		Objective:            "Verify Steane distance",
		Domain:               "qec",
		Status:               "approved",
		DocJSON:              `{"objective":"Verify Steane distance"}`,
		BudgetCommittedMicro: 5_000_000,
	}
	if err := l.UpsertMission(row); err != nil {
		t.Fatalf("upsert mission: %v", err)
	}
	other, err := l.MissionExistsInOtherSession("sess-m2", "mis_test_01")
	if err != nil || !other {
		t.Fatalf("expected mission to exist in other session, got %v (err=%v)", other, err)
	}
	same, err := l.MissionExistsInOtherSession("sess-m1", "mis_test_01")
	if err != nil || same {
		t.Fatalf("same session should not be flagged as other, got %v (err=%v)", same, err)
	}
	got, err := l.GetMission("sess-m1", "mis_test_01")
	if err != nil || got.Objective != "Verify Steane distance" {
		t.Fatalf("get mission = %+v, err=%v", got, err)
	}
	list, err := l.ListMissions("sess-m1")
	if err != nil || len(list) != 1 {
		t.Fatalf("list missions = %d, err=%v", len(list), err)
	}

	// Lease mutual exclusion (RT-07: even same-owner re-entry is refused while active).
	ok, err := l.AcquireMissionLease("sess-m1", "mis_test_01", "runner-a", time.Minute)
	if err != nil || !ok {
		t.Fatalf("acquire lease: ok=%v err=%v", ok, err)
	}
	again, err := l.AcquireMissionLease("sess-m1", "mis_test_01", "runner-a", time.Minute)
	if err != nil || again {
		t.Fatalf("same-owner concurrent acquire must be refused (RT-07), got ok=%v err=%v", again, err)
	}
	renewed, err := l.RenewMissionLease("sess-m1", "mis_test_01", "runner-a", 2*time.Minute)
	if err != nil || !renewed {
		t.Fatalf("renew lease: ok=%v err=%v", renewed, err)
	}
	wrongRenew, err := l.RenewMissionLease("sess-m1", "mis_test_01", "runner-b", time.Minute)
	if err != nil || wrongRenew {
		t.Fatalf("wrong owner renew should fail, got %v", wrongRenew)
	}

	// Steps: append, conflict on duplicate step_index, update, orphan reconcile.
	step1 := MissionStepRow{
		StepID:    "step_1",
		MissionID: "mis_test_01",
		StepIndex: 1,
		Action:    "qec_memory_sim",
		Status:    "running",
		Summary:   "Running Steane simulation",
	}
	if err := l.AppendMissionStep(step1); err != nil {
		t.Fatalf("append step1: %v", err)
	}
	dup := step1
	dup.StepID = "step_1_dup"
	if err := l.AppendMissionStep(dup); !errors.Is(err, ErrMissionConflict) {
		t.Fatalf("duplicate step_index expected ErrMissionConflict, got %v", err)
	}
	step1.Status = "completed"
	step1.Summary = "Completed Steane simulation"
	step1.Evidence = json.RawMessage(`{"ler":0.0}`)
	step1.EndedAt = time.Now().UTC().Format(time.RFC3339)
	if err := l.UpdateMissionStep(step1); err != nil {
		t.Fatalf("update step1: %v", err)
	}

	// Append an orphan running step, release lease, and verify ReconcileOrphanMissionSteps settles it.
	if err := l.AppendMissionStep(MissionStepRow{
		StepID:    "step_2_orphan",
		MissionID: "mis_test_01",
		StepIndex: 2,
		Action:    "qec_distance",
		Status:    "running",
	}); err != nil {
		t.Fatalf("append orphan step: %v", err)
	}
	if err := l.ReleaseMissionLease("sess-m1", "mis_test_01", "runner-a"); err != nil {
		t.Fatalf("release lease: %v", err)
	}
	reconciled, err := l.ReconcileOrphanMissionSteps()
	if err != nil || reconciled != 1 {
		t.Fatalf("reconcile orphans = %d (want 1), err=%v", reconciled, err)
	}
	steps, err := l.ListMissionSteps("mis_test_01")
	if err != nil || len(steps) != 2 || steps[1].Status != "failed" {
		t.Fatalf("list steps after reconcile = %+v, err=%v", steps, err)
	}

	// Mission events + cursor pagination.
	seq1, err := l.AppendMissionEvent("mis_test_01", "sess-m1", "step_completed", map[string]any{"step": 1})
	if err != nil || seq1 <= 0 {
		t.Fatalf("append event 1: seq=%d err=%v", seq1, err)
	}
	seq2, err := l.AppendMissionEvent("mis_test_01", "sess-m1", "checkpoint_saved", map[string]any{"cp": "cp_1"})
	if err != nil || seq2 <= seq1 {
		t.Fatalf("append event 2: seq=%d err=%v", seq2, err)
	}
	after1, err := l.ListMissionEvents("mis_test_01", seq1, 10)
	if err != nil || len(after1) != 1 || after1[0].Seq != seq2 {
		t.Fatalf("list events after seq1 = %+v, err=%v", after1, err)
	}

	// ESTRA Checkpoints.
	if err := l.SaveMissionCheckpoint(MissionCheckpointRow{
		CheckpointID:   "cp_1",
		MissionID:      "mis_test_01",
		StepIndex:      1,
		BranchLabel:    "main",
		State:          json.RawMessage(`{"best_d":3}`),
		ArtifactDigest: "sha256:abc",
	}); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}
	cps, err := l.ListMissionCheckpoints("mis_test_01")
	if err != nil || len(cps) != 1 || cps[0].CheckpointID != "cp_1" {
		t.Fatalf("list checkpoints = %+v, err=%v", cps, err)
	}

	// ReleaseMissionLease unconditional path.
	if err := l.ReleaseMissionLease("sess-m1", "mis_test_01", ""); err != nil {
		t.Fatalf("unconditional release: %v", err)
	}

	// PC-9 P2-7: GetQecRun unique prefix lookup.
	runID := "qec_abcdef12-3456-7890-abcd-ef1234567890"
	_, err = l.RecordQecRun(QecRunRecord{
		RunID:             runID,
		SessionID:         "sess-m1",
		CodeCanonicalHash: "sha256:steane713",
		CodeFamily:        "css",
		N:                 7,
		K:                 1,
		DProved:           3,
		ScheduleID:        "std",
		NoiseModel:        "depolarizing",
		Decoder:           "pymatching",
		PPhysical:         0.001,
		Rounds:            3,
		Shots:             1000,
		Seeds:             []int{42},
		ExecutionStatus:   "completed",
		MeasurementStatus: "valid",
		ProvenanceTier:    "server_measured",
	})
	if err != nil {
		t.Fatalf("record qec run: %v", err)
	}
	exact, err := l.GetQecRun(runID)
	if err != nil || exact == nil || exact.RunID != runID {
		t.Fatalf("exact GetQecRun = %+v, err=%v", exact, err)
	}
	byPrefix, err := l.GetQecRun("qec_abcdef12")
	if err != nil || byPrefix == nil || byPrefix.RunID != runID {
		t.Fatalf("prefix GetQecRun = %+v, err=%v", byPrefix, err)
	}
}

func TestPreregAndAlphaWealthLedger(t *testing.T) {
	l := openTestLedgerForMissions(t)

	if err := l.SavePreregistration(PreregRecord{}); err == nil {
		t.Fatal("expected error for empty preregistration")
	}
	rec := PreregRecord{
		ID:         "prereg_01",
		SessionID:  "sess-p2",
		PlanID:     "plan_1",
		SpecHash:   "sha256:spec1",
		PreregJSON: `{"id":"prereg_01"}`,
	}
	if err := l.SavePreregistration(rec); err != nil {
		t.Fatalf("save prereg: %v", err)
	}
	if _, err := l.GetPreregistration("sess-p2", "missing"); !errors.Is(err, ErrPreregNotFound) {
		t.Fatalf("expected ErrPreregNotFound, got %v", err)
	}
	got, err := l.GetPreregistration("sess-p2", "prereg_01")
	if err != nil || got.SpecHash != "sha256:spec1" {
		t.Fatalf("get prereg = %+v, err=%v", got, err)
	}
	list, err := l.ListPreregistrations("sess-p2", 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("list prereg = %d, err=%v", len(list), err)
	}

	aw, err := l.GetOrInitAlphaWealth("sess-p2", 0)
	if err != nil || aw.AlphaInitial != 0.05 {
		t.Fatalf("init alpha wealth = %+v, err=%v", aw, err)
	}
	aw.WealthRemaining = 0.04
	aw.TestsCount = 1
	aw.HistoryJSON = "invalid-json"
	if err := l.SaveAlphaWealth(*aw); err != nil {
		t.Fatalf("save alpha wealth: %v", err)
	}
	aw2, err := l.GetOrInitAlphaWealth("sess-p2", 0.05)
	if err != nil || aw2.TestsCount != 1 || aw2.HistoryJSON != "[]" {
		t.Fatalf("reload alpha wealth = %+v, err=%v", aw2, err)
	}
}

func TestLeaseLabTaskByIDClaimsOnlyTheRequestedTask(t *testing.T) {
	l := openTestLedgerForMissions(t)
	older, err := l.EnqueueLabTask(LabTask{
		SessionID: "sess-lease", CampaignID: "camp", TaskType: "qec_verify", Priority: 99,
		Payload: map[string]any{"code": "priority-trap"},
	})
	if err != nil {
		t.Fatalf("enqueue older: %v", err)
	}
	target, err := l.EnqueueLabTask(LabTask{
		SessionID: "sess-lease", CampaignID: "camp", TaskType: "qec_verify", Priority: 1,
		Payload: map[string]any{"code": "target"},
	})
	if err != nil {
		t.Fatalf("enqueue target: %v", err)
	}

	leased, err := l.LeaseLabTaskByID(target.TaskID, "sess-lease", "worker-1", time.Minute)
	if err != nil || leased == nil || leased.TaskID != target.TaskID {
		t.Fatalf("lease by id = %+v, err=%v", leased, err)
	}
	if leased.AttemptCount != 1 || leased.Status != "leased" {
		t.Fatalf("leased task not claimed: %+v", leased)
	}
	// The unrelated higher-priority task is untouched.
	if err := l.HeartbeatLabTask(older.TaskID, "worker-1", time.Minute); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("older task must stay unleased, got %v", err)
	}
	// A second by-ID claim of an already-leased task refuses.
	if _, err := l.LeaseLabTaskByID(target.TaskID, "sess-lease", "worker-2", time.Minute); err == nil {
		t.Fatal("already leased task must refuse a second lease")
	}
	// Wrong session refuses.
	other, _ := l.EnqueueLabTask(LabTask{SessionID: "sess-other", TaskType: "qec_verify", Payload: map[string]any{}})
	if _, err := l.LeaseLabTaskByID(other.TaskID, "sess-lease", "worker-1", time.Minute); err == nil {
		t.Fatal("cross-session lease must refuse")
	}
}

func TestPredictionHashExpressionIndexAndLookup(t *testing.T) {
	l := openTestLedgerForMissions(t)
	for _, pair := range []struct{ hash, author string }{
		{"hash-a", "alpha"}, {"hash-b", "beta"},
	} {
		if err := l.AppendEvent("sess-vault", "prediction_sealed", map[string]any{
			"prediction_hash": pair.hash, "author": pair.author,
		}); err != nil {
			t.Fatalf("append seal: %v", err)
		}
	}
	if err := l.AppendEvent("sess-vault", "prediction_evaluated", map[string]any{
		"prediction_hash": "hash-b", "brier_score": 0.1,
	}); err != nil {
		t.Fatalf("append eval: %v", err)
	}
	sealed, err := l.FindEventByPredictionHash("sess-vault", "prediction_sealed", "hash-b")
	if err != nil || sealed == nil {
		t.Fatalf("sealed lookup: %+v err=%v", sealed, err)
	}
	var payload map[string]any
	_ = json.Unmarshal(sealed.Payload, &payload)
	if payload["author"] != "beta" {
		t.Fatalf("wrong seal returned: %+v", payload)
	}
	evaluated, err := l.FindEventByPredictionHash("sess-vault", "prediction_evaluated", "hash-b")
	if err != nil || evaluated == nil {
		t.Fatalf("evaluation lookup: %+v err=%v", evaluated, err)
	}
	if missing, err := l.FindEventByPredictionHash("sess-vault", "prediction_sealed", "nope"); err != nil || missing != nil {
		t.Fatalf("missing lookup = %+v err=%v", missing, err)
	}

	var plan string
	rows, err := l.DB().Query(`EXPLAIN QUERY PLAN SELECT id FROM ledger_events WHERE session_id = ? AND event_type = ? AND json_extract(payload, '$.prediction_hash') = ?`, "sess-vault", "prediction_sealed", "hash-a")
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	var id, parent, notused int
	var detail string
	for rows.Next() {
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		plan += detail + " "
	}
	if !strings.Contains(plan, "idx_ledger_prediction_hash") {
		t.Fatalf("query plan does not use the expression index: %s", plan)
	}
}
