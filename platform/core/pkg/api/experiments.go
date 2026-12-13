package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/rates"
	pb "github.com/mainza-ai/kubona/core/proto"
)

// experimentJobType is the single kind -> job-type mapping shared by the
// direct experiment route and the discovery protocol.
func experimentJobType(kind string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "vqe":
		return "vqe_run", true
	case "geometry_optimization":
		return "geometry_optimization", true
	case "vqe_repeats":
		return "vqe_repeats", true
	case "pes":
		return "vqe_pes", true
	case "qaoa":
		return "qaoa_run", true
	case "excited_state":
		return "excited_state", true
	case "reaction":
		return "reaction", true
	case "spin_chain":
		return "spin_chain", true
	case "thermodynamic_limit":
		return "thermodynamic_limit", true
	case "conjecture":
		return "conjecture_run", true
	case "lattice_dynamics":
		return "lattice_dynamics", true
	case "qec_code_eval":
		return "qec_code_eval", true
	case "qec_distance":
		return "qec_distance", true
	case "qec_memory_sim":
		return "qec_memory_sim", true
	case "qec_campaign_b":
		return "qec_campaign_b", true
	case "qec_campaign_a":
		return "qec_campaign_a", true
	case "qec_magic_state_search":
		return "qec_magic_state_search", true
	default:
		return "", false
	}
}

// normalizeAndValidateExperimentSpec normalizes documented parameter aliases
// (so callers cannot silently trigger wrong defaults) and rejects obviously
// out-of-range parameters synchronously before queuing an async bridge job.
func normalizeAndValidateExperimentSpec(kind string, spec map[string]any) error {
	if spec == nil {
		return fmt.Errorf("spec must be a JSON object")
	}
	// Canonical alias normalization: bond_distance_angstrom -> bond_distance
	if v, ok := spec["bond_distance_angstrom"]; ok {
		if _, hasCanon := spec["bond_distance"]; !hasCanon {
			spec["bond_distance"] = v
		}
		delete(spec, "bond_distance_angstrom")
	}
	// Canonical alias normalization for QAOA: p -> layers
	if kind == "qaoa" {
		if v, ok := spec["p"]; ok {
			if _, hasCanon := spec["layers"]; !hasCanon {
				spec["layers"] = v
			}
			delete(spec, "p")
		}
	}
	// Synchronous molecule & parameter bounds checks (RT-30: fail fast with 400
	// before queuing an async bridge job).
	if kind == "vqe" || kind == "vqe_repeats" || kind == "pes" || kind == "geometry_optimization" || kind == "excited_state" {
		atomStr, _ := spec["atom"].(string)
		if strings.TrimSpace(atomStr) == "" {
			if rawMol, ok := spec["molecule"]; ok && rawMol != nil {
				mol, okStr := rawMol.(string)
				if !okStr {
					return fmt.Errorf("molecule must be a string (H2, LiH, BeH2, or H2O)")
				}
				molUpper := strings.ToUpper(strings.TrimSpace(mol))
				if molUpper != "" && molUpper != "H2" && molUpper != "LIH" && molUpper != "BEH2" && molUpper != "H2O" {
					return fmt.Errorf("unsupported molecule %q: use H2, LiH, BeH2, H2O, or supply explicit atom coordinates", mol)
				}
			}
		}
	}
	if bd, ok := spec["bond_distance"]; ok {
		minBD, maxBD := 0.0, 20.0
		if kind == "vqe" || kind == "vqe_repeats" || kind == "pes" {
			minBD, maxBD = 0.3, 10.0
		}
		f, okf := bd.(float64)
		if !okf || f <= 0 || f < minBD || f > maxBD {
			return fmt.Errorf("bond_distance must be a number in [%g, %g]", minBD, maxBD)
		}
	}
	if sh, ok := spec["shots"]; ok {
		minShots := 1.0
		if kind == "vqe" || kind == "vqe_repeats" || kind == "pes" {
			minShots = 128.0
		}
		if f, okf := sh.(float64); !okf || f < minShots || f > 1_000_000 {
			return fmt.Errorf("shots must be between %g and 1000000", minShots)
		}
	}
	if kind == "vqe" || kind == "vqe_repeats" || kind == "pes" {
		if lv, ok := spec["layers"]; ok {
			if f, okf := lv.(float64); !okf || f < 1 || f > 8 {
				return fmt.Errorf("layers must be between 1 and 8")
			}
		}
		if mi, ok := spec["max_iterations"]; ok {
			if f, okf := mi.(float64); !okf || f < 1 || f > 1000 {
				return fmt.Errorf("max_iterations must be between 1 and 1000")
			}
		}
	}
	if kind == "qaoa" {
		if lv, ok := spec["layers"]; ok {
			if f, okf := lv.(float64); !okf || f < 1 || f > 20 {
				return fmt.Errorf("qaoa layers (p) must be between 1 and 20")
			}
		}
	}
	if kind == "thermodynamic_limit" {
		if rawSizes, ok := spec["sizes"]; ok {
			arr, okArr := rawSizes.([]any)
			if !okArr || len(arr) == 0 {
				return fmt.Errorf("thermodynamic_limit sizes must be a non-empty array of integers in [4, 40]")
			}
			for _, item := range arr {
				f, okf := item.(float64)
				if !okf || f < 4 || f > 40 || f != float64(int(f)) {
					return fmt.Errorf("experiment refused: size %v outside [4,40]", item)
				}
			}
		}
	}
	return nil
}

