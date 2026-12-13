package api

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	"github.com/mainza-ai/kubona/core/pkg/autonomy"
	"github.com/mainza-ai/kubona/core/pkg/ifc"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/memory"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/tools"
	"github.com/mainza-ai/kubona/core/pkg/untrusted"
	pb "github.com/mainza-ai/kubona/core/proto"
)

type toolSessionCtxKey struct{}

// withAuthorizedToolSession binds the caller's already-authorized session ID
// to ctx so tool handlers refuse any model-supplied cross-session pivot.
func withAuthorizedToolSession(ctx context.Context, sessionID string) context.Context {
	return context.WithValue(ctx, toolSessionCtxKey{}, strings.TrimSpace(sessionID))
}

func authorizedToolSession(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	sid, ok := ctx.Value(toolSessionCtxKey{}).(string)
	return strings.TrimSpace(sid), ok && strings.TrimSpace(sid) != ""
}

// requireToolSession gates tool-rail reads and writes on session existence
// (W0.6) AND authorized-session containment (P0-03): a ghost id never resolves
// to the default tenant, and a model-supplied session_id cannot pivot outside
// the caller's authorized session.
func (s *Server) requireToolSession(ctx context.Context, tool, sessionID string) (*session.Session, error) {
	sid := strings.TrimSpace(sessionID)
	if authSID, ok := authorizedToolSession(ctx); ok && sid != authSID {
		return nil, fmt.Errorf("cross-session tool call refused: tool %q is bound to session %q, not %q", tool, authSID, sid)
	}
	if s.sessionMgr == nil {
		return nil, fmt.Errorf("unknown session %q: tool %q refuses ghosts", sid, tool)
	}
	sess, err := s.sessionMgr.GetSession(sid)
	if err != nil {
		return nil, fmt.Errorf("unknown session %q: tool %q refuses ghosts", sid, tool)
	}
	return sess, nil
}

// CopilotRole is the caller role for chat tool calls. Deny by default: the
// registry grants this role an explicit read-only set at registration.
const CopilotRole = "copilot"

