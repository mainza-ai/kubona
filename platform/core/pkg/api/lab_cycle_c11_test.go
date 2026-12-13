package api_test

// C-11 acceptance: a lab cycle creates a ledger job referenced by
// qec_runs.job_id, a chemistry (VQE) proposal runs through the same cycle, and
// a duplicate of a settled run is refused by review.

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	pb "github.com/mainza-ai/kubona/core/proto"
	"google.golang.org/grpc"
)

type labCycleBridge struct {
	pb.QuantumBridgeServiceClient
}

func (b *labCycleBridge) RunExperiment(_ context.Context, in *pb.ExperimentRequest, _ ...grpc.CallOption) (*pb.ExperimentResponse, error) {
	var spec map[string]any
	_ = json.Unmarshal([]byte(in.SpecJson), &spec)
	kind, _ := spec["kind"].(string)
	var result map[string]any
	switch kind {
	case "qec_memory_sim":
		result = map[string]any{
			"success": true, "result_version": "experiment-result-v1", "kind": "qec_memory_sim",
			"ler": 0.0012, "ci_low": 0.0004, "ci_high": 0.0028, "ci_level": 0.95,
			"shots": 4096, "logical_errors": 5, "runtime_s": 0.21,
			"code_name": "Steane", "code_canonical_hash": "hash_c11",
			"code_family": "steane", "n": 7, "k": 1, "d": 3,
		}
	default:
		result = map[string]any{
			"success": true, "result_version": "experiment-result-v1", "kind": "vqe",
			"energy": -1.1, "fci_exact_energy": -1.137, "delta_mha": 37.0,
			"uncertainty": 2.0, "claimable": true, "shots": 1024,
		}
	}
	raw, _ := json.Marshal(result)
	return &pb.ExperimentResponse{Ok: true, ResultJson: string(raw)}, nil
}

func TestLabCycleDomainGeneralAndLedgerAnchored(t *testing.T) {
	bridge := &labCycleBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")

	// A prior settled run makes the rung proof verifiable without re-running it.
	if _, err := srv.Ledger().RecordQecRun(ledger.QecRunRecord{
		RunID: "qec_prior_c11", SessionID: sid, CampaignID: "camp-c11",
		CodeCanonicalHash: "hash_c11", CodeFamily: "steane", N: 7, K: 1, DProved: 3,
		ScheduleID: "prior", NoiseModel: "si1000", Decoder: "bplsd", PPhysical: 0.003,
		Rounds: 2, Basis: "z", Seeds: []int{1}, Shots: 1000, Errors: 1,
		LogicalErrorRate: 0.001, CILow: 0.0001, CIHigh: 0.004, CILevel: 0.95,
		ExecutionStatus: "completed", MeasurementStatus: "valid",
		ScientificOutcome: "supports", ProvenanceTier: "server_measured",
	}); err != nil {
		t.Fatalf("seed qec run: %v", err)
	}
	if w := doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/autonomy", "op-token", map[string]any{
		"stages": map[string]any{"execute": "act"},
	}); w.Code != http.StatusOK {
		t.Fatalf("autonomy = %d: %s", w.Code, w.Body.String())
	}

	cycle := func(proposals []any) map[string]any {
		t.Helper()
		w := doJSON(t, srv, http.MethodPost, "/api/lab/cycle", "", map[string]any{
			"session_id": sid, "campaign_id": "camp-c11",
			"idempotency_key": "c11-" + time.Now().UTC().Format(time.RFC3339Nano),
			"proposals":       proposals,
		})
		if w.Code != http.StatusOK {
			t.Fatalf("lab cycle = %d: %s", w.Code, w.Body.String())
		}
		var body struct {
			OK     bool           `json:"ok"`
			Report map[string]any `json:"report"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || !body.OK {
			t.Fatalf("cycle decode: %v %s", err, w.Body.String())
		}
		return body.Report
	}

	qecProposal := map[string]any{
		"proposal_id": "p_qec", "code_canonical_hash": "hash_c11", "code_family": "steane",
		"schedule_id": "depth7", "noise_model": "si1000", "decoder": "bplsd",
		"p_physical": 0.003, "rounds": 2, "shots": 4096, "basis": "z",
		"n": 7, "k": 1, "d_proved": 3, "rung0_to_3_passed": true,
	}
	vqeProposal := map[string]any{
		"proposal_id": "p_vqe", "domain": "chemistry", "proposer": "proposer-schedule",
		"spec":  map[string]any{"molecule": "H2", "bond_distance": 0.735, "shots": 1024, "layers": 1},
		"shots": 1024,
	}
	rep := cycle([]any{qecProposal, vqeProposal})
	if executed, _ := rep["executed_runs"].(float64); int(executed) != 2 {
		t.Fatalf("executed_runs = %v, want 2 (qec + vqe)\nreport=%+v", rep["executed_runs"], rep)
	}

	jobsList, err := srv.Ledger().ListJobRecords(sid, 50)
	if err != nil {
		t.Fatalf("jobs: %v", err)
	}
	if len(jobsList) != 2 {
		t.Fatalf("jobs rows = %d, want 2: %+v", len(jobsList), jobsList)
	}
	jobIDs := map[string]bool{}
	var qecJob string
	for _, j := range jobsList {
		jobIDs[j.ID] = true
		if j.JobType == "qec_memory_sim" {
			qecJob = j.ID
		}
	}
	if qecJob == "" {
		t.Fatalf("no qec_memory_sim job row: %+v", jobsList)
	}

	runs, err := srv.Ledger().QueryQecRuns(ledger.QecRunFilter{SessionID: sid, Limit: 10})
	if err != nil {
		t.Fatalf("qec runs: %v", err)
	}
	found := false
	for _, run := range runs {
		if run.RunID == "qec_prior_c11" {
			continue
		}
		if run.JobID == "" || !jobIDs[run.JobID] {
			t.Fatalf("cycle qec run %s job_id=%q is not a ledger job", run.RunID, run.JobID)
		}
		found = true
	}
	if !found {
		t.Fatalf("cycle recorded no job-linked qec run: %+v", runs)
	}

	// A repeat of the settled VQE proposal is refused by the theory reviewer;
	// the exact QEC repeat is skipped by have-we-tried.
	rep = cycle([]any{
		map[string]any{
			"proposal_id": "p_vqe_dup", "domain": "chemistry",
			"spec":  map[string]any{"molecule": "H2", "bond_distance": 0.735, "shots": 1024, "layers": 1},
			"shots": 1024,
		},
		map[string]any{
			"proposal_id": "p_qec_dup", "code_canonical_hash": "hash_c11", "code_family": "steane",
			"schedule_id": "depth7", "noise_model": "si1000", "decoder": "bplsd",
			"p_physical": 0.003, "rounds": 2, "shots": 4096, "basis": "z",
			"n": 7, "k": 1, "d_proved": 3, "rung0_to_3_passed": true,
		},
	})
	if executed, _ := rep["executed_runs"].(float64); int(executed) != 0 {
		t.Fatalf("duplicate cycle executed %v runs, want 0: %+v", rep["executed_runs"], rep)
	}
	if dups, _ := rep["duplicates_skipped"].(float64); int(dups) != 1 {
		t.Fatalf("duplicates_skipped = %v, want 1 (exact QEC repeat): %+v", rep["duplicates_skipped"], rep)
	}
}
