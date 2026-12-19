package triage

// Mathematical triage routing (Family 278/275): classifies a molecular
// system as DFT-tractable, DMRG-tractable, or QPU-mandatory, with the
// active-space ceiling at 50 orbitals (both engines agree; the wiki's
// older ≤36 figure is superseded).
//
// Status: ADVISORY engine. No live dispatch path calls Triage today —
// verdicts are computed on demand (tests, explicit callers) and recorded,
// never enforced. Wiring it into pre-QPU admission is a design question,
// not a code gap: submit paths carry QASM/backends, not molecule
// identity or orbital counts, so there is nothing honest to route on yet.
// EstimatedCredits prices the verdict (25/orbital QPU, 2.5 DMRG, 1.0 DFT)
// for the day a caller exists; until then it is specified output.

import (
	"encoding/hex"
	"errors"
	"fmt"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"time"
)

// TriageTarget represents the destination compute substrate
type TriageTarget string

const (
	TargetClassicalDFTHPC     TriageTarget = "CLASSICAL_DFT_HPC"
	TargetClassicalDMRGTensor TriageTarget = "CLASSICAL_DMRG_TENSOR"
	TargetFederatedQuantumQPU TriageTarget = "FEDERATED_QUANTUM_QPU"
)

// MolecularSystemSpec defines chemical and quantum mechanics parameters
type MolecularSystemSpec struct {
	MoleculeID                   string  `json:"molecule_id"`
	Formula                      string  `json:"formula"`
	NumElectrons                 int     `json:"num_electrons"`
	NuclearCharges               []int   `json:"nuclear_charges"`
	IsMultiReference             bool    `json:"is_multi_reference"`
	CoulombContinuum             bool    `json:"coulomb_continuum"`
	EstimatedActiveSpaceOrbitals int     `json:"estimated_active_space_orbitals"`
	HOMOLUMOGap                  float64 `json:"homo_lumo_gap,omitempty"`
	RadicalIndex                 float64 `json:"radical_index,omitempty"`
}

// TriageDecision captures an ADVISORY heuristic hint (not a proof/cost/dispatch verdict).
type TriageDecision struct {
	MoleculeID              string       `json:"molecule_id"`
	Target                  TriageTarget `json:"target"`
	Justification           string       `json:"justification"`
	FamilyID                int          `json:"family_id"`
	AlgorithmRecommendation string       `json:"algorithm_recommendation"`
	RequiresQPU             bool         `json:"requires_qpu"`
	HeuristicClassification string       `json:"heuristic_classification"`
	AdvisoryOnly            bool         `json:"advisory_only"`
	DispatchAuthorized      bool         `json:"dispatch_authorized"`
	Model                   string       `json:"model"`
	EvidenceClass           string       `json:"evidence_class"`
	Disclaimer              string       `json:"disclaimer"`
	DecisionTimestamp       time.Time    `json:"decision_timestamp"`
	ReceiptHash             string       `json:"receipt_hash"`
}

// QuantumTriageEngine is an ADVISORY heuristic v1 helper. It emits no credits
// and no QMA certification and must not gate dispatch or spend.
type QuantumTriageEngine struct {
	ActiveSpaceDMRGCeiling int // Default 50 orbitals
}

const TriageAdvisoryModel = "triage_heuristic_v1_advisory"

func NewQuantumTriageEngine() *QuantumTriageEngine {
	return &QuantumTriageEngine{
		ActiveSpaceDMRGCeiling: 50,
	}
}

// Evaluate returns a heuristic routing hint, clearly labelled advisory-only.
func (e *QuantumTriageEngine) Evaluate(system MolecularSystemSpec) (*TriageDecision, error) {
	if system.MoleculeID == "" {
		return nil, errors.New("molecule_id is required")
	}
	if system.NumElectrons <= 0 {
		return nil, errors.New("num_electrons must be positive")
	}

	decision := &TriageDecision{
		MoleculeID:         system.MoleculeID,
		DecisionTimestamp:  time.Now(),
		AdvisoryOnly:       true,
		DispatchAuthorized: false,
		Model:              TriageAdvisoryModel,
		EvidenceClass:      "heuristic_advisor_v1",
		Disclaimer:         "Heuristic advisor only; not a proof, not a resource/cost estimate, and not used for dispatch. Use the classical challenger ladder and resource/cost gate before choosing a method.",
	}

	isMultiRef := system.IsMultiReference ||
		(system.HOMOLUMOGap > 0.0 && system.HOMOLUMOGap < 0.1) ||
		(system.RadicalIndex >= 0.05)

	if isMultiRef && system.CoulombContinuum {
		if system.EstimatedActiveSpaceOrbitals > e.ActiveSpaceDMRGCeiling {
			decision.Target = TargetFederatedQuantumQPU
			decision.Justification = fmt.Sprintf(
				"Heuristic hint: large estimated active space (%d orbitals > %d); consider subsystem/embedding methods and classical challengers first.",
				system.EstimatedActiveSpaceOrbitals,
				e.ActiveSpaceDMRGCeiling,
			)
			decision.FamilyID = 278
			decision.AlgorithmRecommendation = "Quantum_Subspace_Diagonalization_candidate"
			decision.RequiresQPU = true
			decision.HeuristicClassification = "large_multireference_active_space_hint"
		} else {
			decision.Target = TargetClassicalDMRGTensor
			decision.Justification = fmt.Sprintf(
				"Heuristic hint: multireference signal with estimated active space (%d orbitals <= %d); test classical tensor-network/selected-CI challengers.",
				system.EstimatedActiveSpaceOrbitals,
				e.ActiveSpaceDMRGCeiling,
			)
			decision.FamilyID = 265
			decision.AlgorithmRecommendation = "Classical_Tensor_Network_candidate"
			decision.RequiresQPU = false
			decision.HeuristicClassification = "moderate_multireference_hint"
		}
	} else {
		decision.Target = TargetClassicalDFTHPC
		decision.Justification = "Heuristic hint: no multireference trigger from declared flags/gap/radical index; test a classical mean-field/challenger calculation first."
		decision.FamilyID = 265
		decision.AlgorithmRecommendation = "PySCF_DFT_candidate"
		decision.RequiresQPU = false
		decision.HeuristicClassification = "single_reference_hint"
	}

	// Deterministic advisory digest (not a proof or spend receipt).
	raw := fmt.Sprintf("%s:%s:%d:%s",
		decision.MoleculeID,
		decision.Target,
		decision.FamilyID,
		decision.AlgorithmRecommendation,
	)
	hasher := kcrypto.NewSHA256()
	hasher.Write([]byte(raw))
	decision.ReceiptHash = hex.EncodeToString(hasher.Sum(nil))

	return decision, nil
}
