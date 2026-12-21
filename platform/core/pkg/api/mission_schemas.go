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
		"schemas":             missionDomainSchemas,
		"domains":             missionDomainList(),
		"lifecycle":           missionLifecycleContract(),
		"lab_task_lifecycle":  labTaskLifecycleContract(),
		"qec_external_import": qecExternalImportContract(),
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

// missionLifecycleContract publishes the strict server-owned mission state
// machine, lease metadata and endpoints (E-11). Mirrors missionAllowedTransitions
// and validStatuses in missions.go.
func missionLifecycleContract() map[string]any {
	states := make([]string, 0, len(validStatuses))
	for k := range validStatuses {
		states = append(states, k)
	}
	sort.Strings(states)
	actions := make([]string, 0, len(missionAllowedTransitions))
	transitions := map[string]map[string]any{}
	for action, from := range missionAllowedTransitions {
		actions = append(actions, action)
		sortedFrom := append([]string(nil), from...)
		sort.Strings(sortedFrom)
		transitions[action] = map[string]any{
			"from":     sortedFrom,
			"endpoint": fmt.Sprintf("POST /api/sessions/{session_id}/missions/{mission_id}/%s", action),
		}
	}
	sort.Strings(actions)
	return map[string]any{
		"schema":            "kubona.mission.lifecycle/v1",
		"initial_state":     "draft",
		"states":            states,
		"terminal_states":   []string{"aborted", "completed", "failed"},
		"actions":           actions,
		"transitions":       transitions,
		"transition_matrix": missionAllowedTransitions,
		"endpoints": map[string]any{
			"create":   "POST /api/sessions/{session_id}/missions",
			"list":     "GET /api/sessions/{session_id}/missions",
			"detail":   "GET /api/sessions/{session_id}/missions/{mission_id}",
			"events":   "GET /api/sessions/{session_id}/missions/{mission_id}/events",
			"approve":  "POST /api/sessions/{session_id}/missions/{mission_id}/approve",
			"start":    "POST /api/sessions/{session_id}/missions/{mission_id}/start",
			"step":     "POST /api/sessions/{session_id}/missions/{mission_id}/step",
			"run":      "POST /api/sessions/{session_id}/missions/{mission_id}/run",
			"pause":    "POST /api/sessions/{session_id}/missions/{mission_id}/pause",
			"resume":   "POST /api/sessions/{session_id}/missions/{mission_id}/resume",
			"complete": "POST /api/sessions/{session_id}/missions/{mission_id}/complete",
			"stop":     "POST /api/sessions/{session_id}/missions/{mission_id}/stop",
		},
		"lease": map[string]any{
			"owner_field":         "lease_owner",
			"expiry_field":        "lease_until",
			"checkpoint_field":    "checkpoint_id",
			"ttl_seconds":         120,
			"renewal":             "the runner renews the lease before/after each step; concurrent runners refuse request_in_progress while a live lease is held",
			"stale_lease_reclaim": "an expired or empty lease (lease_until < now) is safely reclaimed by the next runner; orphaned 'running' steps are reconciled to failed before resume",
			"terminal_release":    "stop/complete/failure releases the lease; terminal states are immutable",
			"server_owned_fields": []string{"lease_owner", "lease_until", "checkpoint", "evidence_basis", "report", "signed", "signature_hex", "signer_pubkey_hex", "report_sha256"},
		},
		"autonomy": map[string]any{
			"execute_stage": []string{"suggest", "approve", "act"},
			"note":          "step/run mutate state under the session execute autonomy stage; approval is recorded with human minutes and fatigue ceiling auto-pause",
		},
	}
}

func labTaskLifecycleContract() map[string]any {
	return map[string]any{
		"schema":          "kubona.lab_task.lifecycle/v1",
		"states":          []string{"queued", "leased", "completed", "failed", "cancelled"},
		"initial_state":   "queued",
		"terminal_states": []string{"completed", "failed", "cancelled"},
		"endpoints": map[string]any{
			"list":      "GET /api/lab/tasks",
			"enqueue":   "POST /api/lab/tasks",
			"lease":     "POST /api/lab/tasks/lease (action=lease)",
			"heartbeat": "POST /api/lab/tasks/lease (action=heartbeat)",
			"complete":  "POST /api/lab/tasks/lease (action=complete)",
		},
		"lease": map[string]any{
			"owner_field":     "lease_owner",
			"expiry_field":    "lease_until",
			"heartbeat_field": "lease_seconds",
			"stale_reclaim":   "expired leases return the task to the queue with attempt_count incremented; claim is atomic and idempotent for the same owner",
		},
	}
}

func qecExternalImportContract() map[string]any {
	return map[string]any{
		"schema":           "kubona.qec.external_import/v1",
		"default_posture":  "refused",
		"env_escape_hatch": "KUBONA_ALLOW_EXTERNAL_QEC_RUNS=1",
		"quarantine_field": "quarantine",
		"quarantine_value": "external_unverified",
		"provenance_tier":  "external_unverified",
		"normal_path":      "POST /api/experiments with qec_* kind (server-executed job -> qec_runs provenance_tier=server_measured)",
		"remediation":      "set KUBONA_ALLOW_EXTERNAL_QEC_RUNS=1 only for explicitly quarantined imports; quarantined rows are excluded from promotion, RO-Crate exports, claims, and report-lint authority unless explicitly validated",
		"response_fields":  []string{"quarantine", "claimable=false", "run.provenance_tier=external_unverified"},
	}
}