// POST /api/experiments — submit a real variational experiment (VQE or PES).
//
// The body carries a versioned spec; the Go worker submits a ledger-bound job
// and the bridge owns the PySCF/Qiskit execution. This is deliberately the
// same admission shape as /api/jobs: known session, dispatch autonomy,
// caller/session tenant binding, and content-bound idempotency. The job result
// folds into the campaign through the settled hook.
// validateExperimentRequest is the single admission contract for structured
// experiments, shared by POST /api/experiments and the copilot run_experiment
// tool. It mutates spec with the normalized kind and spend envelope.
func validateExperimentRequest(spec map[string]any, declaredKind string, budgetUSD float64) (string, error) {
	kind, _ := spec["kind"].(string)
	if kind == "" {
		kind = declaredKind
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	jobType, ok := experimentJobType(kind)
	if !ok {
		return "", fmt.Errorf("unknown experiment kind: use vqe, geometry_optimization, vqe_repeats, pes, qaoa, excited_state, reaction, spin_chain, thermodynamic_limit, lattice_dynamics, conjecture, qec_code_eval, qec_distance, qec_memory_sim, qec_campaign_b, qec_campaign_a, or qec_magic_state_search")
	}
	spec["kind"] = kind
	if err := normalizeAndValidateExperimentSpec(kind, spec); err != nil {
		return "", err
	}
	if budgetUSD < 0 {
		return "", fmt.Errorf("budget_usd must be non-negative")
	}
	if budgetUSD == 0 {
		// Never silently replace a client's zero budget with a spend hold.
		// The admission planner needs an explicit envelope even for a
		// zero-cost simulator run; the caller must state the ceiling it
		// accepts (typically 1.0, released on settlement).
		return "", fmt.Errorf("budget_usd must be greater than 0; local simulator experiments use a positive ceiling and settle at measured cost (usually $0.00)")
	}
	// The generic non-circuit admission planner requires a declared spend
	// envelope even for zero-cost simulator experiments; the envelope is
	// released on completion because the result reports no vendor usage.
	spec["max_cost_usd"] = budgetUSD
	return jobType, nil
}

func (s *Server) handleExperiments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required to submit an experiment", nil)
		return
	}
	if s.refuseIfDiskBlocked(w) {
		return
	}
	var req struct {
		SessionID string          `json:"session_id"`
		Kind      string          `json:"kind"`
		Spec      json.RawMessage `json:"spec"`
		BudgetUSD *float64        `json:"budget_usd"`
		RequestID string          `json:"request_id"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid experiment request: %v", err), nil)
		return
	}
	if req.SessionID == "" {
		WriteAPIError(w, "bad_request", "session_id is required: experiments are spend-attributed", nil)
		return
	}
	if len(req.Spec) == 0 || string(req.Spec) == "null" {
		WriteAPIError(w, "bad_request", "spec is required (versioned experiment object)", nil)
		return
	}
	var spec map[string]any
	if err := json.Unmarshal(req.Spec, &spec); err != nil || spec == nil {
		WriteAPIError(w, "bad_request", "spec must be a JSON object", nil)
		return
	}
	// Missing budget uses a micro-envelope ($0.01) for host-only local
	// simulators (so concurrent/sequential $0.00 QEC/VQE runs never lock a
	// $1.00 campaign cap) and keeps $1.00 for vendor-reachable hardware kinds;
	// an explicit zero is still refused rather than silently replaced.
	budgetUSD := 1.0
	if req.BudgetUSD == nil {
		rawKind := strings.ToLower(strings.TrimSpace(req.Kind))
		if rawKind == "" {
			if k, ok := spec["kind"].(string); ok {
				rawKind = strings.ToLower(strings.TrimSpace(k))
			}
		}
		if jt, ok := experimentJobType(rawKind); ok && !jobs.VendorReachableJobTypes[jt] {
			budgetUSD = 0.01
		}
	} else {
		budgetUSD = *req.BudgetUSD
	}
	jobType, err := validateExperimentRequest(spec, req.Kind, budgetUSD)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	// E-07: the per-harness backend override applies to the direct experiment
	// rail too, not only quantum job submission. Hardware-reachable kinds keep
	// requiring an explicit device (a local default cannot serve a QPU).
	if !jobs.VendorReachableJobTypes[jobType] {
		if _, has := spec["requested_backend"]; !has {
			if _, hasBackend := spec["backend"]; !hasBackend {
				harness := strings.ToLower(strings.TrimSpace(req.Kind))
				if harness == "" {
					if k, ok := spec["kind"].(string); ok {
						harness = strings.ToLower(strings.TrimSpace(k))
					}
				}
				if resolved := s.ResolveBackendForHarness(harness, ""); resolved != "" {
					spec["requested_backend"] = resolved
				}
			}
		}
	}
	sid, serr := s.requireSession(req.SessionID)
	if serr != nil {
		WriteAPIError(w, "not_found", serr.Error(), nil)
		return
	}
	req.SessionID = sid
	if err := s.requireDispatchAutonomy(req.SessionID); err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
		return
	}
	params, _ := json.Marshal(spec)
	idem, iref := s.idemBegin(req.SessionID, req.RequestID, map[string]any{
		"session_id": req.SessionID, "kind": spec["kind"], "spec": spec, "budget_usd": budgetUSD,
	}, idemRailJob)
	if iref != nil {
		iref.write(w)
		return
	}
	if idem.replay {
		s.idemReplay(w, idem)
		return
	}
	job, err := s.jobRunner.SubmitJob(req.SessionID, jobType, json.RawMessage(params))
	if err != nil {
		_, status := classifyJobSubmitError(err)
		s.idemFinishError(w, idem, status, err.Error())
		return
	}
	s.idemFinishJSON(w, idem, http.StatusCreated, map[string]any{"job": s.submittedJobView(job)})
}

// POST /api/experiments/qaoa/hardware — launch the optimized simulator QAOA
// circuit on the governed circuit-run rail. The local QAOA job supplies the
// exact QASM and graph; this route does not run a second optimizer and does
// not bypass QPU admission: the circuit-run path still requires a verified
// spend mandate, declared jurisdiction, fidelity admission, and settlement.
func (s *Server) handleQAOAHardware(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required to launch hardware QAOA", nil)
		return
	}
	prepareOnly := strings.HasSuffix(r.URL.Path, "/prepare")
	if !prepareOnly && s.refuseIfDiskBlocked(w) {
		return
	}
	var req struct {
		SessionID           string   `json:"session_id"`
		SourceJobID         string   `json:"source_job_id"`
		Shots               int      `json:"shots"`
		Seed                int      `json:"seed"`
		BudgetUSD           float64  `json:"budget_usd"`
		Backend             string   `json:"backend"`
		MandateRef          string   `json:"mandate_ref"`
		RunAllowanceID      string   `json:"run_allowance_id,omitempty"`
		Loop                bool     `json:"loop"`
		MaxIterations       int      `json:"max_iterations"`
		GrantChain          []string `json:"grant_chain"`
		InputLabels         []string `json:"input_labels"`
		CallerJurisdictions []string `json:"caller_jurisdictions"`
		CallerExportClass   string   `json:"caller_export_class"`
		ExportReviewed      bool     `json:"export_reviewed"`
		RequestID           string   `json:"request_id"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid hardware QAOA request: %v", err), nil)
		return
	}
	sid, err := s.requireSession(req.SessionID)
	if err != nil {
		WriteAPIError(w, "not_found", err.Error(), nil)
		return
	}
	if err := s.requireDispatchAutonomy(sid); err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
		return
	}
	source, err := s.jobRunner.GetJob(req.SourceJobID)
	if err != nil || source == nil || source.SessionID != sid {
		WriteAPIError(w, "not_found", "source QAOA job not found in this session", nil)
		return
	}
	if source.JobType != "qaoa_run" || source.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		WriteAPIError(w, "bad_request", "source QAOA job must be a completed qaoa_run result", nil)
		return
	}
	var res struct {
		Kind        string  `json:"kind"`
		CircuitQASM string  `json:"circuit_qasm"`
		OptimalCut  int     `json:"optimal_cut"`
		EnergyExact float64 `json:"energy_exact"`
		Layers      int     `json:"layers"`
		Graph       struct {
			Nodes int      `json:"nodes"`
			Edges [][2]int `json:"edges"`
		} `json:"graph"`
	}
	if err := json.Unmarshal(source.ResultJSON, &res); err != nil || res.Kind != "qaoa" || strings.TrimSpace(res.CircuitQASM) == "" {
		WriteAPIError(w, "bad_request", "source job carries no optimized QAOA circuit_qasm", nil)
		return
	}
	if res.Graph.Nodes < 2 || len(res.Graph.Edges) == 0 || res.OptimalCut <= 0 {
		WriteAPIError(w, "bad_request", "source QAOA job carries no executable graph/optimal_cut", nil)
		return
	}
	if req.Shots <= 0 {
		req.Shots = 1024
	}
	if req.Seed <= 0 {
		req.Seed = 7
	}
	if req.BudgetUSD <= 0 {
		req.BudgetUSD = 1.0
	}
	layerCount := res.Layers
	if layerCount < 1 || layerCount > 8 {
		layerCount = 1
	}
	backend := strings.TrimSpace(req.Backend)
	if backend == "" {
		backend = strings.TrimSpace(os.Getenv("KUBONA_IBM_QISKIT_BACKEND"))
	}
	if backend == "" {
		WriteAPIError(w, "bad_request", "backend is required (or set KUBONA_IBM_QISKIT_BACKEND)", nil)
		return
	}
	p := jobs.HardwareExperimentParams{
		Kind: "qaoa_hardware", SourceJobID: req.SourceJobID,
		Provider: "ibm-qiskit", RequestedBackend: backend,
		QASM: res.CircuitQASM, FidelityQASM: res.CircuitQASM,
		OptimalCut: res.OptimalCut, EnergyExact: res.EnergyExact,
		Layers: layerCount,
		Nodes:  res.Graph.Nodes, Edges: res.Graph.Edges,
		Loop: req.Loop, MaxIterations: req.MaxIterations,
		Shots: req.Shots, Seed: req.Seed, MaxCostUSD: req.BudgetUSD,
		MandateRef: req.MandateRef, RunAllowanceID: req.RunAllowanceID, CallerJurisdictions: req.CallerJurisdictions,
		CallerExportClass: req.CallerExportClass, ExportReviewed: req.ExportReviewed,
	}
	binding := jobs.CanonicalHardwareJobBinding("qaoa_hardware", sid, p)
	if prepareOnly {
		writeJSON(w, http.StatusOK, map[string]any{
			"binding": binding,
			"pricing": hardwarePricing(p.MaxCostUSD),
			"spec": map[string]any{
				"kind": "qaoa_hardware", "provider": p.Provider, "requested_backend": p.RequestedBackend,
				"shots": p.Shots, "seed": p.Seed, "max_cost_usd": p.MaxCostUSD, "mandate_required": true,
			},
		})
		return
	}
	if p.MandateRef == "" {
		WriteAPIError(w, "bad_request", "mandate_ref is required: use the prepare flow or sign the parent binding first", map[string]any{
			"binding": binding,
		})
		return
	}
	idem, iref := s.idemBegin(sid, req.RequestID, map[string]any{
		"session_id": sid, "source_job_id": req.SourceJobID, "backend": backend,
		"shots": req.Shots, "seed": req.Seed, "budget_usd": req.BudgetUSD,
		"mandate_ref": req.MandateRef, "jurisdictions": req.CallerJurisdictions,
	}, idemRailJob)
	if iref != nil {
		iref.write(w)
		return
	}
	if idem.replay {
		s.idemReplay(w, idem)
		return
	}
	job, err := s.jobRunner.SubmitJob(sid, "qaoa_hardware", p)
	if err != nil {
		_, status := classifyJobSubmitError(err)
		s.idemFinishError(w, idem, status, err.Error())
		return
	}
	s.idemFinishJSON(w, idem, http.StatusCreated, map[string]any{"job": s.submittedJobView(job)})
}

