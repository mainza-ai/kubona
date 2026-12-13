package autoresearch

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mainza-ai/kubona/core/pkg/autonomy"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/memory"
	"github.com/mainza-ai/kubona/core/pkg/sandbox"
)

// IterationDecision represents the Karpathy keep/discard outcome
type IterationDecision string

const (
	DecisionKeep    IterationDecision = "keep"
	DecisionDiscard IterationDecision = "discard"
	DecisionCrash   IterationDecision = "crash"
)

// IterationRecord tracks an individual experiment step
type IterationRecord struct {
	Iteration         int                 `json:"iteration"`
	Timestamp         time.Time           `json:"timestamp"`
	Decision          IterationDecision   `json:"decision"`
	Metric            float64             `json:"metric"`
	MetricDelta       float64             `json:"metric_delta"` // Negative means improvement for loss
	CircuitDepth      int                 `json:"circuit_depth"`
	NumQubits         int                 `json:"num_qubits"`
	TwoQubitGateCount int                 `json:"two_qubit_gate_count"`
	EntanglementScore float64             `json:"entanglement_score"`
	PhysicalValue     float64             `json:"physical_value"`
	MutatedArtifact   string              `json:"mutated_artifact"`
	UnifiedDiff       string              `json:"unified_diff"`
	Rationale         string              `json:"rationale"`
	DurationMs        int64               `json:"duration_ms"`
	Sandboxed         bool                `json:"sandboxed"`
	IsolationTag      string              `json:"isolation_tag"`
	Error             string              `json:"error,omitempty"`
	LLMMeta           *llm.InvocationMeta `json:"llm_meta,omitempty"`
}

// SteerInstruction is one queued operator instruction consumed by the next
// model turn. The engine never applies it as a tool call; it is prompt context.
type SteerInstruction struct {
	ID   string
	Text string
}

// ParetoPoint tracks the multi-objective trade-off
type ParetoPoint struct {
	Iteration         int     `json:"iteration"`
	Metric            float64 `json:"metric"`
	CircuitDepth      int     `json:"circuit_depth"`
	TwoQubitGateCount int     `json:"two_qubit_gate_count"`
}

// LoopStatus defines the operational lifecycle
type LoopStatus string

const (
	StatusIdle      LoopStatus = "idle"
	StatusRunning   LoopStatus = "running"
	StatusPaused    LoopStatus = "paused"
	StatusStagnant  LoopStatus = "stagnant" // Triggers Section 13 Meta-Search
	StatusCompleted LoopStatus = "completed"
	StatusAborted   LoopStatus = "aborted"
	// StatusSleeping: harness released after idle timeout (S3); history
	// kept, wake resumes the same session. Persisted in the loops table
	// (engines are in-memory; the row is restart-surviving truth).
	StatusSleeping LoopStatus = "sleeping"
)

// LoopNeed is the typed missing precondition for a paused/failed run. It
// mirrors the job need vocabulary without importing the jobs package.
type LoopNeed struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
	Past   bool   `json:"past,omitempty"`
}

// LoopState is the telemetry state object exported to the API and UI
type LoopState struct {
	ID                  string             `json:"id"`
	SessionID           string             `json:"session_id"`
	HarnessID           string             `json:"harness_id"`
	Status              LoopStatus         `json:"status"`
	CurrentIteration    int                `json:"current_iteration"`
	MaxIterations       int                `json:"max_iterations"`
	StartedAt           time.Time          `json:"started_at"`
	UpdatedAt           time.Time          `json:"updated_at"`
	ChampionArtifact    string             `json:"champion_artifact"`
	ChampionMetric      float64            `json:"champion_metric"`
	ChampionDepth       int                `json:"champion_depth"`
	Champion2QGates     int                `json:"champion_2q_gates"`
	ConsecutiveDiscards int                `json:"consecutive_discards"`
	Iterations          []*IterationRecord `json:"iterations"`
	ParetoFrontier      []*ParetoPoint     `json:"pareto_frontier"`
	StagnationReason    string             `json:"stagnation_reason,omitempty"`
	// Need names a missing precondition when the run paused on a structured
	// condition (today: budget breach). nil means no known remedy.
	Need *LoopNeed `json:"need,omitempty"`
	// S3: exported for the idle sweeper + console (additive field).
	LastActivity time.Time `json:"last_activity"`
	Drained      bool      `json:"drained"`
	// I3: spend books telemetry (mirrored from the engine + row).
	ReservedAmount float64 `json:"reserved_amount"`
	ConsumedAmount float64 `json:"consumed_amount"`
}

// refuseSelfReportedInProduction fails closed on a forgeable in-process
// benchmark unless the operator explicitly opts in for research-only runs.
func refuseSelfReportedInProduction(h Harness) error {
	sr, ok := h.(SelfReportedHarness)
	if !ok || !sr.SelfReported() {
		return nil
	}
	if os.Getenv("KUBONA_ENV") != "production" {
		return nil
	}
	if os.Getenv("KUBONA_AUTORESEARCH_ALLOW_SELF_REPORTED") == "1" {
		return nil
	}
	return fmt.Errorf("refusing self-reported benchmark %q in production: artifact output is forgeable; set KUBONA_AUTORESEARCH_ALLOW_SELF_REPORTED=1 for research-only runs or use a measured harness", h.ID())
}

