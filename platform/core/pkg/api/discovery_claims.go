package api

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/qec"
)

func discoveryClaimsSubpath(id string) (sessionID, rest string, ok bool) {
	const marker = "/discovery-claims"
	idx := strings.Index(id, marker)
	if idx <= 0 {
		return "", "", false
	}
	after := id[idx+len(marker):]
	if after != "" && !strings.HasPrefix(after, "/") {
		return "", "", false
	}
	return id[:idx], strings.TrimPrefix(after, "/"), true
}

// isTrustedDiscoverySignoffKey enforces N1 (P0): Gate-7 Ed25519 sign-off MUST
// match either the tenant's commissioned AdminPubkeyHex or the host's
// commissioned reviewer/operator Ed25519 public key — never an arbitrary
// caller-generated keypair.
func (s *Server) isTrustedDiscoverySignoffKey(tenantID, pubkeyHex string) (bool, int, string) {
	pk := strings.TrimSpace(pubkeyHex)
	if pk == "" {
		return false, http.StatusBadRequest, "operator_pubkey_hex is required"
	}
	hasTrustAnchor := false
	if s.tenantMgr != nil {
		if lab, err := s.tenantMgr.GetTenant(tenantID); err == nil && strings.TrimSpace(lab.AdminPubkeyHex) != "" {
			hasTrustAnchor = true
			if strings.EqualFold(strings.TrimSpace(lab.AdminPubkeyHex), pk) {
				return true, http.StatusOK, ""
			}
		}
	}
	if keyringPathFromEnv() != "" || s.reviewerKeyConfigured || ephemeralAllowed() {
		keys := s.reviewerVerifyKeys()
		if len(keys) > 0 {
			hasTrustAnchor = true
			if s.isReviewerPublicKey(pk) {
				return true, http.StatusOK, ""
			}
		}
	}
	if !hasTrustAnchor {
		return false, http.StatusServiceUnavailable, "no commissioned tenant admin or reviewer Ed25519 key is configured on this host"
	}
	return false, http.StatusForbidden, "operator_pubkey_hex is not a commissioned tenant admin or reviewer key"
}

