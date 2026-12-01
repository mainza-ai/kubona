---
type: concept
name: Evaluation & Benchmarks
date: 2026-08-16
updated: 2026-10-10
tags: [evals, testing, benchmarks]
sources: [source-architecture-paper, source-gap-analysis-plan]
status: adopted
---

# Evaluation Framework & Benchmarks

The architecture paper proposed only **code-generation evals**; the gap analysis splits
evaluation into four complementary tracks (source-gap-analysis-plan).

## 1. Code-generation correctness (from the architecture paper)

- **QuantumKatas** + **Qiskit HumanEval** — hundreds of tasks (basic gates → Grover,
  Deutsch-Jozsa) verified deterministically via classical simulation vs canonical
  statevectors.
- **PennyLang** ([[pennylane]]) — 3,000+ curated samples; RAG-enhanced generation lifts QML
  code-gen success from single digits to ~84%.

> ⚑ Volume-corpus status (2026-10-10): **QuantumKatas — transcribing (done:
> 13 tasks).** 8 MIT-licensed kata exercises transcribed into QASM
> satisfiability tasks (`quantum_katas_volume.json`, kata provenance per
> entry); all 16 corpus tasks score 1.0 on the simulator. Katas without a
> strongly-checkable invariant (Deutsch-Jozsa, teleportation, arithmetic)
> are excluded by design. **HumanEval / PennyLang — deferred, new harness
> required.** Both are *code* corpora (Python codegen + unit tests / QML
> samples for RAG), not circuits: they cannot drop into the {qasm, check}
> registry without misrepresenting the benchmark. Ingesting them means a
> sandboxed code-execution harness (untrusted generated code + test runner),
> a security-sensitive build tracked as P4 follow-up work — not a corpus
> file. Faking it via QASM transcription would corrupt every claim built
>   on the score.

## Code-execution harness (scoped then built 2026-10-10 — live-proven)

> Update: `kubona/eval/codeexec.py` implements this scope the same day.
> 10 tests green including a live-container test: golden completion passes,
> socket attempt fails closed with `Network is unreachable` named in the
> ledger record. An image ENTRYPOINT trap (`python3 python ...`) was caught
> live and fixed by pinning `--entrypoint`. HumanEval/PennyLang sample
> ingestion (licence-gated) remains the follow-up, not the harness.

> Update 2026-10-11 — static gate + dependency pre-flight: unparseable
> tasks refuse before any container spins up; tasks declaring `requires`
> get closed-world import checks (stdlib + declared + solution) plus an
> in-container probe that skips with the missing set *named* (the precise
> shopping list for the next image revision) instead of dying as
> ModuleNotFoundError. Undeclared tasks stay open-world.

## HumanEval ingested (2026-10-10): 136 golden-verified, 15 excluded-named

`kubona/eval/corpora/humaneval.json` (Apache-2.0 meta with source URL, terms
pointer, and parquet SHA) + `humaneval.excluded.json`. Every admitted task
was golden-verified live the same day: its reference passes its tests inside
`kubona-quantum-runner:1.2.0` (image extended with pinned
qiskit-ibm-runtime + matplotlib for fake-provider tasks; `codeexec` default
bumped 1.0.0 → 1.1.0 → 1.2.0 by version, never silently). The 1.2.0/Qiskit-2.6 revalidation of the admitted corpus is tracked in [[framework-sdk-audit-2026-11-30]] (U11); the historical evidence is 1.1.0. Exclusion taxonomy, nothing
dropped silently: 9 touch live IBM credentials (unverifiable without the
operator token, which never enters a sandbox); 6 are toolchain/drift facts
(version-brittle transpiler assertion, seaborn/Graphviz/pylatexenc drawer
deps deliberately unbaked, transpiler kwarg drift, qiskit_qasm3_import).
Reproducer (outside the hermetic venv): HF `Qiskit/qiskit_humaneval` parquet
→ records JSON → `ingest_humaneval` tiering → per-task `run_codeexec_task`
golden runs (48+48+40/42 passes across three batches; the 6 failures became
the named exclusions above). PennyLang samples still pending (per-file
licence metadata).

## PennyLang refused under Q-26 (licence audit 2026-10-10)

Source: `eBrain4Everyone/Pennylang` (`dataset.json`, 49MB, 3,347 samples;
repo LICENSE is MIT). Audited against the Q-26 rule — **refused, whole
dataset**, for two independent reasons:
1. **No per-sample provenance.** Entries carry only `{instruction,
   response}` — no source URL, no licence, nothing to verify. Per the paper
   (arXiv 2503.02497) composition: 1,952 samples from *unofficial* GitHub
   repos (licences unknown), 21 from *textbooks* (presumptively
   copyrighted), annotations GPT-4o-generated. A curator's repo-level MIT
   cannot relicense scraped third-party code or textbook excerpts, and
   without provenance no licence-clean subset is identifiable — filtering
   is impossible, not just unimplemented.
2. **Wrong shape for execution.** Instruction–response RAG pairs with no
   tests; running them in `codeexec` would require synthesized tests, i.e.
   grading our own invention.

This is the exact corruption class the licence gate exists to catch, and
the refusal is its first live fire. Path back, if ever wanted: re-derive
from PennyLaneAI-official sources (Apache-2.0) with per-sample provenance
— a new curation build, not an import. P4 eval front is therefore closed:
Katas ✓, HumanEval ✓ (136), harness ✓, PennyLang refused-named.
**Threat model.** The harness runs *untrusted generated Python* (HumanEval
completions, PennyLang-style samples): arbitrary code that may attempt
exfiltration, fork bombs, miners, or payload-bearing task text. It is
therefore a sandbox build, not a test-runner script — same discipline as
the Q-31 Lean sandbox (`comparator_eval.py`): pinned image, `--read-only`,
`--network none`, `--cap-drop ALL`, memory/CPU/PID caps, timeout, no
implicit pulls, and a hard infra-failure-vs-verdict distinction (a crashed
container is never a passing test).

