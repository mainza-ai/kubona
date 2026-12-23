package api

// Manuscript verification (AG-5).
//
// Verification checks two things against recorded state, never against the
// manuscript itself: every measurement-like number must appear in a job result,
// claim evidence, plan result, or campaign snapshot, and every citation must
// resolve externally (DOI match, or a close title match when no DOI is given).
//
// The report is persisted bound to the content hash and recomputed at signoff.
// A fabricated number or dead citation refuses signoff; an unavailable
// resolver refuses unless the operator explicitly acknowledges it. The
// acknowledgment is sealed in the signed event, so "unverified" is never
// silently promoted to "verified".

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/secret"
	"github.com/mainza-ai/kubona/core/pkg/verify"
	pb "github.com/mainza-ai/kubona/core/proto"
)

func (s *Server) handleManuscriptVerification(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if strings.TrimSpace(ms.VerificationJSON) == "" {
			writeJSON(w, http.StatusOK, map[string]any{"report": nil, "status": "not_verified"})
			return
		}
		var report verify.Report
		if err := json.Unmarshal([]byte(ms.VerificationJSON), &report); err != nil {
			WriteAPIError(w, "internal", "stored verification report is unreadable", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"report": report, "status": report.Summary.Status})
	case http.MethodPost:
		report, err := s.verifyManuscript(r.Context(), sessionID, ms)
		if err != nil {
			WriteAPIError(w, "internal", "verification failed: "+err.Error(), nil)
			return
		}
		if err := s.ledger.SetManuscriptVerification(sessionID, id, report.JSON()); err != nil {
			WriteAPIError(w, "internal", "verification persistence failed: "+err.Error(), nil)
			return
		}
		if len(report.Citations) > 0 {
			verifiedByKey := make(map[string]bool, len(report.Citations))
			for _, cf := range report.Citations {
				verifiedByKey[cf.Key] = cf.Status == verify.CitationVerifiedDOI || cf.Status == verify.CitationVerifiedTitle
			}
			if err := s.ledger.SetManuscriptCitationsVerified(sessionID, id, verifiedByKey); err != nil {
				WriteAPIError(w, "internal", "citation verification persistence failed: "+err.Error(), nil)
				return
			}
		}
		if err := s.recordManuscriptEvent(sessionID, "manuscript_verified", map[string]any{
			"manuscript_id": id, "content_hash": ms.ContentHash,
			"status": report.Summary.Status, "numbers_checked": report.Summary.NumbersChecked,
			"citations_checked": report.Summary.CitationsChecked,
			"blocking":          report.Summary.Blocking,
		}); err != nil {
			WriteAPIError(w, "internal", "verification event failed: "+err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"report": report, "status": report.Summary.Status})
	default:
		WriteAPIError(w, "method_not_allowed", "verification supports GET and POST", nil)
	}
}

// verifyManuscript computes the report for the manuscript's current content.
func (s *Server) verifyManuscript(ctx context.Context, sessionID string, ms *ledger.Manuscript) (verify.Report, error) {
	evidence := s.manuscriptVerificationEvidence(sessionID, ms)
	text := manuscriptText(ms)
	numbers := verify.VerifyNumbers(text, evidence)
	citations := make([]verify.Citation, 0, len(ms.Citations))
	for _, c := range ms.Citations {
		citations = append(citations, verify.Citation{Key: c.Key, Title: c.Title, DOI: c.DOI})
	}
	findings := verify.VerifyCitations(ctx, citations, bridgeCitationResolver{client: s.bridgeClient(), airGapped: isEnvAirGapped()})
	rep := verify.BuildReport(ms.ContentHash, numbers, findings, time.Now())

	// AUD-06: block signoff if unresolved lab_disputes exist in this session,
	// and run deterministic QEC report-lint over any explicit ler=/run_id= lines.
	var openDisputes []verify.DisputeFinding
	if disputes, derr := s.ledger.ListLabDisputes(ledger.LabDisputeFilter{
		SessionID: sessionID, Status: "open", Limit: 50,
	}); derr == nil {
		for _, d := range disputes {
			if strings.EqualFold(strings.TrimSpace(d.Status), "open") {
				openDisputes = append(openDisputes, verify.DisputeFinding{
					DisputeID: d.DisputeID,
					Subject:   d.Subject,
					Predicate: d.Predicate,
					Reason:    d.Reason,
				})
			}
		}
	}
	qecViolations := s.lintManuscriptQecClaims(sessionID, text)
	if bioViolations := s.lintManuscriptBioOverclaims(sessionID, text); len(bioViolations) > 0 {
		qecViolations = append(qecViolations, bioViolations...)
	}

	// F-05: attach atomic claim decomposition telemetry grounded against ledger facts.
	var facts []string
	for _, doc := range evidence.Documents {
		facts = append(facts, doc.ID+" "+doc.JSON)
	}
	atomicRep := verify.DecomposeAtomicClaims(text, facts)
	rep.ApplyLabChecks(openDisputes, qecViolations, &atomicRep)
	return rep, nil
}

