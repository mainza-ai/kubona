package ledger

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Schema 23 (Waves 5-6): Server-owned Autonomous Mission Control Plane
// (missions, mission_steps, mission_events, mission_checkpoints with ESTRA
// workspace branching/re-anchoring and real human_minutes oversight) plus
// tenant-scoped Experiment Atoms, Literature TTL cache, and Alien Sampler
// proposals.
const missionsSchema = `
CREATE TABLE IF NOT EXISTS missions (
	mission_id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL,
	tenant_id TEXT NOT NULL DEFAULT '',
	objective TEXT NOT NULL,
	domain TEXT NOT NULL DEFAULT 'experiment',
	status TEXT NOT NULL DEFAULT 'draft',
	novelty_class TEXT NOT NULL DEFAULT 'reproduction',
	risk_level TEXT NOT NULL DEFAULT 'low',
	doc_json TEXT NOT NULL,
	lease_owner TEXT NOT NULL DEFAULT '',
	lease_until TEXT NOT NULL DEFAULT '',
	checkpoint INTEGER NOT NULL DEFAULT 0,
	budget_committed_micro_usd INTEGER NOT NULL DEFAULT 0,
	measured_spend_micro_usd INTEGER NOT NULL DEFAULT 0,
	human_minutes REAL NOT NULL DEFAULT 0,
	approvals_required INTEGER NOT NULL DEFAULT 0,
	approvals_granted INTEGER NOT NULL DEFAULT 0,
	waiting_since TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_missions_session ON missions(session_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_missions_tenant ON missions(tenant_id, status);

CREATE TABLE IF NOT EXISTS mission_steps (
	step_id TEXT PRIMARY KEY,
	mission_id TEXT NOT NULL,
	step_index INTEGER NOT NULL,
	action TEXT NOT NULL,
	status TEXT NOT NULL,
	summary TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	job_id TEXT NOT NULL DEFAULT '',
	plan_id TEXT NOT NULL DEFAULT '',
	blame_json TEXT NOT NULL DEFAULT '{}',
	evidence_json TEXT NOT NULL DEFAULT '{}',
	folded_card_json TEXT NOT NULL DEFAULT '{}',
	started_at TEXT NOT NULL,
	ended_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_mission_steps_mission ON mission_steps(mission_id, step_index ASC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_mission_steps_unique_idx ON mission_steps(mission_id, step_index);

CREATE TABLE IF NOT EXISTS mission_events (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	mission_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	event_type TEXT NOT NULL,
	payload_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mission_events_mission ON mission_events(mission_id, seq ASC);

CREATE TABLE IF NOT EXISTS mission_checkpoints (
	checkpoint_id TEXT PRIMARY KEY,
	mission_id TEXT NOT NULL,
	parent_checkpoint_id TEXT NOT NULL DEFAULT '',
	step_index INTEGER NOT NULL DEFAULT 0,
	branch_label TEXT NOT NULL DEFAULT 'main',
	state_json TEXT NOT NULL DEFAULT '{}',
	artifact_digest TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mission_checkpoints_mission ON mission_checkpoints(mission_id, created_at DESC);

CREATE TABLE IF NOT EXISTS experiment_atoms (
	atom_id TEXT PRIMARY KEY,
	tenant_id TEXT NOT NULL,
	session_id TEXT NOT NULL DEFAULT '',
	atom_type TEXT NOT NULL,
	label TEXT NOT NULL,
	source_kind TEXT NOT NULL DEFAULT '',
	source_id TEXT NOT NULL DEFAULT '',
	is_negative INTEGER NOT NULL DEFAULT 0,
	metadata_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_experiment_atoms_tenant ON experiment_atoms(tenant_id, atom_type, created_at DESC);

CREATE TABLE IF NOT EXISTS literature_cache (
	cache_key TEXT PRIMARY KEY,
	provider TEXT NOT NULL,
	query_hash TEXT NOT NULL,
	payload_json TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_literature_cache_expires ON literature_cache(expires_at);

CREATE TABLE IF NOT EXISTS alien_proposals (
	proposal_id TEXT PRIMARY KEY,
	tenant_id TEXT NOT NULL,
	session_id TEXT NOT NULL DEFAULT '',
	atoms_json TEXT NOT NULL,
	statement TEXT NOT NULL,
	spec_patch_json TEXT NOT NULL DEFAULT '{}',
	coherence REAL NOT NULL DEFAULT 0,
	cognitive_availability REAL NOT NULL DEFAULT 0,
	execution_availability REAL NOT NULL DEFAULT 0,
	alienness_score REAL NOT NULL DEFAULT 0,
	vendi_diversity REAL NOT NULL DEFAULT 0,
	dual_use_status TEXT NOT NULL DEFAULT 'clear',
	status TEXT NOT NULL DEFAULT 'proposed',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_alien_proposals_tenant ON alien_proposals(tenant_id, created_at DESC);
`

