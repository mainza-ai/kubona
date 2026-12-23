package api

// Route policy table: the single path→auth-class registry for every HTTP
// route. Threat (2026-10-26 audit follow-up): auth_matrix_test pinned
// ~10 of ~116 routes, so new spend/compute writers could land bearer-less
// without failing any test. This table enumerates ALL registered patterns;
// route_policy_test.go fails on any registered-but-unlisted pattern (and on
// any stale row), so adding a route without classifying it is red.
//
// Posture: default-deny for POST/PUT/DELETE/PATCH. A write-serving route is
// either gated at registration (bearer / bearer-writes / a2a) or carries a
// written Rationale justifying why it stays open (session-scoped in-handler
// capability gates, signature auth, or stateless spend-free compute). A
// public-read row must serve no writes at all — the test enforces that.
//
// Auth classes:
//   - bearer: requireBearer at registration (operator token or lab session).
//   - bearer-writes: requireBearerForWrites at registration — writes gated,
//     reads public (mixed settings/listing routes; the gate lives at
//     registration, never as an inner handler switch).
//   - a2a: requireA2AAuth at registration (operator token via Bearer or
//     X-Kubona-A2A-Token; x402 payment headers pass through).
//   - public-read: anonymous-safe reads only; serving a write fails the test.
//   - session-scoped: open edge, caller-vs-session/tenant binding inside
//     (D-09: authorizeKnownSession / authorizeSessionRead / checkCallerAuth).
//     Spend writers in this class additionally gate on autonomy + admission
//     + idempotency; the Rationale names the in-handler controls.
//   - signature: public edge, a cryptographic signature IS the auth
//     (outer bearer impossible — the caller is not ours).
//   - open-write: POST/PUT/DELETE left open with a written Rationale
//     (stateless, spend-free compute). Anything spend-adjacent must NOT be
//     here — it gets bearer or session-scoped instead.

import "strings"

// RouteAuthClass is the edge-auth class of one registered route.
type RouteAuthClass string

// Shared auth-class consts — one vocabulary for the table and its test.
// Never copy these literals elsewhere.
const (
	RouteAuthBearer        RouteAuthClass = "bearer"
	RouteAuthBearerWrites  RouteAuthClass = "bearer-writes"
	RouteAuthA2A           RouteAuthClass = "a2a"
	RouteAuthPublicRead    RouteAuthClass = "public-read"
	RouteAuthSessionScoped RouteAuthClass = "session-scoped"
	RouteAuthSignature     RouteAuthClass = "signature"
	RouteAuthOpenWrite     RouteAuthClass = "open-write"
)

// RoutePolicy is one row of the policy table.
type RoutePolicy struct {
	// Pattern is the exact string passed to s.route in registerRoutes.
	Pattern string
	// Methods served (comma form, e.g. "GET", "GET,POST", "POST").
	Methods string
	// Class is the auth posture (one of the RouteAuth* consts).
	Class RouteAuthClass
	// Rationale documents why the posture is correct. Required for every
	// row except pure bearer/a2a gates (the gate is the justification).
	Rationale string
}

// ServesWrites reports whether the row's Methods include a state-changing
// verb. Single source for the default-deny test — never reimplement.
func (p RoutePolicy) ServesWrites() bool {
	for _, m := range strings.Split(p.Methods, ",") {
		switch strings.TrimSpace(m) {
		case "POST", "PUT", "DELETE", "PATCH":
			return true
		}
	}
	return false
}

