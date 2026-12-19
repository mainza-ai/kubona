package agents

import (
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/mainza-ai/kubona/core/pkg/chemistryprotocol"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/experimentresult"
	"math"
	"strconv"
	"strings"
	"time"
)

// Planner replan: campaigns start as unmeasured proposals. This file folds
// settled job results into stored state, so the plan learns what actually
// happened instead of carrying a template result.
//
// Purity is the point. Replan runs on a job-worker goroutine, so it performs
// no LLM calls, no bridge calls, no ledger access. It decodes, it folds only
// what was actually measured, and it reports whether anything changed. The
// caller saves a version only when changed=true — a version with no change
// is audit spam against the 50-version cap.
//
// Honesty rules, per job type (all keys snake_case, matching the marshaled
// proto responses; omitempty means absent keys are unknown, never zero):
//   - circuit_run: only the measured Meyer-Wallach entanglement folds into
//     state. Counts have no state field; energy is NOT derivable from counts
//     and is never fabricated into the trajectory.
//   - krylov_solve: ground_state_energy is a real computed energy, so it
//     appends a trajectory point — watchdog-tagged "measured_krylov" so no
//     consumer mistakes it for an optimizer step. Theta stays empty (those
//     parameters were never run); FlightRecorder renders empty theta.
//   - classical_anchor: recomputed RHF/FCI replace the anchor; discrepancy
//     and chemical-accuracy re-derive mechanically; provenance re-hashes.
//     Skipped on molecule mismatch — a wrong-molecule anchor corrupts.
//   - claim_eval: evaluated amplitudes create the epistemic state (none is
//     fabricated at proposal time); verdict pass/fail drives status. No
//     success field exists on this response; presence of amplitude keys is
//     the validity signal.
//   - mitigate / circuit_cut: notebook provenance lines only; no state
//     field honestly holds them.
// Failed jobs never reach the fold (the hook fires on COMPLETED only).

// maxNotebookSections bounds live-row growth: replans append measurement
// lines, and an unbounded campaign row would bloat every fetch. Narrative
// sections are never dropped; oldest measurement lines fall off first.
const maxNotebookSections = 40

// ClaimDraft is an evaluated verdict awaiting a record ID. The caller mints
// the record, then hands the ID back to the fold as cite so the notebook
// line cites the record that backs it.
type ClaimDraft struct {
	Statement  string
	Alpha      float64
	Beta       float64
	Gamma      float64
	Verdict    string // "verified" or "contested"
	ExternalID string // the submitter's claim_id, echoed back by the bridge
	Reason     string
}

// EvalClaimRecord parses a claim_eval result into a record draft. It applies
// the same validity rule as the fold (amplitude keys present) so a record is
// never minted for a verdict the fold would refuse.
func EvalClaimRecord(resultJSON []byte) (*ClaimDraft, bool) {
	var res map[string]json.RawMessage
	if err := json.Unmarshal(resultJSON, &res); err != nil {
		return nil, false
	}
	get := func(key string) (float64, bool) {
		raw, ok := res[key]
		if !ok {
			return -1, false
		}
		var v float64
		if err := json.Unmarshal(raw, &v); err != nil {
			return -1, false
		}
		return v, true
	}
	alpha, okA := get("corroborated_amplitude")
	beta, okB := get("contested_amplitude")
	gamma, okG := get("unverified_amplitude")
	if !okA && !okB && !okG {
		return nil, false
	}
	if !okA || alpha < 0 {
		alpha = 0.0
	}
	if !okB || beta < 0 {
		beta = 0.0
	}
	if !okG || gamma < 0 {
		gamma = 0.0
	}
	var passes bool
	rawPass, ok := res["passes_chemical_accuracy"]
	if !ok {
		return nil, false
	}
	if err := json.Unmarshal(rawPass, &passes); err != nil {
		return nil, false
	}
	if rawSuccess, ok := res["success"]; ok {
		var succ bool
		if err := json.Unmarshal(rawSuccess, &succ); err == nil && !succ {
			passes = false
		}
	}
	var reason, external string
	if raw, ok := res["verdict_reason"]; ok {
		_ = json.Unmarshal(raw, &reason)
	}
	if raw, ok := res["claim_id"]; ok {
		_ = json.Unmarshal(raw, &external)
	}
	verdict := "contested"
	if passes {
		verdict = "verified"
	}
	return &ClaimDraft{Statement: boundClaim(reason), Alpha: alpha, Beta: beta, Gamma: gamma,
		Verdict: verdict, ExternalID: external, Reason: boundClaim(reason)}, true
}

// molTokenMatch reports whether mol appears as a whole token in target
// (split on non-alphanumerics): "LIH" matches "LIH cluster" but "LI"
// never matches "LIH".
func molTokenMatch(targetUpper, molNorm string) bool {
	for _, tok := range strings.FieldsFunc(targetUpper, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	}) {
		if tok == molNorm {
			return true
		}
	}
	return false
}

// isMultiDomainCampaign returns true when the campaign is explicitly scoped to
// QEC / Multi-Domain frontier exploration rather than a single molecule.
func isMultiDomainCampaign(state *CampaignState) bool {
	if state == nil {
		return false
	}
	for _, raw := range []string{state.QuantumFactors.TargetMolecule, state.QuantumFactors.MolecularFormula} {
		n := strings.ToUpper(strings.TrimSpace(raw))
		if n == "QEC-MULTIDOMAIN" || n == "QEC" || n == "MULTI-DOMAIN" || n == "MULTIDOMAIN" {
			return true
		}
	}
	goal := strings.ToUpper(state.ResearchGoal)
	if strings.Contains(goal, "MULTI-DOMAIN") || strings.Contains(goal, "MULTIDOMAIN") {
		return true
	}
	return false
}

// matchesCampaignMolecule checks exact molecular formula equality or whole-token
// target match (requiring >= 2 chars so "H" never matches arbitrary strings).
func matchesCampaignMolecule(state *CampaignState, mol string) bool {
	if state == nil {
		return false
	}
	if isMultiDomainCampaign(state) {
		return true
	}
	molNorm := strings.ToUpper(strings.TrimSpace(mol))
	if len(molNorm) < 2 {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(state.QuantumFactors.MolecularFormula), mol) {
		return true
	}
	targetUpper := strings.ToUpper(state.QuantumFactors.TargetMolecule)
	return molTokenMatch(targetUpper, molNorm)
}

// checkMolecularScope rejects cross-molecule or FCI-anchor-incompatible results
// before they pollute another campaign's trajectory, PES curve, or epistemics.
func checkMolecularScope(state *CampaignState, mol string, fci float64, scope string) (string, bool) {
	if isMultiDomainCampaign(state) {
		return "", true
	}
	if strings.TrimSpace(mol) != "" && !matchesCampaignMolecule(state, mol) {
		return scope + " molecule mismatch", false
	}
	if state != nil && fci != 0 {
		if anchor := state.ClassicalAnchor.FciExactEnergy; anchor != 0 &&
			math.Abs(fci-anchor) > math.Max(1.0, 0.5*math.Abs(anchor)) {
			return scope + " fci anchor mismatch", false
		}
	}
	return "", true
}