// MissionRow represents a server-owned durable mission record in SQLite.
type MissionRow struct {
	MissionID            string  `json:"mission_id"`
	SessionID            string  `json:"session_id"`
	TenantID             string  `json:"tenant_id"`
	Objective            string  `json:"objective"`
	Domain               string  `json:"domain"`
	Status               string  `json:"status"`
	NoveltyClass         string  `json:"novelty_class"`
	RiskLevel            string  `json:"risk_level"`
	DocJSON              string  `json:"doc_json"`
	LeaseOwner           string  `json:"lease_owner,omitempty"`
	LeaseUntil           string  `json:"lease_until,omitempty"`
	Checkpoint           int     `json:"checkpoint"`
	BudgetCommittedMicro int64   `json:"budget_committed_micro_usd"`
	MeasuredSpendMicro   int64   `json:"measured_spend_micro_usd"`
	HumanMinutes         float64 `json:"human_minutes"`
	ApprovalsRequired    int     `json:"approvals_required"`
	ApprovalsGranted     int     `json:"approvals_granted"`
	WaitingSince         string  `json:"waiting_since,omitempty"`
	CreatedAt            string  `json:"created_at"`
	UpdatedAt            string  `json:"updated_at"`
}

// MissionStepRow is one bounded mission execution step with optional Blame and Folded Card.
type MissionStepRow struct {
	StepID     string          `json:"step_id"`
	MissionID  string          `json:"mission_id"`
	StepIndex  int             `json:"step_index"`
	Action     string          `json:"action"`
	Status     string          `json:"status"`
	Summary    string          `json:"summary"`
	Reason     string          `json:"reason,omitempty"`
	JobID      string          `json:"job_id,omitempty"`
	PlanID     string          `json:"plan_id,omitempty"`
	Blame      json.RawMessage `json:"blame,omitempty"`
	Evidence   json.RawMessage `json:"evidence,omitempty"`
	FoldedCard json.RawMessage `json:"folded_card,omitempty"`
	StartedAt  string          `json:"started_at"`
	EndedAt    string          `json:"ended_at,omitempty"`
}

