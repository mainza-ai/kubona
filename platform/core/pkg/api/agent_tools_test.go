package api

import (
	"context"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
	"github.com/mainza-ai/kubona/core/pkg/tools"
)

func mustCall(name, args string) tools.Call {
	return tools.Call{ID: "t1", Name: name, Arguments: args}
}

func TestCopilotToolRegistration(t *testing.T) {
	s := &Server{}
	r := s.registerAgentTools()
	defs := r.DefinitionsForLLM(CopilotRole)
	want := map[string]bool{
		"get_anchor": false, "get_campaign": false, "list_jobs": false,
		"get_job": false, "recent_events": false, "query_literature": false,
		"submit_local_sim": false, "run_experiment": false, "recall_memory": false, "load_skill": false,
		"list_qec_runs": false, "have_we_tried": false, "list_lab_claims": false,
		"list_lab_disputes": false, "list_blackboard": false, "list_missions": false,
		"remaining_budget": false,
		// Wave 1 (P1.1) typed mission/hypothesis/plan/manuscript lifecycle tools:
		"create_mission": false, "start_mission": false, "step_mission": false,
		"pause_mission": false, "stop_mission": false, "get_mission_report": false,
		"create_hypothesis": false, "create_plan": false, "list_manuscripts": false,
	}
	for _, d := range defs {
		fn, _ := d["function"].(map[string]any)
		name, _ := fn["name"].(string)
		if _, ok := want[name]; ok {
			want[name] = true
		} else {
			t.Errorf("unexpected tool exposed to copilot: %q", name)
		}
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("copilot missing tool %q", name)
		}
	}
	if len(r.DefinitionsForLLM("stranger")) != 0 {
		t.Error("unlisted roles must see zero tools")
	}
}

func TestToolDispatchRefusalsNoDeps(t *testing.T) {
	s := &Server{}
	r := s.registerAgentTools()
	ctx := context.Background()
	if _, err := r.Dispatch(ctx, CopilotRole, tools.Call{Name: "ghost", Arguments: `{}`}); err == nil {
		t.Error("unknown tool must refuse")
	}
	if _, err := r.Dispatch(ctx, "stranger", tools.Call{Name: "get_anchor", Arguments: `{"molecule":"H2"}`}); err == nil {
		t.Error("unauthorized role must refuse")
	}
	// Nil bridge: honest refusal, never invented numbers, never a panic.
	_, err := r.Dispatch(ctx, CopilotRole, tools.Call{Name: "get_anchor", Arguments: `{"molecule":"H2"}`})
	if err == nil || !strings.Contains(err.Error(), "bridge unavailable") {
		t.Errorf("expected bridge-unavailable refusal, got %v", err)
	}
}

func TestResolveWithToolsDegrades(t *testing.T) {
	base := []llm.ChatMessage{{Role: "user", Content: "hi"}}
	s := &Server{}
	if out, _ := s.resolveWithTools(context.Background(), "sess", base); len(out) != len(base) {
		t.Error("nil registry must return base unchanged")
	}
	s.toolRegistry = s.registerAgentTools()
	if out, _ := s.resolveWithTools(context.Background(), "sess", base); len(out) != len(base) {
		t.Error("nil LLM client must return base unchanged")
	}
}

func TestSubmitLocalSimTool(t *testing.T) {
	s := &Server{}
	r := s.registerAgentTools()
	defs := r.DefinitionsForLLM(CopilotRole)
	found := false
	for _, d := range defs {
		fn, _ := d["function"].(map[string]any)
		if fn["name"] == "submit_local_sim" {
			found = true
		}
	}
	if !found {
		t.Fatal("copilot must see submit_local_sim")
	}
	for _, role := range []string{"ansatz-scout", "device-auditor"} {
		for _, d := range r.DefinitionsForLLM(role) {
			fn, _ := d["function"].(map[string]any)
			if fn["name"] == "submit_local_sim" {
				t.Errorf("turn role %q must never see the submit tool", role)
			}
		}
	}
	// Empty QASM refuses before any runner is touched (nil-safe: the
	// refusal happens on validation, so no jobRunner is needed).
	_, err := r.Dispatch(context.Background(), CopilotRole, mustCall("submit_local_sim", `{"session_id":"s","qasm":"  "}`))
	if err == nil || !strings.Contains(err.Error(), "must not be empty") {
		t.Errorf("expected empty-QASM refusal, got %v", err)
	}
	_, err = r.Dispatch(context.Background(), CopilotRole, mustCall("submit_local_sim", `{"session_id":"s","qasm":"OPENQASM 2.0;","shots":99999}`))
	if err == nil || !strings.Contains(err.Error(), "capped at 4096") {
		t.Errorf("expected shots-cap refusal, got %v", err)
	}
}

