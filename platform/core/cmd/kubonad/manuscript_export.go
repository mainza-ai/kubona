package main

// kubonad manuscript-export — export a session's publication evidence.
//
// The ledger is the authority for manuscripts, signoffs, reviews, annotations
// and artifact bytes. Deleting a session leaves those rows unreachable through
// the API, so an operator needs a durable export path before pruning or
// removing a lab. This command is read-only: it opens the ledger read-only,
// writes a directory, verifies every artifact against its recorded SHA-256,
// and never mutates the database.

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/archivalsign"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/mandates"
	"github.com/mainza-ai/kubona/core/pkg/prov"
	"github.com/mainza-ai/kubona/core/pkg/verify"
)

func runManuscriptExport(args []string) int {
	fs := flag.NewFlagSet("manuscript-export", flag.ContinueOnError)
	dbPath := fs.String("db", "", "ledger path (absolute)")
	sessionID := fs.String("session", "", "session id to export")
	outDir := fs.String("out", "", "output directory (absolute)")
	onlyID := fs.String("id", "", "export one manuscript id (optional)")
	pqcKeyPath := fs.String("pqc-key-path", "", "hybrid recipient key file for encrypted artifacts (default KUBONA_PQC_KEY_PATH or adjacent pqc_recipient_key.bin)")
	mldsaKey := fs.String("mldsa-key", "", "ML-DSA-65 private key PEM for archival manifest co-signature (optional; requires --slhdsa-key)")
	slhdsaKey := fs.String("slhdsa-key", "", "SLH-DSA-SHA2-128s private key PEM for archival manifest co-signature (optional; requires --mldsa-key)")
	archivalKid := fs.String("archival-kid", "manuscript-archive", "kid recorded in the archive signature bundle")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dbPath == "" || !filepath.IsAbs(*dbPath) {
		fmt.Fprintln(os.Stderr, "error: --db must be an absolute path")
		return 1
	}
	if strings.TrimSpace(*sessionID) == "" {
		fmt.Fprintln(os.Stderr, "error: --session is required")
		return 1
	}
	if *outDir == "" || !filepath.IsAbs(*outDir) {
		fmt.Fprintln(os.Stderr, "error: --out must be an absolute path")
		return 1
	}
	l, err := ledger.OpenLedgerReadOnly(*dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: open ledger read-only:", err)
		return 1
	}
	defer l.Close()
	keyPath := strings.TrimSpace(*pqcKeyPath)
	if keyPath == "" {
		keyPath = strings.TrimSpace(os.Getenv("KUBONA_PQC_KEY_PATH"))
	}
	explicitKey := keyPath != ""
	if keyPath == "" {
		keyPath = filepath.Join(filepath.Dir(*dbPath), "pqc_recipient_key.bin")
	}
	if explicitKey {
		if _, statErr := os.Stat(keyPath); statErr != nil {
			fmt.Fprintln(os.Stderr, "error: PQC recipient key file:", statErr)
			return 1
		}
	}
	if _, statErr := os.Stat(keyPath); statErr == nil {
		kp, kerr := mandates.LoadHybridRecipientKeypair(keyPath, os.Getenv("KUBONA_ENV") == "production",
			strings.TrimSpace(os.Getenv("KUBONA_SECRET_KEY")))
		if kerr != nil {
			fmt.Fprintln(os.Stderr, "error: load PQC recipient key:", kerr)
			return 1
		}
		l.SetManuscriptArtifactRecipient(kp.Key)
	} else if !os.IsNotExist(statErr) {
		fmt.Fprintln(os.Stderr, "error: inspect PQC recipient key:", statErr)
		return 1
	}

	ids := []string{}
	if *onlyID != "" {
		ids = append(ids, *onlyID)
	} else {
		offset := 0
		for {
			page, hasMore, err := l.ListManuscriptsPage(*sessionID, 200, offset)
			if err != nil {
				fmt.Fprintln(os.Stderr, "error: list manuscripts:", err)
				return 1
			}
			for _, m := range page {
				ids = append(ids, m.ID)
			}
			if !hasMore {
				break
			}
			offset += len(page)
		}
	}
	if len(ids) == 0 {
		fmt.Println("manuscript-export: no manuscripts for this session")
		return 0
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "error: create output dir:", err)
		return 1
	}
	for _, id := range ids {
		if err := exportManuscript(l, *sessionID, id, *outDir); err != nil {
			fmt.Fprintf(os.Stderr, "error: export %s: %v\n", id, err)
			return 1
		}
	}
	if *mldsaKey != "" || *slhdsaKey != "" {
		if *mldsaKey == "" || *slhdsaKey == "" {
			fmt.Fprintln(os.Stderr, "error: archival signing requires both --mldsa-key and --slhdsa-key")
			return 1
		}
		manifestBytes, _, err := archivalsign.BuildManifest(*outDir, "archive-manifest.json", "archive-signatures.json")
		if err != nil {
			fmt.Fprintln(os.Stderr, "error: build archive manifest:", err)
			return 1
		}
		if err := os.WriteFile(filepath.Join(*outDir, "archive-manifest.json"), manifestBytes, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "error: write archive manifest:", err)
			return 1
		}
		bundle, err := archivalsign.SignBundle(manifestBytes, *archivalKid, *mldsaKey, *slhdsaKey)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error: sign archive manifest:", err)
			return 1
		}
		raw, err := json.MarshalIndent(bundle, "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, "error: encode archive signatures:", err)
			return 1
		}
		if err := os.WriteFile(filepath.Join(*outDir, "archive-signatures.json"), append(raw, '\n'), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "error: write archive signatures:", err)
			return 1
		}
		fmt.Printf("manuscript-export: archival signatures -> %s\n", filepath.Join(*outDir, "archive-signatures.json"))
	}
	fmt.Printf("manuscript-export: %d manuscript(s) -> %s\n", len(ids), *outDir)
	return 0
}

