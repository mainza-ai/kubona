# Kubona documentation

This folder holds **current operator and developer documentation** for the
application. It describes how the shipped system is configured, operated,
released, and verified — not the history of how it got there.

## Policy

- **Evergreen guides, plus labelled dated records.** Operator/runtime pages
  describe behaviour that exists on the current `main`/`develop` tree. Dated
  audits, plans, inventories, and pinned runbooks are kept only in the
  explicitly labelled **Verification and historical records** section below
  when current docs or release/Lean gates reference them; new dated notes go
  to the wiki, not here.
- **History lives in git and the wiki.** Dated records removed in the
  2026-11-24 cleanup (production audits, accuracy/performance/memory
  investigations, publication-pipeline and agentic-mode records, PAINS/Live-QPU
  acceptance runs, stale TODO lists) remain in `git log -- docs/` and, where a
  durable claim matters, in [`wiki/`](../wiki/index.md).
- **Generated files are not hand-edited.** `repo-counts.md` is written by
  `scripts/repo-counts.py --write`; CI fails with `--check` when it is stale.
- **`dev-docs/` is not part of this folder.** It is gitignored local scratch and
  never ships.

## Operator guides

| Page | Covers |
|---|---|
| [`local-deployment.md`](local-deployment.md) | Supported local-private deployment: Compose topology, `.env`, loopback bindings, UDS bridge, migrations, preflight, go-live checklist, cross-platform (macOS/Windows) Linux VM sandbox host profile and `sandbox-host-check.sh` |
| [`testing.md`](testing.md) | Test lanes and exhaustive suite behavior: fast lane vs path-based paper-scale slow shards, expected runtimes, `iter_ops()` guidance |
| [`backup-restore.md`](backup-restore.md) | Ledger backup, verification, restore drills, scheduled `backup` profile, encryption posture/waiver |
| [`crypto/PQC_GUIDE.md`](crypto/PQC_GUIDE.md) | World-usable post-quantum cryptography implementation guide: threat model, standards/algorithm matrix, migration playbook, testing/ops runbooks, templates, and Kubona lessons learned |
| [`crypto/CRYPTO_POLICY.md`](crypto/CRYPTO_POLICY.md) | Adopted cryptographic policy: facades, hybrid TLS/envelopes, dual signatures, key custody, deprecation schedule |
| [`crypto/README.md`](crypto/README.md) | Crypto facade overview, CBOM/TLS/vector gates, keyring/envelopes/transparency, advisory crypto audit agent |
| [`crypto/crypto-audit-agent.md`](crypto/crypto-audit-agent.md) | Advisory crypto audit agent: scanner/CLI/MCP/API/console panel, signed-report upload, safety limits |
| [`crypto/provider-tls-matrix.md`](crypto/provider-tls-matrix.md) | Nightly zero-spend TLS 1.3 capability probe results per provider (hybrid vs classical downgrade) |
| [`crypto/benchmarks-baseline.md`](crypto/benchmarks-baseline.md) | Dated primitive size/timing and TLS/SSH capability baseline (2026-12-15) |
| [`crypto/jose-cose-evaluation.md`](crypto/jose-cose-evaluation.md) | ML-DSA JOSE/COSE + composite evaluation and opaque-token decision |
| [`crypto/qkd-qrng-assessment.md`](crypto/qkd-qrng-assessment.md) | QKD/QRNG assessment and decision |
| [`crypto/provider-boundary.md`](crypto/provider-boundary.md) | Provider metadata scrub helpers, outbound telemetry allowlist, client-side encryption/HE decision |
| [`crypto/webauthn-evaluation.md`](crypto/webauthn-evaluation.md) | WebAuthn/passkey custody evaluation and decision |
| [`image-size-budget.md`](image-size-budget.md) | Measured prod image sizes and hard size budgets (kubonad, console, bridge compute stack, slim MCP gateway) |
| [`openbao-production.md`](openbao-production.md) | Opt-in production OpenBao profile (`--profile openbao`): embedded PebbleDB storage, init/unseal, AppRole, KV-v2 leases, loopback/TLS posture |
| [`release.md`](release.md) | Signed-tag release flow (tag signature verified), GHCR images, OCI labels, cosign/SBOM verification, dry run |

## Runtime and contracts