func TestRecallMemoryTool(t *testing.T) {
	s := &Server{}
	r := s.registerAgentTools()
	// W0.6: ghost sessions refuse instead of resolving to the default
	// tenant — the old fallback leaked one lab's memories to another's
	// probe. (Empty stores still read empty; that path needs a session.)
	out, err := r.Dispatch(context.Background(), CopilotRole,
		mustCall("recall_memory", `{"session_id":"missing","query":"H2 anchor"}`))
	if err == nil {
		t.Fatalf("ghost recall must refuse, got %v", out)
	} else if !strings.Contains(err.Error(), "unknown session") {
		t.Fatalf("refusal must name the ghost, got %v", err)
	}
	// Missing query refuses (required field).
	if _, err := r.Dispatch(context.Background(), CopilotRole,
		mustCall("recall_memory", `{"session_id":"s"}`)); err == nil {
		t.Error("missing query must refuse")
	}
	// Turn roles may recall; nobody unlisted may.
	for _, role := range []string{"ansatz-scout", "epistemic-scribe"} {
		seen := false
		for _, d := range r.DefinitionsForLLM(role) {
			fn, _ := d["function"].(map[string]any)
			if fn["name"] == "recall_memory" {
				seen = true
			}
		}
		if !seen {
			t.Errorf("role %q must see recall_memory", role)
		}
	}
}

// The registry is the only enforcement plane: tribunal roles observe
// read-only (submit_local_sim is copilot-only), unknown tools and unknown
// roles are denied before any handler runs.
func TestRegistryReplacesAllowLists(t *testing.T) {
	s := &Server{}
	r := s.registerAgentTools()
	ctx := context.Background()

	defNames := func(role string) map[string]bool {
		out := map[string]bool{}
		for _, d := range r.DefinitionsForLLM(role) {
			fn, _ := d["function"].(map[string]any)
			name, _ := fn["name"].(string)
			out[name] = true
		}
		return out
	}
	copilot := defNames(CopilotRole)
	if !copilot["submit_local_sim"] {
		t.Error("copilot must be granted submit_local_sim")
	}
	if !copilot["run_experiment"] {
		t.Error("copilot must be granted run_experiment")
	}
	for _, role := range []string{"ansatz-scout", "disconfirmation-officer", "device-auditor", "epistemic-scribe"} {
		defs := defNames(role)
		if defs["submit_local_sim"] {
			t.Errorf("tribunal role %s must not be granted submit_local_sim", role)
		}
		if defs["run_experiment"] {
			t.Errorf("tribunal role %s must not be granted run_experiment", role)
		}
		if !defs["recall_memory"] {
			t.Errorf("tribunal role %s must be granted recall_memory", role)
		}
		if _, err := r.Dispatch(ctx, role, mustCall("submit_local_sim", `{}`)); err == nil ||
			!strings.Contains(err.Error(), "may not call") {
			t.Errorf("tribunal role %s submit must be denied at the gate, got: %v", role, err)
		}
	}

	if _, err := r.Dispatch(ctx, CopilotRole, mustCall("sign_spend_mandate", `{}`)); err == nil ||
		!strings.Contains(err.Error(), "unknown tool") {
		t.Errorf("unknown tool must be denied even for copilot, got: %v", err)
	}
	if _, err := r.Dispatch(ctx, "ghost-role", mustCall("get_anchor", `{}`)); err == nil {
		t.Error("unknown role must be denied everything")
	}
}

