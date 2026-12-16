package ledger_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestManuscriptArtifactsEncryptAtRestWithHybridEnvelopeAndReadLegacy(t *testing.T) {
	l := openManuscriptLedger(t)
	if err := l.CreateManuscript(draft("ms-enc", "s-enc")); err != nil {
		t.Fatalf("create: %v", err)
	}
	// Legacy plaintext row written before a recipient is configured.
	if err := l.ReplaceManuscriptArtifacts("s-enc", "ms-enc", "build-legacy",
		map[string][]byte{"legacy.tex": []byte("legacy plaintext body")}); err != nil {
		t.Fatalf("legacy artifacts: %v", err)
	}
	plain := []byte("%PDF-1.7 confidential manuscript payload")
	key, err := kcrypto.GenerateRecipientKey("ms-artifacts-1")
	if err != nil {
		t.Fatal(err)
	}
	l.SetManuscriptArtifactRecipient(key)
	if err := l.ReplaceManuscriptArtifacts("s-enc", "ms-enc", "build-enc",
		map[string][]byte{"main.pdf": plain}); err != nil {
		t.Fatalf("encrypted artifacts: %v", err)
	}
	var stored []byte
	var encoding, kid string
	var plainSize int
	if err := l.DB().QueryRow(`SELECT content, encoding, kid, plain_size FROM manuscript_artifacts
		WHERE manuscript_id = ? AND name = ?`, "ms-enc", "main.pdf").Scan(&stored, &encoding, &kid, &plainSize); err != nil {
		t.Fatal(err)
	}
	if encoding != ledger.ArtifactEncodingHybridEnvelopeV1 || kid != "ms-artifacts-1" || plainSize != len(plain) {
		t.Fatalf("metadata = encoding=%q kid=%q plain_size=%d", encoding, kid, plainSize)
	}
	if bytes.Contains(stored, []byte("confidential manuscript payload")) || strings.Contains(string(stored), "%PDF-1.7") {
		t.Fatalf("stored artifact content leaks plaintext: %s", stored)
	}
	var env kcrypto.Envelope
	if err := json.Unmarshal(stored, &env); err != nil {
		t.Fatalf("stored content is not a JSON envelope: %v", err)
	}
	if env.Type != "kubona.envelope" || env.Kid != "ms-artifacts-1" || env.Suite != kcrypto.SuiteHybridV1 {
		t.Fatalf("envelope metadata = %+v", env)
	}
	got, sum, err := l.GetManuscriptArtifact("s-enc", "ms-enc", "main.pdf")
	if err != nil || !bytes.Equal(got, plain) || sum == "" {
		t.Fatalf("decrypted artifact = %q (%q, %v)", got, sum, err)
	}
	arts, err := l.ListManuscriptArtifacts("ms-enc")
	if err != nil || len(arts) != 1 || arts[0].Size != int64(len(plain)) {
		t.Fatalf("listed artifacts = %+v (%v)", arts, err)
	}
	if n, err := l.ManuscriptArtifactBytesForManuscript("ms-enc"); err != nil || n != int64(len(plain)) {
		t.Fatalf("artifact bytes = %d (%v)", n, err)
	}
	if n, err := l.ManuscriptArtifactBytesForSession("s-enc"); err != nil || n != int64(len(plain)) {
		t.Fatalf("session artifact bytes = %d (%v)", n, err)
	}
	if n, err := l.ManuscriptArtifactBytes(); err != nil || n != int64(len(plain)) {
		t.Fatalf("global artifact bytes = %d (%v)", n, err)
	}

	// AAD tamper: change the name recorded in the authenticated envelope.
	var tampered kcrypto.Envelope
	if err := json.Unmarshal(stored, &tampered); err != nil {
		t.Fatal(err)
	}
	tampered.AAD["name"] = "other.pdf"
	rawTampered, _ := json.Marshal(&tampered)
	if _, err := l.DB().Exec(`UPDATE manuscript_artifacts SET content = ? WHERE manuscript_id = ? AND name = ?`,
		rawTampered, "ms-enc", "main.pdf"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.GetManuscriptArtifact("s-enc", "ms-enc", "main.pdf"); err == nil || !strings.Contains(err.Error(), "AAD") {
		t.Fatalf("AAD-tampered artifact = %v, want refusal", err)
	}
	// Restore valid ciphertext, then tamper ciphertext bytes.
	if _, err := l.DB().Exec(`UPDATE manuscript_artifacts SET content = ? WHERE manuscript_id = ? AND name = ?`,
		stored, "ms-enc", "main.pdf"); err != nil {
		t.Fatal(err)
	}
	tampered = env
	tampered.Ciphertext = "AAAA" + tampered.Ciphertext
	rawTampered, _ = json.Marshal(&tampered)
	if _, err := l.DB().Exec(`UPDATE manuscript_artifacts SET content = ? WHERE manuscript_id = ? AND name = ?`,
		rawTampered, "ms-enc", "main.pdf"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.GetManuscriptArtifact("s-enc", "ms-enc", "main.pdf"); err == nil {
		t.Fatal("ciphertext-tampered artifact must refuse")
	}
	if _, err := l.DB().Exec(`UPDATE manuscript_artifacts SET content = ? WHERE manuscript_id = ? AND name = ?`,
		stored, "ms-enc", "main.pdf"); err != nil {
		t.Fatal(err)
	}

	// Wrong recipient key refuses.
	other, err := kcrypto.GenerateRecipientKey("ms-artifacts-other")
	if err != nil {
		t.Fatal(err)
	}
	l.SetManuscriptArtifactRecipient(other)
	if _, _, err := l.GetManuscriptArtifact("s-enc", "ms-enc", "main.pdf"); err == nil {
		t.Fatal("wrong recipient key must refuse")
	}
	// Missing recipient key refuses encrypted rows.
	l.SetManuscriptArtifactRecipient(nil)
	if _, _, err := l.GetManuscriptArtifact("s-enc", "ms-enc", "main.pdf"); err == nil {
		t.Fatal("missing recipient key must refuse encrypted artifact")
	}
	// Unknown encoding refuses instead of guessing plaintext.
	l.SetManuscriptArtifactRecipient(key)
	if _, err := l.DB().Exec(`UPDATE manuscript_artifacts SET encoding = 'future-format' WHERE manuscript_id = ? AND name = ?`,
		"ms-enc", "main.pdf"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.GetManuscriptArtifact("s-enc", "ms-enc", "main.pdf"); err == nil || !strings.Contains(err.Error(), "unsupported encoding") {
		t.Fatalf("unknown encoding = %v, want refusal", err)
	}
	// Cross-session access remains not found.
	if _, _, err := l.GetManuscriptArtifact("s-other", "ms-enc", "main.pdf"); !errors.Is(err, ledger.ErrManuscriptNotFound) {
		t.Fatalf("cross-session = %v", err)
	}
}

func TestManuscriptLegacyPlaintextStillReadableWithRecipient(t *testing.T) {
	l := openManuscriptLedger(t)
	if err := l.CreateManuscript(draft("ms-legacy", "s-legacy")); err != nil {
		t.Fatal(err)
	}
	if err := l.ReplaceManuscriptArtifacts("s-1", "ms-1", "b", nil); err == nil {
		t.Fatal("wrong session must fail")
	}
	if err := l.ReplaceManuscriptArtifacts("s-legacy", "ms-legacy", "b",
		map[string][]byte{"old.tex": []byte("legacy row")}); err != nil {
		t.Fatal(err)
	}
	key, err := kcrypto.GenerateRecipientKey("legacy-reader")
	if err != nil {
		t.Fatal(err)
	}
	l.SetManuscriptArtifactRecipient(key)
	got, _, err := l.GetManuscriptArtifact("s-legacy", "ms-legacy", "old.tex")
	if err != nil || string(got) != "legacy row" {
		t.Fatalf("legacy plaintext read = %q (%v)", got, err)
	}
}