| Page | Covers |
|---|---|
| [`rate-cards.md`](rate-cards.md) | Vendor-derived runtime rate card, stale-card refusal, `kubonad rates-audit`, reconciliation checklist |
| [`llm-proposer.md`](llm-proposer.md) | Circuit proposer providers (local oMLX/Ollama/Strata/LM Studio and opt-in BYOK cloud e.g. NVIDIA), gate adapter, air-gap and billing posture |
| [`provenance-spool.md`](provenance-spool.md) | Receipt spool for irreversible side effects, replay semantics, operator backup notes |
| [`error-mitigation.md`](error-mitigation.md) | Full QEM suite: ZNE/CDR/VD/EV/M3/PEC/SQD/QSE, power gate, claim gates, hardware evidence |
| [`ibm-hardware-readiness.md`](ibm-hardware-readiness.md) | IBM Heron hardware rail (`IBM-01`–`IBM-20`): zero-spend live status & ISA preflight, deferred polling, `qec_hardware`, PAYG/Open billing & quota guards, `FakeMarrakesh` CI |
| [`lab-and-qec-discovery.md`](lab-and-qec-discovery.md) | M1–M4 QEC run store, replay CLI, context compaction, claims/disputes, Blackboard, leased tasks, console surfaces |
| [`circuit-codesign.md`](circuit-codesign.md) | Evaluator-guided circuit co-design rail: code map, APIs, cost MCP tools, circuit-claim verification |
| [`autonomous-missions-and-alien-sampler.md`](autonomous-missions-and-alien-sampler.md) | Mission Control Plane (tables introduced at schema 23; current ledger schema **37**), ESTRA, Fold/Unfold, Blame-Before-Repair, oversight, default-off Lacuna MCP sidecar, Experiment Atoms & Alien Sampler, ML Spine, Lean 4.36 Prover & `QecCore` |
| [`bio-align.md`](bio-align.md) | BioAlign governed protein-structure C-alpha alignment/search and BioAlign Studio linked-view Console workbench: PDB/mmCIF parsing, predicted-model pLDDT masking, TM-align-style metrics, Discovery Ladder/validation handoff, formal experimental-validation disclaimer, and fail-closed epistemic gates |
| [`chemistry-threat-model.md`](chemistry-threat-model.md) | Chemistry threat model and refusal taxonomy (C0.11): parsers, artifacts, provenance, MCP/bridge boundaries, privacy/logging, and stable error-code mapping |
| [`chemistry-dependency-register.md`](chemistry-dependency-register.md) | Chemistry dependency/licence/SBOM register (C0.12): pinned Pyscf/RDKit/Qiskit stack, absent optional packages fail-closed, adoption policy |
| [`chemistry-observability.md`](chemistry-observability.md) | Chemistry observability/performance baseline (C0.13): caps, local timing baseline, no external telemetry, slow-test guidance |
| [`chemistry-compatibility-rollback.md`](chemistry-compatibility-rollback.md) | Chemistry compatibility/rollout/rollback checklist (C0.14): legacy result readability, unknown-kind refusal, artifact/protocol recovery, test map |

## Verification and historical records (dated)

These pages are retained because current guides or release gates reference
them. They describe the tree at their recorded date, not necessarily HEAD;
current counts live in [`repo-counts.md`](repo-counts.md) and current design
decisions in [`wiki/`](../wiki/index.md).

| Page | Date / purpose |
|---|---|
| [`comprehensive-implementation-audit-2026-12-13.md`](comprehensive-implementation-audit-2026-12-13.md) | 2026-12-13 production-completion audit: the 13 partial items, code-level gaps, Wave J remediation evidence, schema 32 |
| [`live-e2e-audit-2026-12-13.md`](live-e2e-audit-2026-12-13.md) | 2026-12-13 authenticated live browser audit on the real compose stack: 71/71 functional E2E, 22/22 surfaces, 3/3 perf, gaps fixed and Wave K follow-ups |
| [`documentation-audit-2026-12-14.md`](documentation-audit-2026-12-14.md) | 2026-12-14 full documentation/wiki audit: stale count/schema corrections, historical records kept dated, lint/contract evidence |
| [`quantum-chemistry-program.md`](quantum-chemistry-program.md) | 2026-12-18 quantum chemistry frontier audit and six-phase implementation plan (C0–C5): code-truth matrix, 32-gap register, classical-challenger/active-space/SQD/QEM/QEC/data/agent/safety roadmap, first-in-history evidence gates, and open decisions Q-141…Q-148 (dated plan; current counts live in `repo-counts.md`) |
| [`documentation-audit-2026-12-16.md`](documentation-audit-2026-12-16.md) | 2026-12-16 full documentation/wiki/README refresh+PQC guide pass: stale count/schema/tool corrections, public guide, verification evidence |
| [`workbench-mission-control-audit-2026-12-03.md`](workbench-mission-control-audit-2026-12-03.md) | 2026-12-03 Workbench card-vs-run counts, Mission Control ImportError, PDF.js preview, latent ML/Lacuna imports, oMLX `oQ8` default; G-01…G-14 plan |
| [`kubona-ultimate-enhancement-plan-2026-12-04.md`](kubona-ultimate-enhancement-plan-2026-12-04.md) | 2026-12-04 full-core audit at `c3a95a84` + Althea synthesis: trust-signal defects, stage map, P0–P7 plan |
| [`kubona-ultimate-plan-checklist-2026-12-04.md`](kubona-ultimate-plan-checklist-2026-12-04.md) | 2026-12-04 checkbox execution board for P0–P7 with acceptance tests and operator decisions |
| [`kubona-function-inventory-2026-12-03.md`](kubona-function-inventory-2026-12-03.md) · [`json`](kubona-function-inventory-2026-12-03.json) | 2026-12-03 machine-generated function/route/tool inventory snapshot (counts move with `repo-counts.md`) |
| [`lean-comparator-runbook-2026-11-18.md`](lean-comparator-runbook-2026-11-18.md) | Pinned Lean comparator sandbox runbook: image pins, host requirements, live `live_kernel_proven` attestation |
| [`lean-4.36-migration-runbook-2026-11-29.md`](lean-4.36-migration-runbook-2026-11-29.md) | Opt-in Lean 4.36 rail: checksummed image, corpus overlay, comparator/check, export replay, rollback, acceptance |
| [`lean-4.36-oai-port-2026-11-30.md`](lean-4.36-oai-port-2026-11-30.md) | Lean 4.36 OAI dependency overlay, measured target build, full-tree artifact/source blocker |
| [`lean-4.36-corpus-results-2026-11-29.md`](lean-4.36-corpus-results-2026-11-29.md) | Lean 4.36 405/405 statement corpus results record (statement-only, not solution proofs) |

