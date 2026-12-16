package api

// C-02: the 11-stage paper mission must execute each publication rail rather
// than pass an empty stage with `measured: true`. Every stage here either
// performs its rail (bibliography save, hypothesis/preregistration commit,
// experiment dispatch, manuscript verification, build, review) or refuses with
// an exact prerequisite, and every completed stage appends a
// `paper_stage_completed` ledger event carrying the artifact it produced.

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/literature"
)

type paperStageCounts struct {
	Hypotheses          int
	Plans               int
	Preregistrations    int
	CompletedJobs       int
	Manuscripts         int
	LatestMSID          string
	LatestReview        string
	LatestVerifyStatus  string
	HasSignoff          bool
	LatestMS            *ledger.Manuscript
	LatestJobID         string
	DepositStaged       bool
	LatestReviewHash    string
	LatestReviewCreated string
}

type paperStageOutcome struct {
	Artifact map[string]any
	Blocked  string
}

func (s *Server) loadPaperStageCounts(sessionID string) paperStageCounts {
	var c paperStageCounts
	if s.ledger == nil {
		return c
	}
	if hyps, err := s.ledger.ListHypotheses(sessionID, 50); err == nil {
		c.Hypotheses = len(hyps)
	}
	if plans, err := s.ledger.ListPlans(sessionID, 50); err == nil {
		c.Plans = len(plans)
	}
	if preregs, err := s.ledger.ListPreregistrations(sessionID, 50); err == nil {
		c.Preregistrations = len(preregs)
	}
	if jlist, err := s.ledger.ListJobRecords(sessionID, 50); err == nil {
		for _, j := range jlist {
			if j.Status == "completed" {
				c.CompletedJobs++
				if c.LatestJobID == "" {
					c.LatestJobID = j.ID
				}
			}
		}
	}
	if mlist, err := s.ledger.ListManuscripts(sessionID); err == nil {
		c.Manuscripts = len(mlist)
		if len(mlist) > 0 {
			if full, gerr := s.ledger.GetManuscript(sessionID, mlist[0].ID); gerr == nil && full != nil {
				c.LatestMS = full
				c.LatestMSID = full.ID
				c.LatestReview = reviewRecommendation(full.ReviewJSON)
				c.HasSignoff = full.Signoff != nil && full.Signoff.ContentHash == full.ContentHash
				if full.State == ledger.ManuscriptStateDepositReady {
					c.DepositStaged = true
				}
				var vr struct {
					Summary struct {
						Status   string `json:"status"`
						Blocking int    `json:"blocking"`
					} `json:"summary"`
				}
				if json.Unmarshal([]byte(full.VerificationJSON), &vr) == nil {
					if vr.Summary.Blocking == 0 {
						c.LatestVerifyStatus = vr.Summary.Status
					} else {
						c.LatestVerifyStatus = "blocked"
					}
				}
				if reviews, rerr := s.ledger.ListManuscriptReviews(full.ID); rerr == nil && len(reviews) > 0 {
					latest := reviews[0]
					c.LatestReviewHash = latest.ContentHash
					c.LatestReviewCreated = latest.CreatedAt
					if c.LatestReview == "" {
						c.LatestReview = strings.ToLower(strings.TrimSpace(latest.Recommendation))
					}
				}
			}
		}
	}
	if c.DepositStaged {
		return c
	}
	if events, err := s.ledger.GetEventsByTypes(sessionID, []string{"manuscript_deposit_staged"}, 1); err == nil && len(events) > 0 {
		c.DepositStaged = true
	}
	return c
}

