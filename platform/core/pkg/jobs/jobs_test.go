package jobs

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/mandates"
	"github.com/mainza-ai/kubona/core/pkg/qir"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
	pb "github.com/mainza-ai/kubona/core/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// fakeBridge is a deterministic test double for the quantum bridge: it echoes
// success for every RPC so the runner rail (queue → worker → ledger settle)
// is exercised end to end. Production code must never substitute canned
// values like these for measurements.
type fakeBridge struct {
	// T-01: embed the client interface so future RPC additions do not
	// break this fake (the methods below override the embedded nils
	// actually exercised; the rest panic loudly if ever called).
	pb.QuantumBridgeServiceClient
	streamEvents []*pb.ExperimentEvent
}

type fakeExperimentStream struct {
	events []*pb.ExperimentEvent
	index  int
}

func (s *fakeExperimentStream) Recv() (*pb.ExperimentEvent, error) {
	if s.index >= len(s.events) {
		return nil, io.EOF
	}
	ev := s.events[s.index]
	s.index++
	return ev, nil
}

func (s *fakeExperimentStream) Header() (metadata.MD, error) { return metadata.MD{}, nil }
func (s *fakeExperimentStream) Trailer() metadata.MD         { return metadata.MD{} }
func (s *fakeExperimentStream) CloseSend() error             { return nil }
func (s *fakeExperimentStream) Context() context.Context     { return context.Background() }
func (s *fakeExperimentStream) SendMsg(any) error            { return nil }
func (s *fakeExperimentStream) RecvMsg(any) error            { return nil }

func (f *fakeBridge) StreamExperiment(ctx context.Context, in *pb.ExperimentRequest, opts ...grpc.CallOption) (grpc.ServerStreamingClient[pb.ExperimentEvent], error) {
	return &fakeExperimentStream{events: f.streamEvents}, nil
}

func (f *fakeBridge) ExecuteCircuit(ctx context.Context, in *pb.CircuitExecutionRequest, opts ...grpc.CallOption) (*pb.CircuitExecutionResponse, error) {
	return &pb.CircuitExecutionResponse{Success: true, JobId: in.JobId}, nil
}
func (f *fakeBridge) CutCircuit(ctx context.Context, in *pb.CircuitCutRequest, opts ...grpc.CallOption) (*pb.CircuitCutResponse, error) {
	return &pb.CircuitCutResponse{Success: true}, nil
}
func (f *fakeBridge) ComputeClassicalAnchor(ctx context.Context, in *pb.ClassicalAnchorRequest, opts ...grpc.CallOption) (*pb.ClassicalAnchorResponse, error) {
	return &pb.ClassicalAnchorResponse{Success: true, Molecule: in.Molecule}, nil
}
func (f *fakeBridge) EvaluateWavefunction(ctx context.Context, in *pb.ClaimEvaluationRequest, opts ...grpc.CallOption) (*pb.ClaimEvaluationResponse, error) {
	return &pb.ClaimEvaluationResponse{ClaimId: in.ClaimId, PassesChemicalAccuracy: true, Success: true}, nil
}
func (f *fakeBridge) GroundLiterature(ctx context.Context, in *pb.LiteratureGroundingRequest, opts ...grpc.CallOption) (*pb.LiteratureGroundingResponse, error) {
	return &pb.LiteratureGroundingResponse{Cached: false}, nil
}
func (f *fakeBridge) ExecuteQuantumKrylov(ctx context.Context, in *pb.QuantumKrylovRequest, opts ...grpc.CallOption) (*pb.QuantumKrylovResponse, error) {
	return &pb.QuantumKrylovResponse{Success: true, GroundStateEnergy: -1.13727}, nil
}
func (f *fakeBridge) MitigateCircuit(ctx context.Context, in *pb.MitigationRequest, opts ...grpc.CallOption) (*pb.MitigationResponse, error) {
	return &pb.MitigationResponse{Success: true, MethodUsed: in.Method}, nil
}
func (f *fakeBridge) RunExperiment(ctx context.Context, in *pb.ExperimentRequest, opts ...grpc.CallOption) (*pb.ExperimentResponse, error) {
	var spec map[string]any
	_ = json.Unmarshal([]byte(in.SpecJson), &spec)
	if nodes, _ := spec["nodes"].(float64); nodes > 0 {
		return &pb.ExperimentResponse{
			Ok:         true,
			ResultJson: `{"success":true,"kind":"qaoa_hardware","result_version":"experiment-result-v1","molecule":"MaxCut","graph":{"nodes":2,"edges":[[0,1]]},"measured_cut":1,"optimal_cut":1,"approximation_ratio":1,"hardware":true,"hardware_job_id":"hw-qaoa-test","usage_seconds":1,"actual_usd":0}`,
		}, nil
	}
	return &pb.ExperimentResponse{
		Ok:         true,
		ResultJson: `{"success":true,"kind":"vqe_hardware","result_version":"experiment-result-v1","molecule":"H2","energy":-1.1,"energy_exact":-1.1,"fci_exact_energy":-1.137,"uncertainty":0.001,"hardware":true,"measured":true,"hardware_job_id":"hw-test","usage_seconds":2,"actual_usd":0,"claimable":false}`,
	}, nil
}

func setupRunner(t *testing.T, bridge pb.QuantumBridgeServiceClient) (*Runner, func()) {
	t.Helper()
	dbPath := "test_jobs.db"
	os.Remove(dbPath)
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("failed to open ledger: %v", err)
	}
	// Admission requires registered sessions: pre-register the ids tests use.
	sm := session.NewManager(l)
	for _, sid := range []string{"sess-1", "sess-list"} {
		if _, err := sm.EnsureSessionWithID(sid, "jobs test session", 100.0, "default"); err != nil {
			t.Fatalf("seed session %s: %v", sid, err)
		}
	}
	r := NewRunner(l, bridge, 2)
	r.Start()
	cleanup := func() {
		r.Stop()
		l.Close()
		os.Remove(dbPath)
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}
	return r, cleanup
}

