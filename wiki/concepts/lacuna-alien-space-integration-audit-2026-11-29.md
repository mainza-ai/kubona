---
type: concept
name: Lacuna + Alien Space integration audit and plan (2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [audit, lacuna, alien-space, mcp, integration, research-map, plan, frontier]
sources: [source-alien-space-of-science-2026, source-lacuna-research-map-2026, source-lacuna-research-mcp-2026, source-frontier-repo-audit-2026, source-gap-analysis-plan]
status: tracked
---

# Lacuna + Alien Space integration audit and plan (2026-11-29)

> **What this page is.** An aggressive, evidence-first audit of (1) how to
> integrate Lacuna Research MCP, (2) what *The Alien Space of Science* adds that
> Kubona lacks, and (3) how both can enhance **every console surface and
> functional rail** in Kubona. It ends with a dependency-ordered implementation
> plan. No product code was changed by this audit; the source pages and live
> probes are the evidence.
>
> **Scope split.** [[lacuna]] is the **data/interface** layer (papers,
> concepts, directions, authors, proposals). [[alien-space-of-science]] is the
> **method/epistemic** layer (coherence vs availability). They are related but
> separable; conflating them produces a bad plan.

> ⚑ **Correction (2026-11-29, after deeper probing).** The first pass of this
> audit treated Lacuna as an ML/AI-only map and inferred that its proposals were
> not quantum. That was wrong. The live map has **318 directions matching
> `quantum`**, **2,961** QEC papers, **1,013** surface-code papers,
> quantum-specific concept elements, quantum venues, and genuinely quantum
> proposals. The real limitations are **retrieval precision**, **entity
> resolution** (authors/venues/institutions), **sparse quantum benchmarks and
> resources**, and an **ML-calibrated proposal coherence model** — not absence
> of quantum content. Evidence and caveats:
> [[lacuna-quantum-coverage-2026-11-29]].

## Verdict

1. **Integration:** do **not** nest the hosted Lacuna MCP inside Kubona's MCP
   gateway. Kubona's gateway mounts only its own in-process Python tools
   (`platform/kubona/mcp/servers/_mount.py`); it has no external federation, and
   the hosted Lacuna MCP is itself a thin adapter over Lacuna's public API.
   Build a first-class Kubona **`literature` MCP server + bridge client** over
   the public API, with caching, policy, audit, air-gap refusal, and source
   receipts. Add generic external-MCP federation later if Kubona wants arbitrary
   third-party tool servers.
2. **Alien Space:** Kubona has the **honesty** half (measured claims, anchors,
   no invented novelty) but not the **availability** half (community-relative
   cognitive availability), nor the concept/atom/direction representation that
   makes availability measurable. The paper's construct and evaluation are the
   most important missing epistemics for a “frontier discovery” claim.
3. **Domain:** Lacuna is **not ML-only**. The live map has **318 quantum
   directions**, 2,961 QEC papers / 137 QEC directions, 705 VQE papers / 12 VQE
   directions, quantum concept elements, quantum venues, and genuinely quantum
   proposals (VQE peptide folding, qubit routing, speculative VQE execution,
   dynamic-circuit simulation). What is uneven is **precision**: broad queries
   return concept-overlap noise, author/venue/institution resolution is
   unreliable, and quantum benchmarks/resources are sparse; the proposal
   coherence model is ML-calibrated. Kubona should use Lacuna's quantum layer as
   a **seed corpus and navigation map**, then add domain filtering/reranking and
   a quantum-calibrated coherence/availability layer of its own.
4. **Frontier move:** combine *cognitive* availability (author/idea model) with
   **execution availability** (what a lab can actually run, from Kubona's
   provider/budget/capability rails). No current map measures the second axis;
   this is a defensible Kubona contribution.
5. **Dual-track:** consume Lacuna **and** build Kubona's own Alien sampler in
   parallel, first on Kubona's own experiments/data (846 jobs, 23 kinds, 111
   hypotheses, 91 QEC runs, 288 claims), then scale with literature atoms. Track
   A gives breadth/navigation; Track B gives measured, runnable, lab-relative
   directions and negative results. See [[kubona-alien-sampler]].

## Evidence and method

**Live Lacuna probes (2026-11-29, no auth, read-only).**

