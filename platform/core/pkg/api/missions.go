package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/autonomy"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/safety"
	pb "github.com/mainza-ai/kubona/core/proto"
)

var (
	missionIDRe   = regexp.MustCompile(`^mis_[A-Za-z0-9_-]{1,64}$`)
	missionSessRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	validStatuses = map[string]bool{
		"draft": true, "running": true, "paused": true,
		"waiting_approval": true, "aborted": true,
		"completed": true, "failed": true, "blocked": true,
	}
	validNoveltyClasses = map[string]bool{
		"reproduction":             true,
		"incremental_optimization": true,
		"frontier_hypothesis":      true,
		"formal_proof":             true,
	}
)

// canonicalMissionDomain normalizes legacy aliases ("chemistry", "discovery",
// "research", "general") into Kubona's 5 canonical mission domains.
func canonicalMissionDomain(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "experiment", "chemistry", "discovery", "research", "general":
		return "experiment", true
	case "qec":
		return "qec", true
	case "math":
		return "math", true
	case "advantage":
		return "advantage", true
	case "ml":
		return "ml", true
	case "paper", "publication":
		return "paper", true
	default:
		return "", false
	}
}

// screenMissionDualUse returns ("prohibited" | "high" | "low", reason) using
// Kubona's normalized dual-use screener across ALL string fields in the mission
// document (RT-10, NEW-P1-7).
func screenMissionDualUse(objective string, doc map[string]any) (string, string) {
	parts := []string{objective}
	safety.CollectStrings(doc, &parts, 0)
	text := strings.Join(parts, " ")
	level, reason := safety.ScreenDualUse(text)
	// C-14: the decomposed DEHARM score catches combined executability +
	// net-new-uplift language that may not contain an explicit prohibited
	// keyword. Benign quantum/chemistry prose stays low.
	dec := safety.ScoreDualUseDecomposed(text)
	if dec.Level == "prohibited" && level != "prohibited" {
		return "prohibited", strings.Join(dec.Reasons, "; ")
	}
	if dec.Level == "high" && level == "low" {
		return "high", strings.Join(dec.Reasons, "; ")
	}
	// Domain-specific chemistry hazard/action/precursor gate (shared contract
	// with Python/MCP). Blocks operational/acquisition intent; escalates dual-use
	// hazard topics rather than silently treating them as benign.
	chem := safety.ScreenChemistryRequest(text, "")
	if chem.Decision == "block" {
		return "prohibited", chem.Rationale
	}
	if chem.Decision == "escalate" && level == "low" {
		return "high", chem.Rationale
	}
	return level, reason
}

// missionOversight applies the quiet-oversight guard to one step. A
// checkpoint action is acknowledged by advancing the recorded checkpoint turn
// so the resumed step can proceed; abort/ask_human stay blocking.
func (s *Server) missionOversight(sessionID string, row *ledger.MissionRow, doc map[string]any, policy autonomy.Policy) autonomy.OversightVerdict {
	last := 0
	if v, ok := doc["oversight_last_checkpoint"].(float64); ok && int(v) >= 0 {
		last = int(v)
	}
	spent := 0.0
	if row != nil {
		spent = float64(row.MeasuredSpendMicro) / 1e6
	}
	turn := 0
	objective := ""
	if row != nil {
		turn = row.Checkpoint
		objective = row.Objective
	}
	mode := policy.ModeFor(autonomy.StageExecute)
	if mode == autonomy.ModeApprove {
		if approvedCP, ok := doc["approved_checkpoint"].(float64); ok && int(approvedCP) == turn {
			mode = autonomy.ModeAct
		}
	}
	return autonomy.EvaluateQuietOversightGuard(autonomy.OversightCheckInput{
		Mode:               mode,
		TurnIndex:          turn,
		CheckpointInterval: 5,
		LastCheckpointTurn: last,
		SpentUSD:           spent,
		MaxActBudgetUSD:    policy.MaxActBudgetUSD,
		Objective:          objective,
	})
}

// newMissionLeaseOwner generates a unique per-attempt lease owner token so two
// concurrent handlers on the same kubonad PID cannot alias each other's lease (RT-07).
func newMissionLeaseOwner() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("kubonad-pid-%d-%s", os.Getpid(), hex.EncodeToString(b[:]))
}

// tryLockMission acquires a non-blocking per-mission execution mutex (RT-07).
// Returns (unlock, true) if acquired, or (nil, false) if another request is active.
func (s *Server) tryLockMission(missionID string) (func(), bool) {
	v, _ := s.missionLocks.LoadOrStore(missionID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	if !mu.TryLock() {
		return nil, false
	}
	return mu.Unlock, true
}

// missionAllowedTransitions defines the strict server-owned lifecycle state
// machine (RT-17). Terminal states (aborted, completed, failed) allow no
// mutating transitions; resume cannot bypass waiting_approval.
var missionAllowedTransitions = map[string][]string{
	"start":      {"draft"},
	"step":       {"running"},
	"run":        {"running"},
	"checkpoint": {"running", "paused", "blocked"},
	"pause":      {"running", "waiting_approval", "blocked"},
	"resume":     {"paused", "blocked"},
	"approve":    {"waiting_approval", "running"},
	"complete":   {"running", "paused", "blocked"},
	"stop":       {"draft", "running", "paused", "waiting_approval", "blocked"},
}

func validateMissionTransition(current, action string) ([]string, bool) {
	allowed, ok := missionAllowedTransitions[action]
	if !ok {
		return nil, false
	}
	cur := strings.ToLower(strings.TrimSpace(current))
	for _, a := range allowed {
		if cur == a {
			return allowed, true
		}
	}
	return allowed, false
}

// missionStepLedgerAnchored reports whether a step's evidence can be replayed
// from the job ledger. A concrete job_id is the strong form; evidence_mode
// "ledger_job" is the explicit form written by the anchored adapters.
func missionStepLedgerAnchored(st ledger.MissionStepRow) bool {
	if strings.TrimSpace(st.JobID) != "" {
		return true
	}
	if len(st.Evidence) == 0 {
		return false
	}
	var ev map[string]any
	if json.Unmarshal(st.Evidence, &ev) != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(fmt.Sprint(ev["evidence_mode"])), "ledger_job")
}

// missionEvidenceBasis names what backs a report's measured steps: replayable
// job rows, in-process adapters, both, or nothing. A signed report never
// pretends the last two are the first.
func missionEvidenceBasis(ledgerAnchored, inProcess int) string {
	switch {
	case ledgerAnchored > 0 && inProcess == 0:
		return "ledger_jobs"
	case ledgerAnchored > 0:
		return "mixed"
	case inProcess > 0:
		return "in_process"
	default:
		return "none"
	}
}

// newMissionID mints a server-owned id that satisfies missionIDRe.
func newMissionID() string {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("mis_%d", time.Now().UTC().UnixNano())
	}
	return "mis_" + hex.EncodeToString(buf)
}

// stepHasMeasuredEvidence checks whether a recorded step carries verifiable
// measured evidence (either a concrete job_id or evidence.measured == true).
func stepHasMeasuredEvidence(st ledger.MissionStepRow) bool {
	if strings.ToLower(strings.TrimSpace(st.Status)) != "completed" {
		return false
	}
	if strings.TrimSpace(st.JobID) != "" {
		return true
	}
	if len(st.Evidence) > 0 {
		var ev map[string]any
		if json.Unmarshal(st.Evidence, &ev) == nil {
			if m, _ := ev["measured"].(bool); m {
				return true
			}
		}
	}
	return false
}

func missionSubpath(id string) (sessionID, rest string, ok bool) {
	idx := strings.Index(id, "/missions")
	if idx <= 0 {
		return "", "", false
	}
	rest = strings.TrimPrefix(id[idx:], "/missions")
	if rest != "" && !strings.HasPrefix(rest, "/") {
		return "", "", false
	}
	return id[:idx], strings.TrimPrefix(rest, "/"), true
}

func missionStateDir() string {
	dir := strings.TrimSpace(os.Getenv("KUBONA_MISSION_DIR"))
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv("KUBONA_STATE_DIR"))
		if dir == "" {
			if home, err := os.UserHomeDir(); err == nil {
				dir = filepath.Join(home, ".kubona")
			}
		}
		if dir != "" {
			dir = filepath.Join(dir, "missions")
		}
	}
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "kubona-missions")
	}
	return dir
}

func missionSessionDir(sessionID string) (string, error) {
	sid := strings.TrimSpace(sessionID)
	if !missionSessRe.MatchString(sid) || strings.Contains(sid, "..") {
		return "", errors.New("invalid session id for mission storage")
	}
	return filepath.Join(missionStateDir(), sid), nil
}

func missionPath(sessionID, missionID string) (string, error) {
	if !missionIDRe.MatchString(missionID) {
		return "", errors.New("invalid mission id")
	}
	sdir, err := missionSessionDir(sessionID)
	if err != nil {
		return "", err
	}
	return filepath.Join(sdir, missionID+".json"), nil
}

// marshalCanonicalNoHTMLEscape encodes JSON identically to JS JSON.stringify
// (sorted map keys, no \u003c / \u003e / \u0026 HTML escaping) so server-signed
// Ed25519 mission reports verify identically in both Go and browser WebCrypto.
func marshalCanonicalNoHTMLEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// verifyMissionReportSignature checks that any mission report claiming
// signed=true carries a cryptographically valid Ed25519 signature over the
// canonical report body (and matches KUBONA_REVIEWER_PUBKEY_HEX when configured).
func verifyMissionReportSignature(m map[string]any) error {
	rawRep, exists := m["report"]
	if !exists || rawRep == nil {
		return nil
	}
	rep, ok := rawRep.(map[string]any)
	if !ok {
		return errors.New("mission report must be a JSON object")
	}
	signed, _ := rep["signed"].(bool)
	if !signed {
		return nil
	}
	sigHex, _ := rep["signature_hex"].(string)
	pubHex, _ := rep["signer_pubkey_hex"].(string)
	sigBytes, err := hex.DecodeString(strings.TrimSpace(sigHex))
	if err != nil || len(sigBytes) != kcrypto.Ed25519SignatureSize {
		return errors.New("forged or malformed mission report signature_hex")
	}
	pubBytes, err := hex.DecodeString(strings.TrimSpace(pubHex))
	if err != nil || len(pubBytes) != kcrypto.Ed25519PublicKeySize {
		return errors.New("forged or malformed mission report signer_pubkey_hex")
	}
	if configuredPub := strings.TrimSpace(os.Getenv("KUBONA_REVIEWER_PUBKEY_HEX")); configuredPub != "" {
		if !strings.EqualFold(strings.TrimSpace(pubHex), configuredPub) {
			return errors.New("mission report signer_pubkey_hex does not match configured reviewer key")
		}
	}
	stripped := make(map[string]any, len(rep))
	for k, v := range rep {
		switch k {
		case "signed", "signature_hex", "signer_pubkey_hex", "report_sha256", "signature_error", "signature_verified",
			"alg", "kid", "mldsa_pubkey_hex", "dual_signature":
			continue
		default:
			stripped[k] = v
		}
	}
	material, err := marshalCanonicalNoHTMLEscape(stripped)
	if err != nil {
		return errors.New("failed to canonicalize mission report")
	}
	verifyCandidate := func(candidate []byte) bool {
		if wantHash, _ := rep["report_sha256"].(string); strings.TrimSpace(wantHash) != "" {
			sum := kcrypto.HashSHA256(candidate)
			if !strings.EqualFold(hex.EncodeToString(sum[:]), strings.TrimSpace(wantHash)) {
				return false
			}
		}
		return kcrypto.Ed25519Verify(kcrypto.Ed25519PublicKey(pubBytes), candidate, sigBytes)
	}
	edOK := verifyCandidate(material)
	legacyOK := false
	if !edOK {
		// Legacy fallback for historical reports signed with Go's HTML-escaping json.Marshal.
		if legacy, lerr := json.Marshal(stripped); lerr == nil && verifyCandidate(legacy) {
			edOK, legacyOK = true, true
		}
	}
	if !edOK {
		if wantHash, _ := rep["report_sha256"].(string); strings.TrimSpace(wantHash) != "" {
			sum := kcrypto.HashSHA256(material)
			if !strings.EqualFold(hex.EncodeToString(sum[:]), strings.TrimSpace(wantHash)) {
				return errors.New("mission report report_sha256 mismatch")
			}
		}
		return errors.New("mission report Ed25519 signature verification failed")
	}
	// Optional dual Ed25519+ML-DSA-65 envelope when any dual field is present.
	_, hasAlg := rep["alg"]
	_, hasKid := rep["kid"]
	_, hasML := rep["mldsa_pubkey_hex"]
	_, hasDual := rep["dual_signature"]
	if hasAlg || hasKid || hasML || hasDual {
		if legacyOK {
			return errors.New("legacy mission report cannot carry dual signature metadata")
		}
		var algNames []string
		switch v := rep["alg"].(type) {
		case []string:
			algNames = v
		case []any:
			for _, item := range v {
				if s, ok := item.(string); ok {
					algNames = append(algNames, s)
				}
			}
		}
		kid, _ := rep["kid"].(string)
		mlPubHex, _ := rep["mldsa_pubkey_hex"].(string)
		dualRaw := rep["dual_signature"]
		if len(algNames) != 2 || algNames[0] != kcrypto.AlgEd25519 || algNames[1] != kcrypto.AlgMLDSA65 ||
			strings.TrimSpace(kid) == "" || strings.TrimSpace(mlPubHex) == "" || dualRaw == nil {
			return errors.New("incomplete dual mission report metadata")
		}
		rawEnv, err := marshalCanonicalNoHTMLEscape(dualRaw)
		if err != nil {
			return errors.New("mission report dual signature malformed")
		}
		var env kcrypto.SignatureEnvelope
		if err := json.Unmarshal(rawEnv, &env); err != nil {
			return errors.New("mission report dual signature malformed")
		}
		if env.Domain != missionReportDualDomain(mlPubHex) || env.Kid != kid {
			return errors.New("mission report dual signature domain/kid mismatch")
		}
		mlPub, err := kcrypto.HexDecode(strings.TrimSpace(mlPubHex))
		if err != nil || len(mlPub) == 0 {
			return errors.New("mission report dual signature invalid ML-DSA-65 key")
		}
		if err := kcrypto.VerifyDualEnvelopeRaw(&env, material, pubBytes, mlPub); err != nil {
			return errors.New("mission report dual signature verification failed")
		}
	}
	return nil
}

