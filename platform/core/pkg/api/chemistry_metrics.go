package api

// Chemistry compute operation counters for /metrics (C0.11).
// In-process counters answer "are chemistry operations running/failing" for
// the operator; they never expose prompt/spec content or fabricate values.

import (
	"fmt"
	"io"
	"sort"
	"sync"
)

var (
	chemistryMetricsMu sync.Mutex
	chemistryOpCounts  = map[string]int64{}
)

func recordChemistryOperation(kind, outcome string) {
	if kind == "" {
		kind = "unknown"
	}
	if outcome == "" {
		outcome = "unknown"
	}
	chemistryMetricsMu.Lock()
	chemistryOpCounts[kind+"\x00"+outcome]++
	chemistryMetricsMu.Unlock()
}

func (s *Server) renderChemistryMetrics(w io.Writer) {
	chemistryMetricsMu.Lock()
	copied := make(map[string]int64, len(chemistryOpCounts))
	for k, v := range chemistryOpCounts {
		copied[k] = v
	}
	chemistryMetricsMu.Unlock()
	if len(copied) == 0 {
		return
	}
	keys := make([]string, 0, len(copied))
	for k := range copied {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Fprintln(w, "# HELP kubona_chemistry_operations_total Chemistry bridge operations by internal kind and outcome.")
	fmt.Fprintln(w, "# TYPE kubona_chemistry_operations_total counter")
	for _, k := range keys {
		var kind, outcome string
		for i := 0; i < len(k); i++ {
			if k[i] == 0 {
				kind, outcome = k[:i], k[i+1:]
				break
			}
		}
		fmt.Fprintf(w, "kubona_chemistry_operations_total{kind=%q,outcome=%q} %d\n", kind, outcome, copied[k])
	}
}