// W0.6: the tool rail gates on session existence and membership — ghosts
// refuse everywhere, and a job id from another session refuses even when
// the id itself is valid.
func TestToolSessionGates(t *testing.T) {
	l, err := ledger.OpenLedger(t.TempDir() + "/tools-gate.db")
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	sm := session.NewManager(l)
	tm := tenants.NewManager(l)
	for _, lab := range []string{"lab-a", "lab-b"} {
		if _, err := tm.CreateTenant(lab, lab); err != nil {
			t.Fatalf("seed tenant %s: %v", lab, err)
		}
	}
	if _, err := sm.EnsureSessionWithID("sess-a", "a", 100.0, "lab-a"); err != nil {
		t.Fatalf("seed a: %v", err)
	}
	if _, err := sm.EnsureSessionWithID("sess-b", "b", 100.0, "lab-b"); err != nil {
		t.Fatalf("seed b: %v", err)
	}
	if _, err := l.DB().Exec(`INSERT INTO jobs (id, session_id, status, job_type, params_json, created_at) VALUES ('job-a1', 'sess-a', 'JOB_STATUS_COMPLETED', 'circuit_run', '{}', CURRENT_TIMESTAMP)`); err != nil {
		t.Fatalf("seed job: %v", err)
	}
	s := &Server{ledger: l, sessionMgr: sm, jobRunner: jobs.NewRunner(l, nil, 1)}
	r := s.registerAgentTools()
	ctx := context.Background()

	// Ghost session: every session-scoped read refuses.
	for _, call := range []tools.Call{
		mustCall("get_campaign", `{"session_id":"ghost"}`),
		mustCall("list_jobs", `{"session_id":"ghost"}`),
		mustCall("recent_events", `{"session_id":"ghost"}`),
		mustCall("recall_memory", `{"session_id":"ghost","query":"x"}`),
		mustCall("get_job", `{"job_id":"job-a1","session_id":"ghost"}`),
	} {
		if _, err := r.Dispatch(ctx, CopilotRole, call); err == nil {
			t.Errorf("tool %s must refuse ghosts", call.Name)
		} else if !strings.Contains(err.Error(), "unknown session") {
			t.Errorf("tool %s refusal must name the ghost, got %v", call.Name, err)
		}
	}

	// Cross-session job read refuses even with a valid id + live session.
	if _, err := r.Dispatch(ctx, CopilotRole, mustCall("get_job", `{"job_id":"job-a1","session_id":"sess-b"}`)); err == nil {
		t.Fatalf("cross-session get_job must refuse")
	} else if !strings.Contains(err.Error(), "another session") {
		t.Fatalf("refusal must name the boundary, got %v", err)
	}

	// Same-session reads proceed (empty store reads empty, never an error).
	if _, err := r.Dispatch(ctx, CopilotRole, mustCall("recall_memory", `{"session_id":"sess-a","query":"H2"}`)); err != nil {
		t.Fatalf("same-session recall on empty store must succeed empty, got %v", err)
	}
	out, err := r.Dispatch(ctx, CopilotRole, mustCall("get_job", `{"job_id":"job-a1","session_id":"sess-a"}`))
	if err != nil {
		t.Fatalf("same-session get_job must succeed, got %v", err)
	}
	if m, ok := out.(map[string]any); !ok || m["id"] != "job-a1" {
		t.Fatalf("unexpected shape: %v", out)
	}
}

// TestWave0CopilotSessionContainmentAndSubmitAutonomy pins P0-03:
// 1. Authorized session context prevents cross-session pivots across all tools.
// 2. submit_local_sim checks session existence and dispatch autonomy.
func TestWave0CopilotSessionContainmentAndSubmitAutonomy(t *testing.T) {
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	l, err := ledger.OpenLedger(t.TempDir() + "/copilot-containment.db")
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()
	sm := session.NewManager(l)
	tm := tenants.NewManager(l)
	for _, tc := range []struct{ id, tenant string }{
		{"sess-a", "lab-a"}, {"sess-b", "lab-b"},
	} {
		if _, err := tm.CreateTenant(tc.tenant, tc.tenant); err != nil {
			t.Fatalf("seed tenant: %v", err)
		}
		if _, err := sm.EnsureSessionWithID(tc.id, tc.id, 50.0, tc.tenant); err != nil {
			t.Fatalf("seed session: %v", err)
		}
	}
	if _, err := l.DB().Exec(`UPDATE tenants SET autonomy_level = 'L0' WHERE id = 'lab-a'`); err != nil {
		t.Fatalf("set autonomy: %v", err)
	}
	s := &Server{ledger: l, sessionMgr: sm, tenantMgr: tm, jobRunner: jobs.NewRunner(l, nil, 1)}
	r := s.registerAgentTools()

	// Context bound to sess-a MUST refuse any tool call attempting to read or write sess-b.
	boundCtx := withAuthorizedToolSession(context.Background(), "sess-a")
	for _, call := range []tools.Call{
		mustCall("get_campaign", `{"session_id":"sess-b"}`),
		mustCall("list_jobs", `{"session_id":"sess-b"}`),
		mustCall("recent_events", `{"session_id":"sess-b"}`),
		mustCall("recall_memory", `{"session_id":"sess-b","query":"x"}`),
		mustCall("get_job", `{"job_id":"job-b","session_id":"sess-b"}`),
		mustCall("submit_local_sim", `{"session_id":"sess-b","qasm":"OPENQASM 2.0;"}`),
		mustCall("run_experiment", `{"session_id":"sess-b","spec":{"kind":"vqe"}}`),
	} {
		if _, err := r.Dispatch(boundCtx, CopilotRole, call); err == nil {
			t.Errorf("tool %s allowed cross-session pivot to sess-b", call.Name)
		} else if !strings.Contains(err.Error(), "cross-session tool call refused") {
			t.Errorf("tool %s expected cross-session refusal, got %v", call.Name, err)
		}
	}

	// submit_local_sim on same session with autonomy='suggest' must refuse dispatch!
	if _, err := r.Dispatch(boundCtx, CopilotRole, mustCall("submit_local_sim", `{"session_id":"sess-a","qasm":"OPENQASM 2.0;"}`)); err == nil {
		t.Fatalf("submit_local_sim must refuse when tenant autonomy is 'suggest'")
	} else if !strings.Contains(strings.ToLower(err.Error()), "autonomy") && !strings.Contains(strings.ToLower(err.Error()), "suggest") && !strings.Contains(strings.ToLower(err.Error()), "refused") {
		t.Logf("submit_local_sim refused with: %v", err)
	}
}