func missionReportDualDomain(mlPubHex string) string {
	return "kubona:mission-report-v1:" + strings.ToLower(strings.TrimSpace(mlPubHex))
}

func (s *Server) signMissionReport(rep map[string]any) {
	signerPub, signerPriv, _, signerErr := s.currentReviewerSigner()
	if signerErr != nil || len(signerPriv) == 0 || rep == nil {
		return
	}
	stripped := make(map[string]any, len(rep))
	for k, v := range rep {
		switch k {
		case "signed", "signature_hex", "signer_pubkey_hex", "report_sha256", "signature_error", "signature_verified",
			"alg", "kid", "mldsa_pubkey_hex", "dual_signature":
			continue
		default:
			stripped[k] = v
		}
	}
	material, err := marshalCanonicalNoHTMLEscape(stripped)
	if err != nil {
		return
	}
	sum := kcrypto.HashSHA256(material)
	sig := kcrypto.Ed25519Sign(signerPriv, material)
	pub := signerPub
	rep["report_sha256"] = hex.EncodeToString(sum[:])
	rep["signer_pubkey_hex"] = hex.EncodeToString(pub)
	rep["signature_hex"] = hex.EncodeToString(sig)
	rep["signed"] = true
	// Dual-sign with a deterministically derived ML-DSA-65 key bound to the
	// canonical material. Legacy verifiers ignore the extra metadata; Go
	// verification requires both signatures when any dual field is present.
	if mlPriv, derr := kcrypto.DeriveMLDSA65FromEd25519Seed(signerPriv.Seed()); derr == nil {
		mlPubHex := strings.ToLower(hex.EncodeToString(mlPriv.PublicKey().Bytes()))
		kid := "ed25519:" + hex.EncodeToString(pub)[:16]
		if env, serr := kcrypto.SignDual(missionReportDualDomain(mlPubHex), material, kid, signerPriv, mlPriv); serr == nil {
			rep["alg"] = []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65}
			rep["kid"] = kid
			rep["mldsa_pubkey_hex"] = mlPubHex
			rep["dual_signature"] = env
		}
	}
}

func hydrateMissionDoc(row ledger.MissionRow, steps []ledger.MissionStepRow, checkpoints []ledger.MissionCheckpointRow) map[string]any {
	doc := map[string]any{}
	if err := json.Unmarshal([]byte(row.DocJSON), &doc); err != nil {
		doc = map[string]any{}
	}
	doc["mission_id"] = row.MissionID
	doc["session_id"] = row.SessionID
	doc["objective"] = row.Objective
	doc["domain"] = row.Domain
	doc["status"] = row.Status
	doc["novelty_class"] = row.NoveltyClass
	doc["risk_level"] = row.RiskLevel
	doc["checkpoint"] = row.Checkpoint
	doc["lease_owner"] = row.LeaseOwner
	doc["lease_until"] = row.LeaseUntil
	doc["updated_at"] = row.UpdatedAt
	doc["created_at"] = row.CreatedAt
	doc["budget_committed_usd"] = float64(row.BudgetCommittedMicro) / 1e6
	doc["measured_spend_usd"] = float64(row.MeasuredSpendMicro) / 1e6
	if len(steps) > 0 {
		outSteps := make([]map[string]any, 0, len(steps))
		ledgerAnchored, inProcess := 0, 0
		for _, st := range steps {
			if stepHasMeasuredEvidence(st) {
				if missionStepLedgerAnchored(st) {
					ledgerAnchored++
				} else {
					inProcess++
				}
			}
			var blame, ev, card any
			_ = json.Unmarshal(st.Blame, &blame)
			_ = json.Unmarshal(st.Evidence, &ev)
			_ = json.Unmarshal(st.FoldedCard, &card)
			outSteps = append(outSteps, map[string]any{
				"step_id":     st.StepID,
				"step_index":  st.StepIndex,
				"index":       st.StepIndex,
				"action":      st.Action,
				"kind":        st.Action,
				"status":      st.Status,
				"summary":     st.Summary,
				"reason":      st.Reason,
				"job_id":      st.JobID,
				"plan_id":     st.PlanID,
				"blame":       blame,
				"evidence":    ev,
				"folded_card": card,
				"started_at":  st.StartedAt,
				"ended_at":    st.EndedAt,
			})
		}
		doc["steps"] = outSteps
		doc["evidence_basis"] = missionEvidenceBasis(ledgerAnchored, inProcess)
	} else {
		doc["evidence_basis"] = "none"
	}
	if len(checkpoints) > 0 {
		doc["checkpoints"] = checkpoints
	}
	oversight, _ := doc["oversight"].(map[string]any)
	if oversight == nil {
		oversight = map[string]any{}
	}
	oversight["approvals_required"] = row.ApprovalsRequired
	oversight["approvals_granted"] = row.ApprovalsGranted
	oversight["human_minutes"] = row.HumanMinutes
	oversight["measured"] = row.ApprovalsGranted > 0 || row.HumanMinutes > 0
	doc["oversight"] = oversight
	return doc
}

func (s *Server) loadMissionDoc(sessionID, missionID string) (*ledger.MissionRow, map[string]any, error) {
	if s.ledger != nil {
		if row, err := s.ledger.GetMission(sessionID, missionID); err == nil {
			steps, _ := s.ledger.ListMissionSteps(missionID)
			cps, _ := s.ledger.ListMissionCheckpoints(missionID)
			return row, hydrateMissionDoc(*row, steps, cps), nil
		}
	}
	// Read-only legacy JSON fallback.
	path, err := missionPath(sessionID, missionID)
	if err != nil {
		return nil, nil, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		raw, err = os.ReadFile(filepath.Join(missionStateDir(), missionID+".json"))
	}
	if err != nil {
		return nil, nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, err
	}
	if sid, _ := m["session_id"].(string); sid != sessionID {
		return nil, nil, os.ErrNotExist
	}
	dom, _ := canonicalMissionDomain(fmt.Sprint(m["domain"]))
	row := &ledger.MissionRow{
		MissionID:    missionID,
		SessionID:    sessionID,
		Objective:    fmt.Sprint(m["objective"]),
		Domain:       dom,
		Status:       fmt.Sprint(m["status"]),
		NoveltyClass: "reproduction",
		RiskLevel:    "low",
		DocJSON:      string(raw),
	}
	return row, m, nil
}

func (s *Server) saveMissionDoc(row ledger.MissionRow, doc map[string]any) error {
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	row.DocJSON = string(raw)
	if s.ledger != nil {
		return s.ledger.UpsertMission(row)
	}
	sdir, err := missionSessionDir(row.SessionID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(sdir, 0o755); err != nil {
		return err
	}
	path, err := missionPath(row.SessionID, row.MissionID)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(sdir, ".mission-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func (s *Server) listSessionMissions(sessionID string) ([]map[string]any, error) {
	out := make([]map[string]any, 0)
	seen := map[string]bool{}
	if s.ledger != nil {
		rows, err := s.ledger.ListMissions(sessionID)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			steps, _ := s.ledger.ListMissionSteps(row.MissionID)
			cps, _ := s.ledger.ListMissionCheckpoints(row.MissionID)
			seen[row.MissionID] = true
			out = append(out, hydrateMissionDoc(row, steps, cps))
		}
	}
	// Read-only legacy file merge for any pre-Schema-23 missions.
	if sdir, err := missionSessionDir(sessionID); err == nil {
		if entries, err := os.ReadDir(sdir); err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
					continue
				}
				var m map[string]any
				raw, err := os.ReadFile(filepath.Join(sdir, e.Name()))
				if err != nil || json.Unmarshal(raw, &m) != nil {
					continue
				}
				if sid, _ := m["session_id"].(string); sid == sessionID {
					mid, _ := m["mission_id"].(string)
					if !seen[mid] {
						seen[mid] = true
						out = append(out, m)
					}
				}
			}
		}
	}
	if legacyEntries, lerr := os.ReadDir(missionStateDir()); lerr == nil {
		for _, e := range legacyEntries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			var m map[string]any
			raw, err := os.ReadFile(filepath.Join(missionStateDir(), e.Name()))
			if err != nil || json.Unmarshal(raw, &m) != nil {
				continue
			}
			if sid, _ := m["session_id"].(string); sid == sessionID {
				mid, _ := m["mission_id"].(string)
				if !seen[mid] {
					seen[mid] = true
					out = append(out, m)
				}
			}
		}
	}
	return out, nil
}

func (s *Server) emitMissionEvent(missionID, sessionID, eventType string, payload map[string]any) {
	if s.ledger == nil {
		return
	}
	_, _ = s.ledger.AppendMissionEvent(missionID, sessionID, eventType, payload)
	ev := map[string]any{
		"mission_id": missionID,
		"event_type": eventType,
	}
	for k, v := range payload {
		ev[k] = v
	}
	_ = s.ledger.AppendEvent(sessionID, "mission_event", ev)
}

