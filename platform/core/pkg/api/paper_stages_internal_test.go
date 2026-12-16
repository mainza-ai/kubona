package api

// C-02 acceptance: the paper mission must execute each publication rail and
// append a durable artifact per stage, and must fail closed when a stage has no
// input. The test drives the real stage function against a real SQLite ledger.

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
)

func newPaperStageServer(t *testing.T) (*Server, string, *ledger.Ledger, func()) {
	t.Helper()
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	dbPath := filepath.Join(t.TempDir(), "paper_stages.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	jr.Start()
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	srv := NewServer(l, sm, jr, sup, wd)
	sess, err := sm.CreateSession("paper mission", 0, "default")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	return srv, sess.ID, l, func() {
		jr.Stop()
		l.Close()
		_ = os.Remove(dbPath)
	}
}

func runStage(t *testing.T, srv *Server, sid string, stage string, doc, payload map[string]any) *missionJobOutcome {
	t.Helper()
	if payload == nil {
		payload = map[string]any{}
	}
	payload["stage"] = stage
	idx := 1
	for i, st := range paperMissionStages {
		if st == stage {
			idx = i + 1
			break
		}
	}
	out := srv.runPaperMissionStep(context.Background(), sid, "mis_paper_c02", idx, doc, payload)
	if out == nil {
		t.Fatalf("stage %d returned nil outcome", idx)
	}
	return out
}

func TestPaperMissionStagesExecuteRealRails(t *testing.T) {
	srv, sid, l, cleanup := newPaperStageServer(t)
	defer cleanup()
	doc := map[string]any{"objective": "Measure the H2 bond-dissociation curve with VQE and report chemical accuracy."}

	// triage
	out := runStage(t, srv, sid, "triage", doc, nil)
	if out.Status != "completed" {
		t.Fatalf("triage = %s: %s", out.Status, out.Reason)
	}

	// literature — citations are persisted into the session bibliography.
	out = runStage(t, srv, sid, "literature", doc, map[string]any{
		"citations": []any{
			map[string]any{"id": "arxiv:2401.00001", "title": "VQE for small molecules", "doi": "10.1000/x"},
		},
	})
	if out.Status != "completed" {
		t.Fatalf("literature = %s: %s", out.Status, out.Reason)
	}
	if entries, err := srv.listSessionBibliography(sid); err != nil || len(entries) != 1 {
		t.Fatalf("bibliography = %v (%v), want 1 saved entry", entries, err)
	}

	// hypothesize
	out = runStage(t, srv, sid, "hypothesize", doc, map[string]any{
		"hypothesis": map[string]any{
			"statement": "The H2 VQE energy is within 1.6 mHa of FCI.",
			"falsifier": "A measured delta above 1.6 mHa at the equilibrium bond length falsifies it.",
			"rationale": "Prior simulator runs approached chemical accuracy.",
		},
	})
	if out.Status != "completed" {
		t.Fatalf("hypothesize = %s: %s", out.Status, out.Reason)
	}
	if hyps, _ := l.ListHypotheses(sid, 10); len(hyps) != 1 {
		t.Fatalf("hypotheses = %d, want 1", len(hyps))
	}

	// preregister
	out = runStage(t, srv, sid, "preregister", doc, map[string]any{
		"preregistration": map[string]any{
			"plan_id": "plan_1",
			"spec":    map[string]any{"observable": "energy", "tolerance_mha": 1.6},
		},
	})
	if out.Status != "completed" {
		t.Fatalf("preregister = %s: %s", out.Status, out.Reason)
	}
	if preregs, _ := l.ListPreregistrations(sid, 10); len(preregs) != 1 {
		t.Fatalf("preregistrations = %d, want 1", len(preregs))
	}

	// execute — a settled job row is the rail artifact here.
	if _, err := l.DB().Exec(`INSERT INTO jobs (id, session_id, status, job_type, created_at, completed_at)
		VALUES ('job_c02', ?, 'completed', 'vqe', ?, ?)`, sid, time.Now().UTC(), time.Now().UTC()); err != nil {
		t.Fatalf("seed job: %v", err)
	}
	out = runStage(t, srv, sid, "execute", doc, nil)
	if out.Status != "completed" {
		t.Fatalf("execute = %s: %s", out.Status, out.Reason)
	}

	// A draft manuscript is the verify rail input.
	ms := &ledger.Manuscript{
		ID:          "ms_c02",
		SessionID:   sid,
		TenantID:    "default",
		Title:       "Measured H2 VQE",
		Abstract:    "We report a simulator measurement.",
		State:       ledger.ManuscriptStateDraft,
		ContentHash: "hash-reviewed",
		ReviewJSON:  `{"recommendation":"ACCEPT"}`,
		Sections: []ledger.ManuscriptSection{{
			Slug: "methods", Title: "Methods", LaTeX: "The VQE ansatz was executed on the local simulator.",
		}},
	}
	if err := l.CreateManuscript(ms); err != nil {
		t.Fatalf("create manuscript: %v", err)
	}

	// verify
	out = runStage(t, srv, sid, "verify", doc, nil)
	if out.Status != "completed" {
		t.Fatalf("verify = %s: %s", out.Status, out.Reason)
	}
	fresh, _ := l.GetManuscript(sid, ms.ID)
	if fresh == nil || fresh.VerificationJSON == "" {
		t.Fatal("verify did not persist a verification report")
	}

	// compose — pre-built artifacts stand in for the bridge build.
	if err := l.ReplaceManuscriptArtifacts(sid, ms.ID, "build_c02", map[string][]byte{"main.pdf": []byte("%PDF-1.4 stub")}); err != nil {
		t.Fatalf("artifacts: %v", err)
	}
	out = runStage(t, srv, sid, "compose", doc, nil)
	if out.Status != "completed" {
		t.Fatalf("compose = %s: %s", out.Status, out.Reason)
	}

	// review — a review row bound to the reviewed content hash.
	if err := l.AddManuscriptReview(sid, ms.ID, ledger.ManuscriptReviewRecord{
		ID: "rev_c02", Reviewer: "reviewer", Recommendation: "ACCEPT",
		Acceptable: true, ContentHash: "hash-reviewed", CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("add review: %v", err)
	}
	out = runStage(t, srv, sid, "review", doc, nil)
	if out.Status != "completed" {
		t.Fatalf("review = %s: %s", out.Status, out.Reason)
	}

	// revise — the revised draft must carry a different content hash.
	if _, err := l.DB().Exec(`UPDATE manuscripts SET state = 'draft' WHERE session_id = ? AND id = ?`, sid, ms.ID); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	revised := &ledger.Manuscript{
		ID: ms.ID, SessionID: sid, TenantID: "default",
		Title:       "Measured H2 VQE (revised)",
		Abstract:    "We report a simulator measurement with reviewer corrections.",
		State:       ledger.ManuscriptStateDraft,
		ContentHash: "hash-revised",
		ReviewJSON:  `{"recommendation":"ACCEPT"}`,
		Sections: []ledger.ManuscriptSection{{
			Slug: "methods", Title: "Methods", LaTeX: "The revised VQE ansatz was executed on the local simulator.",
		}},
	}
	if err := l.UpdateManuscriptDraft(revised); err != nil {
		t.Fatalf("update draft: %v", err)
	}
	if err := l.ReplaceManuscriptArtifacts(sid, ms.ID, "build_c02b", map[string][]byte{"main.pdf": []byte("%PDF-1.4 revised")}); err != nil {
		t.Fatalf("rebuilt artifacts: %v", err)
	}
	if err := l.SetManuscriptVerification(sid, ms.ID, `{"summary":{"status":"verified","blocking":0}}`); err != nil {
		t.Fatalf("verification reset: %v", err)
	}
	out = runStage(t, srv, sid, "revise", doc, nil)
	if out.Status != "completed" {
		t.Fatalf("revise = %s: %s", out.Status, out.Reason)
	}

	// signoff — the server's Ed25519 key signs the revised content hash.
	expiry := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	sig := kcrypto.Ed25519Sign(srv.signerPrivKey, canonicalManuscriptSignoffPayload(sid, ms.ID, "hash-revised", expiry))
	if err := l.SetManuscriptSignoff(sid, ms.ID, ledger.ManuscriptSignoff{
		SessionID: sid, TenantID: "default",
		SignerPubKey: hex.EncodeToString(srv.signerPubKey),
		Signature:    hex.EncodeToString(sig),
		ContentHash:  "hash-revised",
		Expiry:       expiry,
		SignedAt:     time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("signoff: %v", err)
	}
	if err := l.SetManuscriptState(sid, ms.ID, ledger.ManuscriptStateSigned); err != nil {
		t.Fatalf("signed state: %v", err)
	}
	out = runStage(t, srv, sid, "signoff", doc, nil)
	if out.Status != "completed" {
		t.Fatalf("signoff = %s: %s", out.Status, out.Reason)
	}

	// deposit — staging is a rail artifact, never an inferred pass.
	if err := l.SetManuscriptState(sid, ms.ID, ledger.ManuscriptStateDepositReady); err != nil {
		t.Fatalf("deposit state: %v", err)
	}
	out = runStage(t, srv, sid, "deposit", doc, nil)
	if out.Status != "completed" {
		t.Fatalf("deposit = %s: %s", out.Status, out.Reason)
	}

	events, err := l.GetEventsByTypes(sid, []string{"paper_stage_completed"}, 50)
	if err != nil {
		t.Fatalf("stage events: %v", err)
	}
	if len(events) != len(paperMissionStages) {
		t.Fatalf("paper_stage_completed events = %d, want %d", len(events), len(paperMissionStages))
	}
	seen := map[string]bool{}
	for _, ev := range events {
		var payload struct {
			Stage    string         `json:"stage"`
			Artifact map[string]any `json:"artifact"`
		}
		if err := json.Unmarshal(ev.Payload, &payload); err != nil {
			t.Fatalf("stage event payload: %v", err)
		}
		if payload.Stage == "" || len(payload.Artifact) == 0 {
			t.Fatalf("stage event lacks stage/artifact: %+v", payload)
		}
		seen[payload.Stage] = true
	}
	for _, stage := range paperMissionStages {
		if !seen[stage] {
			t.Fatalf("no artifact event for stage %q", stage)
		}
	}
}

func TestPaperMissionTriageAndLiteratureFailClosed(t *testing.T) {
	srv, sid, _, cleanup := newPaperStageServer(t)
	defer cleanup()

	out := runStage(t, srv, sid, "triage", map[string]any{}, nil)
	if out.Status != "blocked" || out.Evidence["measured"] != false {
		t.Fatalf("triage without objective = %s measured=%v, want blocked/false", out.Status, out.Evidence["measured"])
	}

	doc := map[string]any{"objective": "A QEC memory study"}
	out = runStage(t, srv, sid, "literature", doc, nil)
	if out.Status != "blocked" {
		t.Fatalf("literature without inputs = %s, want blocked", out.Status)
	}
}
