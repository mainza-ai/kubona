package api

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/evals"
	"github.com/mainza-ai/kubona/core/pkg/rates"
	"github.com/mainza-ai/kubona/core/pkg/sandbox"
)

// Onboarding / go-live checklist: read-only operational status derived from
// real process configuration and probes (never secret values). The console
// renders this as the first-boot operator checklist; `local-deployment-check.sh`
// remains the shell acceptance gate.

type onboardingItem struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Status      string `json:"status"` // ok | warn | action_required
	Code        string `json:"code,omitempty"`
	Detail      string `json:"detail"`
	Remediation string `json:"remediation"`
	Docs        string `json:"docs"`
}

func envSet(name string) bool { return strings.TrimSpace(os.Getenv(name)) != "" }

func (s *Server) buildOnboardingChecklist(r *http.Request) map[string]any {
	var items []onboardingItem
	add := func(it onboardingItem) { items = append(items, it) }

	if envSet("KUBONA_API_TOKEN") && !staticAPITokenAllowed() {
		add(onboardingItem{ID: "api_token", Label: "Operator API token", Status: "warn",
			Detail:      "KUBONA_API_TOKEN is configured but static bearer auth is disabled in production; use session login or opaque kbt_ tokens.",
			Remediation: "Prefer opaque agent tokens / Ed25519 session login; set KUBONA_ALLOW_STATIC_API_TOKEN=1 only as explicit break-glass.",
			Docs:        "docs/local-deployment.md#2-first-boot"})
	} else if envSet("KUBONA_API_TOKEN") {
		add(onboardingItem{ID: "api_token", Label: "Operator API token", Status: "ok",
			Detail: "KUBONA_API_TOKEN is configured; bearer-gated writes are available."})
	} else {
		add(onboardingItem{ID: "api_token", Label: "Operator API token", Status: "action_required",
			Detail:      "KUBONA_API_TOKEN is unset; bearer-gated writes answer 503 by design.",
			Remediation: "Generate with `openssl rand -hex 32` and set KUBONA_API_TOKEN in .env.",
			Docs:        "docs/local-deployment.md#2-first-boot"})
	}
	if envSet("KUBONA_SECRET_KEY") {
		add(onboardingItem{ID: "secret_key", Label: "Secret sealing key", Status: "ok",
			Detail: "KUBONA_SECRET_KEY is configured; provider keys/PQC seeds seal with enc:v2."})
	} else {
		add(onboardingItem{ID: "secret_key", Label: "Secret sealing key", Status: "action_required",
			Detail:      "KUBONA_SECRET_KEY is unset; production stored provider-key writes and PQC seed sealing refuse.",
			Remediation: "Generate with `openssl rand -hex 32` and set KUBONA_SECRET_KEY in .env.",
			Docs:        "docs/local-deployment.md#2-first-boot"})
	}
	if s != nil && s.reviewerKeyConfiguredNow() {
		add(onboardingItem{ID: "reviewer_key", Label: "Reviewer signing key", Status: "ok",
			Detail: "An active reviewer signing key resolves (KUBONA_KEYRING_PATH or KUBONA_REVIEWER_PRIVKEY_HEX); ledger/mandate signing uses it live."})
	} else if os.Getenv("KUBONA_ALLOW_EPHEMERAL_SIGNER") == "1" {
		add(onboardingItem{ID: "reviewer_key", Label: "Reviewer signing key", Status: "warn",
			Detail:      "Ephemeral dev signer is active (KUBONA_ALLOW_EPHEMERAL_SIGNER=1); signatures do not survive restart.",
			Remediation: "Generate a persistent reviewer key with `kubonad keygen` and set KUBONA_REVIEWER_PRIVKEY_HEX.",
			Docs:        "docs/local-deployment.md#2-first-boot"})
	} else {
		add(onboardingItem{ID: "reviewer_key", Label: "Reviewer signing key", Status: "action_required",
			Detail:      "No configured reviewer key; production signing rails refuse an ephemeral signer.",
			Remediation: "Run `kubonad keygen --sealed-out /secure/reviewer.key --kid rev-1` + `kubonad keyring add-ed25519`, or set KUBONA_REVIEWER_PRIVKEY_HEX in .env.",
			Docs:        "docs/local-deployment.md#2-first-boot"})
	}

	if err := rates.Validate(time.Now()); err != nil {
		add(onboardingItem{ID: "rate_card", Label: "Runtime rate card", Status: "action_required",
			Detail:      "Rate card invalid/stale: " + err.Error(),
			Remediation: "Update the runtime card via KUBONA_RATE_CARD_PATH/KUBONA_RATE_CARD_URL (see docs/rate-cards.md).",
			Docs:        "docs/rate-cards.md"})
	} else {
		add(onboardingItem{ID: "rate_card", Label: "Runtime rate card", Status: "ok",
			Detail: "Active card is valid; source=" + rates.Source() + "."})
	}

	hybrid := envSet("KUBONA_BACKUP_HYBRID_RECIPIENTS")
	age := envSet("KUBONA_BACKUP_AGE_RECIPIENT")
	plaintextAck := os.Getenv("KUBONA_BACKUP_PLAINTEXT_ACK") == "1"
	const backupMaxAgeHours = 26.0
	backupDir := strings.TrimSpace(os.Getenv("KUBONA_BACKUP_DIR"))
	backupEvidenceObserved := scanBackupDir(backupDir)
	backupCount := backupEvidenceObserved.Count
	backupOK := backupEvidenceObserved.Count > 0
	newestBackup := backupEvidenceObserved.NewestName
	backupAge := 0.0
	if backupOK {
		backupAge = time.Since(backupEvidenceObserved.LatestAt).Seconds()
	}
	encryptedArtifact := backupOK && backupEvidenceObserved.EncryptedCount > 0 && (strings.HasSuffix(newestBackup, ".age") || strings.HasSuffix(newestBackup, ".kbenv"))
	backupAgeText := "Newest artifact is " + time.Duration(backupAge*float64(time.Second)).Round(time.Second).String() + " old (" + strconv.Itoa(backupCount) + " artifact(s))."
	backupState := "missing"
	var latestArtifactAt any
	if !backupEvidenceObserved.LatestAt.IsZero() {
		latestArtifactAt = backupEvidenceObserved.LatestAt.UTC().Format(time.RFC3339)
	}
	switch {
	case backupOK && encryptedArtifact:
		format := "hybrid envelope (.kbenv)"
		if strings.HasSuffix(newestBackup, ".age") {
			format = "age (.age, legacy-readable)"
		}
		backupState = "verified"
		add(onboardingItem{ID: "backup", Label: "Encrypted backup", Status: "ok",
			Detail: format + " artifact verified present: " + newestBackup + ". " + backupAgeText})
	case backupOK && !encryptedArtifact:
		backupState = "plaintext"
		add(onboardingItem{ID: "backup", Label: "Encrypted backup", Status: "warn",
			Detail:      "Plaintext backup artifact present: " + newestBackup + ". " + backupAgeText,
			Remediation: "Configure KUBONA_BACKUP_HYBRID_RECIPIENTS (preferred) or KUBONA_BACKUP_AGE_RECIPIENT and keep the explicit plaintext waiver only if intentional.",
			Docs:        "docs/backup-restore.md"})
	case hybrid:
		backupState = "configured_only"
		add(onboardingItem{ID: "backup", Label: "Encrypted backup", Status: "warn", Code: "configured_only",
			Detail:      "Hybrid X25519+ML-KEM-768 backup recipient configured, but no verified backup artifact exists yet in KUBONA_BACKUP_DIR (configured_only).",
			Remediation: "Run the backup profile / `kubonad backup` and verify an artifact with `kubonad backup-status --dir <dir> --max-age 26h`.",
			Docs:        "docs/backup-restore.md"})
	case age:
		backupState = "configured_only"
		add(onboardingItem{ID: "backup", Label: "Encrypted backup", Status: "warn", Code: "configured_only",
			Detail:      "Legacy age recipient configured (readable target format; hybrid envelope preferred) but no verified backup artifact exists yet in KUBONA_BACKUP_DIR (configured_only).",
			Remediation: "Run the backup profile / `kubonad backup` and verify an artifact with `kubonad backup-status --dir <dir> --max-age 26h`.",
			Docs:        "docs/backup-restore.md"})
	case plaintextAck:
		backupState = "plaintext_waiver"
		add(onboardingItem{ID: "backup", Label: "Encrypted backup", Status: "warn",
			Detail:      "Plaintext same-host backup waiver is active (KUBONA_BACKUP_PLAINTEXT_ACK=1) but no artifact exists yet in KUBONA_BACKUP_DIR.",
			Remediation: "Configure KUBONA_BACKUP_HYBRID_RECIPIENTS (preferred) or KUBONA_BACKUP_AGE_RECIPIENT and remove the waiver.",
			Docs:        "docs/backup-restore.md"})
	default:
		add(onboardingItem{ID: "backup", Label: "Encrypted backup", Status: "action_required",
			Detail:      "No backup recipient configured and no plaintext waiver; the backup profile refuses to start.",
			Remediation: "Set KUBONA_BACKUP_HYBRID_RECIPIENTS (or KUBONA_BACKUP_AGE_RECIPIENT) and start `--profile backup`.",
			Docs:        "docs/backup-restore.md"})
	}
	if backupOK && backupAge > backupMaxAgeHours*3600 {
		if backupState == "verified" {
			backupState = "stale"
		}
		add(onboardingItem{ID: "backup_freshness", Label: "Backup freshness", Status: "warn",
			Detail:      "Newest backup artifact is older than 26h; check the backup profile health.",
			Remediation: "Inspect `docker logs` for the backup service and `kubonad backup-status --dir /backups --max-age 26h`.",
			Docs:        "docs/backup-restore.md"})
	}

	if envSet("KUBONA_OPENBAO_ADDR") {
		add(onboardingItem{ID: "openbao", Label: "OpenBao secret broker (optional)", Status: "ok",
			Detail: "KUBONA_OPENBAO_ADDR is configured for tenant credential leases."})
	} else {
		add(onboardingItem{ID: "openbao", Label: "OpenBao secret broker (optional)", Status: "warn",
			Detail:      "OpenBao broker address is unset; secret-lease rail reports unavailable.",
			Remediation: "Optional: start `--profile openbao` and configure KUBONA_OPENBAO_ADDR/ROLE_ID/SECRET_ID.",
			Docs:        "docs/openbao-production.md"})
	}

	sandboxOK := false
	sandboxDetail := "Sandbox sidecar socket is unset; autoresearch code execution stays unavailable."
	if sock := strings.TrimSpace(os.Getenv(sandbox.SidecarSocketEnv)); sock != "" {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		ok, reason := sandbox.NewSidecarClient(sock).Health(ctx)
		cancel()
		sandboxOK = ok
		if ok {
			sandboxDetail = "sandboxd health is ok (" + sock + ")."
		} else {
			sandboxDetail = "sandboxd is unavailable: " + reason
		}
	}
	if sandboxOK {
		add(onboardingItem{ID: "sandbox", Label: "Autoresearch sandbox (optional)", Status: "ok", Detail: sandboxDetail})
	} else {
		add(onboardingItem{ID: "sandbox", Label: "Autoresearch sandbox (optional)", Status: "warn",
			Detail:      sandboxDetail,
			Remediation: "Optional: run the sandbox profile on a gVisor host (or explicit dev runc fallback).",
			Docs:        "docs/local-deployment.md#autoresearch-sandbox-opt-in-gvisor"})
	}

	// L-09: make LLM role-routing evaluation readiness explicit. A fresh
	// install has no recorded model cards; /api/llm/route returns
	// needs_evaluation until a bounded eval is recorded (CLI below). This is a
	// readiness warning, not a boot blocker.
	if s != nil && s.llmSettings != nil {
		prov, model, err := s.llmSettings.GetModelForRole("copilot")
		if err == nil && strings.TrimSpace(string(prov)) != "" && strings.TrimSpace(model) != "" {
			set, lerr := evals.Load("copilot")
			if lerr != nil {
				add(onboardingItem{ID: "llm_eval", Label: "LLM decision eval", Status: "warn",
					Detail:      "Copilot fixtures unavailable: " + lerr.Error(),
					Remediation: "Rebuild the core binary with embedded eval fixtures; measured routing stays fail-closed.",
					Docs:        "platform/console/README.md"})
			} else {
				status := s.evalStore.Status(set, "copilot", string(prov), model)
				if status.Status == evals.StatusEvaluated {
					add(onboardingItem{ID: "llm_eval", Label: "LLM decision eval", Status: "ok",
						Detail: "Copilot model " + string(prov) + "/" + model + " has a recorded decision evaluation (Brier/ECE available)."})
				} else {
					add(onboardingItem{ID: "llm_eval", Label: "LLM decision eval", Status: "warn",
						Detail:      "No current decision evaluation for active copilot model " + string(prov) + "/" + model + "; /api/llm/route returns needs_evaluation until evaluated.",
						Remediation: "Run a bounded live eval: kubonad eval-llm --role copilot --live --provider " + string(prov) + " --model " + model + " --db <kubona.db> --dir <evals dir> (or supply a recorded prediction file).",
						Docs:        "platform/console/README.md"})
				}
			}
		} else {
			add(onboardingItem{ID: "llm_eval", Label: "LLM decision eval", Status: "warn",
				Detail:      "No active copilot provider/model resolved; measured routing is unavailable until an LLM provider is configured.",
				Remediation: "Configure an LLM provider and copilot role in Settings, then run `kubonad eval-llm --role copilot --live --provider <provider> --model <model>`.",
				Docs:        "platform/console/README.md"})
		}
	} else {
		add(onboardingItem{ID: "llm_eval", Label: "LLM decision eval", Status: "warn",
			Detail:      "LLM settings store unavailable; decision-eval routing readiness cannot be established.",
			Remediation: "Start kubonad with its ledger/settings store; measured routing requires recorded eval cards.",
			Docs:        "platform/console/README.md"})
	}

	declared := singleLabDeclared()
	llvmVerifier := strings.TrimSpace(os.Getenv("KUBONA_LLVM_VERIFIER"))
	if llvmVerifier == "" {
		add(onboardingItem{ID: "qir_llvm_verifier", Label: "QIR LLVM verifier (optional)", Status: "warn",
			Detail:      "KUBONA_LLVM_VERIFIER is unset; QIR analysis stays a truthful source-parsed preview with llvm_validated=false.",
			Remediation: "Set KUBONA_LLVM_VERIFIER to a local llvm-as or opt binary to enable bounded module verification; leaving it unset keeps preview labels.",
			Docs:        "docs/local-deployment.md"})
	} else if resolved, err := exec.LookPath(llvmVerifier); err != nil {
		add(onboardingItem{ID: "qir_llvm_verifier", Label: "QIR LLVM verifier (optional)", Status: "warn",
			Detail:      "Configured KUBONA_LLVM_VERIFIER does not resolve to an executable; QIR outputs remain previews with llvm_validated=false.",
			Remediation: "Install llvm-as or opt and point KUBONA_LLVM_VERIFIER at it, or unset it for preview-only operation.",
			Docs:        "docs/local-deployment.md"})
	} else {
		add(onboardingItem{ID: "qir_llvm_verifier", Label: "QIR LLVM verifier (optional)", Status: "ok",
			Detail: "Configured LLVM verifier resolves (" + filepath.Base(resolved) + "); QIR validation runs with a bounded timeout and truthful preview fallback."})
	}

	single := s != nil && s.singleTenantStore()
	if declared && single {
		add(onboardingItem{ID: "lab_mode", Label: "Lab posture", Status: "ok",
			Detail: "KUBONA_SINGLE_LAB=1 and the ledger holds at most one tenant (local_private)."})
	} else if declared && !single {
		add(onboardingItem{ID: "lab_mode", Label: "Lab posture", Status: "warn",
			Detail:      "KUBONA_SINGLE_LAB=1 is declared but the ledger holds multi-lab data; the daemon operates as multi_lab without deleting data.",
			Remediation: "Archive/reset the compose volume for a fresh single-lab state (`scripts/reset-compose-state.sh`), or intentionally pass `--allow-multi-lab`.",
			Docs:        "docs/local-deployment.md#reset-a-compose-ledger"})
	} else {
		add(onboardingItem{ID: "lab_mode", Label: "Lab posture", Status: "ok",
			Detail: "Multi-lab posture declared (KUBONA_SINGLE_LAB=0); authentication is required for lab operations."})
	}

	counts := map[string]int{"ok": 0, "warn": 0, "action_required": 0}
	for _, it := range items {
		counts[it.Status]++
	}
	if items == nil {
		items = []onboardingItem{}
	}
	return map[string]any{
		"ok":           true,
		"launch_ready": counts["action_required"] == 0,
		"items":        items,
		"counts":       counts,
		"backup": map[string]any{
			"status":             backupState,
			"verified_artifacts": backupEvidenceObserved.EncryptedCount,
			"artifacts_observed": backupCount,
			"latest_artifact_at": latestArtifactAt,
			"max_age_hours":      backupMaxAgeHours,
			"dir_configured":     backupDir != "",
		},
		"lab_mode":     map[string]any{"single_lab_declared": declared, "single_lab_effective": single},
		"generated_at": time.Now().UTC().Format(time.RFC3339),
	}
}

func (s *Server) handleOnboardingChecklist(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		WriteAPIError(w, "method_not_allowed", "method not allowed", nil)
		return
	}
	writeJSON(w, http.StatusOK, s.buildOnboardingChecklist(r))
}