// paperStageAction executes the real rail for one publication stage. A
// non-empty Blocked reason is a prerequisite refusal (the stage must not
// advance); a non-nil error is a rail failure.
func (s *Server) paperStageAction(
	ctx context.Context,
	sessionID string,
	missionID string,
	stepIndex int,
	stage string,
	doc map[string]any,
	payload map[string]any,
	c paperStageCounts,
) (paperStageOutcome, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	switch stage {
	case "triage":
		objective := strings.TrimSpace(asString(doc["objective"]))
		if objective == "" {
			objective = strings.TrimSpace(asString(payload["objective"]))
		}
		if objective == "" {
			return paperStageOutcome{Blocked: "paper stage 'triage' requires the mission objective before triage"}, nil
		}
		keywords := stringList(payload["keywords"])
		if len(keywords) == 0 {
			keywords = paperTopKeywords(objective, 8)
		}
		artifact := map[string]any{
			"objective_sha256": paperDigest(objective),
			"objective_chars":  len(objective),
			"keywords":         keywords,
		}
		return paperStageOutcome{Artifact: artifact}, nil

	case "literature":
		query := strings.TrimSpace(asString(payload["literature_query"]))
		entries := bibliographyEntriesFromPayload(payload["citations"])
		if len(entries) == 0 && query != "" {
			if s.isAirGapped() {
				return paperStageOutcome{Blocked: "paper stage 'literature' cannot search while the sovereign air-gap is on"}, nil
			}
			if !lacunaEnabledByEnv() {
				return paperStageOutcome{Blocked: "paper stage 'literature' search needs KUBONA_LACUNA_ENABLED=1 (sidecar default-off)"}, nil
			}
			limit := 5
			if n, ok := payload["literature_limit"].(float64); ok && n > 0 && n <= 20 {
				limit = int(n)
			}
			client := literature.NewClient(os.Getenv("KUBONA_LACUNA_ENDPOINT"))
			results, err := client.Search(ctx, query, "paper", limit)
			if err != nil {
				return paperStageOutcome{}, fmt.Errorf("literature search failed: %w", err)
			}
			entries = bibliographyEntriesFromSearch(results)
		}
		if len(entries) == 0 {
			return paperStageOutcome{Blocked: "paper stage 'literature' requires citations or a literature_query that returns results"}, nil
		}
		existing := map[string]bool{}
		if have, err := s.listSessionBibliography(sessionID); err == nil {
			for _, e := range have {
				existing[strings.TrimSpace(e.ID)] = true
			}
		}
		saved := make([]string, 0, len(entries))
		for _, e := range entries {
			if existing[e.ID] {
				continue
			}
			if err := s.ledger.AppendEvent(sessionID, "bibliography_saved", e); err != nil {
				return paperStageOutcome{}, fmt.Errorf("bibliography save failed: %w", err)
			}
			existing[e.ID] = true
			saved = append(saved, e.ID)
		}
		return paperStageOutcome{Artifact: map[string]any{
			"citations": len(entries), "saved": len(saved), "citation_ids": saved,
			"query": query,
		}}, nil

	case "hypothesize":
		if c.Hypotheses > 0 {
			return paperStageOutcome{Artifact: map[string]any{"hypotheses": c.Hypotheses, "reused": true}}, nil
		}
		raw, ok := payload["hypothesis"].(map[string]any)
		if !ok {
			return paperStageOutcome{Blocked: "paper stage 'hypothesize' requires a recorded hypothesis or a hypothesis payload"}, nil
		}
		statement := strings.TrimSpace(asString(raw["statement"]))
		falsifier := strings.TrimSpace(asString(raw["falsifier"]))
		if statement == "" || falsifier == "" {
			return paperStageOutcome{Blocked: "paper stage 'hypothesize' payload needs statement and falsifier"}, nil
		}
		h := &ledger.Hypothesis{
			ID:             fmt.Sprintf("hyp_%d", time.Now().UTC().UnixNano()),
			Statement:      statement,
			Rationale:      strings.TrimSpace(asString(raw["rationale"])),
			Falsifier:      falsifier,
			ExperimentKind: strings.TrimSpace(asString(raw["experiment_kind"])),
			ExperimentHint: strings.TrimSpace(asString(raw["experiment_hint"])),
			Source:         "paper-mission",
		}
		if err := s.ledger.CreateHypothesis(sessionID, s.sessionTenant(sessionID), h); err != nil {
			return paperStageOutcome{}, fmt.Errorf("hypothesis commit failed: %w", err)
		}
		return paperStageOutcome{Artifact: map[string]any{"hypothesis_id": h.ID, "statement": h.Statement}}, nil

	case "preregister":
		if c.Preregistrations > 0 {
			return paperStageOutcome{Artifact: map[string]any{"preregistrations": c.Preregistrations, "reused": true}}, nil
		}
		raw, ok := payload["preregistration"].(map[string]any)
		if !ok {
			return paperStageOutcome{Blocked: "paper stage 'preregister' requires a committed preregistration or a preregistration payload"}, nil
		}
		spec := raw["spec"]
		if spec == nil {
			spec = raw
		}
		specJSON, err := json.Marshal(spec)
		if err != nil {
			return paperStageOutcome{}, fmt.Errorf("preregistration spec is not encodable: %w", err)
		}
		rec := ledger.PreregRecord{
			ID:           fmt.Sprintf("prereg_%d", time.Now().UTC().UnixNano()),
			SessionID:    sessionID,
			PlanID:       strings.TrimSpace(asString(raw["plan_id"])),
			HypothesisID: strings.TrimSpace(asString(raw["hypothesis_id"])),
			SpecHash:     paperDigest(string(specJSON)),
			PreregJSON:   string(specJSON),
		}
		if err := s.ledger.SavePreregistration(rec); err != nil {
			return paperStageOutcome{}, fmt.Errorf("preregistration commit failed: %w", err)
		}
		return paperStageOutcome{Artifact: map[string]any{"preregistration_id": rec.ID, "spec_hash": rec.SpecHash}}, nil

	case "execute":
		if c.CompletedJobs > 0 {
			return paperStageOutcome{Artifact: map[string]any{"completed_jobs": c.CompletedJobs, "job_id": c.LatestJobID}}, nil
		}
		dispatch := map[string]any{}
		for k, v := range payload {
			dispatch[k] = v
		}
		if nested, ok := payload["experiment"].(map[string]any); ok {
			for k, v := range nested {
				dispatch[k] = v
			}
		}
		if _, ok := dispatch["kind"]; !ok {
			return paperStageOutcome{Blocked: "paper stage 'execute' requires a completed experiment job or an experiment payload"}, nil
		}
		dispatch["requested_backend"] = "local_simulator"
		out, handled := s.runMissionExperimentJob(ctx, sessionID, missionID, strings.TrimSpace(asString(doc["objective"])), s.sessionTenant(sessionID), "experiment", stepIndex, dispatch)
		if !handled {
			return paperStageOutcome{Blocked: "paper stage 'execute' has no experiment job adapter"}, nil
		}
		if out.Status != "completed" {
			return paperStageOutcome{Blocked: fmt.Sprintf("paper stage 'execute' job did not complete: %s", firstNonEmpty(out.Reason, out.Status))}, nil
		}
		return paperStageOutcome{Artifact: map[string]any{"job_id": out.JobID, "completed_jobs": c.CompletedJobs + 1}}, nil

	case "verify":
		if c.LatestMS == nil {
			return paperStageOutcome{Blocked: "paper stage 'verify' requires a drafted manuscript before verification"}, nil
		}
		report, err := s.verifyManuscript(ctx, sessionID, c.LatestMS)
		if err != nil {
			return paperStageOutcome{}, fmt.Errorf("manuscript verification failed: %w", err)
		}
		if err := s.ledger.SetManuscriptVerification(sessionID, c.LatestMS.ID, report.JSON()); err != nil {
			return paperStageOutcome{}, fmt.Errorf("verification persistence failed: %w", err)
		}
		artifact := map[string]any{
			"manuscript_id": c.LatestMS.ID,
			"content_hash":  c.LatestMS.ContentHash,
			"status":        report.Summary.Status,
			"blocking":      report.Summary.Blocking,
			"numbers":       report.Summary.NumbersChecked,
			"citations":     report.Summary.CitationsChecked,
		}
		if report.Summary.Blocking > 0 {
			return paperStageOutcome{Blocked: fmt.Sprintf("paper stage 'verify' found %d blocking evidence defect(s)", report.Summary.Blocking), Artifact: artifact}, nil
		}
		return paperStageOutcome{Artifact: artifact}, nil

	case "compose":
		if c.LatestMS == nil {
			return paperStageOutcome{Blocked: "paper stage 'compose' requires a drafted manuscript in this session"}, nil
		}
		// Compose builds the stored draft through the real bridge when no
		// artifact exists yet; a second pass reuses the stored build.
		if ms := c.LatestMS; ms.State == ledger.ManuscriptStateDraft && len(ms.Artifacts) == 0 {
			if err := s.buildStoredManuscript(ctx, ms, false); err != nil {
				return paperStageOutcome{}, fmt.Errorf("manuscript build failed: %w", err)
			}
			if fresh, err := s.ledger.GetManuscript(sessionID, ms.ID); err == nil && fresh != nil {
				c.LatestMS = fresh
			}
		}
		return paperStageOutcome{Artifact: map[string]any{
			"manuscript_id": c.LatestMS.ID, "content_hash": c.LatestMS.ContentHash,
			"build_hash": c.LatestMS.BuildHash, "review": reviewRecommendation(c.LatestMS.ReviewJSON),
			"sections": len(c.LatestMS.Sections),
		}}, nil

	case "review":
		if c.LatestMS == nil {
			return paperStageOutcome{Blocked: "paper stage 'review' requires an existing manuscript"}, nil
		}
		if raw, ok := payload["review"].(map[string]any); ok && c.LatestReview == "" {
			rec := ledger.ManuscriptReviewRecord{
				ID:             fmt.Sprintf("rev_%d", time.Now().UTC().UnixNano()),
				Reviewer:       firstNonEmpty(strings.TrimSpace(asString(raw["reviewer"])), "mission-reviewer"),
				Recommendation: strings.ToUpper(firstNonEmpty(strings.TrimSpace(asString(raw["recommendation"])), "MAJOR_REVISION")),
				Acceptable:     strings.EqualFold(asString(raw["recommendation"]), "ACCEPT"),
				ContentHash:    c.LatestMS.ContentHash,
				CreatedAt:      time.Now().UTC().Format(time.RFC3339),
			}
			if err := s.ledger.AddManuscriptReview(sessionID, c.LatestMS.ID, rec); err != nil {
				return paperStageOutcome{}, fmt.Errorf("review persistence failed: %w", err)
			}
			c.LatestReview = strings.ToLower(rec.Recommendation)
			c.LatestReviewHash = rec.ContentHash
		}
		if c.LatestReview == "" {
			return paperStageOutcome{Blocked: "paper stage 'review' requires a peer-review record on the manuscript"}, nil
		}
		return paperStageOutcome{Artifact: map[string]any{
			"manuscript_id": c.LatestMS.ID, "recommendation": c.LatestReview,
			"review_hash": c.LatestReviewHash,
		}}, nil

	case "revise":
		if c.LatestMS == nil {
			return paperStageOutcome{Blocked: "paper stage 'revise' requires an existing manuscript"}, nil
		}
		if c.LatestReviewHash == "" {
			return paperStageOutcome{Blocked: "paper stage 'revise' requires a review bound to a content hash"}, nil
		}
		if c.LatestMS.ContentHash == c.LatestReviewHash {
			return paperStageOutcome{Blocked: "paper stage 'revise' requires a revised draft whose content hash differs from the reviewed hash"}, nil
		}
		return paperStageOutcome{Artifact: map[string]any{
			"manuscript_id": c.LatestMS.ID, "reviewed_hash": c.LatestReviewHash,
			"revised_hash": c.LatestMS.ContentHash,
		}}, nil

	case "signoff":
		if c.LatestMS == nil || !c.HasSignoff || c.LatestVerifyStatus != "verified" {
			return paperStageOutcome{Blocked: "paper stage 'signoff' requires verified evidence (0 blockers) and a matching Ed25519 signoff"}, nil
		}
		return paperStageOutcome{Artifact: map[string]any{
			"manuscript_id": c.LatestMS.ID, "content_hash": c.LatestMS.ContentHash,
			"signer": c.LatestMS.Signoff.SignerPubKey,
		}}, nil

	case "deposit":
		if c.LatestMS == nil || !c.HasSignoff || c.LatestVerifyStatus != "verified" || c.LatestReview == "reject" {
			return paperStageOutcome{Blocked: "paper stage 'deposit' requires verified evidence, non-REJECT review, and valid Ed25519 signoff"}, nil
		}
		if !c.DepositStaged {
			return paperStageOutcome{Blocked: "paper stage 'deposit' requires a staged deposit (POST /manuscripts/{id}/deposit)"}, nil
		}
		return paperStageOutcome{Artifact: map[string]any{
			"manuscript_id": c.LatestMS.ID, "state": c.LatestMS.State,
			"content_hash": c.LatestMS.ContentHash,
		}}, nil
	}
	return paperStageOutcome{Blocked: fmt.Sprintf("unknown paper stage %q", stage)}, nil
}

