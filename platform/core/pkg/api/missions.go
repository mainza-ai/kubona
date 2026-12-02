package api

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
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
	// Dual-use screening patterns (MIS-07): unconditional refusal for explicit
	// CBRN weapon synthesis / offensive exploits; high-risk approval gate for
	// dual-use bio/chem/cyber keywords.
	prohibitedDualUseRe = regexp.MustCompile(`(?i)\b(bioweapon|chemical\s+weapon|nerve\s+agent|sarin|vx\s+agent|novichok|anthrax\s+weapon|weaponize\s+pathogen|uranium\s+enrichment|zero-day\s+exploit|ransomware\s+payload)\b`)
	highRiskDualUseRe   = regexp.MustCompile(`(?i)\b(gain[- ]of[- ]function|pathogen\s+enhancement|toxic\s+precursor|radiological|exploit\s+chain|human[- ]subjects)\b`)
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
	default:
		return "", false
	}
}

// screenMissionDualUse returns ("prohibited" | "high" | "low", reason).
func screenMissionDualUse(objective string, doc map[string]any) (string, string) {
	parts := []string{objective}
	if spec, ok := doc["spec"]; ok && spec != nil {
		if raw, err := json.Marshal(spec); err == nil {
			parts = append(parts, string(raw))
		}
	}
	joined := strings.Join(parts, " ")
	if m := prohibitedDualUseRe.FindString(joined); m != "" {
		return "prohibited", fmt.Sprintf("mission objective matched prohibited dual-use term %q; refused fail-closed", m)
	}
	if m := highRiskDualUseRe.FindString(joined); m != "" {
		return "high", fmt.Sprintf("mission matched high-risk dual-use screen %q; requires explicit human approval", m)
	}
	return "low", ""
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
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return errors.New("forged or malformed mission report signature_hex")
	}
	pubBytes, err := hex.DecodeString(strings.TrimSpace(pubHex))
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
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
		case "signed", "signature_hex", "signer_pubkey_hex", "report_sha256", "signature_error", "signature_verified":
			continue
		default:
			stripped[k] = v
		}
	}
	material, err := json.Marshal(stripped)
	if err != nil {
		return errors.New("failed to canonicalize mission report")
	}
	if wantHash, _ := rep["report_sha256"].(string); strings.TrimSpace(wantHash) != "" {
		sum := sha256.Sum256(material)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), strings.TrimSpace(wantHash)) {
			return errors.New("mission report_sha256 mismatch")
		}
	}
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), material, sigBytes) {
		return errors.New("mission report Ed25519 signature verification failed")
	}
	return nil
}

