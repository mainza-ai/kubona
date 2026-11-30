# Lean 4.36 corpus statement run (L3)

- Challenge statements: **405** (configured run: 405)
- Passed: **400**
- Failed: **5**
- Scope: statement elaboration on Lean 4.36.0 + Mathlib `fc4f59e577feb1a4956671bc04ac18aaaf8cd842`; this is **not** a run of the `OAI.*` solution proofs.

## Failure categories

| Category | Count |
|---|---|
| heartbeat/timeout | 1 |
| Mathlib instance/typeclass | 1 |
| Mathlib API/elaboration | 1 |
| tactic capability/behavior | 1 |
| elaboration goal | 1 |

## Failures

| Challenge | rc | Category | First error |
|---|---|---|---|
| `C1EntropyCounterexample` | 1 | heartbeat/timeout | ComparatorChallenges/C1EntropyCounterexample.lean:48:3: error: (deterministic) timeout at `«synthesize pending MVars»`, maximum number of heartbeats (1000000) has been reached |
| `CKSBondiPenrose` | 1 | Mathlib instance/typeclass | ComparatorChallenges/CKSBondiPenrose.lean:983:8: error(lean.synthInstanceFailed): failed to synthesize instance of type class |
| `CoarseAssembly` | 1 | Mathlib API/elaboration | ComparatorChallenges/CoarseAssembly.lean:4322:28: error: Application type mismatch: The argument |
| `HeckeSevenEighths` | 1 | tactic capability/behavior | ComparatorChallenges/HeckeSevenEighths.lean:78:26: error: `fun_prop` was unable to prove `ContinuousOn (fun x => { cauchy := u.cauchy * x.cauchy }) (Ioi 0)` |
| `ProductBrown` | 1 | elaboration goal | ComparatorChallenges/ProductBrown.lean:28:75: error: unsolved goals |

## Patches applied (13)

`platform/lean436/patches/` contains thirteen minimal statement-elaboration
fixes. They do not change theorem statements:

| Patch | 4.36 change |
|---|---|
| `CharacterCriterion` | `Nat.leRecOn` motive named argument `C` → `motive` |
| `CoordinateSweeps` | `Set` no longer unfolds from a predicate; wrap in `Set.ofPred` |
| `DefocusingNLS` | removed `instPolynormableSpace` local instance |
| `EditApproximation` | `Measure.uniformOfFinset`; `Nat.sInf_mem` takes `Set.Nonempty`; `Nat.pow_pred_clog_lt_self` argument order |
| `IndividualStrongInfiniteness` | raise `maxHeartbeats` |
| `LogKodairaFiberNegative` | `Set.ofPred` for a `Submodule.carrier` |
| `MatroidSecretary` | `PMF.uniformOfFintype` → `Measure.uniformOfFinset` |
| `MemoryPrecision` | `Set.ofPred` and `Set`-membership predicate for `Subtype.instMeasurableSpace` |
| `SphericalField` | removed a `propext` step now handled by `change` |
| `StrictMeans` | `noncomputable def` for a `Set ℂ` definition |
| `ThomasonModelStructures` | `Presheaf.uliftYonedaAdjunction` takes only the unit; `L` is inferred |
| `TriangleRemoval` | `PMF.uniformOfFinset` replaced with a local `PMF.ofFinset` uniform constructor |
| `VertexAlgebraNet` | reduce the `SL2` inverse matrix with `coe_mk`/`of_apply` before `linear_combination` |

All thirteen patches were applied by `scripts/prepare-lean-436-corpus.py` to a
clean overlay; the thirteen patched files pass `lake env lean` there. The
**400** count is the prior valid 397-file run plus the three newly patched
files (`TriangleRemoval`, `ThomasonModelStructures`, `VertexAlgebraNet`)
re-run sequentially; the five exclusions are unchanged.

## Exclusions (5)

These are genuine 4.36/Mathlib incompatibilities, not cache or concurrency
failures. They are excluded from the default-switch gate until fixed:

- `C1EntropyCounterexample` — `synthInstance`/`isDefEq` timeouts and unknown
  `RealSingularHomology` after failed abbreviation elaboration.
- `CKSBondiPenrose` — `IsNormableSpace ℝ (TangentSpace ...)` instance synthesis
  failure at lines 983/2052.
- `CoarseAssembly` — `closure_minimal` now expects an explicit subset; the
  `algebraicRoe`/adjoin relation needs a proof rework.
- `HeckeSevenEighths` — `fun_prop` cannot prove the `ContinuousOn` goals, and
  the subsequent `h_feq` rewrite pattern changed.
- `ProductBrown` — `continuous_finsetSum` leaves a stuck `AddCommMonoid`
  instance and the following `aesop` goal fails.

## OAI library attempt (2026-11-30)

Two attempts were measured.

### 1. Toolchain-only (4.34.1 dependency sources)

A copy of `submodules/math/lean` was given `lean-toolchain =
leanprover/lean4:v4.36.0` and built with the existing dependency sources:

```bash
lake build OAI.Probability.ThreeState.Main
```

- The build reached **17,885 jobs** and failed on **7 dependency targets**
  (`Batteries.Data.BitVec.Lemmas`, `Batteries.Lean.Meta.DiscrTree`,
  `Batteries.Data.UInt`, `Batteries.Data.String.Lemmas`, `Aesop.Util.Basic`,
  `Mathlib.Tactic.Linter.DocString`,
  `Mathlib.Tactic.TacticAnalysis.Declarations`).
- Representative errors:
  - `Batteries/Data/BitVec/Lemmas.lean:19:8: BitVec.toNat_pow has already been
    declared` — Batteries 4.34.1 collides with the 4.36 core.
  - `Aesop/Util/Basic.lean:76:2: Missing cases: (Trie.chain Key.star _) ...` —
    Aesop 4.34.1 does not know the 4.36 `Key` constructors.

### 2. 4.36 dependency overlay (Mathlib `fc4f59e` + core pins)

The copy was then given Mathlib `fc4f59e` and the core pins from Mathlib's
4.36 manifest (Batteries `b4b25a…`, Aesop `66ff77…`, Qq, proofwidgets,
importGraph, LeanSearchClient, plausible, Cli). The 30 external math-repo pins
were left unchanged.

- `lake update` resolved the 4.36 Mathlib and core pins.
- `lake build OAI.Probability.ThreeState.Main` reached **18,303 jobs**, passed
  the dependency layer, and built the OAI source.
- `OAI/Probability/ThreeState/Messages.lean` was fixed in the overlay
  (`IsClosed.inter` after a `change` to the explicit intersection).
- `OAI/Probability/ThreeState/RadialMoments.lean` still fails on 4.36
  `fun_prop`/`unfold` behavior.
- Full recipe and pins: `docs/lean-4.36-oai-port-2026-11-30.md` and
  `platform/lean436/oai-436-pins.json`.

### Self-contained sample

A random **100-file sample of the 6,526 self-contained OAI files** (only
`import Mathlib`) compiled **93/100** on 4.36; the 7 failures are
API/heartbeat changes.

### Conclusion

The **dependency port is viable**: the 4.36 Mathlib/core pins and the 30 math
pins build through the dependency layer. The remaining work is OAI source-level
4.36 porting (at least `RadialMoments`) plus the five corpus exclusions. The
full 121,734-file OAI tree has not been built. L6 remains blocked.

## Reproduce

```bash
scripts/prepare-lean-436-corpus.py --out /tmp/kubona-lean436-corpus --force
cd /tmp/kubona-lean436-corpus
lake update && lake exe cache get

# Run sequentially: parallel `lake env lean` can race on the 4.36 module
# system's .olean.server/.olean.private companions.
while read f; do
  timeout 300 lake env lean "$f" >/dev/null 2>&1 && echo "PASS $f" || echo "FAIL $f"
done < <(printf '%s\n' ComparatorChallenges/*.lean)
```

`scripts/summarize-lean436-corpus.py` turns the PASS/FAIL log into this report.
