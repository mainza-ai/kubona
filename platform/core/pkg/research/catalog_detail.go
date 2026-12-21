package research

// CapabilityDetail extends the stable capability catalogue with the concrete
// execution contract (run kind(s), JSON schema, example payload, dependencies)
// needed by agents and the Console to invoke an evidence-kernel operation
// without guessing. Values mirror service.go's dispatch switch and the
// Python worker registry; they are documentation metadata, never policy.

type CapabilityDetail struct {
	Capability
	RunKinds             []string       `json:"run_kinds"`
	InputSchema          map[string]any `json:"input_schema"`
	ExamplePayload       map[string]any `json:"example_payload"`
	Dependencies         []string       `json:"dependencies"`
	OptionalDependencies []string       `json:"optional_dependencies,omitempty"`
	WritesArtifacts      bool           `json:"writes_artifacts"`
}

func schemaObject(properties map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":                 "object",
		"additionalProperties": true,
		"properties":           properties,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func arrNum() map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "number"}}
}
func numProp() map[string]any  { return map[string]any{"type": "number"} }
func strProp() map[string]any  { return map[string]any{"type": "string"} }
func boolProp() map[string]any { return map[string]any{"type": "boolean"} }
func objProp() map[string]any  { return map[string]any{"type": "object"} }

