package ledger

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"strings"
	"time"
)

// Schema 22 (M4): durable leased lab task queue (lab_tasks) and typed,
// schema-validated Blackboard communication envelopes persisted onto the
// hash-chained signed ledger_events stream ("blackboard_message").
//
// Strict standard SQL behind TaskQueueStore so a PostgreSQL/pgx backend can
// drop in without changing coordinator or reviewer logic.
const blackboardSchema = `
	CREATE TABLE IF NOT EXISTS lab_tasks (
		task_id TEXT PRIMARY KEY,
		campaign_id TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL DEFAULT '',
		task_type TEXT NOT NULL,
		payload_json TEXT NOT NULL DEFAULT '{}',
		result_json TEXT NOT NULL DEFAULT '{}',
		status TEXT NOT NULL DEFAULT 'queued',
		lease_owner TEXT NOT NULL DEFAULT '',
		lease_expires_at TEXT NOT NULL DEFAULT '',
		attempt_count INTEGER NOT NULL DEFAULT 0,
		max_attempts INTEGER NOT NULL DEFAULT 3,
		priority INTEGER NOT NULL DEFAULT 0,
		version INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_lab_tasks_queue ON lab_tasks(status, task_type, priority DESC, created_at ASC);
	CREATE INDEX IF NOT EXISTS idx_lab_tasks_campaign ON lab_tasks(campaign_id, status);
`

// ErrTaskNotFound is returned when a lab_task does not exist.
var ErrTaskNotFound = errors.New("lab task not found")

// ErrLeaseNotOwned is returned when a worker attempts to heartbeat/complete a task it does not own.
var ErrLeaseNotOwned = errors.New("task lease not owned by caller")

// Allowed typed Blackboard message kinds (Doc 2 §M4).
var validBlackboardTypes = map[string]bool{
	"proposal":         true,
	"review":           true,
	"objection":        true,
	"run_request":      true,
	"run_result":       true,
	"verdict":          true,
	"dispute_opened":   true,
	"dispute_resolved": true,
	"lesson_candidate": true,
	"escalation":       true,
	"digest":           true,
	"halt":             true,
}

// LabTask represents one unit of work in the durable leased task queue.
type LabTask struct {
	TaskID         string         `json:"task_id"`
	CampaignID     string         `json:"campaign_id,omitempty"`
	SessionID      string         `json:"session_id,omitempty"`
	TaskType       string         `json:"task_type"`
	Payload        map[string]any `json:"payload"`
	Result         map[string]any `json:"result,omitempty"`
	Status         string         `json:"status"` // queued | leased | completed | failed | cancelled
	LeaseOwner     string         `json:"lease_owner,omitempty"`
	LeaseExpiresAt string         `json:"lease_expires_at,omitempty"`
	AttemptCount   int            `json:"attempt_count"`
	MaxAttempts    int            `json:"max_attempts"`
	Priority       int            `json:"priority"`
	Version        int            `json:"version"`
	CreatedAt      string         `json:"created_at"`
	UpdatedAt      string         `json:"updated_at"`
}

// BlackboardEnvelope is the typed, schema-validated inter-agent message written
// onto Kubona's signed append-only ledger_events stream.
type BlackboardEnvelope struct {
	MessageID           string         `json:"message_id"`
	SessionID           string         `json:"session_id"`
	CampaignID          string         `json:"campaign_id,omitempty"`
	Type                string         `json:"type"`
	Author              string         `json:"author"`
	AuthorRole          string         `json:"author_role,omitempty"`
	TargetID            string         `json:"target_id,omitempty"`
	Reason              string         `json:"reason,omitempty"`
	EvidenceArtifactIDs []string       `json:"evidence_artifact_ids,omitempty"`
	BlindedFirstPass    bool           `json:"blinded_first_pass,omitempty"`
	TraceID             string         `json:"trace_id,omitempty"`
	Body                map[string]any `json:"body,omitempty"`
	CreatedAt           string         `json:"created_at"`
}

// TaskQueueStore is the portable repository interface for durable leased work.
type TaskQueueStore interface {
	EnqueueLabTask(task LabTask) (*LabTask, error)
	LeaseLabTask(taskTypes []string, owner string, leaseDuration time.Duration) (*LabTask, error)
	HeartbeatLabTask(taskID, owner string, extend time.Duration) error
	CompleteLabTask(taskID, owner, status string, result map[string]any) error
	ListLabTasks(campaignID, status string, limit int) ([]LabTask, error)
}

