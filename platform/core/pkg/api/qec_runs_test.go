package api_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	pb "github.com/mainza-ai/kubona/core/proto"
	"google.golang.org/grpc"
)

func TestQecRunsNotebookClaimsAndReportLintHandlers(t *testing.T) {
	srv, cleanup := setupManuscriptServer(t, nil)
	defer cleanup()
	sid := createSession(t, srv, "default")

	run := map[string]any{
		"run_id":              "run-api-1",
		"session_id":          sid,
		"code_canonical_hash": "abc123",
		"code_family":         "weight5_bb",
		"n":                   72,
		"k":                   12,
		"d_proved":            6,
		"schedule_id":         "sched-1",
		"noise_model":         "si1000",
		"decoder":             "bplsd",
		"p_physical":          0.003,
		"rounds":              2,
		"basis":               "z",
		"seeds":               []int{7},
		"shots":               256,
		"errors":              5,
		"logical_error_rate":  0.0195,
		"ci_low":              0.01,
		"ci_high":             0.03,
		"execution_status":    "completed",
		"measurement_status":  "valid",
		"scientific_outcome":  "supports",
	}

	// M-P0-1: direct client POST /api/qec/runs is refused with 403 by default.
	w := doJSON(t, srv, http.MethodPost, "/api/qec/runs", "", run)
	if w.Code != http.StatusForbidden {
		t.Fatalf("direct client POST /api/qec/runs = %d, want 403: %s", w.Code, w.Body.String())
	}
	// Server-executed runs are persisted via Ledger.RecordQecRun with provenance_tier=server_measured.
	if _, err := srv.Ledger().RecordQecRun(ledger.QecRunRecord{
		RunID:             "run-api-1",
		SessionID:         sid,
		CodeCanonicalHash: "abc123",
		CodeFamily:        "weight5_bb",
		N:                 72,
		K:                 12,
		DProved:           6,
		ScheduleID:        "sched-1",
		NoiseModel:        "si1000",
		Decoder:           "bplsd",
		PPhysical:         0.003,
		Rounds:            2,
		Basis:             "z",
		Seeds:             []int{7},
		Shots:             256,
		Errors:            5,
		LogicalErrorRate:  0.0195,
		CILow:             0.01,
		CIHigh:            0.03,
		ExecutionStatus:   "completed",
		MeasurementStatus: "valid",
		ScientificOutcome: "not-assessed",
		ProvenanceTier:    "server_measured",
		JobID:             "job-api-1",
	}); err != nil {
		t.Fatalf("seed server_measured qec run: %v", err)
	}
	w = doJSON(t, srv, http.MethodGet, "/api/qec/runs?session_id="+sid, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list qec runs = %d: %s", w.Code, w.Body.String())
	}
	var listed struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || listed.Count != 1 {
		t.Fatalf("list qec runs = %s (err %v)", w.Body.String(), err)
	}
	w = doJSON(t, srv, http.MethodGet, "/api/qec/runs/run-api-1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get qec run = %d: %s", w.Code, w.Body.String())
	}

	w = doJSON(t, srv, http.MethodPost, "/api/qec/have-we-tried", "", map[string]any{
		"session_id":          sid,
		"code_canonical_hash": "abc123",
		"schedule_id":         "sched-1",
		"noise_model":         "si1000",
		"decoder":             "bplsd",
		"p_physical":          0.003,
		"rounds":              2,
		"basis":               "z",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("have-we-tried = %d: %s", w.Code, w.Body.String())
	}
	var tried struct {
		Result struct {
			AlreadyTriedExact bool `json:"already_tried_exact"`
		} `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &tried); err != nil || !tried.Result.AlreadyTriedExact {
		t.Fatalf("have-we-tried = %s (err %v)", w.Body.String(), err)
	}

	w = doJSON(t, srv, http.MethodPost, "/api/qec/notebook", "", map[string]any{
		"campaign_id":      "camp-api",
		"session_id":       sid,
		"entry_type":       "observation",
		"body":             "notebook entry",
		"evidence_run_ids": []string{"run-api-1"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("notebook append = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodGet, "/api/qec/notebook?campaign_id=camp-api", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("notebook list = %d: %s", w.Code, w.Body.String())
	}

	w = doJSON(t, srv, http.MethodPost, "/api/qec/claims", "", map[string]any{
		"session_id":       sid,
		"subject":          "code:abc123",
		"predicate":        "logical_error_rate",
		"polarity":         "positive",
		"value":            0.0195,
		"evidence_run_ids": []string{"run-api-1"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("claim record = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodGet, "/api/qec/claims?session_id="+sid, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("claim list = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodGet, "/api/qec/disputes?session_id="+sid, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("dispute list = %d: %s", w.Code, w.Body.String())
	}

	w = doJSON(t, srv, http.MethodPost, "/api/qec/report-lint", "", map[string]any{
		"report_markdown": "LER = 0.0195 run_id = run-api-1",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("report lint = %d: %s", w.Code, w.Body.String())
	}
	var lint struct {
		OK           bool `json:"ok"`
		Checked      int  `json:"claims_checked"`
		ParsedClaims []struct {
			Line     int    `json:"line"`
			Kind     string `json:"kind"`
			Field    string `json:"field"`
			RunID    string `json:"run_id"`
			Verified bool   `json:"verified"`
		} `json:"parsed_claims"`
		Suggestions []struct {
			Line      int    `json:"line"`
			Suggested string `json:"suggested"`
		} `json:"suggestions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &lint); err != nil || !lint.OK || lint.Checked != 1 {
		t.Fatalf("report lint = %s (err %v)", w.Body.String(), err)
	}
	if len(lint.ParsedClaims) != 1 || lint.ParsedClaims[0].Kind != "ler" || lint.ParsedClaims[0].RunID != "run-api-1" || !lint.ParsedClaims[0].Verified {
		t.Fatalf("parsed claims not normalized: %+v", lint.ParsedClaims)
	}
	// Numeric QEC prose without recognized claim syntax yields a structured
	// syntax suggestion instead of silently checking zero claims.
	w = doJSON(t, srv, http.MethodPost, "/api/qec/report-lint", "", map[string]any{
		"report_markdown": "Measured LER 0.0195 in our run without citation syntax.",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("prose report lint = %d: %s", w.Code, w.Body.String())
	}
	lint = struct {
		OK           bool `json:"ok"`
		Checked      int  `json:"claims_checked"`
		ParsedClaims []struct {
			Line     int    `json:"line"`
			Kind     string `json:"kind"`
			Field    string `json:"field"`
			RunID    string `json:"run_id"`
			Verified bool   `json:"verified"`
		} `json:"parsed_claims"`
		Suggestions []struct {
			Line      int    `json:"line"`
			Suggested string `json:"suggested"`
		} `json:"suggestions"`
	}{}
	if err := json.Unmarshal(w.Body.Bytes(), &lint); err != nil || len(lint.Suggestions) != 1 || !strings.Contains(lint.Suggestions[0].Suggested, "LER = 0.0195") || !strings.Contains(lint.Suggestions[0].Suggested, "run_id") {
		t.Fatalf("lint suggestions = %s (err %v)", w.Body.String(), err)
	}
	// Space-separated English prose ("logical error rate") must also be caught.
	w = doJSON(t, srv, http.MethodPost, "/api/qec/report-lint", "", map[string]any{
		"report_markdown": "We observed logical error rate around 0.0117 across runs.",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("natural-prose report lint = %d: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &lint); err != nil || len(lint.Suggestions) != 1 || !strings.Contains(lint.Suggestions[0].Suggested, "LER = 0.0117") {
		t.Fatalf("natural-prose lint suggestions = %s (err %v)", w.Body.String(), err)
	}

	// Signed benchmark card endpoint: real Ed25519 signature over the card
	// digest, policy version, and proof metadata from the settled job result.
	if _, err := srv.Ledger().DB().Exec(`INSERT INTO jobs (id, session_id, status, job_type, params_json, result_json, created_at, completed_at) VALUES ('job-api-1', ?, 'JOB_STATUS_COMPLETED', 'qec_distance', '{}', '{"result_version":"experiment-result-v1","success":true,"kind":"qec_distance","n":72,"k":12,"d":6,"d_kind":"proved","claimable":false,"measured":false,"hardware":false,"proof_status":"verified_proof","proof_verified":true,"proof_sha256":"proofsha","result_receipt":{"algorithm":"ed25519","ledger_entry_hash":"ledger-hash-1","result_sha256":"result-sha-1","signed":true,"signature":"sig"}}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, sid); err != nil {
		t.Fatalf("seed job for card: %v", err)
	}
	w = doJSON(t, srv, http.MethodPost, "/api/qec/runs/run-api-1/card", "op-token", map[string]any{})
	if w.Code != http.StatusOK {
		t.Fatalf("signed benchmark card = %d: %s", w.Code, w.Body.String())
	}
	var cardResp struct {
		OK   bool           `json:"ok"`
		Card map[string]any `json:"card"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cardResp); err != nil || !cardResp.OK {
		t.Fatalf("card response = %s (err %v)", w.Body.String(), err)
	}
	card := cardResp.Card
	if card["schema"] != "kubona.qec.benchmark_card/v1" || card["claimable"] != false || card["claim_policy_version"] != ledger.QecClaimPolicyVersion || card["proof_status"] != "verified_proof" || card["proof_verified"] != true || card["ledger_receipt"] != "ledger-hash-1" || card["result_sha256"] != "result-sha-1" {
		t.Fatalf("card metadata wrong: %v", card)
	}
	if card["signed"] != true || card["signature_algorithm"] != "Ed25519" {
		t.Fatalf("card must be signed when reviewer signer configured: %v", card)
	}
	sha, _ := card["card_sha256"].(string)
	domain, _ := card["signature_domain"].(string)
	pubRaw, perr := hex.DecodeString(card["signer_pubkey_hex"].(string))
	sigRaw, serr := hex.DecodeString(card["signature_hex"].(string))
	if len(sha) != 64 || perr != nil || serr != nil || !kcrypto.Ed25519Verify(pubRaw, []byte(domain+":"+sha), sigRaw) {
		t.Fatalf("card signature did not verify (pubErr=%v sigErr=%v sha=%s)", perr, serr, sha)
	}
}

type fakeQecProofBridge struct {
	pb.QuantumBridgeServiceClient
	resultJSON string
	lastSpec   string
}

func (f *fakeQecProofBridge) RunExperiment(_ context.Context, req *pb.ExperimentRequest, _ ...grpc.CallOption) (*pb.ExperimentResponse, error) {
	f.lastSpec = req.SpecJson
	return &pb.ExperimentResponse{Ok: true, ResultJson: f.resultJSON}, nil
}

func TestQecVerifyProofEndpointRefusesMetadataMismatchAndSealsAudit(t *testing.T) {
	bridge := &fakeQecProofBridge{resultJSON: `{"success":true,"kind":"qec_verify_drat_proof","proof_verified":false,"status":"solver_unavailable","proof_sha256":null,"cnf_sha256":"cnf","error":"cadical not installed","solver":null,"checker":null,"limitations":"optional solver"}`}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	if _, err := srv.Ledger().RecordQecRun(ledger.QecRunRecord{
		RunID: "run-proof-1", SessionID: sid, N: 7, K: 1, DProved: 3, DKind: "proved",
		Seeds: []int{7}, Shots: 0, ExecutionStatus: "completed", MeasurementStatus: "valid", ScientificOutcome: "not-assessed",
		ProvenanceTier: "server_measured", JobID: "job-proof-1",
	}); err != nil {
		t.Fatal(err)
	}
	cnf := "p cnf 1 1\n1 0\n"
	cnfSum := kcrypto.HashSHA256([]byte(cnf))
	cnfSHA := hex.EncodeToString(cnfSum[:])
	obligation := map[string]any{
		"schema": "kubona-drat-proof-obligation-bundle-v2", "proof_status": "obligation_only",
		"obligation_only": true, "d_proved": 3, "dimacs_cnf": cnf,
		"cnf_problem_sha256": cnfSHA, "cnf_z_problem_sha256": "z-hash",
	}
	jobResult, _ := json.Marshal(map[string]any{
		"result_version": "experiment-result-v1", "success": true, "kind": "qec_distance",
		"d_proved": 3, "drat_proof_obligation": obligation,
	})
	if _, err := srv.Ledger().DB().Exec(`INSERT INTO jobs (id, session_id, status, job_type, params_json, result_json, created_at, completed_at) VALUES ('job-proof-1', ?, 'JOB_STATUS_COMPLETED', 'qec_distance', '{}', ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, sid, string(jobResult)); err != nil {
		t.Fatalf("seed proof job: %v", err)
	}
	bundle := map[string]any{
		"schema": "kubona-drat-proof-obligation-bundle-v2", "proof_status": "obligation_only",
		"d_proved": 3, "dimacs_cnf": cnf, "cnf_problem_sha256": cnfSHA,
		"cnf_z_problem_sha256": "z-hash",
	}
	bridge.lastSpec = ""
	// Mismatched recorded distance refuses before any bridge call.
	badBundle := map[string]any{"schema": "kubona-drat-proof-obligation-bundle-v2", "d_proved": 5, "dimacs_cnf": cnf}
	w := doJSON(t, srv, http.MethodPost, "/api/qec/runs/run-proof-1/verify-proof", "op-token", map[string]any{"bundle": badBundle})
	if w.Code != http.StatusBadRequest || bridge.lastSpec != "" {
		t.Fatalf("mismatch verification = %d spec=%q body=%s", w.Code, bridge.lastSpec, w.Body.String())
	}
	// A different CNF is never accepted as this run's proof obligation.
	wrongCNF := "p cnf 2 2\n1 0\n-1 0\n"
	wrongSum := kcrypto.HashSHA256([]byte(wrongCNF))
	wrongSHA := hex.EncodeToString(wrongSum[:])
	w = doJSON(t, srv, http.MethodPost, "/api/qec/runs/run-proof-1/verify-proof", "op-token", map[string]any{"bundle": map[string]any{
		"d_proved": 3, "dimacs_cnf": wrongCNF, "cnf_problem_sha256": wrongSHA, "cnf_z_problem_sha256": "z-hash",
	}})
	if w.Code != http.StatusBadRequest || bridge.lastSpec != "" || !strings.Contains(w.Body.String(), "does not match the recorded job proof obligation") {
		t.Fatalf("unbound CNF verification = %d spec=%q body=%s", w.Code, bridge.lastSpec, w.Body.String())
	}
	// Solver absence is reported honestly (proof_verified=false) and sealed in
	// the hash-chained provenance ledger, never promoted to verified.
	w = doJSON(t, srv, http.MethodPost, "/api/qec/runs/run-proof-1/verify-proof", "op-token", map[string]any{"bundle": bundle, "timeout_s": 10})
	if w.Code != http.StatusOK {
		t.Fatalf("verify proof = %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		OK            bool   `json:"ok"`
		RunID         string `json:"run_id"`
		ProofVerified bool   `json:"proof_verified"`
		Status        string `json:"status"`
		AuditRecordID string `json:"audit_record_id"`
		AuditHash     string `json:"audit_record_hash"`
		AuditEventID  int    `json:"audit_event_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.ProofVerified || out.RunID != "run-proof-1" || out.Status != "solver_unavailable" || out.AuditRecordID == "" || len(out.AuditHash) != 64 || out.AuditEventID == 0 {
		t.Fatalf("proof verification response wrong: %+v (%s)", out, w.Body.String())
	}
	if !strings.Contains(bridge.lastSpec, `"qec_verify_drat_proof"`) || !strings.Contains(bridge.lastSpec, `"timeout_s":10`) || !strings.Contains(bridge.lastSpec, `p cnf 1 1`) {
		t.Fatalf("bridge proof spec = %s", bridge.lastSpec)
	}
}

func TestQecBenchmarkCardIsExplicitlyUnsignedWithoutConfiguredReviewerKey(t *testing.T) {
	srv, cleanup := setupManuscriptServer(t, nil)
	defer cleanup()
	// The helper only permits the dev ephemeral signer; disable that override
	// so the server has no commissioned reviewer key, like an unconfigured
	// deployment. The card must then be found unsigned, never falsely signed.
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "0")
	sid := createSession(t, srv, "default")
	if _, err := srv.Ledger().RecordQecRun(ledger.QecRunRecord{
		RunID: "run-card-unsigned", SessionID: sid, N: 7, K: 1, DProved: 3, DKind: "proved",
		Seeds: []int{7}, Shots: 100, Errors: 1, LogicalErrorRate: 0.01, CILow: 0.002, CIHigh: 0.03, CILevel: 0.95,
		ExecutionStatus: "completed", MeasurementStatus: "valid", ScientificOutcome: "not-assessed",
		ProvenanceTier: "server_measured",
	}); err != nil {
		t.Fatal(err)
	}
	w := doJSON(t, srv, http.MethodPost, "/api/qec/runs/run-card-unsigned/card", "op-token", map[string]any{})
	if w.Code != http.StatusOK {
		t.Fatalf("unsigned benchmark card = %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		OK   bool           `json:"ok"`
		Card map[string]any `json:"card"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !out.OK {
		t.Fatalf("unsigned card response = %s (err %v)", w.Body.String(), err)
	}
	card := out.Card
	if card["signed"] != false || card["signature_hex"] != nil || card["signer_pubkey_hex"] != nil {
		t.Fatalf("card without commissioned key must be unsigned: %v", card)
	}
	note, _ := card["signature_note"].(string)
	if !strings.Contains(note, "unsigned") || len(card["card_sha256"].(string)) != 64 {
		t.Fatalf("unsigned card metadata wrong: %v", card)
	}
	// External/quarantined runs are refused proof verification before any
	// obligation lookup or bridge call.
	if _, err := srv.Ledger().RecordQecRun(ledger.QecRunRecord{
		RunID: "run-ext", SessionID: sid, N: 7, K: 1, DProved: 3, DKind: "proved",
		Seeds: []int{7}, Shots: 0, ExecutionStatus: "completed", MeasurementStatus: "valid",
		ScientificOutcome: "not-assessed", ProvenanceTier: "external_unverified",
	}); err != nil {
		t.Fatal(err)
	}
	w = doJSON(t, srv, http.MethodPost, "/api/qec/runs/run-ext/verify-proof", "op-token", map[string]any{
		"bundle": map[string]any{"d_proved": 3, "dimacs_cnf": "p cnf 1 1\n1 0\n"},
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "server_measured") {
		t.Fatalf("external run proof verification = %d: %s", w.Code, w.Body.String())
	}
}

func TestQecProofToolsEndpointReportsAvailabilityAndRemediation(t *testing.T) {
	bridge := &fakeQecProofBridge{resultJSON: `{"success":true,"kind":"qec_proof_tools","schema":"kubona.qec.proof_tools/v1","solver_available":false,"checker_available":true,"proof_verification_available":false,"solver":null,"checker":"drat-trim","status":"solver_unavailable","required":["cadical or kissat","drat-trim"],"missing":["cadical or kissat"],"remediation":"Install cadical or kissat and drat-trim on the bridge host/container to enable machine proof verification; until then proofs remain obligation_only."}`}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	w := doJSON(t, srv, http.MethodGet, "/api/qec/runs/proof-tools?session_id="+sid, "op-token", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("proof tools unavailable = %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		OK                         bool     `json:"ok"`
		SolverAvailable            bool     `json:"solver_available"`
		CheckerAvailable           bool     `json:"checker_available"`
		ProofVerificationAvailable bool     `json:"proof_verification_available"`
		Status                     string   `json:"status"`
		Checker                    string   `json:"checker"`
		Remediation                string   `json:"remediation"`
		Missing                    []string `json:"missing"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.SolverAvailable || !out.CheckerAvailable || out.ProofVerificationAvailable || out.Status != "solver_unavailable" || out.Checker != "drat-trim" || !strings.Contains(out.Remediation, "obligation_only") || len(out.Missing) != 1 {
		t.Fatalf("proof tools unavailable response wrong: %+v (%s)", out, w.Body.String())
	}
	if !strings.Contains(bridge.lastSpec, `"qec_proof_tools"`) {
		t.Fatalf("proof tools bridge spec = %s", bridge.lastSpec)
	}
	// Available case.
	bridge.resultJSON = `{"success":true,"kind":"qec_proof_tools","schema":"kubona.qec.proof_tools/v1","solver_available":true,"checker_available":true,"proof_verification_available":true,"solver":"cadical","checker":"drat-trim","status":"available","required":["cadical or kissat","drat-trim"],"missing":[],"remediation":""}`
	w = doJSON(t, srv, http.MethodGet, "/api/qec/runs/proof-tools?session_id="+sid, "op-token", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("proof tools available = %d: %s", w.Code, w.Body.String())
	}
	out = struct {
		OK                         bool     `json:"ok"`
		SolverAvailable            bool     `json:"solver_available"`
		CheckerAvailable           bool     `json:"checker_available"`
		ProofVerificationAvailable bool     `json:"proof_verification_available"`
		Status                     string   `json:"status"`
		Checker                    string   `json:"checker"`
		Remediation                string   `json:"remediation"`
		Missing                    []string `json:"missing"`
	}{}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || !out.SolverAvailable || !out.CheckerAvailable || !out.ProofVerificationAvailable || out.Status != "available" || out.Remediation != "" {
		t.Fatalf("proof tools available response wrong: %+v (%s)", out, w.Body.String())
	}
	// No bridge configured reports honest bridge_unavailable remediation.
	srvNil, cleanupNil := setupManuscriptServer(t, nil)
	defer cleanupNil()
	sidNil := createSession(t, srvNil, "default")
	w = doJSON(t, srvNil, http.MethodGet, "/api/qec/runs/proof-tools?session_id="+sidNil, "op-token", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "bridge_unavailable") || !strings.Contains(w.Body.String(), "obligation_only") {
		t.Fatalf("proof tools bridge-unavailable = %d: %s", w.Code, w.Body.String())
	}
}
