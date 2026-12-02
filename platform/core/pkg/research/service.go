package research

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/metasearch"
	"github.com/mainza-ai/kubona/core/pkg/skills"
)

// ExternalWorkerError marks a capability implemented by the Python research
// worker rather than the Go evidence kernel. The API returns this fail-closed
// instead of inventing a result.
type ExternalWorkerError struct{ Kind string }

func (e *ExternalWorkerError) Error() string {
	return fmt.Sprintf("research: %q is implemented by the Python research worker", e.Kind)
}

// Run dispatches one research operation by kind. Payloads are JSON objects
// matching the exported request types. Unknown kinds refuse.
func Run(kind string, payload json.RawMessage) (any, error) {
	switch kind {
	case "capabilities":
		return Capabilities(), nil
	case "conformal":
		var req ConformalRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return SplitConformal(req)
	case "judge":
		var req []JudgeCase
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return CalibrateJudge(req)
	case "judge_transitivity":
		var req struct {
			Comparisons []PairwiseComparison `json:"comparisons"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return AnalyzeTransitivity(req.Comparisons), nil
	case "judge_rubric":
		var req struct {
			Judge          JudgeReport        `json:"judge"`
			Transitivity   TransitivityReport `json:"transitivity"`
			ConformalWidth float64            `json:"conformal_width"`
			MaxWidth       float64            `json:"max_width"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return EvaluateRubricDecision(req.Judge, req.Transitivity, req.ConformalWidth, req.MaxWidth), nil
	case "select_decision_aware":
		var req struct {
			Observations   []Observation `json:"observations"`
			Candidates     []Candidate   `json:"candidates"`
			ClaimThreshold float64       `json:"claim_threshold"`
			BudgetUSD      float64       `json:"budget_usd"`
			Maximize       bool          `json:"maximize"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return DecisionAwareSelect(req.Observations, req.Candidates, req.ClaimThreshold, req.BudgetUSD, req.Maximize)
	case "compile_trace_skill":
		var req skills.TraceBundle
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return skills.CompileTraceSkill(req)
	case "probe_harness_edit":
		var req struct {
			Domain    metasearch.EditDomain   `json:"domain"`
			Baseline  metasearch.ProbeMetrics `json:"baseline"`
			Candidate metasearch.ProbeMetrics `json:"candidate"`
			MinUplift float64                 `json:"min_uplift"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return metasearch.EvaluateHarnessEdit(req.Domain, req.Baseline, req.Candidate, req.MinUplift), nil
	case "precision":
		var req PrecisionRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return PlanPrecision(req)
	case "selector":
		var req struct {
			Observations []Observation `json:"observations"`
			Candidates   []Candidate   `json:"candidates"`
			CostWeight   float64       `json:"cost_weight"`
			Maximize     bool          `json:"maximize"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return SelectExperiment(req.Observations, req.Candidates, req.CostWeight, req.Maximize)
	case "selector_backtest":
		var req struct {
			Observations []Observation `json:"observations"`
			CostWeight   float64       `json:"cost_weight"`
			Maximize     bool          `json:"maximize"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return BacktestSelector(req.Observations, req.CostWeight, req.Maximize)
	case "routing":
		var req RouteRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return RouteRole(req)
	case "process":
		var req []ProcessStep
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return ScoreProcess(req)
	case "best_of_n":
		var req []RankedCandidate
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return RankBestOfN(req)
	case "context":
		var req []ContextSegment
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return AssembleLayout(req)
	case "recall":
		var req []NeedleTrial
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return ComputeRecall(req)
	case "negatives_add":
		var req struct {
			Path string         `json:"path"`
			Item NegativeResult `json:"item"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		reg, err := NewNegativeRegistry(req.Path)
		if err != nil {
			return nil, err
		}
		return reg.Add(req.Item)
	case "negatives_list":
		var req struct {
			Path  string        `json:"path"`
			Cause NegativeCause `json:"cause"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		reg, err := NewNegativeRegistry(req.Path)
		if err != nil {
			return nil, err
		}
		return reg.List(req.Cause), nil
	case "causal":
		var req struct {
			Nodes  []string    `json:"nodes"`
			Edges  []CauseEdge `json:"edges"`
			Target string      `json:"target"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		g, err := NewCausalGraph(req.Nodes, req.Edges)
		if err != nil {
			return nil, err
		}
		if req.Target == "" {
			return g.TopologicalOrder()
		}
		return g.InterventionCandidates(req.Target)
	case "causal_save":
		var req struct {
			Path  string      `json:"path"`
			ID    string      `json:"id"`
			Nodes []string    `json:"nodes"`
			Edges []CauseEdge `json:"edges"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		p := strings.TrimSpace(req.Path)
		if p == "" {
			p = CausalStorePath()
		}
		store, err := NewCausalStore(p)
		if err != nil {
			return nil, err
		}
		return store.Save(req.ID, req.Nodes, req.Edges)
	case "causal_get":
		var req struct {
			Path string `json:"path"`
			ID   string `json:"id"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		p := strings.TrimSpace(req.Path)
		if p == "" {
			p = CausalStorePath()
		}
		store, err := NewCausalStore(p)
		if err != nil {
			return nil, err
		}
		return store.Get(req.ID)
	case "causal_list":
		var req struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(payload, &req)
		p := strings.TrimSpace(req.Path)
		if p == "" {
			p = CausalStorePath()
		}
		store, err := NewCausalStore(p)
		if err != nil {
			return nil, err
		}
		return store.List()
	case "federated_add_claim":
		var req struct {
			Path string `json:"path"`
			SiloClaim
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		p := strings.TrimSpace(req.Path)
		if p == "" {
			p = FederatedStorePath()
		}
		store, err := NewFederatedStore(p)
		if err != nil {
			return nil, err
		}
		return store.AddClaim(req.SiloClaim)
	case "federated_grant":
		var req struct {
			Path string `json:"path"`
			Grant
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		p := strings.TrimSpace(req.Path)
		if p == "" {
			p = FederatedStorePath()
		}
		store, err := NewFederatedStore(p)
		if err != nil {
			return nil, err
		}
		if err := store.Grant(req.Grant); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "federated_check":
		var req struct {
			Path      string `json:"path"`
			Requester string `json:"requester"`
			Scope     string `json:"scope"`
			Hash      string `json:"hash"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		p := strings.TrimSpace(req.Path)
		if p == "" {
			p = FederatedStorePath()
		}
		store, err := NewFederatedStore(p)
		if err != nil {
			return nil, err
		}
		return store.Check(req.Requester, req.Scope, req.Hash)
	case "hypothesis":
		var req struct {
			Evidence   HypothesisEvidence   `json:"evidence"`
			Thresholds HypothesisThresholds `json:"thresholds"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		th := req.Thresholds
		if th == (HypothesisThresholds{}) {
			th = DefaultHypothesisThresholds()
		}
		return GateHypothesis(req.Evidence, th)
	case "debate":
		var req struct {
			Rounds    []DebateRound `json:"rounds"`
			Threshold float64       `json:"threshold"`
			MaxRounds int           `json:"max_rounds"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return RunDebate(req.Rounds, req.Threshold, req.MaxRounds)
	case "memory":
		var req struct {
			Items       []TieredMemoryItem `json:"items"`
			Now         string             `json:"now"`
			EpisodicAge string             `json:"episodic_age"`
			SemanticAge string             `json:"semantic_age"`
			MaxItems    int                `json:"max_items"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		if req.MaxItems > 0 {
			return RecallTiered(req.Items, req.MaxItems)
		}
		now, err := time.Parse(time.RFC3339, req.Now)
		if err != nil {
			return nil, errors.New("memory: now must be RFC3339")
		}
		ep, err := time.ParseDuration(req.EpisodicAge)
		if err != nil {
			return nil, errors.New("memory: episodic_age must be a duration")
		}
		se, err := time.ParseDuration(req.SemanticAge)
		if err != nil {
			return nil, errors.New("memory: semantic_age must be a duration")
		}
		items, moved, err := Consolidate(req.Items, now, ep, se)
		if err != nil {
			return nil, err
		}
		return map[string]any{"items": items, "moved": moved}, nil
	case "reproduce":
		var req struct {
			Manifest ReproductionManifest `json:"manifest"`
			Root     string               `json:"root"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return VerifyManifest(req.Manifest, req.Root)
	case "reproduce_run":
		var req struct {
			Manifest ReproductionManifest `json:"manifest"`
			Root     string               `json:"root"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		if !ReproductionEnabled() {
			return nil, errors.New("reproduce: container execution is disabled; set KUBONA_RESEARCH_REPRO_ENABLE=1")
		}
		image := strings.TrimSpace(os.Getenv("KUBONA_RESEARCH_REPRO_IMAGE"))
		if image == "" {
			return nil, errors.New("reproduce: KUBONA_RESEARCH_REPRO_IMAGE is required")
		}
		return Reproduce(req.Manifest, req.Root, NewDockerExecutor(image))
	case "benchmark":
		var req struct {
			Seed      int64    `json:"seed"`
			N         int      `json:"n"`
			Templates []string `json:"templates"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return GenerateBenchmark(req.Seed, req.N, req.Templates, time.Now().UTC())
	case "resources":
		var req ResourceRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return EstimateResources(req)
	case "routing_cost":
		var req struct {
			Coupling     CouplingMap `json:"coupling"`
			Interactions [][2]int    `json:"interactions"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return EstimateRouting(req.Coupling, req.Interactions)
	case "mitigation":
		var req MitigationCalibration
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return SelectMitigation(req)
	case "twin":
		var req struct {
			Path  string    `json:"path"`
			State TwinState `json:"state"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		if req.State.UpdatedAt.IsZero() {
			req.State.UpdatedAt = time.Now().UTC()
		}
		p := strings.TrimSpace(req.Path)
		if p == "" {
			p = TwinStorePath()
		}
		store, err := NewTwinStore(p)
		if err != nil {
			return nil, err
		}
		rec, err := store.Save(req.State)
		if err != nil {
			return nil, err
		}
		drift, driftErr := rec.Drift()
		out := map[string]any{"tracked": true, "state": rec.Current}
		if driftErr == nil {
			out["drift"] = drift
		}
		return out, nil
	case "twin_get":
		var req struct {
			Path    string `json:"path"`
			Backend string `json:"backend"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		p := strings.TrimSpace(req.Path)
		if p == "" {
			p = TwinStorePath()
		}
		store, err := NewTwinStore(p)
		if err != nil {
			return nil, err
		}
		rec, err := store.Get(req.Backend)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"tracked": true, "state": rec.Current}
		if drift, driftErr := rec.Drift(); driftErr == nil {
			out["drift"] = drift
		}
		if rec.Previous != nil {
			out["previous"] = rec.Previous
		}
		return out, nil
	case "federated":
		var req struct {
			Claims    []SiloClaim `json:"claims"`
			Grants    []Grant     `json:"grants"`
			Requester string      `json:"requester"`
			Scope     string      `json:"scope"`
			Hash      string      `json:"hash"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		f := NewFederatedIndex()
		for _, c := range req.Claims {
			if _, err := f.AddClaim(c); err != nil {
				return nil, err
			}
		}
		for _, g := range req.Grants {
			if err := f.Grant(g); err != nil {
				return nil, err
			}
		}
		return f.Check(req.Requester, req.Scope, req.Hash)
	case "qec_lab", "barren_plateau", "symbolic_regression", "mlip", "lacuna",
		"coset_ensemble", "mission_blame", "circuit_prover", "cut_gnn_qem", "mcweeny_purify", "alien_sampler",
		"lean_verify_proof", "lean_sorry2lemma", "lean_merge", "lean_premise_search", "lean_audit_deep":
		return nil, &ExternalWorkerError{Kind: kind}
	default:
		return nil, fmt.Errorf("research: unknown kind %q", kind)
	}
}
