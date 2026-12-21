package jobs

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mainza-ai/kubona/core/pkg/alerts"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/disk"
	"github.com/mainza-ai/kubona/core/pkg/experimentresult"
	"github.com/mainza-ai/kubona/core/pkg/fidelity"
	"github.com/mainza-ai/kubona/core/pkg/keysource"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/money"
	"github.com/mainza-ai/kubona/core/pkg/qir"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
	pb "github.com/mainza-ai/kubona/core/proto"
)

// MaxStoredResultBytes caps one persisted job result blob (S6). Structured
// bridge/sweep payloads refuse above this (fail-closed); sandbox streams
// truncate with flags at parseHarnessOutput instead (truncating JSON would
// corrupt it, truncating logs is honest).
const MaxStoredResultBytes = 1 * 1024 * 1024

// knownJobTypes is the closed set of dispatchable job types (W0.2).
// Unknown types refuse at submit with no residue — previously they queued,
// reserved nothing, then failed in the worker after autonomy had passed
// them. The dispatch switch in executeJob covers exactly this set.
var knownJobTypes = map[string]bool{
	"circuit_run": true, "circuit_cut": true, "classical_anchor": true,
	"claim_eval": true, "krylov_solve": true, "krylov_json": true, "mitigate": true, "mitigate_json": true,
	"pes_sweep": true, "vqe_run": true, "geometry_optimization": true, "vqe_repeats": true, "vqe_pes": true, "qaoa_run": true,
	"excited_state": true, "reaction": true, "spin_chain": true, "thermodynamic_limit": true, "conjecture_run": true, "lattice_dynamics": true,
	"hardware_experiment": true, "hardware_pes": true, "qaoa_hardware": true, "spin_chain_hardware": true,
	"qec_code_eval": true, "qec_distance": true, "qec_memory_sim": true,
	"qec_campaign_b": true, "qec_campaign_a": true, "qec_magic_state_search": true,
	"classical_challenger": true, "chemistry_active_space": true, "periodic_band_gap": true, "sqd_offline": true,
	"bio_align": true,
	// C-03: math/ml/advantage mission steps are ledger jobs delegated to the
	// bridge mission_step worker (same result contract as the old direct path).
	"mission_step": true,
}

// VendorReachableJobTypes is the single list of job types whose dispatch
// may already be on a vendor when the RPC returns an error. Host-only
// types are everything else. Do not grow a second copy of this set.
var VendorReachableJobTypes = map[string]bool{
	"circuit_run":         true,
	"hardware_experiment": true,
	"hardware_pes":        true,
	"qaoa_hardware":       true,
	"spin_chain_hardware": true,
}

// W0.1 — CAS-guard live set, bound once from the single source
// (session.LiveJobStatuses). The clause fragment and its bind args stay
// adjacent so they cannot rot apart.
var (
	liveStatusClause string
	liveStatusArgs   []any
)

func init() {
	liveStatusClause, liveStatusArgs = session.LiveJobStatusClause()
}

type Job struct {
	ID          string          `json:"id"`
	SessionID   string          `json:"session_id"`
	Status      pb.JobStatus    `json:"status"`
	JobType     string          `json:"job_type"` // "circuit_run", "circuit_cut", "classical_anchor", "claim_eval"
	ParamsJSON  json.RawMessage `json:"params_json"`
	ResultJSON  json.RawMessage `json:"result_json,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	CompletedAt *time.Time      `json:"completed_at,omitempty"`
	// Spend reservation bound at admission (tenant + authorized USD).
	// Completed jobs keep it; every terminal-failed path releases it.
	ReservedTenant string  `json:"reserved_tenant,omitempty"`
	ReservedAmount float64 `json:"reserved_amount,omitempty"`
	// Compile provenance: which compiler analyzed the circuit pre-dispatch
	// and whether the metrics are fallback estimates. Empty CompilerUsed
	// means no compiler ran (runner without one) — never implied.
	CompilerUsed     string `json:"compiler_used,omitempty"`
	FallbackEstimate bool   `json:"fallback_estimate,omitempty"`
	// R2b: the spend-mandate receipt this job settles against (ledger
	// entry_hash of the mandate_verified event; "" for unmandated local
	// work). The settle hook closes the mandate's obligation from this.
	MandateRef string `json:"mandate_ref,omitempty"`
	// Runtime identity. owner_epoch is the daemon generation that admitted
	// the row. request_id is the caller idempotency key (empty when the
	// caller did not send one). vendor_ref is the pinned vendor job id.
	OwnerEpoch   int64      `json:"owner_epoch,omitempty"`
	AttemptID    string     `json:"attempt_id,omitempty"`
	DispatchedAt *time.Time `json:"dispatched_at,omitempty"`
	VendorRef    string     `json:"vendor_ref,omitempty"`
	RequestID    string     `json:"request_id,omitempty"`
	// C11: run-scoped allowance authority (empty for per-job mandate runs).
	RunAllowanceID string `json:"run_allowance_id,omitempty"`
	// AllowanceRemainingMicroUSD is the post-draw remainder (transient audit).
	AllowanceRemainingMicroUSD int64 `json:"-"`
}

type Runner struct {
	ledger       *ledger.Ledger
	bridgeClient pb.QuantumBridgeServiceClient
	jobQueue     chan *Job
	workers      int
	wg           sync.WaitGroup
	ctx          context.Context
	cancel       context.CancelFunc
	started      bool
	ownerEpoch   int64
	// aborted marks job IDs a supervisor abort settled as failed. Workers
	// consult it at execution entry and after bridge calls so an abort that
	// lands mid-flight still wins over a late completion.
	mu      sync.Mutex
	aborted map[string]bool
	// tenantMgr enforces lab-tenant autonomy and spend ceilings at admission.
	tenantMgr *tenants.Manager
	// sessionMgr enforces per-session spend limits at admission (same ledger,
	// constructed here so the Runner signature stays stable).
	sessionMgr *session.Manager
	// fidelityGate predicts whether a hardware run can produce a publishable
	// number before spending (Ring 3 second rail beside money).
	fidelityGate *fidelity.FidelityGate
	// resultSigner signs the result-receipt ledger event. Nil still produces
	// a hash-chained receipt but marks it signed=false; production should
	// commission KUBONA_RESULT_SIGNING_KEY_HEX (or the reviewer key).
	resultSigner kcrypto.Ed25519PrivateKey
	// resultSignerResolver, when set, resolves the live signing key per
	// result receipt (keyring rotation); falls back to resultSigner.
	resultSignerResolver func() (kcrypto.Ed25519PrivateKey, bool)
	// compiler analyzes circuits pre-dispatch (see SubmitJob). Nil means
	// no analysis runs and compile columns stay empty — the honest
	// "unanalyzed" state, never a silent skip. Wired by the daemon; tests
	// set it explicitly where they need it.
	compiler *qir.Compiler
	// settledHook fires after a job reaches COMPLETED, on the worker
	// goroutine. It owns no job state — persistence already landed before it
	// runs. Failed and aborted jobs never fire it: there is no measured
	// result to fold. The hook must be fast and non-blocking (ledger writes
	// and pure folds only); a slow hook stalls the worker pool.
	settledHook func(*Job)
	// failureHook fires after a job reaches FAILED, on the worker goroutine.
	// It records a negative result only; it cannot change the job outcome.
	failureHook func(*Job)
	// diskGuard freezes admission when set and blocking (S2 defense in
	// depth: the HTTP edge 503s first, but A2A/internal callers reach
	// SubmitJob directly). Nil means unguarded.
	diskGuard *disk.Guard
}

// SetDiskGuard attaches the S2 disk guard. Nil clears it. Safe to call
// before or after Start.
func (r *Runner) SetDiskGuard(g *disk.Guard) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.diskGuard = g
}

func (r *Runner) getDiskGuard() *disk.Guard {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.diskGuard
}

// SetCompiler registers the QIR compiler for pre-dispatch analysis.
// Nil clears it. Safe to call before or after Start.
func (r *Runner) SetCompiler(c *qir.Compiler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.compiler = c
}

func (r *Runner) getCompiler() *qir.Compiler {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.compiler
}

// SetSettledHook registers the post-completion callback (planner replan).
// Nil clears it. Safe to call before or after Start.
// SetResultSigner installs the Ed25519 key used for the per-result receipt
// ledger event. It does not affect admission or job execution.
func (r *Runner) SetResultSigner(key kcrypto.Ed25519PrivateKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resultSigner = append(kcrypto.Ed25519PrivateKey(nil), key...)
}

// SetResultSignerResolver installs a live key resolver consulted for each
// result receipt so keyring rotation takes effect without a restart. A nil
// resolver restores the static SetResultSigner behavior.
func (r *Runner) SetResultSignerResolver(fn func() (kcrypto.Ed25519PrivateKey, bool)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resultSignerResolver = fn
}

// LoadResultSigningKey reads the configured result-signing key. The dedicated
// variable wins; the reviewer key is a documented fallback so one commissioned
// local deployment does not need a second key. Invalid/absent keys return
// false (receipts remain hash-chained but signed=false).
func LoadResultSigningKey() (kcrypto.Ed25519PrivateKey, bool) {
	if strings.TrimSpace(os.Getenv("KUBONA_KEYRING_PATH")) != "" {
		_, _, priv, err := keysource.ActiveEd25519Any(strings.TrimSpace(os.Getenv("KUBONA_KEYRING_PATH")),
			[]string{keysource.PurposeResult, keysource.PurposeReviewer}, keysource.Options{})
		if err != nil {
			slog.Warn("[Kubona Core] result signing key keyring resolution failed", "error", err)
			return nil, false
		}
		return priv, true
	}
	for _, name := range []string{"KUBONA_RESULT_SIGNING_KEY_HEX", "KUBONA_REVIEWER_PRIVKEY_HEX"} {
		rawHex := strings.TrimSpace(os.Getenv(name))
		if rawHex == "" {
			continue
		}
		raw, err := hex.DecodeString(rawHex)
		if err != nil {
			continue
		}
		switch len(raw) {
		case kcrypto.Ed25519PrivateKeySize:
			key := kcrypto.Ed25519PrivateKey(append([]byte(nil), raw...))
			return key, true
		case kcrypto.Ed25519SeedSize:
			return kcrypto.NewEd25519PrivateKeyFromSeed(raw), true
		}
	}
	return nil, false
}

func (r *Runner) SetSettledHook(hook func(*Job)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settledHook = hook
}

func (r *Runner) getSettledHook() func(*Job) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.settledHook
}

// SetFailureHook registers the post-failure callback (negative-result fold).
// Nil clears it. Safe to call before or after Start.
func (r *Runner) SetFailureHook(hook func(*Job)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failureHook = hook
}

func (r *Runner) getFailureHook() func(*Job) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failureHook
}

func NewRunner(l *ledger.Ledger, bridgeClient pb.QuantumBridgeServiceClient, workers int) *Runner {
	if workers <= 0 {
		workers = 4
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Runner{
		ledger:       l,
		bridgeClient: bridgeClient,
		jobQueue:     make(chan *Job, 1000),
		workers:      workers,
		ctx:          ctx,
		cancel:       cancel,
		aborted:      make(map[string]bool),
		tenantMgr:    tenants.NewManager(l),
		sessionMgr:   session.NewManager(l),
		fidelityGate: fidelity.NewFidelityGate(),
	}
}

func (r *Runner) Start() {
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return
	}
	r.started = true
	r.mu.Unlock()
	for i := 0; i < r.workers; i++ {
		r.wg.Add(1)
		go r.workerLoop()
	}
}

func (r *Runner) Stop() {
	r.cancel()
	r.wg.Wait()
}

func (r *Runner) BridgeClient() pb.QuantumBridgeServiceClient {
	return r.bridgeClient
}

// FidelityGate exposes the runner's admission gate so Server and Runner share
// a single live calibration profile table.
func (r *Runner) FidelityGate() *fidelity.FidelityGate {
	return r.fidelityGate
}

func (r *Runner) tenantStore() *tenants.Manager {
	return r.tenantMgr
}

func (r *Runner) SubmitJob(sessionID, jobType string, params any) (*Job, error) {
	return r.submitJob(sessionID, jobType, params, 0, "")
}

// SubmitJobWithRequest is SubmitJob with the caller idempotency key written
// in the same transaction as the reservation and the job row.
func (r *Runner) SubmitJobWithRequest(sessionID, jobType string, params any, requestID string) (*Job, error) {
	return r.submitJob(sessionID, jobType, params, 0, requestID)
}

// SubmitJobWithDeclaredCost submits a job whose params schema carries no
// cost fields (A2A-mapped bridge tasks): spend is declared explicitly here
// instead. circuit_run keeps its params-embedded cost; a positive
// declaration for circuit_run is refused — one cost source per type.
func (r *Runner) SubmitJobWithDeclaredCost(sessionID, jobType string, params any, maxCostUSD float64) (*Job, error) {
	if jobType == "circuit_run" && maxCostUSD > 0 {
		return nil, fmt.Errorf("circuit_run carries cost in params: declared cost refused (one cost source)")
	}
	return r.submitJob(sessionID, jobType, params, maxCostUSD, "")
}

// mandateRefOf extracts the spend-mandate receipt reference from submit
// params (R2b): the admission-verified entry_hash the job settles
// against. Params without one (local/sim work) yield "" — unmandated
// jobs settle no obligation.
func mandateRefOf(data []byte) string {
	var p struct {
		MandateRef string `json:"mandate_ref"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return ""
	}
	return p.MandateRef
}

