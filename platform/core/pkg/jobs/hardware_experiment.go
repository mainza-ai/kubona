package jobs

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/chemistryproblem"
	"github.com/mainza-ai/kubona/core/pkg/mandates"
)

// HardwareExperimentParams is the parent experiment submission. The parent
// owns one bounded mandate, one vendor batch, one usage reading, and one
// settlement. Child measurement circuits are prepared by the bridge inside
// that parent execution; they are not independently admitted or settled.
type HardwarePesPoint struct {
	BondDistance      float64            `json:"bond_distance"`
	QASM              string             `json:"qasm"`
	Theta             []float64          `json:"theta,omitempty"`
	PauliCoefficients map[string]float64 `json:"pauli_coefficients"`
	FCIExactEnergy    float64            `json:"fci_exact_energy"`
	ConstantEnergy    float64            `json:"constant_energy"`
}

type HardwareExperimentParams struct {
	Kind                 string             `json:"kind"`
	Points               []HardwarePesPoint `json:"points,omitempty"`
	Molecule             string             `json:"molecule"`
	Model                string             `json:"model"`
	NSites               int                `json:"n_sites"`
	TargetError          float64            `json:"target_error"`
	StateMode            string             `json:"state_mode"`
	SourceJobID          string             `json:"source_job_id"`
	BondDistance         float64            `json:"bond_distance"`
	Layers               int                `json:"layers"`
	Shots                int                `json:"shots"`
	Seed                 int                `json:"seed"`
	Theta                []float64          `json:"theta"`
	PauliCoefficients    map[string]float64 `json:"pauli_coefficients"`
	FCIExactEnergy       float64            `json:"fci_exact_energy"`
	ConstantEnergy       float64            `json:"constant_energy"`
	Provider             string             `json:"provider"`
	RequestedBackend     string             `json:"requested_backend"`
	FidelityQASM         string             `json:"fidelity_qasm"`
	QASM                 string             `json:"qasm"`
	Mitigation           string             `json:"mitigation,omitempty"`
	MitigationScales     []float64          `json:"mitigation_scales,omitempty"`
	Extrapolator         string             `json:"extrapolator,omitempty"`
	CDRTrainingCircuits  int                `json:"cdr_training_circuits,omitempty"`
	CDRMode              string             `json:"cdr_mode,omitempty"`
	AnsatzFamily         string             `json:"ansatz_family,omitempty"`
	LiveReadoutCal       bool               `json:"live_readout_cal,omitempty"`
	SymmetryVerification bool               `json:"symmetry_verification,omitempty"`
	TargetShots          []int              `json:"target_shots,omitempty"`
	QWCGrouping          *bool              `json:"qwc_grouping,omitempty"`
	EnforcePowerGate     *bool              `json:"enforce_power_gate,omitempty"`
	Loop                 bool               `json:"loop,omitempty"`
	MaxIterations        int                `json:"max_iterations,omitempty"`
	AnsatzQPY            string             `json:"ansatz_qpy,omitempty"`
	SQDBatches           int                `json:"sqd_batches,omitempty"`
	SQDMaxSubspaceDim    int                `json:"sqd_max_subspace_dim,omitempty"`
	SQDIterations        int                `json:"sqd_iterations,omitempty"`
	SQDIntegrals         map[string]any     `json:"sqd_integrals,omitempty"`
	SQDBasis             string             `json:"sqd_basis,omitempty"`
	SQDCharge            int                `json:"sqd_charge,omitempty"`
	SQDSpin              int                `json:"sqd_spin,omitempty"`
	SQDAtom              string             `json:"sqd_atom,omitempty"`
	OptimalCut           int                `json:"optimal_cut"`
	EnergyExact          float64            `json:"energy_exact"`
	Nodes                int                `json:"nodes"`
	Edges                [][2]int           `json:"edges"`
	CodeName             string             `json:"code_name,omitempty"`
	N                    int                `json:"n,omitempty"`
	K                    int                `json:"k,omitempty"`
	D                    int                `json:"d,omitempty"`
	Rounds               int                `json:"rounds,omitempty"`
	Decoder              string             `json:"decoder,omitempty"`
	Deferred             bool               `json:"deferred,omitempty"`
	UseSession           bool               `json:"use_session,omitempty"`
	MaxCostUSD           float64            `json:"max_cost_usd"`
	MandateRef           string             `json:"mandate_ref"`
	RunAllowanceID       string             `json:"run_allowance_id,omitempty"`
	CallerJurisdictions  []string           `json:"caller_jurisdictions"`
	CallerExportClass    string             `json:"caller_export_class"`
	ExportReviewed       bool               `json:"export_reviewed"`
}