func (s *Server) signMissionReport(rep map[string]any) {
	if s.signerPrivKey == nil || rep == nil {
		return
	}
	stripped := make(map[string]any, len(rep))
	for k, v := range rep {
		switch k {
		case "signed", "signature_hex", "signer_pubkey_hex", "report_sha256", "signature_error", "signature_verified":
			continue
		default:
			stripped[k] = v
		}
	}
	material, err := json.Marshal(stripped)
	if err != nil {
		return
	}
	sum := sha256.Sum256(material)
	sig := ed25519.Sign(s.signerPrivKey, material)
	pub := s.signerPrivKey.Public().(ed25519.PublicKey)
	rep["report_sha256"] = hex.EncodeToString(sum[:])
	rep["signer_pubkey_hex"] = hex.EncodeToString(pub)
	rep["signature_hex"] = hex.EncodeToString(sig)
	rep["signed"] = true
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
	if len(steps) > 0 {
		outSteps := make([]map[string]any, 0, len(steps))
		for _, st := range steps {
			var blame, ev, card any
			_ = json.Unmarshal(st.Blame, &blame)
			_ = json.Unmarshal(st.Evidence, &ev)
			_ = json.Unmarshal(st.FoldedCard, &card)
			outSteps = append(outSteps, map[string]any{
				"step_id":     st.StepID,
				"index":       st.StepIndex,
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
//   GET  /api/sessions/{sid}/missions
//   POST /api/sessions/{sid}/missions
//   GET  /api/sessions/{sid}/missions/{mid}
//   POST /api/sessions/{sid}/missions/{mid}/{start|pause|resume|stop|approve|step|checkpoint}
//   GET  /api/sessions/{sid}/missions/{mid}/{events|report}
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
		if strings.TrimSpace(obj) == "" {
			WriteAPIError(w, "bad_request", "mission objective is required", nil)
			return
		}
		rawDom, _ := m["domain"].(string)
		dom, ok := canonicalMissionDomain(rawDom)
		if !ok {
			WriteAPIError(w, "bad_request", "invalid mission domain (use experiment, qec, math, advantage, or ml)", nil)
			return
		}
		m["domain"] = dom

		status, _ := m["status"].(string)
		if strings.TrimSpace(status) == "" {
			status = "draft"
		}
		if !validStatuses[strings.TrimSpace(status)] {
			WriteAPIError(w, "bad_request", "invalid mission status", nil)
			return
		}
		m["status"] = status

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

		if err := verifyMissionReportSignature(m); err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}

		// Preserve existing counters/timestamps if updating an existing mission.
		var row ledger.MissionRow
		if existing, _, lerr := s.loadMissionDoc(sessionID, mid); lerr == nil && existing != nil {
			row = *existing
		} else {
			row = ledger.MissionRow{MissionID: mid, SessionID: sessionID, TenantID: tenantID}
		}
		row.Objective = strings.TrimSpace(obj)
		row.Domain = dom
		row.Status = status
		row.NoveltyClass = novelty
		row.RiskLevel = riskLevel
		if bc, ok := m["budget_committed_usd"].(float64); ok && bc >= 0 {
			row.BudgetCommittedMicro = int64(bc * 1e6)
		}
		if ms, ok := m["measured_spend_usd"].(float64); ok && ms >= 0 {
			row.MeasuredSpendMicro = int64(ms * 1e6)
		}
		if err := s.saveMissionDoc(row, m); err != nil {
			WriteAPIError(w, "internal", "mission store failed", nil)
			return
		}
		s.emitMissionEvent(mid, sessionID, "mission_saved", map[string]any{
			"status": status, "domain": dom, "novelty_class": novelty, "risk_level": riskLevel,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "mission_id": mid, "domain": dom, "novelty_class": novelty, "risk_level": riskLevel,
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
		events, err := s.ledger.ListMissionEvents(mid, sinceSeq, 200)
		if err != nil {
			WriteAPIError(w, "internal", "mission events query failed", nil)
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			flusher, _ := w.(http.Flusher)
			for _, ev := range events {
				raw, _ := json.Marshal(ev)
				fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.EventType, string(raw))
			}
			if flusher != nil {
				flusher.Flush()
			}
			return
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
		writeJSON(w, http.StatusOK, map[string]any{
			"mission_id":  mid,
			"status":      row.Status,
			"report":      rep,
			"steps":       steps,
			"checkpoints": cps,
		})

	case "start":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "start supports POST", nil)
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
		owner := fmt.Sprintf("kubonad-pid-%d", os.Getpid())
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
		var body struct {
			CheckpointID string `json:"checkpoint_id"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body)
		owner := fmt.Sprintf("kubonad-pid-%d", os.Getpid())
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
		row.Status = "aborted"
		row.LeaseOwner = ""
		row.LeaseUntil = ""
		doc["status"] = "aborted"
		rep, _ := doc["report"].(map[string]any)
		if rep == nil {
			rep = map[string]any{}
		}
		rep["objective"] = row.Objective
		rep["domain"] = row.Domain
		rep["status"] = "aborted"
		rep["novelty_class"] = row.NoveltyClass
		rep["oversight"] = map[string]any{
			"approvals_required": row.ApprovalsRequired,
			"approvals_granted":  row.ApprovalsGranted,
			"human_minutes":      row.HumanMinutes,
			"measured":           row.ApprovalsGranted > 0 || row.HumanMinutes > 0,
		}
		s.signMissionReport(rep)
		doc["report"] = rep
		if s.ledger != nil {
			_ = s.ledger.ReleaseMissionLease(sessionID, mid, "")
		}
		if err := s.saveMissionDoc(*row, doc); err != nil {
			WriteAPIError(w, "internal", "mission stop failed", nil)
			return
		}
		s.emitMissionEvent(mid, sessionID, "mission_aborted", map[string]any{"signed": rep["signed"]})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mission_id": mid, "status": "aborted", "report": rep})

	case "approve":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "approve supports POST", nil)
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
			doc["blocker"] = "oversight fatigue ceiling reached (>45 min or >12 approvals); mission paused for operator review"
		} else {
			row.Status = "running"
			delete(doc, "blocker")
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
		})

	case "checkpoint":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "checkpoint supports POST", nil)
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
		var body struct {
			Action  string         `json:"action"`
			Payload map[string]any `json:"payload"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&body)
		stepAction := strings.TrimSpace(body.Action)
		if stepAction == "" {
			stepAction = row.Domain
		}
		nextIdx := row.Checkpoint + 1
		stepID := fmt.Sprintf("stp_%s_%d", mid, nextIdx)
		startedAt := time.Now().UTC().Format(time.RFC3339)

		stepRow := ledger.MissionStepRow{
			StepID:    stepID,
			MissionID: mid,
			StepIndex: nextIdx,
			Action:    stepAction,
			Status:    "completed",
			Summary:   fmt.Sprintf("Server-orchestrated %s step #%d", stepAction, nextIdx),
			StartedAt: startedAt,
			EndedAt:   time.Now().UTC().Format(time.RFC3339),
		}

		// Execute via bridge mission_step worker when connected; otherwise fold payload directly.
		var bridgeResult map[string]any
		if client := s.bridgeClient(); client != nil {
			specRaw, _ := json.Marshal(map[string]any{
				"kind":       "mission_step",
				"mission_id": mid,
				"domain":     row.Domain,
				"action":     stepAction,
				"objective":  row.Objective,
				"step_index": nextIdx,
				"payload":    body.Payload,
			})
			ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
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
				if bl, ok := bridgeResult["blame"]; ok {
					stepRow.Blame, _ = json.Marshal(bl)
				}
				if ev, ok := bridgeResult["evidence"]; ok {
					stepRow.Evidence, _ = json.Marshal(ev)
				}
				if fc, ok := bridgeResult["folded_card"]; ok {
					stepRow.FoldedCard, _ = json.Marshal(fc)
				}
			}
		} else {
			card, _ := json.Marshal(map[string]any{
				"folded":     true,
				"step_index": nextIdx,
				"domain":     row.Domain,
				"summary":    stepRow.Summary,
			})
			stepRow.FoldedCard = card
		}
		stepRow.EndedAt = time.Now().UTC().Format(time.RFC3339)

		row.Checkpoint = nextIdx
		if stepRow.Status == "blocked" {
			row.Status = "blocked"
			doc["blocker"] = stepRow.Reason
		}
		doc["checkpoint"] = row.Checkpoint
		doc["status"] = row.Status
		if s.ledger != nil {
			_ = s.ledger.AppendMissionStep(stepRow)
			_ = s.ledger.SaveMissionCheckpoint(ledger.MissionCheckpointRow{
				CheckpointID: fmt.Sprintf("cp_%s_%d", mid, nextIdx),
				MissionID:    mid,
				StepIndex:    nextIdx,
				BranchLabel:  "main",
				State:        stepRow.FoldedCard,
			})
		}
		_ = s.saveMissionDoc(*row, doc)
		s.emitMissionEvent(mid, sessionID, "mission_step_recorded", map[string]any{
			"step_id": stepID, "step_index": nextIdx, "status": stepRow.Status, "summary": stepRow.Summary,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mission_id": mid, "step": stepRow, "checkpoint": nextIdx})

	default:
		WriteAPIError(w, "not_found", fmt.Sprintf("unknown mission action %q", action), nil)
	}
}