| Probe | Result |
|---|---|
| MCP `initialize` | Streamable HTTP; tools/resources/prompts; read-only instructions; no auth |
| MCP `tools/list` | **18 tools** (README lists fewer; live adds benchmarks + conference tools) |
| `search_lacuna` QEC papers | 2,961 results; top hits with years, venues, citation counts, DOIs/arXiv IDs |
| `search_lacuna` QEC directions | 137 directions, e.g. “The Resource Overhead of Quantum Error Correction” (63 papers, 82 concepts) |
| `search_lacuna` VQE | 705 papers; 12 directions (e.g. “Barren Plateaus in Variational Quantum Optimization”, 564 papers) |
| `search_lacuna` QEC hypotheses | 45 results; top-3 are lexical false positives (grammar/price correction), but deeper hits are genuinely quantum (neural QEM, quantum peptide folding) — **proposals are not ML-only**, they need domain filtering |
| `search_lacuna` quantum directions | **318** directions match `quantum`; 137 QEC, 327 QML, 104 error mitigation, 62 quantum information, 33 simulation, 25 superconducting/topological, 19 photonic/QKD, 12 VQE/algorithms |
| Quantum paper probes | 2,961 QEC, 1,013 surface code, 705 VQE, 1,078 mitigation, 1,966 algorithms, 1,337 simulation; top hits are Nature/PRL/Science/Quantum papers |
| Quantum concepts | surface-code paper concepts: neural error decoding, leakage removal, real-time syndrome decoding — each clustered into a named direction |
| Quantum proposals | “Prior Strength Versus Prior Error in Quantum Peptide Folding”, “Known-Optimum Curricula for Online Qubit Routing”, “Speculative Execution for Variational Quantum Loops”, “Branch-Tree Simulation of Dynamic Quantum Circuits” |
| Entity-resolution probes | author name search mis-resolved Preskill→John C.S. Lui, Boixo→Sergio Escalera, Terhal→Barbara Engelhardt; a paper context returned one author with an empty ID; venue/institution keys are ambiguous |
| Benchmarks/resources | QFT, state tomography, autoencoder benchmarks exist but are sparse (~2 papers/6–8 observations); Qiskit/Cirq/Stim/PennyLane appear as small community repos, canonical Qiskit URL 404s |
| `get_direction` compact | 32.6 KB, 0.35 s; source-linked markdown with paper links |
| `get_hypothesis` compact | 30.4 KB, 0.43 s; ML proposal with paper citations |
| `get_paper` compact | ~7 KB; summary, figures with page links, resources |
| Kubona `/api/literature` | 3 records, 0 citations, no directions/concepts/proposals (arXiv-only; 0.61 s) |

**Code/inventory evidence.** Kubona `literature.py` (arXiv/OpenAlex/Crossref +
SQLite cache) and `handleLiterature` are flat keyword retrieval; the MCP gateway
mounts 7 internal servers / **54 tools** with no literature tools; hypothesis
novelty is **lexical containment** (`pkg/hypotheses/novelty.go`); the benchmark
has 13 tasks; the research graph is ledger-local; 25 experiment kinds; 179 HTTP
route patterns; **171** wiki pages at the start of this ingest (**184** after it); ledger schema 22.
Lacuna's quantum layer is measured in
[[lacuna-quantum-coverage-2026-11-29]] (318 quantum directions, quantum
concepts/proposals, entity-resolution caveats).

**Integration class.** Sidecar under
[[integration-topology-and-licence-discipline]]: reached over HTTP, health
probe/timeout/circuit breaker, **never on the correctness path**, graceful
degradation to existing arXiv/OpenAlex results. MIT adapter may be vendored as a
submodule if needed; the hosted map is a service and its data is subject to
Tiptree's terms.

## Part A — What the Alien Space adds (and what it does not)

**Adds four missing objects/axes:**

1. **Cognitive availability** — a measurable, community-relative second axis,
   distinct from novelty and quality.
2. **Idea atoms** — a methodological vocabulary that makes ideas comparable,
   clusterable, and auditable at the mechanism level.
3. **Portfolio evaluation** — diversity, near-duplicate and overlap metrics,
   blind coherent-originality judging, collapse monitoring.
4. **Availability-adjusted discovery value** — the evaluation question “how much
   coherent search mass moved outside the prior?”.

**Does not add:** new scientific primitives (only recombination), truth, safety
(low availability ≠ safe), a citation graph, or quantum-domain proposals.

Details: [[alien-space-of-science]], [[concept-atoms-and-direction-clustering]],
[[availability-adjusted-discovery-value]], [[quantum-alien-space]].

## Part B — Kubona today (what the audit found)

Kubona is strong where the paper is weak and vice versa:

| Capability | Kubona today | Alien Space/Lacuna |
|---|---|---|
| Measured evidence | Ledger receipts, anchors, fail-closed claims, no invented numbers | Not the focus; proposals are hypotheses |
| Novelty | Lexical containment vs retrieved prior art; structural domains refuse lexical certification | Learned availability, atom-level recombination, temporal validation |
| Ideation | Deterministic diagnostics + strict-JSON LLM proposer + Elo tournament | Coherence/availability sampler over 3.35M triples, portfolio diversity |
| Literature | Flat arXiv/OpenAlex/Crossref keyword search; DOI resolution | Papers → concepts → directions → proposals, authors/venues, source trails |
| Provenance | Hash-chained ledger, RO-Crate/PROV, manuscript signoff | Every map object links to papers/sections; per-claim audit |
| Evaluation | 13-task capability benchmark, Brier/ECE decision evals | Portfolio diversity + quality + temporal recovery + downstream reports |
| Memory | Hindsight lessons, hybrid recall, compaction | Concept/direction map as shared, cross-session literature memory |
| Autonomy | Loops, autonomy ladder, halt, approvals | Diversity pressure and collapse monitoring in research loops |

**The asymmetry:** Kubona can prove what *it ran*; Lacuna can show what *the
field knows and who is positioned to think what next*. A frontier platform needs
both.

## Part C — Integration architecture

### Options considered

