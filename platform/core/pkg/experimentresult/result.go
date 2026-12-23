// Package experimentresult is the canonical decoder for the versioned
// experiment result envelope emitted by the Python bridge and persisted by
// the Go job runner. It is deliberately dependency-free so jobs, campaign
// folding, export, and tests can share one validation rule.
package experimentresult

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
)

const Version = "experiment-result-v1"

// Receipt is the ledger-backed result receipt attached by the Go job runner.
// It is optional on the bridge result and required only when a caller asks
// whether a stored result is signed.
type Receipt struct {
	Algorithm       string `json:"algorithm"`
	LedgerEntryHash string `json:"ledger_entry_hash"`
	ResultSHA256    string `json:"result_sha256"`
	SignerPubKey    string `json:"signer_pubkey,omitempty"`
	Signature       string `json:"signature,omitempty"`
	Signed          bool   `json:"signed"`
	HashVersion     int    `json:"hash_version,omitempty"`
	SignatureDomain string `json:"signature_domain,omitempty"`
}

// Limitations accepts both shapes emitted by the bridge: the legacy free-text
// limitation string (most result kinds) and the newer list of limitations
// (BioAlign). It fails closed on any other JSON type.
type Limitations []string

func (l *Limitations) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*l = nil
		return nil
	}
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*l = []string{single}
		return nil
	}
	var list []string
	if err := json.Unmarshal(data, &list); err != nil {
		return fmt.Errorf("limitations must be a string or an array of strings")
	}
	*l = list
	return nil
}

func (l Limitations) MarshalJSON() ([]byte, error) {
	return json.Marshal([]string(l))
}

// Result is the shared envelope. Numeric pointers preserve the difference
// between "absent" and a measured zero.
type Result struct {
	ResultVersion               string            `json:"result_version"`
	Success                     bool              `json:"success"`
	Kind                        string            `json:"kind"`
	Molecule                    string            `json:"molecule,omitempty"`
	Generic                     *bool             `json:"generic,omitempty"`
	Atom                        string            `json:"atom,omitempty"`
	Basis                       string            `json:"basis,omitempty"`
	Charge                      *int              `json:"charge,omitempty"`
	Spin                        *int              `json:"spin,omitempty"`
	Model                       string            `json:"model,omitempty"`
	NSites                      int               `json:"n_sites,omitempty"`
	Energy                      *float64          `json:"energy,omitempty"`
	EnergyExact                 *float64          `json:"energy_exact,omitempty"`
	FCIExactEnergy              *float64          `json:"fci_exact_energy,omitempty"`
	ActiveSpaceFCIEnergy        *float64          `json:"active_space_fci_energy,omitempty"`
	AnchorMode                  string            `json:"anchor_mode,omitempty"`
	Uncertainty                 *float64          `json:"uncertainty,omitempty"`
	DeltaMHa                    *float64          `json:"delta_mha,omitempty"`
	OptimalCut                  *int              `json:"optimal_cut,omitempty"`
	MeasuredCut                 *float64          `json:"measured_cut,omitempty"`
	GroundEnergy                *float64          `json:"ground_energy,omitempty"`
	ExcitedEnergy               *float64          `json:"excited_energy,omitempty"`
	Gap                         *float64          `json:"gap,omitempty"`
	ReactionEnergy              *float64          `json:"reaction_energy,omitempty"`
	ReactionExact               *float64          `json:"reaction_energy_exact,omitempty"`
	Methods                     []map[string]any  `json:"methods,omitempty"`
	SucceededMethods            []string          `json:"succeeded_methods,omitempty"`
	PrimaryMethod               string            `json:"primary_method,omitempty"`
	PrimaryEnergy               *float64          `json:"primary_energy_hartree,omitempty"`
	PrimaryEnergyKind           string            `json:"primary_energy_kind,omitempty"`
	Diagnostics                 map[string]any    `json:"diagnostics,omitempty"`
	Candidates                  []map[string]any  `json:"candidates,omitempty"`
	Recommended                 map[string]any    `json:"recommended,omitempty"`
	SuggestedActiveSpace        map[string]any    `json:"suggested_active_space,omitempty"`
	ActiveSpacePolicy           map[string]any    `json:"active_space_policy,omitempty"`
	CandidateCount              *int              `json:"candidate_count,omitempty"`
	Sites                       *int              `json:"sites,omitempty"`
	InteractingChargeGapHartree *float64          `json:"interacting_charge_gap_hartree,omitempty"`
	N                           *int              `json:"n,omitempty"`
	K                           *int              `json:"k,omitempty"`
	D                           *int              `json:"d,omitempty"`
	DKind                       string            `json:"d_kind,omitempty"`
	FOM                         *float64          `json:"fom,omitempty"`
	LER                         *float64          `json:"ler,omitempty"`
	Shots                       *int              `json:"shots,omitempty"`
	Measured                    *bool             `json:"measured,omitempty"`
	Hardware                    *bool             `json:"hardware,omitempty"`
	HardwareJobID               string            `json:"hardware_job_id,omitempty"`
	HardwareJobIDs              []string          `json:"hardware_job_ids,omitempty"`
	Claimable                   *bool             `json:"claimable,omitempty"`
	Times                       []map[string]any  `json:"times,omitempty"`
	Points                      []map[string]any  `json:"points,omitempty"`
	Mode                        string            `json:"mode,omitempty"`
	Hits                        []map[string]any  `json:"hits,omitempty"`
	Algorithm                   map[string]any    `json:"algorithm,omitempty"`
	EvidenceClass               string            `json:"evidence_class,omitempty"`
	ExperimentalValidation      string            `json:"experimental_validation,omitempty"`
	EpistemicNote               string            `json:"epistemic_note,omitempty"`
	InputSHA256                 string            `json:"input_sha256,omitempty"`
	Limitations                 Limitations       `json:"limitations,omitempty"`
	DiscoveryClaim              *bool             `json:"discovery_claim,omitempty"`
	ProvenanceSchema            string            `json:"provenance_schema,omitempty"`
	ProblemSchema               string            `json:"problem_schema,omitempty"`
	ProblemHash                 string            `json:"problem_hash,omitempty"`
	ActiveSpacePolicyHash       string            `json:"active_space_policy_hash,omitempty"`
	EnvironmentHash             string            `json:"environment_hash,omitempty"`
	ArtifactManifestHash        string            `json:"artifact_manifest_hash,omitempty"`
	ArtifactManifest            []map[string]any  `json:"artifact_manifest,omitempty"`
	Environment                 map[string]any    `json:"environment,omitempty"`
	Units                       map[string]string `json:"units,omitempty"`
	Provenance                  map[string]any    `json:"provenance,omitempty"`
	DeterministicResultSHA      string            `json:"deterministic_result_sha256,omitempty"`
	Receipt                     *Receipt          `json:"result_receipt,omitempty"`

	raw map[string]json.RawMessage
}