// LoopEngine orchestrates the unattended Karpathy experiment cycle
type LoopEngine struct {
	mu           sync.RWMutex
	state        *LoopState
	harness      Harness
	runner       *sandbox.SandboxRunner
	llmClient    *llm.Client
	branchMgr    *BranchManager
	programMd    string
	onEvent      func(event string, payload any)
	onStagnation func(loopID string, discards int, champion string)
	memoryStore  *memory.HindsightStore
	// S3: lastActivity advances on every baseline/step/pause/resume/wake;
	// the idle sweeper sleeps engines past the threshold. checkBudget, when
	// set, runs at the top of every Step (mid-run spend bound — entry
	// checks alone never bound a hot loop); breach pauses the loop.
	// drained refuses new Steps while a stop is arranged.
	lastActivity time.Time
	checkBudget  func() error
	drained      bool
	// I3: per-iteration spend recording. spendRecorder fires after every
	// loop LLM call with the measured usage (role + tokens); nil skips
	// recording (unit engines without books). spendReservedTotal is the
	// admission-time bound; spendConsumed accumulates measured drawdown.
	// Overrun (consumed > reserved) pauses at the next check — the loop
	// never spends it cannot account.
	spendRecorder      func(role string, promptTokens, completionTokens int) (float64, error)
	spendReservedTotal float64
	spendConsumed      float64
	// steerSource returns pending operator instructions for this loop; the
	// engine consumes them into the next proposal prompt. onSteersApplied is
	// called only after a model call actually carried them, so a fallback
	// mutation never claims the instruction was read.
	steerSource     func(loopID string) []SteerInstruction
	onSteersApplied func(loopID string, ids []string)
	// admissionRequestID is the caller's idempotency key, copied onto the
	// loop row at birth. It is not part of the client-visible loop state.
	admissionRequestID string
	// oversightLastCheckpoint is the last self-documentation checkpoint turn
	// acknowledged by the quiet-oversight guard (C-14).
	oversightLastCheckpoint int
	// tenantID scopes Hindsight reflection/recall for this loop's session.
	tenantID string
}

// SetTenantID binds the loop's owning tenant for scoped memory retention.
func (e *LoopEngine) SetTenantID(tenantID string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.tenantID = tenantID
	e.mu.Unlock()
}

// SetAdmissionRequestID records the caller key that must ride the loop row.
func (e *LoopEngine) SetAdmissionRequestID(id string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.admissionRequestID = id
	e.mu.Unlock()
}

// AdmissionRequestID returns the key set at admission. Empty when the
// caller did not send one.
func (e *LoopEngine) AdmissionRequestID() string {
	if e == nil {
		return ""
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.admissionRequestID
}

// SetBudgetCheck wires the mid-run spend bound (S3). Nil clears it.
func (e *LoopEngine) SetBudgetCheck(fn func() error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.checkBudget = fn
}

// SetSpendRecorder wires I3 per-iteration drawdown: invoked with measured
// usage after every loop LLM call. The recorder persists the drawdown
// (server-side, against the loop's reservation); a recorder error pauses
// the loop (books must balance — spend that cannot be recorded cannot
// continue). Nil clears it.
func (e *LoopEngine) SetSpendRecorder(fn func(role string, promptTokens, completionTokens int) (float64, error)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.spendRecorder = fn
}

// recordSpend persists one measured LLM call against the reservation and
// enforces the bound: overrun (consumed past reserved) pauses the loop
// with the overrun named. spendConsumed mirrors the row for State()
// telemetry; the row is authoritative.
func (e *LoopEngine) recordSpend(role string, promptTokens, completionTokens int) {
	e.mu.RLock()
	rec := e.spendRecorder
	reserved := e.spendReservedTotal
	e.mu.RUnlock()
	if rec == nil {
		return
	}
	cost, err := rec(role, promptTokens, completionTokens)
	if err != nil {
		slog.Error("[autoresearch] loop spend record failed, pausing", "loop_id", e.state.ID, "error", err)
		e.pauseWithNeed("retry", "loop spend ledger is unreachable: "+err.Error())
		return
	}
	e.mu.Lock()
	e.spendConsumed += cost
	consumed := e.spendConsumed
	e.mu.Unlock()
	if reserved > 0 && consumed > reserved {
		slog.Error("[autoresearch] loop spend overrun, pausing", "loop_id", e.state.ID, "consumed_usd", consumed, "reserved_usd", reserved)
		e.pauseWithNeed("budget_exceeded", "loop spend exceeded its reservation")
	}
}

// SetSpendReservation records the admission-time bound on the engine
// (mirrored to the loop row by the server). Zero means unreserved
// (local/scripted models — nothing to bound).
func (e *LoopEngine) SetSpendReservation(total float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.spendReservedTotal = total
}

// ClearSpendReservation zeroes the reservation mirror after the server
// releases the row claim (I3): without this, the next persist would
// resurrect the reservation from State and double-release. Consumed spend
// is measured money already spent and stays on the record (AUTO-02).
func (e *LoopEngine) ClearSpendReservation() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.spendReservedTotal = 0
	e.state.ReservedAmount = 0
}

