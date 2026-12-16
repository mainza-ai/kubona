package verify

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/stats"
)

// ReplayArtifactManifest is the offline bundle specification verified with
// zero LLM calls and zero QPU spend (P7 deterministic replay).
type ReplayArtifactManifest struct {
	ManuscriptID        string                 `json:"manuscript_id"`
	ManuscriptSHA256    string                 `json:"manuscript_sha256"`
	SignoffPayload      string                 `json:"signoff_payload"`
	SignoffPubkeyHex    string                 `json:"signoff_pubkey_hex"`
	SignoffSignatureHex string                 `json:"signoff_signature_hex"`
	Files               map[string]string      `json:"files"` // relative path -> expected sha256 hex
	ClaimedRuns         []ledger.QecRunRecord  `json:"claimed_runs"`
	Preregistration     *stats.Preregistration `json:"preregistration,omitempty"`
}

// ZeroLLMReplayReport is the deterministic offline verification verdict.
type ZeroLLMReplayReport struct {
	Passed          bool     `json:"passed"`
	UsedLLM         bool     `json:"used_llm"`
	UsedQPU         bool     `json:"used_qpu"`
	Deterministic   bool     `json:"deterministic"`
	FilesVerified   int      `json:"files_verified"`
	RunsVerified    int      `json:"runs_verified"`
	SignoffVerified bool     `json:"signoff_verified"`
	PreregVerified  bool     `json:"prereg_verified"`
	Failures        []string `json:"failures"`
}

// VerifyArtifactBundleOffline deterministically verifies every artifact digest,
// pinned Ed25519 manuscript signoff, server_measured run provenance, and optional
// preregistration seal with zero LLM or QPU calls (P7).
func VerifyArtifactBundleOffline(
	bundleDir string,
	manifest ReplayArtifactManifest,
	trustedPubkeysHex []string,
) ZeroLLMReplayReport {
	rep := ZeroLLMReplayReport{
		UsedLLM:       false,
		UsedQPU:       false,
		Deterministic: true,
		Failures:      []string{},
	}

	trustedSet := map[string]bool{}
	for _, k := range trustedPubkeysHex {
		if trimmed := strings.ToLower(strings.TrimSpace(k)); trimmed != "" {
			trustedSet[trimmed] = true
		}
	}

	// 1. Verify every declared artifact file hash inside bundleDir (refusing path traversal).
	cleanRoot := filepath.Clean(bundleDir)
	for rel, expectedHex := range manifest.Files {
		cleanRel := filepath.Clean(rel)
		if filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
			rep.Failures = append(rep.Failures, fmt.Sprintf("unsafe artifact path %q", rel))
			continue
		}
		full := filepath.Join(cleanRoot, cleanRel)
		raw, err := os.ReadFile(full)
		if err != nil {
			rep.Failures = append(rep.Failures, fmt.Sprintf("missing artifact %q: %v", rel, err))
			continue
		}
		sum := kcrypto.HashSHA256(raw)
		actual := hex.EncodeToString(sum[:])
		if !strings.EqualFold(actual, strings.TrimSpace(expectedHex)) {
			rep.Failures = append(rep.Failures, fmt.Sprintf("digest mismatch for %q: expected %s got %s", rel, expectedHex, actual))
			continue
		}
		rep.FilesVerified++
	}

	// 2. Verify pinned Ed25519 manuscript signoff.
	pkHex := strings.ToLower(strings.TrimSpace(manifest.SignoffPubkeyHex))
	if len(trustedSet) > 0 && !trustedSet[pkHex] {
		rep.Failures = append(rep.Failures, fmt.Sprintf("manuscript signer key %q is not in pinned trusted pubkeys", pkHex))
	} else {
		pkBytes, err1 := hex.DecodeString(pkHex)
		sigBytes, err2 := hex.DecodeString(strings.TrimSpace(manifest.SignoffSignatureHex))
		if err1 != nil || len(pkBytes) != kcrypto.Ed25519PublicKeySize || err2 != nil || len(sigBytes) != kcrypto.Ed25519SignatureSize {
			rep.Failures = append(rep.Failures, "invalid Ed25519 signoff key or signature encoding")
		} else if !kcrypto.Ed25519Verify(kcrypto.Ed25519PublicKey(pkBytes), []byte(manifest.SignoffPayload), sigBytes) {
			rep.Failures = append(rep.Failures, "Ed25519 manuscript signoff signature verification failed")
		} else if !strings.Contains(manifest.SignoffPayload, manifest.ManuscriptSHA256) {
			rep.Failures = append(rep.Failures, "signoff payload does not bind manuscript_sha256")
		} else {
			rep.SignoffVerified = true
		}
	}

	// 3. Verify every claimed run is server_measured, completed, and valid.
	for _, run := range manifest.ClaimedRuns {
		if run.ProvenanceTier != "server_measured" {
			rep.Failures = append(rep.Failures, fmt.Sprintf("run %q has untrusted provenance_tier %q", run.RunID, run.ProvenanceTier))
			continue
		}
		if run.ExecutionStatus != "completed" || run.MeasurementStatus != "valid" {
			rep.Failures = append(rep.Failures, fmt.Sprintf("run %q is not completed/valid (%s/%s)", run.RunID, run.ExecutionStatus, run.MeasurementStatus))
			continue
		}
		if len(run.Seeds) == 0 {
			rep.Failures = append(rep.Failures, fmt.Sprintf("run %q missing explicit reproducibility seeds", run.RunID))
			continue
		}
		rep.RunsVerified++
	}

	// 4. Optional preregistration Ed25519 seal verification.
	if manifest.Preregistration != nil {
		if !stats.VerifyPreregistrationSignature(*manifest.Preregistration) {
			rep.Failures = append(rep.Failures, "preregistration Ed25519 seal verification failed")
		} else {
			rep.PreregVerified = true
		}
	} else {
		rep.PreregVerified = true
	}

	rep.Passed = len(rep.Failures) == 0
	return rep
}