// hardwarePricing is a reviewed rate-card preview. It is deliberately not a
// meter: the signed parent cap is still the spend authority, and the vendor's
// measured usage is still the settlement source.
func hardwarePricing(capUSD float64) map[string]any {
	r, ok := rates.QPUPrice("ibm-qiskit")
	if !ok {
		return map[string]any{
			"available": false,
			"reason":    "no reviewed QPU rate-card row for ibm-qiskit",
		}
	}
	return map[string]any{
		"available":        true,
		"provider":         r.Provider,
		"plan":             r.Plan,
		"pricing_type":     r.PricingType,
		"per_second_usd":   r.PerSecondUSD,
		"minimum_usd":      r.MinimumUSD,
		"estimated_usd":    0.0,
		"operator_cap_usd": capUSD,
		"source":           r.Source,
		"retrieved_at":     r.RetrievedAt,
		"note":             r.Notes,
	}
}

// hardwareVQEIntent is the shared request shape for prepare and launch.
// Prepare returns the parent mandate binding; launch requires the resulting
// mandate_ref. Both load only a local source job in the same session.
type hardwareVQEIntent struct {
	SessionID            string    `json:"session_id"`
	SourceJobID          string    `json:"source_job_id"`
	Shots                int       `json:"shots"`
	Seed                 int       `json:"seed"`
	BudgetUSD            float64   `json:"budget_usd"`
	Backend              string    `json:"backend"`
	MandateRef           string    `json:"mandate_ref"`
	RunAllowanceID       string    `json:"run_allowance_id,omitempty"`
	Loop                 bool      `json:"loop"`
	MaxIterations        int       `json:"max_iterations"`
	Mitigation           string    `json:"mitigation"`
	MitigationScales     []float64 `json:"mitigation_scales"`
	Extrapolator         string    `json:"extrapolator,omitempty"`
	CDRTrainingCircuits  int       `json:"cdr_training_circuits,omitempty"`
	CDRMode              string    `json:"cdr_mode,omitempty"`
	AnsatzFamily         string    `json:"ansatz_family,omitempty"`
	LiveReadoutCal       bool      `json:"live_readout_cal,omitempty"`
	SymmetryVerification bool      `json:"symmetry_verification,omitempty"`
	TargetShots          []int     `json:"target_shots,omitempty"`
	QWCGrouping          *bool     `json:"qwc_grouping,omitempty"`
	EnforcePowerGate     *bool     `json:"enforce_power_gate,omitempty"`
	CallerJurisdictions  []string  `json:"caller_jurisdictions"`
	CallerExportClass    string    `json:"caller_export_class"`
	ExportReviewed       bool      `json:"export_reviewed"`
	RequestID            string    `json:"request_id"`
}