// Decode validates the version, job-kind match, and the fields a citable
// result must carry. It rejects success=false: failed jobs are represented by
// the job row, not promoted into a result projection.
func Decode(jobType string, data []byte) (*Result, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("experiment result is empty")
	}
	var r Result
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("experiment result is not valid JSON: %w", err)
	}
	if err := json.Unmarshal(data, &r.raw); err != nil {
		return nil, fmt.Errorf("experiment result is not an object: %w", err)
	}
	if r.ResultVersion != Version {
		return nil, fmt.Errorf("experiment result_version %q is not %s: refusing untyped result", r.ResultVersion, Version)
	}
	if !r.Success {
		return nil, fmt.Errorf("experiment result reports success=false: refusing a citable result")
	}
	kind := strings.ToLower(strings.TrimSpace(r.Kind))
	if kind == "" {
		return nil, fmt.Errorf("experiment result has no kind")
	}
	if !kindMatchesJobType(jobType, kind) {
		return nil, fmt.Errorf("experiment result kind %q does not match job type %q", r.Kind, jobType)
	}
	r.Kind = kind
	for name, value := range map[string]*float64{
		"energy": r.Energy, "energy_exact": r.EnergyExact,
		"fci_exact_energy": r.FCIExactEnergy, "active_space_fci_energy": r.ActiveSpaceFCIEnergy,
		"uncertainty": r.Uncertainty,
		"delta_mha":   r.DeltaMHa, "measured_cut": r.MeasuredCut,
		"ground_energy": r.GroundEnergy, "excited_energy": r.ExcitedEnergy,
		"gap": r.Gap, "reaction_energy": r.ReactionEnergy,
		"reaction_energy_exact": r.ReactionExact,
	} {
		if value != nil && !finite(*value) {
			return nil, fmt.Errorf("experiment result %s is not finite", name)
		}
	}
	if r.Uncertainty != nil && *r.Uncertainty < 0 {
		return nil, fmt.Errorf("experiment result uncertainty must be non-negative")
	}
	if err := validateChemistryProvenance(&r); err != nil {
		return nil, err
	}
	if err := validateVariant(kind, &r); err != nil {
		return nil, err
	}
	if r.Receipt != nil {
		if r.Receipt.Algorithm != "" && r.Receipt.Algorithm != "ed25519" {
			return nil, fmt.Errorf("result receipt algorithm %q is unsupported", r.Receipt.Algorithm)
		}
		if r.Receipt.LedgerEntryHash == "" || r.Receipt.ResultSHA256 == "" {
			return nil, fmt.Errorf("result receipt is missing its ledger/result hash")
		}
		if r.Receipt.Signed && r.Receipt.Signature == "" {
			return nil, fmt.Errorf("result receipt claims signed=true without a signature")
		}
	}
	return &r, nil
}