// ReplanWithJobResult folds one settled job into stored campaign JSON.
// cite carries a claim record ID for the notebook line ("" = no citation).
func ReplanWithJobResult(stateJSON []byte, jobID, jobType string, resultJSON []byte, cite string) (updated []byte, changed bool, note string) {
	var state CampaignState
	if err := json.Unmarshal(stateJSON, &state); err != nil {
		return nil, false, "campaign undecodable"
	}
	var res map[string]json.RawMessage
	if err := json.Unmarshal(resultJSON, &res); err != nil {
		return nil, false, "result undecodable"
	}
	shortID := jobID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}

	present := func(key string) ([]byte, bool) {
		raw, ok := res[key]
		return raw, ok
	}
	successTrue := func() bool {
		raw, ok := present("success")
		if !ok {
			return false
		}
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return false
		}
		return b
	}
	measureLine := func(format string, args ...any) {
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections,
			"Job "+shortID+" ("+jobType+"): "+fmt.Sprintf(format, args...))
		trimMeasurementLines(&state)
	}
	if successTrue() {
		// C1.5: active-space policy consistency. A chemistry result carrying a
		// policy hash joins this campaign's protocol; a different hash is an
		// explicit protocol_diff that blocks the fold until a matching recorded
		// approval exists. No silent mixing of active spaces.
		if rawH, ok := present("active_space_policy_hash"); ok {
			var incomingHash string
			if json.Unmarshal(rawH, &incomingHash) == nil {
				incomingHash = strings.ToLower(strings.TrimSpace(incomingHash))
			}
			if incomingHash != "" {
				if state.ActiveSpacePolicyHash == "" {
					state.ActiveSpacePolicyHash = incomingHash
				} else if state.ActiveSpacePolicyHash != incomingHash {
					var approval *chemistryprotocol.Approval
					for i := range state.ProtocolApprovals {
						rep := chemistryprotocol.Check(
							[]chemistryprotocol.Point{
								{Index: 0, ActiveSpacePolicy: state.ActiveSpacePolicyHash},
								{Index: 1, ActiveSpacePolicy: incomingHash},
							},
							state.ActiveSpacePolicyHash, &state.ProtocolApprovals[i])
						if rep.Allowed {
							approval = &state.ProtocolApprovals[i]
							break
						}
					}
					rep := chemistryprotocol.Check(
						[]chemistryprotocol.Point{
							{Index: 0, ActiveSpacePolicy: state.ActiveSpacePolicyHash},
							{Index: 1, ActiveSpacePolicy: incomingHash},
						},
						state.ActiveSpacePolicyHash, approval)
					if rep.ProtocolDiff != nil {
						if len(rep.ProtocolDiff.ChangedPoints) > 0 {
							rep.ProtocolDiff.ChangedPoints[0].JobID = jobID
						}
						state.ProtocolDiffs = append(state.ProtocolDiffs, *rep.ProtocolDiff)
						if len(state.ProtocolDiffs) > 50 {
							state.ProtocolDiffs = state.ProtocolDiffs[len(state.ProtocolDiffs)-50:]
						}
					}
					if !rep.Allowed {
						measureLine("active-space protocol diff blocked: incoming policy %.12s differs from campaign baseline %.12s without a matching recorded approval.",
							incomingHash, state.ActiveSpacePolicyHash)
						return marshalReplan(&state, true, "active-space protocol_diff_unapproved: blocked fold pending recorded approval")
					}
					measureLine("active-space protocol change approved: %.12s -> %.12s.",
						state.ActiveSpacePolicyHash, incomingHash)
					state.ActiveSpacePolicyHash = incomingHash
				}
			}
		}
		version := ""
		if raw, ok := present("result_version"); ok {
			_ = json.Unmarshal(raw, &version)
		}
		appendResultRef(&state, jobID, jobType, version, experimentresult.ReceiptFromJSON(resultJSON))
	}

	switch jobType {
	case "circuit_run":
		if !successTrue() {
			return nil, false, "run reported success=false"
		}
		changedAny := false
		if raw, ok := present("meyer_wallach_entanglement"); ok {
			var mw float64
			if err := json.Unmarshal(raw, &mw); err == nil && mw > 0 {
				state.QuantumFactors.MeyerWallachQ = mw
				changedAny = true
			}
		}
		if !changedAny {
			// W1.14: nothing measured folded, nothing changed. The old
			// code forced changed=true for the provenance line alone —
			// version spam against the 50-version cap (the file's own
			// purity rule: no change, no version). The run itself stays
			// recorded on the job row and events.
			return marshalReplan(&state, false, "circuit measurements folded (no state change)")
		}
		backend := "unknown backend"
		if raw, ok := present("resolved_backend"); ok {
			var b string
			if err := json.Unmarshal(raw, &b); err == nil && b != "" {
				backend = b
			}
		}
		shots := int64(0)
		if raw, ok := present("counts"); ok {
			var counts map[string]int64
			if err := json.Unmarshal(raw, &counts); err == nil {
				for _, c := range counts {
					shots += c
				}
			}
		}
		measureLine("executed on %s, %d shots, measured MW=%.4f.", backend, shots, state.QuantumFactors.MeyerWallachQ)
		return marshalReplan(&state, true, "circuit measurements folded")

	case "krylov_solve", "krylov_json":
		if !successTrue() {
			return nil, false, "krylov reported success=false"
		}
		var mol string
		if raw, ok := present("molecule"); ok {
			_ = json.Unmarshal(raw, &mol)
		}
		var krylovFCI float64
		for _, key := range []string{"fci_exact_energy", "classical_fci_energy"} {
			if raw, ok := present(key); ok {
				var v float64
				if json.Unmarshal(raw, &v) == nil && v != 0 {
					krylovFCI = v
					break
				}
			}
		}
		if reason, ok := checkMolecularScope(&state, mol, krylovFCI, "krylov"); !ok {
			return nil, false, reason
		}
		rawE, ok := present("ground_state_energy")
		if !ok {
			return nil, false, "no ground_state_energy measured"
		}
		var energy float64
		if err := json.Unmarshal(rawE, &energy); err != nil || energy == 0 {
			return nil, false, "ground_state_energy unusable"
		}
		fci := state.ClassicalAnchor.FciExactEnergy
		state.Trajectory = append(state.Trajectory, TrajectoryStep{
			Step:      len(state.Trajectory) + 1,
			Energy:    energy,
			Loss:      math.Abs(energy - fci),
			Theta:     []float64{},
			GradNorm:  0,
			Watchdog:  "measured_krylov",
			Timestamp: time.Now().UTC().Format(time.RFC3339),
			Source:    "measured",
		})
		if raw, ok := present("meyer_wallach_entanglement"); ok {
			var mw float64
			// J5: MW folds only for real numerical solves. The analytical
			// corridor path reports a placeholder 0.85 that must never
			// overwrite a measured value; unattributed results (no solver
			// field, e.g. pre-J5 rows) are treated the same way — a number
			// without provenance is not a measurement.
			var solver string
			if rawS, ok := present("solver"); ok {
				_ = json.Unmarshal(rawS, &solver)
			}
			if err := json.Unmarshal(raw, &mw); err == nil && mw > 0 && solver == "numerical-krylov" {
				state.QuantumFactors.MeyerWallachQ = mw
			}
		}
		measureLine("Krylov ground state E=%.5f Ha (|E-FCI|=%.5f Ha; bridge-computed classical emulation, no quantum execution).", energy, math.Abs(energy-fci))
		return marshalReplan(&state, true, "krylov energy folded into trajectory")

	case "classical_anchor":
		if !successTrue() {
			return nil, false, "anchor reported success=false"
		}
		var mol string
		if raw, ok := present("molecule"); ok {
			_ = json.Unmarshal(raw, &mol)
		}
		// Molecule identity is exact against the campaign formula
		// ("H2" == "H2"), with token-boundary match against the display
		// target only as a fallback for formula-less states (W1.14: the old
		// substring fallback let "LI" match "LIH" — a wrong-molecule anchor
		// corrupts everything downstream). Codes shorter than two
		// characters never match at all.
		if !matchesCampaignMolecule(&state, mol) {
			return nil, false, "anchor molecule mismatch"
		}
		rawRHF, okR := present("rhf_energy")
		rawFCI, okF := present("fci_exact_energy")
		if !okR || !okF {
			return nil, false, "anchor energies absent"
		}
		var rhf, fci float64
		if err := json.Unmarshal(rawRHF, &rhf); err != nil {
			return nil, false, "rhf undecodable"
		}
		if err := json.Unmarshal(rawFCI, &fci); err != nil || fci == 0 {
			return nil, false, "fci unusable"
		}
		oldFCI := state.ClassicalAnchor.FciExactEnergy
		state.ClassicalAnchor.RhfMeanFieldEnergy = rhf
		state.ClassicalAnchor.FciExactEnergy = fci
		// A recomputed anchor is measured evidence: the campaign's anchor
		// becomes computed-grade here, even if synthesis ran on fallback.
		state.ClassicalAnchor.AnchorComputed = true
		state.ClassicalAnchor.AnchorSource = "pyscf-live"
		state.ClassicalAnchor.Method = "PySCF STO-3G Full Configuration Interaction"
		delta := 0.0
		if state.ClassicalAnchor.VqeExpectationEnergy != 0 {
			delta = math.Abs(state.ClassicalAnchor.VqeExpectationEnergy-fci) * 1000.0
			state.ClassicalAnchor.DiscrepancyMHa = delta
			state.ClassicalAnchor.ChemicalAccuracyPassed = delta <= 1.6
		} else {
			state.ClassicalAnchor.DiscrepancyMHa = 0
			state.ClassicalAnchor.ChemicalAccuracyPassed = false
		}
		nb := ensureNotebook(&state)
		nb.ClassicalAnchor = fmt.Sprintf("PySCF STO-3G Full Configuration Interaction (%.5f Ha)", fci)
		nb.ProvenanceHash = provenanceHash(state.SessionID,
			state.QuantumFactors.TargetMolecule, state.QuantumFactors.BondDistance, fci,
			state.QuantumFactors.QASM)
		// Legacy fallback repair remains for already-stored pre-Phase-1
		// campaigns. New campaigns start with no epistemics at all, so a
		// computed anchor alone never manufactures projection weights.
		if ep := state.Epistemics; ep != nil && strings.Contains(ep.Statement, strings.TrimSpace(fallbackCaveat)) {
			ep.Statement = strings.ReplaceAll(ep.Statement, fallbackCaveat, "")
			ep.Sources = synthSources(true)
			if ep.Status == "UNVERIFIED" {
				ep.Status = "PROJECTED"
				ep.AlphaCorroborated = liveAlpha
				ep.BetaContested = liveBeta
				ep.GammaUnverified = liveGamma
				ep.PCorrelated = livePCorrelated
			}
		}
		measureLine("anchor recomputed: FCI %.5f -> %.5f Ha, discrepancy %.2f mHa.", oldFCI, fci, delta)
		return marshalReplan(&state, true, "classical anchor recomputed")

	case "vqe_run", "geometry_optimization", "vqe_repeats", "hardware_experiment":
		if !successTrue() {
			return nil, false, "vqe reported success=false"
		}
		var energy, fci, unc, delta, exact, activeFci, activeDelta float64
		var theta []float64
		var shots, seed int
		var method, ansatz, backend, resultVersion, provider, optimizerBackend, measurementBackend string
		var hardware bool
		measuredFlag := true
		claimableFlag := false
		claimablePresent := false
		activeClaimable := false
		activeClaimablePresent := false
		var ci95, usageSeconds float64
		var actualUSD *float64
		var layout, calibration map[string]any
		var counts map[string]int
		var evidenceRefs []string
		for key, dst := range map[string]*float64{
			"energy": &energy, "fci_exact_energy": &fci,
			"uncertainty": &unc, "delta_mha": &delta,
			"energy_exact": &exact, "active_space_fci_energy": &activeFci,
			"active_space_delta_mha": &activeDelta,
		} {
			if raw, ok := present(key); ok {
				var v float64
				if err := json.Unmarshal(raw, &v); err == nil {
					*dst = v
				}
			}
		}
		if fci == 0 && activeFci != 0 {
			fci = activeFci
		}
		if energy == 0 || fci == 0 {
			return nil, false, "vqe energy/anchor absent"
		}
		var mol string
		if raw, ok := present("molecule"); ok {
			_ = json.Unmarshal(raw, &mol)
		}
		if reason, ok := checkMolecularScope(&state, mol, fci, "vqe"); !ok {
			return nil, false, reason
		}
		if raw, ok := present("theta"); ok {
			_ = json.Unmarshal(raw, &theta)
		}
		if raw, ok := present("shots"); ok {
			_ = json.Unmarshal(raw, &shots)
		}
		if raw, ok := present("seed"); ok {
			_ = json.Unmarshal(raw, &seed)
		}
		if raw, ok := present("method"); ok {
			_ = json.Unmarshal(raw, &method)
		}
		if raw, ok := present("ansatz"); ok {
			_ = json.Unmarshal(raw, &ansatz)
		}
		if raw, ok := present("backend"); ok {
			_ = json.Unmarshal(raw, &backend)
		}
		for key, dst := range map[string]*string{
			"result_version": &resultVersion, "provider": &provider,
			"optimizer_backend": &optimizerBackend, "measurement_backend": &measurementBackend,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if raw, ok := present("hardware"); ok {
			_ = json.Unmarshal(raw, &hardware)
		}
		if raw, ok := present("measured"); ok {
			_ = json.Unmarshal(raw, &measuredFlag)
		}
		if raw, ok := present("claimable"); ok {
			if json.Unmarshal(raw, &claimableFlag) == nil {
				claimablePresent = true
			}
		}
		if raw, ok := present("active_space_claimable"); ok {
			if json.Unmarshal(raw, &activeClaimable) == nil {
				activeClaimablePresent = true
			}
		} else if raw, ok := present("active_space_chemical_accuracy"); ok {
			if json.Unmarshal(raw, &activeClaimable) == nil {
				activeClaimablePresent = true
			}
		}
		if raw, ok := present("ci95_mha"); ok {
			_ = json.Unmarshal(raw, &ci95)
		}
		if raw, ok := present("usage_seconds"); ok {
			_ = json.Unmarshal(raw, &usageSeconds)
		}
		if raw, ok := present("actual_usd"); ok {
			_ = json.Unmarshal(raw, &actualUSD)
		}
		if raw, ok := present("layout"); ok {
			_ = json.Unmarshal(raw, &layout)
		}
		if raw, ok := present("calibration"); ok {
			_ = json.Unmarshal(raw, &calibration)
		}
		if raw, ok := present("counts"); ok {
			_ = json.Unmarshal(raw, &counts)
		}
		if raw, ok := present("evidence_refs"); ok {
			_ = json.Unmarshal(raw, &evidenceRefs)
		}
		measuredDelta := math.Abs(energy-fci) * 1000.0
		if delta == 0 {
			delta = measuredDelta
		}
		if !state.ClassicalAnchor.AnchorComputed && fci != 0 {
			// A VQE runner returns the anchor it used. Record it as computed
			// evidence only when the result actually carried it.
			state.ClassicalAnchor.FciExactEnergy = fci
			state.ClassicalAnchor.AnchorComputed = true
			state.ClassicalAnchor.AnchorSource = "vqe-run"
			state.ClassicalAnchor.Method = "PySCF STO-3G Full Configuration Interaction"
		}
		chemicalAccuracy := delta <= 1.6
		if claimablePresent {
			chemicalAccuracy = claimableFlag
		}
		// Never let a later noisy/exploratory unclaimable run demote an
		// already certified chemical-accuracy anchor/epistemic state to
		// CONTESTED (matching vqe_pes monotonicity). Still append every run
		// to Trajectory, Notebook sections, and ResultReceipts for full audit.
		preserveVerified := state.ClassicalAnchor.ChemicalAccuracyPassed && !chemicalAccuracy
		if !preserveVerified {
			state.ClassicalAnchor.VqeExpectationEnergy = energy
			state.ClassicalAnchor.DiscrepancyMHa = delta
			state.ClassicalAnchor.ChemicalAccuracyPassed = chemicalAccuracy
		}
		molTag := ""
		if raw, ok := present("molecule_label"); ok {
			_ = json.Unmarshal(raw, &molTag)
		}
		if molTag == "" {
			if raw, ok := present("molecule"); ok {
				_ = json.Unmarshal(raw, &molTag)
			}
		}
		if molTag == "" {
			molTag = state.QuantumFactors.TargetMolecule
		}
		state.Trajectory = append(state.Trajectory, TrajectoryStep{
			Step: len(state.Trajectory) + 1, Energy: energy, Loss: math.Abs(energy - fci),
			Theta: theta, GradNorm: 0, Watchdog: "measured_vqe",
			Timestamp: time.Now().UTC().Format(time.RFC3339), Source: "measured",
			JobID: jobID, Molecule: molTag, Method: method,
		})
		nb := ensureNotebook(&state)
		if state.ClassicalAnchor.AnchorComputed {
			nb.ClassicalAnchor = fmt.Sprintf("PySCF STO-3G Full Configuration Interaction (%.5f Ha)", fci)
			nb.ProvenanceHash = provenanceHash(state.SessionID,
				state.QuantumFactors.TargetMolecule, state.QuantumFactors.BondDistance,
				fci, state.QuantumFactors.QASM)
		}
		if !preserveVerified {
			nb.QuantumEnergy = energy
			nb.ClassicalEnergy = fci
			nb.DeltaMHa = delta
			nb.ChemicalAccuracy = chemicalAccuracy
			if nb.ChemicalAccuracy {
				nb.EpistemicVerdict = "VERIFIED"
			} else {
				nb.EpistemicVerdict = "CONTESTED"
			}
			// Keep the campaign's proof projection in step with the measured
			// verdict. Amplitudes stay unknown (no invented alpha/beta/gamma);
			// the claim record and the measured statement carry the evidence.
			ep := ensureEpistemics(&state)
			ep.Status = nb.EpistemicVerdict
			if nb.ChemicalAccuracy {
				ep.Status = "COLLAPSED_VERIFIED"
			}
			ep.Statement = fmt.Sprintf("VQE measured %.6f Ha vs FCI %.6f Ha (Δ=%.3f mHa).",
				energy, fci, delta)
			sourceKind := jobType
			if sourceKind == "" {
				sourceKind = "vqe_run"
			}
			ep.Sources = []string{"bridge:" + sourceKind + ":" + jobID}
			// Amplitudes were not evaluated by this VQE; use the explicit
			// not-evaluated sentinel rather than zeroes that render as certainty.
			ep.AlphaCorroborated = -1
			ep.BetaContested = -1
			ep.GammaUnverified = -1
			ep.PCorrelated = -1
			ep.LiteratureDrift = -1
		}
		var optimizerHistory []OptimizerPoint
		if raw, ok := present("trajectory"); ok {
			var path []struct {
				Iteration int     `json:"iteration"`
				Energy    float64 `json:"energy"`
			}
			if json.Unmarshal(raw, &path) == nil {
				for _, p := range path {
					optimizerHistory = append(optimizerHistory, OptimizerPoint{Iteration: p.Iteration, Energy: p.Energy})
				}
			}
		}
		if backend == "" {
			if jobType == "geometry_optimization" || jobType == "vqe_repeats" {
				backend = "PySCF + Aer"
			} else {
				backend = "qiskit-aer-simulator"
			}
		}
		if provider == "" {
			provider = backend
		}
		incomingMeasurement := &MeasurementSummary{
			JobID: jobID, ClaimID: cite, Method: method, Ansatz: ansatz,
			Backend: backend, Energy: energy, EnergyExact: exact,
			FCIEnergy: fci, ActiveSpaceFCIEnergy: activeFci,
			UncertaintyMHa: unc * 1000.0, DeltaMHa: delta,
			ActiveSpaceDeltaMHa: activeDelta, Shots: shots, Seed: seed,
			ChemicalAccuracy: chemicalAccuracy, Claimable: chemicalAccuracy,
			ActiveSpaceChemicalAcc: func() bool {
				if activeClaimablePresent {
					return activeClaimable
				}
				return activeDelta > 0 && activeDelta <= 1.6
			}(),
			Converged: false, Measured: measuredFlag, BelowFCI: energy < fci,
			Source: "shot-sampled Pauli expectation", OptimizerHistory: optimizerHistory,
			ResultVersion: resultVersion, Provider: provider, Hardware: hardware,
			OptimizerBackend: optimizerBackend, MeasurementBackend: measurementBackend,
			CI95MHa: ci95, UsageSeconds: usageSeconds, ActualUSD: actualUSD,
			Layout: layout, Calibration: calibration, Counts: counts, EvidenceRefs: evidenceRefs,
		}
		if raw, ok := present("converged"); ok {
			_ = json.Unmarshal(raw, &incomingMeasurement.Converged)
		}
		// AUD-20: Maintain non-regressing per-system DomainBest portfolio and never
		// allow a lower-tier non-claimable run to clobber a claimable state.Measurement.
		if state.DomainBest == nil {
			state.DomainBest = map[string]*MeasurementSummary{}
		}
		domainKey := strings.ToLower(strings.TrimSpace(jobType)) + ":" + strings.ToUpper(strings.TrimSpace(molTag))
		prevBest := state.DomainBest[domainKey]
		if prevBest == nil ||
			(incomingMeasurement.Claimable && !prevBest.Claimable) ||
			(incomingMeasurement.Claimable == prevBest.Claimable && incomingMeasurement.DeltaMHa <= prevBest.DeltaMHa) {
			state.DomainBest[domainKey] = incomingMeasurement
		}
		if state.Measurement == nil || !state.Measurement.Claimable || incomingMeasurement.Claimable {
			state.Measurement = incomingMeasurement
		}
		if jobType == "geometry_optimization" || jobType == "vqe_repeats" {
			var molecule string
			if raw, ok := present("molecule"); ok {
				_ = json.Unmarshal(raw, &molecule)
			}
			if molecule == "" {
				molecule = state.QuantumFactors.TargetMolecule
			}
			appendCampaignExperiment(&state, CampaignExperiment{
				JobID: jobID, Kind: jobType, Molecule: molecule,
				Energy: floatPtr(energy), EnergyExact: floatPtr(fci),
				Uncertainty: floatPtr(unc), Delta: floatPtr(delta / 1000.0),
				Claimable: chemicalAccuracy, Measured: measuredFlag,
				Hardware: hardware, Backend: backend, ResultVersion: resultVersion,
			}, jobID)
		}
		accLabel := "outside chemical accuracy"
		switch {
		case chemicalAccuracy:
			accLabel = "within chemical accuracy (claimable)"
		case delta <= 1.6 && ci95 > 1.6:
			accLabel = fmt.Sprintf("point within 1.6 mHa, underpowered (95%% CI %.3f mHa > 1.6 mHa)", ci95)
		case delta <= 1.6:
			accLabel = "point within 1.6 mHa (unclaimable)"
		}
		measureLine("VQE measured E=%.6f Ha ± %.6f Ha vs FCI %.6f Ha (Δ=%.3f mHa; %s).%s",
			energy, unc, fci, delta, accLabel, citeSuffix(cite))
		return marshalReplan(&state, true, "VQE energy folded into trajectory")

	case "vqe_pes":
		if !successTrue() {
			return nil, false, "PES reported success=false"
		}
		var mol string
		if raw, ok := present("molecule"); ok {
			_ = json.Unmarshal(raw, &mol)
		}
		if reason, ok := checkMolecularScope(&state, mol, 0, "pes"); !ok {
			return nil, false, reason
		}
		var points []struct {
			BondDistance    float64   `json:"bond_distance"`
			Energy          float64   `json:"energy"`
			EnergyExact     float64   `json:"energy_exact"`
			Fci             float64   `json:"fci_exact_energy"`
			ActiveSpaceFCI  float64   `json:"active_space_fci_energy"`
			DeltaMHa        float64   `json:"delta_mha"`
			ExactDeltaMHa   float64   `json:"exact_delta_mha"`
			Uncertainty     float64   `json:"uncertainty"`
			CI95MHa         float64   `json:"ci95_mha"`
			Theta           []float64 `json:"theta"`
			Claimable       *bool     `json:"claimable,omitempty"`
			FullSpaceStatus string    `json:"full_space_status,omitempty"`
			Method          string    `json:"method,omitempty"`
		}
		rawPoints, ok := present("points")
		if !ok || json.Unmarshal(rawPoints, &points) != nil || len(points) == 0 {
			return nil, false, "PES points absent"
		}
		for _, p := range points {
			if reason, ok := checkMolecularScope(&state, "", p.Fci, "pes"); !ok {
				return nil, false, reason
			}
		}
		best := points[0]
		bestClaimable := false
		bestClaimableDelta := math.Inf(1)
		for _, p := range points {
			if math.Abs(p.DeltaMHa) < math.Abs(best.DeltaMHa) {
				best = p
			}
			chemicalAccuracy := math.Abs(p.DeltaMHa) <= 1.6
			if p.Claimable != nil {
				// Full-space/uncertainty-gated points may report a measured
				// delta inside 1.6 mHa while the exact diagnostic or shot
				// uncertainty still refuses the claim. Never override that.
				chemicalAccuracy = *p.Claimable
				if chemicalAccuracy && math.Abs(p.DeltaMHa) < bestClaimableDelta {
					bestClaimable = true
					bestClaimableDelta = math.Abs(p.DeltaMHa)
				}
			} else if chemicalAccuracy && math.Abs(p.DeltaMHa) < bestClaimableDelta {
				bestClaimable = true
				bestClaimableDelta = math.Abs(p.DeltaMHa)
			}
			state.PesPoints = append(state.PesPoints, PesPoint{
				BondDistance: p.BondDistance, Energy: p.Energy, EnergyExact: p.EnergyExact,
				FCIEnergy: p.Fci, ActiveSpaceFCI: p.ActiveSpaceFCI,
				DeltaMHa: p.DeltaMHa, ExactDeltaMHa: p.ExactDeltaMHa,
				UncertaintyMHa: p.Uncertainty * 1000.0, CI95MHa: p.CI95MHa,
				ChemicalAccuracy: chemicalAccuracy, Claimable: chemicalAccuracy,
				FullSpaceStatus: p.FullSpaceStatus, Method: p.Method,
			})
			state.Trajectory = append(state.Trajectory, TrajectoryStep{
				Step: len(state.Trajectory) + 1, Energy: p.Energy,
				Loss: math.Abs(p.Energy - p.Fci), Theta: p.Theta, GradNorm: 0,
				Watchdog: "measured_vqe_pes", Timestamp: time.Now().UTC().Format(time.RFC3339),
				Source: "measured",
			})
		}
		// PES is a curve, not a replacement for a better primary VQE point.
		// Keep the best measured discrepancy so a noisy scan cannot demote a
		// verified VQE result to CONTESTED.
		if state.ClassicalAnchor.VqeExpectationEnergy == 0 ||
			best.DeltaMHa < state.ClassicalAnchor.DiscrepancyMHa {
			state.ClassicalAnchor.VqeExpectationEnergy = best.Energy
			state.ClassicalAnchor.DiscrepancyMHa = best.DeltaMHa
			state.ClassicalAnchor.ChemicalAccuracyPassed = bestClaimable
		}
		if state.ClassicalAnchor.FciExactEnergy == 0 {
			state.ClassicalAnchor.FciExactEnergy = best.Fci
			state.ClassicalAnchor.AnchorComputed = best.Fci != 0
			state.ClassicalAnchor.AnchorSource = "pyscf-live"
			state.ClassicalAnchor.Method = "PySCF STO-3G Full Configuration Interaction"
		}
		nb := ensureNotebook(&state)
		if nb.QuantumEnergy == 0 || best.DeltaMHa < nb.DeltaMHa {
			nb.QuantumEnergy = best.Energy
			nb.ClassicalEnergy = best.Fci
			nb.DeltaMHa = best.DeltaMHa
			nb.ChemicalAccuracy = bestClaimable
			if nb.ChemicalAccuracy {
				nb.EpistemicVerdict = "VERIFIED"
			} else {
				nb.EpistemicVerdict = "CONTESTED"
			}
		}
		if state.ClassicalAnchor.AnchorComputed && nb.ProvenanceHash == "" {
			nb.ClassicalAnchor = fmt.Sprintf("PySCF STO-3G Full Configuration Interaction (%.5f Ha)", best.Fci)
			nb.ProvenanceHash = provenanceHash(state.SessionID,
				state.QuantumFactors.TargetMolecule, state.QuantumFactors.BondDistance,
				best.Fci, state.QuantumFactors.QASM)
		}
		minPoint := points[0]
		for _, p := range points {
			if p.Energy < minPoint.Energy {
				minPoint = p
			}
		}
		measureLine("VQE PES: %d points; minimum E=%.6f Ha at R=%.4f Å; closest to FCI at R=%.4f Å (Δ=%.3f mHa).%s",
			len(points), minPoint.Energy, minPoint.BondDistance, best.BondDistance, best.DeltaMHa, citeSuffix(cite))
		return marshalReplan(&state, true, "VQE PES folded into trajectory")

	case "reaction":
		if !successTrue() {
			return nil, false, "reaction energy reported success=false"
		}
		var measured, exact, exactFull, uncertainty float64
		var claimable bool
		var molecule, reaction, version string
		for key, dst := range map[string]*float64{
			"reaction_energy": &measured, "reaction_energy_exact": &exact,
			"reaction_energy_exact_full": &exactFull, "uncertainty": &uncertainty,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		for key, dst := range map[string]*string{
			"molecule": &molecule, "reaction": &reaction, "result_version": &version,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if reason, ok := checkMolecularScope(&state, molecule, 0, "reaction"); !ok {
			return nil, false, reason
		}
		if raw, ok := present("claimable"); ok {
			_ = json.Unmarshal(raw, &claimable)
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (reaction): %s measured ΔE=%.6f Ha vs exact %.6f Ha (uncertainty %.3g, claimable=%v).",
			shortID, reaction, measured, exact, uncertainty, claimable))
		exp := CampaignExperiment{
			JobID: jobID, Kind: jobType, Molecule: molecule, Reaction: reaction,
			ReactionEnergy: floatPtr(measured), ReactionEnergyExact: floatPtr(exact),
			Uncertainty: floatPtr(uncertainty), Claimable: claimable, Measured: true,
			ResultVersion: version,
		}
		if exactFull != 0 {
			exp.ReactionEnergyFull = floatPtr(exactFull)
		}
		appendCampaignExperiment(&state, exp, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "reaction energy folded")

	case "excited_state":
		if !successTrue() {
			return nil, false, "excited-state experiment reported success=false"
		}
		var ground, groundExact, excited, excitedExact, gap, gapExact, uncertainty float64
		var claimable bool
		var molecule, version string
		for key, dst := range map[string]*float64{
			"ground_energy": &ground, "ground_energy_exact": &groundExact,
			"excited_energy": &excited, "excited_energy_exact": &excitedExact,
			"gap": &gap, "gap_exact": &gapExact, "uncertainty": &uncertainty,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		for key, dst := range map[string]*string{
			"molecule": &molecule, "result_version": &version,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if reason, ok := checkMolecularScope(&state, molecule, groundExact, "excited_state"); !ok {
			return nil, false, reason
		}
		if raw, ok := present("claimable"); ok {
			_ = json.Unmarshal(raw, &claimable)
		}
		if ground == 0 || excited == 0 {
			return nil, false, "excited-state energies absent"
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (excited_state): ground %.6f (exact %.6f), excited %.6f (exact %.6f), gap %.6f (exact %.6f), uncertainty %.3g, claimable=%v.",
			shortID, ground, groundExact, excited, excitedExact, gap, gapExact, uncertainty, claimable))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Molecule: molecule, GroundEnergy: floatPtr(ground),
			GroundEnergyExact: floatPtr(groundExact), ExcitedEnergy: floatPtr(excited),
			ExcitedEnergyExact: floatPtr(excitedExact), Gap: floatPtr(gap),
			GapExact: floatPtr(gapExact), Uncertainty: floatPtr(uncertainty),
			Claimable: claimable, Measured: true, ResultVersion: version,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "excited-state energies folded")

	case "spin_chain":
		if !successTrue() {
			return nil, false, "spin-chain experiment reported success=false"
		}
		var energy, exact, uncertainty, delta, gap float64
		var nSites int
		var model, backend, resultVersion string
		var claimable bool
		for key, dst := range map[string]*float64{
			"energy": &energy, "energy_exact": &exact, "uncertainty": &uncertainty,
			"delta": &delta, "gap": &gap,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		for key, dst := range map[string]*string{
			"model": &model, "backend": &backend, "result_version": &resultVersion,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if raw, ok := present("n_sites"); ok {
			_ = json.Unmarshal(raw, &nSites)
		}
		if raw, ok := present("claimable"); ok {
			_ = json.Unmarshal(raw, &claimable)
		}
		if energy == 0 || exact == 0 {
			return nil, false, "spin-chain energy/anchor absent"
		}
		// Do not append this to the chemistry Trajectory: FlightRecorder and
		// the workbench chart label trajectory energy as VQE, and a spin-chain
		// energy in coupling units is not a molecular energy. The notebook
		// record is the correct projection until ResultV1 variants reach the UI.
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (spin_chain): %s n=%d measured E=%.6f vs exact %.6f (%.3g gap, uncertainty %.3g, claimable=%v, backend=%s).",
			shortID, model, nSites, energy, exact, gap, uncertainty, claimable, backend))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: model, NSites: nSites,
			Energy: floatPtr(energy), EnergyExact: floatPtr(exact), Gap: floatPtr(gap),
			Uncertainty: floatPtr(uncertainty), Claimable: claimable, Measured: true,
			Backend: backend, ResultVersion: resultVersion,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "spin-chain measurement folded")

	case "spin_chain_hardware":
		if !successTrue() {
			return nil, false, "spin-chain hardware reported success=false"
		}
		var energy, exact, uncertainty, delta float64
		var model, backend, jobRef, resultVersion string
		var claimable, measured bool
		for key, dst := range map[string]*float64{
			"energy": &energy, "energy_exact": &exact,
			"uncertainty": &uncertainty, "delta": &delta,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		for key, dst := range map[string]*string{
			"model": &model, "backend": &backend, "hardware_job_id": &jobRef,
			"result_version": &resultVersion,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if raw, ok := present("claimable"); ok {
			_ = json.Unmarshal(raw, &claimable)
		}
		if raw, ok := present("measured"); ok {
			_ = json.Unmarshal(raw, &measured)
		}
		if energy == 0 || exact == 0 {
			return nil, false, "spin-chain hardware energy/anchor absent"
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (spin_chain_hardware): %s measured E=%.6f vs exact %.6f (delta %.3g, uncertainty %.3g, claimable=%v, measured=%v, backend=%s, vendor=%s).",
			shortID, model, energy, exact, delta, uncertainty, claimable, measured, backend, jobRef))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: model,
			Energy: floatPtr(energy), EnergyExact: floatPtr(exact),
			Uncertainty: floatPtr(uncertainty), Delta: floatPtr(delta),
			Claimable: claimable, Measured: measured, Hardware: true,
			Backend: backend, HardwareJobID: jobRef, ResultVersion: resultVersion,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "spin-chain hardware measurement folded")

	case "hardware_pes":
		if !successTrue() {
			return nil, false, "hardware PES reported success=false"
		}
		var mol string
		if raw, ok := present("molecule"); ok {
			_ = json.Unmarshal(raw, &mol)
		}
		if reason, ok := checkMolecularScope(&state, mol, 0, "hardware_pes"); !ok {
			return nil, false, reason
		}
		rawPoints, ok := present("points")
		if !ok {
			return nil, false, "hardware PES points absent"
		}
		var points []struct {
			BondDistance float64 `json:"bond_distance"`
			Energy       float64 `json:"energy"`
			FCI          float64 `json:"fci_exact_energy"`
			Uncertainty  float64 `json:"uncertainty"`
			DeltaMHa     float64 `json:"delta_mha"`
			Claimable    bool    `json:"claimable"`
			Measured     bool    `json:"measured"`
			Mitigated    bool    `json:"mitigated"`
		}
		if json.Unmarshal(rawPoints, &points) != nil || len(points) == 0 {
			return nil, false, "hardware PES points undecodable"
		}
		for _, p := range points {
			if reason, ok := checkMolecularScope(&state, "", p.FCI, "hardware_pes"); !ok {
				return nil, false, reason
			}
		}
		var backend, jobRef, version string
		for key, dst := range map[string]*string{"backend": &backend, "hardware_job_id": &jobRef, "result_version": &version} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		for _, p := range points {
			state.PesPoints = append(state.PesPoints, PesPoint{
				BondDistance: p.BondDistance, Energy: p.Energy, FCIEnergy: p.FCI,
				UncertaintyMHa: p.Uncertainty * 1000.0, DeltaMHa: p.DeltaMHa,
				ChemicalAccuracy: p.Claimable, Claimable: p.Claimable,
				Hardware: true, Mitigated: p.Mitigated, Backend: backend,
				HardwareJobID: jobRef, ResultVersion: version,
			})
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (hardware_pes): %d QPU points on %s; claimable points %d.",
			shortID, len(points), backend, func() int {
				n := 0
				for _, p := range points {
					if p.Claimable {
						n++
					}
				}
				return n
			}()))
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "hardware PES folded")

	case "thermodynamic_limit":
		if !successTrue() {
			return nil, false, "thermodynamic-limit experiment reported success=false"
		}
		var model string
		var bondDim int
		var finite []struct {
			NSites        int     `json:"n_sites"`
			Energy        float64 `json:"energy"`
			EnergyPerSite float64 `json:"energy_per_site"`
		}
		if raw, ok := present("finite_size"); ok {
			_ = json.Unmarshal(raw, &finite)
		}
		if len(finite) < 2 {
			return nil, false, "thermodynamic-limit experiment has fewer than two finite-size points"
		}
		if raw, ok := present("model"); ok {
			_ = json.Unmarshal(raw, &model)
		}
		if raw, ok := present("bond_dim"); ok {
			_ = json.Unmarshal(raw, &bondDim)
		}
		var limitAvailable bool
		var limitEnergy float64
		if raw, ok := present("thermodynamic_limit"); ok {
			var limit struct {
				Available     bool    `json:"available"`
				EnergyPerSite float64 `json:"energy_per_site"`
			}
			if json.Unmarshal(raw, &limit) == nil {
				limitAvailable = limit.Available
				limitEnergy = limit.EnergyPerSite
			}
		}
		series := make([]map[string]any, 0, len(finite))
		for _, point := range finite {
			series = append(series, map[string]any{
				"n_sites": point.NSites, "energy": point.Energy,
				"energy_per_site": point.EnergyPerSite,
			})
		}
		limitText := "no exact thermodynamic-limit formula wired"
		if limitAvailable {
			limitText = fmt.Sprintf("exact limit %.6f per site", limitEnergy)
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (thermodynamic_limit): %s open chain, DMRG bond dim %d, %d finite sizes; %s; measured=false and claimable=false.",
			shortID, model, bondDim, len(finite), limitText))
		var limitPtr *float64
		if limitAvailable {
			limitPtr = floatPtr(limitEnergy)
		}
		var deltaPtr *float64
		lastPerSite := finite[len(finite)-1].EnergyPerSite
		if limitAvailable {
			deltaPtr = floatPtr(math.Abs(lastPerSite - limitEnergy))
		}
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: model,
			NSites: finite[len(finite)-1].NSites,
			Energy: floatPtr(lastPerSite), EnergyExact: limitPtr, Delta: deltaPtr,
			Series: series, Measured: false, Claimable: false, Status: "simulated",
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "thermodynamic-limit DMRG recorded")

	case "lattice_dynamics":
		if !successTrue() {
			return nil, false, "lattice dynamics reported success=false"
		}
		var series []map[string]any
		if raw, ok := present("times"); ok {
			_ = json.Unmarshal(raw, &series)
		}
		if len(series) == 0 {
			return nil, false, "lattice dynamics has no time trajectory"
		}
		var finalEnergy, finalMag *float64
		lastPt := series[len(series)-1]
		if v, ok := lastPt["energy"].(float64); ok {
			finalEnergy = floatPtr(v)
		}
		if v, ok := lastPt["total_magnetization"].(float64); ok {
			finalMag = floatPtr(v)
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (lattice_dynamics): exact finite-size 2D TFIM quench with %d time points; measured=false and claimable=false.",
			shortID, len(series)))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: "tfim-2d",
			Energy: finalEnergy, Gap: finalMag, Series: series,
			Measured: false, Claimable: false, Status: "simulated",
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "lattice dynamics recorded")

	case "conjecture_run":
		if !successTrue() {
			return nil, false, "conjecture experiment reported success=false"
		}
		var count int
		if raw, ok := present("candidate_count"); ok {
			_ = json.Unmarshal(raw, &count)
		}
		rawCandidates, ok := present("candidates")
		var laws, knownAs []string
		if ok {
			var candidates []struct {
				Law     string `json:"law"`
				Status  string `json:"status"`
				KnownAs string `json:"known_as"`
			}
			if json.Unmarshal(rawCandidates, &candidates) == nil {
				for _, c := range candidates {
					if c.Law != "" {
						laws = append(laws, c.Law+" ["+c.Status+"]")
					}
					if c.KnownAs != "" {
						knownAs = append(knownAs, c.KnownAs)
					}
				}
			}
		}
		nb := ensureNotebook(&state)
		var novelty, noveltyNote, version string
		for key, dst := range map[string]*string{
			"novelty_status": &novelty, "novelty_note": &noveltyNote,
			"result_version": &version,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		line := fmt.Sprintf("Job %s (conjecture): %d exact finite-scope candidate(s) verified on holdout; not a theorem and not a claim.", shortID, count)
		if len(laws) > 0 {
			line += " " + strings.Join(laws, "; ")
		}
		nb.Sections = append(nb.Sections, line)
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, CandidateCount: count,
			NoveltyStatus: novelty, NoveltyNote: noveltyNote, Laws: laws,
			KnownAs: knownAs, ResultVersion: version, Status: "conjecture", Measured: false,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "conjecture candidates recorded")

	case "classical_challenger":
		if !successTrue() {
			return nil, false, "classical_challenger reported success=false"
		}
		var mol, primary, energyKind, version string
		var energy float64
		for key, dst := range map[string]*string{"molecule": &mol, "primary_method": &primary, "primary_energy_kind": &energyKind, "result_version": &version} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if raw, ok := present("primary_energy_hartree"); ok {
			_ = json.Unmarshal(raw, &energy)
		}
		if energy == 0 || strings.TrimSpace(primary) == "" {
			return nil, false, "classical_challenger primary energy/method absent"
		}
		measureLine("classical challenger primary=%s E=%.6f Ha (%s); measured=false, claimable=false, not a quantum claim.", primary, energy, energyKind)
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Molecule: mol,
			Energy: floatPtr(energy), Model: primary,
			Backend: "pyscf-classical-challenger", Status: "computational",
			ResultVersion: version, Measured: false, Hardware: false, Claimable: false,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "classical challenger folded as computational anchor")

	case "chemistry_active_space":
		if !successTrue() {
			return nil, false, "chemistry_active_space reported success=false"
		}
		var mol, method, candidateID, version string
		var ncas, nelecas int
		if raw, ok := present("molecule"); ok {
			_ = json.Unmarshal(raw, &mol)
		}
		if raw, ok := present("suggested_active_space"); ok {
			var suggested map[string]any
			if json.Unmarshal(raw, &suggested) == nil {
				method, _ = suggested["selection_method"].(string)
				candidateID, _ = suggested["candidate_id"].(string)
				if f, ok := suggested["ncas"].(float64); ok {
					ncas = int(f)
				}
				if f, ok := suggested["nelecas"].(float64); ok {
					nelecas = int(f)
				}
			}
		}
		if raw, ok := present("result_version"); ok {
			_ = json.Unmarshal(raw, &version)
		}
		if ncas <= 0 || nelecas <= 0 {
			return nil, false, "active-space recommendation absent"
		}
		measureLine("active-space candidate %s (%s) CAS(%d,%d); advisory only, claimable=false.", candidateID, method, nelecas, ncas)
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Molecule: mol, Model: method,
			Backend: "pyscf-active-space-workbench", Status: "computational",
			ResultVersion: version, Measured: false, Hardware: false, Claimable: false,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "active-space candidates folded as advisory")

	case "periodic_band_gap":
		if !successTrue() {
			return nil, false, "periodic_band_gap reported success=false"
		}
		var model, version string
		var gap float64
		var sites int
		if raw, ok := present("model"); ok {
			_ = json.Unmarshal(raw, &model)
		}
		if raw, ok := present("sites"); ok {
			_ = json.Unmarshal(raw, &sites)
		}
		if raw, ok := present("interacting_charge_gap_hartree"); ok {
			_ = json.Unmarshal(raw, &gap)
		}
		if raw, ok := present("result_version"); ok {
			_ = json.Unmarshal(raw, &version)
		}
		if model == "" || sites < 2 || gap == 0 {
			return nil, false, "periodic_band_gap model/sites/gap absent"
		}
		measureLine("periodic model %s sites=%d charge gap=%.6f Ha (exact diagonalization toy model); measured=false, claimable=false, not a DFT material result.", model, sites, gap)
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Molecule: "periodic_model_1d", Model: model,
			Energy: floatPtr(gap), Backend: "exact-diagonalization-periodic-model",
			Status: "computational", ResultVersion: version,
			Measured: false, Hardware: false, Claimable: false,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "periodic toy-model gap folded as computational evidence")

	case "sqd_offline":
		if !successTrue() {
			return nil, false, "sqd_offline reported success=false"
		}
		var molecule, anchorMode, version string
		var energy, exact, deltaMHa, uncertainty float64
		for key, dst := range map[string]*float64{
			"energy": &energy, "energy_exact": &exact,
			"delta_mha": &deltaMHa, "uncertainty": &uncertainty,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		for key, dst := range map[string]*string{
			"molecule": &molecule, "anchor_mode": &anchorMode, "result_version": &version,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		claimable := false
		if raw, ok := present("claimable"); ok {
			_ = json.Unmarshal(raw, &claimable)
		}
		if energy == 0 || exact == 0 {
			return nil, false, "sqd_offline energies absent"
		}
		measureLine("SQD offline measured E=%.6f Ha vs active-space CASCI %.6f Ha (Δ=%.3f mHa, anchor=%s); claimable=%v.",
			energy, exact, deltaMHa, anchorMode, claimable)
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Molecule: molecule, Model: "sqd_offline_sc_core",
			Energy: floatPtr(energy), EnergyExact: floatPtr(exact),
			Uncertainty: floatPtr(uncertainty), Delta: floatPtr(deltaMHa / 1000.0),
			Claimable: claimable, Measured: true, Hardware: false,
			Backend: "qiskit-aer-simulator", ResultVersion: version,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "offline SQD energy folded as active-space computational evidence")

	case "bio_align":
		if !successTrue() {
			return nil, false, "bio_align reported success=false"
		}
		var validation, evidenceClass, mode string
		for key, dst := range map[string]*string{
			"experimental_validation": &validation,
			"evidence_class":          &evidenceClass,
			"mode":                    &mode,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		var claimableBool bool
		claimablePresent := false
		if raw, ok := present("claimable"); ok {
			if json.Unmarshal(raw, &claimableBool) == nil {
				claimablePresent = true
				if claimableBool {
					return nil, false, "bio_align result claims claimable=true; refusing computational promotion"
				}
			}
		}
		if !claimablePresent || strings.TrimSpace(validation) != "not_assessed" ||
			strings.TrimSpace(evidenceClass) != "computational_structure_alignment" {
			return nil, false, "bio_align result is missing the computational-only evidence gate"
		}
		rawBest, ok := present("best")
		if !ok {
			return nil, false, "bio_align result carries no best hit"
		}
		var best map[string]any
		if err := json.Unmarshal(rawBest, &best); err != nil || best == nil {
			return nil, false, "bio_align best hit is undecodable"
		}
		var tm, rmsd float64
		if raw, ok := best["tm_score"]; ok {
			if v, ok := raw.(float64); ok {
				tm = v
			}
		}
		if raw, ok := best["rmsd"]; ok {
			if v, ok := raw.(float64); ok {
				rmsd = v
			}
		}
		targetID, _ := best["target_id"].(string)
		alignedFloat, _ := best["aligned_residues"].(float64)
		aligned := int(alignedFloat)
		if targetID == "" || aligned <= 0 {
			return nil, false, "bio_align best hit is missing target_id or aligned_residues"
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (bio_align): computational structural %s best target=%s TM=%.4f RMSD=%.3f A aligned=%d; measured=false, claimable=false, not experimentally validated (Z-score not reported).",
			shortID, mode, targetID, tm, rmsd, aligned))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: targetID,
			BioAlignMode: mode, BestTarget: targetID,
			TMScore: floatPtr(tm), RMSD: floatPtr(rmsd), AlignedResidues: aligned,
			Backend: "kubona-bioalign-tmalign-style", Status: "computational",
			Measured: false, Hardware: false, Claimable: false,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "BioAlign computational result folded without claim promotion")

	case "qaoa_run", "qaoa_hardware":
		if !successTrue() {
			return nil, false, "QAOA reported success=false"
		}
		var value, exact, ratio float64
		var optimal int
		var backend, jobRef, resultVersion string
		var claimable, hardware bool
		measuredFlag := true
		for key, dst := range map[string]*float64{
			"energy": &value, "energy_exact": &exact, "approximation_ratio": &ratio,
		} {
			if raw, ok := present(key); ok {
				var v float64
				if err := json.Unmarshal(raw, &v); err == nil {
					*dst = v
				}
			}
		}
		if value == 0 {
			if raw, ok := present("measured_cut"); ok {
				_ = json.Unmarshal(raw, &value)
			}
		}
		if raw, ok := present("optimal_cut"); ok {
			_ = json.Unmarshal(raw, &optimal)
		}
		// E2E-10: QAOA classical anchor is the exact MaxCut optimum (optimal_cut)
		// whenever recorded; energy_exact is the noiseless QAOA statevector cut,
		// not the classical benchmark optimum.
		anchorVal := exact
		if optimal > 0 {
			anchorVal = float64(optimal)
		}
		if value == 0 && anchorVal == 0 {
			return nil, false, "QAOA value absent"
		}
		for key, dst := range map[string]*string{
			"backend": &backend, "hardware_job_id": &jobRef, "result_version": &resultVersion,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if raw, ok := present("claimable"); ok {
			_ = json.Unmarshal(raw, &claimable)
		}
		if raw, ok := present("hardware"); ok {
			_ = json.Unmarshal(raw, &hardware)
		}
		if jobType == "qaoa_hardware" {
			hardware = true
		}
		if raw, ok := present("measured"); ok {
			_ = json.Unmarshal(raw, &measuredFlag)
		}
		ensureNotebook(&state)
		measureLine("QAOA MaxCut measured %.3f (exact optimizer %.3f) vs classical optimum %d; ratio %.4f.%s",
			value, exact, optimal, ratio, citeSuffix(cite))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: "maxcut",
			Energy: floatPtr(value), EnergyExact: floatPtr(anchorVal),
			Gap: floatPtr(ratio), Claimable: claimable, Measured: measuredFlag,
			Hardware: hardware, Backend: backend, HardwareJobID: jobRef,
			ResultVersion: resultVersion,
		}, jobID)
		return marshalReplan(&state, true, "QAOA result recorded")

	case "claim_eval":
		var alpha, beta, gamma *float64
		for key, dst := range map[string]**float64{
			"corroborated_amplitude": &alpha,
			"contested_amplitude":    &beta,
			"unverified_amplitude":   &gamma,
		} {
			if raw, ok := present(key); ok {
				var v float64
				if err := json.Unmarshal(raw, &v); err == nil {
					*dst = &v
				}
			}
		}
		if alpha == nil && beta == nil && gamma == nil {
			return nil, false, "no evaluated amplitudes present"
		}
		ep := ensureEpistemics(&state)
		if alpha != nil {
			ep.AlphaCorroborated = *alpha
		}
		if beta != nil {
			ep.BetaContested = *beta
		}
		if gamma != nil {
			ep.GammaUnverified = *gamma
		}
		ep.PCorrelated = ep.AlphaCorroborated * ep.AlphaCorroborated * 100.0
		passes := false
		rawPass, ok := present("passes_chemical_accuracy")
		if !ok {
			// Absent verdict is not a failing verdict: folding
			// "contested" here would invent an evaluation outcome.
			return nil, false, "verdict unknown"
		}
		_ = json.Unmarshal(rawPass, &passes)
		var delta float64
		deltaKnown := false
		if rawDelta, ok := present("delta_mha"); ok {
			if json.Unmarshal(rawDelta, &delta) == nil {
				deltaKnown = true
			}
		}
		reason := ""
		if raw, ok := present("verdict_reason"); ok {
			_ = json.Unmarshal(raw, &reason)
		}
		if passes {
			if !state.ClassicalAnchor.AnchorComputed {
				// A pass against an uncomputed anchor verifies nothing:
				// the evaluator blessed fallback numbers. Amplitudes fold
				// (real tribunal output — the record is transcribed, not
				// rewritten), but collapse is withheld loudly (R3).
				ep.Status = "CONTESTED"
				ep.Statement = "Evaluated claim passed against an UNCOMPUTED anchor — collapse withheld: " + boundClaim(reason)
				measureLine("claim evaluated: PASS WITHHELD (anchor uncomputed). %s%s", boundClaim(reason), citeSuffix(cite))
			} else {
				ep.Status = "COLLAPSED_VERIFIED"
				measureLine("claim evaluated: chemical accuracy PASSED. %s%s", boundClaim(reason), citeSuffix(cite))
			}
		} else {
			ep.Status = "CONTESTED"
			ep.Statement = "Evaluated claim failed chemical accuracy: " + boundClaim(reason)
			measureLine("claim evaluated: chemical accuracy FAILED. %s%s", boundClaim(reason), citeSuffix(cite))
		}
		// Mechanical contradiction check: the verdict flag and the measured
		// delta must agree (pass ⟺ Δ ≤ 1.6). A mismatch means the evaluator
		// contradicts its own evidence — recorded loudly, never smoothed
		// over. This is the thinnest real contradiction detector: no LLM,
		// just arithmetic over the verdict just folded.
		if deltaKnown && ((passes && delta > 1.6) || (!passes && delta <= 1.6)) {
			measureLine("CONTRADICTION: verdict flag disagrees with measured Δ=%.2f mHa (passes=%v).", delta, passes)
		}
		return marshalReplan(&state, true, "epistemics set from evaluated verdict")

	case "mitigate", "mitigate_json":
		if !successTrue() {
			return nil, false, "mitigation reported success=false"
		}
		var method string
		if raw, ok := present("method_used"); ok {
			_ = json.Unmarshal(raw, &method)
		}
		if method == "" {
			return nil, false, "no mitigation method recorded"
		}
		var unmit, mit, bound float64
		// W1.14: all three values are the measurement — absent inputs
		// refuse instead of printing 0.0 defaults as measured results.
		rawUnmit, okU := present("unmitigated_value")
		if !okU {
			return nil, false, "unmitigated value absent"
		}
		if err := json.Unmarshal(rawUnmit, &unmit); err != nil {
			return nil, false, "unmitigated value undecodable"
		}
		rawMit, ok := present("mitigated_value")
		if !ok {
			return nil, false, "mitigated value absent"
		}
		if err := json.Unmarshal(rawMit, &mit); err != nil {
			return nil, false, "mitigated value undecodable"
		}
		rawBound, okB := present("error_bound")
		if !okB {
			return nil, false, "error bound absent"
		}
		if err := json.Unmarshal(rawBound, &bound); err != nil {
			return nil, false, "error bound undecodable"
		}
		measureLine("%s mitigation: %.6f -> %.6f (bound %.2e).", method, unmit, mit, bound)
		return marshalReplan(&state, true, "mitigation recorded")

	case "circuit_cut":
		if !successTrue() {
			return nil, false, "cut reported success=false"
		}
		// The bridge reports fragments (each with fragment_id and QASM);
		// total_cuts is optional. The count derives from the array when
		// absent — arithmetic over the payload, never invention. Fragment
		// QASM is not stored (kilobytes each); ids and cut qubits are.
		frags := []any{}
		if rawFrags, ok := present("fragments"); ok {
			var decoded []map[string]json.RawMessage
			if err := json.Unmarshal(rawFrags, &decoded); err == nil {
				for _, f := range decoded {
					var idx int
					_ = json.Unmarshal(f["fragment_id"], &idx)
					entry := map[string]any{"fragment": idx}
					var cutQubits []int32
					if rawQ, ok := f["cut_qubits"]; ok {
						if json.Unmarshal(rawQ, &cutQubits) == nil && len(cutQubits) > 0 {
							entry["cut_qubits"] = cutQubits
						}
					}
					frags = append(frags, entry)
				}
			}
		}
		cuts := len(frags)
		if rawCuts, ok := present("total_cuts"); ok {
			_ = json.Unmarshal(rawCuts, &cuts)
		}
		if cuts == 0 && len(frags) == 0 {
			return nil, false, "cut produced nothing"
		}
		state.QuantumFactors.WireCuts = []any{map[string]any{
			"measured": true, "job_id": shortID,
			"total_cuts": cuts, "fragments": frags,
		}}
		measureLine("cut into fragments with %d wire cuts.", cuts)
		return marshalReplan(&state, true, "cut recorded")

	case "pes_sweep":
		// A sweep changes no reference state: the campaign anchor stays
		// the equilibrium value, the trajectory stays optimizer output.
		// What folds is the computed table, as one bounded section, plus
		// the coarse FCI minimum (argmin over successful points only —
		// a single point has no minimum to claim).
		if !successTrue() {
			return nil, false, "sweep reported success=false"
		}
		rawPts, ok := present("points")
		if !ok {
			return nil, false, "sweep has no points"
		}
		var pts []map[string]json.RawMessage
		if err := json.Unmarshal(rawPts, &pts); err != nil || len(pts) == 0 {
			return nil, false, "sweep points undecodable"
		}
		var mol string
		if raw, ok := present("molecule"); ok {
			_ = json.Unmarshal(raw, &mol)
		}
		var lines []string
		type okPt struct {
			r, fci float64
		}
		var good []okPt
		rMin, rMax := 0.0, 0.0
		for i, pm := range pts {
			rawR, ok := pm["r"]
			if !ok {
				return nil, false, "sweep point missing geometry"
			}
			var r float64
			if err := json.Unmarshal(rawR, &r); err != nil {
				return nil, false, "sweep geometry undecodable"
			}
			if i == 0 {
				rMin, rMax = r, r
			} else {
				if r < rMin {
					rMin = r
				}
				if r > rMax {
					rMax = r
				}
			}
			var rhf, fci float64
			rOK, fOK := false, false
			if raw, ok := pm["rhf_energy"]; ok {
				rOK = json.Unmarshal(raw, &rhf) == nil
			}
			if raw, ok := pm["fci_energy"]; ok {
				fOK = json.Unmarshal(raw, &fci) == nil
			}
			if rOK && fOK {
				good = append(good, okPt{r, fci})
				lines = append(lines, fmt.Sprintf("  R=%.4f A  RHF=%.5f  FCI=%.5f Ha", r, rhf, fci))
				continue
			}
			reason := "energies absent"
			if raw, ok := pm["error"]; ok {
				var e string
				if json.Unmarshal(raw, &e) == nil && e != "" {
					reason = boundClaim(e)
				}
			}
			lines = append(lines, fmt.Sprintf("  R=%.4f A  anchor failed: %s", r, reason))
		}
		if len(good) == 0 {
			return nil, false, "sweep measured no geometry"
		}
		head := fmt.Sprintf("%s classical PES, %d points R=%.4f..%.4f A:", mol, len(pts), rMin, rMax)
		if len(good) >= 2 {
			best := good[0]
			for _, g := range good[1:] {
				if g.fci < best.fci {
					best = g
				}
			}
			lines = append(lines, fmt.Sprintf("  coarse FCI minimum near R=%.4f A", best.r))
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections,
			"Job "+shortID+" (pes_sweep): "+head+"\n"+strings.Join(lines, "\n"))
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "PES table folded")

	case "qec_code_eval", "qec_distance":
		var codeName, dKind, canonHash, catalogRel string
		var n, k, d int
		var decomposable, catalogKnown bool
		for key, dst := range map[string]*string{
			"code_name": &codeName, "d_kind": &dKind,
			"canonical_hash": &canonHash, "catalog_relation": &catalogRel,
		} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		for key, dst := range map[string]*int{"n": &n, "k": &k, "d": &d} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if raw, ok := present("decomposable"); ok {
			_ = json.Unmarshal(raw, &decomposable)
		}
		if raw, ok := present("catalog_known"); ok {
			_ = json.Unmarshal(raw, &catalogKnown)
		}
		if n <= 0 || k <= 0 {
			return nil, false, "QEC code evaluation missing valid n/k"
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (%s): %s [[%d,%d,%d]] (%s), decomposable=%v, catalog=%s (known=%v, hash=%s).%s",
			shortID, jobType, codeName, n, k, d, dKind, decomposable, catalogRel, catalogKnown, shortJobID(canonHash), citeSuffix(cite)))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: codeName, NSites: n,
			Backend:  "HiGHS MILP / GF(2)",
			Measured: true, Claimable: dKind == "proved" && !decomposable && !catalogKnown,
			Status: dKind,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "QEC code evaluation folded")

	case "qec_memory_sim":
		var codeName, decoder string
		var ler, ciLow, ciHigh float64
		var totalQubits, dCirc int
		for key, dst := range map[string]*string{"code_name": &codeName, "decoder": &decoder} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		for key, dst := range map[string]*float64{"ler": &ler, "ci_low": &ciLow, "ci_high": &ciHigh} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		for key, dst := range map[string]*int{"total_qubits": &totalQubits, "d_circ": &dCirc} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if codeName == "" && totalQubits <= 0 {
			return nil, false, "QEC memory simulation missing code metadata"
		}
		solverBackend := "Stim + BP+LSD"
		if strings.TrimSpace(decoder) != "" {
			solverBackend = "Stim + " + strings.ToUpper(strings.TrimSpace(decoder))
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (qec_memory_sim): %s (%d total qubits, decoder=%s, d_circ=%d) LER=%.6g [%.6g, %.6g].%s",
			shortID, codeName, totalQubits, decoder, dCirc, ler, ciLow, ciHigh, citeSuffix(cite)))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: codeName, NSites: totalQubits,
			Backend: solverBackend,
			Energy:  floatPtr(ler), Uncertainty: floatPtr(ciHigh - ciLow),
			Measured: true, Claimable: false, Status: "simulated",
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "QEC memory simulation folded")

	case "qec_campaign_b":
		var codeName, decoder, bestSchedule string
		var ler float64
		var n int
		for key, dst := range map[string]*string{"code_name": &codeName, "decoder": &decoder, "best_schedule": &bestSchedule} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if raw, ok := present("ler"); ok {
			_ = json.Unmarshal(raw, &ler)
		}
		if raw, ok := present("n"); ok {
			_ = json.Unmarshal(raw, &n)
		}
		if codeName == "" {
			codeName = bestSchedule
		}
		solverBackend := "Stim + BP+LSD"
		if strings.TrimSpace(decoder) != "" {
			solverBackend = "Stim + " + strings.ToUpper(strings.TrimSpace(decoder))
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (qec_campaign_b): %s best_schedule=%s decoder=%s LER=%.6g.%s",
			shortID, codeName, bestSchedule, decoder, ler, citeSuffix(cite)))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: codeName, NSites: n,
			Backend: solverBackend, Energy: floatPtr(ler),
			Measured: true, Claimable: false, Status: "ranked",
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "QEC Campaign B folded")

	case "qec_campaign_a":
		var codeName string
		var n, k, d, evals int
		if raw, ok := present("code_name"); ok {
			_ = json.Unmarshal(raw, &codeName)
		}
		for key, dst := range map[string]*int{"n": &n, "k": &k, "d": &d, "evaluations": &evals} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (qec_campaign_a): %s [[%d,%d,%d]] (%d evaluations).%s",
			shortID, codeName, n, k, d, evals, citeSuffix(cite)))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: codeName, NSites: n,
			Backend:  "OpenEvolve + MAP-Elites",
			Measured: true, Claimable: false, Status: "evolved",
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "QEC Campaign A folded")

	case "qec_magic_state_search":
		var codeName string
		var n, k, d int
		var gamma float64
		var verified bool
		if raw, ok := present("code_name"); ok {
			_ = json.Unmarshal(raw, &codeName)
		}
		for key, dst := range map[string]*int{"n": &n, "k": &k, "d": &d} {
			if raw, ok := present(key); ok {
				_ = json.Unmarshal(raw, dst)
			}
		}
		if raw, ok := present("gamma"); ok {
			_ = json.Unmarshal(raw, &gamma)
		}
		if raw, ok := present("verified"); ok {
			_ = json.Unmarshal(raw, &verified)
		}
		status := "checked"
		if verified {
			status = "verified"
		}
		nb := ensureNotebook(&state)
		nb.Sections = append(nb.Sections, fmt.Sprintf(
			"Job %s (qec_magic_state_search): %s [[%d,%d,%d]] gamma=%.4f verified=%v.%s",
			shortID, codeName, n, k, d, gamma, verified, citeSuffix(cite)))
		appendCampaignExperiment(&state, CampaignExperiment{
			JobID: jobID, Kind: jobType, Model: codeName, NSites: n,
			Backend: "Exact Stabilizer Verifier", Energy: floatPtr(gamma),
			Measured: true, Claimable: verified, Status: status,
		}, jobID)
		trimMeasurementLines(&state)
		return marshalReplan(&state, true, "QEC Magic-State verification folded")

	default:
		return nil, false, "unknown job type " + jobType
	}
}