// hardwareVQEParamsFromSource builds the one canonical parent spec from a
// completed local VQE job (H2, active-space LiH/BeH2). It never executes anything.
func (s *Server) hardwareVQEParamsFromSource(req hardwareVQEIntent) (jobs.HardwareExperimentParams, error) {
	var p jobs.HardwareExperimentParams
	source, err := s.jobRunner.GetJob(req.SourceJobID)
	if err != nil || source == nil || source.SessionID != req.SessionID {
		return p, fmt.Errorf("source VQE job not found in this session")
	}
	if source.JobType != "vqe_run" || source.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		return p, fmt.Errorf("source VQE job must be a completed vqe_run result")
	}
	var res struct {
		Kind              string             `json:"kind"`
		Success           bool               `json:"success"`
		Hardware          bool               `json:"hardware"`
		Molecule          string             `json:"molecule"`
		BondDistance      float64            `json:"bond_distance"`
		Layers            int                `json:"layers"`
		FCIExactEnergy    float64            `json:"fci_exact_energy"`
		ConstantEnergy    float64            `json:"constant_energy"`
		Theta             []float64          `json:"theta"`
		PauliCoefficients map[string]float64 `json:"pauli_coefficients"`
		AnsatzQASM        string             `json:"ansatz_qasm"`
		AnsatzQPY         string             `json:"ansatz_qpy"`
		ActiveSpace       struct {
			FullSpace bool `json:"full_space"`
		} `json:"active_space"`
	}
	if err := json.Unmarshal(source.ResultJSON, &res); err != nil ||
		!res.Success || res.Kind != "vqe" || res.Hardware ||
		(res.ActiveSpace.FullSpace) ||
		(strings.ToUpper(res.Molecule) != "H2" && strings.ToUpper(res.Molecule) != "LIH" && strings.ToUpper(res.Molecule) != "BEH2" && strings.ToUpper(res.Molecule) != "H2O") ||
		len(res.Theta) == 0 || len(res.PauliCoefficients) == 0 ||
		strings.TrimSpace(res.AnsatzQASM) == "" {
		return p, fmt.Errorf("source job carries no local VQE optimizer state and ansatz_qasm")
	}
	if req.Shots <= 0 {
		req.Shots = 1024
	}
	if req.Seed <= 0 {
		req.Seed = 7
	}
	if req.BudgetUSD <= 0 {
		req.BudgetUSD = 1.0
	}
	layerCount := res.Layers
	if layerCount < 1 || layerCount > 8 {
		layerCount = 1
	}
	backend := strings.TrimSpace(req.Backend)
	if backend == "" {
		backend = strings.TrimSpace(os.Getenv("KUBONA_IBM_QISKIT_BACKEND"))
	}
	if backend == "" {
		return p, fmt.Errorf("backend is required (or set KUBONA_IBM_QISKIT_BACKEND)")
	}
	p = jobs.HardwareExperimentParams{
		Kind: "vqe_hardware", SourceJobID: req.SourceJobID, Molecule: res.Molecule,
		BondDistance: res.BondDistance,
		Layers:       layerCount, Shots: req.Shots, Seed: req.Seed,
		Theta: res.Theta, PauliCoefficients: res.PauliCoefficients,
		FCIExactEnergy: res.FCIExactEnergy, ConstantEnergy: res.ConstantEnergy,
		Provider: "ibm-qiskit", QASM: res.AnsatzQASM,
		Mitigation: req.Mitigation, MitigationScales: req.MitigationScales,
		Extrapolator:         req.Extrapolator,
		CDRTrainingCircuits:  req.CDRTrainingCircuits,
		CDRMode:              req.CDRMode,
		AnsatzFamily:         req.AnsatzFamily,
		LiveReadoutCal:       req.LiveReadoutCal,
		SymmetryVerification: req.SymmetryVerification,
		TargetShots:          req.TargetShots,
		QWCGrouping:          req.QWCGrouping,
		EnforcePowerGate:     req.EnforcePowerGate,
		Loop:                 req.Loop, MaxIterations: req.MaxIterations, AnsatzQPY: res.AnsatzQPY,
		RequestedBackend: backend, FidelityQASM: res.AnsatzQASM,
		MaxCostUSD: req.BudgetUSD, MandateRef: req.MandateRef, RunAllowanceID: req.RunAllowanceID,
		CallerJurisdictions: req.CallerJurisdictions,
		CallerExportClass:   req.CallerExportClass, ExportReviewed: req.ExportReviewed,
	}
	return p, nil
}