**Reuse, not new infrastructure.** Execution reuses `Dockerfile.quantum-runner`
(qiskit + pennylane already pinned at build time); no runtime `pip install`.
Config mirrors `LeanSandboxConfig` as `PyexecSandboxConfig` in a new
`kubona/eval/codeexec.py`: task = {prompt, entrypoint, tests}; the runner
writes the completion into the container workspace, runs the task's tests of
record, parses pass/fail, and appends one ledger record per task. No Docker
daemon → skip, never pass (the all-skip-is-not-a-pass rule from `release_gate`).

**Licence gate first.** HumanEval is Apache-2.0 (admissible); PennyLang
samples need per-file licence metadata through the Q-26 loader rule before a
single sample executes — unlicensed RAG text is the same corruption class as
an unlicensed benchmark.

**Acceptance.** (1) A golden HumanEval-style fixture passes; a malicious
fixture (socket connect, fork bomb, `/etc` read) fails closed with the
attempt named in the report. (2) Infra kill (daemon stop mid-run) reports
infra-failure, not test-failure. (3) Every verdict carries image digest +
test hash in the ledger record.

**Non-goals.** No RAG generation pipeline (the PennyLang generation side is
separate work); no network at runtime; no host-side fallback execution —
anything that cannot run containerized does not run.

## 2. Platform integration/regression (new)

- Does the [[qir-mlir-compilation|QIR lowering]] pipeline still produce correct bitcode after
  a compiler change?

## 2b. Approximation quality — error-bounded truncation (built 2026-10-10)
Depth-cutting is only honest with a measured error bound
(`kubona/eval/truncation.py`): drop smallest-|coefficient| Pauli terms
progressively and report the observable error against the full Hamiltonian
at each step; the ε-threshold point (smallest kept set with error ≤ ε)
governs the trade, and unmeetable thresholds refuse rather than guess.
Chemistry grounding without new dependencies: H2 STO-3G terms from PySCF
integrals through an explicit Jordan-Wigner mapping, verified to the FCI
anchor (-1.137284 Ha exact). The anchor caught two silent bugs in
development (a two-body sign flip and a missing nuclear-repulsion shift)
— the eval exists because of what verification found, not the other way
around. H2 curve (15 terms, 36 est. CNOTs): 80%-kept errs 0.019 Ha;
ε=0.01 admits only the full set — reported, not rounded away.

## 2c. Check-discrimination critics (built 2026-10-10)

A check that cannot fail is theater (`kubona/eval/check_critic.py`): every
corpus invariant is run against mutated copies of its reference QASM —
breaking mutants (dropped entanglers, flipped outcomes) must be rejected,
preserving ones (relative phases, permutations) must still pass. Theory-first
pairs, confirmed by execution; every check kind has locked breaking
coverage. It already earned its keep twice: a W-state mutant that still
yields weight-1 states is correctly *accepted* (preserving, not a gap),
and it exposed that no corpus task exercised `bell-pairs` at all — fixed
with a verified `bell_pairs_4q` task. Known weakness recorded in the
module: the `wstate` check asserts support but not balance (2740/1356
passes) — future hardening, not a silent change.

## 3. Hardware-in-the-loop CI (new)

- **Hardware-canary** — nightly run of a canary circuit against *every* connected backend to
  catch silent provider API breakage / calibration drift before an agent hits it mid-workflow
  (Phase 3; candidate home: Go service or Rust). Since 2026-10-10 every
  reported proportion carries a 95% Wilson interval (additive; verdict
  logic untouched) — a 50/50 from 20 shots no longer reads the same as
  one from 20,000.
- The correctness-regression harness of the [[karpathy-autoresearch]] engine runs here and
  **gates releases**, not just logging.

## 4. Agent-behavior evals (new, Phase 4)

- Does the agent route simulator-first? Respect budget ceilings? Correctly detect and
  respond to a [[barren-plateau|WBP]] signal instead of looping? Budget-compliance and
  simulator-first compliance are explicit eval dimensions.

Related: [[karpathy-autoresearch]] · [[qir-mlir-compilation]] · [[barren-plateau]] ·
[[cost-governance]] · [[qiskit]]

## Admissible corpora (Q-26, closed 2026-10-10)

- **Licence-clean only.** Every corpus file carries `_meta: {license, source_url,
  retrieved_at}`; the loader admits in-repo authored, CC0/CC-BY(+SA),
  Apache-2.0, MIT/BSD, Unlicense — and refuses whole files that are
  proprietary, unknown, or unlabelled, with a per-file reason
  (`load_corpus_dir_with_report`). An unlicensed benchmark laundered into evals
  corrupts every claim built on it, so the gate is fail-closed, not advisory.
- **Good-answer criterion.** A good answer is QASM satisfying the task's
  *declared invariant* on the simulator (score = fraction passing). No
  LLM judging, no vibes — satisfiability is the entire criterion, verified by
  `evaluate_codegen` (in-repo corpora additionally prove satisfiability at
  load-test time).
- **Provenance quarantine (2026-10-10).** Every corpus file additionally
  declares `_meta.provenance` in {authored, transcribed, curated, generated,
  upstream}; undeclared provenance refuses the file even with a clean
  licence. Model-generated content is admissible *only* declared — the
  declaration is what makes the execution-verification requirement
  auditable. Scraped content without per-item licence refs refuses via the
  licence gate above. Same rule enforced on code-task corpora.