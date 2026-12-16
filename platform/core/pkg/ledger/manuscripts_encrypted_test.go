package ledger_test

import (
	"encoding/json"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestManuscriptSensitiveTextEncryptedAtRestAndLegacyReadable(t *testing.T) {
	l := openManuscriptLedger(t)
	// Legacy plaintext manuscript written before a recipient is configured.
	legacy := draft("ms-legacy", "s-enc")
	legacy.Title = "Legacy plaintext title"
	if err := l.CreateManuscript(legacy); err != nil {
		t.Fatalf("legacy create: %v", err)
	}
	key, err := kcrypto.GenerateRecipientKey("ms-text-1")
	if err != nil {
		t.Fatal(err)
	}
	l.SetManuscriptArtifactRecipient(key)
	ms := draft("ms-enc", "s-enc")
	ms.Title = "CONFIDENTIAL_TITLE_ALPHA"
	ms.Abstract = "CONFIDENTIAL_ABSTRACT_BETA"
	ms.ReviewJSON = `{"recommendation":"CONFIDENTIAL_REVIEW_GAMMA"}`
	ms.CampaignJSON = `{"molecule":"CONFIDENTIAL_CAMPAIGN_DELTA"}`
	ms.EvidenceJSON = `{"_document_type":"article","note":"CONFIDENTIAL_EVIDENCE_EPSILON"}`
	ms.AuthorsJSON = `["CONFIDENTIAL_AUTHOR_ZETA"]`
	ms.FiguresJSON = `["CONFIDENTIAL_FIGURE_ETA"]`
	ms.FigureSHAJSON = `{"fig":"CONFIDENTIAL_FIGSHA_THETA"}`
	if err := l.CreateManuscript(ms); err != nil {
		t.Fatalf("create encrypted: %v", err)
	}
	ms.Sections[0].Title = "CONFIDENTIAL_SECTION_TITLE"
	ms.Sections[0].LaTeX = "CONFIDENTIAL_SECTION_LATEX"
	ms.Citations[0].Title = "CONFIDENTIAL_CITATION_TITLE"
	ms.Citations[0].Authors = "CONFIDENTIAL_CITATION_AUTHORS"
	ms.Citations[0].DOI = "10.9999/CONFIDENTIAL_DOI"
	// Draft was already reviewed? No - create inserted original values; replace
	// with the secret-bearing draft via reset+update is not needed: create a
	// second row with the secrets populated up front.
	ms2 := draft("ms-enc2", "s-enc")
	ms2.Title = "CONFIDENTIAL_TITLE_2"
	ms2.Sections[0] = ledger.ManuscriptSection{Slug: "sec", Title: "CONFIDENTIAL_SECTION_TITLE", LaTeX: "CONFIDENTIAL_SECTION_LATEX"}
	ms2.Citations[0] = ledger.ManuscriptCitation{Key: "c1", Title: "CONFIDENTIAL_CITATION_TITLE", Authors: "CONFIDENTIAL_CITATION_AUTHORS", DOI: "10.9999/CONFIDENTIAL_DOI"}
	if err := l.CreateManuscript(ms2); err != nil {
		t.Fatalf("create encrypted 2: %v", err)
	}
	if err := l.AddManuscriptReview("s-enc", "ms-enc2", ledger.ManuscriptReviewRecord{
		ID: "rev1", Reviewer: "CONFIDENTIAL_REVIEWER", Recommendation: "CONFIDENTIAL_RECOMMENDATION",
		EvidenceJSON: `{"note":"CONFIDENTIAL_REVIEW_EVIDENCE"}`, ContentHash: "hash-1",
	}); err != nil {
		t.Fatalf("review: %v", err)
	}
	if err := l.AddManuscriptAnnotation("s-enc", "ms-enc2", ledger.ManuscriptAnnotation{
		ID: "ann1", Author: "CONFIDENTIAL_ANNOTATOR", Anchor: "CONFIDENTIAL_ANCHOR", Body: "CONFIDENTIAL_ANNOTATION_BODY",
	}); err != nil {
		t.Fatalf("annotation: %v", err)
	}
	if err := l.SetManuscriptVerification("s-enc", "ms-enc2", `{"summary":{"status":"CONFIDENTIAL_VERIFICATION"}}`); err != nil {
		t.Fatalf("verification: %v", err)
	}
	if err := l.SetManuscriptReviewState("s-enc", "ms-enc2", `{"recommendation":"CONFIDENTIAL_REVIEW_STATE"}`); err != nil {
		t.Fatalf("review state: %v", err)
	}

	// Raw table contents must not leak any plaintext secret.
	queries := []struct {
		sql  string
		args []any
	}{
		{`SELECT title || abstract || review_json || campaign_json || evidence_json || authors_json || figures_json || figure_sha_json || verification_json FROM manuscripts WHERE id = ?`, []any{"ms-enc"}},
		{`SELECT title || abstract || review_json || campaign_json || evidence_json || authors_json || figures_json || figure_sha_json || verification_json FROM manuscripts WHERE id = ?`, []any{"ms-enc2"}},
		{`SELECT title || latex FROM manuscript_sections WHERE manuscript_id = ?`, []any{"ms-enc2"}},
		{`SELECT title || authors || doi FROM manuscript_citations WHERE manuscript_id = ?`, []any{"ms-enc2"}},
		{`SELECT reviewer || recommendation || evidence_json FROM manuscript_reviews WHERE manuscript_id = ?`, []any{"ms-enc2"}},
		{`SELECT author || anchor || body FROM manuscript_annotations WHERE manuscript_id = ?`, []any{"ms-enc2"}},
	}
	for _, q := range queries {
		var raw string
		if err := l.DB().QueryRow(q.sql, q.args...).Scan(&raw); err != nil {
			t.Fatalf("raw select: %v", err)
		}
		for _, secret := range []string{
			"CONFIDENTIAL_", "Legacy plaintext title",
		} {
			if strings.Contains(raw, secret) {
				t.Fatalf("raw stored value leaked %q: %s", secret, raw)
			}
		}
		if !strings.Contains(raw, ledger.ManuscriptTextFieldEnvelopePrefix) {
			t.Fatalf("expected encrypted field envelope prefix, got: %s", raw)
		}
	}

	got, err := l.GetManuscript("s-enc", "ms-enc")
	if err != nil {
		t.Fatalf("get encrypted: %v", err)
	}
	if got.Title != "CONFIDENTIAL_TITLE_ALPHA" || got.Abstract != "CONFIDENTIAL_ABSTRACT_BETA" ||
		!strings.Contains(got.ReviewJSON, "CONFIDENTIAL_REVIEW_GAMMA") ||
		!strings.Contains(got.CampaignJSON, "CONFIDENTIAL_CAMPAIGN_DELTA") ||
		!strings.Contains(got.EvidenceJSON, "CONFIDENTIAL_EVIDENCE_EPSILON") ||
		!strings.Contains(got.AuthorsJSON, "CONFIDENTIAL_AUTHOR_ZETA") ||
		!strings.Contains(got.FiguresJSON, "CONFIDENTIAL_FIGURE_ETA") ||
		!strings.Contains(got.FigureSHAJSON, "CONFIDENTIAL_FIGSHA_THETA") {
		t.Fatalf("decrypted manuscript mismatch: %+v", got)
	}
	got2, err := l.GetManuscript("s-enc", "ms-enc2")
	if err != nil {
		t.Fatalf("get encrypted 2: %v", err)
	}
	if got2.Sections[0].Title != "CONFIDENTIAL_SECTION_TITLE" || got2.Sections[0].LaTeX != "CONFIDENTIAL_SECTION_LATEX" ||
		got2.Citations[0].Title != "CONFIDENTIAL_CITATION_TITLE" || got2.Citations[0].Authors != "CONFIDENTIAL_CITATION_AUTHORS" ||
		got2.Citations[0].DOI != "10.9999/CONFIDENTIAL_DOI" {
		t.Fatalf("decrypted children mismatch: %+v", got2)
	}
	if !strings.Contains(got2.VerificationJSON, "CONFIDENTIAL_VERIFICATION") || !strings.Contains(got2.ReviewJSON, "CONFIDENTIAL_REVIEW_STATE") {
		t.Fatalf("decrypted report/review mismatch: %+v", got2)
	}
	reviews, err := l.ListManuscriptReviews("ms-enc2")
	if err != nil || len(reviews) != 1 || reviews[0].Reviewer != "CONFIDENTIAL_REVIEWER" ||
		reviews[0].Recommendation != "CONFIDENTIAL_RECOMMENDATION" || !strings.Contains(reviews[0].EvidenceJSON, "CONFIDENTIAL_REVIEW_EVIDENCE") {
		t.Fatalf("reviews = %+v (%v)", reviews, err)
	}
	anns, err := l.ListManuscriptAnnotations("s-enc", "ms-enc2")
	if err != nil || len(anns) != 1 || anns[0].Author != "CONFIDENTIAL_ANNOTATOR" ||
		anns[0].Anchor != "CONFIDENTIAL_ANCHOR" || anns[0].Body != "CONFIDENTIAL_ANNOTATION_BODY" {
		t.Fatalf("annotations = %+v (%v)", anns, err)
	}
	reports, err := l.ListManuscriptVerificationReports()
	if err != nil || len(reports) != 1 || !strings.Contains(reports[0], "CONFIDENTIAL_VERIFICATION") {
		t.Fatalf("verification reports = %+v (%v)", reports, err)
	}
	list, err := l.ListManuscripts("s-enc")
	if err != nil || len(list) != 3 {
		t.Fatalf("list = %+v (%v)", list, err)
	}
	found := false
	for _, item := range list {
		if item.ID == "ms-enc" && item.Title == "CONFIDENTIAL_TITLE_ALPHA" && item.DocumentType == "article" {
			found = true
		}
	}
	if !found {
		t.Fatalf("list did not decrypt summary/document type: %+v", list)
	}
	page, _, err := l.ListManuscriptsPage("s-enc", 10, 0)
	if err != nil || len(page) != 3 {
		t.Fatalf("page = %+v (%v)", page, err)
	}

	// Legacy plaintext remains readable with a recipient configured.
	legacyGot, err := l.GetManuscript("s-enc", "ms-legacy")
	if err != nil || legacyGot.Title != "Legacy plaintext title" {
		t.Fatalf("legacy read = %+v (%v)", legacyGot, err)
	}

	// Tamper AAD / ciphertext fails closed.
	var stored string
	if err := l.DB().QueryRow(`SELECT title FROM manuscripts WHERE id = ?`, "ms-enc").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	var env kcrypto.Envelope
	if err := json.Unmarshal([]byte(strings.TrimPrefix(stored, ledger.ManuscriptTextFieldEnvelopePrefix)), &env); err != nil {
		t.Fatal(err)
	}
	env.AAD["field"] = "abstract"
	tampered, _ := json.Marshal(&env)
	if _, err := l.DB().Exec(`UPDATE manuscripts SET title = ? WHERE id = ?`, ledger.ManuscriptTextFieldEnvelopePrefix+string(tampered), "ms-enc"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.GetManuscript("s-enc", "ms-enc"); err == nil || !strings.Contains(err.Error(), "AAD") {
		t.Fatalf("AAD tamper = %v, want refusal", err)
	}
	if _, err := l.DB().Exec(`UPDATE manuscripts SET title = ? WHERE id = ?`, stored, "ms-enc"); err != nil {
		t.Fatal(err)
	}
	other, err := kcrypto.GenerateRecipientKey("ms-text-other")
	if err != nil {
		t.Fatal(err)
	}
	l.SetManuscriptArtifactRecipient(other)
	if _, err := l.GetManuscript("s-enc", "ms-enc2"); err == nil {
		t.Fatal("wrong recipient key must refuse")
	}
	l.SetManuscriptArtifactRecipient(nil)
	if _, err := l.GetManuscript("s-enc", "ms-enc2"); err == nil {
		t.Fatal("missing recipient key must refuse encrypted metadata")
	}
}