func pollJob(t *testing.T, r *Runner, id string) *Job {
	t.Helper()
	for i := 0; i < 100; i++ {
		j, err := r.GetJob(id)
		if err != nil {
			t.Fatalf("GetJob failed: %v", err)
		}
		if j.Status == pb.JobStatus_JOB_STATUS_COMPLETED || j.Status == pb.JobStatus_JOB_STATUS_FAILED {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s never settled", id)
	return nil
}

// seedSignedMandateReceipt inserts a mandate_verified_client receipt whose
// payload carries a REAL Ed25519 signature over the canonical mandate
// bytes (admission re-verifies crypto — unsigned or tampered rows refuse).
// The payload is the signed mandate itself, so tenant/budget/binding/expiry
// refusals below exercise the crypto-bound fields, not bare strings.
func seedSignedMandateReceipt(t *testing.T, l *ledger.Ledger, sessionID, entryHash, tenantID, jobHash string, budget float64) {
	t.Helper()
	_, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	m, err := mandates.SignMandate(priv, tenantID, jobHash, budget, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("sign mandate: %v", err)
	}
	payload, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal mandate: %v", err)
	}
	if _, err := l.DB().Exec(
		`INSERT INTO ledger_events (timestamp, session_id, tenant_id, event_type, payload, prev_hash, entry_hash, signer_pubkey_hex, signature_hex) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"2026-10-09T00:00:00Z", sessionID, tenantID, "mandate_verified_client", string(payload),
		"0", entryHash, m.PublicKeyHex, m.SignatureHex,
	); err != nil {
		t.Fatalf("seed receipt: %v", err)
	}
}

func TestRunnerAllJobTypesSettle(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	cases := []struct {
		jobType string
		params  any
	}{
		{"circuit_run", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "shots": 100}},
		{"circuit_cut", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "max_subcircuit_qubits": 2, "max_cost_usd": 1.0}},
		{"classical_anchor", map[string]any{"molecule": "H2", "bond_distance": 0.7414, "max_cost_usd": 1.0}},
		{"claim_eval", map[string]any{"claim_id": "c1", "statement": "s", "max_cost_usd": 1.0}},
		{"krylov_solve", map[string]any{"molecule": "H2", "bond_distance": 0.7414, "max_cost_usd": 1.0}},
		{"mitigate", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "method": "ZNE", "max_cost_usd": 1.0}},
	}
	for _, tc := range cases {
		j, err := r.SubmitJob("sess-1", tc.jobType, tc.params)
		if err != nil {
			t.Fatalf("SubmitJob %s failed: %v", tc.jobType, err)
		}
		settled := pollJob(t, r, j.ID)
		if settled.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
			t.Fatalf("job %s not completed: %+v", tc.jobType, settled)
		}
		if len(settled.ResultJSON) == 0 {
			t.Fatalf("job %s has empty result", tc.jobType)
		}
	}
}

func TestRunnerUnknownJobTypeFails(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	// W0.2: unknown types refuse at submit with no residue (previously they
	// queued, reserved nothing, then failed in the worker).
	if _, err := r.SubmitJob("sess-1", "teleportation", map[string]any{}); err == nil {
		t.Fatalf("unknown job type must refuse at submit")
	} else if !strings.Contains(err.Error(), "unknown job type") {
		t.Fatalf("refusal must name the unknown type, got %v", err)
	}
	listed, lerr := r.ListJobs("sess-1", 50)
	if lerr != nil {
		t.Fatal(lerr)
	}
	for _, j := range listed {
		if j.JobType == "teleportation" {
			t.Fatalf("refused job must leave no row")
		}
	}
}

// W0.2: bridge-compute jobs run the spend rail — undeclared cost refuses,
// declared cost reserves against tenant + session and releases on failure.
func TestNonCircuitRunSpendRail(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	// No declared cost: refuse, no row, no spend moved.
	if _, err := r.SubmitJob("sess-1", "mitigate", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "method": "ZNE"}); err == nil {
		t.Fatalf("costless bridge job must refuse")
	} else if !strings.Contains(err.Error(), "max_cost_usd") {
		t.Fatalf("refusal must name max_cost_usd, got %v", err)
	}
	listed, _ := r.ListJobs("sess-1", 50)
	for _, j := range listed {
		if j.JobType == "mitigate" {
			t.Fatalf("refused job must leave no row")
		}
	}
	// Declared cost: reserves, persists on the row, settles.
	j, err := r.SubmitJob("sess-1", "mitigate", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "method": "ZNE", "max_cost_usd": 7.5})
	if err != nil {
		t.Fatalf("declared-cost submit: %v", err)
	}
	if j.ReservedAmount != 7.5 {
		t.Fatalf("reservation must persist on the row, got %v", j.ReservedAmount)
	}
	settled := pollJob(t, r, j.ID)
	if settled.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("declared-cost job must settle, got %+v", settled)
	}
	// circuit_run keeps params-embedded cost: a parallel declaration is
	// refused (one cost source per type, never two to confuse).
	if _, err := r.SubmitJobWithDeclaredCost("sess-1", "circuit_run", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n"}, 5.0); err == nil {
		t.Fatalf("dual cost sources must refuse")
	}
}

func TestRunnerNilBridgeFailsHonestly(t *testing.T) {
	r, cleanup := setupRunner(t, nil)
	defer cleanup()

	j, err := r.SubmitJob("sess-1", "classical_anchor", map[string]any{"molecule": "H2", "max_cost_usd": 1.0})
	if err != nil {
		t.Fatalf("SubmitJob failed: %v", err)
	}
	settled := pollJob(t, r, j.ID)
	if settled.Status != pb.JobStatus_JOB_STATUS_FAILED {
		t.Fatalf("nil bridge must fail the job, got %+v", settled)
	}
}

func TestRunnerListJobs(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	if _, err := r.SubmitJob("sess-list", "mitigate", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "max_cost_usd": 1.0}); err != nil {
		t.Fatalf("SubmitJob failed: %v", err)
	}
	listed, err := r.ListJobs("sess-list", 10)
	if err != nil || len(listed) == 0 {
		t.Fatalf("ListJobs failed: %v (n=%d)", err, len(listed))
	}
}

func TestRunnerCancelTenantJobs(t *testing.T) {
	dbPath := "test_jobs_tenant_abort.db"
	os.Remove(dbPath)
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("failed to open ledger: %v", err)
	}
	defer func() {
		l.Close()
		os.Remove(dbPath)
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}()
	// No Start(): without workers every job stays QUEUED and countable.
	r := NewRunner(l, &fakeBridge{}, 2)
	defer r.Stop()

	// Admission requires registered lab tenants.
	tm := tenants.NewManager(l)
	for _, lab := range []string{"lab-a", "lab-b"} {
		if _, err := tm.CreateTenant(lab, lab); err != nil {
			t.Fatalf("seed tenant: %v", err)
		}
	}

	seedSession := func(id, tenant string) {
		t.Helper()
		if _, err := r.ledger.DB().Exec(
			`INSERT INTO sessions (id, title, tenant_id, created_at, updated_at, status, spend_limit_micro_usd, current_spend_micro_usd) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			id, "t", tenant, "2026-10-09T00:00:00Z", "2026-10-09T00:00:00Z", "active", 100000000, 0,
		); err != nil {
			t.Fatalf("seed session: %v", err)
		}
	}
	seedSession("sess-tenant-a1", "lab-a")
	seedSession("sess-tenant-b1", "lab-b")

	j1, err := r.SubmitJob("sess-tenant-a1", "mitigate", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "max_cost_usd": 1.0})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	j2, err := r.SubmitJob("sess-tenant-b1", "mitigate", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "max_cost_usd": 1.0})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}

	n, err := r.CancelTenantJobs("lab-a", "tenant revoked")
	if err != nil || n != 1 {
		t.Fatalf("expected 1 aborted for lab-a, got %d err=%v", n, err)
	}
	a1, err := r.GetJob(j1.ID)
	if err != nil || a1.Status != pb.JobStatus_JOB_STATUS_FAILED {
		t.Fatalf("lab-a job must be failed: %+v err=%v", a1, err)
	}
	b1, err := r.GetJob(j2.ID)
	if err != nil || b1.Status != pb.JobStatus_JOB_STATUS_QUEUED {
		t.Fatalf("lab-b job must be untouched: %+v err=%v", b1, err)
	}
}

func TestAdmissionRefusesUnknownSession(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	if _, err := r.SubmitJob("ghost-session", "mitigate", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "max_cost_usd": 1.0}); err == nil {
		t.Fatalf("unknown session must refuse at admission")
	}
}

func TestAdmissionQPUNeedsMandateReceipt(t *testing.T) {
	dbPath := "test_jobs_admit.db"
	os.Remove(dbPath)
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("failed to open ledger: %v", err)
	}
	defer func() {
		l.Close()
		os.Remove(dbPath)
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}()
	sm := session.NewManager(l)
	if _, err := sm.EnsureSessionWithID("sess-qpu", "qpu drill", 500.0, "default"); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	r := NewRunner(l, &fakeBridge{}, 1)
	r.Start()
	defer r.Stop()

	qpu := map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "requested_backend": "ibm_brisbane", "shots": 100, "max_cost_usd": 25.0, "caller_jurisdictions": []string{"US"}}

	// No receipt: refused, nothing queued.
	if _, err := r.SubmitJob("sess-qpu", "circuit_run", qpu); err == nil {
		t.Fatalf("QPU job without mandate receipt must refuse")
	}

	// No declared jurisdictions: refused at routing before mandate checks.
	nojur := map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "requested_backend": "ibm_brisbane", "shots": 100, "max_cost_usd": 25.0, "mandate_ref": "receipt-hash-1"}
	if _, err := r.SubmitJob("sess-qpu", "circuit_run", nojur); err == nil {
		t.Fatalf("QPU job without caller_jurisdictions must refuse")
	} else if !strings.Contains(err.Error(), "caller_jurisdictions") {
		t.Fatalf("refusal must name the routing declaration, got: %v", err)
	}

	// Simulator backend on the same session: admitted.
	sim := map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "requested_backend": "local_simulator", "shots": 100}
	j, err := r.SubmitJob("sess-qpu", "circuit_run", sim)
	if err != nil {
		t.Fatalf("simulator job must admit: %v", err)
	}
	settled := pollJob(t, r, j.ID)
	if settled.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("simulator job must complete: %+v", settled)
	}

	// Seed a verified mandate receipt (tenant default, $100, unexpired,
	// really signed — admission re-verifies the Ed25519 signature).
	seedSignedMandateReceipt(t, l, "sess-qpu", "receipt-hash-1", "default",
		mandates.CanonicalJobBinding("circuit_run", "sess-qpu", "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n"), 100)
	qpu["mandate_ref"] = "receipt-hash-1"
	j2, err := r.SubmitJob("sess-qpu", "circuit_run", qpu)
	if err != nil {
		t.Fatalf("QPU job with covering receipt must admit: %v", err)
	}
	settled2 := pollJob(t, r, j2.ID)
	if settled2.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("admitted QPU job must complete: %+v", settled2)
	}

	// Over-budget receipt: refused.
	qpu["max_cost_usd"] = 500.0
	if _, err := r.SubmitJob("sess-qpu", "circuit_run", qpu); err == nil {
		t.Fatalf("job above mandate budget must refuse")
	}

	// Wrong-tenant receipt: refused (signed, so the refusal names the
	// tenant binding — crypto passes, attribution fails).
	seedSignedMandateReceipt(t, l, "sess-qpu", "receipt-hash-2", "lab-other",
		mandates.CanonicalJobBinding("circuit_run", "sess-qpu", "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n"), 10000)
	qpu["mandate_ref"] = "receipt-hash-2"
	qpu["max_cost_usd"] = 25.0
	if _, err := r.SubmitJob("sess-qpu", "circuit_run", qpu); err == nil {
		t.Fatalf("foreign-tenant receipt must refuse")
	}
	// W0.4: receipt bound to a DIFFERENT program refuses even when tenant
	// and budget cover — a mandate for one circuit cannot ride another.
	otherBinding := mandates.CanonicalJobBinding("circuit_run", "sess-qpu", "OPENQASM 2.0;\nqreg q[9];\ncreg c[9];\n")
	seedSignedMandateReceipt(t, l, "sess-qpu", "receipt-hash-3", "default", otherBinding, 100)
	qpu["mandate_ref"] = "receipt-hash-3"
	if _, err := r.SubmitJob("sess-qpu", "circuit_run", qpu); err == nil {
		t.Fatalf("cross-program receipt must refuse")
	} else if !strings.Contains(err.Error(), "different program") {
		t.Fatalf("refusal must name the binding, got: %v", err)
	}

	// W0.7: metered hardware with zero declared cost refuses — a $0
	// reservation is unattributed spend (ReserveSpend treats 0 as no-op).
	qpu["mandate_ref"] = "receipt-hash-1"
	qpu["max_cost_usd"] = 0.0
	if _, err := r.SubmitJob("sess-qpu", "circuit_run", qpu); err == nil {
		t.Fatalf("zero-cost metered dispatch must refuse")
	} else if !strings.Contains(err.Error(), "max_cost_usd") {
		t.Fatalf("refusal must name the cost, got: %v", err)
	}
}

