# Testing and CI lanes

Kubona's Python suite contains fast unit/integration tests and intentionally
exhaustive paper-scale verification files (`platform/tests/test_codesign_slice*.py`).
This page explains the path-based lane split, expected runtime, and local commands.
Live counts are generated in [`repo-counts.md`](repo-counts.md); the workflow in
[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) is authoritative.

## Lanes

- **Fast lane** (`python-tests` in CI): runs everything except
  `test_codesign_slice*.py` with a coverage floor and the QIR benchmark. Local
  equivalent:

  ```bash
  cd platform
  KUBONA_STATE_DIR="$(mktemp -d)" .venv/bin/python -m pytest -q -rs \
    --ignore-glob='*/test_codesign_slice*.py' --durations=20
  ```

- **Paper-scale slow shards** (`python-slow-a` … `python-slow-e`): every
  `test_codesign_slice*.py` file must match a slow shard or nightly job;
  `platform/tests/test_ci_slice_coverage.py` fails if a slice file is left
  uncovered. The shared shards cover slices 2–32 (A), 33–47 (B), 48–57 and
  61–62 (C), 58 (D), and 59 (E); slice 60 runs in `nightly-canary.yml`. Run a
  single shard or file locally with the matching glob/pattern from `ci.yml`,
  for example:

  ```bash
  cd platform
  KUBONA_STATE_DIR="$(mktemp -d)" .venv/bin/python -m pytest -q -rs \
    tests/test_codesign_slice59.py --durations=20
  ```

  Selection is by **path**, not by marker: `-m slow` was tried and abandoned
  because exhaustive tests are not reliably tagged and new slice files must
  land in a shard automatically.

- **Full serial suite** (`pytest -q tests/`) collects and runs every test
  under `platform/tests/`, including all slow shards. Expect tens of minutes on
  a fast Apple Silicon host and more on small runners. A quiet terminal during
  one exhaustive test is not a hang.

## Why some tests are slow

The exhaustive codesign tests execute pure-Python gate-level circuit
simulations. For example,
`test_codesign_slice59.py::test_eea_circuit_harvested` builds a 17-block EEA
circuit with **1,193,586 CCX** gates and **6,701,326** total ops and simulates
30+ harvested locator trajectories. Calling eager `b.emit()` per trajectory
materializes millions of `Op` objects every time; on 2026-12-17 the test took
**198.06 s** before switching the hot calls to lazy `b.iter_ops()`, and
**98.06 s** after. The test-only change preserves the exact op sequence and
all assertions.

General rules:

- Prefer `b.iter_ops()` when a simulation consumes the op stream; use
  `ops_digest()` for determinism/equality checks instead of building a large
  `b.emit()` list.
- Never weaken assertions or skip coverage to make a slow test faster.
- Use `pytest --durations=20` to name the slow tests; `--collect-only -q` maps
  a test to its collection order.
- If an interruption is suspected, sample the process (for example
  `sample <pid>` on macOS or `py-spy dump --pid <pid>`) before assuming a
  deadlock. This suite's slow tail was repeated allocation/GC, not a lock.
- CI timeout failures should be fixed by moving thesis-scale work to nightly
  or splitting shards; do not raise a timeout first.

## Local evidence from the 2026-12-17 root-cause pass

- `test_codesign_slice59.py` isolated run: **4 passed in 136.89 s**
  (`test_eea_circuit_harvested` 98.06 s).
- All 10 test files changed to `iter_ops()`: **39 passed in 312.45 s**.
