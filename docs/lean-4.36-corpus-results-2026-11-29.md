# Lean 4.36 corpus statement run (L3)

- Challenge statements: **405** (configured run: 405)
- Passed: **397**
- Failed: **8**
- Scope: statement elaboration on Lean 4.36.0 + Mathlib `fc4f59e577feb1a4956671bc04ac18aaaf8cd842`; this is **not** a run of the `OAI.*` solution proofs.
- Method: each `ComparatorChallenges/*.lean` was elaborated with `lake env lean` in the `kubona-lean:4.36.0` image. Files that failed under high parallelism were re-run sequentially; missing-`.olean` and open-file-limit errors were discarded as invalid runs and re-measured.

## Patches applied

`platform/lean436/patches/` contains ten minimal statement-elaboration fixes.
They do not change theorem statements:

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

All ten patches were applied by `scripts/prepare-lean-436-corpus.py` to a
clean overlay; the ten patched files pass `lake env lean` there.

## Exclusions (8)

These are genuine 4.36/Mathlib incompatibilities, not cache or concurrency
failures. They are excluded from the default-switch gate until fixed:

- `C1EntropyCounterexample` — `synthInstance`/`isDefEq` timeouts and unknown
  `RealSingularHomology` after failed abbreviation elaboration.
- `CKSBondiPenrose` — `synthInstanceFailed` at lines 983/2052.
- `CoarseAssembly` — `closure_minimal` now expects an explicit subset, not the
  old pointwise predicate.
- `HeckeSevenEighths` — `fun_prop` cannot prove the `ContinuousOn` goals after
  the heartbeat fix.
- `ProductBrown` — unsolved goals and a stuck typeclass instance.
- `ThomasonModelStructures` — `Presheaf.uliftYonedaAdjunction` application
  shape changed.
- `TriangleRemoval` — `PMF.uniformOfFinset` was replaced by
  `Measure.uniformOfFinset` (the old `PMF` constructor is gone).
- `VertexAlgebraNet` — `ring`/`linear_combination` reports unequal ring
  expressions.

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

## Failure categories

| Category | Count |
|---|---|
| tactic capability/behavior | 2 |
| heartbeat/timeout | 1 |
| Mathlib instance/typeclass | 1 |
| Mathlib API/elaboration | 1 |
| elaboration goal | 1 |
| structure/API drift | 1 |
| Mathlib API removed/renamed | 1 |

## Failures

| Challenge | rc | Category | First error |
|---|---|---|---|
| `C1EntropyCounterexample` | 1 | heartbeat/timeout | ComparatorChallenges/C1EntropyCounterexample.lean:48:3: error: (deterministic) timeout at `«synthesize pending MVars»`, maximum number of heartbeats (1000000) has been reached |
| `CKSBondiPenrose` | 1 | Mathlib instance/typeclass | ComparatorChallenges/CKSBondiPenrose.lean:983:8: error(lean.synthInstanceFailed): failed to synthesize instance of type class |
| `CoarseAssembly` | 1 | Mathlib API/elaboration | ComparatorChallenges/CoarseAssembly.lean:4322:28: error: Application type mismatch: The argument |
| `HeckeSevenEighths` | 1 | tactic capability/behavior | ComparatorChallenges/HeckeSevenEighths.lean:78:26: error: `fun_prop` was unable to prove `ContinuousOn (fun x => { cauchy := u.cauchy * x.cauchy }) (Ioi 0)` |
| `ProductBrown` | 1 | elaboration goal | ComparatorChallenges/ProductBrown.lean:28:75: error: unsolved goals |
| `ThomasonModelStructures` | 1 | structure/API drift | ComparatorChallenges/ThomasonModelStructures.lean:1963:3: error: Function expected at |
| `TriangleRemoval` | 1 | Mathlib API removed/renamed | ComparatorChallenges/TriangleRemoval.lean:22:5: error(lean.unknownIdentifier): Unknown constant `PMF.uniformOfFinset` |
| `VertexAlgebraNet` | 1 | tactic capability/behavior | ComparatorChallenges/VertexAlgebraNet.lean:561:4: error: ring failed, ring expressions not equal |