// RecordJobFailure records a failed experiment job as a negative-result
// campaign entry. Measured and claimable stay false; the reason is retained
// verbatim (bounded by the job record) so a failure is not silently dropped.
func RecordJobFailure(stateJSON []byte, jobID, jobType, reason string) (updated []byte, changed bool, note string) {
	var state CampaignState
	if err := json.Unmarshal(stateJSON, &state); err != nil {
		return nil, false, "campaign undecodable"
	}
	if strings.TrimSpace(reason) == "" {
		reason = "job failed without a recorded reason"
	}
	for _, existing := range state.Experiments {
		if existing.JobID == jobID {
			return nil, false, "failure already folded"
		}
	}
	state.Experiments = append(state.Experiments, CampaignExperiment{
		JobID: jobID, Kind: jobType, Status: "failed",
		Measured: false, Claimable: false, Error: reason,
	})
	if len(state.Experiments) > 50 {
		state.Experiments = state.Experiments[len(state.Experiments)-50:]
	}
	nb := ensureNotebook(&state)
	nb.Sections = append(nb.Sections, "Job "+shortJobID(jobID)+" ("+jobType+"): FAILED — "+reason)
	trimMeasurementLines(&state)
	return marshalReplan(&state, true, "failed job recorded as a negative result")
}

