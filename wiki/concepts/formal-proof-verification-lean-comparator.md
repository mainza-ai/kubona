---
name: Formal Proof Verification with Lean 4 and Comparator
type: concept
tags: [concept, formal-verification, lean4, comparator, epistemics, proof-checking]
date: 2026-10-08
updated: 2026-11-29
status: adopted
sources: [source-openai-math-corpus, source-architecture-paper, source-lean-4-36-release-2026-11-29]
---

# Formal Proof Verification with Lean 4 and Comparator

**Formal Proof Verification** is the process of certifying mathematical proofs and algorithmic properties through computer-checked formal logic, where every deductive step is validated down to foundational axioms.

In Kubona, formal verification provides the highest tier of epistemic certainty, creating an unshakeable bridge between continuous physical simulation and discrete mathematical truth ((source-openai-math-corpus)).

---

## 1. The Epistemic Gap: Simulation vs Proof

Scientific discovery platforms typically rely on empirical simulation:
- Quantum circuit execution on QPUs or statevector simulators yields statistical sampling distributions ($N$ shots, fidelity $F$, variance $\sigma^2$).
- Classical numerical algorithms (FCI, DMRG, DFT) yield floating-point approximations subject to truncation and basis-set errors.

While empirical simulation is essential for exploring physics, it cannot establish universal validity. Formal verification bridges this gap:

| Dimension | Empirical Simulation | Formal Proof Verification |
|---|---|---|
| **Substrate** | Qiskit, PennyLane, PySCF | Lean 4, Mathlib, Comparator |
| **Output** | Expectation value $\langle H \rangle \pm \epsilon$ | Axiomatic derivation $\vdash \forall x, P(x)$ |
| **Epistemic weight** | $\rho < 1.0$ (probabilistic, noise-prone) | $\rho = 1.0$ (deductive certainty) |
| **Failure mode** | Barren plateaus, noise bias, local minima | Incomplete proof (`sorryAx`), unpermitted axioms |

---

## 2. Comparator and the Anti-Cheating Invariant

A persistent hazard in automated AI theorem proving is "cheating" through:
1. Re-defining terms so that the theorem becomes vacuously true.
2. Introducing `sorry` or `admit` tactics that bypass proof obligations.
3. Postulating arbitrary unproven axioms.

The **Comparator** harness used in `openai/math` solves this decisively by enforcing three invariants ((source-openai-math-corpus)):
1. **Separation of Problem and Solution:** The challenge specification (`challenge_module`) is completely immutable and defined separately from the model's proof file (`solution_module`).
2. **Declaration Binding:** The theorem name tested must match the exact signature declared in the challenge.
3. **Axiom Whitelist:** The proof's dependency graph is checked against the three standard Lean axioms:
   $$\mathcal{A}_{\text{permitted}} = \{\texttt{propext}, \texttt{Quot.sound}, \texttt{Classical.choice}\}$$
   Any occurrence of unpermitted axioms, inconsistent axioms, or `sorryAx` immediately triggers an execution failure.

---

## 3. Kubona Platform Implementation (`platform/kubona/eval/comparator_eval.py`)

Kubona implements formal verification as a first-class evaluation pipeline:

```python
from kubona.eval.comparator_eval import ComparatorChallengeRegistry
from kubona.provenance import Ledger

registry = ComparatorChallengeRegistry()
ledger = Ledger(tenant="math-verification-lab")

# Validate proof axioms
result = registry.verify_axioms(
    challenge_name="QuasiRiemannHypothesis",
    axioms_used=["propext", "Classical.choice"],
    ledger=ledger
)
assert result.ok
```

When verified, the event is appended to Kubona's tamper-evident hash-chained [[provenance-and-reproducibility|ledger]], providing cryptographic provenance for mathematical discoveries.

`verify_lean4_live` is the kernel path: it runs the archived comparator
(`lake env comparator ComparatorChallenges/<Name>.json`) inside the pinned
sandbox and only attests `live_kernel_proven` when the kernel actually accepts
the solution. Axiom-only checks remain a weaker, non-kernel mode.

---

## 4. Live verification status (2026-11-18)

The boundary is no longer only implemented; it has run a live kernel proof:

- **Challenge:** `ThreeStateSupercritical`
  (`OAI.ThreeState.poisson_supercritical`,
  `OAI.ThreeState.regular_supercritical`).
- **Toolchain:** Lean v4.34.1 from the checksummed release tarball; comparator
  v4.34.0 with `lean4export` v4.34.0 and landrun v0.1.17 (comparator merged
  into Lean core at v4.35.0; this corpus is pinned to 4.34.1).
- **Result:** 8,950 targets built; both environments exported; the kernel
  accepted the solution — `live_kernel_proven`, axioms `propext`,
  `Quot.sound`, `Classical.choice`, `sorryAx` count 0.
- **Attestation:** proof hash `4762a59cac58…`; the API accepted the signed
  attestation (HTTP 201, event 780).
- **Host requirement:** a standard Linux kernel with working landrun
  (Colima virtiofs, a Linux host, or CI). Docker Desktop's linuxkit kernel
  cannot run landrun's rules. Full runbook:
  `docs/lean-comparator-runbook-2026-11-18.md`.

---

## 5. Lean 4.36 comparator status (2026-11-29)

Lean **4.36.0** replaces the archived comparator with the in-core
`lake comparator` / `lake check` and bundles five independent kernels:
`leanchecker-paranoid`, `lean4lean`, `nanoda`, `con-leche`, and `con-ron`.
The source-mode sandbox is **bwrap** (not `landrun`), and the project must
carry a `lake-manifest.json`.

Verified behavior on a real challenge/solution pair:

- `lake comparator` accepts a valid solution; `--paranoid` accepts it under
  all five kernels.
- A `sorry` solution is rejected with `Illegal axiom detected: 'sorryAx'`.
- A mismatched statement is rejected with
  `Challenge and solution theorem statement do not match`.
- `lake check` rejects `sorryAx` on a single target; with multiple
  `defaultTargets` it checks only the **last** target, so it is not a safe
  multi-target proof gate.
- Export mode (`--challenge-from-export` / `--solution-from-export`) can be
  replayed in a hardened `--read-only --network none --cap-drop ALL` container
  with `--inadvisably-no-sandbox`: no project code executes, only the trusted
  kernel replays the NDJSON export. The valid export passed; a `sorry` export
  was rejected.

The 4.36 adapter is implemented: `LeanSandboxConfig.from_env`, the
`lake comparator` source path, two-stage export builders,
`verify_lean4_export`, the CLI `--mode export`, and
`scripts/comparator-export-verify.py`. A live export run produced a signed
`live_kernel_proven` attestation with `lean_toolchain=4.36.0`.

The corpus is measured at **397/405 statements (8 documented exclusions)**;
`openai/math` still pins 4.34.1 and the `OAI.*` solution build is not run. The
default rail therefore remains 4.34.1 until the 8 exclusions and the solution
build close. Full report and plan:
[[lean-4-36-migration-audit-2026-11-29]]; corpus result:
`docs/lean-4.36-corpus-results-2026-11-29.md`.

See also [[lean4]], [[comparator]], [[openai-math]], [[autonomous-mathematical-discovery]], [[claim-credibility-wavefunctions]], [[epistemic-curvature]], [[lean-4-36-migration-audit-2026-11-29]].
