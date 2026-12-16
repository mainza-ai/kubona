# Lean 4.36 corpus overlay (L2)

This directory is the opt-in **4.36 statement-elaboration overlay** for the
405 `ComparatorChallenges/*.lean` files vendored in `submodules/math`.

It pins:

- Lean: `leanprover/lean4:v4.36.0`
- Mathlib: `fc4f59e577feb1a4956671bc04ac18aaaf8cd842` (the 4.36.0 bump)

The overlay contains **no** `OAI.*` solution modules and no copied challenge
files. `scripts/prepare-lean-436-corpus.py` materializes a work directory by
copying the committed `lean-toolchain`/`lakefile.toml` and the challenge files
from `submodules/math/lean/ComparatorChallenges/`.

Use it for:

- the full 405-file statement-elaboration run (L3);
- a demo challenge/solution comparator run against Mathlib 4.36.

It is **not** a replacement for the 4.34.1 production corpus: the real
`OAI.*` solutions still need a full 4.36 build before the default can switch.
See `docs/lean-4.36-migration-runbook-2026-11-29.md`.

## Patches

`patches/*.patch` are applied by `scripts/prepare-lean-436-corpus.py` after the
challenge files are copied. They are minimal statement-elaboration fixes, not
proof changes. The 18 patches cover:

- `Set` opacity → `Set.ofPred` (`CoordinateSweeps`, `LogKodairaFiberNegative`,
  `MemoryPrecision`);
- `Measure.uniformOfFinset` (`MatroidSecretary`, `EditApproximation`);
- `Nat.leRecOn` motive (`CharacterCriterion`);
- `Nat.sInf_mem` / `Nat.pow_pred_clog_lt_self` argument changes
  (`EditApproximation`);
- removed `instPolynormableSpace` (`DefocusingNLS`);
- heartbeat budget (`IndividualStrongInfiniteness`);
- `noncomputable` (`StrictMeans`);
- `propext` step removal (`SphericalField`);
- `Presheaf.uliftYonedaAdjunction` argument shape
  (`ThomasonModelStructures`);
- `PMF.ofFinset` uniform constructor (`TriangleRemoval`);
- `SL2` inverse matrix simplification before `linear_combination`
  (`VertexAlgebraNet`);
- explicit `closure_minimal` subset over `algebraicRoe` (`CoarseAssembly`);
- explicit `ContinuousOn` + `h_feq` argument/scalar alignment
  (`HeckeSevenEighths`);
- `Finsupp.single_apply` + sum normalization (`ProductBrown`);
- local `IsNormableSpace` instances for `TangentSpace` (`CKSBondiPenrose`);
- local `HasColimitsOfShape` instance for `ModuleCat ℝ`
  (`C1EntropyCounterexample`).

The full statement-elaboration run is **405/405 (0 exclusions)** as recorded in
`docs/lean-4.36-corpus-results-2026-11-29.md` (statement-only; not `OAI.*`
solution proofs). The patches are listed there and in `patches/*.patch`.