// handleMissionRoute serves the server-owned Autonomous Mission Control Plane:
//
//	GET  /api/sessions/{sid}/missions
//	POST /api/sessions/{sid}/missions
//	GET  /api/sessions/{sid}/missions/{mid}
//	POST /api/sessions/{sid}/missions/{mid}/{start|pause|resume|stop|approve|step|checkpoint}
//	GET  /api/sessions/{sid}/missions/{mid}/{events|report}
func (s *Server) handleMissionRoute(w http.ResponseWriter, r *http.Request, sessionID, rest string) {
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	tenantID, _ := s.resolveMemoryTenant(sessionID)

	// Sub-resource dispatch: {mid}/{action}
	if strings.Contains(rest, "/") {
		parts := strings.SplitN(rest, "/", 2)
		mid, action := parts[0], strings.TrimSuffix(parts[1], "/")
		if !missionIDRe.MatchString(mid) {
			WriteAPIError(w, "bad_request", "invalid mission id", nil)
			return
		}
		s.handleMissionAction(w, r, sessionID, tenantID, mid, action)
		return
	}

	switch r.Method {
	case http.MethodGet:
		if rest == "" {
			out, err := s.listSessionMissions(sessionID)
			if err != nil {
				WriteAPIError(w, "internal", "mission list failed", nil)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"session_id": sessionID, "missions": out})
			return
		}
		if !missionIDRe.MatchString(rest) {
			WriteAPIError(w, "bad_request", "invalid mission id", nil)
			return
		}
		_, doc, err := s.loadMissionDoc(sessionID, rest)
		if err != nil {
			WriteAPIError(w, "not_found", "mission not found", nil)
			return
		}
		writeJSON(w, http.StatusOK, doc)
	case http.MethodPost:
		var req struct {
			Mission json.RawMessage `json:"mission"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		if err := dec.Decode(&req); err != nil || len(req.Mission) == 0 {
			WriteAPIError(w, "bad_request", "mission document is required", nil)
			return
		}
		var m map[string]any
		if err := json.Unmarshal(req.Mission, &m); err != nil {
			WriteAPIError(w, "bad_request", "mission document is not JSON", nil)
			return
		}
		mid, _ := m["mission_id"].(string)
		if !missionIDRe.MatchString(mid) {
			WriteAPIError(w, "bad_request", "invalid mission_id", nil)
			return
		}
		if sid, _ := m["session_id"].(string); sid != sessionID {
			WriteAPIError(w, "bad_request", "mission session_id does not match route", nil)
			return
		}
		obj, _ := m["objective"].(string)
		obj = strings.TrimSpace(obj)
		if obj == "" {
			WriteAPIError(w, "bad_request", "mission objective is required", nil)
			return
		}
		if len([]rune(obj)) > 500 {
			WriteAPIError(w, "bad_request", "mission objective is too long (max 500 characters)", nil)
			return
		}
		// C-18: keep the raw objective (audit) and record a visible warning for
		// an unbalanced parenthesis instead of rejecting or silently repairing.
		objectiveWarning := ""
		depth := 0
		for _, ch := range obj {
			switch ch {
			case '(':
				depth++
			case ')':
				depth--
				if depth < 0 {
					objectiveWarning = "unbalanced parentheses: a closing ) has no matching ("
				}
			}
		}
		if objectiveWarning == "" && depth != 0 {
			objectiveWarning = "unbalanced parentheses: close every ( before execution"
		}
		_ = objectiveWarning
		rawDom, _ := m["domain"].(string)
		dom, ok := canonicalMissionDomain(rawDom)
		if !ok {
			WriteAPIError(w, "bad_request", "invalid mission domain (use experiment, qec, math, advantage, or ml)", nil)
			return
		}
		m["domain"] = dom

		// P0.1: mission status, spend, steps, checkpoints, and reports are strictly
		// server-owned. Clients may create a mission only in "draft" status and may
		// never inject spend, terminal status, or report content.
		rawStatus, hasClientStatus := m["status"].(string)
		trimmedStatus := strings.TrimSpace(rawStatus)
		if trimmedStatus != "" && !validStatuses[trimmedStatus] {
			WriteAPIError(w, "bad_request", "invalid mission status", nil)
			return
		}
		if rawRep, hasRep := m["report"]; hasRep && rawRep != nil {
			if repMap, ok := rawRep.(map[string]any); ok && len(repMap) > 0 {
				WriteAPIError(w, "bad_request", "mission reports are server-computed and cannot be supplied by clients", nil)
				return
			}
		}
		if ms, ok := m["measured_spend_usd"].(float64); ok && ms != 0 {
			WriteAPIError(w, "bad_request", "measured_spend_usd is server-owned and cannot be set by clients", nil)
			return
		}
		budgetCommitted := 0.0
		if bc, ok := m["budget_committed_usd"].(float64); ok {
			if bc < 0 {
				WriteAPIError(w, "bad_request", "budget_committed_usd must be non-negative", nil)
				return
			}
			budgetCommitted = bc
		}

		novelty, _ := m["novelty_class"].(string)
		novelty = strings.TrimSpace(novelty)
		if novelty == "" {
			novelty = "reproduction"
		}
		if !validNoveltyClasses[novelty] {
			WriteAPIError(w, "bad_request", "invalid novelty_class (use reproduction, incremental_optimization, frontier_hypothesis, or formal_proof)", nil)
			return
		}
		m["novelty_class"] = novelty

		riskLevel, riskReason := screenMissionDualUse(obj, m)
		if riskLevel == "prohibited" {
			WriteAPIError(w, "forbidden", riskReason, map[string]any{"risk_level": riskLevel})
			return
		}
		m["risk_level"] = riskLevel

		// Strip any client-supplied server-owned fields before persistence.
		for _, forbiddenKey := range []string{
			"report", "signed", "signature_hex", "signer_pubkey_hex", "report_sha256",
			"steps", "checkpoints", "measured_spend_usd", "budget_committed_usd", "objective_warning",
			"lease_owner", "lease_until", "checkpoint", "evidence_basis",
		} {
			delete(m, forbiddenKey)
		}
		if objectiveWarning != "" {
			m["objective_warning"] = objectiveWarning
		}

		var row ledger.MissionRow
		var status string
		if existing, existingDoc, lerr := s.loadMissionDoc(sessionID, mid); lerr == nil && existing != nil {
			switch existing.Status {
			case "aborted", "completed", "failed":
				WriteAPIError(w, "request_conflict", fmt.Sprintf("cannot overwrite terminal mission in status %q", existing.Status), map[string]any{
					"current_status": existing.Status, "action": "save",
				})
				return
			}
			if hasClientStatus && trimmedStatus != "" && trimmedStatus != existing.Status {
				WriteAPIError(w, "bad_request", fmt.Sprintf("cannot change mission status from %q to %q via save; use mission lifecycle actions", existing.Status, trimmedStatus), map[string]any{
					"current_status": existing.Status, "requested_status": trimmedStatus,
				})
				return
			}
			row = *existing
			status = existing.Status
			// Preserve server-owned document fields across metadata updates.
			for _, keepKey := range []string{"report", "steps", "checkpoints", "resumed_from_checkpoint", "resumed_state", "cloned_from"} {
				if existingDoc != nil {
					if v, ok := existingDoc[keepKey]; ok {
						m[keepKey] = v
					}
				}
			}
		} else {
			if s.ledger != nil {
				if dup, derr := s.ledger.MissionExistsInOtherSession(sessionID, mid); derr == nil && dup {
					WriteAPIError(w, "request_conflict", "mission_id is already used by another session", map[string]any{"mission_id": mid})
					return
				}
			}
			if trimmedStatus != "" && trimmedStatus != "draft" {
				WriteAPIError(w, "bad_request", fmt.Sprintf("new missions must start in 'draft' status (got %q); use /start and lifecycle actions", trimmedStatus), map[string]any{
					"requested_status": trimmedStatus,
				})
				return
			}
			status = "draft"
			row = ledger.MissionRow{MissionID: mid, SessionID: sessionID, TenantID: tenantID}
		}
		m["status"] = status
		if budgetCommitted > 0 {
			limit := 0.0
			if sess, serr := s.sessionMgr.GetSession(sessionID); serr == nil && sess != nil {
				limit = sess.SpendLimitUSD
			}
			if limit > 0 && budgetCommitted > limit {
				budgetCommitted = limit
			}
			row.BudgetCommittedMicro = int64(math.Round(budgetCommitted * 1e6))
		}
		row.Objective = strings.TrimSpace(obj)
		row.Domain = dom
		row.Status = status
		row.NoveltyClass = novelty
		row.RiskLevel = riskLevel
		if err := s.saveMissionDoc(row, m); err != nil {
			WriteAPIError(w, "internal", "mission store failed", nil)
			return
		}
		s.emitMissionEvent(mid, sessionID, "mission_saved", map[string]any{
			"status": status, "domain": dom, "novelty_class": novelty, "risk_level": riskLevel,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "mission_id": mid, "domain": dom, "novelty_class": novelty, "risk_level": riskLevel,
			"objective_warning": objectiveWarning,
		})
	default:
		WriteAPIError(w, "method_not_allowed", "missions support GET and POST", nil)
	}
}

func (s *Server) handleMissionAction(w http.ResponseWriter, r *http.Request, sessionID, tenantID, mid, action string) {
	row, doc, err := s.loadMissionDoc(sessionID, mid)
	if err != nil {
		WriteAPIError(w, "not_found", "mission not found", nil)
		return
	}
	if row.TenantID == "" {
		row.TenantID = tenantID
	}

	switch action {
	case "events":
		if r.Method != http.MethodGet {
			WriteAPIError(w, "method_not_allowed", "events supports GET", nil)
			return
		}
		sinceSeq, _ := strconv.ParseInt(r.URL.Query().Get("since_seq"), 10, 64)
		if sinceSeq <= 0 {
			if lastID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastID != "" {
				if parsed, perr := strconv.ParseInt(lastID, 10, 64); perr == nil && parsed > 0 {
					sinceSeq = parsed
				}
			}
		}
		events, err := s.ledger.ListMissionEvents(mid, sinceSeq, 200)
		if err != nil {
			WriteAPIError(w, "internal", "mission events query failed", nil)
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Connection", "keep-alive")
			w.Header().Set("X-Accel-Buffering", "no")
			flusher, ok := w.(http.Flusher)
			if !ok {
				WriteAPIError(w, "internal", "streaming is unavailable on this connection", nil)
				return
			}
			lastSeq := sinceSeq
			writeEvents := func(list []ledger.MissionEventRow) {
				for _, ev := range list {
					raw, _ := json.Marshal(ev)
					fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.EventType, string(raw))
					if ev.Seq > lastSeq {
						lastSeq = ev.Seq
					}
				}
				flusher.Flush()
			}
			writeEvents(events)
			// The endpoint used to return after the backlog, so EventSource
			// reconnected in a loop. Tail new events until the client leaves or
			// a bounded idle window expires; the browser resumes with
			// Last-Event-ID/since_seq after a reconnect.
			ticker := time.NewTicker(1 * time.Second)
			defer ticker.Stop()
			idle := time.NewTimer(2 * time.Minute)
			defer idle.Stop()
			for {
				select {
				case <-r.Context().Done():
					return
				case <-idle.C:
					return
				case <-ticker.C:
					next, lerr := s.ledger.ListMissionEvents(mid, lastSeq, 200)
					if lerr != nil {
						return
					}
					if len(next) > 0 {
						writeEvents(next)
						if !idle.Stop() {
							select {
							case <-idle.C:
							default:
							}
						}
						idle.Reset(2 * time.Minute)
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"mission_id": mid, "events": events})

	case "report":
		if r.Method != http.MethodGet {
			WriteAPIError(w, "method_not_allowed", "report supports GET", nil)
			return
		}
		steps, _ := s.ledger.ListMissionSteps(mid)
		cps, _ := s.ledger.ListMissionCheckpoints(mid)
		rep, _ := doc["report"].(map[string]any)
		if rep == nil {
			rep = map[string]any{
				"objective":     row.Objective,
				"domain":        row.Domain,
				"status":        row.Status,
				"novelty_class": row.NoveltyClass,
				"steps":         len(steps),
			}
		}
		rep["oversight"] = map[string]any{
			"approvals_required": row.ApprovalsRequired,
			"approvals_granted":  row.ApprovalsGranted,
			"human_minutes":      row.HumanMinutes,
			"measured":           row.ApprovalsGranted > 0 || row.HumanMinutes > 0,
		}
		ledgerAnchored, inProcess := 0, 0
		for _, st := range steps {
			if !stepHasMeasuredEvidence(st) {
				continue
			}
			if missionStepLedgerAnchored(st) {
				ledgerAnchored++
			} else {
				inProcess++
			}
		}
		basis := missionEvidenceBasis(ledgerAnchored, inProcess)
		// A signed report is immutable: adding a field to the map returned to
		// the caller would make a recomputed hash differ from the signature.
		// Signed reports already carry the basis because stop computed it
		// before signing; unsigned/read-in-progress reports may be enriched.
		if signed, _ := rep["signed"].(bool); !signed {
			rep["evidence_basis"] = basis
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"evidence_basis": basis,
			"mission_id":     mid,
			"status":         row.Status,
			"report":         rep,
			"steps":          steps,
			"checkpoints":    cps,
		})

	case "start":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "start supports POST", nil)
			return
		}
		unlock, okLock := s.tryLockMission(mid)
		if !okLock {
			WriteAPIError(w, "request_in_progress", "mission is currently busy with another request", map[string]any{"mission_id": mid, "action": action})
			return
		}
		defer unlock()
		row, doc, err = s.loadMissionDoc(sessionID, mid)
		if err != nil {
			WriteAPIError(w, "not_found", "mission not found", nil)
			return
		}
		if row.TenantID == "" {
			row.TenantID = tenantID
		}
		if allowed, ok := validateMissionTransition(row.Status, "start"); !ok {
			WriteAPIError(w, "request_conflict", fmt.Sprintf("cannot start mission from status %q", row.Status), map[string]any{
				"current_status": row.Status, "action": "start", "allowed_from": allowed,
			})
			return
		}
		riskLevel, riskReason := screenMissionDualUse(row.Objective, doc)
		if riskLevel == "prohibited" {
			WriteAPIError(w, "forbidden", riskReason, map[string]any{"risk_level": riskLevel})
			return
		}
		if riskLevel == "high" && row.ApprovalsGranted == 0 {
			row.Status = "waiting_approval"
			row.ApprovalsRequired++
			row.WaitingSince = time.Now().UTC().Format(time.RFC3339)
			doc["status"] = row.Status
			doc["blocker"] = riskReason
			_ = s.saveMissionDoc(*row, doc)
			s.emitMissionEvent(mid, sessionID, "mission_waiting_approval", map[string]any{"reason": riskReason, "risk_level": riskLevel})
			WriteAPIError(w, "risk_approval_required", riskReason, map[string]any{"mission_id": mid, "status": row.Status})
			return
		}
		owner := newMissionLeaseOwner()
		if s.ledger != nil {
			ok, lerr := s.ledger.AcquireMissionLease(sessionID, mid, owner, 5*time.Minute)
			if lerr != nil || !ok {
				WriteAPIError(w, "request_in_progress", "mission is already leased by another runner", nil)
				return
			}
			row.LeaseOwner = owner
			row.LeaseUntil = time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339)
		}
		row.Status = "running"
		row.WaitingSince = ""
		doc["status"] = "running"
		delete(doc, "blocker")
		if err := s.saveMissionDoc(*row, doc); err != nil {
			WriteAPIError(w, "internal", "mission start persist failed", nil)
			return
		}
		// Seed ESTRA root workspace checkpoint.
		rootCP := ledger.MissionCheckpointRow{
			CheckpointID: fmt.Sprintf("cp_%s_0", mid),
			MissionID:    mid,
			StepIndex:    row.Checkpoint,
			BranchLabel:  "main",
			State:        json.RawMessage(fmt.Sprintf(`{"status":"running","domain":%q,"checkpoint":%d}`, row.Domain, row.Checkpoint)),
		}
		if s.ledger != nil {
			_ = s.ledger.SaveMissionCheckpoint(rootCP)
		}
		s.emitMissionEvent(mid, sessionID, "mission_started", map[string]any{
			"lease_owner": owner, "checkpoint_id": rootCP.CheckpointID, "domain": row.Domain,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "mission_id": mid, "status": row.Status, "lease_owner": owner, "checkpoint_id": rootCP.CheckpointID,
		})

	case "pause":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "pause supports POST", nil)
			return
		}
		if allowed, ok := validateMissionTransition(row.Status, "pause"); !ok {
			WriteAPIError(w, "request_conflict", fmt.Sprintf("cannot pause mission from status %q", row.Status), map[string]any{
				"current_status": row.Status, "action": "pause", "allowed_from": allowed,
			})
			return
		}
		row.Status = "paused"
		row.LeaseOwner = ""
		row.LeaseUntil = ""
		doc["status"] = "paused"
		if s.ledger != nil {
			_ = s.ledger.ReleaseMissionLease(sessionID, mid, "")
		}
		if err := s.saveMissionDoc(*row, doc); err != nil {
			WriteAPIError(w, "internal", "mission pause failed", nil)
			return
		}
		s.emitMissionEvent(mid, sessionID, "mission_paused", map[string]any{"checkpoint": row.Checkpoint})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mission_id": mid, "status": "paused"})

	case "resume":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "resume supports POST", nil)
			return
		}
		unlock, okLock := s.tryLockMission(mid)
		if !okLock {
			WriteAPIError(w, "request_in_progress", "mission is currently busy with another request", map[string]any{"mission_id": mid, "action": action})
			return
		}
		defer unlock()
		row, doc, err = s.loadMissionDoc(sessionID, mid)
		if err != nil {
			WriteAPIError(w, "not_found", "mission not found", nil)
			return
		}
		if row.TenantID == "" {
			row.TenantID = tenantID
		}
		if allowed, ok := validateMissionTransition(row.Status, "resume"); !ok {
			WriteAPIError(w, "request_conflict", fmt.Sprintf("cannot resume mission from status %q", row.Status), map[string]any{
				"current_status": row.Status, "action": "resume", "allowed_from": allowed,
			})
			return
		}
		riskLevel, riskReason := screenMissionDualUse(row.Objective, doc)
		if riskLevel == "prohibited" {
			WriteAPIError(w, "forbidden", riskReason, map[string]any{"risk_level": riskLevel})
			return
		}
		if riskLevel == "high" && row.ApprovalsGranted == 0 {
			WriteAPIError(w, "risk_approval_required", riskReason, map[string]any{"mission_id": mid, "status": row.Status})
			return
		}
		var body struct {
			CheckpointID string `json:"checkpoint_id"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body)
		owner := newMissionLeaseOwner()
		if s.ledger != nil {
			ok, lerr := s.ledger.AcquireMissionLease(sessionID, mid, owner, 5*time.Minute)
			if lerr != nil || !ok {
				WriteAPIError(w, "request_in_progress", "mission is already leased", nil)
				return
			}
			row.LeaseOwner = owner
			row.LeaseUntil = time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339)
		}
		if body.CheckpointID != "" {
			doc["reanchored_checkpoint_id"] = body.CheckpointID
		}
		row.Status = "running"
		delete(doc, "blocker")
		doc["status"] = "running"
		if err := s.saveMissionDoc(*row, doc); err != nil {
			WriteAPIError(w, "internal", "mission resume failed", nil)
			return
		}
		s.emitMissionEvent(mid, sessionID, "mission_resumed", map[string]any{
			"lease_owner": owner, "reanchored_checkpoint_id": body.CheckpointID,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "mission_id": mid, "status": "running", "reanchored_checkpoint_id": body.CheckpointID,
		})

	case "stop":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "stop supports POST", nil)
			return
		}
		if allowed, ok := validateMissionTransition(row.Status, "stop"); !ok {
			WriteAPIError(w, "request_conflict", fmt.Sprintf("cannot stop mission from terminal status %q", row.Status), map[string]any{
				"current_status": row.Status, "action": "stop", "allowed_from": allowed,
			})
			return
		}
		row.Status = "aborted"
		row.LeaseOwner = ""
		row.LeaseUntil = ""
		doc["status"] = "aborted"
		var steps []ledger.MissionStepRow
		if s.ledger != nil {
			steps, _ = s.ledger.ListMissionSteps(mid)
		}
		rep, measuredSteps := s.buildServerMissionReport(row, sessionID, mid, steps, "aborted")
		doc["report"] = rep
		if s.ledger != nil {
			_ = s.ledger.ReleaseMissionLease(sessionID, mid, "")
		}
		if err := s.saveMissionDoc(*row, doc); err != nil {
			WriteAPIError(w, "internal", "mission stop failed", nil)
			return
		}
		s.emitMissionEvent(mid, sessionID, "mission_aborted", map[string]any{
			"signed": rep["signed"], "verification_status": rep["verification_status"], "measured_steps": measuredSteps,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mission_id": mid, "status": "aborted", "report": rep})

	case "complete":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "complete supports POST", nil)
			return
		}
		unlock, okLock := s.tryLockMission(mid)
		if !okLock {
			WriteAPIError(w, "request_in_progress", "mission is currently busy with another request", map[string]any{"mission_id": mid, "action": "complete"})
			return
		}
		defer unlock()
		row, doc, err = s.loadMissionDoc(sessionID, mid)
		if err != nil {
			WriteAPIError(w, "not_found", "mission not found", nil)
			return
		}
		if row.TenantID == "" {
			row.TenantID = tenantID
		}
		if allowed, ok := validateMissionTransition(row.Status, "complete"); !ok {
			WriteAPIError(w, "request_conflict", fmt.Sprintf("cannot complete mission from status %q", row.Status), map[string]any{
				"current_status": row.Status, "action": "complete", "allowed_from": allowed,
			})
			return
		}
		var steps []ledger.MissionStepRow
		if s.ledger != nil {
			steps, _ = s.ledger.ListMissionSteps(mid)
		}
		rep, measuredSteps := s.buildServerMissionReport(row, sessionID, mid, steps, "completed")
		if measuredSteps == 0 {
			WriteAPIError(w, "request_conflict", "cannot complete mission without at least one measured step", map[string]any{
				"mission_id": mid, "measured_steps": 0,
			})
			return
		}
		row.Status = "completed"
		row.LeaseOwner = ""
		row.LeaseUntil = ""
		doc["status"] = "completed"
		delete(doc, "blocker")
		doc["report"] = rep
		if s.ledger != nil {
			_ = s.ledger.ReleaseMissionLease(sessionID, mid, "")
		}
		if err := s.saveMissionDoc(*row, doc); err != nil {
			WriteAPIError(w, "internal", "mission complete failed", nil)
			return
		}
		s.emitMissionEvent(mid, sessionID, "mission_completed", map[string]any{
			"signed": rep["signed"], "verification_status": rep["verification_status"], "measured_steps": measuredSteps,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mission_id": mid, "status": "completed", "report": rep})

	case "run":
		// PC-5: bounded multi-step mission loop (1..5 steps) under identical
		// autonomy, agentic, dual-use, and measured-evidence gates as /step.
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "run supports POST", nil)
			return
		}
		if err := s.requireDispatchAutonomy(sessionID); err != nil {
			WriteAPIError(w, "forbidden", err.Error(), nil)
			return
		}
		if !s.requireAgentic(w, sessionID) {
			return
		}
		policy, _, polErr := s.loadAutonomyPolicyStrict(sessionID)
		if polErr != nil {
			WriteAPIError(w, "forbidden", "autonomy policy is unreadable (fail-closed): "+polErr.Error(), map[string]any{"policy_corrupt": true})
			return
		}
		unlock, okLock := s.tryLockMission(mid)
		if !okLock {
			WriteAPIError(w, "request_in_progress", "mission is already running a step", map[string]any{"mission_id": mid, "action": "run"})
			return
		}
		defer unlock()
		row, doc, err = s.loadMissionDoc(sessionID, mid)
		if err != nil {
			WriteAPIError(w, "not_found", "mission not found", nil)
			return
		}
		if row.TenantID == "" {
			row.TenantID = tenantID
		}
		if allowed, ok := validateMissionTransition(row.Status, "run"); !ok {
			WriteAPIError(w, "request_conflict", fmt.Sprintf("cannot run mission from status %q", row.Status), map[string]any{
				"current_status": row.Status, "action": "run", "allowed_from": allowed,
			})
			return
		}
		var runReq struct {
			MaxSteps     int            `json:"max_steps"`
			Action       string         `json:"action"`
			Payload      map[string]any `json:"payload"`
			PlanID       string         `json:"plan_id,omitempty"`
			AutoComplete bool           `json:"auto_complete"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&runReq)
		if runReq.MaxSteps <= 0 {
			runReq.MaxSteps = 3
		}
		// C-01: a larger budget is a durable background run (202) instead of
		// silently clamping to five synchronous steps.
		if runReq.MaxSteps > 5 {
			if strings.TrimSpace(runReq.PlanID) != "" {
				WriteAPIError(w, "bad_request", "a bound plan authorizes exactly one step; omit plan_id for a background run", nil)
				return
			}
			budget := missionStepBudget(runReq.MaxSteps)
			if !s.enqueueMissionRun(missionRunRequest{
				SessionID: sessionID, MissionID: mid, TenantID: tenantID,
				Action: runReq.Action, Payload: runReq.Payload, MaxSteps: budget,
				AutoComplete: runReq.AutoComplete,
			}) {
				WriteAPIError(w, "bridge_busy", "mission runner queue is full; retry shortly", nil)
				return
			}
			go s.StartMissionRunner(context.Background())
			s.emitMissionEvent(mid, sessionID, "mission_queued", map[string]any{
				"max_steps": budget, "async": true,
			})
			writeJSON(w, http.StatusAccepted, map[string]any{
				"ok": true, "mission_id": mid, "status": "queued", "max_steps": budget,
			})
			return
		}
		if lvl, rsn := screenMissionDualUse(runReq.Action, runReq.Payload); lvl == "prohibited" {
			WriteAPIError(w, "forbidden", rsn, map[string]any{"risk_level": lvl})
			return
		}
		stepAction := strings.TrimSpace(runReq.Action)
		if stepAction == "" {
			stepAction = row.Domain
		}
		stepBudget := 0.0
		if b, ok := runReq.Payload["budget_usd"].(float64); ok && b > 0 {
			stepBudget = b
		}
		planID := strings.TrimSpace(runReq.PlanID)
		if planID == "" && policy.ModeFor(autonomy.StageExecute) == autonomy.ModeApprove {
			if ap, ok := doc["approved_plan_id"].(string); ok && strings.TrimSpace(ap) != "" {
				planID = strings.TrimSpace(ap)
			}
		}
		// A-09: same plan binding as /step. A plan authorizes exactly one
		// bound step, so a bound run is a single-step run.
		binding, bcode, berr := s.resolveMissionPlanBinding(sessionID, planID, stepAction, runReq.Payload, stepBudget, policy)
		if berr != nil {
			WriteAPIError(w, missionPlanErrorCode(bcode), berr.Error(), map[string]any{"mission_id": mid})
			return
		}
		planStatus := binding.Status
		stepDec := autonomy.DecideExecute(policy, planStatus, autonomy.RiskInput{
			Method: stepAction, Spec: runReq.Payload, BudgetUSD: stepBudget,
			Statement: row.Objective, MaxActBudgetUSD: policy.MaxActBudgetUSD,
		})
		if !stepDec.Allowed {
			code := stepDec.Code
			if code == "" {
				code = "risk_approval_required"
			}
			if code == "plan_not_executable" {
				code = "request_conflict"
			}
			WriteAPIError(w, code, stepDec.Reason, map[string]any{
				"mission_id": mid, "risk": stepDec.Risk, "execute_mode": policy.ModeFor(autonomy.StageExecute),
			})
			return
		}
		if ccode, cerr := s.consumeMissionPlanBinding(sessionID, binding); cerr != nil {
			WriteAPIError(w, missionPlanErrorCode(ccode), cerr.Error(), map[string]any{"mission_id": mid})
			return
		}
		if binding.Plan != nil {
			delete(doc, "approved_plan_id")
			_ = s.saveMissionDoc(*row, doc)
			// One approved plan authorizes exactly one bound step.
			runReq.MaxSteps = 1
		}
		ranSteps := make([]ledger.MissionStepRow, 0, runReq.MaxSteps)
		stoppedReason := "max_steps_reached"
		for i := 0; i < runReq.MaxSteps; i++ {
			payload := mergeMissionDefaultSpec(doc, runReq.Payload)
			if verr := validateMissionPayload(row.Domain, payload); verr != nil {
				WriteAPIError(w, "bad_request", verr.Error(), map[string]any{"mission_id": mid})
				return
			}
			if row.Domain == "advantage" {
				// A-05: intervals come from settled ledger jobs, never the caller.
				resolved, code, aerr := s.resolveAdvantagePayload(sessionID, payload)
				if aerr != nil {
					WriteAPIError(w, advantageHTTPError(code), aerr.Error(), nil)
					return
				}
				payload = resolved
			}
			if exceeded, spent, committed := s.missionBudgetExceeded(row, payload); exceeded {
				WriteAPIError(w, "ceiling_exceeded", fmt.Sprintf("mission budget exceeded: spent $%.6f + estimate > committed $%.6f", spent, committed), map[string]any{
					"mission_id": mid, "spent_usd": spent, "committed_usd": committed,
				})
				return
			}
			stRow, stopErr := s.executeSingleMissionStep(r.Context(), sessionID, mid, row, doc, stepAction, payload)
			if stopErr != nil {
				WriteAPIError(w, "internal", stopErr.Error(), nil)
				return
			}
			ranSteps = append(ranSteps, stRow)
			if stRow.Status != "completed" {
				stoppedReason = "step_" + stRow.Status
				break
			}
			if row.Domain == "paper" {
				if stage, _ := doc["paper_stage"].(string); stage == "deposit" {
					stoppedReason = "paper_deposit_reached"
					break
				}
			}
		}
		if binding.Plan != nil && s.ledger != nil {
			finalPlanStatus := ledger.PlanFailed
			lastJobID := ""
			if len(ranSteps) > 0 {
				lastJobID = ranSteps[len(ranSteps)-1].JobID
				if ranSteps[len(ranSteps)-1].Status == "completed" {
					finalPlanStatus = ledger.PlanCompleted
				}
			}
			_ = s.ledger.SetPlanResult(sessionID, binding.Plan.ID, finalPlanStatus, lastJobID, fmt.Sprintf(`{"mission_id":%q,"stopped_reason":%q}`, mid, stoppedReason))
		}
		var rep map[string]any
		if runReq.AutoComplete && row.Status == "running" {
			var allSteps []ledger.MissionStepRow
			if s.ledger != nil {
				allSteps, _ = s.ledger.ListMissionSteps(mid)
			}
			candRep, measuredCnt := s.buildServerMissionReport(row, sessionID, mid, allSteps, "completed")
			if measuredCnt > 0 {
				row.Status = "completed"
				row.LeaseOwner = ""
				row.LeaseUntil = ""
				doc["status"] = "completed"
				doc["report"] = candRep
				rep = candRep
				if s.ledger != nil {
					_ = s.ledger.ReleaseMissionLease(sessionID, mid, "")
				}
				_ = s.saveMissionDoc(*row, doc)
				s.emitMissionEvent(mid, sessionID, "mission_completed", map[string]any{
					"signed": candRep["signed"], "verification_status": candRep["verification_status"], "measured_steps": measuredCnt,
				})
				stoppedReason = "completed"
			}
		}
		resp := map[string]any{
			"ok":             true,
			"mission_id":     mid,
			"status":         row.Status,
			"steps_executed": len(ranSteps),
			"steps":          ranSteps,
			"checkpoint":     row.Checkpoint,
			"stopped_reason": stoppedReason,
		}
		if rep != nil {
			resp["report"] = rep
		}
		writeJSON(w, http.StatusOK, resp)

	case "clone", "retry":
		// P1.1 / P1.3: a terminal mission is immutable, and only terminal missions
		// (aborted|completed|failed) can be cloned into a fresh draft so active
		// runners never fork un-settled state. C-17 retry is the failure-only
		// alias that resumes from the last checkpoint by default.
		retryMode := action == "retry"
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", action+" supports POST", nil)
			return
		}
		switch row.Status {
		case "aborted", "completed", "failed":
			if retryMode && row.Status == "completed" {
				WriteAPIError(w, "request_conflict", "retry is for failed/aborted missions; a completed mission is immutable", map[string]any{
					"current_status": row.Status, "action": "retry",
				})
				return
			}
		default:
			WriteAPIError(w, "request_conflict", fmt.Sprintf("only terminal missions (aborted|completed|failed) can be cloned; current status is %q", row.Status), map[string]any{
				"current_status": row.Status, "action": action,
			})
			return
		}
		var body struct {
			MissionID      string `json:"mission_id"`
			FromCheckpoint string `json:"from_checkpoint"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body)
		if retryMode && strings.TrimSpace(body.FromCheckpoint) == "" && s.ledger != nil {
			if cps, lerr := s.ledger.ListMissionCheckpoints(mid); lerr == nil && len(cps) > 0 {
				last := cps[0]
				for i := range cps {
					if cps[i].StepIndex > last.StepIndex {
						last = cps[i]
					}
				}
				body.FromCheckpoint = last.CheckpointID
			}
		}
		newID := strings.TrimSpace(body.MissionID)
		if newID == "" {
			newID = newMissionID()
		}
		if !missionIDRe.MatchString(newID) {
			WriteAPIError(w, "bad_request", "invalid clone mission_id", nil)
			return
		}
		if newID == mid {
			WriteAPIError(w, "bad_request", "clone mission_id must differ from the source mission", nil)
			return
		}
		if _, _, cerr := s.loadMissionDoc(sessionID, newID); cerr == nil {
			WriteAPIError(w, "request_conflict", "clone mission_id already exists", map[string]any{"mission_id": newID})
			return
		}
		// Mission ids are globally unique in the ledger. A same-id mission in
		// another session would otherwise be a silent ON CONFLICT no-op: this
		// clone would return 200 and create nothing.
		if s.ledger != nil {
			var existing int
			if qerr := s.ledger.DB().QueryRow(`SELECT COUNT(*) FROM missions WHERE mission_id = ?`, newID).Scan(&existing); qerr == nil && existing > 0 {
				WriteAPIError(w, "request_conflict", "clone mission_id is already used by another session", map[string]any{"mission_id": newID})
				return
			}
		}
		now := time.Now().UTC().Format(time.RFC3339)
		cloneDoc := map[string]any{}
		// Carry the scientific definition and constraints, never the execution
		// history (steps/checkpoints/report/signature/lease).
		for _, key := range []string{"constraints", "target_system", "campaign_id", "hypothesis_id", "requested_by"} {
			if v, ok := doc[key]; ok {
				cloneDoc[key] = v
			}
		}
		cloneDoc["mission_id"] = newID
		cloneDoc["session_id"] = sessionID
		cloneDoc["objective"] = row.Objective
		cloneDoc["domain"] = row.Domain
		cloneDoc["novelty_class"] = row.NoveltyClass
		cloneDoc["risk_level"] = row.RiskLevel
		cloneDoc["status"] = "draft"
		cloneDoc["steps"] = []any{}
		cloneDoc["checkpoints"] = []any{}
		cloneDoc["report"] = map[string]any{}
		cloneDoc["checkpoint"] = 0
		cloneDoc["budget_committed_usd"] = 0
		cloneDoc["measured_spend_usd"] = nil
		cloneDoc["spend_basis"] = "unstarted"
		cloneDoc["cloned_from"] = mid
		if retryMode {
			cloneDoc["retried_from"] = mid
		}
		cloneDoc["created_at"] = now
		cloneDoc["updated_at"] = now
		cloneCheckpoint := 0
		resumedFrom := strings.TrimSpace(body.FromCheckpoint)
		if resumedFrom != "" {
			var found *ledger.MissionCheckpointRow
			if s.ledger != nil {
				if cps, lerr := s.ledger.ListMissionCheckpoints(mid); lerr == nil {
					for i := range cps {
						if cps[i].CheckpointID == resumedFrom {
							found = &cps[i]
							break
						}
					}
				}
			}
			if found == nil {
				WriteAPIError(w, "not_found", "checkpoint not found on the source mission", map[string]any{"checkpoint_id": resumedFrom})
				return
			}
			cloneCheckpoint = found.StepIndex
			cloneDoc["checkpoint"] = found.StepIndex
			cloneDoc["resumed_from_checkpoint"] = found.CheckpointID
			if len(found.State) > 0 {
				var state any
				if json.Unmarshal(found.State, &state) == nil {
					cloneDoc["resumed_state"] = state
				}
			}
		}
		cloneRow := ledger.MissionRow{
			MissionID:    newID,
			SessionID:    sessionID,
			TenantID:     row.TenantID,
			Objective:    row.Objective,
			Domain:       row.Domain,
			Status:       "draft",
			NoveltyClass: row.NoveltyClass,
			RiskLevel:    row.RiskLevel,
			Checkpoint:   cloneCheckpoint,
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		if err := s.saveMissionDoc(cloneRow, cloneDoc); err != nil {
			WriteAPIError(w, "internal", "mission clone failed", nil)
			return
		}
		s.emitMissionEvent(newID, sessionID, "mission_cloned", map[string]any{
			"cloned_from": mid, "resumed_from_checkpoint": resumedFrom, "source_status": row.Status,
			"retry": retryMode,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "mission_id": newID, "status": "draft", "action": action,
			"cloned_from": mid, "resumed_from_checkpoint": resumedFrom,
		})

	case "approve":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "approve supports POST", nil)
			return
		}
		if allowed, ok := validateMissionTransition(row.Status, "approve"); !ok {
			WriteAPIError(w, "request_conflict", fmt.Sprintf("cannot approve mission from status %q", row.Status), map[string]any{
				"current_status": row.Status, "action": "approve", "allowed_from": allowed,
			})
			return
		}
		var body struct {
			HumanMinutes *float64 `json:"human_minutes"`
			Note         string   `json:"note"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body)
		deltaMin := 0.25
		if body.HumanMinutes != nil && *body.HumanMinutes > 0 && *body.HumanMinutes <= 240 {
			deltaMin = *body.HumanMinutes
		} else if row.WaitingSince != "" {
			if t0, perr := time.Parse(time.RFC3339, row.WaitingSince); perr == nil {
				el := time.Since(t0).Minutes()
				if el > 0.05 && el <= 120 {
					deltaMin = el
				}
			}
		}
		row.ApprovalsGranted++
		row.HumanMinutes += deltaMin
		row.WaitingSince = ""
		// Oversight fatigue ceiling (M12 / MIS-06): pause automatically if cumulative
		// human oversight exceeds 45 min or 12 approvals on one mission.
		fatiguePaused := row.HumanMinutes > 45.0 || row.ApprovalsGranted > 12
		if fatiguePaused {
			row.Status = "paused"
			row.LeaseOwner = ""
			row.LeaseUntil = ""
			if s.ledger != nil {
				_ = s.ledger.ReleaseMissionLease(sessionID, mid, "")
			}
			doc["blocker"] = "oversight fatigue ceiling reached (>45 min or >12 approvals); mission paused for operator review"
		} else {
			if row.Status == "waiting_approval" && s.ledger != nil {
				owner := newMissionLeaseOwner()
				if ok, lerr := s.ledger.AcquireMissionLease(sessionID, mid, owner, 5*time.Minute); lerr == nil && ok {
					row.LeaseOwner = owner
					row.LeaseUntil = time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339)
				}
			}
			row.Status = "running"
			doc["approved_checkpoint"] = float64(row.Checkpoint)
			delete(doc, "blocker")
			// A-09: mint a single-use, ledger-bound approved ExperimentPlan for the
			// next step of this mission so /step consumes an explicit plan_id in approve mode.
			if s.ledger != nil {
				remBudget := float64(row.BudgetCommittedMicro-row.MeasuredSpendMicro) / 1e6
				if remBudget < 0 {
					remBudget = 0
				}
				tenantID := ""
				if sess, serr := s.sessionMgr.GetSession(sessionID); serr == nil && sess != nil {
					tenantID = sess.TenantID
				}
				planMethod := strings.TrimSpace(row.Domain)
				if planMethod == "" {
					planMethod = "experiment"
				}
				planID := fmt.Sprintf("plan_mis_%s_%d_%d", mid, row.Checkpoint, time.Now().UTC().UnixNano())
				ap := &ledger.ExperimentPlan{
					ID:               planID,
					SessionID:        sessionID,
					Statement:        fmt.Sprintf("Approved mission %s step #%d (%s)", mid, row.Checkpoint+1, row.Objective),
					Method:           planMethod,
					Observable:       "mission_step_outcome",
					AcceptanceMetric: "ledger_anchored_step",
					StopRule:         "single bound mission step",
					BudgetUSD:        remBudget,
					SpecJSON:         "{}",
					Status:           ledger.PlanApproved,
				}
				if cerr := s.ledger.CreatePlan(sessionID, tenantID, ap); cerr == nil {
					doc["approved_plan_id"] = planID
				}
			}
		}
		doc["status"] = row.Status
		if err := s.saveMissionDoc(*row, doc); err != nil {
			WriteAPIError(w, "internal", "mission approval failed", nil)
			return
		}
		s.emitMissionEvent(mid, sessionID, "mission_approved", map[string]any{
			"approvals_granted": row.ApprovalsGranted,
			"human_minutes":     row.HumanMinutes,
			"delta_minutes":     deltaMin,
			"fatigue_paused":    fatiguePaused,
			"note":              body.Note,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"mission_id":        mid,
			"status":            row.Status,
			"approvals_granted": row.ApprovalsGranted,
			"human_minutes":     row.HumanMinutes,
			"fatigue_paused":    fatiguePaused,
			"plan_id":           doc["approved_plan_id"],
		})

	case "checkpoint":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "checkpoint supports POST", nil)
			return
		}
		if allowed, ok := validateMissionTransition(row.Status, "checkpoint"); !ok {
			WriteAPIError(w, "request_conflict", fmt.Sprintf("cannot checkpoint mission from status %q", row.Status), map[string]any{
				"current_status": row.Status, "action": "checkpoint", "allowed_from": allowed,
			})
			return
		}
		var body struct {
			BranchLabel        string          `json:"branch_label"`
			ParentCheckpointID string          `json:"parent_checkpoint_id"`
			State              json.RawMessage `json:"state"`
			ArtifactDigest     string          `json:"artifact_digest"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&body); err != nil {
			WriteAPIError(w, "bad_request", "invalid checkpoint body", nil)
			return
		}
		cpID := fmt.Sprintf("cp_%s_%d_%d", mid, row.Checkpoint, time.Now().UTC().UnixNano()%100000)
		cp := ledger.MissionCheckpointRow{
			CheckpointID:       cpID,
			MissionID:          mid,
			ParentCheckpointID: body.ParentCheckpointID,
			StepIndex:          row.Checkpoint,
			BranchLabel:        strings.TrimSpace(body.BranchLabel),
			State:              body.State,
			ArtifactDigest:     strings.TrimSpace(body.ArtifactDigest),
		}
		if s.ledger != nil {
			if err := s.ledger.SaveMissionCheckpoint(cp); err != nil {
				WriteAPIError(w, "internal", "checkpoint save failed", nil)
				return
			}
		}
		s.emitMissionEvent(mid, sessionID, "mission_checkpoint_saved", map[string]any{
			"checkpoint_id": cpID, "branch_label": cp.BranchLabel, "step_index": cp.StepIndex,
		})
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "checkpoint": cp})

	case "step":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "step supports POST", nil)
			return
		}
		// P0.4: enforce disk guard, dispatch autonomy, agentic mode, and strict
		// autonomy policy on every mission step before acquiring step locks.
		if s.refuseIfDiskBlocked(w) {
			return
		}
		if err := s.requireDispatchAutonomy(sessionID); err != nil {
			WriteAPIError(w, "forbidden", err.Error(), nil)
			return
		}
		if !s.requireAgentic(w, sessionID) {
			return
		}
		policy, _, polErr := s.loadAutonomyPolicyStrict(sessionID)
		if polErr != nil {
			WriteAPIError(w, "forbidden", "autonomy policy is unreadable (fail-closed): "+polErr.Error(), map[string]any{"policy_corrupt": true})
			return
		}
		if ov := s.missionOversight(sessionID, row, doc, policy); !ov.Allowed {
			if ov.Action == "require_checkpoint" {
				doc["oversight_last_checkpoint"] = float64(row.Checkpoint)
				_ = s.saveMissionDoc(*row, doc)
			}
			WriteAPIError(w, "oversight_"+ov.Action, ov.Reason, map[string]any{
				"mission_id": mid, "action": ov.Action,
				"questioning_approval_prompt": ov.QuestioningApprovalPrompt,
			})
			return
		}
		// RT-07: serialize concurrent /step calls per mission; return 409 immediately on contention.
		unlock, okLock := s.tryLockMission(mid)
		if !okLock {
			WriteAPIError(w, "request_in_progress", "mission step already in progress", map[string]any{
				"mission_id": mid, "action": "step",
			})
			return
		}
		defer unlock()
		row, doc, err = s.loadMissionDoc(sessionID, mid)
		if err != nil {
			WriteAPIError(w, "not_found", "mission not found", nil)
			return
		}
		if row.TenantID == "" {
			row.TenantID = tenantID
		}
		if allowed, ok := validateMissionTransition(row.Status, "step"); !ok {
			WriteAPIError(w, "request_conflict", fmt.Sprintf("cannot step mission from status %q", row.Status), map[string]any{
				"current_status": row.Status, "action": "step", "allowed_from": allowed,
			})
			return
		}
		var body struct {
			Action         string         `json:"action"`
			Payload        map[string]any `json:"payload"`
			PlanID         string         `json:"plan_id,omitempty"`
			IdempotencyKey string         `json:"idempotency_key,omitempty"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&body)
		if exceeded, spent, committed := s.missionBudgetExceeded(row, body.Payload); exceeded {
			WriteAPIError(w, "ceiling_exceeded", fmt.Sprintf("mission budget exceeded: spent $%.6f + estimate > committed $%.6f", spent, committed), map[string]any{
				"mission_id": mid, "spent_usd": spent, "committed_usd": committed,
			})
			return
		}
		// Screen step action & payload for dual-use bypasses too.
		if lvl, rsn := screenMissionDualUse(body.Action, body.Payload); lvl == "prohibited" {
			WriteAPIError(w, "forbidden", rsn, map[string]any{"risk_level": lvl})
			return
		}
		// C-13: the domain schema is enforced before any dispatch or plan use.
		if verr := validateMissionPayload(row.Domain, body.Payload); verr != nil {
			WriteAPIError(w, "bad_request", verr.Error(), map[string]any{"mission_id": mid})
			return
		}
		stepAction := strings.TrimSpace(body.Action)
		if stepAction == "" {
			stepAction = row.Domain
		}
		stepBudget := 0.0
		if b, ok := body.Payload["budget_usd"].(float64); ok && b > 0 {
			stepBudget = b
		}
		planID := strings.TrimSpace(body.PlanID)
		if planID == "" && policy.ModeFor(autonomy.StageExecute) == autonomy.ModeApprove {
			if ap, ok := doc["approved_plan_id"].(string); ok && strings.TrimSpace(ap) != "" {
				planID = strings.TrimSpace(ap)
			}
		}
		// A-09: bind the step to a named approved plan. The old inference
		// (ApprovalsGranted > 0 => approved) let any approval unlock any step.
		binding, bcode, berr := s.resolveMissionPlanBinding(sessionID, planID, stepAction, body.Payload, stepBudget, policy)
		if berr != nil {
			WriteAPIError(w, missionPlanErrorCode(bcode), berr.Error(), map[string]any{"mission_id": mid})
			return
		}
		planStatus := binding.Status
		stepDec := autonomy.DecideExecute(policy, planStatus, autonomy.RiskInput{
			Method:          stepAction,
			Spec:            body.Payload,
			BudgetUSD:       stepBudget,
			Statement:       row.Objective,
			MaxActBudgetUSD: policy.MaxActBudgetUSD,
		})
		if !stepDec.Allowed {
			code := stepDec.Code
			if code == "" {
				code = "risk_approval_required"
			}
			if code == "plan_not_executable" {
				code = "request_conflict"
			}
			WriteAPIError(w, code, stepDec.Reason, map[string]any{
				"mission_id":   mid,
				"risk":         stepDec.Risk,
				"execute_mode": policy.ModeFor(autonomy.StageExecute),
			})
			return
		}
		if ccode, cerr := s.consumeMissionPlanBinding(sessionID, binding); cerr != nil {
			WriteAPIError(w, missionPlanErrorCode(ccode), cerr.Error(), map[string]any{"mission_id": mid})
			return
		}
		if binding.Plan != nil {
			delete(doc, "approved_plan_id")
			_ = s.saveMissionDoc(*row, doc)
		}
		idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if idemKey == "" {
			idemKey = strings.TrimSpace(body.IdempotencyKey)
		}
		var idem *idemTicket
		if idemKey != "" {
			var refusal *idemRefusal
			idem, refusal = s.idemBegin(sessionID, "mission-step:"+mid+":"+idemKey, body, idemRailSlow)
			if refusal != nil {
				refusal.write(w)
				return
			}
			if idem.replay {
				s.idemReplay(w, idem)
				return
			}
		}
		nextIdx := row.Checkpoint + 1
		stepID := fmt.Sprintf("stp_%s_%d", mid, nextIdx)
		startedAt := time.Now().UTC().Format(time.RFC3339)

		// RT-02: never default to "completed"; start as "running" and require measured evidence.
		// P1.4: renew active lease during step execution, carry prior step's blame
		// forward for informed retry/repair, and persist a durable 'running' step
		// row before dispatch so crash recovery can reconcile orphan steps.
		if s.ledger != nil && row.LeaseOwner != "" {
			_, _ = s.ledger.RenewMissionLease(sessionID, mid, row.LeaseOwner, 5*time.Minute)
			row.LeaseUntil = time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339)
		}
		if body.Payload == nil {
			body.Payload = map[string]any{}
		}
		body.Payload = mergeMissionDefaultSpec(doc, body.Payload)
		if prevBlame, ok := doc["last_blame"]; ok && prevBlame != nil {
			if _, has := body.Payload["prior_blame"]; !has {
				body.Payload["prior_blame"] = prevBlame
			}
		}
		if resumedState, ok := doc["resumed_state"]; ok && resumedState != nil {
			if _, has := body.Payload["resumed_state"]; !has {
				body.Payload["resumed_state"] = resumedState
			}
		}
		stepRow := ledger.MissionStepRow{
			StepID:    stepID,
			MissionID: mid,
			StepIndex: nextIdx,
			Action:    stepAction,
			Status:    "running",
			Summary:   fmt.Sprintf("Server-orchestrated %s step #%d", stepAction, nextIdx),
			PlanID:    boundPlanID(binding),
			StartedAt: startedAt,
		}
		persistedRunning := false
		if s.ledger != nil {
			if aerr := s.ledger.AppendMissionStep(stepRow); aerr != nil {
				if errors.Is(aerr, ledger.ErrMissionConflict) {
					WriteAPIError(w, "request_conflict", "concurrent mission step index conflict", map[string]any{
						"mission_id": mid, "step_id": stepID, "step_index": nextIdx,
					})
					return
				}
				WriteAPIError(w, "internal", "failed to persist running mission step", nil)
				return
			}
			persistedRunning = true
		}

		if row.Domain == "advantage" {
			// A-05: intervals come from settled ledger jobs, never the caller.
			resolved, code, aerr := s.resolveAdvantagePayload(sessionID, body.Payload)
			if aerr != nil {
				WriteAPIError(w, advantageHTTPError(code), aerr.Error(), nil)
				return
			}
			body.Payload = resolved
		}

		// P1.3 / P1.6: paper missions advance through the 11-stage server-owned
		// publication state machine; experiment and QEC steps run on the real job
		// rail so their evidence is replayable from the ledger. Math/advantage/ML
		// keep the bridge adapter and are labelled evidence_mode=in_process.
		var bridgeResult map[string]any
		if row.Domain == "paper" {
			paperOut := s.runPaperMissionStep(r.Context(), sessionID, mid, nextIdx, doc, body.Payload)
			stepRow.Status = paperOut.Status
			stepRow.Summary = paperOut.Summary
			stepRow.Reason = paperOut.Reason
			stepRow.JobID = paperOut.JobID
			if paperOut.Evidence != nil {
				stepRow.Evidence, _ = json.Marshal(paperOut.Evidence)
			}
			if paperOut.Blame != nil {
				stepRow.Blame, _ = json.Marshal(paperOut.Blame)
			}
			if paperOut.FoldedCard != nil {
				stepRow.FoldedCard, _ = json.Marshal(paperOut.FoldedCard)
			}
		} else if anchored, handled := s.runMissionExperimentJob(r.Context(), sessionID, mid, row.Objective, row.TenantID, row.Domain, nextIdx, body.Payload); handled {
			stepRow.Status = anchored.Status
			if anchored.Summary != "" {
				stepRow.Summary = anchored.Summary
			}
			stepRow.Reason = anchored.Reason
			stepRow.JobID = anchored.JobID
			if anchored.Evidence != nil {
				stepRow.Evidence, _ = json.Marshal(anchored.Evidence)
			}
			if anchored.Blame != nil {
				stepRow.Blame, _ = json.Marshal(anchored.Blame)
			}
			if anchored.FoldedCard != nil {
				stepRow.FoldedCard, _ = json.Marshal(anchored.FoldedCard)
			}
		} else if client := s.bridgeClient(); client != nil {
			specRaw, _ := json.Marshal(map[string]any{
				"kind":       "mission_step",
				"mission_id": mid,
				"domain":     row.Domain,
				"action":     stepAction,
				"objective":  row.Objective,
				"step_index": nextIdx,
				// The tenant is server-owned: the ML dataset builder refuses
				// cross-tenant rows, so the bridge must receive the mission's
				// tenant rather than defaulting to "default".
				"tenant_id": row.TenantID,
				"payload":   body.Payload,
			})
			ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
			resp, berr := client.RunExperiment(ctx, &pb.ExperimentRequest{
				SpecJson:  string(specRaw),
				SessionId: sessionID,
			})
			cancel()
			if berr != nil {
				stepRow.Status = "failed"
				stepRow.Reason = berr.Error()
				stepRow.Blame = json.RawMessage(`{"layer":"execution_fault","action":"retry_with_backoff","should_mutate_code":false,"should_retry_identical":true}`)
			} else if resp != nil && !resp.Ok {
				stepRow.Status = "failed"
				stepRow.Reason = resp.ErrorMessage
				stepRow.Blame = json.RawMessage(`{"layer":"code_bug","action":"patch_code","should_mutate_code":true,"should_retry_identical":false}`)
			} else if resp != nil && resp.ResultJson != "" {
				_ = json.Unmarshal([]byte(resp.ResultJson), &bridgeResult)
				if st, _ := bridgeResult["status"].(string); st != "" {
					stepRow.Status = st
				}
				if sum, _ := bridgeResult["summary"].(string); sum != "" {
					stepRow.Summary = sum
				}
				if rsn, _ := bridgeResult["reason"].(string); rsn != "" {
					stepRow.Reason = rsn
				}
				if jid, _ := bridgeResult["job_id"].(string); strings.TrimSpace(jid) != "" {
					stepRow.JobID = strings.TrimSpace(jid)
				}
				if pid, _ := bridgeResult["plan_id"].(string); strings.TrimSpace(pid) != "" && stepRow.PlanID == "" {
					stepRow.PlanID = strings.TrimSpace(pid)
				}
				if bl, ok := bridgeResult["blame"]; ok {
					stepRow.Blame, _ = json.Marshal(bl)
				}
				if ev, ok := bridgeResult["evidence"]; ok {
					stepRow.Evidence, _ = json.Marshal(ev)
				}
				if fc, ok := bridgeResult["folded_card"]; ok {
					stepRow.FoldedCard, _ = json.Marshal(fc)
				}
			} else {
				stepRow.Status = "blocked"
				stepRow.Reason = "bridge returned empty result without measured evidence"
			}
		} else {
			stepRow.Status = "blocked"
			stepRow.Reason = "Python bridge unavailable — real domain execution required before completing a mission step"
			card, _ := json.Marshal(map[string]any{
				"folded":     true,
				"step_index": nextIdx,
				"domain":     row.Domain,
				"status":     "blocked",
				"summary":    stepRow.Summary,
				"reason":     stepRow.Reason,
			})
			stepRow.FoldedCard = card
			stepRow.Evidence = json.RawMessage(`{"measured":false,"reason":"bridge_unavailable"}`)
		}

		// RT-02 measured-evidence gate: refuse to persist "completed" without a concrete
		// job_id or evidence.measured=true.
		if stepRow.Status == "completed" && !stepHasMeasuredEvidence(stepRow) {
			stepRow.Status = "blocked"
			if stepRow.Reason == "" {
				stepRow.Reason = "refused to mark step completed without measured evidence or job_id"
			}
		}
		stepRow.EndedAt = time.Now().UTC().Format(time.RFC3339)

		if s.ledger != nil {
			if persistedRunning {
				if uerr := s.ledger.UpdateMissionStep(stepRow); uerr != nil {
					WriteAPIError(w, "internal", "failed to settle mission step", nil)
					return
				}
			} else if aerr := s.ledger.AppendMissionStep(stepRow); aerr != nil {
				if errors.Is(aerr, ledger.ErrMissionConflict) {
					WriteAPIError(w, "request_conflict", "concurrent mission step index conflict", map[string]any{
						"mission_id": mid, "step_id": stepID, "step_index": nextIdx,
					})
					return
				}
				WriteAPIError(w, "internal", "failed to persist mission step", nil)
				return
			}
			_ = s.ledger.SaveMissionCheckpoint(ledger.MissionCheckpointRow{
				CheckpointID: fmt.Sprintf("cp_%s_%d", mid, nextIdx),
				MissionID:    mid,
				StepIndex:    nextIdx,
				BranchLabel:  "main",
				State:        stepRow.FoldedCard,
			})
		}

		if stepRow.Status == "failed" || stepRow.Status == "blocked" {
			if len(stepRow.Blame) > 0 {
				var bObj any
				if json.Unmarshal(stepRow.Blame, &bObj) == nil {
					doc["last_blame"] = bObj
				}
			}
		} else {
			delete(doc, "last_blame")
		}

		if binding.Plan != nil && s.ledger != nil {
			finalPlanStatus := ledger.PlanFailed
			if stepRow.Status == "completed" {
				finalPlanStatus = ledger.PlanCompleted
			}
			_ = s.ledger.SetPlanResult(sessionID, binding.Plan.ID, finalPlanStatus, stepRow.JobID, fmt.Sprintf(`{"mission_id":%q,"step_id":%q,"status":%q}`, mid, stepRow.StepID, stepRow.Status))
		}
		row.Checkpoint = nextIdx
		if usd, ok := s.missionStepActualUSD(stepRow.JobID); ok && usd > 0 {
			row.MeasuredSpendMicro += int64(math.Round(usd * 1e6))
			doc["measured_spend_usd"] = float64(row.MeasuredSpendMicro) / 1e6
		}
		if stepRow.Status == "blocked" {
			row.Status = "blocked"
			row.LeaseOwner = ""
			row.LeaseUntil = ""
			doc["blocker"] = stepRow.Reason
			if s.ledger != nil {
				_ = s.ledger.ReleaseMissionLease(sessionID, mid, "")
			}
		}
		if stepRow.Status == "completed" {
			if missionStepLedgerAnchored(stepRow) {
				doc["evidence_basis"] = "ledger_jobs"
				doc["spend_basis"] = "ledger_jobs"
				if _, ok := doc["measured_spend_usd"]; !ok || doc["measured_spend_usd"] == nil {
					doc["measured_spend_usd"] = 0.0
				}
			} else if doc["evidence_basis"] == nil || doc["evidence_basis"] == "" || doc["evidence_basis"] == "none" {
				doc["evidence_basis"] = "in_process"
				if doc["spend_basis"] == nil || doc["spend_basis"] == "unstarted" {
					doc["spend_basis"] = "in_process"
				}
			}
		}
		doc["checkpoint"] = row.Checkpoint
		doc["status"] = row.Status
		if err := s.saveMissionDoc(*row, doc); err != nil {
			WriteAPIError(w, "internal", "failed to update mission state after step", nil)
			return
		}
		s.emitMissionEvent(mid, sessionID, "mission_step_recorded", map[string]any{
			"step_id": stepID, "step_index": nextIdx, "status": stepRow.Status, "summary": stepRow.Summary, "job_id": stepRow.JobID,
		})
		respBody := map[string]any{"ok": true, "mission_id": mid, "step": stepRow, "checkpoint": nextIdx}
		if idem != nil && idem.active {
			s.idemFinishJSON(w, idem, http.StatusOK, respBody)
			return
		}
		writeJSON(w, http.StatusOK, respBody)

	default:
		WriteAPIError(w, "not_found", fmt.Sprintf("unknown mission action %q", action), nil)
	}
}

func (s *Server) buildServerMissionReport(
	row *ledger.MissionRow,
	sessionID string,
	mid string,
	steps []ledger.MissionStepRow,
	terminalStatus string,
) (map[string]any, int) {
	measuredSteps := 0
	ledgerAnchoredSteps := 0
	inProcessSteps := 0
	for _, st := range steps {
		if stepHasMeasuredEvidence(st) {
			measuredSteps++
			if missionStepLedgerAnchored(st) {
				ledgerAnchoredSteps++
			} else {
				inProcessSteps++
			}
		}
	}
	// C-15: a structure the console can render without dumping raw JSON.
	outcomes := map[string]int{}
	perStep := make([]map[string]any, 0, len(steps))
	for _, st := range steps {
		outcomes[st.Status]++
		entry := map[string]any{
			"index":           st.StepIndex,
			"action":          st.Action,
			"status":          st.Status,
			"summary":         st.Summary,
			"measured":        stepHasMeasuredEvidence(st),
			"ledger_anchored": missionStepLedgerAnchored(st),
		}
		if st.JobID != "" {
			entry["job_id"] = st.JobID
		}
		if st.Reason != "" {
			entry["reason"] = st.Reason
		}
		perStep = append(perStep, entry)
	}
	jobIDs := make([]string, 0, measuredSteps)
	stepDigests := make([]string, 0, measuredSteps)
	for _, st := range steps {
		if !stepHasMeasuredEvidence(st) {
			continue
		}
		if strings.TrimSpace(st.JobID) != "" {
			jobIDs = append(jobIDs, strings.TrimSpace(st.JobID))
		}
		if len(st.Evidence) > 0 {
			sum := kcrypto.HashSHA256(st.Evidence)
			stepDigests = append(stepDigests, hex.EncodeToString(sum[:]))
		}
	}
	rep := map[string]any{
		"summary": map[string]any{
			"per_step": perStep,
			"outcomes": outcomes,
			"metrics": map[string]any{
				"step_count":         len(steps),
				"measured_steps":     measuredSteps,
				"measured_spend_usd": float64(row.MeasuredSpendMicro) / 1e6,
			},
			"verification": map[string]any{
				"measured_steps":        measuredSteps,
				"ledger_anchored_steps": ledgerAnchoredSteps,
				"in_process_steps":      inProcessSteps,
				"evidence_basis":        missionEvidenceBasis(ledgerAnchoredSteps, inProcessSteps),
			},
		},
		"mission_id":         mid,
		"session_id":         sessionID,
		"objective":          row.Objective,
		"domain":             row.Domain,
		"status":             terminalStatus,
		"novelty_class":      row.NoveltyClass,
		"steps":              len(steps),
		"measured_steps":     measuredSteps,
		"measured_spend_usd": float64(row.MeasuredSpendMicro) / 1e6,
		"job_ids":            jobIDs,
		"step_digests":       stepDigests,
		"evidence_basis":     missionEvidenceBasis(ledgerAnchoredSteps, inProcessSteps),
		"oversight": map[string]any{
			"approvals_required": row.ApprovalsRequired,
			"approvals_granted":  row.ApprovalsGranted,
			"human_minutes":      row.HumanMinutes,
			"measured":           row.ApprovalsGranted > 0 || row.HumanMinutes > 0,
		},
	}
	if measuredSteps == 0 {
		rep["verification_status"] = "unverified_empty"
		rep["signed"] = false
	} else {
		rep["verification_status"] = "measured"
		s.signMissionReport(rep)
	}
	return rep, measuredSteps
}

// mergeMissionDefaultSpec merges any structured mission-level `doc["spec"]`
// into a step's payload without overwriting caller-supplied fields.
func mergeMissionDefaultSpec(doc map[string]any, payload map[string]any) map[string]any {
	out := make(map[string]any, len(payload)+4)
	if doc != nil {
		if defSpec, ok := doc["spec"].(map[string]any); ok {
			for k, v := range defSpec {
				out[k] = v
			}
		}
	}
	for k, v := range payload {
		out[k] = v
	}
	return out
}

func (s *Server) executeSingleMissionStep(
	ctx context.Context,
	sessionID string,
	mid string,
	row *ledger.MissionRow,
	doc map[string]any,
	stepAction string,
	payload map[string]any,
) (ledger.MissionStepRow, error) {
	policy, _, polErr := s.loadAutonomyPolicyStrict(sessionID)
	if polErr != nil {
		return ledger.MissionStepRow{}, fmt.Errorf("autonomy policy is unreadable (fail-closed): %w", polErr)
	}
	if ov := s.missionOversight(sessionID, row, doc, policy); !ov.Allowed {
		if ov.Action == "require_checkpoint" {
			doc["oversight_last_checkpoint"] = float64(row.Checkpoint)
			_ = s.saveMissionDoc(*row, doc)
		}
		return ledger.MissionStepRow{}, fmt.Errorf("oversight %s: %s", ov.Action, ov.Reason)
	}
	if approvedCP, ok := doc["approved_checkpoint"].(float64); ok && int(approvedCP) == row.Checkpoint {
		delete(doc, "approved_checkpoint")
		_ = s.saveMissionDoc(*row, doc)
	}
	nextIdx := row.Checkpoint + 1
	stepID := fmt.Sprintf("stp_%s_%d", mid, nextIdx)
	startedAt := time.Now().UTC().Format(time.RFC3339)

	if s.ledger != nil && row.LeaseOwner != "" {
		_, _ = s.ledger.RenewMissionLease(sessionID, mid, row.LeaseOwner, 5*time.Minute)
		row.LeaseUntil = time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339)
	}
	if payload == nil {
		payload = map[string]any{}
	}
	stepRow := ledger.MissionStepRow{
		StepID:    stepID,
		MissionID: mid,
		StepIndex: nextIdx,
		Action:    stepAction,
		Status:    "running",
		Summary:   fmt.Sprintf("Server-orchestrated %s step #%d", stepAction, nextIdx),
		StartedAt: startedAt,
	}
	persistedRunning := false
	if s.ledger != nil {
		if err := s.ledger.AppendMissionStep(stepRow); err != nil {
			return stepRow, fmt.Errorf("failed to persist running mission step: %w", err)
		}
		persistedRunning = true
	}

	if row.Domain == "paper" {
		paperOut := s.runPaperMissionStep(ctx, sessionID, mid, nextIdx, doc, payload)
		stepRow.Status = paperOut.Status
		stepRow.Summary = paperOut.Summary
		stepRow.Reason = paperOut.Reason
		stepRow.JobID = paperOut.JobID
		if paperOut.Evidence != nil {
			stepRow.Evidence, _ = json.Marshal(paperOut.Evidence)
		}
		if paperOut.Blame != nil {
			stepRow.Blame, _ = json.Marshal(paperOut.Blame)
		}
		if paperOut.FoldedCard != nil {
			stepRow.FoldedCard, _ = json.Marshal(paperOut.FoldedCard)
		}
	} else if anchored, handled := s.runMissionExperimentJob(ctx, sessionID, mid, row.Objective, row.TenantID, row.Domain, nextIdx, payload); handled {
		stepRow.Status = anchored.Status
		if anchored.Summary != "" {
			stepRow.Summary = anchored.Summary
		}
		stepRow.Reason = anchored.Reason
		stepRow.JobID = anchored.JobID
		if anchored.Evidence != nil {
			stepRow.Evidence, _ = json.Marshal(anchored.Evidence)
		}
		if anchored.Blame != nil {
			stepRow.Blame, _ = json.Marshal(anchored.Blame)
		}
		if anchored.FoldedCard != nil {
			stepRow.FoldedCard, _ = json.Marshal(anchored.FoldedCard)
		}
	} else if client := s.bridgeClient(); client != nil {
		specRaw, _ := json.Marshal(map[string]any{
			"kind":       "mission_step",
			"mission_id": mid,
			"domain":     row.Domain,
			"action":     stepAction,
			"objective":  row.Objective,
			"step_index": nextIdx,
			"tenant_id":  row.TenantID,
			"payload":    payload,
		})
		bctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		resp, berr := client.RunExperiment(bctx, &pb.ExperimentRequest{
			SpecJson:  string(specRaw),
			SessionId: sessionID,
		})
		cancel()
		if berr != nil {
			stepRow.Status = "failed"
			stepRow.Reason = berr.Error()
		} else if resp != nil && !resp.Ok {
			stepRow.Status = "failed"
			stepRow.Reason = resp.ErrorMessage
		} else if resp != nil && resp.ResultJson != "" {
			var bridgeResult map[string]any
			_ = json.Unmarshal([]byte(resp.ResultJson), &bridgeResult)
			if st, _ := bridgeResult["status"].(string); st != "" {
				stepRow.Status = st
			}
			if sum, _ := bridgeResult["summary"].(string); sum != "" {
				stepRow.Summary = sum
			}
			if rsn, _ := bridgeResult["reason"].(string); rsn != "" {
				stepRow.Reason = rsn
			}
			if jid, _ := bridgeResult["job_id"].(string); strings.TrimSpace(jid) != "" {
				stepRow.JobID = strings.TrimSpace(jid)
			}
			if bl, ok := bridgeResult["blame"]; ok {
				stepRow.Blame, _ = json.Marshal(bl)
			}
			if ev, ok := bridgeResult["evidence"]; ok {
				stepRow.Evidence, _ = json.Marshal(ev)
			}
			if fc, ok := bridgeResult["folded_card"]; ok {
				stepRow.FoldedCard, _ = json.Marshal(fc)
			}
		} else {
			stepRow.Status = "blocked"
			stepRow.Reason = "bridge returned empty result without measured evidence"
		}
	} else {
		stepRow.Status = "blocked"
		stepRow.Reason = "Python bridge unavailable — real domain execution required"
		stepRow.Evidence = json.RawMessage(`{"measured":false,"reason":"bridge_unavailable"}`)
	}

	if stepRow.Status == "completed" && !stepHasMeasuredEvidence(stepRow) {
		stepRow.Status = "blocked"
		if stepRow.Reason == "" {
			stepRow.Reason = "refused to mark step completed without measured evidence or job_id"
		}
	}
	stepRow.EndedAt = time.Now().UTC().Format(time.RFC3339)

	if s.ledger != nil {
		if persistedRunning {
			if err := s.ledger.UpdateMissionStep(stepRow); err != nil {
				return stepRow, fmt.Errorf("failed to settle mission step: %w", err)
			}
		} else if err := s.ledger.AppendMissionStep(stepRow); err != nil {
			return stepRow, fmt.Errorf("failed to persist mission step: %w", err)
		}
		_ = s.ledger.SaveMissionCheckpoint(ledger.MissionCheckpointRow{
			CheckpointID: fmt.Sprintf("cp_%s_%d", mid, nextIdx),
			MissionID:    mid,
			StepIndex:    nextIdx,
			BranchLabel:  "main",
			State:        stepRow.FoldedCard,
		})
	}
	row.Checkpoint = nextIdx
	if usd, ok := s.missionStepActualUSD(stepRow.JobID); ok && usd > 0 {
		row.MeasuredSpendMicro += int64(math.Round(usd * 1e6))
		doc["measured_spend_usd"] = float64(row.MeasuredSpendMicro) / 1e6
	}
	if stepRow.Status == "blocked" {
		row.Status = "blocked"
		row.LeaseOwner = ""
		row.LeaseUntil = ""
		doc["blocker"] = stepRow.Reason
		if s.ledger != nil {
			_ = s.ledger.ReleaseMissionLease(sessionID, mid, "")
		}
	}
	if stepRow.Status == "completed" {
		if missionStepLedgerAnchored(stepRow) {
			doc["evidence_basis"] = "ledger_jobs"
			doc["spend_basis"] = "ledger_jobs"
			if _, ok := doc["measured_spend_usd"]; !ok || doc["measured_spend_usd"] == nil {
				doc["measured_spend_usd"] = 0.0
			}
		} else if doc["evidence_basis"] == nil || doc["evidence_basis"] == "" || doc["evidence_basis"] == "none" {
			doc["evidence_basis"] = "in_process"
		}
	}
	doc["checkpoint"] = row.Checkpoint
	doc["status"] = row.Status
	if err := s.saveMissionDoc(*row, doc); err != nil {
		return stepRow, fmt.Errorf("failed to update mission state after step: %w", err)
	}
	s.emitMissionEvent(mid, sessionID, "mission_step_recorded", map[string]any{
		"step_id": stepID, "step_index": nextIdx, "status": stepRow.Status, "summary": stepRow.Summary, "job_id": stepRow.JobID,
	})
	return stepRow, nil
}

// missionBudgetExceeded reports whether a step's estimate would pass the
// committed mission budget. Zero committed means unbudgeted (session rail only).
func (s *Server) missionBudgetExceeded(row *ledger.MissionRow, payload map[string]any) (bool, float64, float64) {
	if row == nil || row.BudgetCommittedMicro <= 0 {
		return false, 0, 0
	}
	estimate := 0.0
	for _, key := range []string{"budget_usd", "max_cost_usd", "estimated_cost_usd"} {
		if v, ok := payload[key].(float64); ok && v > 0 {
			estimate = v
			break
		}
	}
	spent := float64(row.MeasuredSpendMicro) / 1e6
	committed := float64(row.BudgetCommittedMicro) / 1e6
	return spent+estimate > committed, spent, committed
}

// missionStepActualUSD reads settled spend from a job result (both top-level
// and nested result shapes), returning ok=false when unreadable/unknown.
func (s *Server) missionStepActualUSD(jobID string) (float64, bool) {
	if s.jobRunner == nil || strings.TrimSpace(jobID) == "" {
		return 0, false
	}
	job, err := s.jobRunner.GetJob(jobID)
	if err != nil || job == nil || strings.TrimSpace(string(job.ResultJSON)) == "" {
		return 0, false
	}
	var payload struct {
		ActualUSD *float64 `json:"actual_usd"`
		Result    struct {
			ActualUSD *float64 `json:"actual_usd"`
		} `json:"result"`
	}
	if json.Unmarshal([]byte(job.ResultJSON), &payload) != nil {
		return 0, false
	}
	if payload.ActualUSD != nil && !math.IsNaN(*payload.ActualUSD) && !math.IsInf(*payload.ActualUSD, 0) && *payload.ActualUSD >= 0 {
		return *payload.ActualUSD, true
	}
	if payload.Result.ActualUSD != nil && !math.IsNaN(*payload.Result.ActualUSD) && !math.IsInf(*payload.Result.ActualUSD, 0) && *payload.Result.ActualUSD >= 0 {
		return *payload.Result.ActualUSD, true
	}
	return 0, false
}