| Option | What it means | Pros | Cons | Verdict |
|---|---|---|---|---|
| **1. Nest the hosted MCP** | Kubona's gateway opens an MCP client session to `lacuna.../api/mcp` and re-exports tools | Drop-in 18 tools | No external federation exists; second transport; policy/audit/cache bypass; nested failure modes; no Go/console access | Reject for v1 |
| **2. Direct API client (recommended)** | A Kubona `literature` client over Lacuna's public HTTP API, exposed as a `literature` MCP server and bridge/Go API | Same data; existing auth/scopes/audit/profiles; cache; air-gap; console + manuscripts | Must maintain the adapter surface | **Adopt** |
| **3. Self-host the MIT MCP server** | Run `uvx lacuna-research-mcp` in compose | No third-party runtime dependency | Still calls Lacuna; extra container; no policy integration; duplicates client | Defer |
| **4. Generic external MCP federation** | Add an MCP-client transport to the gateway so any external server can mount | Strategic; many future sources | New attack surface, auth/approval/audit design; not needed for one source | Separate program |
| **5. Vendor the adapter code** | Copy MIT code into Kubona | Control | Unnecessary; it is a thin client; licence chores | Not now |

### Recommended connector shape

**One Python client, two surfaces** (the MCP image and bridge image share
`platform/kubona`):

- `platform/kubona/literature/lacuna.py` — async HTTP client: search, direction,
  direction papers, paper, hypothesis, resource, author, venue, institution,
  benchmarks; timeout/retries (429/502/503/504), URL normalization, bounded
  views, source receipts.
- `platform/kubona/mcp/servers/literature.py` — read-only MCP server with ~10
  tools, mounted in `_mount.py`, scoped `literature:read`, included in the
  `read-only`/`science` profiles; catalog regen (54→~64 tools).
- Bridge RPCs + Go routes — for the console and manuscript verification:
  `search_literature_map`, `get_direction`, `get_paper_context`,
  `get_research_proposal`, `get_author_context`; `GET /api/literature/lacuna/...`
  with OpenAPI/contracts.
- **Cache** — SQLite/ledger table keyed by canonical query/ID, with
  `retrieved_at`, source URL, view, payload hash, TTL (search 24 h; detail 7 d;
  proposals 30 d), and an explicit `cached` flag. Cache is a *retrieval* record,
  not a claim.
- **Policy** — `KUBONA_LACUNA_ENABLED` (default **off**), `KUBONA_LACUNA_URL`,
  `KUBONA_AIRGAP`/`KUBONA_OFFLINE` refuse; queries contain public concepts only
  (no manuscript text, tenant IDs, credentials); user-agent/attribution; client
  token if configured; no INFO query logging.
- **Failure** — circuit breaker; on failure the existing arXiv/OpenAlex path
  answers and the UI says which source answered; never fabricate a map object.

### Dual-track: external map + in-house sampler

| | **Track A — Lacuna** | **Track B — Kubona sampler** |
|---|---|---|
| Corpus | ML-first map with **318 quantum directions**, 2,961 QEC papers, concepts, proposals | Kubona ledger: **846 jobs** (798 completed, 47 failed), 23 job types, 111 hypotheses, 52 plans, 288 claims, 91 QEC runs, 66 memories, 9,702 events |
| Strength | breadth, papers, source trails, cross-domain seeds | measured, runnable, lab-relative, negative results, execution feasibility |
| Weakness | uneven precision/entity resolution; ML-calibrated coherence; no execution data | small corpus; selection bias; tenant privacy |
| Start | L1 (connector) | **L3a in parallel with L1** (after L0) |
| Frontier | feed, baseline, navigation | own atom/coherence/availability + execution feasibility |

The tracks share the atom schema, source-trail receipts, evaluation harness,
hypothesis/plan rail, and the availability-adjusted score. A Lacuna direction
can seed a Kubona atom set; a Kubona result can become a new atom. Neither track
blocks the other; building only the connector would leave Kubona dependent on
someone else's sampler, and building only the sampler would miss the literature
map. [[kubona-alien-sampler]] owns Track B.

### Threat argument

| Risk | Control |
|---|---|
| Research-strategy leakage | opt-in; air-gap refusal; query redaction; no private text; document egress |
| Prompt injection via retrieved text | treat map text as untrusted evidence (`pkg/untrusted`), never as instructions; citations only |
| Hallucinated/poisoned generated objects | label paper summaries/directions/proposals as generated; link sources; never promote to claims |
| Stale map | retrieval timestamps; TTL; “as of” in UI/exports |
| Rate limits/outages | cache, retries with backoff, circuit breaker, degrade to existing providers |
| Licence/attribution | MIT adapter; CC BY papers; Tiptree terms; attribution in UI/RO-Crate; no bulk redistribution without review |
| Dual-use low-availability ideas | risk classifier + direction-level ethics screen; proposals are hypotheses |
| Context flooding | compact views, pagination, summarize; measured 30 KB responses; per-turn budget |

## Part D — Capability audit: every console surface and functional rail

Legend: **P0** = read “frontier discovery platform” is not defensible without
it; **P1** = major capability; **P2** = enhancement.

### D1. Console surfaces