func TestHardwareExperimentRequiresParentMandateAndSettlesOnce(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	_, signer, _ := kcrypto.GenerateEd25519Key()
	r.SetResultSigner(signer)

	p := HardwareExperimentParams{
		Molecule: "H2", BondDistance: 0.7414, Layers: 2, Shots: 512, Seed: 7,
		Theta:             []float64{0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1},
		PauliCoefficients: map[string]float64{"II": -1, "IZ": 0.2, "ZI": 0.1},
		FCIExactEnergy:    -1.137, Provider: "ibm-qiskit",
		RequestedBackend: "ibm_brisbane",
		FidelityQASM:     "OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0],q[1];\n",
		MaxCostUSD:       10, CallerJurisdictions: []string{"US"},
	}
	if _, err := r.SubmitJob("sess-1", "hardware_experiment", p); err == nil ||
		!strings.Contains(err.Error(), "mandate_ref") {
		t.Fatalf("hardware parent without mandate must refuse, got: %v", err)
	}
	seedSignedMandateReceipt(t, r.ledger, "sess-1", "hw-parent-receipt", "default",
		CanonicalHardwareExperimentBinding("sess-1", p), 10)
	p.MandateRef = "hw-parent-receipt"
	j, err := r.SubmitJob("sess-1", "hardware_experiment", p)
	if err != nil {
		t.Fatalf("hardware parent with parent mandate must admit: %v", err)
	}
	settled := pollJob(t, r, j.ID)
	if settled.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("hardware parent must complete: %+v", settled)
	}
	if !strings.Contains(string(settled.ResultJSON), "hw-test") {
		t.Fatalf("hardware result must retain the vendor job id: %s", settled.ResultJSON)
	}
	if !strings.Contains(string(settled.ResultJSON), "result_receipt") ||
		!strings.Contains(string(settled.ResultJSON), "ledger_entry_hash") ||
		!strings.Contains(string(settled.ResultJSON), `"signed":true`) {
		t.Fatalf("completed result must carry its signed ledger receipt: %s", settled.ResultJSON)
	}
}

func TestQAOAHardwareParentAdmissionAndSettlement(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	qasm := "OPENQASM 2.0;\nqreg q[2];\ncreg c[2];\nmeasure q -> c;\n"
	p := HardwareExperimentParams{
		Kind: "qaoa_hardware", Provider: "ibm-qiskit", RequestedBackend: "ibm_brisbane",
		QASM: qasm, FidelityQASM: qasm, OptimalCut: 2, Nodes: 2, Edges: [][2]int{{0, 1}},
		Shots: 512, Seed: 7, MaxCostUSD: 5, CallerJurisdictions: []string{"US"},
	}
	if _, err := r.SubmitJob("sess-1", "qaoa_hardware", p); err == nil ||
		!strings.Contains(err.Error(), "mandate_ref") {
		t.Fatalf("QAOA parent without mandate must refuse: %v", err)
	}
	seedSignedMandateReceipt(t, r.ledger, "sess-1", "qaoa-parent-receipt", "default",
		CanonicalHardwareJobBinding("qaoa_hardware", "sess-1", p), 5)
	p.MandateRef = "qaoa-parent-receipt"
	j, err := r.SubmitJob("sess-1", "qaoa_hardware", p)
	if err != nil {
		t.Fatalf("QAOA parent must admit: %v", err)
	}
	if settled := pollJob(t, r, j.ID); settled.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("QAOA parent must complete: %+v", settled)
	}
}

func TestAdmissionFidelityRefusesDeepCircuit(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	qasm := "OPENQASM 2.0;\nqreg q[2];\nh q[0];\n"
	for i := 0; i < 400; i++ {
		qasm += "cx q[0], q[1];\n"
	}
	// Shallow circuit passes fidelity but still needs spend authorization.
	_, err := r.SubmitJob("sess-1", "circuit_run", map[string]any{
		"qasm":              "OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0], q[1];",
		"requested_backend": "ibm_brisbane", "shots": 100, "max_cost_usd": 10.0,
		"caller_jurisdictions": []string{"US"},
	})
	if err == nil || !strings.Contains(err.Error(), "mandate_ref") {
		t.Fatalf("shallow QPU job must reach (and fail) the mandate check, got: %v", err)
	}
	_, err = r.SubmitJob("sess-1", "circuit_run", map[string]any{
		"qasm": qasm, "requested_backend": "ibm_brisbane", "shots": 100,
		"caller_jurisdictions": []string{"US"},
	})
	if err == nil {
		t.Fatalf("400-CX circuit must refuse at the fidelity floor")
	}
}

func TestAdmissionFidelityRefusesUnknownHardware(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	_, err := r.SubmitJob("sess-1", "circuit_run", map[string]any{
		"qasm":              "OPENQASM 2.0;\nqreg q[2];\nh q[0];",
		"requested_backend": "mystery_qpu_9000", "shots": 100,
	})
	if err == nil {
		t.Fatalf("unknown hardware backend must refuse as unpredictable")
	}
}

func TestCountQasmGates(t *testing.T) {
	q, d, q2 := countQasmGates("OPENQASM 2.0;\nqreg q[3];\nh q[0];\ncx q[0], q[1];\nrz(0.5) q[2];\n")
	if q != 3 || d != 3 || q2 != 1 {
		t.Fatalf("got qubits=%d depth=%d twoQ=%d", q, d, q2)
	}
}

func TestCumulativeCeilingAcrossJobs(t *testing.T) {
	dbPath := "test_jobs_spend.db"
	os.Remove(dbPath)
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("failed to open ledger: %v", err)
	}
	defer func() {
		l.Close()
		os.Remove(dbPath)
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}()
	sm := session.NewManager(l)
	if _, err := sm.EnsureSessionWithID("sess-spend", "spend drill", 500.0, "default"); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	r := NewRunner(l, &fakeBridge{}, 1)
	r.Start()
	defer r.Stop()

	// Deep receipt budget so only the tenant ceiling binds (default 150).
	seedSignedMandateReceipt(t, l, "sess-spend", "receipt-spend-1", "default",
		mandates.CanonicalJobBinding("circuit_run", "sess-spend", "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n"), 10000)
	qpu := func(cost float64) map[string]any {
		return map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "requested_backend": "ibm_brisbane",
			"shots": 100, "max_cost_usd": cost, "mandate_ref": "receipt-spend-1",
			"caller_jurisdictions": []string{"US"}}
	}

	// $100 admitted and kept on completion: spent is now 100, not 0.
	j1, err := r.SubmitJob("sess-spend", "circuit_run", qpu(100))
	if err != nil {
		t.Fatalf("first $100 job must admit: %v", err)
	}
	s1 := pollJob(t, r, j1.ID)
	if s1.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("first job must complete: %+v", s1)
	}

	// A second $100 job fits no ceiling math ($100+$100 > $150): refused,
	// even though each job alone is under the ceiling.
	if _, err := r.SubmitJob("sess-spend", "circuit_run", qpu(100)); err == nil {
		t.Fatal("second $100 job on a $150 ceiling must refuse (cumulative)")
	} else if !strings.Contains(err.Error(), "ceiling") {
		t.Fatalf("refusal must name the ceiling, got: %v", err)
	}

	// A $50 job still fits ($100+$50 <= $150): admitted.
	if _, err := r.SubmitJob("sess-spend", "circuit_run", qpu(50)); err != nil {
		t.Fatalf("$50 job within remaining budget must admit: %v", err)
	}
}