func shortJobID(jobID string) string {
	if len(jobID) > 8 {
		return jobID[:8]
	}
	return jobID
}

func appendResultRef(state *CampaignState, jobID, kind, version string, receipt *experimentresult.Receipt) {
	if receipt == nil && version == "" {
		return
	}
	for i := range state.ResultReceipts {
		if state.ResultReceipts[i].JobID == jobID {
			state.ResultReceipts[i].Kind = kind
			state.ResultReceipts[i].ResultVersion = version
			state.ResultReceipts[i].Receipt = receipt
			return
		}
	}
	state.ResultReceipts = append(state.ResultReceipts, CampaignResultRef{
		JobID: jobID, Kind: kind, ResultVersion: version, Receipt: receipt,
	})
	if len(state.ResultReceipts) > 50 {
		state.ResultReceipts = state.ResultReceipts[len(state.ResultReceipts)-50:]
	}
}

func floatPtr(value float64) *float64 { return &value }

func appendCampaignExperiment(state *CampaignState, experiment CampaignExperiment, jobID string) {
	for _, existing := range state.Experiments {
		if existing.JobID == jobID {
			return
		}
	}
	state.Experiments = append(state.Experiments, experiment)
	if len(state.Experiments) > 50 {
		state.Experiments = state.Experiments[len(state.Experiments)-50:]
	}
}

