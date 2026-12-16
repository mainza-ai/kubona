package api_test

// C-14 acceptance: Paperena/venue/rebuttal are live routes, the publication
// gate is non-compensatory, and a high-value/low-validity manuscript is blocked.

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestManuscriptPaperenaVenueAndRebuttalRoutes(t *testing.T) {
	srv, cleanup := setupManuscriptServer(t, nil)
	defer cleanup()
	sid := createSession(t, srv, "default")

	ms := &ledger.Manuscript{
		ID: "ms_p6", SessionID: sid, TenantID: "default",
		Title: "A high-value but unverified claim", Abstract: "Novel and important.",
		State: ledger.ManuscriptStateDraft, ContentHash: "hash_p6",
		ReviewJSON: `{"recommendation":"ACCEPT","mean_score":4.8}`,
		Sections: []ledger.ManuscriptSection{{
			Slug: "results", Title: "Results", LaTeX: "The claim is stated without verification.",
		}},
	}
	if err := srv.Ledger().CreateManuscript(ms); err != nil {
		t.Fatalf("create manuscript: %v", err)
	}

	w := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/manuscripts/ms_p6/paperena", "op-token", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("paperena = %d: %s", w.Code, w.Body.String())
	}
	var paperena struct {
		Verdict struct {
			Valid    bool    `json:"valid"`
			Decision string  `json:"decision"`
			Value    float64 `json:"value_score"`
		} `json:"verdict"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &paperena); err != nil {
		t.Fatalf("paperena decode: %v", err)
	}
	if paperena.Verdict.Valid || paperena.Verdict.Decision != "reject_invalid" {
		t.Fatalf("high-value/unverified manuscript passed: %+v", paperena.Verdict)
	}
	if paperena.Verdict.Value < 0.9 {
		t.Fatalf("value axis did not read the review score: %+v", paperena.Verdict)
	}

	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/ms_p6/venue-readiness", "op-token", map[string]any{
		"venue_id": "prx_quantum", "page_count": 8,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("venue = %d: %s", w.Code, w.Body.String())
	}
	var venue struct {
		Report struct {
			Ready    bool     `json:"ready"`
			Blockers []string `json:"blockers"`
		} `json:"report"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &venue); err != nil || venue.Report.Ready || len(venue.Report.Blockers) == 0 {
		t.Fatalf("venue readiness = %s (err %v)", w.Body.String(), err)
	}

	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/ms_p6/rebuttal", "op-token", map[string]any{
		"tasks": []any{map[string]any{
			"task_id": "t1", "critique_id": "R1", "action_kind": "rebut_premise_error",
			"premise_valid": false, "priority": "high",
			"instruction": "clarify the cited value", "target_section": "Results",
		}},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("rebuttal = %d: %s", w.Code, w.Body.String())
	}
	var rebuttal struct {
		Count   int `json:"count"`
		Entries []struct {
			Category string `json:"category"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &rebuttal); err != nil || rebuttal.Count != 1 ||
		rebuttal.Entries[0].Category != "factual_rebuttal" {
		t.Fatalf("rebuttal = %s (err %v)", w.Body.String(), err)
	}

	// Sign the manuscript so the refusal is the Paperena axis, not signoff order.
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	expiry := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	payload := "kubona:manuscript_signoff:v1:" + sid + ":ms_p6:hash_p6:" + expiry
	if err := srv.Ledger().SetManuscriptSignoff(sid, "ms_p6", ledger.ManuscriptSignoff{
		SessionID: sid, TenantID: "default", SignerPubKey: hex.EncodeToString(pub),
		Signature:   hex.EncodeToString(kcrypto.Ed25519Sign(priv, []byte(payload))),
		ContentHash: "hash_p6", Expiry: expiry, SignedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("signoff: %v", err)
	}
	if err := srv.Ledger().SetManuscriptState(sid, "ms_p6", ledger.ManuscriptStateSigned); err != nil {
		t.Fatalf("signed state: %v", err)
	}

	// Deposit is refused at the Paperena axis even though the review says ACCEPT.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts/ms_p6/deposit", "op-token", map[string]any{})
	if w.Code == http.StatusOK {
		t.Fatalf("deposit of an invalid manuscript succeeded: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "validity") && !containsCode(w.Body.Bytes(), "paperena_invalid") {
		t.Fatalf("deposit refusal = %s, want the non-compensatory validity refusal", w.Body.String())
	}
}

func containsCode(raw []byte, code string) bool {
	var body struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return false
	}
	return body.Code == code
}