// MissionEventRow is an append-only mission event for SSE streaming and audit.
type MissionEventRow struct {
	Seq       int64           `json:"seq"`
	MissionID string          `json:"mission_id"`
	SessionID string          `json:"session_id"`
	EventType string          `json:"event_type"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt string          `json:"created_at"`
}

// MissionCheckpointRow is an ESTRA workspace checkpoint / branch anchor.
type MissionCheckpointRow struct {
	CheckpointID       string          `json:"checkpoint_id"`
	MissionID          string          `json:"mission_id"`
	ParentCheckpointID string          `json:"parent_checkpoint_id,omitempty"`
	StepIndex          int             `json:"step_index"`
	BranchLabel        string          `json:"branch_label"`
	State              json.RawMessage `json:"state"`
	ArtifactDigest     string          `json:"artifact_digest,omitempty"`
	CreatedAt          string          `json:"created_at"`
}

// UpsertMission persists a server-owned mission document in SQLite.
func (l *Ledger) UpsertMission(row MissionRow) error {
	if l == nil || l.db == nil {
		return errors.New("ledger unavailable")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if row.CreatedAt == "" {
		row.CreatedAt = now
	}
	row.UpdatedAt = now
	if strings.TrimSpace(row.NoveltyClass) == "" {
		row.NoveltyClass = "reproduction"
	}
	if strings.TrimSpace(row.RiskLevel) == "" {
		row.RiskLevel = "low"
	}
	_, err := l.db.Exec(`
		INSERT INTO missions (
			mission_id, session_id, tenant_id, objective, domain, status,
			novelty_class, risk_level, doc_json, lease_owner, lease_until,
			checkpoint, budget_committed_micro_usd, measured_spend_micro_usd,
			human_minutes, approvals_required, approvals_granted, waiting_since,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(mission_id) DO UPDATE SET
			objective = excluded.objective,
			domain = excluded.domain,
			status = excluded.status,
			novelty_class = excluded.novelty_class,
			risk_level = excluded.risk_level,
			doc_json = excluded.doc_json,
			lease_owner = excluded.lease_owner,
			lease_until = excluded.lease_until,
			checkpoint = excluded.checkpoint,
			budget_committed_micro_usd = excluded.budget_committed_micro_usd,
			measured_spend_micro_usd = excluded.measured_spend_micro_usd,
			human_minutes = excluded.human_minutes,
			approvals_required = excluded.approvals_required,
			approvals_granted = excluded.approvals_granted,
			waiting_since = excluded.waiting_since,
			updated_at = excluded.updated_at
		WHERE missions.session_id = excluded.session_id`,
		row.MissionID, row.SessionID, row.TenantID, row.Objective, row.Domain, row.Status,
		row.NoveltyClass, row.RiskLevel, row.DocJSON, row.LeaseOwner, row.LeaseUntil,
		row.Checkpoint, row.BudgetCommittedMicro, row.MeasuredSpendMicro,
		row.HumanMinutes, row.ApprovalsRequired, row.ApprovalsGranted, row.WaitingSince,
		row.CreatedAt, row.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("upsert mission %s: %w", row.MissionID, err)
	}
	return nil
}

// MissionExistsInOtherSession reports whether missionID already exists under a
// different session, preventing silent ON CONFLICT no-ops on cross-session create.
func (l *Ledger) MissionExistsInOtherSession(sessionID, missionID string) (bool, error) {
	if l == nil || l.db == nil {
		return false, nil
	}
	var existingSession string
	err := l.db.QueryRow(`SELECT session_id FROM missions WHERE mission_id = ?`, missionID).Scan(&existingSession)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return existingSession != sessionID, nil
}

// GetMission fetches a mission strictly scoped to sessionID.
func (l *Ledger) GetMission(sessionID, missionID string) (*MissionRow, error) {
	if l == nil || l.db == nil {
		return nil, sql.ErrNoRows
	}
	var r MissionRow
	err := l.db.QueryRow(`
		SELECT mission_id, session_id, tenant_id, objective, domain, status,
		       novelty_class, risk_level, doc_json, lease_owner, lease_until,
		       checkpoint, budget_committed_micro_usd, measured_spend_micro_usd,
		       human_minutes, approvals_required, approvals_granted, waiting_since,
		       created_at, updated_at
		FROM missions WHERE mission_id = ? AND session_id = ?`, missionID, sessionID,
	).Scan(
		&r.MissionID, &r.SessionID, &r.TenantID, &r.Objective, &r.Domain, &r.Status,
		&r.NoveltyClass, &r.RiskLevel, &r.DocJSON, &r.LeaseOwner, &r.LeaseUntil,
		&r.Checkpoint, &r.BudgetCommittedMicro, &r.MeasuredSpendMicro,
		&r.HumanMinutes, &r.ApprovalsRequired, &r.ApprovalsGranted, &r.WaitingSince,
		&r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ListMissions returns all missions belonging to sessionID ordered newest-first.
func (l *Ledger) ListMissions(sessionID string) ([]MissionRow, error) {
	if l == nil || l.db == nil {
		return nil, nil
	}
	rows, err := l.db.Query(`
		SELECT mission_id, session_id, tenant_id, objective, domain, status,
		       novelty_class, risk_level, doc_json, lease_owner, lease_until,
		       checkpoint, budget_committed_micro_usd, measured_spend_micro_usd,
		       human_minutes, approvals_required, approvals_granted, waiting_since,
		       created_at, updated_at
		FROM missions WHERE session_id = ? ORDER BY updated_at DESC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MissionRow, 0)
	for rows.Next() {
		var r MissionRow
		if err := rows.Scan(
			&r.MissionID, &r.SessionID, &r.TenantID, &r.Objective, &r.Domain, &r.Status,
			&r.NoveltyClass, &r.RiskLevel, &r.DocJSON, &r.LeaseOwner, &r.LeaseUntil,
			&r.Checkpoint, &r.BudgetCommittedMicro, &r.MeasuredSpendMicro,
			&r.HumanMinutes, &r.ApprovalsRequired, &r.ApprovalsGranted, &r.WaitingSince,
			&r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

var ErrMissionConflict = errors.New("mission lease or step conflict")

// AcquireMissionLease atomically claims an expired or unowned mission lease.
// Same-owner re-entry is intentionally refused (RT-07) so concurrent callers
// cannot bypass mutual exclusion; use RenewMissionLease for explicit renewals.
func (l *Ledger) AcquireMissionLease(sessionID, missionID, owner string, ttl time.Duration) (bool, error) {
	if l == nil || l.db == nil {
		return false, errors.New("ledger unavailable")
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	untilStr := now.Add(ttl).Format(time.RFC3339)
	res, err := l.db.Exec(`
		UPDATE missions
		SET lease_owner = ?, lease_until = ?, updated_at = ?
		WHERE mission_id = ? AND session_id = ?
		  AND (lease_owner = '' OR lease_until = '' OR lease_until < ?)`,
		owner, untilStr, nowStr, missionID, sessionID, nowStr,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// RenewMissionLease extends an active lease held by the exact current owner.
func (l *Ledger) RenewMissionLease(sessionID, missionID, owner string, ttl time.Duration) (bool, error) {
	if l == nil || l.db == nil {
		return false, errors.New("ledger unavailable")
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	untilStr := now.Add(ttl).Format(time.RFC3339)
	res, err := l.db.Exec(`
		UPDATE missions
		SET lease_until = ?, updated_at = ?
		WHERE mission_id = ? AND session_id = ? AND lease_owner = ? AND lease_until >= ?`,
		untilStr, nowStr, missionID, sessionID, owner, nowStr,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ReleaseMissionLease clears the lease held by owner (or unconditionally if owner == "").
func (l *Ledger) ReleaseMissionLease(sessionID, missionID, owner string) error {
	if l == nil || l.db == nil {
		return nil
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	if owner == "" {
		_, err := l.db.Exec(`UPDATE missions SET lease_owner = '', lease_until = '', updated_at = ? WHERE mission_id = ? AND session_id = ?`, nowStr, missionID, sessionID)
		return err
	}
	_, err := l.db.Exec(`UPDATE missions SET lease_owner = '', lease_until = '', updated_at = ? WHERE mission_id = ? AND session_id = ? AND lease_owner = ?`, nowStr, missionID, sessionID, owner)
	return err
}

// AppendMissionStep records one executed mission step in SQLite.
func (l *Ledger) AppendMissionStep(step MissionStepRow) error {
	if l == nil || l.db == nil {
		return errors.New("ledger unavailable")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if step.StartedAt == "" {
		step.StartedAt = now
	}
	if len(step.Blame) == 0 {
		step.Blame = json.RawMessage(`{}`)
	}
	if len(step.Evidence) == 0 {
		step.Evidence = json.RawMessage(`{}`)
	}
	if len(step.FoldedCard) == 0 {
		step.FoldedCard = json.RawMessage(`{}`)
	}
	_, err := l.db.Exec(`
		INSERT INTO mission_steps (
			step_id, mission_id, step_index, action, status, summary, reason,
			job_id, plan_id, blame_json, evidence_json, folded_card_json, started_at, ended_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		step.StepID, step.MissionID, step.StepIndex, step.Action, step.Status, step.Summary, step.Reason,
		step.JobID, step.PlanID, string(step.Blame), string(step.Evidence), string(step.FoldedCard), step.StartedAt, step.EndedAt,
	)
	if err != nil && (strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "PRIMARY KEY")) {
		return fmt.Errorf("%w: %v", ErrMissionConflict, err)
	}
	return err
}

// UpdateMissionStep updates a durable running mission step to its settled state.
func (l *Ledger) UpdateMissionStep(step MissionStepRow) error {
	if l == nil || l.db == nil {
		return errors.New("ledger unavailable")
	}
	if len(step.Blame) == 0 {
		step.Blame = json.RawMessage(`{}`)
	}
	if len(step.Evidence) == 0 {
		step.Evidence = json.RawMessage(`{}`)
	}
	if len(step.FoldedCard) == 0 {
		step.FoldedCard = json.RawMessage(`{}`)
	}
	_, err := l.db.Exec(`
		UPDATE mission_steps
		SET status = ?, summary = ?, reason = ?, job_id = ?, plan_id = ?,
		    blame_json = ?, evidence_json = ?, folded_card_json = ?, ended_at = ?
		WHERE step_id = ? AND mission_id = ?`,
		step.Status, step.Summary, step.Reason, step.JobID, step.PlanID,
		string(step.Blame), string(step.Evidence), string(step.FoldedCard), step.EndedAt,
		step.StepID, step.MissionID,
	)
	return err
}

// ReconcileOrphanMissionSteps settles any mission_steps left in "running" after
// a crash or lease expiry so missions never stay permanently wedged.
func (l *Ledger) ReconcileOrphanMissionSteps() (int, error) {
	if l == nil || l.db == nil {
		return 0, nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := l.db.Exec(`
		UPDATE mission_steps
		SET status = 'failed',
		    reason = 'reconciled orphan running step after runner restart or lease expiry',
		    ended_at = ?
		WHERE status = 'running'
		  AND mission_id IN (
		      SELECT mission_id FROM missions
		      WHERE lease_owner = '' OR lease_until = '' OR lease_until < ?
		  )`, now, now)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ListMissionSteps returns ordered steps for a mission.
func (l *Ledger) ListMissionSteps(missionID string) ([]MissionStepRow, error) {
	if l == nil || l.db == nil {
		return nil, nil
	}
	rows, err := l.db.Query(`
		SELECT step_id, mission_id, step_index, action, status, summary, reason,
		       job_id, plan_id, blame_json, evidence_json, folded_card_json, started_at, ended_at
		FROM mission_steps WHERE mission_id = ? ORDER BY step_index ASC`, missionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MissionStepRow, 0)
	for rows.Next() {
		var s MissionStepRow
		var blame, ev, card string
		if err := rows.Scan(
			&s.StepID, &s.MissionID, &s.StepIndex, &s.Action, &s.Status, &s.Summary, &s.Reason,
			&s.JobID, &s.PlanID, &blame, &ev, &card, &s.StartedAt, &s.EndedAt,
		); err != nil {
			return nil, err
		}
		s.Blame = json.RawMessage(blame)
		s.Evidence = json.RawMessage(ev)
		s.FoldedCard = json.RawMessage(card)
		out = append(out, s)
	}
	return out, rows.Err()
}

// AppendMissionEvent appends a lifecycle/step event for SSE and audit replay.
func (l *Ledger) AppendMissionEvent(missionID, sessionID, eventType string, payload any) (int64, error) {
	if l == nil || l.db == nil {
		return 0, errors.New("ledger unavailable")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte(`{}`)
	}
	res, err := l.db.Exec(`
		INSERT INTO mission_events (mission_id, session_id, event_type, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?)`,
		missionID, sessionID, eventType, string(raw), time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return 0, err
	}
	seq, _ := res.LastInsertId()
	return seq, nil
}

// ListMissionEvents returns chronological mission events after sinceSeq.
func (l *Ledger) ListMissionEvents(missionID string, sinceSeq int64, limit int) ([]MissionEventRow, error) {
	if l == nil || l.db == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := l.db.Query(`
		SELECT seq, mission_id, session_id, event_type, payload_json, created_at
		FROM mission_events WHERE mission_id = ? AND seq > ? ORDER BY seq ASC LIMIT ?`,
		missionID, sinceSeq, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MissionEventRow, 0)
	for rows.Next() {
		var e MissionEventRow
		var p string
		if err := rows.Scan(&e.Seq, &e.MissionID, &e.SessionID, &e.EventType, &p, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Payload = json.RawMessage(p)
		out = append(out, e)
	}
	return out, rows.Err()
}

// SaveMissionCheckpoint persists an ESTRA workspace checkpoint / branch anchor.
func (l *Ledger) SaveMissionCheckpoint(cp MissionCheckpointRow) error {
	if l == nil || l.db == nil {
		return errors.New("ledger unavailable")
	}
	if cp.CreatedAt == "" {
		cp.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if len(cp.State) == 0 {
		cp.State = json.RawMessage(`{}`)
	}
	if strings.TrimSpace(cp.BranchLabel) == "" {
		cp.BranchLabel = "main"
	}
	_, err := l.db.Exec(`
		INSERT OR REPLACE INTO mission_checkpoints (
			checkpoint_id, mission_id, parent_checkpoint_id, step_index,
			branch_label, state_json, artifact_digest, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		cp.CheckpointID, cp.MissionID, cp.ParentCheckpointID, cp.StepIndex,
		cp.BranchLabel, string(cp.State), cp.ArtifactDigest, cp.CreatedAt,
	)
	return err
}

// ListMissionCheckpoints returns ESTRA checkpoints for a mission, newest first.
func (l *Ledger) ListMissionCheckpoints(missionID string) ([]MissionCheckpointRow, error) {
	if l == nil || l.db == nil {
		return nil, nil
	}
	rows, err := l.db.Query(`
		SELECT checkpoint_id, mission_id, parent_checkpoint_id, step_index,
		       branch_label, state_json, artifact_digest, created_at
		FROM mission_checkpoints WHERE mission_id = ? ORDER BY created_at DESC`, missionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MissionCheckpointRow, 0)
	for rows.Next() {
		var cp MissionCheckpointRow
		var st string
		if err := rows.Scan(
			&cp.CheckpointID, &cp.MissionID, &cp.ParentCheckpointID, &cp.StepIndex,
			&cp.BranchLabel, &st, &cp.ArtifactDigest, &cp.CreatedAt,
		); err != nil {
			return nil, err
		}
		cp.State = json.RawMessage(st)
		out = append(out, cp)
	}
	return out, rows.Err()
}