func marshalReplan(state *CampaignState, changed bool, note string) ([]byte, bool, string) {
	if !changed {
		return nil, false, note + " (no state change)"
	}
	state.UpdatedAt = time.Now().UTC()
	out, err := json.Marshal(state)
	if err != nil {
		return nil, false, "remarshal failed"
	}
	return out, true, note
}

// trimMeasurementLines drops the oldest "Job …" provenance lines past the
// cap. Narrative sections are never candidates for removal.
func ensureNotebook(state *CampaignState) *SystematicNotebook {
	if state.Notebook == nil {
		target := strings.TrimSpace(state.TargetSystem)
		if target == "" {
			target = strings.TrimSpace(state.QuantumFactors.TargetMolecule)
		}
		if target == "" {
			target = "campaign"
		}
		suffix := state.SessionID
		if len(suffix) > 8 {
			suffix = suffix[:8]
		}
		state.Notebook = &SystematicNotebook{
			ID:               "nb-" + strings.ToLower(strings.ReplaceAll(target, " ", "-")) + "-" + suffix,
			Title:            target + " Campaign Notebook",
			CreatedAt:        time.Now().UTC().Format(time.RFC3339),
			ClassicalAnchor:  "not computed",
			EpistemicVerdict: "PENDING",
			Sections:         []string{},
		}
		// A campaign is created with a live classical anchor. The notebook
		// must cite it from the first measurement onward; the old placeholder
		// survived forever unless a separate classical_anchor job happened to
		// fold later (observed on the H2 audit campaign).
		if state.ClassicalAnchor.AnchorComputed {
			state.Notebook.ClassicalAnchor = fmt.Sprintf(
				"PySCF STO-3G Full Configuration Interaction (%.5f Ha)",
				state.ClassicalAnchor.FciExactEnergy)
			state.Notebook.ProvenanceHash = provenanceHash(state.SessionID,
				state.QuantumFactors.TargetMolecule, state.QuantumFactors.BondDistance,
				state.ClassicalAnchor.FciExactEnergy, state.QuantumFactors.QASM)
		}
	}
	return state.Notebook
}

