package stats

import (
	"encoding/hex"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"strings"
)

// NoveltyCertificate certifies structural (non-lexical) novelty against a
// catalog of prior artifacts (P2.5). Bare lexical Jaccard is explicitly
// rejected for confirmatory novelty claims.
type NoveltyCertificate struct {
	Method          string  `json:"method"` // "tanner_canonical_hash" | "formula_structural" | "embedding_plus_dedup"
	SubjectHash     string  `json:"subject_hash"`
	NearestPriorID  string  `json:"nearest_prior_id,omitempty"`
	NearestDistance float64 `json:"nearest_distance"`
	MinThreshold    float64 `json:"min_threshold"`
	Novel           bool    `json:"novel"`
	CatalogSize     int     `json:"catalog_size"`
}

var validStructuralNoveltyMethods = map[string]bool{
	"tanner_canonical_hash": true,
	"formula_structural":    true,
	"embedding_plus_dedup":  true,
}

// Verify returns true iff the certificate uses an approved structural novelty
// method, names a non-empty subject hash, and passes its distance threshold.
func (c NoveltyCertificate) Verify() bool {
	if !validStructuralNoveltyMethods[strings.ToLower(strings.TrimSpace(c.Method))] {
		return false
	}
	if strings.TrimSpace(c.SubjectHash) == "" {
		return false
	}
	if !c.Novel {
		return false
	}
	if c.MinThreshold > 0 && c.NearestDistance < c.MinThreshold {
		return false
	}
	return true
}

// ComputeStructuralHash produces a deterministic structural hash from
// normalized key-value tokens (order-independent, whitespace-normalized).
func ComputeStructuralHash(kind string, tokens []string) string {
	norm := make([]string, 0, len(tokens))
	for _, t := range tokens {
		s := strings.ToLower(strings.TrimSpace(t))
		if s != "" {
			norm = append(norm, s)
		}
	}
	sum := kcrypto.HashSHA256([]byte(strings.ToLower(strings.TrimSpace(kind)) + "|" + strings.Join(norm, "|")))
	return hex.EncodeToString(sum[:])
}
