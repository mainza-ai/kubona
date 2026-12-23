package api

import (
	"fmt"
	"math"
)

// guidedResultSchema publishes a JSON Schema 2020-12 contract for one guided
// experiment kind. ValidateGuidedResult enforces these exact required keys,
// const values, and property types against settled payloads so schema-vs-wire
// drift is caught fail-closed rather than remaining descriptive metadata only.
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

// ValidateGuidedResult validates a decoded experiment result payload against
// the published guidedResultSchema for kind. Returns nil for unknown kinds
// (non-guided custom routes) and a descriptive error for missing required
// keys, const mismatches, or JSON type mismatches on present properties.
func ValidateGuidedResult(kind string, payload map[string]any) error {
	if payload == nil {
		return fmt.Errorf("guided result %q: payload is nil", kind)
	}
	var spec *guidedKindSpec
	for _, k := range guidedKindCatalog() {
		if k.Kind == kind {
			kk := k
			spec = &kk
			break
		}
	}
	if spec == nil {
		return nil
	}
	schema := guidedResultSchema(*spec)
	req, _ := schema["required"].([]string)
	for _, key := range req {
		if _, ok := payload[key]; !ok {
			return fmt.Errorf("guided result %q missing required field %q", kind, key)
		}
	}
	props, _ := schema["properties"].(map[string]any)
	for name, rawRule := range props {
		val, present := payload[name]
		if !present || val == nil {
			continue
		}
		rule, _ := rawRule.(map[string]any)
		if rule == nil {
			continue
		}
		if wantConst, hasConst := rule["const"]; hasConst && val != wantConst {
			return fmt.Errorf("guided result %q field %q=%v want const %v", kind, name, val, wantConst)
		}
		typ, _ := rule["type"].(string)
		switch typ {
		case "string":
			if _, ok := val.(string); !ok {
				return fmt.Errorf("guided result %q field %q must be string, got %T", kind, name, val)
			}
		case "boolean":
			if _, ok := val.(bool); !ok {
				return fmt.Errorf("guided result %q field %q must be boolean, got %T", kind, name, val)
			}
		case "number":
			f, ok := val.(float64)
			if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
				return fmt.Errorf("guided result %q field %q must be finite number, got %T", kind, name, val)
			}
		case "integer":
			f, ok := val.(float64)
			if !ok || math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
				return fmt.Errorf("guided result %q field %q must be integer, got %T", kind, name, val)
			}
		case "array":
			arr, ok := val.([]any)
			if !ok {
				return fmt.Errorf("guided result %q field %q must be array, got %T", kind, name, val)
			}
			if itemsRule, ok := rule["items"].(map[string]any); ok {
				if itemType, _ := itemsRule["type"].(string); itemType == "string" {
					for i, el := range arr {
						if _, ok := el.(string); !ok {
							return fmt.Errorf("guided result %q field %q[%d] must be string, got %T", kind, name, i, el)
						}
					}
				}
			}
		case "object":
			if _, ok := val.(map[string]any); !ok {
				return fmt.Errorf("guided result %q field %q must be object, got %T", kind, name, val)
			}
		}
	}
	return nil
}