// ReceiptFromJSON extracts a receipt without requiring a full valid result.
// Used by campaign fold after the job boundary already validated the result.
func ReceiptFromJSON(data []byte) *Receipt {
	var envelope struct {
		Receipt *Receipt `json:"result_receipt"`
	}
	if len(data) == 0 || json.Unmarshal(data, &envelope) != nil {
		return nil
	}
	return envelope.Receipt
}

// ExpectedJobKinds returns a copy of the canonical jobType -> result kind mapping.
func ExpectedJobKinds() map[string][]string {
	return map[string][]string{
		"vqe_run":                {"vqe"},
		"vqe_repeats":            {"vqe_repeats"},
		"geometry_optimization":  {"geometry_optimization"},
		"vqe_pes":                {"pes"},
		"qaoa_run":               {"qaoa"},
		"excited_state":          {"excited_state"},
		"reaction":               {"reaction"},
		"spin_chain":             {"spin_chain"},
		"thermodynamic_limit":    {"thermodynamic_limit"},
		"conjecture_run":         {"conjecture"},
		"lattice_dynamics":       {"lattice_dynamics"},
		"hardware_experiment":    {"vqe_hardware", "vqe_hardware_loop"},
		"hardware_pes":           {"hardware_pes"},
		"qaoa_hardware":          {"qaoa_hardware", "qaoa_hardware_loop"},
		"spin_chain_hardware":    {"spin_chain_hardware"},
		"krylov_json":            {"krylov"},
		"mitigate_json":          {"mitigate"},
		"qec_code_eval":          {"qec_code_eval"},
		"qec_distance":           {"qec_distance", "qec_code_eval"},
		"qec_memory_sim":         {"qec_memory_sim"},
		"qec_campaign_b":         {"qec_campaign_b"},
		"qec_campaign_a":         {"qec_campaign_a"},
		"qec_magic_state_search": {"qec_magic_state_search"},
		"classical_challenger":   {"classical_challenger"},
		"chemistry_active_space": {"chemistry_active_space"},
		"periodic_band_gap":      {"periodic_band_gap"},
		"sqd_offline":            {"sqd_offline"},
		"bio_align":              {"bio_align"},
	}
}

func kindMatchesJobType(jobType, kind string) bool {
	expected := ExpectedJobKinds()
	kinds, ok := expected[jobType]
	if !ok {
		// Non-experiment jobs are handled by their own RPC shapes.
		return true
	}
	for _, candidate := range kinds {
		if kind == candidate {
			return true
		}
	}
	return false
}