func parseJSONObject(raw []byte) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func asBoolField(m map[string]any, key string) (bool, bool) {
	v, ok := m[key]
	if !ok {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func asFloatField(m map[string]any, key string) (float64, bool) {
	v, ok := m[key]
	if !ok {
		return 0, false
	}
	f, ok := v.(float64)
	return f, ok
}

func asStringField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func isCompletedJobStatus(st string) bool {
	s := strings.TrimSpace(st)
	return strings.EqualFold(s, "completed") || strings.EqualFold(s, "JOB_STATUS_COMPLETED")
}

type discoveryClaimCreateReq struct {
	ClaimID               string `json:"claim_id"`
	Kind                  string `json:"kind"` // "qec_code" (default) | "circuit"
	CodeName              string `json:"code_name"`
	EvalJobID             string `json:"eval_job_id"`
	SimJobID              string `json:"sim_job_id"`
	BaselineSimJobID      string `json:"baseline_sim_job_id"`
	HeldOutSimJobID       string `json:"held_out_sim_job_id"`
	HeldOutBaselineSimJob string `json:"held_out_baseline_sim_job_id"`
	ReproSimJobID         string `json:"repro_sim_job_id"`
	Summary               string `json:"summary"`
	// Phase 1 CircuitClaim fields (kind="circuit")
	EvalRunID     string `json:"eval_run_id"`
	BaselineRunID string `json:"baseline_run_id"`
	ReproRunID    string `json:"repro_run_id"`
	HeldOutRunID  string `json:"held_out_run_id"`
}

// knownPublishedCircuits mirrors kubona/codesign/claims.py BUILTIN_PUBLISHED_CIRCUITS
// for server-side C6 novelty enforcement (preventing textbook circuits from claiming T1_VERIFIED).
type knownCircuitEntry struct {
	Name       string
	SpecKind   string
	CanonJSON  string
	ArtifactID string
}

type kickmixOp struct {
	Gate   string
	Qubits []int
	Cond   []int
}

func isSelfInverseGate(g string) bool {
	switch g {
	case "x", "y", "z", "h", "cx", "cnot", "cz", "ccx", "toffoli", "swap":
		return true
	default:
		return false
	}
}

func normalizeKickmixOp(op kickmixOp) kickmixOp {
	g := strings.ToLower(strings.TrimSpace(op.Gate))
	if g == "cnot" {
		g = "cx"
	} else if g == "toffoli" {
		g = "ccx"
	}
	qs := append([]int(nil), op.Qubits...)
	cond := append([]int(nil), op.Cond...)
	sort.Ints(cond)
	switch g {
	case "cz", "swap":
		sort.Ints(qs)
	case "ccx":
		if len(qs) == 3 && qs[0] > qs[1] {
			qs[0], qs[1] = qs[1], qs[0]
		}
	}
	return kickmixOp{Gate: g, Qubits: qs, Cond: cond}
}

func kickmixOpEqual(a, b kickmixOp) bool {
	if a.Gate != b.Gate || len(a.Qubits) != len(b.Qubits) || len(a.Cond) != len(b.Cond) {
		return false
	}
	for i := range a.Qubits {
		if a.Qubits[i] != b.Qubits[i] {
			return false
		}
	}
	for i := range a.Cond {
		if a.Cond[i] != b.Cond[i] {
			return false
		}
	}
	return true
}

func kickmixOpsCommute(a, b kickmixOp) bool {
	// Two CX gates with the same target and disjoint controls commute (e.g. xor2).
	if a.Gate == "cx" && b.Gate == "cx" && len(a.Cond) == 0 && len(b.Cond) == 0 &&
		len(a.Qubits) == 2 && len(b.Qubits) == 2 &&
		a.Qubits[1] == b.Qubits[1] && a.Qubits[0] != b.Qubits[0] &&
		a.Qubits[0] != b.Qubits[1] && b.Qubits[0] != a.Qubits[1] {
		return true
	}
	// Disjoint support sets always commute.
	sup := make(map[int]struct{}, len(a.Qubits)+len(a.Cond))
	for _, q := range a.Qubits {
		sup[q] = struct{}{}
	}
	for _, q := range a.Cond {
		sup[q] = struct{}{}
	}
	for _, q := range b.Qubits {
		if _, hit := sup[q]; hit {
			return false
		}
	}
	for _, q := range b.Cond {
		if _, hit := sup[q]; hit {
			return false
		}
	}
	return true
}

func kickmixOpKey(op kickmixOp) string {
	b, _ := json.Marshal([]any{op.Gate, op.Qubits, op.Cond})
	return string(b)
}

// canonicalizeKickmixJSON parses a Kickmix artifact JSON array, cancels
// self-inverse pairs across commuting gates, and sorts adjacent commuting
// gates into a deterministic normal form (R1 fix: defeats identity padding).
func canonicalizeKickmixJSON(raw string) (string, bool) {
	var rawOps [][]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &rawOps); err != nil || len(rawOps) == 0 {
		return "", false
	}
	ops := make([]kickmixOp, 0, len(rawOps))
	for _, item := range rawOps {
		if len(item) < 2 {
			return "", false
		}
		var gate string
		var qubits []int
		var cond []int
		if err := json.Unmarshal(item[0], &gate); err != nil {
			return "", false
		}
		if err := json.Unmarshal(item[1], &qubits); err != nil {
			return "", false
		}
		if len(item) >= 3 {
			_ = json.Unmarshal(item[2], &cond)
		}
		ops = append(ops, normalizeKickmixOp(kickmixOp{Gate: gate, Qubits: qubits, Cond: cond}))
	}

	// Fixed-point self-inverse cancellation across commuting gates + commuting sort
	for changed := true; changed; {
		changed = false
		for i := 0; i < len(ops); i++ {
			if !isSelfInverseGate(ops[i].Gate) {
				continue
			}
			for j := i + 1; j < len(ops); j++ {
				if kickmixOpEqual(ops[i], ops[j]) {
					ops = append(ops[:j], ops[j+1:]...)
					ops = append(ops[:i], ops[i+1:]...)
					changed = true
					break
				}
				if !kickmixOpsCommute(ops[i], ops[j]) {
					break
				}
			}
			if changed {
				break
			}
		}
		if !changed {
			for i := 0; i+1 < len(ops); i++ {
				if kickmixOpsCommute(ops[i], ops[i+1]) && kickmixOpKey(ops[i]) > kickmixOpKey(ops[i+1]) {
					ops[i], ops[i+1] = ops[i+1], ops[i]
					changed = true
				}
			}
		}
	}

	out := make([][]any, len(ops))
	for i, op := range ops {
		qOut := op.Qubits
		if qOut == nil {
			qOut = []int{}
		}
		cOut := op.Cond
		if cOut == nil {
			cOut = []int{}
		}
		out[i] = []any{op.Gate, qOut, cOut}
	}
	b, _ := json.Marshal(out)
	sum := kcrypto.HashSHA256(b)
	return hex.EncodeToString(sum[:]), true
}

func knownPublishedCircuits() []knownCircuitEntry {
	entries := []knownCircuitEntry{
		{Name: "and2_single_ccx", SpecKind: "and2", CanonJSON: `[["ccx",[0,1,2],[]]]`},
		{Name: "copy1_single_cx", SpecKind: "copy1", CanonJSON: `[["cx",[0,1],[]]]`},
		{Name: "xor2_two_cx", SpecKind: "xor2", CanonJSON: `[["cx",[0,2],[]],["cx",[1,2],[]]]`},
		{Name: "cz_phase_single_cz", SpecKind: "cz-phase", CanonJSON: `[["cz",[0,1],[]]]`},
		{Name: "steane_7_cnot", SpecKind: "steane-cnot", CanonJSON: `[["cx",[0,7],[]],["cx",[1,8],[]],["cx",[2,9],[]],["cx",[3,10],[]],["cx",[4,11],[]],["cx",[5,12],[]],["cx",[6,13],[]]]`},
	}
	for i := range entries {
		if h, ok := canonicalizeKickmixJSON(entries[i].CanonJSON); ok {
			entries[i].ArtifactID = h
		} else {
			sum := kcrypto.HashSHA256([]byte(entries[i].CanonJSON))
			entries[i].ArtifactID = hex.EncodeToString(sum[:])
		}
	}
	return entries
}

func intPow(base, exp int) int {
	res := 1
	for i := 0; i < exp; i++ {
		res *= base
	}
	return res
}

// deriveServerSideCircuitClaim enforces ALL CircuitClaim gates C0-C6 strictly
// from durable, session-scoped codesign_runs rows (Phase 1 + C1/C8 hardening:
// unified discovery_claims table, exhaustive eps=0, re-derived TQ, held-out C5,
// and known-circuit novelty C6).
func (s *Server) deriveServerSideCircuitClaim(
	sessionID string,
	req discoveryClaimCreateReq,
) (qec.DiscoveryClaimRecord, error) {
	claimID := strings.TrimSpace(req.ClaimID)
	codeName := strings.TrimSpace(req.CodeName)
	evalRunID := strings.TrimSpace(req.EvalRunID)
	baseRunID := strings.TrimSpace(req.BaselineRunID)
	reproRunID := strings.TrimSpace(req.ReproRunID)
	heldOutRunID := strings.TrimSpace(req.HeldOutRunID)

	evalRun, err := s.ledger.GetCodesignRun(sessionID, evalRunID)
	if err != nil {
		return qec.DiscoveryClaimRecord{}, fmt.Errorf("eval_run_id %q not found in session %q", evalRunID, sessionID)
	}
	c0 := evalRun.ArtifactSHA256 != "" && evalRun.SpecKind != ""
	// Decision A2: exhaustive equivalence only (verification_method == "exhaustive" and eps == 0)
	c1 := evalRun.Valid && evalRun.VerificationMethod == "exhaustive" && evalRun.EpsBound == 0
	c1Reason := "ok"
	if !evalRun.Valid {
		c1Reason = "not_equivalent"
	} else if !c1 {
		c1Reason = "non_exhaustive_not_claimable"
	}

	// C2 (C8 fix): non-vacuous TQ re-derivation (TQ == toffoli * peak_qubits^kappa)
	c2 := false
	c2Reason := "invalid_cost_parameters"
	expectedTQ := -1
	if evalRun.Kappa >= 1 && evalRun.Kappa <= 3 && evalRun.PeakQubits > 0 && evalRun.Toffoli >= 0 {
		expectedTQ = evalRun.Toffoli * intPow(evalRun.PeakQubits, evalRun.Kappa)
		if evalRun.TQ == expectedTQ {
			c2 = true
			c2Reason = "ok"
		} else {
			c2Reason = fmt.Sprintf("tq_mismatch (got=%d, expected=%d)", evalRun.TQ, expectedTQ)
		}
	}

	c3 := false
	c3Reason := "missing_baseline_run"
	if baseRunID != "" && baseRunID != evalRunID {
		baseRun, bErr := s.ledger.GetCodesignRun(sessionID, baseRunID)
		if bErr != nil {
			return qec.DiscoveryClaimRecord{}, fmt.Errorf("baseline_run_id %q not found in session %q", baseRunID, sessionID)
		}
		if baseRun.SpecKind != evalRun.SpecKind || baseRun.Kappa != evalRun.Kappa {
			c3Reason = "baseline_spec_or_kappa_mismatch"
		} else if !baseRun.Valid {
			c3Reason = "baseline_invalid"
		} else {
			betterTQ := evalRun.TQ < baseRun.TQ
			betterTDepth := evalRun.ToffoliDepth < baseRun.ToffoliDepth && evalRun.TQ <= baseRun.TQ
			betterQ := evalRun.PeakQubits < baseRun.PeakQubits && evalRun.TQ <= baseRun.TQ
			if betterTQ || betterTDepth || betterQ {
				c3 = true
				c3Reason = "ok"
			} else {
				c3Reason = "no_frontier_advantage"
			}
		}
	}

	c4 := false
	c4Reason := "missing_repro_run"
	var reproSeed int
	hasRepro := false
	if reproRunID != "" && reproRunID != evalRunID {
		reproRun, rErr := s.ledger.GetCodesignRun(sessionID, reproRunID)
		if rErr != nil {
			return qec.DiscoveryClaimRecord{}, fmt.Errorf("repro_run_id %q not found in session %q", reproRunID, sessionID)
		}
		reproSeed = reproRun.Seed
		hasRepro = true
		if reproRun.ArtifactSHA256 != evalRun.ArtifactSHA256 {
			c4Reason = "artifact_mismatch"
		} else if reproRun.Seed == evalRun.Seed {
			c4Reason = "repro_seed_not_distinct"
		} else if !reproRun.Valid || reproRun.VerificationMethod != "exhaustive" || reproRun.EpsBound != 0 {
			c4Reason = "repro_not_exhaustive_valid"
		} else {
			c4 = true
			c4Reason = "ok"
		}
	}

	// C5 (C1 fix): held-out verification run required (distinct run & seed, exhaustive, matching artifact)
	c5 := false
	c5Reason := "missing_held_out_run"
	if heldOutRunID != "" && heldOutRunID != evalRunID && heldOutRunID != reproRunID {
		heldRun, hErr := s.ledger.GetCodesignRun(sessionID, heldOutRunID)
		if hErr != nil {
			return qec.DiscoveryClaimRecord{}, fmt.Errorf("held_out_run_id %q not found in session %q", heldOutRunID, sessionID)
		}
		if heldRun.ArtifactSHA256 != evalRun.ArtifactSHA256 {
			c5Reason = "held_out_artifact_mismatch"
		} else if heldRun.SpecKind != evalRun.SpecKind {
			c5Reason = "held_out_spec_mismatch"
		} else if heldRun.Seed == evalRun.Seed || (hasRepro && heldRun.Seed == reproSeed) {
			c5Reason = "held_out_seed_not_distinct"
		} else if !heldRun.Valid || heldRun.VerificationMethod != "exhaustive" || heldRun.EpsBound != 0 {
			c5Reason = "held_out_not_exhaustive_valid"
		} else {
			c5 = true
			c5Reason = "ok"
		}
	}

	// C6 (C1 + R1 fix): novelty vs known published circuits using canonical
	// normal form (cancels self-inverse padding and commutes disjoint gates).
	c6 := true
	c6Reason := "novel"
	matchedKnown := ""
	canonHash, hasCanon := canonicalizeKickmixJSON(evalRun.ArtifactJSON)
	for _, kc := range knownPublishedCircuits() {
		if kc.SpecKind != evalRun.SpecKind {
			continue
		}
		if kc.ArtifactID == evalRun.ArtifactSHA256 || (hasCanon && kc.ArtifactID == canonHash) {
			c6 = false
			matchedKnown = kc.Name
			c6Reason = "known_published_circuit:" + kc.Name
			break
		}
	}

	allPassed := c0 && c1 && c2 && c3 && c4 && c5 && c6
	gatesObj := map[string]any{
		"gate0_valid":       map[string]any{"passed": c0, "eval_run_id": evalRunID, "artifact_sha256": evalRun.ArtifactSHA256},
		"gate1_equivalence": map[string]any{"passed": c1, "reason": c1Reason, "verification_method": evalRun.VerificationMethod, "eps_bound": evalRun.EpsBound},
		"gate2_cost":        map[string]any{"passed": c2, "reason": c2Reason, "toffoli": evalRun.Toffoli, "peak_qubits": evalRun.PeakQubits, "tq": evalRun.TQ, "expected_tq": expectedTQ, "kappa": evalRun.Kappa},
		"gate3_frontier":    map[string]any{"passed": c3, "reason": c3Reason, "baseline_run_id": baseRunID},
		"gate4_reproduced":  map[string]any{"passed": c4, "reason": c4Reason, "repro_run_id": reproRunID},
		"gate5_held_out":    map[string]any{"passed": c5, "reason": c5Reason, "held_out_run_id": heldOutRunID},
		"gate6_novelty":     map[string]any{"passed": c6, "reason": c6Reason, "matched_known": matchedKnown},
	}

	artPayload := map[string]any{
		"claim_id":        claimID,
		"session_id":      sessionID,
		"kind":            "circuit",
		"code_name":       codeName,
		"spec_kind":       evalRun.SpecKind,
		"eval_run_id":     evalRunID,
		"baseline_run_id": baseRunID,
		"repro_run_id":    reproRunID,
		"held_out_run_id": heldOutRunID,
		"artifact_sha256": evalRun.ArtifactSHA256,
	}
	artBytes, _ := json.Marshal(artPayload)
	artSum := kcrypto.HashSHA256(artBytes)
	artHex := hex.EncodeToString(artSum[:])

	gatesBytes, _ := json.Marshal(gatesObj)
	gatesSum := kcrypto.HashSHA256(gatesBytes)
	gatesHex := hex.EncodeToString(gatesSum[:])

	tier := "T3_SAMPLED"
	cred := "L2"
	if allPassed {
		tier = "T1_VERIFIED"
		cred = "L4"
	}

	return qec.DiscoveryClaimRecord{
		ClaimID:         claimID,
		SessionID:       sessionID,
		Kind:            "circuit",
		CodeName:        codeName,
		Status:          qec.ClaimCandidate,
		EvidenceTier:    tier,
		CredibilityTier: cred,
		ArtifactSHA256:  artHex,
		GatesDigest:     gatesHex,
		Gates0To6Passed: allPassed,
		Summary:         req.Summary,
		GateReportJSON:  string(gatesBytes),
	}, nil
}

func (s *Server) loadCompletedSimJob(sessionID, jobID, label string) (map[string]any, error) {
	id := strings.TrimSpace(jobID)
	if id == "" {
		return nil, nil
	}
	job, err := s.jobRunner.GetJob(id)
	if err != nil || job == nil || job.SessionID != sessionID || !isCompletedJobStatus(job.Status.String()) || job.JobType != "qec_memory_sim" {
		return nil, fmt.Errorf("%s %q must be a completed qec_memory_sim job in session %q", label, id, sessionID)
	}
	res := parseJSONObject(job.ResultJSON)
	if res == nil {
		return nil, fmt.Errorf("%s %q has empty or invalid result_json", label, id)
	}
	return res, nil
}

func extractSimPhysicalRate(res map[string]any) (float64, bool) {
	if v, ok := asFloatField(res, "p_physical"); ok && v > 0 {
		return v, true
	}
	if noise, ok := res["noise"].(map[string]any); ok {
		for _, k := range []string{"p_2q", "p_physical", "p"} {
			if v, ok := asFloatField(noise, k); ok && v > 0 {
				return v, true
			}
		}
	}
	return 0, false
}

func extractSimNoiseModel(res map[string]any) string {
	if s := asStringField(res, "noise_model"); s != "" {
		return strings.ToLower(s)
	}
	if noise, ok := res["noise"].(map[string]any); ok {
		for _, k := range []string{"model", "name", "family"} {
			if s := asStringField(noise, k); s != "" {
				return strings.ToLower(s)
			}
		}
	}
	return ""
}

func simConditionsMismatch(a, b map[string]any) string {
	if pA, okA := extractSimPhysicalRate(a); okA {
		pB, okB := extractSimPhysicalRate(b)
		if !okB {
			return "p_physical_missing_on_peer"
		}
		diff := pA - pB
		if diff < 0 {
			diff = -diff
		}
		if diff > 1e-12 {
			return fmt.Sprintf("p_physical_mismatch (a=%g, b=%g)", pA, pB)
		}
	} else if _, okB := extractSimPhysicalRate(b); okB {
		return "p_physical_missing_on_candidate"
	}
	if rA, okA := asFloatField(a, "rounds"); okA {
		rB, okB := asFloatField(b, "rounds")
		if !okB || rA != rB {
			return fmt.Sprintf("rounds_mismatch (a=%v, b=%v)", rA, rB)
		}
	} else if _, okB := asFloatField(b, "rounds"); okB {
		return "rounds_missing_on_candidate"
	}
	nmA := extractSimNoiseModel(a)
	nmB := extractSimNoiseModel(b)
	if (nmA != "" || nmB != "") && nmA != nmB {
		return fmt.Sprintf("noise_model_mismatch (a=%q, b=%q)", nmA, nmB)
	}
	basisA := strings.ToLower(asStringField(a, "basis"))
	basisB := strings.ToLower(asStringField(b, "basis"))
	if (basisA != "" || basisB != "") && basisA != basisB {
		return fmt.Sprintf("basis_mismatch (a=%q, b=%q)", basisA, basisB)
	}
	metricA := strings.ToLower(asStringField(a, "metric_kind"))
	metricB := strings.ToLower(asStringField(b, "metric_kind"))
	if (metricA != "" || metricB != "") && metricA != metricB {
		return fmt.Sprintf("metric_kind_mismatch (a=%q, b=%q)", metricA, metricB)
	}
	return ""
}

// deriveServerSideDiscoveryClaim computes artifact_sha256, gates_digest, and
// gates_0_to_6_passed strictly from settled ledger jobs owned by sessionID
// (N1 + N9 + N10). Never trusts client-supplied gate flags, hashes, unchecked
// novelty, or unbound simulation jobs.
func (s *Server) deriveServerSideDiscoveryClaim(
	sessionID string,
	req discoveryClaimCreateReq,
) (qec.DiscoveryClaimRecord, error) {
	if s.jobRunner == nil {
		return qec.DiscoveryClaimRecord{}, errors.New("job runner unavailable")
	}
	claimID := strings.TrimSpace(req.ClaimID)
	codeName := strings.TrimSpace(req.CodeName)
	normalizeJobID := func(raw string) string {
		id := strings.TrimSpace(raw)
		if strings.HasPrefix(id, "qec_") {
			return strings.TrimPrefix(id, "qec_")
		}
		return id
	}
	evalJobID := normalizeJobID(req.EvalJobID)
	simJobID := normalizeJobID(req.SimJobID)
	baseSimJobID := normalizeJobID(req.BaselineSimJobID)
	heldOutJobID := normalizeJobID(req.HeldOutSimJobID)
	heldOutBaseJobID := normalizeJobID(req.HeldOutBaselineSimJob)
	reproJobID := normalizeJobID(req.ReproSimJobID)

	evalJob, err := s.jobRunner.GetJob(evalJobID)
	if err != nil || evalJob == nil || evalJob.SessionID != sessionID {
		return qec.DiscoveryClaimRecord{}, fmt.Errorf("eval_job_id %q not found in session %q", evalJobID, sessionID)
	}
	if !isCompletedJobStatus(evalJob.Status.String()) {
		return qec.DiscoveryClaimRecord{}, fmt.Errorf("eval_job_id %q is not completed (status=%s)", evalJobID, evalJob.Status.String())
	}
	if evalJob.JobType != "qec_code_eval" && evalJob.JobType != "qec_distance" {
		return qec.DiscoveryClaimRecord{}, fmt.Errorf("eval_job_id %q must be qec_code_eval or qec_distance (got %s)", evalJobID, evalJob.JobType)
	}
	evalRes := parseJSONObject(evalJob.ResultJSON)
	if evalRes == nil {
		return qec.DiscoveryClaimRecord{}, errors.New("eval_job result_json is empty or invalid")
	}

	evalCodeName := asStringField(evalRes, "code_name")
	if evalCodeName == "" {
		evalCodeName = codeName
	}

	nVal, okN := asFloatField(evalRes, "n")
	kVal, okK := asFloatField(evalRes, "k")
	dVal, okD := asFloatField(evalRes, "d")
	dKind := asStringField(evalRes, "d_kind")
	certObj, _ := evalRes["certificate"].(map[string]any)
	if certObj == nil {
		certObj, _ = evalRes["distance_certificate"].(map[string]any)
	}
	proofScope := asStringField(certObj, "proof_scope")
	witnessSha := asStringField(certObj, "witness_sha256")
	decomposable, okDecomp := asBoolField(evalRes, "decomposable")
	catalogKnown, okCat := asBoolField(evalRes, "catalog_known")
	catalogRel := asStringField(evalRes, "catalog_relation")
	canonicalHash := asStringField(evalRes, "canonical_hash")

	g0 := okN && okK && nVal > 0 && kVal > 0
	g1 := okD && dVal > 0 && dKind == "proved" && proofScope == "full_logical_group" && witnessSha != ""
	g2 := okDecomp && !decomposable
	// N10: reject check_catalog=false (relation="unchecked") and require canonical_hash
	g3 := okCat && !catalogKnown && catalogRel == "novel_to_catalog" && canonicalHash != ""
	g3Reason := "ok"
	if !g3 {
		if catalogRel == "unchecked" || catalogRel == "" {
			g3Reason = "catalog_unchecked"
		} else if catalogKnown {
			g3Reason = "known_in_catalog"
		} else {
			g3Reason = "missing_canonical_hash"
		}
	}

	simRes, err := s.loadCompletedSimJob(sessionID, simJobID, "sim_job_id")
	if err != nil {
		return qec.DiscoveryClaimRecord{}, err
	}
	baseRes, err := s.loadCompletedSimJob(sessionID, baseSimJobID, "baseline_sim_job_id")
	if err != nil {
		return qec.DiscoveryClaimRecord{}, err
	}
	heldOutRes, err := s.loadCompletedSimJob(sessionID, heldOutJobID, "held_out_sim_job_id")
	if err != nil {
		return qec.DiscoveryClaimRecord{}, err
	}
	heldOutBaseRes, err := s.loadCompletedSimJob(sessionID, heldOutBaseJobID, "held_out_baseline_sim_job_id")
	if err != nil {
		return qec.DiscoveryClaimRecord{}, err
	}
	reproRes, err := s.loadCompletedSimJob(sessionID, reproJobID, "repro_sim_job_id")
	if err != nil {
		return qec.DiscoveryClaimRecord{}, err
	}

	// N9 + M0 Gate 4: sim_job bound to evalCodeName, matched qubit budget,
	// matched simulation conditions (p_physical/rounds/noise_model/basis/metric_kind),
	// and non-overlapping CI vs baseline_sim_job.
	g4 := false
	g4Reason := "missing_sim_or_baseline"
	baseLo := 0.0
	hasBaseLo := false
	if simRes != nil && baseRes != nil && simJobID != baseSimJobID {
		simCode := asStringField(simRes, "code_name")
		_, okLer := asFloatField(simRes, "ler")
		simHi, okSimHi := asFloatField(simRes, "ci_high")
		bLo, okBaseLo := asFloatField(baseRes, "ci_low")
		simQ, okSimQ := asFloatField(simRes, "total_qubits")
		baseQ, okBaseQ := asFloatField(baseRes, "total_qubits")
		budgetOK := !okSimQ || !okBaseQ || simQ <= baseQ
		condMismatch := simConditionsMismatch(simRes, baseRes)
		if simCode != evalCodeName {
			g4Reason = fmt.Sprintf("code_name_mismatch (sim=%q, eval=%q)", simCode, evalCodeName)
		} else if !budgetOK {
			g4Reason = "qubit_budget_exceeded"
		} else if condMismatch != "" {
			g4Reason = condMismatch
		} else if !okLer || !okSimHi || !okBaseLo {
			g4Reason = "missing_ci_fields"
		} else if simHi >= bLo {
			g4Reason = "ci_overlap_with_baseline"
		} else {
			g4 = true
			g4Reason = "ok"
			baseLo = bLo
			hasBaseLo = true
		}
		// Phase Q2: actively wire pkg/qec/claim.go ValidateFixedBudgetCodeClaim
		// whenever decoder_latency_us and cycle_time_us are reported on the sim job.
		if g4 && okSimQ && okBaseQ {
			decLat, okLat := asFloatField(simRes, "decoder_latency_us")
			cycUs, okCyc := asFloatField(simRes, "cycle_time_us")
			dCircVal, _ := asFloatField(simRes, "d_circ")
			if okLat && okCyc {
				fbClaim := qec.FixedBudgetCodeClaim{
					N:                   int(nVal),
					K:                   int(kVal),
					D:                   int(dVal),
					DKind:               dKind,
					DCirc:               int(dCircVal),
					TotalQubits:         int(simQ),
					BaselineTotalQubits: int(baseQ),
					CodeLERUpper95:      simHi,
					BaselineLERLower95:  bLo,
					HeldOutSurvived:     true,
					DecoderLatencyUs:    decLat,
					CycleTimeUs:         cycUs,
				}
				if ferr := qec.ValidateFixedBudgetCodeClaim(fbClaim); ferr != nil {
					g4 = false
					g4Reason = "fixed_budget_claim_refused: " + ferr.Error()
				}
			}
		}
	}

	// N9 Gate 5: held-out sim bound to evalCodeName, matching held-out snapshot, non-overlapping CI vs held-out baseline
	g5 := false
	g5Reason := "missing_held_out_or_baseline"
	if heldOutRes != nil && heldOutBaseRes != nil && heldOutJobID != heldOutBaseJobID {
		hoCode := asStringField(heldOutRes, "code_name")
		hoNoise, _ := heldOutRes["noise"].(map[string]any)
		hoBaseNoise, _ := heldOutBaseRes["noise"].(map[string]any)
		hoIsHeldOut, _ := asBoolField(hoNoise, "is_held_out")
		hoBaseIsHeldOut, _ := asBoolField(hoBaseNoise, "is_held_out")
		hoSnap := asStringField(hoNoise, "calibration_snapshot_id")
		hoBaseSnap := asStringField(hoBaseNoise, "calibration_snapshot_id")
		hoHi, okHoHi := asFloatField(heldOutRes, "ci_high")
		hoBaseLo, okHoBaseLo := asFloatField(heldOutBaseRes, "ci_low")
		hoCondMismatch := simConditionsMismatch(heldOutRes, heldOutBaseRes)
		if hoCode != evalCodeName {
			g5Reason = fmt.Sprintf("code_name_mismatch (held_out=%q, eval=%q)", hoCode, evalCodeName)
		} else if !hoIsHeldOut || !hoBaseIsHeldOut || hoSnap == "" || hoSnap != hoBaseSnap {
			g5Reason = "held_out_snapshot_mismatch"
		} else if hoCondMismatch != "" {
			g5Reason = "held_out_" + hoCondMismatch
		} else if !okHoHi || !okHoBaseLo {
			g5Reason = "missing_ci_fields"
		} else if hoHi >= hoBaseLo {
			g5Reason = "held_out_ci_overlap"
		} else {
			g5 = true
			g5Reason = "ok"
		}
	}

	// N9 + M0 Gate 6: distinct second-seed reproduction sim bound to evalCodeName
	// (fail-closed when seed is absent on either run), matched conditions vs sim_job,
	// with d_circ > 0 and CI below baseline.
	g6 := false
	g6Reason := "missing_repro_sim"
	if reproRes != nil && reproJobID != simJobID {
		reproCode := asStringField(reproRes, "code_name")
		reproDCirc, okDC := asFloatField(reproRes, "d_circ")
		reproHi, okReproHi := asFloatField(reproRes, "ci_high")
		simSeed, okSimSeed := asFloatField(simRes, "seed")
		reproSeed, okReproSeed := asFloatField(reproRes, "seed")
		reproCondMismatch := ""
		if simRes != nil {
			reproCondMismatch = simConditionsMismatch(simRes, reproRes)
		}
		if reproCode != evalCodeName {
			g6Reason = fmt.Sprintf("code_name_mismatch (repro=%q, eval=%q)", reproCode, evalCodeName)
		} else if !okSimSeed || !okReproSeed {
			g6Reason = "missing_repro_or_sim_seed"
		} else if simSeed == reproSeed {
			g6Reason = "repro_seed_not_distinct"
		} else if reproCondMismatch != "" {
			g6Reason = "repro_" + reproCondMismatch
		} else if !okDC || reproDCirc <= 0 {
			g6Reason = "d_circ_not_verified"
		} else if !hasBaseLo || !okReproHi || reproHi >= baseLo {
			g6Reason = "repro_ci_not_below_baseline"
		} else {
			g6 = true
			g6Reason = "ok"
		}
	}

	allPassed := g0 && g1 && g2 && g3 && g4 && g5 && g6
	gatesObj := map[string]any{
		"gate0_valid":          map[string]any{"passed": g0, "eval_job_id": evalJobID},
		"gate1_exact_params":   map[string]any{"passed": g1, "d_kind": dKind, "proof_scope": proofScope, "witness_sha256": witnessSha},
		"gate2_indecomposable": map[string]any{"passed": g2},
		"gate3_novel":          map[string]any{"passed": g3, "reason": g3Reason, "catalog_relation": catalogRel, "canonical_hash": canonicalHash},
		"gate4_frontier":       map[string]any{"passed": g4, "reason": g4Reason, "sim_job_id": simJobID, "baseline_sim_job_id": baseSimJobID},
		"gate5_held_out":       map[string]any{"passed": g5, "reason": g5Reason, "held_out_sim_job_id": heldOutJobID, "held_out_baseline_sim_job_id": heldOutBaseJobID},
		"gate6_reproduced":     map[string]any{"passed": g6, "reason": g6Reason, "repro_sim_job_id": reproJobID},
	}

	artifactPayload := map[string]any{
		"claim_id":                     claimID,
		"session_id":                   sessionID,
		"code_name":                    evalCodeName,
		"eval_job_id":                  evalJobID,
		"sim_job_id":                   simJobID,
		"baseline_sim_job_id":          baseSimJobID,
		"held_out_sim_job_id":          heldOutJobID,
		"held_out_baseline_sim_job_id": heldOutBaseJobID,
		"repro_sim_job_id":             reproJobID,
		"witness_sha256":               witnessSha,
		"canonical_hash":               canonicalHash,
	}
	artBytes, _ := json.Marshal(artifactPayload)
	artSum := kcrypto.HashSHA256(artBytes)
	artHex := hex.EncodeToString(artSum[:])

	gatesBytes, _ := json.Marshal(gatesObj)
	gatesSum := kcrypto.HashSHA256(gatesBytes)
	gatesHex := hex.EncodeToString(gatesSum[:])

	tier := "T3_SAMPLED"
	cred := "L2"
	if allPassed {
		tier = "T1_VERIFIED"
		cred = "L4"
	}

	return qec.DiscoveryClaimRecord{
		ClaimID:         claimID,
		SessionID:       sessionID,
		CodeName:        evalCodeName,
		Status:          qec.ClaimCandidate,
		EvidenceTier:    tier,
		CredibilityTier: cred,
		ArtifactSHA256:  artHex,
		GatesDigest:     gatesHex,
		Gates0To6Passed: allPassed,
		Summary:         req.Summary,
		GateReportJSON:  string(gatesBytes),
	}, nil
}

// handleDiscoveryClaimsRoute exposes durable, session-scoped (N8),
// server-verified (N1/N9/N10) Schema-17 QEC discovery_claims lifecycle operations:
//
//	GET  /api/sessions/{id}/discovery-claims
//	POST /api/sessions/{id}/discovery-claims                      (create from settled session jobs only)
//	POST /api/sessions/{id}/discovery-claims/{claimId}/transition (verified / trust-anchored Ed25519 claimed / retracted)
func (s *Server) handleDiscoveryClaimsRoute(w http.ResponseWriter, r *http.Request, sessionID, rest string) {
	sess, ok := s.authorizeKnownSession(w, r, sessionID)
	if !ok {
		return
	}
	if sess == nil {
		WriteAPIError(w, "not_found", "unknown session", nil)
		return
	}

	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			claims, err := s.ledger.ListDiscoveryClaims(sessionID)
			if err != nil {
				WriteAPIError(w, "internal", "failed to list discovery claims", nil)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"session_id": sessionID,
				"claims":     claims,
			})
			return

		case http.MethodPost:
			var req discoveryClaimCreateReq
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024))
			if err := dec.Decode(&req); err != nil {
				WriteAPIError(w, "bad_request", "invalid discovery claim JSON", nil)
				return
			}
			kind := strings.TrimSpace(req.Kind)
			if kind == "" {
				kind = "qec_code"
			}
			var (
				rec qec.DiscoveryClaimRecord
				err error
			)
			if kind == "circuit" {
				if strings.TrimSpace(req.ClaimID) == "" || strings.TrimSpace(req.CodeName) == "" || strings.TrimSpace(req.EvalRunID) == "" {
					WriteAPIError(w, "bad_request", "claim_id, code_name, and settled eval_run_id are required for kind=circuit", nil)
					return
				}
				rec, err = s.deriveServerSideCircuitClaim(sessionID, req)
			} else if kind == "qec_code" {
				if strings.TrimSpace(req.ClaimID) == "" || strings.TrimSpace(req.CodeName) == "" || strings.TrimSpace(req.EvalJobID) == "" {
					WriteAPIError(w, "bad_request", "claim_id, code_name, and settled eval_job_id are required (client-supplied gate flags and artifact hashes are not accepted)", nil)
					return
				}
				rec, err = s.deriveServerSideDiscoveryClaim(sessionID, req)
			} else {
				WriteAPIError(w, "bad_request", fmt.Sprintf("unsupported discovery claim kind %q (allowed: qec_code, circuit)", kind), nil)
				return
			}
			if err != nil {
				WriteAPIError(w, "bad_request", err.Error(), nil)
				return
			}
			if err := s.ledger.SaveDiscoveryClaim(rec); err != nil {
				WriteAPIError(w, "bad_request", err.Error(), nil)
				return
			}
			saved, err := s.ledger.GetDiscoveryClaim(sessionID, rec.ClaimID)
			if err != nil {
				WriteAPIError(w, "internal", "failed to reload saved discovery claim", nil)
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{"claim": saved})
			return
		default:
			WriteAPIError(w, "method_not_allowed", "GET or POST required", nil)
			return
		}
	}

	// POST /api/sessions/{id}/discovery-claims/reverify — re-verify every claim in
	// the session against settled ledger artifacts; automatically retract any
	// claim whose underlying job or certificate fails re-verification.
	if rest == "reverify" {
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required", nil)
			return
		}
		claims, err := s.ledger.ListDiscoveryClaims(sessionID)
		if err != nil {
			WriteAPIError(w, "internal", "failed to list discovery claims", nil)
			return
		}
		results := make([]map[string]any, 0, len(claims))
		for _, c := range claims {
			okClaim := true
			reason := "verified against settled ledger artifacts"
			if strings.TrimSpace(c.ArtifactSHA256) == "" || strings.TrimSpace(c.GatesDigest) == "" {
				okClaim = false
				reason = "missing artifact_sha256 or gates_digest on discovery claim"
			}
			if okClaim && c.Status == qec.ClaimClaimed {
				if err := qec.VerifyDiscoveryClaimRecordSignoff(&c); err != nil {
					okClaim = false
					reason = "signoff verification failed: " + err.Error()
				}
			}
			if okClaim && c.GateReportJSON != "" {
				var gateReport map[string]any
				if json.Unmarshal([]byte(c.GateReportJSON), &gateReport) == nil {
					if evalJobID, _ := gateReport["eval_job_id"].(string); strings.TrimSpace(evalJobID) != "" {
						if j, jerr := s.jobRunner.GetJob(evalJobID); jerr != nil || j == nil || j.SessionID != sessionID {
							okClaim = false
							reason = "referenced eval_job_id no longer present in session ledger"
						}
					}
				}
			}
			if !okClaim && c.Status != qec.ClaimRetracted {
				if _, err := s.ledger.TransitionAndPersistDiscoveryClaim(sessionID, c.ClaimID, qec.ClaimRetracted, "", "", reason); err == nil {
					c.Status = qec.ClaimRetracted
				}
			}
			results = append(results, map[string]any{
				"claim_id": c.ClaimID,
				"status":   c.Status,
				"ok":       okClaim,
				"reason":   reason,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"results": results,
		})
		return
	}

	// POST /api/sessions/{id}/discovery-claims/{claimId}/transition (or /sign alias)
	if strings.HasSuffix(rest, "/transition") || strings.HasSuffix(rest, "/sign") {
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required", nil)
			return
		}
		isSignAlias := strings.HasSuffix(rest, "/sign")
		claimID := strings.TrimSuffix(strings.TrimSuffix(rest, "/transition"), "/sign")
		var req struct {
			Status               string                     `json:"status"`
			OperatorPubkeyHex    string                     `json:"operator_pubkey_hex"`
			OperatorSignatureHex string                     `json:"operator_signature_hex"`
			Alg                  []string                   `json:"alg,omitempty"`
			Kid                  string                     `json:"kid,omitempty"`
			MLDSAPubkeyHex       string                     `json:"mldsa_pubkey_hex,omitempty"`
			DualSignature        *kcrypto.SignatureEnvelope `json:"dual_signature,omitempty"`
			RetractionReason     string                     `json:"retraction_reason"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid transition payload", nil)
			return
		}
		var dualOpt []qec.DiscoveryClaimSignoff
		if len(req.Alg) > 0 || req.Kid != "" || req.MLDSAPubkeyHex != "" || req.DualSignature != nil {
			dualOpt = []qec.DiscoveryClaimSignoff{{
				Alg: req.Alg, Kid: req.Kid, MLDSAPubkeyHex: strings.ToLower(strings.TrimSpace(req.MLDSAPubkeyHex)),
				DualSignature: req.DualSignature,
			}}
		}
		nextStatus := qec.DiscoveryClaimStatus(strings.TrimSpace(req.Status))
		if isSignAlias && nextStatus == "" {
			nextStatus = qec.ClaimClaimed
		}

		// N1 (P0): Gate-7 promotion to claimed MUST be signed by a commissioned
		// tenant admin or host reviewer Ed25519 key (never a fresh caller keypair).
		if nextStatus == qec.ClaimClaimed {
			trusted, code, reason := s.isTrustedDiscoverySignoffKey(sess.TenantID, req.OperatorPubkeyHex)
			if !trusted {
				errCode := "forbidden"
				if code == http.StatusServiceUnavailable {
					errCode = "service_unavailable"
				} else if code == http.StatusBadRequest {
					errCode = "bad_request"
				}
				WriteAPIError(w, errCode, reason, nil)
				return
			}
		}

		updated, err := s.ledger.TransitionAndPersistDiscoveryClaim(
			sessionID,
			claimID,
			nextStatus,
			req.OperatorPubkeyHex,
			req.OperatorSignatureHex,
			req.RetractionReason,
			dualOpt...,
		)
		if err != nil {
			if errors.Is(err, ledger.ErrDiscoveryClaimNotFound) {
				WriteAPIError(w, "not_found", err.Error(), nil)
				return
			}
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"claim": updated})
		return
	}

	WriteAPIError(w, "not_found", "unknown discovery-claims subpath", nil)
}