func TestFailedJobReleasesReservation(t *testing.T) {
	dbPath := "test_jobs_release.db"
	os.Remove(dbPath)
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("failed to open ledger: %v", err)
	}
	defer func() {
		l.Close()
		os.Remove(dbPath)
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}()
	sm := session.NewManager(l)
	if _, err := sm.EnsureSessionWithID("sess-rel", "release drill", 500.0, "default"); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	r := NewRunner(l, &fakeBridge{}, 1)
	// No r.Start(): the worker must not settle the job first — this test owns
	// the terminal transition via failJob directly (deterministic, no race).
	defer r.Stop()

	seedSignedMandateReceipt(t, l, "sess-rel", "receipt-rel-1", "default",
		mandates.CanonicalJobBinding("circuit_run", "sess-rel", "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n"), 10000)
	qpu := map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "requested_backend": "ibm_brisbane",
		"shots": 100, "max_cost_usd": 100, "mandate_ref": "receipt-rel-1",
		"caller_jurisdictions": []string{"US"}}

	j1, err := r.SubmitJob("sess-rel", "circuit_run", qpu)
	if err != nil {
		t.Fatalf("first job must admit: %v", err)
	}
	// The worker will settle it completed; force-fail first to test release.
	// (failJob directly: terminal-failed paths must unwind spend.)
	stored, err := r.GetJob(j1.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.failJob(stored, "drill failure")
	spent := int64(1)
	if err := l.DB().QueryRow(`SELECT spent_micro_usd FROM tenants WHERE id = 'default'`).Scan(&spent); err != nil {
		t.Fatal(err)
	}
	if spent != 0 {
		t.Fatalf("failed job must release its reservation, spent=%v", spent)
	}
	// Double-release is a no-op: refusing nothing, minting nothing.
	r.failJob(stored, "drill failure again")
	if err := l.DB().QueryRow(`SELECT spent_micro_usd FROM tenants WHERE id = 'default'`).Scan(&spent); err != nil {
		t.Fatal(err)
	}
	if spent != 0 {
		t.Fatalf("double release must stay floored at 0, spent=%v", spent)
	}
	// Budget is whole again: a fresh $100 job admits.
	if _, err := r.SubmitJob("sess-rel", "circuit_run", qpu); err != nil {
		t.Fatalf("job after release must admit: %v", err)
	}
}

func TestSessionLimitBindsEndToEnd(t *testing.T) {
	dbPath := "test_jobs_sesslimit.db"
	os.Remove(dbPath)
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("failed to open ledger: %v", err)
	}
	defer func() {
		l.Close()
		os.Remove(dbPath)
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}()
	sm := session.NewManager(l)
	// Tighter than the $150 tenant ceiling: the session rail must bind first.
	if _, err := sm.EnsureSessionWithID("sess-cap", "capped drill", 120.0, "default"); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	r := NewRunner(l, &fakeBridge{}, 1)
	r.Start()
	defer r.Stop()

	seedSignedMandateReceipt(t, l, "sess-cap", "receipt-cap-1", "default",
		mandates.CanonicalJobBinding("circuit_run", "sess-cap", "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n"), 10000)
	qpu := func(cost float64) map[string]any {
		return map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "requested_backend": "ibm_brisbane",
			"shots": 100, "max_cost_usd": cost, "mandate_ref": "receipt-cap-1",
			"caller_jurisdictions": []string{"US"}}
	}
	j1, err := r.SubmitJob("sess-cap", "circuit_run", qpu(70))
	if err != nil {
		t.Fatalf("first $70 job must admit: %v", err)
	}
	if s := pollJob(t, r, j1.ID); s.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("first job must complete: %+v", s)
	}
	// $70+$70=140 fits the $150 tenant ceiling but breaks the $120 session:
	// the session rail must be the one that refuses.
	if _, err := r.SubmitJob("sess-cap", "circuit_run", qpu(70)); err == nil {
		t.Fatal("second $70 job on a $120 session must refuse")
	} else if !strings.Contains(err.Error(), "session") {
		t.Fatalf("refusal must name the session rail, got: %v", err)
	}
}

