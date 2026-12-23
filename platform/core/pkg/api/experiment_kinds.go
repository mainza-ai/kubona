package api

// E-07: canonical guided experiment kind catalog with request validation,
// examples, expected result fields, evidence class and cost model. Served at
// GET /api/experiments/kinds so agents/Console can discover every executable
// kind without guessing; the result envelope schema stays experiment-result-v1.

import (
	"net/http"
	"sort"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/jobs"
)

type guidedKindSpec struct {
	Kind                 string         `json:"kind"`
	JobType              string         `json:"job_type"`
	Description          string         `json:"description"`
	RequestSchema        map[string]any `json:"request_schema"`
	ExampleSpec          map[string]any `json:"example_spec"`
	ExpectedResultFields []string       `json:"expected_result_fields"`
	EvidenceClass        string         `json:"evidence_class"`
	CostModel            string         `json:"cost_model"`
	ClaimableRule        string         `json:"claimable_rule"`
	ResultSchema         map[string]any `json:"result_schema,omitempty"`
}

func kindProps(fields map[string]any, required ...string) map[string]any {
	out := map[string]any{
		"type":                 "object",
		"additionalProperties": true,
		"properties":           fields,
	}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func propString(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func propNumber(desc string) map[string]any {
	return map[string]any{"type": "number", "description": desc}
}
func propInt(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func propBool(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}
func propArray(desc string) map[string]any {
	return map[string]any{"type": "array", "description": desc}
}
func propObj(desc string) map[string]any {
	return map[string]any{"type": "object", "description": desc}
}

func guidedKindCatalog() []guidedKindSpec {
	base := func(extra map[string]any) map[string]any {
		out := map[string]any{"kind": "", "budget_usd": 0.01}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	chemProps := func() map[string]any {
		return map[string]any{
			"kind":           propString("guided experiment kind"),
			"molecule":       propString("H2, LiH, BeH2, H2O, or CUSTOM"),
			"bond_distance":  propNumber("bond distance in angstrom (0.3-10 for VQE/PES)"),
			"basis":          propString("atomic basis (default sto-3g)"),
			"atom":           propString("inline atom geometry string"),
			"smiles":         propString("SMILES geometry"),
			"xyz":            propString("XYZ geometry"),
			"charge":         propInt("molecular charge [-2,2]"),
			"spin":           propInt("2S spin [0,4]"),
			"ncas":           propInt("active-space orbitals [1,14]"),
			"nelecas":        propInt("active-space electrons [1,28]"),
			"shots":          propInt("measurement shots"),
			"seed":           propInt("deterministic seed"),
			"layers":         propInt("ansatz layers"),
			"max_iterations": propInt("optimizer iterations"),
		}
	}
	return []guidedKindSpec{
		{
			Kind: "vqe", JobType: "vqe_run",
			Description:          "Variational quantum eigensolver energy for a small molecule with explicit FCI anchor.",
			RequestSchema:        kindProps(chemProps(), "kind"),
			ExampleSpec:          base(map[string]any{"kind": "vqe", "molecule": "H2", "bond_distance": 0.7414, "layers": 2, "shots": 1024, "max_iterations": 40}),
			ExpectedResultFields: []string{"kind", "molecule", "energy", "fci_exact_energy", "energy_exact", "delta_mha", "uncertainty", "measured", "hardware", "claimable", "result_receipt"},
			EvidenceClass:        "simulator_energy_estimate",
			ClaimableRule:        "claimable=true only when measured evidence and within chemical accuracy; never hardware without hardware_job_id and usage",
		},
		{
			Kind: "geometry_optimization", JobType: "geometry_optimization",
			Description:          "Bond-length relaxation via repeated variational energy evaluations with exact-anchor comparison.",
			RequestSchema:        kindProps(chemProps(), "kind"),
			ExampleSpec:          base(map[string]any{"kind": "geometry_optimization", "molecule": "H2", "bond_distance": 1.2, "layers": 2, "max_iterations": 20}),
			ExpectedResultFields: []string{"kind", "molecule", "optimized_bond_distance", "bond_lengths", "geometry_relaxed", "energy", "fci_exact_energy", "claimable"},
			EvidenceClass:        "simulator_geometry_relaxation",
		},
		{
			Kind: "vqe_repeats", JobType: "vqe_repeats",
			Description:          "Repeated VQE restarts reporting between-run uncertainty.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "molecule": propString("molecule"), "repeats": propInt("2-5 repeats"), "seed": propInt("seed")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "vqe_repeats", "molecule": "H2", "bond_distance": 0.7414, "repeats": 3, "seed": 7}),
			ExpectedResultFields: []string{"kind", "molecule", "energy", "between_run_standard_error", "runs", "claimable"},
			EvidenceClass:        "simulator_repeatability",
		},
		{
			Kind: "pes", JobType: "vqe_pes",
			Description:          "Potential energy surface scan across bond distances with per-point FCI anchors.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "molecule": propString("molecule"), "r_min": propNumber("scan start angstrom"), "r_max": propNumber("scan end angstrom"), "points": propInt("number of points"), "steps": propInt("alias of points")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "pes", "molecule": "H2", "r_min": 0.5, "r_max": 2.5, "points": 7}),
			ExpectedResultFields: []string{"kind", "molecule", "points", "fci_exact_energy", "claimable"},
			EvidenceClass:        "simulator_potential_energy_surface",
		},
		{
			Kind: "qaoa", JobType: "qaoa_run",
			Description:          "QAOA MaxCut optimization on a small graph with optimized circuit export.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "nodes": propInt("graph nodes"), "edges": propArray("edges [u,v]"), "layers": propInt("QAOA layers p"), "shots": propInt("shots")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "qaoa", "nodes": 4, "edges": [][]int{{0, 1}, {1, 2}, {2, 3}, {3, 0}}, "layers": 1, "shots": 1024}),
			ExpectedResultFields: []string{"kind", "optimal_cut", "circuit_qasm", "graph", "layers", "energy_exact", "claimable"},
			EvidenceClass:        "simulator_combinatorial_optimization",
		},
		{
			Kind: "excited_state", JobType: "excited_state",
			Description:          "Low-lying excited-state energies and gaps for a small molecule.",
			RequestSchema:        kindProps(chemProps(), "kind"),
			ExampleSpec:          base(map[string]any{"kind": "excited_state", "molecule": "H2", "bond_distance": 0.7414}),
			ExpectedResultFields: []string{"kind", "molecule", "ground_energy", "excited_energy", "gap", "claimable"},
			EvidenceClass:        "simulator_excited_state",
		},
		{
			Kind: "reaction", JobType: "reaction",
			Description:          "Bounded reaction energy between reactant and product geometries.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "reactant_atom": propString("reactant geometry"), "product_atom": propString("product geometry"), "reactant_smiles": propString("reactant SMILES"), "product_smiles": propString("product SMILES")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "reaction", "reactant_atom": "H 0 0 0; H 0 0 0.7414", "product_atom": "H 0 0 0; H 0 0 1.4"}),
			ExpectedResultFields: []string{"kind", "reaction_energy", "reaction_energy_exact", "reactant_energy_exact_full", "claimable"},
			EvidenceClass:        "simulator_reaction_energy",
		},
		{
			Kind: "spin_chain", JobType: "spin_chain",
			Description:          "1D spin-chain (TFIM/Heisenberg) ground-state demonstration with exact diagonalization anchor.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "model": propString("tfim or heisenberg"), "n_sites": propInt("2-14 sites"), "coupling": propNumber("coupling J"), "field": propNumber("transverse field h"), "periodic": propBool("periodic boundary")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "spin_chain", "model": "tfim", "n_sites": 4, "coupling": 1.0, "field": 1.0, "periodic": false}),
			ExpectedResultFields: []string{"kind", "model", "n_sites", "energy", "energy_exact", "gap", "gap_exact", "claimable"},
			EvidenceClass:        "simulator_condensed_matter",
		},
		{
			Kind: "thermodynamic_limit", JobType: "thermodynamic_limit",
			Description:          "Finite-size scaling of a spin-chain gap toward the thermodynamic limit.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "model": propString("model"), "sizes": propArray("array of system sizes 4..40"), "bond_dim": propInt("DMRG bond dimension 4-64"), "sweeps": propInt("sweeps")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "thermodynamic_limit", "model": "tfim", "sizes": []int{4, 6, 8}, "bond_dim": 16, "sweeps": 4}),
			ExpectedResultFields: []string{"kind", "model", "finite_size", "thermodynamic_limit", "claimable"},
			EvidenceClass:        "simulator_finite_size_scaling",
		},
		{
			Kind: "conjecture", JobType: "conjecture_run",
			Description:          "Computational search against a bounded mathematical conjecture (not a proof).",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "statement": propString("conjecture statement"), "samples": propInt("bounded samples")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "conjecture", "statement": "sum of two odd squares is even", "samples": 32}),
			ExpectedResultFields: []string{"kind", "candidate_count", "candidates", "novelty_status", "claimable"},
			EvidenceClass:        "bounded_computational_search",
		},
		{
			Kind: "lattice_dynamics", JobType: "lattice_dynamics",
			Description:          "Small-lattice time evolution energies (MPO/statevector bounded).",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "model": propString("model"), "n_sites": propInt("sites"), "time": propNumber("evolution time")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "lattice_dynamics", "model": "tfim", "n_sites": 4, "coupling": 1.0, "field": 1.0, "times": []float64{0.1, 0.2}}),
			ExpectedResultFields: []string{"kind", "model", "times", "claimable"},
			EvidenceClass:        "simulator_lattice_dynamics",
		},
		{
			Kind: "qec_code_eval", JobType: "qec_code_eval",
			Description:          "QEC code property evaluation (n,k,d,FOM) for a named code family.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "family": propString("code family"), "code_name": propString("catalog code name"), "n": propInt("code n")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "qec_code_eval", "family": "repetition", "code_name": "repetition_3", "n": 3}),
			ExpectedResultFields: []string{"kind", "code_name", "n", "k", "d", "d_kind", "fom", "claimable"},
			EvidenceClass:        "qec_code_property",
		},
		{
			Kind: "qec_distance", JobType: "qec_distance",
			Description:          "QEC code distance determination (exact GF(2)/MILP or bounded upper bound).",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "family": propString("code family"), "n": propInt("code n"), "k": propInt("k"), "export_drat": propBool("attach DRAT problem bundle")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "qec_distance", "family": "repetition", "n": 5, "k": 1, "export_drat": true}),
			ExpectedResultFields: []string{"kind", "code_name", "n", "k", "d", "d_kind", "proof_obligation", "claimable"},
			EvidenceClass:        "qec_code_distance",
		},
		{
			Kind: "qec_memory_sim", JobType: "qec_memory_sim",
			Description:          "Stim-simulated QEC memory experiment reporting logical error rate with CI.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "distance": propInt("code distance"), "rounds": propInt("3-10 rounds"), "shots": propInt("shots"), "physical_error": propNumber("physical error rate")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "qec_memory_sim", "distance": 3, "rounds": 2, "shots": 512, "physical_error": 0.003, "decoder": "pymatching"}),
			ExpectedResultFields: []string{"kind", "code_name", "n", "k", "d", "d_kind", "ler", "ci_low", "ci_high", "measured", "hardware", "claimable", "evidence_class", "limitations"},
			EvidenceClass:        "qec_simulator_memory",
		},
		{
			Kind: "qec_campaign_a", JobType: "qec_campaign_a",
			Description:          "QEC campaign A: decoder/schedule comparison sweep with fixed protocol.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "protocol": propObj("campaign protocol"), "distances": propArray("distances"), "shots": propInt("shots")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "qec_campaign_a", "protocol": map[string]any{"decoders": []string{"pymatching"}}, "shots": 256}),
			ExpectedResultFields: []string{"kind", "code_name", "n", "k", "d", "d_kind", "code_family", "measured", "hardware", "claimable", "evidence_class", "limitations"},
			EvidenceClass:        "qec_simulator_campaign",
		},
		{
			Kind: "qec_campaign_b", JobType: "qec_campaign_b",
			Description:          "QEC campaign B: threshold/crossover scan over physical error rates.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "protocol": propObj("campaign protocol"), "distances": propArray("distances"), "shots": propInt("shots")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "qec_campaign_b", "protocol": map[string]any{"physical_errors": []float64{0.001, 0.003, 0.005}}, "shots": 256}),
			ExpectedResultFields: []string{"kind", "code_name", "n", "k", "d", "d_kind", "code_family", "measured", "hardware", "claimable", "evidence_class", "limitations"},
			EvidenceClass:        "qec_simulator_campaign",
		},
		{
			Kind: "qec_magic_state_search", JobType: "qec_magic_state_search",
			Description:          "Bounded magic-state/code search over small candidate codes (never a proof).",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "search_space": propObj("bounded search parameters"), "shots": propInt("shots if simulated")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "qec_magic_state_search", "search_space": map[string]any{"max_n": 8}}),
			ExpectedResultFields: []string{"kind", "candidates", "candidate_count", "measured", "hardware", "claimable", "evidence_class", "limitations"},
			EvidenceClass:        "qec_bounded_search",
		},
		{
			Kind: "classical_challenger", JobType: "classical_challenger",
			Description:          "Compare a chemistry problem across classical methods (RHF/MP2/CCSD/FCI etc.) to ground claims.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "molecule": propString("molecule"), "methods": propArray("ordered classical methods")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "classical_challenger", "molecule": "H2", "methods": []string{"rhf", "mp2", "fci"}}),
			ExpectedResultFields: []string{"kind", "methods", "succeeded_methods", "primary_method", "primary_energy_hartree", "claimable"},
			EvidenceClass:        "classical_method_comparison",
		},
		{
			Kind: "chemistry_active_space", JobType: "chemistry_active_space",
			Description:          "Active-space orbital selection for a chemistry problem with diagnostics.",
			RequestSchema:        kindProps(chemProps(), "kind"),
			ExampleSpec:          base(map[string]any{"kind": "chemistry_active_space", "molecule": "H2", "ncas": 2, "nelecas": 2}),
			ExpectedResultFields: []string{"kind", "candidates", "recommended", "suggested_active_space", "claimable"},
			EvidenceClass:        "classical_active_space_selection",
		},
		{
			Kind: "periodic_band_gap", JobType: "periodic_band_gap",
			Description:          "Tiny periodic tight-binding/Hubbard band-gap demonstration.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "model": propString("hubbard_1d or tight_binding_1d"), "sites": propInt("2-6 sites")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "periodic_band_gap", "model": "hubbard_1d", "sites": 4}),
			ExpectedResultFields: []string{"kind", "model", "sites", "gap", "claimable"},
			EvidenceClass:        "simulator_lattice_model",
		},
		{
			Kind: "sqd_offline", JobType: "sqd_offline",
			Description:          "Offline simulator-based quantum diagonalization (SQD/SKQD) chemistry result; non-claimable simulation.",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "molecule": propString("molecule"), "shots": propInt("128-100000 shots"), "sqd_iterations": propInt("SQD iterations"), "max_iterations": propInt("optimizer iterations")}, "kind"),
			ExampleSpec:          base(map[string]any{"kind": "sqd_offline", "molecule": "H2", "bond_distance": 0.7414, "shots": 512, "max_iterations": 20, "sqd_iterations": 3}),
			ExpectedResultFields: []string{"kind", "energy", "fci_exact_energy", "measured", "hardware", "claimable", "chemical_accuracy", "provenance_schema", "deterministic_result_sha256"},
			EvidenceClass:        "offline_sqd_simulation",
			ClaimableRule:        "always claimable=false (offline simulator evidence; never a hardware/QPU claim)",
		},
		{
			Kind: "bio_align", JobType: "bio_align",
			Description:          "Bounded protein structure alignment/search (rigid, flexible hinge, circular permutation, multimer, local motif, MSTA, PAE domain segmentation) with TM-score, lDDT-C-alpha, Dali contact score, and RMSD (computational, not experimental).",
			RequestSchema:        kindProps(map[string]any{"kind": propString("kind"), "query": propObj("query structure {id,data|gzip_b64|structure_ref,format,chain,chains,pae_json,domain_index}"), "targets": propArray("target structures (1..64)"), "mode": propString("align, search, multimer, local_motif, or msta"), "alignment_mode": propString("rigid, flexible, circular_permutation, or auto"), "top_k": propInt("1-64"), "include_superposed_pdb": propBool("emit Kabsch-superposed PDB"), "include_sequence_alignment": propBool("emit orthogonal NW alignment")}, "kind", "query"),
			ExampleSpec:          base(map[string]any{"kind": "bio_align", "mode": "align", "alignment_mode": "rigid", "query": map[string]any{"id": "q", "format": "pdb", "data": "ATOM      1  CA  ALA A   1       0.000   0.000   0.000  1.00  0.00           C"}, "targets": []map[string]any{{"id": "t", "format": "pdb", "data": "ATOM      1  CA  ALA A   1       0.000   0.000   1.000  1.00  0.00           C"}}}),
			ExpectedResultFields: []string{"kind", "mode", "alignment_mode", "engine", "hits", "best", "measured", "hardware", "claimable", "evidence_class", "discovery_claim", "experimental_validation", "limitations"},
			EvidenceClass:        "computational_structure_alignment",
			ClaimableRule:        "always claimable=false; discovery_claim=false; experimental_validation=not_assessed",
		},
	}
}

