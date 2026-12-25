# Kubona Wiki — Maintainer Instructions (Schema)

> **Project name:** Kubona — Chitonga (Tonga, Zambia), *ku-bona*, "to see"
> (infinitive *ku-* + *-bona* "see, observe, perceive"). The repo/folder path `qagent/` is
> retained for stability.

This folder implements the "LLM Wiki" pattern. You are the permanent maintainer of
everything under `wiki/`. Read this file at the start of every session.

**What this wiki is for.** It is the **blueprint** for Kubona: the place where insight is
gathered, options compared, and decisions recorded *so that the platform can be shaped
correctly*. The code is not the point of the wiki and its state is not the state of the
design — `platform/` is a prototype scaffold written before most insights existed, and a
passing test there answers "is this mechanism feasible", never "is this the right design".
The work-list is `wiki/questions.md`, not a task tracker.

**Repo status:** the repo lives at `github.com/mainza-ai/kubona` and is **public**
(`private:false`; historical `dev-docs/` and `.obsidian/` residue was excised via
`git filter-repo` on 2026-10-26, Q-27 closed). Do not cite "private" as current fact.
Always verify the exact pushed commit's hosted GitHub Actions CI runs before citing
"green", and always read live counts from `docs/repo-counts.md` (`scripts/repo-counts.py --check`)
rather than hand-maintaining numbers in prose.

## Three layers

- `dev-docs/` — local working copies of source documents. **Never committed to git, never pushed —
  ever** (see `.gitignore`; enforced by a local `.git/hooks/pre-commit` guard that refuses any staged
  `dev-docs/` or `.obsidian/` path). Only `raw/` is ingested and versioned. Treat every `dev-docs/…`
  path as unresolvable for anyone reading the public repo — cite the live URL instead.
- `raw/` — immutable source documents. **Read-only. Never edit.** You ingest from here.
- `wiki/` — LLM-owned markdown. You create, update, and cross-link everything here.
- `AGENTS.md` — this file. The operating rules. Co-evolve it with the human.

## Directory conventions

- `wiki/entities/` — named things: platforms, providers, tools, orgs, people.
- `wiki/concepts/` — mechanisms, ideas, and recurring patterns.
- `wiki/sources/` — one summary page per ingested source (linked as an entity).
- `wiki/overview.md` — the synthesis: "what Kubona is and where the design stands."
- `wiki/questions.md` — **the work-list**: ranked open questions and design forks. Every
  `status: open-question` page must have a row here. This is where a session starts.
- `wiki/roadmap.md` — phases read as **acceptance criteria**, mirrored to sources; a gate
  proven only by a prototype test is marked as such, not as a milestone.
- `wiki/index.md` — catalog of every page + the layer map + the status legend.
- `wiki/log.md` — append-only chronological record with parseable entries:
  `## [YYYY-MM-DD] ingest | <title>` (also `question |`, `verification |`, `decision |`,
  `cleanup |`)

## Page conventions

- YAML frontmatter on every page: `type`, `tags`, `date`, `updated`, `status`, `sources`.
- `status` describes **how decided** something is — never how finished. Controlled
  vocabulary (full definitions in `wiki/index.md` §Status legend):
  `settled` · `adopted` · `open-question` · `candidate` · `tracked` · `reference` ·
  `source` · `living`. Do not invent new values; if a page seems to need one, that is a
  sign the taxonomy is wrong — raise it here instead.
- `sources` lists **canonical source-page basenames only**
  (`source-architecture-paper`, `source-gap-analysis-plan`, `source-cloudflare-economy`,
  `source-frontier-repo-audit-2026`). Inline prose citations use the same keys, e.g.
  `(source-architecture-paper)`. `(repo-audit-2026)` is the accepted short form of
  `source-frontier-repo-audit-2026` and marks a weaker evidence class.
- **Exemptions:** `type: source` pages do not list `sources` (they *are* sources) — they carry
  `raw:` (the immutable document path they summarise) or `origin:` (why no `raw/` document
  exists). `index.md` and `log.md` are meta and carry no `sources`.
- Use `[[wikilinks]]` for cross-references (Obsidian-compatible). Link to the page
  basename, e.g. `[[qiskit]]` resolves to `entities/qiskit.md`.
- Keep pages concise, precise, and factual. Every claim must trace to a source.
- **Separate the two registers.** A sentence about what the *design* says and a sentence
  about what the *prototype* does must be distinguishable without reading twice. Prefer
  "the plan specifies X" / "the prototype demonstrates X, on a simulator" over a bare
  "X is implemented".