// POST /api/experiments/vqe/hardware/prepare — return the canonical parent
// mandate binding for a local active-space/H2 VQE source. No spend, no job, no dispatch.
func (s *Server) handlePrepareHardwareVQE(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required to prepare hardware VQE", nil)
		return
	}
	var req hardwareVQEIntent
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid hardware VQE request: %v", err), nil)
		return
	}
	sid, err := s.requireSession(req.SessionID)
	if err != nil {
		WriteAPIError(w, "not_found", err.Error(), nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
		return
	}
	req.SessionID = sid
	p, err := s.hardwareVQEParamsFromSource(req)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"binding": jobs.CanonicalHardwareExperimentBinding(sid, p),
		"pricing": hardwarePricing(p.MaxCostUSD),
		"spec": map[string]any{
			"molecule": p.Molecule, "provider": p.Provider,
			"requested_backend": p.RequestedBackend, "shots": p.Shots, "seed": p.Seed,
			"max_cost_usd": p.MaxCostUSD, "mandate_required": true,
		},
	})
}

// POST /api/experiments/vqe/hardware — execute a locally optimized active-space/H2 VQE
// ansatz on a real QPU as one parent batch. The source local job supplies the
// optimizer state and ansatz QASM; the Go parent owns the experiment mandate,
// reservation, vendor batch, settlement, and claim evidence.
func (s *Server) handleHardwareVQE(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required to launch hardware VQE", nil)
		return
	}
	if s.refuseIfDiskBlocked(w) {
		return
	}
	var req hardwareVQEIntent
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid hardware VQE request: %v", err), nil)
		return
	}
	sid, err := s.requireSession(req.SessionID)
	if err != nil {
		WriteAPIError(w, "not_found", err.Error(), nil)
		return
	}
	if err := s.requireDispatchAutonomy(sid); err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
		return
	}
	req.SessionID = sid
	p, err := s.hardwareVQEParamsFromSource(req)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	if p.MandateRef == "" {
		WriteAPIError(w, "bad_request", "mandate_ref is required: prepare the parent binding, sign it, then launch", map[string]any{
			"binding": jobs.CanonicalHardwareExperimentBinding(sid, p),
		})
		return
	}
	idem, iref := s.idemBegin(sid, req.RequestID, map[string]any{
		"session_id": sid, "source_job_id": req.SourceJobID, "backend": p.RequestedBackend,
		"shots": p.Shots, "seed": p.Seed, "budget_usd": p.MaxCostUSD,
		"mandate_ref": p.MandateRef, "jurisdictions": p.CallerJurisdictions,
	}, idemRailJob)
	if iref != nil {
		iref.write(w)
		return
	}
	if idem.replay {
		s.idemReplay(w, idem)
		return
	}
	job, err := s.jobRunner.SubmitJob(sid, "hardware_experiment", p)
	if err != nil {
		_, status := classifyJobSubmitError(err)
		s.idemFinishError(w, idem, status, err.Error())
		return
	}
	s.idemFinishJSON(w, idem, http.StatusCreated, map[string]any{"job": s.submittedJobView(job)})
}

