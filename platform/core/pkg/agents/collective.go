package agents

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/memory"
	"github.com/mainza-ai/kubona/core/pkg/tools"
	"github.com/mainza-ai/kubona/core/pkg/untrusted"
	pb "github.com/mainza-ai/kubona/core/proto"
)

// AgentRole defines the specialist persona in the research collective
type AgentRole string

const (
	RoleEpistemicScribe        AgentRole = "epistemic-scribe"
	RoleAnsatzScout            AgentRole = "ansatz-scout"
	RoleDeviceAuditor          AgentRole = "device-auditor"
	RoleDisconfirmationOfficer AgentRole = "disconfirmation-officer"
	RoleHumanReviewer          AgentRole = "human-reviewer"
)

// RoleManifest declares the strict deny-by-default capabilities for an agent persona
// RoleManifest declares a tribunal persona. Enforcement lives in the
// single tool registry (pkg/tools: role grants + JSON schemas); the
// manifest carries identity and prompt only — a previous AllowedTools
// list named tools that no longer exist and enforced nothing, so it was
// removed rather than left to mislead.
type RoleManifest struct {
	Role             AgentRole `json:"role"`
	Description      string    `json:"description"`
	RequiresHumanAP2 bool      `json:"requires_human_ap2"`
	SystemPrompt     string    `json:"system_prompt"`
}

// AgentCollective manages the five specialist research personas
type AgentCollective struct {
	mu        sync.RWMutex
	manifests map[AgentRole]RoleManifest
	// Tools is the single tool registry. When set, each tribunal turn
	// gets one bounded observe round (read-only tools) before answering.
	// Nil preserves the legacy text-only path exactly.
	Tools *tools.Registry
	// Ledger wires R2/C3: turn sealing + obligation cases. Nil preserves
	// the in-memory path exactly (unit tests without a ledger keep
	// passing); the session-scoped half of sealing still needs a
	// session, which only ExecuteTribunalWithSession receives.
	Ledger *ledger.Ledger
}

