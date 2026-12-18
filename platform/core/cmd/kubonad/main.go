package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/alerts"
	"github.com/mainza-ai/kubona/core/pkg/api"
	"github.com/mainza-ai/kubona/core/pkg/disk"
	"github.com/mainza-ai/kubona/core/pkg/hf"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/logging"
	"github.com/mainza-ai/kubona/core/pkg/qir"
	"github.com/mainza-ai/kubona/core/pkg/rates"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/tracing"
	"github.com/mainza-ai/kubona/core/pkg/version"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
	pb "github.com/mainza-ai/kubona/core/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// loadDotEnv reads KEY=VALUE lines from ./.env (repo, gitignored) then
// ~/.kubona/.env into the process environment without overriding
// already-set vars. No third-party dependency; production uses real env /
// secret manager instead.
func loadDotEnv() {
	paths := []string{".env", "../.env", "../../.env"}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".kubona", ".env"))
	}
	for _, p := range paths {
		loadDotEnvFile(p)
	}
}

// isLoopback reports whether a bind address is loopback-only.
func isLoopback(host string) bool {
	h := strings.Trim(strings.TrimSpace(host), "[]")
	return h == "127.0.0.1" || h == "::1" || strings.ToLower(h) == "localhost"
}

// validateServeConfig enforces the TLS posture before any socket opens
// (K6: "non-local binds refuse without TLS material", strict mode).
//   - cert without key (or vice versa): refuse — half material serves nothing.
//   - --tls-required without both files present: refuse.
//   - cert/key paths that don't exist: refuse early with the path named
//     (rather than crashing mid-serve inside ListenAndServeTLS).
//   - non-loopback plain HTTP: refuse unless the operator explicitly opts in
//     with KUBONA_ALLOW_PLAINTEXT=1 (W2.3 fail-closed — the old warn-only
//     posture served credentials across plaintext on one forgotten --bind).
//     Loopback plaintext always passes (dev default); non-loopback with TLS
//     material passes.
//
// Plain HTTP on loopback passes validation; declared-LAN plaintext with the
// opt-in passes with a boot warning (never silent).
func validateServeConfig(bind, cert, key string, required bool) error {
	if (cert == "") != (key == "") {
		return fmt.Errorf("tls-cert and tls-key must be set together")
	}
	if required && (cert == "" || key == "") {
		return fmt.Errorf("--tls-required needs --tls-cert and --tls-key")
	}
	for label, path := range map[string]string{"tls-cert": cert, "tls-key": key} {
		if path == "" {
			continue
		}
		fi, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("%s file unreadable %q: %v", label, path, err)
		}
		if fi.IsDir() {
			return fmt.Errorf("%s path %q is a directory", label, path)
		}
	}
	if !isLoopback(bind) && cert == "" && key == "" {
		if os.Getenv("KUBONA_ALLOW_PLAINTEXT") != "1" {
			return fmt.Errorf("refusing non-loopback plain HTTP on %q without TLS: set --tls-cert/--tls-key, --bind 127.0.0.1, or KUBONA_ALLOW_PLAINTEXT=1 (explicit opt-in)", bind)
		}
	}
	return nil
}

// ensureStateDirs creates the on-disk state the daemon measures and
// serves (HF models dir) before the disk guard reads it. See the call
// site in main: a fresh state root otherwise never becomes ready.
func ensureStateDirs() error {
	return os.MkdirAll(hf.DefaultModelsDir(), 0755)
}

func loadDotEnvFile(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		kv := strings.SplitN(line, "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.TrimSpace(kv[0])
		v := strings.Trim(strings.TrimSpace(kv[1]), `"'`)
		if k == "" || os.Getenv(k) != "" {
			continue
		}
		_ = os.Setenv(k, v)
	}
}