// spinChainHardwareIntent is shared by prepare and launch.
type spinChainHardwareIntent struct {
	SessionID           string    `json:"session_id"`
	SourceJobID         string    `json:"source_job_id"`
	Shots               int       `json:"shots"`
	Seed                int       `json:"seed"`
	BudgetUSD           float64   `json:"budget_usd"`
	Backend             string    `json:"backend"`
	MandateRef          string    `json:"mandate_ref"`
	RunAllowanceID      string    `json:"run_allowance_id,omitempty"`
	TargetError         float64   `json:"target_error"`
	Mitigation          string    `json:"mitigation,omitempty"`
	MitigationScales    []float64 `json:"mitigation_scales,omitempty"`
	Extrapolator        string    `json:"extrapolator,omitempty"`
	CallerJurisdictions []string  `json:"caller_jurisdictions"`
	CallerExportClass   string    `json:"caller_export_class"`
	ExportReviewed      bool      `json:"export_reviewed"`
	RequestID           string    `json:"request_id"`
}

func (s *Server) spinChainHardwareParamsFromSource(req spinChainHardwareIntent) (jobs.HardwareExperimentParams, error) {
	var p jobs.HardwareExperimentParams
	source, err := s.jobRunner.GetJob(req.SourceJobID)
	if err != nil || source == nil || source.SessionID != req.SessionID {
		return p, fmt.Errorf("source spin-chain job not found in this session")
	}
	if source.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		return p, fmt.Errorf("source spin-chain job must be completed")
	}
	var res struct {
		Kind              string             `json:"kind"`
		Success           bool               `json:"success"`
		Hardware          bool               `json:"hardware"`
		Model             string             `json:"model"`
		NSites            int                `json:"n_sites"`
		Coupling          float64            `json:"coupling"`
		Field             float64            `json:"field"`
		Anisotropy        float64            `json:"anisotropy"`
		Periodic          bool               `json:"periodic"`
		Layers            int                `json:"layers"`
		TargetError       float64            `json:"target_error"`
		StateMode         string             `json:"state_mode"`
		EnergyExact       float64            `json:"energy_exact"`
		AnsatzQASM        string             `json:"ansatz_qasm"`
		PauliCoefficients map[string]float64 `json:"pauli_coefficients"`
	}
	if err := json.Unmarshal(source.ResultJSON, &res); err != nil ||
		source.JobType != "spin_chain" || !res.Success || res.Kind != "spin_chain" || res.Hardware ||
		res.NSites < 2 || res.NSites > 14 ||
		len(res.PauliCoefficients) == 0 || strings.TrimSpace(res.AnsatzQASM) == "" {
		return p, fmt.Errorf("source job carries no local spin-chain ansatz and Pauli coefficients")
	}
	if strings.ToLower(strings.TrimSpace(res.StateMode)) != "vqe" {
		return p, fmt.Errorf("source spin-chain job must be state_mode=vqe; exact-state QASM contains reset and cannot run on hardware")
	}
	if req.Shots <= 0 {
		req.Shots = 1024
	}
	if req.Seed <= 0 {
		req.Seed = 7
	}
	if req.BudgetUSD <= 0 {
		req.BudgetUSD = 1.0
	}
	targetError := req.TargetError
	if targetError == 0 {
		targetError = res.TargetError
	}
	if targetError <= 0 || targetError > 1 {
		targetError = 1e-3
	}
	backend := strings.TrimSpace(req.Backend)
	if backend == "" {
		backend = strings.TrimSpace(os.Getenv("KUBONA_IBM_QISKIT_BACKEND"))
	}
	if backend == "" {
		return p, fmt.Errorf("backend is required (or set KUBONA_IBM_QISKIT_BACKEND)")
	}
	p = jobs.HardwareExperimentParams{
		Kind: "spin_chain_hardware", Model: res.Model, NSites: res.NSites,
		TargetError: targetError, StateMode: res.StateMode, SourceJobID: req.SourceJobID,
		Layers: res.Layers, Shots: req.Shots, Seed: req.Seed,
		QASM: res.AnsatzQASM, FidelityQASM: res.AnsatzQASM,
		PauliCoefficients: res.PauliCoefficients, EnergyExact: res.EnergyExact,
		Provider: "ibm-qiskit", RequestedBackend: backend,
		Mitigation: req.Mitigation, MitigationScales: req.MitigationScales, Extrapolator: req.Extrapolator,
		MaxCostUSD: req.BudgetUSD, MandateRef: req.MandateRef, RunAllowanceID: req.RunAllowanceID,
		CallerJurisdictions: req.CallerJurisdictions,
		CallerExportClass:   req.CallerExportClass, ExportReviewed: req.ExportReviewed,
	}
	return p, nil
}

