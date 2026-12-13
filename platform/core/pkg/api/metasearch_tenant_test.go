package api_test

// A-02: metasearch proposals fail open across labs. Before the fix:
//   - authorizeMetasearchProposal returned true for any caller when the
//     loop row was pruned (owner unresolved), so Lab B could approve,
//     reject or apply Lab A's proposal;
//   - the list showed ownerless proposals to every lab;
//   - a non-OK caller auth (no session/bearer) also passed through.
// Ownership is now persisted on the proposal at creation and an unresolved
// owner is operator-only.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/api"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/metasearch"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
)

func setupMetasearchDrill(t *testing.T, proposals ...*metasearch.MetaProposal) (*api.Server, func()) {
	t.Helper()
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_API_TOKEN", "test-token")
	l, err := ledger.OpenLedger(t.TempDir() + "/meta.db")
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	// Seed before the server constructs its engine (SetDB loads rows once).
	for _, p := range proposals {
		raw, _ := json.Marshal(p)
		if _, err := l.DB().Exec(
			`INSERT INTO metasearch_proposals (id, proposal_json, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)`,
			p.ID, string(raw)); err != nil {
			t.Fatalf("seed proposal %s: %v", p.ID, err)
		}
	}
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	return api.NewServer(l, sm, jr, sup, wd), func() { l.Close() }
}

func metaCall(t *testing.T, h http.Handler, method, path string, body any, cookie string) (int, map[string]any) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookie})
	} else {
		req.Header.Set("Authorization", "Bearer test-token")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func proposalIDs(t *testing.T, out map[string]any) map[string]bool {
	t.Helper()
	ids := map[string]bool{}
	rows, _ := out["proposals"].([]any)
	for _, r := range rows {
		if m, ok := r.(map[string]any); ok {
			if id, ok := m["id"].(string); ok {
				ids[id] = true
			}
		}
	}
	return ids
}

func TestMetasearchProposalTenantBound(t *testing.T) {
	pruned := &metasearch.MetaProposal{
		ID: "prop-pruned", LoopID: "loop-gone", Status: metasearch.ProposalPending, CreatedAt: time.Now().UTC(),
	}
	owned := &metasearch.MetaProposal{
		ID: "prop-a", LoopID: "loop-gone", TenantID: "lab-a", SessionID: "ses-a",
		Status: metasearch.ProposalPending, CreatedAt: time.Now().UTC(),
	}
	srv, cleanup := setupMetasearchDrill(t, pruned, owned)
	defer cleanup()
	drillTenant(t, srv, "lab-a")
	drillTenant(t, srv, "lab-b")
	cookieA := drillLogin(t, srv, "lab-a")
	cookieB := drillLogin(t, srv, "lab-b")
	// Multi-lab mode is keyed on distinct tenants in the sessions table.
	drillSession(t, srv, "A session", "lab-a", "test-token")
	drillSession(t, srv, "B session", "lab-b", "test-token")
	h := srv.Handler()

	// Lab B neither sees nor acts on Lab A's proposal.
	if code, out := metaCall(t, h, http.MethodPost, "/api/metasearch/approve", map[string]any{"proposal_id": "prop-a", "signer": "b"}, cookieB); code != http.StatusForbidden {
		t.Fatalf("lab B approving lab A's proposal must 403, got %d %v", code, out)
	}
	if code, out := metaCall(t, h, http.MethodPost, "/api/metasearch/reject", map[string]any{"proposal_id": "prop-a", "signer": "b"}, cookieB); code != http.StatusForbidden {
		t.Fatalf("lab B rejecting lab A's proposal must 403, got %d %v", code, out)
	}
	if code, out := metaCall(t, h, http.MethodPost, "/api/metasearch/apply", map[string]any{"proposal_id": "prop-a"}, cookieB); code != http.StatusForbidden {
		t.Fatalf("lab B applying lab A's proposal must 403, got %d %v", code, out)
	}
	if _, list := metaCall(t, h, http.MethodGet, "/api/metasearch/proposals", nil, cookieB); func() bool {
		ids := proposalIDs(t, list)
		return ids["prop-a"] || ids["prop-pruned"]
	}() {
		t.Fatalf("lab B must not see lab A's or ownerless proposals: %v", list)
	}

	// The owner can.
	if code, out := metaCall(t, h, http.MethodPost, "/api/metasearch/approve", map[string]any{"proposal_id": "prop-a", "signer": "a"}, cookieA); code != http.StatusOK {
		t.Fatalf("lab A approving its own proposal: %d %v", code, out)
	}

	// A pruned/ownerless proposal is operator-only: even Lab A is refused...
	if code, out := metaCall(t, h, http.MethodPost, "/api/metasearch/approve", map[string]any{"proposal_id": "prop-pruned", "signer": "a"}, cookieA); code != http.StatusForbidden {
		t.Fatalf("ownerless proposal must refuse a lab caller, got %d %v", code, out)
	}
	// ...while the operator still can.
	if code, out := metaCall(t, h, http.MethodPost, "/api/metasearch/approve", map[string]any{"proposal_id": "prop-pruned", "signer": "operator"}, ""); code != http.StatusOK {
		t.Fatalf("operator approving ownerless proposal: %d %v", code, out)
	}
	// Operator sees everything.
	if _, list := metaCall(t, h, http.MethodGet, "/api/metasearch/proposals", nil, ""); !proposalIDs(t, list)["prop-a"] || !proposalIDs(t, list)["prop-pruned"] {
		t.Fatalf("operator must see all proposals: %v", list)
	}
}