- **Cite repositories by live URL, never by clone path.** Write `owner/repo`
  (→ `https://github.com/owner/repo`) plus the HEAD date/SHA and a `path:line` anchor.
  `dev-docs/` clones (including `dev-docs/submodules/`, which are read mirrors of live GitHub URLs)
  are scratch, gitignored and deleted when development ends — so a `dev-docs/…` path can never be
  the durable evidence for a claim.
- When re-verification contradicts an earlier claim on a page, keep the superseded claim visible in a
  `> ⚑ Correction:` block rather than silently deleting it, and link the source that settled it.
- On contradiction between sources: keep both claims, flag with a
  `> ⚑ Conflict:` warning block, and link both sources. Never silently pick one.
- Update `overview.md` whenever an ingest changes the overall picture.

## Workflows

### Ingest
1. Move the new document into `raw/` verbatim (never altered).
2. Read it fully.
3. Write a `wiki/sources/` summary page.
4. Create/update the entity + concept pages it touches (typically 10–15 pages). Assign each
   a `status` from the controlled vocabulary and place it on the `index.md` layer map.
5. **Update `questions.md`** — every insight narrows some question and opens others. An
   ingest that changes no question and closes none was probably not worth ingesting.
6. Refresh `overview.md` and, if the plan changed, `roadmap.md`.
7. Update `index.md`.
8. Append to `log.md`: `## [YYYY-MM-DD] ingest | <title>`.

### Question closed
1. Write the answer on the concept page it belongs to (not in `questions.md`).
2. Flip that page's `status` → `adopted`, or `settled` if it is now a constraint others obey.
3. Move the row in `questions.md` to `## Closed` with date + one-line answer + link.
4. Append `## [YYYY-MM-DD] question | Q-NN — <one line>` to `log.md`.

### Query
- Answer questions against wiki pages, citing sources. When the answer is a durable
  artifact (a comparison, an analysis, a connection), file it as a new page and index it
  so explorations compound instead of disappearing into chat history.

### Lint (periodic)
- Check for: contradictions between pages, stale claims superseded by newer sources,
  orphan pages with no inbound links, important concepts lacking a page, missing
  cross-references, and data gaps that a web search could fill. Report findings as a
  list; fix low-risk items directly.
