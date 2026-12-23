package ledger

import (
	"bufio"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Schema 20 (M1): authoritative QEC experiment attempt store (qec_runs),
// durable optimistic-versioned search checkpoints (qec_search_checkpoints),
// and append-only typed campaign notebook (campaign_notebook).
// Strict standard SQL behind ExperimentStore so a future pgx/PostgreSQL
// implementation requires zero business-logic rewrite.
// qecRunsTableDDL returns the qec_runs CREATE TABLE statement for tableName.
// logical_error_rate/ci_low/ci_high are nullable: non-shot runs (algebraic
// distance proofs, code evaluations) have no circuit-level LER and must store
// NULL rather than a measured-looking 0.
func qecRunsTableDDL(tableName string) string {
	return `CREATE TABLE IF NOT EXISTS ` + tableName + ` (` + qecRunsTableBody + `
	);`
}

const qecRunsTableBody = `
		run_id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL DEFAULT '',
		plan_id TEXT NOT NULL DEFAULT '',
		hypothesis_id TEXT NOT NULL DEFAULT '',
		campaign_id TEXT NOT NULL DEFAULT '',
		parent_run_id TEXT NOT NULL DEFAULT '',
		retry_of_run_id TEXT NOT NULL DEFAULT '',
		requested_by TEXT NOT NULL DEFAULT '',
		code_canonical_hash TEXT NOT NULL DEFAULT '',
		code_family TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL DEFAULT 'qec_run',
		code_name TEXT NOT NULL DEFAULT '',
		threshold REAL NOT NULL DEFAULT 0,
		n INTEGER NOT NULL DEFAULT 0,
		k INTEGER NOT NULL DEFAULT 0,
		d_proved INTEGER NOT NULL DEFAULT 0,
		d_kind TEXT NOT NULL DEFAULT '',
		circuit_qubits INTEGER NOT NULL DEFAULT 0,
		d_circ INTEGER NOT NULL DEFAULT 0,
		generator_program_hash TEXT NOT NULL DEFAULT '',
		schedule_id TEXT NOT NULL DEFAULT '',
		noise_model TEXT NOT NULL DEFAULT '',
		noise_params_json TEXT NOT NULL DEFAULT '{}',
		decoder TEXT NOT NULL DEFAULT '',
		decoder_params_json TEXT NOT NULL DEFAULT '{}',
		p_physical REAL NOT NULL DEFAULT 0,
		rounds INTEGER NOT NULL DEFAULT 0,
		basis TEXT NOT NULL DEFAULT 'z',
		git_sha TEXT NOT NULL DEFAULT '',
		dirty_diff_hash TEXT NOT NULL DEFAULT '',
		env_lock_hash TEXT NOT NULL DEFAULT '',
		container_digest TEXT NOT NULL DEFAULT '',
		seeds_json TEXT NOT NULL DEFAULT '[]',
		host TEXT NOT NULL DEFAULT '',
		cores INTEGER NOT NULL DEFAULT 0,
		shots INTEGER NOT NULL DEFAULT 0,
		errors INTEGER NOT NULL DEFAULT 0,
		logical_error_rate REAL,
		ci_low REAL,
		ci_high REAL,
		ci_level REAL NOT NULL DEFAULT 0.99,
		runtime_s REAL NOT NULL DEFAULT 0,
		cost_usd REAL NOT NULL DEFAULT 0,
		artifact_manifest_hash TEXT NOT NULL DEFAULT '',
		execution_status TEXT NOT NULL DEFAULT 'planned',
		measurement_status TEXT NOT NULL DEFAULT 'invalid',
		scientific_outcome TEXT NOT NULL DEFAULT 'not-assessed',
		provenance_tier TEXT NOT NULL DEFAULT 'server_measured',
		job_id TEXT NOT NULL DEFAULT '',
		baseline_run_id TEXT NOT NULL DEFAULT '',
		notes TEXT NOT NULL DEFAULT '',
		experiment_key TEXT NOT NULL DEFAULT '',
		version INTEGER NOT NULL DEFAULT 1,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP`

var qecRunsSchema = qecRunsTableDDL("qec_runs") + `
	CREATE INDEX IF NOT EXISTS idx_qec_runs_exp_key ON qec_runs(experiment_key, created_at DESC);
	CREATE INDEX IF NOT EXISTS idx_qec_runs_code_hash ON qec_runs(code_canonical_hash, p_physical);
	CREATE INDEX IF NOT EXISTS idx_qec_runs_campaign ON qec_runs(campaign_id, created_at DESC);
	CREATE INDEX IF NOT EXISTS idx_qec_runs_session ON qec_runs(session_id, created_at DESC);

	CREATE TABLE IF NOT EXISTS qec_search_checkpoints (
		campaign_id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL DEFAULT '',
		version INTEGER NOT NULL DEFAULT 1,
		generation INTEGER NOT NULL DEFAULT 0,
		state_json TEXT NOT NULL,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS campaign_notebook (
		entry_id TEXT PRIMARY KEY,
		campaign_id TEXT NOT NULL,
		session_id TEXT NOT NULL DEFAULT '',
		entry_type TEXT NOT NULL,
		author TEXT NOT NULL DEFAULT '',
		body TEXT NOT NULL,
		evidence_run_ids_json TEXT NOT NULL DEFAULT '[]',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_campaign_notebook_campaign ON campaign_notebook(campaign_id, created_at ASC);
`

// ErrVersionConflict is returned when an optimistic-concurrency write targets a stale version.
var ErrVersionConflict = errors.New("optimistic concurrency version conflict")

// ErrRunNotFound is returned when a requested qec_run does not exist.
var ErrRunNotFound = errors.New("qec run not found")

var validExecutionStatuses = map[string]bool{
	"planned": true, "running": true, "completed": true,
	"interrupted": true, "failed-to-execute": true,
}

var validMeasurementStatuses = map[string]bool{
	"valid": true, "invalid": true, "insufficient-shots": true,
}

var validScientificOutcomes = map[string]bool{
	"supports": true, "contradicts": true, "inconclusive": true, "not-assessed": true, "degenerate_k0": true,
}

var validProvenanceTiers = map[string]bool{
	"server_measured": true, "external_unverified": true,
}

var validNotebookTypes = map[string]bool{
	"decision": true, "observation": true, "question": true, "lesson-candidate": true,
}

// QecRunRecord is the authoritative Layer-1 experiment attempt record.
type QecRunRecord struct {
	RunID                string  `json:"run_id"`
	SessionID            string  `json:"session_id"`
	PlanID               string  `json:"plan_id,omitempty"`
	HypothesisID         string  `json:"hypothesis_id,omitempty"`
	CampaignID           string  `json:"campaign_id,omitempty"`
	ParentRunID          string  `json:"parent_run_id,omitempty"`
	RetryOfRunID         string  `json:"retry_of_run_id,omitempty"`
	RequestedBy          string  `json:"requested_by,omitempty"`
	CodeCanonicalHash    string  `json:"code_canonical_hash"`
	CodeFamily           string  `json:"code_family"`
	Kind                 string  `json:"kind,omitempty"`
	CodeName             string  `json:"code_name,omitempty"`
	Threshold            float64 `json:"threshold,omitempty"`
	N                    int     `json:"n"`
	K                    int     `json:"k"`
	DProved              int     `json:"d_proved"`
	DKind                string  `json:"d_kind,omitempty"`
	CircuitQubits        int     `json:"circuit_qubits,omitempty"`
	DCirc                int     `json:"d_circ,omitempty"`
	GeneratorProgramHash string  `json:"generator_program_hash,omitempty"`
	ScheduleID           string  `json:"schedule_id"`
	NoiseModel           string  `json:"noise_model"`
	NoiseParamsJSON      string  `json:"noise_params_json"`
	Decoder              string  `json:"decoder"`
	DecoderParamsJSON    string  `json:"decoder_params_json"`
	PPhysical            float64 `json:"p_physical"`
	Rounds               int     `json:"rounds"`
	Basis                string  `json:"basis"`
	GitSHA               string  `json:"git_sha,omitempty"`
	DirtyDiffHash        string  `json:"dirty_diff_hash,omitempty"`
	EnvLockHash          string  `json:"env_lock_hash,omitempty"`
	ContainerDigest      string  `json:"container_digest,omitempty"`
	Seeds                []int   `json:"seeds"`
	Host                 string  `json:"host,omitempty"`
	Cores                int     `json:"cores,omitempty"`
	Shots                int64   `json:"shots"`
	Errors               int64   `json:"errors"`
	LogicalErrorRate     float64 `json:"logical_error_rate"`
	CILow                float64 `json:"ci_low"`
	CIHigh               float64 `json:"ci_high"`
	CILevel              float64 `json:"ci_level"`
	RuntimeS             float64 `json:"runtime_s"`
	CostUSD              float64 `json:"cost_usd"`
	ArtifactManifestHash string  `json:"artifact_manifest_hash,omitempty"`
	ExecutionStatus      string  `json:"execution_status"`
	MeasurementStatus    string  `json:"measurement_status"`
	ScientificOutcome    string  `json:"scientific_outcome"`
	ProvenanceTier       string  `json:"provenance_tier,omitempty"`
	Quarantine           string  `json:"quarantine,omitempty"`
	JobID                string  `json:"job_id,omitempty"`
	BaselineRunID        string  `json:"baseline_run_id,omitempty"`
	Notes                string  `json:"notes,omitempty"`
	ExperimentKey        string  `json:"experiment_key"`
	Version              int     `json:"version"`
	CreatedAt            string  `json:"created_at,omitempty"`
	UpdatedAt            string  `json:"updated_at,omitempty"`
}

// QecClaimPolicyVersion identifies the policy used to derive qec_runs
// claimability labels across row, card and API projections.
const QecClaimPolicyVersion = "kubona.qec.claimability/v1"

// ProjectQecRunClaimability is the single source of truth for whether a
// persisted qec_runs row may be presented as claimable evidence.
//
// Policy v1 (fail-closed): simulator/algebraic QEC run rows are never
// claimable. They record measured computational evidence (e.g. simulator LER
// under a declared noise model) but hardware=false, so they must not be
// promoted as experimental claims. Future hardware-validated projections must
// introduce an explicit policy version change rather than silently flipping
// this flag here. The evidence class/limitations remain distinct for non-shot
// computations, simulated memory runs, and quarantined external imports.
func ProjectQecRunClaimability(rec QecRunRecord) (claimable bool, evidenceClass, limitations, policyVersion string) {
	evidenceClass = "qec_run_computation_non_shot"
	limitations = "Non-shot QEC computation; logical_error_rate/ci are null and claimable=false."
	if rec.Shots > 0 {
		evidenceClass = "qec_run_simulated_memory"
		limitations = "Simulator-measured QEC memory run (hardware=false): LER/CI are conditional on the recorded noise model, decoder, rounds and shots; never claimable."
	}
	if rec.ProvenanceTier == "external_unverified" {
		evidenceClass = "qec_run_external_unverified"
		limitations = "External unverified QEC row (quarantined): excluded from promotion/RO-Crate/claim validation."
	}
	// Policy v1: no QEC row in this ledger carries hardware-validated claim
	// authority, regardless of shot count or measurement validity.
	claimable = false
	policyVersion = QecClaimPolicyVersion
	return
}

// MarshalJSON emits null LER/CI for non-shot runs (shots <= 0). The DB stores
// SQL NULL for those columns; internal float fields remain 0 for callers that
// expect numeric values, while the wire contract never reports 0 as a measured
// logical error rate for an algebraic proof.
func (rec QecRunRecord) MarshalJSON() ([]byte, error) {
	type alias QecRunRecord
	raw, err := json.Marshal(alias(rec))
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if rec.Shots <= 0 {
		fields["logical_error_rate"] = json.RawMessage("null")
		fields["ci_low"] = json.RawMessage("null")
		fields["ci_high"] = json.RawMessage("null")
	}
	if strings.TrimSpace(rec.Kind) == "" {
		fields["kind"], _ = json.Marshal("qec_run")
	}
	// Uniform QEC run projection comes from one shared policy function.
	claimable, evidenceClass, limitations, policyVersion := ProjectQecRunClaimability(rec)
	if rec.ProvenanceTier == "external_unverified" {
		fields["quarantine"], _ = json.Marshal("external_unverified")
	}
	fields["claimable"], _ = json.Marshal(claimable)
	fields["evidence_class"], _ = json.Marshal(evidenceClass)
	fields["limitations"], _ = json.Marshal(limitations)
	fields["claim_policy_version"], _ = json.Marshal(policyVersion)
	return json.Marshal(fields)
}

// QecRunFilter bounds structured queries against qec_runs.
type QecRunFilter struct {
	SessionID         string  `json:"session_id,omitempty"`
	CampaignID        string  `json:"campaign_id,omitempty"`
	CodeCanonicalHash string  `json:"code_canonical_hash,omitempty"`
	CodeFamily        string  `json:"code_family,omitempty"`
	Kind              string  `json:"kind,omitempty"`
	CodeName          string  `json:"code_name,omitempty"`
	ScheduleID        string  `json:"schedule_id,omitempty"`
	NoiseModel        string  `json:"noise_model,omitempty"`
	Decoder           string  `json:"decoder,omitempty"`
	ExecutionStatus   string  `json:"execution_status,omitempty"`
	MeasurementStatus string  `json:"measurement_status,omitempty"`
	ScientificOutcome string  `json:"scientific_outcome,omitempty"`
	ProvenanceTier    string  `json:"provenance_tier,omitempty"`
	ExperimentKey     string  `json:"experiment_key,omitempty"`
	TextQuery         string  `json:"text_query,omitempty"`
	Limit             int     `json:"limit,omitempty"`
	PMin              float64 `json:"p_min,omitempty"`
	PMax              float64 `json:"p_max,omitempty"`
}

// HaveWeTriedQuery is the structured spec checked before launching an experiment.
type HaveWeTriedQuery struct {
	SessionID         string  `json:"session_id,omitempty"`
	CampaignID        string  `json:"campaign_id,omitempty"`
	CodeCanonicalHash string  `json:"code_canonical_hash"`
	CodeFamily        string  `json:"code_family,omitempty"`
	ScheduleID        string  `json:"schedule_id"`
	NoiseModel        string  `json:"noise_model"`
	NoiseParamsJSON   string  `json:"noise_params_json,omitempty"`
	Decoder           string  `json:"decoder"`
	DecoderParamsJSON string  `json:"decoder_params_json,omitempty"`
	PPhysical         float64 `json:"p_physical"`
	Rounds            int     `json:"rounds"`
	Basis             string  `json:"basis,omitempty"`
	TextQuery         string  `json:"text_query,omitempty"`
	Limit             int     `json:"limit,omitempty"`
}

// NearMatchRun pairs a similar prior attempt with the exact fields that differ.
type NearMatchRun struct {
	Run         QecRunRecord `json:"run"`
	Differences []string     `json:"differences"`
}

// HaveWeTriedResult answers "have we tried this?" across exact, near, and text stages.
// A text-only hit never sets AlreadyTriedExact=true.
type HaveWeTriedResult struct {
	ExperimentKey     string         `json:"experiment_key"`
	AlreadyTriedExact bool           `json:"already_tried_exact"`
	ExactMatches      []QecRunRecord `json:"exact_matches"`
	NearMatches       []NearMatchRun `json:"near_matches"`
	TextMatches       []QecRunRecord `json:"text_matches"`
	SearchedScopes    []string       `json:"searched_scopes"`
}

// NotebookEntry is an append-only typed campaign notebook item.
type NotebookEntry struct {
	EntryID        string   `json:"entry_id"`
	CampaignID     string   `json:"campaign_id"`
	SessionID      string   `json:"session_id,omitempty"`
	EntryType      string   `json:"entry_type"`
	Author         string   `json:"author,omitempty"`
	Body           string   `json:"body"`
	EvidenceRunIDs []string `json:"evidence_run_ids"`
	CreatedAt      string   `json:"created_at,omitempty"`
}

// QecSearchCheckpoint persists MAP-Elites / IslandSearchPool state with CAS versioning.
type QecSearchCheckpoint struct {
	CampaignID string `json:"campaign_id"`
	SessionID  string `json:"session_id"`
	Version    int    `json:"version"`
	Generation int    `json:"generation"`
	StateJSON  string `json:"state_json"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

// SpoolIngestReceipt summarizes verified ingestion of an air-gapped Python JSONL ledger spool.
type SpoolIngestReceipt struct {
	RunID          string   `json:"run_id"`
	SpoolSHA256    string   `json:"spool_sha256"`
	HeadRecordHash string   `json:"head_record_hash"`
	RecordCount    int      `json:"record_count"`
	EventKinds     []string `json:"event_kinds"`
}

// ExperimentStore is the portable repository interface for Layer-1 experiment
// attempts, durable search checkpoints, notebook entries, and spool anchoring.
type ExperimentStore interface {
	RecordQecRun(rec QecRunRecord) (*QecRunRecord, error)
	GetQecRun(runID string) (*QecRunRecord, error)
	QueryQecRuns(filter QecRunFilter) ([]QecRunRecord, error)
	HaveWeTried(q HaveWeTriedQuery) (*HaveWeTriedResult, error)
	SaveQecSearchCheckpoint(cp QecSearchCheckpoint, expectedVersion int) (*QecSearchCheckpoint, error)
	LoadQecSearchCheckpoint(campaignID string) (*QecSearchCheckpoint, error)
	AppendNotebookEntry(entry NotebookEntry) (*NotebookEntry, error)
	ListNotebookEntries(campaignID string, limit int) ([]NotebookEntry, error)
	IngestPythonSpool(sessionID, runID, spoolPath string) (*SpoolIngestReceipt, error)
}

var _ ExperimentStore = (*Ledger)(nil)

func canonicalJSONString(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "{}"
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return trimmed
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		return trimmed
	}
	return string(out)
}

// ComputeExperimentKey hashes the canonical 8-tuple identifying a QEC experiment:
// (code_canonical_hash, schedule_id, noise_model, canon(noise_params), decoder,
// canon(decoder_params), p_physical, rounds, basis).
// Matches Python kubona.qec.records.compute_experiment_key byte-for-byte.
func ComputeExperimentKey(
	codeHash, scheduleID, noiseModel, noiseParamsJSON, decoder, decoderParamsJSON string,
	pPhysical float64,
	rounds int,
	basis string,
) string {
	b := strings.ToLower(strings.TrimSpace(basis))
	if b == "" {
		b = "z"
	}
	pStr := strconv.FormatFloat(pPhysical, 'g', 12, 64)
	payload := strings.Join([]string{
		strings.TrimSpace(codeHash),
		strings.TrimSpace(scheduleID),
		strings.ToLower(strings.TrimSpace(noiseModel)),
		canonicalJSONString(noiseParamsJSON),
		strings.ToLower(strings.TrimSpace(decoder)),
		canonicalJSONString(decoderParamsJSON),
		pStr,
		strconv.Itoa(rounds),
		b,
	}, "|")
	sum := kcrypto.HashSHA256([]byte("kubona:expkey:v1|" + payload))
	return hex.EncodeToString(sum[:])
}

// RecordQecRun inserts an immutable experiment attempt (retries must use a new run_id).
func (l *Ledger) RecordQecRun(rec QecRunRecord) (*QecRunRecord, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	rec.RunID = strings.TrimSpace(rec.RunID)
	if rec.RunID == "" {
		return nil, errors.New("run_id is required")
	}
	if len(rec.Seeds) == 0 {
		return nil, errors.New("seeds is required and must be non-empty (M1 reproducibility invariant)")
	}
	if rec.Basis == "" {
		rec.Basis = "z"
	}
	rec.Kind = strings.TrimSpace(rec.Kind)
	if rec.Kind == "" {
		rec.Kind = "qec_run"
	}
	rec.CodeName = strings.TrimSpace(rec.CodeName)
	if strings.TrimSpace(rec.DKind) == "" {
		if rec.DProved > 0 {
			rec.DKind = "proved"
		} else {
			rec.DKind = "upper_bound"
		}
	}
	if rec.CILevel <= 0 {
		rec.CILevel = 0.99
	}
	if rec.ExecutionStatus == "" {
		rec.ExecutionStatus = "completed"
	}
	if !validExecutionStatuses[rec.ExecutionStatus] {
		return nil, fmt.Errorf("invalid execution_status %q", rec.ExecutionStatus)
	}
	if rec.MeasurementStatus == "" {
		if rec.ExecutionStatus == "completed" {
			rec.MeasurementStatus = "valid"
		} else {
			rec.MeasurementStatus = "invalid"
		}
	}
	if !validMeasurementStatuses[rec.MeasurementStatus] {
		return nil, fmt.Errorf("invalid measurement_status %q", rec.MeasurementStatus)
	}
	if rec.ScientificOutcome == "" {
		rec.ScientificOutcome = "not-assessed"
	}
	if !validScientificOutcomes[rec.ScientificOutcome] {
		return nil, fmt.Errorf("invalid scientific_outcome %q", rec.ScientificOutcome)
	}
	if strings.TrimSpace(rec.ProvenanceTier) == "" {
		rec.ProvenanceTier = "server_measured"
	}
	if !validProvenanceTiers[rec.ProvenanceTier] {
		return nil, fmt.Errorf("invalid provenance_tier %q", rec.ProvenanceTier)
	}
	rec.NoiseParamsJSON = canonicalJSONString(rec.NoiseParamsJSON)
	rec.DecoderParamsJSON = canonicalJSONString(rec.DecoderParamsJSON)
	rec.ExperimentKey = ComputeExperimentKey(
		rec.CodeCanonicalHash, rec.ScheduleID, rec.NoiseModel, rec.NoiseParamsJSON,
		rec.Decoder, rec.DecoderParamsJSON, rec.PPhysical, rec.Rounds, rec.Basis,
	)
	seedsRaw, err := json.Marshal(rec.Seeds)
	if err != nil {
		return nil, fmt.Errorf("marshal seeds: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rec.Version = 1
	rec.CreatedAt = now
	rec.UpdatedAt = now

	var lerArg, ciLowArg, ciHighArg any
	if rec.Shots > 0 {
		lerArg, ciLowArg, ciHighArg = rec.LogicalErrorRate, rec.CILow, rec.CIHigh
	}
	_, err = l.db.Exec(`
		INSERT INTO qec_runs (
			run_id, session_id, plan_id, hypothesis_id, campaign_id, parent_run_id, retry_of_run_id, requested_by,
			code_canonical_hash, code_family, kind, code_name, threshold, n, k, d_proved, d_kind, circuit_qubits, d_circ, generator_program_hash, schedule_id,
			noise_model, noise_params_json, decoder, decoder_params_json, p_physical, rounds, basis,
			git_sha, dirty_diff_hash, env_lock_hash, container_digest, seeds_json, host, cores,
			shots, errors, logical_error_rate, ci_low, ci_high, ci_level, runtime_s, cost_usd,
			artifact_manifest_hash, execution_status, measurement_status, scientific_outcome,
			provenance_tier, job_id, baseline_run_id,
			notes, experiment_key, version, created_at, updated_at
		) VALUES (
			?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?,
			?, ?, ?, ?, ?
		)
	`,
		rec.RunID, rec.SessionID, rec.PlanID, rec.HypothesisID, rec.CampaignID, rec.ParentRunID, rec.RetryOfRunID, rec.RequestedBy,
		rec.CodeCanonicalHash, rec.CodeFamily, rec.Kind, rec.CodeName, rec.Threshold, rec.N, rec.K, rec.DProved, rec.DKind, rec.CircuitQubits, rec.DCirc, rec.GeneratorProgramHash, rec.ScheduleID,
		rec.NoiseModel, rec.NoiseParamsJSON, rec.Decoder, rec.DecoderParamsJSON, rec.PPhysical, rec.Rounds, rec.Basis,
		rec.GitSHA, rec.DirtyDiffHash, rec.EnvLockHash, rec.ContainerDigest, string(seedsRaw), rec.Host, rec.Cores,
		rec.Shots, rec.Errors, lerArg, ciLowArg, ciHighArg, rec.CILevel, rec.RuntimeS, rec.CostUSD,
		rec.ArtifactManifestHash, rec.ExecutionStatus, rec.MeasurementStatus, rec.ScientificOutcome,
		rec.ProvenanceTier, rec.JobID, rec.BaselineRunID,
		rec.Notes, rec.ExperimentKey, rec.Version, rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert qec_run %q: %w", rec.RunID, err)
	}
	if rec.SessionID != "" {
		if aerr := l.AppendEvent(rec.SessionID, "qec_run_recorded", map[string]any{
			"run_id":                 rec.RunID,
			"experiment_key":         rec.ExperimentKey,
			"code_canonical_hash":    rec.CodeCanonicalHash,
			"execution_status":       rec.ExecutionStatus,
			"measurement_status":     rec.MeasurementStatus,
			"scientific_outcome":     rec.ScientificOutcome,
			"artifact_manifest_hash": rec.ArtifactManifestHash,
		}); aerr != nil {
			return nil, fmt.Errorf("append qec_run_recorded event: %w", aerr)
		}
	}
	return &rec, nil
}

// migrateQecRunNullableMetrics rebuilds a pre-36 qec_runs table whose
// logical_error_rate/ci_low/ci_high columns were NOT NULL DEFAULT 0. Existing
// shots=0 rows are rewritten to SQL NULL so non-shot proofs never read as a
// measured zero LER. Fresh databases already have nullable columns (no-op).
func migrateQecRunNullableMetrics(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(qec_runs)`)
	if err != nil {
		return fmt.Errorf("inspect qec_runs columns: %w", err)
	}
	needsRebuild := false
	found := false
	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notnull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dfltValue, &pk); err != nil {
			rows.Close()
			return err
		}
		if strings.EqualFold(name, "logical_error_rate") {
			found = true
			needsRebuild = notnull == 1
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if !found || !needsRebuild {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DROP TABLE IF EXISTS qec_runs_new`); err != nil {
		return err
	}
	if _, err := tx.Exec(qecRunsTableDDL("qec_runs_new")); err != nil {
		return fmt.Errorf("create nullable qec_runs_new: %w", err)
	}
	copySQL := `INSERT INTO qec_runs_new (
		run_id, session_id, plan_id, hypothesis_id, campaign_id, parent_run_id, retry_of_run_id, requested_by,
		code_canonical_hash, code_family, kind, code_name, threshold, n, k, d_proved, d_kind, circuit_qubits, d_circ, generator_program_hash, schedule_id,
		noise_model, noise_params_json, decoder, decoder_params_json, p_physical, rounds, basis,
		git_sha, dirty_diff_hash, env_lock_hash, container_digest, seeds_json, host, cores,
		shots, errors, logical_error_rate, ci_low, ci_high, ci_level, runtime_s, cost_usd,
		artifact_manifest_hash, execution_status, measurement_status, scientific_outcome,
		provenance_tier, job_id, baseline_run_id,
		notes, experiment_key, version, created_at, updated_at
	) SELECT
		run_id, session_id, plan_id, hypothesis_id, campaign_id, parent_run_id, retry_of_run_id, requested_by,
		code_canonical_hash, code_family, kind, code_name, threshold, n, k, d_proved, d_kind, circuit_qubits, d_circ, generator_program_hash, schedule_id,
		noise_model, noise_params_json, decoder, decoder_params_json, p_physical, rounds, basis,
		git_sha, dirty_diff_hash, env_lock_hash, container_digest, seeds_json, host, cores,
		shots, errors,
		CASE WHEN shots > 0 THEN logical_error_rate ELSE NULL END,
		CASE WHEN shots > 0 THEN ci_low ELSE NULL END,
		CASE WHEN shots > 0 THEN ci_high ELSE NULL END,
		ci_level, runtime_s, cost_usd,
		artifact_manifest_hash, execution_status, measurement_status, scientific_outcome,
		provenance_tier, job_id, baseline_run_id,
		notes, experiment_key, version, created_at, updated_at
	FROM qec_runs`
	if _, err := tx.Exec(copySQL); err != nil {
		return fmt.Errorf("copy qec_runs rows: %w", err)
	}
	if _, err := tx.Exec(`DROP TABLE qec_runs`); err != nil {
		return err
	}
	if _, err := tx.Exec(`ALTER TABLE qec_runs_new RENAME TO qec_runs`); err != nil {
		return err
	}
	for _, idx := range []string{
		`CREATE INDEX IF NOT EXISTS idx_qec_runs_exp_key ON qec_runs(experiment_key, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_qec_runs_code_hash ON qec_runs(code_canonical_hash, p_physical)`,
		`CREATE INDEX IF NOT EXISTS idx_qec_runs_campaign ON qec_runs(campaign_id, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_qec_runs_session ON qec_runs(session_id, created_at DESC)`,
	} {
		if _, err := tx.Exec(idx); err != nil {
			return fmt.Errorf("recreate qec_runs index: %w", err)
		}
	}
	return tx.Commit()
}

func scanQecRunRow(scanner interface{ Scan(dest ...any) error }) (QecRunRecord, error) {
	var r QecRunRecord
	var seedsRaw string
	var lerNull, ciLowNull, ciHighNull sql.NullFloat64
	err := scanner.Scan(
		&r.RunID, &r.SessionID, &r.PlanID, &r.HypothesisID, &r.CampaignID, &r.ParentRunID, &r.RetryOfRunID, &r.RequestedBy,
		&r.CodeCanonicalHash, &r.CodeFamily, &r.Kind, &r.CodeName, &r.Threshold, &r.N, &r.K, &r.DProved, &r.DKind, &r.CircuitQubits, &r.DCirc, &r.GeneratorProgramHash, &r.ScheduleID,
		&r.NoiseModel, &r.NoiseParamsJSON, &r.Decoder, &r.DecoderParamsJSON, &r.PPhysical, &r.Rounds, &r.Basis,
		&r.GitSHA, &r.DirtyDiffHash, &r.EnvLockHash, &r.ContainerDigest, &seedsRaw, &r.Host, &r.Cores,
		&r.Shots, &r.Errors, &lerNull, &ciLowNull, &ciHighNull, &r.CILevel, &r.RuntimeS, &r.CostUSD,
		&r.ArtifactManifestHash, &r.ExecutionStatus, &r.MeasurementStatus, &r.ScientificOutcome,
		&r.ProvenanceTier, &r.JobID, &r.BaselineRunID,
		&r.Notes, &r.ExperimentKey, &r.Version, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return QecRunRecord{}, err
	}
	if lerNull.Valid {
		r.LogicalErrorRate = lerNull.Float64
	}
	if ciLowNull.Valid {
		r.CILow = ciLowNull.Float64
	}
	if ciHighNull.Valid {
		r.CIHigh = ciHighNull.Float64
	}
	_ = json.Unmarshal([]byte(seedsRaw), &r.Seeds)
	return r, nil
}

const qecRunSelectCols = `
	run_id, session_id, plan_id, hypothesis_id, campaign_id, parent_run_id, retry_of_run_id, requested_by,
	code_canonical_hash, code_family, kind, code_name, threshold, n, k, d_proved, d_kind, circuit_qubits, d_circ, generator_program_hash, schedule_id,
	noise_model, noise_params_json, decoder, decoder_params_json, p_physical, rounds, basis,
	git_sha, dirty_diff_hash, env_lock_hash, container_digest, seeds_json, host, cores,
	shots, errors, logical_error_rate, ci_low, ci_high, ci_level, runtime_s, cost_usd,
	artifact_manifest_hash, execution_status, measurement_status, scientific_outcome,
	provenance_tier, job_id, baseline_run_id,
	notes, experiment_key, version, created_at, updated_at
`

// GetQecRun fetches a single experiment attempt by exact run_id, or by an
// unambiguous prefix (>= 8 chars, e.g. the 12-char short ID displayed in UI).
func (l *Ledger) GetQecRun(runID string) (*QecRunRecord, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	trimmed := strings.TrimSpace(runID)
	row := l.db.QueryRow(`SELECT `+qecRunSelectCols+` FROM qec_runs WHERE run_id = ?`, trimmed)
	rec, err := scanQecRunRow(row)
	if errors.Is(err, sql.ErrNoRows) && len(trimmed) >= 8 {
		rows, qerr := l.db.Query(
			`SELECT `+qecRunSelectCols+` FROM qec_runs WHERE run_id LIKE ? LIMIT 2`,
			trimmed+"%",
		)
		if qerr == nil {
			defer rows.Close()
			var matches []QecRunRecord
			for rows.Next() {
				if m, serr := scanQecRunRow(rows); serr == nil {
					matches = append(matches, m)
				}
			}
			if len(matches) == 1 {
				return &matches[0], nil
			}
		}
		return nil, fmt.Errorf("%w: %q", ErrRunNotFound, runID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %q", ErrRunNotFound, runID)
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// QueryQecRuns runs structured filters (plus optional text filter) over qec_runs.
func (l *Ledger) QueryQecRuns(f QecRunFilter) ([]QecRunRecord, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	var where []string
	var args []any
	addEq := func(col, val string) {
		if v := strings.TrimSpace(val); v != "" {
			where = append(where, col+" = ?")
			args = append(args, v)
		}
	}
	addEq("session_id", f.SessionID)
	addEq("campaign_id", f.CampaignID)
	addEq("code_canonical_hash", f.CodeCanonicalHash)
	addEq("code_family", f.CodeFamily)
	addEq("kind", f.Kind)
	addEq("code_name", f.CodeName)
	addEq("schedule_id", f.ScheduleID)
	addEq("noise_model", strings.ToLower(strings.TrimSpace(f.NoiseModel)))
	addEq("decoder", strings.ToLower(strings.TrimSpace(f.Decoder)))
	addEq("execution_status", f.ExecutionStatus)
	addEq("measurement_status", f.MeasurementStatus)
	addEq("scientific_outcome", f.ScientificOutcome)
	addEq("provenance_tier", f.ProvenanceTier)
	addEq("experiment_key", f.ExperimentKey)
	if f.PMin > 0 {
		where = append(where, "p_physical >= ?")
		args = append(args, f.PMin)
	}
	if f.PMax > 0 {
		where = append(where, "p_physical <= ?")
		args = append(args, f.PMax)
	}
	if q := strings.TrimSpace(f.TextQuery); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		where = append(where, "(LOWER(notes) LIKE ? OR LOWER(code_family) LIKE ? OR LOWER(schedule_id) LIKE ? OR LOWER(decoder) LIKE ? OR LOWER(noise_model) LIKE ?)")
		args = append(args, like, like, like, like, like)
	}
	query := `SELECT ` + qecRunSelectCols + ` FROM qec_runs`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query += fmt.Sprintf(" ORDER BY created_at DESC LIMIT %d", limit)

	rows, err := l.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]QecRunRecord, 0)
	for rows.Next() {
		rec, err := scanQecRunRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// QecOutcomeRepair describes one row repaired from an invalid baseline link.
type QecOutcomeRepair struct {
	RunID           string `json:"run_id"`
	SessionID       string `json:"session_id"`
	PreviousOutcome string `json:"previous_outcome"`
	BaselineRunID   string `json:"baseline_run_id"`
	NewOutcome      string `json:"new_outcome"`
	Reason          string `json:"reason"`
}

// RepairIncomparableQecOutcomes finds rows whose scientific_outcome claims
// support/contradiction against a baseline that is missing, non-measured
// (shots=0 / NULL LER/CI), invalid, or measured under incompatible conditions,
// clears the invalid baseline link and sets outcome to not-assessed.
//
// Dry-run when apply is false; the repair is idempotent and appends one
// qec_outcome_repaired ledger event per changed row when applied.
func (l *Ledger) RepairIncomparableQecOutcomes(apply bool) ([]QecOutcomeRepair, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	const q = `
SELECT r.run_id, r.session_id, r.scientific_outcome, r.baseline_run_id,
       CASE
         WHEN b.run_id IS NULL THEN 'baseline_missing'
         WHEN b.shots <= 0 OR b.logical_error_rate IS NULL OR b.ci_low IS NULL OR b.ci_high IS NULL THEN 'baseline_non_measured'
         WHEN b.measurement_status <> 'valid' OR b.provenance_tier <> 'server_measured' THEN 'baseline_invalid'
         ELSE 'baseline_incompatible'
       END AS reason
FROM qec_runs r
LEFT JOIN qec_runs b ON b.run_id = r.baseline_run_id
WHERE r.baseline_run_id <> ''
  AND r.scientific_outcome IN ('supports', 'contradicts')
  AND (
    b.run_id IS NULL
    OR b.shots <= 0
    OR b.logical_error_rate IS NULL OR b.ci_low IS NULL OR b.ci_high IS NULL
    OR b.measurement_status <> 'valid' OR b.provenance_tier <> 'server_measured'
    OR b.code_canonical_hash <> r.code_canonical_hash
    OR (r.noise_model <> '' AND b.noise_model <> '' AND LOWER(b.noise_model) <> LOWER(r.noise_model))
    OR (r.decoder <> '' AND b.decoder <> '' AND LOWER(b.decoder) <> LOWER(r.decoder))
    OR (r.p_physical > 0 AND b.p_physical > 0 AND ABS(b.p_physical - r.p_physical) > 1e-12)
    OR (r.rounds > 0 AND b.rounds > 0 AND b.rounds <> r.rounds)
  )
ORDER BY r.run_id`
	rows, err := l.db.Query(q)
	if err != nil {
		return nil, err
	}
	repairs := make([]QecOutcomeRepair, 0)
	for rows.Next() {
		var r QecOutcomeRepair
		if err := rows.Scan(&r.RunID, &r.SessionID, &r.PreviousOutcome, &r.BaselineRunID, &r.Reason); err != nil {
			rows.Close()
			return nil, err
		}
		r.NewOutcome = "not-assessed"
		repairs = append(repairs, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !apply || len(repairs) == 0 {
		return repairs, nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, r := range repairs {
		res, err := l.db.Exec(
			`UPDATE qec_runs SET baseline_run_id = '', scientific_outcome = ?, updated_at = ?
			 WHERE run_id = ? AND baseline_run_id = ? AND scientific_outcome = ?`,
			r.NewOutcome, now, r.RunID, r.BaselineRunID, r.PreviousOutcome,
		)
		if err != nil {
			return repairs, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		if err := l.AppendEvent(r.SessionID, "qec_outcome_repaired", map[string]any{
			"run_id": r.RunID, "session_id": r.SessionID,
			"previous_outcome": r.PreviousOutcome, "baseline_run_id": r.BaselineRunID,
			"new_outcome": r.NewOutcome, "reason": r.Reason,
		}); err != nil {
			return repairs, err
		}
	}
	return repairs, nil
}

// HaveWeTried performs staged experiment deduplication & memory lookup:
// Stage 1: Exact experiment_key match (includes failed & negative runs).
// Stage 2: Structured near-match filters on code_canonical_hash with explicit diff annotations.
// Stage 3: Full-text search over notes/metadata (never promotes to AlreadyTriedExact).
func (l *Ledger) HaveWeTried(q HaveWeTriedQuery) (*HaveWeTriedResult, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	basis := strings.ToLower(strings.TrimSpace(q.Basis))
	if basis == "" {
		basis = "z"
	}
	expKey := ComputeExperimentKey(
		q.CodeCanonicalHash, q.ScheduleID, q.NoiseModel, q.NoiseParamsJSON,
		q.Decoder, q.DecoderParamsJSON, q.PPhysical, q.Rounds, basis,
	)
	limit := q.Limit
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	res := &HaveWeTriedResult{
		ExperimentKey:  expKey,
		ExactMatches:   []QecRunRecord{},
		NearMatches:    []NearMatchRun{},
		TextMatches:    []QecRunRecord{},
		SearchedScopes: []string{"stage1:exact_experiment_key"},
	}

	// Stage 1: exact experiment_key
	exact, err := l.QueryQecRuns(QecRunFilter{
		SessionID:     q.SessionID,
		CampaignID:    q.CampaignID,
		ExperimentKey: expKey,
		Limit:         limit,
	})
	if err != nil {
		return nil, err
	}
	res.ExactMatches = exact
	res.AlreadyTriedExact = len(exact) > 0
	exactIDs := make(map[string]bool, len(exact))
	for _, r := range exact {
		exactIDs[r.RunID] = true
	}

	// Stage 2: structured near matches (same code_canonical_hash)
	if strings.TrimSpace(q.CodeCanonicalHash) != "" {
		res.SearchedScopes = append(res.SearchedScopes, "stage2:structured_code_hash_neighbors")
		sameCode, err := l.QueryQecRuns(QecRunFilter{
			SessionID:         q.SessionID,
			CampaignID:        q.CampaignID,
			CodeCanonicalHash: q.CodeCanonicalHash,
			Limit:             limit,
		})
		if err != nil {
			return nil, err
		}
		for _, r := range sameCode {
			if exactIDs[r.RunID] {
				continue
			}
			var diffs []string
			if r.ScheduleID != q.ScheduleID {
				diffs = append(diffs, fmt.Sprintf("schedule:%s!=%s", r.ScheduleID, q.ScheduleID))
			}
			if !strings.EqualFold(r.NoiseModel, q.NoiseModel) {
				diffs = append(diffs, fmt.Sprintf("noise_model:%s!=%s", r.NoiseModel, q.NoiseModel))
			}
			if !strings.EqualFold(r.Decoder, q.Decoder) {
				diffs = append(diffs, fmt.Sprintf("decoder:%s!=%s", r.Decoder, q.Decoder))
			}
			if math.Abs(r.PPhysical-q.PPhysical) > 1e-12 {
				diffs = append(diffs, fmt.Sprintf("p_physical:%g!=%g", r.PPhysical, q.PPhysical))
			}
			if r.Rounds != q.Rounds {
				diffs = append(diffs, fmt.Sprintf("rounds:%d!=%d", r.Rounds, q.Rounds))
			}
			if !strings.EqualFold(r.Basis, basis) {
				diffs = append(diffs, fmt.Sprintf("basis:%s!=%s", r.Basis, basis))
			}
			if canonicalJSONString(r.NoiseParamsJSON) != canonicalJSONString(q.NoiseParamsJSON) {
				diffs = append(diffs, "noise_params_differ")
			}
			if canonicalJSONString(r.DecoderParamsJSON) != canonicalJSONString(q.DecoderParamsJSON) {
				diffs = append(diffs, "decoder_params_differ")
			}
			res.NearMatches = append(res.NearMatches, NearMatchRun{Run: r, Differences: diffs})
		}
	}

	// Stage 3: text fallback search
	if tq := strings.TrimSpace(q.TextQuery); tq != "" {
		res.SearchedScopes = append(res.SearchedScopes, "stage3:text_notes_and_metadata")
		textHits, err := l.QueryQecRuns(QecRunFilter{
			SessionID:  q.SessionID,
			CampaignID: q.CampaignID,
			TextQuery:  tq,
			Limit:      limit,
		})
		if err != nil {
			return nil, err
		}
		for _, r := range textHits {
			if !exactIDs[r.RunID] {
				res.TextMatches = append(res.TextMatches, r)
			}
		}
	}
	return res, nil
}

// SaveQecSearchCheckpoint saves durable MAP-Elites / IslandSearchPool state using optimistic CAS.
// Pass expectedVersion == 0 for initial creation; any subsequent update must match stored version.
func (l *Ledger) SaveQecSearchCheckpoint(cp QecSearchCheckpoint, expectedVersion int) (*QecSearchCheckpoint, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	cid := strings.TrimSpace(cp.CampaignID)
	if cid == "" || strings.TrimSpace(cp.StateJSON) == "" {
		return nil, errors.New("campaign_id and state_json are required")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if expectedVersion == 0 {
		cp.Version = 1
		cp.UpdatedAt = now
		_, err := l.db.Exec(`
			INSERT INTO qec_search_checkpoints (campaign_id, session_id, version, generation, state_json, updated_at)
			VALUES (?, ?, 1, ?, ?, ?)
		`, cid, cp.SessionID, cp.Generation, cp.StateJSON, now)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return nil, fmt.Errorf("%w: checkpoint %q already exists", ErrVersionConflict, cid)
			}
			return nil, err
		}
		return &cp, nil
	}
	nextVer := expectedVersion + 1
	res, err := l.db.Exec(`
		UPDATE qec_search_checkpoints
		SET session_id = ?, version = ?, generation = ?, state_json = ?, updated_at = ?
		WHERE campaign_id = ? AND version = ?
	`, cp.SessionID, nextVer, cp.Generation, cp.StateJSON, now, cid, expectedVersion)
	if err != nil {
		return nil, err
	}
	aff, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if aff == 0 {
		return nil, fmt.Errorf("%w: checkpoint %q expected version %d", ErrVersionConflict, cid, expectedVersion)
	}
	cp.Version = nextVer
	cp.UpdatedAt = now
	return &cp, nil
}

// LoadQecSearchCheckpoint retrieves the latest durable checkpoint for a campaign.
func (l *Ledger) LoadQecSearchCheckpoint(campaignID string) (*QecSearchCheckpoint, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	var cp QecSearchCheckpoint
	err := l.db.QueryRow(`
		SELECT campaign_id, session_id, version, generation, state_json, updated_at
		FROM qec_search_checkpoints
		WHERE campaign_id = ?
	`, strings.TrimSpace(campaignID)).Scan(
		&cp.CampaignID, &cp.SessionID, &cp.Version, &cp.Generation, &cp.StateJSON, &cp.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &cp, nil
}

// AppendNotebookEntry records a typed, append-only campaign notebook entry.
func (l *Ledger) AppendNotebookEntry(entry NotebookEntry) (*NotebookEntry, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	entry.CampaignID = strings.TrimSpace(entry.CampaignID)
	entry.EntryType = strings.ToLower(strings.TrimSpace(entry.EntryType))
	entry.Body = strings.TrimSpace(entry.Body)
	if entry.CampaignID == "" || entry.Body == "" {
		return nil, errors.New("campaign_id and body are required")
	}
	if !validNotebookTypes[entry.EntryType] {
		return nil, fmt.Errorf("invalid notebook entry_type %q (allowed: decision, observation, question, lesson-candidate)", entry.EntryType)
	}
	if strings.TrimSpace(entry.EntryID) == "" {
		entry.EntryID = fmt.Sprintf("nb-%d", time.Now().UTC().UnixNano())
	}
	if entry.EvidenceRunIDs == nil {
		entry.EvidenceRunIDs = []string{}
	}
	evRaw, err := json.Marshal(entry.EvidenceRunIDs)
	if err != nil {
		return nil, err
	}
	entry.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	_, err = l.db.Exec(`
		INSERT INTO campaign_notebook (entry_id, campaign_id, session_id, entry_type, author, body, evidence_run_ids_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, entry.EntryID, entry.CampaignID, entry.SessionID, entry.EntryType, entry.Author, entry.Body, string(evRaw), entry.CreatedAt)
	if err != nil {
		return nil, err
	}
	if entry.SessionID != "" {
		if aerr := l.AppendEvent(entry.SessionID, "notebook_entry_appended", map[string]any{
			"entry_id":    entry.EntryID,
			"campaign_id": entry.CampaignID,
			"entry_type":  entry.EntryType,
			"author":      entry.Author,
		}); aerr != nil {
			return nil, fmt.Errorf("append notebook_entry_appended event: %w", aerr)
		}
	}
	return &entry, nil
}

// ListNotebookEntries returns chronological notebook entries for a campaign.
func (l *Ledger) ListNotebookEntries(campaignID string, limit int) ([]NotebookEntry, error) {
	return l.ListNotebookEntriesForSession("", campaignID, limit)
}

// ListNotebookEntriesForSession returns chronological notebook entries for a
// campaign, optionally scoped to sessionID.
func (l *Ledger) ListNotebookEntriesForSession(sessionID, campaignID string, limit int) ([]NotebookEntry, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `
		SELECT entry_id, campaign_id, session_id, entry_type, author, body, evidence_run_ids_json, created_at
		FROM campaign_notebook
		WHERE campaign_id = ?`
	args := []any{strings.TrimSpace(campaignID)}
	if sid := strings.TrimSpace(sessionID); sid != "" {
		q += ` AND session_id = ?`
		args = append(args, sid)
	}
	q += ` ORDER BY created_at ASC LIMIT ?`
	args = append(args, limit)
	rows, err := l.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]NotebookEntry, 0)
	for rows.Next() {
		var e NotebookEntry
		var evRaw string
		if err := rows.Scan(&e.EntryID, &e.CampaignID, &e.SessionID, &e.EntryType, &e.Author, &e.Body, &evRaw, &e.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(evRaw), &e.EvidenceRunIDs)
		out = append(out, e)
	}
	return out, rows.Err()
}

type pythonLedgerRecord struct {
	RecordID    string          `json:"record_id"`
	PrevHash    string          `json:"prev_hash"`
	ContentHash string          `json:"content_hash"`
	RecordHash  string          `json:"record_hash"`
	TS          float64         `json:"ts"`
	Kind        string          `json:"kind"`
	Payload     json.RawMessage `json:"payload"`
	Label       string          `json:"label"`
}

func pythonCanonicalJSON(raw json.RawMessage) (string, error) {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	// Go's json.Marshal sorts map keys, matching Python json.dumps(..., sort_keys=True)
	// except Python uses ", " and ": " separators by default. Verify against both compact
	// and Python default spacing to handle stdlib json.dumps(payload, sort_keys=True).
	out, err := json.Marshal(parsed)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func pythonSpacedJSON(v any) (string, error) {
	switch x := v.(type) {
	case nil:
		return "null", nil
	case bool:
		if x {
			return "true", nil
		}
		return "false", nil
	case float64:
		b, err := json.Marshal(x)
		return string(b), err
	case string:
		b, err := json.Marshal(x)
		return string(b), err
	case []any:
		parts := make([]string, len(x))
		for i, elem := range x {
			s, err := pythonSpacedJSON(elem)
			if err != nil {
				return "", err
			}
			parts[i] = s
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			kb, _ := json.Marshal(k)
			vs, err := pythonSpacedJSON(x[k])
			if err != nil {
				return "", err
			}
			parts[i] = string(kb) + ": " + vs
		}
		return "{" + strings.Join(parts, ", ") + "}", nil
	default:
		b, err := json.Marshal(x)
		return string(b), err
	}
}

func verifyPythonRecordContentHash(rec pythonLedgerRecord) bool {
	var parsed any
	if err := json.Unmarshal(rec.Payload, &parsed); err != nil {
		return false
	}
	spaced, err := pythonSpacedJSON(parsed)
	if err != nil {
		return false
	}
	candidates := []string{spaced}
	if compact, err := pythonCanonicalJSON(rec.Payload); err == nil {
		candidates = append(candidates, compact)
	}
	for _, body := range candidates {
		input := body
		if rec.Label != "" {
			input = body + "\nlabel:" + rec.Label
		}
		sum := kcrypto.HashSHA256([]byte(input))
		if hex.EncodeToString(sum[:]) == rec.ContentHash {
			return true
		}
	}
	return false
}

// IngestPythonSpool cryptographically verifies an air-gapped Python JSONL
// provenance spool (e.g., from network_mode="none" qec-worker or HPC batch)
// and anchors its verified head hash & file digest into Go ledger_events.
// Fails closed on any broken hash link, tampered payload, or empty spool.
func (l *Ledger) IngestPythonSpool(sessionID, runID, spoolPath string) (*SpoolIngestReceipt, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("ledger not initialized")
	}
	rawBytes, err := os.ReadFile(spoolPath)
	if err != nil {
		return nil, fmt.Errorf("read python spool %q: %w", spoolPath, err)
	}
	fileSum := kcrypto.HashSHA256(rawBytes)
	spoolSHA := hex.EncodeToString(fileSum[:])

	prev := strings.Repeat("0", 64)
	scanner := bufio.NewScanner(strings.NewReader(string(rawBytes)))
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	count := 0
	kindSet := map[string]bool{}
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec pythonLedgerRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return nil, fmt.Errorf("spool line %d invalid JSON: %w", count+1, err)
		}
		if rec.PrevHash != prev {
			return nil, fmt.Errorf("spool chain broken at record %q (line %d): prev_hash mismatch", rec.RecordID, count+1)
		}
		if !verifyPythonRecordContentHash(rec) {
			return nil, fmt.Errorf("spool content tampered at record %q (line %d): content_hash mismatch", rec.RecordID, count+1)
		}
		recSum := kcrypto.HashSHA256([]byte(rec.PrevHash + ":" + rec.ContentHash))
		if hex.EncodeToString(recSum[:]) != rec.RecordHash {
			return nil, fmt.Errorf("spool record_hash mismatch at record %q (line %d)", rec.RecordID, count+1)
		}
		prev = rec.RecordHash
		count++
		if rec.Kind != "" {
			kindSet[rec.Kind] = true
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan spool: %w", err)
	}
	if count == 0 {
		return nil, errors.New("python spool is empty: refusing to anchor")
	}
	kinds := make([]string, 0, len(kindSet))
	for k := range kindSet {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)

	receipt := &SpoolIngestReceipt{
		RunID:          strings.TrimSpace(runID),
		SpoolSHA256:    spoolSHA,
		HeadRecordHash: prev,
		RecordCount:    count,
		EventKinds:     kinds,
	}
	if err := l.AppendEvent(sessionID, "python_spool_anchored", map[string]any{
		"run_id":           receipt.RunID,
		"spool_sha256":     receipt.SpoolSHA256,
		"head_record_hash": receipt.HeadRecordHash,
		"record_count":     receipt.RecordCount,
		"event_kinds":      receipt.EventKinds,
	}); err != nil {
		return nil, fmt.Errorf("anchor python spool in ledger_events: %w", err)
	}
	return receipt, nil
}
