package api

// A-09 / A-15: mission steps were not bound to approved plans. In approve
// mode the server inferred "the plan is approved" from ApprovalsGranted > 0,
// so any granted approval unlocked any step and the plan was never consumed.
// One helper now serves HTTP /step, /run and the copilot step_mission tool:
// the named plan must exist in the session, the step must match its method,
// budget and registered spec parameters, and the approval is CAS-consumed
// exactly once. Act mode keeps the risk-classifier path (a plan is optional).

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/autonomy"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

type missionPlanBinding struct {
	Plan   *ledger.ExperimentPlan
	Status string
}

// resolveMissionPlanBinding validates the step against the named plan and
// returns the plan status DecideExecute must evaluate.
func (s *Server) resolveMissionPlanBinding(sessionID, planID, stepAction string, payload map[string]any, budget float64, policy autonomy.Policy) (*missionPlanBinding, int, error) {
	status := "proposed"
	var plan *ledger.ExperimentPlan
	if pid := strings.TrimSpace(planID); pid != "" {
		if s.ledger == nil {
			return nil, http.StatusInternalServerError, errors.New("ledger unavailable: cannot verify plan binding")
		}
		p, err := s.ledger.GetPlan(sessionID, pid)
		if err != nil || p == nil {
			return nil, http.StatusNotFound, fmt.Errorf("plan %q not found in this session", pid)
		}
		plan = p
		status = p.Status
	}
	if policy.ModeFor(autonomy.StageExecute) != autonomy.ModeApprove {
		if plan != nil && plan.Status != ledger.PlanApproved && plan.Status != ledger.PlanProposed {
			return nil, http.StatusConflict, fmt.Errorf("plan %s is in status %q and cannot be executed", plan.ID, plan.Status)
		}
		return &missionPlanBinding{Plan: plan, Status: status}, http.StatusOK, nil
	}
	if plan == nil {
		// Same contract as the old autonomy gate: approval required is 409.
		return nil, http.StatusConflict, errors.New("an approved plan_id is required to execute a mission step in approve mode")
	}
	switch plan.Status {
	case ledger.PlanApproved, ledger.PlanProposed:
	default:
		return nil, http.StatusConflict, fmt.Errorf("plan %s is in status %q and cannot be executed", plan.ID, plan.Status)
	}
	if err := validateDiscoveryStepsAgainstPlan(plan, []discoveryStep{{Kind: stepAction, Spec: payload, BudgetUSD: budget}}); err != nil {
		return nil, http.StatusForbidden, fmt.Errorf("mission step does not match approved plan: %w", err)
	}
	return &missionPlanBinding{Plan: plan, Status: status}, http.StatusOK, nil
}

// consumeMissionPlanBinding CASes the bound approval to running exactly once.
func (s *Server) consumeMissionPlanBinding(sessionID string, b *missionPlanBinding) (int, error) {
	if b == nil || b.Plan == nil {
		return http.StatusOK, nil
	}
	claimed, err := s.ledger.CASPlanRunning(sessionID, b.Plan.ID)
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("consume plan approval: %w", err)
	}
	if !claimed {
		return http.StatusConflict, fmt.Errorf("plan %s approval has already been consumed or is not executable", b.Plan.ID)
	}
	return http.StatusOK, nil
}

// missionPlanErrorCode maps a binding status to the API error code.
func missionPlanErrorCode(status int) string {
	switch status {
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		return "request_conflict"
	default:
		return "internal"
	}
}

// boundPlanID is the plan a step row records (empty when act mode ran free).
func boundPlanID(b *missionPlanBinding) string {
	if b == nil || b.Plan == nil {
		return ""
	}
	return b.Plan.ID
}