// DetailedCapabilities returns all Go + Frontier capabilities with execution
// metadata in stable ID order.
func DetailedCapabilities() []CapabilityDetail {
	byID := map[string]struct {
		kinds  []string
		schema map[string]any
		ex     map[string]any
		deps   []string
		opt    []string
		writes bool
	}{
		"PRA-01":  {[]string{"conformal"}, schemaObject(map[string]any{"residuals": arrNum(), "predictions": arrNum(), "alpha": numProp()}, "residuals", "predictions"), map[string]any{"residuals": []float64{0.1, 0.2, 0.15, 0.3}, "predictions": []float64{0.25}, "alpha": 0.1}, []string{"go-core"}, nil, false},
		"PRA-02":  {[]string{"judge"}, schemaObject(map[string]any{"judgments": map[string]any{"type": "array"}}, "judgments"), map[string]any{"judgments": []map[string]any{{"judge": "A", "position": 0, "label": "supported", "verdict": "correct"}}}, []string{"go-core"}, nil, false},
		"PRA-03":  {[]string{"precision"}, schemaObject(map[string]any{"samples": arrNum(), "target_se": numProp(), "budget": numProp()}, "samples"), map[string]any{"samples": []float64{0.1, 0.15, 0.12, 0.11}, "target_se": 0.01, "budget": 10}, []string{"go-core"}, nil, false},
		"PRA-04":  {[]string{"selector"}, schemaObject(map[string]any{"observations": map[string]any{"type": "array"}, "candidates": map[string]any{"type": "array"}, "cost_weight": numProp()}, "observations", "candidates"), map[string]any{"observations": []map[string]any{{"x": []float64{0.6}, "y": -0.9, "cost": 1.0}}, "candidates": []map[string]any{{"id": "c1", "x": []float64{0.75}, "cost": 1.0}}, "cost_weight": 0.1}, []string{"go-core"}, nil, false},
		"PRA-05":  {[]string{"routing"}, schemaObject(map[string]any{"role": strProp(), "cards": map[string]any{"type": "array"}}, "role", "cards"), map[string]any{"role": "copilot", "cards": []map[string]any{{"model": "m", "provider": "local", "scores": map[string]any{"copilot": 0.9}}}}, []string{"go-core"}, nil, false},
		"PRA-06":  {[]string{"process", "best_of_n"}, schemaObject(map[string]any{"steps": map[string]any{"type": "array"}, "candidates": map[string]any{"type": "array"}}, "steps"), map[string]any{"steps": []map[string]any{{"id": "s1", "verified": true}}, "candidates": []map[string]any{{"id": "c1", "score": 0.9}}}, []string{"go-core"}, nil, false},
		"PRA-07":  {[]string{"context", "recall"}, schemaObject(map[string]any{"segments": map[string]any{"type": "array"}, "max_runes": numProp()}, "segments"), map[string]any{"segments": []map[string]any{{"role": "user", "content": "H2 VQE"}}, "max_runes": 2000}, []string{"go-core"}, nil, false},
		"PRA-08":  {[]string{"negatives_add", "negatives_list"}, schemaObject(map[string]any{"cause": strProp(), "summary": strProp(), "path": strProp()}, "cause", "summary"), map[string]any{"cause": "other", "summary": "negative result", "path": "/server-owned/negative-results.jsonl"}, []string{"go-core"}, nil, true},
		"PRA-09":  {[]string{"causal", "causal_save", "causal_get", "causal_list"}, schemaObject(map[string]any{"nodes": map[string]any{"type": "array"}, "edges": map[string]any{"type": "array"}, "target": strProp()}, "nodes", "edges"), map[string]any{"nodes": []string{"noise", "readout", "energy"}, "edges": []map[string]any{{"from": "noise", "to": "readout"}, {"from": "readout", "to": "energy"}}, "target": "energy"}, []string{"go-core"}, nil, true},
		"PRA-10":  {[]string{"lacuna"}, schemaObject(map[string]any{"query": strProp(), "search_type": strProp(), "limit": numProp()}, "query"), map[string]any{"query": "surface code", "search_type": "paper", "limit": 5}, []string{"python-research-worker", "bridge", "sqlite-cache"}, []string{"KUBONA_LACUNA_ENDPOINT"}, false},
		"PRA-11":  {[]string{"hypothesis"}, schemaObject(map[string]any{"evidence": objProp()}, "evidence"), map[string]any{"evidence": map[string]any{"novelty": 0.8, "feasibility": 0.8, "falsifiability": 0.8, "source_receipts": 1, "prediction": "energy < -1", "executable": true}}, []string{"go-core"}, nil, false},
		"PRA-12":  {[]string{"debate"}, schemaObject(map[string]any{"rounds": map[string]any{"type": "array"}, "threshold": numProp(), "max_rounds": numProp()}, "rounds"), map[string]any{"rounds": []map[string]any{{"votes": []string{"a", "a", "b"}}, {"votes": []string{"a", "a", "a"}}}, "threshold": 0.7, "max_rounds": 2}, []string{"go-core"}, nil, false},
		"PRA-13":  {[]string{"memory"}, schemaObject(map[string]any{"items": map[string]any{"type": "array"}, "max_items": numProp()}, "items"), map[string]any{"items": []map[string]any{{"id": "e1", "tier": "episodic", "content": "x", "importance": 1}}, "max_items": 1}, []string{"go-core"}, nil, false},
		"PRA-14":  {[]string{"reproduce", "reproduce_run"}, schemaObject(map[string]any{"manifest": objProp(), "root": strProp()}, "manifest", "root"), map[string]any{"manifest": map[string]any{"image": "docker.io/library/alpine:3.20", "command": []string{"echo", "ok"}}, "root": "bundle"}, []string{"go-core"}, []string{"docker"}, true},
		"PRA-15":  {[]string{"benchmark"}, schemaObject(map[string]any{"seed": numProp(), "n": numProp(), "templates": map[string]any{"type": "array"}}, "seed", "n"), map[string]any{"seed": 7, "n": 3, "templates": []string{"solve {{draw}}"}}, []string{"go-core"}, nil, false},
		"PRA-16":  {[]string{"qec_lab"}, schemaObject(map[string]any{"distances": map[string]any{"type": "array"}, "rounds": numProp(), "shots": numProp(), "physical_error": numProp(), "decoder": strProp()}, "distances"), map[string]any{"distances": []int{3, 5}, "rounds": 2, "shots": 128, "physical_error": 0.003, "decoder": "pymatching"}, []string{"python-research-worker", "stim", "pymatching"}, []string{"ldpc", "bposd"}, false},
		"PRA-17":  {[]string{"resources"}, schemaObject(map[string]any{"logical_qubits": numProp(), "logical_t_count": numProp(), "code_distance": numProp()}, "logical_qubits"), map[string]any{"logical_qubits": 10, "logical_t_count": 100, "code_distance": 5}, []string{"go-core"}, nil, false},
		"PRA-18":  {[]string{"routing_cost"}, schemaObject(map[string]any{"coupling": objProp(), "interactions": map[string]any{"type": "array"}}, "coupling", "interactions"), map[string]any{"coupling": map[string]any{"adjacency": map[string]any{"0": []int{1}, "1": []int{0, 2}, "2": []int{1}}}, "interactions": [][]int{{0, 2}, {0, 9}}}, []string{"go-core"}, nil, false},
		"PRA-19":  {[]string{"barren_plateau"}, schemaObject(map[string]any{"n_qubits": numProp(), "depth": numProp(), "samples": numProp(), "seed": numProp()}, "n_qubits", "depth"), map[string]any{"n_qubits": 4, "depth": 2, "samples": 16, "seed": 7}, []string{"python-research-worker", "numpy"}, []string{"scipy"}, false},
		"PRA-20":  {[]string{"mitigation"}, schemaObject(map[string]any{"two_qubit_error": numProp(), "readout_error": numProp(), "drift": numProp(), "depth": numProp()}, "two_qubit_error"), map[string]any{"two_qubit_error": 0.008, "readout_error": 0.02, "drift": 0.03, "depth": 18}, []string{"go-core"}, nil, false},
		"PRA-21":  {[]string{"mlip"}, schemaObject(map[string]any{"train_graphs": map[string]any{"type": "array"}, "train_energies": arrNum(), "candidates": map[string]any{"type": "array"}}, "train_graphs", "train_energies"), map[string]any{"train_graphs": []map[string]any{{"id": "g1", "coords": [][]float64{{0, 0, 0}, {0, 0, 0.74}}, "charges": []int{1, 1}}}, "train_energies": []float64{-0.98}, "candidates": []map[string]any{{"id": "c1", "coords": [][]float64{{0, 0, 0}, {0, 0, 0.8}}, "charges": []int{1, 1}}}}, []string{"python-research-worker", "numpy", "scipy"}, []string{"torch"}, false},
		"PRA-22":  {[]string{"twin", "twin_get"}, schemaObject(map[string]any{"backend": strProp(), "state": objProp()}, "backend"), map[string]any{"backend": "ibm_heron", "state": map[string]any{"metrics": map[string]any{"t1": 100}}}, []string{"go-core"}, nil, true},
		"PRA-23":  {[]string{"symbolic_regression"}, schemaObject(map[string]any{"x": arrNum(), "y": arrNum(), "max_terms": numProp(), "holdout": numProp()}, "x", "y"), map[string]any{"x": []float64{0.2, 0.4, 0.6}, "y": []float64{0.04, 0.16, 0.36}, "max_terms": 3, "holdout": 0.25}, []string{"python-research-worker", "numpy"}, nil, false},
		"PRA-24":  {[]string{"federated", "federated_add_claim", "federated_grant", "federated_check"}, schemaObject(map[string]any{"claim": objProp(), "requester": strProp(), "tenant": strProp()}), map[string]any{"claim": map[string]any{"id": "c1", "statement": "H2 energy", "value": -1.137}}, []string{"go-core"}, nil, true},
		"F-01":    {[]string{"recall"}, schemaObject(map[string]any{"items": map[string]any{"type": "array"}, "query": strProp()}), map[string]any{"items": []map[string]any{{"id": "e1", "content": "prior experience"}}, "query": "H2"}, []string{"go-core"}, nil, false},
		"F-02":    {[]string{"compile_trace_skill"}, schemaObject(map[string]any{"trace": map[string]any{"type": "array"}, "min_success": numProp()}), map[string]any{"trace": []map[string]any{{"ok": true}}, "min_success": 0.8}, []string{"go-core"}, nil, false},
		"F-03":    {[]string{"mission_blame"}, schemaObject(map[string]any{"reason": strProp(), "completed_cleanly": boolProp()}, "reason"), map[string]any{"reason": "request timed out after 30s", "completed_cleanly": false}, []string{"python-research-worker"}, nil, false},
		"F-04":    {[]string{"probe_harness_edit"}, schemaObject(map[string]any{"probe": objProp(), "edit": objProp()}, "probe", "edit"), map[string]any{"probe": map[string]any{"public": true}, "edit": map[string]any{"file": "harness.py"}}, []string{"go-core"}, nil, false},
		"F-05a":   {[]string{"judge_transitivity"}, schemaObject(map[string]any{"pairwise": map[string]any{"type": "array"}}, "pairwise"), map[string]any{"pairwise": []map[string]any{{"a": "A", "b": "B", "preferred": "A"}, {"a": "B", "b": "C", "preferred": "B"}}}, []string{"go-core"}, nil, false},
		"F-05b":   {[]string{"judge_rubric"}, schemaObject(map[string]any{"rubric": objProp(), "judgments": map[string]any{"type": "array"}}, "rubric"), map[string]any{"rubric": map[string]any{"criteria": []string{"correctness"}}, "judgments": []map[string]any{{"judge": "A", "abstain": false}}}, []string{"go-core"}, nil, false},
		"F-06":    {[]string{"circuit_prover"}, schemaObject(map[string]any{"statement": strProp(), "circuit": objProp()}, "statement"), map[string]any{"statement": "and2 implements AND", "circuit": map[string]any{"spec_kind": "and2"}}, []string{"python-research-worker"}, []string{"lean4"}, false},
		"F-07a":   {[]string{"cut_gnn_qem"}, schemaObject(map[string]any{"graph": objProp(), "noise": objProp()}), map[string]any{"graph": map[string]any{"n_qubits": 4}, "noise": map[string]any{"p": 0.001}}, []string{"python-research-worker", "numpy"}, []string{"torch"}, false},
		"F-07b":   {[]string{"coset_ensemble"}, schemaObject(map[string]any{"distance": numProp(), "rounds": numProp(), "shots": numProp(), "physical_error": numProp()}, "distance"), map[string]any{"distance": 3, "rounds": 2, "shots": 64, "physical_error": 0.003, "seed": 7}, []string{"python-research-worker", "stim", "pymatching"}, nil, false},
		"F-07c":   {[]string{"select_decision_aware"}, schemaObject(map[string]any{"candidates": map[string]any{"type": "array"}, "cost": objProp()}), map[string]any{"candidates": []map[string]any{{"id": "c1", "value_of_information": 0.4}}, "cost": map[string]any{"unit_usd": 0.01}}, []string{"go-core"}, nil, false},
		"QEM-RDM": {[]string{"mcweeny_purify"}, schemaObject(map[string]any{"mode": strProp(), "rdm1": map[string]any{"type": "array"}, "n_electrons": numProp()}, "rdm1", "n_electrons"), map[string]any{"mode": "1rdm", "rdm1": [][]float64{{0.95, 0.05}, {0.05, 0.05}}, "n_electrons": 1}, []string{"python-research-worker", "numpy"}, nil, false},
	}
	var out []CapabilityDetail
	appendCap := func(c Capability) {
		spec, ok := byID[c.ID]
		if !ok {
			kind := "benchmark"
			for _, cand := range []string{"conformal", "judge", "precision", "selector", "routing", "process", "context", "causal", "hypothesis", "debate", "memory", "reproduce", "benchmark", "resources", "routing_cost", "mitigation", "twin"} {
				if c.Name == cand {
					kind = cand
					break
				}
			}
			deps := []string{"go-core"}
			if c.Status == "python" {
				deps = []string{"python-research-worker"}
				kind = "pra_worker"
			}
			spec = struct {
				kinds  []string
				schema map[string]any
				ex     map[string]any
				deps   []string
				opt    []string
				writes bool
			}{[]string{kind}, schemaObject(map[string]any{"payload": objProp()}), map[string]any{"payload": map[string]any{}}, deps, nil, false}
		}
		out = append(out, CapabilityDetail{
			Capability: c, RunKinds: spec.kinds, InputSchema: spec.schema,
			ExamplePayload: spec.ex, Dependencies: spec.deps,
			OptionalDependencies: spec.opt, WritesArtifacts: spec.writes,
		})
	}
	for _, c := range Capabilities() {
		appendCap(c)
	}
	for _, c := range FrontierCapabilities() {
		appendCap(c)
	}
	return out
}