- **Register drift:** any page that describes prototype code in design language ("X is
  implemented", "we have X") without saying it is the prototype. This is the failure mode
  most likely to make the blueprint lie.
- **Machine-verifiable checks:** `python3 scripts/wiki-lint.py --strict` (repo root). Covers
  frontmatter fields, `status` inside the controlled vocabulary, canonical `sources` keys,
  dangling wikilinks, pages absent from `index.md`/`questions.md`, `type: source` pages
  missing `raw:`/`origin:`, and `path:line` anchors that resolve into `dev-docs/` scratch
  instead of a live URL. Clean (exit 0) as of 2026-09-27; checks were negative-tested against
  a deliberately broken page. **Wired into CI on 2026-09-27** as a *Wiki structural lint* step in
  `ci.yml`'s `python-tests` job. Honest history: the pipeline was green 2026-09-29..2026-10-17,
  then red at `da800ea` (Python catalog, console lint, Docker boot, and two thesis-scale slices);
  branch protection was off. The 2026-10-26 Round-2 pass repaired the code-level causes and moved
  the thesis-scale slices to nightly. **Do not claim "green since 2026-09-29"** — claim green only
  after a full protected run, and name the run id. The lint is text-only over `wiki/**`.

## Production bar (settled 2026-10-12)

Kubona is built for production, not demo. Simplification now means redo
later, which is not productive — so every implementation is held to this
bar before it lands. "Works" is necessary and insufficient.

- **Real logic or fail-closed refusal.** No invented `success:true`, no
  arithmetic standing in for measurement, no verification without a
  measured result. Thresholds are v1 heuristics and say so.
- **No scope-dodging.** A fix that leaves the same fiction class alive in
  an adjacent branch is incomplete (the notebooks template success path
  kept claiming an un-run VQE while its fallback branch was fixed — the
  line audit caught it). Fix the class, not the instance.
- **Threat analysis over consistency.** Every auth/gating change carries a
  threat argument: what breaks, for whom, reader-vs-writer
  classification. "Consistency" is never the argument (gating a pure
  read-only check broke the console display flow for zero gain — reverted
  in the audit). Reads stay public behind limiters; writes get edge auth.
- **No weakened tests.** A test updated for new behavior must assert the
  corrected behavior with equal or greater strength. Red going green by
  asserting less is falsification, not verification.
- **Drift-proof shared values.** Any literal a second file depends on
  (match/strip string pairs, weight sets, source labels) lives in one
  shared const — never two copies that can rot apart.
- **One Python resolution.** `platform/uv.lock` is the only resolved
  dependency set for local runs, CI, and the bridge image. Change
  `platform/pyproject.toml`, run `uv lock`, and commit both; the CI
  `uv-lock` job fails when the two drift apart.
- **Line audit before landing.** Re-read the full diff line by line before
  every slice lands: check edge cases, error paths, float-bit and
  ordering subtleties, and every caller that could break. Then prove it
  live in both directions wherever behavior branches, and record
  reversals in the wiki so nobody re-applies them.

## Current state (2026-12-24)

- **Posture & vision:** Kubona is an early-stage (`v0`) local-private foundation targeting
  universal quantum problem coverage (chemistry, materials, condensed matter, optimization,
  QEC, simulation, quantum ML, cryptography, fault-tolerant workloads) across every hardware
  modality on top of one shared governance, verification, and provenance kernel.
- **Counts & contracts (generated authority):** Read live counts from `docs/repo-counts.md`
  (`python3 scripts/repo-counts.py --check`) and OpenAPI/contract surfaces via
  `scripts/contract-surfaces-check.sh`. `scripts/console-contract-inventory.py --check`
  enforces **0 unmodeled** console API functions fail-closed. Ledger schema is **37** (33 = dual signatures + Merkle transparency; 34 = manuscript artifact at-rest envelope metadata; 35 = optional SLH-DSA archival co-signature on checkpoints; 36 = nullable qec_runs LER/CI metrics so non-shot proofs store NULL, never 0; 37 = qec_runs kind/code_name/d_kind/threshold normalization).
- **Cross-platform sandbox & test lanes:** gVisor `runsc` is Linux-only; the
  supported macOS/Windows isolation profile runs the Compose stack in a Linux
  VM (Lima/Colima on macOS, dedicated WSL2 on Windows) with Docker Engine +
  `runsc`; Docker Desktop direct is explicit development `runc` fallback only
  (no gVisor boundary). `scripts/sandbox-host-check.sh` verifies runtime
  advertisement/remediation and optional hardened smoke; verified in the
  macOS Lima VM and host fallback, while Windows/WSL2 awaits Windows-user
  validation/reports. See `docs/local-deployment.md` §Cross-platform hosts and
  [[cross-platform-sandbox-hosts]]. Python CI runs path-based fast lane + slow
  shards (`test_codesign_slice*.py`); full local `pytest tests/` is serially
  exhaustive and slow by design — see `docs/testing.md`; heavy test simulations
  use lazy `b.iter_ops()` rather than per-trajectory `b.emit()`.
- **Runtime rails:** Go orchestrator (`pkg/api`, `pkg/ledger`, `pkg/jobs`, `pkg/research`
  `PRA-01`–`PRA-24`, `pkg/skills`, `pkg/evals`, `pkg/agents`, `pkg/llm`), Python quantum
  bridge (`kubona` + `bridge` with Qiskit 2.6.2 / Aer 0.18.4 / Runtime 0.53.0 / `meteorjson 3.13.0` /
  `langgraph 1.3.6` / `diskcache 5.6.4`, PySCF, Stim, RDKit, PennyLane, quimb), zero-dependency
  Rust `qir-core` + `ifc-core` + `bioalign-core` (plus deterministic Python fallbacks),
  Next.js 16 / React 19 Observatory Console, and digest-pinned MCP servers.
  Hybrid inference supports local oMLX/Ollama/Strata (`$0.00`) and opt-in cloud BYOK;
  with `KUBONA_LLM_PROVIDER` unset, kubonad prefers oMLX on macOS (when `OMLX_MODEL`
  is set) or Ollama on Windows/Linux (when `OLLAMA_MODEL` is set) and falls back to
  Strata when no preferred model is configured; local `nomic-embed-text-v2-moe`
  serves 768-d embeddings with lexical fallback.
- **IBM Quantum Heron readiness & R2 hardware honesty:** `IBM-01`–`IBM-20` landed with
  register-agnostic `SamplerV2` extraction, active-instance PAYG/Open billing, quota
  pre-spend guard, non-blocking hardware polling, calibration hot-reload, zero-spend
  `/api/quantum/ibm/status` and `/api/experiments/hardware/preflight`, governed
  `qec_hardware`, Frontier QEM (1-CZ Givens, Compile-Once ISA-RZ CDR, VD+M3, EV+M3,
  SPL PEA/PEC, SQD, QSE), and the 6-test 156-qubit `FakeMarrakesh` E2E suite. Live
  zero-spend probe confirmed `plan: open`, `15 s / 0.327 RU` remaining (no further live
  QPU spend this period). **R2 remains 0.193 mHa open** for strict consecutive single-job
  `≤ 1.6 mHa` reproduction (ZNE invalid; same-batch CDR solved model adequacy 4/4 and raw
  separation 6.4–12.8σ; Givens 1-CZ + ISA-RZ CDR offline 20-seed stress cleared 18/20).
  Records: [[ibm-heron-hardware-readiness-2026-12-14]],
  [[hardware-validation-r2-2026-11-25]], `docs/ibm-hardware-readiness.md`,
  `docs/error-mitigation.md`.
- **Post-quantum cryptography & security:** Adopted policy at `docs/crypto/CRYPTO_POLICY.md`
  and a world-usable field guide at `docs/crypto/PQC_GUIDE.md`. CI enforces a CycloneDX 1.7
  CBOM (40 assets), crypto-policy pack parity, and facade-only import lint (empty exception
  baseline); vetted Go/Python/TS facades cover hybrid `X25519+ML-KEM-768`/HKDF-SHA384/AES-256-GCM
  envelopes, hybrid TLS 1.3 (`X25519MLKEM768`) with optional Caddy TLS proxy and downgrade
  telemetry, dual Ed25519+ML-DSA-65 signatures, keyring rotation/revocation/verify-only custody
  (sealed `enc:v2`, 0600), schema-33 Merkle transparency checkpoints + external witness +
  SLH-DSA-SHA2-128s archival/release co-signatures, RFC 9964 ML-DSA-65 OAuth JWTs via vetted
  `jwskate 0.14.0` with legacy EdDSA `PyJWT 2.15.1` dual-verify, opaque owner-bound `kbt_`
  agent principals/tokens, OpenBao provider leases, hybrid `.kbenv` backups (legacy `.age`
  readable), and an advisory deterministic crypto audit agent. Composite ML-DSA JOSE/COSE is
  deferred (non-RFC, no standardized vetted library); QKD/QRNG are not required.
- **BioAlign v2 & supply-chain posture:** BioAlign v2 landed with zero-dependency Rust
  `bioalign-core` (wired into CI + `Dockerfile.bridge` with deterministic Python fallback),
  5 modes (`align`, `search`, `multimer`, `local_motif`, `msta`), flexible hinge & `2M`
  circular permutation DP, PAE domain segmentation, `lDDT-Cα`/Dali `S`/chirality/coiled-coil
  diagnostics, 3Di prefilter, tenant-scoped gzip CAS (`/api/bio/structures`), fail-closed
  opt-in RCSB/AFDB fetch (`/api/bio/fetch`), typed biological conjectures
  (`/api/bio/conjectures`), pure-BioAlign Table D manuscript composition + wet-lab overclaim
  lint, fast jump-ahead mmCIF Console UI, and opt-in `Dockerfile.bioalign-engines`
  ([[bioalign-structural-alignment]], `docs/bio-align.md`). Supply-chain security: `orjson`
  was eliminated from `platform/uv.lock` via `qiskit-ibm-runtime 0.53.0` / `samplomatic 0.22.0`
  / `langgraph 1.3.6` → `meteorjson 3.13.0`, `diskcache` was upgraded `5.6.3 → 5.6.4`,
  `.trivyignore` holds **0 active CVE ignores**, and GitHub Dependabot alerts are at **0 open**
  (`#27` `Pillow 13.0.0` `PIL.ImageMath` dismissed `not_used` while retaining a bounded
  `2027-03-15` CI expiry waiver in `platform/contracts/dependency-audit-exceptions.json`).
- **Documentation & wiki:** `docs/README.md` indexes current operator guides (including
  `docs/crypto/PQC_GUIDE.md`, `docs/bio-align.md`, and `docs/testing.md`) and separately
  labelled dated records; `README.md` is the product overview; `wiki/` holds the living
  blueprint (live page count in `docs/repo-counts.md`) with [[bioalign-structural-alignment]],
  [[post-quantum-cryptography-guide]], and [[cross-platform-sandbox-hosts]] as knowledge-graph
  entries. Generated counts live in `docs/repo-counts.md`; never hand-maintain counts in prose.
- **Formal verification (Lean):** Production default remains Lean **4.34.1** (archived
  comparator + `lean4export` + `landrun`). Opt-in **4.36.0** rail (`kubona-lean:4.36.0`)
  elaborates **405/405** pre-registered challenge statements (statement-only, not `OAI.*`
  solution proofs) with 18 minimal patches; only a kernel-accepted solution is attested as
  `live_kernel_proven`.
- **Policy & hygiene:** Integration/licence discipline is governed by
  [[integration-topology-and-licence-discipline]] and [[quantum-advantage-realism]].
  Open risks and third-party security review (roadmap P3) are tracked in [[risks]] and
  `wiki/roadmap.md`. Full chronological history of earlier audits, milestones, and
  superseded state snapshots is preserved in `wiki/log.md` and `wiki/index.md`.