| Surface | Today | Lacuna / Alien enhancement | Gap | P |
|---|---|---|---|---|
| Arena · Workbench | Measured objects, canvas, inspector | Attach literature context to a selected claim/object: direction, neighboring papers, availability note; open map without leaving the run | A-18 | P1 |
| Arena · Orbital | Spatial overview of campaign | Map a campaign's concepts to direction neighborhoods; optional “field view” | A-18 | P2 |
| Arena · Proof DAG | Local provenance graph | Add literature-provenance nodes (claim → concept → paper → direction) and availability; source-trailed export | A-08 | P1 |
| Arena · Hardware QPU | Provider/price/capability | **Execution availability**: per direction, which backends/budgets can run it; link provider capabilities | new | P1 |
| Flight Recorder | Session replay, events, exports | Record literature retrieval/proposal/availability decisions in the trace; replay the ideation path | A-06 | P1 |
| Epistemic Manifold | Geometry only (no data path) | A real **availability–coherence** map of proposed directions; replace empty geometry with map-derived coordinates (honest) | A-02/A-18 | P1 |
| Fleet Radar | Provider status | No direct map change | — | — |
| Proofs · Manuscripts (Results Studio) | Measured results, PES, tables, publication studio | Literature-grounded novelty/significance review; neighboring directions; source-trailed citations; map context in the manuscript | A-12/A-13 | P1 |
| Proofs · QEC Frontier | QEC runs, claims, notebook, LER | Prior-art check for codes/distances/schedules against 137 QEC directions; link papers; prevent “novel” claims without map search | A-01/A-14 | P0 |
| Proofs · Lab Claims & Disputes | Bitemporal claims, disputes | Tag claims with atoms/concepts; literature contradiction search; direction membership; cross-campaign concept dedupe | A-03/A-19 | P1 |
| Proofs · Blackboard & Agents | Tasks, envelopes, coordinator | Literature-retrieval and alien-proposal tasks; map-grounded task envelopes | A-06 | P1 |
| Proofs · Tribunal | Adversarial review, hypotheses | Give reviewers neighboring papers/directions/author context; availability critique; calibrated blind judging | A-12 | P1 |
| Proofs · Preview Gallery | Receipt catalog | Add **Directions / Proposals / Literature** widgets with source trails and availability; keep spend/gate rules | A-18 | P1 |
| Proofs · Circuit Codesign | TQ evaluation, frontier | Code→paper (`official_code_for`), benchmark context, method provenance for a design choice | A-17 | P2 |
| Mesh · Fleet | — | — | — | — |
| Mesh · Cognitive Mesh | Model routing/settings | No direct change | — | — |
| Mesh · Guardrails/Autonomy | Allowances, halts, risk classifier | External-retrieval policy (egress, allowlist), dual-use screen for alien proposals | A-20 | P0 |
| Mesh · Model Hub | HF models | No direct change | — | — |
| Mesh · Laboratories | Tenants, ceilings, admins | Per-lab **execution availability** profile (backends, budget, skills) feeding direction feasibility | new | P1 |
| Mesh · Settings | Models/quantum/dispatch/vault/skills/readiness/appearance | Add “Literature map” settings: enable, provider, TTL, attribution, air-gap status | A-04 | P0 |
| Copilot drawer | Chat, tools, tribunal, memory | Literature-map tools; source-trailed answers; deep-research lenses; problem-formulation mode | A-09/A-10 | P1 |
| Command palette | Navigation/actions | “Search research map”, “Open direction”, “Draft alien proposal” | A-18 | P2 |
| Experiment & Discovery Lab | Launcher, budgets, plan | “From literature/proposal” launch; tractability critique before compute | A-06 | P1 |
| Action Gate | Metered spend authorization | No map change; proposals must still pass the gate before execution | — | — |
| Notifications / Needs-you | Review inbox | Review map-derived proposals/claims; availability/coherence stated, not hidden | A-06 | P2 |
| Inspector | Object details | Show map context (concepts, directions, papers) for the selected object | A-18 | P2 |
| Observatory / spatial layer | Spatial lab, lens | Directions as navigable regions (optional); no fabricated geometry | A-18 | P2 |
| Publication Studio (inline reader) | HTML/PDF/figures/LaTeX | Literature source trail + novelty statement against the map; map references in archives | A-08 | P1 |

### D2. Functional rails

