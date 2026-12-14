package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mainza-ai/kubona/core/pkg/agents"
	"github.com/mainza-ai/kubona/core/pkg/autoresearch"
	"github.com/mainza-ai/kubona/core/pkg/cost"
	"github.com/mainza-ai/kubona/core/pkg/disk"
	"github.com/mainza-ai/kubona/core/pkg/epistemics"
	"github.com/mainza-ai/kubona/core/pkg/evals"
	"github.com/mainza-ai/kubona/core/pkg/fidelity"
	"github.com/mainza-ai/kubona/core/pkg/hf"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/labworker"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/mandates"
	"github.com/mainza-ai/kubona/core/pkg/memory"
	"github.com/mainza-ai/kubona/core/pkg/metasearch"
	"github.com/mainza-ai/kubona/core/pkg/qir"
	"github.com/mainza-ai/kubona/core/pkg/rates"
	"github.com/mainza-ai/kubona/core/pkg/sandbox"
	"github.com/mainza-ai/kubona/core/pkg/secret"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/skills"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
	"github.com/mainza-ai/kubona/core/pkg/tools"
	"github.com/mainza-ai/kubona/core/pkg/tracing"
	"github.com/mainza-ai/kubona/core/pkg/vault"
	"github.com/mainza-ai/kubona/core/pkg/version"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
	pb "github.com/mainza-ai/kubona/core/proto"
)

type Server struct {
	httpMetrics   *httpMetrics
	ledger        *ledger.Ledger
	labWorkerMu   sync.RWMutex
	labWorker     *labworker.Worker
	sessionMgr    *session.Manager
	tenantMgr     *tenants.Manager
	jobRunner     *jobs.Runner
	supervisor    *supervisor.Supervisor
	watchdog      *watchdog.TaskWatchdog
	collective    *agents.AgentCollective
	a2aServer     *agents.A2AServer
	fidelityGate  *fidelity.FidelityGate
	epistemicGate *epistemics.EpistemicGate
	harnessReg    *autoresearch.HarnessRegistry
	llmSettings   *llm.Settings
	llmClient     *llm.Client
	// hypothesisCompleter is the proposer's LLM seam (AG-2b). Nil disables
	// model proposals; diagnostics always remain.
	hypothesisCompleter HypothesisCompleter
	quantumSettings     *QuantumSettings
	quantumCanaryCache  *canaryCache
	providerQueueMu     sync.RWMutex
	providerQueue       map[string]providerQueueSnapshot
	toolRegistry        *tools.Registry
	skillStore          *skills.Store
	skillStoreMu        sync.RWMutex
	evalStore           evals.Store
	memoryStore         *memory.HindsightStore
	streamHub           *streamHub
	streamHubMu         sync.Mutex
	metaSearchEngine    *metasearch.MetaSearchEngine
	sandboxRunner       *sandbox.SandboxRunner
	autoresearchMu      sync.RWMutex
	activeAutoloops     map[string]*autoresearch.LoopEngine
	mux                 *http.ServeMux

	// Hugging Face Hub client & Custom Agent Registry
	hfClient     *hf.HubClient
	customAgents *agents.CustomAgentRegistry

	// S4: server-side lease registry. The /api/vault/leases endpoint mints
	// HMAC receipts; the lease objects live here so issued leases are
	// consumable and revocable (previously tested but unwired).
	vaultLeases *vault.VaultClient

	// Post-quantum cryptography keypair & QIR compiler
	pqcKeypair  *mandates.RecipientKeypair
	qirCompiler *qir.Compiler

	// Human-reviewer mandate signing key. In production this MUST be loaded from
	// KUBONA_REVIEWER_PRIVKEY_HEX (see loadReviewerKey); reviewerKeyConfigured
	// reports whether the key came from the environment. An ephemeral dev key is
	// generated otherwise and handleMandateSign refuses to use it unless
	// KUBONA_ALLOW_EPHEMERAL_SIGNER=1 (tests / local dev only).
	signerPubKey          ed25519.PublicKey
	signerPrivKey         ed25519.PrivateKey
	reviewerKeyConfigured bool

	// Edge rate limiters (B0-2): per-server instances so tests stay
	// isolated; see edge_auth.go for budgets.
	signLimiter   *rateLimiter
	missionLocks  sync.Map // map[missionID]*sync.Mutex for fail-fast concurrent step exclusion (RT-07)
	verifyLimiter *rateLimiter
	// R4: the tenants/grants mutations had no limiter at all. Human-paced
	// budgets — these are operator actions, never machine loops.
	tenantLimiter *rateLimiter
	grantLimiter  *rateLimiter
	// W2.1: ledger-append and supervisor-abort are operator kill-switch /
	// provenance-forging rails — their own human-paced buckets so a spray
	// on one rail never spends another's budget. Reads stay public behind
	// limiters; these writes get edge auth + their own limiter.
	ledgerLimiter *rateLimiter
	abortLimiter  *rateLimiter
	// Auth-session rail (A1): challenge/login/logout/whoami/list/revoke
	// are human-paced; a guessing campaign against /api/auth/login is
	// throttled here and every refusal is ledger-sealed (auditAuth).
	authLimiter *rateLimiter
	// C5b: rerun spends the operator's LLM key and sends prompts off-box
	// when cloud is explicitly enabled. Its own human-paced bucket so a
	// spray cannot burn the global LLM budget or another rail's budget.
	codesignLimiter *rateLimiter
	// Manuscript compose/build/re-review are CPU-bound (pdflatex) and write
	// multi-megabyte artifacts; human-paced so a lab admin cannot queue a
	// build loop. Signoff/deposit are operator-authenticated and not limited.
	manuscriptLimiter *rateLimiter
	// Publication build telemetry (scrape-time render; guarded by mu).
	manuscriptMu           sync.Mutex
	manuscriptBuilds       map[string]int64
	manuscriptBuildSeconds float64
	manuscriptBuildCount   int64
	// Auth sessions: challenge-response login bound to lab admin keys.
	// Set at construction (nil only in tests that never touch auth).
	authSessions *AuthSessionStore

	// S2: disk guard (nil = unguarded, e.g. tests). Set via SetDiskGuard
	// after construction so NewServer's signature never ripples.
	diskGuard *disk.Guard

	// D1/U3: bridge address for the fleet liveness probe (host:port of
	// the Python gRPC bridge). Set via SetBridgeAddr after construction.
	// Empty = unconfigured: fleet reports local_simulator UNKNOWN
	// instead of claiming ONLINE behind a nil client that never fails.
	bridgeAddr string

	// Route policy registry: every pattern registered in registerRoutes is
	// recorded here (via s.route, never s.mux.HandleFunc directly) and
	// pinned 1:1 against the policy table in route_policy.go. A route
	// registered but unlisted fails the policy test — the class this kills
	// is "auth_matrix pins ~10 of ~116 routes while new writers land open".
	registeredRoutes []string
}

// SetDiskGuard attaches the S2 disk guard. Nil detaches (tests).
func (s *Server) SetDiskGuard(g *disk.Guard) {
	s.diskGuard = g
}

// SetBridgeAddr records the Python bridge address for fleet liveness.
func (s *Server) SetBridgeAddr(addr string) {
	s.bridgeAddr = addr
}

// diskBlocked reports whether new work must be refused (503
// storage_blocked). Reads, health, and recovery never consult this —
// the guard freezes admission, never visibility.
func (s *Server) diskBlocked() (blocked bool, reason string) {
	g := s.diskGuard
	if g == nil {
		return false, ""
	}
	snap := g.Snapshot()
	if snap.Level != disk.LevelBlocked {
		return false, ""
	}
	if snap.Reason == "" {
		return true, "disk guard is blocking new work"
	}
	return true, snap.Reason
}

// refuseIfDiskBlocked writes the 503 refusal when blocked. Handlers for
// every new-work entry (spend mutations + chat writes + loop starts)
// call this first: sub-MB bounded writes (canvas, single reads) are
// deliberately ungated — at 1 GB free they always fit, so gating them
// would add failure modes without protection.
func (s *Server) refuseIfDiskBlocked(w http.ResponseWriter) bool {
	if blocked, reason := s.diskBlocked(); blocked {
		w.Header().Set("Retry-After", "30")
		WriteAPIError(w, "storage_blocked", fmt.Sprintf("storage_blocked: %s — new work refused until disk space recovers; reads and recovery stay available", reason), nil)
		return true
	}
	return false
}

// loadReviewerKey returns the human-reviewer ed25519 keypair for mandate
// signing. Production deployments MUST set KUBONA_REVIEWER_PRIVKEY_HEX to the
// hex encoding of either the 64-byte private key or the 32-byte seed. When the
// variable is absent or malformed an ephemeral key is generated for local
// development and configured=false, in which case handleMandateSign refuses to
// sign unless KUBONA_ALLOW_EPHEMERAL_SIGNER=1.
func loadReviewerKey() (ed25519.PublicKey, ed25519.PrivateKey, bool) {
	if hexKey := strings.TrimSpace(os.Getenv("KUBONA_REVIEWER_PRIVKEY_HEX")); hexKey != "" {
		raw, err := hex.DecodeString(hexKey)
		if err == nil {
			switch len(raw) {
			case ed25519.PrivateKeySize:
				priv := ed25519.PrivateKey(append([]byte(nil), raw...))
				if pub, ok := priv.Public().(ed25519.PublicKey); ok {
					return pub, priv, true
				}
			case ed25519.SeedSize:
				priv := ed25519.NewKeyFromSeed(raw)
				return priv.Public().(ed25519.PublicKey), priv, true
			}
		}
	}
	pub, priv, _ := ed25519.GenerateKey(nil)
	return pub, priv, false
}

// ephemeralAllowed reports whether the dev-only ephemeral reviewer signer
// may stand in for a commissioned reviewer key. The flag's own error
// message says "local dev only" — this enforces it: production refuses
// ephemeral authority regardless of the flag. There is deliberately no
// override: commission KUBONA_REVIEWER_PRIVKEY_HEX instead.
func ephemeralAllowed() bool {
	if os.Getenv("KUBONA_ALLOW_EPHEMERAL_SIGNER") != "1" {
		return false
	}
	return os.Getenv("KUBONA_ENV") != "production"
}

// newVaultLeases builds the server-side lease registry (W2.7). When
// KUBONA_VAULT_REVOCATIONS names a file, revocations persist there across
// restarts (a revoked lease stays revoked); unset means dev-only in-memory
// leases. An unusable persistence path fails server construction loudly —
// an undurable revocation must never report success.
// newVaultLeases builds the credential-lease registry. A-01: the durable
// SQLite registry is the source of truth when a ledger database is present;
// the file-backed/dev client remains for nil-db unit paths.
func newVaultLeases(db *sql.DB) *vault.VaultClient {
	if db != nil {
		return vault.NewVaultClientWithDB(db)
	}
	if path := strings.TrimSpace(os.Getenv("KUBONA_VAULT_REVOCATIONS")); path != "" {
		vc, err := vault.NewVaultClientWithPersistence(path)
		if err != nil {
			panic("vault revocations persistence unusable: " + err.Error())
		}
		return vc
	}
	return vault.NewVaultClient()
}

// skillsStore returns the current immutable skill catalogue under the swap
// lock. Writes build a fresh Store and replace the pointer; readers never see
// a partially loaded catalogue.
func (s *Server) skillsStore() *skills.Store {
	s.skillStoreMu.RLock()
	defer s.skillStoreMu.RUnlock()
	return s.skillStore
}

// reloadSkills re-reads the embedded seeds + user directory and re-applies
// the persisted disabled set. The old store stays live until the swap.
func (s *Server) reloadSkills() error {
	next := skills.Load(skills.Options{UserDir: skills.DefaultUserDir()})
	if disabled, err := s.ledger.DisabledSkills(); err == nil {
		next.SetDisabled(disabled)
	} else {
		return err
	}
	s.skillStoreMu.Lock()
	s.skillStore = next
	s.skillStoreMu.Unlock()
	return nil
}

func NewServer(
	l *ledger.Ledger,
	sm *session.Manager,
	jr *jobs.Runner,
	sup *supervisor.Supervisor,
	wd *watchdog.TaskWatchdog,
) *Server {
	pub, priv, configured := loadReviewerKey()

	llmSet, err := llm.LoadSettings(l.DB())
	if err != nil {
		llmSet = llm.DefaultSettings()
	}
	if llmSet.EnsureDefaultRoles() {
		// Persist the backfill so next boot is clean; never overwrites a
		// role the operator explicitly assigned.
		_ = llmSet.Save(l.DB())
	}
	if llmSet.EnsureDefaultProviders() {
		_ = llmSet.Save(l.DB())
	}
	// Boot visibility: the effective model/max-tokens are logged so a stale
	// persisted selection (e.g. a model oMLX no longer serves) is caught at
	// startup, not misdiagnosed mid-session (2026-10-11).
	snap := llmSet.GetSnapshot()
	slog.Info("[Kubona Core] LLM effective", "provider", snap.ActiveProvider, "model", snap.ActiveModel, "max_tokens", snap.MaxTokens)
	// W0.19 production posture: a prod boot with cloud inference and no
	// explicit opt-in refuses here — loudly at startup, never silently
	// exfiltrating prompts mid-session. Dev/test boot is unaffected.
	if err := llmSet.ValidateForProduction(); err != nil {
		log.Fatalf("[Kubona Core] FATAL: %v", err)
	}
	llmCli := llm.NewClient(llmSet)
	// K4: cloud LLM spend accounting. Every metered completion records a
	// ledger event with a heuristic estimate; an optional global dollar
	// cap (KUBONA_LLM_BUDGET_USD) refuses new cloud entries when spent.
	// Local providers never record. Unset cap = track-only (current
	// behavior preserved).
	llmCli.OnSpend = func(rec llm.SpendRecord) {
		payload := map[string]any{
			"provider": rec.Provider, "model": rec.Model,
			"prompt_tokens": rec.PromptTokens, "completion_tokens": rec.CompletionTokens,
			"cached_input_tokens": rec.CachedInputTokens, "cache_write_tokens": rec.CacheWriteTokens,
			"usage_reported": rec.UsageReported, "heuristic": true,
		}
		if rec.CeilingApplied {
			// W0.19: tokens unknown, ceiling billed at the output rate.
			est, ok := llm.EstimateCeilingCostUSD(llm.ProviderType(rec.Provider), rec.Model, rec.CeilingTokens)
			payload["ceiling_applied"] = true
			payload["ceiling_tokens"] = rec.CeilingTokens
			if ok {
				payload["estimated_usd"] = est
			} else {
				payload["estimated_usd"] = nil
			}
		} else if rec.Unmetered {
			// Streams with no usage and no ceiling: flagged, never
			// zero-priced. The budget gate trips on these when capped.
			payload["unmetered"] = true
			payload["estimated_usd"] = nil
		} else {
			est, ok := llm.EstimateCostUSDForSettings(llmSet, llm.ProviderType(rec.Provider), rec.Model, rec.PromptTokens, rec.CompletionTokens, rec.CachedInputTokens, rec.CacheWriteTokens)
			if ok {
				payload["estimated_usd"] = est
			} else {
				payload["estimated_usd"] = nil
			}
		}
		if _, err := l.AppendEventWithSpool("global", "llm_spend_estimated", payload); err != nil {
			slog.Error("[Kubona Core] LLM spend event lost (ledger and spool failed)", "error", err)
		}
	}

	sbCfg := sandbox.DefaultConfig()
	// Host fallback is opt-in, never default: without Docker, agent code
	// refuses to run rather than silently executing on the host. Local
	// dev opts in with KUBONA_ALLOW_HOST_FALLBACK=1 (tests set it where
	// they need host execution, same as the harness unit tests).
	sbCfg.AllowHostFallback = os.Getenv("KUBONA_ALLOW_HOST_FALLBACK") == "1"
	sbRunner := sandbox.NewSandboxRunnerWithConfig(sbCfg)
	metaEngine := metasearch.NewMetaSearchEngineWithLLM(llmCli)
	// K4: proposals persist across restarts (approvals must survive the
	// reboot between review and application).
	metaEngine.SetDB(l.DB())
	pqcKey, err := loadOrCreatePQCKeypair(l)
	if err != nil {
		slog.Warn("[Kubona Core] PQC keypair persistence failed; falling back to ephemeral keypair", "error", err)
		pqcKey, _ = mandates.GenerateRecipientKeypair()
	}
	qirComp := qir.NewCompiler()

	fg := fidelity.NewFidelityGate()
	if jr != nil && jr.FidelityGate() != nil {
		fg = jr.FidelityGate()
	}

	skillStore := skills.Load(skills.Options{UserDir: skills.DefaultUserDir()})
	if disabled, derr := l.DisabledSkills(); derr == nil {
		skillStore.SetDisabled(disabled)
	}

	s := &Server{
		httpMetrics:           newHTTPMetrics(),
		ledger:                l,
		sessionMgr:            sm,
		tenantMgr:             tenants.NewManager(l),
		jobRunner:             jr,
		supervisor:            sup,
		watchdog:              wd,
		collective:            agents.NewAgentCollective(),
		a2aServer:             agents.NewA2AServer("0x89205A3A3b2A69De6Dbf7f01ED13B2108B2c43e7", nil, sbRunner),
		fidelityGate:          fg,
		epistemicGate:         epistemics.NewEpistemicGate(),
		harnessReg:            autoresearch.NewHarnessRegistry(),
		llmSettings:           llmSet,
		llmClient:             llmCli,
		hypothesisCompleter:   llmHypothesisCompleter{client: llmCli},
		quantumSettings:       mustLoadQuantumSettings(l.DB()),
		quantumCanaryCache:    newCanaryCache(),
		providerQueue:         make(map[string]providerQueueSnapshot),
		metaSearchEngine:      metaEngine,
		sandboxRunner:         sbRunner,
		activeAutoloops:       make(map[string]*autoresearch.LoopEngine),
		skillStore:            skillStore,
		evalStore:             evals.Store{Dir: evals.DefaultDir()},
		hfClient:              hf.NewHubClientWithDB("", l.DB()),
		customAgents:          agents.NewCustomAgentRegistryWithDB(l.DB()),
		vaultLeases:           newVaultLeases(l.DB()),
		pqcKeypair:            pqcKey,
		qirCompiler:           qirComp,
		signerPubKey:          pub,
		signerPrivKey:         priv,
		reviewerKeyConfigured: configured,
		signLimiter:           namedRateFromEnv("sign", "KUBONA_RATE_SIGN", 2, 5),
		verifyLimiter:         namedRateFromEnv("verify", "KUBONA_RATE_VERIFY", 20, 50),
		tenantLimiter:         namedRateFromEnv("tenant", "KUBONA_RATE_TENANT", 5, 15),
		grantLimiter:          namedRateFromEnv("grant", "KUBONA_RATE_GRANT", 5, 15),
		ledgerLimiter:         namedRateFromEnv("ledger", "KUBONA_RATE_LEDGER", 5, 15),
		abortLimiter:          namedRateFromEnv("abort", "KUBONA_RATE_ABORT", 5, 15),
		authLimiter:           namedRateFromEnv("auth", "KUBONA_RATE_AUTH", 5, 15),
		codesignLimiter:       namedRateFromEnv("codesign", "KUBONA_RATE_CODESIGN", 1, 3),
		manuscriptLimiter:     namedRateFromEnv("manuscript", "KUBONA_RATE_MANUSCRIPT", 0.5, 5),
		manuscriptBuilds:      map[string]int64{},
		authSessions:          newAuthSessionStore(l.DB()),
		mux:                   http.NewServeMux(),
	}
	// D-01: sign commit-class grant_issued / grant_revoked ledger events.
	s.tenantMgr.SetSigner(priv)

	// Single tool registry: read-only observations the copilot can invoke.
	// Writes keep flowing through the gated paths (launch, mandates).
	s.toolRegistry = s.registerAgentTools()
	// Tribunal turns observe through the same registry (nil-safe: turns
	// proceed text-only when unset).
	s.collective.Tools = s.toolRegistry
	// R2/C3: the collective seals tribunal turns + records obligation
	// cases directly (nil-ledger unit paths are unaffected).
	s.collective.Ledger = l
	s.rehydrateAutoloops()
	// Persistent associative memory (SQLite-backed, tenant-scoped recall).
	// Activates the tribunal recall/retain paths and the recall_memory tool.
	s.memoryStore = memory.NewPersistentHindsightStore(l.DB())
	// Lifetime policy is only real if it runs: decay + tombstone purge.
	s.memoryStore.StartDecayDaemon(context.Background())
	// SSE fan-out: one poll per session per tick, not one per client.
	s.streamHub = newStreamHub(l)
	// Planner replan: settled jobs fold their measured results back into the
	// session campaign. Runs on the job-worker goroutine — pure fold plus
	// ledger writes only, never LLM or bridge calls.
	// R2b: mandate settlement rides first (obligation closure), then the
	// replan fold. The hook never fails the settlement (audit follows
	// evidence): recording errors log, and a post-closure settlement
	// opens a follow-up anomaly obligation instead of rewriting history.
	replan := s.replanCampaignOnSettled
	jr.SetSettledHook(func(j *jobs.Job) {
		s.supervisor.CompleteTrackedJob(j.SessionID, j.ID, "completed")
		s.recordMandateSettlement(j)
		replan(j)
	})
	jr.SetFailureHook(func(j *jobs.Job) {
		s.supervisor.CompleteTrackedJob(j.SessionID, j.ID, "failed")
		s.recordFailedJobResult(j)
	})

	// Ledger-bound A2A execution: delegated tasks run on the jobs runner (one
	// budget rail), never on invented results.
	s.a2aServer.SetTaskExecutor(&bridgeTaskExecutor{runner: jr, sessions: sm, ledger: l, harness: s.harnessReg, sandbox: sbRunner, qir: qirComp, signer: s.signerPrivKey})
	s.a2aServer.SetCustomAgents(s.customAgents)
	// Live tenant autonomy at A2A dispatch (same rule as HTTP dispatch).
	s.a2aServer.SetAutonomyChecker(func(tenantID string) (string, error) {
		t, err := s.tenantMgr.GetTenant(tenantID)
		if err != nil {
			return "", err
		}
		return t.AutonomyLevel, nil
	})
	// Parent-mandate key→tenant binding at A2A submit (same rule as
	// handleMandateVerify: tenant admin or configured reviewer key).
	// Without this a self-signed mandate naming a victim tenant would
	// attribute spend to a lab that never authorized it.
	s.a2aServer.SetMandateKeyChecker(func(tenantID, pubkeyHex string) error {
		lab, err := s.tenantMgr.GetTenant(tenantID)
		if err != nil {
			return err
		}
		if lab.AdminPubkeyHex != "" && strings.EqualFold(lab.AdminPubkeyHex, pubkeyHex) {
			return nil
		}
		if strings.EqualFold(hex.EncodeToString(s.signerPubKey), pubkeyHex) &&
			(s.reviewerKeyConfigured || ephemeralAllowed()) {
			return nil
		}
		return fmt.Errorf("key is not the tenant admin key (bootstrap an admin key or use the reviewer-signed path)")
	})

	// Bootstrap the default lab tenant's admin key from the environment when
	// provided (first-write-wins; sealed in the ledger). The private key never
	// touches the server: only the admin *public* key is configured here.
	// Already-bootstrapped tenants ignore this (rotation needs the current
	// admin's signature via /api/tenants/admin-key).
	if adminHex := strings.TrimSpace(os.Getenv("KUBONA_TENANT_ADMIN_PUBKEY_HEX")); adminHex != "" {
		_, _ = s.tenantMgr.SetAdminKey(tenants.DefaultTenantID, adminHex, nil)
	}

	// Seed sample claim wavefunctions for the Epistemic Manifold
	for _, seed := range epistemics.SeedClaims() {
		if err := s.epistemicGate.RegisterClaim(seed); err != nil {
			slog.Error("[Epistemics] seed claim refused", "error", err)
		}
	}

	// B3: every metered LLM call reserves against the global cap before the
	// wire request (installed on the shared client, so all rails are covered).
	llmCli.SetSpendGuard(&llmBudgetGuard{s: s})

	s.registerRoutes()
	if strings.TrimSpace(os.Getenv("KUBONA_PPROF")) == "1" {
		s.registerPprof()
		slog.Warn("[Kubona Core] pprof enabled: bearer-gated at /debug/pprof/ — disable after diagnosis")
	}
	if err := initAuthSessionTable(l.DB()); err != nil {
		slog.Error("[Auth] session table init failed; login will refuse until the ledger is writable", "error", err)
	}
	if reconciled, rerr := l.ReconcileOrphanMissionSteps(); rerr == nil && reconciled > 0 {
		slog.Info("[Missions] reconciled orphan running steps on startup", "count", reconciled)
	}
	return s
}

func (s *Server) Handler() http.Handler {
	return s.instrument(requestIDAndRecovery(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Global body cap: unbounded write bodies are a cheap memory DoS.
		// Per-route readers may impose tighter limits; none may exceed this.
		// Host allowlist runs before the body is touched: a rebinding name
		// must not read public routes or reach a write handler.
		if !hostAllowed(r.Host) {
			WriteAPIError(w, "forbidden", "host is not allowlisted", nil)
			return
		}
		limit := maxRequestBodyBytes()
		if r.ContentLength > limit {
			WriteAPIError(w, "request_too_large",
				fmt.Sprintf("request body exceeds %d bytes", limit), nil)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if origin := corsAllowOrigin(r); origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			if origin != "*" {
				w.Header().Add("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-ID, Idempotency-Key, Last-Event-ID, X-Kubona-A2A-Token")
		w.Header().Set("Access-Control-Expose-Headers", "Kubona-API-Version")
		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if reason := browserWriteRefusal(r); reason != "" {
			WriteAPIError(w, "forbidden", reason, nil)
			return
		}
		// API v1 is an alias over the same handlers. The legacy /api path
		// stays live; only the prefix is rewritten, never the route meaning.
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			clone := r.Clone(r.Context())
			clone.URL.Path = "/api/" + strings.TrimPrefix(r.URL.Path, "/api/v1/")
			w.Header().Set("Kubona-API-Version", "1")
			r = clone
		}
		s.mux.ServeHTTP(w, r)
	})))
}

// maxRequestBodyBytes is the process-wide write-body ceiling. Override with
// KUBONA_MAX_REQUEST_BODY_BYTES for unusually large (but bounded) imports.
func maxRequestBodyBytes() int64 {
	const def = 64 << 20
	const floor = 1 << 20
	const ceiling = 512 << 20
	raw := strings.TrimSpace(os.Getenv("KUBONA_MAX_REQUEST_BODY_BYTES"))
	if raw == "" {
		return def
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < floor {
		return def
	}
	if n > ceiling {
		return ceiling
	}
	return n
}

// requestIDAndRecovery wraps every route with a request id and a panic
// boundary: one handler bug must not take the daemon down or emit a bare
// connection reset. The id is echoed and logged with the stack.
func requestIDAndRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, span := tracing.Start(r.Context(), r)
		r = r.WithContext(ctx)
		w.Header().Set("traceparent", span.Traceparent())
		w.Header().Set("X-Trace-Id", span.TraceID)
		reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if reqID == "" {
			reqID = uuid.NewString()
		}
		w.Header().Set("X-Request-ID", reqID)
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("http_panic",
					"method", r.Method, "path", r.URL.Path,
					"request_id", reqID, "trace_id", span.TraceID, "span_id", span.SpanID,
					"panic", fmt.Sprint(rec), "stack", string(debug.Stack()))
				WriteAPIError(w, "internal", "internal error (request id "+reqID+")", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// route registers one HTTP pattern AND records it for the route policy
// table (route_policy.go). All registrations must go through here — never
// s.mux.HandleFunc directly — so the policy test sees every route. The
// wrapper (requireBearer / requireA2AAuth / requireBearerForWrites / none)
// is part of the call site: auth posture is visible at registration, not
// buried in handler bodies.
func (s *Server) route(pattern string, handler http.HandlerFunc) {
	s.registeredRoutes = append(s.registeredRoutes, pattern)
	s.mux.HandleFunc(pattern, handler)
}

// RegisteredRoutes returns the patterns registered in registerRoutes, in
// registration order. The policy test pins them 1:1 against the table.
func (s *Server) RegisteredRoutes() []string {
	return append([]string(nil), s.registeredRoutes...)
}

func (s *Server) registerRoutes() {
	s.route("/api/health", s.handleHealth)
	s.route("/metrics", s.requireOperatorBearer(s.handleMetrics))
	s.route("/api/ops/science", s.requireBearer(s.handleScienceMetrics))
	s.route("/api/ops/lab-worker", s.requireBearer(s.handleLabWorkerHealth))
	s.route("/api/ready", s.handleReady)
	s.route("/api/capabilities", s.handleCapabilities)
	// B11: body-free skill catalogue + closed loader faults for Settings.
	s.route("/api/notifications", s.handleNotifications)
	s.route("/api/notifications/preferences", s.handleNotificationPreferences)
	s.route("/api/skills", s.requireOperatorBearerForWrites(s.handleSkills))
	s.route("/api/skills/", s.requireOperatorBearer(s.handleSkillByID))
	// B12: recorded decision-eval status for the model picker (scores only).
	s.route("/api/evals/llm", s.handleEvalLLM)
	s.route("/api/research/capabilities", s.handleResearchCapabilities)
	s.route("/api/research/run", s.requireBearer(s.handleResearchRun))
	s.route("/api/research/lacuna", s.requireBearer(s.handleLiteratureSearch))
	s.route("/api/literature/map/status", s.handleLiteratureMapStatus)
	s.route("/api/sampler/propose", s.handleAlienSamplerPropose)
	s.route("/api/access", s.handleAccess)
	s.route("/api/sessions", s.handleSessions)
	s.route("/api/sessions/refund", s.requireBearer(s.handleSessionRefund))
	s.route("/api/sessions/export", s.handleSessionExport)
	s.route("/api/sessions/import", s.requireBearer(s.handleSessionImport))
	s.route("/api/sessions/context", s.handleSessionContext)
	s.route("/api/sessions/", s.handleSessionByID)
	s.route("/api/campaigns/", s.handleCampaignRoute)
	s.route("/api/chat/messages", s.handleChatMessages)
	s.route("/api/chat/stream", s.handleChatStream)
	s.route("/api/chat/regenerate", s.handleChatRegenerate)
	s.route("/api/chat/rewrite", s.handleChatRewrite)
	s.route("/api/chat/feedback", s.handleChatFeedback)
	s.route("/api/chat/tribunal", s.handleChatTribunal)
	// T-16: resume a tribunal from an exported turn bundle (R4 flow).
	s.route("/api/tribunal/resume", s.handleTribunalResume)
	s.route("/api/obligations/open", s.requireBearer(s.handleObligationsOpen))
	s.route("/api/obligations/", s.requireBearer(s.handleObligationClose))
	s.route("/api/tasks", s.handleTasks)
	s.route("/api/tasks/batch", s.handleTaskBatchRoute)
	s.route("/api/tasks/", s.handleTaskByID)
	s.route("/api/operations/", s.handleOperationStatus)
	s.route("/api/chat/launch", s.handleChatLaunch)
	// B1: server-owned proposals. Mint from stored campaign/message state,
	// read by id, dismiss. Launch names a proposal instead of echoing one.
	// C11: signed run-scoped allowances (mint/list/revoke). Admission enforces.
	s.route("/api/run-allowances", s.requireBearer(s.handleRunAllowances))
	s.route("/api/run-allowances/", s.requireBearer(s.handleRunAllowanceByID))
	s.route("/api/proposals", s.handleProposals)
	s.route("/api/proposals/", s.handleProposalByID)
	s.route("/api/jobs", s.handleJobs)
	s.route("/api/jobs/", s.handleJobByID)
	s.route("/api/experiments", s.handleExperiments)
	s.route("/api/experiments/qaoa/hardware/prepare", s.handleQAOAHardware)
	s.route("/api/experiments/qaoa/hardware", s.handleQAOAHardware)
	s.route("/api/experiments/pes/hardware/prepare", s.handlePrepareHardwarePES)
	s.route("/api/experiments/pes/hardware", s.handleHardwarePES)
	s.route("/api/experiments/vqe/hardware/prepare", s.handlePrepareHardwareVQE)
	s.route("/api/experiments/vqe/hardware", s.handleHardwareVQE)
	s.route("/api/experiments/spin-chain/hardware/prepare", s.handlePrepareSpinChainHardware)
	s.route("/api/experiments/spin-chain/hardware", s.handleSpinChainHardware)
	s.route("/api/experiments/qec/hardware/prepare", s.handlePrepareQECHardware)
	s.route("/api/experiments/qec/hardware", s.handleQECHardware)
	s.route("/api/experiments/hardware/preflight", s.handleHardwarePreflight)
	s.route("/api/loops", s.requireBearer(s.handleLoops))
	s.route("/api/loops/", s.requireBearer(s.handleLoopActions))
	s.route("/api/events", s.handleEvents)
	s.route("/api/memory/recall", s.requireBearer(s.handleMemoryRecall))
	s.route("/api/memory/retain", s.requireBearer(s.handleMemoryRetain))
	s.route("/api/memory/retract", s.requireBearer(s.handleMemoryRetract))
	s.route("/api/memory/consolidate", s.requireBearer(s.handleMemoryConsolidate))

	// New Observatory control plane endpoints
	s.route("/api/agents", s.handleAgents)
	s.route("/api/fidelity", s.handleFidelity)
	s.route("/api/epistemics", s.handleEpistemics)
	s.route("/api/fleet", s.handleFleet)
	s.route("/api/fleet/calibration/refresh", s.requireBearer(s.handleCalibrationRefresh))
	s.route("/api/radar", s.handleRadar)
	s.route("/api/ledger/verify", s.requireBearer(s.handleLedgerVerify))
	s.route("/api/mandates/sign", s.requireBearer(s.handleMandateSign))
	// Mandate verification is bearer-gated (2026-10-26 audit): the handler
	// appends a ledger event + obligation, so the old "no state change"
	// justification for leaving it public was false. Rate limiting remains
	// inside the handler as a second layer.
	s.route("/api/mandates/verify", s.requireBearer(s.handleMandateVerify))
	// Session auth (A1): challenge-response login bound to lab admin keys.
	// Challenge + whoami stay public (no identity exists yet); login is
	// rate-limited with ledger-sealed refusals; whoami/sessions/revoke
	// need a session except logout, which always succeeds.
	s.route("/api/auth/challenge", s.handleAuthChallenge)
	s.route("/api/auth/login", s.handleAuthLogin)
	s.route("/api/auth/logout", s.handleAuthLogout)
	s.route("/api/auth/whoami", s.handleAuthWhoami)
	s.route("/api/auth/sessions", s.handleAuthSessions)
	s.route("/api/auth/revoke", s.handleAuthRevoke)
	s.route("/api/harnesses", s.handleHarnesses)
	s.route("/api/results/notebooks", s.handleNotebooks)
	s.route("/api/literature", s.handleLiterature)

	// Autoresearch Loop & Section 13 Meta-Search Endpoints
	s.route("/api/autoresearch/harnesses", s.handleAutoresearchHarnesses)
	// C-13: static per-domain mission step schemas for the console builders.
	s.route("/api/missions/schemas", s.handleMissionSchemas)
	s.route("/api/autoresearch/start", s.handleAutoresearchStart)
	s.route("/api/autoresearch/loops", s.handleAutoresearchLoops)
	s.route("/api/autoresearch/loops/", s.handleAutoresearchLoopAction)
	s.route("/api/metasearch/proposals", s.handleMetasearchProposals)
	// J3: meta-approve/reject/apply are capability mutations (they mark
	// strategy changes approved and resume loops). The signer field is an
	// attribution label, not authentication — the bearer token proves
	// operator possession. Unauthenticated callers get 401 before any
	// proposal state is touched. Listing stays public (read-only).
	s.route("/api/metasearch/approve", s.requireBearer(s.handleMetasearchApprove))
	s.route("/api/metasearch/reject", s.requireBearer(s.handleMetasearchReject))
	s.route("/api/metasearch/apply", s.requireBearer(s.handleMetasearchApply))

	// Hybrid LLM Configuration Plane endpoints. Settings reads stay public;
	// settings writes (provider/endpoint flips redirect prompts+secrets) are
	// bearer-gated HERE at registration — see requireBearerForWrites.
	s.route("/api/llm/settings", s.requireOperatorBearerForWrites(s.handleLLMSettings))
	s.route("/api/llm/models", s.handleLLMModels)
	s.route("/api/llm/discover", s.handleLLMDiscover)
	s.route("/api/llm/test", s.requireOperatorBearer(s.handleLLMTest))
	s.route("/api/llm/route", s.requireBearer(s.handleLLMRoute))
	s.route("/api/llm/providers/", s.requireOperatorBearer(s.handleLLMProviderAction))
	// Quantum provider settings (human selection surface; secrets stay
	// in env/Bao and are never accepted here). Same mixed posture as LLM
	// settings: public reads, registration-gated writes.
	s.route("/api/quantum/settings", s.requireOperatorBearerForWrites(s.handleQuantumSettings))
	s.route("/api/quantum/backends", s.handleQuantumBackends)
	s.route("/api/quantum/ibm/status", s.handleIBMStatus)
	// Human quantum dispatch proxy (R-34) + provider cancel (R-33).
	// Spend authority lives in the Python rail; these routes authenticate,
	// authorize, validate, and proxy — never reserve QPU spend themselves.
	s.route("/api/quantum/jobs", s.requireBearer(s.handleQuantumJobs))
	s.route("/api/quantum/jobs/", s.requireBearer(s.handleQuantumJobActions))
	// Live canary proxy (public read like fleet; TTL-cached, fails soft
	// to declared catalog values — see quantum_canary.go).
	s.route("/api/quantum/canary", s.handleQuantumCanary)

	// Workflow engine execution and planning routes (Phase 3).
	// Planning is read-only validation against tools (session-scoped);
	// running executes MCP steps and requires dispatch autonomy.
	s.route("/api/workflows/plan", s.requireBearer(s.handleWorkflowPlan))
	s.route("/api/workflows/run", s.requireBearer(s.handleWorkflowRun))
	s.route("/api/workflows/approve", s.requireBearer(s.handleWorkflowApprove))

	// Vault Dynamic Leases (OpenBao sidecar bridge)
	s.route("/api/vault/leases", s.requireBearer(s.handleVaultLeases))
	s.route("/api/vault/leases/revoke", s.requireBearer(s.handleVaultLeaseRevoke))

	// A2A Inter-Agent Protocol & x402 payment rails
	s.route("/api/a2a/v1", s.requireA2AAuth(s.handleA2A))
	s.route("/api/a2a/v1/challenge", s.requireA2AAuth(s.handleA2AChallenge))
	// Agent & API runtime discovery (public read-only, no secrets, no spend)
	s.route("/.well-known/agent.json", s.handleWellKnownAgent)
	s.route("/llms.txt", s.handleLLMsTxt)
	s.route("/api/openapi.json", s.handleOpenAPI)

	// Live Telemetry Event Stream (SSE) & Spatial Canvas Layouts
	s.route("/api/events/stream", s.handleEventsStream)
	s.route("/api/canvas/layout", s.handleCanvasLayout)
	s.route("/api/workbench/layout", s.handleWorkbenchLayout)
	s.route("/api/workbench/view", s.handleWorkbenchView)
	// Observatory lens: spend-authority writes get edge auth (F-13 — a bare
	// session UUID must never be able to bill the lab's budget).
	s.route("/api/observatory/lens", s.requireBearer(s.handleObservatoryLens))
	// Same-origin image proxy: the console's CSP never needs a remote img-src.
	s.route("/api/observatory/lens/image", s.requireBearer(s.handleObservatoryLensImage))

	// Vault pre-registration: sealed expectations and surprise evaluations
	// (reads are session-scoped, writes bill attention — both edge-authed).
	s.route("/api/vault/predictions/seal", s.requireBearer(s.handlePredictionSeal))
	s.route("/api/vault/predictions/evaluate", s.requireBearer(s.handlePredictionEvaluate))
	s.route("/api/vault/predictions/latest", s.requireBearer(s.handlePredictionLatest))
	s.route("/api/vault/predictions/assert", s.requireBearer(s.handlePredictionAssert))
	s.route("/api/vault/predictions/calibration", s.requireBearer(s.handlePredictionCalibration))
	s.route("/api/vault/predictions/history", s.requireBearer(s.handlePredictionHistory))

	// Observatory asset upload + operation resolve (P1 rails).
	s.route("/api/observatory/assets", s.requireBearer(s.handleObservatoryAsset))
	s.route("/api/observatory/lens/resolve", s.requireBearer(s.handleObservatoryLensResolve))
	s.route("/api/observatory/lens/history", s.requireBearer(s.handleObservatoryLensHistory))
	// Atlas webhook delivery (P6): PUBLIC route — the Ed25519 v1a signature
	// is the authentication (Atlas cannot present our bearer). Verification
	// before any state change; poll+resolve stays the correctness path.
	s.route("/api/observatory/webhooks", s.handleObservatoryWebhook)

	// Molecular Science & 12-Agent Drug Discovery Pipeline
	s.route("/api/chemistry/anchor", s.requireBearer(s.handleChemistryAnchor))
	s.route("/api/chemistry/admet", s.handleChemistryADMET)
	s.route("/api/discovery/pipeline", s.handleDiscoveryPipeline)
	s.route("/api/discovery/plan", s.handleDiscoveryPlan)
	s.route("/api/discovery/run", s.handleDiscoveryRun)

	// M1: Authoritative QEC experiment attempts, staged have-we-tried, notebook, spool ingest & report lint.
	s.route("/api/qec/runs", s.handleQecRuns)
	s.route("/api/qec/runs/", s.handleQecRuns)
	s.route("/api/qec/have-we-tried", s.handleQecHaveWeTried)
	s.route("/api/qec/notebook", s.handleQecNotebook)
	s.route("/api/qec/spool/ingest", s.requireOperatorBearer(s.handleQecSpoolIngest))
	s.route("/api/qec/report-lint", s.handleQecReportLint)
	// M3: Bitemporal structured claims & scientific dispute resolution.
	s.route("/api/qec/claims", s.handleQecClaims)
	s.route("/api/qec/claims/", s.handleQecClaimStatus)
	s.route("/api/qec/disputes", s.handleQecDisputes)
	s.route("/api/qec/disputes/", s.handleQecDisputes)
	// M4: Typed Blackboard & durable leased task queue.
	s.route("/api/lab/board", s.handleLabBoard)
	s.route("/api/lab/tasks", s.handleLabTasks)
	s.route("/api/lab/tasks/lease", s.handleLabTaskLease)
	s.route("/api/lab/cycle", s.handleLabCycle)
	s.route("/api/sessions/context/restart-drill", s.handleContextRestartDrill)
	s.route("/api/memory/lessons/reconcile", s.handleMemoryLessonsReconcile)

	// Post-Quantum Cryptography Spend Mandates (ML-KEM-768 + AES-256-GCM)
	s.route("/api/mandates/pqc-key", s.handlePQCPublicKey)
	s.route("/api/mandates/pqc-verify", s.requireBearer(s.handlePQCVerify))

	// QIR Compilation & Lowering
	s.route("/api/qir/compile", s.handleQIRCompile)
	// Circuit co-design scoring (read-only; validity stays Python-owned)
	s.route("/api/codesign/tq", s.handleCodesignTQ)
	s.route("/api/codesign/frontier", s.handleCodesignFrontier)
	// Evaluator proxy (Phase 1 migration): stateless Python compute only.
	s.route("/api/codesign/evaluate", s.handleCodesignEvaluate)
	s.route("/api/codesign/evaluate-batch", s.handleCodesignEvaluateBatch)
	s.route("/api/codesign/runs", s.handleCodesignRuns)
	s.route("/api/codesign/runs/", s.handleCodesignRuns)
	s.route("/api/codesign/families", s.handleCodesignFamilies)
	s.route("/api/codesign/budget", s.handleCodesignBudget)
	// Verified results (G4): versioned JSON, numbers not verdicts.
	s.route("/api/codesign/verified", s.handleCodesignVerified)
	// Pack registry (ux-plan slice 4): served live, never hand-typed.
	s.route("/api/codesign/packs", s.handleCodesignPacks)
	// Phase 5: bearer-gated pack promotion requiring anchor_ref + proof_ref.
	s.route("/api/codesign/packs/", s.requireBearer(s.handleCodesignPackPromote))
	// Phase 4: cross-domain QEC logical-gate & magic-state factory verifier.
	s.route("/api/codesign/qec-joint", s.handleCodesignQecJoint)
	// C5b: governed LLM circuit-proposal rerun. Session-scoped, rate-limited,
	// idempotent, BYOK-bounded; the bridge stays a stateless evaluator.
	s.route("/api/codesign/rerun", s.handleCodesignRerun)

	// Quantum Krylov Subspace & Mitigation Endpoints. Spend-adjacent:
	// both proxy metered quantum compute through the bridge with no
	// mandate/admission gate of their own, so both sit behind the bearer
	// rail (fail-closed 503 without a bridge either way).
	s.route("/api/krylov/solve", s.requireBearer(s.handleKrylovSolve))
	s.route("/api/mitigation/apply", s.requireBearer(s.handleMitigationApply))
	// x402 settlement mints ledger receipts: bearer-gated + idempotent
	// (request_id) inside the handler. Anonymous callers 401 before any
	// challenge state is touched.
	s.route("/api/cost/settle", s.requireBearer(s.handlePaymentSettle))
	// Spend visibility (G10): read-only LLM cost summary for the console.
	// Aggregates only (no per-session/tenant attribution is recorded);
	// heuristic estimates, never metered billing.
	s.route("/api/cost/summary", s.handleCostSummary)

	// Hugging Face Model Hub & In-Platform Downloader
	// W2.1 threat model: reads stay public behind limiters in general,
	// but HF routes trigger external network fetch + disk writes (even
	// "search" fans out to huggingface.co and caches), so every HF route
	// is an operator-gated write-class rail: bearer auth, no anonymous
	// fetch-or-store primitive.
	s.route("/api/hf/search", s.requireBearer(s.handleHFSearch))
	s.route("/api/hf/models/", s.requireBearer(s.handleHFModelDetails))
	s.route("/api/hf/download", s.requireOperatorBearer(s.handleHFDownload))
	s.route("/api/hf/downloads", s.requireBearer(s.handleHFDownloads))
	s.route("/api/hf/downloads/", s.requireOperatorBearer(s.handleHFDownloadAction))

	// Custom Agents & Multimodal Mesh Router
	// K3: agent create/delete are registry mutations — bearer-gated like
	// the other operator mutations (same human-paced limiter bucket).
	// Listing stays public. The gate lives HERE at registration (not as an
	// inner checkAuth inside the handlers) so the policy table pins it.
	s.route("/api/agents/custom", s.requireBearerForWrites(s.handleCustomAgents))
	s.route("/api/agents/custom/", s.requireBearer(s.handleCustomAgentByID))
	// Mesh routing is a stateless, spend-free routing decision (no jobs, no
	// ledger writes, no secrets): public by policy-table justification.
	s.route("/api/mesh/route", s.handleMeshRoute)
	// W2.1 threat model: ledger append forges tribunal/review provenance
	// and the abort rail is an availability kill-switch — both are writes,
	// so both get edge auth + their own limiter. Reads stay public behind
	// limiters; these two never serve anonymous callers.
	s.route("/api/ledger/append", s.requireBearer(s.handleLedgerAppend))
	s.route("/api/ledger/export", s.handleLedgerExport)
	s.route("/api/supervisor/abort", s.requireBearer(s.handleSupervisorAbort))
	s.route("/api/tenants", s.handleTenants)
	s.route("/api/lab-members", s.handleLabMembers)
	s.route("/api/observatory/lens/local", s.handleObservatoryLensLocalFrame)
	s.route("/api/tenants/", s.handleTenantByID)
	// R4: spend-adjacent mutations sit behind the bearer rail as well as
	// their own cryptographic envelopes. Tenant self-provisioning
	// (POST /api/tenants) stays open by design — first SetAdminKey wins —
	// but rate-limited against creation spam. Pure reads stay open.
	s.route("/api/grants", s.handleUcanGrantsList)
	s.route("/api/grants/register", s.requireBearer(s.handleGrantRegister))
	s.route("/api/grants/revoke", s.requireBearer(s.handleGrantRevoke))
	s.route("/api/tenant-grants", s.handleTenantGrantsList)
	s.route("/api/tenant-grants/issue", s.requireBearer(s.handleTenantGrantIssue))
	s.route("/api/tenant-grants/revoke", s.requireBearer(s.handleTenantGrantRevoke))
	s.route("/api/tenants/admin-key", s.requireBearer(s.handleTenantAdminKey))
	s.route("/api/tenants/ceiling", s.requireBearer(s.handleTenantCeiling))
	s.route("/api/tenants/refund", s.requireBearer(s.handleTenantRefund))
	s.route("/api/tenants/autonomy", s.requireBearer(s.handleTenantAutonomy))
	s.route("/api/tenants/agentic-default", s.requireBearer(s.handleTenantAgenticDefault))
	s.route("/api/tenants/revoke", s.requireBearer(s.handleTenantRevoke))
	s.route("/api/tenants/status", s.requireBearer(s.handleTenantStatus))
}

func (s *Server) PQCKeypair() *mandates.RecipientKeypair {
	return s.pqcKeypair
}

func (s *Server) A2AServer() *agents.A2AServer {
	return s.a2aServer
}

func (s *Server) TenantManager() *tenants.Manager {
	return s.tenantMgr
}

func (s *Server) Ledger() *ledger.Ledger {
	return s.ledger
}

func (s *Server) SessionManager() *session.Manager {
	return s.sessionMgr
}

// requireDispatchAutonomy enforces live tenant autonomy at every dispatch
// entry point. L0 (observe/suggest only), suspended, or unknown tenants
// refuse job submission; backend-level gating (simulator vs QPU) happens in
// the admission stage. Revocation takes effect on the next call — no grants
// are cached.
func (s *Server) requireDispatchAutonomy(sessionID string) error {
	sess, err := s.sessionMgr.GetSession(sessionID)
	if err != nil {
		return fmt.Errorf("unknown session %q: dispatch refused", sessionID)
	}
	return s.requireTenantDispatchAutonomy(sess.TenantID)
}

func (s *Server) requireTenantDispatchAutonomy(tenantID string) error {
	if tenantID == "" {
		tenantID = tenants.DefaultTenantID
	}
	t, err := s.tenantMgr.GetTenant(tenantID)
	if err != nil {
		return fmt.Errorf("unknown tenant %q: dispatch refused", tenantID)
	}
	if t.Status != "active" {
		return fmt.Errorf("tenant %q is %s: dispatch refused", t.ID, t.Status)
	}
	if t.AutonomyLevel == tenants.LevelL0 {
		return fmt.Errorf("tenant %q autonomy L0 (observe/suggest only): dispatch refused", t.ID)
	}
	return nil
}

// jsonCompressionThreshold is the body size above which writeJSON offers
// gzip. Small responses keep their bytes and their Content-Length; large
// lists (sessions, events, catalogs) are the ones that actually pay for
// compression.
const jsonCompressionThreshold = 1024

// gzipWriterPool reuses compressor state across responses. gzip.NewWriterLevel
// allocates ~800 KiB of match/hash tables per writer; at a few hundred
// responses per second that allocation rate would dominate the CPU the
// compression is meant to save.
var gzipWriterPool = sync.Pool{
	New: func() any {
		zw, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return zw
	},
}

// gzipNegotiator is implemented by the instrumentation writer. Handlers that
// bypass instrumentation (tests, internal calls) simply get the uncompressed
// path — never a panic on a type assertion.
type gzipNegotiator interface{ gzipAccepted() bool }

// acceptsGzip reports whether the request allows gzip. It honours q=0 on the
// gzip token (and on *), because a client that explicitly refuses gzip must
// get identity bytes even if other encodings are advertised.
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, params, _ := strings.Cut(part, ";")
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "gzip" && name != "*" {
			continue
		}
		// Reject only an explicit zero quality. A substring check would
		// treat q=0.5 as q=0 and silently skip compression for most real
		// browser headers.
		for _, param := range strings.Split(params, ";") {
			k, v, ok := strings.Cut(param, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
				continue
			}
			if q, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && q <= 0 {
				return false
			}
		}
		return true
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	payload, err := json.Marshal(data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if len(payload) >= jsonCompressionThreshold {
		// Always advertise the negotiation, even when this caller gets
		// identity, so shared caches cannot serve gzip bytes to a client
		// that did not ask for them.
		w.Header().Add("Vary", "Accept-Encoding")
	}
	if len(payload) >= jsonCompressionThreshold && w.Header().Get("Content-Encoding") == "" {
		if n, ok := w.(gzipNegotiator); ok && n.gzipAccepted() {
			var buf bytes.Buffer
			zw := gzipWriterPool.Get().(*gzip.Writer)
			zw.Reset(&buf)
			_, werr := zw.Write(payload)
			if werr == nil {
				if cerr := zw.Close(); cerr == nil {
					payload = buf.Bytes()
					w.Header().Set("Content-Encoding", "gzip")
				}
			}
			zw.Reset(io.Discard)
			gzipWriterPool.Put(zw)
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

// decodeStrict parses a spend-mutation body with unknown fields refused
// (I6): a typo'd mandate_ref must 400, never parse as absent (zero value)
// and silently authorize the wrong thing. Applies to the spend paths
// only (jobs, launch, tribunal, autoresearch-start, mandates/sign,
// loops) — read/query routes stay lenient so console display probes
// never 400 on additive fields.
func decodeStrict(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	health := map[string]string{
		"status":    "healthy",
		"service":   "kubona-core-orchestrator",
		"version":   version.Version,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	}
	if version.Commit != "" {
		health["commit"] = version.Commit
	}
	if version.BuiltAt != "" {
		health["built_at"] = version.BuiltAt
	}
	// S2: disk readings ride along when a guard is attached (additive —
	// existing health consumers keep working).
	if s.diskGuard != nil {
		snap := s.diskGuard.Snapshot()
		health["disk_level"] = snap.Level
		health["disk_avail_bytes"] = strconv.FormatUint(snap.AvailBytes, 10)
		if snap.Reason != "" {
			health["disk_reason"] = snap.Reason
		}
	}
	writeJSON(w, http.StatusOK, health)
}

// handleReady is the deployment readiness probe: 200 only when the disk
// guard (if attached) is not blocking. Unlike health (always 200 with a
// body), readiness is status-coded for load balancers and supervisors.
// handleAccess publishes the deployment's access posture without secrets or
// tenant rows. The console uses it to choose the first-run experience; the
// server still enforces every rule independently.
func (s *Server) handleAccess(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "access is GET-only", nil)
		return
	}
	singleLab := s.singleTenantStore()
	snap := s.llmSettings.GetSnapshot()
	llmLocal := !s.hasCloudLLMRole(&snap)
	anonymousChat := singleLab && llmLocal
	mode := "multi_lab"
	if singleLab {
		mode = "local_private"
	}
	role := "anonymous"
	if !hasNoCredentials(r) {
		if tenant, _, code := s.checkAuth(r); code == http.StatusOK {
			if tenant == "" {
				role = "operator"
			} else {
				role = "lab_admin"
			}
		}
	}
	if role == "anonymous" && singleLab {
		role = "local_researcher"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":            mode,
		"role":            role,
		"single_lab":      singleLab,
		"anonymous_chat":  anonymousChat,
		"llm_local":       llmLocal,
		"campaign_create": singleLab,
		"auth_required":   !singleLab,
	})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if blocked, reason := s.diskBlocked(); blocked {
		WriteAPIError(w, "not_ready", fmt.Sprintf("not ready: %s", reason), nil)
		return
	}
	// Disk alone is not readiness: a closed/locked SQLite handle means every
	// write fails after the load balancer already routed traffic here.
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.ledger.DB().PingContext(ctx); err != nil {
		WriteAPIError(w, "not_ready", "database unavailable: "+err.Error(), nil)
		return
	}
	resp := map[string]any{"ready": true}
	if sock := strings.TrimSpace(os.Getenv(sandbox.SidecarSocketEnv)); sock != "" {
		sbCtx, sbCancel := context.WithTimeout(r.Context(), 1*time.Second)
		ok, reason := sandbox.NewSidecarClient(sock).Health(sbCtx)
		sbCancel()
		if !ok {
			resp["degraded_capabilities"] = []map[string]any{
				{"capability": "sandboxd", "available": false, "reason": reason},
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleCapabilities serves runtime discovery (I5) with the build-time
// catalog digest embedded (C5 boundary): the catalog is the build-time
// surface (what CAN be called, digest-pinned); capabilities are runtime
// state (what is CURRENTLY available: flags, thresholds, harness
// catalog, budgets). Skew between the live registry digest and the
// embedded reviewed digest 500s — fail-closed discovery (regen, never
// hand-edit, never serve stale tools). Open like /api/health (read-only
// discovery degrades the console instead of probing blind).
func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "capabilities is GET-only", nil)
		return
	}
	snaps := s.toolRegistry.Catalog()
	body, digest := tools.CatalogJSON(snaps)
	if digest == "" {
		WriteAPIError(w, "internal", "catalog render failed", nil)
		return
	}
	if digest != EmbeddedCatalogDigest {
		WriteAPIError(w, "internal",
			fmt.Sprintf("tool catalog skew: live registry digests %s, reviewed build pins %s — regen the catalog, never serve stale tools", digest, EmbeddedCatalogDigest),
			map[string]any{"live_digest": digest, "pinned_digest": EmbeddedCatalogDigest})
		return
	}
	var harnesses []string
	for _, h := range s.harnessReg.List() {
		harnesses = append(harnesses, h.ID())
	}
	sort.Strings(harnesses)
	if harnesses == nil {
		harnesses = []string{}
	}
	var disk any = map[string]any{"guarded": false}
	if s.diskGuard != nil {
		cfg := s.diskGuard.Config()
		snap := s.diskGuard.Snapshot()
		disk = map[string]any{
			"guarded":    true,
			"warn_bytes": cfg.WarnBytes, "block_bytes": cfg.BlockBytes,
			"resume_bytes": cfg.ResumeBytes, "level": snap.Level,
			"bytes_available": snap.AvailBytes,
		}
	}
	signerPubHex := ""
	if len(s.signerPubKey) > 0 {
		signerPubHex = hex.EncodeToString(s.signerPubKey)
	}
	budget := llm.DefaultBudgetConfig()
	writeJSONCached(w, r, http.StatusOK, map[string]any{
		"catalog_digest":    digest,
		"signer_pubkey_hex": signerPubHex,
		"tools":             json.RawMessage(body),
		"workflow_tools": []string{
			"execution/list_provider_registry",
			"science/get_classical_anchor",
			"science/run_experiment",
			"science/run_vqe_simulation",
			"qec/evaluate_code",
			"literature/search",
			"provenance/verify_ledger",
			"cost/estimate_job",
		},
		"disk":      disk,
		"harnesses": harnesses,
		"budget": map[string]any{
			"turn_context_runes":    budget.TurnContextRunes,
			"max_observation_chars": budget.MaxObservationChars,
			"max_tool_rounds":       budget.MaxToolRounds,
		},
		"flags": map[string]any{
			"reviewer_configured":      s.reviewerKeyConfigured,
			"ephemeral_signer_allowed": os.Getenv("KUBONA_ALLOW_EPHEMERAL_SIGNER") == "1",
			"bridge_connected":         s.bridgeClient() != nil,
		},
	})
}

func (s *Server) bridgeClient() pb.QuantumBridgeServiceClient {
	if s.jobRunner == nil {
		return nil
	}
	return s.jobRunner.BridgeClient()
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	roles := s.collective.ListRoles()
	writeJSON(w, http.StatusOK, map[string]any{"roles": roles})
}

func (s *Server) handleFidelity(w http.ResponseWriter, r *http.Request) {
	device := r.URL.Query().Get("device")
	if device == "" {
		device = "ibm_heron"
	}
	depthStr := r.URL.Query().Get("depth")
	depth, _ := strconv.Atoi(depthStr)
	if depth <= 0 {
		depth = 12
	}
	twoQGatesStr := r.URL.Query().Get("two_qubit_gates")
	twoQGates, _ := strconv.Atoi(twoQGatesStr)
	if twoQGates <= 0 {
		twoQGates = 8
	}

	// T-02: honesty over precision. No probe runs on this path, so the
	// assessment routes through the dispatch-grade floor-only gate
	// instead of a hardcoded 0.94 "measurement". The response carries
	// probe_run:false — a zero measured_clifford beside it reads as
	// "not measured", never as a 0.0 probe.
	assessment := s.fidelityGate.EvaluateAdmissionFloorOnly(device, depth, twoQGates)
	writeJSON(w, http.StatusOK, assessment)
}

func (s *Server) handleEpistemics(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		// W2.2: no cross-session leak — an unscoped read never adopts
		// sessions[0] (that attached one lab's verdict to a stranger's
		// view). Reads stay public behind limiters, but they must name
		// their session: missing ids 404.
		http.Error(w, "missing session_id: epistemics reads must name an existing session", http.StatusNotFound)
		return
	}
	if _, gerr := s.sessionMgr.GetSession(sessionID); gerr != nil {
		WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q: refusing to show another session", sessionID), nil)
		return
	}
	// T-09b: known session — bind caller to session tenant.
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}

	active := []map[string]any{}
	var canonicalAnchor any
	var literatureDrift any
	var stagnationKappa any
	if raw, err := s.ledger.GetCampaignState(sessionID); err == nil && len(raw) > 0 {
		var cs agents.CampaignState
		if json.Unmarshal(raw, &cs) == nil {
			if cs.ClassicalAnchor.AnchorComputed {
				canonicalAnchor = cs.ClassicalAnchor.FciExactEnergy
				literatureDrift = cs.ClassicalAnchor.DiscrepancyMHa
				kappa, _ := epistemics.ComputeEpistemicCurvature(0.12,
					cs.ClassicalAnchor.FciExactEnergy,
					cs.ClassicalAnchor.FciExactEnergy+cs.ClassicalAnchor.DiscrepancyMHa/1000.0)
				stagnationKappa = kappa
			}
			if cs.Epistemics != nil {
				ep := cs.Epistemics
				claimID := fmt.Sprintf("claim-%s", strings.ToLower(cs.QuantumFactors.TargetMolecule))
				a, b, g, eval := normalizeEpistemicAmplitudes(ep.AlphaCorroborated, ep.BetaContested, ep.GammaUnverified)
				active = []map[string]any{{
					"claim_id":             claimID,
					"record_id":            "",
					"statement":            ep.Statement,
					"alpha_corr":           a,
					"beta_cont":            b,
					"gamma_unv":            g,
					"amplitudes_evaluated": eval,
					"collapsed":            ep.Status == "COLLAPSED_VERIFIED",
					"status":               ep.Status,
				}}
			}
		}
	}
	// Claim records are the durable verdict. CampaignState.Epistemics is
	// written only by explicit replan folds, so the old read path hid vault
	// assertions and tribunal verdicts behind an empty proof card. Resolve
	// precedence here: verified > asserted > contested > pending, newest
	// first within each class, and surface the chosen record id.
	recordID := ""
	claimStatus := ""
	if recs, err := s.ledger.ListClaimRecords(sessionID, 25); err == nil {
		rank := map[string]int{"verified": 3, "asserted": 2, "contested": 1}
		best := -1
		for i := range recs {
			r := &recs[i]
			if rank[r.Verdict] > best {
				best = rank[r.Verdict]
				recordID = r.ID
				claimStatus = r.Verdict
				a, b, g, eval := normalizeEpistemicAmplitudes(r.Alpha, r.Beta, r.Gamma)
				if len(active) == 0 {
					active = []map[string]any{{
						"claim_id":             "claim-" + r.ID,
						"record_id":            r.ID,
						"statement":            r.Statement,
						"alpha_corr":           a,
						"beta_cont":            b,
						"gamma_unv":            g,
						"amplitudes_evaluated": eval,
						"collapsed":            r.Verdict == "verified",
						"status":               strings.ToUpper(r.Verdict),
					}}
				} else {
					active[0]["statement"] = r.Statement
					active[0]["status"] = strings.ToUpper(r.Verdict)
					active[0]["collapsed"] = r.Verdict == "verified"
					active[0]["alpha_corr"] = a
					active[0]["beta_cont"] = b
					active[0]["gamma_unv"] = g
					active[0]["amplitudes_evaluated"] = eval
				}
			}
		}
	}
	if len(active) > 0 {
		active[0]["record_id"] = recordID
		if claimStatus != "" {
			active[0]["claim_status"] = claimStatus
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"refusal_ratio":        s.epistemicGate.RefusalRatio(),
		"stagnation_kappa":     stagnationKappa,
		"literature_drift_mha": literatureDrift,
		"canonical_anchor":     canonicalAnchor,
		"active_wavefunctions": active,
	})
}

// normalizeEpistemicAmplitudes converts stored tripartite amplitudes into
// JSON-safe unit-normalized values (|α|² + |β|² + |γ|² = 1). Sentinel negative
// values (e.g. -1 written by VQE replans before claim_eval/Tribunal) return
// nil values with evaluated=false so clients never render -100% or (-1)²=1.0.
func normalizeEpistemicAmplitudes(a, b, g float64) (any, any, any, bool) {
	if math.IsNaN(a) || math.IsInf(a, 0) || a < 0 ||
		math.IsNaN(b) || math.IsInf(b, 0) || b < 0 ||
		math.IsNaN(g) || math.IsInf(g, 0) || g < 0 {
		return nil, nil, nil, false
	}
	norm := math.Sqrt(a*a + b*b + g*g)
	if norm <= 1e-9 {
		return 0.0, 0.0, 1.0, true
	}
	return a / norm, b / norm, g / norm, true
}

func (s *Server) handleFleet(w http.ResponseWriter, r *http.Request) {
	// Bridge liveness is MEASURED (short TCP dial), never inferred from
	// the lazily-constructed gRPC client (which is never nil, so the old
	// nil-check reported ONLINE with the bridge down). Unconfigured
	// address reads UNKNOWN — honest about not knowing.
	localSimStatus := "UNKNOWN"
	if sock := strings.TrimSpace(os.Getenv("KUBONA_BRIDGE_SOCKET")); sock != "" {
		// Production transport is UDS-exclusive. TCP dialing localhost:50051
		// reports the healthy bridge as DEGRADED in the shipped topology.
		localSimStatus = "DEGRADED"
		// A unix socket FILE can outlive its listener (stale after a crash).
		// Only a successful dial proves liveness; stat alone reported ONLINE.
		sockPath := strings.TrimPrefix(sock, "unix://")
		if conn, err := net.DialTimeout("unix", sockPath, 200*time.Millisecond); err == nil {
			conn.Close()
			localSimStatus = "ONLINE"
		}
	} else if s.bridgeAddr != "" {
		localSimStatus = "DEGRADED"
		if conn, err := net.DialTimeout("tcp", s.bridgeAddr, 200*time.Millisecond); err == nil {
			conn.Close()
			localSimStatus = "ONLINE"
		}
	}

	// Fleet is a projection of the SAME provider vocabulary as
	// /api/quantum/backends. Queue depth, coherence, readout error, and
	// per-shot price are not measured here, so they are null/unknown — no
	// invented catalog numbers. The live canary supplies measured values
	// separately (/api/quantum/canary); this response never pretends to.
	legacyNames := map[string]string{
		"local-simulator": "local_simulator",
		"ibm-qiskit":      "ibm_heron",
		"quantinuum":      "quantinuum_h1",
		"rigetti":         "rigetti_aspen",
	}
	type declaredFleetMeta struct {
		Qubits       *int
		Jurisdiction string
		ExportClass  string
	}
	intPtr := func(v int) *int { return &v }
	declaredMeta := map[string]declaredFleetMeta{
		"local-simulator":           {Qubits: intPtr(32), Jurisdiction: "LOCAL_SOVEREIGN", ExportClass: "EXEMPT"},
		"qiskit-aer-simulator":      {Qubits: intPtr(32), Jurisdiction: "LOCAL_SOVEREIGN", ExportClass: "EXEMPT"},
		"ibm-qiskit":                {Qubits: intPtr(156), Jurisdiction: "US_CLOUD", ExportClass: "EAR99"},
		"dwave-annealing":           {Qubits: intPtr(64), Jurisdiction: "LOCAL_SOVEREIGN", ExportClass: "EXEMPT"},
		"rigetti":                   {Qubits: intPtr(84), Jurisdiction: "US_CLOUD", ExportClass: "EAR99"},
		"quantinuum":                {Qubits: intPtr(20), Jurisdiction: "US_CLOUD", ExportClass: "EAR99"},
		"neutral-atom-quera-pasqal": {Qubits: intPtr(256), Jurisdiction: "US_EU_CLOUD", ExportClass: "EAR99"},
		"xanadu-strawberry-fields":  {Qubits: intPtr(216), Jurisdiction: "CA_CLOUD", ExportClass: "EAR99"},
		"ionq":                      {Qubits: intPtr(36), Jurisdiction: "US_CLOUD", ExportClass: "EAR99"},
		"aws-braket":                {Qubits: nil, Jurisdiction: "US_CLOUD", ExportClass: "EAR99"},
	}
	backends := make([]map[string]any, 0, len(quantumBackendTable))
	for _, qb := range quantumBackends() {
		name := qb.Provider
		if legacy, ok := legacyNames[qb.Provider]; ok {
			name = legacy
		}
		meta := declaredMeta[qb.Provider]
		status := "UNKNOWN"
		switch {
		case qb.Provider == "local-simulator" || qb.Provider == "qiskit-aer-simulator":
			status = localSimStatus
		case qb.IntegrationStatus == "catalog_not_wired":
			status = "CATALOG_NOT_WIRED"
		case qb.DispatchReady:
			status = "READY"
		case qb.CredentialState == "credentialless":
			status = "CREDENTIALLESS"
		default:
			status = "UNAVAILABLE"
		}
		row := map[string]any{
			"name":                  name,
			"provider":              qb.Provider,
			"type":                  qb.DisplayName,
			"qubits":                meta.Qubits,
			"t1_us":                 "unknown",
			"avg_t1_us":             nil,
			"avg_t2_us":             nil,
			"status":                status,
			"credential_state":      qb.CredentialState,
			"credential_env":        qb.CredentialEnv,
			"telemetry":             qb.Telemetry,
			"integration_status":    qb.IntegrationStatus,
			"live_verified":         qb.LiveVerified,
			"catalog_verified":      nil,
			"queue_depth":           nil,
			"local_queue_depth":     s.jobRunner.ActiveJobCount(),
			"queue_scope":           "local_go_book",
			"queue_eta_s":           nil,
			"queue_eta_reason":      nil,
			"queue_source":          nil,
			"queue_fetched_at":      nil,
			"cost_per_shot":         nil,
			"jurisdiction":          meta.Jurisdiction,
			"itar_ear":              meta.ExportClass,
			"executable_now":        qb.Executable,
			"dispatch_ready":        qb.DispatchReady,
			"calibration_at":        nil,
			"calibration_age_hours": nil,
			"calibration_fresh":     nil,
			"fidelity_source":       nil,
			"fidelity_version":      nil,
		}
		if q, ok := s.providerQueueFor(qb.Provider); ok {
			row["queue_depth"] = q.PendingJobs
			row["queue_eta_s"] = q.ETASeconds
			row["queue_eta_reason"] = q.ETAReason
			row["queue_source"] = q.Source
			row["queue_fetched_at"] = q.FetchedAt
		}
		// Calibration provenance is measured from the same contract the
		// fidelity gate uses. It is only meaningful for a resolved device.
		if device, derr := fidelity.ResolveDeviceForBackend(qb.Provider); derr == nil {
			if prof, ok := s.fidelityGate.Profile(device); ok {
				row["calibration_at"] = prof.CalibratedAt
				row["fidelity_source"] = prof.Source
				row["fidelity_version"] = prof.Version
				if prof.T1Us > 0 {
					row["avg_t1_us"] = prof.T1Us
					row["t1_us"] = prof.T1Us
				}
				if prof.T2Us > 0 {
					row["avg_t2_us"] = prof.T2Us
				}
				if at, terr := time.Parse(time.RFC3339, prof.CalibratedAt); terr == nil {
					age := time.Since(at).Hours()
					if age < 0 {
						age = 0
					}
					row["calibration_age_hours"] = age
					row["calibration_fresh"] = age <= fidelity.MaxCalibrationAgeHours()
				} else if at, terr := time.Parse("2006-01-02", prof.CalibratedAt); terr == nil {
					age := time.Since(at).Hours()
					if age < 0 {
						age = 0
					}
					row["calibration_age_hours"] = age
					row["calibration_fresh"] = age <= fidelity.MaxCalibrationAgeHours()
				}
			}
		}
		if qb.Provider == "local-simulator" || qb.Provider == "qiskit-aer-simulator" {
			row["calibration_fresh"] = true
			// The local simulator dispatches inside this process, so its
			// local Go queue is the actual queue that applies.
			row["queue_depth"] = row["local_queue_depth"]
		}
		if qb.Provider == "local-simulator" || qb.Provider == "qiskit-aer-simulator" {
			row["jurisdiction"] = "LOCAL_SOVEREIGN"
			row["itar_ear"] = "EXEMPT"
			row["cost_per_shot"] = 0.0
			row["cost_per_second"] = 0.0
		} else if rate, ok := rates.QPUPrice(qb.Provider); ok {
			row["rate_source"] = rate.Source
			row["rate_retrieved_at"] = rate.RetrievedAt
			row["rate_plan"] = rate.Plan
			row["pricing_type"] = rate.PricingType
			if rate.PricingType == "per_second" {
				row["cost_per_second"] = rate.PerSecondUSD
			} else if rate.PricingType == "free" {
				row["cost_per_second"] = 0.0
				row["cost_per_shot"] = 0.0
			}
		}
		backends = append(backends, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"backends": backends})
}

// POST /api/fleet/calibration/refresh — fetch one live IBM backend
// calibration snapshot through the bridge and install it into the in-process
// fidelity gate. This is an authenticated, read-only vendor operation (no
// spend, no job); a missing credential or unmeasurable backend refuses rather
// than leaving the old profile silently "fresh".
func (s *Server) handleCalibrationRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required to refresh calibration", nil)
		return
	}
	var req struct {
		Backend string `json:"backend"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid calibration refresh request: %v", err), nil)
		return
	}
	backend := strings.TrimSpace(req.Backend)
	if backend == "" {
		WriteAPIError(w, "bad_request", "backend is required", nil)
		return
	}
	bridge := s.bridgeClient()
	if bridge == nil {
		WriteAPIError(w, "not_ready", "bridge unavailable: cannot refresh calibration", nil)
		return
	}
	spec, _ := json.Marshal(map[string]any{"kind": "calibration", "backend": backend})
	resp, err := bridge.RunExperiment(r.Context(), &pb.ExperimentRequest{
		SpecJson: string(spec), SessionId: "operator-calibration-refresh",
	})
	if err != nil {
		WriteAPIError(w, "bridge_unavailable", fmt.Sprintf("calibration refresh failed: %v", err), nil)
		return
	}
	if !resp.Ok {
		WriteAPIError(w, "bridge_unavailable", "calibration refresh refused: "+resp.ErrorMessage, nil)
		return
	}
	var out struct {
		Snapshot struct {
			Qubits         int     `json:"qubits"`
			T1Us           float64 `json:"t1_us"`
			T2Us           float64 `json:"t2_us"`
			SingleQubitErr float64 `json:"single_qubit_error"`
			TwoQubitErr    float64 `json:"two_qubit_error"`
			ReadoutErr     float64 `json:"readout_error"`
			Source         string  `json:"source"`
			Version        string  `json:"version"`
			CalibratedAt   string  `json:"calibrated_at"`
		} `json:"snapshot"`
		Queue *providerQueueSnapshot `json:"queue"`
	}
	if err := json.Unmarshal([]byte(resp.ResultJson), &out); err != nil {
		WriteAPIError(w, "bridge_unavailable", "calibration snapshot is not decodable", nil)
		return
	}
	if out.Queue != nil && out.Queue.Backend != "" {
		q := *out.Queue
		q.FetchedAt = time.Now().UTC()
		s.setProviderQueue("ibm-qiskit", backend, q)
		out.Queue = &q
	}
	device, err := fidelity.ResolveDeviceForBackend(backend)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	profile := fidelity.DeviceProfile{
		Name: device, Qubits: out.Snapshot.Qubits,
		T1Us: out.Snapshot.T1Us, T2Us: out.Snapshot.T2Us,
		SingleQubitErr: out.Snapshot.SingleQubitErr, TwoQubitErr: out.Snapshot.TwoQubitErr,
		ReadoutErr: out.Snapshot.ReadoutErr, Source: out.Snapshot.Source,
		Version: out.Snapshot.Version, CalibratedAt: out.Snapshot.CalibratedAt,
	}
	if err := s.fidelityGate.UpdateProfile(profile); err != nil {
		WriteAPIError(w, "bridge_unavailable", "calibration snapshot refused: "+err.Error(), nil)
		return
	}
	fidelity.UpdateContractDevice(profile)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "backend": backend, "device": device, "profile": profile,
		"queue": out.Queue, "source": "live-backend-properties",
	})
}

// GET /api/quantum/ibm/status — zero-spend read-only IBM Quantum account, plan,
// quota (service.usage), and operational Heron fleet status (IBM-15).
func (s *Server) handleIBMStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "GET required for IBM status", nil)
		return
	}
	bridge := s.bridgeClient()
	if bridge == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "configured": strings.TrimSpace(os.Getenv("KUBONA_IBM_QISKIT_TOKEN")) != "",
			"credential_state": "bridge_unavailable", "backends": []any{},
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	specRaw, _ := json.Marshal(map[string]any{
		"kind":    "ibm_status",
		"backend": strings.TrimSpace(r.URL.Query().Get("backend")),
	})
	resp, err := bridge.RunExperiment(ctx, &pb.ExperimentRequest{
		SpecJson: string(specRaw), SessionId: "operator-ibm-status",
	})
	if err != nil || resp == nil || !resp.Ok {
		msg := "bridge status probe unavailable"
		if err != nil {
			msg = err.Error()
		} else if resp != nil && resp.ErrorMessage != "" {
			msg = resp.ErrorMessage
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "configured": strings.TrimSpace(os.Getenv("KUBONA_IBM_QISKIT_TOKEN")) != "" || strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_ADDR")) != "",
			"credential_state": "error", "error": msg, "backends": []any{},
		})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(resp.ResultJson))
}

type providerQueueSnapshot struct {
	Backend     string    `json:"backend"`
	PendingJobs int       `json:"pending_jobs"`
	Operational bool      `json:"operational"`
	Status      string    `json:"status"`
	ETASeconds  *float64  `json:"eta_seconds"`
	ETAReason   string    `json:"eta_reason"`
	Source      string    `json:"source"`
	FetchedAt   time.Time `json:"fetched_at"`
}

func (s *Server) setProviderQueue(provider, backend string, q providerQueueSnapshot) {
	if s.providerQueue == nil {
		return
	}
	s.providerQueueMu.Lock()
	defer s.providerQueueMu.Unlock()
	s.providerQueue[strings.ToLower(provider)] = q
	s.providerQueue[strings.ToLower(backend)] = q
}

func (s *Server) providerQueueFor(provider string) (providerQueueSnapshot, bool) {
	if s.providerQueue == nil {
		return providerQueueSnapshot{}, false
	}
	s.providerQueueMu.RLock()
	defer s.providerQueueMu.RUnlock()
	q, ok := s.providerQueue[strings.ToLower(provider)]
	return q, ok
}

// StartCalibrationRefresh runs an opt-in periodic live calibration read.
// It reuses the bridge's provider snapshot path; failures are logged and do
// not mutate the last known profile. Set KUBONA_CALIBRATION_REFRESH_SECONDS
// and KUBONA_IBM_QISKIT_BACKEND to enable it.
func (s *Server) StartCalibrationRefresh(ctx context.Context, interval time.Duration, backend string) {
	backend = strings.TrimSpace(backend)
	if interval <= 0 || backend == "" || s.bridgeClient() == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if err := s.refreshCalibrationProfile(ctx, backend); err != nil {
				slog.Warn("[Kubona Core] scheduled calibration refresh failed", "backend", backend, "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *Server) refreshCalibrationProfile(ctx context.Context, backend string) error {
	bridge := s.bridgeClient()
	if bridge == nil {
		return fmt.Errorf("bridge unavailable")
	}
	callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	spec, _ := json.Marshal(map[string]any{"kind": "calibration", "backend": backend})
	resp, err := bridge.RunExperiment(callCtx, &pb.ExperimentRequest{
		SpecJson: string(spec), SessionId: "scheduled-calibration-refresh",
	})
	if err != nil {
		return err
	}
	if !resp.Ok {
		return fmt.Errorf("bridge refused: %s", resp.ErrorMessage)
	}
	var out struct {
		Snapshot struct {
			Qubits         int     `json:"qubits"`
			T1Us           float64 `json:"t1_us"`
			T2Us           float64 `json:"t2_us"`
			SingleQubitErr float64 `json:"single_qubit_error"`
			TwoQubitErr    float64 `json:"two_qubit_error"`
			ReadoutErr     float64 `json:"readout_error"`
			Source         string  `json:"source"`
			Version        string  `json:"version"`
			CalibratedAt   string  `json:"calibrated_at"`
		} `json:"snapshot"`
		Queue *providerQueueSnapshot `json:"queue"`
	}
	if err := json.Unmarshal([]byte(resp.ResultJson), &out); err != nil {
		return fmt.Errorf("snapshot decode: %w", err)
	}
	if out.Queue != nil && out.Queue.Backend != "" {
		q := *out.Queue
		q.FetchedAt = time.Now().UTC()
		s.setProviderQueue("ibm-qiskit", backend, q)
	}
	device, err := fidelity.ResolveDeviceForBackend(backend)
	if err != nil {
		return err
	}
	profile := fidelity.DeviceProfile{
		Name: device, Qubits: out.Snapshot.Qubits,
		T1Us: out.Snapshot.T1Us, T2Us: out.Snapshot.T2Us,
		SingleQubitErr: out.Snapshot.SingleQubitErr, TwoQubitErr: out.Snapshot.TwoQubitErr,
		ReadoutErr: out.Snapshot.ReadoutErr, Source: out.Snapshot.Source,
		Version: out.Snapshot.Version, CalibratedAt: out.Snapshot.CalibratedAt,
	}
	return s.fidelityGate.UpdateProfile(profile)
}

func (s *Server) handleRadar(w http.ResponseWriter, r *http.Request) {
	// Probe local ports
	ports := []int{8787, 11434, 1234, 47831, 8080, 50051}
	var detected []map[string]any

	sockPath := strings.TrimPrefix(strings.TrimSpace(os.Getenv("KUBONA_BRIDGE_SOCKET")), "unix://")
	sockReady := false
	if sockPath != "" {
		if fi, err := os.Stat(sockPath); err == nil && fi.Mode()&os.ModeSocket != 0 {
			sockReady = true
		}
	}
	for _, p := range ports {
		dialTarget := fmt.Sprintf("127.0.0.1:%d", p)
		if p == 50051 && sockPath != "" {
			// UDS-exclusive production bridge: TCP dial is meaningless.
			dialTarget = ""
		} else if p == 50051 && s.bridgeAddr != "" {
			// The bridge lives at the configured gRPC address
			// (--bridge; bridge:50051 in compose), not on this
			// daemon's loopback. Dialing loopback here reported a
			// healthy bridge as OFFLINE in the shipped topology.
			// Same standard as the fleet liveness probe below.
			dialTarget = s.bridgeAddr
		}
		isListening := false
		if dialTarget == "" {
			isListening = sockReady
		} else {
			conn, err := net.DialTimeout("tcp", dialTarget, 150*time.Millisecond)
			isListening = err == nil
			if conn != nil {
				conn.Close()
			}
		}

		serviceName := "Unknown Service"
		switch p {
		case 8787:
			serviceName = "oMLX Local LLM Engine (Apple Silicon)"
		case 11434:
			serviceName = "Ollama Local LLM Engine"
		case 1234:
			serviceName = "LM Studio Local LLM Engine"
		case 47831:
			serviceName = "Strata Local LLM Engine"
		case 8080:
			serviceName = "Kubona Go Core Gateway"
		case 50051:
			serviceName = "Kubona Python Quantum Bridge"
		}

		row := map[string]any{
			"port":        p,
			"listening":   isListening,
			"service":     serviceName,
			"sovereign":   true,
			"is_local_ip": true,
		}
		if p == 50051 && sockPath != "" {
			row["transport"] = "unix"
			row["socket"] = sockPath
			row["service"] = "Kubona Python Quantum Bridge (UDS)"
		}
		detected = append(detected, row)
	}

	writeJSON(w, http.StatusOK, map[string]any{"radar_endpoints": detected})
}

func (s *Server) handleMandateSign(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.signLimiter.allow(clientKey(r)) {
		WriteAPIError(w, "rate_limited", "rate limit exceeded: slow down and retry", nil)
		return
	}

	var req struct {
		TenantID     string               `json:"tenant_id"`
		JobHash      string               `json:"job_hash"`
		MaxBudgetUSD float64              `json:"max_budget_usd"`
		TtlSeconds   int64                `json:"ttl_seconds"`
		AdminAction  *tenants.AdminAction `json:"admin_action"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid request body: %v", err), nil)
		return
	}

	if req.TtlSeconds <= 0 {
		req.TtlSeconds = 3600
	}
	if req.TtlSeconds > 24*3600 {
		WriteAPIError(w, "bad_request", "ttl_seconds exceeds the 24h mandate ceiling", nil)
		return
	}
	if strings.TrimSpace(req.JobHash) == "" {
		WriteAPIError(w, "bad_request", "job_hash is required: an unbound mandate cannot authorize a program", nil)
		return
	}
	if math.IsNaN(req.MaxBudgetUSD) || math.IsInf(req.MaxBudgetUSD, 0) || req.MaxBudgetUSD <= 0 {
		WriteAPIError(w, "bad_request", "max_budget_usd must be a finite positive amount", nil)
		return
	}
	if !s.reviewerKeyConfigured && !ephemeralAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "reviewer signing key not configured: set KUBONA_REVIEWER_PRIVKEY_HEX " +
				"(or KUBONA_ALLOW_EPHEMERAL_SIGNER=1 for local dev only)",
			"reviewer_key_configured": false,
		})
		return
	}
	// Spend authority mints only for the tenant's admin: the envelope binds
	// tenant, action, and exact parameters under the admin key. A bearer
	// token alone (already checked by the route wrapper) is not enough.
	if req.AdminAction == nil {
		WriteAPIError(w, "forbidden", "admin_action envelope required: tenant admin must authorize this spend", nil)
		return
	}
	bound, err := bindAdminAction(req.TenantID, "mandate_sign",
		map[string]any{"job_hash": req.JobHash, "max_budget_usd": req.MaxBudgetUSD, "ttl_seconds": req.TtlSeconds},
		*req.AdminAction)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if _, err := s.tenantMgr.VerifyAdminAction(bound); err != nil {
		http.Error(w, "admin authorization failed: "+err.Error(), http.StatusForbidden)
		return
	}
	expiry := time.Now().UTC().Add(time.Duration(req.TtlSeconds) * time.Second)

	mandate, err := mandates.SignMandate(s.signerPrivKey, req.TenantID, req.JobHash, req.MaxBudgetUSD, expiry)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	verifiedErr := mandate.Verify(req.TenantID, req.JobHash, req.MaxBudgetUSD)
	writeJSON(w, http.StatusOK, map[string]any{
		"mandate":                 mandate,
		"public_key":              hex.EncodeToString(s.signerPubKey),
		"verified":                verifiedErr == nil,
		"reviewer_key_configured": s.reviewerKeyConfigured,
	})
}

func (s *Server) handleMandateVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.verifyLimiter.allow(clientKey(r)) {
		WriteAPIError(w, "rate_limited", "rate limit exceeded: slow down and retry", nil)
		return
	}

	var req mandates.SpendMandate
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	err := req.Verify(req.TenantID, req.JobHash, req.MaxBudgetUSD)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"code":  "mandate_invalid",
			"error": err.Error(),
		})
		return
	}

	// AP2 Spend Ceiling Clamping against the LAB TENANT ceiling (not the
	// session: mandate.TenantID names a tenant since the tenancy model
	// landed; the old session-id-as-tenant conflation is removed).
	if err := s.tenantMgr.CheckSpend(req.TenantID, req.MaxBudgetUSD); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"code":  "budget_exceeded",
			"error": err.Error(),
		})
		return
	}

	// W0.12 key→tenant binding: the signing key must be attributable.
	// Two paths, both audited (R-fix 2026-10-17: the first version of this
	// check accepted admin keys only, which refused every reviewer-minted
	// mandate the sign endpoint produces — TestAPIRoutes step 10 caught
	// it on the clean tree):
	//  1. tenant-admin path: key == the tenant's CURRENT admin key
	//     (self-authorized spend under its own ceiling; rotation
	//     invalidates old keys here automatically);
	//  2. reviewer path: key == this server's signing key (human-review
	//     flow; the sign endpoint mints under this key). Gated on a real
	//     reviewer key or the dev-only ephemeral flag — mirroring the
	//     sign endpoint's own gate, so production never accepts an
	//     ephemeral reviewer.
	// Anything else (attacker's self-signed key) refuses: a valid
	// signature from an unattributed key spends nobody's ceiling.
	lab, err := s.tenantMgr.GetTenant(req.TenantID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"error": err.Error(),
		})
		return
	}
	isAdmin := lab.AdminPubkeyHex != "" && strings.EqualFold(lab.AdminPubkeyHex, req.PublicKeyHex)
	isReviewer := strings.EqualFold(hex.EncodeToString(s.signerPubKey), req.PublicKeyHex) &&
		(s.reviewerKeyConfigured || ephemeralAllowed())
	if !isAdmin && !isReviewer {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid":       false,
			"code":        "mandate_invalid",
			"error":       "mandate key is not the tenant admin key: self-signed spend refused (bootstrap an admin key or use the reviewer-signed path)",
			"remediation": "mint a fresh mandate: bind the tenant admin key, exact parameters, and a live expiry",
		})
		return
	}
	via := "tenant_admin"
	if !isAdmin {
		via = "reviewer"
	}
	owner := "admin:" + req.PublicKeyHex
	if !isAdmin {
		owner = "reviewer:" + req.PublicKeyHex
	}

	// Re-verifying the same signed mandate must not mint a second receipt or
	// obligation: the route is bearer-gated, but replay must still be a
	// no-op (retries cannot grow the ledger). A missing obligation is
	// healed on replay.
	receipt, replay, rerr := s.existingMandateReceipt(req.TenantID, req.JobHash, req.SignatureHex)
	if rerr != nil {
		WriteAPIError(w, "server_misconfigured", "mandate replay registry unreadable: refusing verification", nil)
		return
	}
	if replay {
		if ob, err := s.ledger.GetObligationBySubject("mandate", receipt); err != nil || ob == nil {
			if oerr := s.openMandateObligation(req.TenantID, owner, receipt); oerr != nil {
				writeJSON(w, http.StatusOK, map[string]any{
					"valid": false, "code": "mandate_invalid", "error": oerr.Error(),
				})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": true, "mandate": req, "receipt": receipt, "replayed": true,
			"verified_at": time.Now().UTC().Format(time.RFC3339),
		})
		return
	}

	rec, rerr := s.ledger.AppendExternalEvent(req.TenantID, "mandate_verified_client", map[string]any{
		"tenant_id":        req.TenantID,
		"job_hash":         req.JobHash,
		"public_key_hex":   req.PublicKeyHex,
		"signature_hex":    req.SignatureHex,
		"max_budget_usd":   req.MaxBudgetUSD,
		"via":              via,
		"expiry_timestamp": req.ExpiryTimestamp.UTC().Format(time.RFC3339),
	}, req.PublicKeyHex, req.SignatureHex)
	if rerr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"code":  "mandate_invalid",
			"error": rerr.Error(),
		})
		return
	}
	// R2b: the verified receipt opens its closure obligation (subject =
	// the receipt entry_hash jobs cite as mandate_ref). The owner is the
	// accountable key: tenant admin on the admin path, the reviewer on
	// the reviewer path. Opening failure fails verification (no
	// unattributed mandates).
	if oerr := s.openMandateObligation(req.TenantID, owner, rec.EntryHash); oerr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"code":  "mandate_invalid",
			"error": oerr.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"valid":       true,
		"mandate":     req,
		"verified_at": time.Now().UTC().Format(time.RFC3339),
		"receipt":     rec.EntryHash,
	})
}

// existingMandateReceipt finds a prior receipt for the exact signed mandate.
func (s *Server) existingMandateReceipt(tenantID, jobHash, signatureHex string) (string, bool, error) {
	rows, err := s.ledger.DB().Query(
		`SELECT entry_hash, payload FROM ledger_events WHERE event_type = 'mandate_verified_client' AND tenant_id = ? ORDER BY id DESC`,
		tenantID)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	for rows.Next() {
		var receipt, payload string
		if err := rows.Scan(&receipt, &payload); err != nil {
			return "", false, err
		}
		var rec struct {
			JobHash   string `json:"job_hash"`
			Signature string `json:"signature_hex"`
		}
		if err := json.Unmarshal([]byte(payload), &rec); err != nil {
			return "", false, fmt.Errorf("mandate receipt payload corrupt: %w", err)
		}
		if rec.JobHash == jobHash && rec.Signature == signatureHex {
			return receipt, true, nil
		}
	}
	return "", false, rows.Err()
}

// openMandateObligation opens (idempotently) the closure obligation for
// a verified mandate receipt (R2b): subject = the receipt entry_hash
// jobs cite as mandate_ref, required case = settlement by the ledger
// receipt authority, owner = the accountable key (admin or reviewer).
// tenantID names the billed lab (kept for call-site clarity; the
// subject + owner carry the binding).
func (s *Server) openMandateObligation(tenantID, owner, entryHash string) error {
	if entryHash == "" {
		return fmt.Errorf("mandate obligation needs the receipt entry hash")
	}
	if owner == "" {
		return fmt.Errorf("mandate obligation needs an accountable owner")
	}
	ob, err := s.ledger.OpenObligation("mandate", entryHash, []string{"settlement"}, []string{"ledger-receipt"}, nil)
	if err != nil {
		return fmt.Errorf("mandate obligation: %w", err)
	}
	if err := s.ledger.SetObligationOwner(ob.ID, owner); err != nil {
		return fmt.Errorf("mandate obligation owner: %w", err)
	}
	return nil
}

// recordMandateSettlement closes the mandate loop (R2b): a completed
// job carrying mandate_ref records the settlement case on its receipt's
// obligation (authority ledger-receipt — the admission-verified binding
// is the verification) and attempts close. Unmandated jobs and unknown
// receipts (pre-obligation history) skip silently. A settlement landing
// on an ALREADY-CLOSED obligation opens an ownerless follow-up anomaly
// (subject mandate/H/jobID, dependency on the original) instead of
// rewriting closure — post-closure activity stays visible, never merged.
// Runs on the job-worker goroutine: never fails the settlement itself.
func (s *Server) recordMandateSettlement(j *jobs.Job) {
	if j == nil || j.MandateRef == "" {
		return
	}
	ob, err := s.ledger.GetObligationBySubject("mandate", j.MandateRef)
	if err != nil {
		slog.Error("[Kubona Core] mandate settlement lookup failed", "job_id", j.ID, "error", err)
		return
	}
	if ob == nil {
		return
	}
	settlement := ledger.ObligationCase{
		CaseKind: "settlement", Verdict: "pass", Authority: "ledger-receipt",
		Evidence: j.ID,
	}
	if err := s.ledger.RecordObligationCase(ob.ID, settlement); err != nil {
		// Closed history is immutable: fork an anomaly follow-up.
		follow, ferr := s.ledger.OpenObligation("mandate-settlement",
			j.MandateRef+"/job/"+j.ID, []string{"settlement"}, []string{"ledger-receipt"},
			[]string{ob.ID})
		if ferr != nil {
			slog.Error("[Kubona Core] mandate follow-up failed", "job_id", j.ID, "error", ferr)
			return
		}
		if ferr := s.ledger.RecordObligationCase(follow.ID, settlement); ferr != nil {
			slog.Error("[Kubona Core] mandate follow-up case failed", "job_id", j.ID, "error", ferr)
		}
		return
	}
	if closed, reasons, err := agents.AttemptClose(s.ledger, ob.ID); err != nil {
		slog.Error("[Kubona Core] mandate close failed", "job_id", j.ID, "error", err)
	} else if !closed {
		slog.Warn("[Kubona Core] mandate stays open after job", "mandate_ref", j.MandateRef, "job_id", j.ID, "reasons", reasons)
	}
}

func (s *Server) handleHarnesses(w http.ResponseWriter, r *http.Request) {
	rawList := s.harnessReg.List()
	var out []map[string]any
	for _, h := range rawList {
		out = append(out, map[string]any{
			"id":               h.ID(),
			"fixed_setup":      h.FixedSetup(),
			"mutable_artifact": h.MutableArtifact(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"harnesses": out})
}

// handleLiterature wires live arXiv/OpenAlex grounding into the console
// (P6): the bridge searches live with an offline-cache fallback, and every
// record carries real year/citation values — never placeholders.
func (s *Server) handleLiterature(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rawQuery := strings.TrimSpace(r.URL.Query().Get("query"))
	if rawQuery == "" {
		http.Error(w, "query is required", http.StatusBadRequest)
		return
	}
	query, _ := secret.RedactOutboundQuery(rawQuery)
	limit := 5
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 25 {
			limit = n
		}
	}
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 && n <= 100 {
			offset = n
		}
	}
	sourceFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("source")))
	if sourceFilter == "" {
		sourceFilter = "all"
	}
	sortBy := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort")))
	if sortBy == "" {
		sortBy = "relevance"
	}
	yearFrom, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("year_from")))
	yearTo, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("year_to")))

	bridge := s.bridgeClient()
	if bridge == nil {
		writeBridgeUnavailable(w, "literature_grounding", "bridge client is nil.")
		return
	}
	if s.isAirGapped() {
		WriteAPIError(w, "forbidden", "literature grounding is blocked by the sovereign air-gap", nil)
		return
	}
	fetchLimit := limit + offset
	if sourceFilter != "all" || yearFrom > 0 || yearTo > 0 || sortBy != "relevance" {
		if fetchLimit < 20 {
			fetchLimit = 20
		}
	}
	if fetchLimit > 25 {
		fetchLimit = 25
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	resp, err := bridge.GroundLiterature(ctx, &pb.LiteratureGroundingRequest{
		Query: query,
		Limit: int32(fetchLimit),
	})
	if err != nil {
		writeBridgeUnavailable(w, "literature_grounding", "GroundLiterature RPC failed: "+err.Error())
		return
	}
	type litRec struct {
		ID              string `json:"id"`
		Title           string `json:"title"`
		Authors         string `json:"authors"`
		Abstract        string `json:"abstract"`
		URL             string `json:"url"`
		Source          string `json:"source"`
		PublicationYear int32  `json:"publication_year"`
		CitationCount   int32  `json:"citation_count"`
	}
	filtered := make([]litRec, 0, len(resp.Records))
	for _, rec := range resp.Records {
		src := "openalex"
		lowerRef := strings.ToLower(rec.Id + " " + rec.Url)
		if strings.Contains(lowerRef, "arxiv") {
			src = "arxiv"
		} else if strings.Contains(lowerRef, "crossref") {
			src = "crossref"
		}
		if sourceFilter != "all" && src != sourceFilter {
			continue
		}
		if yearFrom > 0 && rec.PublicationYear > 0 && int(rec.PublicationYear) < yearFrom {
			continue
		}
		if yearTo > 0 && rec.PublicationYear > 0 && int(rec.PublicationYear) > yearTo {
			continue
		}
		filtered = append(filtered, litRec{
			ID:              rec.Id,
			Title:           rec.Title,
			Authors:         rec.Authors,
			Abstract:        rec.AbstractText,
			URL:             rec.Url,
			Source:          src,
			PublicationYear: rec.PublicationYear,
			CitationCount:   rec.CitationCount,
		})
	}
	switch sortBy {
	case "citations":
		sort.SliceStable(filtered, func(i, j int) bool {
			return filtered[i].CitationCount > filtered[j].CitationCount
		})
	case "year":
		sort.SliceStable(filtered, func(i, j int) bool {
			return filtered[i].PublicationYear > filtered[j].PublicationYear
		})
	}
	total := len(filtered)
	if offset > len(filtered) {
		filtered = filtered[:0]
	} else {
		filtered = filtered[offset:]
		if len(filtered) > limit {
			filtered = filtered[:limit]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"records":  filtered,
		"total":    total,
		"offset":   offset,
		"source":   sourceFilter,
		"sort":     sortBy,
		"cached":   resp.Cached,
		"query":    query,
		"redacted": query != rawQuery,
	})
}

func (s *Server) handleNotebooks(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session_id")
	if sessionID != "" {
		if _, gerr := s.sessionMgr.GetSession(sessionID); gerr != nil {
			WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q: refusing to show another session", sessionID), nil)
			return
		}
		// T-09b: known session — bind caller to session tenant.
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
	}
	if raw, err := s.ledger.GetCampaignState(sessionID); err == nil && len(raw) > 0 {
		var cs agents.CampaignState
		if json.Unmarshal(raw, &cs) == nil && cs.Notebook != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"notebooks": []any{cs.Notebook},
			})
			return
		}
	}
	// No measured notebook means no notebook. The old template path
	// fabricated H2 energies and a provenance hash here; that was a
	// placeholder, not a result. Folds create the notebook.
	writeJSON(w, http.StatusOK, map[string]any{"notebooks": []any{}})
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		// T-09a (D-09 single-lab open mode): lab callers list only
		// their own sessions; bearer lists all (operator); anonymous
		// lists only while the store holds at most one lab.
		q := r.URL.Query().Get("q")
		statusFilter := r.URL.Query().Get("status")
		limit := 100
		if raw := r.URL.Query().Get("limit"); raw != "" {
			if n, perr := strconv.Atoi(raw); perr == nil && n > 0 && n <= 200 {
				limit = n
			}
		}
		offset := 0
		if raw := r.URL.Query().Get("offset"); raw != "" {
			if n, perr := strconv.Atoi(raw); perr == nil && n >= 0 {
				offset = n
			}
		}
		scopeTenant := ""
		if hasNoCredentials(r) {
			if !s.singleTenantStore() {
				WriteAPIError(w, "unauthorized", "multi-lab store: log in or present the operator token to list sessions", nil)
				return
			}
		} else if tenant, _, code := s.checkAuth(r); code != http.StatusOK {
			WriteAPIError(w, "unauthorized", "session required: log in or present the operator token", nil)
			return
		} else {
			scopeTenant = tenant
		}
		sessions, total, err := s.sessionMgr.ListSessionsFiltered(scopeTenant, q, statusFilter, limit, offset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if sessions == nil {
			sessions = []session.Session{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"sessions": sessions,
			"total":    total,
			"limit":    limit,
			"offset":   offset,
			"has_more": offset+len(sessions) < total,
		})
	case http.MethodPost:
		var req struct {
			Title          string   `json:"title"`
			TenantID       string   `json:"tenant_id"`
			SpendLimitUSD  *float64 `json:"spend_limit_usd"`
			TargetMolecule string   `json:"target_molecule,omitempty"`
			ResearchGoal   string   `json:"research_goal,omitempty"`
			Fresh          bool     `json:"fresh,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		// T-09b creation-spoof guard: sessions are spend-attributed to
		// their lab, so minting into another lab is attribution fraud.
		// Bearer (operator) may mint anywhere; lab callers mint in
		// their own lab (empty pins to it); anonymous mints only into
		// the default lab (the zero-login local flow).
		if hasNoCredentials(r) {
			if !s.singleTenantStore() {
				WriteAPIError(w, "unauthorized",
					"multi-lab store: sign in to create a campaign", nil)
				return
			}
			if req.TenantID != "" && req.TenantID != "default" {
				WriteAPIError(w, "forbidden", "anonymous sessions belong to the default lab: log in to use a lab tenant", nil)
				return
			}
			req.TenantID = ""
			// Anonymous callers cannot reach any ReserveSpend>0 path
			// (lens, loops, mandates are all authenticated), but they
			// also get no say in budgets: requested limits above the
			// default are clamped, so spend authority without identity
			// can never mint an above-default budget. Smaller requests
			// (and unset → default) pass through untouched.
			if req.SpendLimitUSD != nil && *req.SpendLimitUSD > session.DefaultBudgetUSD {
				clamped := session.DefaultBudgetUSD
				req.SpendLimitUSD = &clamped
			}
		} else if tenant, ok := s.checkCallerAuth(w, r); !ok {
			return
		} else if tenant != "" {
			if req.TenantID != "" && req.TenantID != tenant {
				WriteAPIError(w, "forbidden", "cannot create sessions in another lab", nil)
				return
			}
			req.TenantID = tenant
		}
		// Build the proposal before minting the session: a production store
		// without a computed anchor must fail closed, not leave a campaignless
		// spend object behind.
		campState, cerr := agents.BuildCampaignProposal(r.Context(), "", req.Title, req.TargetMolecule, s.bridgeClient())
		if cerr != nil {
			http.Error(w, cerr.Error(), http.StatusServiceUnavailable)
			return
		}
		sess, err := s.sessionMgr.CreateSessionWithLimit(req.Title, req.SpendLimitUSD, req.TenantID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Every campaign starts as a proposal. Measured fields stay absent
		// until a real job/claim folds through ReplanWithJobResult.
		campState.SessionID = sess.ID
		if goal := strings.TrimSpace(req.ResearchGoal); goal != "" {
			campState.ResearchGoal = goal
		}
		campBytes, _ := json.Marshal(campState)
		s.ledger.SaveCampaignStateWithTrigger(sess.ID, campBytes, "session-create")
		writeJSON(w, http.StatusCreated, sess)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleSessionRefund returns consumed spend to a session's books (R-32
// mechanism, Go rail). Mirrors handleTenantRefund exactly: admin envelope
// binds tenant + session + amount + reason (verified against the session's
// own tenant — cross-tenant refund refuses); zero/empty/over-refund
// refuse; every outcome seals a ledger event. ReleaseSpend stays the
// reservation-return path; this is the audited money-back path.
func (s *Server) handleSessionRefund(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "refund is POST-only", nil)
		return
	}
	if !s.tenantLimiter.allow(clientKey(r)) {
		WriteAPIError(w, "rate_limited", "rate limit exceeded: slow down and retry", nil)
		return
	}
	var req struct {
		SessionID string              `json:"session_id"`
		Amount    float64             `json:"amount_usd"`
		Reason    string              `json:"reason"`
		Action    tenants.AdminAction `json:"action"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid request body: %v", err), nil)
		return
	}
	if req.SessionID == "" {
		WriteAPIError(w, "bad_request", "session_id is required", nil)
		return
	}
	sess, err := s.sessionMgr.GetSession(req.SessionID)
	if err != nil {
		WriteAPIError(w, "ghost_session", fmt.Sprintf("session %q not found", req.SessionID), nil)
		return
	}
	bound, err := s.bindAdminActionOrSession(r, sess.TenantID, "session_refund_spend",
		map[string]any{"tenant_id": sess.TenantID, "session_id": req.SessionID,
			"amount_usd": req.Amount, "reason": req.Reason}, req.Action)
	if err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	if _, err := s.tenantMgr.VerifyAdminAction(bound); err != nil {
		WriteAPIError(w, "forbidden", "refund envelope signature refused: "+err.Error(), nil)
		return
	}
	updated, err := s.sessionMgr.RefundSpend(bound, req.SessionID, req.Amount, req.Reason)
	if err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleSessionExport returns the validated migration manifest for one
// session (S5). A read, open like other session reads; ghosts 404.
func (s *Server) handleSessionExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SessionID == "" {
		http.Error(w, "export requires {\"session_id\": ...}", http.StatusBadRequest)
		return
	}
	if _, err := s.sessionMgr.GetSession(req.SessionID); err != nil {
		http.Error(w, fmt.Sprintf("unknown session %q: nothing to export", req.SessionID), http.StatusNotFound)
		return
	}
	// T-09b: known session — bind caller to session tenant.
	if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
		return
	}
	man, err := s.sessionMgr.ExportSession(req.SessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, man)
}

// handleSessionImport validates a manifest and activates it with ONE
// ledger record (S5). Bearer-gated at registration: import mints sessions
// (identity + spend attribution), so anonymous callers cannot mint them —
// validation is the content control, the bearer is the identity control.
// An already-present session ID replays the current export (200 +
// replayed:true) instead of forking a duplicate.
func (s *Server) handleSessionImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.refuseIfDiskBlocked(w) {
		return
	}
	var req struct {
		Manifest json.RawMessage `json:"manifest"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Manifest) == 0 {
		http.Error(w, "import requires {\"manifest\": {...}}", http.StatusBadRequest)
		return
	}
	var man session.SessionManifest
	if err := json.Unmarshal(req.Manifest, &man); err != nil {
		http.Error(w, fmt.Sprintf("manifest does not parse: %v", err), http.StatusBadRequest)
		return
	}
	res, err := s.sessionMgr.ImportSession(&man)
	if err != nil {
		status := http.StatusBadRequest
		msg := err.Error()
		if strings.HasPrefix(msg, "import commit:") || strings.HasPrefix(msg, "import activation") {
			status = http.StatusInternalServerError
		}
		http.Error(w, msg, status)
		return
	}
	manifestVersion, _ := strconv.Atoi(res.Manifest.Version)
	if manifestVersion == 0 {
		manifestVersion = 1
	}
	out := map[string]any{"session_id": res.SessionID, "manifest_version": manifestVersion}
	if res.Existing {
		w.Header().Set("X-Idempotent-Replay", "true")
		out["replayed"] = true
		out["manifest"] = res.Manifest
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSessionContext serves the composer's context readout (S8a): the
// measured transcript against the REAL truncation rule (BudgetHistory
// caps), plus summed provider-reported token usage. No vendor window is
// involved — pressure_pct is max(chars/cap, turns/cap), i.e. how close
// the next turn is to the cut the system actually applies. A read:
// ungated like other session reads.
func (s *Server) handleSessionContext(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		http.Error(w, "session_id is required", http.StatusBadRequest)
		return
	}
	if _, err := s.sessionMgr.GetSession(sessionID); err != nil {
		WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q", sessionID), nil)
		return
	}
	// T-09b: known session — bind caller to session tenant.
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	msgs, err := s.sessionMgr.GetMessages(sessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var transcript []llm.ChatMessage
	var promptTok, completionTok int64
	for _, m := range msgs {
		transcript = append(transcript, llm.ChatMessage{Role: m.Role, Content: m.Content})
		if m.UsageJSON != nil && len(*m.UsageJSON) > 0 {
			var u struct {
				PromptTokens     int64 `json:"prompt_tokens"`
				CompletionTokens int64 `json:"completion_tokens"`
				TotalTokens      int64 `json:"total_tokens"`
			}
			if jerr := json.Unmarshal(*m.UsageJSON, &u); jerr == nil {
				promptTok += u.PromptTokens
				completionTok += u.CompletionTokens
			}
		}
	}
	turns, chars, dropped := llm.HistoryPressure(transcript, llm.DefaultMaxHistoryMessages, llm.DefaultMaxHistoryChars)
	pressure := 0.0
	if llm.DefaultMaxHistoryChars > 0 {
		pressure = float64(chars) / float64(llm.DefaultMaxHistoryChars)
	}
	if llm.DefaultMaxHistoryMessages > 0 {
		if pm := float64(turns) / float64(llm.DefaultMaxHistoryMessages); pm > pressure {
			pressure = pm
		}
	}
	activeModel := "local-32k"
	if s.llmSettings != nil {
		if snap := s.llmSettings.GetSnapshot(); snap.ActiveModel != "" {
			activeModel = snap.ActiveModel
		}
	}
	estTokens := llm.EstimateMessagesTokens(transcript)
	thresholds := llm.CompactionThresholds(activeModel, 0)
	stage := 0
	if estTokens >= thresholds.Stage3Restart {
		stage = 3
	} else if estTokens >= thresholds.Stage2Fold {
		stage = 2
	} else if estTokens >= thresholds.Stage1Mask {
		stage = 1
	}
	checkpoints := []map[string]any{}
	if evs, err := s.ledger.GetRecentEvents(sessionID, 60); err == nil {
		for _, ev := range evs {
			if ev.EventType == "context_checkpoint_saved" {
				var p map[string]any
				if json.Unmarshal(ev.Payload, &p) == nil {
					checkpoints = append(checkpoints, map[string]any{
						"event_id":  ev.ID,
						"timestamp": ev.Timestamp,
						"payload":   p,
					})
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":        sessionID,
		"turns":             turns,
		"turn_cap":          llm.DefaultMaxHistoryMessages,
		"history_chars":     chars,
		"history_chars_cap": llm.DefaultMaxHistoryChars,
		"would_drop":        dropped,
		"pressure_pct":      pressure * 100,
		"prompt_tokens":     promptTok,
		"completion_tokens": completionTok,
		"model":             activeModel,
		"estimated_tokens":  estTokens,
		"context_window":    thresholds.ContextWindow,
		"compaction_stage":  stage,
		"thresholds": map[string]int{
			"stage1_mask":    thresholds.Stage1Mask,
			"stage2_fold":    thresholds.Stage2Fold,
			"stage3_restart": thresholds.Stage3Restart,
		},
		"checkpoints": checkpoints,
	})
}

func (s *Server) handleSessionByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
	if sid, ok := experimentExportPath(id); ok {
		s.handleExperimentExport(w, r, sid)
		return
	}
	if strings.HasSuffix(id, "/rocrate") {
		s.handleSessionROCrate(w, r, strings.TrimSuffix(id, "/rocrate"))
		return
	}
	if sid, rest, ok := manuscriptSubpath(id); ok {
		s.handleManuscriptRoute(w, r, sid, rest)
		return
	}
	if sid, entryID, ok := bibliographySubpath(id); ok {
		s.handleSessionBibliography(w, r, sid, entryID)
		return
	}
	if sid, rest, ok := hypothesisSubpath(id); ok {
		s.handleHypothesisRoute(w, r, sid, rest)
		return
	}
	if sid, rest, ok := planSubpath(id); ok {
		s.handlePlanRoute(w, r, sid, rest)
		return
	}
	if sid, planID, ok := approvalSubpath(id); ok {
		s.handleApprovalsRoute(w, r, sid, planID)
		return
	}
	if sid, approvalID, ok := toolApprovalSubpath(id); ok {
		s.handleToolApprovalsRoute(w, r, sid, approvalID)
		return
	}
	if sid, rest, ok := autonomySubpath(id); ok {
		s.handleAutonomyRoute(w, r, sid, rest)
		return
	}
	if sid, rest, ok := receiptSubpath(id); ok {
		s.handleReceiptsRoute(w, r, sid, rest)
		return
	}
	if sid, ok := agenticDigestSubpath(id); ok {
		s.handleAgenticDigest(w, r, sid)
		return
	}
	if sid, ok := agenticModeSubpath(id); ok {
		s.handleAgenticModeRoute(w, r, sid)
		return
	}
	if sid, rest, ok := labKnowledgeSubpath(id); ok {
		s.handleLabKnowledgeRoute(w, r, sid, rest)
		return
	}
	if sid, ok := researchGraphSubpath(id); ok {
		s.handleResearchGraph(w, r, sid)
		return
	}
	if sid, rest, ok := discoveryClaimsSubpath(id); ok {
		s.handleDiscoveryClaimsRoute(w, r, sid, rest)
		return
	}
	if sid, rest, ok := missionSubpath(id); ok {
		s.handleMissionRoute(w, r, sid, rest)
		return
	}
	if sid, rest, ok := statsSubpath(id); ok {
		s.handleStatsRoute(w, r, sid, rest)
		return
	}
	if sid, rest, ok := discoveryLoopSubpath(id); ok {
		s.handleDiscoveryLoopRoute(w, r, sid, rest)
		return
	}
	if strings.HasSuffix(id, "/formal-verifications") {
		s.handleFormalVerification(w, r, strings.TrimSuffix(id, "/formal-verifications"))
		return
	}
	if sid, jobID, annotationID, ok := jobAnnotationSubpath(id); ok {
		s.handleJobAnnotationsRoute(w, r, sid, jobID, annotationID)
		return
	}
	if sid, obsID, ok := observationSubpath(id); ok {
		s.handleToolObservation(w, r, sid, obsID)
		return
	}
	if strings.HasSuffix(id, "/frontier-dossier") {
		s.handleFrontierDossier(w, r, strings.TrimSuffix(id, "/frontier-dossier"))
		return
	}
	if strings.HasSuffix(id, "/messages") {
		sessionID := strings.TrimSuffix(id, "/messages")
		if r.Method != http.MethodGet && r.Method != http.MethodDelete {
			w.Header().Set("Allow", "GET, DELETE")
			WriteAPIError(w, "method_not_allowed", "messages supports GET and DELETE", nil)
			return
		}
		// T-09b: known session — bind caller to session tenant. Ghosts
		// keep legacy behavior; the clear-chat DELETE is destruction,
		// so it takes the same gate as the read.
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
		if r.Method == http.MethodPatch {
			sess, ok := s.authorizeKnownSession(w, r, id)
			if !ok {
				return
			}
			if sess == nil {
				WriteAPIError(w, "not_found", "session not found", nil)
				return
			}
			var req struct {
				Title         *string  `json:"title"`
				SpendLimitUSD *float64 `json:"spend_limit_usd"`
				Status        *string  `json:"status"`
				ResearchGoal  *string  `json:"research_goal"`
			}
			if err := decodeStrict(r, &req); err != nil {
				WriteAPIError(w, "bad_request", "invalid session patch body: "+err.Error(), nil)
				return
			}
			updated, err := s.sessionMgr.UpdateSession(id, req.Title, req.SpendLimitUSD, req.Status)
			if err != nil {
				WriteAPIError(w, "bad_request", err.Error(), nil)
				return
			}
			if req.ResearchGoal != nil {
				if rawState, gerr := s.ledger.GetCampaignState(id); gerr == nil && len(rawState) > 0 {
					var st map[string]any
					if json.Unmarshal(rawState, &st) == nil && st != nil {
						st["research_goal"] = strings.TrimSpace(*req.ResearchGoal)
						if encoded, merr := json.Marshal(st); merr == nil {
							_ = s.ledger.SaveCampaignState(id, encoded)
						}
					}
				}
			}
			writeJSON(w, http.StatusOK, updated)
			return
		}
		if r.Method == http.MethodDelete {
			// Operator "clear chat": messages gone, session + campaign +
			// ledger history survive, erasure sealed as an event.
			n, err := s.sessionMgr.ClearMessages(sessionID)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"cleared": true, "deleted": n, "session_id": sessionID})
			return
		}
		msgs, err := s.sessionMgr.GetMessages(sessionID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
		return
	}
	if strings.HasSuffix(id, "/campaign/synthesize") {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			WriteAPIError(w, "method_not_allowed", "campaign/synthesize supports POST", nil)
			return
		}
		sessionID := strings.TrimSuffix(id, "/campaign/synthesize")
		var req struct {
			Prompt string `json:"prompt"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		// T-09b: known session — bind caller to session tenant (this
		// endpoint also writes campaign state, so the gate covers both).
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
		sess, err := s.sessionMgr.GetSession(sessionID)
		if err != nil {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		prompt := req.Prompt
		if prompt == "" {
			prompt = sess.Title
		}
		if rawState, gerr := s.ledger.GetCampaignState(sessionID); gerr == nil && len(rawState) > 0 {
			var existing agents.CampaignState
			if json.Unmarshal(rawState, &existing) == nil &&
				(existing.Epistemics != nil || existing.Notebook != nil || len(existing.Trajectory) > 0) {
				http.Error(w, "campaign already carries measured evidence; a new proposal cannot overwrite it", http.StatusConflict)
				return
			}
		}
		state, err := agents.BuildCampaignProposal(r.Context(), sessionID, prompt, "", s.bridgeClient())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		stateBytes, _ := json.Marshal(state)
		s.ledger.SaveCampaignStateWithTrigger(sessionID, stateBytes, triggerLabel("synthesize", prompt))
		s.ledger.AppendEvent(sessionID, "campaign_synthesized", map[string]any{
			"target": state.TargetSystem,
			"prompt": prompt,
		})
		writeJSON(w, http.StatusOK, state)
		return
	}
	// Workflow journal: newest-first runs for this session. A
	// repair_required row means an executor was interrupted; it is never
	// presented as completed.
	if strings.HasSuffix(id, "/workflows") {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			WriteAPIError(w, "method_not_allowed", "workflows supports GET", nil)
			return
		}
		sessionID := strings.TrimSuffix(id, "/workflows")
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				limit = n
			}
		}
		runs, err := s.ledger.ListWorkflowRuns(sessionID, limit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if runs == nil {
			runs = []ledger.WorkflowRun{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"workflows": runs})
		return
	}
	// Claim review history/decision: append-only, separate from the immutable
	// claim row. GET returns reviews; POST records accepted/contested/reopened.
	if strings.Contains(id, "/claims/") {
		parts := strings.SplitN(id, "/claims/", 2)
		sessionID, rest := parts[0], parts[1]
		// B4: record one typed evidence link. Measured rows are derived from
		// the job row (id + result digest); the client cannot state its own
		// digest. Non-measured kinds require an explicit source reference.
		if strings.HasSuffix(rest, "/evidence") {
			claimID := strings.TrimSuffix(rest, "/evidence")
			if claimID == "" || strings.Contains(claimID, "/") {
				WriteAPIError(w, "bad_request", "evidence path is /claims/{claim_id}/evidence", nil)
				return
			}
			if r.Method != http.MethodPost {
				WriteAPIError(w, "method_not_allowed", "claim evidence is POST-only", nil)
				return
			}
			if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
				return
			}
			claim, cerr := s.ledger.GetClaimRecord(sessionID, claimID)
			if cerr != nil {
				WriteAPIError(w, "internal", "claim read failed", nil)
				return
			}
			if claim == nil {
				WriteAPIError(w, "not_found", "unknown claim for this session", nil)
				return
			}
			var req struct {
				Kind             string `json:"kind"`
				JobID            string `json:"job_id"`
				SourceRef        string `json:"source_ref"`
				ReceiptEntryHash string `json:"receipt_entry_hash"`
			}
			if err := decodeStrict(r, &req); err != nil {
				WriteAPIError(w, "bad_request", fmt.Sprintf("invalid evidence request: %v", err), nil)
				return
			}
			ev := ledger.ClaimEvidence{Kind: strings.TrimSpace(req.Kind), SourceRef: strings.TrimSpace(req.SourceRef), ReceiptEntryHash: req.ReceiptEntryHash}
			switch ev.Kind {
			case "job_result", "classical_anchor":
				if s.jobRunner == nil {
					WriteAPIError(w, "server_misconfigured", "job runner unavailable: measured evidence cannot be linked", nil)
					return
				}
				job, jerr := s.jobRunner.GetJob(strings.TrimSpace(req.JobID))
				if jerr != nil || job == nil || job.SessionID != sessionID {
					WriteAPIError(w, "not_found", "unknown job for this session", nil)
					return
				}
				ev.JobID = job.ID
				ev.ResultSHA256 = ledger.ResultDigest(job.ResultJSON)
			}
			if err := s.ledger.AddClaimEvidence(sessionID, claimID, ev); err != nil {
				WriteAPIError(w, "bad_request", err.Error(), nil)
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "claim_id": claimID, "evidence": ev})
			return
		}
		// B4: claim provenance rows (typed evidence links), read-only.
		if strings.HasSuffix(rest, "/provenance") {
			claimID := strings.TrimSuffix(rest, "/provenance")
			if claimID == "" || strings.Contains(claimID, "/") {
				WriteAPIError(w, "bad_request", "provenance path is /claims/{claim_id}/provenance", nil)
				return
			}
			if r.Method != http.MethodGet {
				WriteAPIError(w, "method_not_allowed", "claim provenance is GET-only", nil)
				return
			}
			if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
				return
			}
			claim, evidence, summary, err := s.ledger.ClaimProvenance(sessionID, claimID)
			if err != nil {
				WriteAPIError(w, "internal", "claim provenance read failed", nil)
				return
			}
			if claim == nil {
				WriteAPIError(w, "not_found", "unknown claim for this session", nil)
				return
			}
			if evidence == nil {
				evidence = []ledger.ClaimEvidence{}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true, "claim": claim, "evidence": evidence, "summary": summary,
			})
			return
		}
		claimID := strings.TrimSuffix(strings.TrimSuffix(rest, "/reviews"), "/review")
		if claimID != "" && (strings.HasSuffix(rest, "/reviews") || strings.HasSuffix(rest, "/review")) {
			if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
				return
			}
			if r.Method == http.MethodGet || strings.HasSuffix(rest, "/reviews") {
				reviews, err := s.ledger.ListClaimReviews(sessionID, claimID, 50)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				if reviews == nil {
					reviews = []ledger.ClaimReview{}
				}
				writeJSON(w, http.StatusOK, map[string]any{"reviews": reviews})
				return
			}
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			var req struct {
				Decision string `json:"decision"`
				Reason   string `json:"reason"`
				Evidence string `json:"evidence_json"`
			}
			if err := decodeStrict(r, &req); err != nil {
				WriteAPIError(w, "bad_request", fmt.Sprintf("invalid review request: %v", err), nil)
				return
			}
			reviewer := s.callerActor(r)
			rec, err := s.ledger.MintClaimReviewSigned(sessionID, claimID, req.Decision, req.Reason, reviewer, req.Evidence, s.signerPrivKey)
			if err != nil {
				if errors.Is(err, ledger.ErrAnchorMissing) {
					WriteAPIError(w, "anchor_missing", err.Error(), nil)
					return
				}
				WriteAPIError(w, "bad_request", err.Error(), nil)
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{"review": rec})
			return
		}
	}
	// Claim history: every cited [clm-…] ID resolves here, newest first.
	// Unknown sessions resolve to an empty list, never an error shell.
	if strings.HasSuffix(id, "/claims") {
		sessionID := strings.TrimSuffix(id, "/claims")
		// T-09b: ghosts resolve to an empty list (documented contract);
		// known sessions bind caller to session tenant.
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				limit = n
			}
		}
		if limit > 200 {
			limit = 200
		}
		offset := 0
		if raw := r.URL.Query().Get("offset"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				offset = n
			}
		}
		records, hasMore, err := s.ledger.ListClaimRecordsPage(sessionID, limit, offset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if records == nil {
			records = []ledger.ClaimRecord{}
		}
		nextOffset := offset + len(records)
		writeJSON(w, http.StatusOK, map[string]any{
			"claims": records, "offset": offset, "limit": limit,
			"next_offset": nextOffset, "has_more": hasMore,
		})
		return
	}
	if strings.HasSuffix(id, "/campaign/versions") {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			WriteAPIError(w, "method_not_allowed", "campaign/versions supports GET", nil)
			return
		}
		sessionID := strings.TrimSuffix(id, "/campaign/versions")
		// T-09b: ghosts resolve to an empty list (documented contract);
		// known sessions bind caller to session tenant.
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				limit = n
			}
		}
		if limit > 200 {
			limit = 200
		}
		versions, err := s.ledger.GetCampaignVersions(sessionID, limit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if versions == nil {
			versions = []ledger.CampaignVersion{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"versions": versions})
		return
	}
	if strings.HasSuffix(id, "/campaign") {
		if r.Method != http.MethodGet && r.Method != http.MethodPut {
			w.Header().Set("Allow", "GET, PUT")
			WriteAPIError(w, "method_not_allowed", "campaign supports GET and PUT", nil)
			return
		}
		sessionID := strings.TrimSuffix(id, "/campaign")
		// T-09b: known session — bind caller to session tenant. Ghosts
		// keep legacy behavior below (state serve or synthesize path).
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
		if r.Method == http.MethodPut {
			s.putCampaignAtRevision(w, r, sessionID)
			return
		}
		rawState, rev, err := s.ledger.GetCampaignStateWithRevision(sessionID)
		if err == nil && len(rawState) > 0 {
			rawState = s.hydrateCampaignEpistemics(sessionID, rawState)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Campaign-Revision", strconv.FormatInt(rev, 10))
			w.WriteHeader(http.StatusOK)
			w.Write(rawState)
			return
		}
		sess, err := s.sessionMgr.GetSession(sessionID)
		if err != nil {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		state, err := agents.BuildCampaignProposal(r.Context(), sessionID, sess.Title, "", s.bridgeClient())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		stateBytes, _ := json.Marshal(state)
		s.ledger.SaveCampaignStateWithTrigger(sessionID, stateBytes, "campaign-fetch")
		writeJSON(w, http.StatusOK, state)
		return
	}
	if strings.HasSuffix(id, "/campaign/flight-recorder") || strings.HasSuffix(id, "/flight-recorder") {
		sessionID := strings.TrimSuffix(strings.TrimSuffix(id, "/campaign/flight-recorder"), "/flight-recorder")
		s.handleCampaignFlightRecorder(w, r, sessionID)
		return
	}
	// T-10b: settle restart-orphan loops (DB-keyed: the action handler
	// 404s without an in-memory engine, so orphans need their own path).
	if strings.HasSuffix(id, "/loops/settle") {
		s.handleLoopSettle(w, r, strings.TrimSuffix(id, "/loops/settle"))
		return
	}
	if id == "" {
		http.Error(w, "missing session id", http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodPatch {
		sess, ok := s.authorizeKnownSession(w, r, id)
		if !ok {
			return
		}
		if sess == nil {
			WriteAPIError(w, "not_found", "session not found", nil)
			return
		}
		var req struct {
			Title         *string  `json:"title"`
			SpendLimitUSD *float64 `json:"spend_limit_usd"`
			Status        *string  `json:"status"`
			ResearchGoal  *string  `json:"research_goal"`
		}
		if err := decodeStrict(r, &req); err != nil {
			WriteAPIError(w, "bad_request", "invalid session patch body: "+err.Error(), nil)
			return
		}
		updated, err := s.sessionMgr.UpdateSession(id, req.Title, req.SpendLimitUSD, req.Status)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		if req.ResearchGoal != nil {
			if rawState, gerr := s.ledger.GetCampaignState(id); gerr == nil && len(rawState) > 0 {
				var st map[string]any
				if json.Unmarshal(rawState, &st) == nil && st != nil {
					st["research_goal"] = strings.TrimSpace(*req.ResearchGoal)
					if encoded, merr := json.Marshal(st); merr == nil {
						_ = s.ledger.SaveCampaignState(id, encoded)
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, updated)
		return
	}
	if r.Method == http.MethodDelete {
		// T-09b: destruction binds caller to session tenant. Ghosts
		// keep the legacy not-found mapping below.
		if _, ok := s.authorizeKnownSession(w, r, id); !ok {
			return
		}
		if evidence, err := s.ledger.CountEvidenceManuscripts(id); err != nil {
			WriteAPIError(w, "internal", "publication evidence check failed", nil)
			return
		} else if evidence > 0 {
			tenant, _, code := s.checkAuth(r)
			if code != http.StatusOK || tenant != "" {
				WriteAPIError(w, "forbidden", "deleting a session with signed or built manuscripts requires the operator bearer", nil)
				return
			}
			if r.URL.Query().Get("acknowledge_publication_loss") != "1" {
				WriteAPIError(w, "publication_evidence_present",
					fmt.Sprintf("%d signed/built manuscript(s) are publication evidence; export them with `kubonad manuscript-export` first, then retry with ?acknowledge_publication_loss=1", evidence), nil)
				return
			}
		}
		if err := s.sessionMgr.DeleteSession(id, s.signerPrivKey); err != nil {
			var blocked *session.DeleteBlockedError
			if errors.As(err, &blocked) {
				WriteAPIError(w, "delete_blocked", blocked.Error(), map[string]any{
					"session_id": blocked.SessionID,
					"blockers":   blocked.Blockers,
				})
				return
			}
			var receipt *session.DeleteReceiptError
			if errors.As(err, &receipt) {
				// The rows are gone; the audit receipt is not. A 200 with an
				// explicit warning is honest — a 500 would invite a retry that
				// can never succeed ("session not found").
				writeJSON(w, http.StatusOK, map[string]any{
					"deleted":       true,
					"session_id":    id,
					"receipt":       "failed",
					"receipt_error": receipt.Error(),
				})
				return
			}
			if strings.Contains(err.Error(), "session not found") {
				http.Error(w, err.Error(), http.StatusNotFound)
			} else {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "session_id": id, "receipt": "recorded"})
		return
	}
	sess, err := s.sessionMgr.GetSession(id)
	if err != nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	// T-09b: known session — bind caller to session tenant (this also
	// covers the tenant_id field the single-session read discloses).
	if !s.authorizeSessionRead(w, r, sess) {
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) requireSession(sessionID string) (string, error) {
	if sessionID == "" {
		return "", fmt.Errorf("missing session_id: spend-attributed calls must name an existing session")
	}
	if _, err := s.sessionMgr.GetSession(sessionID); err != nil {
		return "", fmt.Errorf("unknown session %q: refusing to attach spend elsewhere", sessionID)
	}
	return sessionID, nil
}

func (s *Server) ensureSession(sessionID string) (string, error) {
	// W2.2 / G7: fail-closed attribution — chat/stream/regenerate never
	// mint a session implicitly. A missing id 404s (no tenant to bill)
	// and an unknown id 404s (refusing to attach content elsewhere).
	// Callers map this error to 404.
	if sessionID == "" {
		return "", fmt.Errorf("missing session_id: chat calls must name an existing session")
	}
	if _, err := s.sessionMgr.GetSession(sessionID); err != nil {
		return "", fmt.Errorf("unknown session %q: refusing to attach content to another session", sessionID)
	}
	return sessionID, nil
}

func (s *Server) handleChatMessages(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session_id")

	switch r.Method {
	case http.MethodGet:
		if sessionID == "" {
			writeJSON(w, http.StatusOK, map[string]any{"messages": []any{}})
			return
		}
		sess, gerr := s.sessionMgr.GetSession(sessionID)
		if gerr != nil {
			WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q: refusing to read another session", sessionID), nil)
			return
		}
		if !s.authorizeSessionRead(w, r, sess) {
			return
		}
		// T-09b: known session — bind caller to session tenant.
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
		msgs, err := s.sessionMgr.GetMessages(sessionID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
	case http.MethodPost:
		if s.refuseAnonymousChat(w, r) {
			return
		}
		var req struct {
			SessionID string `json:"session_id"`
			Role      string `json:"role"`
			Content   string `json:"content"`
			AgentID   string `json:"agent_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		// S2: chat writes mint LLM spend + message rows — new work.
		if s.refuseIfDiskBlocked(w) {
			return
		}
		// K4: cloud LLM entries check the global dollar cap first.
		if err := s.checkLLMBudget(); err != nil {
			http.Error(w, err.Error(), http.StatusTooManyRequests)
			return
		}
		if sessionID == "" {
			sessionID = req.SessionID
		}
		var err error
		sessionID, err = s.ensureSession(sessionID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		// T-09c: content writes bind caller to session tenant (cross-lab
		// graffiti without it). Same D-09 rule as reads.
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
		if req.Role == "" {
			req.Role = "user"
		}
		if req.Role != "user" && req.Role != "assistant" {
			WriteAPIError(w, "bad_request", "role must be 'user' or 'assistant'", nil)
			return
		}

		userMsg, err := s.sessionMgr.AddMessage(sessionID, req.Role, req.Content, nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		// Autonomous Epistemic Routing via the configured engine
		genStart := time.Now()
		turnEventsBefore := s.latestEventID(sessionID)
		agent := s.resolveCustomAgent(req.AgentID)
		botReply, proposalJSON, observations, err := s.generateCopilotResponseForAgent(r.Context(), sessionID, req.Content, agent)
		genMs := time.Since(genStart).Milliseconds()
		if err != nil && botReply == "" {
			prov, model, _ := s.llmSettings.GetModelForRole("copilot")
			botReply = engineNotice(string(prov), model, err)
		}
		assistantMsg, _ := s.sessionMgr.AddMessage(sessionID, "assistant", botReply, proposalJSON)
		if assistantMsg != nil && agent != nil {
			_ = s.sessionMgr.AttachAgent(assistantMsg.ID, agent.ID)
		}
		if assistantMsg != nil && len(observations) > 0 {
			_ = s.sessionMgr.AttachToolCalls(assistantMsg.ID, toolCallSummaries(observations))
		}
		proposalID, proposalDigest, proposalErr := "", "", ""
		if assistantMsg != nil && proposalJSON != nil {
			proposalID, proposalDigest, proposalErr = s.mintProposalForMessage(sessionID, assistantMsg.ID, len(observations) > 0)
			if proposalID != "" {
				assistantMsg.ProposalID, assistantMsg.ProposalDigest = proposalID, proposalDigest
			}
		}
		citationReport, citationsJSON := s.citationReportForSession(sessionID, botReply, observations)
		if assistantMsg != nil && citationsJSON != nil {
			_ = s.sessionMgr.SetMessageCitations(assistantMsg.ID, citationsJSON)
			assistantMsg.Citations = citationsJSON
		}

		// Served-model observability: the UI shows which model answered, so a
		// stale selection is visible, never silent (2026-10-11).
		_, servedModel, _ := s.llmSettings.GetModelForRole("copilot")

		// Memory write-back: this turn's outcome becomes recallable context.
		// One ledger read: the tool list feeds both the content and the
		// importance rating.
		turnTools := s.toolNamesSince(sessionID, turnEventsBefore)
		s.retainTurnExperience(sessionID, "chat", req.Content,
			chatOutcome(botReply, proposalJSON != nil, err), turnTools,
			chatImportance(proposalJSON != nil, err != nil, len(turnTools) > 0))

		writeJSON(w, http.StatusCreated, map[string]any{
			"user_message":      userMsg,
			"assistant_message": assistantMsg,
			"user":              userMsg,
			"assistant":         assistantMsg,
			"model":             servedModel,
			"proposal_id":       proposalID,
			"proposal_digest":   proposalDigest,
			"proposal_error":    proposalErr,
			"citations":         citationReport,
			"follow_ups":        buildCopilotFollowUps(observations, proposalJSON, &citationReport),
			"duration_ms":       genMs,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleChatStream is the streaming twin of the chat POST: provider SSE
// tokens forward to the browser live, then the same finalization runs
// (proposal extraction, sanitation, campaign synthesis) and a done event
// carries the stored records. Failures arrive as error events carrying the
// provider-aware notice — never silence.
func (s *Server) handleChatStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.refuseAnonymousChat(w, r) {
		return
	}
	// S2: streaming generation is new work (spend + rows).
	if s.refuseIfDiskBlocked(w) {
		return
	}
	// K4: cloud LLM entries check the global dollar cap first.
	if err := s.checkLLMBudget(); err != nil {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	var writeMu sync.Mutex
	emit := func(event string, payload any) {
		raw, _ := json.Marshal(payload)
		writeMu.Lock()
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(raw))
		flusher.Flush()
		writeMu.Unlock()
	}

	// The tool loop and the provider's first token can take far longer than
	// one client stall window. SSE comments are enough to prove liveness
	// (the client refreshes on any bytes) and keep a slow local model from
	// being mistaken for a dead backend. Write under the same mutex as
	// tokens, and stop before the handler returns.
	heartbeatStop := make(chan struct{})
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatStop:
				return
			case <-ticker.C:
				writeMu.Lock()
				fmt.Fprintf(w, ": heartbeat %s\n\n", time.Now().UTC().Format(time.RFC3339))
				flusher.Flush()
				writeMu.Unlock()
			}
		}
	}()
	defer func() {
		close(heartbeatStop)
		<-heartbeatDone
	}()

	sessionID := r.URL.Query().Get("session_id")
	var req struct {
		SessionID string `json:"session_id"`
		Role      string `json:"role"`
		Content   string `json:"content"`
		AgentID   string `json:"agent_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		emit("error", map[string]any{"error": "invalid request body"})
		return
	}
	if sessionID == "" {
		sessionID = req.SessionID
	}
	var err error
	sessionID, err = s.ensureSession(sessionID)
	if err != nil {
		emit("error", map[string]any{"error": err.Error()})
		return
	}
	// T-09c: same binding as chat POST — reported as an error event
	// (SSE headers are already sent; no status line left to write).
	if sess, gerr := s.sessionMgr.GetSession(sessionID); gerr == nil {
		if allow, _, msg := s.checkSessionTenant(r, sess); !allow {
			emit("error", map[string]any{"error": msg})
			return
		}
	}
	if req.Role == "" {
		req.Role = "user"
	}
	if req.Role != "user" && req.Role != "assistant" {
		emit("error", map[string]any{"error": "role must be 'user' or 'assistant'"})
		return
	}
	userMsg, err := s.sessionMgr.AddMessage(sessionID, req.Role, req.Content, nil)
	if err != nil {
		emit("error", map[string]any{"error": err.Error()})
		return
	}
	emit("started", map[string]any{"user": userMsg})

	// History mirrors generateCopilotResponse (same system contract).
	recentMsgs, _ := s.sessionMgr.GetMessages(sessionID)
	history := []llm.ChatMessage{{Role: "system", Content: s.copilotSystemPrompt() + s.proposalDismissalContext(sessionID) + s.settledJobsContextSummary(sessionID)}}
	for _, m := range recentMsgs {
		if m.Role == "user" || m.Role == "assistant" {
			history = append(history, llm.ChatMessage{Role: m.Role, Content: m.Content})
		}
	}
	history = appendCurrentUserTurn(history, req.Content)
	history = llm.BudgetHistory(history, 0, 0)
	history = withRecalledMemory(history, s.recallContextForTurn(sessionID, req.Content))

	streamCtx, cancel := context.WithTimeout(r.Context(), 600*time.Second)
	defer cancel()

	// Same tool loop as the unary path: observe live state first, stream tool
	// start/result cards to the client, then stream the final answer.
	streamEventsBefore := s.latestEventID(sessionID)
	streamAgent := s.resolveCustomAgent(req.AgentID)
	if streamAgent != nil {
		streamCtx = withAgentTools(streamCtx, streamAgent.MCPTools)
	}
	history, observations := s.resolveWithToolsWithEvents(streamCtx, sessionID, history, func(ev string, payload map[string]any) {
		emit(ev, payload)
	})

	citationFilter := &CitationStreamFilter{}
	streamRes, streamErr := s.llmClient.CompleteStream(streamCtx, "copilot", history, func(tok string) {
		if out := citationFilter.Push(tok); out != "" {
			emit("token", map[string]any{"text": out})
		}
	})
	if rest := citationFilter.Flush(); rest != "" {
		emit("token", map[string]any{"text": rest})
	}
	if streamErr != nil {
		prov, model, _ := s.llmSettings.GetModelForRole("copilot")
		outcome := streamFailureOutcome(streamErr)
		partial := ""
		if streamRes != nil {
			partial = strings.TrimSpace(streamRes.Text)
		}
		var shown *session.ChatMessage
		if partial != "" {
			// The partial text is the model's own output and stays in
			// history. The outcome says the turn did not finish.
			display := partial + "\n\n[" + outcome + "] stream ended before the provider finished"
			msg, _ := s.sessionMgr.AddMessage(sessionID, "assistant", display, nil)
			shown = msg
			if msg != nil && streamRes != nil {
				streamMs := streamRes.Duration.Milliseconds()
				var streamUsage *json.RawMessage
				if streamRes.Usage != nil {
					if rawUsage, merr := json.Marshal(streamRes.Usage); merr == nil {
						u := json.RawMessage(rawUsage)
						streamUsage = &u
					}
				}
				if streamMs > 0 || streamUsage != nil {
					_ = s.sessionMgr.SetMessageUsage(msg.ID, streamMs, streamUsage)
					if streamMs > 0 {
						msg.DurationMs = &streamMs
					}
					msg.UsageJSON = streamUsage
				}
			}
		}
		// Provider error text is an operator notice, not an assistant turn.
		// History rebuilds skip this role, so the next prompt cannot replay it.
		notice := engineNotice(string(prov), model, streamErr)
		noticeMsg, _ := s.sessionMgr.AddMessage(sessionID, chatRoleNotice, notice, nil)
		if shown == nil {
			shown = noticeMsg
		}
		_, servedModel, _ := s.llmSettings.GetModelForRole("copilot")
		streamTools := s.toolNamesSince(sessionID, streamEventsBefore)
		s.retainTurnExperience(sessionID, "chat-stream", req.Content, outcome, streamTools,
			chatImportance(false, true, len(streamTools) > 0))
		emit("done", map[string]any{
			"user": userMsg, "assistant": shown, "model": servedModel, "outcome": outcome,
		})
		return
	}
	raw := streamRes.Text
	finish := streamRes.Finish
	if finish == "length" {
		raw += copilotTruncationNotice
	}
	display, proposalJSON, multiProposal := extractProposal(raw)
	if multiProposal {
		display += "\n\n⚠️ Multiple proposals generated — ambiguous intent, none kept. Resubmit one."
	}
	// Streaming is the console's primary chat path. Mirror the non-streaming
	// fallback ONLY when the model emitted a tool-only dead turn (empty display)
	// or the user explicitly asked for a launchable experiment/proposal — never
	// attach a spurious fallback card to a completed analytical response.
	if proposalJSON == nil && !multiProposal && shouldSynthesizeFallbackProposal(req.Content, display) {
		proposalJSON = s.fallbackProposal(req.Content, raw)
	}
	preSummary := display
	display = sanitizeCopilotReply(display)
	display = ensureAssistantText(display, observations, proposalJSON != nil)
	assistantMsg, _ := s.sessionMgr.AddMessage(sessionID, "assistant", display, proposalJSON)
	if assistantMsg != nil && len(observations) > 0 {
		_ = s.sessionMgr.AttachToolCalls(assistantMsg.ID, toolCallSummaries(observations))
	}
	proposalID, proposalDigest, proposalErr := "", "", ""
	if assistantMsg != nil && proposalJSON != nil {
		proposalID, proposalDigest, proposalErr = s.mintProposalForMessage(sessionID, assistantMsg.ID, len(observations) > 0)
		if proposalID != "" {
			assistantMsg.ProposalID, assistantMsg.ProposalDigest = proposalID, proposalDigest
		}
	}
	citationReport, citationsJSON := s.citationReportForSession(sessionID, display, observations)
	if assistantMsg != nil && citationsJSON != nil {
		_ = s.sessionMgr.SetMessageCitations(assistantMsg.ID, citationsJSON)
		assistantMsg.Citations = citationsJSON
	}
	_, servedModel, _ := s.llmSettings.GetModelForRole("copilot")
	// Persist measured cost on the stored message (NULL when unreported).
	streamMs := streamRes.Duration.Milliseconds()
	var streamUsage *json.RawMessage
	if streamRes.Usage != nil {
		if rawUsage, merr := json.Marshal(streamRes.Usage); merr == nil {
			u := json.RawMessage(rawUsage)
			streamUsage = &u
		}
	}
	if streamMs > 0 || streamUsage != nil {
		_ = s.sessionMgr.SetMessageUsage(assistantMsg.ID, streamMs, streamUsage)
		if streamMs > 0 {
			assistantMsg.DurationMs = &streamMs
		}
		assistantMsg.UsageJSON = streamUsage
	}

	streamOutcome := chatOutcome(preSummary, proposalJSON != nil, streamErr)
	if streamRes.Finish == "length" {
		streamOutcome += " (truncated at token budget)"
	}
	streamTools := s.toolNamesSince(sessionID, streamEventsBefore)
	s.retainTurnExperience(sessionID, "chat-stream", req.Content, streamOutcome, streamTools,
		chatImportance(proposalJSON != nil, streamErr != nil, len(streamTools) > 0))
	emit("done", map[string]any{
		"user": userMsg, "assistant": assistantMsg,
		"proposal": proposalJSON, "proposal_id": proposalID,
		"proposal_digest": proposalDigest, "proposal_error": proposalErr,
		"citations": citationReport, "model": servedModel,
		"follow_ups":  buildCopilotFollowUps(observations, proposalJSON, &citationReport),
		"duration_ms": streamRes.Duration.Milliseconds(), "usage": streamRes.Usage,
	})
}

// handleChatRegenerate re-runs generation for the last user message without
// duplicating it: trailing assistant messages are dropped first, then the
// standard unary path answers the surviving prompt. Same envelope as chat
// POST plus duration_ms.
func (s *Server) handleChatRegenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.refuseAnonymousChat(w, r) {
		return
	}
	// S2: regeneration mints a fresh assistant turn — new work.
	if s.refuseIfDiskBlocked(w) {
		return
	}
	// K4: cloud LLM entries check the global dollar cap first.
	if err := s.checkLLMBudget(); err != nil {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	var req struct {
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	sessionID, err := s.ensureSession(req.SessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	// T-09c: regeneration spends on the session's lab — bind the caller.
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	prompt, err := s.sessionMgr.DropTrailingAssistant(sessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	genStart := time.Now()
	regenEventsBefore := s.latestEventID(sessionID)
	botReply, proposalJSON, observations, genErr := s.generateCopilotResponse(r.Context(), sessionID, prompt)
	genMs := time.Since(genStart).Milliseconds()
	if genErr != nil && botReply == "" {
		prov, model, _ := s.llmSettings.GetModelForRole("copilot")
		botReply = engineNotice(string(prov), model, genErr)
	}
	assistantMsg, _ := s.sessionMgr.AddMessage(sessionID, "assistant", botReply, proposalJSON)
	if assistantMsg != nil && len(observations) > 0 {
		_ = s.sessionMgr.AttachToolCalls(assistantMsg.ID, toolCallSummaries(observations))
	}
	regenProposalID, regenProposalDigest, regenProposalErr := "", "", ""
	if assistantMsg != nil && proposalJSON != nil {
		regenProposalID, regenProposalDigest, regenProposalErr = s.mintProposalForMessage(sessionID, assistantMsg.ID, len(observations) > 0)
		if regenProposalID != "" {
			assistantMsg.ProposalID, assistantMsg.ProposalDigest = regenProposalID, regenProposalDigest
		}
	}
	regenCitations, regenCitationsJSON := s.citationReportForSession(sessionID, botReply, observations)
	if assistantMsg != nil && regenCitationsJSON != nil {
		_ = s.sessionMgr.SetMessageCitations(assistantMsg.ID, regenCitationsJSON)
		assistantMsg.Citations = regenCitationsJSON
	}
	if genMs > 0 {
		_ = s.sessionMgr.SetMessageUsage(assistantMsg.ID, genMs, nil)
		assistantMsg.DurationMs = &genMs
	}
	_, servedModel, _ := s.llmSettings.GetModelForRole("copilot")
	regenTools := s.toolNamesSince(sessionID, regenEventsBefore)
	s.retainTurnExperience(sessionID, "regenerate", prompt,
		chatOutcome(botReply, proposalJSON != nil, genErr), regenTools,
		chatImportance(proposalJSON != nil, genErr != nil, len(regenTools) > 0))
	writeJSON(w, http.StatusCreated, map[string]any{
		"assistant_message": assistantMsg,
		"assistant":         assistantMsg,
		"model":             servedModel,
		"proposal_id":       regenProposalID,
		"proposal_digest":   regenProposalDigest,
		"proposal_error":    regenProposalErr,
		"citations":         regenCitations,
		"duration_ms":       genMs,
		"regenerated_from":  prompt,
	})
}

// handleChatFeedback persists the current 👍/👎 vote on an assistant message
// and appends the audit event. GET hydrates the votes after reload; an empty
// vote clears the selection. The actor comes from auth, never the client.
func (s *Server) handleChatFeedback(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	if r.Method == http.MethodGet {
		if sessionID == "" {
			WriteAPIError(w, "bad_request", "session_id is required", nil)
			return
		}
		if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
			return
		}
		rows, err := s.ledger.ListChatFeedback(sessionID)
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		if rows == nil {
			rows = []ledger.ChatFeedback{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"feedback": rows})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		SessionID string `json:"session_id"`
		MessageID string `json:"message_id"`
		Vote      string `json:"vote"`
		Reason    string `json:"reason"`
	}
	if err := decodeStrict(r, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.SessionID == "" {
		req.SessionID = sessionID
	}
	if req.Vote != "up" && req.Vote != "down" && req.Vote != "" {
		http.Error(w, "vote must be 'up', 'down', or empty", http.StatusBadRequest)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
		return
	}
	msgs, err := s.sessionMgr.GetMessages(req.SessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	found := false
	for _, m := range msgs {
		if m.ID == req.MessageID && m.Role == "assistant" {
			found = true
			break
		}
	}
	if !found {
		http.Error(w, "assistant message not found in session", http.StatusNotFound)
		return
	}
	actor := s.callerActor(r)
	previous, err := s.ledger.UpsertChatFeedback(req.SessionID, req.MessageID, req.Vote, req.Reason, actor)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	if err := s.ledger.AppendEvent(req.SessionID, "chat_feedback", map[string]any{
		"message_id": req.MessageID, "vote": req.Vote, "previous": previous, "reason": req.Reason, "actor": actor,
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"recorded": true, "message_id": req.MessageID, "vote": req.Vote,
		"previous": previous, "cleared": req.Vote == "",
	})
}

// callerActor names the authenticated caller for feedback/review audit rows.
// It is a role label, never a client-supplied identity.
func (s *Server) callerActor(r *http.Request) string {
	if hasNoCredentials(r) {
		if s.singleTenantStore() {
			return "local_researcher"
		}
		return "anonymous"
	}
	tenant, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		return "unknown"
	}
	if tenant == "" {
		return "operator"
	}
	return "lab_admin:" + tenant
}

// handleChatRewrite implements edit-resend branching: a user message is
// replaced and every later message is deleted, restarting the thread from
// the edited turn. The caller then regenerates (or leaves the clean branch).
func (s *Server) handleChatRewrite(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// S2: rewrite mutates rows — same gate class as chat writes.
	if s.refuseIfDiskBlocked(w) {
		return
	}
	var req struct {
		SessionID       string `json:"session_id"`
		MessageID       string `json:"message_id"`
		Content         string `json:"content"`
		ExpectedContent string `json:"expected_content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Content == "" {
		http.Error(w, "content must not be empty", http.StatusBadRequest)
		return
	}
	// S7: ghost sessions 404 explicitly (previously conflated with
	// ghost messages under one 400).
	if _, gerr := s.sessionMgr.GetSession(req.SessionID); gerr != nil {
		http.Error(w, fmt.Sprintf("unknown session %q: nothing to rewrite", req.SessionID), http.StatusNotFound)
		return
	}
	// T-09c: rewrite deletes the session's later rows — bind the caller.
	if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
		return
	}
	msg, err := s.sessionMgr.RewriteUserMessage(req.SessionID, req.MessageID, req.Content, req.ExpectedContent)
	if err != nil {
		if err == session.ErrContentMismatch {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rewritten": true, "message": msg})
}

// shouldSynthesizeFallbackProposal guards server-fallback proposal generation:
// fire when the model returned no prose (tool-only dead turn) OR the prompt
// asks to propose/design/launch/run an experiment; never attach a spurious
// scaffolding card to a completed analytical response.
func shouldSynthesizeFallbackProposal(content, display string) bool {
	if strings.TrimSpace(display) == "" {
		return true
	}
	lower := strings.ToLower(content)
	for _, kw := range []string{
		"propose", "proposal", "launchable", "design a", "design an",
		"suggest an experiment", "suggest a vqe", "create a circuit",
		"run a vqe", "run vqe", "launch a", "plan a vqe", "recommend a circuit",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// fallbackProposal synthesizes launchable scaffolding when the model emits
// no proposal: a Bell-ladder QASM for the detected molecule plus a live (or
// explicitly fallback-labeled) anchor string. Attribution is structural —
// designed_by:"server-fallback" — so no consumer can present it as the
// model's design. Returns nil when no molecule is detected: no scaffolding
// to offer, no proposal to fake.
func (s *Server) fallbackProposal(content, reply string) *json.RawMessage {
	upper := strings.ToUpper(content + " " + reply)
	mol := ""
	bondDist := 0.0
	qubits := 2
	if strings.Contains(upper, "LIH") || strings.Contains(upper, "LITHIUM") {
		mol = "LiH"
		bondDist = 1.5957
		qubits = 4
	} else if strings.Contains(upper, "BEH2") || strings.Contains(upper, "BERYLLIUM") {
		mol = "BeH2"
		bondDist = 1.3300
		qubits = 6
	} else if strings.Contains(upper, "H2") || strings.Contains(upper, "HYDROGEN") || strings.Contains(upper, "VQE") {
		mol = "H2"
		bondDist = 0.7414
		qubits = 2
	}
	if mol == "" {
		return nil
	}
	fciStr := "PySCF STO-3G FCI (unverified fallback)"
	if bridge := s.bridgeClient(); bridge != nil {
		anchorCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		anchorResp, err := bridge.ComputeClassicalAnchor(anchorCtx, &pb.ClassicalAnchorRequest{
			Molecule:     mol,
			BondDistance: bondDist,
		})
		cancel()
		if err == nil && anchorResp.Success {
			fciStr = fmt.Sprintf("PySCF STO-3G FCI (%.5f Ha)", anchorResp.FciExactEnergy)
		}
	}

	// Generate valid OpenQASM circuit
	var qasmBuilder strings.Builder
	qasmBuilder.WriteString("OPENQASM 2.0;\ninclude \"qelib1.inc\";\n")
	qasmBuilder.WriteString(fmt.Sprintf("qreg q[%d];\ncreg c[%d];\n", qubits, qubits))
	qasmBuilder.WriteString("h q[0];\n")
	for i := 0; i < qubits-1; i++ {
		qasmBuilder.WriteString(fmt.Sprintf("cx q[%d], q[%d];\n", i, i+1))
	}
	for i := 0; i < qubits; i++ {
		qasmBuilder.WriteString(fmt.Sprintf("measure q[%d] -> c[%d];\n", i, i))
	}

	// Attribution: this circuit is server-synthesized scaffolding
	// (Bell ladder for the detected molecule), NOT model-designed.
	// Consumers must surface designed_by; launch treats it like
	// any valid proposal, but nobody may present it as the
	// model's design.
	propMap := map[string]any{
		"target":           fmt.Sprintf("%s Ground State VQE (R=%.4f A)", mol, bondDist),
		"molecule":         mol,
		"spend_estimate":   "$0.00 (Local Simulator)",
		"recommended_tier": "Local Simulator (qiskit-aer-simulator)",
		"classical_anchor": fciStr,
		"qasm":             qasmBuilder.String(),
		"designed_by":      "server-fallback",
	}
	propBytes, _ := json.MarshalIndent(propMap, "", "  ")
	raw := json.RawMessage(propBytes)
	return &raw
}

// triggerLabel builds a bounded trigger string for campaign versions:
// triggerLabel builds a bounded trigger string for campaign versions:
// kind plus up to 120 runes of source text. Prompts can be long; the
// trigger names the cause, it never stores the whole prompt.
// chatRoleNotice is an operator-facing provider failure. It is stored so
// the console can show it, and omitted from model history.
const chatRoleNotice = "notice"

// streamFailureOutcome distinguishes an operator or deadline stop from a
// provider failure. Both keep any partial text; neither is a success.
func streamFailureOutcome(err error) string {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "stopped"
	}
	if err != nil && strings.Contains(err.Error(), "context canceled") {
		return "stopped"
	}
	return "failed"
}

// appendCurrentUserTurn adds the prompt for this call unless the stored
// transcript already ends with it. Chat persists the user row before
// history is built, so appending it again sent the turn twice (Anthropic
// then coalesces the pair into one message that contains the text twice).
// A transcript that failed to load does not end with the prompt, and the
// turn is still sent.
func appendCurrentUserTurn(history []llm.ChatMessage, content string) []llm.ChatMessage {
	if n := len(history); n > 0 && history[n-1].Role == "user" && history[n-1].Content == content {
		return history
	}
	return append(history, llm.ChatMessage{Role: "user", Content: content})
}

func triggerLabel(kind, text string) string {
	t := strings.TrimSpace(text)
	if len([]rune(t)) > 120 {
		t = string([]rune(t)[:120]) + "…"
	}
	if t == "" {
		return kind
	}
	return kind + ":" + t
}

// proposalDismissalContext is the feedback consumer for dismissed plans: the
// copilot sees the operator's reasons before proposing again, so the same
// rejected shape is less likely to repeat. It never asserts a ranking score.
func (s *Server) proposalDismissalContext(sessionID string) string {
	if s == nil || s.ledger == nil || sessionID == "" {
		return ""
	}
	rows, err := s.ledger.RecentProposalDismissals(sessionID, 5)
	if err != nil || len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nRecent proposal dismissals in this session (avoid repeating the same plan; honor the operator's reason):\n")
	for _, row := range rows {
		reason := strings.TrimSpace(row.Reason)
		if reason == "" {
			reason = "no reason recorded"
		}
		fmt.Fprintf(&b, "- proposal %s: %s\n", row.ProposalID, reason)
	}
	return b.String()
}

func (s *Server) generateCopilotResponse(ctx context.Context, sessionID, content string) (string, *json.RawMessage, []ToolObservation, error) {
	return s.generateCopilotResponseForAgent(ctx, sessionID, content, nil)
}

func (s *Server) generateCopilotResponseForAgent(ctx context.Context, sessionID, content string, agent *agents.CustomAgentManifest) (string, *json.RawMessage, []ToolObservation, error) { // 1. Fetch recent messages for session context
	recentMsgs, _ := s.sessionMgr.GetMessages(sessionID)
	var history []llm.ChatMessage

	sysPrompt := s.copilotSystemPrompt() + s.proposalDismissalContext(sessionID) + s.settledJobsContextSummary(sessionID)
	if agent != nil {
		sysPrompt = "You are acting as the custom agent " + agent.Name + " (role: " + agent.Role + ").\n" + agent.SystemPrompt + "\n\n" + sysPrompt
		ctx = withAgentTools(ctx, agent.MCPTools)
	}
	history = append(history, llm.ChatMessage{Role: "system", Content: sysPrompt})
	for _, m := range recentMsgs {
		if m.Role == "user" || m.Role == "assistant" {
			history = append(history, llm.ChatMessage{Role: m.Role, Content: m.Content})
		}
	}
	history = appendCurrentUserTurn(history, content)

	// Context budget: bounded transcript for every call (system survives,
	// newest turns win, cuts announced). Prevents unbounded spend/latency
	// growth as sessions lengthen.
	history = llm.BudgetHistory(history, 0, 0)
	history = withRecalledMemory(history, s.recallContextForTurn(sessionID, content))

	// 2. Plan→tool→observe: let the model inspect live session state	// (anchors, campaign, jobs) before answering. Degrades to the base
	// history on any failure — never blocks the answer path.
	history, observations := s.resolveWithTools(ctx, sessionID, history)

	// 3. Call live LLM (uncapped by default: MaxTokens 0 omits the field and
	// the model generates to EOS; the result contract below refuses to store
	// a severed paragraph as an answer). 600s budget: local generations run
	// ~6 tok/s, so real answers take minutes — the UI carries elapsed/overdue
	// states for exactly this.
	callCtx, cancel := context.WithTimeout(context.Background(), 600*time.Second)
	defer cancel()
	reply, chatResp, _, err := s.llmClient.Complete(callCtx, "copilot", history)
	if err != nil {
		prov, model, _ := s.llmSettings.GetModelForRole("copilot")
		return engineNotice(string(prov), model, err), nil, nil, err
	}
	if chatResp != nil {
		for _, choice := range chatResp.Choices {
			if choice.Finish == "length" {
				reply += copilotTruncationNotice
				break
			}
		}
	}

	// 3. Extract json_proposal if generated (runs on the RAW reply: the
	// display filter below excises the block from chat prose, but the
	// launchable payload must survive in proposal_json).
	display, proposalJSON, multiProposal := extractProposal(reply)
	if multiProposal {
		reply = sanitizeCopilotReply(display) + "\n\n⚠️ Multiple proposals generated — ambiguous intent, none kept. Resubmit one."
		return reply, nil, observations, nil
	}
	reply = sanitizeCopilotReply(display)

	// If the model did not close or generate the proposal block, dynamically synthesize
	// only for proposal-intent prompts or empty/tool-only turns.
	if proposalJSON == nil && shouldSynthesizeFallbackProposal(content, reply) {
		proposalJSON = s.fallbackProposal(content, reply)
	}
	reply = ensureAssistantText(reply, observations, proposalJSON != nil)

	return reply, proposalJSON, observations, nil
}

func (s *Server) handleChatLaunch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// S2: disk guard freezes new work before any parse/spend.
	if s.refuseIfDiskBlocked(w) {
		return
	}

	// B1: launch names a server-minted proposal. The circuit, backend, budget,
	// shots, and seed come from the stored proposal body — never from this
	// request, so a client cannot substitute a different program at launch.
	var req struct {
		SessionID  string `json:"session_id"`
		ProposalID string `json:"proposal_id"`
		Digest     string `json:"digest"`
		// G3: the mandate/grant binding still rides the launch request, but it
		// authorizes the server-owned body rather than client-supplied fields.
		MandateRef string `json:"mandate_ref"`
		// C11: launch under a signed run allowance instead of a per-job mandate.
		RunAllowanceID      string   `json:"run_allowance_id"`
		GrantChain          []string `json:"grant_chain"`
		InputLabels         []string `json:"input_labels"`
		CallerJurisdictions []string `json:"caller_jurisdictions"`
		CallerExportClass   string   `json:"caller_export_class"`
		ExportReviewed      bool     `json:"export_reviewed"`
		// S1: optional content-bound idempotency key (see handleJobs).
		RequestID string `json:"request_id"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid request body: %v", err), nil)
		return
	}

	// Launch mints jobs (spend): missing/unknown session ids 404 like
	// dispatch — unattributed spend is another lab's bill (G7).
	launchSid, launchErr := s.requireSession(req.SessionID)
	if launchErr != nil {
		http.Error(w, launchErr.Error(), http.StatusNotFound)
		return
	}
	req.SessionID = launchSid

	if err := s.requireDispatchAutonomy(req.SessionID); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	// T-09c: launch mints spend on the session's lab — bind the caller
	// (a valid mandate is a capability, not a lab identity).
	if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
		return
	}
	if strings.TrimSpace(req.ProposalID) == "" || strings.TrimSpace(req.Digest) == "" {
		WriteAPIError(w, "bad_request", "launch requires proposal_id and digest: mint a proposal from the current plan first", nil)
		return
	}
	proposal, body, ok := s.loadProposalForLaunch(w, req.SessionID, req.ProposalID, req.Digest)
	if !ok {
		return
	}

	jobParams := map[string]any{
		"qasm":                 body.QASM,
		"requested_backend":    body.Backend,
		"shots":                body.Shots,
		"seed":                 body.Seed,
		"max_cost_usd":         body.MaxCostUSD,
		"mandate_ref":          req.MandateRef,
		"grant_chain":          req.GrantChain,
		"input_labels":         req.InputLabels,
		"caller_jurisdictions": req.CallerJurisdictions,
		"caller_export_class":  req.CallerExportClass,
		"export_reviewed":      req.ExportReviewed,
		"proposal_id":          proposal.ID,
		"proposal_digest":      proposal.Digest,
		"basis_tainted":        proposal.BasisTainted,
	}
	if req.RunAllowanceID != "" {
		jobParams["run_allowance_id"] = req.RunAllowanceID
	}
	// R17: attribution persists on the job row and the job_queued event.
	// It comes from the minted body; unknown stays absent, never inferred.
	if body.DesignedBy != "" {
		jobParams["designed_by"] = body.DesignedBy
	}

	// S1: claim-or-replay after all validation (a fixable refusal must not
	// consume the key) and before SubmitJob (spend). The content hash is the
	// server-owned body, so two different proposals cannot collide.
	idem, iref := s.idemBegin(req.SessionID, req.RequestID, map[string]any{
		"session_id": req.SessionID, "proposal_id": proposal.ID, "proposal_digest": proposal.Digest,
		"run_allowance_id": req.RunAllowanceID,
		"qasm":             body.QASM, "backend": body.Backend,
		"shots": body.Shots, "seed": body.Seed,
		"budget_usd": body.MaxCostUSD, "mandate_ref": req.MandateRef,
		"grant_chain": req.GrantChain, "input_labels": req.InputLabels,
		"caller_jurisdictions": req.CallerJurisdictions,
		"caller_export_class":  req.CallerExportClass,
		"export_reviewed":      req.ExportReviewed,
		"designed_by":          body.DesignedBy,
	}, idemRailJob)
	if iref != nil {
		iref.write(w)
		return
	}
	if idem.replay {
		// A replay returns the admitted receipt even though the proposal is
		// now `launched`; recovery must never be blocked by the burn.
		s.idemReplay(w, idem)
		return
	}
	if !s.checkProposalLaunchable(w, proposal, body) {
		// Seal the receipt so a refusal is not retried blindly; the typed
		// body was already written by checkProposalLaunchable.
		if idem.active {
			_, _ = s.ledger.IdemComplete(req.SessionID, req.RequestID, http.StatusConflict, "text", "proposal refused")
		}
		return
	}

	// Single use: the proposal is burned before dispatch. A lost reply is
	// recovered by replaying the same request_id above; a second launch with a
	// new key refuses instead of double-spending.
	burned, err := s.ledger.CASProposalStatus(proposal.ID, ledger.ProposalOffered, ledger.ProposalLaunched, "")
	if err != nil {
		s.idemFinishError(w, idem, http.StatusInternalServerError, "proposal state write failed")
		return
	}
	if !burned {
		s.idemFinishError(w, idem, http.StatusConflict, "this proposal is no longer offered")
		return
	}
	job, err := s.jobRunner.SubmitJobWithRequest(req.SessionID, "circuit_run", jobParams, req.RequestID)
	if err != nil {
		// A definitive admission refusal (no job row) leaves the plan worth
		// retrying with the same proposal; anything that may have admitted
		// keeps the proposal spent so it cannot be launched twice.
		var existing string
		if qerr := s.ledger.DB().QueryRow(`SELECT id FROM jobs WHERE session_id = ? AND request_id = ? LIMIT 1`, req.SessionID, req.RequestID).Scan(&existing); errors.Is(qerr, sql.ErrNoRows) {
			_, _ = s.ledger.CASProposalStatus(proposal.ID, ledger.ProposalLaunched, ledger.ProposalOffered, "")
		}
		s.idemFinishError(w, idem, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.ledger.AttachProposalJob(proposal.ID, job.ID)
	_ = s.ledger.AppendEvent(req.SessionID, "proposal_launched", map[string]any{
		"proposal_id": proposal.ID, "job_id": job.ID, "backend": body.Backend, "actor": s.callerActor(r),
	})

	loop, _ := s.supervisor.RegisterLoop(req.SessionID, 50)
	if loop != nil {
		// C1: the dispatched job is a real run part, linked by id so the
		// projection can show its live state and typed need.
		_, _ = s.supervisor.RecordPart(req.SessionID, supervisor.LoopPart{
			LoopID: loop.ID, Helper: "quantum_job", Title: "Dispatched " + job.JobType,
			Goal: body.Target, State: "running", JobID: job.ID,
		})
	}

	s.sessionMgr.AddMessage(req.SessionID, "system", fmt.Sprintf("🚀 Dispatched Job %s to backend '%s' (proposal %s). Loop %s armed under Ring 0 watchdog.", job.ID, body.Backend, proposal.ID, loop.ID), nil)

	s.idemFinishJSON(w, idem, http.StatusCreated, map[string]any{
		"job":  s.submittedJobView(job),
		"loop": loop,
	})
}

func (s *Server) handleChatTribunal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.refuseAnonymousChat(w, r) {
		return
	}
	// S2: infrastructure before policy — a full disk can't reliably write
	// the tribunal's turns, so block before the budget check.
	if s.refuseIfDiskBlocked(w) {
		return
	}
	// K4: cloud LLM entries check the global dollar cap first (covers the
	// 4-turn run atomically at entry; mid-run breach stops the next entry).
	if err := s.checkLLMBudget(); err != nil {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}

	var req struct {
		SessionID string `json:"session_id"`
		Prompt    string `json:"prompt"`
		// S1: optional content-bound idempotency key (slow rail: the
		// 4-turn run executes once; retries replay the stored consensus).
		RequestID string `json:"request_id"`
		// G-06: optional SSE streaming of live per-role tribunal turns.
		Stream bool `json:"stream,omitempty"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid request body: %v", err), nil)
		return
	}

	if req.Prompt == "" {
		req.Prompt = "Investigate H2 molecular ground state energy at equilibrium bond distance 0.7414 A"
	}

	var err error
	// K4-follow-up (demonstrated live: a probe id attached 8 turns + claim
	// records to a stranger session): an explicit unknown session id
	// refuses instead of falling back to sessions[0]. G7 extends the rule
	// to the spend class: tribunal spends (multi-role calls), so a missing
	// id 404s too — a tribunal with no session has no tenant to bill.
	// Launch/jobs carry their own requireSession; chat keeps ensureSession.
	if req.SessionID != "" {
		if _, gerr := s.sessionMgr.GetSession(req.SessionID); gerr != nil {
			WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q: tribunal refuses to attach elsewhere", req.SessionID), nil)
			return
		}
	} else {
		http.Error(w, "missing session_id: tribunal calls must name an existing session", http.StatusNotFound)
		return
	}

	// W0.3: tribunal runs multi-role LLM calls on the lab's bill — L0 and
	// suspended labs refuse here, like launch/jobs. Autonomy after
	// attribution: the 404 above names the session, the 403 names the lab.
	if err := s.requireDispatchAutonomy(req.SessionID); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	// T-09c: tribunal spends on the session's lab — bind the caller.
	if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
		return
	}

	// S1: claim-or-replay on the slow rail (effective prompt post-default,
	// so a retried empty prompt matches). All side effects below
	// (messages, claim mint, campaign save, memory write-back) run only on
	// the proceed path; replays serve the stored consensus untouched.
	tribIdem, tribRef := s.idemBegin(req.SessionID, req.RequestID, map[string]any{
		"session_id": req.SessionID, "prompt": req.Prompt,
	}, idemRailSlow)
	if tribRef != nil {
		tribRef.write(w)
		return
	}
	if tribIdem.replay {
		s.idemReplay(w, tribIdem)
		return
	}

	baseOnTurn := s.tribunalTurnRecorder(req.SessionID)
	wantsStream := req.Stream || strings.Contains(r.Header.Get("Accept"), "text/event-stream")

	// Watermark first: observe-round dispatches land during the run, and
	// the write-back below attributes exactly this turn's tools.
	tribEventsBefore := s.latestEventID(req.SessionID)
	if !wantsStream {
		res, err := s.collective.ExecuteTribunalWithSession(r.Context(), s.llmClient, s.bridgeClient(), s.memoryStore, req.SessionID, req.Prompt, baseOnTurn)
		s.finishTribunalRun(w, r, tribIdem, req.SessionID, req.Prompt, tribEventsBefore, res, err)
		return
	}

	// G-06: SSE progress stream so each of the 4 specialist turns renders live
	// as it finishes instead of blocking silently for >65s.
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)
	var sseMu sync.Mutex
	emit := func(event string, data any) {
		raw, merr := json.Marshal(data)
		if merr != nil {
			return
		}
		sseMu.Lock()
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		if flusher != nil {
			flusher.Flush()
		}
		sseMu.Unlock()
	}
	emit("start", map[string]any{
		"session_id": req.SessionID,
		"roles":      []string{"ansatz-scout", "disconfirmation-officer", "device-auditor", "epistemic-scribe"},
	})
	keepaliveDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-keepaliveDone:
				return
			case <-r.Context().Done():
				return
			case <-ticker.C:
				sseMu.Lock()
				_, _ = fmt.Fprint(w, ": keepalive\n\n")
				if flusher != nil {
					flusher.Flush()
				}
				sseMu.Unlock()
			}
		}
	}()
	onTurn := func(turn agents.TribunalTurn) {
		baseOnTurn(turn)
		emit("turn", turn)
	}
	res, err := s.collective.ExecuteTribunalWithSession(r.Context(), s.llmClient, s.bridgeClient(), s.memoryStore, req.SessionID, req.Prompt, onTurn)
	close(keepaliveDone)
	if err != nil {
		if tribIdem != nil && tribIdem.active {
			_, _ = s.ledger.IdemComplete(tribIdem.sessionID, tribIdem.requestID, http.StatusInternalServerError, "text", err.Error())
		}
		emit("error", map[string]any{"error": err.Error()})
		return
	}
	requestID := ""
	if tribIdem != nil {
		requestID = tribIdem.requestID
	}
	payload, ferr := s.finalizeTribunalPayload(req.SessionID, req.Prompt, tribEventsBefore, res, requestID)
	if ferr != nil {
		if tribIdem != nil && tribIdem.active {
			_, _ = s.ledger.IdemComplete(tribIdem.sessionID, tribIdem.requestID, http.StatusInternalServerError, "text", ferr.Error())
		}
		emit("error", map[string]any{"error": ferr.Error()})
		return
	}
	if tribIdem != nil && tribIdem.active {
		if raw, merr := json.Marshal(payload); merr == nil {
			_, _ = s.ledger.IdemComplete(tribIdem.sessionID, tribIdem.requestID, http.StatusOK, "json", string(raw))
		}
	}
	emit("done", payload)
}

// scoreTribunalTranscript scores the recorded run (R6 pilot, best-effort).
// Returns JSON-friendly rows for the response; persistence failures are
// logged, never fatal. Authorship reads from the obligation cases
// (pass == authored) so the score measures recorded evidence, not the
// response struct's word.
func (s *Server) scoreTribunalTranscript(sessionID string, res *agents.TribunalResult) []map[string]any {
	passed := map[string]bool{}
	if res.ObligationID != "" {
		if cases, err := s.ledger.ListObligationCases(res.ObligationID); err == nil {
			for _, c := range cases {
				if c.Verdict == "pass" {
					passed[c.CaseKind] = true
				}
			}
		}
	}
	var turns []agents.ScoredTurn
	for _, t := range res.Turns {
		failedObs := false
		for _, o := range t.Observed {
			if !o.OK {
				failedObs = true
			}
		}
		coverage := map[string]agents.CoverageDecl{}
		for facet, decl := range t.Coverage {
			coverage[facet] = decl
		}
		turns = append(turns, agents.ScoredTurn{
			Role: t.Role, Content: t.Content, Verdict: t.Verdict,
			Authored: passed[fmt.Sprintf("turn-%d", t.TurnIndex)],
			Coverage: coverage, Observed: len(t.Observed), FailedObs: failedObs,
		})
	}
	scores := agents.ScoreTranscript(turns, res.ProposalJSON != nil)
	var stored []ledger.TranscriptScore
	rows := make([]map[string]any, 0, len(scores))
	for _, sc := range scores {
		signals := map[string]bool{}
		for k, v := range sc.Signals {
			signals[k] = v
		}
		stored = append(stored, ledger.TranscriptScore{
			SessionID: sessionID, ObligationID: res.ObligationID,
			Role: string(sc.Role), Score: sc.Score, Signals: signals,
		})
		rows = append(rows, map[string]any{
			"role": string(sc.Role), "score": sc.Score, "signals": signals,
		})
	}
	if res.ObligationID != "" {
		if err := s.ledger.RecordTranscriptScores(stored); err != nil {
			slog.Error("tribunal record transcript scores failed; run stands", "error", err)
		}
	}
	return rows
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		// W2.2: tenant-scoped reads — an unscoped list (empty session)
		// would enumerate every tenant's jobs. Refuse instead of listing
		// all tenants; ghosts 404.
		sessionID := r.URL.Query().Get("session_id")
		if sessionID == "" {
			http.Error(w, "session_id is required: refusing unscoped job list (would cross tenants)", http.StatusBadRequest)
			return
		}
		sess, gerr := s.sessionMgr.GetSession(sessionID)
		if gerr != nil {
			WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q: refusing to read another session", sessionID), nil)
			return
		}
		if !s.authorizeSessionRead(w, r, sess) {
			return
		}
		jobLimit := 200
		if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
			if n, perr := strconv.Atoi(rawLim); perr == nil && n > 0 {
				if n > 500 {
					n = 500
				}
				jobLimit = n
			}
		}
		jobsList, err := s.jobRunner.ListJobs(sessionID, jobLimit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// Audit 2026-10-21: a nil slice serializes as "jobs":null, forcing
		// every consumer to null-guard. Empty lists read as [].
		if jobsList == nil {
			jobsList = []*jobs.Job{}
		}
		out := map[string]any{"jobs": jobViews(jobsList)}
		if total, cerr := s.jobRunner.CountJobs(sessionID); cerr == nil {
			out["total"] = total
		}
		writeJSON(w, http.StatusOK, out)
	case http.MethodPost:
		// S2: disk guard freezes admission before any parse/spend.
		if s.refuseIfDiskBlocked(w) {
			return
		}
		var req struct {
			SessionID   string   `json:"session_id"`
			QASM        string   `json:"qasm"`
			Backend     string   `json:"backend"`
			Shots       int      `json:"shots"`
			BudgetUSD   float64  `json:"budget_usd"`
			MandateRef  string   `json:"mandate_ref"`
			GrantChain  []string `json:"grant_chain"`
			InputLabels []string `json:"input_labels"`
			// P5 §2.9 routing: QPU-destined jobs must declare these;
			// admission refuses hardware without them.
			CallerJurisdictions []string `json:"caller_jurisdictions"`
			CallerExportClass   string   `json:"caller_export_class"`
			ExportReviewed      bool     `json:"export_reviewed"`
			// S1: optional content-bound idempotency key. Same
			// (session, request_id, content) replays the stored receipt;
			// same ID with different content 409s. Empty = current
			// behavior (console back-compat).
			RequestID string `json:"request_id"`
		}
		if err := decodeStrict(r, &req); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid request body: %v", err), nil)
			return
		}
		// Dispatch is always attributed to a real session (tenant
		// attribution for autonomy checks); missing/unknown ids 404 —
		// unattributed spend is another lab's bill (G7). The 404 runs
		// before any idempotency key is touched (S1): ghosts never store.
		sid, serr := s.requireSession(req.SessionID)
		if serr != nil {
			http.Error(w, serr.Error(), http.StatusNotFound)
			return
		}
		req.SessionID = sid
		if err := s.requireDispatchAutonomy(req.SessionID); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		// T-09c: spend attribution without authorization is another
		// lab's bill — bind caller to session tenant (ghost/autonomy
		// already refused above; this is the caller check).
		if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
			return
		}
		if req.Shots <= 0 {
			req.Shots = 1024
		}
		jobParams := map[string]any{
			"qasm":                 req.QASM,
			"requested_backend":    req.Backend,
			"shots":                req.Shots,
			"max_cost_usd":         req.BudgetUSD,
			"mandate_ref":          req.MandateRef,
			"grant_chain":          req.GrantChain,
			"input_labels":         req.InputLabels,
			"caller_jurisdictions": req.CallerJurisdictions,
			"caller_export_class":  req.CallerExportClass,
			"export_reviewed":      req.ExportReviewed,
		}
		// S1: claim-or-replay before SubmitJob (spend happens inside).
		idem, iref := s.idemBegin(req.SessionID, req.RequestID, map[string]any{
			"session_id": req.SessionID, "qasm": req.QASM, "backend": req.Backend,
			"shots": req.Shots, "budget_usd": req.BudgetUSD, "mandate_ref": req.MandateRef,
			"grant_chain": req.GrantChain, "input_labels": req.InputLabels,
			"caller_jurisdictions": req.CallerJurisdictions,
			"caller_export_class":  req.CallerExportClass,
			"export_reviewed":      req.ExportReviewed,
		}, idemRailJob)
		if iref != nil {
			iref.write(w)
			return
		}
		if idem.replay {
			s.idemReplay(w, idem)
			return
		}
		job, err := s.jobRunner.SubmitJobWithRequest(req.SessionID, "circuit_run", jobParams, req.RequestID)
		if err != nil {
			s.idemFinishError(w, idem, http.StatusInternalServerError, err.Error())
			return
		}
		s.idemFinishJSON(w, idem, http.StatusCreated, job)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleJobByID serves one job with full params + result payloads — the
// click-through target for job-detail views. Unknown ids 404 (never empty).
// POST {id}/cancel cancels an unsettled job (S7): QUEUED never executes,
// RUNNING is fenced; terminal replays success; unknown 404s. Cancel frees
// (never spends), so it is deliberately ungated by the disk guard —
// blocking cancel during an outage would trap spend behind the outage.
func (s *Server) handleJobByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/jobs/")
	if id == "" {
		WriteAPIError(w, "bad_request", "missing job id", nil)
		return
	}
	if r.Method == http.MethodPost && strings.HasSuffix(id, "/resolve") {
		jobID := strings.TrimSuffix(id, "/resolve")
		if jobID == "" {
			http.Error(w, "missing job id", http.StatusBadRequest)
			return
		}
		s.handleResolveOutcome(w, r, jobID)
		return
	}
	if r.Method == http.MethodPost && strings.HasSuffix(id, "/cancel") {
		jobID := strings.TrimSuffix(id, "/cancel")
		if jobID == "" {
			http.Error(w, "missing job id", http.StatusBadRequest)
			return
		}
		var req struct {
			Reason string `json:"reason"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if existingJob, gerr := s.jobRunner.GetJob(jobID); gerr == nil && existingJob != nil && existingJob.SessionID != "" {
			if _, ok := s.authorizeKnownSession(w, r, existingJob.SessionID); !ok {
				return
			}
		}
		transitioned, err := s.jobRunner.CancelJob(jobID, req.Reason)
		if err != nil {
			// Unknown ids 404; receipt failures 500 (the cancellation
			// itself happened — retry lands on already-terminal replay).
			if strings.Contains(err.Error(), "job not found") {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		job, _ := s.jobRunner.GetJob(jobID)
		writeJSON(w, http.StatusOK, map[string]any{
			"job_id": jobID, "cancelled": transitioned,
			"already_terminal": !transitioned, "job": jobViewFrom(job),
		})
		return
	}
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "method not allowed for /api/jobs/{id}", nil)
		return
	}
	// W2.2: tenant-scoped job reads — the caller names the session they
	// read from, and the job must belong to a session of the same tenant.
	// A job id alone is a cross-tenant read primitive (guessable UUIDs
	// across labs). Missing scope 400s, ghosts 404, tenant mismatch 403.
	scopeSession := r.URL.Query().Get("session_id")
	if scopeSession == "" {
		WriteAPIError(w, "bad_request", "session_id is required: job reads are tenant-scoped", nil)
		return
	}
	scopeSess, gerr := s.sessionMgr.GetSession(scopeSession)
	if gerr != nil {
		WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q: refusing to read another session", scopeSession), nil)
		return
	}
	job, err := s.jobRunner.GetJob(id)
	if err != nil {
		WriteAPIError(w, "not_found", "job not found", nil)
		return
	}
	jobSess, jerr := s.sessionMgr.GetSession(job.SessionID)
	if jerr != nil {
		WriteAPIError(w, "forbidden", "job session unknown: refusing cross-tenant read", nil)
		return
	}
	if jobSess.TenantID != scopeSess.TenantID {
		WriteAPIError(w, "forbidden", "job belongs to another tenant: refused", nil)
		return
	}
	if !s.authorizeSessionRead(w, r, scopeSess) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": jobViewFrom(job)})
}

// reconcileTrackedLoops settles job-tracking loops whose job finished while
// the daemon was down or before the settle hook was installed. Without this,
// a restart leaves a completed job's run card "running" forever.
func (s *Server) reconcileTrackedLoops(loops []*supervisor.ManagedLoop) {
	for _, loop := range loops {
		if loop == nil || s.jobRunner == nil {
			continue
		}
		switch loop.Status {
		case supervisor.LoopRunning, supervisor.LoopPaused, supervisor.LoopRescoped, supervisor.LoopSleeping:
		default:
			continue
		}
		parts, err := s.supervisor.LoopParts(loop.ID)
		if err != nil {
			continue
		}
		jobIDs := map[string]bool{}
		for _, part := range parts {
			if part.JobID != "" {
				jobIDs[part.JobID] = true
			}
		}
		if len(jobIDs) != 1 {
			continue
		}
		var jobID string
		for id := range jobIDs {
			jobID = id
		}
		job, err := s.jobRunner.GetJob(jobID)
		if err != nil || job == nil {
			continue
		}
		switch job.Status {
		case pb.JobStatus_JOB_STATUS_COMPLETED:
			s.supervisor.CompleteTrackedJob(loop.SessionID, jobID, "completed")
		case pb.JobStatus_JOB_STATUS_FAILED, pb.JobStatus_JOB_STATUS_CANCELLED:
			s.supervisor.CompleteTrackedJob(loop.SessionID, jobID, "failed")
		}
	}
}

func (s *Server) handleLoops(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		loops := s.supervisor.ListLoops()
		s.reconcileTrackedLoops(loops)
		// ListLoops returns copies; re-read after reconciliation so the same
		// response already carries the settled state (no one-poll lag).
		loops = s.supervisor.ListLoops()
		// K2: optional session scope. Unfiltered (all loops) stays for
		// operators; a lab cookie only sees loops whose session belongs
		// to that lab (2026-10-26 audit AUD-A1).
		if sid := r.URL.Query().Get("session_id"); sid != "" {
			if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
				return
			}
			scoped := loops[:0:0]
			for _, l := range loops {
				if l.SessionID == sid {
					scoped = append(scoped, l)
				}
			}
			loops = scoped
		} else if tenant, _, code := s.checkAuth(r); code == http.StatusOK && tenant != "" {
			scoped := loops[:0:0]
			for _, l := range loops {
				sess, err := s.sessionMgr.GetSession(l.SessionID)
				if err == nil && sess != nil && sess.TenantID == tenant {
					scoped = append(scoped, l)
				}
			}
			loops = scoped
		}
		writeJSON(w, http.StatusOK, map[string]any{"loops": loops})
	case http.MethodPost:
		var req struct {
			SessionID string `json:"session_id"`
			MaxSteps  int    `json:"max_steps"`
		}
		if err := decodeStrict(r, &req); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid request body: %v", err), nil)
			return
		}
		if req.MaxSteps <= 0 {
			WriteAPIError(w, "bad_request", "maxSteps must be greater than 0", nil)
			return
		}
		if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
			return
		}
		loop, err := s.supervisor.RegisterLoop(req.SessionID, req.MaxSteps)
		if err != nil {
			// RegisterLoop only fails on input validation (maxSteps bound,
			// session attribution) — a 400, never a 500. Store writes happen
			// after validation inside the supervisor lock.
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		_, _ = s.supervisor.RecordPart(req.SessionID, supervisor.LoopPart{
			LoopID: loop.ID, Helper: "lead", Title: "Run registered", State: "planned",
		})
		writeJSON(w, http.StatusCreated, loop)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleLoopActions(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/loops/")
	parts := strings.Split(path, "/")
	loopID := parts[0]
	if len(parts) < 2 {
		http.Error(w, "missing loop action", http.StatusBadRequest)
		return
	}
	action := parts[1]

	// Bind the loop's session to the caller before any mutation. Unknown
	// ids stay 404; a lab cookie cannot pause/kill another lab's loop.
	loop, ok := s.supervisor.GetLoop(loopID)
	if !ok {
		http.Error(w, "loop not found", http.StatusNotFound)
		return
	}
	if sess, serr := s.sessionMgr.GetSession(loop.SessionID); serr == nil && sess != nil {
		if !s.authorizeSessionRead(w, r, sess) {
			return
		}
	}

	// C1: recorded run parts (read-only), bound to the loop's session above.
	if action == "parts" {
		s.writeLoopParts(w, r, loop)
		return
	}

	var err error
	switch action {
	case "pause":
		err = s.supervisor.Pause(loopID)
	case "resume":
		err = s.supervisor.Resume(loopID)
	case "kill":
		err = s.supervisor.Kill(loopID)
	case "downgrade":
		s.ledger.AppendEvent(loopID, "action_gate_downgrade_sim", map[string]any{
			"loop_id":   loopID,
			"target":    "aer_simulator",
			"cost_usd":  0.0,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		})
	case "steers":
		if len(parts) == 2 {
			if r.Method != http.MethodGet {
				WriteAPIError(w, "method_not_allowed", "queued steers are GET-only", nil)
				return
			}
			items, lerr := s.supervisor.PendingSteers(loopID)
			if lerr != nil {
				WriteAPIError(w, "internal", "steer list failed", nil)
				return
			}
			if items == nil {
				items = []supervisor.LoopSteer{}
			}
			writeJSON(w, http.StatusOK, map[string]any{"steers": items})
			return
		}
		if len(parts) != 3 || parts[2] == "" {
			WriteAPIError(w, "bad_request", "steer path is /api/loops/{id}/steers[/{steer_id}]", nil)
			return
		}
		steerID := parts[2]
		switch r.Method {
		case http.MethodPatch:
			var req struct {
				Text string `json:"text"`
			}
			if derr := decodeStrict(r, &req); derr != nil {
				WriteAPIError(w, "bad_request", fmt.Sprintf("invalid steer edit: %v", derr), nil)
				return
			}
			item, uerr := s.supervisor.UpdateSteer(loopID, steerID, req.Text)
			if uerr != nil {
				WriteAPIError(w, "bad_request", uerr.Error(), nil)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "steer": item})
			return
		case http.MethodDelete:
			if cerr := s.supervisor.CancelSteer(loopID, steerID); cerr != nil {
				WriteAPIError(w, "bad_request", cerr.Error(), nil)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "steer_id": steerID, "status": "cancelled"})
			return
		default:
			WriteAPIError(w, "method_not_allowed", "queued steer supports PATCH or DELETE", nil)
			return
		}
	case "steer":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "steering is POST-only", nil)
			return
		}
		var req struct {
			Text string `json:"text"`
		}
		if derr := decodeStrict(r, &req); derr != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid steer request: %v", derr), nil)
			return
		}
		steer, serr := s.supervisor.Steer(loopID, req.Text)
		if serr != nil {
			switch {
			case strings.Contains(serr.Error(), "loop not found"):
				WriteAPIError(w, "not_found", serr.Error(), nil)
			case strings.Contains(serr.Error(), "steering applies only"):
				WriteAPIError(w, "loop_not_running", serr.Error(), nil)
			default:
				WriteAPIError(w, "bad_request", serr.Error(), nil)
			}
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "steer": steer})
		return
	case "rescope":
		err = s.supervisor.RescopeLoop(loopID, 50)
	case "rollback":
		_, err = s.supervisor.RollbackToSnapshot(loopID)
	case "step":
		gradStr := r.URL.Query().Get("grad")
		grad, _ := strconv.ParseFloat(gradStr, 64)
		if grad == 0 {
			grad = 0.05
		}
		status, stepErr := s.supervisor.Step(loopID, grad)
		if stepErr != nil {
			// Audit 2026-10-21: unknown loop ids refused with 500.
			// A missing loop is a 404 (same class as the loops/hf-download
			// validation 500s); only genuine execution failures stay 500.
			if strings.Contains(stepErr.Error(), "loop not found") {
				http.Error(w, stepErr.Error(), http.StatusNotFound)
			} else {
				http.Error(w, stepErr.Error(), http.StatusInternalServerError)
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"loop_id": loopID, "status": status})
		return
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}

	if err != nil {
		// Audit 2026-10-21: unknown supervisor loop ids refused with 500.
		// A missing loop is a 404 (same class as the loops/hf-download
		// validation 500s); only genuine execution failures stay 500.
		if strings.Contains(err.Error(), "loop not found") {
			http.Error(w, err.Error(), http.StatusNotFound)
		} else {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"loop_id": loopID, "action": action, "status": "ok"})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	// W2.1 threat model: event tail is a read — stays public behind the
	// edge (no bearer), but bounded (max 200) and session-scoped. An
	// unscoped or ghost read refuses instead of leaking another tenant's
	// tail or scanning unbounded rows.
	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		http.Error(w, "session_id is required: refusing unscoped event list", http.StatusBadRequest)
		return
	}
	if _, gerr := s.sessionMgr.GetSession(sessionID); gerr != nil {
		WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q: refusing to read another session", sessionID), nil)
		return
	}
	// T-09b: known session — bind caller to session tenant.
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	limitStr := r.URL.Query().Get("limit")
	limit := 50
	if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
		limit = l
	}
	if limit > 200 {
		limit = 200
	}

	beforeID := int64(0)
	if raw := r.URL.Query().Get("before_id"); raw != "" {
		if n, perr := strconv.ParseInt(raw, 10, 64); perr == nil && n > 0 {
			beforeID = n
		}
	}
	var events []ledger.EventRecord
	var err error
	if beforeID > 0 {
		events, err = s.ledger.GetEventsBefore(sessionID, beforeID, limit)
	} else {
		events, err = s.ledger.GetRecentEvents(sessionID, limit)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if events == nil {
		events = []ledger.EventRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) handleEventsStream(w http.ResponseWriter, r *http.Request) {
	// W2.1 threat model: when KUBONA_API_TOKEN is configured or in multi-lab
	// mode, require operator bearer / session auth before the first byte
	// streams. In zero-login single-lab local mode (KUBONA_API_TOKEN unset),
	// authorizeSessionRead permits same-lab reads without login.
	if !s.singleTenantStore() || os.Getenv("KUBONA_API_TOKEN") != "" {
		switch _, _, code := s.checkAuth(r); code {
		case http.StatusOK:
		case http.StatusServiceUnavailable:
			http.Error(w, "API token not configured: set KUBONA_API_TOKEN", http.StatusServiceUnavailable)
			return
		case http.StatusForbidden:
			WriteAPIError(w, "forbidden", "cross-site session use refused: retry same-origin", nil)
			return
		default:
			http.Error(w, "missing or invalid bearer token", http.StatusUnauthorized)
			return
		}
	}
	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		http.Error(w, "session_id is required: streams must name an existing session", http.StatusNotFound)
		return
	}
	streamSess, gerr := s.sessionMgr.GetSession(sessionID)
	if gerr != nil {
		http.Error(w, fmt.Sprintf("unknown session %q: refusing to stream another session", sessionID), http.StatusNotFound)
		return
	}
	if !s.authorizeSessionRead(w, r, streamSess) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	if origin := corsAllowOrigin(r); origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
	}

	// Cursor replay: Last-Event-ID is the browser's native reconnect cursor;
	// last_event_id is the explicit query form for non-EventSource clients.
	// No cursor starts at the current tip (the console already fetched its
	// snapshot). A cursor ahead of this ledger resets to the tip rather than
	// suppressing every future event.
	cursor := int64(0)
	cursorSet := false
	if raw := r.Header.Get("Last-Event-ID"); raw != "" {
		if n, perr := strconv.ParseInt(raw, 10, 64); perr == nil && n >= 0 {
			cursor, cursorSet = n, true
		}
	}
	if !cursorSet {
		if raw := r.URL.Query().Get("last_event_id"); raw != "" {
			if n, perr := strconv.ParseInt(raw, 10, 64); perr == nil && n >= 0 {
				cursor, cursorSet = n, true
			}
		}
	}
	llmStreamGlobalEvents := []string{"llm_settings_updated", "llm_provider_verified"}

	hub := s.getStreamHub()
	if hub == nil {
		WriteAPIError(w, "service_unavailable", "event stream unavailable: ledger is not open", nil)
		return
	}

	// Clear the HTTP server WriteTimeout for long-lived SSE connections.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})

	latestID := int64(0)
	if events, lerr := s.ledger.GetRecentEvents(sessionID, 1); lerr == nil && len(events) > 0 {
		latestID = events[0].ID
	}
	if globalEvents, gerr := s.ledger.GetEventsSinceWithGlobalTypes(sessionID, llmStreamGlobalEvents, latestID, 200); gerr == nil && len(globalEvents) > 0 {
		if last := globalEvents[len(globalEvents)-1].ID; last > latestID {
			latestID = last
		}
	}
	if !cursorSet || cursor > latestID {
		cursor = latestID
	}

	writeFrames := func(events []ledger.EventRecord) {
		for _, ev := range events {
			payload, _ := json.Marshal(map[string]any{
				"type":       "telemetry_tick",
				"domain":     "ledger",
				"kind":       ev.EventType,
				"revision":   ev.ID,
				"session_id": sessionID,
				"timestamp":  time.Now().UTC().Format(time.RFC3339),
				"events":     []ledger.EventRecord{ev},
			})
			fmt.Fprintf(w, "id: %d\nevent: telemetry\ndata: %s\n\n", ev.ID, payload)
		}
		if len(events) > 0 {
			flusher.Flush()
		}
	}

	// Emit initial connection ACK frame with the effective cursor.
	initData, _ := json.Marshal(map[string]any{
		"type":       "connection_ack",
		"session_id": sessionID,
		"cursor":     cursor,
		"timestamp":  time.Now().UTC().Format(time.RFC3339),
	})
	fmt.Fprintf(w, "event: connected\ndata: %s\nretry: 3000\n\n", initData)
	flusher.Flush()

	// Replay any gap before entering the live loop.
	if cursorSet {
		if events, err := s.ledger.GetEventsSinceWithGlobalTypes(sessionID, llmStreamGlobalEvents, cursor, 200); err == nil && len(events) > 0 {
			writeFrames(events)
			cursor = events[len(events)-1].ID
		}
	}

	sub, unsubscribe := hub.subscribe(sessionID, cursor)
	defer unsubscribe()
	heartbeat := time.NewTicker(2 * time.Second)
	defer heartbeat.Stop()
	lastWrite := time.Now()
	notify := r.Context().Done()
	for {
		select {
		case <-notify:
			return
		case f, ok := <-sub.ch:
			if !ok {
				return
			}
			fmt.Fprintf(w, "id: %d\nevent: telemetry\ndata: %s\n\n", f.ID, f.Data)
			flusher.Flush()
			lastWrite = time.Now()
		case <-heartbeat.C:
			if time.Since(lastWrite) >= 2*time.Second {
				fmt.Fprintf(w, ": heartbeat %s\n\n", time.Now().UTC().Format(time.RFC3339))
				flusher.Flush()
				lastWrite = time.Now()
			}
		}
	}
}

func (s *Server) handleA2AChallenge(w http.ResponseWriter, r *http.Request) {
	if !a2aEnabled() {
		WriteAPIError(w, "feature_disabled", "A2A/x402 is disabled: set KUBONA_A2A_ENABLED=1 after a real settlement rail exists", nil)
		return
	}
	token := r.URL.Query().Get("token")
	if token == "" {
		token = "USDC"
	}
	amount := r.URL.Query().Get("amount")
	if amount == "" {
		amount = "0.05"
	}
	challenge, err := s.a2aServer.PaymentManager().GenerateChallenge(token, amount)
	if err != nil {
		http.Error(w, fmt.Sprintf("invalid payment challenge: %v", err), http.StatusBadRequest)
		return
	}
	w.Header().Set("WWW-Authenticate", s.a2aServer.PaymentManager().FormatWWWAuthenticate(challenge))
	writeJSON(w, http.StatusPaymentRequired, challenge)
}

func (s *Server) handleA2A(w http.ResponseWriter, r *http.Request) {
	if !a2aEnabled() {
		WriteAPIError(w, "feature_disabled", "A2A/x402 is disabled: set KUBONA_A2A_ENABLED=1 after a real settlement rail exists", nil)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var rpcReq agents.JSONRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&rpcReq); err != nil {
		writeJSON(w, http.StatusBadRequest, agents.JSONRPCResponse{
			JSONRPC: "2.0",
			Error: &agents.JSONRPCError{
				Code:    -32700,
				Message: "Parse error: invalid JSON",
			},
		})
		return
	}

	// For paid operations (a2a.SubmitTask), require x402 payment
	if rpcReq.Method == "a2a.SubmitTask" {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			challenge, err := s.a2aServer.PaymentManager().GenerateChallenge("USDC", "0.05")
			if err != nil {
				http.Error(w, fmt.Sprintf("payment challenge failed: %v", err), http.StatusInternalServerError)
				return
			}
			w.Header().Set("WWW-Authenticate", s.a2aServer.PaymentManager().FormatWWWAuthenticate(challenge))
			writeJSON(w, http.StatusPaymentRequired, map[string]any{
				"error":     "Payment Required",
				"challenge": challenge,
			})
			return
		}

		receipt, err := cost.ParseAuthorizationHeader(authHeader)
		if err != nil {
			http.Error(w, fmt.Sprintf("invalid x402 header: %v", err), http.StatusBadRequest)
			return
		}

		valid, verifyErr := s.a2aServer.PaymentManager().VerifyPayment(receipt)
		if verifyErr != nil || !valid {
			http.Error(w, fmt.Sprintf("payment verification failed: %v", verifyErr), http.StatusPaymentRequired)
			return
		}
	}

	resp := s.a2aServer.HandleRequest(&rpcReq)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCanvasLayout(w http.ResponseWriter, r *http.Request) {
	// W2.1: no shared "default" session — a missing session_id 404s and
	// ghost sessions 404 instead of reading/writing one shared layout row
	// (that row mixed every tenant's canvas). Reads stay public behind
	// limiters; the session gate is attribution, not auth.
	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		http.Error(w, "session_id is required: canvas layouts are session-scoped, no shared default", http.StatusNotFound)
		return
	}
	if _, gerr := s.sessionMgr.GetSession(sessionID); gerr != nil {
		WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q: refusing to show another session", sessionID), nil)
		return
	}
	// T-09b: known session — bind caller to session tenant (reads and
	// layout writes alike: a layout row is pure session state).
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}

	// K2: layouts persist in SQLite (survive restarts), not in a Go map.
	// The old in-memory map lost every layout on reboot while the log
	// claimed a table — that claim is now true.
	switch r.Method {
	case http.MethodGet:
		var layout string
		err := s.ledger.DB().QueryRow(
			`SELECT layout_json FROM canvas_layouts WHERE session_id = ?`, sessionID).Scan(&layout)
		if err != nil {
			layout = "{}"
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(layout))

	case http.MethodPost, http.MethodPut:
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			http.Error(w, "invalid JSON layout", http.StatusBadRequest)
			return
		}
		// Bound the blob: one client must not stuff megabytes into a
		// layout row (or the old map). 256KB fits any real canvas.
		const maxLayoutBytes = 256 * 1024
		if len(raw) > maxLayoutBytes {
			http.Error(w, "layout too large: max 256KB", http.StatusBadRequest)
			return
		}
		if err := validateWorkbenchLayout(raw); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if _, err := s.ledger.DB().Exec(
			`INSERT INTO canvas_layouts (session_id, layout_json, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
			 ON CONFLICT(session_id) DO UPDATE SET layout_json = excluded.layout_json, updated_at = CURRENT_TIMESTAMP`,
			sessionID, string(raw)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{"status": "saved", "session_id": sessionID})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) requireWorkbenchSession(w http.ResponseWriter, r *http.Request) (string, bool) {
	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		http.Error(w, "session_id is required: workbench layouts are session-scoped", http.StatusNotFound)
		return "", false
	}
	if _, gerr := s.sessionMgr.GetSession(sessionID); gerr != nil {
		WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q: refusing to show another session", sessionID), nil)
		return "", false
	}
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return "", false
	}
	return sessionID, true
}

const defaultWorkbenchViewJSON = `{"camera":{"x":36,"y":36,"zoom":0.82},"selected":[]}`

func extractLegacyWorkbenchView(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return "", false
	}
	var legacy struct {
		Camera   *json.RawMessage `json:"camera"`
		Selected []string         `json:"selected"`
	}
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil {
		return "", false
	}
	if legacy.Camera == nil && len(legacy.Selected) == 0 {
		return "", false
	}
	out := map[string]any{
		"camera":   map[string]any{"x": 36, "y": 36, "zoom": 0.82},
		"selected": []string{},
	}
	if legacy.Camera != nil {
		out["camera"] = *legacy.Camera
	}
	if legacy.Selected != nil {
		out["selected"] = legacy.Selected
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", false
	}
	if err := validateWorkbenchView(b); err != nil {
		return "", false
	}
	return string(b), true
}

func validateWorkbenchView(raw json.RawMessage) error {
	var view struct {
		Camera *struct {
			X    float64 `json:"x"`
			Y    float64 `json:"y"`
			Zoom float64 `json:"zoom"`
		} `json:"camera"`
		Selected []string                   `json:"selected"`
		Filters  map[string]json.RawMessage `json:"filters"`
		Panel    string                     `json:"panel"`
		ViewMode string                     `json:"view_mode"`
		LOD      string                     `json:"lod"`
		Content  json.RawMessage            `json:"content"`
		Body     json.RawMessage            `json:"body"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return fmt.Errorf("invalid workbench view: %v", err)
	}
	if len(view.Content) > 0 || len(view.Body) > 0 {
		return fmt.Errorf("workbench view must not carry content bodies")
	}
	if view.Camera != nil {
		c := view.Camera
		if !finiteCanvasNumber(c.X) || !finiteCanvasNumber(c.Y) || !finiteCanvasNumber(c.Zoom) ||
			math.Abs(c.X) > 1e7 || math.Abs(c.Y) > 1e7 {
			return fmt.Errorf("invalid workbench view camera")
		}
		if c.Zoom < 0.25 || c.Zoom > 2.5 {
			return fmt.Errorf("invalid workbench view zoom %.3f: expected 0.25..2.5", c.Zoom)
		}
	}
	if len(view.Selected) > 512 {
		return fmt.Errorf("workbench view selected count %d exceeds 512", len(view.Selected))
	}
	for _, id := range view.Selected {
		if id == "" || len(id) > 128 {
			return fmt.Errorf("invalid workbench view selected id %q", id)
		}
	}
	if len(view.Filters) > 32 {
		return fmt.Errorf("workbench view filter count %d exceeds 32", len(view.Filters))
	}
	for k, v := range view.Filters {
		if k == "" || len(k) > 64 || len(v) > 4096 {
			return fmt.Errorf("invalid workbench view filter %q", k)
		}
	}
	if len(view.Panel) > 64 {
		return fmt.Errorf("invalid workbench view panel %q", view.Panel)
	}
	if view.ViewMode != "" && view.ViewMode != "canvas" && view.ViewMode != "list" {
		return fmt.Errorf("invalid workbench view_mode %q", view.ViewMode)
	}
	if view.LOD != "" && view.LOD != "summary" && view.LOD != "compact" && view.LOD != "detail" {
		return fmt.Errorf("invalid workbench lod %q", view.LOD)
	}
	return nil
}

// handleWorkbenchView serves the revisioned ephemeral viewport state (camera,
// selection, filters, panel focus) separately from semantic workbench_layouts
// so panning, zooming, and card selection never churn semantic layout revision.
func (s *Server) handleWorkbenchView(w http.ResponseWriter, r *http.Request) {
	sessionID, ok := s.requireWorkbenchSession(w, r)
	if !ok {
		return
	}

	switch r.Method {
	case http.MethodGet:
		var viewRevision int64
		var viewJSON string
		err := s.ledger.DB().QueryRow(
			`SELECT view_revision, view_json FROM workbench_views WHERE session_id = ?`, sessionID,
		).Scan(&viewRevision, &viewJSON)
		if err != nil {
			viewRevision = 0
			viewJSON = defaultWorkbenchViewJSON
			var legacyDoc string
			if lerr := s.ledger.DB().QueryRow(
				`SELECT document FROM workbench_layouts WHERE session_id = ?`, sessionID,
			).Scan(&legacyDoc); lerr == nil {
				if extracted, ok := extractLegacyWorkbenchView(legacyDoc); ok {
					viewJSON = extracted
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", fmt.Sprintf(`"workbench-view-%d"`, viewRevision))
		fmt.Fprintf(w, `{"session_id":%q,"view_revision":%d,"view":%s}`, sessionID, viewRevision, viewJSON)

	case http.MethodPost, http.MethodPut:
		var body struct {
			ViewRevision int64           `json:"view_revision"`
			View         json.RawMessage `json:"view"`
			RequestID    string          `json:"request_id"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
		if err := dec.Decode(&body); err != nil {
			http.Error(w, "invalid workbench view envelope", http.StatusBadRequest)
			return
		}
		if len(body.View) == 0 {
			http.Error(w, "view is required", http.StatusBadRequest)
			return
		}
		if err := validateWorkbenchView(body.View); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var canonicalAny any
		if err := json.Unmarshal(body.View, &canonicalAny); err != nil {
			http.Error(w, "invalid workbench view JSON", http.StatusBadRequest)
			return
		}
		viewDigest, err := CanonicalContentHash(canonicalAny)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ticket, refusal := s.idemBegin(sessionID, body.RequestID, map[string]any{
			"view_revision": body.ViewRevision,
			"view_digest":   viewDigest,
		}, idemRailSlow)
		if refusal != nil {
			refusal.write(w)
			return
		}
		if ticket.replay {
			s.idemReplay(w, ticket)
			return
		}
		var current int64
		var existingDigest string
		qerr := s.ledger.DB().QueryRow(
			`SELECT view_revision, view_digest FROM workbench_views WHERE session_id = ?`, sessionID,
		).Scan(&current, &existingDigest)
		if qerr != nil && !errors.Is(qerr, sql.ErrNoRows) {
			s.idemFinishError(w, ticket, http.StatusInternalServerError, qerr.Error())
			return
		}
		if body.ViewRevision != current {
			s.idemFinishJSON(w, ticket, http.StatusConflict, map[string]any{
				"error": "revision_conflict", "current_view_revision": current,
				"message": "view changed since this client loaded it; reload before saving",
			})
			return
		}
		if qerr == nil && existingDigest != "" && existingDigest == viewDigest {
			s.idemFinishJSON(w, ticket, http.StatusOK, map[string]any{
				"status": "saved", "session_id": sessionID, "view_revision": current,
				"unchanged": true, "request_id": body.RequestID,
			})
			return
		}
		res, err := s.ledger.DB().Exec(
			`INSERT INTO workbench_views (session_id, view_revision, view_json, view_digest, updated_at)
			 VALUES (?, 1, ?, ?, CURRENT_TIMESTAMP)
			 ON CONFLICT(session_id) DO UPDATE SET view_revision = view_revision + 1,
			 view_json = excluded.view_json, view_digest = excluded.view_digest, updated_at = CURRENT_TIMESTAMP
			 WHERE view_revision = ?`,
			sessionID, string(body.View), viewDigest, current,
		)
		if err != nil {
			s.idemFinishError(w, ticket, http.StatusInternalServerError, err.Error())
			return
		}
		changed, _ := res.RowsAffected()
		if changed == 0 {
			var latest int64
			_ = s.ledger.DB().QueryRow(`SELECT view_revision FROM workbench_views WHERE session_id = ?`, sessionID).Scan(&latest)
			s.idemFinishJSON(w, ticket, http.StatusConflict, map[string]any{
				"error": "revision_conflict", "current_view_revision": latest,
			})
			return
		}
		s.idemFinishJSON(w, ticket, http.StatusOK, map[string]any{
			"status": "saved", "session_id": sessionID, "view_revision": current + 1,
			"request_id": body.RequestID,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleWorkbenchLayout serves the revisioned v2 layout. The legacy
// canvas_layouts row remains readable through /api/canvas/layout until the old
// SpatialCanvas is retired; this endpoint never rewrites user layout silently.
func (s *Server) handleWorkbenchLayout(w http.ResponseWriter, r *http.Request) {
	sessionID, ok := s.requireWorkbenchSession(w, r)
	if !ok {
		return
	}

	switch r.Method {
	case http.MethodGet:
		var revision int64
		var document string
		err := s.ledger.DB().QueryRow(
			`SELECT revision, document FROM workbench_layouts WHERE session_id = ?`, sessionID,
		).Scan(&revision, &document)
		if err != nil {
			document = `{"version":2,"objects":[],"links":[],"areas":[]}`
			revision = 0
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", fmt.Sprintf(`"workbench-%d"`, revision))
		fmt.Fprintf(w, `{"session_id":%q,"revision":%d,"document":%s}`, sessionID, revision, document)
	case http.MethodPost, http.MethodPut:
		var body struct {
			Revision  int64           `json:"revision"`
			Document  json.RawMessage `json:"document"`
			RequestID string          `json:"request_id"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		if err := dec.Decode(&body); err != nil {
			http.Error(w, "invalid workbench envelope", http.StatusBadRequest)
			return
		}
		if len(body.Document) == 0 {
			http.Error(w, "document is required", http.StatusBadRequest)
			return
		}
		if err := validateWorkbenchDocument(body.Document, sessionID); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ticket, refusal := s.idemBegin(sessionID, body.RequestID, map[string]any{
			"revision": body.Revision,
			"document": body.Document,
		}, idemRailSlow)
		if refusal != nil {
			refusal.write(w)
			return
		}
		if ticket.replay {
			s.idemReplay(w, ticket)
			return
		}
		var current int64
		err := s.ledger.DB().QueryRow(`SELECT revision FROM workbench_layouts WHERE session_id = ?`, sessionID).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.idemFinishError(w, ticket, http.StatusInternalServerError, err.Error())
			return
		}
		if body.Revision != current {
			s.idemFinishJSON(w, ticket, http.StatusConflict, map[string]any{
				"error": "revision_conflict", "current_revision": current,
				"message": "layout changed since this client loaded it; reload before saving",
			})
			return
		}
		res, err := s.ledger.DB().Exec(
			`INSERT INTO workbench_layouts (session_id, revision, document, updated_at)
			 VALUES (?, 1, ?, CURRENT_TIMESTAMP)
			 ON CONFLICT(session_id) DO UPDATE SET revision = revision + 1,
			 document = excluded.document, updated_at = CURRENT_TIMESTAMP
			 WHERE revision = ?`,
			sessionID, string(body.Document), current,
		)
		if err != nil {
			s.idemFinishError(w, ticket, http.StatusInternalServerError, err.Error())
			return
		}
		changed, _ := res.RowsAffected()
		if changed == 0 {
			s.idemFinishJSON(w, ticket, http.StatusConflict, map[string]any{
				"error": "revision_conflict", "current_revision": current,
			})
			return
		}
		s.idemFinishJSON(w, ticket, http.StatusOK, map[string]any{
			"status": "saved", "session_id": sessionID, "revision": current + 1,
			"request_id": body.RequestID,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

var workbenchKinds = map[string]bool{
	"campaign": true, "hypothesis": true, "circuit": true, "job": true,
	"measurement": true, "evidence": true, "proof": true, "manuscript": true,
	"chart": true, "table": true, "note": true, "task": true,
	"agent_run": true, "approval": true, "molecule": true, "area": true,
}

var workbenchRefDomains = map[string]bool{
	"campaign": true, "job": true, "loop": true, "obligation": true,
	"notebook": true, "proof": true, "ledger": true,
}

// validateWorkbenchDocument bounds the v2 layout. It stores references and
// view state only: no content bodies, secrets, or invented revisions.
func validateWorkbenchDocument(raw []byte, sessionID string) error {
	var doc struct {
		Version   int    `json:"version"`
		SessionID string `json:"session_id"`
		Camera    *struct {
			X    float64 `json:"x"`
			Y    float64 `json:"y"`
			Zoom float64 `json:"zoom"`
		} `json:"camera"`
		Objects []struct {
			ID       string          `json:"id"`
			Kind     string          `json:"kind"`
			Area     string          `json:"area"`
			Pinned   bool            `json:"pinned"`
			Content  json.RawMessage `json:"content"`
			Body     json.RawMessage `json:"body"`
			Position struct {
				X float64 `json:"x"`
				Y float64 `json:"y"`
			} `json:"position"`
			Size *struct {
				Width  float64 `json:"width"`
				Height float64 `json:"height"`
			} `json:"size"`
			Overrides map[string]json.RawMessage `json:"overrides"`
			Ref       *struct {
				Domain string `json:"domain"`
				ID     string `json:"id"`
			} `json:"ref"`
		} `json:"objects"`
		Assignments map[string]string `json:"assignments"`
		Links       []struct {
			ID     string `json:"id"`
			Source string `json:"source"`
			Target string `json:"target"`
			Kind   string `json:"kind"`
		} `json:"links"`
		Hidden []string `json:"hidden"`
		Areas  []struct {
			ID   string `json:"id"`
			Rect struct {
				X      float64 `json:"x"`
				Y      float64 `json:"y"`
				Width  float64 `json:"width"`
				Height float64 `json:"height"`
			} `json:"rect"`
		} `json:"areas"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("invalid workbench document: %v", err)
	}
	if doc.Version != 2 {
		return fmt.Errorf("unsupported workbench version %d", doc.Version)
	}
	if doc.SessionID != "" && doc.SessionID != sessionID {
		return fmt.Errorf("workbench session_id does not match request")
	}
	if doc.Camera != nil {
		c := doc.Camera
		if !finiteCanvasNumber(c.X) || !finiteCanvasNumber(c.Y) || !finiteCanvasNumber(c.Zoom) {
			return fmt.Errorf("invalid workbench camera")
		}
		if c.Zoom < 0.25 || c.Zoom > 2.5 {
			return fmt.Errorf("invalid workbench zoom %.3f: expected 0.25..2.5", c.Zoom)
		}
	}
	if len(doc.Objects) > 512 {
		return fmt.Errorf("workbench object count %d exceeds 512", len(doc.Objects))
	}
	seen := map[string]bool{}
	objectAreas := map[string]string{}
	for _, object := range doc.Objects {
		if object.ID == "" || len(object.ID) > 128 || seen[object.ID] {
			return fmt.Errorf("invalid or duplicate workbench object id %q", object.ID)
		}
		seen[object.ID] = true
		if !workbenchKinds[object.Kind] {
			return fmt.Errorf("unknown workbench object kind %q", object.Kind)
		}
		if !finiteCanvasNumber(object.Position.X) || !finiteCanvasNumber(object.Position.Y) ||
			math.Abs(object.Position.X) > 1e7 || math.Abs(object.Position.Y) > 1e7 {
			return fmt.Errorf("invalid workbench position for %q", object.ID)
		}
		if object.Size != nil {
			if !finiteCanvasNumber(object.Size.Width) || !finiteCanvasNumber(object.Size.Height) ||
				object.Size.Width < 120 || object.Size.Width > 4096 ||
				object.Size.Height < 72 || object.Size.Height > 4096 {
				return fmt.Errorf("invalid workbench size for %q", object.ID)
			}
		}
		if len(object.Overrides) > 16 {
			return fmt.Errorf("workbench overrides for %q exceeds 16", object.ID)
		}
		for okKey, okVal := range object.Overrides {
			if okKey == "" || okKey == "content" || okKey == "body" || len(okVal) > 1024 {
				return fmt.Errorf("invalid workbench override %q for %q", okKey, object.ID)
			}
		}
		if object.Ref != nil {
			if object.Ref.Domain == "" || len(object.Ref.Domain) > 64 || object.Ref.ID == "" || len(object.Ref.ID) > 256 {
				return fmt.Errorf("invalid workbench reference for %q", object.ID)
			}
			if !workbenchRefDomains[object.Ref.Domain] {
				return fmt.Errorf("unknown workbench reference domain %q", object.Ref.Domain)
			}
		}
		if len(object.Content) > 0 || len(object.Body) > 0 {
			return fmt.Errorf("workbench object %q must not carry content bodies", object.ID)
		}
		if object.Area != "" {
			objectAreas[object.ID] = object.Area
		}
	}
	if len(doc.Hidden) > 512 {
		return fmt.Errorf("workbench hidden count %d exceeds 512", len(doc.Hidden))
	}
	hiddenSeen := map[string]bool{}
	for _, id := range doc.Hidden {
		if !seen[id] || hiddenSeen[id] {
			return fmt.Errorf("workbench hidden object %q is unknown or duplicated", id)
		}
		hiddenSeen[id] = true
	}
	if len(doc.Links) > 1024 {
		return fmt.Errorf("workbench link count %d exceeds 1024", len(doc.Links))
	}
	linkSeen := map[string]bool{}
	for _, link := range doc.Links {
		if link.ID == "" || link.Source == "" || link.Target == "" || link.Kind == "" || linkSeen[link.ID] {
			return fmt.Errorf("invalid or duplicate workbench link")
		}
		linkSeen[link.ID] = true
		if !seen[link.Source] || !seen[link.Target] {
			return fmt.Errorf("workbench link %q points at an unknown object", link.ID)
		}
	}
	if len(doc.Areas) > 32 {
		return fmt.Errorf("workbench area count %d exceeds 32", len(doc.Areas))
	}
	areaIDs := map[string]bool{}
	for _, area := range doc.Areas {
		if area.ID == "" || areaIDs[area.ID] || !finiteCanvasNumber(area.Rect.X) || !finiteCanvasNumber(area.Rect.Y) ||
			!finiteCanvasNumber(area.Rect.Width) || !finiteCanvasNumber(area.Rect.Height) ||
			area.Rect.Width <= 0 || area.Rect.Height <= 0 {
			return fmt.Errorf("invalid workbench area %q", area.ID)
		}
		areaIDs[area.ID] = true
	}
	for objectID, areaID := range objectAreas {
		if !areaIDs[areaID] {
			return fmt.Errorf("workbench object %q belongs to an unknown area", objectID)
		}
	}
	if len(doc.Assignments) > 512 {
		return fmt.Errorf("workbench assignment count %d exceeds 512", len(doc.Assignments))
	}
	for objectID, areaID := range doc.Assignments {
		if !seen[objectID] || !areaIDs[areaID] {
			return fmt.Errorf("workbench assignment %q -> %q references an unknown object or area", objectID, areaID)
		}
	}
	return nil
}

// validateWorkbenchLayout validates the optional v2 workbench document while
// preserving the legacy canvas payloads (mode/camera only). It bounds counts,
// coordinates, and zoom so one client cannot turn a layout row into a hot
// rendering or storage problem. Content bodies are never accepted: the
// workbench stores references and view state only.
func validateWorkbenchLayout(raw []byte) error {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		// Legacy layouts may be arrays or scalars; only a workbench document
		// asks for the stricter object shape.
		return nil
	}
	workbenchRaw, ok := envelope["workbench"]
	if !ok {
		return nil
	}
	var workbench struct {
		Version int `json:"version"`
		Camera  *struct {
			X    float64 `json:"x"`
			Y    float64 `json:"y"`
			Zoom float64 `json:"zoom"`
		} `json:"camera"`
		Objects map[string]struct {
			X      float64 `json:"x"`
			Y      float64 `json:"y"`
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(workbenchRaw, &workbench); err != nil {
		return fmt.Errorf("invalid workbench layout: %v", err)
	}
	if workbench.Version != 1 {
		return fmt.Errorf("unsupported workbench layout version %d", workbench.Version)
	}
	if workbench.Camera != nil {
		c := workbench.Camera
		if !finiteCanvasNumber(c.X) || !finiteCanvasNumber(c.Y) || !finiteCanvasNumber(c.Zoom) {
			return fmt.Errorf("invalid workbench camera: finite x, y, and zoom required")
		}
		if c.Zoom < 0.35 || c.Zoom > 2 {
			return fmt.Errorf("invalid workbench zoom %.3f: expected 0.35..2", c.Zoom)
		}
	}
	if len(workbench.Objects) > 512 {
		return fmt.Errorf("workbench object count %d exceeds 512", len(workbench.Objects))
	}
	for id, position := range workbench.Objects {
		if id == "" || len(id) > 128 {
			return fmt.Errorf("invalid workbench object id")
		}
		if !finiteCanvasNumber(position.X) || !finiteCanvasNumber(position.Y) {
			return fmt.Errorf("invalid workbench position for %q", id)
		}
		if math.Abs(position.X) > 1e6 || math.Abs(position.Y) > 1e6 {
			return fmt.Errorf("workbench position for %q is out of bounds", id)
		}
		if position.Width != 0 && (position.Width < 160 || position.Width > 4096) {
			return fmt.Errorf("workbench width for %q is out of bounds", id)
		}
		if position.Height != 0 && (position.Height < 72 || position.Height > 4096) {
			return fmt.Errorf("workbench height for %q is out of bounds", id)
		}
	}
	return nil
}

func finiteCanvasNumber(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

// llmBudgetCapUSD reads the optional global cloud-LLM dollar cap.
// Unset/non-positive = track-only: spend is recorded, never refused.
func llmBudgetCapUSD() float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(os.Getenv("KUBONA_LLM_BUDGET_USD")), 64)
	if v <= 0 {
		return 0
	}
	return v
}

// llmSpendTotal is a convenience read for callers that cannot surface an
// error. The budget gate uses llmSpendSummary directly so a DB failure is
// fail-closed, never a fabricated zero.
func (s *Server) llmSpendTotal() float64 {
	spent, _, _, err := s.llmSpendSummary()
	if err != nil {
		return 0
	}
	return spent
}

// llmSpendSummary aggregates the full LLM spend ledger: total cloud
// estimates, per-provider subtotals, and the blind-stream (unmetered) count.
// No LIMIT: a cap that silently stops counting after 10k records is a
// bypass. A query/scan error is returned so the gate can refuse.
func (s *Server) llmSpendSummary() (spent float64, byProvider map[string]float64, unmetered int, err error) {
	byProvider = map[string]float64{}
	rows, queryErr := s.ledger.DB().Query(
		`SELECT payload FROM ledger_events WHERE event_type = 'llm_spend_estimated' ORDER BY id`)
	if queryErr != nil {
		return 0, byProvider, 0, queryErr
	}
	defer rows.Close()
	for rows.Next() {
		var payloadStr string
		var payload struct {
			EstimatedUSD *float64 `json:"estimated_usd"`
			Provider     string   `json:"provider"`
			Unmetered    *bool    `json:"unmetered"`
		}
		if scanErr := rows.Scan(&payloadStr); scanErr != nil {
			return 0, byProvider, 0, scanErr
		}
		if jsonErr := json.Unmarshal([]byte(payloadStr), &payload); jsonErr != nil {
			return 0, byProvider, 0, jsonErr
		}
		if payload.Unmetered != nil && *payload.Unmetered {
			unmetered++
			continue
		}
		if payload.EstimatedUSD != nil {
			spent += *payload.EstimatedUSD
			byProvider[payload.Provider] += *payload.EstimatedUSD
		}
	}
	if rowErr := rows.Err(); rowErr != nil {
		return 0, byProvider, 0, rowErr
	}
	return spent, byProvider, unmetered, nil
}

// hasCloudLLMRole reports whether the active provider or any role assignment
// resolves to a non-local provider. The old gate only looked at the active
// provider, so a local-active config with a cloud role bypassed the cap.
// anonymousChatAllowed is the server-side no-spend rule: anonymous chat is
// open only in a single-lab store whose LLM configuration is entirely local.
// A cloud provider or cloud role keeps the route authenticated regardless of
// what the console renders.
func (s *Server) anonymousChatAllowed() bool {
	if !s.singleTenantStore() {
		return false
	}
	snap := s.llmSettings.GetSnapshot()
	return !s.hasCloudLLMRole(&snap)
}

func (s *Server) refuseAnonymousChat(w http.ResponseWriter, r *http.Request) bool {
	if !hasNoCredentials(r) {
		return false
	}
	if s.anonymousChatAllowed() {
		return false
	}
	WriteAPIError(w, "unauthorized",
		"sign in to use cloud LLM chat; anonymous chat is limited to a single-lab local deployment", nil)
	return true
}

func (s *Server) hasCloudLLMRole(snap *llm.Settings) bool {
	if prov, ok := snap.Providers[snap.ActiveProvider]; ok && !prov.IsLocal {
		return true
	}
	for _, ra := range snap.RoleAssignments {
		if prov, ok := snap.Providers[ra.Provider]; ok && !prov.IsLocal {
			return true
		}
	}
	return false
}

// checkLLMBudget refuses new cloud LLM entries once the operator's global
// dollar cap is spent. Local-only deployments never trip it (their active
// provider is local); track-only mode (cap unset) never refuses. Mid-run
// breach (tribunal turns 2-4 after a passed pre-check) stops the NEXT
// entry, not the running one — documented limitation, not a hole.
// W0.19: unmetered records (blind stream spend) trip a capped gate even
// though they carry no dollar figure — a cap that ignores blind spend is
// theater.
func (s *Server) checkLLMBudget() error {
	cap := llmBudgetCapUSD()
	if cap <= 0 {
		return nil
	}
	snap := s.llmSettings.GetSnapshot()
	if !s.hasCloudLLMRole(&snap) {
		return nil
	}
	spent, _, unmetered, err := s.llmSpendSummary()
	if err != nil {
		return fmt.Errorf("cloud LLM budget cannot be verified (ledger read failed): refusing new entries: %w", err)
	}
	if unmetered > 0 {
		return fmt.Errorf("blind cloud spend detected (%d unmetered stream record(s)): refusing new entries until usage reporting or max_tokens ceiling is configured", unmetered)
	}
	if spent >= cap {
		return fmt.Errorf("cloud LLM budget exhausted: spent ~$%.4f of $%.4f cap (KUBONA_LLM_BUDGET_USD) — switch to a local provider or raise the cap", spent, cap)
	}
	return nil
}

// settingsExpectedRevision resolves the optimistic-concurrency token.
// expected_revision wins when both are present. The echoed revision field
// is accepted so a GET-modify-PUT of the public snapshot is a valid write.
// A missing key is not the same as revision 0: an omitted field refuses.
func settingsExpectedRevision(expected, echoed *int64) (int64, bool) {
	switch {
	case expected != nil:
		return *expected, true
	case echoed != nil:
		return *echoed, true
	default:
		return 0, false
	}
}

func (s *Server) handleLLMSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.llmSettings.GetPublicSnapshot())
	case http.MethodPut, http.MethodPost:
		// W0.19: reads stay public behind limiters; writes get edge auth
		// at REGISTRATION (requireBearerForWrites) — an unauthenticated
		// settings write flips providers/endpoints, redirecting prompts
		// (and their secrets) to an attacker URL.
		//
		// Whole-document writes are revisioned (Q-61): the client must send
		// the revision it read as expected_revision. A stale editor is
		// refused with 409 + the current settings instead of silently
		// overwriting newer state (a stale save used to release air-gap).
		body, err := io.ReadAll(r.Body)
		if err != nil {
			WriteAPIError(w, "bad_request", "unreadable request body", nil)
			return
		}
		var precondition struct {
			ExpectedRevision *int64 `json:"expected_revision"`
			// revision is the field GET returns. A GET-modify-PUT round trip
			// echoes it; that echo is the precondition when expected_revision
			// is absent. A body that names neither is not a round trip.
			Revision *int64 `json:"revision"`
			// B12: explicit acknowledgement that the new copilot model has no
			// current recorded eval. Only meaningful when the eval gate is on.
			AcknowledgeUnevaluated bool `json:"acknowledge_unevaluated"`
			// LLM-01: when true, mirror active_provider + active_model onto
			// every known role assignment so stale per-role pins do not
			// silently override a provider switch.
			ApplyToAllRoles bool `json:"apply_to_all_roles"`
		}
		var req llm.Settings
		if err := json.Unmarshal(body, &precondition); err != nil {
			WriteAPIError(w, "bad_request", "invalid request body", nil)
			return
		}
		if err := json.Unmarshal(body, &req); err != nil {
			WriteAPIError(w, "bad_request", "invalid request body", nil)
			return
		}
		expected, ok := settingsExpectedRevision(precondition.ExpectedRevision, precondition.Revision)
		if !ok {
			WriteAPIError(w, "precondition_required",
				"expected_revision is required: send the revision from your last GET /api/llm/settings",
				map[string]any{"current_revision": s.llmSettings.GetPublicSnapshot().Revision})
			return
		}
		if err := validateProviderURLs(&req); err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		if precondition.ApplyToAllRoles && req.ActiveProvider != "" {
			if req.RoleAssignments == nil {
				req.RoleAssignments = make(map[string]llm.RoleModelAssignment)
			}
			for _, meta := range llm.KnownRoleCatalog() {
				req.RoleAssignments[meta.Role] = llm.RoleModelAssignment{
					Role:     meta.Role,
					Provider: req.ActiveProvider,
					Model:    req.ActiveModel,
				}
			}
		}
		// B12 (opt-in): a copilot model change must be evaluated on the pinned
		// fixtures, or explicitly acknowledged in this same write.
		evalAck, gateErr := s.enforceLLMEvalGate(&req, precondition.AcknowledgeUnevaluated)
		if gateErr != nil {
			var refusal *llmEvalRefusal
			if errors.As(gateErr, &refusal) {
				WriteAPIError(w, "model_unevaluated", refusal.Error(), map[string]any{
					"eval": refusal.Status,
					"hint": "send acknowledge_unevaluated:true to accept an unevaluated model deliberately",
				})
				return
			}
			WriteAPIError(w, "internal", gateErr.Error(), nil)
			return
		}
		// Exact, not racy: any operator write between this read and the
		// commit bumps the revision and refuses this update, so a successful
		// update proves this was the state it replaced.
		prevAirGap := s.llmSettings.GetPublicSnapshot().AirGapped
		if err := s.llmSettings.UpdateAtRevision(&req, expected, s.ledger.DB()); err != nil {
			s.writeLLMSettingsError(w, err)
			return
		}
		pub := s.llmSettings.GetPublicSnapshot()
		s.appendLLMSettingsEvent("llm_settings_updated", &pub, prevAirGap)
		if evalAck != nil && s.ledger != nil {
			_ = s.ledger.AppendEvent("global", "llm_eval_acknowledged", map[string]any{
				"provider": evalAck.Provider,
				"model":    evalAck.Model,
				"status":   evalAck.Status,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "updated", "settings": &pub})
	case http.MethodPatch:
		// Field-level air-gap write: touches only air_gapped, so it needs no
		// whole-document revision and can never clobber another field.
		// Engaging must never be refused because something else moved.
		var req struct {
			AirGapped *bool `json:"air_gapped"`
		}
		if err := decodeStrict(r, &req); err != nil || req.AirGapped == nil {
			WriteAPIError(w, "bad_request", "PATCH accepts exactly {\"air_gapped\": true|false}", nil)
			return
		}
		previous, _, err := s.llmSettings.SetAirGapped(*req.AirGapped, s.ledger.DB())
		if err != nil {
			s.writeLLMSettingsError(w, err)
			return
		}
		if *req.AirGapped && !previous {
			// C11: engaging the air-gap suspends every active run allowance.
			s.suspendActiveAllowances("air_gap_engaged")
		}
		pub := s.llmSettings.GetPublicSnapshot()
		if previous != pub.AirGapped {
			s.appendLLMSettingsEvent("llm_air_gap_changed", &pub, previous)
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "updated", "changed": previous != pub.AirGapped, "settings": &pub})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// writeLLMSettingsError maps a settings write failure to its honest class:
// stale revision → 409 with the current state; persist failure → 500 (the
// in-memory state was rolled back, nothing changed); anything else is input
// validation → 400.
func (s *Server) writeLLMSettingsError(w http.ResponseWriter, err error) {
	var conflict *llm.RevisionConflictError
	var persist *llm.PersistError
	switch {
	case errors.As(err, &conflict):
		pub := s.llmSettings.GetPublicSnapshot()
		WriteAPIError(w, "revision_conflict", err.Error(), map[string]any{
			"expected_revision": conflict.Expected,
			"current_revision":  conflict.Current,
			"settings":          &pub,
		})
	case errors.As(err, &persist):
		slog.Error("[llm settings] persist failed; change rolled back", "error", persist.Err)
		WriteAPIError(w, "internal", "settings could not be persisted; nothing changed", nil)
	default:
		WriteAPIError(w, "bad_request", err.Error(), nil)
	}
}

// appendLLMSettingsEvent seals the operator-visible facts of a settings
// change, including whether the air-gap moved and in which direction.
func (s *Server) appendLLMSettingsEvent(event string, pub *llm.Settings, prevAirGap bool) {
	if s.ledger == nil || pub == nil {
		return
	}
	_ = s.ledger.AppendEvent("global", event, map[string]any{
		"active_provider":       pub.ActiveProvider,
		"active_model":          pub.ActiveModel,
		"air_gapped":            pub.AirGapped,
		"air_gapped_previously": prevAirGap,
		"revision":              pub.Revision,
	})
}

// validateProviderURLs constrains where prompts may be sent (W0.19): the
// settings writer could otherwise redirect completions (and API keys) to an
// attacker endpoint. Local/loopback http:// is allowed; anything remote must be
// https://. Delegates to llm.ValidateEndpointURL so core and API share one rule.
func validateProviderURLs(st *llm.Settings) error {
	for pt, pc := range st.Providers {
		if _, _, err := llm.ValidateEndpointURL(pt, pc.BaseURL); err != nil {
			return err
		}
	}
	return nil
}

// handleLLMProviderAction dispatches /api/llm/providers/{provider}/{action}.
func (s *Server) handleLLMProviderAction(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/llm/providers/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
		http.NotFound(w, r)
		return
	}
	pt := llm.ProviderType(parts[0])
	action := parts[1]

	switch action {
	case "key":
		if r.Method != http.MethodDelete {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := s.llmSettings.ClearProviderKey(pt, s.ledger.DB()); err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		pub := s.llmSettings.GetPublicSnapshot()
		if s.ledger != nil {
			_ = s.ledger.AppendEvent("global", "llm_settings_updated", map[string]any{
				"provider": string(pt),
				"action":   "key_cleared",
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":   "cleared",
			"provider": pt,
			"settings": &pub,
		})
	case "verify":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req llm.VerifyRequest
		if r.Body != nil {
			if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				WriteAPIError(w, "bad_request", "invalid JSON request body", nil)
				return
			}
		}
		result, err := s.llmClient.VerifyProvider(r.Context(), pt, req)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		if strings.TrimSpace(req.APIKey) == "" && strings.TrimSpace(req.BaseURL) == "" && s.ledger != nil {
			if s.ledger.DB() != nil {
				_ = s.llmSettings.Save(s.ledger.DB())
			}
			_ = s.ledger.AppendEvent("global", "llm_provider_verified", map[string]any{
				"provider":   string(pt),
				"ok":         result.OK,
				"key_status": result.KeyStatus,
				"fault":      result.Fault,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"verification": result,
			"settings":     s.llmSettings.GetPublicSnapshot(),
		})
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleLLMModels(w http.ResponseWriter, r *http.Request) {
	provider := r.URL.Query().Get("provider")
	if provider == "" {
		provider = "omlx"
	}
	models, err := s.llmClient.FetchModels(r.Context(), llm.ProviderType(provider))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"provider": provider,
			"models":   []any{},
			"error":    err.Error(),
		})
		return
	}
	if models == nil {
		models = []llm.ModelInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": provider,
		"models":   models,
	})
}

func (s *Server) handleLLMDiscover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	res := llm.DiscoverLocalProviders(r.Context())
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLLMTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Role     string `json:"role"`
		Prompt   string `json:"prompt"`
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Role == "" {
		req.Role = "copilot"
	}
	if req.Prompt == "" {
		req.Prompt = "Confirm you are active and report status."
	}

	msgs := []llm.ChatMessage{
		{Role: "user", Content: req.Prompt},
	}
	var (
		reply        string
		chatResp     *llm.ChatCompletionResponse
		dur          time.Duration
		err          error
		usedProvider = strings.TrimSpace(req.Provider)
	)
	if usedProvider != "" {
		reply, chatResp, dur, err = s.llmClient.CompleteWithTarget(r.Context(), llm.ProviderType(usedProvider), strings.TrimSpace(req.Model), msgs, -1)
	} else {
		if p, _, rerr := s.llmSettings.GetModelForRole(req.Role); rerr == nil {
			usedProvider = string(p)
		}
		reply, chatResp, dur, err = s.llmClient.Complete(r.Context(), req.Role, msgs)
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"success":     false,
			"provider":    usedProvider,
			"error":       err.Error(),
			"duration_ms": dur.Milliseconds(),
		})
		return
	}

	var (
		genRate, promptRate, costUSD float64
		usedWire                     llm.WireType
		attemptCount                 int
	)
	modelName := strings.TrimSpace(req.Model)
	if chatResp != nil {
		genRate = chatResp.Usage.GenTokPerSec
		promptRate = chatResp.Usage.PromptTokPerSec
		if chatResp.Model != "" {
			modelName = chatResp.Model
		}
		if chatResp.Meta != nil {
			if chatResp.Meta.Provider != "" {
				usedProvider = chatResp.Meta.Provider
			}
			usedWire = chatResp.Meta.Wire
			attemptCount = chatResp.Meta.AttemptCount
			costUSD = chatResp.Meta.CostUSD
		}
	}
	if modelName == "" {
		if _, m, rerr := s.llmSettings.GetModelForRole(req.Role); rerr == nil {
			modelName = m
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success":            true,
		"provider":           usedProvider,
		"wire":               usedWire,
		"reply":              reply,
		"model":              modelName,
		"duration_ms":        dur.Milliseconds(),
		"gen_tok_per_sec":    genRate,
		"prompt_tok_per_sec": promptRate,
		"attempt_count":      attemptCount,
		"cost_usd":           costUSD,
	})
}

// S4 lease constants (single source — never copied literals).
// Scope is a ledger-persisted identifier: bounded alphabet + length.
// TTL is capped at 24h: short-lived issuance only.
var leaseScopeRe = regexp.MustCompile(`^[A-Za-z0-9:_-]{1,128}$`)

const maxLeaseTTLSeconds = 86400

// leaseEventSession routes the lease_issued event at the bound session when
// one exists, else the vault-plane stream (lease events are operator-plane,
// not chat turns).
func leaseEventSession(sessionID string) string {
	if sessionID != "" {
		return sessionID
	}
	return "vault-plane"
}

func (s *Server) handleVaultLeases(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		scopeTenant := ""
		if !hasNoCredentials(r) {
			t, ok := s.checkCallerAuth(w, r)
			if !ok {
				return
			}
			scopeTenant = t
		} else if !s.singleTenantStore() {
			WriteAPIError(w, "unauthorized", "multi-lab store: log in or present the operator token to list leases", nil)
			return
		}
		sessionFilter := strings.TrimSpace(r.URL.Query().Get("session_id"))
		if sessionFilter != "" {
			if _, ok := s.authorizeKnownSession(w, r, sessionFilter); !ok {
				return
			}
		}
		rows, err := s.ledger.DB().Query(
			`SELECT lease_id, scope, tenant_id, session_id, expires_at, revoked_at, consumed_at, created_at
			 FROM vault_leases
			 WHERE (? = '' OR tenant_id = ?) AND (? = '' OR session_id = ?)
			 ORDER BY created_at DESC LIMIT 200`,
			scopeTenant, scopeTenant, sessionFilter, sessionFilter,
		)
		if err != nil {
			WriteAPIError(w, "internal", "failed to read leases", nil)
			return
		}
		defer rows.Close()
		type leaseRow struct {
			LeaseID        string `json:"lease_id"`
			Scope          string `json:"scope"`
			TTLSeconds     int    `json:"ttl_seconds"`
			LeaseSignature string `json:"lease_signature"`
			IssuedAt       string `json:"issued_at"`
			ExpiresAt      string `json:"expires_at"`
			SessionID      string `json:"session_id"`
			TenantID       string `json:"tenant_id"`
			Valid          bool   `json:"valid"`
			Revoked        bool   `json:"revoked"`
		}
		issued := []leaseRow{}
		now := time.Now().UTC()
		for rows.Next() {
			var (
				lid, scope, tid, sid  string
				expires, created      time.Time
				revokedAt, consumedAt sql.NullTime
			)
			if err := rows.Scan(&lid, &scope, &tid, &sid, &expires, &revokedAt, &consumedAt, &created); err != nil {
				continue
			}
			isRevoked := revokedAt.Valid
			isValid := !isRevoked && !consumedAt.Valid && now.Before(expires)
			// Derived fields are recomputed from the row, never stored twice.
			ttl := int(expires.Sub(created).Seconds())
			sig := ""
			if key := os.Getenv("KUBONA_LEASE_HMAC_KEY"); len(key) >= 32 {
				mac := hmac.New(sha256.New, []byte(key))
				mac.Write([]byte(fmt.Sprintf("%s:%s:%d", scope, lid, expires.Unix())))
				sig = hex.EncodeToString(mac.Sum(nil))
			}
			issued = append(issued, leaseRow{
				LeaseID: lid, Scope: scope, TTLSeconds: ttl, LeaseSignature: sig,
				IssuedAt: created.Format(time.RFC3339), ExpiresAt: expires.Format(time.RFC3339),
				SessionID: sid, TenantID: tid, Valid: isValid, Revoked: isRevoked,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"leases": issued})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Scope      string `json:"scope"`
		TTLSeconds int    `json:"ttl_seconds"`
		// S4: optional session attribution. When provided it must exist
		// (ghosts 404 — unattributed leases repeat the G7 class); the
		// lease record and event carry session + tenant.
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Scope == "" {
		req.Scope = "provider:session_token"
	}
	// S4: scope is a ledger-persisted identifier, not free text — bounded
	// alphabet and length (an unbounded scope is ledger bloat by request).
	if !leaseScopeRe.MatchString(req.Scope) {
		http.Error(w, fmt.Sprintf("invalid scope %q: 1-128 chars of [A-Za-z0-9:_-]", req.Scope), http.StatusBadRequest)
		return
	}
	if req.TTLSeconds <= 0 {
		req.TTLSeconds = 60
	}
	// S4: TTL capped — an unbounded ttl_seconds mints an effectively
	// immortal lease, defeating short-lived issuance.
	if req.TTLSeconds > maxLeaseTTLSeconds {
		http.Error(w, fmt.Sprintf("ttl_seconds %d exceeds maximum %d: short-lived leases only", req.TTLSeconds, maxLeaseTTLSeconds), http.StatusBadRequest)
		return
	}
	// A-01: the lease's tenant is the authenticated caller's lab, never a
	// silent default. Operator bearer (tenant "") keeps the default tenant
	// unless a session is named.
	callerTenant, ok := s.checkCallerAuth(w, r)
	if !ok {
		return
	}
	tenantID := tenants.DefaultTenantID
	if callerTenant != "" {
		tenantID = callerTenant
	}
	if req.SessionID != "" {
		sess, gerr := s.sessionMgr.GetSession(req.SessionID)
		if gerr != nil {
			http.Error(w, fmt.Sprintf("unknown session %q: leases bind to real sessions only", req.SessionID), http.StatusNotFound)
			return
		}
		if !s.authorizeSessionRead(w, r, sess) {
			return
		}
		if sess.TenantID != "" {
			tenantID = sess.TenantID
		}
	}

	leaseKey := os.Getenv("KUBONA_LEASE_HMAC_KEY")
	if len(leaseKey) < 32 {
		http.Error(w, "lease signing key not configured: set KUBONA_LEASE_HMAC_KEY (min 32 chars)", http.StatusServiceUnavailable)
		return
	}
	now := time.Now().UTC()
	expiresAt := now.Add(time.Duration(req.TTLSeconds) * time.Second)

	// S4: the lease object lives server-side (consumable + revocable —
	// previously tested but unwired). Its ID is the receipt ID: one
	// namespace, so revoke/consume resolve what issuance returned. The
	// receipt carries no secret value by design; values live in
	// Bao/env/process memory, never in events.
	issued, lerr := s.vaultLeases.IssueLeaseFor(req.Scope, tenantID, req.SessionID, time.Duration(req.TTLSeconds)*time.Second)
	if lerr != nil {
		http.Error(w, fmt.Sprintf("lease registry refused: %v", lerr), http.StatusInternalServerError)
		return
	}
	leaseID := issued.LeaseID
	mac := hmac.New(sha256.New, []byte(leaseKey))
	mac.Write([]byte(fmt.Sprintf("%s:%s:%d", req.Scope, leaseID, expiresAt.Unix())))
	leaseSignature := hex.EncodeToString(mac.Sum(nil))

	s.ledger.AppendEvent(leaseEventSession(req.SessionID), "lease_issued", map[string]any{
		"lease_id":        leaseID,
		"scope":           req.Scope,
		"ttl_seconds":     req.TTLSeconds,
		"lease_signature": leaseSignature,
		"expires_at":      expiresAt.Format(time.RFC3339),
		"session_id":      req.SessionID,
		"tenant_id":       tenantID,
		// Reserved for a future OS-level caller check (Linux peercred
		// sidecar); empty today so the schema never changes later.
		"caller_binding": "",
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"lease_id":        leaseID,
		"scope":           req.Scope,
		"valid":           true,
		"ttl_seconds":     req.TTLSeconds,
		"lease_signature": leaseSignature,
		"issued_at":       now.Format(time.RFC3339),
		"expires_at":      expiresAt.Format(time.RFC3339),
		"session_id":      req.SessionID,
		"tenant_id":       tenantID,
	})
}

// handleVaultLeaseRevoke revokes an issued lease (S4): unknown ids 404,
// consumed/expired ids refuse (already dead — revoking the dead proves
// nothing and would mint a misleading receipt).
func (s *Server) handleVaultLeaseRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		LeaseID string `json:"lease_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.LeaseID == "" {
		http.Error(w, "revoke requires {\"lease_id\": ...}", http.StatusBadRequest)
		return
	}
	// A-01: revoke is tenant-bound. The lease row names its owner; a lab
	// session may only revoke its own leases (operator bearer: tenant "").
	callerTenant, ok := s.checkCallerAuth(w, r)
	if !ok {
		return
	}
	lease, lerr := s.vaultLeases.GetLease(req.LeaseID)
	if lerr != nil {
		http.Error(w, fmt.Sprintf("lease %q is not active (unknown, consumed, expired, or already revoked)", req.LeaseID), http.StatusNotFound)
		return
	}
	if callerTenant != "" && lease.TenantID != callerTenant {
		WriteAPIError(w, "forbidden", "lease belongs to another lab: refused", nil)
		return
	}
	if valid, _ := s.vaultLeases.ValidateLease(req.LeaseID); !valid {
		http.Error(w, fmt.Sprintf("lease %q is not active (unknown, consumed, expired, or already revoked)", req.LeaseID), http.StatusNotFound)
		return
	}
	if err := s.vaultLeases.RevokeLease(req.LeaseID); err != nil {
		http.Error(w, fmt.Sprintf("revoke refused: %v", err), http.StatusConflict)
		return
	}
	s.ledger.AppendEvent("vault-plane", "lease_revoked", map[string]any{
		"lease_id":  req.LeaseID,
		"tenant_id": lease.TenantID,
	})
	writeJSON(w, http.StatusOK, map[string]any{"lease_id": req.LeaseID, "revoked": true})
}

// findPythonVenv locates the hermetic venv python + bridge dir for the
// K1 exec sites. Candidates are anchored to every CWD the daemon and its
// tests actually run from (repo root, platform/, platform/core,
// package dirs) — a bare CWD-relative guess breaks whenever the process
// starts elsewhere, which the K1 tests caught live.
func findPythonVenv() (string, string) {
	candidates := []struct{ bin, dir string }{
		{".venv/bin/python3", "bridge"},                   // CWD=platform
		{"platform/.venv/bin/python3", "platform/bridge"}, // CWD=repo root
		{"../.venv/bin/python3", "../bridge"},             // CWD=platform/core
		{"../../.venv/bin/python3", "../../bridge"},       // CWD=platform/core/pkg/<x> (go test)
		{"../../../.venv/bin/python3", "../../../bridge"}, // deeper test nesting, just in case
	}
	for _, c := range candidates {
		absBin, err := filepath.Abs(c.bin)
		if err != nil {
			continue
		}
		if _, err := os.Stat(absBin); err != nil {
			continue
		}
		// The interpreter existing is not enough: the paired dir must
		// exist too, or exec chdirs into nothing (CI 2026-10-22: a
		// cryptic 503 from a missing dir instead of a named error).
		if absDir, err := filepath.Abs(c.dir); err == nil {
			if st, serr := os.Stat(absDir); serr == nil && st.IsDir() {
				return absBin, absDir
			}
		}
	}
	// No venv: fall back to a checkout-anchored bridge dir (CI installs
	// the kubona package, so only codesign_ops on sys.path matters) and
	// finally to CWD — never a nonexistent dir, so failures name the
	// missing interpreter/package instead of failing chdir. Anchored for
	// every CWD the daemon and its tests run from: go-test binaries run
	// in their package dir, three levels below platform/bridge.
	for _, d := range []string{
		"bridge",             // CWD=platform
		"platform/bridge",    // CWD=repo root
		"../bridge",          // CWD=platform/core
		"../../bridge",       // CWD=platform/pkg/<x>
		"../../../bridge",    // CWD=platform/core/pkg/<x> (go test)
		"../../../../bridge", // deeper test nesting, just in case
	} {
		if absDir, err := filepath.Abs(d); err == nil {
			if st, serr := os.Stat(absDir); serr == nil && st.IsDir() {
				return "python3", absDir
			}
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		return "python3", cwd
	}
	return "python3", "."
}

// runBridgePython executes a bridge snippet with a bounded lifetime and
// absolute interpreter paths. K1: previously this was two unbounded,
// CWD-relative execs (the second a verbatim retry when the first already
// resolved to python3). One attempt per resolved interpreter, each under
// ctx timeout (well inside the server WriteTimeout); failure names the
// interpreter tried instead of returning a bare exec error.
func runBridgePython(ctx context.Context, timeout time.Duration, script string, args ...string) ([]byte, string, error) {
	bin, dir := findPythonVenv()
	attempt := func(pyBin string) ([]byte, error) {
		cctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		cmd := exec.CommandContext(cctx, pyBin, append([]string{"-c", script}, args...)...)
		// findPythonVenv returns absolute paths; never re-resolve here
		// (re-resolving a dir against CWD a second time is how a wrong
		// dir once slipped through — K1 tests pin this).
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PYTHONPATH="+dir+string(os.PathListSeparator)+filepath.Dir(dir))
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if cctx.Err() == context.DeadlineExceeded {
			return stdout.Bytes(), fmt.Errorf("bridge python timed out after %s (%s)", timeout, pyBin)
		}
		if err != nil {
			return stdout.Bytes(), fmt.Errorf("bridge python exit error: %w, stderr: %s", err, stderr.String())
		}
		return stdout.Bytes(), nil
	}
	if absBin, err := exec.LookPath(bin); err == nil {
		bin = absBin
	}
	out, err := attempt(bin)
	if err == nil {
		return out, bin, nil
	}
	firstErr := err
	// Fallback: PATH-resolved python3, once — for dev machines whose venv
	// is absent but system python carries the deps. Never a CWD-relative
	// guess, never a verbatim retry of the same binary.
	if hostBin, lerr := exec.LookPath("python3"); lerr == nil && hostBin != bin {
		if out2, err2 := attempt(hostBin); err2 == nil {
			return out2, hostBin, nil
		} else {
			return out2, hostBin, fmt.Errorf("bridge python failed (%s: %v; %s: %v)", bin, firstErr, hostBin, err2)
		}
	}
	return out, bin, fmt.Errorf("bridge python failed (%s: %v)", bin, firstErr)
}

func (s *Server) handleChemistryADMET(w http.ResponseWriter, r *http.Request) {
	smiles := r.URL.Query().Get("smiles")
	if smiles == "" && (r.Method == http.MethodPost || r.Method == http.MethodPut) {
		var req struct {
			SMILES string `json:"smiles"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			smiles = req.SMILES
		}
	}
	// K1: the Aspirin default is labeled in the response, never silent.
	defaultedSmiles := false
	if smiles == "" {
		smiles = "CC(=O)Oc1ccccc1C(=O)O" // Default Aspirin benchmark
		defaultedSmiles = true
	}

	// T-01a: bridge rail first (the prod image has no python, so the
	// local exec below 503s there). Dev machines without a bridge keep
	// the local rail via fallback inside admetViaBridge's false path.
	if parsed, ok := s.admetViaBridge(r.Context(), smiles); ok {
		if _, hasErr := parsed["error"]; !hasErr {
			parsed["defaulted_smiles"] = defaultedSmiles
			parsed["evaluated_by"] = "bridge"
			s.ledger.AppendEvent("system", "molecular_admet_profiled", map[string]any{
				"smiles":    smiles,
				"mw":        parsed["molecular_weight"],
				"logp":      parsed["clogp"],
				"qed":       parsed["qed"],
				"defaulted": defaultedSmiles,
			})
		}
		writeJSON(w, http.StatusOK, parsed)
		return
	}

	script := `import json, sys
from chemistry import evaluate_molecular_admet
try:
    res = evaluate_molecular_admet(sys.argv[1])
    print(json.dumps(res))
except Exception as e:
    print(json.dumps({"error": str(e)}))
`
	out, pyBin, err := runBridgePython(r.Context(), 120*time.Second, script, smiles)
	if err != nil {
		http.Error(w, fmt.Sprintf("ADMET evaluation unavailable: %v", err), http.StatusServiceUnavailable)
		return
	}

	var parsed map[string]any
	cleanOut := bytes.TrimSpace(out)
	if idx := bytes.Index(cleanOut, []byte("{")); idx >= 0 {
		cleanOut = cleanOut[idx:]
	}
	if json.Unmarshal(cleanOut, &parsed) == nil {
		if _, hasErr := parsed["error"]; !hasErr {
			parsed["defaulted_smiles"] = defaultedSmiles
			parsed["evaluated_by"] = pyBin
			s.ledger.AppendEvent("system", "molecular_admet_profiled", map[string]any{
				"smiles":    smiles,
				"mw":        parsed["molecular_weight"],
				"logp":      parsed["clogp"],
				"qed":       parsed["qed"],
				"defaulted": defaultedSmiles,
			})
		}
		writeJSON(w, http.StatusOK, parsed)
		return
	}

	http.Error(w, fmt.Sprintf("failed to evaluate ADMET: %v, out: %s", err, string(out)), http.StatusInternalServerError)
}

func (s *Server) handleDiscoveryPipeline(w http.ResponseWriter, r *http.Request) {
	type CandReq struct {
		Name   string `json:"name"`
		SMILES string `json:"smiles"`
	}
	var req struct {
		Target     string    `json:"target"`
		Candidates []CandReq `json:"candidates"`
	}

	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
	}

	// K1: demo defaults labeled, never silent.
	defaultedTarget := req.Target == ""
	if req.Target == "" {
		req.Target = "COX-2"
	}
	defaultedCandidates := len(req.Candidates) == 0
	if len(req.Candidates) == 0 {
		req.Candidates = []CandReq{
			{Name: "Aspirin", SMILES: "CC(=O)Oc1ccccc1C(=O)O"},
			{Name: "Paracetamol", SMILES: "CC(=O)Nc1ccc(O)cc1"},
			{Name: "Ibuprofen", SMILES: "CC(C)Cc1ccc(cc1)C(C)C(=O)O"},
		}
	}

	candsJSON, _ := json.Marshal(req.Candidates)

	// T-01a: bridge rail first (prod); local exec is the dev fallback
	// (same shape, same ledger event, evaluated_by names the rail).
	if parsed, ok := s.discoveryViaBridge(r.Context(), req.Target, candsJSON); ok {
		if _, hasErr := parsed["error"]; !hasErr {
			parsed["defaulted_target"] = defaultedTarget
			parsed["defaulted_candidates"] = defaultedCandidates
			parsed["evaluated_by"] = "bridge"
			s.ledger.AppendEvent("system", "discovery_pipeline_evaluated", map[string]any{
				"target":               req.Target,
				"total_evaluated":      len(req.Candidates),
				"top_lead":             parsed["top_lead"],
				"defaulted_candidates": defaultedCandidates,
			})
		}
		writeJSON(w, http.StatusOK, parsed)
		return
	}

	script := `import json, sys
from chemistry import evaluate_candidate_pipeline
try:
    cands = json.loads(sys.argv[2])
    res = evaluate_candidate_pipeline(sys.argv[1], cands)
    print(json.dumps(res))
except Exception as e:
    print(json.dumps({"error": str(e)}))
`
	out, pyBin, err := runBridgePython(r.Context(), 180*time.Second, script, req.Target, string(candsJSON))
	if err != nil {
		http.Error(w, fmt.Sprintf("discovery pipeline unavailable: %v", err), http.StatusServiceUnavailable)
		return
	}

	var parsed map[string]any
	cleanOut := bytes.TrimSpace(out)
	if idx := bytes.Index(cleanOut, []byte("{")); idx >= 0 {
		cleanOut = cleanOut[idx:]
	}
	if json.Unmarshal(cleanOut, &parsed) == nil {
		if _, hasErr := parsed["error"]; !hasErr {
			parsed["defaulted_target"] = defaultedTarget
			parsed["defaulted_candidates"] = defaultedCandidates
			parsed["evaluated_by"] = pyBin
			s.ledger.AppendEvent("system", "discovery_pipeline_evaluated", map[string]any{
				"target":               req.Target,
				"total_evaluated":      len(req.Candidates),
				"top_lead":             parsed["top_lead"],
				"defaulted_candidates": defaultedCandidates,
			})
		}
		writeJSON(w, http.StatusOK, parsed)
		return
	}

	http.Error(w, fmt.Sprintf("failed to evaluate discovery pipeline: %v, out: %s", err, string(out)), http.StatusInternalServerError)
}

// ============================================================================
// Autoresearch Loop & Section 13 Meta-Search Handlers
// ============================================================================

func (s *Server) handleAutoresearchHarnesses(w http.ResponseWriter, r *http.Request) {
	rawList := s.harnessReg.List()
	var out []map[string]any
	for _, h := range rawList {
		out = append(out, map[string]any{
			"id":               h.ID(),
			"fixed_setup":      h.FixedSetup(),
			"mutable_artifact": h.MutableArtifact(),
		})
	}
	available, reason := s.sandboxRunner.Availability()
	if !available && reason == "" {
		reason = "sandbox execution unavailable: autoresearch is fail-closed"
	}
	mode := "container"
	if s.sandboxRunner.Config().SidecarSocket != "" {
		mode = "sandboxd"
	}
	runtime := s.sandboxRunner.Config().Runtime
	security := "sandboxd/gVisor runsc (read-only, cap-drop=ALL, net=none, seccomp)"
	if runtime != "" && runtime != "runsc" {
		security = fmt.Sprintf("sandboxd/%s development fallback (read-only, cap-drop=ALL, net=none, seccomp; no gVisor kernel boundary)", runtime)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"harnesses": out,
		"docker_runner": map[string]any{
			"image":     s.sandboxRunner.Config().Image,
			"available": available,
			"security":  security,
			"mode":      mode,
			"runtime":   runtime,
			"reason":    reason,
		},
	})
}

func (s *Server) handleAutoresearchStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// S2: disk guard freezes new loops before any parse/spend.
	if s.refuseIfDiskBlocked(w) {
		return
	}

	var req struct {
		SessionID       string `json:"session_id"`
		HarnessID       string `json:"harness_id"`
		InitialArtifact string `json:"initial_artifact"`
		MaxIterations   int    `json:"max_iterations"`
		// B-10: target selection for the parameterized ansatz harness.
		// target_preset names a built-in (H2 | HeH+ | TFIM-4); target_spec is a
		// full AnsatzTargetSpec (validated, mutually exclusive with preset).
		TargetPreset string          `json:"target_preset"`
		TargetSpec   json.RawMessage `json:"target_spec"`
		// S1: optional content-bound idempotency key (slow rail: the
		// baseline run executes once; retries replay the stored state).
		RequestID string `json:"request_id"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid request body: %v", err), nil)
		return
	}

	if req.HarnessID == "" {
		req.HarnessID = "ansatz-search"
	}
	// Autoresearch loops spend: missing/unknown session ids 404 like
	// dispatch — loop spend with no tenant to bill is refused (G7).
	arSid, arErr := s.requireSession(req.SessionID)
	if arErr != nil {
		http.Error(w, arErr.Error(), http.StatusNotFound)
		return
	}
	req.SessionID = arSid
	// W0.3: loops spend sandbox + LLM budget — L0 and suspended labs
	// refuse here, like launch/jobs, before the baseline run is built.
	if err := s.requireDispatchAutonomy(req.SessionID); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	// T-09c: loops spend on the session's lab — bind the caller.
	if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
		return
	}
	// AG-17: the session master switch gates agentic loops. Off means manual;
	// the operator lock (set by a halt) cannot be cleared from this rail.
	if !s.requireAgentic(w, req.SessionID) {
		return
	}
	if req.MaxIterations <= 0 {
		req.MaxIterations = 25
	}

	harness, err := s.harnessReg.Get(req.HarnessID)
	if err != nil {
		http.Error(w, fmt.Sprintf("harness '%s' not found: %v", req.HarnessID, err), http.StatusBadRequest)
		return
	}

	// B-10: the ansatz harness runs against a selected target instead of the
	// hard-coded H2 default. Presets and a full spec are mutually exclusive;
	// both go through the same validation as the harness constructor.
	if req.HarnessID == "ansatz-search" && (strings.TrimSpace(req.TargetPreset) != "" || len(req.TargetSpec) > 0) {
		param, perr := resolveAutoresearchTarget(req.TargetPreset, req.TargetSpec)
		if perr != nil {
			WriteAPIError(w, "bad_request", perr.Error(), nil)
			return
		}
		harness = param
	}

	// AG-17/F1: a loop cannot evaluate without the sandboxed quantum runner.
	// Refuse BEFORE any reservation, baseline run, or LLM call — a missing
	// runner must never burn tokens to discover itself.
	if available, reason := s.sandboxRunner.Availability(); !available {
		if strings.TrimSpace(reason) == "" {
			reason = "sandbox execution unavailable: no Docker daemon/image and no sandboxd sidecar"
		}
		WriteAPIError(w, "runner_unavailable", "autoresearch refused before spend: "+reason, map[string]any{
			"session_id": req.SessionID, "harness_id": req.HarnessID, "runner_reason": reason,
		})
		return
	}

	// S1: claim-or-replay after all 400-validation, before the baseline
	// run (the first spend-adjacent work). A replayed start returns the
	// original loop state — never a second loop. Target fields join the
	// content hash only when present, so requests without a target keep
	// their pre-upgrade hash (an old request id still replays).
	idemBody := map[string]any{
		"session_id": req.SessionID, "harness_id": req.HarnessID,
		"initial_artifact": req.InitialArtifact, "max_iterations": req.MaxIterations,
	}
	if strings.TrimSpace(req.TargetPreset) != "" {
		idemBody["target_preset"] = strings.TrimSpace(req.TargetPreset)
	}
	if len(req.TargetSpec) > 0 {
		idemBody["target_spec"] = string(req.TargetSpec)
	}
	arIdem, arRef := s.idemBegin(req.SessionID, req.RequestID, idemBody, idemRailSlow)
	if arRef != nil {
		arRef.write(w)
		return
	}
	if arIdem.replay {
		s.idemReplay(w, arIdem)
		return
	}

	// I3: loop spend admission — reserve the worst-case total BEFORE the
	// baseline run (which may burn LLM). The bound prices every
	// iteration's ceiling across loop roles; remainder releases at loop
	// end. A ceiling that cannot cover the bound refuses here (never a
	// mid-run surprise); local/unpriced roles bind $0 (nothing to bill).
	arTenant := ""
	if sess, gerr := s.sessionMgr.GetSession(req.SessionID); gerr == nil {
		arTenant = sess.TenantID
	}
	perIter, priceFallbacks, boundErr := llm.LoopIterationBound(s.llmSettings, []string{"coder", "critic"})
	if boundErr != nil {
		WriteAPIError(w, "unpriced_model", fmt.Sprintf("loop admission refused: %v", boundErr), map[string]any{
			"tenant_id": arTenant, "max_iterations": req.MaxIterations,
		})
		return
	}
	loopReserveTotal := perIter * float64(req.MaxIterations)
	if loopReserveTotal > 0 {
		if arTenant == "" {
			http.Error(w, "loop spend has no tenant to bill: refusing", http.StatusForbidden)
			return
		}
		if err := s.tenantMgr.ReserveSpend(arTenant, loopReserveTotal); err != nil {
			WriteAPIError(w, "ceiling_exceeded", fmt.Sprintf("loop worst-case $%.4f exceeds tenant means: %v", loopReserveTotal, err), map[string]any{
				"tenant_id": arTenant, "reserved_usd": loopReserveTotal, "max_iterations": req.MaxIterations,
			})
			return
		}
		if err := s.sessionMgr.ReserveSpend(req.SessionID, loopReserveTotal); err != nil {
			_ = s.tenantMgr.ReleaseSpend(arTenant, loopReserveTotal)
			WriteAPIError(w, "ceiling_exceeded", fmt.Sprintf("loop worst-case $%.4f exceeds session means: %v", loopReserveTotal, err), map[string]any{
				"session_id": req.SessionID, "reserved_usd": loopReserveTotal,
			})
			return
		}
	}

	loopID := fmt.Sprintf("loop-%s-%s", req.HarnessID, uuid.New().String()[:8])
	engine := autoresearch.NewLoopEngine(
		loopID,
		req.SessionID,
		harness,
		s.sandboxRunner,
		s.llmClient,
		req.InitialArtifact,
		req.MaxIterations,
	)
	// S3: mid-run spend bound — entry checks never bound a hot loop.
	engine.SetAdmissionRequestID(req.RequestID)
	engine.SetBudgetCheck(func() error { return s.checkLLMBudget() })
	// I3: per-iteration drawdown against the admission reservation.
	engine.SetSpendReservation(loopReserveTotal)
	engine.SetSpendRecorder(func(role string, promptTokens, completionTokens int) (float64, error) {
		return s.recordLoopSpend(loopID, role, promptTokens, completionTokens)
	})
	// C10: autoresearch is the LLM agent loop. Pending operator steers are
	// read into the next proposal prompt; the engine calls back only after a
	// model turn actually carried them, so the deterministic fallback never
	// claims consumption.
	engine.SetSteerSource(func(id string) []autoresearch.SteerInstruction {
		items, _ := s.supervisor.PendingSteers(id)
		out := make([]autoresearch.SteerInstruction, 0, len(items))
		for _, item := range items {
			out = append(out, autoresearch.SteerInstruction{ID: item.ID, Text: item.Text})
		}
		return out
	})
	engine.SetSteersApplied(func(id string, ids []string) {
		s.supervisor.MarkSteersApplied(id, req.SessionID, ids)
	})

	// Hook up Section 13 Meta-Search stagnation trigger
	engine.SetStagnationCallback(func(lID string, discards int, champion string) {
		s.onLoopStagnation(req.SessionID, req.HarnessID, lID, discards, champion)
	})

	// Run initial baseline
	_, _ = engine.InitializeBaseline(r.Context())

	s.autoresearchMu.Lock()
	s.activeAutoloops[loopID] = engine
	s.autoresearchMu.Unlock()

	s.ledger.AppendEvent(req.SessionID, "autoresearch_loop_started", map[string]any{
		"loop_id":         loopID,
		"harness_id":      req.HarnessID,
		"max_iterations":  req.MaxIterations,
		"reserved_usd":    loopReserveTotal,
		"price_fallbacks": priceFallbacks,
	})
	// I3: the loops table previously had no writer — persist the row so
	// sleep/wake/drain and restarts have restart-surviving truth.
	// Reservation books ride the row from birth (tenant + total).
	// Birth write carries the tenant explicitly (the carry in
	// persistLoopRow reads the row — which does not exist yet here).
	if arTenant != "" && loopReserveTotal > 0 {
		if err := s.ledger.SaveLoopState(ledger.LoopPersist{
			ID: loopID, SessionID: req.SessionID, HarnessID: req.HarnessID,
			Status: string(engine.State().Status), StepCount: 0,
			MaxSteps: req.MaxIterations, LastActivity: time.Now().UTC(),
			ReservedAmount: loopReserveTotal, ReservedTenant: arTenant,
			RequestID: req.RequestID,
		}); err != nil {
			// Birth row failed: unwind the reservation (no orphaned hold)
			// and refuse — a loop whose books cannot persist cannot run.
			_ = s.tenantMgr.ReleaseSpend(arTenant, loopReserveTotal)
			_ = s.sessionMgr.ReleaseSpend(req.SessionID, loopReserveTotal)
			http.Error(w, fmt.Sprintf("loop spend books failed: %v", err), http.StatusInternalServerError)
			return
		}
	}
	s.persistLoopRow(engine)

	s.idemFinishJSON(w, arIdem, http.StatusCreated, engine.State())
}

func loadOrCreatePQCKeypair(l *ledger.Ledger) (*mandates.RecipientKeypair, error) {
	path := strings.TrimSpace(os.Getenv("KUBONA_PQC_KEY_PATH"))
	if path == "" && l != nil {
		dbPath := strings.TrimSpace(l.DBPath())
		if dbPath != "" && dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file::memory:") {
			path = filepath.Join(filepath.Dir(dbPath), "pqc_recipient_key.bin")
		}
	}
	if path == "" {
		return mandates.GenerateRecipientKeypair()
	}
	if raw, err := os.ReadFile(path); err == nil {
		if kp, perr := mandates.ParseRecipientKeypair(raw); perr == nil {
			return kp, nil
		} else {
			return nil, fmt.Errorf("invalid persisted PQC keypair at %s: %w", path, perr)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	kp, err := mandates.GenerateRecipientKeypair()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pqc-key-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(kp.MarshalSeed()); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, err
	}
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return nil, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return nil, err
	}
	return kp, nil
}

func (s *Server) rehydrateAutoloops() {
	if s.ledger == nil || s.harnessReg == nil {
		return
	}
	rows, err := s.ledger.ListLoopStates()
	if err != nil {
		return
	}
	s.autoresearchMu.Lock()
	defer s.autoresearchMu.Unlock()
	for _, p := range rows {
		if p.HarnessID == "" {
			continue
		}
		if _, exists := s.activeAutoloops[p.ID]; exists {
			continue
		}
		h, err := s.harnessReg.Get(p.HarnessID)
		if err != nil {
			slog.Warn("[Kubona Core] skipping rehydrate of loop with unknown harness", "loop_id", p.ID, "harness_id", p.HarnessID)
			continue
		}
		engine := autoresearch.RehydrateLoopEngine(
			p.ID, p.SessionID, h, s.sandboxRunner, s.llmClient,
			autoresearch.LoopStatus(p.Status), p.StepCount, p.MaxSteps,
			p.LastActivity, p.Drain, p.ReservedAmount, p.ConsumedAmount, p.RequestID,
		)
		engine.SetMemoryStore(s.memoryStore)
		engine.SetSteerSource(func(id string) []autoresearch.SteerInstruction {
			items, _ := s.supervisor.PendingSteers(id)
			out := make([]autoresearch.SteerInstruction, 0, len(items))
			for _, item := range items {
				out = append(out, autoresearch.SteerInstruction{ID: item.ID, Text: item.Text})
			}
			return out
		})
		engine.SetSteersApplied(func(id string, ids []string) {
			s.supervisor.MarkSteersApplied(id, p.SessionID, ids)
		})
		// AG-17: a restart must not silently resume work the user turned off.
		// Rehydrate the engine so it stays visible, but force it paused and
		// persist that state; the user resumes explicitly after enabling.
		policy, _, pErr := s.loadAutonomyPolicyStrict(p.SessionID)
		if pErr != nil || policy.AgenticLocked || !policy.Agentic() {
			engine.Pause()
			s.persistLoopRow(engine)
		}
		s.activeAutoloops[p.ID] = engine
	}
}

func (s *Server) handleAutoresearchLoops(w http.ResponseWriter, r *http.Request) {
	scopeTenant := ""
	if hasNoCredentials(r) {
		if !s.singleTenantStore() {
			WriteAPIError(w, "unauthorized", "multi-lab store: log in or present the operator token to list autoresearch loops", nil)
			return
		}
	} else {
		tenant, ok := s.checkCallerAuth(w, r)
		if !ok {
			return
		}
		scopeTenant = tenant
	}
	sessionFilter := strings.TrimSpace(r.URL.Query().Get("session_id"))
	if sessionFilter != "" {
		if _, ok := s.authorizeKnownSession(w, r, sessionFilter); !ok {
			return
		}
	}
	s.autoresearchMu.RLock()
	engines := make([]*autoresearch.LoopEngine, 0, len(s.activeAutoloops))
	for _, engine := range s.activeAutoloops {
		engines = append(engines, engine)
	}
	s.autoresearchMu.RUnlock()

	out := make([]*autoresearch.LoopState, 0, len(engines))
	for _, engine := range engines {
		st := engine.State()
		if sessionFilter != "" && st.SessionID != sessionFilter {
			continue
		}
		if scopeTenant != "" {
			sess, err := s.sessionMgr.GetSession(st.SessionID)
			if err != nil || sess == nil || sess.TenantID != scopeTenant {
				continue
			}
		}
		out = append(out, st)
	}
	writeJSON(w, http.StatusOK, map[string]any{"loops": out})
}

// S3 loop-idle constants (Q3 decision): 10 min for autonomous loops
// (chat/tribunal sessions hold no harness, so sleeping them would be
// theater — loops only). Poll every 60 s.
const (
	loopIdleAfter  = 10 * time.Minute
	loopSweepEvery = 60 * time.Second
)

// persistLoopRow writes the engine's restart-surviving projection (S3: the
// loops table previously had no writer). Persist failures never fail the
// action — the in-memory engine is authoritative mid-flight; the row is
// reconciled on the next transition.
func (s *Server) persistLoopRow(engine *autoresearch.LoopEngine) {
	st := engine.State()
	// I3: spend books persist from the engine telemetry (reserved +
	// consumed mirrors); reserved_tenant lives row-side only (engines
	// never learn tenants), so carry it across the upsert. Admission
	// sets it at birth; every later persist must not wipe it.
	var tenant string
	_ = s.ledger.DB().QueryRow(`SELECT reserved_tenant FROM loops WHERE id = ?`, st.ID).Scan(&tenant)
	if err := s.ledger.SaveLoopState(ledger.LoopPersist{
		ID: st.ID, SessionID: st.SessionID, HarnessID: st.HarnessID,
		Status: string(st.Status), StepCount: st.CurrentIteration,
		MaxSteps: st.MaxIterations, LastActivity: st.LastActivity,
		Drain: st.Drained, ReservedAmount: st.ReservedAmount,
		ReservedTenant: tenant, ConsumedAmount: st.ConsumedAmount,
		RequestID: engine.AdmissionRequestID(),
	}); err != nil {
		// W2.10: loud, timestamped, and audited — the old bare println
		// vanished into scrollback while DB and memory diverged.
		slog.Error("[Kubona Core] loop persist failed; memory/DB diverged", "loop_id", st.ID, "error", err)
		_ = s.ledger.AppendEvent(st.SessionID, "loop_persist_failed", map[string]any{
			"loop_id": st.ID, "error": err.Error(),
		})
	}
}

// recordLoopSpend prices one measured loop LLM call and draws it
// against the loop's reservation (I3). Local models cost nothing;
// measured tokens on an unpriced model pause the loop (fail-closed —
// spend that cannot be accounted cannot continue). Successful metered
// calls always carry usage (the client refuses blind spend), so a zero
// measurement here is genuine, not missing data.
func (s *Server) recordLoopSpend(loopID, role string, promptTokens, completionTokens int) (float64, error) {
	prov, model, err := s.llmSettings.GetModelForRole(role)
	if err != nil {
		return 0, fmt.Errorf("cannot price role %q: %w", role, err)
	}
	if llm.IsLocalProvider(prov) {
		return 0, nil
	}
	cost, ok := llm.EstimateCostUSD(prov, model, promptTokens, completionTokens)
	if !ok {
		return 0, fmt.Errorf("unpriced model %q: measured spend unaccountable, pausing", model)
	}
	if err := s.ledger.AddLoopConsumed(loopID, cost); err != nil {
		return 0, err
	}
	return cost, nil
}

// releaseLoopSpend returns a loop's unspent reservation (I3): claim the
// row once (kill racing completion releases exactly once), unwind tenant
// AND session books, seal the audit event. Idempotent — already-released
// loops are a no-op receipt. Returns false only on ledger failure (the
// reservation may still be held — callers must NOT park the loop then).
// Stuck money stays visible in the tenant book, recoverable via refund.
func (s *Server) releaseLoopSpend(loopID, cause string) bool {
	st, err := s.ledger.GetLoopState(loopID)
	if err != nil {
		slog.Error("[Kubona Core] loop spend release failed", "loop_id", loopID, "error", err)
		return false
	}
	sessionID := ""
	if st != nil {
		sessionID = st.SessionID
	}
	tenant, refund, ok, err := s.ledger.ClaimLoopSpend(loopID)
	if err != nil {
		slog.Error("[Kubona Core] loop spend release failed", "loop_id", loopID, "error", err)
		return false
	}
	if !ok {
		return true
	}
	// I3: clear the engine mirrors so the next persist cannot resurrect
	// the reservation from State (released twice = double refund).
	s.autoresearchMu.RLock()
	engine, present := s.activeAutoloops[loopID]
	s.autoresearchMu.RUnlock()
	if present {
		engine.ClearSpendReservation()
	}
	if tenant != "" && refund > 0 {
		if rerr := s.tenantMgr.ReleaseSpend(tenant, refund); rerr != nil {
			slog.Error("[Kubona Core] loop spend tenant release failed", "loop_id", loopID, "error", rerr)
		}
	}
	if sessionID != "" && refund > 0 {
		if rerr := s.sessionMgr.ReleaseSpend(sessionID, refund); rerr != nil {
			slog.Error("[Kubona Core] loop spend session release failed", "loop_id", loopID, "error", rerr)
		}
	}
	if _, err := s.ledger.AppendEventWithSpool(sessionID, "loop_spend_released", map[string]any{
		"loop_id": loopID, "tenant_id": tenant, "amount_usd": refund, "cause": cause,
	}); err != nil {
		slog.Error("[Kubona Core] loop spend release event lost (ledger and spool failed)", "loop_id", loopID, "error", err)
	}
	return true
}

// rereserveLoopSpend funds a waking (previously slept) loop for its
// remaining iterations. Refuses when the ceiling cannot cover — wake is
// admission, not a right (the caller re-sleeps on refusal). Paused-only
// loops never released, so they never reach here.
func (s *Server) rereserveLoopSpend(engine *autoresearch.LoopEngine) error {
	st := engine.State()
	remaining := st.MaxIterations - st.CurrentIteration
	if remaining <= 0 {
		return nil
	}
	sess, err := s.sessionMgr.GetSession(st.SessionID)
	if err != nil {
		return fmt.Errorf("wake needs a live session to bill: %w", err)
	}
	perIter, _ /* no fallbacks by construction: unknown models refuse */, err := llm.LoopIterationBound(s.llmSettings, []string{"coder", "critic"})
	if err != nil {
		return fmt.Errorf("wake re-reserve refused: %w", err)
	}
	total := perIter * float64(remaining)
	if total <= 0 {
		return nil
	}
	if err := s.tenantMgr.ReserveSpend(sess.TenantID, total); err != nil {
		return fmt.Errorf("wake re-reserve $%.4f refused: %w", total, err)
	}
	if err := s.sessionMgr.ReserveSpend(st.SessionID, total); err != nil {
		_ = s.tenantMgr.ReleaseSpend(sess.TenantID, total)
		return fmt.Errorf("wake re-reserve $%.4f refused: %w", total, err)
	}
	engine.SetSpendReservation(total)
	if err := s.ledger.SaveLoopState(ledger.LoopPersist{
		ID: st.ID, SessionID: st.SessionID, HarnessID: st.HarnessID,
		Status: string(st.Status), StepCount: st.CurrentIteration,
		MaxSteps: st.MaxIterations, LastActivity: st.LastActivity,
		Drain: st.Drained, ReservedAmount: total, ReservedTenant: sess.TenantID,
	}); err != nil {
		engine.ClearSpendReservation()
		_ = s.tenantMgr.ReleaseSpend(sess.TenantID, total)
		_ = s.sessionMgr.ReleaseSpend(st.SessionID, total)
		return fmt.Errorf("wake spend books failed: %w", err)
	}
	return nil
}

// SweepIdleLoops sleeps engines past the idle threshold (S3). Only
// running/paused engines with recent-activity older than idleAfter;
// drained, terminal, and already-sleeping loops are untouched. Returns
// slept loop IDs.
func (s *Server) SweepIdleLoops(now time.Time, idleAfter time.Duration) []string {
	var slept []string
	s.autoresearchMu.RLock()
	engines := make([]*autoresearch.LoopEngine, 0, len(s.activeAutoloops))
	for _, e := range s.activeAutoloops {
		engines = append(engines, e)
	}
	s.autoresearchMu.RUnlock()
	for _, e := range engines {
		st := e.State()
		if st.Status != autoresearch.StatusRunning && st.Status != autoresearch.StatusPaused {
			continue
		}
		if e.Drained() {
			continue
		}
		// W2.10: zero activity means idle-since-start (StartedAt), not
		// exempt — the old IsZero skip leaked never-stepped loops forever.
		last := e.LastActivity()
		if last.IsZero() {
			last = st.StartedAt
		}
		if last.IsZero() || now.Sub(last) < idleAfter {
			continue
		}
		// I3: sleep releases the reservation first (money never parks
		// unreachable — this reverses the W2.10 skip, which would have
		// frozen sleep for every funded loop now that reservations are
		// real). A failed release refuses the sleep loudly instead.
		if !s.releaseLoopSpend(st.ID, "sleep") {
			s.ledger.AppendEvent(st.SessionID, "autoresearch_loop_sleep_refused", map[string]any{
				"loop_id": st.ID, "reason": "spend release failed",
			})
			continue
		}
		e.Sleep()
		s.persistLoopRow(e)
		s.ledger.AppendEvent(st.SessionID, "autoresearch_loop_slept", map[string]any{
			"loop_id": st.ID, "reason": "idle sweeper",
		})
		slept = append(slept, st.ID)
	}
	return slept
}

// StartLoopSweeper runs the idle sweeper until stop closes (S3). One
// sweeper per daemon (single-writer flock ⇒ one daemon per state dir).
func (s *Server) StartLoopSweeper(stop <-chan struct{}) {
	t := time.NewTicker(loopSweepEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			s.SweepIdleLoops(time.Now().UTC(), loopIdleAfter)
		}
	}
}

func (s *Server) handleAutoresearchLoopAction(w http.ResponseWriter, r *http.Request) {

	path := strings.TrimPrefix(r.URL.Path, "/api/autoresearch/loops/")
	parts := strings.Split(path, "/")
	loopID := parts[0]

	s.autoresearchMu.RLock()
	engine, exists := s.activeAutoloops[loopID]
	s.autoresearchMu.RUnlock()

	if !exists {
		http.Error(w, fmt.Sprintf("autoresearch loop '%s' not found", loopID), http.StatusNotFound)
		return
	}

	sess, _ := s.sessionMgr.GetSession(engine.State().SessionID)
	if sess == nil {
		var reservedTenant string
		_ = s.ledger.DB().QueryRow(`SELECT reserved_tenant FROM loops WHERE id = ?`, loopID).Scan(&reservedTenant)
		if reservedTenant != "" {
			sess = &session.Session{ID: engine.State().SessionID, TenantID: reservedTenant}
		}
	}
	if sess == nil {
		// A-02: an unresolvable loop owner is operator-only in multi-lab;
		// the zero-login single-lab flow keeps working.
		if !s.singleTenantStore() {
			callerTenant, _, code := s.checkAuth(r)
			if code != http.StatusOK || callerTenant != "" {
				WriteAPIError(w, "forbidden", "loop owner is unresolved: operator authority required", nil)
				return
			}
		}
	} else if !s.authorizeSessionRead(w, r, sess) {
		return
	}

	if len(parts) == 1 || parts[1] == "" {
		writeJSON(w, http.StatusOK, engine.State())
		return
	}

	action := parts[1]
	// AG-17: resume/wake/step are agentic transitions. Pause/stop/steer stay
	// available so a human can always interrupt or redirect.
	switch action {
	case "step", "resume", "wake":
		if !s.requireAgentic(w, engine.State().SessionID) {
			return
		}
	}
	switch action {
	case "step":
		rec, err := engine.Step(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.persistLoopRow(engine)
		// I3: terminal steps settle the books (kill racing completion
		// releases exactly once via the claim).
		if st := engine.State().Status; st == autoresearch.StatusCompleted || st == autoresearch.StatusAborted {
			s.releaseLoopSpend(loopID, "end")
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"step":  rec,
			"state": engine.State(),
		})
	case "steer":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "steering is POST-only", nil)
			return
		}
		st := engine.State()
		if st.Status != autoresearch.StatusRunning {
			WriteAPIError(w, "loop_not_running", fmt.Sprintf("loop is %s: steering applies only to a running run", st.Status), nil)
			return
		}
		var req struct {
			Text string `json:"text"`
		}
		if derr := decodeStrict(r, &req); derr != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid steer request: %v", derr), nil)
			return
		}
		steer, serr := s.supervisor.QueueSteer(loopID, st.SessionID, req.Text)
		if serr != nil {
			WriteAPIError(w, "bad_request", serr.Error(), nil)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "steer": steer})
		return
	case "pause":
		engine.Pause()
		s.persistLoopRow(engine)
		writeJSON(w, http.StatusOK, engine.State())
	case "resume":
		engine.Resume()
		s.persistLoopRow(engine)
		writeJSON(w, http.StatusOK, engine.State())
	case "stop":
		engine.Abort()
		s.persistLoopRow(engine)
		// I3: stopping settles the books (unspent reservation returns).
		s.releaseLoopSpend(loopID, "end")
		writeJSON(w, http.StatusOK, engine.State())
	case "sleep":
		// S3: explicit sleep — release the harness, keep history; wake
		// (resume) continues the same session. Terminal states refuse:
		// sleeping a finished loop rewrites history.
		st := engine.State().Status
		if st != autoresearch.StatusRunning && st != autoresearch.StatusPaused {
			http.Error(w, fmt.Sprintf("loop is %s: only running/paused loops sleep", st), http.StatusConflict)
			return
		}
		// I3: sleep releases the reservation FIRST (money never parks
		// unreachable — this reverses the W2.10 skip, which would have
		// frozen sleep for every funded loop). A failed release refuses
		// the sleep loudly instead. Wake re-reserves.
		if !s.releaseLoopSpend(loopID, "sleep") {
			s.ledger.AppendEvent(engine.State().SessionID, "autoresearch_loop_sleep_refused", map[string]any{
				"loop_id": loopID, "reason": "spend release failed",
			})
			http.Error(w, "sleep refused: loop spend could not be released", http.StatusInternalServerError)
			return
		}
		engine.Sleep()
		s.persistLoopRow(engine)
		s.ledger.AppendEvent(engine.State().SessionID, "autoresearch_loop_slept", map[string]any{
			"loop_id": loopID,
		})
		writeJSON(w, http.StatusOK, engine.State())
	case "wake":
		// S1-keyed (slow rail): a retried wake resumes once, never forks a
		// second loop. Wake only applies to sleeping/paused/stagnant loops.
		var wreq struct {
			RequestID string `json:"request_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&wreq)
		widem, wref := s.idemBegin(engine.State().SessionID, wreq.RequestID, map[string]any{
			"loop_id": loopID, "action": "wake",
		}, idemRailSlow)
		if wref != nil {
			wref.write(w)
			return
		}
		if widem.replay {
			s.idemReplay(w, widem)
			return
		}
		st := engine.State().Status
		if st != autoresearch.StatusSleeping && st != autoresearch.StatusPaused && st != autoresearch.StatusStagnant {
			s.idemFinishError(w, widem, http.StatusConflict, fmt.Sprintf("loop is %s: only sleeping/paused/stagnant loops wake", st))
			return
		}
		engine.Resume()
		// I3: sleeping loops released on sleep — waking re-reserves the
		// remaining estimate (refuses when the ceiling cannot cover, and
		// re-sleeps so no unfunded loop runs; paused/stagnant loops never
		// released, nothing to top up).
		if st == autoresearch.StatusSleeping {
			if werr := s.rereserveLoopSpend(engine); werr != nil {
				engine.Sleep()
				s.persistLoopRow(engine)
				s.idemFinishError(w, widem, http.StatusForbidden, werr.Error())
				return
			}
		}
		s.persistLoopRow(engine)
		s.ledger.AppendEvent(engine.State().SessionID, "autoresearch_loop_woken", map[string]any{
			"loop_id": loopID,
		})
		s.idemFinishJSON(w, widem, http.StatusOK, engine.State())
	case "drain":
		// S3: drain latch — no new Steps while a stop is arranged.
		var dreq struct {
			Drain *bool `json:"drain"`
		}
		if err := json.NewDecoder(r.Body).Decode(&dreq); err != nil || dreq.Drain == nil {
			http.Error(w, "drain requires {\"drain\": true|false}", http.StatusBadRequest)
			return
		}
		engine.SetDrained(*dreq.Drain)
		s.persistLoopRow(engine)
		s.ledger.AppendEvent(engine.State().SessionID, "autoresearch_loop_drain", map[string]any{
			"loop_id": loopID, "drain": *dreq.Drain,
		})
		writeJSON(w, http.StatusOK, engine.State())
	default:
		http.Error(w, fmt.Sprintf("unknown action '%s'", action), http.StatusBadRequest)
	}
}

func (s *Server) metasearchLoopTenant(loopID string) string {
	loopID = strings.TrimSpace(loopID)
	if loopID == "" {
		return ""
	}
	var sessionID string
	s.autoresearchMu.RLock()
	if eng, ok := s.activeAutoloops[loopID]; ok && eng != nil {
		sessionID = eng.State().SessionID
	}
	s.autoresearchMu.RUnlock()
	if sessionID == "" && s.ledger != nil {
		if row, err := s.ledger.GetLoopState(loopID); err == nil && row != nil {
			sessionID = row.SessionID
		}
	}
	if sessionID == "" || s.sessionMgr == nil {
		return ""
	}
	if sess, err := s.sessionMgr.GetSession(sessionID); err == nil && sess != nil {
		return sess.TenantID
	}
	return ""
}

// metasearchProposalOwner resolves a proposal's lab: the owner persisted at
// creation wins; the loop row is only a legacy fallback. Empty means
// unresolved (pruned loop / pre-owner row) and is operator-only.
func (s *Server) metasearchProposalOwner(prop *metasearch.MetaProposal) string {
	if prop == nil {
		return ""
	}
	if prop.TenantID != "" {
		return prop.TenantID
	}
	return s.metasearchLoopTenant(prop.LoopID)
}

// authorizeMetasearchProposal binds approve/reject/apply to the proposal's
// lab. Fail-closed (A-02): an unresolved owner is operator-only, and a
// non-OK caller auth is refused instead of passed through.
func (s *Server) authorizeMetasearchProposal(w http.ResponseWriter, r *http.Request, proposalID string) bool {
	callerTenant, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		WriteAPIError(w, "unauthorized", "metasearch proposal actions require a session or the operator token", nil)
		return false
	}
	if callerTenant == "" {
		return true // operator bearer
	}
	prop, err := s.metaSearchEngine.GetProposal(proposalID)
	if err != nil || prop == nil {
		// The action itself reports 404; nothing is disclosed here.
		return true
	}
	owner := s.metasearchProposalOwner(prop)
	if owner == "" || owner != callerTenant {
		WriteAPIError(w, "forbidden", "cross-tenant metasearch proposal refused", nil)
		return false
	}
	return true
}

func (s *Server) handleMetasearchProposals(w http.ResponseWriter, r *http.Request) {
	all := s.metaSearchEngine.ListProposals()
	if s.singleTenantStore() {
		writeJSON(w, http.StatusOK, map[string]any{"proposals": all})
		return
	}
	callerTenant, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		WriteAPIError(w, "unauthorized", "multi-lab store: log in or present the operator token to list metasearch proposals", nil)
		return
	}
	if callerTenant == "" {
		writeJSON(w, http.StatusOK, map[string]any{"proposals": all})
		return
	}
	filtered := make([]*metasearch.MetaProposal, 0, len(all))
	for _, prop := range all {
		// Ownerless rows are operator-only: a lab never sees a proposal
		// whose owner cannot be proven.
		if s.metasearchProposalOwner(prop) == callerTenant {
			filtered = append(filtered, prop)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"proposals": filtered})
}

func (s *Server) handleMetasearchApprove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ProposalID string `json:"proposal_id"`
		Signer     string `json:"signer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if !s.authorizeMetasearchProposal(w, r, req.ProposalID) {
		return
	}
	if req.Signer == "" {
		req.Signer = "human-quantum-reviewer"
	}
	if err := s.metaSearchEngine.ApproveProposal(req.ProposalID, req.Signer); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	prop, _ := s.metaSearchEngine.GetProposal(req.ProposalID)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "proposal": prop})
}

func (s *Server) handleMetasearchReject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ProposalID string `json:"proposal_id"`
		Signer     string `json:"signer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if !s.authorizeMetasearchProposal(w, r, req.ProposalID) {
		return
	}
	if req.Signer == "" {
		req.Signer = "human-quantum-reviewer"
	}
	if err := s.metaSearchEngine.RejectProposal(req.ProposalID, req.Signer); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	prop, _ := s.metaSearchEngine.GetProposal(req.ProposalID)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "proposal": prop})
}

func (s *Server) handleMetasearchApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// S2: applying resumes loop work — blocked with other new work.
	if s.refuseIfDiskBlocked(w) {
		return
	}
	var req struct {
		ProposalID string `json:"proposal_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if !s.authorizeMetasearchProposal(w, r, req.ProposalID) {
		return
	}
	msg, err := s.metaSearchEngine.ApplyProposal(req.ProposalID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// W2.1: fail-closed nil guard — ApplyProposal succeeded, so the
	// proposal must still resolve; a nil return here (store race, evicted
	// row) refuses with 400 instead of dereferencing prop.LoopID below.
	prop, gerr := s.metaSearchEngine.GetProposal(req.ProposalID)
	if gerr != nil || prop == nil {
		http.Error(w, "proposal vanished after apply: refusing to resume unknown loop", http.StatusBadRequest)
		return
	}

	// K4: the application record lands in the ledger (who/when/which) —
	// Apply itself writes no files by design (see ApplyProposal).
	s.ledger.AppendEvent("global", "metasearch_applied", map[string]any{
		"proposal_id": prop.ID, "loop_id": prop.LoopID,
		"harness_id": prop.HarnessID, "approved_by": prop.ApprovedBy,
	})

	// If corresponding loop was stagnant, resume it!
	s.autoresearchMu.RLock()
	if loop, ok := s.activeAutoloops[prop.LoopID]; ok {
		loop.Resume()
	}
	s.autoresearchMu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": msg, "proposal": prop})
}

func (s *Server) handlePQCPublicKey(w http.ResponseWriter, r *http.Request) {
	if s.pqcKeypair == nil {
		s.pqcKeypair, _ = mandates.GenerateRecipientKeypair()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"fingerprint":           s.pqcKeypair.Fingerprint(),
		"encapsulation_key_hex": hex.EncodeToString(s.pqcKeypair.EncapsulationKey.Bytes()),
		"algorithm":             "ML-KEM-768",
		"standard":              "NIST FIPS 203",
	})
}

func (s *Server) handlePQCVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var hybrid mandates.HybridSpendMandate
	if err := json.NewDecoder(r.Body).Decode(&hybrid); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if s.pqcKeypair == nil {
		s.pqcKeypair, _ = mandates.GenerateRecipientKeypair()
	}

	mandate, err := s.pqcKeypair.DecapsulateAndVerify(&hybrid, "", "", 0)
	if err != nil {
		// W0.12: uniform external refusal (decap/decrypt/hex failures are
		// indistinguishable outside; detail goes to the server log, not
		// the wire — no oracle, still debuggable).
		slog.Warn("[Kubona Core] PQC mandate rejected", "error", err)
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"error": "hybrid mandate rejected",
		})
		return
	}

	// Bind the decapsulated mandate to its own fields (no wildcard
	// expectations) and clamp against the lab tenant ceiling.
	if err := mandate.Verify(mandate.TenantID, mandate.JobHash, mandate.MaxBudgetUSD); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"error": err.Error(),
		})
		return
	}

	// AP2 Spend Ceiling Clamping against the lab tenant (see above).
	if err := s.tenantMgr.CheckSpend(mandate.TenantID, mandate.MaxBudgetUSD); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"error": err.Error(),
		})
		return
	}

	// W0.12 key→tenant binding (same rule as the client path): the inner
	// signature must come from the tenant's current admin key.
	plab, err := s.tenantMgr.GetTenant(mandate.TenantID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"error": err.Error(),
		})
		return
	}
	if plab.AdminPubkeyHex == "" || !strings.EqualFold(plab.AdminPubkeyHex, mandate.PublicKeyHex) {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"error": "mandate key is not the tenant admin key: self-signed spend refused",
		})
		return
	}

	pqcRec, rerr := s.ledger.AppendExternalEvent(mandate.TenantID, "mandate_verified_pqc_mlkem768", map[string]any{
		"tenant_id":             mandate.TenantID,
		"job_hash":              mandate.JobHash,
		"public_key_hex":        mandate.PublicKeyHex,
		"recipient_fingerprint": hybrid.RecipientFingerprint,
		"algorithm":             "ML-KEM-768+AES-GCM+Ed25519",
		"max_budget_usd":        mandate.MaxBudgetUSD,
		"expiry_timestamp":      mandate.ExpiryTimestamp.UTC().Format(time.RFC3339),
	}, mandate.PublicKeyHex, mandate.SignatureHex)
	if rerr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"error": rerr.Error(),
		})
		return
	}
	// R2b: same obligation seam as the classical path (receipt-scoped).
	// The PQC path admits admin keys only, so ownership is admin-side.
	if oerr := s.openMandateObligation(mandate.TenantID, "admin:"+mandate.PublicKeyHex, pqcRec.EntryHash); oerr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"error": oerr.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"valid":                 true,
		"tenant_id":             mandate.TenantID,
		"job_hash":              mandate.JobHash,
		"pqc_verified":          true,
		"receipt":               pqcRec.EntryHash,
		"recipient_fingerprint": hybrid.RecipientFingerprint,
	})
}

func (s *Server) handleQIRCompile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		QASM string `json:"qasm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// R8: compiling nothing is a client error, not an empty summary.
	// Analyze is total by construction — without this guard an empty
	// submission would come back looking like a result.
	if strings.TrimSpace(req.QASM) == "" {
		http.Error(w, "qasm is required: empty input compiles to nothing", http.StatusBadRequest)
		return
	}

	if s.qirCompiler == nil {
		s.qirCompiler = qir.NewCompiler()
	}

	summary, err := s.qirCompiler.Analyze(req.QASM)
	// Defensive refuse branch, kept deliberately (see SubmitJob): Analyze
	// is total today, so this never fires — but a future fallible Analyze
	// must refuse here, not summarize. Do not delete as "dead code".
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}

	writeJSON(w, http.StatusOK, summary)
}

// cachedH2FCIAnchor is a labeled reference value, NOT a computed result. It may
// be returned alongside an explicit failure so clients can still display the
// classical baseline — it must never be presented with success:true.
const cachedH2FCIAnchor = -1.13727

// writeBridgeUnavailable is the single fail-closed envelope for quantum-bridge
// outages (quantum-advantage-realism policy: never silently return a canned
// number as a measurement). Callers pass the computation name; the response is
// HTTP 503 with success:false and result_computed:false plus the labeled
// cached anchor for reference only.
func writeBridgeUnavailable(w http.ResponseWriter, computation, detail string) {
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{
		"success":         false,
		"result_computed": false,
		"computation":     computation,
		"error_message":   "quantum bridge unavailable: no " + computation + " computation performed. " + detail,
		"backend":         "classical-fallback: bridge unavailable — cached anchor below is a reference value, not a computed result",
		"classical_anchor": map[string]any{
			"method":             "PySCF STO-3G FCI (cached)",
			"fci_energy_hartree": cachedH2FCIAnchor,
		},
	})
}

// runDirectComputeJob turns a formerly synchronous bridge proxy into a
// ledger-bound job and waits for its terminal result. The wait is bounded;
// a timeout returns the live job id instead of pretending a result exists.
func (s *Server) runDirectComputeJob(w http.ResponseWriter, r *http.Request,
	sessionID, jobType string, params map[string]any) (*jobs.Job, bool) {
	if sessionID == "" {
		WriteAPIError(w, "bad_request", "session_id is required: results are spend-attributed and ledger-bound", nil)
		return nil, false
	}
	sess, err := s.sessionMgr.GetSession(sessionID)
	if err != nil {
		WriteAPIError(w, "not_found", fmt.Sprintf("session %s not found", sessionID), nil)
		return nil, false
	}
	if !s.authorizeSessionRead(w, r, sess) {
		return nil, false
	}
	s.jobRunner.Start()
	job, err := s.jobRunner.SubmitJob(sessionID, jobType, params)
	if err != nil {
		code, _ := classifyJobSubmitError(err)
		WriteAPIError(w, code, err.Error(), nil)
		return nil, false
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		current, getErr := s.jobRunner.GetJob(job.ID)
		if getErr != nil {
			WriteAPIError(w, "job_unreadable", getErr.Error(), map[string]any{"job_id": job.ID})
			return job, false
		}
		if current != nil && (current.Status == pb.JobStatus_JOB_STATUS_COMPLETED ||
			current.Status == pb.JobStatus_JOB_STATUS_FAILED ||
			current.Status == pb.JobStatus_JOB_STATUS_CANCELLED) {
			return current, true
		}
		if time.Now().After(deadline) {
			writeJSON(w, http.StatusAccepted, map[string]any{
				"success": false, "result_computed": false, "job_id": job.ID,
				"status": "running", "error_message": "computation still running; poll /api/jobs/" + job.ID,
			})
			return job, false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *Server) handleKrylovSolve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		SessionID         string  `json:"session_id"`
		Molecule          string  `json:"molecule"`
		BondDistance      float64 `json:"bond_distance"`
		SubspaceDimension int     `json:"subspace_dimension"`
		TimeStep          float64 `json:"time_step"`
		Shots             int     `json:"shots"`
		MaxCostUSD        float64 `json:"max_cost_usd"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if req.Molecule == "" {
		req.Molecule = "H2"
	}
	if req.BondDistance <= 0 {
		req.BondDistance = 0.7414
	}
	if req.SubspaceDimension <= 0 {
		req.SubspaceDimension = 4
	}
	if req.TimeStep <= 0 {
		req.TimeStep = 0.2
	}
	if req.Shots <= 0 {
		req.Shots = 1024
	}

	if req.MaxCostUSD <= 0 {
		req.MaxCostUSD = 1.0
	}
	job, terminal := s.runDirectComputeJob(w, r, req.SessionID, "krylov_json", map[string]any{
		"kind": "krylov", "molecule": req.Molecule, "bond_distance": req.BondDistance,
		"subspace_dimension": req.SubspaceDimension, "time_step": req.TimeStep,
		"shots": req.Shots, "max_cost_usd": req.MaxCostUSD,
	})
	if job == nil || !terminal {
		return
	}
	if job.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		writeBridgeUnavailable(w, "krylov_solve", "ledger-bound Krylov job failed: "+string(job.ResultJSON))
		return
	}
	var result map[string]any
	if err := json.Unmarshal(job.ResultJSON, &result); err != nil {
		writeBridgeUnavailable(w, "krylov_solve", "Krylov job result unreadable")
		return
	}
	result["job_id"] = job.ID
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleMitigationApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		SessionID    string    `json:"session_id"`
		QASM         string    `json:"qasm"`
		Method       string    `json:"method"`
		ScaleFactors []float64 `json:"scale_factors"`
		Shots        int       `json:"shots"`
		MaxCostUSD   float64   `json:"max_cost_usd"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if req.Method == "" {
		req.Method = "ZNE"
	}
	if len(req.ScaleFactors) == 0 {
		req.ScaleFactors = []float64{1.0, 1.5, 2.0}
	}
	if req.Shots <= 0 {
		req.Shots = 1024
	}

	if req.MaxCostUSD <= 0 {
		req.MaxCostUSD = 1.0
	}
	job, terminal := s.runDirectComputeJob(w, r, req.SessionID, "mitigate_json", map[string]any{
		"kind": "mitigate", "qasm": req.QASM, "method": req.Method,
		"scale_factors": req.ScaleFactors, "shots": req.Shots,
		"max_cost_usd": req.MaxCostUSD,
	})
	if job == nil || !terminal {
		return
	}
	if job.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		writeBridgeUnavailable(w, "mitigation_apply", "ledger-bound mitigation job failed: "+string(job.ResultJSON))
		return
	}
	var result map[string]any
	if err := json.Unmarshal(job.ResultJSON, &result); err != nil {
		writeBridgeUnavailable(w, "mitigation_apply", "mitigation job result unreadable")
		return
	}
	result["job_id"] = job.ID
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handlePaymentSettle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Receipt cost.PaymentReceipt `json:"receipt"`
		Network string              `json:"network"`
		// S1: optional content-bound idempotency key (see handleJobs).
		// Same (scope, request_id, content) replays the stored receipt;
		// same ID with different content 409s. Empty = current behavior.
		RequestID string `json:"request_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// S1: claim-or-replay before SettlePayment (settlement mints the
	// ledger receipt below — a retried POST must not settle twice).
	// The rail is session-keyed, so settlements scope under the shared
	// payment-settlement scope const (never a copied literal).
	idem, iref := s.idemBegin(idemScopePaymentSettle, req.RequestID, map[string]any{
		"challenge_id": req.Receipt.ChallengeID, "token": req.Receipt.Token,
		"amount": req.Receipt.Amount, "payer": req.Receipt.PayerPubHex,
		"signature": req.Receipt.Signature, "timestamp": req.Receipt.Timestamp,
		"network": req.Network,
	}, idemRailJob)
	if iref != nil {
		iref.write(w)
		return
	}
	if idem.replay {
		s.idemReplay(w, idem)
		return
	}

	pm := s.a2aServer.PaymentManager()
	settlement, err := pm.SettlePayment(&req.Receipt, req.Network)
	if err != nil {
		// Failure envelope unchanged (200 + settled:false): sealed
		// byte-identical when a key is present, served live otherwise.
		raw, merr := json.Marshal(map[string]any{
			"settled": false,
			"error":   err.Error(),
		})
		if merr == nil && idem.active {
			_, _ = s.ledger.IdemComplete(idem.sessionID, idem.requestID, http.StatusOK, "json", string(raw))
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"settled": false,
			"error":   err.Error(),
		})
		return
	}

	s.ledger.AppendExternalEvent("payment-settlement", "x402_payment_settled", map[string]any{
		"challenge_id": req.Receipt.ChallengeID,
		"reference":    settlement.Reference,
		"simulated":    settlement.Simulated,
		"network":      settlement.Network,
		"token":        req.Receipt.Token,
		"amount":       req.Receipt.Amount,
		"payer":        req.Receipt.PayerPubHex,
	}, req.Receipt.PayerPubHex, req.Receipt.Signature)

	s.idemFinishJSON(w, idem, http.StatusOK, map[string]any{
		"settled":   settlement.Settled,
		"simulated": settlement.Simulated,
		"reference": settlement.Reference,
		"network":   settlement.Network,
	})
}

func (s *Server) handleHFSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	library := r.URL.Query().Get("library")
	limitStr := r.URL.Query().Get("limit")
	limit := 15
	if limitStr != "" {
		fmt.Sscanf(limitStr, "%d", &limit)
	}
	if limit <= 0 {
		limit = 15
	}
	if limit > 50 {
		limit = 50
	}

	if s.hfClient == nil {
		s.hfClient = hf.NewHubClientWithDB("", s.ledger.DB())
	}

	models, err := s.hfClient.SearchModels(r.Context(), q, library, limit)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "models": []any{}, "error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"models": models,
	})
}

func (s *Server) handleHFModelDetails(w http.ResponseWriter, r *http.Request) {
	repoID := strings.TrimPrefix(r.URL.Path, "/api/hf/models/")
	if repoID == "" {
		http.Error(w, "missing repo_id", http.StatusBadRequest)
		return
	}

	if s.hfClient == nil {
		s.hfClient = hf.NewHubClientWithDB("", s.ledger.DB())
	}

	model, err := s.hfClient.GetModelDetails(r.Context(), repoID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"model": model,
	})
}

func (s *Server) handleHFDownload(w http.ResponseWriter, r *http.Request) {
	if s.refuseIfDiskBlocked(w) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		RepoID    string `json:"repo_id"`
		Filename  string `json:"filename"`
		SizeBytes *int64 `json:"size_bytes"`
		Confirmed bool   `json:"confirmed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// Edge validation: the hub client would refuse these with the same
	// message, but as a 500. Missing fields are a 400 by contract.
	if req.RepoID == "" || req.Filename == "" {
		WriteAPIError(w, "bad_request", "repo_id and filename are required", nil)
		return
	}

	// T-11: size-confirmation gate (server half). The console confirms
	// over-threshold fetches in a dialog; the server enforces the same
	// bound so a raw POST cannot skip it. Unknown sizes (nil) proceed —
	// the stream still finalizes .part only on success, so a surprise
	// giant can waste bandwidth but never masquerade as a weight file.
	const hfDownloadConfirmBytes = int64(100 * 1024 * 1024)
	if req.SizeBytes != nil && *req.SizeBytes >= hfDownloadConfirmBytes && !req.Confirmed {
		WriteAPIError(w, "bad_request", fmt.Sprintf("fetch is %.2f GB — resend with confirmed:true", float64(*req.SizeBytes)/float64(1024*1024*1024)), nil)
		return
	}

	if s.hfClient == nil {
		s.hfClient = hf.NewHubClientWithDB("", s.ledger.DB())
	}

	task, err := s.hfClient.StartDownload(req.RepoID, req.Filename)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	s.ledger.AppendEvent("global", "hf_download_started", map[string]any{
		"task_id":  task.TaskID,
		"repo_id":  req.RepoID,
		"filename": req.Filename,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"task": task,
	})
}

func (s *Server) handleHFDownloads(w http.ResponseWriter, r *http.Request) {
	if s.hfClient == nil {
		s.hfClient = hf.NewHubClientWithDB("", s.ledger.DB())
	}

	downloads := s.hfClient.ListDownloads()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"downloads": downloads,
	})
}

func (s *Server) handleHFDownloadAction(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/hf/downloads/")
	if strings.HasSuffix(path, "/activate") {
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "activate is POST-only", nil)
			return
		}
		taskID := strings.TrimSuffix(path, "/activate")
		if s.hfClient == nil {
			s.hfClient = hf.NewHubClientWithDB("", s.ledger.DB())
		}
		task, err := s.hfClient.GetDownload(taskID)
		if err != nil {
			WriteAPIError(w, "not_found", err.Error(), nil)
			return
		}
		if task.Status != "completed" || strings.TrimSpace(task.LocalPath) == "" {
			WriteAPIError(w, "bad_request", "only a completed download can be activated", nil)
			return
		}
		runtimeURL := strings.TrimRight(strings.TrimSpace(os.Getenv("KUBONA_LOCAL_RUNTIME_URL")), "/")
		if runtimeURL == "" {
			WriteAPIError(w, "runtime_not_configured", "set KUBONA_LOCAL_RUNTIME_URL to an Ollama/llama.cpp runtime before activating a model", nil)
			return
		}
		payload, _ := json.Marshal(map[string]any{
			"model":     task.TaskID,
			"modelfile": "FROM " + task.LocalPath,
			"path":      task.LocalPath,
		})
		req, rerr := http.NewRequestWithContext(r.Context(), http.MethodPost, runtimeURL+"/api/create", bytes.NewReader(payload))
		if rerr != nil {
			WriteAPIError(w, "bad_request", rerr.Error(), nil)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, derr := (&http.Client{Timeout: 60 * time.Second}).Do(req)
		if derr != nil {
			WriteAPIError(w, "runtime_not_configured", "local runtime unreachable: "+derr.Error(), nil)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			WriteAPIError(w, "runtime_not_configured", fmt.Sprintf("local runtime activation returned HTTP %d", resp.StatusCode), nil)
			return
		}
		_ = s.ledger.AppendEvent("global", "hf_model_activated", map[string]any{"task_id": taskID, "runtime": runtimeURL})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task_id": taskID, "activated": true, "runtime": runtimeURL})
		return
	}
	if strings.HasSuffix(path, "/cancel") {
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "cancel is POST-only", nil)
			return
		}
		taskID := strings.TrimSuffix(path, "/cancel")
		if s.hfClient == nil {
			s.hfClient = hf.NewHubClientWithDB("", s.ledger.DB())
		}
		err := s.hfClient.CancelDownload(taskID)
		if err != nil {
			var terminal *hf.TerminalTaskError
			if errors.As(err, &terminal) {
				// Idempotent cancel: the worker won the race and the task is
				// already settled. Report the terminal status, not a 404.
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task_id": taskID, "status": terminal.Status})
				return
			}
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task_id": taskID, "status": "cancelled"})
		return
	}
	if strings.HasSuffix(path, "/delete") && r.Method == http.MethodPost {
		taskID := strings.TrimSuffix(path, "/delete")
		if s.hfClient == nil {
			s.hfClient = hf.NewHubClientWithDB("", s.ledger.DB())
		}
		if err := s.hfClient.DeleteDownload(taskID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task_id": taskID, "status": "deleted"})
		return
	}
	if path != "" && !strings.Contains(path, "/") && r.Method == http.MethodGet {
		if s.hfClient == nil {
			s.hfClient = hf.NewHubClientWithDB("", s.ledger.DB())
		}
		task, err := s.hfClient.GetDownload(path)
		if err != nil {
			WriteAPIError(w, "not_found", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": task})
		return
	}
	http.Error(w, "unknown download action", http.StatusNotFound)
}

func (s *Server) handleCustomAgents(w http.ResponseWriter, r *http.Request) {
	if s.customAgents == nil {
		s.customAgents = agents.NewCustomAgentRegistry()
	}

	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"agents": s.customAgents.List(),
		})
	case http.MethodPost:
		// K3: registry writes are operator mutations — gated at
		// registration (requireBearerForWrites), not here.
		if !s.tenantLimiter.allow(clientKey(r)) {
			WriteAPIError(w, "rate_limited", "rate limit exceeded: slow down and retry", nil)
			return
		}
		var manifest agents.CustomAgentManifest
		if err := json.NewDecoder(r.Body).Decode(&manifest); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		registered, err := s.customAgents.Register(manifest)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.ledger.AppendEvent("global", "custom_agent_registered", map[string]any{
			"agent_id": registered.ID,
			"name":     registered.Name,
			"role":     registered.Role,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    true,
			"agent": registered,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleCustomAgentByID(w http.ResponseWriter, r *http.Request) {
	if s.customAgents == nil {
		s.customAgents = agents.NewCustomAgentRegistry()
	}

	id := strings.TrimPrefix(r.URL.Path, "/api/agents/custom/")
	if id == "" {
		http.Error(w, "missing agent id", http.StatusBadRequest)
		return
	}

	if r.Method == http.MethodPatch {
		sess, ok := s.authorizeKnownSession(w, r, id)
		if !ok {
			return
		}
		if sess == nil {
			WriteAPIError(w, "not_found", "session not found", nil)
			return
		}
		var req struct {
			Title         *string  `json:"title"`
			SpendLimitUSD *float64 `json:"spend_limit_usd"`
			Status        *string  `json:"status"`
			ResearchGoal  *string  `json:"research_goal"`
		}
		if err := decodeStrict(r, &req); err != nil {
			WriteAPIError(w, "bad_request", "invalid session patch body: "+err.Error(), nil)
			return
		}
		updated, err := s.sessionMgr.UpdateSession(id, req.Title, req.SpendLimitUSD, req.Status)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		if req.ResearchGoal != nil {
			if rawState, gerr := s.ledger.GetCampaignState(id); gerr == nil && len(rawState) > 0 {
				var st map[string]any
				if json.Unmarshal(rawState, &st) == nil && st != nil {
					st["research_goal"] = strings.TrimSpace(*req.ResearchGoal)
					if encoded, merr := json.Marshal(st); merr == nil {
						_ = s.ledger.SaveCampaignState(id, encoded)
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, updated)
		return
	}
	if r.Method == http.MethodDelete {
		// K3: registry deletes are operator mutations — gated at
		// registration (requireBearer), not here.
		if !s.tenantLimiter.allow(clientKey(r)) {
			WriteAPIError(w, "rate_limited", "rate limit exceeded: slow down and retry", nil)
			return
		}
		err := s.customAgents.Delete(id)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		s.ledger.AppendEvent("global", "custom_agent_deleted", map[string]any{
			"agent_id": id,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "agent_id": id})
		return
	}

	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

// qualifyBareModelID maps a prefix-less model ID to "provider/model"
// when it exactly matches a configured provider default (or the active
// model). Unknown bare IDs return "" — the router keeps its fail-closed
// cloud verdict for those. Matching is exact and case-sensitive: a
// near-miss is not a match.
func qualifyBareModelID(snap *llm.Settings, bare string) string {
	if bare == "" {
		return ""
	}
	if snap.ActiveModel == bare {
		if prov, ok := snap.Providers[snap.ActiveProvider]; ok && prov.Enabled && strings.TrimSpace(string(snap.ActiveProvider)) != "" {
			return string(snap.ActiveProvider) + "/" + bare
		}
	}
	for pt, prov := range snap.Providers {
		if !prov.Enabled {
			continue
		}
		if strings.TrimSpace(prov.DefaultModel) == bare && strings.TrimSpace(string(pt)) != "" {
			return string(pt) + "/" + bare
		}
	}
	return ""
}

func (s *Server) handleMeshRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req agents.MultimodalPayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	airGapped := false
	fallbackModel := ""
	if s.llmSettings != nil {
		snap := s.llmSettings.GetSnapshot()
		airGapped = snap.AirGapped
		// Configured default for callers without an explicit model:
		// the active model when its provider is enabled, else that
		// provider's default. Empty stays empty — the router refuses
		// rather than inventing a model.
		if prov, ok := snap.Providers[snap.ActiveProvider]; ok && prov.Enabled {
			fallbackModel = snap.ActiveModel
			if fallbackModel == "" {
				fallbackModel = prov.DefaultModel
			}
		}
		// Audit 2026-10-21: bare model IDs (no "provider/" prefix) from
		// the console free-text field misrouted — "iq3_s" (the Strata
		// default) classified as cloud and refused for spend. Qualify
		// exact matches against configured provider defaults (no
		// invention: the mapping comes from settings, never a guess).
		// Unknown bare IDs keep the router's fail-closed cloud verdict.
		if !strings.Contains(req.PreferredModel, "/") {
			if q := qualifyBareModelID(&snap, strings.TrimSpace(req.PreferredModel)); q != "" {
				req.PreferredModel = q
			}
		}
	}

	decision := agents.RouteMultimodal(req, airGapped, fallbackModel)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"decision": decision,
	})
}

// resolveCustomAgent returns a registered manifest (nil when unset/unknown).
func (s *Server) resolveCustomAgent(agentID string) *agents.CustomAgentManifest {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil
	}
	if s.customAgents == nil {
		s.customAgents = agents.NewCustomAgentRegistry()
	}
	m, ok := s.customAgents.Get(agentID)
	if !ok {
		return nil
	}
	return &m
}
