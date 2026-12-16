package ledger

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"math"
	"sort"
	"strings"
	"time"
)

// Schema 21 (M3): bitemporal structured scientific claims (lab_claims) and
// explicit scientific disputes (lab_disputes) with deterministic write-time
// relation classification (duplicate | supports | condition-dependent |
// contradicts | supersedes) and status-filtered default retrieval (0 leakage
// of superseded/retracted claims).
//
// Strict standard SQL behind LabClaimStore so a PostgreSQL/pgx backend can
// replace SQLite without rewriting any classification or query logic.
const labClaimsSchema = `
	CREATE TABLE IF NOT EXISTS lab_claims (
		claim_id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL DEFAULT '',
		campaign_id TEXT NOT NULL DEFAULT '',
		subject TEXT NOT NULL,
		predicate TEXT NOT NULL,
		conditions_json TEXT NOT NULL DEFAULT '{}',
		value REAL NOT NULL DEFAULT 0,
		has_value INTEGER NOT NULL DEFAULT 0,
		ci_low REAL NOT NULL DEFAULT 0,
		ci_high REAL NOT NULL DEFAULT 0,
		has_ci INTEGER NOT NULL DEFAULT 0,
		shots INTEGER NOT NULL DEFAULT 0,
		polarity TEXT NOT NULL DEFAULT 'positive',
		evidence_run_ids_json TEXT NOT NULL DEFAULT '[]',
		lineage_hash TEXT NOT NULL DEFAULT '',
		corroboration_count INTEGER NOT NULL DEFAULT 1,
		author TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'proposed',
		valid_from TEXT NOT NULL,
		valid_to TEXT NOT NULL DEFAULT '',
		recorded_at TEXT NOT NULL,
		superseded_by TEXT NOT NULL DEFAULT '',
		retract_reason TEXT NOT NULL DEFAULT '',
		provenance_tier TEXT NOT NULL DEFAULT 'server_measured',
		verified_run_ids_json TEXT NOT NULL DEFAULT '[]',
		version INTEGER NOT NULL DEFAULT 1
	);
	CREATE INDEX IF NOT EXISTS idx_lab_claims_subj_pred ON lab_claims(subject, predicate, status);
	CREATE INDEX IF NOT EXISTS idx_lab_claims_campaign ON lab_claims(campaign_id, status);
	CREATE INDEX IF NOT EXISTS idx_lab_claims_session ON lab_claims(session_id, status);

	CREATE TABLE IF NOT EXISTS lab_disputes (
		dispute_id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL DEFAULT '',
		campaign_id TEXT NOT NULL DEFAULT '',
		claim_a_id TEXT NOT NULL,
		claim_b_id TEXT NOT NULL,
		subject TEXT NOT NULL,
		predicate TEXT NOT NULL,
		reason TEXT NOT NULL,
		discriminating_spec_json TEXT NOT NULL DEFAULT '{}',
		status TEXT NOT NULL DEFAULT 'open',
		resolution TEXT NOT NULL DEFAULT '',
		winning_claim_id TEXT NOT NULL DEFAULT '',
		resolved_by TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		resolved_at TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS idx_lab_disputes_status ON lab_disputes(status, campaign_id);
`

// ErrClaimNotFound is returned when a lab_claim does not exist.
var ErrClaimNotFound = errors.New("lab claim not found")

// ErrDisputeNotFound is returned when a lab_dispute does not exist.
var ErrDisputeNotFound = errors.New("lab dispute not found")

// Claim relations produced by deterministic write-time classification.
const (
	ClaimRelNovel              = "novel"
	ClaimRelDuplicate          = "duplicate"
	ClaimRelSupports           = "supports"
	ClaimRelConditionDependent = "condition-dependent"
	ClaimRelContradicts        = "contradicts"
	ClaimRelSupersedes         = "supersedes"
)

var validLabClaimStatuses = map[string]bool{
	"proposed": true, "executed": true, "reproduced": true,
	"contested": true, "accepted": true, "superseded": true, "retracted": true,
}

// LabClaim is one bitemporal structured scientific claim (Layer 2).
type LabClaim struct {
	ClaimID            string         `json:"claim_id"`
	SessionID          string         `json:"session_id,omitempty"`
	CampaignID         string         `json:"campaign_id,omitempty"`
	Subject            string         `json:"subject"`
	Predicate          string         `json:"predicate"`
	Conditions         map[string]any `json:"conditions"`
	Value              float64        `json:"value,omitempty"`
	HasValue           bool           `json:"has_value,omitempty"`
	CILow              float64        `json:"ci_low,omitempty"`
	CIHigh             float64        `json:"ci_high,omitempty"`
	HasCI              bool           `json:"has_ci,omitempty"`
	Shots              int64          `json:"shots,omitempty"`
	Polarity           string         `json:"polarity"` // "positive" | "negative"
	EvidenceRunIDs     []string       `json:"evidence_run_ids"`
	LineageHash        string         `json:"lineage_hash"`
	CorroborationCount int            `json:"corroboration_count"`
	Author             string         `json:"author,omitempty"`
	Status             string         `json:"status"`
	ValidFrom          string         `json:"valid_from"`
	ValidTo            string         `json:"valid_to,omitempty"`
	RecordedAt         string         `json:"recorded_at"`
	SupersededBy       string         `json:"superseded_by,omitempty"`
	RetractReason      string         `json:"retract_reason,omitempty"`
	ProvenanceTier     string         `json:"provenance_tier,omitempty"`
	VerifiedRunIDs     []string       `json:"verified_run_ids,omitempty"`
	Version            int            `json:"version"`
}