// RoutePolicies is the full path→auth-class table (one row per registered
// pattern, same order as registerRoutes). Adding a route = adding a row.
var RoutePolicies = []RoutePolicy{
	{Pattern: "/api/health", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "liveness probe, no state, no data."},
	{Pattern: "/metrics", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/ops/science", Methods: "GET", Class: RouteAuthBearer, Rationale: "Operator science telemetry: stage outcomes, cost per accepted claim, human interventions, queue/loop health. Bearer-gated like /metrics; reads only."},
	{Pattern: "/api/ops/lab-worker", Methods: "GET", Class: RouteAuthBearer, Rationale: "Background lab-task worker health (owner, processed/failed counts, queue depth). Bearer-gated like /metrics; reads only."},
	{Pattern: "/api/ready", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "readiness probe, no state, no data."},
	{Pattern: "/api/capabilities", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "static capability advertisement, no state."},
	{Pattern: "/api/skills", Methods: "GET,POST", Class: RouteAuthBearerWrites, Rationale: "GET is the body-free skill catalogue; POST installs one validated user SKILL.md. Bodies are only reachable through the tool-gated load_skill rail."},
	{Pattern: "/api/skills/", Methods: "GET,PUT,DELETE", Class: RouteAuthBearer, Rationale: "Operator enable/disable or remove one installed skill, or read its body for Edit/View; changes the advertised prompt/tool surface. Seed skills cannot be removed."},
	{Pattern: "/api/evals/llm", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Recorded eval scores/status only; no prompts, outputs, or spend."},
	{Pattern: "/api/evals/llm/bootstrap", Methods: "GET,POST,DELETE", Class: RouteAuthBearer, Rationale: "Operator-gated bounded decision-eval bootstrap: start requires explicit confirm and budget/exposure bounds; GET progress and DELETE cancel never call a model; spend is recorded through llm_spend_estimated ledger events."},
	{Pattern: "/api/research/capabilities", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Static research-evidence catalogue; no state, prompts, or spend."},
	{Pattern: "/api/research/run", Methods: "POST", Class: RouteAuthBearer, Rationale: "Evidence-kernel computation plus tenant-scoped research stores (negatives/causal/federated/twin) and operator-gated sandboxed reproduction; no ledger writes or QPU spend."},
	{Pattern: "/api/research/lacuna", Methods: "POST", Class: RouteAuthBearer, Rationale: "Read-only hosted literature search; blocked by the sovereign air-gap and default-off unless KUBONA_LACUNA_ENABLED=1; query redacted, no tenant data."},
	{Pattern: "/api/literature/map/status", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Read-only Lacuna sidecar policy and Alien Sampler readiness metadata; no tenant rows or secrets."},
	{Pattern: "/api/sampler/propose", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Per-tenant Experiment Atom extraction and Althea-inspired F_beta Alien Hypothesis sampling; caller bound to session tenant before any row is touched."},
	{Pattern: "/api/notifications", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Derived inbox read plus server-owned read/resolve state; caller bound to the session tenant before any row is touched."},
	{Pattern: "/api/notifications/preferences", Methods: "GET,PUT", Class: RouteAuthSessionScoped, Rationale: "Server-synced notification delivery policy; caller bound to the session tenant."},
	{Pattern: "/api/access", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Deployment mode/access posture only; no secrets, tenant rows, or writes."},
	{Pattern: "/api/sessions", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "List: D-09 caller scoping (anon single-lab only, lab callers own-lab, bearer all). Create: spoof-guarded (anon mints default-lab only with clamped budget; lab callers pin to own lab). No spend moves here."},
	{Pattern: "/api/sessions/refund", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/sessions/export", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Read-only manifest export; known sessions bind caller to session tenant (ghosts 404)."},
	{Pattern: "/api/sessions/import", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/sessions/context", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Read-only context readout; known sessions bind caller to session tenant."},
	{Pattern: "/api/sessions/", Methods: "GET,POST,PUT,PATCH,DELETE", Class: RouteAuthSessionScoped, Rationale: "Session CRUD, messages, claims, manuscripts/annotations, formal-verification attestations, clear-chat: every known-session path binds caller to session tenant (ghosts keep legacy behavior). Destruction (clear-chat DELETE) takes the same gate as reads."},
	{Pattern: "/api/campaigns/", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Flight-recorder reads bind caller to session tenant via authorizeKnownSession."},
	{Pattern: "/api/chat/messages", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Session content write: caller bound to session tenant (T-09c); LLM spend tracked per session, never reserved here."},
	{Pattern: "/api/chat/stream", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Streaming twin of chat POST: same caller binding, same spend tracking."},
	{Pattern: "/api/chat/regenerate", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Session content mutation: caller bound to session tenant before any row is touched."},
	{Pattern: "/api/chat/rewrite", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Session content mutation: caller bound to session tenant before any row is touched."},
	{Pattern: "/api/chat/feedback", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Session-scoped vote state: GET hydrates current votes; POST writes/clears one vote after caller-vs-session binding."},
	{Pattern: "/api/chat/tribunal", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Tribunal runs spend (LLM/sandbox): attributed session required (G7 ghosts 404), dispatch autonomy enforced, caller bound to session tenant, idempotent."},
	{Pattern: "/api/tribunal/resume", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Resumed runs spend on the session lab: same gates as fresh tribunal (session attribution, autonomy, caller binding, idempotency)."},
	{Pattern: "/api/chat/launch", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Spend dispatch (mints jobs) by server-minted proposal id + digest: attributed session required, dispatch autonomy enforced, caller bound to session tenant, basis (campaign revision + calibration) re-checked, proposal burned before dispatch, hardware admission (mandate/fidelity/routing) + idempotency inside. Open edge preserves the zero-login local flow; capability gates are the control."},
	{Pattern: "/api/proposals", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "GET lists a session's proposal history; POST mints from stored campaign or message state. Session-bound caller, no spend, no job; the client never supplies the circuit or price."},
	{Pattern: "/api/run-allowances", Methods: "GET,POST", Class: RouteAuthBearer, Rationale: "C11 signed run allowance: bearer transport; mint verifies the operator Ed25519 scope and binds the live rate-card/calibration basis, list is session-scoped read."},
	{Pattern: "/api/run-allowances/", Methods: "POST", Class: RouteAuthBearer, Rationale: "C11 revoke: session-bound safety-reducing write; in-flight jobs finish, nothing new is admitted."},
	{Pattern: "/api/proposals/", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Read a proposal by id (bound to its owning session); POST /dismiss is a CAS offered→dismissed. Launch is only /api/chat/launch."},
	{Pattern: "/api/jobs", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "List: tenant-scoped reads (unscoped list refused, ghosts 404). Dispatch: attributed session, dispatch autonomy, caller binding, hardware admission + content-bound idempotency. Same local-flow posture as launch."},
	{Pattern: "/api/jobs/", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Read: job+scope session must share a tenant and the caller must clear the scope session. Cancel: known-job path binds caller to the job session before CancelJob."},
	{Pattern: "/api/experiments/kinds", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Static guided experiment kind catalog with request schemas, examples, cost model and expected result fields; no state, no tenant data, no spend."},
	{Pattern: "/api/experiments", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "VQE/PES dispatch: known session, dispatch autonomy, caller/session tenant binding, content-bound idempotency; bridge computes, Go ledger owns the job and settlement."},
	{Pattern: "/api/experiments/qaoa/hardware/prepare", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Hardware QAOA prepare: reads a local QAOA job and returns the canonical parent mandate binding. No spend, no job, no dispatch."},
	{Pattern: "/api/experiments/qaoa/hardware", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Hardware final-state QAOA parent: loads a local QAOA job's optimized QASM/graph, then uses the qaoa_hardware parent rail (mandate, jurisdiction, fidelity, one parent mandate and settlement; `loop:true` runs multiple bounded QPU batches under that parent). No direct bridge dispatch."},
	{Pattern: "/api/experiments/pes/hardware/prepare", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Hardware PES prepare: reads a local simulator PES with per-point ansatz QASM/Pauli evidence and returns one parent binding. No spend, no job, no dispatch."},
	{Pattern: "/api/experiments/pes/hardware", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Hardware PES parent: one mandate/fidelity/settlement covers one bounded QPU batch across the source PES points; no direct bridge dispatch."},
	{Pattern: "/api/experiments/vqe/hardware/prepare", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Hardware VQE prepare: reads a local H2 VQE job and returns the canonical parent mandate binding. No spend, no job, no dispatch."},
	{Pattern: "/api/experiments/vqe/hardware", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Hardware VQE parent: loads a local H2 optimizer/ansatz, then owns one experiment-level mandate, fidelity check, Runtime batch, usage, settlement, and claim evidence. No direct bridge dispatch."},
	{Pattern: "/api/experiments/spin-chain/hardware/prepare", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Hardware spin-chain prepare: reads a local measured spin-chain source and returns the canonical parent mandate binding. No spend, no job, no dispatch."},
	{Pattern: "/api/experiments/spin-chain/hardware", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Hardware spin-chain parent: loads the source ansatz/Pauli coefficients, then uses the governed hardware parent rail (mandate, jurisdiction, fidelity, one batch, usage, settlement). No direct bridge dispatch."},
	{Pattern: "/api/experiments/qec/hardware/prepare", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Hardware QEC prepare: returns canonical parent mandate binding for Heron QEC syndrome-extraction circuit. No spend, no job, no dispatch."},
	{Pattern: "/api/experiments/qec/hardware", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Hardware QEC parent: governed Heron QEC memory experiment rail (mandate/allowance, fidelity, calibration pin, settlement)."},
	{Pattern: "/api/experiments/hardware/preflight", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Zero-spend IBM ISA dry-run preflight: transpiles, validates PUBs via ExecutorSampler(dry_run=True), returns layout and estimated USD. No spend, no job."},
	{Pattern: "/api/bio/structures", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Tenant-scoped content-addressed PDB/mmCIF structure store (gzip on disk, 10 MiB cap); caller bound to session/tenant, no spend, no external fetch."},
	{Pattern: "/api/bio/structures/", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Tenant-scoped CAS structure retrieval by 64-hex SHA-256; read-only, caller bound to tenant."},
	{Pattern: "/api/bio/fetch", Methods: "POST", Class: RouteAuthBearer, Rationale: "Opt-in RCSB PDB / AlphaFold DB accession fetch (disabled by default unless KUBONA_BIO_ALLOW_FETCH=1 and air-gap off); bearer-gated because it performs outbound network fetch + CAS write."},
	{Pattern: "/api/bio/conjectures", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Typed biological conjecture lifecycle (untested -> wet-lab transitions); session-scoped caller binding, dual-use biosecurity screening, ledger-sealed."},
	{Pattern: "/api/bio/conjectures/", Methods: "GET,PATCH", Class: RouteAuthSessionScoped, Rationale: "Read or transition a typed biological conjecture; promoting to in-vitro/in-vivo requires signed assay protocol + evidence hash; session-scoped caller binding."},
	{Pattern: "/api/loops", Methods: "GET,POST", Class: RouteAuthBearer},
	{Pattern: "/api/loops/", Methods: "GET,POST,PATCH,DELETE", Class: RouteAuthBearer},
	{Pattern: "/api/events", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Session-keyed event reads bind caller to session tenant."},
	{Pattern: "/api/memory/recall", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/memory/retain", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/memory/retract", Methods: "POST", Class: RouteAuthBearer, Rationale: "B10 tombstone: operator bearer write; content cleared, embedding removed, audited."},
	{Pattern: "/api/memory/consolidate", Methods: "POST", Class: RouteAuthBearer, Rationale: "Session-scoped tier consolidation; moves episodic to semantic/strategic and seals the event."},
	{Pattern: "/api/agents", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Static agent-role listing, no state, no spend."},
	{Pattern: "/api/fidelity", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Pure local fidelity-floor estimate (probe_run:false); no measurement, no spend."},
	{Pattern: "/api/epistemics", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Session-keyed epistemic reads bind caller to session tenant."},
	{Pattern: "/api/fleet", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Measured liveness snapshot (TCP dials); read-only, no state change."},
	{Pattern: "/api/fleet/calibration/refresh", Methods: "POST", Class: RouteAuthBearer, Rationale: "Authenticated vendor calibration read; updates the in-process fidelity profile, no spend and no job."},
	{Pattern: "/api/radar", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Local port/service probe snapshot; read-only, no state change."},
	{Pattern: "/api/ledger/verify", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/provenance/records", Methods: "GET,POST", Class: RouteAuthBearer, Rationale: "MCP authoritative provenance plane: tenant-bound hash-chained provenance_recorded ledger events covered by /api/ledger/verify; bearer-gated, input bounded."},
	{Pattern: "/api/onboarding/checklist", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "First-boot go-live checklist derived from real configuration/probes; reports only presence/status, never secret values."},
	{Pattern: "/api/crypto/policy", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Tracked crypto policy pack + CBOM risk/coverage breakdown; no secrets, no tenant data, read-only."},
	{Pattern: "/api/crypto/audit/reports", Methods: "GET,POST", Class: RouteAuthBearer, Rationale: "Bearer-gated advisory audit reports: POST validates a deterministic scanner report (optionally dual-signature verified) and seals a signed ledger event; GET lists stored reports and the latest findings."},
	{Pattern: "/api/mandates/sign", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/mandates/verify", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/auth/challenge", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Auth bootstrap: no identity exists yet, so bearer is impossible. Mints a nonce only; human-paced limiter; no state beyond the challenge."},
	{Pattern: "/api/auth/login", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Auth bootstrap: challenge-response against the lab admin key. Human-paced limiter; every refusal ledger-sealed (guessing campaigns leave a trail)."},
	{Pattern: "/api/auth/logout", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Destroys only the caller's own session; always succeeds; CSRF-gated (cross-site use 403s without revoking)."},
	{Pattern: "/api/auth/whoami", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Auth introspection: returns authenticated:false anonymously; never discloses other labs."},
	{Pattern: "/api/auth/sessions", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Lists only the caller's own lab sessions; session principal required (bearer carries no tenant to scope to, so it 401s)."},
	{Pattern: "/api/auth/revoke", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Revokes one of the caller's own sessions only; CSRF-gated; session principal required."},
	{Pattern: "/api/harnesses", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Static harness registry listing, no state, no spend."},
	{Pattern: "/api/results/notebooks", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Notebook reads bind caller to session tenant when a session is named."},
	{Pattern: "/api/literature", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Bridged literature search with offline-cache fallback; fails soft (503) without a bridge; no spend, no writes."},
	{Pattern: "/api/autoresearch/harnesses", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Static autoresearch harness listing, no state, no spend."},
	{Pattern: "/api/missions/schemas", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Static per-domain mission step schema document: no state, no tenant data, no spend."},
	{Pattern: "/api/autoresearch/start", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Loop spend: attributed session required (G7), dispatch autonomy enforced, caller bound to session tenant, worst-case spend reserved up front (I3), slow-rail idempotent."},
	{Pattern: "/api/autoresearch/loops", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Operational loop-state listing scoped to caller tenant and optional session_id (multi-lab enforces caller-vs-loop tenant binding; single-lab local mode stays open)."},
	{Pattern: "/api/autoresearch/loops/", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Loop read and step/pause/resume/stop/sleep/wake actions bind caller to the loop session's tenant (single-lab anonymous local mode stays allowed via singleTenantStore; multi-lab enforces caller-vs-loop tenant binding)."},
	{Pattern: "/api/metasearch/proposals", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Read-only strategy-proposal listing. Single-lab local mode is open; multi-lab binds the caller to the proposal owner's tenant inside the handler (ownerless rows are operator-only). Mutations (approve/reject/apply) are bearer-gated."},
	{Pattern: "/api/metasearch/approve", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/metasearch/reject", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/metasearch/apply", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/llm/settings", Methods: "GET,PUT,POST,PATCH", Class: RouteAuthBearerWrites, Rationale: "Reads are public snapshots; writes (provider/endpoint flips redirect prompts+secrets; PATCH air-gap release re-enables egress) gated at registration. Whole-document writes are revisioned."},
	{Pattern: "/api/llm/models", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Provider model listing; no secrets, no state."},
	{Pattern: "/api/llm/discover", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Loopback-only local LLM engine probe snapshot; read-only, no secrets, no state."},
	{Pattern: "/api/llm/test", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/llm/route", Methods: "POST", Class: RouteAuthBearer, Rationale: "Reads persisted eval cards and returns a measured role route; no model call or spend."},
	{Pattern: "/api/llm/providers/", Methods: "POST,DELETE", Class: RouteAuthBearer, Rationale: "Per-provider credential verification and explicit key removal; bearer-gated."},
	{Pattern: "/api/quantum/settings", Methods: "GET,PUT,POST", Class: RouteAuthBearerWrites, Rationale: "Reads are public snapshots; writes (backend selection steers human runs at metered hardware) gated at registration. Secrets never accepted here."},
	{Pattern: "/api/quantum/backends", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Static backend catalog, no state."},
	{Pattern: "/api/quantum/ibm/status", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Read-only zero-spend IBM Quantum account/plan/quota/fleet probe; no state, no spend."},
	{Pattern: "/api/quantum/jobs", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/quantum/jobs/", Methods: "GET,POST", Class: RouteAuthBearer},
	{Pattern: "/api/quantum/canary", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "TTL-cached liveness probe; fails soft to catalog values; read-only."},
	{Pattern: "/api/workflows/plan", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/workflows/run", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/workflows/approve", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/vault/leases", Methods: "GET,POST", Class: RouteAuthBearer},
	{Pattern: "/api/vault/leases/revoke", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/a2a/v1", Methods: "POST", Class: RouteAuthA2A, Rationale: "Inter-agent delegation + x402 authorization; operator token via Bearer or X-Kubona-A2A-Token (Authorization header carries payment proof)."},
	{Pattern: "/api/a2a/v1/challenge", Methods: "GET", Class: RouteAuthA2A, Rationale: "x402 challenge mint; same operator rail as delegation."},
	{Pattern: "/.well-known/agent.json", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "A2A Agent Card discovery metadata; static read-only, no secrets, no spend."},
	{Pattern: "/llms.txt", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Plain-text AI agent discovery index; static read-only, no secrets, no spend."},
	{Pattern: "/api/openapi.json", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Generated OpenAPI 3.1 contract; static read-only, no secrets, no spend."},
	{Pattern: "/api/events/stream", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "SSE over one session's events; caller bound to session tenant (errors surface as events once headers are sent)."},
	{Pattern: "/api/canvas/layout", Methods: "GET,POST,PUT", Class: RouteAuthSessionScoped, Rationale: "Per-session layout rows (256KB cap, SQLite-persisted); caller bound to session tenant for reads and writes alike."},
	{Pattern: "/api/workbench/layout", Methods: "GET,POST,PUT", Class: RouteAuthSessionScoped, Rationale: "Revisioned v2 semantic layout (2MB cap, CAS on revision); caller bound to session tenant."},
	{Pattern: "/api/workbench/view", Methods: "GET,POST,PUT", Class: RouteAuthSessionScoped, Rationale: "Revisioned ephemeral viewport state (camera, selected, filters, panel; 256KB cap, CAS on view_revision + digest idempotency); caller bound to session tenant."},
	{Pattern: "/api/operations/", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Idempotency receipt lookup for client reconciliation; session-scoped, read-only."},
	{Pattern: "/api/observatory/lens", Methods: "GET,POST", Class: RouteAuthBearer, Rationale: "Bearer-gated. GET reads one Atlas operation status by operation_id; POST dispatches a new lens request (spend/credential-bearing)."},
	{Pattern: "/api/observatory/lens/image", Methods: "GET", Class: RouteAuthBearer, Rationale: "Same-origin Atlas image proxy; validates HTTPS/worldlabs.ai hosts, redirects, content type, and 20 MiB cap."},
	{Pattern: "/api/vault/predictions/seal", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/vault/predictions/evaluate", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/vault/predictions/latest", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/vault/predictions/assert", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/vault/predictions/calibration", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/vault/predictions/history", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/observatory/assets", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/observatory/lens/resolve", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/observatory/lens/history", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/observatory/webhooks", Methods: "POST", Class: RouteAuthSignature, Rationale: "Atlas delivery: outer bearer impossible (Atlas is not ours). The Ed25519 v1a signature IS the auth — verified before any state change; poll+resolve stays the correctness path."},
	{Pattern: "/api/chemistry/anchor", Methods: "POST", Class: RouteAuthBearer, Rationale: "PySCF classical reference anchor computation via bridge; bearer-gated compute rail, no QPU spend, fails closed if bridge unavailable."},
	{Pattern: "/api/chemistry/export", Methods: "POST", Class: RouteAuthBearer, Rationale: "Real FCIDUMP/QCSchema serialization via the bridge internal export kind; bearer-gated, bounded body, no QPU spend or public experiment-kind surface."},
	{Pattern: "/api/chemistry/artifacts/", Methods: "GET", Class: RouteAuthBearer, Rationale: "Content-addressed chemistry artifact retrieval (digest-validated, cap-bounded) via bridge; bearer-gated because artifacts contain caller chemical data."},
	{Pattern: "/api/chemistry/bundle", Methods: "POST", Class: RouteAuthBearer, Rationale: "Verified chemistry artifact bundle export (hash-checked manifest, bounded total size) via bridge; bearer-gated read-only computation."},
	{Pattern: "/api/chemistry/cost", Methods: "POST", Class: RouteAuthBearer, Rationale: "Deterministic classical-cost/QPU break-even estimate; bearer-gated stateless compute, no live pricing or QPU spend."},
	{Pattern: "/api/chemistry/protocol-check", Methods: "POST", Class: RouteAuthBearer, Rationale: "Active-space protocol consistency check across points; bearer-gated stateless validation, returns ok=false + protocol_diff on change."},
	{Pattern: "/api/chemistry/qpe", Methods: "POST", Class: RouteAuthBearer, Rationale: "Executable bounded active-space QPE circuit simulation (<=4 system qubits, <=12 evaluation qubits, Gershgorin phase window, exact unitary synthesis, Aer) via the bridge; bearer-gated, no QPU spend."},
	{Pattern: "/api/chemistry/worker-batch", Methods: "POST", Class: RouteAuthBearer, Rationale: "Bounded parallel chemistry diagonalization worker batch (<=16 requests, <=8 concurrent subprocess/adapter workers, byte/timeout caps) or optional distributed matrix-free Lanczos row-block diagonalization (<=64 determinants) via the bridge; bearer-gated local compute, no QPU spend."},
	{Pattern: "/api/chemistry/pbc-dft", Methods: "POST", Class: RouteAuthBearer, Rationale: "Bounded k-point periodic Gaussian-basis PBC DFT/HF (closed-shell, <=6 atoms, <=16 k-points) via the bridge; bearer-gated classical compute, no QPU spend or plane-wave claim."},
	{Pattern: "/api/chemistry/plane-wave-dft", Methods: "POST", Class: RouteAuthBearer, Rationale: "Bounded plane-wave Kohn-Sham LDA/LSDA solver with local empty-core/Gaussian pseudopotential, optional spin/Fermi-Dirac options, and neutral-cell Ewald total/free energy (<=4 atoms, <=8 k-points, <=192 plane waves, FFT/solver caps; caller-supplied l=0..3 solid-harmonic projectors, l>=4/database absent) via the bridge; bearer-gated local compute, no QPU spend."},
	{Pattern: "/api/chemistry/publication/build", Methods: "POST", Class: RouteAuthBearer, Rationale: "Deterministic chemistry publication bundle builder (provenance/method/anchor/overclaim checks) via the bridge; bearer-gated stateless compute, no QPU spend."},
	{Pattern: "/api/chemistry/publication/verify", Methods: "POST", Class: RouteAuthBearer, Rationale: "Deterministic chemistry publication bundle and detached dual-signature verification via the bridge; bearer-gated stateless check, no QPU spend."},
	{Pattern: "/api/chemistry/publication/sign", Methods: "POST", Class: RouteAuthBearer, Rationale: "Operator-bearer-only envelope signing (inner tenant==empty check) with commissioned reviewer Ed25519+ML-DSA-65 key over a verified bundle hash; seals a ledger event, no QPU spend."},
	{Pattern: "/api/chemistry/qse", Methods: "POST", Class: RouteAuthBearer, Rationale: "Offline active-space QSE multi-root excited-state calculation via the bridge; bearer-gated compute, bounded active space, classical emulation, no QPU spend."},
	{Pattern: "/api/chemistry/embedding", Methods: "POST", Class: RouteAuthBearer, Rationale: "Fragment-localized embedding (Boys CASCI/CCSD; closed-shell/open-shell FCI and closed-shell CCSD DMET, single-/multi-fragment) via the bridge; bearer-gated local compute, gas-phase DMET/IEF-PCM Boys caps, no QPU spend."},
	{Pattern: "/api/chemistry/vibrational", Methods: "POST", Class: RouteAuthBearer, Rationale: "Harmonic finite-difference vibrational analysis (gas phase or IEF-PCM solvent) via the bridge; bearer-gated compute for 2-3 atoms, no QPU spend."},
	{Pattern: "/api/chemistry/aimd", Methods: "POST", Class: RouteAuthBearer, Rationale: "Bounded Born-Oppenheimer NVE AIMD with analytic RHF/ROHF (or adiabatic TDA/TDHF excited-state) gradients, gas phase or IEF-PCM ground-state solvent, or gas-phase closed-shell SA-CASSCF FSSH surface hopping with explicit active space and optional deterministic multi-trajectory ensemble <=8 (2-3 atoms, <=16 steps) via the bridge; bearer-gated classical compute, no QPU spend."},
	{Pattern: "/api/chemistry/nmr", Methods: "POST", Class: RouteAuthBearer, Rationale: "Bounded non-relativistic GIAO-RHF nuclear magnetic shielding tensors (closed-shell, <=4 atoms, <=20 AOs, gas phase) via the bridge; bearer-gated classical compute, no QPU spend."},
	{Pattern: "/api/chemistry/chem-bio", Methods: "POST", Class: RouteAuthBearer, Rationale: "Chem-bio ligand/protein contact context + heuristic ADMET profile; bearer-gated, safety-screened, never a binding claim."},
	{Pattern: "/api/chemistry/mlip-screen", Methods: "POST", Class: RouteAuthBearer, Rationale: "Pure-NumPy anchored MLIP screening (advisory predictions only) via the bridge; bearer-gated compute, no Torch/network."},
	{Pattern: "/api/chemistry/harness", Methods: "POST", Class: RouteAuthBearer, Rationale: "Deterministic bounded chemistry DraftPlan execution (<=3 stages, closed actions, plan-drift/safety refusal) via the bridge; bearer-gated compute."},
	{Pattern: "/api/chemistry/qec", Methods: "POST", Class: RouteAuthBearer, Rationale: "QEC-chemistry repetition-code logical/physical energy simulation via Stim; bearer-gated offline simulation, no QPU spend or hardware claim."},
	{Pattern: "/api/chemistry/sqdrift", Methods: "POST", Class: RouteAuthBearer, Rationale: "Bounded SqDRIFT stochastic compilation trajectory sampling via the bridge; bearer-gated offline simulation, <=4 qubits, no hardware claim."},
	{Pattern: "/api/chemistry/skqd", Methods: "POST", Class: RouteAuthBearer, Rationale: "Bounded circuit-level SKQD time-evolution sampling + S-CORE diagonalization via the bridge; bearer-gated offline simulation, <=8 qubits, no hardware claim."},
	{Pattern: "/api/chemistry/circuit-audit", Methods: "POST", Class: RouteAuthBearer, Rationale: "Adversarial VQE/circuit-backdoor static audit (QASM unitary directives, spectral bounds, anchor and claim consistency); bearer-gated stateless compute, no QPU spend."},
	{Pattern: "/api/chemistry/replay", Methods: "POST", Class: RouteAuthBearer, Rationale: "Deterministic replay of a recorded chemistry result from its stored canonical problem artifact; bearer-gated, verifies manifest integrity and refuses mismatches."},
	{Pattern: "/api/chemistry/admet", Methods: "GET,POST", Class: RouteAuthOpenWrite, Rationale: "Stateless molecular scoring (bridge or local RDKit rail); no spend reservation, no jobs; demo defaults labeled, interpreter named. Ledger provenance event only."},
	{Pattern: "/api/discovery/pipeline", Methods: "GET,POST,PUT", Class: RouteAuthOpenWrite, Rationale: "Stateless candidate-pipeline scoring; same posture as ADMET (no spend, no jobs; ledger provenance event only)."},
	{Pattern: "/api/discovery/plan", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Deterministic goal-to-experiment plan; stateless, no session, no spend, no jobs."},
	{Pattern: "/api/discovery/run", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Measured-discovery protocol: session-bound, sequential real experiment jobs through the normal admission/settlement rail; results are stored job payloads, never LLM synthesis."},
	{Pattern: "/api/qec/runs", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Authoritative QEC experiment attempts (qec_runs); writes require session_id + authorizeKnownSession; multi-lab unscoped reads require operator authority."},
	{Pattern: "/api/qec/runs/", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Fetch a single authoritative QEC experiment attempt by run_id, GET /proof-tools for bridge-local solver/checker availability, or POST /{run_id}/card to mint a signed/verifiable benchmark card; row routes authorize against the owning session_id and proof-tools uses lab read scope."},
	{Pattern: "/api/qec/have-we-tried", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Staged exact/near/text experiment deduplication query over qec_runs; session-scoped with operator-only cross-session reads in multi-lab mode."},
	{Pattern: "/api/qec/notebook", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Typed append-only campaign notebook entries; writes require session_id + authorizeKnownSession; reads enforce session/operator scope."},
	{Pattern: "/api/qec/spool/ingest", Methods: "POST", Class: RouteAuthBearer, Rationale: "Operator-only: cryptographically verifies and anchors air-gapped Python JSONL provenance spools confined under $KUBONA_STATE_DIR/spools into Go ledger_events."},
	{Pattern: "/api/qec/report-lint", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Read-only deterministic report linter checking reported LER values against recorded qec_runs authorized for the caller's session/tenant."},
	{Pattern: "/api/qec/claims", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Bitemporal structured scientific claims with write-time contradiction detection; writes require session_id + authorizeKnownSession; reads enforce session/operator scope."},
	{Pattern: "/api/qec/claims/", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Explicit promote/retract/supersede transition; authorizes the caller against the claim's owning session and enforces the closed status table."},
	{Pattern: "/api/qec/disputes", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "List open/resolved scientific disputes; enforces session/operator scope."},
	{Pattern: "/api/qec/disputes/", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Resolve an open scientific dispute after authorizing caller against the dispute's owning session_id."},
	{Pattern: "/api/lab/board", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Typed schema-validated multi-agent Blackboard envelopes sealed onto ledger_events; writes require session_id + authorizeKnownSession."},
	{Pattern: "/api/lab/tasks", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Durable leased multi-agent lab task queue; writes require session_id + authorizeKnownSession; reads enforce session/operator scope."},
	{Pattern: "/api/lab/tasks/lease", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Lease, heartbeat, or complete durable lab tasks scoped to authorized session_id or task owner session_id."},
	{Pattern: "/api/lab/cycle", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Run one bounded M4 Blackboard coordinator cycle with blinded review and Scribe digest; requires session_id + authorizeKnownSession."},
	{Pattern: "/api/sessions/context/restart-drill", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Execute an M2 clean-context restart drill and seal validated context checkpoints; requires session_id + authorizeKnownSession."},
	{Pattern: "/api/memory/lessons/reconcile", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "M3 feedback-gated HindsightStore lesson promotion and harmful-lesson retirement; requires session_id + authorizeKnownSession (or operator authority)."},
	{Pattern: "/api/mandates/pqc-key", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Public-key publication (encapsulation key + fingerprint); the secret never leaves the server."},
	{Pattern: "/api/mandates/pqc-verify", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/qir/compile", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Pure local circuit analysis (no bridge, no QPU, no spend, no jobs); empty input refused; bounded input."},
	{Pattern: "/api/codesign/tq", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Read-only pre-scored entries; validity stays Python-owned."},
	{Pattern: "/api/codesign/frontier", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Stateless bounded MAP-Elites frontier scoring (<=64 entries); no spend, no jobs, no ledger writes; validity stays Python-owned."},
	{Pattern: "/api/codesign/evaluate", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Stateless evaluator proxy (bounded body, ctx timeout); Python owns validation; optional session_id persists durable receipt."},
	{Pattern: "/api/codesign/evaluate-batch", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Batch twin of evaluate: same stateless proxy posture."},
	{Pattern: "/api/codesign/runs", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Session-scoped read of durable codesign evaluation receipts (authorizeKnownSession enforced)."},
	{Pattern: "/api/codesign/runs/", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Session-scoped read of a single durable codesign evaluation receipt (authorizeKnownSession enforced)."},
	{Pattern: "/api/codesign/families", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Stateless codesign op proxy: same bounded stateless posture as evaluate."},
	{Pattern: "/api/codesign/budget", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Stateless union-bound math proxy: same bounded stateless posture as evaluate."},
	{Pattern: "/api/codesign/verified", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Versioned result documents (numbers, not verdicts); read-only."},
	{Pattern: "/api/codesign/packs", Methods: "GET,POST", Class: RouteAuthOpenWrite, Rationale: "Pack registry served live; POST serves the same read as GET (raw-body passthrough, no mutation server-side); validity stays Python-owned."},
	{Pattern: "/api/codesign/packs/", Methods: "POST", Class: RouteAuthBearer, Rationale: "Pack promotion mutates pack state from scaffold to active and requires non-empty anchor_ref and proof_ref."},
	{Pattern: "/api/codesign/qec-joint", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Stateless bounded Stim/GF(2) cross-domain QEC logical-gate and magic-state factory verifier."},
	{Pattern: "/api/codesign/rerun", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Governed LLM circuit-proposal rerun: authenticated caller required (anonymous refused even in single-lab mode), attributed session required (ghosts 404), caller bound to session tenant, per-IP limiter, slow-rail idempotency, bounded steps/tokens/time/USD. BYOK cloud spend is an estimate against a local guardrail, never the QPU session cap; local providers cost zero. Bridge remains stateless."},
	{Pattern: "/api/krylov/solve", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/mitigation/apply", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/cost/settle", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/cost/summary", Methods: "GET", Class: RouteAuthPublicRead, Rationale: "Aggregate LLM cost estimates (heuristic, never metered billing); no per-session attribution recorded."},
	{Pattern: "/api/hf/search", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/hf/models/", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/hf/download", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/hf/downloads", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/hf/downloads/", Methods: "GET,POST", Class: RouteAuthBearer},
	{Pattern: "/api/agents/custom", Methods: "GET,POST", Class: RouteAuthBearerWrites, Rationale: "Listing stays public; registry create is an operator mutation gated at registration."},
	{Pattern: "/api/agents/custom/", Methods: "DELETE", Class: RouteAuthBearer},
	{Pattern: "/api/mesh/route", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "Stateless routing decision only (model choice + explanation): no jobs, no spend, no ledger writes, no secrets, no external fetch. Refuses (rather than invents) when unconfigured."},
	{Pattern: "/api/ledger/append", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Requires authenticated caller (operator bearer or lab session) and binds session_id ownership inside handleLedgerAppend."},
	{Pattern: "/api/ledger/export", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Ledger export binds caller to session tenant (unknown sessions refuse without disclosing existence)."},
	{Pattern: "/api/supervisor/abort", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/tenants", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "List: D-09 scoping (anon single-lab only; multi-lab anon 401s; lab callers see own row; bearer sees all). Create: open self-provisioning BY DESIGN (self-hosted labs; optional admin_pubkey_hex binds the first admin atomically, first write wins) behind a creation-spam limiter."},
	{Pattern: "/api/tenants/", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "By-ID read binds caller like the list: anon single-lab only, lab callers own row only (cross-lab 403), bearer all."},
	{Pattern: "/api/grants", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Lists registered UCAN grant chains visible to the caller (operator all, lab session chains involving its lab, single-lab anonymous local)."},
	{Pattern: "/api/grants/register", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/grants/revoke", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/tenant-grants", Methods: "GET", Class: RouteAuthSessionScoped, Rationale: "Lists cross-lab read grants visible to the caller's lab (or all for operator bearer)."},
	{Pattern: "/api/tenant-grants/issue", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/tenant-grants/revoke", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/obligations/open", Methods: "GET", Class: RouteAuthBearer},
	{Pattern: "/api/tasks", Methods: "GET,POST", Class: RouteAuthSessionScoped, Rationale: "Session-scoped task list/create; known sessions bind the caller before any row is touched."},
	{Pattern: "/api/tasks/batch", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "C8 plan→tasks: one idempotent batch in plan order; session-bound caller, bounded batch, same task rows/events as single create."},
	{Pattern: "/api/tasks/", Methods: "POST", Class: RouteAuthSessionScoped, Rationale: "Session-scoped task status update; the task session is bound to the caller before mutation."},
	{Pattern: "/api/obligations/", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/tenants/admin-key", Methods: "POST", Class: RouteAuthOpenWrite, Rationale: "First-admin bootstrap only while admin_pubkey_hex is empty (atomic first-write-wins, human-paced limiter; no session can exist before the first admin); rotating an already-registered key requires operator bearer/session checked inside the handler plus the current admin signed action envelope."},
	{Pattern: "/api/tenants/ceiling", Methods: "POST", Class: RouteAuthBearer, Rationale: "Spend ceiling change: owner/admin role required; a researcher member is refused."},
	{Pattern: "/api/lab-members", Methods: "GET,POST,DELETE", Class: RouteAuthBearer, Rationale: "Lab member CRUD: owner/admin role only, scoped to the caller's lab for cookie sessions."},
	{Pattern: "/api/observatory/lens/local", Methods: "GET", Class: RouteAuthBearer, Rationale: "Serves a locally cached Atlas lens frame; owner-scoped, traversal-refusing, no upstream fetch."},
	{Pattern: "/api/tenants/refund", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/tenants/autonomy", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/tenants/agentic-default", Methods: "GET,PUT", Class: RouteAuthBearer, Rationale: "Operator-owned default for the session agentic switch; a session policy overrides it. Tenant autonomy stays the authority boundary."},
	{Pattern: "/api/tenants/revoke", Methods: "POST", Class: RouteAuthBearer},
	{Pattern: "/api/tenants/status", Methods: "POST", Class: RouteAuthBearer},
}

// routePolicyForRequest resolves the policy row for an incoming request.
// Exact patterns win; trailing-slash patterns are longest-prefix matches.
func routePolicyForRequest(method, path string) (RoutePolicy, bool) {
	var best RoutePolicy
	bestLen := -1
	for _, rp := range RoutePolicies {
		pattern := rp.Pattern
		match := path == pattern
		if !match && strings.HasSuffix(pattern, "/") && strings.HasPrefix(path, pattern) {
			match = true
		}
		if !match {
			continue
		}
		methods := false
		for _, m := range strings.Split(rp.Methods, ",") {
			if strings.EqualFold(strings.TrimSpace(m), method) {
				methods = true
				break
			}
		}
		if !methods {
			continue
		}
		if len(pattern) > bestLen {
			best, bestLen = rp, len(pattern)
		}
	}
	return best, bestLen >= 0
}

// requiredOpaqueScope maps a request to the explicit opaque-token scope
// needed for it. Scoped agent tokens never receive wildcard authority.
func requiredOpaqueScope(method, path string) (string, bool) {
	rp, ok := routePolicyForRequest(method, path)
	if !ok {
		return "", false
	}
	switch rp.Class {
	case RouteAuthPublicRead, RouteAuthSignature, RouteAuthOpenWrite:
		return "", true
	case RouteAuthA2A:
		return "api:a2a", true
	default:
		if method == "GET" || method == "HEAD" {
			return "api:read", true
		}
		return "api:write", true
	}
}
