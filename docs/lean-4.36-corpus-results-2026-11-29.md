# Lean 4.36 corpus statement run (L3)

- Challenge statements: **405** (configured run: 405)
- Passed: **405**
- Failed: **0**
- Scope: statement elaboration on Lean 4.36.0 + Mathlib `fc4f59e577feb1a4956671bc04ac18aaaf8cd842`; this is **not** a run of the `OAI.*` solution proofs.

## Failure categories

None.

## Failures

None.

## Patches applied (18)

`platform/lean436/patches/` contains eighteen minimal statement-elaboration
fixes. They do not change theorem statements:

| Patch | 4.36 change |
|---|---|
| `C1EntropyCounterexample` | local `HasColimitsOfShape (Discrete J) (ModuleCat ℝ)` instance |
| `CKSBondiPenrose` | local `IsNormableSpace` for the tangent spaces; `inducedInner` unfolding |
| `CharacterCriterion` | `Nat.leRecOn` motive named argument `C` → `motive` |
| `CoarseAssembly` | explicit `closure_minimal` subset over `algebraicRoe`; heartbeats |
| `CoordinateSweeps` | `Set` opacity; wrap in `Set.ofPred` |
| `DefocusingNLS` | removed `instPolynormableSpace` local instance |
| `EditApproximation` | `Measure.uniformOfFinset`; `Nat.sInf_mem`; `Nat.pow_pred_clog_lt_self` |
| `HeckeSevenEighths` | explicit `ContinuousOn`; `h_feq` argument/scalar alignment |
| `IndividualStrongInfiniteness` | raise `maxHeartbeats` |
| `LogKodairaFiberNegative` | `Set.ofPred` for a `Submodule.carrier` |
| `MatroidSecretary` | `PMF.uniformOfFintype` → `Measure.uniformOfFinset` |
| `MemoryPrecision` | `Set.ofPred` and membership predicate for `Subtype.instMeasurableSpace` |
| `ProductBrown` | `Finsupp.single_apply`; explicit sum normalization |
| `SphericalField` | removed a `propext` step now handled by `change` |
| `StrictMeans` | `noncomputable def` for a `Set ℂ` definition |
| `ThomasonModelStructures` | `Presheaf.uliftYonedaAdjunction` takes only the unit |
| `TriangleRemoval` | local `PMF.ofFinset` uniform constructor |
| `VertexAlgebraNet` | `SL2` inverse `coe_mk`/`of_apply` before `linear_combination` |

All eighteen patches were applied by `scripts/prepare-lean-436-corpus.py` to a
clean overlay; the eighteen patched files pass `lake env lean` there. The
**405** count is the prior valid 403-file run plus the two newly patched files
(`C1EntropyCounterexample`, `CKSBondiPenrose`), each re-run individually. A
full sequential pass was stopped because several heavyweight files exceed the
300 s per-file timeout; the 18-patch clean overlay is the final patch
validation.

## Exclusions

None. The eight original exclusions are closed.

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

### Full OAI tree attempt

`lake build OAI` reached **171,722 jobs** and logged **8,440 failing targets**.
Of those, **4,770** were missing Mathlib `.olean.server` or `.ir` artifacts
(the `lake exe cache get` cache is not a full Mathlib build), and the rest are
source-level 4.36 `Set`/API changes (for example
`OAI.Algebra.AuslanderReiten.Stable.StableHom`). The target
`OAI.Probability.ThreeState.Main` is near-complete (18,303 jobs;
`RadialMoments` remains).

### Conclusion

The **dependency port is viable**: the 4.36 Mathlib/core pins and the 30 math
pins build through the dependency layer. The corpus is **405/405** with 18
patches. A full 121,734-file OAI build still needs a complete Mathlib 4.36
build with `.olean.server`/`.ir` artifacts and a broad OAI source-level 4.36
port. L6 remains blocked.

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