// LabDispute tracks an open or resolved contradiction between two claims.
type LabDispute struct {
	DisputeID          string         `json:"dispute_id"`
	SessionID          string         `json:"session_id,omitempty"`
	CampaignID         string         `json:"campaign_id,omitempty"`
	ClaimAID           string         `json:"claim_a_id"`
	ClaimBID           string         `json:"claim_b_id"`
	Subject            string         `json:"subject"`
	Predicate          string         `json:"predicate"`
	Reason             string         `json:"reason"`
	DiscriminatingSpec map[string]any `json:"discriminating_spec"`
	Status             string         `json:"status"` // "open" | "resolved"
	Resolution         string         `json:"resolution,omitempty"`
	WinningClaimID     string         `json:"winning_claim_id,omitempty"`
	ResolvedBy         string         `json:"resolved_by,omitempty"`
	CreatedAt          string         `json:"created_at"`
	ResolvedAt         string         `json:"resolved_at,omitempty"`
}

// ClaimIngestionResult reports the classified relation and any opened dispute.
type ClaimIngestionResult struct {
	Claim          LabClaim    `json:"claim"`
	Relation       string      `json:"relation"`
	RelatedClaimID string      `json:"related_claim_id,omitempty"`
	Dispute        *LabDispute `json:"dispute,omitempty"`
	SupersededIDs  []string    `json:"superseded_ids,omitempty"`
	CorroboratedID string      `json:"corroborated_id,omitempty"`
}

// LabClaimFilter bounds claim retrieval. By default IncludeHistorical is false,
// returning ONLY active verified/reproduced/accepted/contested claims (0 leakage
// of superseded or retracted rows).
type LabClaimFilter struct {
	SessionID         string `json:"session_id,omitempty"`
	CampaignID        string `json:"campaign_id,omitempty"`
	Subject           string `json:"subject,omitempty"`
	Predicate         string `json:"predicate,omitempty"`
	IncludeProposed   bool   `json:"include_proposed,omitempty"`
	IncludeHistorical bool   `json:"include_historical,omitempty"`
	Limit             int    `json:"limit,omitempty"`
}