// ValidateBlackboardEnvelope enforces fail-closed typed schema rules so
// unsupported objections, ungrounded verdicts, or unknown message kinds cannot
// pollute the Blackboard.
func ValidateBlackboardEnvelope(env BlackboardEnvelope) error {
	if !validBlackboardTypes[strings.TrimSpace(env.Type)] {
		return fmt.Errorf("invalid blackboard message type %q", env.Type)
	}
	if strings.TrimSpace(env.Author) == "" {
		return fmt.Errorf("blackboard message author is required")
	}
	switch env.Type {
	case "objection":
		if strings.TrimSpace(env.TargetID) == "" {
			return fmt.Errorf("objection requires target_id")
		}
		if len(env.EvidenceArtifactIDs) == 0 {
			return fmt.Errorf("objection requires non-empty evidence_artifact_ids (no ungrounded objections)")
		}
	case "review":
		if strings.TrimSpace(env.TargetID) == "" {
			return fmt.Errorf("review requires target_id")
		}
		if strings.TrimSpace(env.AuthorRole) == "" {
			return fmt.Errorf("review requires author_role")
		}
	case "verdict":
		if strings.TrimSpace(env.TargetID) == "" {
			return fmt.Errorf("verdict requires target_id")
		}
		if len(env.EvidenceArtifactIDs) == 0 {
			return fmt.Errorf("verdict requires non-empty evidence_artifact_ids (no ungrounded verdicts)")
		}
	}
	return nil
}

// PostBlackboardMessage validates and seals one typed message onto ledger_events.
func (l *Ledger) PostBlackboardMessage(env BlackboardEnvelope) (*BlackboardEnvelope, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	if err := ValidateBlackboardEnvelope(env); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if env.CreatedAt == "" {
		env.CreatedAt = now
	}
	if env.MessageID == "" {
		h := kcrypto.HashSHA256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s", env.SessionID, env.Type, env.Author, env.TargetID, now)))
		env.MessageID = "bb_" + hex.EncodeToString(h[:])[:16]
	}
	if env.Body == nil {
		env.Body = map[string]any{}
	}
	payload := map[string]any{
		"message_id":            env.MessageID,
		"session_id":            env.SessionID,
		"campaign_id":           env.CampaignID,
		"type":                  env.Type,
		"author":                env.Author,
		"author_role":           env.AuthorRole,
		"target_id":             env.TargetID,
		"reason":                env.Reason,
		"evidence_artifact_ids": env.EvidenceArtifactIDs,
		"blinded_first_pass":    env.BlindedFirstPass,
		"trace_id":              env.TraceID,
		"body":                  env.Body,
		"created_at":            env.CreatedAt,
	}
	if err := l.AppendEvent(env.SessionID, "blackboard_message", payload); err != nil {
		return nil, fmt.Errorf("seal blackboard_message: %w", err)
	}
	return &env, nil
}