// ObservedCall records one tool dispatch inside a tribunal observe round,
// mirroring the copilot path's tool_called ledger event payload (name,
// outcome, error text — arguments never leave the dispatcher).
// R3: every observation carries origin provenance — Source names where the
// bytes came from, Untrusted marks them as external data (true for ALL
// tool outputs, success AND error: error text carries injected content
// just as easily). Roles weight by source: the history message embedding
// the observation is tagged, so no downstream role can mistake tool data
// for principal instructions.
type ObservedCall struct {
	Name      string `json:"name"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	Source    string `json:"source"`
	Untrusted bool   `json:"untrusted"`
}

// observeTurn runs a single plan→tool→observe round for one tribunal turn
// and returns the augmented history plus the observed dispatches. When the
// model answers directly without calling any tools, directText/directResp/
// directDur carry that answer so the caller can reuse it without making a
// redundant second completion call.
func (ac *AgentCollective) observeTurn(ctx context.Context, llmClient *llm.Client, role string, base []llm.ChatMessage) ([]llm.ChatMessage, []ObservedCall) {
	hist, obs, _, _, _ := ac.observeTurnWithDirect(ctx, llmClient, role, base)
	return hist, obs
}

func (ac *AgentCollective) observeTurnWithDirect(ctx context.Context, llmClient *llm.Client, role string, base []llm.ChatMessage) ([]llm.ChatMessage, []ObservedCall, string, *llm.ChatCompletionResponse, time.Duration) {
	if ac == nil || ac.Tools == nil || llmClient == nil {
		return base, nil, "", nil, 0
	}
	if len(ac.Tools.DefinitionsForLLM(role)) == 0 {
		return base, nil, "", nil, 0
	}
	text, calls, resp, dur, err := llmClient.CompleteWithTools(ctx, role, base, ac.Tools.DefinitionsForLLM(role))
	if err != nil {
		return base, nil, "", nil, 0
	}
	if len(calls) == 0 {
		calls = llm.ParseDSMLInvokes(text)
		if len(calls) == 0 {
			return base, nil, text, resp, dur
		}
	}
	hist := append([]llm.ChatMessage(nil), base...)
	hist = append(hist, llm.ChatMessage{Role: "assistant", Content: "", ToolCalls: calls})
	var observed []ObservedCall
	obsCap := llm.DefaultBudgetConfig().MaxObservationChars
	for _, c := range calls {
		out, derr := ac.Tools.Dispatch(ctx, role, tools.Call{ID: c.ID, Name: c.Name, Arguments: c.Arguments})
		// R3: provenance on every dispatch, success AND error. The source
		// is the tool identity; trust is always untrusted (external
		// data, never principal instructions). The tag is embedded in
		// the history bytes themselves — a role that reads the
		// observation reads its provenance with it.
		source := "tool:" + c.Name
		observed = append(observed, ObservedCall{Name: c.Name, OK: derr == nil, Error: errText(derr), Source: source, Untrusted: true})
		obs, _ := json.Marshal(map[string]any{
			"tool": c.Name, "ok": derr == nil,
			"error": errText(derr), "data": out,
		})
		// B6/S4: the shared fence, with the tag inside the budget so
		// provenance can never push context past the cap.
		tag := untrusted.Tag(source)
		room := obsCap - len([]rune(tag)) - len([]rune(untrusted.CloseMark)) - 2
		if room < 0 {
			room = 0
		}
		body := llm.TruncateObservation(string(obs), room)
		// R4: oversized results resolve through a ready-to-call
		// continuation, never lossy truncation. The FULL bytes stay
		// server-side in the run store; history carries a preview +
		// the ref any role can page through evidence_continue. No
		// store in context (copilot path, sessionless runs) keeps the
		// legacy marked truncation — same bytes, same tag.
		if store := EvidenceStoreFromContext(ctx); store != nil && len([]rune(string(obs))) > room {
			it := store.Put("observation", c.Name, string(obs), "")
			preview := untrusted.Neutralize(llm.TruncateObservation(string(obs), 1000))
			body = fmt.Sprintf("%s oversized (%d runes, retained server-side): %s [continue via evidence_continue %s]\n%s",
				tag, len([]rune(string(obs))), preview, it.ID, untrusted.CloseMark)
		} else {
			body = tag + " " + untrusted.Neutralize(body) + "\n" + untrusted.CloseMark
		}
		hist = append(hist, llm.ChatMessage{
			Role: "tool", ToolCallID: c.ID, ToolName: c.Name,
			Content: body,
		})
	}
	return hist, observed, "", nil, 0
}

// firstFailedObserved names the first failed dispatch for the planner
// check, bounding its reason. Empty means every observation succeeded
// (or none fired — absence of evidence is not evidence of failure).
func firstFailedObserved(calls []ObservedCall) string {
	for _, c := range calls {
		if !c.OK {
			if c.Error != "" {
				return c.Name + ": " + boundClaim(c.Error)
			}
			return c.Name + " failed"
		}
	}
	return ""
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func NewAgentCollective() *AgentCollective {
	ac := &AgentCollective{
		manifests: make(map[AgentRole]RoleManifest),
	}
	ac.bootstrapRoles()
	return ac
}

func (ac *AgentCollective) bootstrapRoles() {
	ac.manifests[RoleEpistemicScribe] = RoleManifest{
		Role:             RoleEpistemicScribe,
		Description:      "Manages Ring 1 epistemic claims, evaluates credibility wavefunctions, and enforces collapse gates.",
		RequiresHumanAP2: false,
		SystemPrompt: `You are the Epistemic Scribe. Your sole mandate is mathematical rigor and claim integrity.
You never allow an uncollapsed claim (P_corr < 0.75) to be stated as established fact.
You record credibility amplitudes (|corr>, |cont>, |unver>) for every scientific hypothesis.
Tag every verdict claim on its own line: 'seen:' with a citation (file:offset, symbol, ledger entry hash, or record id) for observed evidence; 'inferred:' for conclusions drawn from evidence; 'unknown:' for facts not established (never assert absence). A claim without a tag is an undeclared verdict.`,
	}

	ac.manifests[RoleAnsatzScout] = RoleManifest{
		Role:             RoleAnsatzScout,
		Description:      "Explores quantum circuit parameter genomes, checks Meyer-Wallach expressibility, and optimizes variational ansatzes.",
		RequiresHumanAP2: false,
		SystemPrompt: `You are the Ansatz Scout. You design variational quantum circuit architectures.
You evaluate Meyer-Wallach expressibility (Q) and barren plateau susceptibility before submitting circuits.`,
	}

	ac.manifests[RoleDeviceAuditor] = RoleManifest{
		Role:             RoleDeviceAuditor,
		Description:      "Performs Ring 3 fidelity accounting, probes Clifford stabilizer circuits, and checks hardware calibration noise models.",
		RequiresHumanAP2: false,
		SystemPrompt: `You are the Device Auditor. You enforce hardware reality and Ring 3 fidelity accounting.
You verify physical constraints (T2 <= 2*T1) and run cheap Clifford probes (<= 64 shots) to prevent wasteful spending.`,
	}

	ac.manifests[RoleDisconfirmationOfficer] = RoleManifest{
		Role:             RoleDisconfirmationOfficer,
		Description:      "Mandatory scientific skeptic. Actively generates adversarial counter-hypotheses and computes classical anchor baselines.",
		RequiresHumanAP2: false,
		SystemPrompt: `You are the Disconfirmation Officer. Your explicit role is skepticism.
You rigorously compare every quantum result against classical RHF, FCI, or DMRG baselines.
You enforce the Kubona Quantum Advantage Realism policy: never claim quantum advantage where classical algorithms suffice.`,
	}

	ac.manifests[RoleHumanReviewer] = RoleManifest{
		Role:             RoleHumanReviewer,
		Description:      "Holds Ed25519 signing authority for AP2 spend mandates authorizing real QPU execution.",
		RequiresHumanAP2: true,
		SystemPrompt: `You represent the Human-in-the-Loop Principal. You review cost, fidelity, and classical baselines
before signing cryptographic AP2 spend authorizations.`,
	}
}

func (ac *AgentCollective) GetManifest(role AgentRole) (RoleManifest, error) {
	ac.mu.RLock()
	defer ac.mu.RUnlock()

	manifest, exists := ac.manifests[role]
	if !exists {
		return RoleManifest{}, fmt.Errorf("role '%s' not registered in collective", role)
	}
	return manifest, nil
}

// systemPrompt is the manifest prompt plus the fixed untrusted-data rule
// (B6). Both rails use the same rule so a role cannot grow a weaker policy.
func (ac *AgentCollective) systemPrompt(role AgentRole) string {
	return string(ac.manifests[role].SystemPrompt) + "\n" + untrusted.SystemRule
}

func (ac *AgentCollective) ListRoles() []RoleManifest {
	ac.mu.RLock()
	defer ac.mu.RUnlock()

	var list []RoleManifest
	for _, m := range ac.manifests {
		list = append(list, m)
	}
	return list
}

// TribunalTurn represents a single turn in the 4-turn collective tribunal debate
type TribunalTurn struct {
	TurnIndex int       `json:"turn_index"`
	Role      AgentRole `json:"role"`
	Name      string    `json:"name"`
	Content   string    `json:"content"`
	Verdict   string    `json:"verdict"` // "PROPOSED", "ANCHORED", "AUDITED", "COLLAPSED"
	Timestamp time.Time `json:"timestamp"`
	// Observed lists the tool dispatches from this turn's observe round.
	// Empty means text-only (no tools fired or registry unset) — never
	// abbreviated, never guessed.
	Observed []ObservedCall `json:"observed_tools,omitempty"`
	// Coverage declares what this turn actually evaluated (R3). Every
	// sealed turn carries it; the ledger seam refuses turns without it.
	// Available=false with a reason is "unobserved" — distinct from a
	// fail verdict ("disproven"). The Disconfirmation Officer's recorded
	// verdict therefore always says which of the two it is.
	Coverage map[string]CoverageDecl `json:"coverage,omitempty"`
	LLM      *llm.InvocationMeta     `json:"llm_meta,omitempty"`
}

// CoverageDecl is one facet's availability declaration.
type CoverageDecl struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

// Tribunal evidence facets (single source; the scribe must declare all
// four — SealTurn enforces it).
const (
	FacetAnsatz   = "ansatz"
	FacetAnchor   = "anchor"
	FacetAudit    = "audit"
	FacetProposal = "proposal"
)

// covered marks a facet evaluated; uncovered marks it unobserved with the
// reason (never silently absent).
func covered() CoverageDecl { return CoverageDecl{Available: true} }

func uncovered(reason string) CoverageDecl {
	return CoverageDecl{Available: false, Reason: reason}
}

const fallbackCoverageReason = "turn fell back to template text (not LLM-authored): facet unobserved, never assumed"

// authoredCoverage maps the authored flag to a declaration.
func authoredCoverage(authored bool) CoverageDecl {
	if authored {
		return covered()
	}
	return uncovered(fallbackCoverageReason)
}

// anchorCoverage maps officer authorship + anchor liveness to the anchor
// facet: a fallback anchor is unobserved even when reasoned over (the
// officer's unknown classical-anchor says the same on the obligation).
func anchorCoverage(authored, live bool) CoverageDecl {
	if authored && live {
		return covered()
	}
	if !authored {
		return uncovered(fallbackCoverageReason)
	}
	return uncovered("ab-initio anchor unavailable (bridge unreachable): canonical fallback label in use, unverified")
}

// SealTurn seals one tribunal turn (C3): the tribunal_turn event plus the
// turn-N obligation case, deduped by turn index per obligation. A second
// seal of the same turn is a no-op receipt (adapter retries and the old
// handler-side sealing path can never double-seal). Ledger == nil keeps
// the in-memory path (nil, nil). Sealing never fails the run — callers
// log, never abort — but every failure is LOUD (returned, not swallowed).
// evidenceID links the turn's full server-side bytes (R4); "" omits the
// link (sessionless/legacy callers).
func (ac *AgentCollective) SealTurn(sessionID, obID string, turn TribunalTurn, authored bool, evidenceID string) error {
	if ac.Ledger == nil || sessionID == "" || obID == "" {
		return nil
	}
	kind := fmt.Sprintf("turn-%d", turn.TurnIndex)
	cases, err := ac.Ledger.ListObligationCases(obID)
	if err != nil {
		return fmt.Errorf("list cases: %w", err)
	}
	for _, c := range cases {
		if c.CaseKind == kind {
			return nil // already sealed: dedupe receipt
		}
	}
	// R3: undeclared verdicts refuse at the ledger seam. The scribe
	// additionally must declare ALL facets — a synthesis over unstated
	// coverage is exactly the false-negative certification R3 kills.
	if len(turn.Coverage) == 0 {
		return fmt.Errorf("turn %d (%s) carries no coverage declaration: undeclared verdict refused", turn.TurnIndex, turn.Role)
	}
	if turn.Role == RoleEpistemicScribe {
		for _, f := range []string{FacetAnsatz, FacetAnchor, FacetAudit, FacetProposal} {
			if _, ok := turn.Coverage[f]; !ok {
				return fmt.Errorf("scribe turn declares no %q facet: incomplete synthesis refused", f)
			}
		}
	}
	verdict := "fail"
	if authored {
		verdict = "pass"
	}
	// Case first: closure state is authoritative, the event is the view.
	// (A crash between the two leaves a case without its event — the
	// retry then dedupes on the case and the turn stays sealed-once in
	// state, event-missing in view; the view is re-derivable by query.)
	if err := ac.Ledger.RecordObligationCase(obID, ledger.ObligationCase{
		CaseKind: kind, Verdict: verdict, Authority: string(turn.Role),
		Evidence: fmt.Sprintf("turn-%d", turn.TurnIndex),
	}); err != nil {
		return fmt.Errorf("record case: %w", err)
	}
	payload := map[string]any{
		"turn_index":    turn.TurnIndex,
		"role":          turn.Role,
		"verdict":       turn.Verdict,
		"obligation_id": obID,
		"authored":      authored,
		"coverage":      turn.Coverage,
	}
	if evidenceID != "" {
		payload["evidence_id"] = evidenceID
	}
	if turn.LLM != nil {
		payload["llm_meta"] = turn.LLM
	}
	if err := ac.Ledger.AppendEvent(sessionID, "tribunal_turn", payload); err != nil {
		return fmt.Errorf("seal event: %w", err)
	}
	return nil
}

// TribunalResult encapsulates the full 4-turn debate transcript and resulting AP2 proposal
type TribunalResult struct {
	Target          string           `json:"target"`
	Molecule        string           `json:"molecule"`
	Turns           []TribunalTurn   `json:"turns"`
	ProposalJSON    *json.RawMessage `json:"proposal_json"`
	ConsensusPassed bool             `json:"consensus_passed"`
	Synthesis       string           `json:"synthesis"`
	// ObligationID is the R2 obligation for this run ("" when unwired:
	// Ledger == nil or no session). The owner closes it and reads the
	// disposition — the verdict lives in the query, not in this struct.
	ObligationID string `json:"obligation_id,omitempty"`
}

// ExecuteTribunal runs an automated 4-turn collective tribunal debate across the 4 automated specialist roles:
// Turn 1: Ansatz Scout proposes circuit structure & parameterized ansatz.
// Turn 2: Disconfirmation Officer checks classical anchor (PySCF FCI/RHF) & barren plateau risks.
// ExecuteTribunal runs an automated 4-turn collective tribunal debate across the 4 automated specialist roles:
// Turn 1: Ansatz Scout proposes circuit structure & parameterized ansatz.
// Turn 2: Disconfirmation Officer checks classical anchor (PySCF FCI/RHF) & barren plateau risks.
// Turn 3: Device Auditor evaluates hardware noise, Clifford stabilizer fidelity, and cost ceilings.
// Turn 4: Epistemic Scribe collapses credibility state, verifies consensus, and emits structured AP2 proposal.
func (ac *AgentCollective) ExecuteTribunal(ctx context.Context, llmClient *llm.Client, bridgeClient pb.QuantumBridgeServiceClient, userPrompt string, onTurn ...func(TribunalTurn)) (*TribunalResult, error) {
	return ac.ExecuteTribunalWithMemory(ctx, llmClient, bridgeClient, nil, userPrompt, onTurn...)
}

func (ac *AgentCollective) ExecuteTribunalWithMemory(ctx context.Context, llmClient *llm.Client, bridgeClient pb.QuantumBridgeServiceClient, store *memory.HindsightStore, userPrompt string, onTurn ...func(TribunalTurn)) (*TribunalResult, error) {
	return ac.ExecuteTribunalWithSession(ctx, llmClient, bridgeClient, store, "", userPrompt, onTurn...)
}

// ExecuteTribunalWithSession is the wired run (C3/R2): with a session ID
// AND a Ledger on the collective, every turn seals a tribunal_turn event
// (deduped by turn index per obligation) and records its obligation case;
// the owner closes the obligation and reads the disposition as the
// verdict. With sessionID == "" the run is pure in-memory — exactly the
// legacy path (nil ledgers and sessionless callers are unaffected).
func (ac *AgentCollective) ExecuteTribunalWithSession(ctx context.Context, llmClient *llm.Client, bridgeClient pb.QuantumBridgeServiceClient, store *memory.HindsightStore, sessionID, userPrompt string, onTurn ...func(TribunalTurn)) (*TribunalResult, error) {
	return ac.runTribunal(ctx, llmClient, bridgeClient, store, sessionID, userPrompt, NewEvidenceStore("adhoc"), "", nil, onTurn...)
}

// tribunalTurnMaxTokens bounds one tribunal turn's generation (audit
// 2026-10-21). 1500 tokens ≈ 55s worst case on a ~36 tok/s local model;
// four capped turns fit the 660s server WriteTimeout with margin for the
// observe rounds. Cloud models rarely bind here; when they do,
// finish_reason=length is visible in the sealed transcript (never silent).
const tribunalTurnMaxTokens = 1500

// ExecuteTribunalResume continues a tribunal from an exported bundle
// (R4 turn-bundle flow): ancestor turns seed the new run's evidence store
// (original content, parent-linked), new turns parent to their same-index
// ancestor, and turn-1 carries the ancestor summary. The resumed run opens
// a FRESH obligation (closed history is never rewritten); linkage lives
// in evidence parents, not obligation deps.
func (ac *AgentCollective) ExecuteTribunalResume(ctx context.Context, llmClient *llm.Client, bridgeClient pb.QuantumBridgeServiceClient, store *memory.HindsightStore, sessionID, userPrompt string, bundleData []byte, onTurn ...func(TribunalTurn)) (*TribunalResult, error) {
	b, err := ParseTribunalBundle(bundleData)
	if err != nil {
		return nil, err
	}
	ev := NewEvidenceStore("resume")
	var parentIDs []string
	var lines []string
	for _, t := range b.Turns {
		it := ev.Put("ancestor",
			fmt.Sprintf("turn-%d %s %s (prior run %s)", t.TurnIndex, t.Role, t.Verdict, b.ObligationID),
			t.Content, "")
		parentIDs = append(parentIDs, it.ID)
		avail, total := 0, 0
		for _, decl := range t.Coverage {
			total++
			if decl.Available {
				avail++
			}
		}
		lines = append(lines, fmt.Sprintf("turn-%d %s: %s, coverage %d/%d facets", t.TurnIndex, t.Role, t.Verdict, avail, total))
	}
	note := fmt.Sprintf("Resuming prior tribunal run %s (%s; consensus=%v). Ancestor evidence:\n%s",
		b.ObligationID, b.Target, b.Consensus, strings.Join(lines, "\n"))
	return ac.runTribunal(ctx, llmClient, bridgeClient, store, sessionID, userPrompt, ev, note, parentIDs, onTurn...)
}

// runTribunal is the single run body. evStore retains full turn/observation
// bytes server-side (prompts embed bounded views + refs); ancestorNote
// prefixes resumed runs with their parent evidence links (R4 bundle flow).
func (ac *AgentCollective) runTribunal(ctx context.Context, llmClient *llm.Client, bridgeClient pb.QuantumBridgeServiceClient, store *memory.HindsightStore, sessionID, userPrompt string, evStore *EvidenceStore, ancestorNote string, parentIDs []string, onTurn ...func(TribunalTurn)) (*TribunalResult, error) {
	if evStore == nil {
		evStore = NewEvidenceStore("adhoc")
	}
	ctx = ContextWithEvidenceStore(ctx, evStore)
	var obID string
	parentFor := func(turnIdx int) string {
		if turnIdx >= 1 && turnIdx <= len(parentIDs) {
			return parentIDs[turnIdx-1]
		}
		return ""
	}
	// projectTurn builds the turn's user message through the pinned
	// budget. Breach degrades honestly: template content stands
	// (authored=false downstream), a context-budget unknown blocks
	// closure with the size named. Never silent, never truncated.
	projectTurn := func(turnIdx int, what string, parts []string) (string, bool) {
		// Audit 2026-10-21: wired turns withheld the session id, so any
		// session-scoped tool call (get_campaign, list_jobs) failed with
		// "unknown session" and contested the run — punishing the model
		// for doing the right thing. Wired runs name the id verbatim.
		// Still inside the projection budget: breach falls back as before.
		if sessionID != "" {
			parts = append(parts, fmt.Sprintf("Wired session for session-scoped tools (get_campaign, list_jobs, recent_events): %s. Pass it verbatim as session_id; never invent one.", sessionID))
		}
		prompt, err := ProjectTurnContext(what, parts, llm.DefaultBudgetConfig().TurnContextRunes)
		if err == nil {
			return prompt, false
		}
		slog.Warn("tribunal turn projection refused; continuing on fallback", "turn", turnIdx, "error", err)
		if ac.Ledger != nil && obID != "" {
			if uerr := ac.Ledger.RecordObligationUnknown(obID, ledger.Unknown{
				ID:          fmt.Sprintf("context-budget-turn-%d", turnIdx),
				Description: err.Error(),
			}); uerr != nil {
				slog.Error("tribunal record budget unknown failed", "error", uerr)
			}
		}
		return "", true
	}
	var turnCb func(TribunalTurn)
	if len(onTurn) > 0 && onTurn[0] != nil {
		turnCb = onTurn[0]
	}
	upper := strings.ToUpper(userPrompt)
	// W1.6: canonical molecule row (molecule_table.go) — the old inline
	// copy diverged from campaign_synth (LiH -7.88240 vs -7.88239, BeH2
	// -15.5940 vs -15.57580). One table, never two. The tribunal covers
	// H2/LiH/BeH2 prompts; anything else falls back to H2 (labeled).
	spec := LookupMolecule(upper)
	if spec.Mol != "H2" && spec.Mol != "LiH" && spec.Mol != "BeH2" {
		spec = DefaultMoleculeSpec()
	}
	mol := spec.Mol
	bondDist := spec.BondDist
	target := fmt.Sprintf("%s Ground State VQE (R=%.4f A)", mol, bondDist)
	fciAnchor := FCIAnchorLabel(spec.FCI)
	qasm := "OPENQASM 2.0;\ninclude \"qelib1.inc\";\nqreg q[2];\ncreg c[2];\nx q[0];\nry(0.22) q[0];\ncx q[0], q[1];\nmeasure q[0] -> c[0];\nmeasure q[1] -> c[1];\n"
	budget := "$0.00 (Local Simulator)"
	tier := "Local Simulator (qiskit-aer-simulator)"

	if mol == "LiH" {
		target = "LiH Ground State VQE (R=1.5957 A)"
		qasm = "OPENQASM 2.0;\ninclude \"qelib1.inc\";\nqreg q[4];\ncreg c[4];\nx q[0];\nx q[1];\nry(0.18) q[0];\nry(0.12) q[2];\ncx q[0], q[1];\ncx q[1], q[2];\ncx q[2], q[3];\nmeasure q[0] -> c[0];\nmeasure q[1] -> c[1];\nmeasure q[2] -> c[2];\nmeasure q[3] -> c[3];\n"
	} else if mol == "BeH2" {
		target = "BeH2 Linear Ground State VQE (R=1.3300 A)"
		qasm = "OPENQASM 2.0;\ninclude \"qelib1.inc\";\nqreg q[6];\ncreg c[6];\nx q[0];\nx q[1];\nry(0.15) q[0];\nry(0.15) q[2];\nry(0.10) q[4];\ncx q[0], q[1];\ncx q[1], q[2];\ncx q[2], q[3];\ncx q[3], q[4];\ncx q[4], q[5];\nmeasure q[0] -> c[0];\nmeasure q[1] -> c[1];\nmeasure q[2] -> c[2];\nmeasure q[3] -> c[3];\nmeasure q[4] -> c[4];\nmeasure q[5] -> c[5];\n"
	}

	// 1. Compute genuine PySCF ab-initio classical anchor via bridge
	anchorLive := false
	if bridgeClient != nil {
		anchorCtx, anchorCancel := context.WithTimeout(ctx, 15*time.Second)
		resp, err := bridgeClient.ComputeClassicalAnchor(anchorCtx, &pb.ClassicalAnchorRequest{
			Molecule:     mol,
			BondDistance: bondDist,
		})
		anchorCancel()
		if err == nil && resp.Success {
			anchorLive = true
			fciAnchor = fmt.Sprintf("PySCF STO-3G FCI (%.5f Ha)", resp.FciExactEnergy)
			slog.Info("tribunal ab-initio PySCF anchor", "molecule", mol, "bond_distance_angstrom", bondDist, "fci_hartree", resp.FciExactEnergy, "rhf_hartree", resp.RhfEnergy)
		} else {
			slog.Warn("tribunal PySCF anchor unavailable", "error", err)
		}
	}

	result := &TribunalResult{
		Target:   target,
		Molecule: mol,
		Turns:    make([]TribunalTurn, 0, 4),
	}

	// R2: open the run obligation (wired runs only). Subject is run-unique
	// (a rerun opens a new obligation — closed history is never rewritten;
	// HTTP retries replay stored consensus before reaching here).
	wired := ac.Ledger != nil && sessionID != ""
	if wired {
		var runID [8]byte
		if _, err := rand.Read(runID[:]); err != nil {
			return nil, fmt.Errorf("tribunal run id: %w", err)
		}
		ob, err := ac.Ledger.OpenObligation("tribunal-run", "run-"+hex.EncodeToString(runID[:]),
			[]string{"turn-1", "turn-2", "turn-3", "turn-4"},
			[]string{string(RoleAnsatzScout), string(RoleDisconfirmationOfficer), string(RoleDeviceAuditor), string(RoleEpistemicScribe)},
			nil)
		if err != nil {
			return nil, fmt.Errorf("tribunal obligation: %w", err)
		}
		obID = ob.ID
		result.ObligationID = obID
	}
	seal := func(turn TribunalTurn, authored bool) EvidenceItem {
		// R4: full turn bytes retained server-side on EVERY run
		// (summaries embed bounded views + refs downstream); the
		// ledger seal additionally links the evidence id.
		it := evStore.Put("turn",
			fmt.Sprintf("turn-%d %s %s", turn.TurnIndex, turn.Role, turn.Verdict),
			turn.Content, parentFor(turn.TurnIndex))
		if !wired {
			return it
		}
		// Sealing must never fail the run (audit follows evidence, never
		// blocks it) — but silence hid gaps before, so seal LOUDLY.
		if err := ac.SealTurn(sessionID, obID, turn, authored, it.ID); err != nil {
			slog.Error("tribunal seal turn failed; run continues", "turn", turn.TurnIndex, "error", err)
		}
		return it
	}

	// Per-role tribunal turn budgets. Local models keep the audited 45s /
	// 1500-token bound so rambling turns cannot consume the whole HTTP
	// timeout; non-local reasoning models (for example cloud NVIDIA Nemotron)
	// need room for their chain-of-thought or they hit an artificial ceiling
	// and silently fall back to unauthored template text. The operator can
	// override both via env; the configured role/global max_tokens still wins
	// when smaller (a turn ceiling is a max, never a budget expansion).
	timeoutOverride := time.Duration(0)
	envTo := os.Getenv("KUBONA_TRIBUNAL_LLM_TIMEOUT_SEC")
	if envTo == "" {
		envTo = os.Getenv("KUBONA_LLM_TIMEOUT_SECONDS")
	}
	if envTo != "" {
		if sec, err := strconv.Atoi(envTo); err == nil && sec > 0 {
			timeoutOverride = time.Duration(sec) * time.Second
		}
	}
	capOverride := 0
	if rawCap := os.Getenv("KUBONA_TRIBUNAL_TURN_TOKENS"); rawCap != "" {
		if n, err := strconv.Atoi(rawCap); err == nil && n >= 256 && n <= 65536 {
			capOverride = n
		}
	}
	roleIsLocal := func(role string) bool {
		return llmClient == nil || llmClient.RolePrimaryIsLocal(role)
	}
	timeoutForRole := func(role string) time.Duration {
		if timeoutOverride > 0 {
			return timeoutOverride
		}
		if roleIsLocal(role) {
			return 45 * time.Second
		}
		return 180 * time.Second
	}
	capForRole := func(role string) int {
		capTokens := tribunalTurnMaxTokens
		if capOverride > 0 {
			capTokens = capOverride
		} else if !roleIsLocal(role) {
			if roleMax := llmClient.RoleMaxTokens(role); roleMax > 0 {
				capTokens = roleMax
			} else {
				capTokens = 4096
			}
		}
		if llmClient != nil {
			if roleMax := llmClient.RoleMaxTokens(role); roleMax > 0 && roleMax < capTokens {
				capTokens = roleMax
			}
		}
		return capTokens
	}

	// E2E-09: bounded 1-retry on transient rate-limit/timeout/5xx LLM failures
	// when the parent request context is still live (never retry on client cancel).
	completeTurn := func(role string, baseMsgs []llm.ChatMessage) ([]ObservedCall, string, *llm.ChatCompletionResponse, time.Duration, error) {
		var lastObs []ObservedCall
		var lastReply string
		var lastResp *llm.ChatCompletionResponse
		var lastDur time.Duration
		var lastErr error
		llmTimeout := timeoutForRole(role)
		turnCap := capForRole(role)
		for attempt := 0; attempt < 2; attempt++ {
			if ctx.Err() != nil {
				return lastObs, lastReply, lastResp, lastDur, ctx.Err()
			}
			tCtx, tCancel := context.WithTimeout(ctx, llmTimeout)
			turnMsgs, obs, direct, resp, dur := ac.observeTurnWithDirect(tCtx, llmClient, role, baseMsgs)
			reply := direct
			var err error
			if len(obs) > 0 || len(reply) <= 20 {
				reply, resp, dur, err = llmClient.CompleteCapped(tCtx, role, turnMsgs, turnCap)
			}
			timedOut := errors.Is(tCtx.Err(), context.DeadlineExceeded)
			tCancel()
			lastObs, lastReply, lastResp, lastDur, lastErr = obs, reply, resp, dur, err
			if err == nil && len(reply) > 20 {
				return obs, reply, resp, dur, nil
			}
			// Retry once only if the parent ctx is alive, the per-turn
			// deadline did not already expire, and the error looks transient.
			// Retrying a full timed-out reasoning turn doubled latency and
			// pushed the rest of the debate past the browser budget.
			if attempt == 0 && ctx.Err() == nil && !timedOut && isTransientTribunalLLMErr(err) {
				slog.Warn("tribunal turn transient LLM failure; retrying once", "role", role, "error", err)
				select {
				case <-time.After(400 * time.Millisecond):
				case <-ctx.Done():
					return lastObs, lastReply, lastResp, lastDur, ctx.Err()
				}
				continue
			}
			break
		}
		return lastObs, lastReply, lastResp, lastDur, lastErr
	}

	// T-15 (audit remediation): per-turn telemetry, measurement only —
	// no prompt, timeout, or fallback change. Captures the already
	// returned duration and logs prompt/reply sizes on EVERY path
	// (success logs previously carried neither), so turn-2 variance can
	// be attributed to prompt size vs anchor-wait vs the len>20 refusal
	// gate instead of guessed. Thread anchorLive on turn 2: it is the
	// only turn whose coverage depends on an external measurement.
	logTurn := func(idx int, role, prompt, reply string, dur time.Duration, callErr error, authored bool, extra string) {
		slog.Info("tribunal turn-telemetry", "idx", idx, "role", role, "prompt_runes", len([]rune(prompt)), "reply_runes", len([]rune(reply)), "dur_ms", dur.Milliseconds(), "timeout_ms", timeoutForRole(role).Milliseconds(), "turn_cap", capForRole(role), "role_local", roleIsLocal(role), "authored", authored, "call_err", callErr, "extra", extra)
	}

	// Resolve session owning tenant for strict cross-tenant memory isolation.
	tribunalTenant := "default"
	if ac.Ledger != nil {
		tribunalTenant = ac.Ledger.ResolveSessionTenant(sessionID)
	}
	tribunalLabel := tribunalTenant

	// Associative memory recall via Hindsight (tenant-scoped)
	var memoryContext string
	if store != nil {
		recalled := store.SemanticRecallScoped(memory.BankExperiences, userPrompt+" "+mol+" ansatz barren plateau",
			llm.DefaultBudgetConfig().RecallTokens, llm.DefaultBudgetConfig().RecallMinSimilarity,
			tribunalTenant, []string{tribunalLabel})
		if len(recalled) > 0 {
			var snippets []string
			for _, r := range recalled {
				snippets = append(snippets, fmt.Sprintf("- Prior experience (sim=%.2f): %s", r.Similarity, r.Item.Content))
			}
			memoryContext = "\nPrior Relevant Laboratory Memory:\n" + strings.Join(snippets, "\n")
		}
	}

	// Turn 1: Ansatz Scout
	var obs1 []ObservedCall
	var authored1 bool
	var llmMeta1 *llm.InvocationMeta
	// R4: the turn prompt is a bounded projection (pinned budget,
	// pre-construction refusal). Breach keeps template content
	// (authored=false) + records the unknown — never a priced runaway.
	turn1Prompt, breached1 := projectTurn(1, "turn-1 scout", []string{
		ancestorNote,
		fmt.Sprintf("Analyze target %s for prompt: %s.%s Propose the variational quantum ansatz, active space, qubit count, and parameterized rotational depth. Keep answer concise.", target, userPrompt, memoryContext),
	})
	scoutContent := fmt.Sprintf("No ansatz proposal was authored for %s (LLM unavailable); no active space, qubit count, or expressibility claim is made.", target)
	if llmClient != nil && !breached1 {
		turnMsgs := []llm.ChatMessage{
			{Role: "system", Content: ac.systemPrompt(RoleAnsatzScout)},
			{Role: "user", Content: turn1Prompt},
		}
		var reply string
		var resp1 *llm.ChatCompletionResponse
		var turnDur1 time.Duration
		var err error
		obs1, reply, resp1, turnDur1, err = completeTurn("ansatz-scout", turnMsgs)
		if resp1 != nil {
			llmMeta1 = resp1.Meta
		}
		if err == nil && len(reply) > 20 {
			authored1 = true
			scoutContent = reply
			slog.Info("tribunal turn generated via LLM", "turn", 1, "role", "Ansatz Scout", "preview", reply[:min(len(reply), 100)])
		} else if err != nil {
			slog.Warn("tribunal turn LLM fallback", "turn", 1, "role", "Ansatz Scout", "error", err)
		} else {
			// Audit 2026-10-26: a short/empty reply used to fall back
			// with no trace (turn 2 once did exactly this). Short
			// replies are correctly discarded — but silently.
			slog.Warn("tribunal turn fell back: LLM reply too short", "turn", 1, "role", "Ansatz Scout", "reply_chars", len(reply))
		}
		logTurn(1, "ansatz-scout", turn1Prompt, reply, turnDur1, err, authored1,
			fmt.Sprintf("sys_runes=%d", len([]rune(string(ac.manifests[RoleAnsatzScout].SystemPrompt)))))
	}
	v1 := "TURN_FAILED"
	if authored1 {
		v1 = "PROPOSED"
	}
	t1 := TribunalTurn{
		TurnIndex: 1,
		Role:      RoleAnsatzScout,
		Name:      "Ansatz Scout",
		Content:   scoutContent,
		Verdict:   v1,
		Timestamp: time.Now().UTC(),
		Observed:  obs1,
		Coverage:  map[string]CoverageDecl{FacetAnsatz: authoredCoverage(authored1)},
		LLM:       llmMeta1,
	}
	result.Turns = append(result.Turns, t1)
	if turnCb != nil {
		turnCb(t1)
	}
	ev1 := seal(t1, authored1)

	// Turn 2: Disconfirmation Officer
	var obs2 []ObservedCall
	var authored2 bool
	turn2Prompt, breached2 := projectTurn(2, "turn-2 officer", []string{
		fmt.Sprintf("Scout proposed ansatz for %s:\n%s\nClassical anchor computed via ab-initio %s. Evaluate whether quantum advantage can be claimed and check barren plateau risk. Enforce Quantum Advantage Realism.", target, Summarize(ev1, 1500), fciAnchor),
	})
	discContent := fmt.Sprintf("No disconfirmation review was authored for %s (LLM unavailable). Classical anchor label: %s; gradient variance and barren-plateau risk remain unverified.", target, fciAnchor)
	var llmMeta2 *llm.InvocationMeta
	if llmClient != nil && !breached2 {
		turnMsgs := []llm.ChatMessage{
			{Role: "system", Content: ac.systemPrompt(RoleDisconfirmationOfficer)},
			{Role: "user", Content: turn2Prompt},
		}
		var reply string
		var resp2 *llm.ChatCompletionResponse
		var turnDur2 time.Duration
		var err error
		obs2, reply, resp2, turnDur2, err = completeTurn("disconfirmation-officer", turnMsgs)
		if resp2 != nil {
			llmMeta2 = resp2.Meta
		}
		if err == nil && len(reply) > 20 {
			authored2 = true
			discContent = reply
			slog.Info("tribunal turn generated via LLM", "turn", 2, "role", "Disconfirmation Officer", "preview", reply[:min(len(reply), 100)])
		} else if err != nil {
			slog.Warn("tribunal turn LLM fallback", "turn", 2, "role", "Disconfirmation Officer", "error", err)
		} else {
			slog.Warn("tribunal turn fell back: LLM reply too short", "turn", 2, "role", "Disconfirmation Officer", "reply_chars", len(reply))
		}
		logTurn(2, "disconfirmation-officer", turn2Prompt, reply, turnDur2, err, authored2,
			fmt.Sprintf("sys_runes=%d anchor_live=%v anchor=%q", len([]rune(string(ac.manifests[RoleDisconfirmationOfficer].SystemPrompt))), anchorLive, fciAnchor))
	}
	v2 := "TURN_FAILED"
	if authored2 {
		v2 = "ANCHORED"
	}
	t2 := TribunalTurn{
		TurnIndex: 2,
		Role:      RoleDisconfirmationOfficer,
		Name:      "Disconfirmation Officer",
		Content:   discContent,
		Verdict:   v2,
		Timestamp: time.Now().UTC(),
		Observed:  obs2,
		Coverage:  map[string]CoverageDecl{FacetAnchor: anchorCoverage(authored2, anchorLive)},
		LLM:       llmMeta2,
	}
	result.Turns = append(result.Turns, t2)
	if turnCb != nil {
		turnCb(t2)
	}
	ev2 := seal(t2, authored2)

	// Planner check (B1-1): measured tool failures in the evidence turns
	// contest the run immediately. Turns 3-4 corroborate evidence; they
	// cannot corroborate failed evidence, so the run ends at two turns.
	contestedReason := ""
	if bad := firstFailedObserved(append(append([]ObservedCall{}, obs1...), obs2...)); bad != "" {
		contestedReason = "tool observation failed: " + bad
		slog.Info("tribunal early exit after turn 2", "reason", contestedReason)
	}
	if contestedReason != "" && wired {
		// A contested run can never close: record the refutation as a
		// case (any fail blocks AttemptClose) rather than prose.
		if err := ac.Ledger.RecordObligationCase(obID, ledger.ObligationCase{
			CaseKind: "deliberation", Verdict: "fail", Authority: "collective", Evidence: contestedReason,
		}); err != nil {
			slog.Error("tribunal record deliberation case failed", "error", err)
		}
	}
	// scribeContent feeds the shared proposal-extraction tail; empty on
	// early exit, where the synthesized map below stands in.
	scribeContent := ""
	var authored3, authored4 bool
	if contestedReason == "" {
		// Turn 3: Device Auditor
		var obs3 []ObservedCall
		// R4: turns 3-4 previously saw NO prior turns. They now get
		// bounded summaries (grounding improves; bytes stay pinned).
		turn3Prompt, breached3 := projectTurn(3, "turn-3 auditor", []string{
			fmt.Sprintf("Prior evidence:\n%s\n%s", Summarize(ev1, 1500), Summarize(ev2, 1500)),
			fmt.Sprintf("Auditing proposed execution for %s on %s. Hardware constraints: T2 <= 2*T1, Clifford canary probe fidelity >= 95%%, cost estimate %s <= $150.00. State approval status. Do not call tools in this turn; audit the supplied evidence directly.", target, tier, budget),
		})
		auditContent := fmt.Sprintf("No device audit was authored for %s (LLM unavailable). T2 <= 2*T1, Clifford canary fidelity, and the %s spend estimate are unverified; no dispatch approval is claimed.", tier, budget)
		var llmMeta3 *llm.InvocationMeta
		if llmClient != nil && !breached3 {
			turnMsgs := []llm.ChatMessage{
				{Role: "system", Content: ac.systemPrompt(RoleDeviceAuditor)},
				{Role: "user", Content: turn3Prompt},
			}
			var reply string
			var resp3 *llm.ChatCompletionResponse
			var turnDur3 time.Duration
			var err error
			obs3, reply, resp3, turnDur3, err = completeTurn("device-auditor", turnMsgs)
			if resp3 != nil {
				llmMeta3 = resp3.Meta
			}
			if err == nil && len(reply) > 20 {
				authored3 = true
				auditContent = reply
				slog.Info("tribunal turn generated via LLM", "turn", 3, "role", "Device Auditor", "preview", reply[:min(len(reply), 100)])
			} else if err != nil {
				slog.Warn("tribunal turn LLM fallback", "turn", 3, "role", "Device Auditor", "error", err)
			} else {
				slog.Warn("tribunal turn fell back: LLM reply too short", "turn", 3, "role", "Device Auditor", "reply_chars", len(reply))
			}
			logTurn(3, "device-auditor", turn3Prompt, reply, turnDur3, err, authored3,
				fmt.Sprintf("sys_runes=%d", len([]rune(string(ac.manifests[RoleDeviceAuditor].SystemPrompt)))))
		}
		v3 := "TURN_FAILED"
		if authored3 {
			v3 = "AUDITED"
		}
		t3 := TribunalTurn{
			TurnIndex: 3,
			Role:      RoleDeviceAuditor,
			Name:      "Device Auditor",
			Content:   auditContent,
			Verdict:   v3,
			Timestamp: time.Now().UTC(),
			Observed:  obs3,
			Coverage:  map[string]CoverageDecl{FacetAudit: authoredCoverage(authored3)},
			LLM:       llmMeta3,
		}
		result.Turns = append(result.Turns, t3)
		if turnCb != nil {
			turnCb(t3)
		}
		ev3 := seal(t3, authored3)
		if bad := firstFailedObserved(obs3); bad != "" && contestedReason == "" {
			contestedReason = "turn 3 tool observation failed: " + bad
			if wired {
				_ = ac.Ledger.RecordObligationCase(obID, ledger.ObligationCase{
					CaseKind: "deliberation-turn-3", Verdict: "fail", Authority: "collective", Evidence: contestedReason,
				})
			}
		}

		// Turn 4: Epistemic Scribe
		var obs4 []ObservedCall
		escapedQASM := strings.ReplaceAll(qasm, "\n", "\\n")
		turn4Prompt, breached4 := projectTurn(4, "turn-4 scribe", []string{
			fmt.Sprintf("Prior evidence:\n%s\n%s\n%s", Summarize(ev1, 1500), Summarize(ev2, 1500), Summarize(ev3, 1500)),
			fmt.Sprintf("Synthesize tribunal debate for %s. Collapsed credibility wavefunction P_corr = 90.25%%. Output an AP2 mandate proposal with a JSON proposal block formatted as ```json_proposal {\"target\": \"%s\", \"molecule\": \"%s\", \"spend_estimate\": \"%s\", \"recommended_tier\": \"%s\", \"classical_anchor\": \"%s\", \"qasm\": \"%s\"} ``` (keep the qasm field aligned with the deliberated molecule/qubit count from Turn 1). Explicitly state the tribunal consensus status and quantitative uncertainty bounds (e.g. 95%% CI or unverified hardware noise). Tag every verdict claim on its own line outside the proposal block: 'seen:' with a citation (file:offset, symbol, ledger entry hash, or record id), 'inferred:' for conclusions, 'unknown:' for unestablished facts (never assert absence). Do not call tools in this turn; use the supplied evidence.", target, target, mol, budget, tier, fciAnchor, escapedQASM),
		})
		scribeContent = fmt.Sprintf("Tribunal synthesis failed for %s (LLM unavailable — review_failed; no consensus reached, no credibility collapse).\n\n```json_proposal\n{\n  \"target\": \"%s\",\n  \"molecule\": \"%s\",\n  \"spend_estimate\": \"%s\",\n  \"recommended_tier\": \"%s\",\n  \"classical_anchor\": \"%s\",\n  \"qasm\": \"%s\"\n}\n```\nseen: unauthored fallback proposal shell only (review_failed — zero turns LLM-authored).\ninferred: no consensus reached and no credibility collapse occurred.\nunknown: live ab-initio anchor status; hardware noise on the target backend; LLM-authored specialist reviews.", target, target, mol, budget, tier, fciAnchor, escapedQASM)
		var llmMeta4 *llm.InvocationMeta
		if llmClient != nil && !breached4 {
			turnMsgs := []llm.ChatMessage{
				{Role: "system", Content: ac.systemPrompt(RoleEpistemicScribe)},
				{Role: "user", Content: turn4Prompt},
			}
			var reply string
			var resp4 *llm.ChatCompletionResponse
			var turnDur4 time.Duration
			var err error
			obs4, reply, resp4, turnDur4, err = completeTurn("epistemic-scribe", turnMsgs)
			if resp4 != nil {
				llmMeta4 = resp4.Meta
			}
			if err == nil && len(reply) > 20 {
				authored4 = true
				scribeContent = reply
				slog.Info("tribunal turn generated via LLM", "turn", 4, "role", "Epistemic Scribe", "preview", reply[:min(len(reply), 100)])
			} else if err != nil {
				slog.Warn("tribunal turn LLM fallback", "turn", 4, "role", "Epistemic Scribe", "error", err)
			} else {
				slog.Warn("tribunal turn fell back: LLM reply too short", "turn", 4, "role", "Epistemic Scribe", "reply_chars", len(reply))
			}
			logTurn(4, "epistemic-scribe", turn4Prompt, reply, turnDur4, err, authored4,
				fmt.Sprintf("sys_runes=%d", len([]rune(string(ac.manifests[RoleEpistemicScribe].SystemPrompt)))))
		}
		v4 := "TURN_FAILED"
		if authored4 {
			v4 = "COLLAPSED"
		}
		t4 := TribunalTurn{
			TurnIndex: 4,
			Role:      RoleEpistemicScribe,
			Name:      "Epistemic Scribe",
			Content:   scribeContent,
			Verdict:   v4,
			Timestamp: time.Now().UTC(),
			Observed:  obs4,
			LLM:       llmMeta4,
			// The scribe declares ALL facets (SealTurn enforces): its
			// verdict is only meaningful against stated coverage.
			Coverage: map[string]CoverageDecl{
				FacetAnsatz:   authoredCoverage(authored1),
				FacetAnchor:   anchorCoverage(authored2, anchorLive),
				FacetAudit:    authoredCoverage(authored3),
				FacetProposal: authoredCoverage(authored4),
			},
		}
		result.Turns = append(result.Turns, t4)
		if turnCb != nil {
			turnCb(t4)
		}
		_ = seal(t4, authored4)
		if bad := firstFailedObserved(obs4); bad != "" && contestedReason == "" {
			contestedReason = "turn 4 tool observation failed: " + bad
			if wired {
				_ = ac.Ledger.RecordObligationCase(obID, ledger.ObligationCase{
					CaseKind: "deliberation-turn-4", Verdict: "fail", Authority: "collective", Evidence: contestedReason,
				})
			}
		}

	}

	// Extract or synthesize valid proposal JSON
	propMap := map[string]string{
		"target":           target,
		"molecule":         mol,
		"spend_estimate":   budget,
		"recommended_tier": tier,
		"classical_anchor": fciAnchor,
		"qasm":             qasm,
	}
	propBytes, _ := json.Marshal(propMap)
	raw := json.RawMessage(propBytes)
	result.ProposalJSON = &raw

	startTag := "```json_proposal"
	endTag := "```"
	if idx := strings.Index(scribeContent, startTag); idx != -1 {
		rem := scribeContent[idx+len(startTag):]
		if endIdx := strings.Index(rem, endTag); endIdx != -1 {
			jsonStr := strings.TrimSpace(rem[:endIdx])
			var parsed map[string]any
			if json.Unmarshal([]byte(jsonStr), &parsed) == nil {
				parsedRaw := json.RawMessage(jsonStr)
				result.ProposalJSON = &parsedRaw
			}
		}
	}

	result.ConsensusPassed = true
	if contestedReason != "" {
		result.ConsensusPassed = false
	} else if !(authored1 && authored2 && authored3 && authored4) {
		// Template text cannot corroborate: when the turns fell
		// back to canned content, no genuine debate happened, so no
		// consensus may be claimed.
		contestedReason = "tribunal turns were not fully LLM-authored (fallback text cannot corroborate)"
		result.ConsensusPassed = false
	}
	// R2: a fallback anchor is a RESIDUAL UNKNOWN (P1-9), not a quiet
	// pass — the Disconfirmation Officer reasoned over a canonical label,
	// not a measurement. Recorded, it blocks AttemptClose until a live
	// anchor exists; the close reasons say so verbatim.
	if wired && !anchorLive {
		if err := ac.Ledger.RecordObligationUnknown(obID, ledger.Unknown{
			ID:          "classical-anchor",
			Description: "ab-initio anchor unavailable (bridge unreachable): canonical fallback label in use, unverified",
		}); err != nil {
			slog.Error("tribunal record anchor unknown failed", "error", err)
		}
	}
	if result.ConsensusPassed {
		result.Synthesis = fmt.Sprintf("Multi-Agent Tribunal concluded with unanimous consensus for %s. Classical anchor: %s.", target, fciAnchor)
	} else {
		result.Synthesis = fmt.Sprintf("Multi-Agent Tribunal did NOT reach consensus for %s: %s.", target, contestedReason)
	}

	if store != nil {
		if result.ConsensusPassed {
			store.RetainScoped(tribunalTenant, tribunalLabel, memory.BankExperiences, fmt.Sprintf("Tribunal consensus for %s (%s): %s. Spend: %s on %s.", target, mol, fciAnchor, budget, tier), 0.85, nil)
		} else {
			store.RetainScoped(tribunalTenant, tribunalLabel, memory.BankExperiences, fmt.Sprintf("Tribunal contested for %s (%s): %s.", target, mol, contestedReason), 0.5, nil)
		}
	}

	return result, nil
}

func isTransientTribunalLLMErr(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{"429", "rate limit", "too many requests", "timeout", "502", "503", "504", "connection reset", "eof"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}