// The settled hook fires from the worker on COMPLETED with the stored
// result attached — this is the wire the planner replan hangs on.
func TestSettledHookFiresOnCompleted(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	var mu sync.Mutex
	var fired []*Job
	r.SetSettledHook(func(j *Job) {
		mu.Lock()
		defer mu.Unlock()
		fired = append(fired, j)
	})

	j, err := r.SubmitJob("sess-1", "circuit_run", map[string]any{
		"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\nh q[0];\nmeasure q[0] -> c[0];\n", "shots": 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	settled := pollJob(t, r, j.ID)
	if settled.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("want COMPLETED, got %v", settled.Status)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(fired)
		mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(fired) != 1 || fired[0].ID != j.ID {
		t.Errorf("hook must fire exactly once for the settled job, got %d", len(fired))
	}
	if len(fired[0].ResultJSON) == 0 {
		t.Error("hooked job must carry its stored result")
	}
}

// B0-5: the compile gate analyzes pre-dispatch and persists provenance.
// Without a Rust core the Go fallback labels honestly; without a compiler
// the row stays empty (unanalyzed, never implied).
func TestCompileGatePersistsProvenance(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	r.SetCompiler(qir.NewCompiler())

	j, err := r.SubmitJob("sess-1", "circuit_run", map[string]any{
		"qasm":  "OPENQASM 2.0;\nqreg q[2];\ncreg c[2];\nh q[0];\ncx q[0], q[1];\nmeasure q[0] -> c[0];\nmeasure q[1] -> c[1];\n",
		"shots": 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if j.CompilerUsed == "" {
		t.Error("analyzed submit must record compiler_used")
	}
	got, err := r.GetJob(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CompilerUsed != j.CompilerUsed || got.FallbackEstimate != j.FallbackEstimate {
		t.Errorf("provenance must round-trip: %+v", got)
	}
	if got.CompilerUsed == "rust-qir-core" && got.FallbackEstimate {
		t.Error("rust verdict and fallback flag contradict")
	}
	listed, err := r.ListJobs("sess-1", 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, lj := range listed {
		if lj.ID == j.ID {
			found = true
			if lj.CompilerUsed != j.CompilerUsed {
				t.Error("ListJobs must carry compile provenance")
			}
		}
	}
	if !found {
		t.Error("submitted job missing from list")
	}
}

func TestCompileGateAbsentWithoutCompiler(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	j, err := r.SubmitJob("sess-1", "circuit_run", map[string]any{
		"qasm":  "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\nh q[0];\nmeasure q[0] -> c[0];\n",
		"shots": 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if j.CompilerUsed != "" || j.FallbackEstimate {
		t.Errorf("compiler-less runner must leave provenance empty, got %+v", j)
	}
}

func TestFidelityAssessmentSealedToLedger(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	shallow := "OPENQASM 2.0;\nqreg q[2];\ncreg c[2];\nh q[0];\ncx q[0],q[1];\n"

	// ADMIT: shallow heron circuit clears the floor.
	if err := r.admitFidelity("sess-1", "ibm_brisbane", shallow); err != nil {
		t.Fatalf("shallow heron job must admit: %v", err)
	}
	// REFUSE: below-floor rigetti depth (70 two-qubit gates at 0.008 err).
	deep := "OPENQASM 2.0;\nqreg q[2];\ncreg c[2];\n" + strings.Repeat("cx q[0],q[1];\n", 70)
	if err := r.admitFidelity("sess-1", "rigetti_aspen_qpu", deep); err == nil {
		t.Fatalf("below-floor fidelity must refuse")
	}
	// REFUSE: unknown backend has no profile — denial sealed, not silent.
	if err := r.admitFidelity("sess-1", "mystery_qpu", shallow); err == nil {
		t.Fatalf("unknown-backend fidelity must refuse")
	}

	events, err := r.ledger.GetRecentEvents("sess-1", 10)
	if err != nil {
		t.Fatalf("recent events: %v", err)
	}
	seen := map[string]map[string]any{}
	for _, e := range events {
		if e.EventType != "fidelity_assessment" {
			continue
		}
		var p map[string]any
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("payload decode: %v", err)
		}
		seen[p["decision"].(string)+"/"+p["backend"].(string)] = p
	}
	admit, ok := seen["ADMIT/ibm_brisbane"]
	if !ok {
		t.Fatalf("admit assessment not sealed: %v", seen)
	}
	for _, k := range []string{"predicted_fidelity", "floor_threshold", "drift_tolerance", "profile_source", "depth", "reason"} {
		if _, ok := admit[k]; !ok {
			t.Errorf("admit record missing %q", k)
		}
	}
	if admit["measured"] != false {
		t.Errorf("floor-only assessment must mark measured:false")
	}
	ref, ok := seen["REFUSE/mystery_qpu"]
	if !ok {
		t.Fatalf("unknown-device refusal not sealed: %v", seen)
	}
	if ref["profile_source"] != "none" {
		t.Errorf("unassessed refusal must record profile_source:none, got %v", ref["profile_source"])
	}
	if _, ok := seen["APPLY_MITIGATION/rigetti_aspen_qpu"]; !ok {
		t.Fatalf("below-floor mitigation refusal not sealed: %v", seen)
	}
}

type bigBridge struct {
	fakeBridge
}

func (b *bigBridge) ExecuteCircuit(ctx context.Context, in *pb.CircuitExecutionRequest, opts ...grpc.CallOption) (*pb.CircuitExecutionResponse, error) {
	return &pb.CircuitExecutionResponse{Success: true, JobId: in.JobId, ErrorMessage: strings.Repeat("B", 2*1024*1024)}, nil
}

func TestOversizeResultRefused(t *testing.T) {
	r, cleanup := setupRunner(t, &bigBridge{})
	defer cleanup()
	j, err := r.SubmitJob("sess-1", "circuit_run", map[string]any{"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "shots": 8})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	settled := pollJob(t, r, j.ID)
	if settled.Status != pb.JobStatus_JOB_STATUS_FAILED {
		t.Fatalf("oversize result must fail the job, got %s", settled.Status)
	}
	got, err := r.GetJob(j.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(got.ResultJSON) > MaxStoredResultBytes {
		t.Fatalf("stored blob must respect the cap, got %d bytes", len(got.ResultJSON))
	}
	if !strings.Contains(string(got.ResultJSON), "result_too_large") {
		t.Fatalf("failure must name result_too_large, got %s", got.ResultJSON)
	}
}

// W1.8: bridge-reported failure settles the job FAILED — never COMPLETED
// with a zero payload that downstream folds mistake for measurement.
type failBridge struct{ fakeBridge }

func (f *failBridge) MitigateCircuit(ctx context.Context, in *pb.MitigationRequest, opts ...grpc.CallOption) (*pb.MitigationResponse, error) {
	return &pb.MitigationResponse{Success: false, ErrorMessage: "mitigation refused: test"}, nil
}

func TestBridgeReportedFailureSettlesFailed(t *testing.T) {
	r, cleanup := setupRunner(t, &failBridge{})
	defer cleanup()
	j, err := r.SubmitJob("sess-1", "mitigate", map[string]any{
		"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "method": "ZNE",
		"max_cost_usd": 1.0})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	settled := pollJob(t, r, j.ID)
	if settled.Status != pb.JobStatus_JOB_STATUS_FAILED {
		t.Fatalf("bridge failure must settle FAILED, got %+v", settled)
	}
	if !strings.Contains(string(settled.ResultJSON), "bridge reports failure") {
		t.Fatalf("failure reason must name the bridge report: %s", settled.ResultJSON)
	}
}

func TestSyncQuantumFailureKeepsPostVendorCharge(t *testing.T) {
	dbPath := "test_jobs_pin.db"
	os.Remove(dbPath)
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer func() {
		l.Close()
		os.Remove(dbPath)
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}()
	sm := session.NewManager(l)
	if _, err := sm.EnsureSessionWithID("sess-pin", "pin drill", 500.0, "default"); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	r := NewRunner(l, &fakeBridge{}, 1)
	defer r.Stop()

	// Two jobs, each with a $10 reservation.
	for _, id := range []string{"job-hw", "job-nohw"} {
		if err := r.RecordQuantumBridgeJob(id, "sess-pin", "ibm-qiskit",
			"OPENQASM 2.0;", 10, "default", 10, ""); err != nil {
			t.Fatalf("record %s: %v", id, err)
		}
	}
	if _, err := l.DB().Exec(`UPDATE sessions SET current_spend_micro_usd = 20000000 WHERE id = 'sess-pin'`); err != nil {
		t.Fatal(err)
	}
	if _, err := l.DB().Exec(`UPDATE tenants SET spent_micro_usd = 20000000 WHERE id = 'default'`); err != nil {
		t.Fatal(err)
	}

	// Vendor id pinned: the hardware may have run, so keep the charge.
	r.SyncQuantumBridgeJobStatus("job-hw", "failed", `{"hardware_job_id":"hw-123"}`)
	// No vendor id: pre-vendor failure, release.
	r.SyncQuantumBridgeJobStatus("job-nohw", "failed", `{"error":"missing credential"}`)

	var spent int64
	if err := l.DB().QueryRow(`SELECT current_spend_micro_usd FROM sessions WHERE id = 'sess-pin'`).Scan(&spent); err != nil {
		t.Fatal(err)
	}
	if spent != 10000000 {
		t.Fatalf("post-vendor charge must remain and pre-vendor reservation must release; spent=%v want 10", spent)
	}
}

func TestCompletedBridgeJobSettlesMeasuredUsage(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	sid := "sess-settle"
	if _, err := r.sessionMgr.EnsureSessionWithID(sid, "settle", 100, "default"); err != nil {
		t.Fatal(err)
	}
	if err := r.tenantStore().ReserveSpend("default", 8.0); err != nil {
		t.Fatal(err)
	}
	if err := r.sessionMgr.ReserveSpend(sid, 8.0); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordQuantumBridgeJob("job-settle", sid, "ibm-qiskit", "OPENQASM 2.0;", 100, "default", 8.0, ""); err != nil {
		t.Fatal(err)
	}
	r.SyncQuantumBridgeJobStatus("job-settle", "completed", `{"hardware_job_id":"hw","result":{"actual_usd":3.2}}`)
	j, err := r.GetJob("job-settle")
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("status=%s", j.Status)
	}
	if j.ReservedAmount != 3.2 {
		t.Fatalf("job reservation must settle to actual, got %v", j.ReservedAmount)
	}
	sess, err := r.sessionMgr.GetSession(sid)
	if err != nil {
		t.Fatal(err)
	}
	if sess.CurrentSpendUSD != 3.2 {
		t.Fatalf("session spend must settle to actual, got %v", sess.CurrentSpendUSD)
	}
	tenant, err := r.tenantStore().GetTenant("default")
	if err != nil {
		t.Fatal(err)
	}
	if tenant.SpentUSD != 3.2 {
		t.Fatalf("tenant spend must settle to actual, got %v", tenant.SpentUSD)
	}
}

// P0 backfill: a completion LACKING actual_usd must keep the full estimate
// reservation — never settle to 0 (which refunds the entire estimate as if
// nothing ran) — and seal a settlement_skipped_unknown_usage event.
func TestCompletedBridgeJobWithoutUsageKeepsReservation(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	sid := "sess-settle-missing"
	if _, err := r.sessionMgr.EnsureSessionWithID(sid, "settle-missing", 100, "default"); err != nil {
		t.Fatal(err)
	}
	if err := r.tenantStore().ReserveSpend("default", 8.0); err != nil {
		t.Fatal(err)
	}
	if err := r.sessionMgr.ReserveSpend(sid, 8.0); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordQuantumBridgeJob("job-settle-missing", sid, "ibm-qiskit", "OPENQASM 2.0;", 100, "default", 8.0, ""); err != nil {
		t.Fatal(err)
	}
	// Completion reports success but no measured usage at all.
	r.SyncQuantumBridgeJobStatus("job-settle-missing", "completed", `{"hardware_job_id":"hw"}`)
	j, err := r.GetJob("job-settle-missing")
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("status=%s", j.Status)
	}
	if j.ReservedAmount != 8.0 {
		t.Fatalf("missing actual_usd must keep the full $8 reservation, got %v", j.ReservedAmount)
	}
	sess, err := r.sessionMgr.GetSession(sid)
	if err != nil {
		t.Fatal(err)
	}
	if sess.CurrentSpendUSD != 8.0 {
		t.Fatalf("session spend must stay $8 on unknown usage, got %v", sess.CurrentSpendUSD)
	}
	tenant, err := r.tenantStore().GetTenant("default")
	if err != nil {
		t.Fatal(err)
	}
	if tenant.SpentUSD != 8.0 {
		t.Fatalf("tenant spend must stay $8 on unknown usage, got %v", tenant.SpentUSD)
	}
	var reason string
	if err := r.ledger.DB().QueryRow(
		`SELECT payload FROM ledger_events WHERE event_type = ? AND session_id = ? ORDER BY id DESC LIMIT 1`,
		ledger.SettlementSkippedUnknownUsageEvent, sid).Scan(&reason); err != nil {
		t.Fatalf("settlement_skipped_unknown_usage event must be sealed: %v", err)
	}
	if !strings.Contains(reason, "actual_usd_missing") {
		t.Fatalf("skip event must name the cause, got %s", reason)
	}

	// Over-reserved usage (actual above the estimate) is equally unknown as
	// a bill: keep the reservation, seal the skip.
	if err := r.tenantStore().ReserveSpend("default", 8.0); err != nil {
		t.Fatal(err)
	}
	sid2 := "sess-settle-over"
	if _, err := r.sessionMgr.EnsureSessionWithID(sid2, "settle-over", 100, "default"); err != nil {
		t.Fatal(err)
	}
	if err := r.sessionMgr.ReserveSpend(sid2, 8.0); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordQuantumBridgeJob("job-settle-over", sid2, "ibm-qiskit", "OPENQASM 2.0;", 100, "default", 8.0, ""); err != nil {
		t.Fatal(err)
	}
	r.SyncQuantumBridgeJobStatus("job-settle-over", "completed", `{"hardware_job_id":"hw","result":{"actual_usd":80.0}}`)
	j2, err := r.GetJob("job-settle-over")
	if err != nil {
		t.Fatal(err)
	}
	if j2.ReservedAmount != 8.0 {
		t.Fatalf("above-reserved actual_usd must keep the $8 reservation, got %v", j2.ReservedAmount)
	}
	var reason2 string
	if err := r.ledger.DB().QueryRow(
		`SELECT payload FROM ledger_events WHERE event_type = ? AND session_id = ? ORDER BY id DESC LIMIT 1`,
		ledger.SettlementSkippedUnknownUsageEvent, sid2).Scan(&reason2); err != nil {
		t.Fatalf("above-reserved skip event must be sealed: %v", err)
	}
	if !strings.Contains(reason2, "actual_usd_above_reserved") {
		t.Fatalf("skip event must name the cause, got %s", reason2)
	}
}

// Failure/cancel settlement (extended Q-51): measured vendor usage settles
// reserved→actual on EVERY terminal, not just completions. Unknown post-vendor
// usage keeps the estimate loudly; explicit zero usage releases everything;
// pre-vendor terminals (no hardware id, no usage) release.
func TestFailedBridgeJobSettlesMeasuredUsage(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	sid := "sess-fail-settle"
	if _, err := r.sessionMgr.EnsureSessionWithID(sid, "fail-settle", 100, "default"); err != nil {
		t.Fatal(err)
	}
	seed := func(id string, amount float64) {
		t.Helper()
		if err := r.tenantStore().ReserveSpend("default", amount); err != nil {
			t.Fatal(err)
		}
		if err := r.sessionMgr.ReserveSpend(sid, amount); err != nil {
			t.Fatal(err)
		}
		if err := r.RecordQuantumBridgeJob(id, sid, "ibm-qiskit", "OPENQASM 2.0;", 100, "default", amount, ""); err != nil {
			t.Fatal(err)
		}
	}
	// Nested result shape, failed terminal: $8.00 → $3.20.
	seed("job-fail-nested", 8.0)
	r.SyncQuantumBridgeJobStatus("job-fail-nested", "failed", `{"hardware_job_id":"hw","result":{"actual_usd":3.2}}`)
	j, err := r.GetJob("job-fail-nested")
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != pb.JobStatus_JOB_STATUS_FAILED {
		t.Fatalf("status=%s", j.Status)
	}
	if j.ReservedAmount != 3.2 {
		t.Fatalf("failed job must settle to measured $3.20, got %v", j.ReservedAmount)
	}
	// Top-level actual_usd shape, cancelled terminal: $8.00 → $1.00.
	seed("job-cancel-top", 8.0)
	r.SyncQuantumBridgeJobStatus("job-cancel-top", "cancelled", `{"hardware_job_id":"hw","actual_usd":1.0}`)
	jc, err := r.GetJob("job-cancel-top")
	if err != nil {
		t.Fatal(err)
	}
	if jc.ReservedAmount != 1.0 {
		t.Fatalf("cancelled job must settle to measured $1.00, got %v", jc.ReservedAmount)
	}
	sess, err := r.sessionMgr.GetSession(sid)
	if err != nil {
		t.Fatal(err)
	}
	if sess.CurrentSpendUSD != 4.2 {
		t.Fatalf("session spend must be 3.2+1.0=4.2, got %v", sess.CurrentSpendUSD)
	}
	// Idempotent replay: a second terminal sync moves no more money.
	r.SyncQuantumBridgeJobStatus("job-fail-nested", "failed", `{"hardware_job_id":"hw","result":{"actual_usd":0.5}}`)
	jj, err := r.GetJob("job-fail-nested")
	if err != nil {
		t.Fatal(err)
	}
	if jj.ReservedAmount != 3.2 {
		t.Fatalf("replay must not re-settle, got %v", jj.ReservedAmount)
	}
}

func TestFailedBridgeJobZeroUsageReleasesEverything(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	sid := "sess-fail-zero"
	if _, err := r.sessionMgr.EnsureSessionWithID(sid, "fail-zero", 100, "default"); err != nil {
		t.Fatal(err)
	}
	if err := r.tenantStore().ReserveSpend("default", 8.0); err != nil {
		t.Fatal(err)
	}
	if err := r.sessionMgr.ReserveSpend(sid, 8.0); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordQuantumBridgeJob("job-fail-zero", sid, "ibm-qiskit", "OPENQASM 2.0;", 100, "default", 8.0, ""); err != nil {
		t.Fatal(err)
	}
	// Vendor reports 0s of QPU time despite the pinned id: nothing ran.
	r.SyncQuantumBridgeJobStatus("job-fail-zero", "failed", `{"hardware_job_id":"hw","result":{"actual_usd":0}}`)
	j, err := r.GetJob("job-fail-zero")
	if err != nil {
		t.Fatal(err)
	}
	if j.ReservedAmount != 0 {
		t.Fatalf("zero-usage failure must release everything, got %v", j.ReservedAmount)
	}
	sess, err := r.sessionMgr.GetSession(sid)
	if err != nil {
		t.Fatal(err)
	}
	if sess.CurrentSpendUSD != 0 {
		t.Fatalf("session spend must be 0 after zero-usage release, got %v", sess.CurrentSpendUSD)
	}
}

func TestFailedBridgeJobUnknownPostVendorUsageKeepsLoudly(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	sid := "sess-fail-unknown"
	if _, err := r.sessionMgr.EnsureSessionWithID(sid, "fail-unknown", 100, "default"); err != nil {
		t.Fatal(err)
	}
	if err := r.tenantStore().ReserveSpend("default", 8.0); err != nil {
		t.Fatal(err)
	}
	if err := r.sessionMgr.ReserveSpend(sid, 8.0); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordQuantumBridgeJob("job-fail-unk", sid, "ibm-qiskit", "OPENQASM 2.0;", 100, "default", 8.0, ""); err != nil {
		t.Fatal(err)
	}
	// Hardware id pinned, no usage at all: the vendor may have run.
	r.SyncQuantumBridgeJobStatus("job-fail-unk", "failed", `{"hardware_job_id":"hw-9"}`)
	j, err := r.GetJob("job-fail-unk")
	if err != nil {
		t.Fatal(err)
	}
	if j.ReservedAmount != 8.0 {
		t.Fatalf("unknown post-vendor usage must keep the $8 estimate, got %v", j.ReservedAmount)
	}
	var reason string
	if err := r.ledger.DB().QueryRow(
		`SELECT payload FROM ledger_events WHERE event_type = ? AND session_id = ? ORDER BY id DESC LIMIT 1`,
		ledger.SettlementSkippedUnknownUsageEvent, sid).Scan(&reason); err != nil {
		t.Fatalf("settlement_skipped event must be sealed: %v", err)
	}
	if !strings.Contains(reason, "actual_usd_missing") {
		t.Fatalf("skip event must name the cause, got %s", reason)
	}
}

func TestCancelledBridgeJobSettlesFromPreCancelUsage(t *testing.T) {
	dbPath := "test_jobs_cancel_settle.db"
	os.Remove(dbPath)
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer func() {
		l.Close()
		os.Remove(dbPath)
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}()
	sm := session.NewManager(l)
	if _, err := sm.EnsureSessionWithID("sess-cancel", "cancel drill", 500.0, "default"); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	r := NewRunner(l, &fakeBridge{}, 1)
	defer r.Stop()

	// Seed a RUNNING job whose pre-cancel result already reports usage
	// (e.g. a vendor poll landed usage before the supervisor cancelled).
	if err := r.RecordQuantumBridgeJob("job-cancel-use", "sess-cancel", "ibm-qiskit",
		"OPENQASM 2.0;", 100, "default", 8.0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := l.DB().Exec(`UPDATE jobs SET status = ?, result_json = ? WHERE id = ?`,
		pb.JobStatus_JOB_STATUS_RUNNING.String(),
		`{"hardware_job_id":"hw","result":{"actual_usd":2.5}}`, "job-cancel-use"); err != nil {
		t.Fatal(err)
	}
	if err := r.tenantStore().ReserveSpend("default", 8.0); err != nil {
		t.Fatal(err)
	}
	if err := r.sessionMgr.ReserveSpend("sess-cancel", 8.0); err != nil {
		t.Fatal(err)
	}
	ok, err := r.CancelJob("job-cancel-use", "operator stop")
	if err != nil || !ok {
		t.Fatalf("cancel must transition: ok=%v err=%v", ok, err)
	}
	j, err := r.GetJob("job-cancel-use")
	if err != nil {
		t.Fatal(err)
	}
	if j.ReservedAmount != 2.5 {
		t.Fatalf("cancel with pre-cancel usage must settle to $2.50, got %v", j.ReservedAmount)
	}
	if j.Status != pb.JobStatus_JOB_STATUS_CANCELLED {
		t.Fatalf("operator cancel must be a first-class cancelled status, got %s", j.Status)
	}
}

// Reservation atomicity: a crash between ReserveSpend and the job-row INSERT
// must leave the books untouched. The test hook forces reserveAndInsertJobTx
// to roll back after the INSERT instead of committing (the crash point);
// SubmitJob must then fail AND both ceilings must read exactly as before.
func TestSubmitCrashBetweenReserveAndInsertRestoresCeilings(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	getSpent := func() (tenantSpent, sessionSpent float64) {
		t.Helper()
		tn, err := r.tenantStore().GetTenant("default")
		if err != nil {
			t.Fatal(err)
		}
		sess, err := r.sessionMgr.GetSession("sess-1")
		if err != nil {
			t.Fatal(err)
		}
		return tn.SpentUSD, sess.CurrentSpendUSD
	}
	beforeTenant, beforeSession := getSpent()

	testCrashBeforeCommit = true
	defer func() { testCrashBeforeCommit = false }()
	_, err := r.SubmitJob("sess-1", "mitigate", map[string]any{
		"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "method": "ZNE", "max_cost_usd": 7.5})
	if err == nil {
		t.Fatalf("simulated crash must fail the submit")
	}
	afterTenant, afterSession := getSpent()
	if afterTenant != beforeTenant || afterSession != beforeSession {
		t.Fatalf("crash must roll back both books: tenant %v→%v session %v→%v",
			beforeTenant, afterTenant, beforeSession, afterSession)
	}
	listed, err := r.ListJobs("sess-1", 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range listed {
		if j.JobType == "mitigate" && j.ReservedAmount == 7.5 {
			t.Fatalf("rolled-back submit must leave no job row")
		}
	}
	// And the ceiling is whole: the same job admits cleanly after the crash.
	testCrashBeforeCommit = false
	jj, err := r.SubmitJob("sess-1", "mitigate", map[string]any{
		"qasm": "OPENQASM 2.0;\nqreg q[1];\ncreg c[1];\n", "method": "ZNE", "max_cost_usd": 7.5})
	if err != nil {
		t.Fatalf("submit after crash must admit: %v", err)
	}
	settled := pollJob(t, r, jj.ID)
	if settled.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("post-crash job must settle, got %+v", settled)
	}
}

func TestSyncCancelledStatusIsCancelled(t *testing.T) {
	dir := t.TempDir()
	l, err := ledger.OpenLedger(dir + "/cancel-status.db")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r := NewRunner(l, nil, 1)
	if err := r.RecordQuantumBridgeJob("job-cancel-status", "s", "ibm-qiskit",
		"OPENQASM 2.0;", 100, "default", 0, ""); err != nil {
		t.Fatal(err)
	}
	r.SyncQuantumBridgeJobStatus("job-cancel-status", "cancelled",
		`{"hardware_job_id":"hw","usage_seconds":0,"actual_usd":0}`)
	j, err := r.GetJob("job-cancel-status")
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != pb.JobStatus_JOB_STATUS_CANCELLED {
		t.Fatalf("cancel must be a first-class status, got %s", j.Status)
	}
}

// A Python workflow step is executed by the workflow engine, but the Go
// ledger must still own the job identity/result. Adoption is idempotent and
// emits the normal queued/settled receipts without creating a second run.
func TestAdoptExternalJobRecordsOneGoBook(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	result := []byte(`{"counts":{"00":512,"11":488},"shots":1000}`)
	j, err := r.AdoptExternalJob("sess-1", "py-job-123", "circuit_run", result)
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if j.Status != pb.JobStatus_JOB_STATUS_COMPLETED || string(j.ResultJSON) != string(result) {
		t.Fatalf("adopted job wrong: %+v", j)
	}
	again, err := r.AdoptExternalJob("sess-1", "py-job-123", "circuit_run", []byte(`{"other":true}`))
	if err != nil || again == nil || string(again.ResultJSON) != string(result) {
		t.Fatalf("adoption must be idempotent: %+v %v", again, err)
	}
	events, err := r.ledger.GetRecentEvents("sess-1", 20)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	var queued, settled int
	for _, e := range events {
		if e.EventType == "job_queued" {
			queued++
		}
		if e.EventType == "job_settled" {
			settled++
		}
	}
	if queued != 1 || settled != 1 {
		t.Fatalf("adoption receipts must fire once: queued=%d settled=%d", queued, settled)
	}
}

func TestReconcilePythonTerminalJobsIsIdempotent(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	path := t.TempDir() + "/jobs.jsonl"
	lines := `{"job_id":"py-done-1","session_id":"sess-1","status":"completed","result":{"counts":{"00":2}}}
{"job_id":"py-fail-1","session_id":"sess-1","status":"failed","error":"vendor refused"}
{"job_id":"py-queued-1","session_id":"sess-1","status":"queued"}
{"job_id":"py-ghost-1","session_id":"ghost","status":"completed","result":{}}
`
	if err := os.WriteFile(path, []byte(lines), 0600); err != nil {
		t.Fatal(err)
	}
	adopted, skipped := r.ReconcilePythonJobs(path)
	if adopted != 2 || skipped != 1 {
		t.Fatalf("reconcile = %d adopted, %d skipped; want 2/1", adopted, skipped)
	}
	done, err := r.GetJob("py-done-1")
	if err != nil || done.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("completed adoption: %+v %v", done, err)
	}
	failed, err := r.GetJob("py-fail-1")
	if err != nil || failed.Status != pb.JobStatus_JOB_STATUS_FAILED {
		t.Fatalf("failed adoption: %+v %v", failed, err)
	}
	if _, err := r.GetJob("py-queued-1"); err == nil {
		t.Fatal("queued Python job must not be adopted as terminal")
	}
	// A second boot is a no-op, never a duplicate receipt.
	adopted2, _ := r.ReconcilePythonJobs(path)
	if adopted2 != 0 {
		t.Fatalf("second reconcile adopted %d", adopted2)
	}
}

func TestAugmentQAOAResultComputesMeasuredCut(t *testing.T) {
	params := []byte(`{"qaoa_meta":{"source_job_id":"q1","optimal_cut":2,"energy_exact":2.0,"nodes":2,"edges":[[0,1]]}}`)
	result := []byte(`{"counts":{"01":2,"10":1,"00":1}}`)
	out := augmentQAOAResult(result, params)
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["measured_cut"] != 0.75 || parsed["approximation_ratio"] != 0.375 || parsed["hardware"] != true {
		t.Fatalf("unexpected QAOA augmentation: %v", parsed)
	}
}

func TestExperimentResultVersionGate(t *testing.T) {
	if err := validateExperimentResultVersion("circuit_run", []byte(`{"success":true}`)); err != nil {
		t.Fatalf("non-experiment jobs must not require a result version: %v", err)
	}
	if err := validateExperimentResultVersion("vqe_run", []byte(`{"success":true}`)); err == nil ||
		!strings.Contains(err.Error(), "result_version") {
		t.Fatalf("untyped VQE result must be refused, got: %v", err)
	}
	if err := validateExperimentResultVersion("vqe_run", []byte(`{"success":true,"result_version":"experiment-result-v1","kind":"vqe","energy":-1.1,"fci_exact_energy":-1.137}`)); err != nil {
		t.Fatalf("versioned VQE result must pass: %v", err)
	}
	if err := validateExperimentResultVersion("vqe_run", []byte(`{"success":true,"result_version":"experiment-result-v1","kind":"vqe"}`)); err == nil ||
		!strings.Contains(err.Error(), "energy") {
		t.Fatalf("VQE result missing its anchor must be refused, got: %v", err)
	}
	for _, tc := range []struct {
		jobType string
		body    string
	}{
		{"spin_chain", `{"success":true,"result_version":"experiment-result-v1","kind":"spin_chain","energy":-3.1,"energy_exact":-3.2}`},
		{"conjecture_run", `{"success":true,"result_version":"experiment-result-v1","kind":"conjecture","candidate_count":1}`},
		{"bio_align", `{"success":true,"result_version":"experiment-result-v1","kind":"bio_align","mode":"align","claimable":false,"measured":false,"hardware":false,"discovery_claim":false,"experimental_validation":"not_assessed","evidence_class":"computational_structure_alignment","hits":[{"tm_score":0.8,"rmsd":1.0,"aligned_residues":10}]}`},
	} {
		if err := validateExperimentResultVersion(tc.jobType, []byte(`{"success":true}`)); err == nil {
			t.Fatalf("untyped %s result must be refused", tc.jobType)
		}
		if err := validateExperimentResultVersion(tc.jobType, []byte(tc.body)); err != nil {
			t.Fatalf("versioned %s result must pass: %v", tc.jobType, err)
		}
	}
}

func TestLoadResultSigningKeyPrefersConfiguredKey(t *testing.T) {
	_, key, _ := kcrypto.GenerateEd25519Key()
	t.Setenv("KUBONA_RESULT_SIGNING_KEY_HEX", hex.EncodeToString(key))
	t.Setenv("KUBONA_REVIEWER_PRIVKEY_HEX", "")
	got, ok := LoadResultSigningKey()
	if !ok || len(got) != kcrypto.Ed25519PrivateKeySize {
		t.Fatal("configured result signing key was not loaded")
	}
	if string(got.Public().(kcrypto.Ed25519PublicKey)) != string(key.Public().(kcrypto.Ed25519PublicKey)) {
		t.Fatal("loaded signing key does not match configured key")
	}
	t.Setenv("KUBONA_RESULT_SIGNING_KEY_HEX", "not-hex")
	if _, ok := LoadResultSigningKey(); ok {
		t.Fatal("invalid signing key must refuse")
	}
}

func TestRunnerBridgeAndActiveCountAreSafe(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	if r.BridgeClient() == nil {
		t.Fatal("runner must expose the configured bridge client")
	}
	if n := r.ActiveJobCount(); n < 0 {
		t.Fatalf("active count must be non-negative, got %d", n)
	}
}

func TestHardwareExperimentH2OAndSpinExactValidation(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()

	h2o := HardwareExperimentParams{
		Kind: "vqe_hardware", Molecule: "H2O", BondDistance: 0.96, Layers: 2,
		Shots: 512, Seed: 7,
		Theta:             []float64{0.1, 0.1},
		PauliCoefficients: map[string]float64{"II": -1, "IZ": 0.2},
		FCIExactEnergy:    -75.0, ConstantEnergy: -74.0,
		Provider: "ibm-qiskit", RequestedBackend: "ibm_brisbane",
		QASM:         "OPENQASM 2.0;\nqreg q[8];\nh q[0];\n",
		FidelityQASM: "OPENQASM 2.0;\nqreg q[8];\nh q[0];\n",
		MaxCostUSD:   5, CallerJurisdictions: []string{"US"},
	}
	h2oJSON, _ := json.Marshal(h2o)
	if _, _, err := r.planHardwareExperiment("default", "sess-1", "hardware_experiment", h2oJSON); err == nil ||
		!strings.Contains(err.Error(), "mandate_ref") {
		t.Fatalf("H2O hardware source must pass molecule validation and reach the mandate check, got: %v", err)
	}

	spin := HardwareExperimentParams{
		Kind: "spin_chain_hardware", Model: "tfim", NSites: 2,
		StateMode: "exact", TargetError: 1e-3, EnergyExact: -1.0,
		Provider: "ibm-qiskit", RequestedBackend: "ibm_brisbane",
		QASM: "OPENQASM 2.0;\nqreg q[2];\n", FidelityQASM: "OPENQASM 2.0;\nqreg q[2];\n",
		PauliCoefficients: map[string]float64{"ZZ": 1}, MaxCostUSD: 5,
		CallerJurisdictions: []string{"US"},
	}
	spinJSON, _ := json.Marshal(spin)
	if _, _, err := r.planHardwareExperiment("default", "sess-1", "spin_chain_hardware", spinJSON); err == nil ||
		!strings.Contains(err.Error(), "state_mode='vqe'") {
		t.Fatalf("exact-state spin hardware must refuse before admission, got: %v", err)
	}
}

func TestHardwareJobCanDrawParentRunAllowance(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour).UTC()
	scope := ledger.AllowanceScope{
		TenantID: "default", SessionID: "sess-1", Backend: "ibm_fez",
		JobTypes:          []string{"hardware_experiment"},
		MaxPerJobMicroUSD: 2_000_000, MaxTotalMicroUSD: 10_000_000,
		MaxJobs: 2, ShotsCap: 1000, ExpiresAt: expires.Format(time.RFC3339), Nonce: "n",
	}
	canonical, _ := scope.Canonical()
	digest, _ := ledger.CanonicalHash(scope)
	sig := kcrypto.Ed25519Sign(priv, canonical)
	a, err := r.ledger.MintRunAllowance(ledger.RunAllowance{
		ID: "ra-hw-1", TenantID: "default", SessionID: "sess-1", Nonce: "n",
		SignerPubkeyHex: hex.EncodeToString(pub), SignatureHex: hex.EncodeToString(sig),
		ScopeDigest: "sha256:" + digest,
		Backends:    []string{"ibm_fez"}, JobTypes: []string{"hardware_experiment"},
		MaxPerJobMicroUSD: 2_000_000, MaxTotalMicroUSD: 10_000_000, MaxJobs: 2, ShotsCap: 1000,
		ExpiresAt: expires,
	})
	if err != nil {
		t.Fatal(err)
	}
	cp := circuitRunParams{RunAllowanceID: a.ID, RequestedBackend: "ibm_fez", Shots: 100, MaxCostUSD: 1.5}
	if err := r.planRunAllowance("default", "sess-1", "hardware_experiment", &cp); err != nil {
		t.Fatalf("hardware parent allowance must validate: %v", err)
	}
	cp.MaxCostUSD = 3
	if err := r.planRunAllowance("default", "sess-1", "hardware_experiment", &cp); err == nil {
		t.Fatal("per-job cap must still refuse")
	}
}

func TestPesStreamForwardsProgressEvents(t *testing.T) {
	bridge := &fakeBridge{streamEvents: []*pb.ExperimentEvent{
		{Sequence: 1, Stage: "started", Progress: 0},
		{Sequence: 2, Stage: "point", Progress: 0.5, ResultJson: `{"bond_distance":0.75,"energy":-1.1,"fci_exact_energy":-1.137}`},
		{Sequence: 3, Stage: "completed", Progress: 1, ResultJson: `{"success":true,"kind":"pes","result_version":"experiment-result-v1","points":[{"bond_distance":0.75,"energy":-1.1,"fci_exact_energy":-1.137}]}`},
	}}
	r, cleanup := setupRunner(t, bridge)
	defer cleanup()

	j, err := r.SubmitJob("sess-1", "vqe_pes", map[string]any{
		"molecule": "H2", "r_min": 0.5, "r_max": 2.0, "steps": 3, "max_cost_usd": 1.0,
	})
	if err != nil {
		t.Fatalf("SubmitJob vqe_pes: %v", err)
	}
	settled := pollJob(t, r, j.ID)
	if settled.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		t.Fatalf("stream job not completed: %+v", settled)
	}
	var events int
	if err := r.ledger.DB().QueryRow(
		`SELECT COUNT(*) FROM ledger_events WHERE session_id = ? AND event_type = 'experiment_progress'`,
		"sess-1",
	).Scan(&events); err != nil {
		t.Fatalf("count progress events: %v", err)
	}
	if events != 3 {
		t.Fatalf("progress events = %d, want 3", events)
	}
}

func TestAdmissionRejectsTamperedRunAllowance(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour).UTC()
	scope := ledger.AllowanceScope{
		TenantID: "default", SessionID: "sess-1", Backend: "ibm_fez",
		JobTypes:          []string{"hardware_experiment"},
		MaxPerJobMicroUSD: 2_000_000, MaxTotalMicroUSD: 10_000_000,
		MaxJobs: 2, ShotsCap: 1000, ExpiresAt: expires.Format(time.RFC3339), Nonce: "n-tamper",
	}
	canonical, _ := scope.Canonical()
	digest, _ := ledger.CanonicalHash(scope)
	sig := kcrypto.Ed25519Sign(priv, canonical)
	a, err := r.ledger.MintRunAllowance(ledger.RunAllowance{
		ID: "ra-tamper-1", TenantID: "default", SessionID: "sess-1", Nonce: "n-tamper",
		SignerPubkeyHex: hex.EncodeToString(pub), SignatureHex: hex.EncodeToString(sig),
		ScopeDigest: "sha256:" + digest,
		Backends:    []string{"ibm_fez"}, JobTypes: []string{"hardware_experiment"},
		MaxPerJobMicroUSD: 2_000_000, MaxTotalMicroUSD: 10_000_000, MaxJobs: 2, ShotsCap: 1000,
		ExpiresAt: expires,
	})
	if err != nil {
		t.Fatal(err)
	}
	cp := circuitRunParams{RunAllowanceID: a.ID, RequestedBackend: "ibm_fez", Shots: 100, MaxCostUSD: 1.5}
	if err := r.planRunAllowance("default", "sess-1", "hardware_experiment", &cp); err != nil {
		t.Fatalf("valid allowance must pass: %v", err)
	}
	// A DB writer widening the total cap behind the signed scope must be
	// refused at admission (scope digest mismatch).
	if _, err := r.ledger.DB().Exec(`UPDATE run_allowances SET max_total_micro_usd = 99000000 WHERE id = ?`, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.planRunAllowance("default", "sess-1", "hardware_experiment", &cp); err == nil {
		t.Fatal("tampered allowance must be refused at admission")
	}
}