// LastActivity returns the last observed work instant (S3 sweeper input).
func (e *LoopEngine) LastActivity() time.Time {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.lastActivity
}

func (e *LoopEngine) touchLocked() {
	e.lastActivity = time.Now().UTC()
	e.state.UpdatedAt = e.lastActivity
	e.state.LastActivity = e.lastActivity
	e.state.Drained = e.drained
}

// SetSteerSource wires the pending-instruction reader. Nil clears it.
func (e *LoopEngine) SetSteerSource(fn func(loopID string) []SteerInstruction) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.steerSource = fn
}

// SetSteersApplied records the ids that were actually included in a model
// prompt. It is never called for the deterministic fallback path.
func (e *LoopEngine) SetSteersApplied(fn func(loopID string, ids []string)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onSteersApplied = fn
}

func (e *LoopEngine) SetMemoryStore(store *memory.HindsightStore) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.memoryStore = store
}

// NewLoopEngine creates a new autonomous research loop engine
func NewLoopEngine(
	id string,
	sessionID string,
	harness Harness,
	runner *sandbox.SandboxRunner,
	llmClient *llm.Client,
	initialArtifact string,
	maxIterations int,
) *LoopEngine {
	if id == "" {
		id = "loop-" + uuid.New().String()[:8]
	}
	if maxIterations <= 0 {
		maxIterations = 50
	}

	state := &LoopState{
		ID:                  id,
		SessionID:           sessionID,
		HarnessID:           harness.ID(),
		Status:              StatusIdle,
		CurrentIteration:    0,
		MaxIterations:       maxIterations,
		StartedAt:           time.Now().UTC(),
		UpdatedAt:           time.Now().UTC(),
		ChampionArtifact:    initialArtifact,
		ChampionMetric:      999.0, // Initial worst metric
		ConsecutiveDiscards: 0,
		Iterations:          make([]*IterationRecord, 0),
		ParetoFrontier:      make([]*ParetoPoint, 0),
	}

	return &LoopEngine{
		state:     state,
		harness:   harness,
		runner:    ensureRunner(runner),
		llmClient: llmClient,
		programMd: fmt.Sprintf("Autonomous Research Program for %s. Goal: Minimize metric on %s.", harness.ID(), harness.FixedSetup()),
		// S3: creation is activity; sweeper never sleeps a newborn.
		lastActivity: time.Now().UTC(),
	}
}

// RehydrateLoopEngine reconstructs an in-memory LoopEngine from a persisted
// loops row on daemon restart so sleeping/completed/aborted loops remain
// visible and wakeable via /api/autoresearch/loops/{id}/wake.
func RehydrateLoopEngine(
	id, sessionID string,
	harness Harness,
	runner *sandbox.SandboxRunner,
	llmClient *llm.Client,
	status LoopStatus,
	currentIteration, maxIterations int,
	lastActivity time.Time,
	drained bool,
	reservedAmount, consumedAmount float64,
	admissionRequestID string,
) *LoopEngine {
	e := NewLoopEngine(id, sessionID, harness, runner, llmClient, "", maxIterations)
	e.state.Status = status
	e.state.CurrentIteration = currentIteration
	if !lastActivity.IsZero() {
		e.state.LastActivity = lastActivity
		e.lastActivity = lastActivity
	}
	e.state.Drained = drained
	e.drained = drained
	e.state.ReservedAmount = reservedAmount
	e.spendReservedTotal = reservedAmount
	e.state.ConsumedAmount = consumedAmount
	e.spendConsumed = consumedAmount
	e.admissionRequestID = admissionRequestID
	return e
}

// SetEventCallback registers an event emitter for SSE streaming
func (e *LoopEngine) SetEventCallback(cb func(event string, payload any)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onEvent = cb
}

// SetStagnationCallback registers a hook when the loop plateaus
func (e *LoopEngine) SetStagnationCallback(cb func(loopID string, discards int, champion string)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onStagnation = cb
}

// State returns a snapshot of the current loop execution state
func (e *LoopEngine) State() *LoopState {
	e.mu.RLock()
	defer e.mu.RUnlock()
	cp := *e.state
	// I3: spend telemetry mirrors the engine counters (the row carries
	// reserved_tenant separately — engines never learn tenants).
	cp.ReservedAmount = e.spendReservedTotal
	cp.ConsumedAmount = e.spendConsumed
	return &cp
}

// SetProgramInstructions updates the active program.md prompt
func (e *LoopEngine) SetProgramInstructions(instructions string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.programMd = instructions
}

// SetBranchManager registers a counterfactual git branch manager
func (e *LoopEngine) SetBranchManager(bm *BranchManager) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.branchMgr = bm
}