// CanonicalHardwareExperimentBinding is the byte-stable parent mandate binding.
// It hashes the normalized experiment spec, not an individual child circuit:
// one parent approval covers the whole batch and its aggregate budget.
func CanonicalHardwareExperimentBinding(sessionID string, p HardwareExperimentParams) string {
	return CanonicalHardwareJobBinding("hardware_experiment", sessionID, p)
}

// CanonicalHardwareJobBinding binds either parent experiment type.
func CanonicalHardwareJobBinding(jobType, sessionID string, p HardwareExperimentParams) string {
	spec := struct {
		Molecule             string             `json:"molecule"`
		Points               []HardwarePesPoint `json:"points,omitempty"`
		Model                string             `json:"model"`
		NSites               int                `json:"n_sites"`
		TargetError          float64            `json:"target_error"`
		StateMode            string             `json:"state_mode"`
		SourceJobID          string             `json:"source_job_id"`
		BondDistance         float64            `json:"bond_distance"`
		Layers               int                `json:"layers"`
		Shots                int                `json:"shots"`
		Seed                 int                `json:"seed"`
		Theta                []float64          `json:"theta"`
		PauliCoefficients    map[string]float64 `json:"pauli_coefficients"`
		FCIExactEnergy       float64            `json:"fci_exact_energy"`
		ConstantEnergy       float64            `json:"constant_energy"`
		Provider             string             `json:"provider"`
		RequestedBackend     string             `json:"requested_backend"`
		QASM                 string             `json:"qasm"`
		Mitigation           string             `json:"mitigation,omitempty"`
		MitigationScales     []float64          `json:"mitigation_scales,omitempty"`
		Extrapolator         string             `json:"extrapolator,omitempty"`
		CDRTrainingCircuits  int                `json:"cdr_training_circuits,omitempty"`
		CDRMode              string             `json:"cdr_mode,omitempty"`
		AnsatzFamily         string             `json:"ansatz_family,omitempty"`
		LiveReadoutCal       bool               `json:"live_readout_cal,omitempty"`
		SymmetryVerification bool               `json:"symmetry_verification,omitempty"`
		TargetShots          []int              `json:"target_shots,omitempty"`
		QWCGrouping          *bool              `json:"qwc_grouping,omitempty"`
		EnforcePowerGate     *bool              `json:"enforce_power_gate,omitempty"`
		Loop                 bool               `json:"loop,omitempty"`
		MaxIterations        int                `json:"max_iterations,omitempty"`
		AnsatzQPY            string             `json:"ansatz_qpy,omitempty"`
		SQDBatches           int                `json:"sqd_batches,omitempty"`
		SQDMaxSubspaceDim    int                `json:"sqd_max_subspace_dim,omitempty"`
		SQDIterations        int                `json:"sqd_iterations,omitempty"`
		SQDIntegrals         map[string]any     `json:"sqd_integrals,omitempty"`
		SQDBasis             string             `json:"sqd_basis,omitempty"`
		SQDCharge            int                `json:"sqd_charge,omitempty"`
		SQDSpin              int                `json:"sqd_spin,omitempty"`
		SQDAtom              string             `json:"sqd_atom,omitempty"`
		OptimalCut           int                `json:"optimal_cut"`
		EnergyExact          float64            `json:"energy_exact"`
		Nodes                int                `json:"nodes"`
		Edges                [][2]int           `json:"edges"`
	}{
		Molecule: p.Molecule, Points: p.Points, Model: p.Model, NSites: p.NSites,
		TargetError: p.TargetError, StateMode: p.StateMode, SourceJobID: p.SourceJobID,
		BondDistance: p.BondDistance,
		Layers:       p.Layers, Shots: p.Shots, Seed: p.Seed,
		Theta: p.Theta, PauliCoefficients: p.PauliCoefficients,
		FCIExactEnergy: p.FCIExactEnergy, ConstantEnergy: p.ConstantEnergy, Provider: p.Provider,
		RequestedBackend: p.RequestedBackend, QASM: p.QASM,
		Mitigation: p.Mitigation, MitigationScales: p.MitigationScales,
		Extrapolator:         p.Extrapolator,
		CDRTrainingCircuits:  p.CDRTrainingCircuits,
		CDRMode:              p.CDRMode,
		AnsatzFamily:         p.AnsatzFamily,
		LiveReadoutCal:       p.LiveReadoutCal,
		SymmetryVerification: p.SymmetryVerification,
		TargetShots:          p.TargetShots,
		QWCGrouping:          p.QWCGrouping,
		EnforcePowerGate:     p.EnforcePowerGate,
		Loop:                 p.Loop, MaxIterations: p.MaxIterations, AnsatzQPY: p.AnsatzQPY,
		SQDBatches: p.SQDBatches, SQDMaxSubspaceDim: p.SQDMaxSubspaceDim,
		SQDIterations: p.SQDIterations, SQDIntegrals: p.SQDIntegrals,
		SQDBasis: p.SQDBasis, SQDCharge: p.SQDCharge, SQDSpin: p.SQDSpin, SQDAtom: p.SQDAtom,
		OptimalCut: p.OptimalCut, EnergyExact: p.EnergyExact,
		Nodes: p.Nodes, Edges: p.Edges,
	}
	b, _ := json.Marshal(spec)
	return mandates.CanonicalJobBinding(jobType, sessionID, string(b))
}