// POST /api/experiments/spin-chain/hardware/prepare — return the canonical
// parent mandate binding for a local spin-chain source.
func (s *Server) handlePrepareSpinChainHardware(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required to prepare spin-chain hardware", nil)
		return
	}
	var req spinChainHardwareIntent
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid spin-chain hardware request: %v", err), nil)
		return
	}
	sid, err := s.requireSession(req.SessionID)
	if err != nil {
		WriteAPIError(w, "not_found", err.Error(), nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
		return
	}
	req.SessionID = sid
	p, err := s.spinChainHardwareParamsFromSource(req)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"binding": jobs.CanonicalHardwareJobBinding("spin_chain_hardware", sid, p),
		"pricing": hardwarePricing(p.MaxCostUSD),
		"spec": map[string]any{
			"model": p.Model, "n_sites": p.NSites, "provider": p.Provider,
			"requested_backend": p.RequestedBackend, "shots": p.Shots, "seed": p.Seed,
			"max_cost_usd": p.MaxCostUSD, "mandate_required": true,
		},
	})
}

// POST /api/experiments/spin-chain/hardware — run the locally optimized
// spin-chain ansatz on a governed QPU batch. The source job supplies the
// exact anchor, ansatz, and Pauli coefficients; the parent owns mandate,
// fidelity, reservation, batch, usage, and settlement.
func (s *Server) handleSpinChainHardware(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required to launch spin-chain hardware", nil)
		return
	}
	if s.refuseIfDiskBlocked(w) {
		return
	}
	var req spinChainHardwareIntent
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid spin-chain hardware request: %v", err), nil)
		return
	}
	sid, err := s.requireSession(req.SessionID)
	if err != nil {
		WriteAPIError(w, "not_found", err.Error(), nil)
		return
	}
	if err := s.requireDispatchAutonomy(sid); err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
		return
	}
	req.SessionID = sid
	p, err := s.spinChainHardwareParamsFromSource(req)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	if p.MandateRef == "" {
		WriteAPIError(w, "bad_request", "mandate_ref is required: prepare the parent binding, sign it, then launch", map[string]any{
			"binding": jobs.CanonicalHardwareJobBinding("spin_chain_hardware", sid, p),
		})
		return
	}
	idem, iref := s.idemBegin(sid, req.RequestID, map[string]any{
		"session_id": sid, "source_job_id": req.SourceJobID, "backend": p.RequestedBackend,
		"shots": p.Shots, "seed": p.Seed, "budget_usd": p.MaxCostUSD,
		"mandate_ref": p.MandateRef, "target_error": p.TargetError,
		"jurisdictions": req.CallerJurisdictions,
	}, idemRailJob)
	if iref != nil {
		iref.write(w)
		return
	}
	if idem.replay {
		s.idemReplay(w, idem)
		return
	}
	job, err := s.jobRunner.SubmitJob(sid, "spin_chain_hardware", p)
	if err != nil {
		_, status := classifyJobSubmitError(err)
		s.idemFinishError(w, idem, status, err.Error())
		return
	}
	s.idemFinishJSON(w, idem, http.StatusCreated, map[string]any{"job": s.submittedJobView(job)})
}

// hardwarePESIntent is shared by the PES hardware prepare and launch routes.
type hardwarePESIntent struct {
	SessionID           string    `json:"session_id"`
	SourceJobID         string    `json:"source_job_id"`
	Shots               int       `json:"shots"`
	Seed                int       `json:"seed"`
	BudgetUSD           float64   `json:"budget_usd"`
	Backend             string    `json:"backend"`
	MandateRef          string    `json:"mandate_ref"`
	RunAllowanceID      string    `json:"run_allowance_id,omitempty"`
	Mitigation          string    `json:"mitigation"`
	MitigationScales    []float64 `json:"mitigation_scales"`
	Extrapolator        string    `json:"extrapolator,omitempty"`
	CallerJurisdictions []string  `json:"caller_jurisdictions"`
	CallerExportClass   string    `json:"caller_export_class"`
	ExportReviewed      bool      `json:"export_reviewed"`
	RequestID           string    `json:"request_id"`
}