// InitializeBaseline evaluates the starting baseline before mutations begin
func (e *LoopEngine) InitializeBaseline(ctx context.Context) (*IterationRecord, error) {
	if err := refuseSelfReportedInProduction(e.harness); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	e.state.Status = StatusRunning
	e.state.StartedAt = time.Now().UTC()
	e.touchLocked()

	startTime := time.Now()
	res, err := e.harness.Evaluate(e.runner, e.state.ChampionArtifact)
	duration := time.Since(startTime)

	if err != nil || res == nil || !res.Valid {
		// Provide default valid ansatz if empty
		if e.state.ChampionArtifact == "" && e.harness.ID() == "ansatz-search" {
			e.state.ChampionArtifact = `from qiskit import QuantumCircuit
from qiskit.circuit import Parameter

def build_circuit():
    qc = QuantumCircuit(2)
    t0 = Parameter('t0')
    t1 = Parameter('t1')
    qc.ry(t0, 0)
    qc.rz(t1, 1)
    qc.cx(0, 1)
    return qc
`
			res, err = e.harness.Evaluate(e.runner, e.state.ChampionArtifact)
		}
	}

	if err != nil || res == nil || !res.Valid {
		reason := "invalid baseline result"
		if err != nil {
			reason = err.Error()
		} else if res != nil && res.ValidityReason != "" {
			reason = res.ValidityReason
		}
		return nil, fmt.Errorf("baseline evaluation failed: %s", reason)
	}

	metric := res.Metric
	e.state.ChampionMetric = metric
	e.state.ChampionDepth = res.CircuitDepth
	e.state.Champion2QGates = res.TwoQubitGateCount

	numQ := res.NumQubits
	if numQ <= 0 {
		numQ = 2
	}
	isoTag := res.IsolationTag
	if isoTag == "" {
		if res.Sandboxed {
			isoTag = "docker:" + sandbox.DefaultRunnerImage
		} else {
			isoTag = "host-fallback"
		}
	}

	record := &IterationRecord{
		Iteration:         0,
		Timestamp:         time.Now().UTC(),
		Decision:          DecisionKeep,
		Metric:            metric,
		MetricDelta:       0.0,
		CircuitDepth:      e.state.ChampionDepth,
		NumQubits:         numQ,
		TwoQubitGateCount: e.state.Champion2QGates,
		EntanglementScore: res.EntanglementScore,
		PhysicalValue:     res.PhysicalValue,
		MutatedArtifact:   e.state.ChampionArtifact,
		UnifiedDiff:       "--- baseline\n+++ baseline\n@@ initial champion @@",
		Rationale:         "Initial hardware baseline established",
		DurationMs:        duration.Milliseconds(),
		Sandboxed:         res.Sandboxed,
		IsolationTag:      isoTag,
	}

	e.state.Iterations = append(e.state.Iterations, record)
	e.state.ParetoFrontier = append(e.state.ParetoFrontier, &ParetoPoint{
		Iteration:         0,
		Metric:            metric,
		CircuitDepth:      e.state.ChampionDepth,
		TwoQubitGateCount: e.state.Champion2QGates,
	})

	if e.onEvent != nil {
		e.onEvent("autoresearch_baseline", record)
	}

	return record, nil
}

