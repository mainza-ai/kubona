package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/evals"
)

// dependencyReadiness builds a read-only machine-readable graph linking
// runtime capabilities to the providers/adapters/dependencies they require.
// It never exposes secret values and never probes external network services;
// availability comes from server configuration, ledger state and explicit
// sidecar configuration. Unknown optional dependencies stay represented as
// unavailable-with-remediation rather than assumed healthy.
func (s *Server) dependencyReadiness() map[string]any {
	nodes := make([]map[string]any, 0, 10)
	add := func(id, kind string, available any, status, detail, remediation string, extra map[string]any) {
		node := map[string]any{
			"id": id, "kind": kind, "available": available, "status": status,
			"detail": detail, "remediation": remediation,
		}
		for k, v := range extra {
			node[k] = v
		}
		nodes = append(nodes, node)
	}
	// Contracts / OpenAPI files.
	contractsOK := resolveOpenAPIPath() != ""
	contractsDetail := "console-openapi.json resolved"
	contractsRem := ""
	if !contractsOK {
		contractsDetail = "KUBONA_CONTRACTS_DIR is unset or console-openapi.json is absent"
		contractsRem = "Set KUBONA_CONTRACTS_DIR to the absolute contracts directory (platform/contracts in the repository)"
	}
	add("contracts_dir", "filesystem", contractsOK,
		statusWord(contractsOK), contractsDetail, contractsRem,
		map[string]any{"env": "KUBONA_CONTRACTS_DIR", "resolved": resolveOpenAPIPath()})

	// Artifacts root (may be created lazily by writers; report whether it
	// exists or its parent exists).
	artifactsDir := strings.TrimSpace(os.Getenv("KUBONA_ARTIFACTS_DIR"))
	artifactsEnv := "KUBONA_ARTIFACTS_DIR"
	if artifactsDir == "" {
		artifactsDir = filepath.Join(kubonaStateDir(), "artifacts")
		artifactsEnv = "default(state_dir/artifacts)"
	}
	artifactsOK := false
	if st, err := os.Stat(artifactsDir); err == nil && st.IsDir() {
		artifactsOK = true
	}
	artifactsDetail := "artifact root directory exists"
	artifactsRem := ""
	if !artifactsOK {
		artifactsDetail = "artifact root directory does not exist yet (created lazily on first artifact write)"
		artifactsRem = "Run an artifact-producing experiment or create KUBONA_ARTIFACTS_DIR with operator ownership"
	}
	add("artifacts_dir", "filesystem", artifactsOK, statusWord(artifactsOK),
		artifactsDetail, artifactsRem, map[string]any{"env": artifactsEnv, "resolved": artifactsDir})

	// Ledger.
	ledgerOK := s.ledger != nil
	add("ledger", "storage", ledgerOK, statusWord(ledgerOK),
		map[bool]string{true: "ledger handle available", false: "ledger not attached"}[ledgerOK],
		map[bool]string{true: "", false: "Start kubonad with its SQLite ledger path"}[ledgerOK], nil)

	// Bridge transport.
	bridgeOK := s.bridgeClient() != nil
	bridgeRem := ""
	bridgeDetail := "Python quantum bridge transport is connected"
	if !bridgeOK {
		bridgeDetail = "Python quantum bridge transport is not configured/reachable"
		bridgeRem = "Start the bridge container/socket and configure KUBONA_BRIDGE_SOCKET/KUBONA_BRIDGE_ADDR"
	}
	add("bridge", "transport", bridgeOK, statusWord(bridgeOK), bridgeDetail, bridgeRem, nil)

	// Reviewer key (required for signoff/manuscript signing; dev tests may
	// allow ephemeral keys, production refuses without configured key).
	reviewerOK := s.reviewerKeyConfiguredNow()
	add("reviewer_key", "credential", reviewerOK, statusWord(reviewerOK),
		map[bool]string{true: "reviewer signing key configured", false: "reviewer signing key not configured"}[reviewerOK],
		map[bool]string{true: "", false: "Set KUBONA_REVIEWER_PRIVKEY_HEX (or keyring) for production manuscript signing"}[reviewerOK], nil)

	// LLM provider state.
	llmNodeOK := false
	var llmNode map[string]any
	if s.llmSettings == nil {
		llmNode = map[string]any{
			"id": "llm_provider", "kind": "provider", "available": false, "status": "unavailable",
			"detail": "LLM settings store unavailable", "remediation": "Start kubonad with its settings/ledger store",
		}
	} else {
		snap := s.llmSettings.GetSnapshot()
		prov, ok := snap.Providers[snap.ActiveProvider]
		activeModel := snap.ActiveModel
		if activeModel == "" {
			activeModel = prov.DefaultModel
		}
		available := ok && prov.Enabled && strings.TrimSpace(activeModel) != ""
		detail := "active provider " + string(snap.ActiveProvider) + " model " + activeModel
		if !ok {
			detail = "active provider " + string(snap.ActiveProvider) + " is not present in settings"
		} else if !prov.Enabled {
			detail = "active provider " + string(snap.ActiveProvider) + " is disabled"
		} else if strings.TrimSpace(activeModel) == "" {
			detail = "no active model configured for " + string(snap.ActiveProvider)
		}
		if available && !prov.IsLocal && snap.AirGapped {
			available = false
			detail += " (blocked by sovereign air-gap)"
		}
		if available && !prov.IsLocal && !prov.HasKey {
			available = false
			detail += " (missing provider credential)"
		}
		rem := "Configure an enabled provider/model in Settings"
		if available {
			rem = ""
		}
		llmNodeOK = available
		llmNode = map[string]any{
			"id": "llm_provider", "kind": "provider", "available": available, "status": statusWord(available),
			"detail": detail, "remediation": rem,
			"active_provider": string(snap.ActiveProvider), "active_model": activeModel,
			"local": prov.IsLocal, "enabled": prov.Enabled, "has_key": prov.HasKey,
			"key_status": prov.KeyStatus, "secret_source": prov.SecretSource,
			"max_tokens": snap.MaxTokens, "air_gapped": snap.AirGapped,
			"provider_health": snap.ProviderHealth, "model_aliases": snap.ModelAliases,
		}
	}
	nodes = append(nodes, llmNode)

	// Decision eval card readiness for the active routing role.
	evalOK := false
	evalDetail := "eval store unavailable"
	evalRem := "Run a bounded eval (kubonad eval-llm --live or /api/evals/llm/bootstrap) for the active copilot model"
	if s.llmSettings != nil {
		if prov, model, err := s.llmSettings.GetModelForRole("copilot"); err == nil && strings.TrimSpace(model) != "" {
			if set, lerr := evals.Load("copilot"); lerr == nil {
				status := s.evalStore.Status(set, "copilot", string(prov), model)
				evalOK = status.Status == evals.StatusEvaluated
				evalDetail = "copilot " + string(prov) + "/" + model + " evaluation status=" + status.Status +
					" (" + strconv.Itoa(status.Evaluated) + "/" + strconv.Itoa(status.Total) + " scored)"
				if evalOK {
					evalRem = ""
				}
			} else {
				evalDetail = "embedded eval fixtures unavailable: " + lerr.Error()
			}
		} else {
			evalDetail = "active copilot provider/model not resolved"
		}
	}
	add("llm_eval_card", "evidence", evalOK, statusWord(evalOK), evalDetail, evalRem,
		map[string]any{"role": "copilot", "command": "kubonad eval-llm --role copilot --live --provider <provider> --model <model>",
			"api_bootstrap": "POST /api/evals/llm/bootstrap (operator bearer + confirm:true)"})

	// Literature sidecar (default-off, air-gap enforced).
	airGapped := s.isAirGapped()
	lacunaEnabled := envTruthyValue(os.Getenv("KUBONA_LACUNA_ENABLED"))
	offlineCache := envTruthyValue(os.Getenv("KUBONA_LACUNA_OFFLINE_CACHE"))
	literatureOK := (lacunaEnabled && !airGapped) || offlineCache
	literatureDetail := "literature sidecar disabled by default (fail-closed)"
	if literatureOK {
		literatureDetail = "literature sidecar/offline cache configured"
	} else if airGapped {
		literatureDetail = "literature search blocked by sovereign air-gap"
	}
	add("literature", "sidecar", literatureOK, statusWord(literatureOK), literatureDetail,
		map[bool]string{true: "", false: "Optionally set KUBONA_LACUNA_ENABLED=1, or configure KUBONA_LACUNA_FIXTURE/KUBONA_LACUNA_OFFLINE_CACHE=1 for offline mode"}[literatureOK],
		map[string]any{"air_gapped": airGapped, "fixture_configured": strings.TrimSpace(os.Getenv("KUBONA_LACUNA_FIXTURE")) != ""})

	// Hardware QPU provider presence (credentials only; no spend probe).
	ibmConfigured := strings.TrimSpace(os.Getenv("KUBONA_IBM_QISKIT_TOKEN")) != "" ||
		strings.TrimSpace(os.Getenv("QISKIT_IBM_TOKEN")) != "" ||
		strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_ADDR")) != ""
	dwaveConfigured := strings.TrimSpace(os.Getenv("DWAVE_API_TOKEN")) != ""
	qpuOK := ibmConfigured || dwaveConfigured
	add("quantum_hardware_credentials", "provider", qpuOK, statusWord(qpuOK),
		map[bool]string{true: "hardware provider credential/broker configured; governed mandate + calibration gates still apply", false: "no QPU provider credential configured (zero-spend local mode)"}[qpuOK],
		map[bool]string{true: "", false: "Provision QPU credentials (or OpenBao broker) and an explicit operator mandate before any hardware dispatch"}[qpuOK],
		map[string]any{"ibm_configured": ibmConfigured, "openbao_configured": strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_ADDR")) != "", "dwave_configured": dwaveConfigured, "air_gapped": airGapped})

	// Optional formal/verification toolchains (local binary/config presence only).
	llvmEnv := strings.TrimSpace(os.Getenv("KUBONA_LLVM_VERIFIER"))
	llvmOK := llvmEnv != ""
	llvmDetail := "optional LLVM verifier not configured (QIR remains truthful textual preview)"
	llvmRem := "Set KUBONA_LLVM_VERIFIER to an allowlisted llvm-as or opt binary to enable bitcode verification"
	if llvmOK {
		llvmDetail = "KUBONA_LLVM_VERIFIER configured (" + filepath.Base(llvmEnv) + ")"
		llvmRem = ""
	}
	add("qir_llvm_verifier", "toolchain", llvmOK, statusWord(llvmOK), llvmDetail, llvmRem,
		map[string]any{"env": "KUBONA_LLVM_VERIFIER", "configured": llvmOK})

	_, hasCadical := exec.LookPath("cadical")
	_, hasKissat := exec.LookPath("kissat")
	_, hasDratTrim := exec.LookPath("drat-trim")
	qecProofToolsOK := (hasCadical == nil || hasKissat == nil) && hasDratTrim == nil
	qecToolsDetail := "DRAT solver/checker absent on host (QEC proofs remain obligation_only)"
	qecToolsRem := "Install cadical/kissat and drat-trim in the bridge/verifier container to enable machine-checked DRAT proofs"
	if qecProofToolsOK {
		qecToolsDetail = "host SAT solver and drat-trim detected"
		qecToolsRem = ""
	}
	add("qec_proof_tools", "toolchain", qecProofToolsOK, statusWord(qecProofToolsOK), qecToolsDetail, qecToolsRem,
		map[string]any{"cadical": hasCadical == nil, "kissat": hasKissat == nil, "drat_trim": hasDratTrim == nil})

	leanImage := strings.TrimSpace(os.Getenv("KUBONA_LEAN_IMAGE"))
	leanOK := leanImage != ""
	leanDetail := "opt-in Lean prover rail uses default container profile when explicitly invoked"
	leanRem := "Configure KUBONA_LEAN_IMAGE (e.g. kubona-lean:4.34.1 or kubona-lean:4.36.0) for formal proof missions"
	if leanOK {
		leanDetail = "Lean prover image configured (" + leanImage + ")"
		leanRem = ""
	}
	add("lean_prover", "toolchain", leanOK, statusWord(leanOK), leanDetail, leanRem,
		map[string]any{"env": "KUBONA_LEAN_IMAGE", "configured": leanOK})

	// BioAlign accelerated Rust core & opt-in sandboxed external engine adapters.
	bioRustBin := strings.TrimSpace(os.Getenv("KUBONA_BIOALIGN_RUST_BIN"))
	bioRustOK := false
	if bioRustBin != "" {
		if st, err := os.Stat(bioRustBin); err == nil && !st.IsDir() {
			bioRustOK = true
		}
	} else {
		for _, cand := range []string{
			"platform/crates/bioalign-core/target/release/bioalign-core",
			"../crates/bioalign-core/target/release/bioalign-core",
			"crates/bioalign-core/target/release/bioalign-core",
		} {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				bioRustBin = cand
				bioRustOK = true
				break
			}
		}
		if !bioRustOK {
			if p, err := exec.LookPath("bioalign-core"); err == nil {
				bioRustBin = p
				bioRustOK = true
			}
		}
	}
	bioRustDetail := "bioalign-core Rust accelerator not built (Python deterministic fallback active)"
	bioRustRem := "Build platform/crates/bioalign-core with cargo build --release or set KUBONA_BIOALIGN_RUST_BIN"
	if bioRustOK {
		bioRustDetail = "bioalign-core Rust release binary available (" + filepath.Base(bioRustBin) + ")"
		bioRustRem = ""
	}
	add("bioalign_rust_core", "toolchain", bioRustOK, statusWord(bioRustOK), bioRustDetail, bioRustRem,
		map[string]any{"env": "KUBONA_BIOALIGN_RUST_BIN", "configured": bioRustOK})

	viaSandbox := envTruthyValue(os.Getenv("KUBONA_BIOALIGN_ENABLE_VIA_ALIGN"))
	add("bioalign_via_align_sandbox", "sandbox", viaSandbox, statusWord(viaSandbox),
		map[bool]string{true: "opt-in via-align gVisor sandbox adapter enabled", false: "opt-in via-align sandbox disabled by default (Apache-2.0 unmaintained binary requires gVisor isolation)"}[viaSandbox],
		map[bool]string{true: "", false: "Build Dockerfile.bioalign-engines and set KUBONA_BIOALIGN_ENABLE_VIA_ALIGN=1 to enable"}[viaSandbox],
		map[string]any{"env": "KUBONA_BIOALIGN_ENABLE_VIA_ALIGN", "opt_in": true})

	foldseekSandbox := envTruthyValue(os.Getenv("KUBONA_BIOALIGN_ENABLE_FOLDSEEK"))
	add("bioalign_foldseek_sandbox", "sandbox", foldseekSandbox, statusWord(foldseekSandbox),
		map[bool]string{true: "opt-in Foldseek isolated container adapter enabled (GPL-3.0 boundary respected)", false: "opt-in Foldseek sandbox disabled by default (GPL-3.0 licence isolation)"}[foldseekSandbox],
		map[bool]string{true: "", false: "Build Dockerfile.bioalign-engines and set KUBONA_BIOALIGN_ENABLE_FOLDSEEK=1 to enable"}[foldseekSandbox],
		map[string]any{"env": "KUBONA_BIOALIGN_ENABLE_FOLDSEEK", "opt_in": true, "licence": "GPL-3.0-isolated"})

	// Reviewed MCP servers exposed by the gateway, each mapped to the real
	// server-local dependency it needs (contracts, ledger, bridge, literature).
	// Never probes external networks or exposes credentials.
	nodeOK := map[string]bool{
		"contracts_dir": contractsOK, "ledger": ledgerOK, "bridge": bridgeOK,
		"literature": literatureOK, "llm_provider": llmNodeOK,
	}
	remByNode := map[string]string{
		"contracts_dir": "Set KUBONA_CONTRACTS_DIR", "ledger": "Start kubonad with its ledger",
		"bridge":     "Connect the quantum bridge transport",
		"literature": "Enable the literature sidecar or offline fixture/cache",
	}
	mcpServers := []struct {
		name     string
		requires []string
	}{
		{"compiler", []string{"contracts_dir"}},
		{"control", []string{"ledger"}},
		{"cost", []string{"ledger", "contracts_dir"}},
		{"crypto_audit", []string{"contracts_dir"}},
		{"execution", []string{"bridge", "ledger", "contracts_dir"}},
		{"literature", []string{"literature"}},
		{"provenance", []string{"ledger"}},
		{"science", []string{"bridge", "ledger", "contracts_dir"}},
		{"world", []string{"ledger", "contracts_dir"}},
	}
	for _, srv := range mcpServers {
		missing := []string{}
		remediation := []string{}
		for _, req := range srv.requires {
			if !nodeOK[req] {
				missing = append(missing, req)
				if r := remByNode[req]; r != "" {
					remediation = append(remediation, r)
				}
			}
		}
		ok := len(missing) == 0
		detail := "required dependencies available: " + strings.Join(srv.requires, ", ")
		if !ok {
			detail = "missing dependencies: " + strings.Join(missing, ", ")
		}
		add("mcp_"+srv.name, "mcp_server", ok, statusWord(ok), detail, strings.Join(remediation, "; "),
			map[string]any{"server": srv.name, "requires": srv.requires, "missing": missing})
	}

	available := map[string]bool{}
	availableAny := map[string]any{}
	for _, node := range nodes {
		id, _ := node["id"].(string)
		a, ok := node["available"].(bool)
		available[id] = ok && a
		if ok {
			availableAny[id] = a
		} else {
			availableAny[id] = nil
		}
	}
	capDef := func(id, label string, requires []string, remediation map[string]string) map[string]any {
		missing := []string{}
		for _, req := range requires {
			if !available[req] {
				missing = append(missing, req)
			}
		}
		rems := []string{}
		for _, req := range missing {
			if r := remediation[req]; r != "" {
				rems = append(rems, r)
			}
		}
		ok := len(missing) == 0
		return map[string]any{
			"id": id, "label": label, "available": ok, "status": statusWord(ok),
			"requires": requires, "missing": missing, "remediation": rems,
		}
	}
	rems := map[string]string{
		"contracts_dir": "Set KUBONA_CONTRACTS_DIR", "bridge": "Connect the quantum bridge transport",
		"ledger": "Start kubonad with its ledger", "reviewer_key": "Commission KUBONA_REVIEWER_PRIVKEY_HEX",
		"llm_provider": "Configure an enabled LLM provider/model", "llm_eval_card": "Run a bounded decision eval",
		"literature": "Enable the literature sidecar or offline fixture/cache", "quantum_hardware_credentials": "Provision QPU credentials",
		"qir_llvm_verifier": "Configure KUBONA_LLVM_VERIFIER", "qec_proof_tools": "Install cadical/kissat + drat-trim",
		"lean_prover": "Configure KUBONA_LEAN_IMAGE",
	}
	capabilities := []map[string]any{
		capDef("guided_experiments", "Guided experiment execution (VQE/PES/QEC/chemistry guided kinds)", []string{"bridge", "ledger", "contracts_dir"}, rems),
		capDef("bio_align", "BioAlign C-alpha protein structural alignment & search (computational-only)", []string{"bridge", "ledger", "contracts_dir"}, rems),
		capDef("chemistry_specialized", "Specialized chemistry routes (QPE/QSE/embedding/vibrational/dynamics/NMR/PBC)", []string{"bridge", "ledger", "contracts_dir"}, rems),
		capDef("qec_discovery", "QEC discovery rail and report linter", []string{"bridge", "ledger", "contracts_dir"}, rems),
		capDef("qec_drat_proof_verification", "Machine-checked QEC DRAT proof verification", []string{"bridge", "ledger", "qec_proof_tools"}, rems),
		capDef("qir_llvm_validation", "LLVM-verified QIR bitcode validation", []string{"qir_llvm_verifier"}, rems),
		capDef("lean_formal_verification", "Sandboxed Lean 4 formal proof verification", []string{"lean_prover"}, rems),
		capDef("publication_workflow", "Manuscript drafting/verification/signoff/deposit staging", []string{"ledger", "contracts_dir", "reviewer_key", "bridge"}, rems),
		capDef("research_pipeline", "PRA research kernel, memory and receipts", []string{"bridge", "ledger"}, rems),
		capDef("mcp_gateway", "MCP Streamable HTTP gateway", []string{"bridge", "ledger", "contracts_dir"}, rems),
		capDef("llm_copilot_chat", "LLM copilot chat/completions", []string{"llm_provider"}, rems),
		capDef("llm_decision_routing", "Evaluated LLM role routing", []string{"llm_provider", "llm_eval_card"}, rems),
		capDef("literature_search", "Literature grounding/search", []string{"literature"}, rems),
	}
	return map[string]any{
		"schema":       "kubona.dependency-readiness/v1",
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"probe_policy": "server-local configuration/runtime state only; no external network probe and no secret values",
		"nodes":        nodes,
		"capabilities": capabilities,
	}
}

func statusWord(ok bool) string {
	if ok {
		return "available"
	}
	return "unavailable"
}

func envTruthyValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
