// Package labworker consumes durable leased lab_tasks in the background.
//
// The blackboard coordinator executes its own qec_verify_run task
// synchronously; this worker owns task types that are queued for asynchronous
// processing (for example review_followup). It leases by allowlist, heartbeats
// while a handler runs, and always settles the row as completed or failed —
// a task is never silently left leased after a handler error.
package labworker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// Handler executes one leased task and returns its structured result.
type Handler func(ctx context.Context, task *ledger.LabTask) (map[string]any, error)

// Metrics is the worker's observable health snapshot.
type Metrics struct {
	Owner     string    `json:"owner"`
	Types     []string  `json:"task_types"`
	Running   bool      `json:"running"`
	Completed uint64    `json:"completed"`
	Failed    uint64    `json:"failed"`
	Leased    uint64    `json:"leased"`
	LastPoll  time.Time `json:"last_poll,omitempty"`
	LastError string    `json:"last_error,omitempty"`
}

// Worker polls the leased queue and dispatches registered handlers.
type Worker struct {
	ledger   *ledger.Ledger
	owner    string
	types    []string
	lease    time.Duration
	interval time.Duration
	handlers map[string]Handler

	mu        sync.RWMutex
	running   bool
	lastPoll  time.Time
	lastError string
	completed atomic.Uint64
	failed    atomic.Uint64
	leased    atomic.Uint64

	cancel context.CancelFunc
	done   chan struct{}
}

// New builds a worker. Owner must be non-empty so leases are attributable.
func New(l *ledger.Ledger, owner string, taskTypes []string, lease, interval time.Duration, handlers map[string]Handler) (*Worker, error) {
	if l == nil {
		return nil, errors.New("labworker: ledger is required")
	}
	if owner == "" {
		return nil, errors.New("labworker: owner is required")
	}
	if len(taskTypes) == 0 {
		return nil, errors.New("labworker: at least one task type is required")
	}
	if lease <= 0 {
		lease = 2 * time.Minute
	}
	if interval <= 0 {
		interval = time.Second
	}
	cp := append([]string(nil), taskTypes...)
	return &Worker{ledger: l, owner: owner, types: cp, lease: lease, interval: interval, handlers: handlers, done: make(chan struct{})}, nil
}

// Start launches the polling loop until ctx is cancelled or Stop is called.
func (w *Worker) Start(ctx context.Context) {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	w.running = true
	w.done = make(chan struct{})
	w.mu.Unlock()

	go func() {
		defer close(w.done)
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				if _, err := w.RunOnce(runCtx); err != nil {
					w.setError(err)
				}
			}
		}
	}()
}

// Stop cancels the loop and waits for the active iteration to settle.
func (w *Worker) Stop() {
	w.mu.Lock()
	cancel := w.cancel
	done := w.done
	w.running = false
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// RunOnce leases at most one eligible task and executes it. It returns true
// when a task was claimed, false when the queue was empty.
func (w *Worker) RunOnce(ctx context.Context) (bool, error) {
	w.mu.Lock()
	w.lastPoll = time.Now().UTC()
	w.mu.Unlock()
	task, err := w.ledger.LeaseLabTaskForSession("", w.types, w.owner, w.lease)
	if err != nil {
		if errors.Is(err, ledger.ErrTaskNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("lease: %w", err)
	}
	if task == nil {
		return false, nil
	}
	w.leased.Add(1)

	handler := w.handlers[task.TaskType]
	if handler == nil {
		w.failed.Add(1)
		_ = w.ledger.CompleteLabTask(task.TaskID, w.owner, "failed", map[string]any{
			"error": fmt.Sprintf("no executor registered for task type %q", task.TaskType),
		})
		return true, nil
	}

	hbCtx, hbCancel := context.WithCancel(ctx)
	var hbWG sync.WaitGroup
	hbWG.Add(1)
	go func() {
		defer hbWG.Done()
		t := time.NewTicker(w.lease / 3)
		defer t.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-t.C:
				if err := w.ledger.HeartbeatLabTask(task.TaskID, w.owner, w.lease); err != nil {
					slog.Warn("[labworker] heartbeat failed", "task", task.TaskID, "error", err)
				}
			}
		}
	}()
	result, runErr := handler(ctx, task)
	hbCancel()
	hbWG.Wait()

	status := "completed"
	payload := result
	if runErr != nil {
		status = "failed"
		payload = map[string]any{"error": runErr.Error()}
	}
	if result == nil {
		result = map[string]any{}
	}
	if runErr == nil {
		payload = result
	}
	if err := w.ledger.CompleteLabTask(task.TaskID, w.owner, status, payload); err != nil {
		return true, fmt.Errorf("complete %s: %w", task.TaskID, err)
	}
	if runErr != nil {
		w.failed.Add(1)
	} else {
		w.completed.Add(1)
	}
	return true, nil
}

// Metrics returns a snapshot suitable for an operator health route.
func (w *Worker) Metrics() Metrics {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return Metrics{
		Owner: w.owner, Types: append([]string(nil), w.types...), Running: w.running,
		Completed: w.completed.Load(), Failed: w.failed.Load(), Leased: w.leased.Load(),
		LastPoll: w.lastPoll, LastError: w.lastError,
	}
}

func (w *Worker) setError(err error) {
	w.mu.Lock()
	w.lastError = err.Error()
	w.mu.Unlock()
	slog.Warn("[labworker] poll failed", "error", err)
}