// Step performs a single unattended optimization experiment:
// Propose -> Stage -> Run in Sandbox -> Pareto Evaluate -> Keep/Discard -> Log
func (e *LoopEngine) Step(ctx context.Context) (*IterationRecord, error) {
	if err := refuseSelfReportedInProduction(e.harness); err != nil {
		return nil, err
	}
	e.mu.Lock()
	if e.state.Status != StatusRunning {
		e.mu.Unlock()
		return nil, fmt.Errorf("loop is not running (status: %s)", e.state.Status)
	}
	if e.drained {
		e.mu.Unlock()
		return nil, fmt.Errorf("loop is draining: no new steps while a stop is arranged")
	}
	budgetCheck := e.checkBudget
	e.mu.Unlock()

	// C-14: quiet-oversight persistence guard. A long unattended act loop must
	// pause for a self-documentation checkpoint instead of drifting.
	e.mu.RLock()
	oversightIter := e.state.CurrentIteration + 1
	oversightLast := e.oversightLastCheckpoint
	e.mu.RUnlock()
	if ov := autonomy.EvaluateQuietOversightGuard(autonomy.OversightCheckInput{
		Mode:               autonomy.ModeAct,
		TurnIndex:          oversightIter,
		CheckpointInterval: 5,
		LastCheckpointTurn: oversightLast,
		MaxActBudgetUSD:    e.spendReservedTotal,
		SpentUSD:           e.spendConsumed,
	}); !ov.Allowed {
		e.mu.Lock()
		if ov.Action == "require_checkpoint" {
			e.oversightLastCheckpoint = oversightIter
			e.state.Status = StatusPaused
			e.state.Need = &LoopNeed{Kind: "oversight_checkpoint", Reason: ov.Reason}
		} else {
			e.state.Need = &LoopNeed{Kind: "oversight_" + ov.Action, Reason: ov.Reason}
		}
		e.touchLocked()
		e.mu.Unlock()
		return nil, fmt.Errorf("quiet oversight %s: %s", ov.Action, ov.Reason)
	}

	// S3: mid-run spend bound. A timeout alone never bounds a hot loop
	// (worst case ~25 iters x 3 min); breach pauses (resumable), never
	// aborts (transient caps recover).
	if budgetCheck != nil {
		if berr := budgetCheck(); berr != nil {
			e.mu.Lock()
			if e.state.Status == StatusRunning {
				e.state.Status = StatusPaused
			}
			e.state.Need = &LoopNeed{Kind: "budget_exceeded", Reason: berr.Error()}
			e.touchLocked()
			e.mu.Unlock()
			return nil, fmt.Errorf("loop paused: spend bound breached mid-run: %w", berr)
		}
	}

	e.mu.Lock()
	iterNum := e.state.CurrentIteration + 1
	e.state.CurrentIteration = iterNum
	e.touchLocked()
	currentChampion := e.state.ChampionArtifact
	championMetric := e.state.ChampionMetric
	loopID := e.state.ID
	steerSource := e.steerSource
	onSteersApplied := e.onSteersApplied
	bm := e.branchMgr
	e.mu.Unlock()

	var steers []SteerInstruction
	if steerSource != nil {
		steers = steerSource(loopID)
	}
	// 1. Propose mutation via LLM or algorithmic mutation operator
	mutatedCode, rationale, proposeMeta, promptConsumed := e.proposeMutation(ctx, iterNum, currentChampion, steers)
	if promptConsumed && len(steers) > 0 && onSteersApplied != nil {
		ids := make([]string, 0, len(steers))
		for _, steer := range steers {
			ids = append(ids, steer.ID)
		}
		onSteersApplied(loopID, ids)
	}

	// 1b. Stage on ephemeral git experiment branch if BranchManager is configured
	var branchName string
	if bm != nil {
		if bName, bErr := bm.CreateExperimentBranch(e.harness.ID(), iterNum); bErr == nil {
			branchName = bName
			_ = bm.WriteArtifact(mutatedCode)
		}
	}

	// 2. Compute unified diff
	diff := generateUnifiedDiff(currentChampion, mutatedCode)

	// 3. Stage and execute in hardened Docker container
	startTime := time.Now()
	harnessRes, evalErr := e.harness.Evaluate(e.runner, mutatedCode)
	duration := time.Since(startTime)

	e.mu.Lock()
	defer e.mu.Unlock()

	var decision IterationDecision
	metric := 999.0
	var metricDelta float64

	if evalErr != nil || (harnessRes != nil && !harnessRes.Valid) {
		decision = DecisionCrash
		e.state.ConsecutiveDiscards++
		if bm != nil && branchName != "" {
			_ = bm.DiscardBranch(branchName)
		}
		errStr := "syntax/runtime error in sandbox"
		if evalErr != nil {
			errStr = evalErr.Error()
		} else if harnessRes != nil {
			errStr = harnessRes.ValidityReason
		}

		record := &IterationRecord{
			Iteration:       iterNum,
			Timestamp:       time.Now().UTC(),
			Decision:        decision,
			Metric:          championMetric,
			MetricDelta:     0.0,
			MutatedArtifact: mutatedCode,
			UnifiedDiff:     diff,
			Rationale:       rationale,
			DurationMs:      duration.Milliseconds(),
			Sandboxed:       harnessRes != nil && harnessRes.Sandboxed,
			// The harness reports the tag it actually ran under (which names
			// the image); the const-derived tag is only the fallback. Never
			// a copied image literal — those rot apart (see sandbox package).
			IsolationTag: func() string {
				if harnessRes != nil && harnessRes.IsolationTag != "" {
					return harnessRes.IsolationTag
				}
				return "docker:" + sandbox.DefaultRunnerImage
			}(),
			Error:   errStr,
			LLMMeta: proposeMeta,
		}
		e.state.Iterations = append(e.state.Iterations, record)
		e.checkStagnationLocked()
		return record, nil
	}

	metric = harnessRes.Metric
	metricDelta = metric - championMetric // negative is improvement

	// 4. Pareto evaluation: Keep if strictly better, Discard if worse or equal
	if metric < championMetric {
		decision = DecisionKeep
		if bm != nil && branchName != "" {
			commitMsg := fmt.Sprintf("autoresearch: iter %d champion (metric %.4f)", iterNum, metric)
			tagName := fmt.Sprintf("champion-iter-%d", iterNum)
			_ = bm.CommitAndPromote(branchName, commitMsg, tagName)
		}
		e.state.ChampionArtifact = mutatedCode
		e.state.ChampionMetric = metric
		e.state.ChampionDepth = harnessRes.CircuitDepth
		e.state.Champion2QGates = harnessRes.TwoQubitGateCount
		e.state.ConsecutiveDiscards = 0 // Reset on improvement!

		e.state.ParetoFrontier = append(e.state.ParetoFrontier, &ParetoPoint{
			Iteration:         iterNum,
			Metric:            metric,
			CircuitDepth:      harnessRes.CircuitDepth,
			TwoQubitGateCount: harnessRes.TwoQubitGateCount,
		})
	} else {
		decision = DecisionDiscard
		e.state.ConsecutiveDiscards++
		if bm != nil && branchName != "" {
			_ = bm.DiscardBranch(branchName)
		}
	}

	record := &IterationRecord{
		Iteration:         iterNum,
		Timestamp:         time.Now().UTC(),
		Decision:          decision,
		Metric:            metric,
		MetricDelta:       metricDelta,
		CircuitDepth:      harnessRes.CircuitDepth,
		NumQubits:         harnessRes.NumQubits,
		TwoQubitGateCount: harnessRes.TwoQubitGateCount,
		EntanglementScore: harnessRes.EntanglementScore,
		PhysicalValue:     harnessRes.PhysicalValue,
		MutatedArtifact:   mutatedCode,
		UnifiedDiff:       diff,
		Rationale:         rationale,
		DurationMs:        duration.Milliseconds(),
		Sandboxed:         harnessRes.Sandboxed,
		IsolationTag:      harnessRes.IsolationTag,
		LLMMeta:           proposeMeta,
	}

	e.state.Iterations = append(e.state.Iterations, record)
	e.state.UpdatedAt = time.Now().UTC()

	if e.onEvent != nil {
		e.onEvent("autoresearch_step", record)
	}

	// 5. Check if max iterations reached
	if iterNum >= e.state.MaxIterations {
		e.state.Status = StatusCompleted
	}

	// 6. Check stagnation trigger (Section 13 Meta-Search)
	e.checkStagnationLocked()

	return record, nil
}

