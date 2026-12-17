package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOnboardingChecklistAlwaysEmitsRemediationAndDocs(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	req := httptest.NewRequest(http.MethodGet, "/api/onboarding/checklist", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("onboarding checklist = %d: %s", w.Code, w.Body.String())
	}
	var doc struct {
		OK    bool             `json:"ok"`
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if !doc.OK || len(doc.Items) == 0 {
		t.Fatalf("unexpected checklist: %s", w.Body.String())
	}
	for i, item := range doc.Items {
		for _, key := range []string{"remediation", "docs"} {
			v, present := item[key]
			if !present {
				t.Errorf("item %d (%v) omitted required %q field", i, item["id"], key)
				continue
			}
			if _, ok := v.(string); !ok {
				t.Errorf("item %d (%v) %q must be a string, got %T", i, item["id"], key, v)
			}
		}
	}
}