func (r *Runner) submitJob(sessionID, jobType string, params any, declaredCost float64, requestID string) (*Job, error) {
	data, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal params: %w", err)
	}
	if !knownJobTypes[jobType] {
		return nil, fmt.Errorf("unknown job type %q: dispatch refused", jobType)
	}

	// S2 defense in depth: the HTTP edge 503s first, but internal callers
	// (A2A executor, tests-as-clients) reach here directly.
	if g := r.getDiskGuard(); g != nil && g.Blocks() {
		snap := g.Snapshot()
		return nil, fmt.Errorf("storage_blocked: %s — dispatch frozen until disk space recovers", snap.Reason)
	}

	// Structural QASM gate first (cheapest check): malformed programs
	// refuse before admission, queue, ledger, or spend moves.
	// Compile analysis runs here too when a compiler is wired: the
	// summary (or its fallback estimate, honestly labeled) persists on
	// the job row, so launch inherits compilation provenance free.
	var compilerUsed string
	var fallbackEstimate bool
	if jobType == "circuit_run" {
		var qp struct {
			QASM string `json:"qasm"`
		}
		if err := json.Unmarshal(data, &qp); err == nil && qp.QASM != "" {
			if err := ValidateQASM(qp.QASM); err != nil {
				return nil, err
			}
			if c := r.getCompiler(); c != nil {
				summary, aerr := c.Analyze(qp.QASM)
				// Defensive refuse branch, kept deliberately: Analyze is
				// total today (semantic validation never errors — malformed
				// input refuses earlier at validateQASM), so this never
				// fires. It stays because a future fallible Analyze must
				// refuse here, not admit. Do not delete as "dead code".
				if aerr != nil {
					return nil, fmt.Errorf("compile analysis refused: %w", aerr)
				}
				compilerUsed, fallbackEstimate = summary.CompilerUsed, summary.FallbackEstimate
			}
		} else if qp.QASM == "" {
			return nil, fmt.Errorf("circuit_run requires qasm")
		}
	}
	// Sweep grid gate: out-of-range scans refuse with no residue, same rule.
	if jobType == "pes_sweep" {
		if _, err := ValidateSweepParams(data); err != nil {
			return nil, err
		}
	}

	// Pre-QPU admission gate: autonomy + hardware/mandate rules. Refusals
	// happen here, before any queue or ledger write, so rejected jobs leave
	// no residue and cost nothing. Success PLANS spend (bound lab +
	// authorized amount, nothing debited yet); the plan is debited inside
	// the SAME SQLite transaction as the job-row INSERT below
	// (reserveAndInsertJobTx), so a crash between ReserveSpend and INSERT
	// cannot leak a reservation. All three books (tenants, sessions, jobs)
	// live in the one ledger SQLite file (see ledger.OpenLedger initSchema),
	// so a single transaction covers them — no marker rows, no reaper.
	resTenant, resAmount, err := r.planAdmission(sessionID, jobType, data, declaredCost)
	if err != nil {
		return nil, err
	}

	j := &Job{
		ID:               uuid.New().String(),
		SessionID:        sessionID,
		Status:           pb.JobStatus_JOB_STATUS_QUEUED,
		JobType:          jobType,
		ParamsJSON:       data,
		CreatedAt:        time.Now().UTC(),
		ReservedTenant:   resTenant,
		ReservedAmount:   resAmount,
		CompilerUsed:     compilerUsed,
		FallbackEstimate: fallbackEstimate,
		MandateRef:       mandateRefOf(data),
		RunAllowanceID:   allowanceRefOf(data),
		RequestID:        requestID,
	}

	// money.FromUSD rejects NaN/Inf/out-of-range before anything moves.
	if _, merr := money.FromUSD(resAmount); merr != nil {
		return nil, fmt.Errorf("reservation amount: %w", merr)
	}
	if err := r.reserveAndInsertJobTx(j); err != nil {
		if requestID != "" && strings.Contains(err.Error(), "UNIQUE constraint failed") && strings.Contains(err.Error(), "request_id") {
			existing, gerr := r.JobByRequest(sessionID, requestID)
			if gerr != nil {
				return nil, gerr
			}
			return existing, nil
		}
		return nil, err
	}

	select {
	case <-r.ctx.Done():
		return j, nil
	case r.jobQueue <- j:
	}
	return j, nil
}

// reserveAndInsertJobTx debits the admission plan (tenant + session CAS
// guards) and persists the job row in ONE SQLite transaction, then seals the
// audit events. Commit is the atomic point: a crash before it rolls back
// BOTH the counters and the row (no leaked reservation, no orphan row); a
// crash after it leaves consistent books (the post-commit events are audit
// only and never move money twice — settle/release are CAS-guarded).
//
// The CAS UPDATEs replicate the manager discipline (tenants.ReserveSpend /
// session ReserveSpend) statement-for-statement inside the tx because those
// managers execute on the bare *sql.DB handle, not a tx. The single source
// of the guard predicates stays those managers; this tx mirrors them and
// names them. Failure maps to the same refusal vocabulary.
//
// Test hook: when testCrashBeforeCommit is true, the tx rolls back after the
// INSERT instead of committing, simulating a crash between reserve and
// insert. Production never sets it.
var testCrashBeforeCommit = false