// lintManuscriptQecClaims runs the deterministic M1 QEC report-lint check over
// manuscript prose lines carrying explicit `ler=` / `logical_error_rate=` assertions.
func (s *Server) lintManuscriptQecClaims(sessionID, text string) []verify.QecLintFinding {
	var out []verify.QecLintFinding
	for idx, line := range strings.Split(text, "\n") {
		numMatch := reportNumericClaimRE.FindStringSubmatch(line)
		if len(numMatch) < 2 {
			continue
		}
		reportedVal, err := strconv.ParseFloat(numMatch[1], 64)
		if err != nil {
			out = append(out, verify.QecLintFinding{
				Line: idx + 1, Reason: "unparseable_numeric_claim", Text: strings.TrimSpace(line),
			})
			continue
		}
		refMatch := reportRunRefRE.FindStringSubmatch(line)
		if len(refMatch) < 2 {
			out = append(out, verify.QecLintFinding{
				Line: idx + 1, Reason: "missing_run_id_citation", Text: strings.TrimSpace(line),
			})
			continue
		}
		runRec, err := s.ledger.GetQecRun(refMatch[1])
		if err != nil || (sessionID != "" && runRec.SessionID != sessionID) {
			out = append(out, verify.QecLintFinding{
				Line: idx + 1, Reason: "unknown_run_id:" + refMatch[1], Text: strings.TrimSpace(line),
			})
			continue
		}
		relTol := math.Max(1e-6, math.Abs(runRec.LogicalErrorRate)*0.02)
		if math.Abs(reportedVal-runRec.LogicalErrorRate) > relTol {
			out = append(out, verify.QecLintFinding{
				Line:   idx + 1,
				Reason: fmt.Sprintf("value_mismatch (reported=%g, recorded=%g, run_id=%s)", reportedVal, runRec.LogicalErrorRate, runRec.RunID),
				Text:   strings.TrimSpace(line),
			})
		}
	}
	return out
}

var bioOverclaimRE = regexp.MustCompile(`(?i)\b(confirmed\s+(?:evolutionary\s+)?homology|experimentally\s+validated\s+(?:binding|function|homology)|wet[\s-]+lab\s+confirmed|proves?\s+biological\s+function)\b`)

// lintManuscriptBioOverclaims refuses unsupported biological-discovery or
// wet-lab-confirmation prose in sessions whose BioAlign jobs have no
// confirmed_in_vivo / supported_in_vitro conjecture attestation.
func (s *Server) lintManuscriptBioOverclaims(sessionID, text string) []verify.QecLintFinding {
	if s.jobRunner == nil {
		return nil
	}
	jobsList, err := s.jobRunner.ListAllSessionJobs(sessionID)
	if err != nil {
		return nil
	}
	hasBio := false
	for _, j := range jobsList {
		if j.JobType == "bio_align" {
			hasBio = true
			break
		}
	}
	if !hasBio {
		return nil
	}
	tenantID := "default"
	if sess, serr := s.sessionMgr.GetSession(sessionID); serr == nil && sess != nil && sess.TenantID != "" {
		tenantID = sess.TenantID
	}
	for _, c := range s.listBioConjectures(tenantID, sessionID) {
		if c.Status == "supported_in_vitro" || c.Status == "confirmed_in_vivo" {
			return nil
		}
	}
	var out []verify.QecLintFinding
	for idx, line := range strings.Split(text, "\n") {
		if m := bioOverclaimRE.FindString(line); m != "" {
			out = append(out, verify.QecLintFinding{
				Line:   idx + 1,
				Reason: fmt.Sprintf("bio_overclaim_without_wetlab_confirmation (%s)", m),
				Text:   strings.TrimSpace(line),
			})
		}
	}
	return out
}

