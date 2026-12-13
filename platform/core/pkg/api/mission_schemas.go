package api

// C-13: per-domain mission step schemas, served to the console builders and
// enforced server-side. The schemas describe the well-known fields with their
// types and ranges; unknown keys stay allowed because the step payload also
// carries server-injected fields (prior_blame, resumed_state, plan_id,
// budget_usd). Validation checks present fields only, except where a domain
// truly cannot run without one.

import (
	"fmt"
	"math"
	"net/http"
	"sort"
)

var missionDomainSchemas = map[string]map[string]any{
	"experiment": {
		"type": "object",
		"properties": map[string]any{
			"kind":           map[string]any{"type": "string", "minLength": 1, "maxLength": 64},
			"molecule":       map[string]any{"type": "string", "minLength": 1, "maxLength": 120},
			"bond_distance":  map[string]any{"type": "number", "minimum": 0.1, "maximum": 10},
			"shots":          map[string]any{"type": "integer", "minimum": 1, "maximum": 1000000},
			"layers":         map[string]any{"type": "integer", "minimum": 1, "maximum": 20},
			"max_iterations": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000},
		},
	},
	"qec": {
		"type": "object",
		"properties": map[string]any{
			"distance":            map[string]any{"type": "integer", "minimum": 3, "maximum": 31},
			"rounds":              map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
			"shots":               map[string]any{"type": "integer", "minimum": 128, "maximum": 100000},
			"physical_error_rate": map[string]any{"type": "number", "minimum": 0, "maximum": 0.5},
			"decoder":             map[string]any{"type": "string", "enum": []string{"auto", "pymatching", "bposd", "bplsd", "ebposd"}},
			"noise_model":         map[string]any{"type": "string", "enum": []string{"si1000", "uniform_depolarizing", "biased", "heron_calibration"}},
			"family":              map[string]any{"type": "string", "minLength": 1, "maxLength": 64},
		},
	},
	"math": {
		"type": "object",
		"properties": map[string]any{
			"statement":    map[string]any{"type": "string", "minLength": 1, "maxLength": 4000},
			"goal":         map[string]any{"type": "string", "maxLength": 4000},
			"lean_source":  map[string]any{"type": "string", "maxLength": 200000},
			"theorem_name": map[string]any{"type": "string", "maxLength": 200},
		},
	},
	"advantage": {
		"type":     "object",
		"required": []string{"hardware_job_id", "classical_job_id"},
		"properties": map[string]any{
			"hardware_job_id":  map[string]any{"type": "string", "minLength": 1, "maxLength": 128},
			"classical_job_id": map[string]any{"type": "string", "minLength": 1, "maxLength": 128},
			"instance":         map[string]any{"type": "object"},
		},
	},
	"ml": {
		"type": "object",
		"properties": map[string]any{
			"domain":        map[string]any{"type": "string", "maxLength": 64},
			"train_samples": map[string]any{"type": "array"},
			"eval_samples":  map[string]any{"type": "array"},
			"candidates":    map[string]any{"type": "array"},
		},
	},
	"paper": {
		"type": "object",
		"properties": map[string]any{
			"stage":         map[string]any{"type": "string", "enum": []string{"triage", "literature", "hypothesis", "preregister", "experiment", "analyze", "compose", "build", "review", "revise", "signoff", "deposit"}},
			"manuscript_id": map[string]any{"type": "string", "maxLength": 128},
			"claim_id":      map[string]any{"type": "string", "maxLength": 128},
			"plan_id":       map[string]any{"type": "string", "maxLength": 128},
		},
	},
}

// missionDomainList returns the schema keys sorted (stable API output).
func missionDomainList() []string {
	out := make([]string, 0, len(missionDomainSchemas))
	for k := range missionDomainSchemas {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Server) handleMissionSchemas(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "GET required for mission schemas", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"schemas": missionDomainSchemas,
		"domains": missionDomainList(),
	})
}

// validateMissionPayload checks one step payload against its domain schema.
// Returns a field-scoped error (payload.<field>: ...) or nil.
func validateMissionPayload(domain string, payload map[string]any) error {
	schema, ok := missionDomainSchemas[domain]
	if !ok {
		return fmt.Errorf("payload: unknown mission domain %q", domain)
	}
	return validateMissionSchemaValue("payload", schema, payload)
}

func validateMissionSchemaValue(path string, schema map[string]any, value any) error {
	if value == nil {
		return nil
	}
	if want, _ := schema["type"].(string); want != "" {
		if err := checkJSONType(path, want, value); err != nil {
			return err
		}
	}
	if enum, ok := schema["enum"].([]string); ok {
		str, _ := value.(string)
		found := false
		for _, e := range enum {
			if str == e {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s: must be one of %v (got %q)", path, enum, str)
		}
	}
	if num, ok := jsonNumber(value); ok {
		if min, ok := jsonNumber(schema["minimum"]); ok && num < min {
			return fmt.Errorf("%s: must be >= %g (got %g)", path, min, num)
		}
		if max, ok := jsonNumber(schema["maximum"]); ok && num > max {
			return fmt.Errorf("%s: must be <= %g (got %g)", path, max, num)
		}
	}
	if str, ok := value.(string); ok {
		if min, ok := jsonNumber(schema["minLength"]); ok && float64(len(str)) < min {
			return fmt.Errorf("%s: must be at least %d characters", path, int(min))
		}
		if max, ok := jsonNumber(schema["maxLength"]); ok && float64(len(str)) > max {
			return fmt.Errorf("%s: must be at most %d characters", path, int(max))
		}
	}
	if obj, ok := value.(map[string]any); ok {
		if req, ok := schema["required"].([]string); ok {
			for _, field := range req {
				if _, has := obj[field]; !has {
					return fmt.Errorf("%s.%s: required", path, field)
				}
			}
		}
		if props, ok := schema["properties"].(map[string]any); ok {
			for field, rawSchema := range props {
				if v, has := obj[field]; has {
					fieldSchema, _ := rawSchema.(map[string]any)
					if fieldSchema != nil {
						if err := validateMissionSchemaValue(path+"."+field, fieldSchema, v); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	return nil
}

func checkJSONType(path, want string, value any) error {
	switch want {
	case "string":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("%s: must be a string (got %T)", path, value)
		}
	case "number":
		if _, ok := jsonNumber(value); !ok {
			return fmt.Errorf("%s: must be a number (got %T)", path, value)
		}
	case "integer":
		n, ok := jsonNumber(value)
		if !ok || n != math.Trunc(n) {
			return fmt.Errorf("%s: must be an integer (got %v)", path, value)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("%s: must be a boolean (got %T)", path, value)
		}
	case "object":
		if _, ok := value.(map[string]any); !ok {
			return fmt.Errorf("%s: must be an object (got %T)", path, value)
		}
	case "array":
		if _, ok := value.([]any); !ok {
			return fmt.Errorf("%s: must be an array (got %T)", path, value)
		}
	}
	return nil
}

// jsonNumber accepts the JSON decoder's float64 and integer payload values.
func jsonNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	default:
		return 0, false
	}
}