func validateVariant(kind string, r *Result) error {
	require := func(name string, value *float64) error {
		if value == nil {
			return fmt.Errorf("experiment result kind %q requires finite %s", kind, name)
		}
		return nil
	}
	switch kind {
	case "vqe", "geometry_optimization", "vqe_repeats":
		if err := require("energy", r.Energy); err != nil {
			return err
		}
		// W4-05 / W3-05: 9..14 spatial-orbital active-space VQE (e.g. N2/CO CAS(4,4))
		// uses exact active-space CASCI as its classical anchor when full-molecule
		// FCI exceeds local memory.
		if strings.EqualFold(strings.TrimSpace(r.AnchorMode), "casci_active_space") {
			if err := require("active_space_fci_energy", r.ActiveSpaceFCIEnergy); err != nil {
				return err
			}
		} else {
			if err := require("fci_exact_energy", r.FCIExactEnergy); err != nil {
				return err
			}
		}
	case "pes":
		var points []map[string]json.RawMessage
		raw, ok := r.raw["points"]
		if !ok || json.Unmarshal(raw, &points) != nil || len(points) == 0 {
			return fmt.Errorf("experiment result kind %q requires non-empty points", kind)
		}
		for i, point := range points {
			energy, ok := point["energy"]
			if !ok {
				return fmt.Errorf("PES point %d is missing energy", i)
			}
			var eNumber float64
			if json.Unmarshal(energy, &eNumber) != nil || !finite(eNumber) {
				return fmt.Errorf("PES point %d energy is not finite", i)
			}
			hasFCI := false
			if value, ok := point["fci_exact_energy"]; ok && string(value) != "null" {
				var number float64
				if json.Unmarshal(value, &number) != nil || !finite(number) {
					return fmt.Errorf("PES point %d fci_exact_energy is not finite", i)
				}
				hasFCI = true
			}
			if !hasFCI {
				value, ok := point["active_space_fci_energy"]
				if !ok {
					return fmt.Errorf("PES point %d is missing fci_exact_energy or active_space_fci_energy", i)
				}
				var number float64
				if json.Unmarshal(value, &number) != nil || !finite(number) {
					return fmt.Errorf("PES point %d active_space_fci_energy is not finite", i)
				}
			}
		}
	case "qaoa":
		if err := require("energy", r.Energy); err != nil {
			return err
		}
		if r.OptimalCut == nil || *r.OptimalCut <= 0 {
			return fmt.Errorf("experiment result kind %q requires positive optimal_cut", kind)
		}
	case "excited_state":
		for name, value := range map[string]*float64{
			"ground_energy": r.GroundEnergy, "excited_energy": r.ExcitedEnergy, "gap": r.Gap,
		} {
			if err := require(name, value); err != nil {
				return err
			}
		}
	case "reaction":
		if err := require("reaction_energy", r.ReactionEnergy); err != nil {
			return err
		}
		if err := require("reaction_energy_exact", r.ReactionExact); err != nil {
			return err
		}
	case "spin_chain":
		if err := require("energy", r.Energy); err != nil {
			return err
		}
		if err := require("energy_exact", r.EnergyExact); err != nil {
			return err
		}
	case "spin_chain_hardware":
		if err := require("energy", r.Energy); err != nil {
			return err
		}
		if err := require("energy_exact", r.EnergyExact); err != nil {
			return err
		}
		if r.Hardware == nil || !*r.Hardware {
			return fmt.Errorf("experiment result kind %q must be hardware=true", kind)
		}
		if strings.TrimSpace(r.HardwareJobID) == "" {
			return fmt.Errorf("experiment result kind %q requires hardware_job_id", kind)
		}
	case "hardware_pes":
		if len(r.Points) < 2 || len(r.Points) > 12 {
			return fmt.Errorf("experiment result kind %q requires 2..12 points", kind)
		}
		if r.Hardware == nil || !*r.Hardware {
			return fmt.Errorf("experiment result kind %q must be hardware=true", kind)
		}
		if strings.TrimSpace(r.HardwareJobID) == "" {
			return fmt.Errorf("experiment result kind %q requires hardware_job_id", kind)
		}
		for i, point := range r.Points {
			for _, key := range []string{"energy", "fci_exact_energy"} {
				value, ok := point[key]
				if !ok {
					return fmt.Errorf("hardware PES point %d is missing %s", i, key)
				}
				number, ok := value.(float64)
				if !ok || !finite(number) {
					return fmt.Errorf("hardware PES point %d %s is not finite", i, key)
				}
			}
		}
	case "qaoa_hardware", "qaoa_hardware_loop":
		if r.MeasuredCut == nil && r.Energy == nil {
			return fmt.Errorf("experiment result kind %q requires measured_cut/energy", kind)
		}
		if r.OptimalCut == nil || *r.OptimalCut <= 0 {
			return fmt.Errorf("experiment result kind %q requires positive optimal_cut", kind)
		}
		if r.Hardware == nil || !*r.Hardware {
			return fmt.Errorf("experiment result kind %q must be hardware=true", kind)
		}
		if strings.TrimSpace(r.HardwareJobID) == "" && len(r.HardwareJobIDs) == 0 {
			return fmt.Errorf("experiment result kind %q requires hardware_job_id", kind)
		}
	case "vqe_hardware", "vqe_hardware_loop":
		if err := require("energy", r.Energy); err != nil {
			return err
		}
		if err := require("fci_exact_energy", r.FCIExactEnergy); err != nil {
			return err
		}
		if r.Hardware == nil || !*r.Hardware {
			return fmt.Errorf("experiment result kind %q must be hardware=true", kind)
		}
		if strings.TrimSpace(r.HardwareJobID) == "" && len(r.HardwareJobIDs) == 0 {
			return fmt.Errorf("experiment result kind %q requires a vendor hardware job id", kind)
		}
	case "thermodynamic_limit":
		var points []map[string]json.RawMessage
		raw, ok := r.raw["finite_size"]
		if !ok || json.Unmarshal(raw, &points) != nil || len(points) < 2 {
			return fmt.Errorf("experiment result kind %q requires at least two finite_size points", kind)
		}
		for i, point := range points {
			for _, key := range []string{"n_sites", "energy", "energy_per_site"} {
				value, ok := point[key]
				if !ok {
					return fmt.Errorf("thermodynamic point %d is missing %s", i, key)
				}
				var number float64
				if json.Unmarshal(value, &number) != nil || !finite(number) {
					return fmt.Errorf("thermodynamic point %d %s is not finite", i, key)
				}
			}
		}
	case "lattice_dynamics":
		if len(r.Times) == 0 {
			return fmt.Errorf("experiment result kind %q requires a non-empty times trajectory", kind)
		}
		for i, point := range r.Times {
			for _, key := range []string{"t", "energy"} {
				value, ok := point[key]
				if !ok {
					return fmt.Errorf("lattice time point %d is missing %s", i, key)
				}
				number, ok := value.(float64)
				if !ok || !finite(number) {
					return fmt.Errorf("lattice time point %d %s is not finite", i, key)
				}
				if key == "t" && number < 0 {
					return fmt.Errorf("lattice time point %d t is negative", i)
				}
			}
		}
	case "conjecture":
		if r.CandidateCount == nil || *r.CandidateCount < 0 {
			return fmt.Errorf("experiment result kind %q requires candidate_count", kind)
		}
	case "qec_code_eval", "qec_distance":
		if r.N == nil || *r.N <= 0 {
			return fmt.Errorf("experiment result kind %q requires positive n", kind)
		}
		if r.K == nil || *r.K < 0 {
			return fmt.Errorf("experiment result kind %q requires non-negative k", kind)
		}
		if r.DKind != "proved" && r.DKind != "upper_bound" {
			return fmt.Errorf("experiment result kind %q requires d_kind 'proved' or 'upper_bound', got %q", kind, r.DKind)
		}
		if r.FOM != nil && !finite(*r.FOM) {
			return fmt.Errorf("experiment result kind %q fom is not finite", kind)
		}
	case "qec_memory_sim":
		if r.Shots == nil || *r.Shots <= 0 {
			return fmt.Errorf("experiment result kind %q requires positive shots", kind)
		}
		if r.LER == nil || !finite(*r.LER) || *r.LER < 0 || *r.LER > 1 {
			return fmt.Errorf("experiment result kind %q requires finite ler in [0,1]", kind)
		}
	case "krylov":
		// The typed Krylov RPC owns its own required fields; the versioned
		// experiment JSON path only needs the kind envelope.
	case "mitigate":
		// Mitigation receipts are validated by the mitigation runner.
	case "classical_challenger":
		if r.ProvenanceSchema == "" {
			return fmt.Errorf("classical_challenger requires the chemistry provenance marker and hashes")
		}
		if len(r.Methods) == 0 || len(r.SucceededMethods) == 0 {
			return fmt.Errorf("classical_challenger requires non-empty methods and succeeded_methods")
		}
		if strings.TrimSpace(r.PrimaryMethod) == "" {
			return fmt.Errorf("classical_challenger requires primary_method")
		}
		if r.PrimaryEnergy == nil || !finite(*r.PrimaryEnergy) {
			return fmt.Errorf("classical_challenger requires finite primary_energy_hartree")
		}
		if strings.TrimSpace(r.PrimaryEnergyKind) == "" {
			return fmt.Errorf("classical_challenger requires primary_energy_kind")
		}
		if r.Claimable != nil && *r.Claimable {
			return fmt.Errorf("classical_challenger must set claimable=false")
		}
		if r.Measured == nil || *r.Measured {
			return fmt.Errorf("classical_challenger must set measured=false")
		}
		if r.Hardware == nil || *r.Hardware {
			return fmt.Errorf("classical_challenger must set hardware=false")
		}
	case "chemistry_active_space":
		if r.ProvenanceSchema == "" {
			return fmt.Errorf("chemistry_active_space requires the chemistry provenance marker and hashes")
		}
		if r.Diagnostics == nil || len(r.Candidates) == 0 || r.Recommended == nil {
			return fmt.Errorf("chemistry_active_space requires diagnostics, candidates, and recommended")
		}
		if strings.TrimSpace(r.ActiveSpacePolicyHash) == "" {
			return fmt.Errorf("chemistry_active_space requires active_space_policy_hash")
		}
		if r.Claimable != nil && *r.Claimable {
			return fmt.Errorf("chemistry_active_space must set claimable=false")
		}
		if r.Measured == nil || *r.Measured {
			return fmt.Errorf("chemistry_active_space must set measured=false")
		}
		if r.Hardware == nil || *r.Hardware {
			return fmt.Errorf("chemistry_active_space must set hardware=false")
		}
	case "periodic_band_gap":
		if r.ProvenanceSchema == "" {
			return fmt.Errorf("periodic_band_gap requires the chemistry provenance marker and hashes")
		}
		if strings.TrimSpace(r.Model) == "" {
			return fmt.Errorf("periodic_band_gap requires model")
		}
		if r.Sites == nil || *r.Sites < 2 || *r.Sites > 6 {
			return fmt.Errorf("periodic_band_gap requires sites in [2,6]")
		}
		if r.InteractingChargeGapHartree == nil || !finite(*r.InteractingChargeGapHartree) {
			return fmt.Errorf("periodic_band_gap requires finite interacting_charge_gap_hartree")
		}
		if r.Claimable != nil && *r.Claimable {
			return fmt.Errorf("periodic_band_gap must set claimable=false")
		}
		if r.Measured == nil || *r.Measured {
			return fmt.Errorf("periodic_band_gap must set measured=false")
		}
		if r.Hardware == nil || *r.Hardware {
			return fmt.Errorf("periodic_band_gap must set hardware=false")
		}
	case "sqd_offline":
		if r.ProvenanceSchema == "" {
			return fmt.Errorf("sqd_offline requires the chemistry provenance marker and hashes")
		}
		if r.Energy == nil || !finite(*r.Energy) {
			return fmt.Errorf("sqd_offline requires finite energy")
		}
		if strings.TrimSpace(r.AnchorMode) != "casci_active_space" {
			return fmt.Errorf("sqd_offline must use casci_active_space anchor mode")
		}
		if r.ActiveSpaceFCIEnergy == nil || !finite(*r.ActiveSpaceFCIEnergy) {
			return fmt.Errorf("sqd_offline requires finite active_space_fci_energy")
		}
		if r.Measured == nil || !*r.Measured {
			return fmt.Errorf("sqd_offline must set measured=true (shot-sampled simulator run)")
		}
		if r.Hardware == nil || *r.Hardware {
			return fmt.Errorf("sqd_offline must set hardware=false")
		}
	case "bio_align":
		switch r.Mode {
		case "align", "search", "multimer", "local_motif", "msta":
		default:
			return fmt.Errorf("experiment result kind %q requires mode align, search, multimer, local_motif, or msta", kind)
		}
		if r.Claimable == nil || *r.Claimable {
			return fmt.Errorf("experiment result kind %q must set claimable=false (computational structural similarity is not an experimental claim)", kind)
		}
		if strings.TrimSpace(r.ExperimentalValidation) != "not_assessed" {
			return fmt.Errorf("experiment result kind %q must set experimental_validation='not_assessed'", kind)
		}
		if strings.TrimSpace(r.EvidenceClass) != "computational_structure_alignment" {
			return fmt.Errorf("experiment result kind %q must set evidence_class='computational_structure_alignment'", kind)
		}
		if r.Hardware == nil || *r.Hardware {
			return fmt.Errorf("experiment result kind %q must set hardware=false", kind)
		}
		if r.Measured == nil || *r.Measured {
			return fmt.Errorf("experiment result kind %q must set measured=false (no wet-lab measurement)", kind)
		}
		if r.DiscoveryClaim == nil || *r.DiscoveryClaim {
			return fmt.Errorf("experiment result kind %q must set discovery_claim=false", kind)
		}
		if len(r.Hits) == 0 {
			return fmt.Errorf("experiment result kind %q requires a non-empty hits array", kind)
		}
		if len(r.Hits) > 64 {
			return fmt.Errorf("experiment result kind %q reports %d hits; maximum is 64", kind, len(r.Hits))
		}
		if (r.Mode == "align" || r.Mode == "multimer" || r.Mode == "local_motif") && len(r.Hits) != 1 {
			return fmt.Errorf("experiment result kind %q in %s mode requires exactly one hit", kind, r.Mode)
		}
		for i, hit := range r.Hits {
			tm, ok := hit["tm_score"].(float64)
			if !ok || !finite(tm) || tm < 0 || tm > 1 {
				return fmt.Errorf("bio_align hit %d requires finite tm_score in [0,1]", i)
			}
			rmsd, ok := hit["rmsd"].(float64)
			if !ok || !finite(rmsd) || rmsd < 0 {
				return fmt.Errorf("bio_align hit %d requires finite non-negative rmsd", i)
			}
			aligned, ok := hit["aligned_residues"].(float64)
			if !ok || !finite(aligned) || aligned < 1 || aligned != float64(int(aligned)) {
				return fmt.Errorf("bio_align hit %d requires positive aligned_residues", i)
			}
			if i > 0 {
				prev, _ := r.Hits[i-1]["tm_score"].(float64)
				if tm > prev+1e-9 {
					return fmt.Errorf("bio_align hits must be sorted by non-increasing tm_score")
				}
			}
		}
	}
	return nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

var chemistryHex64Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// validateChemistryProvenance enforces the chemistry provenance marker when a
// result carries one. Legacy signed results without the marker remain readable
// (backward compatibility); new bridge results must carry complete hashes and
// units and fail closed if the marker is present but malformed.
func validateChemistryProvenance(r *Result) error {
	if r == nil || r.ProvenanceSchema == "" {
		return nil
	}
	if r.ProvenanceSchema != "kubona.chemistry.provenance/v1" {
		return fmt.Errorf("chemistry provenance_schema %q is unsupported", r.ProvenanceSchema)
	}
	if r.ProblemSchema != "kubona.chemistry.problem/v1" {
		return fmt.Errorf("chemistry problem_schema %q is missing or unsupported", r.ProblemSchema)
	}
	if !chemistryHex64Re.MatchString(r.ProblemHash) {
		return fmt.Errorf("chemistry provenance requires 64-hex problem_hash")
	}
	if !chemistryHex64Re.MatchString(r.EnvironmentHash) {
		return fmt.Errorf("chemistry provenance requires 64-hex environment_hash")
	}
	if !chemistryHex64Re.MatchString(r.ArtifactManifestHash) {
		return fmt.Errorf("chemistry provenance requires 64-hex artifact_manifest_hash")
	}
	if r.ActiveSpacePolicyHash != "" && !chemistryHex64Re.MatchString(r.ActiveSpacePolicyHash) {
		return fmt.Errorf("chemistry active_space_policy_hash must be 64 lowercase hex chars")
	}
	if r.DeterministicResultSHA != "" && !chemistryHex64Re.MatchString(r.DeterministicResultSHA) {
		return fmt.Errorf("chemistry deterministic_result_sha256 must be 64 lowercase hex chars")
	}
	if len(r.ArtifactManifest) == 0 {
		return fmt.Errorf("chemistry provenance requires a non-empty artifact_manifest")
	}
	for i, entry := range r.ArtifactManifest {
		sha, _ := entry["sha256"].(string)
		if !chemistryHex64Re.MatchString(sha) {
			return fmt.Errorf("chemistry artifact_manifest[%d] requires 64-hex sha256", i)
		}
		kind, _ := entry["kind"].(string)
		if strings.TrimSpace(kind) == "" {
			return fmt.Errorf("chemistry artifact_manifest[%d] requires kind", i)
		}
	}
	if r.Units["energy"] == "" || r.Units["length"] == "" {
		return fmt.Errorf("chemistry provenance requires explicit energy and length units")
	}
	return nil
}
