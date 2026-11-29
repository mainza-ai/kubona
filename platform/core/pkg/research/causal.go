package research

import (
	"errors"
	"sort"
)

// CauseEdge is one directed causal hypothesis.
type CauseEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// CausalGraph is a small DAG with observed-variable tracking. It refuses
// cycles and unknown endpoints: an acyclic graph is the precondition for
// intervention reasoning, not a cosmetic choice.
type CausalGraph struct {
	Nodes    map[string]bool `json:"nodes"`
	Edges    []CauseEdge     `json:"edges"`
	Observed map[string]bool `json:"observed"`
}

// NewCausalGraph builds a graph from nodes and edges, validating acyclicity.
func NewCausalGraph(nodes []string, edges []CauseEdge) (CausalGraph, error) {
	g := CausalGraph{Nodes: map[string]bool{}, Observed: map[string]bool{}}
	for _, n := range nodes {
		if n == "" {
			return CausalGraph{}, errors.New("causal: node names must be non-empty")
		}
		g.Nodes[n] = true
	}
	for _, e := range edges {
		if err := g.AddEdge(e); err != nil {
			return CausalGraph{}, err
		}
	}
	return g, nil
}

// AddEdge adds a directed edge, refusing self-loops, unknown endpoints, and
// cycles.
func (g *CausalGraph) AddEdge(e CauseEdge) error {
	if !g.Nodes[e.From] || !g.Nodes[e.To] {
		return errors.New("causal: edge endpoint is not a declared node")
	}
	if e.From == e.To {
		return errors.New("causal: self-loops are not causal edges")
	}
	for _, existing := range g.Edges {
		if existing == e {
			return nil
		}
	}
	g.Edges = append(g.Edges, e)
	if g.hasPath(e.To, e.From, map[string]bool{}) {
		g.Edges = g.Edges[:len(g.Edges)-1]
		return errors.New("causal: edge would create a cycle")
	}
	return nil
}

func (g CausalGraph) hasPath(from, to string, seen map[string]bool) bool {
	if from == to {
		return true
	}
	if seen[from] {
		return false
	}
	seen[from] = true
	for _, e := range g.Edges {
		if e.From == from && g.hasPath(e.To, to, seen) {
			return true
		}
	}
	return false
}

// TopologicalOrder returns a deterministic order, or an error if a cycle
// slipped past construction.
func (g CausalGraph) TopologicalOrder() ([]string, error) {
	indeg := map[string]int{}
	for n := range g.Nodes {
		indeg[n] = 0
	}
	for _, e := range g.Edges {
		indeg[e.To]++
	}
	var out []string
	nodes := make([]string, 0, len(g.Nodes))
	for n := range g.Nodes {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	for len(out) < len(g.Nodes) {
		progress := false
		for _, n := range nodes {
			if indeg[n] == 0 {
				out = append(out, n)
				indeg[n] = -1
				for _, e := range g.Edges {
					if e.From == n {
						indeg[e.To]--
					}
				}
				progress = true
			}
		}
		if !progress {
			return nil, errors.New("causal: graph contains a cycle")
		}
	}
	return out, nil
}

// InterventionCandidates returns the unobserved parents of target. These are
// the next perturbations that could identify a causal direction; observed
// parents are already conditioned on.
func (g CausalGraph) InterventionCandidates(target string) ([]string, error) {
	if !g.Nodes[target] {
		return nil, errors.New("causal: target is not a declared node")
	}
	var out []string
	seen := map[string]bool{}
	for _, e := range g.Edges {
		if e.To == target && !g.Observed[e.From] && !seen[e.From] {
			seen[e.From] = true
			out = append(out, e.From)
		}
	}
	return out, nil
}

// MarkObserved records a variable as measured. It is idempotent.
func (g *CausalGraph) MarkObserved(node string) error {
	if !g.Nodes[node] {
		return errors.New("causal: node is not declared")
	}
	g.Observed[node] = true
	return nil
}
