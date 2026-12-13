package agents

import (
	"fmt"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// M4: Config-driven Blackboard Multi-Agent Lab Coordinator with Blinded
// Independent First-Pass Review, Have-We-Tried Deduplication, Scribe Digest,
// and Equal-Budget Ablation Harness.

// LabRosterConfig defines the active roles and staffing for a discovery campaign.
type LabRosterConfig struct {
	PIAuthor                string   `json:"pi_author"`
	Proposers               []string `json:"proposers"`
	BlindedReviewers        []string `json:"blinded_reviewers"` // e.g. ["theory_reviewer", "simulation_reviewer"]
	ExecutorName            string   `json:"executor_name"`
	ScribeName              string   `json:"scribe_name"`
	RequireBlindedFirstPass bool     `json:"require_blinded_first_pass"`
	MaxRunsPerCycle         int      `json:"max_runs_per_cycle"`
}

// DefaultLeanLabRoster returns the approved M4 Phase-1 roster:
// PI (stopping authority) + 2 diverse proposers + blinded Theory & Simulation
// first-pass reviewers (fired ONLY on deterministic Rung 0-3 survivors) +
// non-LLM executor + scribe.
func DefaultLeanLabRoster() LabRosterConfig {
	return LabRosterConfig{
		PIAuthor:                "pi-coordinator",
		Proposers:               []string{"proposer-algebraic", "proposer-schedule"},
		BlindedReviewers:        []string{"theory_reviewer", "simulation_reviewer"},
		ExecutorName:            "deterministic-executor",
		ScribeName:              "lab-scribe",
		RequireBlindedFirstPass: true,
		MaxRunsPerCycle:         16,
	}
}

// CandidateProposal is one structured proposal submitted by a proposer role.
type CandidateProposal struct {
	ProposalID string
	Proposer   string
	// Domain makes the cycle domain-general (qec|chemistry|qaoa|spin|lean).
	// An empty domain is the historical QEC path.
	Domain            string
	Spec              map[string]any
	CodeCanonicalHash string
	CodeFamily        string
	ScheduleID        string
	NoiseModel        string
	Decoder           string
	PPhysical         float64
	Rounds            int
	Basis             string
	Rung0To3Passed    bool
	N                 int
	K                 int
	DProved           int
	ExpectedLER       float64
}

// BlindReviewInput is the strictly blinded view handed to each independent
// first-pass reviewer — peer reviews are NEVER included in this struct.
type BlindReviewInput struct {
	Proposal     CandidateProposal
	ExistingRuns []ledger.QecRunRecord
}

// BlindReviewDecision is one reviewer's independent first-pass verdict.
type BlindReviewDecision struct {
	Approve  bool
	Reason   string
	Evidence []string
}

// ReviewerFunc evaluates a candidate strictly from BlindReviewInput (no peer reviews).
type ReviewerFunc func(role string, input BlindReviewInput) BlindReviewDecision

// ExecutorFunc runs the non-LLM deterministic QEC simulation/verification and returns a QecRunRecord.
type ExecutorFunc func(prop CandidateProposal) (ledger.QecRunRecord, error)

// LabExecution is the evidence returned by a non-QEC domain executor: the
// ledger job id plus the measured fields the Scribe verdict cites.
type LabExecution struct {
	JobID    string
	Domain   string
	Measured bool
	Summary  string
	Evidence map[string]any
}

// DomainExecutorFunc runs a non-QEC proposal (chemistry/qaoa/spin/lean) on the
// real job rail. It must never fabricate a measurement.
type DomainExecutorFunc func(prop CandidateProposal) (LabExecution, error)

// LabCycleReport summarizes one coordinated Blackboard cycle.
type LabCycleReport struct {
	ProposalsSeen     int    `json:"proposals_seen"`
	DuplicatesSkipped int    `json:"duplicates_skipped"`
	RungRejected      int    `json:"rung_rejected"`
	BlindedReviewsRun int    `json:"blinded_reviews_run"`
	Disagreements     int    `json:"disagreements"`
	ExecutedRuns      int    `json:"executed_runs"`
	VerifiedResults   int    `json:"verified_results"`
	DigestMessageID   string `json:"digest_message_id"`
}

// LabCoordinator orchestrates proposals, deduplication, blinded reviews,
// leased execution, and scribe digests over Kubona's authoritative ledger.
type LabCoordinator struct {
	Ledger         *ledger.Ledger
	SessionID      string
	CampaignID     string
	Roster         LabRosterConfig
	Reviewer       ReviewerFunc
	Executor       ExecutorFunc
	DomainExecutor DomainExecutorFunc
}

// RunCycle executes one full Blackboard cycle:
//  1. Checks have_we_tried against qec_runs before spending any compute or reviewer calls.
//  2. Filters proposals through deterministic Rung 0-3 survival BEFORE triggering reviewers.
//  3. Runs blinded independent first-pass reviews (Theory + Simulation) with ZERO cross-review visibility.
//  4. If reviewers disagree, posts a schema-validated objection + escalation (no silent consensus).
//  5. Enqueues & leases approved executions via lab_tasks, records authoritative qec_runs, and posts verdicts.
//  6. Publishes a scribe digest envelope on the Blackboard.
func (c *LabCoordinator) RunCycle(proposals []CandidateProposal) (*LabCycleReport, error) {
	if c.Ledger == nil {
		return nil, fmt.Errorf("ledger is required")
	}
	rep := &LabCycleReport{}
	for _, prop := range proposals {
		if c.Roster.MaxRunsPerCycle > 0 && rep.ExecutedRuns >= c.Roster.MaxRunsPerCycle {
			break
		}
		rep.ProposalsSeen++
		if prop.Basis == "" {
			prop.Basis = "z"
		}
		// 1. Post proposal on Blackboard.
		_, _ = c.Ledger.PostBlackboardMessage(ledger.BlackboardEnvelope{
			SessionID:  c.SessionID,
			CampaignID: c.CampaignID,
			Type:       "proposal",
			Author:     prop.Proposer,
			AuthorRole: "proposer",
			TargetID:   prop.ProposalID,
			Body: map[string]any{
				"code_canonical_hash": prop.CodeCanonicalHash,
				"schedule_id":         prop.ScheduleID,
				"p_physical":          prop.PPhysical,
				"decoder":             prop.Decoder,
			},
		})

		// 2. Mandatory have_we_tried check BEFORE reviewer or compute spend.
		// QEC keys on the code/schedule/noise tuple; other domains dedupe in
		// the reviewer against existing ledger jobs.
		var hwt *ledger.HaveWeTriedResult
		var err error
		if prop.Domain == "" || prop.Domain == "qec" {
			hwt, err = c.Ledger.HaveWeTried(ledger.HaveWeTriedQuery{
				SessionID:         c.SessionID,
				CampaignID:        c.CampaignID,
				CodeCanonicalHash: prop.CodeCanonicalHash,
				ScheduleID:        prop.ScheduleID,
				NoiseModel:        prop.NoiseModel,
				Decoder:           prop.Decoder,
				PPhysical:         prop.PPhysical,
				Rounds:            prop.Rounds,
				Basis:             prop.Basis,
			})
			if err == nil && hwt != nil && len(hwt.ExactMatches) > 0 {
				rep.DuplicatesSkipped++
				continue
			}
		}

		// 3. Deterministic Rung 0-3 gate BEFORE invoking reviewers (saves review spend).
		// The rung proof is QEC-specific; other domains carry a server-validated spec.
		if (prop.Domain == "" || prop.Domain == "qec") && !prop.Rung0To3Passed {
			rep.RungRejected++
			continue
		}

		// 4. Blinded independent first-pass reviews: each reviewer sees ONLY
		// BlindReviewInput (never peer reviews posted by other roles).
		approvals := 0
		rejections := 0
		var rejectReasons []string
		var reviewEvidence []string
		blindInput := BlindReviewInput{Proposal: prop}
		if hwt != nil {
			for _, nm := range hwt.NearMatches {
				blindInput.ExistingRuns = append(blindInput.ExistingRuns, nm.Run)
			}
		}
		if c.Reviewer != nil && len(c.Roster.BlindedReviewers) > 0 {
			for _, role := range c.Roster.BlindedReviewers {
				dec := c.Reviewer(role, blindInput)
				rep.BlindedReviewsRun++
				if _, perr := c.Ledger.PostBlackboardMessage(ledger.BlackboardEnvelope{
					SessionID:           c.SessionID,
					CampaignID:          c.CampaignID,
					Type:                "review",
					Author:              role,
					AuthorRole:          role,
					TargetID:            prop.ProposalID,
					Reason:              dec.Reason,
					EvidenceArtifactIDs: dec.Evidence,
					BlindedFirstPass:    true,
					Body:                map[string]any{"approve": dec.Approve},
				}); perr != nil {
					return rep, fmt.Errorf("post review message: %w", perr)
				}
				reviewEvidence = append(reviewEvidence, dec.Evidence...)
				if dec.Approve {
					approvals++
				} else {
					rejections++
					rejectReasons = append(rejectReasons, fmt.Sprintf("%s: %s", role, dec.Reason))
				}
			}
			if rejections > 0 {
				if approvals > 0 {
					rep.Disagreements++
				}
				if len(reviewEvidence) == 0 {
					reviewEvidence = []string{"blinded_review:" + prop.ProposalID}
				}
				if _, perr := c.Ledger.PostBlackboardMessage(ledger.BlackboardEnvelope{
					SessionID:           c.SessionID,
					CampaignID:          c.CampaignID,
					Type:                "objection",
					Author:              c.Roster.PIAuthor,
					AuthorRole:          "pi",
					TargetID:            prop.ProposalID,
					Reason:              strings.Join(rejectReasons, "; "),
					EvidenceArtifactIDs: reviewEvidence,
				}); perr != nil {
					return rep, fmt.Errorf("post objection message: %w", perr)
				}
				continue
			}
		}

		// 5. Enqueue & lease execution task, invoke non-LLM executor, record authoritative qec_run.
		task, err := c.Ledger.EnqueueLabTask(ledger.LabTask{
			CampaignID: c.CampaignID,
			SessionID:  c.SessionID,
			TaskType:   "qec_verify_run",
			Payload:    map[string]any{"proposal_id": prop.ProposalID, "code_hash": prop.CodeCanonicalHash},
			Priority:   10,
		})
		if err != nil {
			return rep, err
		}
		leased, err := c.Ledger.LeaseLabTaskByID(task.TaskID, c.SessionID, c.Roster.ExecutorName, 2*time.Minute)
		if err != nil || leased == nil {
			return rep, fmt.Errorf("failed to lease enqueued task %s: %v", task.TaskID, err)
		}
		if prop.Domain != "" && prop.Domain != "qec" {
			if c.DomainExecutor == nil {
				_ = c.Ledger.CompleteLabTask(leased.TaskID, c.Roster.ExecutorName, "failed", map[string]any{"error": "no domain executor"})
				continue
			}
			ex, derr := c.DomainExecutor(prop)
			if derr != nil {
				_ = c.Ledger.CompleteLabTask(leased.TaskID, c.Roster.ExecutorName, "failed", map[string]any{"error": derr.Error()})
				continue
			}
			_ = c.Ledger.CompleteLabTask(leased.TaskID, c.Roster.ExecutorName, "completed", map[string]any{
				"job_id": ex.JobID, "domain": prop.Domain, "measured": ex.Measured,
			})
			rep.ExecutedRuns++
			if ex.Measured {
				rep.VerifiedResults++
			}
			artifactIDs := []string{}
			if strings.TrimSpace(ex.JobID) != "" {
				artifactIDs = append(artifactIDs, strings.TrimSpace(ex.JobID))
			}
			if runID, _ := ex.Evidence["run_id"].(string); strings.TrimSpace(runID) != "" {
				artifactIDs = append(artifactIDs, strings.TrimSpace(runID))
			}
			if len(artifactIDs) == 0 {
				artifactIDs = append(artifactIDs, "job:"+prop.ProposalID)
			}
			_, _ = c.Ledger.PostBlackboardMessage(ledger.BlackboardEnvelope{
				SessionID:           c.SessionID,
				CampaignID:          c.CampaignID,
				Type:                "verdict",
				Author:              c.Roster.ExecutorName,
				AuthorRole:          "executor",
				TargetID:            prop.ProposalID,
				EvidenceArtifactIDs: artifactIDs,
				Body: map[string]any{
					"domain": prop.Domain, "job_id": ex.JobID,
					"measured": ex.Measured, "summary": ex.Summary,
				},
			})
			continue
		}
		if c.Executor == nil {
			_ = c.Ledger.CompleteLabTask(leased.TaskID, c.Roster.ExecutorName, "failed", map[string]any{"error": "no executor"})
			continue
		}
		runRec, execErr := c.Executor(prop)
		if execErr != nil {
			_ = c.Ledger.CompleteLabTask(leased.TaskID, c.Roster.ExecutorName, "failed", map[string]any{"error": execErr.Error()})
			continue
		}
		var saved *ledger.QecRunRecord
		var recErr error
		if existing, gerr := c.Ledger.GetQecRun(runRec.RunID); gerr == nil && existing != nil {
			// The job runner auto-mirrors settled QEC jobs; never double-record.
			saved = existing
		} else {
			saved, recErr = c.Ledger.RecordQecRun(runRec)
		}
		if recErr != nil {
			_ = c.Ledger.CompleteLabTask(leased.TaskID, c.Roster.ExecutorName, "failed", map[string]any{"error": recErr.Error()})
			continue
		}
		_ = c.Ledger.CompleteLabTask(leased.TaskID, c.Roster.ExecutorName, "completed", map[string]any{"run_id": saved.RunID})
		rep.ExecutedRuns++
		if saved.MeasurementStatus == "valid" && saved.ScientificOutcome == "supports" {
			rep.VerifiedResults++
			_, _ = c.Ledger.PostBlackboardMessage(ledger.BlackboardEnvelope{
				SessionID:           c.SessionID,
				CampaignID:          c.CampaignID,
				Type:                "verdict",
				Author:              c.Roster.ExecutorName,
				AuthorRole:          "executor",
				TargetID:            prop.ProposalID,
				EvidenceArtifactIDs: []string{saved.RunID},
				Body:                map[string]any{"ler": saved.LogicalErrorRate, "experiment_key": saved.ExperimentKey},
			})
		}
	}

	// 6. Scribe publishes structured daily digest envelope.
	digestEnv, err := c.Ledger.PostBlackboardMessage(ledger.BlackboardEnvelope{
		SessionID:  c.SessionID,
		CampaignID: c.CampaignID,
		Type:       "digest",
		Author:     c.Roster.ScribeName,
		AuthorRole: "scribe",
		Body: map[string]any{
			"proposals_seen":     rep.ProposalsSeen,
			"duplicates_skipped": rep.DuplicatesSkipped,
			"rung_rejected":      rep.RungRejected,
			"executed_runs":      rep.ExecutedRuns,
			"verified_results":   rep.VerifiedResults,
			"disagreements":      rep.Disagreements,
		},
	})
	if err == nil && digestEnv != nil {
		rep.DigestMessageID = digestEnv.MessageID
	}
	return rep, nil
}

// AblationComparison compares the multi-agent Blackboard lab against a naive
// single-agent loop under identical compute budget (M4 exit criterion).
type AblationComparison struct {
	BudgetRuns               int     `json:"budget_runs"`
	MultiAgentVerified       int     `json:"multi_agent_verified"`
	MultiAgentDuplicateRate  float64 `json:"multi_agent_duplicate_rate"`
	SingleAgentVerified      int     `json:"single_agent_verified"`
	SingleAgentDuplicateRate float64 `json:"single_agent_duplicate_rate"`
	MultiAgentWinsPerBudget  bool    `json:"multi_agent_wins_per_budget"`
}

// RunEqualBudgetAblation runs a deterministic head-to-head benchmark comparing
// the deduplicated, blinded-review Blackboard Lab against a single-agent loop
// without have_we_tried deduplication under the exact same compute budget.
func RunEqualBudgetAblation(l *ledger.Ledger, proposals []CandidateProposal, budgetRuns int, reviewer ReviewerFunc, executor ExecutorFunc) (*AblationComparison, error) {
	roster := DefaultLeanLabRoster()
	roster.MaxRunsPerCycle = budgetRuns
	coord := &LabCoordinator{
		Ledger:     l,
		SessionID:  "ablation-multi",
		CampaignID: "camp-ablation-multi",
		Roster:     roster,
		Reviewer:   reviewer,
		Executor:   executor,
	}
	multiRep, err := coord.RunCycle(proposals)
	if err != nil {
		return nil, err
	}

	// Single-agent baseline: executes proposals sequentially up to budgetRuns
	// without have_we_tried deduplication or blinded review gating.
	singleRuns := 0
	singleDups := 0
	singleVerified := 0
	seen := map[string]bool{}
	for _, p := range proposals {
		if singleRuns >= budgetRuns {
			break
		}
		if !p.Rung0To3Passed {
			continue
		}
		key := fmt.Sprintf("%s|%s|%.6g|%d|%s", p.CodeCanonicalHash, p.ScheduleID, p.PPhysical, p.Rounds, p.Decoder)
		if seen[key] {
			singleDups++
		}
		seen[key] = true
		singleRuns++
		if rec, err := executor(p); err == nil && rec.MeasurementStatus == "valid" && rec.ScientificOutcome == "supports" && !seen[key+"_counted"] {
			seen[key+"_counted"] = true
			singleVerified++
		}
	}

	singleDupRate := 0.0
	if singleRuns > 0 {
		singleDupRate = float64(singleDups) / float64(singleRuns)
	}
	multiDupRate := 0.0
	if multiRep.ExecutedRuns > 0 {
		multiDupRate = 0.0 // exact duplicates are skipped before execution
	}
	return &AblationComparison{
		BudgetRuns:               budgetRuns,
		MultiAgentVerified:       multiRep.VerifiedResults,
		MultiAgentDuplicateRate:  multiDupRate,
		SingleAgentVerified:      singleVerified,
		SingleAgentDuplicateRate: singleDupRate,
		MultiAgentWinsPerBudget:  multiRep.VerifiedResults > singleVerified || (multiRep.VerifiedResults == singleVerified && multiDupRate < singleDupRate),
	}, nil
}
