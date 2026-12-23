package api

// guidedResultSchema publishes a JSON Schema 2020-12 contract for one guided
// experiment kind. The authoritative server-side validation remains the
// shared experimentresult decoder + job-boundary check; this schema mirrors
// those expected result fields so Console/agents/export tools share one typed,
// machine-readable shape (core consts, field types, evidence class).
func guidedResultSchema(k guidedKindSpec) map[string]any {
	boolFields := map[string]bool{
		"measured": true, "hardware": true, "claimable": true, "chemical_accuracy": true,
		"geometry_relaxed": true, "discovery_claim": true, "proof_verified": true, "converged": true,
		"chemical_accuracy_statistically_bounded": true,
	}
	intFields := map[string]bool{
		"optimal_cut": true, "candidate_count": true, "n": true, "k": true, "d": true,
		"shots": true, "layers": true, "n_sites": true, "sites": true, "runs": true,
	}
	numFields := map[string]bool{
		"energy": true, "energy_exact": true, "fci_exact_energy": true, "delta_mha": true,
		"uncertainty": true, "gap": true, "gap_exact": true, "reaction_energy": true,
		"reaction_energy_exact": true, "reactant_energy_exact_full": true,
		"optimized_bond_distance": true, "primary_energy_hartree": true,
		"between_run_standard_error": true, "modified_cut": true,
		"ground_energy": true, "excited_energy": true, "fom": true,
		"ler": true, "ci_low": true, "ci_high": true,
	}
	arrayFields := map[string]bool{
		"points": true, "candidates": true, "hits": true, "methods": true,
		"succeeded_methods": true, "bond_lengths": true, "finite_size": true, "times": true,
	}
	objFields := map[string]bool{
		"graph": true, "result_receipt": true, "recommended": true, "best": true,
		"suggested_active_space": true, "proof_obligation": true, "thermodynamic_limit": true,
	}
	props := map[string]any{
		"result_version": map[string]any{"type": "string", "const": "experiment-result-v1"},
		"success":        map[string]any{"type": "boolean", "const": true},
		"kind":           map[string]any{"type": "string", "const": k.Kind},
	}
	for _, field := range k.ExpectedResultFields {
		if _, exists := props[field]; exists {
			continue
		}
		switch {
		case field == "limitations" && k.Kind == "bio_align":
			props[field] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
		case boolFields[field]:
			props[field] = map[string]any{"type": "boolean"}
		case intFields[field]:
			props[field] = map[string]any{"type": "integer"}
		case numFields[field]:
			props[field] = map[string]any{"type": "number"}
		case arrayFields[field]:
			props[field] = map[string]any{"type": "array", "items": map[string]any{}}
		case objFields[field]:
			props[field] = map[string]any{"type": "object"}
		default:
			props[field] = map[string]any{"type": "string"}
		}
	}
	return map[string]any{
		"$schema":                 "https://json-schema.org/draft/2020-12/schema",
		"title":                   "kubona.experiment-result." + k.Kind,
		"type":                    "object",
		"additionalProperties":    true,
		"required":                []string{"result_version", "success", "kind"},
		"properties":              props,
		"x-kubona-evidence-class": k.EvidenceClass,
	}
}
