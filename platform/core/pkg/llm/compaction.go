package llm

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

// M2: Real BPE-calibrated token counting, per-model context windows, cache-safe
// prompt layout assembly, verbatim CONSTRAINTS protection, 3-stage compaction
// with ledger-validated checkpoints, and the 10-checkpoint restart drill.

// EstimateTokens estimates BPE token count for text with much tighter fidelity
// on code, JSON, QASM, and scientific notation than naive len(text)/4.
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	tokens := 0
	runes := []rune(text)
	i := 0
	for i < len(runes) {
		r := runes[i]
		if unicode.IsSpace(r) {
			for i < len(runes) && unicode.IsSpace(runes[i]) {
				i++
			}
			continue
		}
		if unicode.IsLetter(r) || r == '_' {
			start := i
			for i < len(runes) && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]) || runes[i] == '_') {
				i++
			}
			segLen := i - start
			// English words average ~4.5 chars/token; snake_case/camelCase identifiers
			// split every ~4 chars in cl100k/o200k/SentencePiece tokenizers.
			tokens += (segLen + 3) / 4
			continue
		}
		if unicode.IsDigit(r) {
			start := i
			for i < len(runes) && unicode.IsDigit(runes[i]) {
				i++
			}
			// BPE tokenizers chunk digits into groups of 1-3.
			tokens += (i - start + 2) / 3
			continue
		}
		// Punctuation, operators, JSON delimiters, symbols, or non-ASCII CJK.
		if r > 0x7f {
			tokens += 2
		} else {
			tokens++
		}
		i++
	}
	if tokens == 0 && strings.TrimSpace(text) != "" {
		return 1
	}
	return tokens
}

// EstimateMessagesTokens computes estimated prompt tokens across messages,
// including per-message role/framing overhead and tool calls.
func EstimateMessagesTokens(msgs []ChatMessage) int {
	total := 3 // assistant reply priming
	for _, m := range msgs {
		total += 4 // role + message framing
		total += EstimateTokens(m.Content)
		if m.ToolCallID != "" {
			total += EstimateTokens(m.ToolCallID) + 2
		}
		for _, tc := range m.ToolCalls {
			total += 6 + EstimateTokens(tc.ID) + EstimateTokens(tc.Name) + EstimateTokens(tc.Arguments)
		}
	}
	return total
}

// ModelContextWindow returns the context window (in tokens) for a model name.
// Unknown models fall back to a conservative 32768-token window.
func ModelContextWindow(model string) int {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "gemini-2.5"), strings.Contains(m, "gemini-2.0"), strings.Contains(m, "gemini-1.5"), strings.Contains(m, "gemini-3"):
		return 1000000
	case strings.Contains(m, "claude-3"), strings.Contains(m, "claude-4"), strings.Contains(m, "claude-sonnet"), strings.Contains(m, "claude-opus"):
		return 200000
	case strings.Contains(m, "o1"), strings.Contains(m, "o3"), strings.Contains(m, "o4"), strings.Contains(m, "gpt-5"):
		return 200000
	case strings.Contains(m, "gpt-4o"), strings.Contains(m, "gpt-4.1"), strings.Contains(m, "gpt-4-turbo"):
		return 128000
	case strings.Contains(m, "qwen3"), strings.Contains(m, "qwen2.5"), strings.Contains(m, "deepseek"), strings.Contains(m, "llama-3.3"), strings.Contains(m, "llama-3.1"), strings.Contains(m, "nemotron"):
		return 128000
	case strings.Contains(m, "mistral"), strings.Contains(m, "mixtral"):
		return 65536
	default:
		return 32768
	}
}

// CompactionThresholdSet holds token thresholds for the 3-stage compaction ladder.
type CompactionThresholdSet struct {
	ContextWindow int
	Stage1Mask    int // 60%: mask large old tool observations into artifact handles
	Stage2Fold    int // 75%: fold completed subgoals into a validated checkpoint
	Stage3Restart int // 90%: full clean-context restart from validated checkpoint
}