func (s *Server) handleExperimentKinds(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "GET required for experiment kind catalog", nil)
		return
	}
	kinds := guidedKindCatalog()
	sort.Slice(kinds, func(i, j int) bool { return kinds[i].Kind < kinds[j].Kind })
	// Confirm the catalog covers the Go rail exactly (drift = catalog is
	// missing or claims a kind the server does not accept).
	goKinds := map[string]bool{}
	for _, k := range kinds {
		goKinds[k.Kind] = true
		jt, ok := experimentJobType(k.Kind)
		if !ok {
			WriteAPIError(w, "internal", "kind catalog lists unsupported kind "+k.Kind, nil)
			return
		}
		if k.JobType != jt {
			WriteAPIError(w, "internal", "kind catalog job_type drift for "+k.Kind, nil)
			return
		}
		cost := "simulator_zero_cost_default; metered hardware requires explicit backend, positive budget and signed mandate"
		if jobs.VendorReachableJobTypes[jt] {
			cost = "metered hardware capable: requires explicit backend, positive budget, caller jurisdictions and signed spend mandate; QPU spend gate unchanged"
		}
		kinds[kindIndex(kinds, k.Kind)].CostModel = cost
		kinds[kindIndex(kinds, k.Kind)].ResultSchema = guidedResultSchema(k)
	}
	out := make([]guidedKindSpec, len(kinds))
	copy(out, kinds)
	writeJSON(w, http.StatusOK, map[string]any{
		"schema":                 "kubona.experiments.kinds/v1",
		"count":                  len(out),
		"result_schema_version":  "experiment-result-v1",
		"result_schema_resource": "kubona://contracts/experiment-kinds",
		"result_envelope": map[string]any{
			"required": []string{"result_version", "success", "kind"},
			"recommended_common": []string{"measured", "hardware", "claimable", "evidence_class", "limitations",
				"result_receipt", "deterministic_result_sha256"},
			"notes": "Go validates result_version/kind/success and claimability at the job boundary; result_receipt is the server-signed ledger receipt when signing is configured.",
		},
		"units": map[string]string{
			"energy":      "hartree",
			"energy_note": "energy_exact is the variational/ansatz-exact energy at the reported parameters; fci_exact_energy is the full-CI/classical anchor; active_space_fci_energy is the active-space FCI anchor.",
			"delta":       "millihartree (mHa) vs the declared exact anchor",
		},
		"kinds": out,
	})
}

func kindIndex(kinds []guidedKindSpec, name string) int {
	for i := range kinds {
		if strings.EqualFold(kinds[i].Kind, name) {
			return i
		}
	}
	return 0
}
