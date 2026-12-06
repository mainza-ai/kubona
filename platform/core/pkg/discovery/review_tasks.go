package discovery

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/research"
)

// ReviewCritique is one structured reviewer finding from peer review.
type ReviewCritique struct {
	CritiqueID       string `json:"critique_id"`
	Section          string `json:"section"`
	Severity         string `json:"severity"` // "major" | "minor"
	Text             string `json:"text"`
	CitedMetric      string `json:"cited_metric,omitempty"`
	ReviewerAsserted string `json:"reviewer_asserted,omitempty"`
	ActualLedgerVal  string `json:"actual_ledger_val,omitempty"`
}

// RemediationTask is a premise-checked action derived from a peer-review finding
// (P3.4 + PremiseCheck arXiv:2610.21046). Invalid reviewer premises generate a
// polite rebuttal task rather than blindly altering valid science.
type RemediationTask struct {
	TaskID         string `json:"task_id"`
	CritiqueID     string `json:"critique_id"`
	ActionKind     string `json:"action_kind"` // "run_experiment" | "revise_prose" | "rebut_premise_error"
	PremiseValid   bool   `json:"premise_valid"`
	Priority       string `json:"priority"` // "high" | "medium" | "low"
	Instruction    string `json:"instruction"`
	TargetSection  string `json:"target_section"`
}

// ReviewToTasks translates reviewer critiques into premise-checked remediation
// tasks (PremiseCheck, arXiv:2610.21046).
func ReviewToTasks(critiques []ReviewCritique) []RemediationTask {
	tasks := make([]RemediationTask, 0, len(critiques))
	for i, c := range critiques {
		tid := fmt.Sprintf("revtask_%d", i+1)
		// PremiseCheck: if the reviewer's asserted value contradicts the recorded
		// ledger ground truth, flag a premise error -> rebuttal, not code/data edit.
		if strings.TrimSpace(c.ReviewerAsserted) != "" &&
			strings.TrimSpace(c.ActualLedgerVal) != "" &&
			!strings.EqualFold(strings.TrimSpace(c.ReviewerAsserted), strings.TrimSpace(c.ActualLedgerVal)) {
			tasks = append(tasks, RemediationTask{
				TaskID:        tid,
				CritiqueID:    c.CritiqueID,
				ActionKind:    "rebut_premise_error",
				PremiseValid:  false,
				Priority:      "high",
				TargetSection: c.Section,
				Instruction: fmt.Sprintf(
					"Draft factual rebuttal for %s: reviewer asserted %s=%s, but authoritative ledger records %s",
					c.CritiqueID, c.CitedMetric, c.ReviewerAsserted, c.ActualLedgerVal,
				),
			})
			continue
		}
		low := strings.ToLower(c.Text)
		kind := "revise_prose"
		if strings.Contains(low, "baseline") || strings.Contains(low, "ablation") ||
			strings.Contains(low, "reproduce") || strings.Contains(low, "more shots") ||
			strings.Contains(low, "held-out") || strings.Contains(low, "decoder") {
			kind = "run_experiment"
		}
		prio := "medium"
		if strings.EqualFold(c.Severity, "major") {
			prio = "high"
		}
		tasks = append(tasks, RemediationTask{
			TaskID:        tid,
			CritiqueID:    c.CritiqueID,
			ActionKind:    kind,
			PremiseValid:  true,
			Priority:      prio,
			TargetSection: c.Section,
			Instruction:   strings.TrimSpace(c.Text),
		})
	}
	return tasks
}

// RunTasteAudit delegates to pkg/research.CalibrateJudge (M-P1-4 / P3.5) to
// measure position bias, label bias, and human agreement before trusting any
// automated hypothesis/manuscript judge.
func RunTasteAudit(cases []research.JudgeCase) (research.JudgeReport, error) {
	return research.CalibrateJudge(cases)
}