// checkStagnationLocked triggers Section 13 and autonomous reflection if 5 consecutive discards occurred
func (e *LoopEngine) checkStagnationLocked() {
	if e.state.ConsecutiveDiscards >= 5 && e.state.Status == StatusRunning {
		e.state.Status = StatusStagnant
		e.state.StagnationReason = fmt.Sprintf("Stagnation threshold reached: %d consecutive discarded mutations without Pareto improvement", e.state.ConsecutiveDiscards)
		if e.memoryStore != nil {
			store := e.memoryStore
			go func() {
				_, _ = e.TriggerAutonomousReflection(context.Background(), store)
			}()
		}
		if e.onStagnation != nil {
			go e.onStagnation(e.state.ID, e.state.ConsecutiveDiscards, e.state.ChampionArtifact)
		}
	}
}

// TriggerAutonomousReflection consolidates recent discarded mutations into durable scientific mental models
func (e *LoopEngine) TriggerAutonomousReflection(ctx context.Context, memoryStore *memory.HindsightStore) (string, error) {
	e.mu.RLock()
	harnessID := e.harness.ID()
	champion := e.state.ChampionArtifact
	discards := e.state.ConsecutiveDiscards
	var failingRationales []string
	for i := len(e.state.Iterations) - 1; i >= 0 && len(failingRationales) < 5; i-- {
		it := e.state.Iterations[i]
		if it.Decision == DecisionDiscard || it.Decision == DecisionCrash {
			errOrRat := it.Rationale
			if it.Error != "" {
				errOrRat += " (error: " + it.Error + ")"
			}
			failingRationales = append(failingRationales, fmt.Sprintf("Iter %d: %s", it.Iteration, errOrRat))
		}
	}
	e.mu.RUnlock()

	reflectionPrompt := fmt.Sprintf("Analyze %d consecutive discarded mutations for harness %s.\nChampion artifact: %s\nRecent failed mutation attempts:\n%s\nSynthesize a durable scientific mental model explaining the structural failure mode and how subsequent searches should avoid this barren region.",
		discards, harnessID, champion, strings.Join(failingRationales, "\n"))

	var reflection string
	if e.llmClient != nil {
		msgs := []llm.ChatMessage{
			{Role: "system", Content: "You are the Epistemic Scribe and Scientific Reflection Engine. Analyze experimental stagnation and formulate durable scientific mental models."},
			{Role: "user", Content: reflectionPrompt},
		}
		callCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
		content, resp, _, err := e.llmClient.CompleteCapped(callCtx, "critic", msgs, 1024)
		cancel()
		if err == nil && content != "" {
			if resp != nil {
				e.recordSpend("critic", resp.Usage.PromptTokens, resp.Usage.CompletionTokens)
			}
			reflection = content
		}
	}

	if reflection == "" {
		reflection = fmt.Sprintf("Stagnation across %d iterations in harness '%s': Mutations in depth and parameterization encountered barren plateau or expressibility limit. Bound entangler layers to <= 4 qubits and enforce parameter initialization near zero.", discards, harnessID)
	}

	if memoryStore != nil {
		tenantID := e.tenantID
		if tenantID == "" {
			tenantID = "default"
		}
		memoryStore.RetainScoped(tenantID, tenantID, memory.BankMentalModels, fmt.Sprintf("[%s Stagnation Diagnosis]: %s", harnessID, reflection), 1.0, nil)
	}

	return reflection, nil
}