// manuscriptVerificationEvidence collects the recorded numbers a manuscript is
// checked against. The manuscript's own prose and review scores are excluded:
// a document cannot verify itself.
func (s *Server) manuscriptVerificationEvidence(sessionID string, ms *ledger.Manuscript) verify.Evidence {
	docs := []verify.Document{}
	seen := map[string]bool{}
	add := func(id, raw string) {
		if strings.TrimSpace(raw) == "" || seen[id] {
			return
		}
		seen[id] = true
		docs = append(docs, verify.Document{ID: id, JSON: raw})
	}
	add("manuscript.evidence", ms.EvidenceJSON)
	add("manuscript.campaign", ms.CampaignJSON)
	if raw, err := s.ledger.GetCampaignState(sessionID); err == nil {
		add("campaign.live", string(raw))
	}
	if jobsList, err := s.jobRunner.ListAllSessionJobs(sessionID); err == nil {
		var totalHWShots int64
		var totalAllShots int64
		for _, j := range jobsList {
			add("job:"+j.ID, string(j.ResultJSON))
			if len(j.ResultJSON) > 0 {
				var m map[string]any
				if json.Unmarshal(j.ResultJSON, &m) == nil {
					if sh, ok := m["shots"].(float64); ok && sh > 0 {
						totalAllShots += int64(sh)
						if hw, _ := m["hardware"].(bool); hw {
							totalHWShots += int64(sh)
						}
					}
				}
			}
		}
		if totalAllShots > 0 {
			if agg, merr := json.Marshal(map[string]any{
				"total_hardware_shots": totalHWShots,
				"total_campaign_shots": totalAllShots,
			}); merr == nil {
				add("campaign.aggregates", string(agg))
			}
		}
	}
	if claims, err := s.ledger.ListClaimRecords(sessionID, 200); err == nil {
		for _, c := range claims {
			add("claim:"+c.ID, c.Evidence)
		}
	}
	if plans, err := s.ledger.ListPlans(sessionID, 200); err == nil {
		for _, p := range plans {
			add("plan:"+p.ID, p.ResultJSON)
		}
	}
	// P-15: include M1 authoritative qec_runs, M3 structured lab_claims, and
	// hypotheses (with Elo ratings) so verification-v1 validates QEC LERs,
	// Wilson CIs, and hypothesis tournament numbers directly from the ledger.
	if qecRuns, err := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sessionID, Limit: 200}); err == nil {
		for _, qr := range qecRuns {
			if raw, merr := json.Marshal(qr); merr == nil {
				add("qec_run:"+qr.RunID, string(raw))
			}
			// Rule-of-Three 95% CL upper bound (3/N) for zero-error Stim runs (BRW-01).
			if qr.Shots > 0 && qr.Errors == 0 {
				if raw, merr := json.Marshal(map[string]any{
					"ler_upper_bound_95": 3.0 / float64(qr.Shots),
					"shots":              qr.Shots,
					"errors":             0,
				}); merr == nil {
					add("qec_run_ub:"+qr.RunID, string(raw))
				}
			}
		}
	}
	if labClaims, err := s.ledger.ListActiveClaims(ledger.LabClaimFilter{
		SessionID: sessionID, IncludeProposed: true, Limit: 200,
	}); err == nil {
		for _, lc := range labClaims {
			if raw, merr := json.Marshal(lc); merr == nil {
				add("lab_claim:"+lc.ClaimID, string(raw))
			}
		}
	}
	if hyps, err := s.ledger.ListHypotheses(sessionID, 200); err == nil {
		for _, h := range hyps {
			if raw, merr := json.Marshal(h); merr == nil {
				add("hypothesis:"+h.ID, string(raw))
			}
		}
	}
	return verify.Evidence{Documents: docs}
}

func manuscriptText(ms *ledger.Manuscript) string {
	parts := []string{ms.Title, ms.Abstract}
	for _, sec := range ms.Sections {
		parts = append(parts, sec.Title, sec.LaTeX)
	}
	return strings.Join(parts, "\n")
}

type bridgeCitationResolver struct {
	client    pb.QuantumBridgeServiceClient
	airGapped bool
}

func (r bridgeCitationResolver) Resolve(ctx context.Context, query string) ([]verify.ResolvedWork, error) {
	if r.airGapped {
		return nil, fmt.Errorf("literature resolution blocked by sovereign air-gap")
	}
	if r.client == nil {
		return nil, fmt.Errorf("literature bridge is not configured")
	}
	cleanQuery, _ := secret.RedactOutboundQuery(query)
	if cleanQuery == "" {
		return nil, fmt.Errorf("citation query is empty after redaction")
	}
	lookup, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := r.client.GroundLiterature(lookup, &pb.LiteratureGroundingRequest{
		Query: cleanQuery, Limit: 5,
	})
	if err != nil {
		return nil, err
	}
	works := make([]verify.ResolvedWork, 0, len(resp.Records))
	for _, rec := range resp.Records {
		if rec.Id == "" {
			continue
		}
		works = append(works, verify.ResolvedWork{ID: rec.Id, Title: rec.Title})
	}
	if len(resp.Outages) > 0 {
		// A source outage must surface as resolver-unavailable (verification
		// "unverified", explicitly acknowledged), never as a dead citation /
		// doi_mismatch just because a rate-limited source returned no record.
		if len(works) == 0 {
			return nil, fmt.Errorf("literature resolver outage: %v", resp.Outages)
		}
		normalizedQuery := verify.NormalizeDOI(query)
		if strings.HasPrefix(normalizedQuery, "10.") {
			exact := false
			for _, w := range works {
				if verify.NormalizeDOI(w.ID) == normalizedQuery {
					exact = true
					break
				}
			}
			if !exact {
				return nil, fmt.Errorf("literature resolver outage while resolving DOI: %v", resp.Outages)
			}
		}
	}
	return works, nil
}