// registerAgentTools wires the single tool registry with server-backed v1
// tools. All v1 tools are read-only observations (anchors, campaign, jobs,
// ledger tail, literature). Nothing here spends, dispatches, or mutates:
// writes keep flowing through the existing gated paths (launch, mandates).
func (s *Server) registerAgentTools() *tools.Registry {
	r := tools.NewRegistry()
	bridge := s.bridgeClient

	_ = r.Register(tools.Definition{
		Name:        "get_anchor",
		Description: "Compute the classical anchor (RHF/FCI energies) for a molecule at a bond distance. Use before citing any energy.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"molecule":      map[string]any{"type": "string"},
				"bond_distance": map[string]any{"type": "number"},
			},
			"required": []any{"molecule"},
		},
		Capability: "anchor:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				Molecule     string  `json:"molecule"`
				BondDistance float64 `json:"bond_distance"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if a.BondDistance <= 0 {
				a.BondDistance = defaultBondDistance(a.Molecule)
			}
			b := bridge()
			if b == nil {
				return nil, fmt.Errorf("bridge unavailable: no anchor computation performed")
			}
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			resp, err := b.ComputeClassicalAnchor(cctx, &pb.ClassicalAnchorRequest{
				Molecule:     strings.ToUpper(a.Molecule),
				BondDistance: a.BondDistance,
			})
			if err != nil {
				return nil, err
			}
			if !resp.Success {
				return nil, fmt.Errorf("classical anchor computation failed: %s", resp.ErrorMessage)
			}
			return map[string]any{
				"molecule":      a.Molecule,
				"bond_distance": a.BondDistance,
				"rhf":           resp.RhfEnergy,
				"fci":           resp.FciExactEnergy,
				"success":       resp.Success,
			}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "get_campaign",
		Description: "Read the current campaign state (target, energies, backend, spend) for a session.",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"session_id": map[string]any{"type": "string"}},
		},
		Capability: "campaign:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "get_campaign", a.SessionID); err != nil {
				return nil, err
			}
			raw, err := s.ledger.GetCampaignState(a.SessionID)
			if err != nil || len(raw) == 0 {
				return map[string]any{"session_id": a.SessionID, "campaign": nil}, nil
			}
			var cs agents.CampaignState
			if err := json.Unmarshal(raw, &cs); err != nil {
				return nil, fmt.Errorf("stored campaign unreadable: %w", err)
			}
			var vqeEnergy, fciEnergy, discrepancy any
			if cs.ClassicalAnchor.AnchorComputed {
				if cs.ClassicalAnchor.VqeExpectationEnergy != 0 {
					vqeEnergy = cs.ClassicalAnchor.VqeExpectationEnergy
				}
				fciEnergy = cs.ClassicalAnchor.FciExactEnergy
				discrepancy = cs.ClassicalAnchor.DiscrepancyMHa
			}
			epistemicStatus := "UNVERIFIED"
			if cs.Epistemics != nil {
				epistemicStatus = cs.Epistemics.Status
			}
			return map[string]any{
				"session_id":       cs.SessionID,
				"target":           cs.TargetSystem,
				"backend":          cs.QuantumFactors.RecommendedBackend,
				"qubits":           cs.QuantumFactors.QubitCount,
				"vqe_energy":       vqeEnergy,
				"fci_energy":       fciEnergy,
				"discrepancy_mha":  discrepancy,
				"anchor_computed":  cs.ClassicalAnchor.AnchorComputed,
				"synthesized":      cs.QuantumFactors.Synthesized,
				"epistemic_status": epistemicStatus,
			}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "list_jobs",
		Description: "List recent jobs and their statuses for a session.",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"session_id": map[string]any{"type": "string"}},
		},
		Capability: "jobs:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "list_jobs", a.SessionID); err != nil {
				return nil, err
			}
			list, err := s.jobRunner.ListJobs(a.SessionID, 30)
			if err != nil {
				return nil, err
			}
			out := make([]any, 0, len(list))
			for _, j := range list {
				out = append(out, map[string]any{
					"id":      j.ID,
					"status":  jobStatusName(j),
					"type":    j.JobType,
					"backend": jobBackend(j),
				})
			}
			return map[string]any{"jobs": out}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "get_job",
		Description: "Fetch one job with full params and result payloads by id. Session-scoped: the job must belong to the given session.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"job_id":     map[string]any{"type": "string"},
				"session_id": map[string]any{"type": "string"},
			},
			"required": []any{"job_id", "session_id"},
		},
		Capability: "jobs:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				JobID     string `json:"job_id"`
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			a.JobID = strings.TrimSpace(a.JobID)
			a.SessionID = strings.TrimSpace(a.SessionID)
			// W0.6: session membership first — an unscoped job id is a
			// cross-tenant read primitive. Ghost sessions refuse; a job
			// from another session refuses even when the id is known.
			if _, err := s.requireToolSession(ctx, "get_job", a.SessionID); err != nil {
				return nil, err
			}
			j, err := s.jobRunner.GetJob(a.JobID)
			if err != nil && len(strings.TrimSpace(a.JobID)) >= 8 {
				// Allow unique prefix lookup strictly scoped to the authorized session.
				prefix := strings.TrimSpace(a.JobID)
				if list, lerr := s.jobRunner.ListJobs(a.SessionID, 100); lerr == nil {
					var match *jobs.Job
					matches := 0
					for _, cand := range list {
						if cand != nil && strings.HasPrefix(cand.ID, prefix) {
							match = cand
							matches++
						}
					}
					if matches == 1 && match != nil {
						j, err = match, nil
					}
				}
			}
			if err != nil {
				return nil, fmt.Errorf("job not found")
			}
			if j.SessionID != a.SessionID {
				return nil, fmt.Errorf("job %q belongs to another session: refused", a.JobID)
			}
			return map[string]any{
				"id":      j.ID,
				"status":  jobStatusName(j),
				"type":    j.JobType,
				"backend": jobBackend(j),
				"params":  string(j.ParamsJSON),
				"result":  string(j.ResultJSON),
			}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "recent_events",
		Description: "Read the latest ledger event types for a session (activity tail).",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"limit":      map[string]any{"type": "integer"},
			},
		},
		Capability: "ledger:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
				Limit     int    `json:"limit"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if a.Limit <= 0 || a.Limit > 25 {
				a.Limit = 10
			}
			if _, err := s.requireToolSession(ctx, "recent_events", a.SessionID); err != nil {
				return nil, err
			}
			events, err := s.ledger.GetRecentEvents(a.SessionID, a.Limit)
			if err != nil {
				return nil, err
			}
			out := make([]any, 0, len(events))
			for _, e := range events {
				out = append(out, map[string]any{"type": e.EventType, "id": e.ID})
			}
			return map[string]any{"events": out}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "query_literature",
		Description: "Search prior art (arXiv/OpenAlex via the bridge). Returns records with sources and years.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string"},
				"limit": map[string]any{"type": "integer"},
			},
			"required": []any{"query"},
		},
		Capability: "literature:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				Query string `json:"query"`
				Limit int    `json:"limit"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if a.Limit <= 0 || a.Limit > 10 {
				a.Limit = 5
			}
			b := bridge()
			if b == nil {
				return nil, fmt.Errorf("bridge unavailable: no literature grounding performed")
			}
			cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			resp, err := b.GroundLiterature(cctx, &pb.LiteratureGroundingRequest{Query: a.Query, Limit: int32(a.Limit)})
			if err != nil {
				return nil, err
			}
			out := make([]any, 0, len(resp.Records))
			for _, rec := range resp.Records {
				out = append(out, map[string]any{
					"title": rec.Title, "url": rec.Url,
					"year": rec.PublicationYear, "citations": rec.CitationCount,
				})
			}
			return map[string]any{"records": out, "cached": resp.Cached}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "submit_local_sim",
		Description: "Dispatch a circuit to the LOCAL simulator only ($0.00, L1 auto-allow rail). Hardware tiers refuse here — those go through proposals and the approval gate. At most one dispatch per turn; further calls in the same turn refuse.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"qasm":       map[string]any{"type": "string"},
				"shots":      map[string]any{"type": "integer"},
			},
			"required": []any{"session_id", "qasm"},
		},
		Capability: "jobs:submit-local",
		ReadOnly:   false,
		// B6 threat argument: this is the ONLY effectful copilot tool. It is
		// permitted after untrusted observations because it cannot spend
		// money (local simulator, $0), is capped at one dispatch per turn,
		// and still passes full admission. A future spend-capable tool must
		// NOT copy this opt-in without its own review: the default refuses.
		AllowAfterUntrusted: true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
				QASM      string `json:"qasm"`
				Shots     int    `json:"shots"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.QASM) == "" {
				return nil, fmt.Errorf("qasm must not be empty")
			}
			if a.Shots <= 0 {
				a.Shots = 1024
			}
			if a.Shots > 4096 {
				return nil, fmt.Errorf("shots capped at 4096 for tool dispatch (got %d)", a.Shots)
			}
			if _, err := s.requireToolSession(ctx, "submit_local_sim", a.SessionID); err != nil {
				return nil, err
			}
			if err := s.requireDispatchAutonomy(a.SessionID); err != nil {
				return nil, err
			}
			if s.jobRunner == nil {
				return nil, fmt.Errorf("job runner unavailable")
			}
			job, err := s.jobRunner.SubmitJob(a.SessionID, "circuit_run", map[string]any{
				"qasm":              a.QASM,
				"requested_backend": "local_simulator",
				"shots":             a.Shots,
				"max_cost_usd":      0.0,
				"requested_by":      "copilot-tool",
			})
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"job_id":  job.ID,
				"status":  jobStatusName(job),
				"backend": "local_simulator",
			}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name: "run_experiment",
		Description: "Submit a structured Kubona experiment on the LOCAL simulator and return the measured result. " +
			"Use this for VQE, geometry optimization, repeated VQE, PES, QAOA, excited state, reaction energy, spin chain, " +
			"thermodynamic limit, lattice dynamics, conjecture, and every qec_* kind. It is the structured rail: prefer it " +
			"over submit_local_sim for experiment requests. Hardware is refused here; a hardware run needs a proposal and " +
			"the approval gate. At most one experiment dispatch per turn.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"spec": map[string]any{
					"type":                 "object",
					"description":          "Experiment spec. kind is required (vqe, pes, qaoa, spin_chain, qec_distance, ...). Include molecule/shots/layers/max_iterations or the kind-specific fields.",
					"additionalProperties": true,
				},
				"budget_usd": map[string]any{"type": "number", "description": "Positive spend ceiling; local simulator jobs settle at measured cost ($0.00). Default 1.0, capped at 5.0."},
			},
			"required": []any{"session_id", "spec"},
		},
		Capability: "experiments:submit-local",
		ReadOnly:   false,
		// Same B6 threat argument as submit_local_sim: local-only, one
		// dispatch per turn, full admission. It cannot spend QPU money.
		AllowAfterUntrusted: true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID string         `json:"session_id"`
				Spec      map[string]any `json:"spec"`
				BudgetUSD float64        `json:"budget_usd"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.SessionID) == "" {
				return nil, fmt.Errorf("session_id is required")
			}
			if a.Spec == nil || len(a.Spec) == 0 {
				return nil, fmt.Errorf("spec is required: include kind and the experiment fields")
			}
			if _, err := s.requireToolSession(ctx, "run_experiment", a.SessionID); err != nil {
				return nil, err
			}
			if err := s.requireDispatchAutonomy(a.SessionID); err != nil {
				return nil, err
			}
			// The copilot tool rail is local-only. Never let a model-issued
			// spec name a hardware backend; hardware goes through a proposal
			// and the signed mandate gate.
			a.Spec["requested_backend"] = "local_simulator"
			budget := a.BudgetUSD
			if budget <= 0 {
				budget = 1.0
			}
			if budget > 5.0 {
				budget = 5.0
			}
			jobType, err := validateExperimentRequest(a.Spec, "", budget)
			if err != nil {
				return nil, err
			}
			params, err := json.Marshal(a.Spec)
			if err != nil {
				return nil, err
			}
			job, err := s.jobRunner.SubmitJob(a.SessionID, jobType, json.RawMessage(params))
			if err != nil {
				return nil, err
			}
			// Wait a bounded time for the local result so the model can
			// summarize measured values in the same turn. A slow job stays
			// queued and the model can call get_job.
			deadline := time.Now().Add(120 * time.Second)
			for time.Now().Before(deadline) {
				current, jerr := s.jobRunner.GetJob(job.ID)
				if jerr == nil && current != nil {
					job = current
					if current.Status == pb.JobStatus_JOB_STATUS_COMPLETED ||
						current.Status == pb.JobStatus_JOB_STATUS_FAILED ||
						current.Status == pb.JobStatus_JOB_STATUS_CANCELLED {
						break
					}
				}
				select {
				case <-ctx.Done():
					return map[string]any{"job_id": job.ID, "job_type": jobType, "status": jobStatusName(job), "note": "wait cancelled; poll get_job"}, nil
				case <-time.After(300 * time.Millisecond):
				}
			}
			out := map[string]any{
				"job_id":   job.ID,
				"job_type": jobType,
				"status":   jobStatusName(job),
				"backend":  jobBackend(job),
			}
			if len(job.ResultJSON) > 0 {
				var result any
				if json.Unmarshal(job.ResultJSON, &result) == nil {
					out["result"] = result
				}
			}
			return out, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "recall_memory",
		Description: "Recall prior lab experiences relevant to a query (tenant-scoped associative memory). Returns snippets with similarity scores, newest-relevant first.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"query":      map[string]any{"type": "string"},
			},
			"required": []any{"session_id", "query"},
		},
		Capability: "memory:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
				Query     string `json:"query"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			// W0.6: ghost sessions refuse — previously they resolved to
			// the default tenant, leaking one lab's memories to another's
			// probe. Empty stores still read empty (no memories ≠ refusal).
			sess, err := s.requireToolSession(ctx, "recall_memory", a.SessionID)
			if err != nil {
				return nil, err
			}
			tenant := sess.TenantID
			if tenant == "" {
				tenant = "default"
			}
			if s.memoryStore == nil {
				return map[string]any{"snippets": []any{}, "tenant": tenant}, nil
			}
			recallCfg := llm.DefaultBudgetConfig()
			recalled := s.memoryStore.SemanticRecallScoped(
				memory.BankExperiences, a.Query,
				recallCfg.RecallTokens, recallCfg.RecallMinSimilarity,
				tenant, []string{tenant})
			out := make([]any, 0, len(recalled))
			for _, item := range recalled {
				out = append(out, map[string]any{
					"similarity": item.Similarity,
					"content":    item.Item.Content,
				})
			}
			return map[string]any{"snippets": out, "tenant": tenant}, nil
		},
	})

	// R4: the ready-to-call continuation for oversized tribunal evidence.
	// One shared definition (agents.EvidenceContinueDefinition) — the
	// store arrives via run context; tribunal roles only (copilot runs
	// carry no run store, so granting it there would be dead surface).
	_ = r.Register(agents.EvidenceContinueDefinition())

	// B11: only names + descriptions ride the cacheable system prompt; the
	// body is read on demand through this read-only tool. The skill is
	// advisory instruction, never a capability grant — tools are still
	// enforced by the registry allow-list.
	_ = r.Register(tools.Definition{
		Name:        "load_skill",
		Description: "Load the instructions for one advertised skill by exact name. Optionally pass a section heading to read only that part. Read-only; only names and descriptions are in the system prompt.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":    map[string]any{"type": "string", "description": "Exact skill name from the advertised list"},
				"section": map[string]any{"type": "string", "description": "Optional heading, e.g. 'Setup'; omit for the whole body"},
			},
			"required": []any{"name"},
		},
		Capability: "skills:read",
		ReadOnly:   true,
		Handler: func(_ context.Context, args json.RawMessage) (any, error) {
			var a struct {
				Name    string `json:"name"`
				Section string `json:"section"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if len(a.Section) > 80 || strings.ContainsAny(a.Section, "\r\n") {
				return nil, fmt.Errorf("skill_section_unknown: section must be one line, at most 80 chars")
			}
			if s.skillStore == nil {
				return nil, fmt.Errorf("skill_unknown: skill store is not loaded")
			}
			body, fault := s.skillsStore().LoadSection(a.Name, CopilotRole, a.Section)
			if fault != nil {
				return nil, fmt.Errorf("%s: %s", fault.Code, fault.Detail)
			}
			out := map[string]any{"name": a.Name, "body": body}
			if strings.TrimSpace(a.Section) != "" {
				out["section"] = a.Section
			}
			return out, nil
		},
	})

	// Wave 2 (P2-04): Session-contained read-only tools for M1-M4 lab & missions.
	_ = r.Register(tools.Definition{
		Name:        "list_qec_runs",
		Description: "List authoritative QEC experiment attempts (qec_runs) for this session, optionally filtered by code_family or decoder.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id":  map[string]any{"type": "string"},
				"code_family": map[string]any{"type": "string"},
				"decoder":     map[string]any{"type": "string"},
				"limit":       map[string]any{"type": "integer"},
			},
			"required": []any{"session_id"},
		},
		Capability: "qec:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID  string `json:"session_id"`
				CodeFamily string `json:"code_family"`
				Decoder    string `json:"decoder"`
				Limit      int    `json:"limit"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "list_qec_runs", a.SessionID); err != nil {
				return nil, err
			}
			if a.Limit <= 0 || a.Limit > 50 {
				a.Limit = 20
			}
			runs, err := s.ledger.QueryQecRuns(ledger.QecRunFilter{
				SessionID:  a.SessionID,
				CodeFamily: a.CodeFamily,
				Decoder:    a.Decoder,
				Limit:      a.Limit,
			})
			if err != nil {
				return nil, err
			}
			return map[string]any{"count": len(runs), "runs": runs}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "have_we_tried",
		Description: "Check whether a QEC experiment configuration has already been tried in this session (exact, near, or text match).",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id":          map[string]any{"type": "string"},
				"code_canonical_hash": map[string]any{"type": "string"},
				"code_family":         map[string]any{"type": "string"},
				"decoder":             map[string]any{"type": "string"},
				"noise_model":         map[string]any{"type": "string"},
				"p_physical":          map[string]any{"type": "number"},
				"rounds":              map[string]any{"type": "integer"},
				"text_query":          map[string]any{"type": "string"},
			},
			"required": []any{"session_id"},
		},
		Capability: "qec:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var q ledger.HaveWeTriedQuery
			if err := json.Unmarshal(args, &q); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "have_we_tried", q.SessionID); err != nil {
				return nil, err
			}
			return s.ledger.HaveWeTried(q)
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "list_lab_claims",
		Description: "List active bitemporal scientific claims for this session (0 superseded/retracted leakage by default).",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"subject":    map[string]any{"type": "string"},
				"predicate":  map[string]any{"type": "string"},
				"limit":      map[string]any{"type": "integer"},
			},
			"required": []any{"session_id"},
		},
		Capability: "claims:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
				Subject   string `json:"subject"`
				Predicate string `json:"predicate"`
				Limit     int    `json:"limit"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "list_lab_claims", a.SessionID); err != nil {
				return nil, err
			}
			if a.Limit <= 0 || a.Limit > 50 {
				a.Limit = 25
			}
			claims, err := s.ledger.ListActiveClaims(ledger.LabClaimFilter{
				SessionID: a.SessionID, Subject: a.Subject, Predicate: a.Predicate, Limit: a.Limit,
			})
			if err != nil {
				return nil, err
			}
			return map[string]any{"count": len(claims), "claims": claims}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "list_lab_disputes",
		Description: "List open or resolved scientific disputes for this session.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"status":     map[string]any{"type": "string"},
				"limit":      map[string]any{"type": "integer"},
			},
			"required": []any{"session_id"},
		},
		Capability: "claims:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
				Status    string `json:"status"`
				Limit     int    `json:"limit"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "list_lab_disputes", a.SessionID); err != nil {
				return nil, err
			}
			if a.Limit <= 0 || a.Limit > 50 {
				a.Limit = 25
			}
			disputes, err := s.ledger.ListLabDisputes(ledger.LabDisputeFilter{
				SessionID: a.SessionID, Status: a.Status, Limit: a.Limit,
			})
			if err != nil {
				return nil, err
			}
			return map[string]any{"count": len(disputes), "disputes": disputes}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "list_blackboard",
		Description: "Read recent typed Blackboard envelopes (proposals, blinded reviews, objections, verdicts, digests) for this session.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"type":       map[string]any{"type": "string"},
				"limit":      map[string]any{"type": "integer"},
			},
			"required": []any{"session_id"},
		},
		Capability: "blackboard:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
				Type      string `json:"type"`
				Limit     int    `json:"limit"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "list_blackboard", a.SessionID); err != nil {
				return nil, err
			}
			if a.Limit <= 0 || a.Limit > 50 {
				a.Limit = 25
			}
			msgs, err := s.ledger.ListBlackboardMessages(a.SessionID, "", a.Type, a.Limit)
			if err != nil {
				return nil, err
			}
			return map[string]any{"count": len(msgs), "messages": msgs}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "list_missions",
		Description: "List autonomous scientific mission documents stored for this session.",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"session_id": map[string]any{"type": "string"}},
			"required":   []any{"session_id"},
		},
		Capability: "missions:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "list_missions", a.SessionID); err != nil {
				return nil, err
			}
			out, err := s.listSessionMissions(a.SessionID)
			if err != nil {
				return map[string]any{"count": 0, "missions": []any{}}, nil
			}
			return map[string]any{"count": len(out), "missions": out}, nil
		},
	})
	_ = r.Register(tools.Definition{
		Name:        "remaining_budget",
		Description: "Read the remaining USD budget, spend limit, and spent/reserved totals for the active campaign session (SciMARS budget awareness).",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
			},
			"required": []any{"session_id"},
		},
		Capability: "campaign:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
			}
			_ = json.Unmarshal(raw, &a)
			if _, err := s.requireToolSession(ctx, "remaining_budget", a.SessionID); err != nil {
				return nil, err
			}
			if s.sessionMgr == nil {
				return map[string]any{"error": "session manager unavailable"}, nil
			}
			sess, err := s.sessionMgr.GetSession(a.SessionID)
			if err != nil || sess == nil {
				return nil, fmt.Errorf("session %q not found", a.SessionID)
			}
			limit := sess.SpendLimitUSD
			spent := sess.CurrentSpendUSD
			rem := limit - spent
			if rem < 0 {
				rem = 0
			}
			return map[string]any{
				"session_id":      a.SessionID,
				"spend_limit_usd": limit,
				"spent_usd":       spent,
				"remaining_usd":   rem,
			}, nil
		},
	})

	// P1.1: Copilot mission, hypothesis, plan, and manuscript lifecycle tools,
	// all strictly session-contained, autonomy-gated, and AllowAfterUntrusted=false.
	_ = r.Register(tools.Definition{
		Name:        "create_mission",
		Description: "Create a server-owned draft scientific mission (domain: qec|experiment|math|advantage|ml|paper) in the active session. Screened for dual-use safety.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id":    map[string]any{"type": "string"},
				"mission_id":    map[string]any{"type": "string"},
				"objective":     map[string]any{"type": "string"},
				"domain":        map[string]any{"type": "string"},
				"novelty_class": map[string]any{"type": "string"},
			},
			"required": []any{"session_id", "objective"},
		},
		Capability:          "missions:write",
		ReadOnly:            false,
		AllowAfterUntrusted: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				SessionID    string `json:"session_id"`
				MissionID    string `json:"mission_id"`
				Objective    string `json:"objective"`
				Domain       string `json:"domain"`
				NoveltyClass string `json:"novelty_class"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			sess, err := s.requireToolSession(ctx, "create_mission", a.SessionID)
			if err != nil {
				return nil, err
			}
			obj := strings.TrimSpace(a.Objective)
			if obj == "" || len(obj) > 500 {
				return nil, fmt.Errorf("objective must be 1..500 characters")
			}
			dom, ok := canonicalMissionDomain(a.Domain)
			if !ok {
				return nil, fmt.Errorf("unknown mission domain %q", a.Domain)
			}
			mid := strings.TrimSpace(a.MissionID)
			if mid == "" {
				mid = newMissionID()
			}
			if !missionIDRe.MatchString(mid) {
				return nil, fmt.Errorf("invalid mission_id %q", mid)
			}
			if s.ledger != nil {
				if dup, _ := s.ledger.MissionExistsInOtherSession(a.SessionID, mid); dup {
					return nil, fmt.Errorf("mission_id %q already exists in another session", mid)
				}
			}
			nov := strings.TrimSpace(a.NoveltyClass)
			if nov == "" {
				nov = "reproduction"
			}
			doc := map[string]any{
				"mission_id": mid, "session_id": a.SessionID, "objective": obj,
				"domain": dom, "novelty_class": nov, "status": "draft",
			}
			riskLvl, riskReason := screenMissionDualUse(obj, doc)
			if riskLvl == "prohibited" {
				return nil, fmt.Errorf("dual-use safety refusal: %s", riskReason)
			}
			row := ledger.MissionRow{
				MissionID: mid, SessionID: a.SessionID, TenantID: sess.TenantID,
				Objective: obj, Domain: dom, Status: "draft",
				NoveltyClass: nov, RiskLevel: riskLvl,
			}
			if err := s.saveMissionDoc(row, doc); err != nil {
				return nil, err
			}
			s.emitMissionEvent(mid, a.SessionID, "mission_saved", map[string]any{"status": "draft", "domain": dom})
			return map[string]any{"ok": true, "mission_id": mid, "status": "draft", "domain": dom, "risk_level": riskLvl}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "start_mission",
		Description: "Transition a draft mission to running, acquiring a server lease and seeding an ESTRA root checkpoint.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"mission_id": map[string]any{"type": "string"},
			},
			"required": []any{"session_id", "mission_id"},
		},
		Capability:          "missions:write",
		ReadOnly:            false,
		AllowAfterUntrusted: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
				MissionID string `json:"mission_id"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "start_mission", a.SessionID); err != nil {
				return nil, err
			}
			row, doc, err := s.loadMissionDoc(a.SessionID, a.MissionID)
			if err != nil {
				return nil, fmt.Errorf("mission %q not found", a.MissionID)
			}
			if _, ok := validateMissionTransition(row.Status, "start"); !ok {
				return nil, fmt.Errorf("cannot start mission from status %q", row.Status)
			}
			owner := newMissionLeaseOwner()
			if s.ledger != nil {
				ok, lerr := s.ledger.AcquireMissionLease(a.SessionID, a.MissionID, owner, 5*time.Minute)
				if lerr != nil || !ok {
					return nil, fmt.Errorf("mission %q is already leased", a.MissionID)
				}
				row.LeaseOwner = owner
				row.LeaseUntil = time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339)
			}
			row.Status = "running"
			doc["status"] = "running"
			if err := s.saveMissionDoc(*row, doc); err != nil {
				return nil, err
			}
			cpID := fmt.Sprintf("cp_%s_0", a.MissionID)
			if s.ledger != nil {
				_ = s.ledger.SaveMissionCheckpoint(ledger.MissionCheckpointRow{
					CheckpointID: cpID, MissionID: a.MissionID, StepIndex: row.Checkpoint,
					BranchLabel: "main", State: json.RawMessage(`{"status":"running"}`),
				})
			}
			s.emitMissionEvent(a.MissionID, a.SessionID, "mission_started", map[string]any{"lease_owner": owner, "checkpoint_id": cpID})
			return map[string]any{"ok": true, "mission_id": a.MissionID, "status": "running", "checkpoint_id": cpID}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "step_mission",
		Description: "Advance a running mission by one server-owned step under full autonomy, agentic, and job-ledger gates.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"mission_id": map[string]any{"type": "string"},
				"action":     map[string]any{"type": "string"},
				"plan_id":    map[string]any{"type": "string", "description": "Approved plan to bind this step to (required in approve mode)."},
				"payload":    map[string]any{"type": "object", "additionalProperties": true},
			},
			"required": []any{"session_id", "mission_id"},
		},
		Capability:          "missions:execute",
		ReadOnly:            false,
		AllowAfterUntrusted: false,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				SessionID string         `json:"session_id"`
				MissionID string         `json:"mission_id"`
				Action    string         `json:"action"`
				PlanID    string         `json:"plan_id"`
				Payload   map[string]any `json:"payload"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "step_mission", a.SessionID); err != nil {
				return nil, err
			}
			if err := s.requireDispatchAutonomy(a.SessionID); err != nil {
				return nil, err
			}
			policy, _, polErr := s.loadAutonomyPolicyStrict(a.SessionID)
			if polErr != nil {
				return nil, fmt.Errorf("autonomy policy unreadable (fail-closed): %v", polErr)
			}
			if policy.AgenticLocked || (policy.AgenticEnabled != nil && !*policy.AgenticEnabled) {
				return nil, fmt.Errorf("agentic execution is disabled for this session")
			}
			unlock, okLock := s.tryLockMission(a.MissionID)
			if !okLock {
				return nil, fmt.Errorf("mission %q step already in progress", a.MissionID)
			}
			defer unlock()
			row, doc, err := s.loadMissionDoc(a.SessionID, a.MissionID)
			if err != nil {
				return nil, fmt.Errorf("mission %q not found", a.MissionID)
			}
			if _, ok := validateMissionTransition(row.Status, "step"); !ok {
				return nil, fmt.Errorf("cannot step mission from status %q", row.Status)
			}
			if ov := s.missionOversight(a.SessionID, row, doc, policy); !ov.Allowed {
				if ov.Action == "require_checkpoint" {
					doc["oversight_last_checkpoint"] = float64(row.Checkpoint)
					_ = s.saveMissionDoc(*row, doc)
				}
				return nil, fmt.Errorf("oversight %s: %s", ov.Action, ov.Reason)
			}
			if verr := validateMissionPayload(row.Domain, a.Payload); verr != nil {
				return nil, fmt.Errorf("invalid payload: %w", verr)
			}
			// A-15: same plan binding as HTTP /step (A-09) — never infer an
			// approved plan from ApprovalsGranted.
			stepAction := strings.TrimSpace(a.Action)
			if stepAction == "" {
				stepAction = row.Domain
			}
			binding, _, berr := s.resolveMissionPlanBinding(a.SessionID, a.PlanID, stepAction, a.Payload, 0, policy)
			if berr != nil {
				return nil, berr
			}
			dec := autonomy.DecideExecute(policy, binding.Status, autonomy.RiskInput{
				Method: row.Domain, Spec: a.Payload, Statement: row.Objective, MaxActBudgetUSD: policy.MaxActBudgetUSD,
			})
			if !dec.Allowed {
				return nil, fmt.Errorf("autonomy refused step (%s): %s", dec.Code, dec.Reason)
			}
			if ccode, cerr := s.consumeMissionPlanBinding(a.SessionID, binding); cerr != nil {
				return nil, fmt.Errorf("%w (status %d)", cerr, ccode)
			}
			nextIdx := row.Checkpoint + 1
			stepID := fmt.Sprintf("step_%s_%d", a.MissionID, nextIdx)
			if a.Payload == nil {
				a.Payload = map[string]any{}
			}
			var out *missionJobOutcome
			if row.Domain == "paper" {
				out = s.runPaperMissionStep(ctx, a.SessionID, a.MissionID, nextIdx, doc, a.Payload)
			} else if anchored, handled := s.runMissionExperimentJob(ctx, a.SessionID, a.MissionID, row.Objective, row.TenantID, row.Domain, nextIdx, a.Payload); handled {
				out = anchored
			} else {
				return nil, fmt.Errorf("domain %q requires HTTP /step with bridge runner", row.Domain)
			}
			evBytes, _ := json.Marshal(out.Evidence)
			blBytes, _ := json.Marshal(out.Blame)
			fcBytes, _ := json.Marshal(out.FoldedCard)
			stepRow := ledger.MissionStepRow{
				StepID: stepID, MissionID: a.MissionID, StepIndex: nextIdx,
				Action: row.Domain, Status: out.Status, Summary: out.Summary, Reason: out.Reason,
				JobID: out.JobID, PlanID: boundPlanID(binding), Evidence: evBytes, Blame: blBytes, FoldedCard: fcBytes,
				StartedAt: time.Now().UTC().Format(time.RFC3339), EndedAt: time.Now().UTC().Format(time.RFC3339),
			}
			if stepRow.Status == "completed" && !stepHasMeasuredEvidence(stepRow) {
				stepRow.Status = "blocked"
			}
			if s.ledger != nil {
				if err := s.ledger.AppendMissionStep(stepRow); err != nil {
					return nil, err
				}
			}
			row.Checkpoint = nextIdx
			if stepRow.Status == "blocked" {
				row.Status = "blocked"
				doc["blocker"] = stepRow.Reason
			}
			doc["checkpoint"] = row.Checkpoint
			doc["status"] = row.Status
			if err := s.saveMissionDoc(*row, doc); err != nil {
				return nil, err
			}
			s.emitMissionEvent(a.MissionID, a.SessionID, "mission_step_recorded", map[string]any{
				"step_id": stepID, "step_index": nextIdx, "status": stepRow.Status, "job_id": stepRow.JobID,
			})
			return map[string]any{"ok": true, "mission_id": a.MissionID, "step": stepRow, "checkpoint": nextIdx}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "pause_mission",
		Description: "Pause a running mission and release its active lease.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"mission_id": map[string]any{"type": "string"},
			},
			"required": []any{"session_id", "mission_id"},
		},
		Capability:          "missions:write",
		ReadOnly:            false,
		AllowAfterUntrusted: false,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
				MissionID string `json:"mission_id"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "pause_mission", a.SessionID); err != nil {
				return nil, err
			}
			row, doc, err := s.loadMissionDoc(a.SessionID, a.MissionID)
			if err != nil {
				return nil, fmt.Errorf("mission %q not found", a.MissionID)
			}
			if _, ok := validateMissionTransition(row.Status, "pause"); !ok {
				return nil, fmt.Errorf("cannot pause mission from status %q", row.Status)
			}
			row.Status, row.LeaseOwner, row.LeaseUntil = "paused", "", ""
			doc["status"] = "paused"
			if s.ledger != nil {
				_ = s.ledger.ReleaseMissionLease(a.SessionID, a.MissionID, "")
			}
			if err := s.saveMissionDoc(*row, doc); err != nil {
				return nil, err
			}
			s.emitMissionEvent(a.MissionID, a.SessionID, "mission_paused", map[string]any{"checkpoint": row.Checkpoint})
			return map[string]any{"ok": true, "mission_id": a.MissionID, "status": "paused"}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "stop_mission",
		Description: "Stop a mission, release its lease, and compute/sign its server-owned report from measured steps.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"mission_id": map[string]any{"type": "string"},
			},
			"required": []any{"session_id", "mission_id"},
		},
		Capability:          "missions:write",
		ReadOnly:            false,
		AllowAfterUntrusted: false,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
				MissionID string `json:"mission_id"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "stop_mission", a.SessionID); err != nil {
				return nil, err
			}
			row, doc, err := s.loadMissionDoc(a.SessionID, a.MissionID)
			if err != nil {
				return nil, fmt.Errorf("mission %q not found", a.MissionID)
			}
			if _, ok := validateMissionTransition(row.Status, "stop"); !ok {
				return nil, fmt.Errorf("cannot stop mission from status %q", row.Status)
			}
			row.Status, row.LeaseOwner, row.LeaseUntil = "aborted", "", ""
			doc["status"] = "aborted"
			var steps []ledger.MissionStepRow
			if s.ledger != nil {
				steps, _ = s.ledger.ListMissionSteps(a.MissionID)
				_ = s.ledger.ReleaseMissionLease(a.SessionID, a.MissionID, "")
			}
			measured := 0
			for _, st := range steps {
				if stepHasMeasuredEvidence(st) {
					measured++
				}
			}
			rep := map[string]any{
				"mission_id": a.MissionID, "session_id": a.SessionID,
				"objective": row.Objective, "domain": row.Domain, "status": "aborted",
				"steps": len(steps), "measured_steps": measured,
				"measured_spend_usd": float64(row.MeasuredSpendMicro) / 1e6,
			}
			if measured == 0 {
				rep["verification_status"] = "unverified_empty"
				rep["signed"] = false
			} else {
				rep["verification_status"] = "measured"
				s.signMissionReport(rep)
			}
			doc["report"] = rep
			if err := s.saveMissionDoc(*row, doc); err != nil {
				return nil, err
			}
			s.emitMissionEvent(a.MissionID, a.SessionID, "mission_aborted", map[string]any{"measured_steps": measured, "signed": rep["signed"]})
			return map[string]any{"ok": true, "mission_id": a.MissionID, "status": "aborted", "report": rep}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "get_mission_report",
		Description: "Read a mission's server-owned report, steps, and ESTRA checkpoints.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
				"mission_id": map[string]any{"type": "string"},
			},
			"required": []any{"session_id", "mission_id"},
		},
		Capability: "missions:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
				MissionID string `json:"mission_id"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "get_mission_report", a.SessionID); err != nil {
				return nil, err
			}
			row, doc, err := s.loadMissionDoc(a.SessionID, a.MissionID)
			if err != nil {
				return nil, fmt.Errorf("mission %q not found", a.MissionID)
			}
			var steps []ledger.MissionStepRow
			var cps []ledger.MissionCheckpointRow
			if s.ledger != nil {
				steps, _ = s.ledger.ListMissionSteps(a.MissionID)
				cps, _ = s.ledger.ListMissionCheckpoints(a.MissionID)
			}
			return map[string]any{
				"mission_id": a.MissionID, "status": row.Status, "report": doc["report"],
				"steps": steps, "checkpoints": cps,
			}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "create_hypothesis",
		Description: "Record a falsifiable scientific hypothesis in the active session ledger.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id":      map[string]any{"type": "string"},
				"statement":       map[string]any{"type": "string"},
				"rationale":       map[string]any{"type": "string"},
				"falsifier":       map[string]any{"type": "string"},
				"experiment_kind": map[string]any{"type": "string"},
			},
			"required": []any{"session_id", "statement", "falsifier"},
		},
		Capability:          "hypotheses:write",
		ReadOnly:            false,
		AllowAfterUntrusted: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				SessionID      string `json:"session_id"`
				Statement      string `json:"statement"`
				Rationale      string `json:"rationale"`
				Falsifier      string `json:"falsifier"`
				ExperimentKind string `json:"experiment_kind"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			sess, err := s.requireToolSession(ctx, "create_hypothesis", a.SessionID)
			if err != nil {
				return nil, err
			}
			h := &ledger.Hypothesis{
				ID:             fmt.Sprintf("hyp_%d", time.Now().UTC().UnixNano()),
				Statement:      strings.TrimSpace(a.Statement),
				Rationale:      strings.TrimSpace(a.Rationale),
				Falsifier:      strings.TrimSpace(a.Falsifier),
				ExperimentKind: strings.TrimSpace(a.ExperimentKind),
				Source:         "copilot-tool",
			}
			if err := s.ledger.CreateHypothesis(a.SessionID, sess.TenantID, h); err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "hypothesis": h}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "create_plan",
		Description: "Pre-register a typed experiment plan bound to an observable, acceptance metric, tolerance, and stop rule.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id":        map[string]any{"type": "string"},
				"hypothesis_id":     map[string]any{"type": "string"},
				"statement":         map[string]any{"type": "string"},
				"method":            map[string]any{"type": "string"},
				"observable":        map[string]any{"type": "string"},
				"acceptance_metric": map[string]any{"type": "string"},
				"tolerance":         map[string]any{"type": "number"},
				"stop_rule":         map[string]any{"type": "string"},
				"budget_usd":        map[string]any{"type": "number"},
				"spec":              map[string]any{"type": "object", "additionalProperties": true},
			},
			"required": []any{"session_id", "statement", "method", "observable", "acceptance_metric", "stop_rule"},
		},
		Capability:          "plans:write",
		ReadOnly:            false,
		AllowAfterUntrusted: true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				SessionID        string         `json:"session_id"`
				HypothesisID     string         `json:"hypothesis_id"`
				Statement        string         `json:"statement"`
				Method           string         `json:"method"`
				Observable       string         `json:"observable"`
				AcceptanceMetric string         `json:"acceptance_metric"`
				Tolerance        float64        `json:"tolerance"`
				StopRule         string         `json:"stop_rule"`
				BudgetUSD        float64        `json:"budget_usd"`
				Spec             map[string]any `json:"spec"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			sess, err := s.requireToolSession(ctx, "create_plan", a.SessionID)
			if err != nil {
				return nil, err
			}
			specBytes := []byte("{}")
			if a.Spec != nil {
				specBytes, _ = json.Marshal(a.Spec)
			}
			p := &ledger.ExperimentPlan{
				ID:               fmt.Sprintf("plan_%d", time.Now().UTC().UnixNano()),
				HypothesisID:     strings.TrimSpace(a.HypothesisID),
				Statement:        strings.TrimSpace(a.Statement),
				Method:           strings.TrimSpace(a.Method),
				Observable:       strings.TrimSpace(a.Observable),
				AcceptanceMetric: strings.TrimSpace(a.AcceptanceMetric),
				Tolerance:        a.Tolerance,
				StopRule:         strings.TrimSpace(a.StopRule),
				BudgetUSD:        a.BudgetUSD,
				SpecJSON:         string(specBytes),
				Status:           ledger.PlanProposed,
			}
			if err := s.ledger.CreatePlan(a.SessionID, sess.TenantID, p); err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "plan": p}, nil
		},
	})

	_ = r.Register(tools.Definition{
		Name:        "list_manuscripts",
		Description: "List manuscripts and their verification/review/signoff status in the active session.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"},
			},
			"required": []any{"session_id"},
		},
		Capability: "manuscripts:read",
		ReadOnly:   true,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if _, err := s.requireToolSession(ctx, "list_manuscripts", a.SessionID); err != nil {
				return nil, err
			}
			list, err := s.ledger.ListManuscripts(a.SessionID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"count": len(list), "manuscripts": list}, nil
		},
	})

	_ = r.Allow(CopilotRole,
		"get_anchor", "get_campaign", "list_jobs", "get_job",
		"recent_events", "query_literature", "submit_local_sim", "run_experiment",
		"recall_memory", "load_skill",
		"list_qec_runs", "have_we_tried", "list_lab_claims",
		"list_lab_disputes", "list_blackboard", "list_missions",
		"remaining_budget",
		"create_mission", "start_mission", "step_mission", "pause_mission",
		"stop_mission", "get_mission_report",
		"create_hypothesis", "create_plan", "list_manuscripts",
	)
	// Tribunal specialist roles observe through the same read-only set.
	// Turns never write: submit_local_sim is copilot-only.
	for _, role := range []string{
		"ansatz-scout", "disconfirmation-officer", "device-auditor", "epistemic-scribe",
	} {
		_ = r.Allow(role,
			"get_anchor", "get_campaign", "list_jobs", "get_job",
			"recent_events", "query_literature", "recall_memory",
			"evidence_continue",
		)
	}
	return r
}

func defaultBondDistance(molecule string) float64 {
	spec := agents.LookupMolecule(molecule)
	return spec.BondDist
}

func jobStatusName(j *jobs.Job) string {
	if j == nil {
		return "UNKNOWN"
	}
	return strings.TrimPrefix(j.Status.String(), "JOB_STATUS_")
}

func jobBackend(j *jobs.Job) string {
	if j == nil || len(j.ParamsJSON) == 0 {
		return "—"
	}
	var p map[string]any
	if err := json.Unmarshal(j.ParamsJSON, &p); err != nil {
		return "—"
	}
	if b, ok := p["requested_backend"].(string); ok && b != "" {
		return b
	}
	return "—"
}

// resolveWithTools runs the plan→tool→observe loop over a base history and
// returns the augmented history for the final answer call. Tool rounds use
// non-streamed completions; the visible answer still streams afterwards.
// Any failure (no tools, provider error, dispatch refusal) returns the base
// history unchanged, so the caller degrades to exactly today's behavior.
var experimentIntent = regexp.MustCompile(`(?i)\b(vqe|pes|qaoa|spin[ -]?chain|qec|conjecture|geometry[ -]?optimi[sz]ation|excited[ -]?state|reaction[ -]?energy|thermodynamic|lattice[ -]?dynamics)\b`)

func lastUserContent(messages []llm.ChatMessage) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			return messages[i].Content
		}
	}
	return ""
}

func (s *Server) resolveWithTools(ctx context.Context, sessionID string, base []llm.ChatMessage) ([]llm.ChatMessage, []ToolObservation) {
	return s.resolveWithToolsWithEvents(ctx, sessionID, base, nil)
}

func (s *Server) resolveWithToolsWithEvents(
	ctx context.Context,
	sessionID string,
	base []llm.ChatMessage,
	onEvent func(event string, payload map[string]any),
) ([]llm.ChatMessage, []ToolObservation) {
	if s.toolRegistry == nil || s.llmClient == nil {
		return base, nil
	}
	toolsForLLM := s.toolRegistry.DefinitionsForLLM(CopilotRole)
	if len(toolsForLLM) == 0 {
		return base, nil
	}
	ctx = withAuthorizedToolSession(ctx, sessionID)
	hist := append([]llm.ChatMessage(nil), base...)
	hist = append(hist, llm.ChatMessage{Role: "system", Content: toolContextPreamble(sessionID)})
	// An explicit experiment request is not satisfied by read-only inspection.
	// The model may otherwise stop after get_anchor/list_jobs (observed with
	// the local 8-bit model on 2026-11-30). The directive names the required
	// tool; the tool itself still passes the full admission and one-dispatch
	// bound, so this is a routing hint, not an authority grant.
	if experimentIntent.MatchString(lastUserContent(base)) {
		hist = append(hist, llm.ChatMessage{Role: "system", Content: "[TOOL DIRECTIVE] The user requested an experiment. You MUST call run_experiment with a complete spec (kind, molecule/shots/layers or kind-specific fields). Read-only tools alone do not satisfy the request. After the result, report the measured energy or metric and the classical anchor; never invent a number."})
	}
	// B5: observations are addressable as [oN] so numeric claims can be
	// checked deterministically after the reply.
	var observations []ToolObservation
	cfg := llm.DefaultBudgetConfig()
	submits := 0
	var toolChars, turnTokens int
	var lastFailTool string
	var failStreak int
	// B6: every tool observation is untrusted data. Taint flips on the first
	// observation and gates effectful dispatch for the rest of the turn.
	// M-P1-3: external literature text (query_literature) sets externalTainted
	// which blocks EVEN AllowAfterUntrusted effectful tools in the same turn.
	// C-06: integrity is a lattice, not a boolean. Trusted lifecycle/ledger
	// tools no longer taint the turn; only external text does.
	integrity := ifc.TrustedInternal
	externalSource := false
	// AG-21: per-tool allow/ask/block policy. An unreadable policy refuses
	// tools rather than silently allowing them.
	policy, _, policyErr := s.loadAutonomyPolicyStrict(sessionID)
loop:
	for round := 0; round < cfg.MaxToolRounds; round++ {
		text, calls, chatResp, _, err := s.llmClient.CompleteWithTools(ctx, CopilotRole, hist, toolsForLLM)
		turnTokens += usageTokens(chatResp)
		if turnTokens > cfg.MaxTurnTokens {
			// Token guardrail: provider-reported usage past the turn cap
			// stops the loop instead of burning minutes. Recorded as a
			// cap event, never as a tool failure (nothing failed).
			_ = s.ledger.AppendEvent(sessionID, "tool_loop_capped", map[string]any{
				"reason": "token_cap", "rounds": round + 1, "turn_tokens": turnTokens,
			})
			break
		}
		if err != nil {
			break
		}
		if len(calls) == 0 {
			// DSML fallback: some model/gateway pairs emit invocations as
			// markup in text instead of structured tool_calls. Same
			// validated dispatch, same observation loop — never raw text.
			// Kill-switch (W0.19): disable_dsml_fallback skips this whole
			// branch; model text then never becomes tool calls.
			if s.llmSettings != nil && !s.llmSettings.GetSnapshot().DisableDSMLFallback {
				calls = llm.ParseDSMLInvokes(text)
			}
			if len(calls) == 0 {
				break
			}
		}
		// W0.19 provenance: structured tool_calls vs DSML-markup fallback.
		// DSML invokes parse ONLY inside calls blocks (stray prose invokes
		// never execute); the source rides every audit event below.
		callSource := "structured"
		if len(calls) > 0 && strings.HasPrefix(calls[0].ID, "dsml-") {
			callSource = "dsml"
		}
		if allowed := agentToolsFromContext(ctx); allowed != nil {
			filtered := calls[:0]
			for _, c := range calls {
				if allowed[c.Name] {
					filtered = append(filtered, c)
				}
			}
			calls = filtered
			if len(calls) == 0 {
				break
			}
		}
		hist = append(hist, llm.ChatMessage{Role: "assistant", Content: "", ToolCalls: calls})
		// C-05: every attempt announces tool_start BEFORE any dispatch, with a
		// digest/preview instead of raw arguments, so parallel read-only calls
		// no longer appear to start after they finished.
		if onEvent != nil {
			for _, c := range calls {
				hash, preview, _ := toolCallDigest(c.Name, c.Arguments)
				onEvent("tool_start", map[string]any{
					"id": c.ID, "tool": c.Name, "round": round + 1,
					"args_hash": hash, "args_preview": preview,
				})
			}
		}
		// Independent read-only calls run concurrently; every effectful or
		// tainted batch stays sequential. Permission gates run BEFORE the
		// parallel dispatch, so a denied tool is NEVER executed.
		var parallel []toolExecResult
		if !integrity.IsExternal() && s.allToolCallsReadOnly(calls) {
			parallel = make([]toolExecResult, len(calls))
			allowedIdx := make([]int, 0, len(calls))
			allowedCalls := make([]llm.ToolCall, 0, len(calls))
			for i, c := range calls {
				if gerr := s.gateToolDispatch(sessionID, policy, policyErr, c.Name, c.Arguments); gerr != nil {
					if onEvent != nil {
						if approval, ok := gerr.(*ToolApprovalRequiredError); ok {
							onEvent("tool_approval_required", map[string]any{
								"id": c.ID, "approval_id": approval.ApprovalID,
								"tool": approval.Tool, "args_hash": approval.ArgsHash,
								"args_preview":   approval.ArgsPreview,
								"args_truncated": approval.ArgsTruncated,
							})
						}
					}
					parallel[i] = toolExecResult{err: gerr, blocked: true}
					continue
				}
				allowedIdx = append(allowedIdx, i)
				allowedCalls = append(allowedCalls, c)
			}
			if len(allowedCalls) > 0 {
				ran := s.dispatchReadOnlyTools(ctx, allowedCalls)
				for j, origIdx := range allowedIdx {
					parallel[origIdx] = ran[j]
				}
			}
		}
		for idx, c := range calls {
			var out any
			var derr error
			// B6: the taint state at dispatch time is auditable on the event.
			integrityAtCall := integrity
			// B6 + M-P1-3: once this turn has consumed untrusted output, an effectful
			// tool must opt in explicitly (AllowAfterUntrusted). Once external
			// literature has tainted the turn, NO effectful tool may dispatch.
			if integrity.IsExternal() {
				if def, ok := s.toolRegistry.Definition(c.Name); ok && !def.ReadOnly && (externalSource || !def.AllowAfterUntrusted) {
					derr = fmt.Errorf("tool %q is effectful and this turn has consumed external untrusted output: refusing to prevent indirect prompt injection", c.Name)
					_ = s.ledger.AppendEvent(sessionID, "tool_taint_refused", map[string]any{
						"tool": c.Name, "integrity": integrity.String(), "source": "external",
					})
				}
			}
			// AG-21/AG-21b: tool-level permission gate (allow/ask/block). The
			// ask rung spends a one-time approval for this exact argument set.
			// The parallel branch already gated every call above.
			if derr == nil && parallel == nil {
				derr = s.gateToolDispatch(sessionID, policy, policyErr, c.Name, c.Arguments)
				if derr != nil && onEvent != nil {
					if approval, ok := derr.(*ToolApprovalRequiredError); ok {
						onEvent("tool_approval_required", map[string]any{
							"id": c.ID, "approval_id": approval.ApprovalID,
							"tool": approval.Tool, "args_hash": approval.ArgsHash,
							"args_preview":   approval.ArgsPreview,
							"args_truncated": approval.ArgsTruncated,
						})
					}
				}
			}
			// Per-turn write bound: at most one simulator dispatch per
			// turn. Further submit calls refuse with the bound stated —
			// the model can propose, never spam the queue.
			if c.Name == "submit_local_sim" || c.Name == "run_experiment" {
				if submits >= 1 {
					derr = fmt.Errorf("per-turn experiment dispatch bound reached (1): further submits refused; batch the run into one experiment instead")
				} else {
					submits++
				}
			}
			if derr == nil {
				if parallel != nil {
					if parallel[idx].blocked {
						derr = parallel[idx].err
					} else {
						out, derr = parallel[idx].out, parallel[idx].err
					}
				} else {
					out, derr = s.toolRegistry.Dispatch(ctx, CopilotRole, toRegistryCall(c))
				}
			}
			// Only tools that can carry external text raise the label.
			def, _ := s.toolRegistry.Definition(c.Name)
			if isKnownExternalTool(c.Name) {
				externalSource = true
			}
			integrity = integrity.Join(toolOutputIntegrity(c.Name, def.ReadOnly))
			// Audit every invocation: a tool call that is not also a
			// ledger event is unverifiable afterwards (was it executed or
			// confabulated?). Arguments stay out of the event; the name,
			// outcome, and error text are what the audit needs.
			_ = s.ledger.AppendEvent(sessionID, "tool_called", map[string]any{
				"tool":              c.Name,
				"source":            callSource,
				"ok":                derr == nil,
				"error":             errorText(derr),
				"tainted":           integrityAtCall.IsExternal(),
				"integrity_at_call": integrityAtCall.String(),
			})
			obsID := fmt.Sprintf("o%d", len(observations)+1)
			obs, _ := json.Marshal(map[string]any{
				"observation_id": obsID,
				"tool":           c.Name,
				"ok":             derr == nil,
				"error":          errorText(derr),
				"data":           out,
			})
			observations = append(observations, ToolObservation{ID: obsID, Tool: c.Name, Data: obs})
			_ = s.ledger.SaveToolObservation(sessionID, obsID, c.Name, json.RawMessage(obs))
			if onEvent != nil {
				preview := string(obs)
				if len(preview) > 280 {
					preview = preview[:280] + "…"
				}
				onEvent("tool_result", map[string]any{
					"id":             c.ID,
					"observation_id": obsID,
					"tool":           c.Name,
					"ok":             derr == nil,
					"error":          errorText(derr),
					"preview":        preview,
				})
			}
			// B6/S4: one shared provenance fence for both rails. The tag
			// lives inside the observation budget; forged markers inside the
			// payload are neutralized so data cannot close the fence.
			source := "tool:" + c.Name
			tag := untrusted.Tag(source)
			room := cfg.MaxObservationChars - len([]rune(tag)) - len([]rune(untrusted.CloseMark)) - 2
			if room < 0 {
				room = 0
			}
			obsCapped := llm.TruncateObservation(string(obs), room)
			toolChars += len(obsCapped)
			hist = append(hist, llm.ChatMessage{
				Role: "tool", ToolCallID: c.ID, ToolName: c.Name,
				Content: untrusted.Wrap(source, obsCapped),
			})
			// Repeat-failure breaker: the same tool failing twice in a row
			// will fail a third time — stop the loop and let the model
			// answer with partial observations instead of burning rounds.
			if derr == nil {
				failStreak, lastFailTool = 0, ""
			} else {
				if c.Name == lastFailTool {
					failStreak++
				} else {
					failStreak, lastFailTool = 1, c.Name
				}
				if failStreak >= 2 {
					_ = s.ledger.AppendEvent(sessionID, "tool_loop_breaker", map[string]any{
						"tool": c.Name, "consecutive_failures": failStreak,
					})
					break loop
				}
			}
			if toolChars > cfg.MaxToolCharsPerTurn {
				_ = s.ledger.AppendEvent(sessionID, "tool_loop_capped", map[string]any{
					"reason": "tool_chars", "rounds": round + 1, "tool_chars": toolChars,
				})
				break loop
			}
		}
	}
	return hist, observations
}

// usageTokens sums provider-reported usage for the accumulator. Zero when
// unreported (local providers often omit it) — the accumulator then stays
// quiet rather than guessing.
func usageTokens(resp *llm.ChatCompletionResponse) int {
	if resp == nil {
		return 0
	}
	if resp.Usage.TotalTokens > 0 {
		return resp.Usage.TotalTokens
	}
	return resp.Usage.PromptTokens + resp.Usage.CompletionTokens
}

func toolContextPreamble(sessionID string) string {
	return "Live session state (session " + sessionID + "): you have read-only tools " +
		"(get_anchor, get_campaign, list_jobs, get_job, recent_events, query_literature, " +
		"recall_memory, load_skill, list_qec_runs, have_we_tried, list_lab_claims, " +
		"list_lab_disputes, list_blackboard, list_missions). " +
		"Call get_anchor before citing any energy. Call get_campaign/list_jobs/list_qec_runs before " +
		"describing campaign, job, or QEC state. Never invent energies, fidelities, or job " +
		"statuses — observe them. The local-only write tools are run_experiment (preferred structured rail) " +
		"and submit_local_sim (local simulator, $0, admission-enforced, one dispatch per turn); hardware " +
		"dispatch and mandates are not tools — route those through proposals " +
		"and the approval gate as before."
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func toRegistryCall(c llm.ToolCall) tools.Call {
	return tools.Call{ID: c.ID, Name: c.Name, Arguments: c.Arguments}
}

// toolOutputIntegrity classifies a tool's output for the C-06 lattice.
// Literature/web fetches and raw vendor/bridge text are external; ledger/DB
// reads and the platform's own mission operations are trusted internal.
// isKnownExternalTool marks the tools whose output is genuinely external
// text. Even an AllowAfterUntrusted opt-in cannot override these.
func isKnownExternalTool(tool string) bool {
	name := strings.ToLower(strings.TrimSpace(tool))
	switch name {
	case "query_literature", "ground_literature", "web_search", "web_fetch",
		"fetch_url", "read_url", "search_web", "arxiv_search", "openalex_search":
		return true
	}
	return false
}

func toolOutputIntegrity(tool string, readOnly bool) ifc.Integrity {
	name := strings.ToLower(strings.TrimSpace(tool))
	if isKnownExternalTool(name) {
		return ifc.ExternalUntrusted
	}
	if !readOnly {
		// Effectful platform tools (mission/lifecycle/job operations) are ours.
		return ifc.TrustedInternal
	}
	// A read-only tool is trusted only when it reads the platform's own
	// ledger/DB state. An unknown read is assumed to fetch external text:
	// fail closed on integrity rather than trust it.
	for _, prefix := range []string{
		"get_", "list_", "have_", "remaining_", "recall_", "recent_",
		"load_", "evidence_", "read_mission", "read_campaign",
	} {
		if strings.HasPrefix(name, prefix) {
			return ifc.TrustedInternal
		}
	}
	return ifc.ExternalUntrusted
}

// toolCallSummaries is the small per-message card list (full data is fetched
// by observation id).
func toolCallSummaries(observations []ToolObservation) []map[string]any {
	out := make([]map[string]any, 0, len(observations))
	for _, o := range observations {
		var payload struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		_ = json.Unmarshal(o.Data, &payload)
		status := "ok"
		if !payload.OK {
			status = "error"
		}
		out = append(out, map[string]any{
			"id": o.ID, "observation_id": o.ID, "tool": o.Tool,
			"status": status, "error": payload.Error,
		})
	}
	return out
}

type agentToolContextKey struct{}

func withAgentTools(ctx context.Context, tools []string) context.Context {
	if len(tools) == 0 {
		return ctx
	}
	allowed := make(map[string]bool, len(tools))
	for _, t := range tools {
		allowed[t] = true
	}
	return context.WithValue(ctx, agentToolContextKey{}, allowed)
}

func agentToolsFromContext(ctx context.Context) map[string]bool {
	allowed, _ := ctx.Value(agentToolContextKey{}).(map[string]bool)
	return allowed
}
