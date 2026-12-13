package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestLabTaskWorkerConsumesReviewFollowupAndReportsHealth(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "kubona.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()
	srv := &Server{ledger: l}
	t.Setenv("KUBONA_LAB_WORKER_INTERVAL_MS", "10")

	task, err := l.EnqueueLabTask(ledger.LabTask{
		SessionID: "s1", CampaignID: "c1", TaskType: "review_followup", Priority: 5,
		Payload: map[string]any{"critique": map[string]any{
			"task_id": "revtask_1", "action_kind": "revise_prose",
			"instruction": "Clarify the baseline is a simulator.", "target_section": "Results",
		}},
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.StartLabTaskWorker(ctx)

	deadline := time.Now().Add(3 * time.Second)
	var got *ledger.LabTask
	for time.Now().Before(deadline) {
		got, err = l.GetLabTask(task.TaskID)
		if err == nil && got.Status != "queued" && got.Status != "leased" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got == nil || got.Status != "completed" {
		t.Fatalf("task = %+v, err = %v", got, err)
	}
	if got.Result["action_kind"] != "revise_prose" || got.Result["target_section"] != "Results" {
		t.Fatalf("result = %+v", got.Result)
	}

	rec := httptest.NewRecorder()
	srv.handleLabWorkerHealth(rec, httptest.NewRequest(http.MethodGet, "/api/ops/lab-worker", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		OK     bool `json:"ok"`
		Worker struct {
			Running   bool   `json:"running"`
			Completed uint64 `json:"completed"`
		} `json:"worker"`
		Queued int `json:"queued_tasks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.OK || !body.Worker.Running || body.Worker.Completed != 1 {
		t.Fatalf("health = %+v", body)
	}
}

func TestLabTaskWorkerFailsMalformedReviewPayload(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "kubona.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()
	srv := &Server{ledger: l}
	task, err := l.EnqueueLabTask(ledger.LabTask{
		SessionID: "s1", CampaignID: "c1", TaskType: "review_followup",
		Payload: map[string]any{"critique": map[string]any{"action_kind": "revise_prose"}},
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	worker, err := srv.labWorkerForTest()
	if err != nil {
		t.Fatalf("worker: %v", err)
	}
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	got, err := l.GetLabTask(task.TaskID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != "failed" || got.Result["error"] == nil {
		t.Fatalf("task = %+v", got)
	}
}