| Rail | Today | Enhancement | Gap | P |
|---|---|---|---|---|
| MCP gateway | 7 internal servers / 54 tools; profiles; audit | Add `literature` server (10 tools); later external federation | A-05 | P0 |
| MCP catalog/scopes | Digest-pinned 54 tools | New tools + review verdicts + scopes; contract tests | A-05 | P0 |
| Runtime skills | Body-free skills, section-addressed | Add “prior work” and “code→paper” skills adapted from Lacuna's skills | A-05 | P1 |
| Hypotheses · generator | Deterministic diagnostics, falsifiers | Map-derived candidates (including quantum directions/proposals after filtering); atom tags; availability + source trail; no novelty assertion | A-02/A-13 | P1 |
| Hypotheses · LLM proposer | Strict JSON, no novelty claims | Include map context + citations; reject uncited proposals; keep strict contract | A-13 | P1 |
| Novelty | Lexical containment; structural domains refuse | Concept/atom distance + **availability** as a separate axis; temporal validation | A-02/A-14 | P0 |
| Tournament / Elo | Comparative heuristic/Elo | Blind coherent-originality judge calibrated against experts; diversity-aware pairing | A-06 | P1 |
| Evals (Brier/ECE) | Decision calibration | Add portfolio/diversity/availability metrics; judge calibration | A-06 | P1 |
| Benchmark (13 tasks) | Capability re-discovery | Add temporal recovery tasks + source-trail completeness + diversity/quality composite | A-07 | P1 |
| Plans | Typed pre-registered plans, spec patches | Add tractability critique (compute/data/hardness) between proposal and plan | A-15 | P1 |
| Loops / autoresearch | Autonomous loops, halts | Collapse monitor (motif concentration), diversity pressure, availability-aware search | A-06 | P1 |
| Memory / Hindsight | Lessons, hybrid recall, compaction | Atom/direction links; cross-campaign concept memory; negative-result atoms | A-03/A-19 | P1 |
| Research graph | Local provenance graph | Cross-link to literature concepts/directions; map node types | A-08 | P1 |
| Claims/disputes | Bitemporal claims | Literature contradiction search; concept tagging; direction membership | A-03 | P1 |
| QEC rail | Runs, LER, claims, report-lint | Prior-art search against 2,961 QEC papers / 137 directions; codes/distances/schedules; novelty gate | A-01/A-16 | P0 |
| Publication / verify | Manuscript compose, citations, signoff | Map citations/source trails; novelty/significance review with neighbors | A-12 | P1 |
| Literature grounding | arXiv/OpenAlex/Crossref keyword search | Lacuna map provider (papers, **318 quantum directions**, concepts, proposals) + domain filter/rerank; provider abstraction; cache | A-01/A-14/A-23 | P0 |
| Citation verification | DOI/title resolver | Add direction/paper evidence and source-trail checks; never dead citations | A-08 | P1 |
| Cost / mandates | Ceilings, approvals, refunds | No map change; proposals still cost-gated | — | — |
| Security / IFC / sandbox | Lattice, gVisor, hybrid transport | Egress policy for hosted retrieval; query redaction; untrusted content pipeline | A-04 | P0 |
| Observatory | Atlas world, lens | No direct map change | — | — |
| A2A / x402 / AP2 | External agent/payment rails | No direct map change | — | — |
| Domain packs | Manifest, anchors, capabilities | Pack can carry atom vocabularies/direction seeds | A-03 | P2 |
| Math / Lean comparator | Corpus, kernel proof | Link formal statements to paper concepts/fulltext; source-trailed formalization | A-08 | P2 |
| Export / PROV / RO-Crate | Signed artifacts, PROV, CRediT | Include map retrieval/source IDs and atom IDs in provenance | A-08 | P1 |
| Console design/a11y | Token axes, axe/E2E | New map surfaces must meet the same gates; no fabricated map visuals | — | P0 (quality) |
| CI/gates | 23 jobs, contracts, ratchets | New contract/caching/refusal tests; no external calls in unit tests | A-05 | P0 |

## Part E — Gap register