## Engineering hygiene

| Page | Covers |
|---|---|
| [`repo-hygiene.md`](repo-hygiene.md) | Dead-export lint, intentional large assets, console design/bundle ratchets, coverage floors |
| [`repo-counts.md`](repo-counts.md) | Generated route/package/test/wiki/contract counts (source of truth for numbers in prose) |

## Where else to look

- `README.md` (repo root) — product overview and gates.
- [`wiki/overview.md`](../wiki/overview.md) — living blueprint, decisions, open questions.
- [`wiki/concepts/framework-sdk-audit-2026-11-30.md`](../wiki/concepts/framework-sdk-audit-2026-11-30.md) and [`framework-sdk-modernisation-plan-2026-11-30.md`](../wiki/concepts/framework-sdk-modernisation-plan-2026-11-30.md) — current SDK/framework inventory, verified upgrades, and measured blockers.
- `SECURITY.md` / `CONTRIBUTING.md` — threat model and contribution rules.
- `platform/contracts/` — OpenAPI and JSON contracts (generated/validated in CI).

## Removed in the 2026-11-24 cleanup

These dated records were removed because they described superseded states. They
remain readable at `git show 51e7da24:docs/<file>` (the commit immediately before
the cleanup), and durable conclusions were folded into `wiki/`.

| Removed file | Was |
|---|---|
| `accuracy-gap-investigation-2026-11-18.md` | TFIM/QAOA/H₂ accuracy root-cause investigation |
| `active-implementation-todos.md` | local execution list at `fe31d1af` |
| `agentic-mode-toggle-2026-11-18.md` | agentic-mode design and AG-17…AG-24 plan |
| `agentic-science-frontier-2026-11-18.md` | 2026 agentic-science frontier survey |
| `core-scientific-capabilities-2026-11-09.md` | capability audit at `386f857` |
| `full-space-chemistry-2026-11-08.md` | ADAPT-VQE full-space record |
| `live-qpu-2026-11-09.md` | first live QPU acceptance run |
| `manual-accessibility-2026-11-01.md` | manual a11y record (not run) |
| `memory-management-research-2026-11-18.md` | MEM-* research program |
| `operator-evidence-2026-11-18.md` | external-evidence register |
| `paid-e2e-readiness-2026-10-31.md` | paid-E2E readiness report |
| `performance-research-2026-11-18.md` | PERF-* research program |
| `placeholder-audit-2026-11-02.md` | placeholder/fake-data audit |
| `production-audit-2026-11-09*.md`, `-11-18`, `-11-20` | dated production audits |
| `production-completion-plan-2026-11-08.md` | completion plan |
| `production-gap-audit-2026-11-09.md` | gap audit |
| `production-readiness-plan-2026-10-31.md` | readiness plan |
| `production-unblock-plan-2026-11-08.md` | unblock plan |
| `publication-followup-audit-2026-11-18.md` | publication follow-up audit |
| `publication-pipeline-2026-11-18.md` | publication contract as of that date |
| `real-experiment-production-audit-2026-11-08.md` | real-experiment audit |
| `remaining-todos.md` | remaining-work list |
| `results-presentation-audit-2026-11-08.md` | results-presentation audit |
| `sandbox-live-2026-11-09.md` | sandbox live run |
| `ui-gap-audit-2026-11-09.md`, `ux-access-audit-2026-11-02.md` | UI/UX audits |
| `vendor-evidence-2026-10-31.md` | vendor-evidence register |

> Historical `docs/<name>.md` citations inside `wiki/` (and older issues) refer
> to this table; a few of them (`docs/api.md`, `docs/storage.md`, …) never
> existed and are stale pointers, not files removed here.

- [MCP protocol compatibility matrix](mcp-protocol-compatibility.md) — 2025-11-25 vs 2026-07-28, polling/tasks evaluation, and result/error contract.