func main() {
	logging.Setup()
	// R5 CLI exit contract (pinned by cli_exit_test.go): 0 = success
	// (verify-clean; partial results still 0 — the receipt, not the
	// code, says what completed), 1 = incomplete (faults, operational
	// failure), 2 = usage error, 128+N = signals (runtime default).
	// Operator subcommands run before flag parsing: `kubonad grants ...`
	// mints/attenuates/verifies cross-lab UCAN grants with operator-held keys.
	loadDotEnv()
	if len(os.Args) > 1 && os.Args[1] == "keygen" {
		os.Exit(runKeygen(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "grants" {
		os.Exit(runGrants(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "eval-llm" {
		os.Exit(runEvalLLM(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "verify-calibration" {
		os.Exit(runVerifyCalibration(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "verify" {
		os.Exit(runVerify(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "transparency" {
		os.Exit(runTransparency(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "witness" {
		os.Exit(runWitness(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "agent-token" {
		os.Exit(runAgentToken(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "agent-principal" {
		os.Exit(runAgentPrincipal(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "dossier" {
		os.Exit(runDossier(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "replay" {
		os.Exit(runReplay(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		os.Exit(runBackup(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "envelope" {
		os.Exit(runEnvelope(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "keyring" {
		os.Exit(runKeyring(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "vacuum" {
		os.Exit(runVacuum(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "memory-status" {
		os.Exit(runMemoryStatus(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "memory-feedback" {
		os.Exit(runMemoryFeedback(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "memory-graph" {
		os.Exit(runMemoryGraph(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "restore" {
		os.Exit(runRestore(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "restore-drill" {
		os.Exit(runRestoreDrill(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "offhost-drill" {
		os.Exit(runOffhostDrill(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "fk-audit" {
		os.Exit(runFKAudit(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "rates-audit" {
		os.Exit(runRatesAudit(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "fk-repair-plan" {
		os.Exit(runFKRepairPlan(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "fk-quarantine" {
		os.Exit(runFKQuarantine(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "backup-prune" {
		os.Exit(runBackupPrune(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "backup-status" {
		os.Exit(runBackupStatus(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "manuscript-export" {
		os.Exit(runManuscriptExport(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "archive-verify" {
		os.Exit(runArchiveVerify(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "qec-repair-outcomes" {
		os.Exit(runQecRepairOutcomes(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "preflight" {
		os.Exit(runPreflight(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "seal-secrets" {
		os.Exit(runSealSecrets(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "sandboxd" {
		os.Exit(runSandboxd(os.Args[2:]))
	}
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println(version.Version)
		os.Exit(0)
	}

	port := flag.Int("port", 8080, "HTTP API gateway port")
	dbPath := flag.String("db", "", "Path to SQLite WAL ledger (default: $KUBONA_DB_PATH or ~/.kubona/kubona.db)")
	bridgeAddr := flag.String("bridge", "localhost:50051", "Python gRPC bridge address")
	// K6: bind/TLS posture. Default bind is loopback (fail-closed network
	// posture matching the rest of the edge: bearer 503s, opt-in host
	// fallback). LAN serving is an explicit --bind; TLS serving needs
	// operator-owned cert material; --tls-required refuses non-TLS
	// operation outright. See [[security-and-pqc]] transport decision.
	bindAddr := flag.String("bind", "127.0.0.1", "HTTP bind address (loopback default; 0.0.0.0 only behind TLS or declared LAN)")
	tlsCert := flag.String("tls-cert", "", "TLS certificate file (PEM); with --tls-key enables HTTPS serving")
	tlsKey := flag.String("tls-key", "", "TLS private key file (PEM)")
	tlsRequired := flag.Bool("tls-required", false, "Refuse to serve without TLS material (strict edge posture)")
	flag.Parse()

	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "kubonad: unknown subcommand or unexpected argument %q\n", flag.Arg(0))
		fmt.Fprintf(os.Stderr, "Known subcommands: keygen, grants, eval-llm, verify-calibration, verify, transparency, witness, agent-token, agent-principal, backup, envelope, keyring, backup-prune, backup-status, vacuum, memory-status, memory-feedback, memory-graph, restore, restore-drill, offhost-drill, fk-audit, fk-repair-plan, fk-quarantine, rates-audit, manuscript-export, archive-verify, qec-repair-outcomes, preflight, seal-secrets, sandboxd, version\n")
		os.Exit(2)
	}

	if err := validateServeConfig(*bindAddr, *tlsCert, *tlsKey, *tlsRequired); err != nil {
		log.Fatalf("Serve configuration refused: %v", err)
	}

	resolvedDB := *dbPath
	if resolvedDB == "" {
		resolvedDB = strings.TrimSpace(os.Getenv("KUBONA_DB_PATH"))
	}
	if resolvedDB == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			log.Fatalf("Cannot resolve home directory for default ledger path: %v", err)
		}
		resolvedDB = filepath.Join(home, ".kubona", "kubona.db")
	}
	// W2.20: the ledger path must be absolute — a CWD-relative --db would
	// fork state across working directories (one daemon's ledger invisible
	// to another's verify). Refuse relative paths instead of resolving
	// them silently.
	if !filepath.IsAbs(resolvedDB) {
		log.Fatalf("Serve configuration refused: --db path must be absolute (got %q)", resolvedDB)
	}

	slog.Info("[Kubona Core] starting orchestrator daemon", "port", *port)
	slog.Info("[Kubona Core] ledger path", "path", resolvedDB)

	// D1: ensure the state the daemon measures before the disk guard
	// reads it. A fresh state root (new volume) otherwise never becomes
	// ready: statfs on the missing HF models dir fails and /api/ready
	// latches not-ready forever. Fail-closed: an uncreatable state dir
	// refuses boot (unmeasurable state storage is unstartable storage).
	if err := ensureStateDirs(); err != nil {
		log.Fatalf("Cannot create daemon state directories: %v", err)
	}

	// Rate cards: load the operator's runtime card when configured; otherwise
	// the embedded bootstrap remains. A stale card is a hard refusal, never an
	// estimate that silently becomes a bill. Dynamic file/URL reloads are
	// watched below so a vendor update does not require a rebuild.
	if err := rates.ConfigureFromEnv(context.Background()); err != nil {
		log.Fatalf("Rate card refused: %v", err)
	}
	if err := rates.Validate(time.Now().UTC()); err != nil {
		log.Fatalf("Rate card refused: %v", err)
	}
	slog.Info("[Kubona Core] rate card", "source", rates.Source(), "version", rates.CardSnapshot().Version)
	go rates.Watch(context.Background(), 5*time.Minute)

	// 1. Initialize SQLite WAL Ledger. Production (or an explicit
	// KUBONA_FK_ENFORCE=1) turns on FK enforcement and refuses to start on
	// a ledger with orphan rows; the repair is `kubonad fk-quarantine`.
	enforceFK := os.Getenv("KUBONA_ENV") == "production" || os.Getenv("KUBONA_FK_ENFORCE") == "1"
	l, err := ledger.OpenLedgerWithOptions(resolvedDB, ledger.Options{EnforceForeignKeys: enforceFK, BackupBeforeMigration: true})
	if err != nil {
		log.Fatalf("Failed to open ledger: %v", err)
	}
	defer l.Close()
	if backup := l.PreMigrationBackupPath(); backup != "" {
		slog.Info("[Kubona Core] pre-migration backup verified", "path", backup)
	}

	// 1b. S2 disk guard: watch the filesystems holding state (DB dir +
	// HF models dir — guarding / while state lives elsewhere is fiction).
	// Thresholds come from env over Q2 defaults; invalid config refuses boot.
	diskThresholds, err := disk.ThresholdsFromEnv()
	if err != nil {
		log.Fatalf("Disk guard configuration refused: %v", err)
	}
	diskPollSeconds, err := disk.PollSecondsFromEnv()
	if err != nil {
		log.Fatalf("Disk guard configuration refused: %v", err)
	}
	diskGuard := disk.NewGuard(diskThresholds,
		[]string{filepath.Dir(resolvedDB), hf.DefaultModelsDir()}, nil,
		func(snap disk.Snapshot) {
			event := "disk_warning"
			if snap.Level == disk.LevelBlocked {
				event = "disk_blocked"
			} else if snap.Level == disk.LevelOK {
				event = "disk_resumed"
			}
			_ = l.AppendEvent("global", event, map[string]any{
				"level": snap.Level, "avail_bytes": snap.AvailBytes,
				"paths": snap.Paths, "reason": snap.Reason,
			})
			if snap.Level != disk.LevelOK {
				alerts.Notify(context.Background(), "disk_guard", map[bool]string{true: "critical", false: "warning"}[snap.Level == disk.LevelBlocked],
					fmt.Sprintf("level=%s reason=%s available=%d", snap.Level, snap.Reason, snap.AvailBytes))
			}
			slog.Warn("[Kubona Core] disk guard", "level", snap.Level, "reason", snap.Reason)
		})
	diskGuard.PollOnce() // fail-closed first reading before serving
	calStop := make(chan struct{})
	defer close(calStop)
	startCalibrationWatch(calStop, l)
	diskStop := make(chan struct{})
	defer close(diskStop)
	go diskGuard.Start(diskStop, time.Duration(diskPollSeconds)*time.Second)
	slog.Info("[Kubona Core] disk guard watching",
		"db_dir", filepath.Dir(resolvedDB), "models_dir", hf.DefaultModelsDir(),
		"warn_bytes", diskThresholds.WarnBytes, "block_bytes", diskThresholds.BlockBytes, "resume_bytes", diskThresholds.ResumeBytes)

	// 1c. S3: reconcile persisted loops. Engines are in-memory, so nothing
	// can be running after a restart — non-terminal rows sleep (history
	// kept, explicit wake only). Terminal rows untouched.
	if reconciled, rerr := l.ReconcileLoopsOnBoot(); rerr != nil {
		log.Fatalf("Loop reconcile refused: %v", rerr)
	} else if reconciled > 0 {
		slog.Info("[Kubona Core] reconciled persisted loops to sleeping", "count", reconciled)
	}
	// Workflows are in-memory executors; a running row after restart has no
	// live receipt. Mark it repair_required — never guess completion.
	if interrupted, werr := l.RecoverInterruptedWorkflowRuns(); werr != nil {
		log.Fatalf("Workflow journal recovery refused: %v", werr)
	} else if interrupted > 0 {
		slog.Warn("[Kubona Core] interrupted workflows marked repair_required", "count", interrupted)
	}

	// 2. Connect to Python Quantum Bridge via gRPC
	bridgeTarget := *bridgeAddr
	if envSocket := os.Getenv("KUBONA_BRIDGE_SOCKET"); envSocket != "" && *bridgeAddr == "localhost:50051" {
		if !strings.HasPrefix(envSocket, "unix://") {
			bridgeTarget = "unix://" + envSocket
		} else {
			bridgeTarget = envSocket
		}
	}
	bridgeToken := os.Getenv("KUBONA_BRIDGE_TOKEN")
	if bridgeToken == "" && !strings.HasPrefix(bridgeTarget, "unix://") && !isLoopbackTarget(bridgeTarget) {
		log.Fatalf("Refusing non-loopback bridge %q without KUBONA_BRIDGE_TOKEN: set the same token on kubonad and the bridge", bridgeTarget)
	}
	const maxBridgeMsgBytes = 64 << 20 // 64 MiB — covers 32 MiB manuscript artifact bundles + base64/JSON overhead
	dialOpts := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(maxBridgeMsgBytes),
			grpc.MaxCallSendMsgSize(maxBridgeMsgBytes),
		),
	}
	interceptors := []grpc.UnaryClientInterceptor{traceBridgeInterceptor}
	if bridgeToken != "" {
		dialOpts = append(dialOpts, grpc.WithPerRPCCredentials(bridgeTokenCreds(bridgeToken)))
		interceptors = append(interceptors, bridgeSessionAssertionInterceptor(bridgeToken))
	}
	dialOpts = append(dialOpts, grpc.WithChainUnaryInterceptor(interceptors...))
	conn, err := grpc.NewClient(bridgeTarget, dialOpts...)
	if err != nil {
		log.Fatalf("Failed to connect to Python bridge (%s): %v", bridgeTarget, err)
	}
	defer conn.Close()
	bridgeClient := pb.NewQuantumBridgeServiceClient(conn)

	// 3. Initialize Core Subsystems
	sessionMgr := session.NewManager(l)
	jobRunner := jobs.NewRunner(l, bridgeClient, 4)
	if key, ok := jobs.LoadResultSigningKey(); ok {
		jobRunner.SetResultSigner(key)
	} else if os.Getenv("KUBONA_ENV") == "production" {
		log.Fatalf("production requires a result-signing key: set KUBONA_RESULT_SIGNING_KEY_HEX or KUBONA_REVIEWER_PRIVKEY_HEX")
	}
	// 2b. Reconcile terminal Python workflow jobs into the Go book. A crash
	// between a Python completion and the Go adoption loop must not leave a
	// permanent ghost; queued/running Python rows stay with the live bridge.
	pyStateDir := strings.TrimSpace(os.Getenv("KUBONA_STATE_DIR"))
	if pyStateDir == "" {
		if home, herr := os.UserHomeDir(); herr == nil {
			pyStateDir = filepath.Join(home, ".kubona")
		}
	}
	if pyStateDir != "" {
		adopted, skipped := jobRunner.ReconcilePythonJobs(filepath.Join(pyStateDir, "jobs.jsonl"))
		if adopted > 0 || skipped > 0 {
			slog.Info("[Kubona Core] reconciled Python workflow jobs", "adopted", adopted, "skipped", skipped)
		}
	}
	// Compile gate: every circuit_run is analyzed pre-dispatch and the
	// provenance (compiler + fallback flag) persists on the job row.
	jobRunner.SetCompiler(qir.NewCompiler())
	if rec, rerr := jobRunner.ReconcileJobsOnBoot(); rerr != nil {
		log.Fatalf("Job reconcile refused: %v", rerr)
	} else if rec.Requeued+rec.Interrupted+rec.Unknown > 0 {
		slog.Info("[Kubona Core] reconciled jobs", "epoch", rec.Epoch, "requeued", rec.Requeued, "interrupted", rec.Interrupted, "outcome_unknown", rec.Unknown)
	}
	jobRunner.Start()
	defer jobRunner.Stop()

	loopSupervisor := supervisor.NewSupervisor(l)
	stopRetention := startRetentionLoop(l, loopSupervisor)
	defer stopRetention()
	taskWatchdog := watchdog.NewTaskWatchdog(l, loopSupervisor)

	// 4. Start HTTP / REST / WebSocket Gateway
	server := api.NewServer(l, sessionMgr, jobRunner, loopSupervisor, taskWatchdog)
	server.StartMissionRunner(context.Background())
	server.StartLabTaskWorker(context.Background())
	server.SetDiskGuard(diskGuard)
	server.SetBridgeAddr(bridgeTarget)
	jobRunner.SetDiskGuard(diskGuard)

	// 4b. S3: idle-loop sweeper (10 min threshold, 60 s poll).
	loopStop := make(chan struct{})
	defer close(loopStop)
	go server.StartLoopSweeper(loopStop)
	httpServer := &http.Server{
		Addr:    fmt.Sprintf("%s:%d", *bindAddr, *port),
		Handler: server.Handler(),
		// Write budget covers slow local generations (multi-turn tribunals
		// + discovery protocols on local models). Read stays tight.
		ReadTimeout:  120 * time.Second,
		WriteTimeout: 900 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	useTLS := *tlsCert != "" && *tlsKey != ""
	if !useTLS && !isLoopback(*bindAddr) {
		// Declared-LAN posture (see transport decision): audible, never silent.
		// Reached only with KUBONA_ALLOW_PLAINTEXT=1 (validateServeConfig
		// refuses otherwise) — the opt-in is logged, not assumed.
		slog.Warn("[Kubona Core] serving plain HTTP on non-loopback with KUBONA_ALLOW_PLAINTEXT=1; TLS termination belongs at the deployment edge", "bind", *bindAddr)
	}

	go func() {
		var err error
		if useTLS {
			slog.Info("[Kubona Core] serving HTTPS", "addr", httpServer.Addr)
			err = httpServer.ListenAndServeTLS(*tlsCert, *tlsKey)
		} else {
			err = httpServer.ListenAndServe()
		}
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server failure: %v", err)
		}
	}()

	scheme := "http"
	if *tlsCert != "" && *tlsKey != "" {
		scheme = "https"
	}
	slog.Info("[Kubona Core] daemon running", "scheme", scheme, "bind", *bindAddr, "port", *port)

	// Graceful shutdown handling
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	slog.Info("[Kubona Core] shutting down gracefully")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpServer.Shutdown(ctx)
	slog.Info("[Kubona Core] clean exit complete")
}

// traceBridgeInterceptor propagates the inbound W3C trace to the bridge.
// Worker/gRPC paths that carry the HTTP request context keep one trace;
// background jobs have no span and are unchanged.
func traceBridgeInterceptor(ctx context.Context, method string, req, reply any,
	cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	if span, ok := tracing.FromContext(ctx); ok {
		md, _ := metadata.FromOutgoingContext(ctx)
		if md == nil {
			md = metadata.MD{}
		} else {
			md = md.Copy()
		}
		md.Set("traceparent", span.Traceparent())
		ctx = metadata.NewOutgoingContext(ctx, md)
	}
	return invoker(ctx, method, req, reply, cc, opts...)
}

// bridgeTokenCreds attaches the shared bridge bearer to every unary RPC.
// The bridge is a private compute plane; kubonad is its only caller.
type bridgeTokenCreds string

func (c bridgeTokenCreds) GetRequestMetadata(ctx context.Context, uri ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + string(c)}, nil
}

func (c bridgeTokenCreds) RequireTransportSecurity() bool { return false }

func isLoopbackTarget(target string) bool {
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		host = target
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