| ID | Severity | Gap | Evidence | Impact |
|---|---|---|---|---|
| A-01 | P0 | No literature map/directions; literature is flat keyword search | `bridge/literature.py`; `/api/literature`; no MCP literature tools | Cannot ground novelty, directions, or problem formulation |
| A-02 | P0 | No availability axis; novelty is lexical | `pkg/hypotheses/novelty.go` | “Novel” means “not lexically contained”, not “unavailable to the community” |
| A-03 | P0 | No concept/atom layer | claims are results; Hindsight lessons are not methodological atoms | Cannot compare mechanisms or cluster directions |
| A-04 | P0 | No external-retrieval policy/air-gap gate | no Lacuna flag; `literature.py` air-gap only for its providers | Hosted queries could leak research strategy |
| A-05 | P0 | No external MCP federation; gateway mounts local only | `mcp/servers/_mount.py`; `unified.py` | Lacuna cannot be mounted as an MCP server today |
| A-06 | P1 | No portfolio diversity/collapse monitoring | hypotheses + evals are per-idea; no Vendi/near-dup | Loops can industrialize familiar ideas |
| A-07 | P1 | No temporal held-out validation | benchmark is re-discovery, not future recovery | Cannot prove ideation predicts real directions |
| A-08 | P1 | Source-trail granularity is ledger-level, not paper/page | manuscript citations resolve DOI/title; no page anchors | Claims/proposals cannot be audited to a source section |
| A-09 | P1 | No explicit problem-formulation stage | campaigns start from prompt/target | Underspecified goals become experiments |
| A-10 | P1 | No deep-research multi-lens agent | copilot is single trajectory | Broad literature questions lack breadth/coverage audits |
| A-11 | P1 | No author/venue/institution intelligence | no author graph, venue profiles, or neighbors | Availability/peer context unmeasurable |
| A-12 | P1 | Peer review lacks map context | tribunal uses campaign state, not neighboring literature | Novelty/significance judgments are under-informed |
| A-13 | P1 | Proposals lack map/atom/availability provenance | hypothesis rows store statement/source only | Cannot audit why a proposal is “alien” |
| A-14 | P1 | Novelty method limited; no concept distance | lexical containment v1 | Cross-language/mechanism novelty is invisible |
| A-15 | P1 | No tractability critique before compute | feasibility assessed implicitly/late (source paper limitation too) | Compute wasted on infeasible proposals |
| A-16 | P1 | Lacuna's quantum layer is uneven, not absent | 318 quantum directions, 2,961 QEC papers, quantum concepts/proposals exist; broad queries also return concept-overlap noise; proposal coherence is ML-calibrated | Kubona needs domain filtering/reranking and a quantum-calibrated coherence/availability layer; it does not need to build a corpus from zero |
| A-17 | P2 | No benchmark/venue/conference intelligence | Lacuna exposes it; Kubona does not | Weaker evaluation/community awareness |
| A-18 | P2 | No map surface/UX | console has no directions/authors/paper map | Insight stays in chat |
| A-19 | P2 | No cross-campaign concept dedupe | claims/lessons are session/tenant scoped | Repeated ideas look new |
| A-20 | P2 | No dual-use screen for low-availability ideas | risk classifier is execution-risk, not ideation-risk | “Alien” could surface avoided/harmful directions |
| A-21 | P2 | No attribution/retention contract for external map data | no connector/licence record | Provenance/exports could omit required attribution |
| A-22 | P1 | Author/venue/institution resolution is unreliable | live name search mis-resolved Preskill/Boixo/Terhal; paper context returned one author with empty ID; venue names resolved to wrong keys | Availability/author intelligence cannot be built on Lacuna name search; resolve externally |
| A-23 | P1 | No domain filter/reranker for map retrieval | `neutral atoms` → 1,517 ML directions; `surface code` → software bloat; QEC hypotheses top-3 are grammar/price correction | Quantum retrieval must filter by paper venue/concepts/direction kinds before display |
| A-24 | P2 | Quantum benchmarks/resources are sparse in Lacuna | 3 quantum benchmarks (~2 papers each); canonical Qiskit URL 404; Qiskit search returns small community repos | Do not infer quantum benchmark/ecosystem coverage from the map; seed only |
| A-25 | P1 | No experiment-atom representation | 846 jobs/52 plans/288 claims are stored as records, not reusable atoms | Cannot compare/recombine what Kubona actually ran |
| A-26 | P1 | No lab-relative or execution-availability model | availability is not computed anywhere | Cannot distinguish “nobody thought of it” from “nobody can run it” |
| A-27 | P1 | No cross-tenant sampler privacy policy | 80 job tenants / 10 hypothesis tenants; no aggregation boundary | A naive sampler would leak unpublished lab results |
| A-28 | P1 | Negative results are not first-class atoms | 47 failed jobs, 243 contested claims, retracted memories exist but are not vocabulary | Coherence/availability would overfit what worked |

## Part F — Implementation plan

Ordered by dependency; each phase is independently shippable and tested. Effort
is engineering time, not calendar.

### L0 — Policy, contracts, and the connector skeleton (P0, ~3–5 days)

- Add `KUBONA_LACUNA_ENABLED` (default **off**), URL, timeout, cache TTL,
  `KUBONA_LACUNA_CLIENT_TOKEN`; refuse in `KUBONA_AIRGAP`/`KUBONA_OFFLINE`.
- Define retrieval record: query/ID, view, source URL, retrieved_at, payload
  hash, cached, attribution; error catalog entries; no INFO query logging.
- Threat note (egress, untrusted text, dual-use) checked in; licence/attribution
  record (MIT adapter, CC BY sources, Tiptree terms).
- Tests: disabled by default; air-gap refusal; timeout/429; no private fields in
  queries.

### L1 — Literature MCP server + bridge/Go API (P0, ~1–2 weeks)

- `platform/kubona/literature/lacuna.py` client (search, direction,
  direction_papers, paper, hypothesis, resource, author, venue, institution,
  benchmarks) with normalization, bounded context, retries, cache.
- `mcp/servers/literature.py` (10 tools), mount + `literature:read` scope +
  profiles; catalog regen; skill “prior work” / “code→paper”.
- **Domain filter/reranker**: paper venue/concept/direction-kind checks; reject
  concept-overlap noise (the `neutral atoms`/`surface code` failure mode);
  verify authors from paper lists and venues from paper keys, never name search.
  Precision@k fixtures for quantum/ML/other-domain queries.
- Bridge RPCs and Go routes `/api/literature/lacuna/...`; OpenAPI/contracts;
  console Literature panel becomes map-aware (papers/directions/proposals,
  source links, “as of” timestamps, cached/live label).
- Cache table + TTL; circuit breaker; degrade to arXiv/OpenAlex.
- Tests: recorded fixtures (no live calls in unit tests), cache hit/miss,
  refusal/air-gap, contract inventory, MCP catalog digest, context-size budget.

**Acceptance:** agents can call `search_literature_map` /
`get_research_direction` / `get_paper_context`; the console shows directions and
proposals with source links; no request when disabled/air-gapped; failure
degrades honestly.

### L2 — Map layer and source trails (P1, ~2–3 weeks)

- Ledger schema 23: `map_papers`, `map_concepts`, `map_directions`,
  `map_edges`, `map_proposals`, `map_retrievals`; source-trail links.