func exportManuscript(l *ledger.Ledger, sessionID, id, outDir string) error {
	ms, err := l.GetManuscript(sessionID, id)
	if err != nil {
		return err
	}
	if strings.Contains(id, "/") || strings.Contains(id, "..") {
		return fmt.Errorf("unsafe manuscript id %q", id)
	}
	dir := filepath.Join(outDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	meta := map[string]any{
		"id": ms.ID, "session_id": ms.SessionID, "title": ms.Title,
		"abstract": ms.Abstract, "state": ms.State, "content_hash": ms.ContentHash,
		"build_hash": ms.BuildHash, "source_date_epoch": ms.SourceDateEpoch,
		"request_id": ms.RequestID, "created_at": ms.CreatedAt, "updated_at": ms.UpdatedAt,
		"review": json.RawMessage(ms.ReviewJSON),
	}
	if ms.Signoff != nil {
		meta["signoff"] = map[string]any{
			"signer_pubkey_hex": ms.Signoff.SignerPubKey,
			"signature_hex":     ms.Signoff.Signature,
			"content_hash":      ms.Signoff.ContentHash,
			"expiry":            ms.Signoff.Expiry,
			"signed_at":         ms.Signoff.SignedAt,
		}
	}
	if err := writeJSONFile(filepath.Join(dir, "metadata.json"), meta); err != nil {
		return err
	}
	if err := writeJSONFile(filepath.Join(dir, "sections.json"), ms.Sections); err != nil {
		return err
	}
	if err := writeJSONFile(filepath.Join(dir, "citations.json"), ms.Citations); err != nil {
		return err
	}
	reviews, err := l.ListManuscriptReviews(id)
	if err != nil {
		return err
	}
	if err := writeJSONFile(filepath.Join(dir, "reviews.json"), reviews); err != nil {
		return err
	}
	annotations, err := l.ListManuscriptAnnotations(sessionID, id)
	if err != nil {
		return err
	}
	if err := writeJSONFile(filepath.Join(dir, "annotations.json"), annotations); err != nil {
		return err
	}

	// AG-6b: PROV-JSON and CRediT attribution. Both are derived from the
	// ledger; the exporter never infers a contributor the ledger does not
	// record.
	bundle, err := exportProvenanceBundle(l, sessionID, ms)
	if err != nil {
		return err
	}
	if err := writeJSONFile(filepath.Join(dir, "prov.json"), prov.BuildPROVJSON(bundle)); err != nil {
		return err
	}
	if err := writeJSONFile(filepath.Join(dir, "credit.json"), map[string]any{
		"version": "credit-v1", "contributors": prov.Contributors(bundle),
	}); err != nil {
		return err
	}

	written := map[string]string{} // crate-relative path -> sha256
	for _, a := range ms.Artifacts {
		if a.Name == "" || strings.HasPrefix(a.Name, "/") || strings.Contains(a.Name, "..") {
			return fmt.Errorf("unsafe artifact name %q", a.Name)
		}
		raw, sum, err := l.GetManuscriptArtifact(sessionID, id, a.Name)
		if err != nil {
			return err
		}
		if a.SHA256 != "" && sum != a.SHA256 {
			return fmt.Errorf("artifact %s hash mismatch", a.Name)
		}
		rel := "artifacts/" + strings.TrimPrefix(filepath.ToSlash(a.Name), "/")
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, raw, 0o600); err != nil {
			return err
		}
		written[rel] = sum
	}
	// AG-6a: ship an RO-Crate 1.2 metadata document next to the artefacts so
	// an external consumer can reconstruct the research object and hashes.
	for _, rel := range []string{"metadata.json", "sections.json", "citations.json",
		"reviews.json", "annotations.json", "prov.json", "credit.json"} {
		raw, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			return err
		}
		sum := kcrypto.HashSHA256(raw)
		written[rel] = hex.EncodeToString(sum[:])
	}
	return writeROCrate(dir, ms, written, prov.ProvOGraph(bundle))
}

