package api

// Chemistry artifacts, standard exports, replay bundles, cost comparison and
// active-space protocol checks. Every handler proxies to the Python bridge's
// bounded internal kinds (never public experiment kinds); the Go edge owns
// auth, body caps, and typed error mapping. No QPU spend is possible here.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	pb "github.com/mainza-ai/kubona/core/proto"
)

const maxChemistryArtifactRequestBytes = 2 * 1024 * 1024

var chemistrySHA256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// chemistryInternalCall forwards one bounded internal request to the bridge's
// RunExperiment RPC and returns the decoded JSON result envelope.
//
// Route-level tenant binding: the authenticated caller's tenant scope is
// resolved from the same checkAuth decision that guarded the route and is
// injected as a reserved internal field (overwriting any caller-supplied
// value). Session/opaque-token callers are confined to their own tenant
// artifact namespace; operator bearer callers (tenant "") retain the global
// store. The Python bridge maps the field to ArtifactStore(tenant_id=...).
func (s *Server) chemistryInternalCall(w http.ResponseWriter, r *http.Request, spec map[string]any, timeout time.Duration) (out map[string]any, ok bool) {
	const tenantField = "_kubona_tenant_id"
	kind := chemistryString(spec["kind"])
	defer func() {
		outcome := "success"
		if !ok {
			outcome = "error"
		}
		recordChemistryOperation(kind, outcome)
	}()
	tenantID, _, authCode := s.checkAuth(r)
	if authCode != http.StatusOK {
		s.writeBearerGateError(w, r, authCode)
		return nil, false
	}
	// Never trust or forward a caller-supplied tenant marker.
	delete(spec, tenantField)
	if tenantID != "" {
		spec[tenantField] = tenantID
	}
	bridge := s.bridgeClient()
	if bridge == nil {
		WriteAPIError(w, "bridge_unavailable", "quantum bridge unavailable for chemistry request", nil)
		return nil, false
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		WriteAPIError(w, "bad_request", "chemistry request could not be encoded", nil)
		return nil, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	resp, err := bridge.RunExperiment(ctx, &pb.ExperimentRequest{
		SpecJson: string(raw), SessionId: "chemistry-artifacts",
	})
	if err != nil || resp == nil {
		msg := "chemistry bridge call failed"
		if err != nil {
			msg = err.Error()
		}
		WriteAPIError(w, "bridge_unavailable", msg, nil)
		return nil, false
	}
	if !resp.Ok {
		// Per-task batch outcomes are a valid batch result even when every task
		// failed: return 200 with explicit batch_status=all_failed, ok=false,
		// success=false and the ordered per-task results[] intact (never hide
		// individual errors behind a collapsed 400). Structural refusals
		// (caps/malformed/timeout) carry no batch_status and still map to 400.
		if kind == "chemistry_worker_batch" {
			var refused map[string]any
			if strings.TrimSpace(resp.ResultJson) != "" && json.Unmarshal([]byte(resp.ResultJson), &refused) == nil {
				if batchStatus, _ := refused["batch_status"].(string); batchStatus == "all_failed" {
					writeJSON(w, http.StatusOK, refused)
					return nil, false
				}
			}
		}
		// The bridge sets ok=false whenever result.success=false but still
		// populates result_json with the typed refusal (error_code/error).
		// Decode that first so replay_mismatch/artifact_corrupt keep their
		// 409/404 mapping instead of collapsing to a generic 400.
		var refused map[string]any
		if strings.TrimSpace(resp.ResultJson) != "" && json.Unmarshal([]byte(resp.ResultJson), &refused) == nil {
			if success, has := refused["success"].(bool); has && !success {
				writeChemistryRefusal(w, refused)
				return nil, false
			}
		}
		msg := strings.TrimSpace(resp.ErrorMessage)
		if msg == "" {
			msg = "chemistry bridge refused the request"
		}
		WriteAPIError(w, "bad_request", msg, nil)
		return nil, false
	}
	if err := json.Unmarshal([]byte(resp.ResultJson), &out); err != nil {
		WriteAPIError(w, "internal", "chemistry bridge returned an unparseable result", nil)
		return nil, false
	}
	if success, ok := out["success"].(bool); ok && !success {
		if kind == "chemistry_worker_batch" {
			if batchStatus, _ := out["batch_status"].(string); batchStatus == "all_failed" {
				writeJSON(w, http.StatusOK, out)
				return nil, false
			}
		}
		writeChemistryRefusal(w, out)
		return nil, false
	}
	return out, true
}

func writeChemistryRefusal(w http.ResponseWriter, out map[string]any) {
	code := strings.TrimSpace(chemistryString(out["error_code"]))
	msg := strings.TrimSpace(chemistryString(out["error"]))
	if msg == "" {
		msg = "chemistry request refused"
	}
	switch code {
	case "artifact_missing":
		WriteAPIError(w, "not_found", msg, map[string]any{"code": code})
	case "artifact_corrupt", "replay_mismatch", "protocol_diff_unapproved", "bundle_hash_mismatch", "hash_mismatch":
		WriteAPIError(w, "request_conflict", msg, map[string]any{"code": code})
	default:
		WriteAPIError(w, "bad_request", msg, map[string]any{"code": code})
	}
}

func chemistryString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func decodeChemistryBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return nil, false
	}
	if r.Body == nil {
		WriteAPIError(w, "bad_request", "request body is required", nil)
		return nil, false
	}
	limited := io.LimitReader(r.Body, maxChemistryArtifactRequestBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		WriteAPIError(w, "bad_request", "could not read request body", nil)
		return nil, false
	}
	if len(raw) > maxChemistryArtifactRequestBytes {
		WriteAPIError(w, "request_too_large", "chemistry request body exceeds 2 MiB cap", nil)
		return nil, false
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		WriteAPIError(w, "bad_request", "request body must be a JSON object", nil)
		return nil, false
	}
	return body, true
}