// LabDisputeFilter bounds dispute queries.
type LabDisputeFilter struct {
	SessionID  string `json:"session_id,omitempty"`
	CampaignID string `json:"campaign_id,omitempty"`
	Status     string `json:"status,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}

// LabClaimStore is the portable repository interface for Layer-2 structured claims.
type LabClaimStore interface {
	ClassifyAndRecordClaim(claim LabClaim) (*ClaimIngestionResult, error)
	GetLabClaim(claimID string) (*LabClaim, error)
	ListActiveClaims(filter LabClaimFilter) ([]LabClaim, error)
	ListLabDisputes(filter LabDisputeFilter) ([]LabDispute, error)
	ResolveLabDispute(disputeID, resolution, winningClaimID, resolvedBy string) error
	RetractLabClaim(claimID, reason string) error
}

const sortableTimeLayout = "2006-01-02T15:04:05.000000000Z"

func formatSortableUTC(t time.Time) string {
	return t.UTC().Format(sortableTimeLayout)
}

func computeLineageHash(evidenceRunIDs []string, fallbackAuthor string) string {
	ids := make([]string, 0, len(evidenceRunIDs))
	for _, id := range evidenceRunIDs {
		if t := strings.TrimSpace(id); t != "" {
			ids = append(ids, t)
		}
	}
	sort.Strings(ids)
	basis := strings.Join(ids, "|")
	if basis == "" {
		basis = "author:" + strings.TrimSpace(fallbackAuthor)
	}
	sum := kcrypto.HashSHA256([]byte(basis))
	return hex.EncodeToString(sum[:])[:16]
}

// conditionsOverlap reports whether two condition maps govern the same
// experimental regime. If any shared key disagrees (beyond numeric tolerance
// 1e-9), or if one specifies a regime key the other specifies differently,
// the two claims are condition-dependent (disjoint regimes).
func conditionsOverlap(a, b map[string]any) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	keys := map[string]struct{}{}
	for k := range a {
		keys[k] = struct{}{}
	}
	for k := range b {
		keys[k] = struct{}{}
	}
	for k := range keys {
		va, oka := a[k]
		vb, okb := b[k]
		if oka != okb {
			// One specifies a regime discriminator (e.g. decoder or p_physical) that the other lacks.
			return false
		}
		if !conditionValuesEqual(va, vb) {
			return false
		}
	}
	return true
}

func conditionValuesEqual(a, b any) bool {
	fa, oka := toFloat(a)
	fb, okb := toFloat(b)
	if oka && okb {
		diff := math.Abs(fa - fb)
		scale := math.Max(1.0, math.Max(math.Abs(fa), math.Abs(fb)))
		return diff <= 1e-9*scale
	}
	return strings.EqualFold(strings.TrimSpace(fmt.Sprintf("%v", a)), strings.TrimSpace(fmt.Sprintf("%v", b)))
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func normalizePolarity(p string) string {
	p = strings.ToLower(strings.TrimSpace(p))
	if p == "negative" || p == "false" || p == "refuted" {
		return "negative"
	}
	return "positive"
}

// ClassifyClaimRelation deterministically classifies the scientific relation
// between an existing active claim and an incoming claim on the same
// (subject, predicate).
func ClassifyClaimRelation(existing, incoming LabClaim) (relation string, reason string) {
	if !conditionsOverlap(existing.Conditions, incoming.Conditions) {
		return ClaimRelConditionDependent, "disjoint experimental conditions"
	}

	// Evaluate epistemic contradictions BEFORE lineage deduplication so a
	// contradictory measurement (opposite polarity, disjoint CI, or >25% scalar
	// divergence) is NEVER silently collapsed as a duplicate even when authored
	// by the same researcher or without distinct evidence_run_ids.
	polA := normalizePolarity(existing.Polarity)
	polB := normalizePolarity(incoming.Polarity)
	if polA != polB {
		return ClaimRelContradicts, fmt.Sprintf("opposite polarity (%s vs %s) under matching conditions", polA, polB)
	}

	// If both carry confidence intervals, disjoint CIs under identical conditions
	// constitute a statistical contradiction regardless of shot count or lineage.
	if existing.HasCI && incoming.HasCI {
		disjoint := incoming.CIHigh < existing.CILow || existing.CIHigh < incoming.CILow
		if disjoint {
			return ClaimRelContradicts, fmt.Sprintf("disjoint confidence intervals [%.4e, %.4e] vs [%.4e, %.4e]",
				existing.CILow, existing.CIHigh, incoming.CILow, incoming.CIHigh)
		}
	} else if existing.HasValue && incoming.HasValue {
		// Without CIs, a >25% relative value divergence under matching conditions
		// without an explicit newer regime validity window is a contradiction.
		denom := math.Max(1e-12, math.Max(math.Abs(existing.Value), math.Abs(incoming.Value)))
		newerRegime := incoming.ValidFrom != "" && existing.ValidFrom != "" && incoming.ValidFrom > existing.ValidFrom
		if math.Abs(existing.Value-incoming.Value)/denom > 0.25 && !newerRegime {
			return ClaimRelContradicts, fmt.Sprintf("incompatible scalar measurements (%.4e vs %.4e) under matching conditions", existing.Value, incoming.Value)
		}
	}

	// Same lineage hash with compatible measurements -> duplicate (never count as independent corroboration).
	if existing.LineageHash != "" && incoming.LineageHash != "" && existing.LineageHash == incoming.LineageHash {
		return ClaimRelDuplicate, fmt.Sprintf("identical evidence lineage %s", existing.LineageHash)
	}

	// Higher-precision measurement (strictly more shots) or explicit newer valid_from
	// with compatible values supersedes the older claim.
	if incoming.Shots > existing.Shots && existing.Shots > 0 {
		return ClaimRelSupersedes, fmt.Sprintf("higher-precision measurement (%d shots > %d shots)", incoming.Shots, existing.Shots)
	}
	if incoming.ValidFrom != "" && existing.ValidFrom != "" && incoming.ValidFrom > existing.ValidFrom {
		return ClaimRelSupersedes, fmt.Sprintf("newer validity epoch (%s > %s)", incoming.ValidFrom, existing.ValidFrom)
	}

	return ClaimRelSupports, fmt.Sprintf("independent lineage %s corroborates existing claim %s", incoming.LineageHash, existing.ClaimID)
}

func (l *Ledger) ClassifyAndRecordClaim(claim LabClaim) (*ClaimIngestionResult, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	claim.Subject = strings.TrimSpace(claim.Subject)
	claim.Predicate = strings.TrimSpace(claim.Predicate)
	if claim.Subject == "" || claim.Predicate == "" {
		return nil, fmt.Errorf("subject and predicate are required")
	}
	if claim.Conditions == nil {
		claim.Conditions = map[string]any{}
	}
	if claim.EvidenceRunIDs == nil {
		claim.EvidenceRunIDs = []string{}
	}
	if !claim.HasValue && claim.Value != 0 {
		claim.HasValue = true
	}
	if !claim.HasCI && (claim.CILow != 0 || claim.CIHigh != 0) {
		claim.HasCI = true
	}
	claim.Polarity = normalizePolarity(claim.Polarity)
	if claim.Status == "" {
		claim.Status = "accepted"
	}
	if !validLabClaimStatuses[claim.Status] {
		return nil, fmt.Errorf("invalid claim status %q", claim.Status)
	}
	now := formatSortableUTC(time.Now())
	if claim.RecordedAt == "" {
		claim.RecordedAt = now
	}
	// Keep ValidFrom strictly caller-supplied (explicit scientific regime epoch)
	// so wall-clock ingestion order (RecordedAt) never falsely triggers
	// supersession or masks non-CI contradictions (P0-06).
	claim.ValidFrom = strings.TrimSpace(claim.ValidFrom)
	if claim.LineageHash == "" {
		claim.LineageHash = computeLineageHash(claim.EvidenceRunIDs, claim.Author)
	}
	if claim.CorroborationCount <= 0 {
		claim.CorroborationCount = 1
	}
	if claim.Version <= 0 {
		claim.Version = 1
	}
	if claim.ClaimID == "" {
		h := kcrypto.HashSHA256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s", claim.SessionID, claim.Subject, claim.Predicate, claim.LineageHash, now)))
		claim.ClaimID = "claim_" + hex.EncodeToString(h[:])[:16]
	}

	type pendingEv struct {
		sessionID string
		eventType string
		payload   map[string]any
	}
	var events []pendingEv
	emit := func(sid, evType string, payload map[string]any) {
		events = append(events, pendingEv{sessionID: sid, eventType: evType, payload: payload})
	}
	flushEvents := func() {
		for _, ev := range events {
			_ = l.AppendEvent(ev.sessionID, ev.eventType, ev.payload)
		}
	}

	l.lock.Lock()
	existingList, err := l.queryActiveClaimsBySubjectPredicateLocked(claim.SessionID, claim.CampaignID, claim.Subject, claim.Predicate)
	if err != nil {
		l.lock.Unlock()
		return nil, err
	}

	result := &ClaimIngestionResult{
		Claim:    claim,
		Relation: ClaimRelNovel,
	}

	// Deterministic precedence when scanning active claims on the same (subject, predicate):
	// duplicate > contradicts > supersedes > supports > condition-dependent.
	var (
		dupTarget        *LabClaim
		contradictTarget *LabClaim
		contradictReason string
		supersedeTargets []LabClaim
		supportTarget    *LabClaim
		condTarget       *LabClaim
	)
	for i := range existingList {
		ex := existingList[i]
		rel, reason := ClassifyClaimRelation(ex, claim)
		switch rel {
		case ClaimRelDuplicate:
			if dupTarget == nil {
				c := ex
				dupTarget = &c
			}
		case ClaimRelContradicts:
			if contradictTarget == nil {
				c := ex
				contradictTarget = &c
				contradictReason = reason
			}
		case ClaimRelSupersedes:
			supersedeTargets = append(supersedeTargets, ex)
		case ClaimRelSupports:
			if supportTarget == nil {
				c := ex
				supportTarget = &c
			}
		case ClaimRelConditionDependent:
			if condTarget == nil {
				c := ex
				condTarget = &c
			}
		}
	}

	// 1. Duplicate -> return existing row without inflating corroboration.
	if dupTarget != nil {
		l.lock.Unlock()
		result.Claim = *dupTarget
		result.Relation = ClaimRelDuplicate
		result.RelatedClaimID = dupTarget.ClaimID
		return result, nil
	}

	// 2. Contradicts -> mark both contested, insert incoming, open dispute + discriminating spec atomically.
	if contradictTarget != nil {
		claim.Status = "contested"
		tx, err := l.db.Begin()
		if err != nil {
			l.lock.Unlock()
			return nil, err
		}
		if err := insertLabClaimExec(tx, claim); err != nil {
			_ = tx.Rollback()
			l.lock.Unlock()
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE lab_claims SET status = 'contested', version = version + 1 WHERE claim_id = ?`, contradictTarget.ClaimID); err != nil {
			_ = tx.Rollback()
			l.lock.Unlock()
			return nil, fmt.Errorf("mark existing claim contested: %w", err)
		}
		targetShots := claim.Shots
		if contradictTarget.Shots > targetShots {
			targetShots = contradictTarget.Shots
		}
		if targetShots < 10000 {
			targetShots = 10000
		} else {
			targetShots *= 4
		}
		sameLineage := contradictTarget.LineageHash != "" && contradictTarget.LineageHash == claim.LineageHash
		sameAuthor := strings.TrimSpace(contradictTarget.Author) != "" &&
			strings.EqualFold(strings.TrimSpace(contradictTarget.Author), strings.TrimSpace(claim.Author))
		disputedPairIndependent := !sameLineage && !sameAuthor && len(claim.EvidenceRunIDs) > 0 && len(contradictTarget.EvidenceRunIDs) > 0
		discSpec := map[string]any{
			"action":                       "discriminating_reproduction",
			"subject":                      claim.Subject,
			"predicate":                    claim.Predicate,
			"conditions":                   claim.Conditions,
			"shots":                        targetShots,
			"independent":                  disputedPairIndependent,
			"require_independent_run":      true,
			"disputed_lineage_independent": disputedPairIndependent,
			"disputed_pair":                []string{contradictTarget.ClaimID, claim.ClaimID},
		}
		dh := kcrypto.HashSHA256([]byte(fmt.Sprintf("%s|%s|%s", contradictTarget.ClaimID, claim.ClaimID, now)))
		disp := LabDispute{
			DisputeID:          "disp_" + hex.EncodeToString(dh[:])[:16],
			SessionID:          claim.SessionID,
			CampaignID:         claim.CampaignID,
			ClaimAID:           contradictTarget.ClaimID,
			ClaimBID:           claim.ClaimID,
			Subject:            claim.Subject,
			Predicate:          claim.Predicate,
			Reason:             contradictReason,
			DiscriminatingSpec: discSpec,
			Status:             "open",
			CreatedAt:          now,
		}
		specRaw, _ := json.Marshal(disp.DiscriminatingSpec)
		if _, err := tx.Exec(`INSERT INTO lab_disputes (
			dispute_id, session_id, campaign_id, claim_a_id, claim_b_id,
			subject, predicate, reason, discriminating_spec_json, status, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'open', ?)`,
			disp.DisputeID, disp.SessionID, disp.CampaignID, disp.ClaimAID, disp.ClaimBID,
			disp.Subject, disp.Predicate, disp.Reason, string(specRaw), disp.CreatedAt); err != nil {
			_ = tx.Rollback()
			l.lock.Unlock()
			return nil, fmt.Errorf("insert lab_dispute: %w", err)
		}
		if err := tx.Commit(); err != nil {
			l.lock.Unlock()
			return nil, fmt.Errorf("commit contradiction dispute: %w", err)
		}
		emit(claim.SessionID, "dispute_opened", map[string]any{
			"dispute_id": disp.DisputeID, "claim_a_id": disp.ClaimAID, "claim_b_id": disp.ClaimBID,
			"subject": disp.Subject, "predicate": disp.Predicate, "reason": disp.Reason,
		})
		l.lock.Unlock()
		flushEvents()
		result.Claim = claim
		result.Relation = ClaimRelContradicts
		result.RelatedClaimID = contradictTarget.ClaimID
		result.Dispute = &disp
		return result, nil
	}

	// 3. Supersedes -> insert incoming as active, close valid_to on old claim(s) atomically.
	if len(supersedeTargets) > 0 {
		tx, err := l.db.Begin()
		if err != nil {
			l.lock.Unlock()
			return nil, err
		}
		if err := insertLabClaimExec(tx, claim); err != nil {
			_ = tx.Rollback()
			l.lock.Unlock()
			return nil, err
		}
		supIDs := make([]string, 0, len(supersedeTargets))
		for _, old := range supersedeTargets {
			if _, err := tx.Exec(`UPDATE lab_claims SET status = 'superseded', valid_to = ?, superseded_by = ?, version = version + 1 WHERE claim_id = ?`,
				now, claim.ClaimID, old.ClaimID); err != nil {
				_ = tx.Rollback()
				l.lock.Unlock()
				return nil, fmt.Errorf("supersede claim %s: %w", old.ClaimID, err)
			}
			supIDs = append(supIDs, old.ClaimID)
			emit(claim.SessionID, "lab_claim_superseded", map[string]any{
				"old_claim_id": old.ClaimID, "new_claim_id": claim.ClaimID, "subject": claim.Subject,
			})
		}
		if err := tx.Commit(); err != nil {
			l.lock.Unlock()
			return nil, fmt.Errorf("commit claim supersession: %w", err)
		}
		l.lock.Unlock()
		flushEvents()
		result.Claim = claim
		result.Relation = ClaimRelSupersedes
		result.RelatedClaimID = supIDs[0]
		result.SupersededIDs = supIDs
		return result, nil
	}

	// 4. Supports -> independent lineage corroborates existing claim (+1 corroboration,
	// promote executed -> reproduced) atomically.
	if supportTarget != nil {
		newStatus := supportTarget.Status
		if newStatus == "executed" || newStatus == "proposed" {
			newStatus = "reproduced"
		}
		tx, err := l.db.Begin()
		if err != nil {
			l.lock.Unlock()
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE lab_claims SET corroboration_count = corroboration_count + 1, status = ?, version = version + 1 WHERE claim_id = ?`,
			newStatus, supportTarget.ClaimID); err != nil {
			_ = tx.Rollback()
			l.lock.Unlock()
			return nil, fmt.Errorf("corroborate claim %s: %w", supportTarget.ClaimID, err)
		}
		if err := insertLabClaimExec(tx, claim); err != nil {
			_ = tx.Rollback()
			l.lock.Unlock()
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			l.lock.Unlock()
			return nil, fmt.Errorf("commit claim corroboration: %w", err)
		}
		emit(claim.SessionID, "lab_claim_recorded", map[string]any{
			"claim_id": claim.ClaimID, "relation": ClaimRelSupports, "corroborated_id": supportTarget.ClaimID,
			"subject": claim.Subject, "predicate": claim.Predicate,
		})
		l.lock.Unlock()
		flushEvents()
		result.Claim = claim
		result.Relation = ClaimRelSupports
		result.RelatedClaimID = supportTarget.ClaimID
		result.CorroboratedID = supportTarget.ClaimID
		return result, nil
	}

	// 5. Condition-dependent or completely novel -> insert as independent active claim.
	if err := l.insertLabClaimLocked(claim); err != nil {
		l.lock.Unlock()
		return nil, err
	}
	if condTarget != nil {
		result.Relation = ClaimRelConditionDependent
		result.RelatedClaimID = condTarget.ClaimID
	}
	emit(claim.SessionID, "lab_claim_recorded", map[string]any{
		"claim_id": claim.ClaimID, "relation": result.Relation,
		"subject": claim.Subject, "predicate": claim.Predicate,
	})
	l.lock.Unlock()
	flushEvents()
	result.Claim = claim
	return result, nil
}

func (l *Ledger) insertLabClaimLocked(c LabClaim) error {
	return insertLabClaimExec(l.db, c)
}

func insertLabClaimExec(execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}, c LabClaim) error {
	condRaw, _ := json.Marshal(c.Conditions)
	evRaw, _ := json.Marshal(c.EvidenceRunIDs)
	verRunIDs := c.VerifiedRunIDs
	if verRunIDs == nil {
		verRunIDs = []string{}
	}
	verRaw, _ := json.Marshal(verRunIDs)
	tier := strings.TrimSpace(c.ProvenanceTier)
	if tier == "" {
		tier = "server_measured"
	}
	hasVal := 0
	if c.HasValue {
		hasVal = 1
	}
	hasCI := 0
	if c.HasCI {
		hasCI = 1
	}
	_, err := execer.Exec(`INSERT INTO lab_claims (
		claim_id, session_id, campaign_id, subject, predicate, conditions_json,
		value, has_value, ci_low, ci_high, has_ci, shots, polarity,
		evidence_run_ids_json, lineage_hash, corroboration_count, author,
		status, valid_from, valid_to, recorded_at, superseded_by, retract_reason,
		provenance_tier, verified_run_ids_json, version
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ClaimID, c.SessionID, c.CampaignID, c.Subject, c.Predicate, string(condRaw),
		c.Value, hasVal, c.CILow, c.CIHigh, hasCI, c.Shots, c.Polarity,
		string(evRaw), c.LineageHash, c.CorroborationCount, c.Author,
		c.Status, c.ValidFrom, c.ValidTo, c.RecordedAt, c.SupersededBy, c.RetractReason,
		tier, string(verRaw), c.Version,
	)
	if err != nil {
		return fmt.Errorf("insert lab_claim: %w", err)
	}
	return nil
}

func scanLabClaim(scanner interface{ Scan(dest ...any) error }) (LabClaim, error) {
	var c LabClaim
	var condRaw, evRaw, verRaw string
	var hasVal, hasCI int
	err := scanner.Scan(
		&c.ClaimID, &c.SessionID, &c.CampaignID, &c.Subject, &c.Predicate, &condRaw,
		&c.Value, &hasVal, &c.CILow, &c.CIHigh, &hasCI, &c.Shots, &c.Polarity,
		&evRaw, &c.LineageHash, &c.CorroborationCount, &c.Author,
		&c.Status, &c.ValidFrom, &c.ValidTo, &c.RecordedAt, &c.SupersededBy, &c.RetractReason,
		&c.ProvenanceTier, &verRaw, &c.Version,
	)
	if err != nil {
		return c, err
	}
	c.HasValue = hasVal != 0
	c.HasCI = hasCI != 0
	c.Conditions = map[string]any{}
	if condRaw != "" {
		dec := json.NewDecoder(strings.NewReader(condRaw))
		dec.UseNumber()
		_ = dec.Decode(&c.Conditions)
	}
	c.EvidenceRunIDs = []string{}
	if evRaw != "" {
		_ = json.Unmarshal([]byte(evRaw), &c.EvidenceRunIDs)
	}
	c.VerifiedRunIDs = []string{}
	if verRaw != "" {
		_ = json.Unmarshal([]byte(verRaw), &c.VerifiedRunIDs)
	}
	return c, nil
}

const labClaimSelectCols = `claim_id, session_id, campaign_id, subject, predicate, conditions_json,
	value, has_value, ci_low, ci_high, has_ci, shots, polarity,
	evidence_run_ids_json, lineage_hash, corroboration_count, author,
	status, valid_from, valid_to, recorded_at, superseded_by, retract_reason,
	provenance_tier, verified_run_ids_json, version`

func (l *Ledger) queryActiveClaimsBySubjectPredicateLocked(sessionID, campaignID, subject, predicate string) ([]LabClaim, error) {
	q := `SELECT ` + labClaimSelectCols + ` FROM lab_claims WHERE subject = ? AND predicate = ? AND status NOT IN ('superseded', 'retracted') AND valid_to = ''`
	args := []any{subject, predicate}
	if sid := strings.TrimSpace(sessionID); sid != "" {
		q += ` AND session_id = ?`
		args = append(args, sid)
	}
	if strings.TrimSpace(campaignID) != "" {
		q += ` AND (campaign_id = ? OR campaign_id = '')`
		args = append(args, campaignID)
	}
	q += ` ORDER BY recorded_at DESC`
	rows, err := l.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LabClaim{}
	for rows.Next() {
		c, err := scanLabClaim(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (l *Ledger) GetLabClaim(claimID string) (*LabClaim, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	l.lock.RLock()
	defer l.lock.RUnlock()
	row := l.db.QueryRow(`SELECT `+labClaimSelectCols+` FROM lab_claims WHERE claim_id = ?`, strings.TrimSpace(claimID))
	c, err := scanLabClaim(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrClaimNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ListActiveClaims returns status-filtered claims. By default it returns ONLY
// accepted, reproduced, executed, and contested rows with valid_to == ” —
// guaranteeing 0 leakage of superseded or retracted claims into agent context.
func (l *Ledger) ListActiveClaims(filter LabClaimFilter) ([]LabClaim, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	l.lock.RLock()
	defer l.lock.RUnlock()

	var conds []string
	var args []any
	if !filter.IncludeHistorical {
		if filter.IncludeProposed {
			conds = append(conds, `status NOT IN ('superseded', 'retracted') AND valid_to = ''`)
		} else {
			conds = append(conds, `status IN ('accepted', 'reproduced', 'executed', 'contested') AND valid_to = ''`)
		}
	}
	if s := strings.TrimSpace(filter.SessionID); s != "" {
		conds = append(conds, `session_id = ?`)
		args = append(args, s)
	}
	if s := strings.TrimSpace(filter.CampaignID); s != "" {
		conds = append(conds, `campaign_id = ?`)
		args = append(args, s)
	}
	if s := strings.TrimSpace(filter.Subject); s != "" {
		conds = append(conds, `subject = ?`)
		args = append(args, s)
	}
	if s := strings.TrimSpace(filter.Predicate); s != "" {
		conds = append(conds, `predicate = ?`)
		args = append(args, s)
	}
	q := `SELECT ` + labClaimSelectCols + ` FROM lab_claims`
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q += fmt.Sprintf(` ORDER BY recorded_at DESC LIMIT %d`, limit)

	rows, err := l.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LabClaim{}
	for rows.Next() {
		c, err := scanLabClaim(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (l *Ledger) ListLabDisputes(filter LabDisputeFilter) ([]LabDispute, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	l.lock.RLock()
	defer l.lock.RUnlock()

	var conds []string
	var args []any
	if s := strings.TrimSpace(filter.SessionID); s != "" {
		conds = append(conds, `session_id = ?`)
		args = append(args, s)
	}
	if s := strings.TrimSpace(filter.CampaignID); s != "" {
		conds = append(conds, `campaign_id = ?`)
		args = append(args, s)
	}
	if s := strings.TrimSpace(filter.Status); s != "" {
		conds = append(conds, `status = ?`)
		args = append(args, s)
	}
	q := `SELECT dispute_id, session_id, campaign_id, claim_a_id, claim_b_id, subject, predicate,
		reason, discriminating_spec_json, status, resolution, winning_claim_id, resolved_by, created_at, resolved_at
		FROM lab_disputes`
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC LIMIT %d`, limit)

	rows, err := l.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LabDispute{}
	for rows.Next() {
		var d LabDispute
		var specRaw string
		if err := rows.Scan(&d.DisputeID, &d.SessionID, &d.CampaignID, &d.ClaimAID, &d.ClaimBID,
			&d.Subject, &d.Predicate, &d.Reason, &specRaw, &d.Status, &d.Resolution,
			&d.WinningClaimID, &d.ResolvedBy, &d.CreatedAt, &d.ResolvedAt); err != nil {
			return nil, err
		}
		d.DiscriminatingSpec = map[string]any{}
		if specRaw != "" {
			_ = json.Unmarshal([]byte(specRaw), &d.DiscriminatingSpec)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (l *Ledger) GetLabDispute(disputeID string) (*LabDispute, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	l.lock.RLock()
	defer l.lock.RUnlock()
	var d LabDispute
	var specRaw string
	err := l.db.QueryRow(`SELECT dispute_id, session_id, campaign_id, claim_a_id, claim_b_id, subject, predicate,
		reason, discriminating_spec_json, status, resolution, winning_claim_id, resolved_by, created_at, resolved_at
		FROM lab_disputes WHERE dispute_id = ?`, strings.TrimSpace(disputeID)).Scan(
		&d.DisputeID, &d.SessionID, &d.CampaignID, &d.ClaimAID, &d.ClaimBID,
		&d.Subject, &d.Predicate, &d.Reason, &specRaw, &d.Status, &d.Resolution,
		&d.WinningClaimID, &d.ResolvedBy, &d.CreatedAt, &d.ResolvedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrDisputeNotFound
	}
	if err != nil {
		return nil, err
	}
	d.DiscriminatingSpec = map[string]any{}
	if specRaw != "" {
		_ = json.Unmarshal([]byte(specRaw), &d.DiscriminatingSpec)
	}
	return &d, nil
}

func (l *Ledger) ResolveLabDispute(disputeID, resolution, winningClaimID, resolvedBy string) error {
	if l == nil || l.db == nil {
		return fmt.Errorf("ledger not initialized")
	}
	l.lock.Lock()
	var sessionID, claimA, claimB string
	err := l.db.QueryRow(`SELECT session_id, claim_a_id, claim_b_id FROM lab_disputes WHERE dispute_id = ?`, strings.TrimSpace(disputeID)).
		Scan(&sessionID, &claimA, &claimB)
	if errors.Is(err, sql.ErrNoRows) {
		l.lock.Unlock()
		return ErrDisputeNotFound
	}
	if err != nil {
		l.lock.Unlock()
		return err
	}
	now := formatSortableUTC(time.Now())
	tx, err := l.db.Begin()
	if err != nil {
		l.lock.Unlock()
		return err
	}
	if _, err := tx.Exec(`UPDATE lab_disputes SET status = 'resolved', resolution = ?, winning_claim_id = ?, resolved_by = ?, resolved_at = ? WHERE dispute_id = ?`,
		strings.TrimSpace(resolution), strings.TrimSpace(winningClaimID), strings.TrimSpace(resolvedBy), now, strings.TrimSpace(disputeID)); err != nil {
		_ = tx.Rollback()
		l.lock.Unlock()
		return err
	}
	if winningClaimID == claimA || winningClaimID == claimB {
		loser := claimB
		if winningClaimID == claimB {
			loser = claimA
		}
		if _, err := tx.Exec(`UPDATE lab_claims SET status = 'accepted', version = version + 1 WHERE claim_id = ?`, winningClaimID); err != nil {
			_ = tx.Rollback()
			l.lock.Unlock()
			return err
		}
		if _, err := tx.Exec(`UPDATE lab_claims SET status = 'superseded', valid_to = ?, superseded_by = ?, version = version + 1 WHERE claim_id = ?`, now, winningClaimID, loser); err != nil {
			_ = tx.Rollback()
			l.lock.Unlock()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		l.lock.Unlock()
		return err
	}
	l.lock.Unlock()
	_ = l.AppendEvent(sessionID, "dispute_resolved", map[string]any{
		"dispute_id": disputeID, "winning_claim_id": winningClaimID, "resolved_by": resolvedBy, "resolution": resolution,
	})
	return nil
}

func (l *Ledger) RetractLabClaim(claimID, reason string) error {
	if l == nil || l.db == nil {
		return fmt.Errorf("ledger not initialized")
	}
	l.lock.Lock()
	var sessionID string
	err := l.db.QueryRow(`SELECT session_id FROM lab_claims WHERE claim_id = ?`, strings.TrimSpace(claimID)).Scan(&sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		l.lock.Unlock()
		return ErrClaimNotFound
	}
	if err != nil {
		l.lock.Unlock()
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := l.db.Exec(`UPDATE lab_claims SET status = 'retracted', valid_to = ?, retract_reason = ?, version = version + 1 WHERE claim_id = ?`,
		now, strings.TrimSpace(reason), strings.TrimSpace(claimID)); err != nil {
		l.lock.Unlock()
		return err
	}
	l.lock.Unlock()
	_ = l.AppendEvent(sessionID, "lab_claim_retracted", map[string]any{
		"claim_id": claimID, "reason": strings.TrimSpace(reason),
	})
	return nil
}

// SetLabClaimStatus applies an explicit bitemporal status transition to a
// structured claim (promote/retract/supersede). Unknown ids refuse; an
// invalid transition refuses; the event is appended after the row update.
func (l *Ledger) SetLabClaimStatus(claimID, status, reason, supersededBy, actor string) (*LabClaim, error) {
	if l == nil || l.db == nil {
		return nil, fmt.Errorf("ledger not initialized")
	}
	claimID = strings.TrimSpace(claimID)
	status = strings.ToLower(strings.TrimSpace(status))
	if !validLabClaimStatuses[status] || status == "proposed" {
		return nil, fmt.Errorf("invalid target status %q (use accepted|reproduced|contested|superseded|retracted)", status)
	}
	l.lock.Lock()
	var sessionID, current string
	err := l.db.QueryRow(`SELECT session_id, status FROM lab_claims WHERE claim_id = ?`, claimID).Scan(&sessionID, &current)
	if errors.Is(err, sql.ErrNoRows) {
		l.lock.Unlock()
		return nil, ErrClaimNotFound
	}
	if err != nil {
		l.lock.Unlock()
		return nil, err
	}
	allowed := map[string]map[string]bool{
		"proposed":   {"accepted": true, "retracted": true},
		"executed":   {"reproduced": true, "accepted": true, "contested": true, "retracted": true},
		"reproduced": {"accepted": true, "superseded": true, "retracted": true},
		"contested":  {"accepted": true, "retracted": true},
		"accepted":   {"superseded": true, "retracted": true},
	}
	if !allowed[current][status] {
		l.lock.Unlock()
		return nil, fmt.Errorf("cannot move claim from %q to %q", current, status)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	sets := []string{"status = ?", "version = version + 1"}
	args := []any{status}
	if status == "superseded" || status == "retracted" {
		sets = append(sets, "valid_to = ?")
		args = append(args, now)
	} else {
		sets = append(sets, "valid_from = COALESCE(NULLIF(valid_from, ''), ?)", "valid_to = ''")
		args = append(args, now)
	}
	if strings.TrimSpace(supersededBy) != "" {
		sets = append(sets, "superseded_by = ?")
		args = append(args, strings.TrimSpace(supersededBy))
	}
	if status == "retracted" {
		sets = append(sets, "retract_reason = ?")
		args = append(args, strings.TrimSpace(reason))
	}
	args = append(args, claimID)
	if _, err := l.db.Exec(`UPDATE lab_claims SET `+strings.Join(sets, ", ")+` WHERE claim_id = ?`, args...); err != nil {
		l.lock.Unlock()
		return nil, err
	}
	l.lock.Unlock()
	_ = l.AppendEvent(sessionID, "lab_claim_status_changed", map[string]any{
		"claim_id": claimID, "from": current, "to": status,
		"reason": strings.TrimSpace(reason), "superseded_by": strings.TrimSpace(supersededBy),
		"actor": strings.TrimSpace(actor),
	})
	return l.GetLabClaim(claimID)
}