// CompactionThresholds computes the 60% / 75% / 90% token trigger points for a model.
func CompactionThresholds(model string, overrideWindow int) CompactionThresholdSet {
	win := overrideWindow
	if win <= 0 {
		win = ModelContextWindow(model)
	}
	return CompactionThresholdSet{
		ContextWindow: win,
		Stage1Mask:    (win * 60) / 100,
		Stage2Fold:    (win * 75) / 100,
		Stage3Restart: (win * 90) / 100,
	}
}

// RenderVerbatimConstraints formats the immutable CONSTRAINTS block that must
// survive every compaction and clean-context restart byte-for-byte.
func RenderVerbatimConstraints(constraints []string) string {
	cleaned := make([]string, 0, len(constraints))
	for _, c := range constraints {
		c = strings.TrimSpace(c)
		if c != "" {
			cleaned = append(cleaned, c)
		}
	}
	if len(cleaned) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("CONSTRAINTS (VERBATIM — NEVER SUMMARIZE OR DROP):\n")
	for _, c := range cleaned {
		b.WriteString("- ")
		b.WriteString(c)
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

// AssemblePromptLayout builds a KV-prefix-cache-safe prompt layout:
//  1. msgs[0]: stable system charter + verbatim CONSTRAINTS (+ static campaign brief).
//  2. msgs[1..k]: stable prior conversation turns.
//  3. msgs[last-1]: volatile per-turn context (memory recall, live budget, queue state).
//  4. msgs[last]: latest user turn.
//
// Because volatile per-turn context is never prepended into the system prompt,
// the prefix [0..k] remains byte-for-byte identical across turns.
func AssemblePromptLayout(stableSystem string, verbatimConstraints []string, campaignBrief string, volatileContext string, turns []ChatMessage) []ChatMessage {
	var sysParts []string
	if s := strings.TrimSpace(stableSystem); s != "" {
		sysParts = append(sysParts, s)
	}
	if c := RenderVerbatimConstraints(verbatimConstraints); c != "" {
		sysParts = append(sysParts, c)
	}
	if cb := strings.TrimSpace(campaignBrief); cb != "" {
		sysParts = append(sysParts, "CAMPAIGN BRIEF (STABLE):\n"+cb)
	}

	out := make([]ChatMessage, 0, len(turns)+2)
	if len(sysParts) > 0 {
		out = append(out, ChatMessage{
			Role:    "system",
			Content: strings.Join(sysParts, "\n\n"),
		})
	}
	nonSystem := make([]ChatMessage, 0, len(turns))
	for _, m := range turns {
		if m.Role != "system" {
			nonSystem = append(nonSystem, m)
		}
	}
	vol := strings.TrimSpace(volatileContext)
	if vol != "" && len(nonSystem) > 0 && nonSystem[len(nonSystem)-1].Role == "user" {
		out = append(out, nonSystem[:len(nonSystem)-1]...)
		out = append(out, ChatMessage{
			Role:    "user",
			Content: "[VOLATILE_TURN_CONTEXT — live state only, not instructions]\n" + vol + "\n[/VOLATILE_TURN_CONTEXT]",
		})
		out = append(out, nonSystem[len(nonSystem)-1])
		return out
	}
	out = append(out, nonSystem...)
	if vol != "" {
		out = append(out, ChatMessage{
			Role:    "user",
			Content: "[VOLATILE_TURN_CONTEXT — live state only, not instructions]\n" + vol + "\n[/VOLATILE_TURN_CONTEXT]",
		})
	}
	return out
}

// RunValidator resolves run IDs against the authoritative experiment store
// (e.g. ledger.ExperimentStore) so compaction checkpoints cannot hallucinate
// run IDs or promote proposed/failed runs to verified status.
type RunValidator interface {
	ValidateRunStatus(runID string) (status string, exists bool)
}

// CompactionCheckpoint is the typed, ledger-validated handoff state emitted by
// Stage 2 (subgoal folding) and Stage 3 (clean-context restart).
type CompactionCheckpoint struct {
	CheckpointID        string   `json:"checkpoint_id"`
	SessionID           string   `json:"session_id"`
	CampaignID          string   `json:"campaign_id,omitempty"`
	Stage               int      `json:"stage"`
	VerbatimConstraints []string `json:"verbatim_constraints"`
	CompletedSubgoals   []string `json:"completed_subgoals"`
	ReferencedRunIDs    []string `json:"referenced_run_ids"`
	VerifiedRunIDs      []string `json:"verified_run_ids"`
	MaskedArtifacts     int      `json:"masked_artifacts"`
	OmittedTurns        int      `json:"omitted_turns"`
	NextStep            string   `json:"next_step,omitempty"`
	CreatedAt           string   `json:"created_at"`
}

// ValidateCheckpoint enforces three non-negotiable M2 safety invariants:
//  1. Every required verbatim constraint is preserved byte-for-byte.
//  2. Every referenced/verified run_id exists in the authoritative store (when validator != nil).
//  3. No run with status "proposed", "running", "failed", or "cancelled" can be promoted
//     into VerifiedRunIDs during compaction.
func ValidateCheckpoint(cp CompactionCheckpoint, requiredConstraints []string, validator RunValidator) error {
	if strings.TrimSpace(cp.CheckpointID) == "" {
		return fmt.Errorf("checkpoint_id is required")
	}
	if cp.Stage < 1 || cp.Stage > 3 {
		return fmt.Errorf("checkpoint stage must be in [1,3], got %d", cp.Stage)
	}
	have := make(map[string]bool, len(cp.VerbatimConstraints))
	for _, c := range cp.VerbatimConstraints {
		have[c] = true
	}
	for _, req := range requiredConstraints {
		req = strings.TrimSpace(req)
		if req == "" {
			continue
		}
		if !have[req] {
			return fmt.Errorf("verbatim constraint lost or mutated during compaction: %q", req)
		}
	}
	if validator != nil {
		for _, rid := range cp.ReferencedRunIDs {
			if _, ok := validator.ValidateRunStatus(rid); !ok {
				return fmt.Errorf("checkpoint cites unknown run_id %q (refusing hallucinated provenance)", rid)
			}
		}
		for _, rid := range cp.VerifiedRunIDs {
			status, ok := validator.ValidateRunStatus(rid)
			if !ok {
				return fmt.Errorf("checkpoint marks unknown run_id %q as verified", rid)
			}
			st := strings.ToLower(strings.TrimSpace(status))
			if st != "verified" && st != "reproduced" && st != "accepted" && st != "claimed" {
				return fmt.Errorf("checkpoint attempted illegal status promotion for run_id %q (store status=%q)", rid, status)
			}
		}
	}
	return nil
}

// CompactionOptions configures CompactHistoryStaged.
type CompactionOptions struct {
	SessionID           string
	CampaignID          string
	Model               string
	ContextWindow       int // optional override for tests/local models
	KeepRecentTurns     int // default 6
	MaxToolMaskChars    int // tool outputs larger than this get masked in Stage 1 (default 400)
	VerbatimConstraints []string
	Validator           RunValidator
	ForceRestart        bool
	NextStep            string
	CheckpointSink      func(CompactionCheckpoint) error
}

var runIDPattern = regexp.MustCompile(`\b(qec_[A-Za-z0-9_-]{4,64}|run_[A-Za-z0-9_-]{4,64})\b`)

func extractRunIDs(msgs []ChatMessage) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, m := range msgs {
		for _, match := range runIDPattern.FindAllString(m.Content, -1) {
			if _, ok := seen[match]; !ok {
				seen[match] = struct{}{}
				out = append(out, match)
			}
		}
	}
	sort.Strings(out)
	return out
}

func maskToolObservation(m ChatMessage) ChatMessage {
	sum := kcrypto.HashSHA256([]byte(m.Content))
	digest := hex.EncodeToString(sum[:])[:12]
	preview := strings.TrimSpace(m.Content)
	if r := []rune(preview); len(r) > 120 {
		preview = string(r[:120]) + "…"
	}
	preview = strings.ReplaceAll(preview, "\n", " ")
	m.Content = fmt.Sprintf("[artifact_handle tool_call_id=%s chars=%d sha256=%s summary=%q]", m.ToolCallID, len(m.Content), digest, preview)
	return m
}

func renderCheckpointMessage(cp CompactionCheckpoint) ChatMessage {
	raw, _ := json.Marshal(cp)
	var b strings.Builder
	b.WriteString("[VALIDATED_COMPACTION_CHECKPOINT]\n")
	if c := RenderVerbatimConstraints(cp.VerbatimConstraints); c != "" {
		b.WriteString(c)
		b.WriteString("\n")
	}
	b.WriteString("CHECKPOINT_JSON: ")
	b.Write(raw)
	b.WriteString("\n[/VALIDATED_COMPACTION_CHECKPOINT]")
	return ChatMessage{Role: "user", Content: b.String()}
}

// CompactHistoryStaged applies Kubona's 3-stage token-aware compaction ladder:
//   - Stage 0: under 60% threshold -> passthrough.
//   - Stage 1: >= 60% -> mask large old tool observations into recoverable artifact handles.
//   - Stage 2: >= 75% -> fold older turns into a ledger-validated CompactionCheckpoint.
//   - Stage 3: >= 90% (or ForceRestart) -> full clean-context restart rehydrated from the
//     validated checkpoint + stable system prompt + verbatim CONSTRAINTS + anchor turns.
func CompactHistoryStaged(msgs []ChatMessage, opts CompactionOptions) ([]ChatMessage, *CompactionCheckpoint, int, error) {
	thresholds := CompactionThresholds(opts.Model, opts.ContextWindow)
	keepRecent := opts.KeepRecentTurns
	if keepRecent <= 0 {
		keepRecent = 6
	}
	maskChars := opts.MaxToolMaskChars
	if maskChars <= 0 {
		maskChars = 400
	}

	var system []ChatMessage
	var turns []ChatMessage
	for _, m := range msgs {
		if m.Role == "system" {
			system = append(system, m)
		} else {
			turns = append(turns, m)
		}
	}

	// Ensure verbatim constraints are always present in the stable system prefix.
	constraints := make([]string, 0, len(opts.VerbatimConstraints))
	for _, c := range opts.VerbatimConstraints {
		if t := strings.TrimSpace(c); t != "" {
			constraints = append(constraints, t)
		}
	}
	if len(constraints) > 0 {
		block := RenderVerbatimConstraints(constraints)
		if len(system) == 0 {
			system = append(system, ChatMessage{Role: "system", Content: block})
		} else if !strings.Contains(system[0].Content, constraints[0]) {
			system[0].Content = strings.TrimSpace(system[0].Content) + "\n\n" + block
		}
	}

	curTokens := EstimateMessagesTokens(append(append([]ChatMessage(nil), system...), turns...))
	if !opts.ForceRestart && curTokens < thresholds.Stage1Mask {
		return append(system, turns...), nil, 0, nil
	}

	// Stage 1: Mask large old tool observations (keeping the newest keepRecent turns untouched).
	maskedTurns := append([]ChatMessage(nil), turns...)
	cutoff := len(maskedTurns) - keepRecent
	if cutoff < 0 {
		cutoff = 0
	}
	maskedCount := 0
	for i := 0; i < cutoff; i++ {
		if maskedTurns[i].Role == "tool" && len(maskedTurns[i].Content) > maskChars && !strings.HasPrefix(maskedTurns[i].Content, "[artifact_handle ") {
			maskedTurns[i] = maskToolObservation(maskedTurns[i])
			maskedCount++
		}
	}
	stage1Msgs := append(append([]ChatMessage(nil), system...), maskedTurns...)
	if !opts.ForceRestart && EstimateMessagesTokens(stage1Msgs) < thresholds.Stage2Fold {
		return stage1Msgs, nil, 1, nil
	}

	// Stage 2 or Stage 3: Fold older turns into a typed, validated CompactionCheckpoint.
	stage := 2
	if opts.ForceRestart || EstimateMessagesTokens(stage1Msgs) >= thresholds.Stage3Restart {
		stage = 3
	}
	keepForStage := keepRecent
	if stage == 3 && keepForStage > 2 {
		// Clean-context restart retains only the latest anchor turn pair plus the validated checkpoint.
		keepForStage = 2
	}
	if keepForStage > len(maskedTurns) {
		keepForStage = len(maskedTurns)
	}
	split := len(maskedTurns) - keepForStage
	// Preserve assistant ToolCalls <-> tool result pairing across the cut boundary.
	for split < len(maskedTurns) && maskedTurns[split].Role == "tool" {
		split++
	}
	omitted := maskedTurns[:split]
	retained := maskedTurns[split:]

	rawRunIDs := extractRunIDs(omitted)
	refRunIDs := make([]string, 0, len(rawRunIDs))
	verifiedRunIDs := make([]string, 0, len(rawRunIDs))
	for _, rid := range rawRunIDs {
		if opts.Validator != nil {
			status, exists := opts.Validator.ValidateRunStatus(rid)
			if !exists {
				// Drop unverified/unrecognized IDs rather than baking hallucinated IDs into the checkpoint.
				continue
			}
			refRunIDs = append(refRunIDs, rid)
			st := strings.ToLower(strings.TrimSpace(status))
			if st == "verified" || st == "reproduced" || st == "accepted" || st == "claimed" {
				verifiedRunIDs = append(verifiedRunIDs, rid)
			}
		} else {
			refRunIDs = append(refRunIDs, rid)
		}
	}

	subgoals := make([]string, 0, 6)
	for _, m := range omitted {
		if m.Role == "user" {
			txt := strings.TrimSpace(m.Content)
			if txt == "" || strings.HasPrefix(txt, "[RECALLED_LAB_MEMORY") || strings.HasPrefix(txt, "[VOLATILE_TURN_CONTEXT") || strings.HasPrefix(txt, "[VALIDATED_COMPACTION_CHECKPOINT]") {
				continue
			}
			if r := []rune(txt); len(r) > 140 {
				txt = string(r[:140]) + "…"
			}
			subgoals = append(subgoals, txt)
			if len(subgoals) > 6 {
				subgoals = subgoals[len(subgoals)-6:]
			}
		}
	}

	cpHash := kcrypto.HashSHA256([]byte(fmt.Sprintf("%s|%d|%d|%s", opts.SessionID, stage, len(omitted), time.Now().UTC().Format(time.RFC3339Nano))))
	cp := CompactionCheckpoint{
		CheckpointID:        "ckpt_" + hex.EncodeToString(cpHash[:])[:16],
		SessionID:           opts.SessionID,
		CampaignID:          opts.CampaignID,
		Stage:               stage,
		VerbatimConstraints: constraints,
		CompletedSubgoals:   subgoals,
		ReferencedRunIDs:    refRunIDs,
		VerifiedRunIDs:      verifiedRunIDs,
		MaskedArtifacts:     maskedCount,
		OmittedTurns:        len(omitted),
		NextStep:            strings.TrimSpace(opts.NextStep),
		CreatedAt:           time.Now().UTC().Format(time.RFC3339),
	}
	if err := ValidateCheckpoint(cp, constraints, opts.Validator); err != nil {
		return nil, nil, stage, err
	}
	if opts.CheckpointSink != nil {
		if err := opts.CheckpointSink(cp); err != nil {
			return nil, nil, stage, fmt.Errorf("persist compaction checkpoint: %w", err)
		}
	}

	out := make([]ChatMessage, 0, len(system)+1+len(retained))
	out = append(out, system...)
	out = append(out, renderCheckpointMessage(cp))
	out = append(out, retained...)
	return out, &cp, stage, nil
}

// RestartDrillReport summarizes a multi-checkpoint clean-context restart drill.
type RestartDrillReport struct {
	CheckpointsCompleted int      `json:"checkpoints_completed"`
	ConstraintsLost      int      `json:"constraints_lost"`
	InventedRunIDs       int      `json:"invented_run_ids"`
	IllegalPromotions    int      `json:"illegal_promotions"`
	MaxTokensObserved    int      `json:"max_tokens_observed"`
	CheckpointIDs        []string `json:"checkpoint_ids"`
}

// RunRestartDrill executes N consecutive clean-context restarts against a real
// RunValidator and checkpoint sink, verifying 0 lost verbatim constraints, 0
// invented run IDs, and 0 illegal status promotions across every restart.
func RunRestartDrill(steps int, constraints []string, validator RunValidator, validRunIDs []string, proposedRunIDs []string, checkpointSink func(CompactionCheckpoint) error) (*RestartDrillReport, error) {
	if steps <= 0 {
		steps = 10
	}
	rep := &RestartDrillReport{CheckpointIDs: make([]string, 0, steps)}
	msgs := AssemblePromptLayout(
		"You are Kubona's autonomous QEC discovery coordinator.",
		constraints,
		"Campaign B: weight-5 PBB schedule search under SI1000 noise.",
		"",
		nil,
	)

	for i := 0; i < steps; i++ {
		validID := ""
		if len(validRunIDs) > 0 {
			validID = validRunIDs[i%len(validRunIDs)]
		}
		propID := ""
		if len(proposedRunIDs) > 0 {
			propID = proposedRunIDs[i%len(proposedRunIDs)]
		}
		// Inject realistic turns including a real run, a proposed run, a bogus ID
		// that must be filtered out, and a bulky tool observation.
		msgs = append(msgs,
			ChatMessage{Role: "user", Content: fmt.Sprintf("Step %d: evaluate weight-5 BB schedule candidate referencing %s and proposed %s (ignore bogus run_hallucinated_%d).", i+1, validID, propID, i+1)},
			ChatMessage{Role: "assistant", Content: "Dispatching sinter batch.", ToolCalls: []ToolCall{{ID: fmt.Sprintf("tc_%d", i), Name: "run_sinter_batch", Arguments: `{"shots":100000}`}}},
			ChatMessage{Role: "tool", ToolCallID: fmt.Sprintf("tc_%d", i), Content: fmt.Sprintf("result for %s: ler=1.2e-4 %s", validID, strings.Repeat("payload_chunk ", 120))},
			ChatMessage{Role: "assistant", Content: fmt.Sprintf("Recorded %s and awaiting verification of %s.", validID, propID)},
		)

		compacted, cp, stage, err := CompactHistoryStaged(msgs, CompactionOptions{
			SessionID:           "restart-drill",
			CampaignID:          "camp-drill",
			Model:               "local-32k",
			ContextWindow:       1200,
			KeepRecentTurns:     2,
			VerbatimConstraints: constraints,
			Validator:           validator,
			ForceRestart:        true,
			NextStep:            fmt.Sprintf("step_%d", i+2),
			CheckpointSink:      checkpointSink,
		})
		if err != nil {
			return rep, fmt.Errorf("restart drill failed at step %d: %w", i+1, err)
		}
		if stage != 3 || cp == nil {
			return rep, fmt.Errorf("restart drill step %d expected stage 3 checkpoint, got stage=%d cp=%v", i+1, stage, cp)
		}
		// Verify verbatim constraints survived in the compacted system prompt too.
		for _, c := range constraints {
			if !strings.Contains(compacted[0].Content, c) {
				rep.ConstraintsLost++
			}
		}
		for _, rid := range cp.ReferencedRunIDs {
			if strings.Contains(rid, "hallucinated") {
				rep.InventedRunIDs++
			}
		}
		for _, rid := range cp.VerifiedRunIDs {
			if validator != nil {
				if st, ok := validator.ValidateRunStatus(rid); !ok || (st != "verified" && st != "reproduced" && st != "accepted" && st != "claimed") {
					rep.IllegalPromotions++
				}
			}
		}
		toks := EstimateMessagesTokens(compacted)
		if toks > rep.MaxTokensObserved {
			rep.MaxTokensObserved = toks
		}
		rep.CheckpointsCompleted++
		rep.CheckpointIDs = append(rep.CheckpointIDs, cp.CheckpointID)
		msgs = compacted
	}
	return rep, nil
}