// planHardwareExperiment is the money-free validation twin for the hardware
// parent. It requires a real hardware provider/backend, a verified parent
// mandate, declared routing, positive cost, and a fidelity-admitted ansatz.
func (r *Runner) planHardwareExperiment(tenantID, sessionID, jobType string, paramsJSON []byte) (string, float64, error) {
	var p HardwareExperimentParams
	if err := json.Unmarshal(paramsJSON, &p); err != nil {
		return "", 0, fmt.Errorf("invalid hardware_experiment params: %w", err)
	}
	if p.Provider == "" {
		p.Provider = "ibm-qiskit"
	}
	if p.Provider != "ibm-qiskit" {
		return "", 0, fmt.Errorf("hardware_experiment provider %q is unsupported (only ibm-qiskit)", p.Provider)
	}
	switch jobType {
	case "hardware_experiment":
		molUpper := strings.ToUpper(strings.TrimSpace(p.Molecule))
		if molUpper == "" {
			return "", 0, fmt.Errorf("hardware_experiment requires a non-empty molecule label")
		}
		// Unlock N2, custom PySCF molecules, and full-space ADAPT-VQE (IBM-08):
		// any molecule beyond H2 is admitted when it supplies a valid unitary ansatz QASM.
		if molUpper != "H2" && strings.TrimSpace(p.QASM) == "" {
			return "", 0, fmt.Errorf("hardware_experiment for %s requires the optimized active-space ansatz QASM", p.Molecule)
		}
		if molUpper != "H2" && (math.IsNaN(p.FCIExactEnergy) || math.IsInf(p.FCIExactEnergy, 0) || p.FCIExactEnergy == 0) {
			return "", 0, fmt.Errorf("hardware_experiment for %s requires a finite non-zero fci_exact_energy anchor", p.Molecule)
		}
		if strings.Contains(strings.ToLower(p.QASM), "reset") {
			return "", 0, fmt.Errorf("hardware_experiment refuses ansatz QASM containing reset")
		}
		if p.Loop {
			if p.MaxIterations < 1 || p.MaxIterations > 30 {
				return "", 0, fmt.Errorf("hardware loop max_iterations must be in [1,30]")
			}
			if molUpper != "H2" && strings.TrimSpace(p.AnsatzQPY) == "" {
				return "", 0, fmt.Errorf("hardware loop for %s requires ansatz_qpy", p.Molecule)
			}
		}
	case "spin_chain_hardware":
		model := strings.ToLower(strings.TrimSpace(p.Model))
		if model != "tfim" && model != "heisenberg" && model != "xxz" {
			return "", 0, fmt.Errorf("spin_chain_hardware model must be tfim|heisenberg|xxz")
		}
		if p.NSites < 2 || p.NSites > 14 {
			return "", 0, fmt.Errorf("spin_chain_hardware n_sites must be in [2,14]")
		}
		if strings.TrimSpace(p.QASM) == "" {
			return "", 0, fmt.Errorf("spin_chain_hardware requires qasm")
		}
		if strings.Contains(strings.ToLower(p.QASM), "reset") {
			return "", 0, fmt.Errorf("spin_chain_hardware refuses qasm containing reset")
		}
		if len(p.PauliCoefficients) == 0 {
			return "", 0, fmt.Errorf("spin_chain_hardware requires pauli_coefficients")
		}
		if math.IsNaN(p.EnergyExact) || math.IsInf(p.EnergyExact, 0) {
			return "", 0, fmt.Errorf("spin_chain_hardware requires a finite energy_exact")
		}
		if math.IsNaN(p.TargetError) || math.IsInf(p.TargetError, 0) || p.TargetError <= 0 || p.TargetError > 1 {
			return "", 0, fmt.Errorf("spin_chain_hardware target_error must be in (0,1]")
		}
		mode := strings.ToLower(strings.TrimSpace(p.StateMode))
		if mode != "vqe" {
			return "", 0, fmt.Errorf("spin_chain_hardware accepts state_mode='vqe' only; exact-state QASM contains reset and cannot run on hardware")
		}
		for label := range p.PauliCoefficients {
			if len(label) != p.NSites || strings.Trim(label, "IXYZ") != "" {
				return "", 0, fmt.Errorf("spin_chain_hardware Pauli label %q must be length %d over IXYZ", label, p.NSites)
			}
		}
	case "hardware_pes":
		p.Molecule = strings.ToUpper(strings.TrimSpace(p.Molecule))
		if len(p.Points) < 2 || len(p.Points) > 12 {
			return "", 0, fmt.Errorf("hardware_pes requires 2..12 source points")
		}
		if p.Loop {
			return "", 0, fmt.Errorf("hardware_pes cannot run a hardware loop")
		}
		for i, point := range p.Points {
			if strings.TrimSpace(point.QASM) == "" || strings.Contains(strings.ToLower(point.QASM), "reset") {
				return "", 0, fmt.Errorf("hardware_pes point %d requires unitary qasm without reset", i)
			}
			if len(point.PauliCoefficients) == 0 {
				return "", 0, fmt.Errorf("hardware_pes point %d requires pauli_coefficients", i)
			}
			if math.IsNaN(point.FCIExactEnergy) || math.IsInf(point.FCIExactEnergy, 0) || point.FCIExactEnergy == 0 {
				return "", 0, fmt.Errorf("hardware_pes point %d requires a finite non-zero FCI anchor", i)
			}
		}
	case "qaoa_hardware":
		if p.OptimalCut <= 0 || p.Nodes <= 0 || len(p.Edges) == 0 {
			return "", 0, fmt.Errorf("qaoa_hardware requires optimal_cut, nodes, and edges")
		}
		if !p.Loop && strings.TrimSpace(p.QASM) == "" {
			return "", 0, fmt.Errorf("qaoa_hardware requires qasm")
		}
		if p.Loop && (p.MaxIterations < 1 || p.MaxIterations > 30) {
			return "", 0, fmt.Errorf("QAOA hardware loop max_iterations must be in [1,30]")
		}
	case "qec_hardware":
		if strings.TrimSpace(p.CodeName) == "" {
			return "", 0, fmt.Errorf("qec_hardware requires code_name")
		}
		if p.N < 3 || p.K < 1 || p.D < 2 {
			return "", 0, fmt.Errorf("qec_hardware requires valid [[n,k,d]] parameters (n>=3, k>=1, d>=2)")
		}
		if p.Rounds < 1 || p.Rounds > 20 {
			return "", 0, fmt.Errorf("qec_hardware rounds must be in [1,20]")
		}
		if strings.TrimSpace(p.QASM) == "" {
			return "", 0, fmt.Errorf("qec_hardware requires syndrome-extraction qasm")
		}
	default:
		return "", 0, fmt.Errorf("unsupported hardware experiment type %q", jobType)
	}
	if p.RequestedBackend == "" {
		return "", 0, fmt.Errorf("hardware_experiment requires requested_backend")
	}
	if isSimulatorBackend(p.RequestedBackend) {
		return "", 0, fmt.Errorf("hardware_experiment requires a hardware backend; %q is simulator-class", p.RequestedBackend)
	}
	if math.IsNaN(p.MaxCostUSD) || math.IsInf(p.MaxCostUSD, 0) || p.MaxCostUSD <= 0 {
		return "", 0, fmt.Errorf("hardware_experiment requires a positive max_cost_usd")
	}
	if len(p.CallerJurisdictions) == 0 {
		return "", 0, fmt.Errorf("hardware_experiment requires caller_jurisdictions")
	}
	if jobType == "hardware_experiment" && (len(p.Theta) == 0 || len(p.PauliCoefficients) == 0) {
		return "", 0, fmt.Errorf("hardware_experiment requires local theta and pauli_coefficients")
	}
	if p.Mitigation != "" {
		mitUpper := strings.ToUpper(strings.TrimSpace(p.Mitigation))
		switch mitUpper {
		case "ZNE":
			if len(p.MitigationScales) > 0 {
				seen := map[float64]bool{}
				for _, scale := range p.MitigationScales {
					if scale < 1.0 || scale > 15.0 {
						return "", 0, fmt.Errorf("mitigation scale %g must be in [1.0, 15.0]", scale)
					}
					seen[scale] = true
				}
				if len(seen) < 2 {
					return "", 0, fmt.Errorf("mitigation requires at least two distinct scales")
				}
			}
		case "CDR", "VNCDR":
			if jobType != "hardware_experiment" && jobType != "hardware_pes" && jobType != "spin_chain_hardware" {
				return "", 0, fmt.Errorf("%s mitigation is supported for VQE/PES/spin-chain hardware only, not %q", mitUpper, jobType)
			}
			if p.CDRTrainingCircuits != 0 && (p.CDRTrainingCircuits < 6 || p.CDRTrainingCircuits > 32) {
				return "", 0, fmt.Errorf("cdr_training_circuits %d must be in [6, 32]", p.CDRTrainingCircuits)
			}
			if p.CDRMode != "" && p.CDRMode != "global" && p.CDRMode != "per_group" {
				return "", 0, fmt.Errorf("cdr_mode %q must be global or per_group", p.CDRMode)
			}
		case "VD", "EV", "AUTO", "M3", "CVAR":
			if jobType == "qec_hardware" {
				return "", 0, fmt.Errorf("%s mitigation is not applicable to qec_hardware", mitUpper)
			}
		case "PEA", "PEC", "QSE", "SQD":
			if jobType != "hardware_experiment" {
				return "", 0, fmt.Errorf("%s mitigation is supported for hardware_experiment VQE only, not %q", mitUpper, jobType)
			}
			if mitUpper == "SQD" {
				if p.SQDBatches < 0 || p.SQDBatches > 16 {
					return "", 0, fmt.Errorf("sqd_batches %d must be in [0,16] (0 uses default 4)", p.SQDBatches)
				}
				if p.SQDMaxSubspaceDim != 0 && (p.SQDMaxSubspaceDim < 4 || p.SQDMaxSubspaceDim > 2048) {
					return "", 0, fmt.Errorf("sqd_max_subspace_dim %d must be in [4,2048]", p.SQDMaxSubspaceDim)
				}
				if p.SQDIterations != 0 && (p.SQDIterations < 1 || p.SQDIterations > 20) {
					return "", 0, fmt.Errorf("sqd_iterations %d must be in [1,20]", p.SQDIterations)
				}
				if p.SQDBasis != "" {
					basis := strings.ToLower(strings.TrimSpace(p.SQDBasis))
					if !chemistryproblem.BasisAllow[basis] {
						return "", 0, fmt.Errorf("sqd_basis %q is not in the chemistry basis allowlist", p.SQDBasis)
					}
				}
				if p.SQDCharge < -2 || p.SQDCharge > 2 {
					return "", 0, fmt.Errorf("sqd_charge must be in [-2,2]")
				}
				if p.SQDSpin < 0 || p.SQDSpin > 4 {
					return "", 0, fmt.Errorf("sqd_spin must be in [0,4]")
				}
				if len(p.SQDAtom) > 2000 {
					return "", 0, fmt.Errorf("sqd_atom exceeds 2000 characters")
				}
				if len(p.SQDIntegrals) > 0 {
					raw, err := json.Marshal(p.SQDIntegrals)
					if err != nil || len(raw) > 4*1024*1024 {
						return "", 0, fmt.Errorf("sqd_integrals exceeds the 4 MiB bounded integral payload cap")
					}
				}
			}
		default:
			return "", 0, fmt.Errorf("hardware_experiment mitigation %q is unsupported (use ZNE, CDR, VNCDR, VD, EV, M3, CVAR, PEA, PEC, QSE, SQD, or AUTO)", p.Mitigation)
		}
	}
	if len(p.TargetShots) > 0 {
		if len(p.TargetShots) > 16 {
			return "", 0, fmt.Errorf("target_shots length %d exceeds limit 16", len(p.TargetShots))
		}
		for _, s := range p.TargetShots {
			if s < 1024 || s > 131072 {
				return "", 0, fmt.Errorf("target_shots entry %d must be in [1024, 131072]", s)
			}
		}
	}
	if p.Loop && p.Mitigation != "" {
		return "", 0, fmt.Errorf("hardware loop and error mitigation cannot be combined; choose one execution mode")
	}
	if p.FidelityQASM == "" {
		return "", 0, fmt.Errorf("%s requires fidelity_qasm", jobType)
	}
	fidelityScale := 1
	if strings.EqualFold(strings.TrimSpace(p.Mitigation), "ZNE") {
		fidelityScale = 5
		if len(p.MitigationScales) > 0 {
			maxS := 1.0
			for _, s := range p.MitigationScales {
				if s > maxS {
					maxS = s
				}
			}
			fidelityScale = int(maxS + 0.999999)
		}
	}
	if err := r.admitFidelityScaled(sessionID, p.RequestedBackend, p.FidelityQASM, fidelityScale); err != nil {
		return "", 0, err
	}
	if p.RunAllowanceID != "" {
		// C11 parent rail: a signed run allowance can cover a hardware
		// experiment, not only a per-job circuit_run. The atomic draw in
		// reserveAndInsertJobTx remains authoritative.
		cp := circuitRunParams{
			RunAllowanceID:   p.RunAllowanceID,
			MandateRef:       p.MandateRef,
			RequestedBackend: p.RequestedBackend,
			Shots:            p.Shots,
			MaxCostUSD:       p.MaxCostUSD,
		}
		if err := r.planRunAllowance(tenantID, sessionID, jobType, &cp); err != nil {
			return "", 0, err
		}
	} else {
		if p.MandateRef == "" {
			return "", 0, fmt.Errorf("hardware_experiment requires a verified spend-mandate receipt (mandate_ref) or a run_allowance_id")
		}
		if err := r.verifyMandateReceipt(p.MandateRef, tenantID, p.MaxCostUSD,
			CanonicalHardwareJobBinding(jobType, sessionID, p)); err != nil {
			return "", 0, err
		}
	}
	if err := r.tenantStore().CheckSpend(tenantID, p.MaxCostUSD); err != nil {
		return "", 0, err
	}
	if err := r.checkSessionSpend(sessionID, p.MaxCostUSD); err != nil {
		return "", 0, err
	}
	return tenantID, p.MaxCostUSD, nil
}
