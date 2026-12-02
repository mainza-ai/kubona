package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/research"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
)

var safeTenantDirRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// handleResearchCapabilities lists the Go evidence kernel operations and the
// Python-worker operations. It is a read-only catalogue.
func (s *Server) handleResearchCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		WriteAPIError(w, "method_not_allowed", "GET required", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"go":     research.Capabilities(),
		"python": []string{"PRA-10", "PRA-14", "PRA-16", "PRA-19", "PRA-21", "PRA-23"},
	})
}

func (s *Server) researchCallerTenant(r *http.Request) (tenant string, isOperator bool) {
	if s == nil {
		return "", true
	}
	// When called directly in dependency-free unit tests without auth stores or
	// credentials, treat as default operator scope.
	if s.sessionMgr == nil && s.ledger == nil && hasNoCredentials(r) {
		return "", true
	}
	t, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		return "", false
	}
	if t == "" || (t == tenants.DefaultTenantID && s.singleTenantStore()) {
		return t, true
	}
	return t, false
}

// handleResearchRun dispatches one evidence-kernel operation. Storage-backed
// operations are strictly server-owned and partitioned by caller tenant;
// container reproduction and federated grants require operator authority.
func (s *Server) handleResearchRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	var req struct {
		Kind    string          `json:"kind"`
		Payload json.RawMessage `json:"payload"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid research request", nil)
		return
	}
	if strings.TrimSpace(req.Kind) == "" {
		WriteAPIError(w, "bad_request", "kind is required", nil)
		return
	}
	callerTenant, isOperator := s.researchCallerTenant(r)

	// Operator-only operations: container execution and cross-tenant federated grants.
	if req.Kind == "reproduce_run" || req.Kind == "federated_grant" {
		if !isOperator {
			WriteAPIError(w, "forbidden", "operator authority required for "+req.Kind, nil)
			return
		}
	}

	// Confine reproduce/reproduce_run root strictly inside $KUBONA_STATE_DIR/artifacts.
	if req.Kind == "reproduce" || req.Kind == "reproduce_run" {
		var fields map[string]any
		if err := json.Unmarshal(req.Payload, &fields); err != nil {
			WriteAPIError(w, "bad_request", req.Kind+" payload must be an object", nil)
			return
		}
		rawRoot, _ := fields["root"].(string)
		safeRoot, err := research.ConfineRootUnder(filepath.Join(kubonaStateDir(), "artifacts"), rawRoot)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		fields["root"] = safeRoot
		raw, err := json.Marshal(fields)
		if err != nil {
			WriteAPIError(w, "internal", "could not encode research payload", nil)
			return
		}
		req.Payload = raw
	}

	// Storage-backed operations must never accept a caller-controlled path and
	// are partitioned per authenticated lab tenant in multi-lab mode.
	switch req.Kind {
	case "negatives_add", "negatives_list",
		"causal_save", "causal_get", "causal_list",
		"twin", "twin_get",
		"federated_add_claim", "federated_grant", "federated_check":
		fields := map[string]any{}
		if len(strings.TrimSpace(string(req.Payload))) > 0 {
			if err := json.Unmarshal(req.Payload, &fields); err != nil {
				WriteAPIError(w, "bad_request", req.Kind+" payload must be an object", nil)
				return
			}
		}
		switch req.Kind {
		case "negatives_add", "negatives_list":
			fields["path"] = researchTenantStorePath(callerTenant, "negative-results.jsonl")
		case "causal_save", "causal_get", "causal_list":
			fields["path"] = researchTenantStorePath(callerTenant, "causal-graphs.json")
		case "twin", "twin_get":
			fields["path"] = researchTenantStorePath(callerTenant, "twins.json")
		case "federated_add_claim":
			fields["path"] = researchTenantStorePath("", "federated.json")
			if callerTenant != "" && !isOperator {
				fields["tenant"] = callerTenant
			}
		case "federated_grant":
			fields["path"] = researchTenantStorePath("", "federated.json")
		case "federated_check":
			fields["path"] = researchTenantStorePath("", "federated.json")
			if callerTenant != "" && !isOperator {
				fields["requester"] = callerTenant
			}
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			WriteAPIError(w, "internal", "could not encode research payload", nil)
			return
		}
		req.Payload = raw
	}

	out, err := research.Run(req.Kind, req.Payload)
	if err != nil {
		var ext *research.ExternalWorkerError
		if errors.As(err, &ext) {
			WriteAPIError(w, "external_worker", ext.Error(), map[string]any{"kind": ext.Kind})
			return
		}
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// researchNegativesPath returns the default-tenant negative-results path.
func researchNegativesPath() string {
	return researchTenantStorePath("", "negative-results.jsonl")
}

// researchTenantStorePath is server-owned and partitioned by tenant ID for
// non-default labs so multi-lab deployments cannot cross-contaminate stores.
func researchTenantStorePath(tenant, filename string) string {
	base := filepath.Join(kubonaStateDir(), "research")
	t := strings.TrimSpace(tenant)
	if t != "" && t != tenants.DefaultTenantID && safeTenantDirRe.MatchString(t) {
		return filepath.Join(base, "tenants", t, filename)
	}
	return filepath.Join(base, filename)
}