func ensureEpistemics(state *CampaignState) *EpistemicState {
	if state.Epistemics == nil {
		state.Epistemics = &EpistemicState{Status: "UNVERIFIED", Sources: []string{}}
	}
	return state.Epistemics
}

func trimMeasurementLines(state *CampaignState) {
	if state.Notebook == nil {
		return
	}
	for len(state.Notebook.Sections) > maxNotebookSections {
		dropped := false
		for i, sec := range state.Notebook.Sections {
			if strings.HasPrefix(sec, "Job ") {
				state.Notebook.Sections = append(state.Notebook.Sections[:i], state.Notebook.Sections[i+1:]...)
				dropped = true
				break
			}
		}
		if !dropped {
			return
		}
	}
}

// provenanceHash derives the campaign's Merkle identity from the inputs
// that define it. Synthesis and replan share it so a recomputed anchor
// re-hashes identically instead of forking the scheme.
func provenanceHash(sessionID, mol string, bondDist, fciVal float64, qasmCode string) string {
	// W1.14: full-precision floats — the old %.5f aliased distinct
	// (bond, energy) pairs to one provenance hash.
	hasher := kcrypto.NewSHA256()
	hasher.Write([]byte(strings.Join([]string{
		sessionID, mol,
		strconv.FormatFloat(bondDist, 'g', -1, 64),
		strconv.FormatFloat(fciVal, 'g', -1, 64),
		qasmCode,
	}, ":")))
	return fmt.Sprintf("sha256:%s", hex.EncodeToString(hasher.Sum(nil)))
}

// citeSuffix renders a resolvable record citation for a notebook line.
func citeSuffix(cite string) string {
	if strings.TrimSpace(cite) == "" {
		return ""
	}
	return " [" + strings.TrimSpace(cite) + "]"
}

func boundClaim(s string) string {
	t := strings.TrimSpace(s)
	if len([]rune(t)) > 160 {
		t = string([]rune(t)[:160]) + "…"
	}
	if t == "" {
		t = "no reason recorded"
	}
	return t
}
