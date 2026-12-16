package verify

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/stats"
)

func TestZeroLLMReplayVerifier(t *testing.T) {
	dir := t.TempDir()
	msContent := []byte("# Verified QEC Manuscript\nBB(6,6) [[72,12,6]]\n")
	if err := os.WriteFile(filepath.Join(dir, "manuscript.md"), msContent, 0o600); err != nil {
		t.Fatalf("write manuscript: %v", err)
	}
	msSum := kcrypto.HashSHA256(msContent)
	msHex := hex.EncodeToString(msSum[:])

	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	pubHex := hex.EncodeToString(pub)
	payload := "kubona:manuscript_signoff:v1:ms_1:lab_1:" + msHex
	sigHex := hex.EncodeToString(kcrypto.Ed25519Sign(priv, []byte(payload)))

	prereg := stats.Preregistration{
		ID: "pr_1", SessionID: "s1", PrimaryEndpoint: "ler", NullHypothesis: "H0",
		AlphaBudget: 0.05, SampleSizeRule: "shots>=2000", StopRule: "e>=20",
		ProtocolSpec: map[string]any{"noise_model": "si1000"},
	}
	if err := stats.SignPreregistration(&prereg, priv); err != nil {
		t.Fatalf("sign prereg: %v", err)
	}

	manifest := ReplayArtifactManifest{
		ManuscriptID:        "ms_1",
		ManuscriptSHA256:    msHex,
		SignoffPayload:      payload,
		SignoffPubkeyHex:    pubHex,
		SignoffSignatureHex: sigHex,
		Files:               map[string]string{"manuscript.md": msHex},
		ClaimedRuns: []ledger.QecRunRecord{
			{
				RunID: "run_1", ExecutionStatus: "completed", MeasurementStatus: "valid",
				ProvenanceTier: "server_measured", Seeds: []int{7, 13},
			},
		},
		Preregistration: &prereg,
	}

	rep := VerifyArtifactBundleOffline(dir, manifest, []string{pubHex})
	if !rep.Passed || rep.UsedLLM || rep.UsedQPU || !rep.SignoffVerified || !rep.PreregVerified || rep.FilesVerified != 1 || rep.RunsVerified != 1 {
		t.Fatalf("expected offline zero-LLM replay pass, got %+v", rep)
	}

	// Untrusted pubkey fails closed.
	untrusted := VerifyArtifactBundleOffline(dir, manifest, []string{"deadbeef"})
	if untrusted.Passed || untrusted.SignoffVerified {
		t.Fatalf("expected failure for unpinned signer key, got %+v", untrusted)
	}

	// Tampered file fails closed.
	_ = os.WriteFile(filepath.Join(dir, "manuscript.md"), []byte("tampered"), 0o600)
	tampered := VerifyArtifactBundleOffline(dir, manifest, []string{pubHex})
	if tampered.Passed || len(tampered.Failures) == 0 {
		t.Fatalf("expected digest mismatch failure, got %+v", tampered)
	}
}