// ListBlackboardMessages projects typed Blackboard messages from ledger_events.
func (l *Ledger) ListBlackboardMessages(sessionID, campaignID, msgType string, limit int) ([]BlackboardEnvelope, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	l.lock.RLock()
	defer l.lock.RUnlock()

	q := `SELECT payload FROM ledger_events WHERE event_type = 'blackboard_message'`
	var args []any
	if s := strings.TrimSpace(sessionID); s != "" {
		q += ` AND session_id = ?`
		args = append(args, s)
	}
	// When filtering in Go by campaign_id or type, scan without a small SQL
	// LIMIT so matching rows behind other campaigns/types are never dropped.
	if strings.TrimSpace(campaignID) == "" && strings.TrimSpace(msgType) == "" {
		q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d`, limit)
	} else {
		q += ` ORDER BY id DESC LIMIT 5000`
	}
	rows, err := l.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []BlackboardEnvelope{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var env BlackboardEnvelope
		if json.Unmarshal([]byte(raw), &env) != nil {
			continue
		}
		if campaignID != "" && env.CampaignID != campaignID {
			continue
		}
		if msgType != "" && env.Type != msgType {
			continue
		}
		out = append(out, env)
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

func (l *Ledger) EnqueueLabTask(task LabTask) (*LabTask, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	task.TaskType = strings.TrimSpace(task.TaskType)
	if task.TaskType == "" {
		return nil, fmt.Errorf("task_type is required")
	}
	now := formatSortableUTC(time.Now())
	if task.TaskID == "" {
		h := kcrypto.HashSHA256([]byte(fmt.Sprintf("%s|%s|%s|%s", task.CampaignID, task.SessionID, task.TaskType, now)))
		task.TaskID = "task_" + hex.EncodeToString(h[:])[:16]
	}
	if task.Payload == nil {
		task.Payload = map[string]any{}
	}
	if task.MaxAttempts <= 0 {
		task.MaxAttempts = 3
	}
	task.Status = "queued"
	task.Version = 1
	task.CreatedAt = now
	task.UpdatedAt = now
	payloadRaw, _ := json.Marshal(task.Payload)

	l.lock.Lock()
	defer l.lock.Unlock()
	if _, err := l.db.Exec(`INSERT INTO lab_tasks (
		task_id, campaign_id, session_id, task_type, payload_json, result_json,
		status, lease_owner, lease_expires_at, attempt_count, max_attempts, priority, version, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, '{}', 'queued', '', '', 0, ?, ?, 1, ?, ?)`,
		task.TaskID, task.CampaignID, task.SessionID, task.TaskType, string(payloadRaw),
		task.MaxAttempts, task.Priority, task.CreatedAt, task.UpdatedAt); err != nil {
		return nil, fmt.Errorf("enqueue lab_task: %w", err)
	}
	return &task, nil
}

// GetLabTask returns one durable lab task by ID.
func (l *Ledger) GetLabTask(taskID string) (*LabTask, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	l.lock.RLock()
	defer l.lock.RUnlock()
	var t LabTask
	var payloadRaw, resultRaw string
	err := l.db.QueryRow(`SELECT task_id, campaign_id, session_id, task_type, payload_json, result_json,
		status, lease_owner, lease_expires_at, attempt_count, max_attempts, priority, version, created_at, updated_at
		FROM lab_tasks WHERE task_id = ?`, strings.TrimSpace(taskID)).Scan(
		&t.TaskID, &t.CampaignID, &t.SessionID, &t.TaskType, &payloadRaw, &resultRaw,
		&t.Status, &t.LeaseOwner, &t.LeaseExpiresAt, &t.AttemptCount, &t.MaxAttempts, &t.Priority, &t.Version, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTaskNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Payload = map[string]any{}
	_ = json.Unmarshal([]byte(payloadRaw), &t.Payload)
	t.Result = map[string]any{}
	_ = json.Unmarshal([]byte(resultRaw), &t.Result)
	return &t, nil
}

// LeaseLabTask atomically claims the highest-priority queued (or expired-lease)
// task matching taskTypes using optimistic CAS on version.
func (l *Ledger) LeaseLabTask(taskTypes []string, owner string, leaseDuration time.Duration) (*LabTask, error) {
	return l.LeaseLabTaskForSession("", taskTypes, owner, leaseDuration)
}

// LeaseLabTaskForSession atomically claims the highest-priority queued task
// optionally scoped to sessionID.
func (l *Ledger) LeaseLabTaskForSession(sessionID string, taskTypes []string, owner string, leaseDuration time.Duration) (*LabTask, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return nil, fmt.Errorf("lease owner is required")
	}
	if leaseDuration <= 0 {
		leaseDuration = 5 * time.Minute
	}
	nowTime := time.Now().UTC()
	now := formatSortableUTC(nowTime)
	expires := formatSortableUTC(nowTime.Add(leaseDuration))

	l.lock.Lock()
	defer l.lock.Unlock()

	// Reclaim expired leases cleanly before selecting next task.
	_, _ = l.db.Exec(`UPDATE lab_tasks SET status = 'queued', lease_owner = '', lease_expires_at = '', version = version + 1, updated_at = ?
		WHERE status = 'leased' AND lease_expires_at != '' AND lease_expires_at <= ? AND attempt_count < max_attempts`, now, now)
	_, _ = l.db.Exec(`UPDATE lab_tasks SET status = 'failed', lease_owner = '', lease_expires_at = '', version = version + 1, updated_at = ?
		WHERE status = 'leased' AND lease_expires_at != '' AND lease_expires_at <= ? AND attempt_count >= max_attempts`, now, now)

	q := `SELECT task_id, campaign_id, session_id, task_type, payload_json, result_json,
		status, lease_owner, lease_expires_at, attempt_count, max_attempts, priority, version, created_at, updated_at
		FROM lab_tasks WHERE status = 'queued'`
	var args []any
	if sid := strings.TrimSpace(sessionID); sid != "" {
		q += ` AND session_id = ?`
		args = append(args, sid)
	}
	if len(taskTypes) > 0 {
		ph := make([]string, len(taskTypes))
		for i, tt := range taskTypes {
			ph[i] = "?"
			args = append(args, strings.TrimSpace(tt))
		}
		q += ` AND task_type IN (` + strings.Join(ph, ",") + `)`
	}
	q += ` ORDER BY priority DESC, created_at ASC LIMIT 1`

	var t LabTask
	var payloadRaw, resultRaw string
	err := l.db.QueryRow(q, args...).Scan(
		&t.TaskID, &t.CampaignID, &t.SessionID, &t.TaskType, &payloadRaw, &resultRaw,
		&t.Status, &t.LeaseOwner, &t.LeaseExpiresAt, &t.AttemptCount, &t.MaxAttempts, &t.Priority, &t.Version, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	res, err := l.db.Exec(`UPDATE lab_tasks SET status = 'leased', lease_owner = ?, lease_expires_at = ?,
		attempt_count = attempt_count + 1, version = version + 1, updated_at = ?
		WHERE task_id = ? AND version = ?`, owner, expires, now, t.TaskID, t.Version)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrVersionConflict
	}
	t.Status = "leased"
	t.LeaseOwner = owner
	t.LeaseExpiresAt = expires
	t.AttemptCount++
	t.Version++
	t.UpdatedAt = now
	t.Payload = map[string]any{}
	_ = json.Unmarshal([]byte(payloadRaw), &t.Payload)
	if resultRaw != "" && resultRaw != "{}" {
		t.Result = map[string]any{}
		_ = json.Unmarshal([]byte(resultRaw), &t.Result)
	}
	return &t, nil
}

// LeaseLabTaskByID claims exactly one enqueued task, never a different
// highest-priority task. RunCycle enqueues its own task and must execute that
// task, not whichever unrelated task happens to sort first.
func (l *Ledger) LeaseLabTaskByID(taskID, sessionID, owner string, leaseDuration time.Duration) (*LabTask, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	taskID = strings.TrimSpace(taskID)
	owner = strings.TrimSpace(owner)
	if taskID == "" {
		return nil, fmt.Errorf("task_id is required")
	}
	if owner == "" {
		return nil, fmt.Errorf("lease owner is required")
	}
	if leaseDuration <= 0 {
		leaseDuration = 5 * time.Minute
	}
	nowTime := time.Now().UTC()
	now := formatSortableUTC(nowTime)
	expires := formatSortableUTC(nowTime.Add(leaseDuration))

	l.lock.Lock()
	defer l.lock.Unlock()
	t, err := l.getLabTaskLocked(taskID)
	if err != nil {
		return nil, err
	}
	if sid := strings.TrimSpace(sessionID); sid != "" && t.SessionID != sid {
		return nil, fmt.Errorf("task %s belongs to session %q, not %q", taskID, t.SessionID, sid)
	}
	if t.Status != "queued" && !(t.Status == "leased" && t.LeaseExpiresAt != "" && t.LeaseExpiresAt <= now) {
		return nil, ErrLeaseNotOwned
	}
	res, err := l.db.Exec(`UPDATE lab_tasks SET status = 'leased', lease_owner = ?, lease_expires_at = ?,
		attempt_count = attempt_count + 1, version = version + 1, updated_at = ?
		WHERE task_id = ? AND version = ?`, owner, expires, now, t.TaskID, t.Version)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrVersionConflict
	}
	t.Status = "leased"
	t.LeaseOwner = owner
	t.LeaseExpiresAt = expires
	t.AttemptCount++
	t.Version++
	t.UpdatedAt = now
	return t, nil
}

func (l *Ledger) getLabTaskLocked(taskID string) (*LabTask, error) {
	var t LabTask
	var payloadRaw, resultRaw string
	err := l.db.QueryRow(`SELECT task_id, campaign_id, session_id, task_type, payload_json, result_json,
		status, lease_owner, lease_expires_at, attempt_count, max_attempts, priority, version, created_at, updated_at
		FROM lab_tasks WHERE task_id = ?`, strings.TrimSpace(taskID)).Scan(
		&t.TaskID, &t.CampaignID, &t.SessionID, &t.TaskType, &payloadRaw, &resultRaw,
		&t.Status, &t.LeaseOwner, &t.LeaseExpiresAt, &t.AttemptCount, &t.MaxAttempts, &t.Priority, &t.Version, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTaskNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Payload = map[string]any{}
	_ = json.Unmarshal([]byte(payloadRaw), &t.Payload)
	t.Result = map[string]any{}
	_ = json.Unmarshal([]byte(resultRaw), &t.Result)
	return &t, nil
}

func (l *Ledger) HeartbeatLabTask(taskID, owner string, extend time.Duration) error {
	if l == nil || l.db == nil {
		return fmt.Errorf("ledger not initialized")
	}
	if extend <= 0 {
		extend = 5 * time.Minute
	}
	nowTime := time.Now().UTC()
	now := formatSortableUTC(nowTime)
	expires := formatSortableUTC(nowTime.Add(extend))
	l.lock.Lock()
	defer l.lock.Unlock()
	res, err := l.db.Exec(`UPDATE lab_tasks SET lease_expires_at = ?, updated_at = ?, version = version + 1
		WHERE task_id = ? AND lease_owner = ? AND status = 'leased' AND lease_expires_at > ?`,
		expires, now, strings.TrimSpace(taskID), strings.TrimSpace(owner), now)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLeaseNotOwned
	}
	return nil
}

func (l *Ledger) CompleteLabTask(taskID, owner, status string, result map[string]any) error {
	if l == nil || l.db == nil {
		return fmt.Errorf("ledger not initialized")
	}
	status = strings.TrimSpace(status)
	if status != "completed" && status != "failed" && status != "cancelled" {
		return fmt.Errorf("terminal task status must be completed|failed|cancelled, got %q", status)
	}
	if result == nil {
		result = map[string]any{}
	}
	resRaw, _ := json.Marshal(result)
	now := formatSortableUTC(time.Now())

	l.lock.Lock()
	defer l.lock.Unlock()
	res, err := l.db.Exec(`UPDATE lab_tasks SET status = ?, result_json = ?, lease_expires_at = '', version = version + 1, updated_at = ?
		WHERE task_id = ? AND lease_owner = ? AND status = 'leased' AND lease_expires_at > ?`,
		status, string(resRaw), now, strings.TrimSpace(taskID), strings.TrimSpace(owner), now)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLeaseNotOwned
	}
	return nil
}

func (l *Ledger) ListLabTasks(campaignID, status string, limit int) ([]LabTask, error) {
	return l.ListLabTasksForSession("", campaignID, status, limit)
}

func (l *Ledger) ListLabTasksForSession(sessionID, campaignID, status string, limit int) ([]LabTask, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	l.lock.RLock()
	defer l.lock.RUnlock()

	q := `SELECT task_id, campaign_id, session_id, task_type, payload_json, result_json,
		status, lease_owner, lease_expires_at, attempt_count, max_attempts, priority, version, created_at, updated_at
		FROM lab_tasks`
	var conds []string
	var args []any
	if s := strings.TrimSpace(sessionID); s != "" {
		conds = append(conds, `session_id = ?`)
		args = append(args, s)
	}
	if s := strings.TrimSpace(campaignID); s != "" {
		conds = append(conds, `campaign_id = ?`)
		args = append(args, s)
	}
	if s := strings.TrimSpace(status); s != "" {
		conds = append(conds, `status = ?`)
		args = append(args, s)
	}
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	q += fmt.Sprintf(` ORDER BY priority DESC, created_at DESC LIMIT %d`, limit)

	rows, err := l.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []LabTask{}
	for rows.Next() {
		var t LabTask
		var payloadRaw, resultRaw string
		if err := rows.Scan(&t.TaskID, &t.CampaignID, &t.SessionID, &t.TaskType, &payloadRaw, &resultRaw,
			&t.Status, &t.LeaseOwner, &t.LeaseExpiresAt, &t.AttemptCount, &t.MaxAttempts, &t.Priority, &t.Version, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		t.Payload = map[string]any{}
		_ = json.Unmarshal([]byte(payloadRaw), &t.Payload)
		t.Result = map[string]any{}
		_ = json.Unmarshal([]byte(resultRaw), &t.Result)
		out = append(out, t)
	}
	return out, rows.Err()
}