// recordPaperStage appends the durable per-stage artifact event.
func (s *Server) recordPaperStage(sessionID, missionID, stage string, artifact map[string]any) error {
	if s.ledger == nil {
		return nil
	}
	return s.ledger.AppendEvent(sessionID, "paper_stage_completed", map[string]any{
		"mission_id": missionID, "stage": stage, "artifact": artifact,
	})
}

// sessionTenant resolves the owning tenant for mission-created ledger rows.
func (s *Server) sessionTenant(sessionID string) string {
	if s.sessionMgr != nil {
		if sess, err := s.sessionMgr.GetSession(sessionID); err == nil && sess != nil && strings.TrimSpace(sess.TenantID) != "" {
			return strings.TrimSpace(sess.TenantID)
		}
	}
	return "default"
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case nil:
		return ""
	default:
		return fmt.Sprint(t)
	}
}

func stringList(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			s := strings.TrimSpace(asString(item))
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		return []string{strings.TrimSpace(t)}
	}
	return nil
}

func paperDigest(s string) string {
	sum := kcrypto.HashSHA256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// paperTopKeywords extracts deterministically ordered content tokens.
func paperTopKeywords(objective string, limit int) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, field := range strings.FieldsFunc(strings.ToLower(objective), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	}) {
		if len(field) < 4 || seen[field] {
			continue
		}
		seen[field] = true
		out = append(out, field)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func bibliographyEntriesFromPayload(v any) []BibliographyEntry {
	items, ok := v.([]any)
	if !ok {
		if s, ok := v.([]BibliographyEntry); ok {
			return s
		}
		return nil
	}
	out := make([]BibliographyEntry, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		e := BibliographyEntry{
			ID:     strings.TrimSpace(asString(m["id"])),
			Title:  strings.TrimSpace(asString(m["title"])),
			DOI:    strings.TrimSpace(asString(m["doi"])),
			URL:    strings.TrimSpace(asString(m["url"])),
			Source: firstNonEmpty(strings.TrimSpace(asString(m["source"])), "paper-mission"),
			Notes:  strings.TrimSpace(asString(m["notes"])),
		}
		e.Authors = strings.TrimSpace(asString(m["authors"]))
		e.Year = strings.TrimSpace(asString(m["year"]))
		if e.ID == "" && e.DOI != "" {
			e.ID = "doi:" + e.DOI
		}
		if e.ID == "" && e.Title != "" {
			e.ID = "title:" + paperDigest(strings.ToLower(e.Title))[:16]
		}
		if e.ID == "" {
			continue
		}
		out = append(out, e)
	}
	return out
}

// bibliographyEntriesFromSearch folds Lacuna search output into saved
// bibliography rows without trusting a fixed result schema.
func bibliographyEntriesFromSearch(results any) []BibliographyEntry {
	var maps []map[string]any
	var collect func(v any)
	collect = func(v any) {
		switch t := v.(type) {
		case []any:
			for _, item := range t {
				if m, ok := item.(map[string]any); ok {
					maps = append(maps, m)
				}
			}
		case map[string]any:
			for _, key := range []string{"results", "items", "papers", "data"} {
				if inner, ok := t[key]; ok {
					collect(inner)
					return
				}
			}
			maps = append(maps, t)
		}
	}
	collect(results)
	out := make([]BibliographyEntry, 0, len(maps))
	for _, m := range maps {
		e := BibliographyEntry{
			ID:     firstNonEmpty(strings.TrimSpace(asString(m["id"])), strings.TrimSpace(asString(m["paper_id"])), strings.TrimSpace(asString(m["url"]))),
			Title:  firstNonEmpty(strings.TrimSpace(asString(m["title"])), strings.TrimSpace(asString(m["name"]))),
			DOI:    strings.TrimSpace(asString(m["doi"])),
			URL:    strings.TrimSpace(asString(m["url"])),
			Source: "lacuna",
		}
		e.Authors = strings.TrimSpace(asString(m["authors"]))
		e.Year = strings.TrimSpace(asString(m["year"]))
		if e.ID == "" && e.DOI != "" {
			e.ID = "doi:" + e.DOI
		}
		if e.ID == "" && e.Title != "" {
			e.ID = "title:" + paperDigest(strings.ToLower(e.Title))[:16]
		}
		if e.ID == "" || e.Title == "" {
			continue
		}
		out = append(out, e)
	}
	return out
}
