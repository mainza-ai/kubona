# Lean 4.36 OAI dependency overlay (2026-11-30)

Status: **dependency overlay works; one OAI source module (`RadialMoments`)
still needs a 4.36 port; `Messages` is fixed.** The default rail remains
4.34.1.

## What was attempted

A copy of `submodules/math/lean` (the `openai/math` corpus) was given:

- `lean-toolchain = leanprover/lean4:v4.36.0`;
- Mathlib `fc4f59e577feb1a4956671bc04ac18aaaf8cd842` (the 4.36.0 bump);
- the core dependency pins from Mathlib's 4.36 `lake-manifest.json`.

The 30 external math-repository pins were left unchanged. The measured build
reached the OAI source, so the dependency layer resolved on 4.36.

## Core pins

| Package | Rev |
|---|---|
| Mathlib | `fc4f59e577feb1a4956671bc04ac18aaaf8cd842` |
| plausible | `054b228ce0ac` |
| LeanSearchClient | `4fb58e749ef3` |
| importGraph | `8370c640afcd` |
| proofwidgets | `2f0f3520daea` |
| aesop | `66ff77cf0c4c` |
| Qq | `ff055a2fcc83` |
| batteries | `b4b25a3886a1` |
| Cli | `50810f72af76` |

Machine-readable copy: `platform/lean436/oai-436-pins.json`.

## Result

```bash
lake update
lake build OAI.Probability.ThreeState.Main
```

- `lake update` resolved the 4.36 Mathlib and the core pins; the manifest
  contains the pins above.
- The build reached **18,303 jobs** and got through the dependency layer
  (Batteries/Aesop/Mathlib) into the OAI source.
- One OAI module was fixed in the overlay:
  - `OAI/Probability/ThreeState/Messages.lean` — `apply IsClosed.inter`
    failed because the 4.36 `Set` no longer unfolds the set-builder. The
    overlay uses
    `change IsClosed ({m | ∀ i, 0 ≤ m i} ∩ {m | ∑ i, m i = 3})` before
    `apply IsClosed.inter`.
- One OAI module still fails:
  - `OAI/Probability/ThreeState/RadialMoments.lean` — `fun_prop` cannot prove
    `ContinuousOn (fun t => 1 + t * a)` for the `ℝ` representation, and
    `unfold numerator/denom` no longer reduces the definitions. This is the
    same 4.36 `Set`/`fun_prop` class as the remaining corpus exclusions.

## Full OAI-tree attempt

`lake build OAI` was also attempted on the dependency overlay:

- The build reached **171,722 jobs** and logged **8,440 failing targets**.
- **4,770** failures were `failed to open file .../.olean.server` or `.ir`
  (missing Mathlib module-system companions/codegen artifacts), not proof
  errors. The Mathlib package had come from `lake exe cache get`, which does
  not supply every `.olean.server`/`.ir` artifact the full tree imports.
- The remaining failures are source-level 4.36 changes, e.g.
  `OAI.Algebra.AuslanderReiten.Stable.StableHom` (`Set`/`AddSubgroup.carrier`
  and field-notation changes).
- **Conclusion:** a full 121,734-file build needs (a) a complete Mathlib 4.36
  build with `.olean.server`/`.ir` artifacts, not just the cache, and (b) a
  broad OAI source-level 4.36 port. The dependency overlay is viable; the full
  tree is not yet built.

## Mathlib artifact rebuild attempt

A full `lake build Mathlib` on 4.36 was attempted after deleting the cached
Mathlib build directory:

- The first pass built **18,249 targets** with four transient failures
  (`setup.json`/`.trace` files truncated by interrupted writes).
- Retries hit **`resource exhausted / file table overflow`** on
  `.trace`/`.setup.json` files on the Colima **virtiofs** mount. This is a host
  mount/open-file limitation, not a Mathlib source error.
- The complete `.olean.server`/`.ir` artifact set is therefore not built yet.
  The reliable path is a full Mathlib build on the VM's native disk (or a
  Docker volume), then copy the artifacts to the OAI workspace.

Without that artifact build, the full OAI tree's 4,770 "failed to open
`.olean.server`/`.ir`" failures cannot be distinguished from source failures.

## Self-contained sample

A random **100-file sample** of the **6,526** OAI files that import only
`Mathlib` compiled **93/100** on 4.36. The seven failures are API/heartbeat
changes (e.g. `FreeMonoid.toList.injective`, `C` structure projections,
`induction` alternative names, heartbeats).

## Conclusion

The **dependency port is viable**: Mathlib 4.36 plus the core pins build, and
the 30 math-repository pins build in the measured target. The corpus is
**405/405** with 18 patches; the remaining OAI work is source-level 4.36
porting (at least `RadialMoments`). The full 121,734-file OAI tree has not
been built; this target is the measured dependency gate.

## Reproduce

```bash
rsync -a --exclude='.lake' submodules/math/lean/ /tmp/oai436-port/
printf 'leanprover/lean4:v4.36.0\n' > /tmp/oai436-port/lean-toolchain
# set the mathlib require in lakefile.lean to fc4f59e...
# run `lake update` with network, then:
lake build OAI.Probability.ThreeState.Main
```

Do not edit the pinned submodule in place; the overlay is a copy.