func (r *Runner) reserveAndInsertJobTx(j *Job) error {
	resMicro, merr := money.FromUSD(j.ReservedAmount)
	if merr != nil {
		return fmt.Errorf("reservation amount: %w", merr)
	}
	db := r.ledger.DB()
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin admission transaction: %w", err)
	}
	// Rollback is a no-op after a successful Commit.
	defer tx.Rollback()

	if int64(resMicro) > 0 {
		res, err := tx.Exec(
			`UPDATE tenants SET spent_micro_usd = spent_micro_usd + ? WHERE id = ? AND status = 'active' AND spent_micro_usd + ? <= spend_ceiling_micro_usd AND ? <= spend_ceiling_micro_usd`,
			int64(resMicro), j.ReservedTenant, int64(resMicro), int64(resMicro))
		if err != nil {
			return fmt.Errorf("spend reservation failed: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("spend reservation failed: %w", err)
		}
		if n == 0 {
			return r.mapTenantReserveFailureTx(tx, j.ReservedTenant)
		}
		res, err = tx.Exec(
			`UPDATE sessions SET current_spend_micro_usd = current_spend_micro_usd + ? WHERE id = ? AND (spend_limit_micro_usd <= 0 OR current_spend_micro_usd + ? <= spend_limit_micro_usd)`,
			int64(resMicro), j.SessionID, int64(resMicro))
		if err != nil {
			return fmt.Errorf("session spend reservation failed: %w", err)
		}
		n, err = res.RowsAffected()
		if err != nil {
			return fmt.Errorf("session spend reservation failed: %w", err)
		}
		if n == 0 {
			return r.mapSessionReserveFailureTx(tx, j.SessionID)
		}
	}
	fallbackInt := 0
	if j.FallbackEstimate {
		fallbackInt = 1
	}
	if j.AttemptID == "" {
		j.AttemptID = uuid.NewString()
	}
	// C11: consume one allowance draw inside this transaction. A refused draw
	// (status/expiry/cap change since planning) rolls back the reservation too.
	if j.RunAllowanceID != "" {
		remaining, derr := r.ledger.DrawRunAllowanceTx(tx, j.RunAllowanceID, j.ID, j.RequestID, int64(resMicro))
		if derr != nil {
			return fmt.Errorf("run allowance draw refused: %w", derr)
		}
		j.AllowanceRemainingMicroUSD = remaining
	}
	j.OwnerEpoch = r.ownerEpoch
	query := `INSERT INTO jobs (id, session_id, status, job_type, params_json, created_at, reserved_tenant, reserved_amount_micro_usd, compiler_used, fallback_estimate, mandate_ref, owner_epoch, attempt_id, request_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if _, err := tx.Exec(query, j.ID, j.SessionID, j.Status.String(), j.JobType, string(j.ParamsJSON), j.CreatedAt, j.ReservedTenant, int64(resMicro), j.CompilerUsed, fallbackInt, j.MandateRef, j.OwnerEpoch, j.AttemptID, j.RequestID); err != nil {
		return fmt.Errorf("failed to save job to db: %w", err)
	}
	if testCrashBeforeCommit {
		// Simulated crash after reserve+insert, before commit: the
		// deferred Rollback unwinds both. Callers observe an error and
		// the books must show zero movement (proven by test).
		return fmt.Errorf("simulated crash between reserve and insert: rolled back")
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit admission transaction: %w", err)
	}
	// Post-commit audit only (money already moved atomically).
	if int64(resMicro) > 0 {
		r.appendMoneyEvent(j.ReservedTenant, "tenant_spend_reserved", map[string]any{
			"tenant_id": j.ReservedTenant, "amount_usd": j.ReservedAmount})
		r.appendMoneyEvent(j.SessionID, "session_spend_reserved", map[string]any{
			"session_id": j.SessionID, "amount_usd": j.ReservedAmount})
	}
	if j.RunAllowanceID != "" {
		r.appendMoneyEvent(j.SessionID, "run_allowance_drawn", map[string]any{
			"allowance_id": j.RunAllowanceID, "job_id": j.ID,
			"amount_usd":    j.ReservedAmount,
			"remaining_usd": float64(j.AllowanceRemainingMicroUSD) / 1e6,
		})
	}
	r.appendMoneyEvent(j.SessionID, "job_queued", j)
	return nil
}

// mapTenantReserveFailureTx names a failed in-tx tenant debit with the same
// vocabulary as tenants.ReserveSpend (unknown / suspended / ceiling).
func (r *Runner) mapTenantReserveFailureTx(tx *sql.Tx, tenantID string) error {
	var status, id string
	if err := tx.QueryRow(`SELECT id, status FROM tenants WHERE id = ?`, tenantID).Scan(&id, &status); err != nil {
		return fmt.Errorf("unknown tenant %q: dispatch refused", tenantID)
	}
	if status != "active" {
		return tenants.ErrTenantSuspended
	}
	return tenants.ErrCeilingExceeded
}

// mapSessionReserveFailureTx names a failed in-tx session debit with the
// same vocabulary as session ReserveSpend (unknown session / limit).
func (r *Runner) mapSessionReserveFailureTx(tx *sql.Tx, sessionID string) error {
	var id string
	if err := tx.QueryRow(`SELECT id FROM sessions WHERE id = ?`, sessionID).Scan(&id); err != nil {
		return fmt.Errorf("unknown session %q: dispatch refused", sessionID)
	}
	return fmt.Errorf("session %q spend limit exceeded: dispatch refused", sessionID)
}

// RecordQuantumBridgeJob persists a job row in SQLite for a job dispatched
// via the Python QuantumBridgeService (POST /api/quantum/jobs — Phase 1
// single-book unification, F-NEW-05). The job is NOT placed on Go's internal
// worker channel (the Python JobRunner executes it), so it never double-runs;
// recording it in SQLite ensures DeleteBlockers, ListJobs, CancelSessionJobs,
// and releaseReservation operate on one unified table.
func (r *Runner) RecordQuantumBridgeJob(jobID, sessionID, provider, qasm string, shots int, tenantID string, reservedUSD float64, mandateRef string) error {
	if jobID == "" || sessionID == "" {
		return nil
	}
	paramsBytes, _ := json.Marshal(map[string]any{
		"qasm":              qasm,
		"requested_backend": provider,
		"shots":             shots,
		"max_cost_usd":      reservedUSD,
		"mandate_ref":       mandateRef,
		"origin":            "quantum_bridge_rpc",
	})
	now := time.Now().UTC()
	j := &Job{
		ID:             jobID,
		SessionID:      sessionID,
		Status:         pb.JobStatus_JOB_STATUS_QUEUED,
		JobType:        "circuit_run",
		ParamsJSON:     paramsBytes,
		CreatedAt:      now,
		ReservedTenant: tenantID,
		ReservedAmount: reservedUSD,
		MandateRef:     mandateRef,
	}
	resMicro, merr := money.FromUSD(reservedUSD)
	if merr != nil {
		return fmt.Errorf("bridge job reservation: %w", merr)
	}
	query := `INSERT OR IGNORE INTO jobs (id, session_id, status, job_type, params_json, created_at, reserved_tenant, reserved_amount_micro_usd, compiler_used, fallback_estimate, mandate_ref) VALUES (?, ?, ?, ?, ?, ?, ?, ?, '', 0, ?)`
	if _, err := r.ledger.DB().Exec(query, j.ID, j.SessionID, j.Status.String(), j.JobType, string(j.ParamsJSON), j.CreatedAt, j.ReservedTenant, int64(resMicro), j.MandateRef); err != nil {
		return fmt.Errorf("failed to record quantum bridge job: %w", err)
	}
	r.appendMoneyEvent(sessionID, "job_queued", j)
	return nil
}

// JobSession returns the session a persisted job belongs to. Quantum
// status/cancel use it to enforce ownership before touching the bridge;
// missing attribution refuses instead of skipping the tenant check.
func (r *Runner) JobSession(jobID string) (string, bool) {
	var sid string
	if err := r.ledger.DB().QueryRow(`SELECT session_id FROM jobs WHERE id = ?`, jobID).Scan(&sid); err != nil {
		return "", false
	}
	return sid, sid != ""
}

// AdoptExternalJob records a completed job that ran in the Python workflow
// rail but must be visible in the Go jobs book. The Python workflow engine
// still executes the tool, so this is an adoption, not a second execution:
// one job id, one result, one Go ledger receipt. No spend reservation is
// created because the workflow route owns its own ceiling; the adopted row
// is terminal and cannot be re-run.
func (r *Runner) AdoptExternalJob(sessionID, jobID, jobType string, resultJSON []byte) (*Job, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(jobID) == "" {
		return nil, fmt.Errorf("adopted job needs session and job id")
	}
	if existing, err := r.GetJob(jobID); err == nil && existing != nil {
		return existing, nil
	}
	if len(resultJSON) == 0 || !json.Valid(resultJSON) {
		return nil, fmt.Errorf("adopted job %s has no valid result", jobID)
	}
	now := time.Now().UTC()
	params, _ := json.Marshal(map[string]any{
		"source": "python_workflow_adopted", "job_id": jobID,
	})
	j := &Job{
		ID: jobID, SessionID: sessionID, Status: pb.JobStatus_JOB_STATUS_COMPLETED,
		JobType: jobType, ParamsJSON: params, ResultJSON: json.RawMessage(resultJSON),
		CreatedAt: now, CompletedAt: &now,
	}
	if _, err := r.ledger.DB().Exec(
		`INSERT INTO jobs (id, session_id, status, job_type, params_json, result_json, created_at, completed_at, reserved_tenant, reserved_amount_micro_usd)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, '', 0)`,
		j.ID, j.SessionID, j.Status.String(), j.JobType, string(j.ParamsJSON),
		string(j.ResultJSON), j.CreatedAt, now,
	); err != nil {
		return nil, fmt.Errorf("adopt external job: %w", err)
	}
	receipt := map[string]any{
		"job_id": jobID, "session_id": sessionID, "job_type": jobType,
		"status": "completed", "adopted": true, "source": "python_workflow",
	}
	r.appendMoneyEvent(sessionID, "job_queued", receipt)
	r.appendMoneyEvent(sessionID, "job_settled", receipt)
	if hook := r.getSettledHook(); hook != nil {
		hook(j)
	}
	return j, nil
}

// SyncQuantumBridgeJobStatus reconciles a Python QuantumBridgeService job's
// status into SQLite jobs (F-NEW-05). Every terminal state (completed,
// failed, cancelled) settles the spend reservation against reported vendor
// usage — measured usage always wins; unknown usage keeps the estimate
// loudly (settlement_skipped_unknown_usage); explicit zero usage releases
// everything. Pre-vendor terminals (no hardware id, no usage — the vendor
// never ran) release the reservation.
func (r *Runner) SyncQuantumBridgeJobStatus(jobID, bridgeStatus, resultJSON string) {
	if jobID == "" {
		return
	}
	j, err := r.GetJob(jobID)
	if err != nil || j == nil {
		return
	}
	if r.quarantineLateResult(j, bridgeStatus, resultJSON) {
		return
	}
	switch strings.ToLower(strings.TrimSpace(bridgeStatus)) {
	case "running":
		_, _ = r.ledger.DB().Exec(
			`UPDATE jobs SET status = ? WHERE id = ? AND status = ?`,
			pb.JobStatus_JOB_STATUS_RUNNING.String(), jobID, pb.JobStatus_JOB_STATUS_QUEUED.String(),
		)
	case "completed":
		now := time.Now().UTC()
		res, err := r.ledger.DB().Exec(
			`UPDATE jobs SET status = ?, result_json = ?, completed_at = ? WHERE id = ? AND (status `+liveStatusClause+` OR status = ?)`,
			append([]any{pb.JobStatus_JOB_STATUS_COMPLETED.String(), resultJSON, now, jobID}, append(append([]any{}, liveStatusArgs...), pb.JobStatus_JOB_STATUS_OUTCOME_UNKNOWN.String())...)...,
		)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				j.Status = pb.JobStatus_JOB_STATUS_COMPLETED
				j.ResultJSON = json.RawMessage(resultJSON)
				j.CompletedAt = &now
				// Settle the reservation down to measured usage when the
				// provider reports it; the estimate is a ceiling, not the bill.
				// P0: actual_usd is a POINTER — a completion LACKING actual_usd
				// unmarshals to nil (unknown), never to 0. Settling an unknown
				// 0 would refund the entire estimate as if nothing ran. Settle
				// ONLY when usage is present, finite, and within
				// 0 <= actual <= reserved; otherwise the reservation stands and
				// a settlement_skipped_unknown_usage event seals why.
				// Measured usage always wins — including on failure/cancel
				// terminals below; unknown usage keeps the estimate loudly
				// (extended Q-51: the old "hardware-id failure keeps the full
				// estimate" rule now applies ONLY when no usage was reported).
				r.settleTerminalFromResult(j, resultJSON)
				if !r.attachResultReceipt(j) {
					r.appendMoneyEvent(j.SessionID, "job_settled", j)
				}
				if hook := r.getSettledHook(); hook != nil {
					hook(j)
				}
			}
		}
	case "failed", "cancelled":
		now := time.Now().UTC()
		terminal := pb.JobStatus_JOB_STATUS_FAILED
		if strings.EqualFold(strings.TrimSpace(bridgeStatus), "cancelled") ||
			strings.EqualFold(strings.TrimSpace(bridgeStatus), "canceled") {
			terminal = pb.JobStatus_JOB_STATUS_CANCELLED
		}
		res, err := r.ledger.DB().Exec(
			`UPDATE jobs SET status = ?, result_json = ?, completed_at = ? WHERE id = ? AND (status `+liveStatusClause+` OR status = ?)`,
			append([]any{terminal.String(), resultJSON, now, jobID}, append(append([]any{}, liveStatusArgs...), pb.JobStatus_JOB_STATUS_OUTCOME_UNKNOWN.String())...)...,
		)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				j.Status = terminal
				j.ResultJSON = json.RawMessage(resultJSON)
				j.CompletedAt = &now
				// Failure/cancel settlement (extended Q-51): measured vendor
				// usage settles reserved→actual exactly like a completion
				// (CAS-guarded, single-flight, idempotent). Zero-usage
				// terminals release everything. A terminal with NO usage
				// report keeps the estimate and seals a settlement_skipped
				// event — except pre-vendor failures (no hardware id pinned:
				// the vendor never ran), which release.
				r.settleTerminalFromResult(j, resultJSON)
				r.appendMoneyEvent(j.SessionID, "job_settled", j)
				if hook := r.getFailureHook(); hook != nil {
					hook(j)
				}
			}
		}
	}
}

// terminalUsage is every shape a vendor result reports spend-relevant usage
// in. Providers carry actual_usd top-level (synchronous wait path) or nested
// under result (deferred poll path) — both settle identically. usage_seconds
// is the raw meter: an explicit 0 means the vendor reports nothing ran
// (release everything), while a missing reading means unknown (keep loudly).
// hardware_job_id marks post-vendor terminals (the vendor may have run).
type terminalUsage struct {
	ActualUSD     *float64 `json:"actual_usd"`
	UsageSeconds  *float64 `json:"usage_seconds"`
	HardwareJobID string   `json:"hardware_job_id"`
	Result        struct {
		ActualUSD    *float64 `json:"actual_usd"`
		UsageSeconds *float64 `json:"usage_seconds"`
	} `json:"result"`
}

// extractTerminalUsage parses a terminal result payload. ok=false means the
// payload is unreadable (unknown usage, never zero).
func extractTerminalUsage(resultJSON string) (actual *float64, usageSeconds *float64, hardwareJobID string, ok bool) {
	var u terminalUsage
	if err := json.Unmarshal([]byte(resultJSON), &u); err != nil {
		return nil, nil, "", false
	}
	actual = u.ActualUSD
	if actual == nil {
		actual = u.Result.ActualUSD
	}
	usageSeconds = u.UsageSeconds
	if usageSeconds == nil {
		usageSeconds = u.Result.UsageSeconds
	}
	return actual, usageSeconds, u.HardwareJobID, true
}

// settleTerminalFromResult settles one terminal job (any terminal status)
// from its reported vendor usage. It is the single settlement funnel for
// completed/failed/cancelled bridge terminals — one vocabulary, one CAS
// discipline:
//
//   - measured actual_usd (finite, >= 0, <= reserved): settleReservation
//     down to actual (actual == 0 settles to zero = full release);
//   - actual_usd above the reservation or non-finite/negative: keep the
//     estimate + seal settlement_skipped with the cause;
//   - no actual_usd but explicit usage_seconds == 0: the vendor reports
//     nothing ran — release everything;
//   - no usage at all: pre-vendor terminals (no hardware id — the vendor
//     never ran) release; post-vendor terminals keep the estimate and seal
//     settlement_skipped (actual_usd_missing), because the hardware may
//     have run despite reporting nothing.
//
// No reservation (reserved <= 0) is a no-op. settleReservation and
// releaseReservation are CAS-guarded, so concurrent terminal racers settle
// exactly once.
func (r *Runner) settleTerminalFromResult(j *Job, resultJSON string) {
	if j == nil {
		return
	}
	actual, usageSeconds, hardwareJobID, ok := extractTerminalUsage(resultJSON)
	effectiveRef := hardwareJobID
	if effectiveRef == "" {
		effectiveRef = j.VendorRef
	}
	postVendor := effectiveRef != "" || (j.DispatchedAt != nil && jobMayReachVendor(j.JobType, j.ParamsJSON))
	if j.ReservedAmount <= 0 && !ok {
		return
	}
	if !ok {
		if postVendor {
			r.emitSettlementSkipped(j, "result_unreadable")
			return
		}
		r.releaseReservation(j.ID)
		return
	}
	if actual != nil {
		a := *actual
		if math.IsNaN(a) || math.IsInf(a, 0) || a < 0 {
			r.emitSettlementSkipped(j, "actual_usd_not_finite_nonnegative")
			return
		}
		if j.ReservedAmount > 0 && a > j.ReservedAmount {
			r.emitSettlementSkipped(j, "actual_usd_above_reserved")
			return
		}
		// 0 <= actual <= reserved (or unreserved): settle down to measured.
		r.settleReservation(j, a)
		return
	}
	if usageSeconds != nil && *usageSeconds == 0 {
		r.releaseReservation(j.ID)
		return
	}
	if postVendor {
		r.emitSettlementSkipped(j, "actual_usd_missing")
		return
	}
	r.releaseReservation(j.ID)
}

func (r *Runner) workerLoop() {
	defer r.wg.Done()
	for {
		select {
		case <-r.ctx.Done():
			return
		case j, ok := <-r.jobQueue:
			if !ok {
				return
			}
			r.executeJob(j)
		}
	}
}

func augmentQAOAResult(resultData, paramsJSON []byte) []byte {
	var params struct {
		QAOAMeta *struct {
			SourceJobID string   `json:"source_job_id"`
			OptimalCut  int      `json:"optimal_cut"`
			EnergyExact float64  `json:"energy_exact"`
			Nodes       int      `json:"nodes"`
			Edges       [][2]int `json:"edges"`
		} `json:"qaoa_meta"`
	}
	if json.Unmarshal(paramsJSON, &params) != nil || params.QAOAMeta == nil || len(params.QAOAMeta.Edges) == 0 {
		return resultData
	}
	var result map[string]any
	if json.Unmarshal(resultData, &result) != nil {
		return resultData
	}
	countsRaw, _ := json.Marshal(result["counts"])
	var counts map[string]int
	if json.Unmarshal(countsRaw, &counts) != nil || len(counts) == 0 {
		return resultData
	}
	total := 0
	cutSum := 0.0
	for bs, n := range counts {
		total += n
		bits := []byte(bs)
		for i, j := 0, len(bits)-1; i < j; i, j = i+1, j-1 {
			bits[i], bits[j] = bits[j], bits[i]
		}
		mask := 0
		for i, b := range bits {
			if b == '1' {
				mask |= 1 << i
			}
		}
		cut := 0
		for _, e := range params.QAOAMeta.Edges {
			if ((mask >> e[0]) & 1) != ((mask >> e[1]) & 1) {
				cut++
			}
		}
		cutSum += float64(cut * n)
	}
	if total == 0 {
		return resultData
	}
	measured := cutSum / float64(total)
	result["qaoa_meta"] = params.QAOAMeta
	result["measured_cut"] = measured
	if params.QAOAMeta.OptimalCut > 0 {
		result["approximation_ratio"] = measured / float64(params.QAOAMeta.OptimalCut)
	}
	result["hardware"] = true
	out, err := json.Marshal(result)
	if err != nil {
		return resultData
	}
	return out
}

func (r *Runner) executeJob(j *Job) {
	if r.isAborted(j.ID) {
		r.failJob(j, "aborted by supervisor before execution")
		return
	}

	// Claim the row before any vendor call. A second worker, or a boot
	// reconcile that already classified this id, must not dispatch again.
	claimed, err := r.ledger.DB().Exec(
		`UPDATE jobs SET status = ? WHERE id = ? AND status = ?`,
		pb.JobStatus_JOB_STATUS_RUNNING.String(), j.ID, pb.JobStatus_JOB_STATUS_QUEUED.String())
	if err != nil {
		return
	}
	if n, _ := claimed.RowsAffected(); n != 1 {
		return
	}
	j.Status = pb.JobStatus_JOB_STATUS_RUNNING
	r.ledger.AppendEvent(j.SessionID, "job_started", j)

	var resultData []byte
	var execErr error

	if r.bridgeClient == nil {
		execErr = fmt.Errorf("bridge client unavailable: no %s computation performed", j.JobType)
	} else {
		switch j.JobType {
		case "circuit_run":
			var req pb.CircuitExecutionRequest
			if err := json.Unmarshal(j.ParamsJSON, &req); err != nil {
				execErr = err
				break
			}
			req.JobId = j.ID
			req.SessionId = j.SessionID
			r.markDispatched(j)
			resp, err := r.bridgeClient.ExecuteCircuit(r.ctx, &req)
			if err != nil {
				execErr = err
			} else if !resp.Success {
				// W1.8: bridge-reported failure settles failed, never
				// completed with a zero payload (every RPC type below).
				execErr = fmt.Errorf("bridge reports failure: %s", resp.ErrorMessage)
			} else {
				resultData, _ = json.Marshal(resp)
				resultData = augmentQAOAResult(resultData, j.ParamsJSON)
			}

		case "circuit_cut":
			var req pb.CircuitCutRequest
			if err := json.Unmarshal(j.ParamsJSON, &req); err != nil {
				execErr = err
				break
			}
			resp, err := r.bridgeClient.CutCircuit(r.ctx, &req)
			if err != nil {
				execErr = err
			} else if !resp.Success {
				execErr = fmt.Errorf("bridge reports failure: %s", resp.ErrorMessage)
			} else {
				resultData, _ = json.Marshal(resp)
			}

		case "classical_anchor":
			var req pb.ClassicalAnchorRequest
			if err := json.Unmarshal(j.ParamsJSON, &req); err != nil {
				execErr = err
				break
			}
			resp, err := r.bridgeClient.ComputeClassicalAnchor(r.ctx, &req)
			if err != nil {
				execErr = err
			} else if !resp.Success {
				execErr = fmt.Errorf("bridge reports failure: %s", resp.ErrorMessage)
			} else {
				resultData, _ = json.Marshal(resp)
			}

		case "claim_eval":
			var req pb.ClaimEvaluationRequest
			if err := json.Unmarshal(j.ParamsJSON, &req); err != nil {
				execErr = err
				break
			}
			resp, err := r.bridgeClient.EvaluateWavefunction(r.ctx, &req)
			if err != nil {
				execErr = err
			} else if !resp.Success {
				execErr = fmt.Errorf("bridge reports failure: %s", resp.ErrorMessage)
			} else {
				resultData, _ = json.Marshal(resp)
			}

		case "krylov_solve":
			var req pb.QuantumKrylovRequest
			if err := json.Unmarshal(j.ParamsJSON, &req); err != nil {
				execErr = err
				break
			}
			resp, err := r.bridgeClient.ExecuteQuantumKrylov(r.ctx, &req)
			if err != nil {
				execErr = err
			} else if !resp.Success {
				execErr = fmt.Errorf("bridge reports failure: %s", resp.ErrorMessage)
			} else {
				resultData, _ = json.Marshal(resp)
			}

		case "mitigate":
			var req pb.MitigationRequest
			if err := json.Unmarshal(j.ParamsJSON, &req); err != nil {
				execErr = err
				break
			}
			resp, err := r.bridgeClient.MitigateCircuit(r.ctx, &req)
			if err != nil {
				execErr = err
			} else if !resp.Success {
				execErr = fmt.Errorf("bridge reports failure: %s", resp.ErrorMessage)
			} else {
				resultData, _ = json.Marshal(resp)
			}

		case "krylov_json":
			resp, err := r.bridgeClient.RunExperiment(r.ctx, &pb.ExperimentRequest{
				SpecJson: string(j.ParamsJSON), SessionId: j.SessionID,
			})
			if err != nil {
				execErr = fmt.Errorf("RunExperiment RPC failed: %w", err)
			} else if !resp.Ok {
				execErr = fmt.Errorf("krylov refused: %s", resp.ErrorMessage)
			} else {
				resultData = []byte(resp.ResultJson)
				var probe struct {
					Success bool `json:"success"`
				}
				if err := json.Unmarshal(resultData, &probe); err != nil || !probe.Success {
					execErr = fmt.Errorf("krylov returned no success result: %s", string(resultData))
				}
			}

		case "mitigate_json":
			// The direct mitigation route needs the full mitigation receipt
			// (measured/inferred labels, fit diagnostics, error-bound method).
			// The legacy typed RPC cannot carry those fields; RunExperiment
			// returns the complete JSON object under the same job/settlement
			// rail.
			resp, err := r.bridgeClient.RunExperiment(r.ctx, &pb.ExperimentRequest{
				SpecJson: string(j.ParamsJSON), SessionId: j.SessionID,
			})
			if err != nil {
				execErr = fmt.Errorf("RunExperiment RPC failed: %w", err)
			} else if !resp.Ok {
				execErr = fmt.Errorf("mitigation refused: %s", resp.ErrorMessage)
			} else {
				resultData = []byte(resp.ResultJson)
				var probe struct {
					Success bool `json:"success"`
				}
				if err := json.Unmarshal(resultData, &probe); err != nil || !probe.Success {
					execErr = fmt.Errorf("mitigation returned no success result: %s", string(resultData))
				}
			}

		case "pes_sweep":
			var sp PesSweepParams
			if err := json.Unmarshal(j.ParamsJSON, &sp); err != nil {
				execErr = err
				break
			}
			if _, err := ValidateSweepParams(j.ParamsJSON); err != nil {
				execErr = err
				break
			}
			resultData, execErr = r.executePesSweep(&sp)

		case "vqe_pes":
			// D-04: multi-point PES streams progress frames. Each frame is
			// appended to the session ledger (the console SSE feed), and the
			// final completed frame carries the full result envelope.
			if r.bridgeClient == nil {
				execErr = fmt.Errorf("%w: refusing %s without a compute plane", ErrBridgeUnavailable, j.JobType)
				break
			}
			r.markDispatched(j)
			stream, err := r.bridgeClient.StreamExperiment(r.ctx, &pb.ExperimentRequest{
				SpecJson:  string(experimentSpecForBridge(j)),
				SessionId: j.SessionID,
			})
			if err != nil {
				execErr = fmt.Errorf("StreamExperiment RPC failed: %w", err)
				break
			}
			var finalJSON string
			for {
				ev, recvErr := stream.Recv()
				if recvErr == io.EOF {
					break
				}
				if recvErr != nil {
					execErr = fmt.Errorf("StreamExperiment RPC failed: %w", recvErr)
					break
				}
				frame := map[string]any{
					"sequence": ev.Sequence,
					"stage":    ev.Stage,
					"progress": ev.Progress,
				}
				if ev.ResultJson != "" {
					var decoded map[string]any
					if jsonErr := json.Unmarshal([]byte(ev.ResultJson), &decoded); jsonErr == nil {
						frame["point"] = decoded
					}
				}
				if ev.ErrorMessage != "" {
					frame["error"] = ev.ErrorMessage
				}
				r.ledger.AppendEvent(j.SessionID, "experiment_progress", frame)
				switch ev.Stage {
				case "completed":
					finalJSON = ev.ResultJson
				case "failed", "cancelled":
					execErr = fmt.Errorf("experiment %s: %s", ev.Stage, ev.ErrorMessage)
				}
			}
			if execErr != nil {
				break
			}
			if finalJSON == "" {
				execErr = fmt.Errorf("experiment progress stream ended without a completed result")
				break
			}
			resultData = []byte(finalJSON)
			var probe struct {
				Success bool `json:"success"`
			}
			if err := json.Unmarshal(resultData, &probe); err != nil || !probe.Success {
				execErr = fmt.Errorf("experiment stream returned no success result: %s", string(resultData))
			}

		case "vqe_run", "geometry_optimization", "vqe_repeats", "qaoa_run", "excited_state", "reaction", "spin_chain", "thermodynamic_limit", "conjecture_run", "lattice_dynamics", "hardware_experiment", "hardware_pes", "qaoa_hardware", "spin_chain_hardware", "qec_hardware", "qec_code_eval", "qec_distance", "qec_memory_sim", "qec_campaign_b", "qec_campaign_a", "qec_magic_state_search", "classical_challenger", "chemistry_active_space", "periodic_band_gap", "sqd_offline", "bio_align", "mission_step":
			// The bridge owns the PySCF/Qiskit experiment runner; the Go
			// worker owns the ledger job, budget, and settlement. The params
			// object is the versioned experiment spec.
			if r.bridgeClient == nil {
				execErr = fmt.Errorf("%w: refusing %s without a compute plane", ErrBridgeUnavailable, j.JobType)
				break
			}
			r.markDispatched(j)
			resp, err := r.bridgeClient.RunExperiment(r.ctx, &pb.ExperimentRequest{
				SpecJson:  string(experimentSpecForBridge(j)),
				SessionId: j.SessionID,
			})
			if err != nil {
				execErr = fmt.Errorf("RunExperiment RPC failed: %w", err)
				break
			}
			if !resp.Ok {
				execErr = fmt.Errorf("experiment refused: %s", resp.ErrorMessage)
				// A structured !resp.Ok refusal with no pinned vendor id (neither on
				// the job row nor inside ResultJson) occurred before any vendor QPU
				// job was created; fail with explicit zero usage so the reservation
				// releases instead of leaking tenant spend (HW-02 / D-04).
				if j.VendorRef == "" && !resultHasVendorRef(resp.ResultJson) {
					r.failPreVendorRefusal(j, execErr.Error(), needForJob(j, execErr))
					return
				}
				break
			}
			resultData = []byte(resp.ResultJson)
			var probe struct {
				Success       bool   `json:"success"`
				Deferred      bool   `json:"deferred"`
				HardwareJobID string `json:"hardware_job_id"`
			}
			if err := json.Unmarshal(resultData, &probe); err != nil || !probe.Success {
				execErr = fmt.Errorf("experiment returned no success result: %s", string(resultData))
			} else if probe.Deferred && strings.TrimSpace(probe.HardwareJobID) != "" {
				// IBM-01: non-blocking deferred hardware dispatch. Pin the vendor
				// handle on the job row, release this worker goroutine immediately,
				// and poll QuantumJobStatus asynchronously until IBM settles.
				r.pinVendorRef(j.ID, resultData)
				j.Status = pb.JobStatus_JOB_STATUS_RUNNING
				j.ResultJSON = resultData
				_, _ = r.ledger.DB().Exec(
					`UPDATE jobs SET status = ?, result_json = ? WHERE id = ? AND status `+liveStatusClause,
					append([]any{j.Status.String(), string(j.ResultJSON), j.ID}, liveStatusArgs...)...,
				)
				go r.pollDeferredHardwareJob(j.ID, j.SessionID, strings.TrimSpace(probe.HardwareJobID))
				return
			}

		default:
			execErr = fmt.Errorf("unknown job type: %s", j.JobType)
		}
	}

	if len(resultData) > 0 {
		r.pinVendorRef(j.ID, resultData)
	}
	now := time.Now().UTC()
	j.CompletedAt = &now
	if execErr != nil {
		if r.sealOutcomeUnknown(j, execErr) {
			return
		}
		r.failJobWithNeed(j, execErr.Error(), needForJob(j, execErr))
		return
	}
	if err := validateExperimentResultVersion(j.JobType, resultData); err != nil {
		r.failJob(j, err.Error())
		return
	}
	// Attach structured hook-error linkage before the result receipt signs the
	// settled payload, so job API consumers and the Console card see the same
	// d_circ < d_proved warning stored in qec_runs.notes.
	resultData = r.enrichQecHookWarning(j, resultData)
	// S6: bound persisted results. Bridge/sweep payloads are structured,
	// so oversize blobs refuse (fail-closed, auditable) rather than
	// truncate into unparseable JSON. Sandbox streams are bounded
	// separately at parseHarnessOutput (truncation with flags).
	if len(resultData) > MaxStoredResultBytes {
		r.failJob(j, fmt.Sprintf("result_too_large: %d bytes exceeds %d cap — refusing to persist an unbounded blob", len(resultData), MaxStoredResultBytes))
		return
	}
	// An abort that landed mid-flight wins over the late completion, but the
	// computed result is preserved for provenance instead of being dropped.
	// Settlement funnels through settleTerminalFromResult like every other
	// terminal: measured usage wins, zero usage releases, unknown pre-vendor
	// usage releases, unknown post-vendor usage keeps loudly.
	if r.isAborted(j.ID) {
		j.Status = pb.JobStatus_JOB_STATUS_FAILED
		if len(resultData) > 0 {
			j.ResultJSON = resultData
		} else {
			errRes, _ := json.Marshal(map[string]string{"error": "aborted by supervisor during execution"})
			j.ResultJSON = errRes
		}
		r.settleTerminalFromResult(j, string(j.ResultJSON))
	} else {
		j.Status = pb.JobStatus_JOB_STATUS_COMPLETED
		j.ResultJSON = resultData
	}

	// Settle any completed job that held a reservation (both host-only
	// simulator/chemistry/mitigation runs and hardware jobs) so envelopes
	// never leak across tenant/session ceilings.
	if j.Status == pb.JobStatus_JOB_STATUS_COMPLETED && j.ReservedAmount > 0 {
		r.settleTerminalFromResult(j, string(j.ResultJSON))
	}
	// Attach the receipt before publishing the terminal row: a poller that
	// sees COMPLETED must never observe a result whose receipt is still in
	// flight. The receipt event is hash-chained; the row update follows.
	settledAppended := false
	if j.Status == pb.JobStatus_JOB_STATUS_COMPLETED {
		settledAppended = r.attachResultReceipt(j)
	}
	res, uerr := r.ledger.DB().Exec(
		`UPDATE jobs SET status = ?, result_json = ?, completed_at = ? WHERE id = ? AND status `+liveStatusClause,
		append([]any{j.Status.String(), string(j.ResultJSON), j.CompletedAt, j.ID}, liveStatusArgs...)...,
	)
	r.mu.Lock()
	delete(r.aborted, j.ID)
	r.mu.Unlock()
	updated := false
	if uerr == nil && res != nil {
		if n, _ := res.RowsAffected(); n > 0 {
			updated = true
		}
	}
	if !updated {
		return
	}
	if !settledAppended {
		r.ledger.AppendEvent(j.SessionID, "job_settled", j)
	}
	if j.Status == pb.JobStatus_JOB_STATUS_COMPLETED {
		r.recordSettledQecRun(j)
		if hook := r.getSettledHook(); hook != nil {
			hook(j)
		}
	} else if j.Status == pb.JobStatus_JOB_STATUS_FAILED {
		if hook := r.getFailureHook(); hook != nil {
			hook(j)
		}
	}
}

// attachResultReceipt appends a signed ledger-backed receipt inside the
// result object, then persists the updated result. The event hash is computed
// over the pre-receipt job payload; the receipt itself names that entry and
// the SHA-256 of the result it attests.
func (r *Runner) attachResultReceipt(j *Job) bool {
	if len(j.ResultJSON) == 0 {
		return false
	}
	resultHash := kcrypto.HashSHA256(j.ResultJSON)
	r.mu.Lock()
	signer := r.resultSigner
	resolver := r.resultSignerResolver
	r.mu.Unlock()
	if resolver != nil {
		if live, ok := resolver(); ok {
			signer = live
		} else {
			signer = nil
		}
	}
	rec, err := r.ledger.AppendSignedEvent(j.SessionID, "job_settled", j, signer)
	if err != nil || rec == nil {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(j.ResultJSON, &obj) != nil || obj == nil {
		return false
	}
	alg := "ed25519"
	if rec.DualSignature != nil {
		alg = "ed25519+ml-dsa-65"
	}
	receiptMap := map[string]any{
		"algorithm":         alg,
		"ledger_entry_hash": rec.EntryHash,
		"result_sha256":     hex.EncodeToString(resultHash[:]),
		"signer_pubkey":     rec.SignerPubkey,
		"signature":         rec.Signature,
		"signed":            rec.Signature != "",
		"hash_version":      rec.HashVersion,
		"signature_domain":  rec.SignatureDomain,
	}
	if rec.DualSignature != nil {
		receiptMap["dual_signature"] = rec.DualSignature
	}
	receipt, _ := json.Marshal(receiptMap)
	obj["result_receipt"] = receipt
	updated, err := json.Marshal(obj)
	if err != nil {
		return false
	}
	j.ResultJSON = updated
	if _, err := r.ledger.DB().Exec(`UPDATE jobs SET result_json = ? WHERE id = ?`, string(updated), j.ID); err != nil {
		return false
	}
	return true
}

// validateExperimentResultVersion enforces the one versioned experiment
// result contract at the Go boundary. A bridge result without the shared
// version is refused rather than folded into a campaign as if typed.
func validateExperimentResultVersion(jobType string, resultData []byte) error {
	switch jobType {
	case "vqe_run", "geometry_optimization", "vqe_repeats", "vqe_pes", "qaoa_run", "excited_state", "reaction", "spin_chain", "thermodynamic_limit", "conjecture_run", "lattice_dynamics", "hardware_experiment", "hardware_pes", "qaoa_hardware", "spin_chain_hardware", "krylov_json", "mitigate_json", "qec_code_eval", "qec_distance", "qec_memory_sim", "qec_campaign_b", "qec_campaign_a", "qec_magic_state_search", "classical_challenger", "chemistry_active_space", "periodic_band_gap", "sqd_offline", "bio_align":
	default:
		return nil
	}
	if _, err := experimentresult.Decode(jobType, resultData); err != nil {
		return err
	}
	return nil
}

// enrichQecHookWarning adds linked_d_proved and hook_error_warning to a
// settled qec_memory_sim / qec_campaign_b result when the circuit-level
// distance is below the session's proved algebraic distance for the same code.
// It runs before result signing and never mutates a malformed payload.
func (r *Runner) enrichQecHookWarning(j *Job, resultData []byte) []byte {
	if r == nil || r.ledger == nil || j == nil || len(resultData) == 0 {
		return resultData
	}
	if j.JobType != "qec_memory_sim" && j.JobType != "qec_campaign_b" {
		return resultData
	}
	var res map[string]any
	if err := json.Unmarshal(resultData, &res); err != nil || res == nil {
		return resultData
	}
	numField := func(m map[string]any, keys ...string) float64 {
		for _, k := range keys {
			if m == nil {
				continue
			}
			if v, ok := m[k].(float64); ok {
				return v
			}
		}
		return 0
	}
	strField := func(m map[string]any, keys ...string) string {
		for _, k := range keys {
			if m == nil {
				continue
			}
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	dCirc := int(numField(res, "d_circ"))
	if dCirc <= 0 {
		return resultData
	}
	if existing := strField(res, "hook_error_warning"); existing != "" {
		return resultData
	}
	if raw := int(numField(res, "linked_d_proved", "d_proved")); raw > dCirc {
		res["linked_d_proved"] = raw
		res["hook_error_warning"] = fmt.Sprintf(
			"hook_error_warning: circuit distance d_circ=%d < algebraic distance d_proved=%d; schedule optimization (Campaign B) recommended",
			dCirc, raw,
		)
		if out, err := json.Marshal(res); err == nil {
			return out
		}
		return resultData
	}
	codeHash := strField(res, "code_canonical_hash", "canonical_hash")
	if codeHash == "" {
		codeHash = strField(res, "code_name", "name")
	}
	family := strField(res, "code_family", "family")
	codeN := int(numField(res, "code_n", "n"))
	kVal := int(numField(res, "k"))
	var params map[string]any
	_ = json.Unmarshal(j.ParamsJSON, &params)
	if family == "" {
		family = strField(params, "family")
	}
	if family == "" {
		family = j.JobType
	}
	if j.SessionID == "" {
		return resultData
	}
	priorRuns, err := r.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: j.SessionID, Limit: 200})
	if err != nil {
		return resultData
	}
	dProved := 0
	for _, pr := range priorRuns {
		if pr.DProved <= 0 {
			continue
		}
		sameHash := codeHash != "" && pr.CodeCanonicalHash == codeHash
		sameShape := codeN > 0 && pr.N == codeN && pr.K == kVal &&
			strings.EqualFold(strings.TrimSpace(pr.CodeFamily), strings.TrimSpace(family))
		if sameHash || sameShape {
			dProved = pr.DProved
			break
		}
	}
	if dProved <= dCirc {
		return resultData
	}
	res["linked_d_proved"] = dProved
	res["hook_error_warning"] = fmt.Sprintf(
		"hook_error_warning: circuit distance d_circ=%d < algebraic distance d_proved=%d; schedule optimization (Campaign B) recommended",
		dCirc, dProved,
	)
	out, err := json.Marshal(res)
	if err != nil {
		return resultData
	}
	return out
}

// recordSettledQecRun automatically mirrors every completed QEC job into the
// authoritative M1 qec_runs store so have_we_tried deduplication, replay, and
// the Console QEC Runs ledger stay synchronized without manual double-entry.
func (r *Runner) recordSettledQecRun(j *Job) {
	if r == nil || r.ledger == nil || j == nil {
		return
	}
	switch j.JobType {
	case "qec_code_eval", "qec_distance", "qec_memory_sim", "qec_campaign_b", "qec_campaign_a", "qec_magic_state_search":
	default:
		return
	}
	var res map[string]any
	if err := json.Unmarshal(j.ResultJSON, &res); err != nil || res == nil {
		return
	}
	var params map[string]any
	_ = json.Unmarshal(j.ParamsJSON, &params)
	strField := func(m map[string]any, keys ...string) string {
		for _, k := range keys {
			if m == nil {
				continue
			}
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	numField := func(m map[string]any, keys ...string) float64 {
		for _, k := range keys {
			if m == nil {
				continue
			}
			if v, ok := m[k].(float64); ok {
				return v
			}
		}
		return 0
	}

	codeHash := strField(res, "code_canonical_hash", "canonical_hash")
	if codeHash == "" {
		codeHash = strField(res, "code_name", "name")
	}
	if codeHash == "" {
		codeHash = j.JobType + "_" + j.ID
	}
	family := strField(res, "code_family", "family")
	if family == "" {
		family = strField(params, "family")
	}
	if family == "" {
		family = j.JobType
	}
	schedID := strField(res, "schedule_id", "best_schedule")
	if schedID == "" {
		schedID = strField(params, "schedule", "schedule_id")
	}
	if schedID == "" {
		schedID = "default"
	}
	noiseModel := strField(res, "noise_model")
	if noiseModel == "" {
		if nm, ok := res["noise"].(map[string]any); ok {
			noiseModel = strField(nm, "name")
		}
	}
	if noiseModel == "" {
		noiseModel = strField(params, "noise_model")
	}
	if noiseModel == "" {
		noiseModel = "code_capacity"
	}
	decoder := strField(res, "decoder")
	if decoder == "" {
		decoder = strField(params, "decoder")
	}
	if decoder == "" {
		decoder = "exact_milp"
	}
	basis := strField(res, "basis")
	if basis == "" {
		basis = strField(params, "basis")
	}
	if basis == "" {
		basis = "z"
	}
	pPhys := numField(res, "p_physical", "physical_error_rate")
	if pPhys == 0 {
		if nm, ok := res["noise"].(map[string]any); ok {
			pPhys = numField(nm, "p_2q", "p_physical")
		}
	}
	if pPhys == 0 {
		pPhys = numField(params, "physical_error_rate", "p")
	}
	rounds := int(numField(res, "rounds"))
	if rounds == 0 {
		rounds = int(numField(params, "rounds"))
	}
	hasNumField := func(m map[string]any, keys ...string) (float64, bool) {
		for _, k := range keys {
			if raw, ok := m[k]; ok && raw != nil {
				switch v := raw.(type) {
				case float64:
					if !math.IsNaN(v) && !math.IsInf(v, 0) {
						return v, true
					}
				case int:
					return float64(v), true
				case int64:
					return float64(v), true
				}
			}
		}
		return 0, false
	}
	shots := int64(numField(res, "shots"))
	errorsCnt := int64(numField(res, "errors", "logical_errors"))
	ler, hasLER := hasNumField(res, "ler", "logical_error_rate")
	ciLow, hasCILow := hasNumField(res, "ci_low")
	ciHigh, hasCIHigh := hasNumField(res, "ci_high")
	ciLevel, hasCILevel := hasNumField(res, "ci_level")
	if !hasCILow || !hasCIHigh {
		ciLow, hasCILow = hasNumField(res, "ci99_low")
		ciHigh, hasCIHigh = hasNumField(res, "ci99_high")
		if !hasCILevel || ciLevel <= 0 || ciLevel >= 1 {
			ciLevel = 0.99
		}
	}
	if !hasCILevel || ciLevel <= 0 || ciLevel >= 1 {
		if pLvl, okP := hasNumField(params, "ci_level"); okP && pLvl > 0 && pLvl < 1 {
			ciLevel = pLvl
		} else {
			ciLevel = 0.95
		}
	}
	var seeds []int
	if rawSeeds, ok := res["seeds"].([]any); ok {
		for _, item := range rawSeeds {
			if f, ok := item.(float64); ok && int(f) != 0 {
				seeds = append(seeds, int(f))
			}
		}
	}
	if len(seeds) == 0 {
		if rawSeeds, ok := params["seeds"].([]any); ok {
			for _, item := range rawSeeds {
				if f, ok := item.(float64); ok && int(f) != 0 {
					seeds = append(seeds, int(f))
				}
			}
		}
	}
	if len(seeds) == 0 {
		seedVal := int(numField(res, "seed"))
		if seedVal == 0 {
			seedVal = int(numField(params, "seed"))
		}
		if seedVal == 0 {
			seedVal = 7
		}
		seeds = []int{seedVal}
	}
	decoderLatencyUs := numField(res, "decoder_latency_us")
	runtimeS := numField(res, "runtime_s")
	if runtimeS == 0 && decoderLatencyUs > 0 && shots > 0 {
		// The memory simulator reports decoder time per shot, not wall time.
		// Record the measured decoder runtime as a lower bound so the ledger
		// can expose a latency budget instead of silently dropping it.
		runtimeS = decoderLatencyUs * float64(shots) / 1e6
	}
	if runtimeS == 0 {
		if ms := numField(res, "execution_time_ms", "elapsed_ms", "solve_time_ms"); ms > 0 {
			runtimeS = ms / 1000.0
		}
	}
	if runtimeS == 0 && j.CompletedAt != nil && !j.CreatedAt.IsZero() {
		if elapsed := j.CompletedAt.Sub(j.CreatedAt).Seconds(); elapsed > 0 {
			runtimeS = elapsed
		}
	}
	codeN := int(numField(res, "code_n", "n"))
	circuitQubits := int(numField(res, "circuit_qubits", "total_qubits"))
	kVal := int(numField(res, "k"))
	dCirc := int(numField(res, "d_circ"))
	dKind := strings.ToLower(strings.TrimSpace(strField(res, "d_kind")))
	verifiedMagic, _ := res["verified"].(bool)
	dProved := 0
	if dKind == "proved" {
		dProved = int(numField(res, "d", "d_exact"))
	} else if de := int(numField(res, "d_exact")); de > 0 {
		dProved = de
	} else if j.JobType == "qec_magic_state_search" && verifiedMagic {
		dProved = int(numField(res, "d", "d_lower_bound"))
	}
	baselineRunID := strField(params, "baseline_run_id")
	if baselineRunID == "" {
		baselineRunID = strField(res, "baseline_run_id")
	}
	// AUD-13: Inherit proved algebraic distance d_proved from a prior
	// same-code run in this session, but never treat a non-LER distance proof
	// (shots=0, NULL LER/CI) as a measurement baseline.
	if j.SessionID != "" {
		priorRuns, qerr := r.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: j.SessionID, Limit: 200})
		if qerr != nil {
			priorRuns = nil
		}
		sameRunCode := func(pr ledger.QecRunRecord) bool {
			sameHash := codeHash != "" && pr.CodeCanonicalHash == codeHash
			sameShape := codeN > 0 && pr.N == codeN && pr.K == kVal &&
				strings.EqualFold(strings.TrimSpace(pr.CodeFamily), strings.TrimSpace(family))
			return sameHash || sameShape
		}
		if (j.JobType == "qec_memory_sim" || j.JobType == "qec_campaign_b") && dProved == 0 {
			for _, pr := range priorRuns {
				if pr.DProved <= 0 || !sameRunCode(pr) {
					continue
				}
				dProved = pr.DProved
				break
			}
		}
		if j.JobType == "qec_memory_sim" && baselineRunID == "" {
			for _, pr := range priorRuns {
				if !sameRunCode(pr) || pr.Shots <= 0 || pr.LogicalErrorRate < 0 ||
					pr.MeasurementStatus != "valid" || pr.ProvenanceTier != "server_measured" {
					continue
				}
				if noiseModel != "" && pr.NoiseModel != "" && !strings.EqualFold(pr.NoiseModel, noiseModel) {
					continue
				}
				if decoder != "" && pr.Decoder != "" && !strings.EqualFold(pr.Decoder, decoder) {
					continue
				}
				if pPhys > 0 && pr.PPhysical > 0 && math.Abs(pr.PPhysical-pPhys) > 1e-12 {
					continue
				}
				if rounds > 0 && pr.Rounds > 0 && pr.Rounds != rounds {
					continue
				}
				baselineRunID = pr.RunID
				break
			}
		}
	}
	hookErrorWarning := strField(res, "hook_error_warning")
	if hookErrorWarning == "" && dCirc > 0 && dProved > 0 && dCirc < dProved {
		hookErrorWarning = fmt.Sprintf(
			"hook_error_warning: circuit distance d_circ=%d < algebraic distance d_proved=%d; schedule optimization (Campaign B) recommended",
			dCirc, dProved,
		)
	}
	parentRunID := strField(params, "parent_run_id")
	if parentRunID == "" {
		parentRunID = strField(res, "parent_run_id")
	}
	measStatus := "valid"
	sciOutcome := "not-assessed"
	if kVal <= 0 {
		measStatus = "invalid"
		sciOutcome = "degenerate_k0"
		dProved = 0
	} else if j.JobType == "qec_memory_sim" {
		if !hasLER || !hasCILow || !hasCIHigh || ler < 0 || ler > 1 || ciLow > ciHigh {
			measStatus = "invalid"
			sciOutcome = "not-assessed"
			ler, ciLow, ciHigh = 0, 0, 0
		} else if baselineRunID != "" {
			if base, bErr := r.ledger.GetQecRun(baselineRunID); bErr == nil && base != nil &&
				base.MeasurementStatus == "valid" && base.ProvenanceTier == "server_measured" &&
				base.Shots > 0 && base.LogicalErrorRate >= 0 {
				if ciHigh < base.CILow {
					sciOutcome = "supports"
				} else if ciLow > base.CIHigh {
					sciOutcome = "contradicts"
				} else {
					sciOutcome = "inconclusive"
				}
			} else {
				// A non-measured/incompatible baseline cannot classify a measured
				// run as supporting or contradicting anything.
				sciOutcome = "not-assessed"
				baselineRunID = ""
			}
		} else {
			sciOutcome = "not-assessed"
		}
	} else if j.JobType == "qec_magic_state_search" {
		if verifiedMagic {
			sciOutcome = "supports"
		} else {
			sciOutcome = "inconclusive"
			dProved = 0
		}
	} else if j.JobType == "qec_code_eval" {
		if dProved > 0 {
			sciOutcome = "supports"
		} else {
			sciOutcome = "inconclusive"
		}
	}
	noiseParamsJSON := "{}"
	if np, ok := res["noise"].(map[string]any); ok {
		if b, err := json.Marshal(np); err == nil {
			noiseParamsJSON = string(b)
		}
	} else if np, ok := params["noise_params"].(map[string]any); ok {
		if b, err := json.Marshal(np); err == nil {
			noiseParamsJSON = string(b)
		}
	}
	decoderParamsJSON := "{}"
	if dp, ok := params["decoder_params"].(map[string]any); ok {
		if b, err := json.Marshal(dp); err == nil {
			decoderParamsJSON = string(b)
		}
	}
	gitSHA := strings.TrimSpace(os.Getenv("KUBONA_GIT_SHA"))
	if gitSHA == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				if s.Key == "vcs.revision" && s.Value != "" {
					gitSHA = s.Value
					break
				}
			}
		}
	}
	hostName, _ := os.Hostname()
	campaignID := strings.TrimSpace(strField(params, "campaign_id"))
	if campaignID == "" {
		campaignID = j.SessionID
	}
	notes := fmt.Sprintf("auto-recorded from job %s (%s); decoder_latency_us=%.3f", j.ID, j.JobType, decoderLatencyUs)
	if hookErrorWarning != "" {
		notes += "; " + hookErrorWarning
	}
	recKind := strings.TrimSpace(strField(res, "kind"))
	if recKind == "" {
		recKind = j.JobType
	}
	recThreshold, _ := res["threshold"].(float64)
	rec := ledger.QecRunRecord{
		RunID:                "qec_" + j.ID,
		SessionID:            j.SessionID,
		CampaignID:           campaignID,
		ParentRunID:          parentRunID,
		CodeCanonicalHash:    codeHash,
		CodeFamily:           family,
		Kind:                 recKind,
		CodeName:             strings.TrimSpace(strField(res, "code_name")),
		Threshold:            recThreshold,
		N:                    codeN,
		K:                    kVal,
		DProved:              dProved,
		DKind:                dKind,
		CircuitQubits:        circuitQubits,
		DCirc:                dCirc,
		ScheduleID:           schedID,
		NoiseModel:           noiseModel,
		NoiseParamsJSON:      noiseParamsJSON,
		Decoder:              decoder,
		DecoderParamsJSON:    decoderParamsJSON,
		PPhysical:            pPhys,
		Rounds:               rounds,
		Basis:                basis,
		GitSHA:               gitSHA,
		EnvLockHash:          strings.TrimSpace(os.Getenv("KUBONA_ENV_LOCK_HASH")),
		Seeds:                seeds,
		Host:                 hostName,
		Cores:                runtime.NumCPU(),
		Shots:                shots,
		Errors:               errorsCnt,
		LogicalErrorRate:     ler,
		CILow:                ciLow,
		CIHigh:               ciHigh,
		CILevel:              ciLevel,
		RuntimeS:             runtimeS,
		ArtifactManifestHash: strField(res, "manifest_hash", "artifact_sha256"),
		ExecutionStatus:      "completed",
		MeasurementStatus:    measStatus,
		ScientificOutcome:    sciOutcome,
		ProvenanceTier:       "server_measured",
		JobID:                j.ID,
		BaselineRunID:        baselineRunID,
		Notes:                notes,
	}
	if _, err := r.ledger.RecordQecRun(rec); err != nil {
		slog.Error("[jobs] failed to record qec_run", "job_id", j.ID, "run_id", rec.RunID, "session_id", j.SessionID, "error", err)
		_, _ = r.ledger.AppendEventWithSpool(j.SessionID, "qec_run_record_failed", map[string]any{
			"job_id": j.ID, "run_id": rec.RunID, "job_type": j.JobType, "error": err.Error(),
		})
	} else if hookErrorWarning != "" && j.SessionID != "" {
		_, _ = r.ledger.AppendEventWithSpool(j.SessionID, "qec_hook_error_detected", map[string]any{
			"job_id": j.ID, "run_id": rec.RunID, "code_family": family,
			"d_proved": dProved, "d_circ": dCirc, "warning": hookErrorWarning,
		})
	}
}

// releaseReservation returns a job's bound spend to its lab. Idempotent:
// it zeroes the row's reservation first, so double-release (cancel racing
// worker settlement) can never mint spend back twice. Completed jobs never
// call this — kept reservations are the spend.
func (r *Runner) releaseReservation(jobID string) {
	var tenant, sessionID string
	var amountMicro int64
	err := r.ledger.DB().QueryRow(
		`SELECT reserved_tenant, reserved_amount_micro_usd, session_id FROM jobs WHERE id = ?`, jobID).Scan(&tenant, &amountMicro, &sessionID)
	if err != nil || tenant == "" || amountMicro <= 0 {
		return
	}
	amount := money.MicroUSD(amountMicro).USD()
	res, err := r.ledger.DB().Exec(
		`UPDATE jobs SET reserved_amount_micro_usd = 0 WHERE id = ? AND reserved_amount_micro_usd > 0`, jobID)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return // already released
	}
	_ = r.tenantStore().ReleaseSpend(tenant, amount)
	_ = r.sessionMgr.ReleaseSpend(sessionID, amount)
}

// appendMoneyEvent seals a money/provenance event; on ledger failure it
// writes the event to the durable provenance spool. Both failing is logged
// loudly, but the money movement itself is already atomic in SQLite, so it
// does not turn a committed admission/settlement into a rollback.
func (r *Runner) appendMoneyEvent(sessionID, eventType string, payload any) {
	if _, err := r.ledger.AppendEventWithSpool(sessionID, eventType, payload); err != nil {
		slog.Error("[jobs] money event lost (ledger and spool failed)", "event", eventType, "session_id", sessionID, "error", err)
	}
}

// emitSettlementSkipped seals WHY a terminal job kept its full estimate
// reservation (P0 backfill: unknown usage never refunds). The reservation
// stands — this event is the audit trail, keyed by the shared taxonomy
// const (never a copied literal). The reason vocabulary is shared across
// all terminal states (completed/failed/cancelled): result_unreadable,
// actual_usd_missing, actual_usd_not_finite_nonnegative,
// actual_usd_above_reserved.
func (r *Runner) emitSettlementSkipped(j *Job, reason string) {
	if j == nil {
		return
	}
	alerts.Notify(context.Background(), "settlement_skipped", "warning", j.ID+": "+reason)
	r.appendMoneyEvent(j.SessionID, ledger.SettlementSkippedUnknownUsageEvent, map[string]any{
		"job_id":              j.ID,
		"reserved_amount_usd": j.ReservedAmount,
		"reserved_tenant":     j.ReservedTenant,
		"reason":              reason,
	})
}

// settleReservation releases the difference between the estimate reservation
// and measured usage. It is a no-op when usage is unknown or >= the reserve;
// a CAS prevents a double release racing a cancel/settle.
func (r *Runner) settleReservation(j *Job, actualUSD float64) {
	if j == nil || actualUSD < 0 || math.IsNaN(actualUSD) || math.IsInf(actualUSD, 0) {
		return
	}
	var tenant, sessionID string
	var reservedMicro int64
	if err := r.ledger.DB().QueryRow(
		`SELECT reserved_tenant, reserved_amount_micro_usd, session_id FROM jobs WHERE id = ?`, j.ID).
		Scan(&tenant, &reservedMicro, &sessionID); err != nil || reservedMicro <= 0 {
		return
	}
	actualMicro, err := money.FromUSD(actualUSD)
	if err != nil || int64(actualMicro) >= reservedMicro {
		return
	}
	res, err := r.ledger.DB().Exec(
		`UPDATE jobs SET reserved_amount_micro_usd = ? WHERE id = ? AND reserved_amount_micro_usd = ?`,
		int64(actualMicro), j.ID, reservedMicro)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return
	}
	j.ReservedAmount = money.MicroUSD(actualMicro).USD()
	refund := money.MicroUSD(reservedMicro - int64(actualMicro)).USD()
	if tenant != "" {
		_ = r.tenantStore().ReleaseSpend(tenant, refund)
	}
	if sessionID != "" {
		_ = r.sessionMgr.ReleaseSpend(sessionID, refund)
	}
}

// failJob records a failed job with a reason string. Settlement funnels
// through settleTerminalFromResult like every other terminal: a bare error
// receipt carries no usage and no hardware id, so pre-vendor failures
// release (the vendor never ran); a result that reports measured usage
// settles reserved→actual even on this path.
func (r *Runner) failJob(j *Job, reason string) {
	r.failJobWithNeed(j, reason, nil)
}

// failJobWithNeed fails a job and persists the typed need beside the error
// text (C2). A nil need means the cause is not classifiable from structured
// evidence — the error still lands, no remedy is invented.
func (r *Runner) failJobWithNeed(j *Job, reason string, need *Need) {
	r.failJobWithPayload(j, reason, need, false)
}

func resultHasVendorRef(resultJSON string) bool {
	if strings.TrimSpace(resultJSON) == "" {
		return false
	}
	var probe struct {
		HardwareJobID  string   `json:"hardware_job_id"`
		HardwareJobIDs []string `json:"hardware_job_ids"`
	}
	if err := json.Unmarshal([]byte(resultJSON), &probe); err != nil {
		return false
	}
	if strings.TrimSpace(probe.HardwareJobID) != "" {
		return true
	}
	for _, id := range probe.HardwareJobIDs {
		if strings.TrimSpace(id) != "" {
			return true
		}
	}
	return false
}

// failPreVendorRefusal records a confirmed pre-vendor bridge refusal with
// explicit zero usage so the CAS-guarded settlement rail releases the tenant
// and session spend reservation cleanly instead of stranding reserved funds.
func (r *Runner) failPreVendorRefusal(j *Job, reason string, need *Need) {
	r.failJobWithPayload(j, reason, need, true)
}

func (r *Runner) failJobWithPayload(j *Job, reason string, need *Need, zeroUsage bool) {
	now := time.Now().UTC()
	j.CompletedAt = &now
	j.Status = pb.JobStatus_JOB_STATUS_FAILED
	payload := map[string]any{"error": reason}
	if zeroUsage {
		payload["usage_seconds"] = 0.0
	}
	if need != nil && need.Valid() {
		if need.Reason == "" {
			need.Reason = reason
		}
		payload["need"] = need
	}
	errRes, _ := json.Marshal(payload)
	j.ResultJSON = errRes
	res, uerr := r.ledger.DB().Exec(
		`UPDATE jobs SET status = ?, result_json = ?, completed_at = ? WHERE id = ? AND status `+liveStatusClause,
		append([]any{j.Status.String(), string(j.ResultJSON), j.CompletedAt, j.ID}, liveStatusArgs...)...,
	)
	r.mu.Lock()
	delete(r.aborted, j.ID)
	r.mu.Unlock()
	if uerr != nil || res == nil {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return
	}
	r.ledger.AppendEvent(j.SessionID, "job_settled", j)
	r.settleTerminalFromResult(j, string(j.ResultJSON))
	if hook := r.getFailureHook(); hook != nil {
		hook(j)
	}
}

// settleCancelledJob settles one job cancelled via the supervisor paths
// (CancelJob/CancelSessionJobs/CancelTenantJobs) from its PRE-CANCEL state:
// prev carries the snapshot read before the terminal UPDATE overwrote
// result_json, so vendor usage or a pinned hardware id is still visible.
// Measured usage settles; zero usage releases; unknown pre-vendor usage
// releases (the vendor never ran); unknown post-vendor usage keeps the
// estimate loudly. CAS-guarded — a worker that settles first wins and this
// is a no-op.
func (r *Runner) settleCancelledJob(prev *Job) {
	if prev == nil {
		return
	}
	r.settleTerminalFromResult(prev, string(prev.ResultJSON))
}

func (r *Runner) isAborted(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.aborted[id]
}

// CancelTenantJobs aborts every unsettled job belonging to any session of a
// lab tenant (revocation propagation for tenant autonomy revocation). It
// shares the abort-registry semantics of CancelSessionJobs.
func (r *Runner) CancelTenantJobs(tenantID, reason string) (int, error) {
	rows, err := r.ledger.DB().Query(
		`SELECT jobs.id FROM jobs JOIN sessions ON jobs.session_id = sessions.id WHERE sessions.tenant_id = ? AND jobs.status `+liveStatusClause,
		append([]any{tenantID}, liveStatusArgs...)...,
	)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()

	now := time.Now().UTC()
	errRes, _ := json.Marshal(map[string]string{"error": reason})
	for _, id := range ids {
		prev, _ := r.GetJob(id)
		r.mu.Lock()
		r.aborted[id] = true
		r.mu.Unlock()
		res, execErr := r.ledger.DB().Exec(
			`UPDATE jobs SET status = ?, result_json = ?, completed_at = ? WHERE id = ? AND status `+liveStatusClause,
			append([]any{pb.JobStatus_JOB_STATUS_FAILED.String(), string(errRes), now, id}, liveStatusArgs...)...,
		)
		if execErr == nil && res != nil {
			if n, _ := res.RowsAffected(); n > 0 {
				r.settleCancelledJob(prev) // terminal-failed here: settle from pre-cancel state
			}
		}
	}
	r.ledger.AppendEvent(tenantID, "tenant_jobs_aborted", map[string]any{
		"tenant_id":     tenantID,
		"aborted_jobs":  ids,
		"aborted_count": len(ids),
		"reason":        reason,
	})
	return len(ids), nil
}

// CancelSessionJobs aborts every unsettled job for a session (Ring-0 reflex
// intercept). It marks the rows cancelled with the given reason, registers the
// IDs so in-flight workers settle cancelled rather than completed, and seals a
// supervisor_abort receipt in the ledger. It returns the aborted count.
func (r *Runner) CancelSessionJobs(sessionID, reason string) (int, error) {
	rows, err := r.ledger.DB().Query(
		`SELECT id FROM jobs WHERE session_id = ? AND status `+liveStatusClause,
		append([]any{sessionID}, liveStatusArgs...)...,
	)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()

	now := time.Now().UTC()
	errRes, _ := json.Marshal(map[string]string{"error": reason})
	for _, id := range ids {
		prev, _ := r.GetJob(id)
		r.mu.Lock()
		r.aborted[id] = true
		r.mu.Unlock()
		res, execErr := r.ledger.DB().Exec(
			`UPDATE jobs SET status = ?, result_json = ?, completed_at = ? WHERE id = ? AND status `+liveStatusClause,
			append([]any{pb.JobStatus_JOB_STATUS_FAILED.String(), string(errRes), now, id}, liveStatusArgs...)...,
		)
		if execErr == nil && res != nil {
			if n, _ := res.RowsAffected(); n > 0 {
				r.settleCancelledJob(prev) // terminal-failed here: settle from pre-cancel state
			}
		}
	}
	r.ledger.AppendEvent(sessionID, "supervisor_abort", map[string]any{
		"session_id":    sessionID,
		"aborted_jobs":  ids,
		"aborted_count": len(ids),
		"reason":        reason,
	})
	return len(ids), nil
}

// CancelJob cancels one unsettled job (S7): QUEUED jobs never execute;
// RUNNING jobs are fenced via the abort registry so a late completion
// cannot overwrite the cancellation. Terminal jobs replay success
// (already-terminal is a stable answer, not an error); unknown ids
// refuse. Spend settles from the pre-cancel state exactly once via the CAS
// guard (measured usage wins; unknown post-vendor usage keeps loudly).
func (r *Runner) CancelJob(id, reason string) (transitioned bool, err error) {
	if reason == "" {
		reason = "cancelled by operator"
	}
	j, err := r.GetJob(id)
	if err != nil {
		return false, fmt.Errorf("job not found: %s", id)
	}
	switch j.Status {
	case pb.JobStatus_JOB_STATUS_COMPLETED, pb.JobStatus_JOB_STATUS_FAILED:
		return false, nil
	}
	r.mu.Lock()
	r.aborted[id] = true
	r.mu.Unlock()
	now := time.Now().UTC()
	errRes, _ := json.Marshal(map[string]string{"error": reason, "cancelled": "true"})
	res, err := r.ledger.DB().Exec(
		`UPDATE jobs SET status = ?, result_json = ?, completed_at = ? WHERE id = ? AND status `+liveStatusClause,
		append([]any{pb.JobStatus_JOB_STATUS_CANCELLED.String(), string(errRes), now, id}, liveStatusArgs...)...,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		// Lost the race with the worker (it settled first): report the
		// terminal state, not a phantom cancellation.
		return false, nil
	}
	r.settleCancelledJob(j)
	// The receipt is load-bearing (audit of who cancelled what): a
	// cancellation that cannot be recorded fails loudly so the client
	// retries into the already-terminal replay — never a silent loss.
	if err := r.ledger.AppendEvent(j.SessionID, "job_cancelled", map[string]any{
		"job_id": id, "reason": reason,
	}); err != nil {
		return true, fmt.Errorf("job cancelled but receipt failed: %w (retry: already-terminal replay)", err)
	}
	return true, nil
}

// JobByRequest returns the job admitted under a caller idempotency key.
// A missing key is (nil, nil), not an error.
func (r *Runner) JobByRequest(sessionID, requestID string) (*Job, error) {
	if sessionID == "" || requestID == "" {
		return nil, nil
	}
	var id string
	err := r.ledger.DB().QueryRow(
		`SELECT id FROM jobs WHERE session_id = ? AND request_id = ?`, sessionID, requestID).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.GetJob(id)
}

const jobIdentityColumns = `id, session_id, status, job_type, params_json, result_json, created_at, completed_at, reserved_tenant, reserved_amount_micro_usd, compiler_used, fallback_estimate, mandate_ref, owner_epoch, attempt_id, dispatched_at, vendor_ref, request_id`

func scanJob(sc interface{ Scan(...any) error }) (*Job, error) {
	var j Job
	var statusStr, paramsStr string
	var resultStr sql.NullString
	var compAt, dispatchedAt sql.NullTime
	var resTenant sql.NullString
	var resAmount sql.NullInt64
	var compilerUsed sql.NullString
	var fallbackInt sql.NullInt64
	var mandateRef sql.NullString
	if err := sc.Scan(&j.ID, &j.SessionID, &statusStr, &j.JobType, &paramsStr, &resultStr, &j.CreatedAt, &compAt, &resTenant, &resAmount, &compilerUsed, &fallbackInt, &mandateRef, &j.OwnerEpoch, &j.AttemptID, &dispatchedAt, &j.VendorRef, &j.RequestID); err != nil {
		return nil, err
	}
	j.Status = pb.JobStatus(pb.JobStatus_value[statusStr])
	j.ParamsJSON = json.RawMessage(paramsStr)
	if resultStr.Valid {
		j.ResultJSON = json.RawMessage(resultStr.String)
	}
	if compAt.Valid {
		t := compAt.Time
		j.CompletedAt = &t
	}
	if dispatchedAt.Valid {
		t := dispatchedAt.Time
		j.DispatchedAt = &t
	}
	if resTenant.Valid {
		j.ReservedTenant = resTenant.String
	}
	if resAmount.Valid {
		j.ReservedAmount = money.MicroUSD(resAmount.Int64).USD()
	}
	if compilerUsed.Valid {
		j.CompilerUsed = compilerUsed.String
	}
	j.FallbackEstimate = fallbackInt.Valid && fallbackInt.Int64 != 0
	if mandateRef.Valid {
		j.MandateRef = mandateRef.String
	}
	return &j, nil
}

func (r *Runner) GetJob(id string) (*Job, error) {
	row := r.ledger.DB().QueryRow(`SELECT `+jobIdentityColumns+` FROM jobs WHERE id = ?`, id)
	return scanJob(row)
}

// ActiveJobCount returns the local Go book's queued/running count. It is a
// dispatch-queue measurement, not a vendor queue depth: hardware vendors do
// not expose a provider-neutral queue number through this rail.
func (r *Runner) ActiveJobCount() int {
	var n int
	err := r.ledger.DB().QueryRow(
		`SELECT COUNT(*) FROM jobs WHERE status IN ('JOB_STATUS_QUEUED','JOB_STATUS_RUNNING')`).Scan(&n)
	if err != nil {
		return 0
	}
	return n
}

// BridgeConfigured reports whether this runner has a bridge client at all.
// Callers that would otherwise queue a job and wait for a result use it to fail
// closed immediately instead of holding a request for the full wait window.
func (r *Runner) BridgeConfigured() bool {
	return r != nil && r.bridgeClient != nil
}

// CountJobs returns the number of job rows for one session. The list route is
// capped (50 default, 200 max); this count lets the console say "showing N of M"
// instead of presenting a truncated page as the whole history.
func (r *Runner) CountJobs(sessionID string) (int, error) {
	if strings.TrimSpace(sessionID) == "" {
		return 0, fmt.Errorf("session_id is required: refusing unscoped job count (would cross tenants)")
	}
	var n int
	if err := r.ledger.DB().QueryRow(`SELECT COUNT(*) FROM jobs WHERE session_id = ?`, sessionID).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

func (r *Runner) ListJobs(sessionID string, limit int) ([]*Job, error) {
	// W2.2: tenant scoping — an empty session would enumerate every lab's
	// jobs (cross-tenant read). Refuse instead of listing all tenants;
	// callers must name the session they may read.
	if sessionID == "" {
		return nil, fmt.Errorf("session_id is required: refusing unscoped job list (would cross tenants)")
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	var rows *sql.Rows
	var err error
	if sessionID != "" {
		rows, err = r.ledger.DB().Query(
			`SELECT `+jobIdentityColumns+` FROM jobs WHERE session_id = ? ORDER BY created_at DESC LIMIT ?`,
			sessionID, limit,
		)
	} else {
		rows, err = r.ledger.DB().Query(
			`SELECT `+jobIdentityColumns+` FROM jobs ORDER BY created_at DESC LIMIT ?`,
			limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobsList []*Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobsList = append(jobsList, j)
	}
	return jobsList, nil
}

// ListAllSessionJobs pages through every job in a session in 200-row chunks
// (R7 fix: eliminates the 200-job truncation cap in manuscript enrichment,
// supplement staging, and verification-v1).
func (r *Runner) ListAllSessionJobs(sessionID string) ([]*Job, error) {
	if sessionID == "" {
		return nil, fmt.Errorf("session_id is required: refusing unscoped job list (would cross tenants)")
	}
	const pageSize = 200
	const maxTotal = 10000
	var all []*Job
	for offset := 0; offset < maxTotal; offset += pageSize {
		rows, err := r.ledger.DB().Query(
			`SELECT `+jobIdentityColumns+` FROM jobs WHERE session_id = ? ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`,
			sessionID, pageSize, offset,
		)
		if err != nil {
			return nil, err
		}
		count := 0
		for rows.Next() {
			j, err := scanJob(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			all = append(all, j)
			count++
		}
		rows.Close()
		if count < pageSize {
			break
		}
		if offset+pageSize >= maxTotal {
			// Fail closed rather than silently truncating the enrichment set:
			// a partial job list would produce a manuscript missing circuits.
			return nil, fmt.Errorf("session job list exceeds %d rows: refusing a truncated manuscript projection", maxTotal)
		}
	}
	return all, nil
}

// pollDeferredHardwareJob asynchronously tracks a non-blocking IBM Runtime job
// without occupying a Runner worker goroutine (IBM-01). Stops cleanly on daemon
// shutdown or once the vendor reaches a terminal state and settles the ledger.
func (r *Runner) pollDeferredHardwareJob(localJobID, sessionID, hardwareJobID string) {
	if r.bridgeClient == nil || hardwareJobID == "" {
		return
	}
	delay := 15 * time.Second
	const maxDelay = 60 * time.Second
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-time.After(delay):
		}
		if r.isAborted(localJobID) {
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		resp, err := r.bridgeClient.QuantumJobStatus(ctx, &pb.QuantumJobStatusRequest{
			JobId:           hardwareJobID,
			CallerSessionId: sessionID,
		})
		cancel()
		if err != nil || resp == nil || !resp.Ok {
			if delay < maxDelay {
				delay = delay * 2
				if delay > maxDelay {
					delay = maxDelay
				}
			}
			continue
		}
		st := strings.ToLower(strings.TrimSpace(resp.Status))
		if st == "completed" || st == "failed" || st == "cancelled" {
			r.SyncQuantumBridgeJobStatus(localJobID, st, resp.ResultJson)
			return
		}
		if delay < maxDelay {
			delay += 10 * time.Second
			if delay > maxDelay {
				delay = maxDelay
			}
		}
	}
}