// decorateChemistryEnvelope adds the canonical result-envelope fields
// alongside each route's existing legacy keys so Console/agents can read one
// shape without losing backwards compatibility. Failed/refused payloads are
// left untouched (never mark a refusal as success).
func decorateChemistryEnvelope(out map[string]any, evidenceClass, limitations string) {
	if out == nil {
		return
	}
	if success, _ := out["success"].(bool); !success {
		return
	}
	if _, ok := out["ok"]; !ok {
		out["ok"] = true
	}
	if _, ok := out["result_version"]; !ok {
		out["result_version"] = "experiment-result-v1"
	}
	out["measured"] = false
	out["hardware"] = false
	out["claimable"] = false
	if _, ok := out["evidence_class"]; !ok {
		out["evidence_class"] = evidenceClass
	}
	if _, ok := out["limitations"]; !ok {
		out["limitations"] = limitations
	}
}

// handleChemistryExport proxies real FCIDUMP/QCSchema exports.
func (s *Server) handleChemistryExport(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	format := strings.ToLower(strings.TrimSpace(chemistryString(body["format"])))
	if format == "" {
		format = "qcschema"
	}
	if format != "qcschema" && format != "qcschema_projection" && format != "fcidump" && format != "trexio" {
		WriteAPIError(w, "bad_request", "format must be qcschema or fcidump", nil)
		return
	}
	problem, _ := body["problem"].(map[string]any)
	if problem == nil {
		problem = body
	}
	spec := map[string]any{"kind": "chemistry_export", "format": format, "problem": problem}
	if v, ok := body["energy_hartree"]; ok {
		spec["energy_hartree"] = v
	}
	if v, ok := body["name"]; ok {
		spec["name"] = v
	}
	out, ok := s.chemistryInternalCall(w, r, spec, 60*time.Second)
	if !ok {
		return
	}
	decorateChemistryEnvelope(out, "chemistry_export_projection", "Serialized projection of the declared chemistry problem; not an experiment measurement or claim.")
	writeJSON(w, http.StatusOK, out)
}

// handleChemistryArtifact retrieves one content-addressed artifact as bytes.
func (s *Server) handleChemistryArtifact(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		WriteAPIError(w, "method_not_allowed", "GET required", nil)
		return
	}
	sha := strings.TrimPrefix(r.URL.Path, "/api/chemistry/artifacts/")
	sha = strings.ToLower(strings.TrimSpace(strings.Trim(sha, "/")))
	if !chemistrySHA256RE.MatchString(sha) {
		WriteAPIError(w, "bad_request", "artifact digest must be 64 lowercase hex characters", nil)
		return
	}
	out, ok := s.chemistryInternalCall(w, r, map[string]any{
		"kind": "chemistry_artifact_get", "sha256": sha,
	}, 30*time.Second)
	if !ok {
		return
	}
	b64 := strings.TrimSpace(chemistryString(out["content_b64"]))
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		WriteAPIError(w, "internal", "bridge returned a malformed artifact encoding", nil)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Kubona-Artifact-Sha256", sha)
	w.Header().Set("Cache-Control", "private, max-age=0")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

// handleChemistryBundle verifies and returns a bounded artifact bundle.
func (s *Server) handleChemistryBundle(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	spec := map[string]any{"kind": "chemistry_artifact_bundle"}
	if manifest, ok := body["manifest"]; ok {
		spec["manifest"] = manifest
	}
	if result, ok := body["result"]; ok {
		spec["result"] = result
	}
	if expected, ok := body["expected_manifest_hash"]; ok {
		spec["expected_manifest_hash"] = expected
	}
	if _, hasManifest := spec["manifest"]; !hasManifest {
		if _, hasResult := spec["result"]; !hasResult {
			WriteAPIError(w, "bad_request", "bundle requires manifest or result", nil)
			return
		}
	}
	out, ok := s.chemistryInternalCall(w, r, spec, 60*time.Second)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleChemistryCost proxies the deterministic cost/break-even estimate.
func (s *Server) handleChemistryCost(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	for _, key := range []string{"classical_cpu_seconds", "qpu_shots", "qpu_seconds_per_shot"} {
		if _, present := body[key]; !present {
			WriteAPIError(w, "bad_request", "cost request requires "+key, nil)
			return
		}
	}
	spec := map[string]any{"kind": "chemistry_cost"}
	for k, v := range body {
		if k == "kind" {
			continue
		}
		spec[k] = v
	}
	out, ok := s.chemistryInternalCall(w, r, spec, 15*time.Second)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleChemistryProtocolCheck checks active-space consistency across points.
func (s *Server) handleChemistryProtocolCheck(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	points, okPoints := body["points"]
	if !okPoints {
		points, okPoints = body["results"]
	}
	if !okPoints {
		WriteAPIError(w, "bad_request", "protocol check requires points or results", nil)
		return
	}
	spec := map[string]any{"kind": "chemistry_protocol_check", "points": points}
	for _, key := range []string{"expected_policy_hash", "approval"} {
		if v, present := body[key]; present {
			spec[key] = v
		}
	}
	out, ok := s.chemistryInternalCall(w, r, spec, 15*time.Second)
	if !ok {
		return
	}
	// A protocol refusal is a valid 200 check envelope with ok=false, code,
	// and protocol_diff; the caller must inspect ok (never treat as success).
	decorateChemistryEnvelope(out, "chemistry_protocol_check", "Deterministic active-space protocol consistency check; advisory validation, not a measured claim.")
	writeJSON(w, http.StatusOK, out)
}