// FrontierEntry is one non-dominated, server_measured point on the QEC Pareto frontier.
type FrontierEntry struct {
	RunID             string  `json:"run_id"`
	CodeCanonicalHash string  `json:"code_canonical_hash"`
	CodeFamily        string  `json:"code_family"`
	N                 int     `json:"n"`
	K                 int     `json:"k"`
	DProved           int     `json:"d_proved"`
	FOM               float64 `json:"fom"` // k * d^2 / n
	LogicalErrorRate  float64 `json:"logical_error_rate"`
	CIHigh            float64 `json:"ci_high"`
	NoiseModel        string  `json:"noise_model"`
	Decoder           string  `json:"decoder"`
}

// FrontierMap holds the Pareto-undominated set and rejected/dominated counts (P3.6).
type FrontierMap struct {
	Frontier              []FrontierEntry `json:"frontier"`
	AdmittedCount         int             `json:"admitted_count"`
	RejectedUntrust       int             `json:"rejected_untrusted_count"`
	UnprovedDistanceCount int             `json:"unproved_distance_count"`
	DominatedCount        int             `json:"dominated_count"`
}

// BuildFrontierMap computes the strict Pareto frontier over (smaller N, larger FOM,
// lower CIHigh) exclusively from completed, valid, server_measured qec_runs (P3.6).
// Runs that are server_measured but lack a proved distance (e.g. memory-only sims)
// are counted under UnprovedDistanceCount rather than RejectedUntrust (GA-08).
func BuildFrontierMap(runs []ledger.QecRunRecord) FrontierMap {
	fm := FrontierMap{Frontier: []FrontierEntry{}}
	eligible := make([]FrontierEntry, 0, len(runs))
	for _, r := range runs {
		if r.ExecutionStatus != "completed" || r.MeasurementStatus != "valid" || r.ProvenanceTier != "server_measured" {
			fm.RejectedUntrust++
			continue
		}
		if r.N <= 0 || r.K <= 0 || r.DProved <= 0 {
			fm.UnprovedDistanceCount++
			continue
		}
		fom := float64(r.K*r.DProved*r.DProved) / float64(r.N)
		eligible = append(eligible, FrontierEntry{
			RunID:             r.RunID,
			CodeCanonicalHash: r.CodeCanonicalHash,
			CodeFamily:        r.CodeFamily,
			N:                 r.N,
			K:                 r.K,
			DProved:           r.DProved,
			FOM:               fom,
			LogicalErrorRate:  r.LogicalErrorRate,
			CIHigh:            r.CIHigh,
			NoiseModel:        r.NoiseModel,
			Decoder:           r.Decoder,
		})
	}
	for i, a := range eligible {
		dominated := false
		for j, b := range eligible {
			if i == j {
				continue
			}
			// b dominates a iff b is at least as good on N (<=), FOM (>=), and CIHigh (<=), and strictly better on at least one.
			noWorse := b.N <= a.N && b.FOM >= a.FOM && b.CIHigh <= a.CIHigh
			strictlyBetter := b.N < a.N || b.FOM > a.FOM || b.CIHigh < a.CIHigh
			if noWorse && strictlyBetter {
				dominated = true
				break
			}
		}
		if dominated {
			fm.DominatedCount++
		} else {
			fm.Frontier = append(fm.Frontier, a)
		}
	}
	sort.Slice(fm.Frontier, func(i, j int) bool {
		if fm.Frontier[i].FOM != fm.Frontier[j].FOM {
			return fm.Frontier[i].FOM > fm.Frontier[j].FOM
		}
		return fm.Frontier[i].CIHigh < fm.Frontier[j].CIHigh
	})
	fm.AdmittedCount = len(fm.Frontier)
	return fm
}

// MergeUnionProposerPool merges hypotheses across diverse proposer families
// (arXiv:2611.04420 union pools), preserving pool provenance and removing duplicates.
func MergeUnionProposerPool(pools map[string][]HypothesisBelief) []HypothesisBelief {
	poolNames := make([]string, 0, len(pools))
	for k := range pools {
		poolNames = append(poolNames, k)
	}
	sort.Strings(poolNames)
	seen := map[string]bool{}
	merged := []HypothesisBelief{}
	for _, pname := range poolNames {
		for _, h := range pools[pname] {
			key := strings.ToLower(strings.TrimSpace(h.Statement))
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			h.ProposerPool = pname
			merged = append(merged, h)
		}
	}
	return merged
}