// mutationPrompt builds the coder prompt. Steering is explicit context, not a
// tool call; the caller only marks it consumed after a model response.
func mutationPrompt(program, champion string, steers []SteerInstruction) string {
	steerBlock := ""
	if len(steers) > 0 {
		var b strings.Builder
		b.WriteString("\nOperator steering for this iteration (follow unless it conflicts with safety or the fixed harness):\n")
		for _, steer := range steers {
			b.WriteString("- ")
			b.WriteString(steer.Text)
			b.WriteString("\n")
		}
		steerBlock = b.String()
	}
	return fmt.Sprintf(`You are the Kubona Quantum Autonomous Researcher.
%s

Current best champion code:
`+"```python"+`
%s
`+"```"+`
%s
Propose ONE focused algorithmic mutation to improve the metric.
Output only the mutated Python code inside triple backticks.`, program, champion, steerBlock)
}

// proposeMutation generates a code modification via LLM or deterministic genetic operator
func (e *LoopEngine) proposeMutation(ctx context.Context, iter int, champion string, steers []SteerInstruction) (string, string, *llm.InvocationMeta, bool) {
	// Try LLM if client is available
	if e.llmClient != nil {
		prompt := mutationPrompt(e.programMd, champion, steers)

		msgs := []llm.ChatMessage{
			{Role: "system", Content: "You are an autonomous quantum circuit researcher optimizing variational ansatz circuits."},
			{Role: "user", Content: prompt},
		}

		callTimeout := 180 * time.Second
		if raw := strings.TrimSpace(os.Getenv("KUBONA_LLM_TIMEOUT_SECONDS")); raw != "" {
			if sec, convErr := strconv.Atoi(raw); convErr == nil && sec > 0 {
				callTimeout = time.Duration(sec) * time.Second
			}
		}
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		content, resp, _, err := e.llmClient.CompleteCapped(callCtx, "coder", msgs, 2048)
		cancel()
		if err == nil && content != "" {
			// I3: measured drawdown (usage is guaranteed reported here:
			// requireMeteredUsage refuses unreported metered calls at
			// the client, so a success carries local-free or measured
			// tokens — never blind spend).
			var meta *llm.InvocationMeta
			if resp != nil {
				e.recordSpend("coder", resp.Usage.PromptTokens, resp.Usage.CompletionTokens)
				meta = resp.Meta
			}
			code := extractCodeBlock(content)
			if code != "" {
				rationale := extractMutationRationale(content, meta)
				return code, rationale, meta, true
			}
		}
	}

	// Algorithmic mutation operator fallback (resilient and deterministic)
	code, rationale := algorithmicMutate(e.harness.ID(), iter, champion)
	return code, rationale, nil, false
}

// extractMutationRationale captures the model's actual explanation outside the
// fenced code block (M0 / Doc 2 Gap #5 — never fabricate a hardcoded model name
// or rationale).
func extractMutationRationale(content string, meta *llm.InvocationMeta) string {
	re := regexp.MustCompile("(?s)```(?:python)?.*?```")
	prose := strings.TrimSpace(re.ReplaceAllString(content, ""))
	prose = strings.Join(strings.Fields(prose), " ")
	if len(prose) > 320 {
		prose = prose[:320] + "…"
	}
	modelLabel := "LLM"
	if meta != nil && strings.TrimSpace(meta.Model) != "" {
		modelLabel = strings.TrimSpace(meta.Model)
	}
	if prose == "" {
		return fmt.Sprintf("%s proposed code mutation (no rationale text returned)", modelLabel)
	}
	return fmt.Sprintf("%s: %s", modelLabel, prose)
}

func extractCodeBlock(text string) string {
	re := regexp.MustCompile("(?s)```(?:python)?(.*?)```")
	matches := re.FindStringSubmatch(text)
	if len(matches) > 1 {
		return strings.TrimSpace(matches[1])
	}
	return ""
}