- Ingestion from Lacuna (bounded directions/papers) + content-addressed payloads;
  refresh job with TTL; no bulk redistribution beyond terms.
- Claim/experiment ↔ concept/direction links; project map nodes in the research
  graph; source-trail UI in Results Studio / claims / publication.
- Tests: FK/ingest idempotency, provenance completeness, air-gap, retention.

### L3a — In-house sampler MVP on Kubona data (P1, **start in parallel with L1**)

- One domain (QEC recommended); atomize jobs/plans/claims/memories with
  provenance; include failed jobs and contested claims as atoms.
- Coherence baseline (co-occurrence over runs/plans); lab-relative availability
  from tenant repertoires; execution feasibility from provider/budget/calibration.
- Enumerate/rank 3-atom combinations; decode 10 proposals into typed plans;
  route 3 through the existing risk/budget/ledger rail; measure run success,
  diversity, source completeness, cost.
- Compare 10 Lacuna proposals on the same rubric; report both.
- **Acceptance:** proposals carry atom IDs + source trails; no cross-tenant
  leakage; at least one proposal runs end-to-end; diversity/cost reported.
- Details: [[kubona-alien-sampler]].

### L3b — Scale to quantum literature + learned models (P1, ~3–4 weeks)

- Corpus: **seed from Lacuna's quantum layer** (318 directions, 2,961 QEC
  papers, concept elements, proposals) plus arXiv quant-ph/venue papers and
  Kubona settled jobs/claims; freeze cutoff; extract atoms + directions; verify
  authors externally.
- Coherence baseline (co-occurrence) → small autoregressive model; availability
  from author repertoires (or a documented proxy if the author graph is
  incomplete); **execution availability** from provider/budget/capability.
- Sampler API + MCP tools (`propose_alien_directions`, `score_direction`);
  decode with source trails; integrate into hypotheses as `source="alien"` with
  atom IDs, availability, feasibility; tournament/diversity.
- Tractability critique before plan/execute; dual-use screen.
- Tests: determinism, no-citation rejection, score provenance, sampler budget,
  collapse monitor.

### L4 — Evaluation (P1, ~2 weeks)

- Metrics module: Vendi/effective atoms, repeated pairs, near-dup rate, triple
  overlap, availability, source completeness, execution feasibility, human
  minutes, cost/idea.
- Temporal split + recovery-vs-chance harness; blind coherent-originality
  tournament; judge calibration vs experts.
- Extend `bench_agentic` with ideation/portfolio tasks; use Lacuna's sparse
  quantum benchmarks (QFT, tomography, autoencoder) only as seeds; publish
  reports as artifacts.

### L5 — Map UX and deep research (P1/P2, ~3–4 weeks)

- New **Research Map** proofs tab (or panel): directions, papers, authors,
  venues, concepts, proposals; source-trail drawer; “as of” and provenance.
- Literature-grounded **problem formulation** flow; deep-research multi-lens
  agent with citation audit; peer-review augmentation in Tribunal.
- Availability/coherence visualizations only when measured; empty states
  otherwise.

### L6 — Scale and online map (P2, later)

- Full quantum map, incremental updates, cross-lab execution availability,
  external MCP federation, own benchmark/venue intelligence.

### Sequencing and dependencies

`L0 → (L1 ∥ L3a) → L2 → L3b → L4 → L5 → L6`. L1 delivers external value
immediately; **L3a starts the in-house sampler in parallel**; L2/L3b scale the
map/atoms; L4 is the shared evaluation; L5 makes it usable. Building Track B only
after Track A would repeat the dependency mistake.

## Part G — What “done” looks like (acceptance)

- [ ] A Kubona agent can answer “what directions neighbor this QEC claim, who
      leads them, and which papers support them?” with source links, offline when
      disabled, cached when repeated.
- [ ] Every proposal records atoms, coherence, availability, execution
      feasibility, and source trail; no proposal claims novelty without a corpus.
- [ ] The benchmark reports portfolio diversity and temporal recovery alongside
      capability; loops monitor collapse.
- [ ] Console surfaces show map context where relevant without fabricating it;
      air-gap and opt-in are visible and tested.
- [ ] No external call is on the correctness path; failures degrade to the
      existing literature rail.
- [ ] The in-house sampler MVP (L3a) runs 10 QEC proposals, routes 3 through the
      risk/budget/ledger rail, and is compared blind with 10 Lacuna proposals on
      diversity, quality, source completeness, and cost.
- [ ] Contracts, MCP catalog, OpenAPI, cache, refusal, and E2E tests pass; no
      live third-party calls in unit tests.

## Part H — Decisions (answered 2026-11-29)

All Q-69…Q-82 are closed in [[questions]] §Closed. The decision and the reason:

| Q | Decision | Why |
|---|---|---|
| **Q-69** | Kubona `literature` MCP server over Lacuna's public API, not nested MCP | The hosted MCP is a thin adapter; Kubona has no external federation; a client preserves scopes, cache, audit, air-gap and console/Go access |
| **Q-70** | Default-off opt-in, air-gap refusal, query redaction | Queries can reveal research strategy; hosted data is public but the question is not |
| **Q-71** | Seed from Lacuna's quantum layer + a Kubona corpus | 318 quantum directions/2,961 QEC papers are real; a perfect quantum map is not required to start |
| **Q-72** | Both tracks: consume quantum-relevant proposals + build the in-house sampler | External breadth and measured/lab-relative directions are complementary; one alone leaves a blind spot |
| **Q-73** | Cognitive **and** execution availability | “Nobody thought of it” and “nobody can run it” are different; Kubona can measure the second |
| **Q-74** | Adopt availability-adjusted discovery value + portfolio diversity | Per-idea quality hides industrial production of familiar ideas; the source shows the gap |
| **Q-75** | Research Map as a proofs tab + embedded context | Navigation needs a surface; decisions need context beside results/claims |
| **Q-76** | Risk classifier + direction ethics review + pre-execution screen | Low availability is not a safety signal; dual-use needs a separate screen |
| **Q-77** | Start with QEC + VQE seeds | Deepest corpus/data and existing rails; avoid boiling the ocean |
| **Q-78** | Both temporal validations | Lacuna tests map recovery; Kubona tests whether its sampler predicts its own future work |
| **Q-79** | Domain precision@k, paper-derived author identities, venue keys, coverage report; fail closed | Live probes found concept-overlap noise and name/venue mis-resolution |
| **Q-80** | All outcomes, typed | 47 failed jobs and 243 contested claims are the distribution; success-only overfits |
| **Q-81** | Per-lab default, explicit grants | 80 job tenants/10 hypothesis tenants; cross-lab training would leak unpublished results |
| **Q-82** | Standing blinded Lacuna-vs-Kubona benchmark | A shared rubric prevents self-grading and makes the dual-track honest |

## Part I — Verification performed for this audit

- Live MCP `initialize` + `tools/list` + three tool calls (latencies/sizes
  above); public API searches for 30 quantum topics (papers + directions),
  10 hypothesis queries, 10 authors, 7 venues, 7 institutions, 7 resources,
  3 benchmarks; direction/paper/hypothesis/author/venue/institution/benchmark
  contexts fetched and source links inspected.
- Quantum probes found **318 directions**, 2,961 QEC papers, 1,013 surface-code
  papers, quantum concept elements, and quantum proposals; entity-resolution
  probes found author/venue mis-matches recorded in
  [[lacuna-quantum-coverage-2026-11-29]].
- Kubona ledger snapshot (read-only DB copy): **846 jobs** (798 completed, 47
  failed, 1 cancelled), 23 job types, 111 hypotheses (55 diagnostic/15 LLM/41
  manual; 42 shortlisted), 52 plans, 288 claim records (243 contested/29
  asserted/16 verified), 23 lab claims, 91 QEC runs, 66 memories, 149
  manuscripts, 9,702 events, 182 sessions, 80 job tenants / 10 hypothesis
  tenants — the corpus for [[kubona-alien-sampler]].
- Kubona literature endpoint called live; code paths for MCP mounting, hypothesis
  novelty, benchmark, and literature read.
- `scripts/wiki-lint.py --strict` clean after the ingest; `repo-counts` check
  green; no product code changed.
- Full page-by-page coverage: [[lacuna-alien-space-page-coverage-2026-11-29]].

## Part J — OpenCode client setup (2026-11-29)

For planning and implementation in this repository, the hosted Lacuna MCP is
mounted directly in **OpenCode** as a remote server, independent of the Kubona
`literature` sidecar planned above:

- Repository `opencode.json` → `mcp.servers.lacuna-research` =
  `{type:"remote", url:"https://lacuna.tiptreesystems.com/api/mcp", oauth:false}`.
- The global `~/.config/opencode/opencode.json` was repaired (its `plugins`
  array mixed a package string with an `options` object, so the file failed to
  parse) and also registers the server; the global config is valid JSON again.
- `opencode mcp list` in the repo reports **`✓ lacuna-research connected`**, and
  a live `search_lacuna` call returned surface-code papers. This gives the
  planner/implementer the same 18 read-only tools without waiting for the
  Kubona sidecar, while the product integration remains the policy/cache/audit
  client described in Part H.

This is a **developer-tool mount**, not the product integration; it does not
change the Q-69 decision (Kubona still consumes Lacuna through its own
`literature` MCP server over the public API).

## Non-goals

- Making Lacuna a correctness dependency or a source of truth.
- Sending private manuscripts/tenant data to any hosted service.
- Claiming “alien” = good/safe/novel without measurement and screening.
- Replacing Kubona's measured-claim honesty with generated map prose.
- Bulk redistribution of Lacuna data without a terms review.

## Related

[[alien-space-of-science]] · [[research-map-and-directions]] ·
[[lacuna-quantum-coverage-2026-11-29]] ·
[[concept-atoms-and-direction-clustering]] ·
[[availability-adjusted-discovery-value]] · [[quantum-alien-space]] ·
[[kubona-alien-sampler]] · [[kubona-ml-self-reliance-audit-2026-11-29]] ·
[[kubona-platform-research-audit-2026-11-29]] ·
[[lacuna]] · [[source-lacuna-research-mcp-2026]] ·
[[source-lacuna-research-map-2026]] · [[source-alien-space-of-science-2026]] ·
[[integration-topology-and-licence-discipline]] · [[mcp-and-context-flooding]] ·
[[questions]]
