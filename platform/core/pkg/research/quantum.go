package research

import (
	"errors"
	"math"
)

// ResourceRequest is an end-to-end logical-to-physical estimate.
type ResourceRequest struct {
	LogicalQubits     int     `json:"logical_qubits"`
	LogicalTCount     int     `json:"logical_t_count"`
	LogicalClifford   int     `json:"logical_clifford_count"`
	CodeDistance      int     `json:"code_distance"`
	PhysicalError     float64 `json:"physical_error_rate"`
	Threshold         float64 `json:"threshold"`
	RoutingOverhead   float64 `json:"routing_overhead"`
	DistillationRatio float64 `json:"distillation_ratio"`
	DecoderFactor     float64 `json:"decoder_factor"`
}

// ResourceEstimate is explicitly illustrative: assumptions are returned so no
// caller can cite it as a circuit-level simulation or measured result.
type ResourceEstimate struct {
	PhysicalQubitsTotal int     `json:"physical_qubits_total"`
	DataQubits          int     `json:"data_qubits"`
	AncillaQubits       int     `json:"ancilla_qubits"`
	FactoryQubits       int     `json:"factory_qubits"`
	LogicalError        float64 `json:"logical_error_rate"`
	ExecutionTimeMs     float64 `json:"execution_time_ms"`
	Illustrative        bool    `json:"illustrative"`
	Assumptions         string  `json:"assumptions"`
}

// EstimateResources computes a surface-code-style end-to-end estimate with
// explicit routing, distillation, and decoder factors. It refuses an
// unphysical device or a code at/below threshold.
func EstimateResources(req ResourceRequest) (ResourceEstimate, error) {
	if req.LogicalQubits <= 0 || req.LogicalTCount < 0 || req.LogicalClifford < 0 {
		return ResourceEstimate{}, errors.New("resources: logical qubits must be positive and gate counts non-negative")
	}
	if req.CodeDistance < 3 || req.CodeDistance%2 == 0 {
		return ResourceEstimate{}, errors.New("resources: code distance must be an odd integer >= 3")
	}
	if req.PhysicalError <= 0 || req.Threshold <= 0 || req.PhysicalError >= req.Threshold {
		return ResourceEstimate{}, errors.New("resources: physical error must be positive and below threshold")
	}
	routing := req.RoutingOverhead
	if routing <= 0 {
		routing = 2.0
	}
	distill := req.DistillationRatio
	if distill <= 0 {
		distill = 10.0
	}
	decoder := req.DecoderFactor
	if decoder <= 0 {
		decoder = 1.5
	}
	perLogical := int(math.Ceil(float64(2*req.CodeDistance*req.CodeDistance-1) * routing * decoder))
	data := req.LogicalQubits * perLogical
	ancilla := req.LogicalQubits * 2 * req.CodeDistance
	factory := int(math.Ceil(float64(req.LogicalTCount) / distill))
	if factory < 1 && req.LogicalTCount > 0 {
		factory = 1
	}
	total := data + ancilla + factory
	pL := req.PhysicalError * math.Pow(req.PhysicalError/req.Threshold, float64((req.CodeDistance+1)/2-1))
	timeMs := float64(req.LogicalClifford+req.LogicalTCount) * 0.1 * routing
	return ResourceEstimate{
		PhysicalQubitsTotal: total,
		DataQubits:          data,
		AncillaQubits:       ancilla,
		FactoryQubits:       factory,
		LogicalError:        pL,
		ExecutionTimeMs:     timeMs,
		Illustrative:        true,
		Assumptions:         "surface-code scaling with routing/decoder factors; not a circuit-level simulation",
	}, nil
}

// CouplingMap is an undirected hardware graph.
type CouplingMap struct {
	Adjacency map[int][]int `json:"adjacency"`
}

// RoutingEstimate reports SWAPs and extra depth from a logical interaction
// list.
type RoutingEstimate struct {
	Swaps      int `json:"swaps"`
	ExtraDepth int `json:"extra_depth"`
	Unroutable int `json:"unroutable"`
}

// EstimateRouting computes shortest-path SWAP overhead for each interaction.
// Disconnected pairs are counted as unroutable, not silently skipped.
func EstimateRouting(cm CouplingMap, interactions [][2]int) (RoutingEstimate, error) {
	if len(cm.Adjacency) == 0 {
		return RoutingEstimate{}, errors.New("routing: coupling map is empty")
	}
	var out RoutingEstimate
	for _, pair := range interactions {
		if pair[0] == pair[1] {
			continue
		}
		dist := bfs(cm.Adjacency, pair[0], pair[1])
		if dist < 0 {
			out.Unroutable++
			continue
		}
		if dist == 0 {
			continue
		}
		swaps := dist - 1
		out.Swaps += swaps
		out.ExtraDepth += swaps * 3
	}
	return out, nil
}

func bfs(adj map[int][]int, src, dst int) int {
	if src == dst {
		return 0
	}
	dist := map[int]int{src: 0}
	queue := []int{src}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		for _, next := range adj[n] {
			if _, ok := dist[next]; ok {
				continue
			}
			dist[next] = dist[n] + 1
			if next == dst {
				return dist[next]
			}
			queue = append(queue, next)
		}
	}
	return -1
}

// MitigationCalibration is the measured device state used to choose a method.
type MitigationCalibration struct {
	TwoQubitError float64 `json:"two_qubit_error"`
	ReadoutError  float64 `json:"readout_error"`
	Drift         float64 `json:"drift"`
	Depth         int     `json:"depth"`
}

// MitigationChoice names a method and why it is defensible.
type MitigationChoice struct {
	Method  string   `json:"method"`
	Reasons []string `json:"reasons"`
}

// SelectMitigation chooses a Frontier QEM method from measured calibration,
// aligned with kubona/mitigation/power_gate.py. Raw ZNE is never recommended
// by default (failed R2 model adequacy on IBM Heron); prefer ISA-RZ CDR,
// readout M3, or Virtual Distillation + M3.
func SelectMitigation(c MitigationCalibration) (MitigationChoice, error) {
	if c.TwoQubitError < 0 || c.ReadoutError < 0 || c.Drift < 0 || c.Depth < 0 {
		return MitigationChoice{}, errors.New("mitigation: calibration values must be non-negative")
	}
	switch {
	case c.Drift > 0.15:
		return MitigationChoice{Method: "cdr", Reasons: []string{"high drift makes extrapolation unstable; use Compile-Once ISA-RZ CDR with calibration data"}}, nil
	case c.ReadoutError > 0.05:
		return MitigationChoice{Method: "readout_correction", Reasons: []string{"readout error dominates; apply matrix-free M3/TREX measurement correction first"}}, nil
	case c.TwoQubitError > 0.01 && c.Depth > 40:
		return MitigationChoice{Method: "virtual_distillation", Reasons: []string{"deep circuit with high two-qubit error; use Transversal Virtual Distillation + M3"}}, nil
	case c.TwoQubitError > 0.005:
		return MitigationChoice{Method: "cdr", Reasons: []string{"moderate two-qubit error; ISA-RZ CDR + QWC + Z2 symmetry outperforms raw ZNE on Heron"}}, nil
	default:
		return MitigationChoice{Method: "none", Reasons: []string{"calibration below mitigation threshold"}}, nil
	}
}
