// Package research implements Kubona's research-evidence primitives:
// calibrated intervals, judge calibration, adaptive precision, experiment
// selection, capability routing, process evaluation, causal graphs, and the
// other PRA-01…PRA-24 mechanisms. It is deliberately pure Go and network-free;
// callers own execution, storage, and policy.
package research

import "sort"

// Phase labels match the platform research audit.
const (
	PhaseA = "A"
	PhaseB = "B"
	PhaseC = "C"
)

// Capability is the stable catalogue of research-evidence operations.
type Capability struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Phase       string `json:"phase"`
	Status      string `json:"status"`
	Description string `json:"description"`
}

// Capabilities returns the implemented catalogue in PRA order.
func Capabilities() []Capability {
	caps := []Capability{
		{"PRA-01", "conformal intervals", PhaseA, "go", "split-conformal prediction intervals and coverage"},
		{"PRA-02", "judge calibration", PhaseA, "go", "position/label bias and human-agreement report"},
		{"PRA-03", "adaptive precision", PhaseA, "go", "variance-targeted shot allocation with budget cap"},
		{"PRA-04", "experiment selection", PhaseA, "go", "Gaussian-process expected-improvement selector"},
		{"PRA-05", "role capability routing", PhaseA, "go", "eval-card thresholds and fallback chains"},
		{"PRA-06", "process evaluation", PhaseA, "go", "step-verified traces and verifier-ranked best-of-N"},
		{"PRA-07", "context placement", PhaseA, "go", "head/middle/tail layout and positional recall"},
		{"PRA-08", "negative results", PhaseB, "go", "typed append-only failure registry"},
		{"PRA-09", "causal experiment graph", PhaseB, "go", "DAG validation and intervention candidates"},
		{"PRA-10", "literature knowledge graph", PhaseB, "python", "Lacuna sidecar client and claim/edge store"},
		{"PRA-11", "hypothesis gate", PhaseB, "go", "novelty, feasibility, falsifiability thresholds"},
		{"PRA-12", "debate budget", PhaseB, "go", "consensus rounds with budget/stop rules"},
		{"PRA-13", "tiered memory", PhaseB, "go", "episodic/semantic/strategic consolidation"},
		{"PRA-14", "artifact reproduction", PhaseB, "go", "manifest hash verification and fail-closed execution"},
		{"PRA-15", "dynamic benchmarks", PhaseB, "go", "seeded generated instances with provenance"},
		{"PRA-16", "QEC decoder lab", PhaseB, "python", "surface-code logical-error and latency harness"},
		{"PRA-17", "QEC resource estimate", PhaseB, "go", "logical-to-physical overhead with assumptions"},
		{"PRA-18", "routing-aware scoring", PhaseB, "go", "coupling-map SWAP/depth overhead"},
		{"PRA-19", "barren-plateau diagnostics", PhaseB, "python", "gradient-variance scaling"},
		{"PRA-20", "mitigation selection", PhaseB, "go", "model-adequacy-driven method choice"},
		{"PRA-21", "MLIP/GNN screening", PhaseC, "python", "anchored kernel surrogate with uncertainty"},
		{"PRA-22", "calibration twin", PhaseC, "go", "backend state, drift, and refresh decisions"},
		{"PRA-23", "symbolic regression", PhaseC, "python", "sparse closed-form equation discovery"},
		{"PRA-24", "federated claim checking", PhaseC, "go", "tenant-scoped grants and hashed claims"},
	}
	sort.Slice(caps, func(i, j int) bool { return caps[i].ID < caps[j].ID })
	return caps
}

// FrontierCapabilities lists the Wave 6 Frontier & QEM extensions wired into
// Run() and the Python bridge pra_worker rail (AUD-02, AUD-07).
func FrontierCapabilities() []Capability {
	return []Capability{
		{"F-01", "memrl_recall", PhaseC, "go", "MemRL two-phase Q-utility retrieval & strategic failure protection"},
		{"F-02", "compile_trace_skill", PhaseC, "go", "Wilson lower-bound trace-compiled skill promotion"},
		{"F-03", "mission_blame", PhaseC, "python", "Blame-before-repair structured failure attribution"},
		{"F-04", "probe_harness_edit", PhaseC, "go", "SciMARS isolated Public Probe harness edit gating"},
		{"F-05a", "judge_transitivity", PhaseC, "go", "3-cycle pairwise transitivity violation detector"},
		{"F-05b", "judge_rubric", PhaseC, "go", "Autorubric abstention-aware judge gate"},
		{"F-06", "circuit_prover", PhaseC, "python", "Pistis 5-condition formalization faithfulness audit"},
		{"F-07a", "cut_gnn_qem", PhaseC, "python", "4-qubit Cut-GNN + drift-subspace adversarial QEM mitigator"},
		{"F-07b", "coset_ensemble", PhaseC, "python", "Degenerate QEC coset ensemble decoder benchmark"},
		{"F-07c", "select_decision_aware", PhaseC, "go", "Decision-aware Bayesian experimental design (EVoC/$)"},
		{"QEM-RDM", "mcweeny_purify", PhaseC, "python", "McWeeny 1-RDM & N-representable 2-RDM purification"},
	}
}