// exportProvenanceBundle assembles the ledger facts the PROV/CRediT export
// states. Claim→job links come from the claim evidence, not from position.
func exportProvenanceBundle(l *ledger.Ledger, sessionID string, ms *ledger.Manuscript) (prov.Bundle, error) {
	b := prov.Bundle{
		SessionID: sessionID, ManuscriptID: ms.ID, Title: ms.Title,
		ContentHash: ms.ContentHash, CreatedAt: ms.CreatedAt,
	}
	if strings.TrimSpace(ms.AuthorsJSON) != "" {
		_ = json.Unmarshal([]byte(ms.AuthorsJSON), &b.Authors)
	}
	claims, err := l.ListClaimRecords(sessionID, 200)
	if err != nil {
		return b, err
	}
	for _, c := range claims {
		var ref struct {
			JobID string `json:"job_id"`
		}
		_ = json.Unmarshal([]byte(c.Evidence), &ref)
		b.Claims = append(b.Claims, prov.Claim{
			ID: c.ID, Statement: c.Statement, Verdict: c.Verdict,
			CreatedAt: c.CreatedAt, JobID: ref.JobID,
		})
	}
	jobs, err := l.ListJobRecords(sessionID, 200)
	if err != nil {
		return b, err
	}
	for _, j := range jobs {
		b.Jobs = append(b.Jobs, prov.Job{
			ID: j.ID, Type: j.JobType, Status: j.Status,
			CreatedAt: j.CreatedAt, CompletedAt: j.CompletedAt,
		})
	}
	hypotheses, err := l.ListHypotheses(sessionID, 200)
	if err != nil {
		return b, err
	}
	for _, h := range hypotheses {
		b.Hypotheses = append(b.Hypotheses, prov.Hypothesis{
			ID: h.ID, Statement: h.Statement, Status: h.Status,
			Source: h.Source, ClaimID: h.ClaimID,
		})
	}
	plans, err := l.ListPlans(sessionID, 200)
	if err != nil {
		return b, err
	}
	for _, p := range plans {
		b.Plans = append(b.Plans, prov.Plan{
			ID: p.ID, HypothesisID: p.HypothesisID, Status: p.Status, JobID: p.JobID,
		})
	}
	if strings.TrimSpace(ms.VerificationJSON) != "" {
		var report verify.Report
		if json.Unmarshal([]byte(ms.VerificationJSON), &report) == nil {
			b.Verification = &prov.Verification{
				Status: report.Summary.Status, CheckedAt: report.CheckedAt,
			}
		}
	}
	if ms.Signoff != nil {
		b.Signoff = &prov.Signoff{
			Signer: ms.Signoff.SignerPubKey, SignedAt: ms.Signoff.SignedAt,
			ContentHash: ms.Signoff.ContentHash,
		}
	}
	return b, nil
}

// writeROCrate writes a minimal RO-Crate 1.2 metadata graph: the dataset, its
// files with sha256, the signoff/review as entities, and the content hash that
// binds them. It is intentionally small and stable rather than a full profile.
func writeROCrate(dir string, ms *ledger.Manuscript, files map[string]string, provNodes []map[string]any) error {
	graph := []map[string]any{{
		"@id":        "ro-crate-metadata.json",
		"@type":      "CreativeWork",
		"conformsTo": map[string]any{"@id": "https://w3id.org/ro/crate/1.2"},
		"about":      map[string]any{"@id": "./"},
	}, {
		"@id":           "./",
		"@type":         "Dataset",
		"name":          ms.Title,
		"description":   ms.Abstract,
		"datePublished": ms.CreatedAt,
		"identifier":    ms.ID,
		"cite-as":       "urn:kubona:manuscript:" + ms.ID,
		"contentHash":   ms.ContentHash,
		"license":       "https://creativecommons.org/licenses/by/4.0/",
		"author":        []map[string]any{{"@id": "#author-operator"}},
	}, {
		"@id": "#author-operator", "@type": "Person", "name": "Kubona Operator",
	}}
	if ms.Signoff != nil {
		graph = append(graph, map[string]any{
			"@id": "#signoff", "@type": "EndorsementRating",
			"signer": ms.Signoff.SignerPubKey, "signature": ms.Signoff.Signature,
			"contentHash": ms.Signoff.ContentHash, "expiry": ms.Signoff.Expiry,
			"datePublished": ms.Signoff.SignedAt,
		})
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	hasPart := make([]map[string]any, 0, len(names)+1)
	for _, name := range names {
		hasPart = append(hasPart, map[string]any{"@id": name})
		graph = append(graph, map[string]any{
			"@id": name, "@type": "File", "name": filepath.Base(name),
			"sha256": files[name],
		})
	}
	if ms.Signoff != nil {
		hasPart = append(hasPart, map[string]any{"@id": "#signoff"})
	}
	graph[1]["hasPart"] = hasPart
	graph = append(graph, provNodes...)
	doc := map[string]any{
		"@context": []any{
			"https://w3id.org/ro/crate/1.2/context",
			map[string]any{"prov": "http://www.w3.org/ns/prov#", "kubona": "https://kubona.ai/ns#"},
		},
		"@graph": graph,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "ro-crate-metadata.json"), append(raw, '\n'), 0o600)
}

func writeJSONFile(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}