func algorithmicMutate(harnessID string, iter int, current string) (string, string) {
	switch harnessID {
	case "ansatz-search":
		// Explore different rotation blocks and entangling patterns
		switch iter % 4 {
		case 1:
			code := `from qiskit import QuantumCircuit
from qiskit.circuit import Parameter

def build_circuit():
    qc = QuantumCircuit(2)
    t0 = Parameter('t0')
    t1 = Parameter('t1')
    qc.ry(t0, 0)
    qc.ry(t1, 1)
    qc.cx(0, 1)
    qc.ry(t0 * 0.5, 0)
    qc.rz(t1 * 0.5, 1)
    return qc
`
			return code, "Mutation: Added second layer of Ry rotations with parameter scaling"
		case 2:
			code := `from qiskit import QuantumCircuit
from qiskit.circuit import Parameter

def build_circuit():
    qc = QuantumCircuit(2)
    t0 = Parameter('t0')
    t1 = Parameter('t1')
    qc.ry(t0, 0)
    qc.rz(t1, 1)
    qc.cx(0, 1)
    qc.rz(t0, 0)
    qc.ry(t1, 1)
    qc.cx(1, 0)
    return qc
`
			return code, "Mutation: Circular two-qubit CX topology with Rz-Ry alternating layers"
		case 3:
			code := `from qiskit import QuantumCircuit
from qiskit.circuit import Parameter

def build_circuit():
    qc = QuantumCircuit(2)
    t0 = Parameter('t0')
    t1 = Parameter('t1')
    qc.ry(t0, 0)
    qc.rx(t1, 1)
    qc.cz(0, 1)
    qc.ry(t0, 0)
    return qc
`
			return code, "Mutation: Tested CZ entangler with Rx-Ry rotation basis"
		default:
			code := `from qiskit import QuantumCircuit
from qiskit.circuit import Parameter

def build_circuit():
    qc = QuantumCircuit(2)
    t0 = Parameter('t0')
    t1 = Parameter('t1')
    qc.ry(t0, 0)
    qc.rz(t1, 1)
    qc.cx(0, 1)
    return qc
`
			return code, "Mutation: Minimal 3-gate hardware-efficient baseline ansatz"
		}

	case "qaoa-combinatorial":
		return fmt.Sprintf("gamma = [%.2f, %.2f]\nbeta = [%.2f, %.2f]\n",
			0.30+float64(iter)*0.03, 0.40+float64(iter)*0.02,
			0.20-float64(iter)*0.01, 0.15+float64(iter)*0.02), "Mutation: Perturbed QAOA variational angles"

	case "error-mitigation":
		return fmt.Sprintf(`{"scale_factors": [1.0, %.1f, %.1f], "extrapolation": "richardson"}`,
			1.5+float64(iter)*0.2, 2.5+float64(iter)*0.3), "Mutation: Scaled ZNE noise scale factors"

	default:
		return current, "Identity mutation"
	}
}

func generateUnifiedDiff(oldStr, newStr string) string {
	oldLines := strings.Split(oldStr, "\n")
	newLines := strings.Split(newStr, "\n")
	var sb strings.Builder
	sb.WriteString("--- champion.py\n+++ candidate.py\n")

	max := len(oldLines)
	if len(newLines) > max {
		max = len(newLines)
	}

	for i := 0; i < max; i++ {
		if i < len(oldLines) && i < len(newLines) {
			if oldLines[i] != newLines[i] {
				sb.WriteString(fmt.Sprintf("- %s\n+ %s\n", oldLines[i], newLines[i]))
			}
		} else if i < len(oldLines) {
			sb.WriteString(fmt.Sprintf("- %s\n", oldLines[i]))
		} else if i < len(newLines) {
			sb.WriteString(fmt.Sprintf("+ %s\n", newLines[i]))
		}
	}
	return sb.String()
}

// AcknowledgeOversightCheckpoint records the quiet-oversight self-documentation
// checkpoint and resumes the loop (C-14). Operators call it after reviewing
// the loop's ledger state; tests call it to model that acknowledgement.
func (e *LoopEngine) AcknowledgeOversightCheckpoint() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.oversightLastCheckpoint = e.state.CurrentIteration
	if e.state.Status == StatusPaused {
		e.state.Status = StatusRunning
	}
	e.state.Need = nil
	e.touchLocked()
}

func (e *LoopEngine) Pause() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state.Status == StatusRunning {
		e.state.Status = StatusPaused
	}
	e.touchLocked()
}

// pauseWithNeed pauses on a structured condition and records the one remedy.
// A manual Pause leaves Need nil (there is no missing precondition to name).
func (e *LoopEngine) pauseWithNeed(kind, reason string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state.Status == StatusRunning {
		e.state.Status = StatusPaused
	}
	e.state.Need = &LoopNeed{Kind: kind, Reason: reason}
	e.touchLocked()
}

func (e *LoopEngine) Resume() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state.Status == StatusPaused || e.state.Status == StatusStagnant || e.state.Status == StatusSleeping {
		e.state.Status = StatusRunning
		e.state.Need = nil
		e.state.ConsecutiveDiscards = 0 // Reset on resume after human approval
	}
	e.touchLocked()
}

func (e *LoopEngine) Abort() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state.Status = StatusAborted
	e.touchLocked()
}

// Sleep releases the harness after idle timeout (S3): history is kept,
// wake (Resume) continues the same session. Sleeping is terminal for the
// running state — only wake resumes.
func (e *LoopEngine) Sleep() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state.Status == StatusRunning || e.state.Status == StatusPaused {
		e.state.Status = StatusSleeping
	}
	e.touchLocked()
}

// SetDrained refuses new Steps while a stop is arranged (S3). Drain is a
// latch for stopping, not a pause: undrain only via explicit wake path.
func (e *LoopEngine) SetDrained(d bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.drained = d
	e.touchLocked()
}

// Drained reports the drain latch (sweeper + API input).
func (e *LoopEngine) Drained() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.drained
}
