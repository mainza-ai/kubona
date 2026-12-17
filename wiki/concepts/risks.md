---
type: concept
name: Key Risks & Mitigations
date: 2026-08-16
updated: 2026-12-17
tags: [risks, kubona, governance]
sources: [source-gap-analysis-plan, source-frontier-repo-audit-2026, source-lean-4-36-release-2026-11-29]
status: adopted
---

# Key Risks & Mitigations

The source plan's risk register (§9), preserved as a tracked artifact. Updated as the
project evolves.

| Risk | Mitigation | Status |
|---|---|---|
| Building a full hardware-abstraction layer from scratch is substantial scope; closed competitors ([[qbraid]], [[strangeworks]]) have a breadth head start | Phase provider onboarding deliberately (2–3 in Phase 0, expand through Phase 2); differentiate on the agentic governance layer nobody has shipped | Active |
| **Durable lab-queue starvation**: the UI can enqueue task types with no registered executor; live audit found three `qec_schedule_rank` rows queued while the worker only handled `review_followup` | Wave K K-06/K-07: register or refuse every enqueuable type, dead-letter unsupported rows, expose per-type health and oldest-queued age; regression test that a task cannot sit queued forever | **Closed (2026-12-16)** — worker registers `review_followup`/`qec_schedule_rank`, refuses unsupported types, exposes `/api/ops/lab-worker` per-type queue health + oldest-queued age |
| **Degraded copilot turn after tool-only output**: the model can stop after a tool call with no final answer; streaming now attaches a server-fallback proposal, but there is no one-click retry | Wave K K-08: forced final-answer turn plus a visible retry action; keep the `designed_by: server-fallback` attribution | **Closed (2026-12-16)** — forced final-answer turn + “Retry final answer” action landed/tested |
| MCP credential compromise → runaway cloud QPU spend | [[cost-governance]] service non-optional in **Phase 1**, not deferred | Active |
| [[barren-plateau|Barren plateaus / WBPs]] silently degrade agent-driven VQA quality | Agent-behavior evals must include automated WBP-detection-response testing ([[evaluation-and-benchmarks]]) | Phase 4 |
| Meta-loop (Phase 4+) degrades search quality system-wide with **zero QPU spend** — invisible to the dollar gate | Capability-level human sign-off (a gate *separate from* [[cost-governance]]'s dollar threshold), versioned/reversible meta-changes, shadow-mode staged rollout; auto-apply only after Phase-5 proving ([[meta-search-and-self-evolution]] §13.4) | Phase 4+ |
| User/agent-created workflows & agents (Phase 6) widen the attack surface — an agent-created agent could escalate privileges or burn budget | Owner-delegated authority with instant revocation ([[user-identity-and-profiles]]), no privilege escalation through creation ([[workflows-and-agent-authoring]]), per-agent budget envelopes, capability sign-off + shadow mode for every new workflow/agent | Phase 6 |
| Scholarly/data integrations carry licensing & data-quality risk (TOU violation, stale/cited-wrong sources) | License/TOU flags + freshness/trust scores on every fetched source, citation provenance into the ledger, Tier-1 curating first ([[science-data-integrations]]) | Phase 6 |
| Four-language stack (Go/TS/Python/Rust) maintenance cost | Standardized 2026-10-04 (Go orchestrator, TS console, Python bridge, Rust compiler); Dart/Flutter retired Q-22 | Settled |
| Export-control exposure from cross-border autonomous job routing | Jurisdiction field in [[provider-capability-schema]] + routing-layer enforcement (`caller_jurisdictions`, `caller_export_class`, Sovereign Air-Gap) across Go dispatch and gateway before multi-tenant scale-out | Enforced in v1 routing; multi-tenant Phase 5 deferred |
| Open-source contribution governance for the security-sensitive MCP tool surface | Repo flipped **public** on `2026-10-26` (`Q-27`); Apache-2.0 (`platform/`) + CC-BY-4.0 (`wiki/`) with `CONTRIBUTING.md`, DCO 1.1 `Signed-off-by` CI gate (`scripts/dco-check.sh`), `Kubona-protect-1` ruleset, branch protection, and `noreply` trailer / history scrub (`2026-11-10`) | Active — third-party review pending (P3) |
| **Credential embedded in a git remote URL**: a `ghp_…` PAT sat in plaintext in the remote URL of `dev-docs/gather_insights_from/mainza-consciousness/.git/config` ((repo-audit-2026)) — the `git clone https://user:token@…` mistake. Checked against the API on 2026-09-27: **401, already revoked/expired**, and never present in a commit (`git log --all -S"ghp_"` empty), so nothing was exposed | Nothing to revoke; the string dies with the scratch folder. Keep the rules that made it visible: SSH or credential-helper remotes, never a URL with a secret, and a pre-commit/CI secret scanner that also covers `dev-docs/` ([[secrets-and-workload-isolation]]) | **Closed by verification (2026-09-27)** |
| **Plaintext credential sink in the operator's own git config**: `credential.helper=store` was previously set globally | Dropped `credential.helper=store` globally (leaving macOS keychain and `gh auth git-credential` as exclusive helpers); verified `~/.git-credentials` contains zero GitHub OAuth tokens. Ambient tools outside OpenBao cannot write secrets | **Closed (2026-10-26)** |
| **A local-only layer reaching the public repo**: `dev-docs/` (source corpus + scratch clones) and `.obsidian/` historical residue in commits prior to public release | History scrub executed via `git filter-repo --path dev-docs/ --path .obsidian/ --invert-paths --force` on 2026-10-26. Verified 0 residual objects across all commits on all branches, rewritten history force-pushed to origin, and branch protection rulesets re-enabled | **Closed by history scrub (2026-10-26) — Q-27** |
| **Treating own unfinished WIP as supply**: `chickensoup`, `milimoquantum`, `Milimo-QDD` are the maintainer's own, incomplete, and carry no `LICENSE` — so they read as "free to lift" locally and are in fact half-finished research code | Insight-only by policy: mine them for method, thresholds and data shapes, reimplement inside `platform/` with our own tests, and never merge a file across the boundary. No licence task now (one rights-holder); the single check is at release time — if a *derived* artefact ships in the Apache-2.0 core, that repo gets its `LICENSE` first ([[integration-topology-and-licence-discipline]]) | Closed by decision (2026-09-27); release-time check only |
| **Citation provenance drift**: the audit found a folder named `milimo-quantum-drug-discovery` whose git `origin` is actually `mainza-ai/kubona`, and several earlier wiki claims pointed at files that do not exist in the repos cited — evidence that "we read it" degrades silently | Always resolve a claim to `git remote get-url origin` + `HEAD` + a path:line, and prefer the live URL over the clone path; re-verify before a claim informs an architectural decision; clones are deleted, so the URL and SHA are the record | Active — enforced by this audit |
| **Dependency graph grows to the size of the reading list**: 25 audited repos, most of them valuable as *ideas* only | "Submodule" is a shipping decision requiring a permitting licence, continuous use, and a named owner to run pin/SBOM/sync; everything else stays reference-grade with a memo, not a dependency ([[integration-topology-and-licence-discipline]]) | Active by design |
| Disk-full outage from bursty writers (HF model GBs, append-only jobs log, PySCF scratch) with no guard | S2 disk guard landed 2026-10-17: WARN 2 GB / BLOCK 1 GB / RESUME 1.5 GB with hysteresis over the resolved state + models mounts; BLOCK 503s `storage_blocked` on new work, reads stay; `/api/ready` probe; plus external `KUBONA_ALERT_WEBHOOK_URL` alert routing (`pkg/alerts`) | Mitigated — heaviest-writer kill still needs cgroup work |
| Scientific overclaiming, stale QPU calibration, or extrapolated mitigation passed as direct measurement | Live PySCF CASCI/FCI exact anchors, shared below-anchor error guard, ZNE forced `measured:false` + `claimable:false`, `calibration_fresh` snapshot gating (`/api/quantum/backends/refresh`), and strict `claimable:false` reporting on Open Plan `ibm_fez` (`docs/live-qpu-2026-11-09.md`) | Mitigated by hard truth gates |
| **Hosted literature-map retrieval leaks research strategy or injects generated text as evidence** | Opt-in `KUBONA_LACUNA_ENABLED` (default off), air-gap refusal, query redaction (no manuscript/tenant data), retrieval receipts/timestamps, map text treated as untrusted evidence and never promoted to a claim without ledger verification ([[lacuna-alien-space-integration-audit-2026-11-29]]) | Active design |
| **In-house sampler overfits a small/biased ledger and leaks cross-tenant results** | Per-lab execution by default; all outcomes (failed/contested/retracted) as typed atoms; temporal holdout; explicit tenant grants for cross-lab; no proposal bypasses risk/budget/ledger gates ([[kubona-alien-sampler]]) | Active design |
| **Entity-resolution or retrieval-precision errors misattribute availability/authors/venues** | Resolve authors from paper author lists against OpenAlex/ORCID/OpenReview (never name search); venue keys from paper records; precision@k fixtures for domain queries ([[lacuna-quantum-coverage-2026-11-29]]) | Active design |
| **Low-availability (“alien”) directions surface avoided or dual-use research** | Reuse the persisted risk classifier, add a direction-level ethics screen, keep proposals as hypotheses, and screen before execution ([[availability-adjusted-discovery-value]]) | Active design |
| **Command/plugin name collision hides a safety prompt** | Plugin set tool-only; Markdown `/goal` is authoritative; registry verified ([[red-team-audit-2026-11-29]] RT-01) | Fixed |
| **Bearer-token path writes** | Server-owned state paths only; hostile-path regression test (RT-02) | Fixed |
| **Reproduction claims without output verification** | Expected-output check + cap-drop + read-only/no-network executor (RT-03) | Fixed |
| **Non-finite calibration/twin metrics** | Finite validation at every persistence boundary (RT-04) | Fixed |
| **Placeholder vendor/Lean/payment capabilities cited as real** | Status labels and Phase D tracking; no claim from schema rows (RT-12) | Active design |
| **Lean kernel proves the wrong formalization** | Formalization-faithfulness audit + counterexample/vacuity checks (HL-05) | Planned M8c |
| **Advantage claim omits a classical challenger** | Versioned instance, classical run, assumptions/CI, `blocked` otherwise (HL-09…HL-14) | Planned M10 |
| **Stale math submodule diverges from upstream Lean corpus** | Pin upstream `3344da5` after comparator regression ([[external-dependencies-audit-2026-11-29]] D1) | Planned |
| **QPU work runs past remaining Open Plan quota (`15 s / 0.327 RU` as of 2026-12-14)** | Automated pre-spend `service.usage()` `IBM_QUOTA_EXCEEDED` guard + `opts.max_execution_time` cap in `submit_batch`/SPL + live Console quota badge (`IBM-04`/`IBM-15`) | **Mitigated in code (2026-12-14)** |
| **ASB lab runtime pulls Docker/Harbor into core** | Pinned submodule + separate `asb-lab` sidecar; replay/twin first (D4) | Planned |
| **GPL/proprietary lab stack contaminates Apache core** | Uni-Lab-OS reference only; MIT/Apache sidecars only (Q-131) | Active design |
| **Mission state lives only on a host CLI** | Server-owned mission store/API/console (HL-15…HL-18) | Planned M11 |
| **Portfolio collapses to one cheap direction** | Multi-objective availability/novelty/feasibility/cost selection (HL-19) | Planned M12 |
| **Oversight load exceeds human capacity** | Human minutes/approval load as stop condition (HL-20) | Planned M13 |
| **External benchmark is reported without version/date** | Frozen anchors and run receipts (HL-21) | Planned M14 |
| **Autonomy without a mission lease duplicates work** | Server-owned mission lease, single owner, checkpoint/resume ([[autonomous-scientific-mission-mode-2026-11-29]] AS-05) | Planned M1 |
| **“Until achieved” becomes unbounded spend** | Mission budget/time/step caps and no-progress stop (AS-04/AS-09) | Planned M1 |
| **Math “proof” is prose or an attestation stub** | Kernel-checked proof required; attestation alone is not success (Q-106) | Planned M3 |
| **Fabricated mission work passes prose review** | Integrity gate resolves every claim to a recorded artifact; unbacked completion refuses (Q-112) | Planned M0 |
| **Proof kernel-checks a misformalized statement** | Separate formalization auditor against intended claim (Q-113) | Planned M3 |
| **Lab “novelty” is new-to-database** | Novelty class + verification budget are mandatory (Q-115) | Planned M7 |
| **Long mission exhausts human oversight** | Oversight-capacity metric and stop condition (Q-116) | Planned M6 |
| **Quantum-advantage claim without boundary evidence** | Classical anchor + boundary benchmark or `blocked` (Q-107) | Planned M4 |
| **Uncalibrated predictions become decisions** | Conformal/calibrated intervals, coverage cards by slice, refusal when coverage is unvalidated ([[kubona-platform-research-audit-2026-11-29]]) | Active design |
| **LLM judge bias silently gates claims** | Blind/order-swapped calibration, adversarial probes, inter-judge agreement, no single-judge gate | Active design |
| **Bayesian/active selector overfits a small campaign set** | Shadow mode first, held-out campaign comparison, cost-aware acquisition, promote only on measured uplift | Active design |
| **Long-context 1M model misses middle evidence** | Position-aware placement, needle/recall evals, summary-first compaction | Active design |
| **Artifact drift makes a signed claim irreproducible** | Pinned-container reproduction runner, divergence verdict, gate computational claims | Active design |
| **Dynamic benchmarks leak into training** | Provenance-carrying instances, exposure tracking, frozen anchors, contamination probes | Active design |
| **Self-trained ML models overfit a small/biased ledger** | Temporal/tenant holdouts, all outcomes (failed/contested/retracted), uncertainty/calibration, base+prompt baseline, human gates ([[kubona-ml-self-reliance-audit-2026-11-29]]) | Active design |
| **Training data leaks tenant results or memorizes secrets/PII** | Per-lab training by default, explicit grants, PII/secret scan, provenance-linked datasets, redaction/retention ([[local-ai-self-reliance]]) | Active design |
| **RLVR/reward hacking or model collapse** | Verifier-grounded rewards, process signals, diversity/collapse monitors, intermediate checkpoints, no self-reported scores | Active design |
| **Model supply-chain/licence drift** | Registry pins base revision, adapter/dataset hash, licence, eval card; Apache/MIT preferred; rollback target (Q-89/Q-92) | Active design |
| **Archived 4.34.1 comparator misses security/performance fixes** | 4.36 migration (L1–L8); keep 4.34.1 only as a tested fallback ([[lean-4-36-migration-audit-2026-11-29]]) | Planned |
| **Lean 4.36 corpus incompatibility (405/405, 0 exclusions)** | 18 patches landed; build the OAI solutions before L6 | Active |
| **`bwrap` cannot run under the hardened Docker profile** | Two-stage export replay in a read-only/no-network/cap-drop container, or a Linux userns host/CI (Q-137) | Active design |
| **macOS/Windows Docker Desktop cannot run gVisor `runsc` natively** | [[cross-platform-sandbox-hosts]]: run the Compose stack in a Linux VM (Lima/Colima on macOS, dedicated WSL2 on Windows) with Docker Engine + `runsc`; `scripts/sandbox-host-check.sh` verifies host runtime/remediation + hardened smoke. Docker Desktop direct `runc` fallback is explicit development-only, honestly labelled, and never production isolation | **Mitigated by VM host profile (2026-12-17); Windows/WSL2 live validation pending community reports** |
| **Lean Beam probes are not an OS sandbox** | Assistant sidecar only; never the verification boundary (Q-138) | Active design |
| **Default toolchain switched before corpus/comparator acceptance** | Keep 4.34.1 default; gate L6 on 405/405 + `--paranoid` + rollback (Q-136/Q-140) | Planned |
| **Dependabot `GHSA-w8v5-vhqr-4h9v` / CVE-2025-69872 (diskcache ≤ 5.6.3 pickle deserialization)**: transitive dependency of `qldpc` 0.4.1; no patched release exists and the cache directory is local to the bridge container | Threat requires an attacker with write access to the cache directory (already inside the workload boundary); no untrusted cache input is accepted and the bridge runs read-only with dropped caps. Dismissed as `tolerable_risk` with this rationale; re-check when `qldpc`/`diskcache` publish a fixed release | Tolerated, tracked (2026-11-25) |
| **`PYSEC-2026-4403..4406` (`orjson` 3.13.0 memory/hash issues)**: transitive dependency of `langgraph-sdk`, `langsmith`, and `qiskit-ibm-runtime`; `3.13.0` is the latest PyPI release with no patched version yet | Kubona core and bridge do not directly import or invoke `orjson`; bounded 120-day exception (`2027-03-15`) recorded in `platform/contracts/dependency-audit-exceptions.json`; upgrade immediately when a patched `orjson` release ships | Tolerated, tracked (2026-12-10) |

| **PQC migration drift / hand-rolled crypto / legacy weakening** | Facade-only crypto + zero-exception import lint, CBOM/policy-pack/vector/KAT/negative/old-format gates; hybrid TLS/envelopes, dual signatures + Merkle/witness/SLH-DSA hedge; sealed keyring rotation; vetted JOSE only (composite deferred) | **Mitigated (2026-12-16)** — see [[post-quantum-cryptography-guide]] and `docs/crypto/PQC_GUIDE.md`; independent third-party crypto review remains open (P3) |
| **Quantum cryptanalysis uncertainty (2026 module-lattice results)** | Treat as agility/hedge driver, not stop sign: ML-DSA-65 + SLH-DSA archival co-signature, hybrid transition, algorithm registry/kid metadata, 6-month/standards-triggered policy review | **Tracked design constraint (2026-12-16)** |
| **Provider TLS remains classical / third-party egress exposure** | Zero-spend nightly provider TLS probe + baseline regression, metadata scrub/opaque refs, payload hybrid envelopes, local-first/opt-in cloud, short-lived OpenBao provider leases | **Mitigated in code; provider-dependent residual tracked in `docs/crypto/provider-tls-matrix.md`** |

## The decision principle behind deferrals

Governance and monetization processes are sequenced *after* a working product
("functional product first", §9): building process before the product works is effort spent
on the wrong problem. Same logic defers [[x402]] activation and provider-readiness audits.

Related: [[roadmap]] · [[kubona]] · [[security-and-pqc]] · [[cost-governance]] ·
[[provider-capability-schema]]