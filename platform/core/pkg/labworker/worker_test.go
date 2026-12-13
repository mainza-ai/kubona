package labworker

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func openLedger(t *testing.T) *ledger.Ledger {
	t.Helper()
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "kubona.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func TestWorkerExecutesAllowlistedTaskAndFailsUnknownType(t *testing.T) {
	l := openLedger(t)
	review, err := l.EnqueueLabTask(ledger.LabTask{
		SessionID: "s1", CampaignID: "c1", TaskType: "review_followup",
		Payload: map[string]any{"critique": map[string]any{"critique_id": "c-1"}},
	})
	if err != nil {
		t.Fatalf("enqueue review: %v", err)
	}
	unknown, err := l.EnqueueLabTask(ledger.LabTask{
		SessionID: "s1", CampaignID: "c1", TaskType: "unsupported_kind", Payload: map[string]any{},
	})
	if err != nil {
		t.Fatalf("enqueue unknown: %v", err)
	}

	handled := 0
	w, err := New(l, "worker-1", []string{"review_followup", "unsupported_kind"}, time.Minute, time.Hour, map[string]Handler{
		"review_followup": func(_ context.Context, task *ledger.LabTask) (map[string]any, error) {
			handled++
			return map[string]any{"instruction": "revise baseline paragraph"}, nil
		},
	})
	if err != nil {
		t.Fatalf("new worker: %v", err)
	}
	claimed, err := w.RunOnce(context.Background())
	if err != nil || !claimed {
		t.Fatalf("first run: claimed=%v err=%v", claimed, err)
	}
	claimed, err = w.RunOnce(context.Background())
	if err != nil || !claimed {
		t.Fatalf("second run: claimed=%v err=%v", claimed, err)
	}
	claimed, err = w.RunOnce(context.Background())
	if err != nil || claimed {
		t.Fatalf("empty queue: claimed=%v err=%v", claimed, err)
	}
	if handled != 1 {
		t.Fatalf("handled = %d, want 1", handled)
	}

	gotReview, err := l.GetLabTask(review.TaskID)
	if err != nil {
		t.Fatalf("get review: %v", err)
	}
	if gotReview.Status != "completed" || gotReview.Result["instruction"] != "revise baseline paragraph" {
		t.Fatalf("review task = %+v", gotReview)
	}
	gotUnknown, err := l.GetLabTask(unknown.TaskID)
	if err != nil {
		t.Fatalf("get unknown: %v", err)
	}
	if gotUnknown.Status != "failed" {
		t.Fatalf("unknown status = %q, want failed", gotUnknown.Status)
	}
	m := w.Metrics()
	if m.Completed != 1 || m.Failed != 1 || m.Leased != 2 {
		t.Fatalf("metrics = %+v", m)
	}
}

func TestWorkerSettlesHandlerErrorAndHeartbeats(t *testing.T) {
	l := openLedger(t)
	task, err := l.EnqueueLabTask(ledger.LabTask{
		SessionID: "s1", CampaignID: "c1", TaskType: "review_followup", Payload: map[string]any{},
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	w, err := New(l, "worker-hb", []string{"review_followup"}, 90*time.Millisecond, time.Hour, map[string]Handler{
		"review_followup": func(_ context.Context, _ *ledger.LabTask) (map[string]any, error) {
			time.Sleep(180 * time.Millisecond)
			return nil, errors.New("premise check failed")
		},
	})
	if err != nil {
		t.Fatalf("new worker: %v", err)
	}
	if _, err := w.RunOnce(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	got, err := l.GetLabTask(task.TaskID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != "failed" || got.Result["error"] != "premise check failed" {
		t.Fatalf("task = %+v", got)
	}
}

func TestNewRefusesMissingOwnerAndTypes(t *testing.T) {
	l := openLedger(t)
	if _, err := New(l, "", []string{"x"}, time.Minute, time.Second, nil); err == nil {
		t.Fatal("empty owner must refuse")
	}
	if _, err := New(l, "w", nil, time.Minute, time.Second, nil); err == nil {
		t.Fatal("empty types must refuse")
	}
}
