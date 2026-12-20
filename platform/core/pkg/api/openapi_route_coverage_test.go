package api

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// openAPINonOpenAPIExemptions is the explicit reviewed list of registered
// routes intentionally absent from OpenAPI. Only non-OpenAPI system routes
// belong here (for example a streaming transport that cannot be represented
// as a JSON operation). Every entry must carry a rationale and must still
// match a registered route policy; stale exemptions fail the gate.
var openAPINonOpenAPIExemptions = map[string]string{}

// L-07 contract gate: every registered route policy method must be
// discoverable in the served/generated OpenAPI document (exact path, or a
// documented concrete path under a registered prefix pattern), unless it is
// explicitly exempted with a reviewed rationale. This closes the drift where
// adding a server route without a client caller silently omitted it from
// OpenAPI.
func TestRegisteredRoutesCoveredByOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../../contracts/console-openapi.json")
	if err != nil {
		t.Fatalf("read console OpenAPI: %v", err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode OpenAPI: %v", err)
	}
	if len(doc.Paths) == 0 {
		t.Fatal("console OpenAPI has no paths")
	}

	seenExemptions := map[string]bool{}
	for _, policy := range RoutePolicies {
		for _, rawMethod := range strings.Split(policy.Methods, ",") {
			method := strings.ToLower(strings.TrimSpace(rawMethod))
			if method == "" {
				continue
			}
			key := strings.ToUpper(method) + " " + policy.Pattern
			if _, exempt := openAPINonOpenAPIExemptions[key]; exempt {
				seenExemptions[key] = true
				continue
			}
			if !openAPIServesPattern(doc.Paths, policy.Pattern, method) {
				t.Errorf("registered route %s is absent from console-openapi.json (add operation to console inventory or server-openapi-operations-v1.json)", key)
			}
		}
	}
	for key, rationale := range openAPINonOpenAPIExemptions {
		if strings.TrimSpace(rationale) == "" {
			t.Errorf("OpenAPI exemption %q has no reviewed rationale", key)
		}
		if !seenExemptions[key] {
			t.Errorf("stale OpenAPI exemption %q does not match any registered route policy method", key)
		}
	}

	// Every documented JSON operation must point at a schema that actually
	// exists in components.schemas; non-JSON operations are exempt from the
	// JSON $ref rule but must still carry a response schema.
	var schemas struct {
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &schemas); err != nil {
		t.Fatalf("decode OpenAPI components: %v", err)
	}
	for path, methods := range doc.Paths {
		for method, rawOp := range methods {
			var op struct {
				Responses map[string]struct {
					Content map[string]struct {
						Schema map[string]any `json:"schema"`
					} `json:"content"`
				} `json:"responses"`
			}
			if err := json.Unmarshal(rawOp, &op); err != nil {
				t.Fatalf("decode %s %s: %v", strings.ToUpper(method), path, err)
			}
			resp, ok := op.Responses["200"]
			if !ok || len(resp.Content) == 0 {
				t.Errorf("%s %s is missing a 200 response content schema", strings.ToUpper(method), path)
				continue
			}
			for ctype, media := range resp.Content {
				if len(media.Schema) == 0 {
					t.Errorf("%s %s %s response has no schema", strings.ToUpper(method), path, ctype)
				}
				if ref, ok := media.Schema["$ref"].(string); ok {
					name := strings.TrimPrefix(ref, "#/components/schemas/")
					if _, exists := schemas.Components.Schemas[name]; !exists {
						t.Errorf("%s %s references missing component schema %q", strings.ToUpper(method), path, name)
					}
				}
			}
		}
	}
}

func openAPIServesPattern(paths map[string]map[string]json.RawMessage, pattern, method string) bool {
	for path, ops := range paths {
		if _, ok := ops[method]; !ok {
			continue
		}
		if path == pattern {
			return true
		}
		if strings.HasSuffix(pattern, "/") && strings.HasPrefix(path, pattern) {
			return true
		}
	}
	return false
}
