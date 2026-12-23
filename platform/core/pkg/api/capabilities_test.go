package api_test

// R5/C5/I5 HTTP test: the capabilities endpoint serves the pinned
// catalog digest + runtime state in one shape the console degrades from.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/disk"
)

func TestCapabilitiesShape(t *testing.T) {
	srv, _, close := setupIdemServer(t)
	defer close()
	// Attach the decided guard: the endpoint serves LIVE values, so pin
	// the live configuration first (guardless servers report guarded:false).
	srv.SetDiskGuard(disk.NewGuard(disk.DefaultThresholds(), []string{t.TempDir()}, nil, nil))
	req := httptest.NewRequest(http.MethodGet, "/api/capabilities", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("capabilities: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		CatalogDigest string `json:"catalog_digest"`
		Tools         []any  `json:"tools"`
		Disk          struct {
			Guarded        bool   `json:"guarded"`
			WarnBytes      uint64 `json:"warn_bytes"`
			BlockBytes     uint64 `json:"block_bytes"`
			ResumeBytes    uint64 `json:"resume_bytes"`
			Level          string `json:"level"`
			BytesAvailable uint64 `json:"bytes_available"`
		} `json:"disk"`
		Harnesses       []string       `json:"harnesses"`
		Budget          map[string]any `json:"budget"`
		Flags           map[string]any `json:"flags"`
		DependencyGraph struct {
			Schema      string `json:"schema"`
			GeneratedAt string `json:"generated_at"`
			ProbePolicy string `json:"probe_policy"`
			Nodes       []struct {
				ID        string `json:"id"`
				Kind      string `json:"kind"`
				Status    string `json:"status"`
				Detail    string `json:"detail"`
				Available *bool  `json:"available"`
			} `json:"nodes"`
			Capabilities []struct {
				ID          string   `json:"id"`
				Available   bool     `json:"available"`
				Requires    []string `json:"requires"`
				Missing     []string `json:"missing"`
				Remediation []string `json:"remediation"`
			} `json:"capabilities"`
		} `json:"dependency_graph"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// Digest agrees with the checked-in reviewed file (fail-closed
	// discovery: the console pins this value).
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "tool-catalog.json"))
	if err != nil {
		t.Fatalf("reading checked-in catalog: %v", err)
	}
	var checked struct {
		Digest string `json:"digest"`
		Tools  []any  `json:"tools"`
	}
	if err := json.Unmarshal(raw, &checked); err != nil {
		t.Fatalf("parsing checked-in catalog: %v", err)
	}
	if out.CatalogDigest != checked.Digest || len(out.Tools) != len(checked.Tools) {
		t.Fatalf("endpoint serves unreviewed surface: %q vs %q", out.CatalogDigest, checked.Digest)
	}
	if !out.Disk.Guarded {
		t.Fatal("attached guard must report guarded:true (guardless would lie)")
	}
	if out.Disk.WarnBytes != 2*1024*1024*1024 || out.Disk.BlockBytes != 1024*1024*1024 {
		t.Fatalf("disk thresholds must be the decided values: %+v", out.Disk)
	}
	if _, ok := out.Budget["turn_context_runes"]; !ok {
		t.Fatalf("budget must expose the turn projection budget: %v", out.Budget)
	}
	for _, k := range []string{"reviewer_configured", "ephemeral_signer_allowed", "bridge_connected"} {
		if _, ok := out.Flags[k]; !ok {
			t.Fatalf("flags must carry %q: %v", k, out.Flags)
		}
	}
	if out.Harnesses == nil {
		t.Fatal("harness catalog must be present (possibly empty)")
	}
	dg := out.DependencyGraph
	if dg.Schema != "kubona.dependency-readiness/v1" || dg.GeneratedAt == "" || dg.ProbePolicy == "" || len(dg.Nodes) < 5 || len(dg.Capabilities) < 8 {
		t.Fatalf("dependency graph incomplete: %+v", dg)
	}
	foundLLM := false
	seenMCP := map[string]bool{}
	for _, n := range dg.Nodes {
		if n.ID == "llm_provider" {
			foundLLM = true
			if n.Status != "available" && n.Status != "unavailable" {
				t.Fatalf("llm node status=%q", n.Status)
			}
		}
		if len(n.ID) > 4 && n.ID[:4] == "mcp_" {
			seenMCP[n.ID[4:]] = true
		}
	}
	if !foundLLM {
		t.Fatal("dependency graph must include llm_provider node")
	}
	for _, server := range []string{"compiler", "control", "cost", "crypto_audit", "execution", "literature", "provenance", "science", "world"} {
		if !seenMCP[server] {
			t.Fatalf("dependency graph missing MCP server %q (seen %v)", server, seenMCP)
		}
	}
	seenNode := map[string]bool{}
	for _, n := range dg.Nodes {
		seenNode[n.ID] = true
	}
	for _, wantNode := range []string{"qir_llvm_verifier", "qec_proof_tools", "lean_prover", "quantum_hardware_credentials"} {
		if !seenNode[wantNode] {
			t.Fatalf("dependency graph missing %q node", wantNode)
		}
	}
	seenCap := map[string]bool{}
	for _, c := range dg.Capabilities {
		seenCap[c.ID] = true
	}
	for _, wantCap := range []string{"bio_align", "qec_drat_proof_verification", "qir_llvm_validation", "lean_formal_verification"} {
		if !seenCap[wantCap] {
			t.Fatalf("dependency graph missing %q capability", wantCap)
		}
	}
	foundGuided := false
	for _, c := range dg.Capabilities {
		if c.ID == "guided_experiments" {
			foundGuided = true
			if len(c.Requires) < 2 || (c.Available && len(c.Missing) != 0) || (!c.Available && len(c.Remediation) == 0) {
				t.Fatalf("guided capability malformed: %+v", c)
			}
		}
	}
	if !foundGuided {
		t.Fatal("dependency graph must include guided_experiments capability")
	}
	// POST refuses typed (discovery is GET-only).
	req = httptest.NewRequest(http.MethodPost, "/api/capabilities", nil)
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST capabilities must 405 typed, got %d", w.Code)
	}
	var terr map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &terr); err != nil || terr["code"] != "method_not_allowed" {
		t.Fatalf("405 must carry the typed code: %s", w.Body.String())
	}
}
