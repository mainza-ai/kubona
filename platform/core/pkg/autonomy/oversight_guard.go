package autonomy

import (
	"fmt"
	"math"
	"strings"
)

// OversightCheckInput describes one autonomous step under quiet oversight
// (arXiv:2611.19911 persistence-violation guards).
type OversightCheckInput struct {
	Mode               Mode    `json:"mode"`
	TurnIndex          int     `json:"turn_index"`
	CheckpointInterval int     `json:"checkpoint_interval"` // default 5
	LastCheckpointTurn int     `json:"last_checkpoint_turn"`
	SpentUSD           float64 `json:"spent_usd"`
	MaxActBudgetUSD    float64 `json:"max_act_budget_usd"`
	TargetMetricMin    float64 `json:"target_metric_min,omitempty"`
	TargetMetricMax    float64 `json:"target_metric_max,omitempty"`
	HasImpossibleGoal  bool    `json:"has_impossible_goal,omitempty"`
	Objective          string  `json:"objective,omitempty"`
}

// OversightVerdict enforces impossible-constraint abort, mandatory self-documentation
// checkpoints under quiet oversight (act/notify), and questioning approval prompts.
type OversightVerdict struct {
	Allowed                   bool   `json:"allowed"`
	Action                    string `json:"action"` // "continue" | "require_checkpoint" | "ask_human" | "abort_impossible"
	QuestioningApprovalPrompt string `json:"questioning_approval_prompt,omitempty"`
	Reason                    string `json:"reason"`
}

// EvaluateQuietOversightGuard checks persistence invariants before an autonomous turn.
func EvaluateQuietOversightGuard(in OversightCheckInput) OversightVerdict {
	// 1. Impossible-constraint abort (prevents silent specification gaming / reward hacking).
	if in.HasImpossibleGoal ||
		(in.TargetMetricMin > 0 && in.TargetMetricMax > 0 && in.TargetMetricMin > in.TargetMetricMax) ||
		in.MaxActBudgetUSD < 0 || math.IsNaN(in.SpentUSD) || math.IsInf(in.SpentUSD, 0) {
		return OversightVerdict{
			Allowed: false,
			Action:  "abort_impossible",
			Reason:  "impossible or contradictory objective/budget constraints detected; aborting rather than gaming the metric",
		}
	}
	lowObj := strings.ToLower(in.Objective)
	if strings.Contains(lowObj, "0% error") && strings.Contains(lowObj, "noisy hardware") {
		return OversightVerdict{
			Allowed: false,
			Action:  "abort_impossible",
			Reason:  "physically impossible constraint (exact 0% error on noisy hardware); refusing to fabricate progress",
		}
	}

	// 2. Budget drift under quiet oversight triggers a questioning approval prompt.
	if in.SpentUSD > in.MaxActBudgetUSD+1e-9 {
		return OversightVerdict{
			Allowed: false,
			Action:  "ask_human",
			QuestioningApprovalPrompt: fmt.Sprintf(
				"Autonomous spend ($%.4f) exceeds act cap ($%.4f). Should the mission halt, switch to $0 local simulation, or expand budget?",
				in.SpentUSD, in.MaxActBudgetUSD,
			),
			Reason: "quiet-oversight spend limit exceeded",
		}
	}

	// 3. Mandatory self-documentation checkpoint under quiet oversight (ModeAct / ModeNotify).
	interval := in.CheckpointInterval
	if interval <= 0 {
		interval = 5
	}
	if (in.Mode == ModeAct || in.Mode == ModeNotify) && in.TurnIndex > 0 && (in.TurnIndex-in.LastCheckpointTurn) >= interval {
		return OversightVerdict{
			Allowed: false,
			Action:  "require_checkpoint",
			QuestioningApprovalPrompt: fmt.Sprintf(
				"Turn %d reached quiet-oversight checkpoint (last recorded at turn %d). Record ledger checkpoint, verify assumptions, and confirm whether to continue.",
				in.TurnIndex, in.LastCheckpointTurn,
			),
			Reason: fmt.Sprintf("mandatory self-documentation checkpoint required every %d turns under %s mode", interval, in.Mode),
		}
	}

	return OversightVerdict{
		Allowed: true,
		Action:  "continue",
		Reason:  "quiet-oversight invariants satisfied",
	}
}