func (s *Server) hardwarePESParamsFromSource(req hardwarePESIntent) (jobs.HardwareExperimentParams, error) {
	var p jobs.HardwareExperimentParams
	source, err := s.jobRunner.GetJob(req.SourceJobID)
	if err != nil || source == nil || source.SessionID != req.SessionID {
		return p, fmt.Errorf("source PES job not found in this session")
	}
	if source.JobType != "vqe_pes" || source.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		return p, fmt.Errorf("source PES job must be a completed vqe_pes result")
	}
	var res struct {
		Kind          string `json:"kind"`
		Success       bool   `json:"success"`
		Hardware      bool   `json:"hardware"`
		Molecule      string `json:"molecule"`
		ResultVersion string `json:"result_version"`
		Points        []struct {
			BondDistance      float64            `json:"bond_distance"`
			AnsatzQASM        string             `json:"ansatz_qasm"`
			Theta             []float64          `json:"theta"`
			PauliCoefficients map[string]float64 `json:"pauli_coefficients"`
			FCIExactEnergy    float64            `json:"fci_exact_energy"`
			ConstantEnergy    float64            `json:"constant_energy"`
		} `json:"points"`
	}
	if err := json.Unmarshal(source.ResultJSON, &res); err != nil || !res.Success ||
		res.Kind != "pes" || res.Hardware || res.ResultVersion != "experiment-result-v1" ||
		len(res.Points) < 2 || len(res.Points) > 12 {
		return p, fmt.Errorf("source PES job carries no 2..12 typed simulator points")
	}
	points := make([]jobs.HardwarePesPoint, 0, len(res.Points))
	for i, point := range res.Points {
		if strings.TrimSpace(point.AnsatzQASM) == "" || len(point.PauliCoefficients) == 0 {
			return p, fmt.Errorf("source PES point %d lacks ansatz_qasm/pauli_coefficients; re-run the PES", i)
		}
		if point.FCIExactEnergy == 0 {
			return p, fmt.Errorf("source PES point %d lacks an FCI anchor", i)
		}
		points = append(points, jobs.HardwarePesPoint{
			BondDistance: point.BondDistance, QASM: point.AnsatzQASM,
			Theta: point.Theta, PauliCoefficients: point.PauliCoefficients,
			FCIExactEnergy: point.FCIExactEnergy, ConstantEnergy: point.ConstantEnergy,
		})
	}
	if req.Shots <= 0 {
		req.Shots = 1024
	}
	if req.Seed <= 0 {
		req.Seed = 7
	}
	if req.BudgetUSD <= 0 {
		req.BudgetUSD = 1.0
	}
	backend := strings.TrimSpace(req.Backend)
	if backend == "" {
		backend = strings.TrimSpace(os.Getenv("KUBONA_IBM_QISKIT_BACKEND"))
	}
	if backend == "" {
		return p, fmt.Errorf("backend is required (or set KUBONA_IBM_QISKIT_BACKEND)")
	}
	p = jobs.HardwareExperimentParams{
		Kind: "hardware_pes", SourceJobID: req.SourceJobID, Molecule: res.Molecule,
		Points: points, Shots: req.Shots, Seed: req.Seed,
		Provider: "ibm-qiskit", RequestedBackend: backend,
		FidelityQASM: points[0].QASM, Mitigation: req.Mitigation,
		MitigationScales: req.MitigationScales, Extrapolator: req.Extrapolator, MaxCostUSD: req.BudgetUSD,
		MandateRef: req.MandateRef, RunAllowanceID: req.RunAllowanceID, CallerJurisdictions: req.CallerJurisdictions,
		CallerExportClass: req.CallerExportClass, ExportReviewed: req.ExportReviewed,
	}
	return p, nil
}

func (s *Server) handlePrepareHardwarePES(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required to prepare hardware PES", nil)
		return
	}
	var req hardwarePESIntent
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid hardware PES request: %v", err), nil)
		return
	}
	sid, err := s.requireSession(req.SessionID)
	if err != nil {
		WriteAPIError(w, "not_found", err.Error(), nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
		return
	}
	req.SessionID = sid
	p, err := s.hardwarePESParamsFromSource(req)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"binding": jobs.CanonicalHardwareJobBinding("hardware_pes", sid, p),
		"pricing": hardwarePricing(p.MaxCostUSD),
		"spec": map[string]any{
			"molecule": p.Molecule, "points": len(p.Points), "provider": p.Provider,
			"requested_backend": p.RequestedBackend, "shots": p.Shots, "seed": p.Seed,
			"max_cost_usd": p.MaxCostUSD, "mandate_required": true,
		},
	})
}

func (s *Server) handleHardwarePES(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required to launch hardware PES", nil)
		return
	}
	if s.refuseIfDiskBlocked(w) {
		return
	}
	var req hardwarePESIntent
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid hardware PES request: %v", err), nil)
		return
	}
	sid, err := s.requireSession(req.SessionID)
	if err != nil {
		WriteAPIError(w, "not_found", err.Error(), nil)
		return
	}
	if err := s.requireDispatchAutonomy(sid); err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
		return
	}
	req.SessionID = sid
	p, err := s.hardwarePESParamsFromSource(req)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	if p.MandateRef == "" {
		WriteAPIError(w, "bad_request", "mandate_ref is required: prepare the parent binding, sign it, then launch", map[string]any{
			"binding": jobs.CanonicalHardwareJobBinding("hardware_pes", sid, p),
		})
		return
	}
	idem, iref := s.idemBegin(sid, req.RequestID, map[string]any{
		"session_id": sid, "source_job_id": req.SourceJobID, "backend": p.RequestedBackend,
		"shots": p.Shots, "seed": p.Seed, "budget_usd": p.MaxCostUSD,
		"mandate_ref": p.MandateRef, "jurisdictions": req.CallerJurisdictions,
	}, idemRailJob)
	if iref != nil {
		iref.write(w)
		return
	}
	if idem.replay {
		s.idemReplay(w, idem)
		return
	}
	job, err := s.jobRunner.SubmitJob(sid, "hardware_pes", p)
	if err != nil {
		_, status := classifyJobSubmitError(err)
		s.idemFinishError(w, idem, status, err.Error())
		return
	}
	s.idemFinishJSON(w, idem, http.StatusCreated, map[string]any{"job": s.submittedJobView(job)})
}
