---
type: concept
name: Preview Gallery UI audit & implementation plan (2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [audit, console, ui, gallery, a11y, plan, surface-9]
sources: [source-gap-analysis-plan, source-architecture-paper]
status: adopted
---

# Preview Gallery UI audit & implementation plan (2026-11-29)

> **What this page is.** A code-plus-runtime audit of the console's **Preview
> Gallery** surface (`Proofs → Preview Gallery`, `proofsTab='gallery'`,
> component `GenerativeUIStudio`) at `de82c37c`, followed by the executed
> M0–M4 implementation (landed 2026-11-29). The findings are kept as the
> baseline; the resolution table and the decisions record what shipped and
> how it was verified.

> **Register.** Everything below distinguishes *design intent* (the AX-triad
> Surface 9 specification) from *prototype fact* (what the shipped console
> renders). The component was deliberately rewritten in the 2026-10-26
> honesty pass to show absence instead of illustrative demos; this audit
> measures what that rewrite left behind.

> **Implementation update (2026-11-29).** M0–M4 landed and verified. The
> gallery now renders a measured claim bound to its job and signed receipt,
> per-job measured rows (including all six QEC kinds), authoritative QEC
> evidence, a recorded OpenQASM circuit, comparator receipts, and a read-only
> spend card that routes to the Action Gate. The manifold stays geometry-only
> and shadow tomography stays an honest empty state — neither has a
> production data path (Q-65). The filter group is
> URL-addressable (`?widget=`), exposes `aria-pressed`, and the mobile header
> shrank from 478 px to ~238 px at 390×844 so the claim card is above the
> fold. Live verification on a fresh `$0.00` simulator campaign: claim
> `-1.096226 Ha` vs anchor `-1.137270 Ha` (Δ `41.045 mHa`), signed receipt
> `ed25519`, per-job `vqe_run` row, all six views selectable, axe 0 at
> 1440×900 and 390×844, no horizontal overflow, E2E **17/17**. Residuals:
> shadow/manifold endpoints remain deferred by Q-65; the floating Inspector
> still overlays card bodies mid-scroll (a platform-wide fixed control, no
> longer over a heading).

## Verdict

**At audit time** the gallery was **honest but low-yield**: it never fabricated
a number, but on the repository's own flagship campaign it rendered seven
"not recorded" paragraphs and zero measured receipts, its only populated
interactive surfaces were a proposal editor whose changes went nowhere and a
spend card whose enabled button was guaranteed to be refused, and four of six
widgets had no production data path.

**After the M0–M4 program** the same campaign renders its measured claim,
16 signed receipts, per-job rows and QEC evidence where the ledger holds them;
the spend card is read-only and routes to the Action Gate; filters are
URL-addressable and announced; and the surface is covered by component, axe,
and live E2E tests.

| Dimension | At audit | After implementation |
|---|---|---|
| Truthfulness | Good — absence named, no template values | **Preserved** — every card is measured/proposed/recorded and names its job/receipt; no value is synthesized |
| Information yield | Poor — flagship showed nothing measured | **Receipt-backed** — claim, per-job rows (incl. QEC), QEC runs, circuit, formal receipts; empty states name the missing source |
| Governance | Broken — in-gallery signing + doomed enabled action | **Fixed** — read-only card, gate route, missing-binding reasons; manual dispatch decision recorded (Q-68) |
| Interaction | Partial — dead sliders/actions, no link | **Fixed** — preview + copy/reset, real CTAs, URL view state, no dead controls |
| Accessibility | Axe-clean, semantically incomplete | **Fixed** — `aria-pressed` group, shell sub-toggles too, recorded provenance, live axe 0 |
| Responsive | 85% header chrome, FAB over heading | **Improved** — ~238 px mobile header, one-row scrollable filters, heading above fold; FAB body overlap remains platform-wide |
| Coverage | 3 tests, no Lean 4/E2E/axe | **Covered** — 57 Node files / 320 tests, 111 browser files / 580 tests, Lean 4/claim/QEC/circuit suites, gallery in E2E + axe |

## Method & evidence

All claims were checked against current code and the running `kubona-prod`
stack (`kubonad` + `bridge` + console `:3000`). Three evidence classes:

1. **Live signed-in run** (temporary Playwright harness, removed after the
   audit): created a fresh lab via the supported browser-key flow, dispatched
   one real **local simulator** VQE job (`$0.00`), waited for `completed`, then
   opened `/?surface=proofs&tab=gallery` and audited it at 1440×900 and
   390×844. Result: 4 of 6 widgets rendered only their empty state; the
   molecular and mandate cards rendered; `role="tablist"` absent; axe
   (WCAG 2 A/AA) reported **0 violations**; horizontal overflow **0** at both
   widths.
2. **Flagship fixture render** (temporary real-browser component test,
   removed after the audit): the live `campaign` JSON from the audited
   session `8b4ac43d…` (`QEC + H2 + TFIM + QAOA`) was rendered through
   `GenerativeUIStudio` in Chromium. It produced **7 empty-state paragraphs**,
   including "No active-space counts", "No post-QIR synthesis receipt", "No
   live proof receipt", "No shadow-tomography execution", "No epistemic
   manifold geometry"; the **Authorize** button was reported `disabled=false`
   although the campaign's cost is `$0.00` and its program is empty.
3. **Code and inventory checks**: component sources, existing component
   tests, E2E specs, the generated contract inventory, and the campaign/job
   APIs (`/api/sessions/{id}/campaign`, `/api/jobs?session_id=…`,
   `/api/sessions/{id}/formal-verifications`).

Measured UI geometry at 390×844 (anonymous boot, same layout): shell proofs
sub-toggle **138 px**, gallery header card **478 px** (of which the filter
pills are **200 px**), so the header alone ends at **715 px**; the first
widget begins below the fold. At 1440×900 the header is **180 px** (pills
72 px).

## What the surface is, and what the design asked for

Shipped: a single component with six widget cards and a seven-way filter
(`All Widgets`, 3D Active Space, Circuit QIR, Lean 4 Goals, Shadow
Tomography, Epistemic Manifold, AP2 Spend Card). Data arrives only through
the `campaign` prop (`platform/console/src/app/page.tsx:1911-1920`).

Design intent ([[ui-ux-vision]] §5.9, [[scientific-agentic-experience-triad]]
Surface 9): **agent-streamed, interactive** scientific widgets — a 3D active-space
viewer, a circuit/QIR editor with cut boundaries, a proof-goal tree, and
shadow-tomography projections — with the open design problem explicitly
scoping agent-materialized UI to **read-only auxiliary widgets**.

Shipped reality is a static catalog, not agent-driven injection. That
divergence is acceptable for v1 as long as the catalog is *receipt-backed* and
honest about what is not wired; today it is honest but not receipt-backed.

## Findings

Severity: **P0** governance/truthfulness, **P1** missing core value,
**P2** UX/design-system/a11y.

| ID | Sev | Finding | Evidence |
|---|---|---|---|
| G-01 | P0 | The gallery signs spend mandates outside the single Action Gate, and its button is enabled when `authorizeSpend` will refuse. | `CryptographicMandateCardWidget.tsx:43-44,58-63,141-149`; `authorizeSpend.ts:15-62`; `WidgetStage.tsx:44-52` comment; flagship render `disabled=false` with `$0.00` and empty `qasm`. |
| G-02 | P0 | Active-space sliders claim to "update the proposal only" but the gallery passes no change handler, so every movement is discarded. | `MolecularActiveSpaceWidget.tsx:12,49-59,180-182`; no `onActiveSpaceChange` at `GenerativeUIStudio.tsx:105-110`. |
| G-03 | P0 | The header promises widgets "backed by campaign proposals and measured receipts", but the flagship campaign shows no measured receipt at all, and has no QEC widget despite being QEC-heavy. | `GenerativeUIStudio.tsx:66-68`; flagship fixture render (7 empty paragraphs); campaign JSON has 14 recorded experiments (12 kinds) / 16 signed receipts. |
| G-04 | P1 | No measured-receipt summary: `campaign.measurement`, `classical_anchor`, `notebook`, and `result_receipts` are ignored. `MeasuredOutputs` already renders per-job measured rows and is not used here. | `MeasuredOutputs.tsx:200-338`; `GenerativeUIStudio.tsx:104-141` passes only `qf` and goal. |
| G-05 | P1 | The Lean 4 widget is never hydrated. `/formal-verifications` serves theorem names, axioms, hashes and verdicts, but the widget requires tactic steps that are not served. | `Lean4GoalTreeInspectorWidget.tsx:37-38`; `fetchFormalVerifications` in `lib/api.ts:5212-5233`; gallery passes no props (`:120-122`). |
| G-06 | P1 | The circuit widget is never hydrated. Completed jobs carry `ansatz_qasm`/`circuit_qasm`, but the widget is labelled "Post-QIR" and its T-count probe only matches `__quantum__qis__t__body` (QIR syntax). | `QuantumCircuitQIREditorWidget.tsx:15-18,33-38,67-73`; specimen job `result_json` keys; gallery passes only qubits/depth (`:113-118`). |
| G-07 | P1 | Shadow tomography and manifold geometry have no production data path. The only shadow endpoint lives in the unserved Python `console_api.py`; no Go route exists for either. Empty states offer no next action. | `platform/kubona/console_api.py:495-525`; `route_policy.go` has no `science/shadows` or manifold route; `ShadowTomographyRadarWidget.tsx:15-38`; `EpistemicManifoldSurfaceWidget.tsx:22-80`. |
| G-08 | P1 | Chemistry-centric coverage. The platform's primary campaign class (QEC, magic-state, QAOA, DMRG, conjecture) has no widget; six QEC job kinds are not summarized anywhere in the gallery. | campaign kinds from the specimen (`qec_*`, `qaoa_run`, `lattice_dynamics`, …); `MeasuredOutputs.tsx` `summarize()` has no `qec_*` cases. |
| G-09 | P1 | Empty states are dead ends: they explain the absence but do not offer the action or surface that would produce the data (comparator, QEC Frontier, Tribunal, Experiment Lab). | empty-state copy at `Lean4…:47-53`, `Shadow…:31-36`, `EpistemicManifold…:54-59`, `QuantumCircuit…:67-73`. |
| G-10 | P2 | No URL state or permalink for the active widget; switching proofs tabs unmounts the surface and resets to "All Widgets". | local `useState` at `GenerativeUIStudio.tsx:35`; `shell-params.ts` has no gallery sub-parameter. |
| G-11 | P2 | Three names for one surface: nav "Preview Gallery", H2 "Generative Scientific UI Studio", badge "Surface 9 · Scientific Widgets" + "Agent-to-User …" jargon. | `page.tsx:1858`; `GenerativeUIStudio.tsx:56-67`. |
| G-12 | P2 | The filter group has no accessible selected state (`role="tablist"`/`tab` or `aria-pressed` absent); axe does not flag it because the buttons are valid. Provenance explanations are `title`-only (no keyboard/touch). | live snapshot `hasTablist:false`, `aria-pressed:null`; `ProvenanceBadge.tsx:35-47`; shell `subToggle` has the same gap (`page.tsx:1310-1326`). |
| G-13 | P2 | Design-system drift: raw `<button>` sites (6 JSX sites; 11 raw controls render on the audited populated gallery: 7 filters + authorize + downgrade + abort), bespoke empty cards instead of `EmptyState`, 32 `text-[12px]` literals, and a rose→amber gradient action button. | `rg '<button'`/`text-\[12px\]` over `components/widgets` + `GenerativeUIStudio`; `CryptographicMandateCardWidget.tsx:145`. |
| G-14 | P2 | Mobile density and overlap: 85% of the first viewport is header chrome, pills wrap to six rows, and the floating Inspector pill overlaps the first widget heading at 390×844. | measured geometry above; screenshot taken during the live run. |
| G-15 | P2 | Test coverage misses the surface's purpose: no E2E or axe entry, no Lean 4 widget test, no populated Lean 4/circuit test, no test of the mandate gate mismatch or the slider promise. | `GenerativeUIStudio.component.test.tsx` (3 cases); `components/widgets/*.component.test.tsx` (5 of 6 widgets); `e2e/*.spec.ts` has no gallery; [[full-system-test-plan]] line 61 says "gallery items". |
| G-17 | P1 | Discovered during execution: manual **Quantum Dispatch** is a second in-form mandate signer, separate from the Action Gate. | `QuantumDispatch.tsx:383`; `CryptographicMandateCardWidget.tsx` signing mode; resolved as Q-68 (explicit human-priced form, shared predicates). |
| G-16 | P2 | Truthfulness risk inside the Lean 4 widget: the footer hardcodes the axiom whitelist and "Lean v4.34.1", and derives `ρ = 1.000000` solely from `sorryAx === 0` even if a different receipt is supplied. | `Lean4GoalTreeInspectorWidget.tsx:75-83,148-151`. |

### Why G-01 matters beyond UX

The platform's stated governance is a **single friction point**: `WidgetStage`
documents that "the mandate card never signs — authorization happens only at
the Action Gate". The gallery embeds the signing card directly. On the
flagship campaign the card shows `$0.00` as a normal price and an enabled
"Authorize via Ed25519 Card" button; `authorizeSpend` then refuses
(`estimated <= 0`, empty program, no tenant). A user experiences a broken
button; an auditor sees a second authorization path that the single-gate
argument does not cover.

### Why G-03 is the core value gap

The audit session's campaign has `active_electrons=0`, `active_orbitals=0`,
`qasm=""`, `circuit_depth=0`, while holding 14 recorded experiments over 12
kinds and 16 signed receipts. Every widget's input contract is chemistry-shaped, so the
richest campaign in the repository renders nothing. The platform already
summarizes those jobs elsewhere (`MeasuredOutputs`, QEC Discovery Studio);
the gallery simply does not join them.

## Data-availability matrix

| Widget | Current input | Production source today | Flagship result |
|---|---|---|---|
| Molecular Active Space | `quantum_factors` electron/orbital counts | campaign proposal | **empty** (0/0 for multi-domain) |
| Circuit / QIR | qubits, depth, optional QIR string | job `ansatz_qasm` / `circuit_qasm` (not wired); no served QIR | **empty** |
| Lean 4 Goals | theorem, signature, hash, tactic steps | `/formal-verifications` (no tactic trace) | **empty** |
| Shadow Tomography | qubit count only | none in the Go edge (Python endpoint unserved) | **empty by design** |
| Epistemic Manifold | curvature / Fisher / entropy | none served | **empty by design** |
| AP2 Spend Card | goal, cost, backend, tenant, qasm | campaign proposal | **proposal only**; authorize doomed |
| QEC / magic-state / QAOA / DMRG | — | `/api/qec/runs`, job `result_json` | **absent** |
| Measured receipt summary | — | `campaign.measurement`, `result_receipts`, `/api/jobs` | **absent** |

## Resolution

| ID | Status | Landed evidence |
|---|---|---|
| G-01 | **Fixed** | Gallery card is read-only; `Review at Action Gate` routes to the gate; missing cost/program/tenant/session names the blocker. `CryptographicMandateCardWidget` signing mode exists only for manual dispatch (Q-68). |
| G-02 | **Fixed** | Sliders drive a local CASSCF preview with copy + reset and explicit "no run submitted" copy; no persistence claim. |
| G-03 | **Fixed** | Measured claim + signed receipt, per-job rows, QEC evidence, circuit, and formal receipts render from the ledger; headline no longer promises what the surface lacks. |
| G-04 | **Fixed** | `MeasuredOutputsList` shares the per-job summarizer; QEC kinds added; claim card binds job + receipt. |
| G-05 | **Fixed** | `/formal-verifications` feeds a receipt-only Lean 4 mode; tactic ladder renders only when a trace is actually supplied. |
| G-06 | **Fixed** | Recorded `ansatz_qasm`/`circuit_qasm` renders as "Compiled Quantum Circuit (OpenQASM)" with QASM-derived T-count; QIR labelled only when served. |
| G-07 | **Deferred by decision** | Q-65: no production shadow/manifold route; empty states carry CTAs to the Experiment Lab and manifold surface. |
| G-08 | **Fixed** | QEC widget over `/api/qec/runs`; measured rows now cover `qec_*`, QAOA, DMRG, quench, and conjecture through the shared summarizer. |
| G-09 | **Fixed** | Every empty card carries a concrete next action (Results Studio, QEC Frontier, Tribunal, Experiment Lab, Manifold, gate). |
| G-10 | **Fixed** | `?widget=` round-trips through `shell-params`; the view is controlled by the shell, restored on load/back-forward, and scrolls to top on change. |
| G-11 | **Fixed** | One name: "Preview Gallery"; "Surface 9"/"Agent-to-User" removed from the UI. |
| G-12 | **Fixed** | `role="group"` + `aria-pressed` on the gallery and on the shell sub-toggles; provenance gains a `recorded` kind with a keyboard/touch tooltip and detail string. |
| G-13 | **Mostly fixed** | 6 raw button sites → `Button` (baseline 365→362); `text-[12px]` replaced with `text-caption` across the gallery; gradient action replaced by a semantic button. Remaining raw range inputs are the platform's form primitive. |
| G-14 | **Fixed (heading)** | 390×844 header 478→238 px; filters one scrollable row; claim heading at 514 px, FAB no longer overlaps it. FAB-over-body mid-scroll is a platform-wide fixed control (documented residual). |
| G-15 | **Fixed** | New Lean 4/claim/QEC/circuit/studio tests, gallery in `e2e/a11y.spec.ts` and `console.spec.ts`; 57 Node files / 320 tests, 111 browser files / 580 tests, E2E 17/17. |
| G-16 | **Fixed** | Hardcoded Lean version/whitelist and the derived ρ claim removed; receipt mode shows recorded axioms only. |
| G-17 | **Decided** | Q-68: manual dispatch keeps its explicit priced signer with the same fail-closed predicates; automatic pulses and the gallery use the gate. |

## Implementation plan

The plan is ordered by dependency: truthfulness first (small, unblocks trust),
then receipt value, then domain coverage, then UX/design-system. Each
milestone is independently shippable and testable.

### M0 — Truthfulness and governance (P0, ~1–1.5 days)

1. **Make the gallery read-only for spend.** Replace the in-gallery signing
   card with a proposal summary plus a **"Review at Action Gate"** action that
   routes to the existing gate; or, if signing stays, hard-disable it behind
   the same predicates `authorizeSpend` uses (`cost > 0`, non-empty program,
   tenant bound) and state the failing predicate. Recommended: read-only
   (decide in Q-62).
2. **Fix the slider promise.** Either wire `onActiveSpaceChange` to a real
   proposal-edit preview (clearly non-persistent, with a "reset" and a "this is
   a preview, not a run" note) or render the counts read-only. No control may
   claim an update that nothing consumes.
3. **Retitle the surface** (one user-facing name; drop "Surface 9" and
   "Agent-to-User") and reword the header until G-03 is fixed, e.g. "Widget
   catalog — proposal-backed surfaces; measured receipts appear where the
   ledger has them."

Files: `GenerativeUIStudio.tsx`, `CryptographicMandateCardWidget.tsx`,
`MolecularActiveSpaceWidget.tsx`; tests: mandate gate matrix (`$0`, missing
program, missing tenant, valid), slider disclosure, header copy.
Acceptance: for the flagship campaign no enabled control can be a no-op; the
spend card either routes to the gate or explains exactly why it is disabled.

### M1 — Receipt-backed minimum (P1, ~3–4 days)

1. Add a compact **"Measured claim"** card: energy, exact anchor, Δ, CI, job
   id, receipt hash/signature, and a link to the ledger/Flight Recorder.
   Source: `campaign.measurement`, `classical_anchor`, `notebook`,
   `result_receipts`.
2. Reuse **`MeasuredOutputs`** (or extract its summarizers into a shared
   module) so every campaign domain has a measured row; add the six `qec_*`
   summarizers and make the component's empty state actionable.
3. Hydrate the **circuit** widget from the latest completed job's
   `ansatz_qasm`/`circuit_qasm`, labelled "Compiled circuit (OpenQASM)" with
   `proposed`/`measured` provenance; keep "post-QIR" only if a QIR payload is
   actually served (Q-64).
4. Hydrate the **Lean 4** widget from `/formal-verifications` in a
   receipt-only mode: theorem names, axioms, proof hash, verdict, event id,
   link to the receipt; no tactic ladder unless a trace is served.
5. Add a **QEC / magic-state** widget (code `[n,k,d]`, LER + CI, decoder,
   distance proof status, γ) fed by `/api/qec/runs` for multi-domain
   campaigns.

Files: new `src/domain/gallery.ts` (or `useGalleryReceipts`), `MeasuredOutputs`
(shared summarizers + QEC), `QuantumCircuitQIREditorWidget`,
`Lean4GoalTreeInspectorWidget`, new `QecWidget`; tests for each populated and
empty state; contract inventory update only if new routes are added.

Acceptance: the flagship campaign renders at least six receipt-backed
entities and names each job/receipt; no widget claims data it does not have.

### M2 — Domain parity and next actions (P1, ~2 days)

- Add QAOA, DMRG/thermodynamic-limit and conjecture summaries (reuse
  `MeasuredOutputs` rows or a shared `ExperimentReceipt` row component).
- Give each empty state a concrete CTA: "Run a comparator verification"
  (Tribunal), "Launch a shadow-tomography run" (Experiment Lab, only once a
  route exists), "Open QEC Frontier", "Open Results Studio".
- Decide shadow/manifold data policy (Q-65): either add a Go endpoint or keep
  the honest empty state with a CTA and a link to the design note.

Acceptance: every empty card has a next action; no CTA targets a surface that
cannot act.

### M3 — Navigation and responsive UX (P2, ~1.5–2 days)

- Put the active widget in the shell URL (e.g. `?surface=proofs&tab=gallery&widget=lean4`)
  with back/forward support, and restore it on remount.
- Add a "populated only" toggle and a one-line summary count per filter.
- Mobile: collapse the seven filters into a select or a horizontally
  scrollable single-row strip; reduce header height; reserve bottom padding
  (`pb-24` pattern) so the Inspector FAB never covers content; scroll to top
  when the filter changes.

Acceptance: at 390×844 a widget heading is visible above the fold; no FAB
overlap; a shared link restores the same widget.

### M4 — Design system, accessibility and tests (P2, ~2 days)

- Migrate to `Button`, `Badge`, `EmptyState`, `Field`/range primitives; replace
  `text-[12px]` with the role scale. Do not raise the button/form ratchet
  baselines.
- Give the filter group semantics (`role="tablist"` + `tab`/`aria-selected`,
  or `aria-pressed` on toggle buttons) and apply the same fix to the shell
  `subToggle` so the pattern is consistent.
- Make provenance explanations accessible (`aria-describedby`/visible detail,
  not `title`-only).
- Add a real-browser gallery spec: populated and empty campaigns, filter
  keyboard state, mandate gate matrix, QEC/chemistry receipt rows, mobile
  geometry; add the gallery to the axe audit and to `console.spec.ts` deep
  links (the test plan already names it).

Acceptance: `pnpm test`/`test:browser` green; axe 0 on the gallery at both
viewports; gallery covered by E2E; all ratchets unchanged or improved.

### Risks and constraints

- **Cross-surface duplication:** `MolecularActiveSpaceWidget`,
  `QuantumCircuitQIREditorWidget`, and `ShadowTomographyRadarWidget` are also
  mounted by `WidgetStage` (Arena). Prop changes must be mirrored, and the
  single-friction-point rule must hold in both places.
- **Tenant scoping:** `/api/jobs` and `/api/formal-verifications` are
  session/tenant scoped; hydration must tolerate 401/404 by rendering the
  empty state, never a fabricated one.
- **Contract surface:** client-side joins avoid new routes (preferred for M1);
  any new Go projection needs OpenAPI/contract inventory updates.
- **Honesty bar:** no 3D Mol*/Bloch visuals unless backed by recorded data;
  the missing visuals stay empty states, not sketches.
- **Performance:** one concurrent fetch per data source, deduplicated per
  session, with the existing SSE invalidation; do not poll all six widgets
  independently.

## Decisions (answered 2026-11-29)

| Question | Answer and rationale |
|---|---|
| **Q-62** | **Read-only for spend.** The gallery reports the proposal, the binding completeness, and the recorded gate decision, and routes to the Action Gate. Rationale: the gate's threat argument (single high-stakes friction point for automatic pulses) must not be undercut by a catalog; the card cannot mint a mandate it does not verify in context. |
| **Q-63** | **Client-side join.** `useGalleryReceipts` reads `/api/jobs`, `/formal-verifications`, and `/api/qec/runs` (all session-scoped), refreshes visible tabs every 15 s, and degrades to empty on refusal. Rationale: no new contract surface; the data already exists and the join is deterministic and testable. |
| **Q-64** | **OpenQASM label.** No QIR endpoint exists; the recorded `ansatz_qasm`/`circuit_qasm` is a compiled ansatz, so the widget is titled "Compiled Quantum Circuit (OpenQASM)", derives T-count from gate statements, and keeps a QIR branch for a future served payload. Rationale: never label an input as a post-QIR artifact. |
| **Q-65** | **No invented endpoints.** Shadow tomography and manifold geometry keep honest empty states plus CTAs. The Python `console_api` shadows route remains unserved; adding a Go route without a measured backend would create a display-only fiction. |
| **Q-66** | **Campaign/session scope.** The gallery is a campaign surface; lab-wide receipt lists would cross campaign evidence boundaries and complicate tenant reads. |
| **Q-67** | **One name.** "Preview Gallery" for nav, H2, palette, and ⌘8; internal "Surface 9" removed from the UI and retained only as design history in the wiki. |
| **Q-68** | **Manual dispatch stays explicit.** `QuantumDispatch` is a human-priced form with an arbitrary program, and keeps its in-form AP2 signer with the same fail-closed predicates (`priced && program && tenant && session`). The gallery and automatic pulses use the gate. Unify only if a priced dispatch intent can be handed to the gate without fabricating a campaign. |

## Verification checklist (evidence)

- [x] Flagship + fresh simulator campaign: measured claim, 1 signed receipt (flagship: 16), per-job rows, circuit, formal/QEC where present; every value names its job/receipt.
- [x] No enabled control is a no-op; the spend path has one friction point (gallery read-only, gate route; manual dispatch decided in Q-68).
- [x] `tsc --noEmit`, `eslint`, `pnpm test` (57 files / 320 tests), `pnpm test:browser` (111 files / 580 tests), `next build` green.
- [x] Gallery in `e2e/a11y.spec.ts` (axe 0) and `console.spec.ts` (deep link + populated `VQE PES` row); full E2E **17/17** on the final container.
- [x] Contract/ratchet gates: 247 modeled / 18 client-only / 0 unmodeled, 208 paths / 217 schemas; button 362, form 195, renderer 0, coupling 51, token 0, theme/bundle pass.
- [x] Live geometry: 1440×900 header 172 px; 390×844 header 238 px, claim heading at 514 px, no FAB heading overlap, no horizontal overflow, axe 0.
- [x] No fabricated scientific values; empty states remain truthful when data is absent.
- [x] Live run used a local simulator (`$0.00`), no QPU spend.

## Non-goals

- Rebuilding the A2UI/agent-streamed widget protocol (design intent, not a v1
  defect).
- Adding Mol*/Three.js or Bloch-sphere visuals without recorded geometry.
- Making shadow tomography or manifold geometry look populated.
- Cross-campaign analytics in this surface.

## Reproduction notes

The audit harness was temporary and has been removed; it did not modify
product code. To re-run the core checks:

```bash
# existing surface tests (3 cases)
cd platform/console && pnpm exec vitest run --config vitest.browser.config.ts \
  src/components/surfaces/GenerativeUIStudio.component.test.tsx

# widget tests (5 of 6 widgets)
pnpm exec vitest run --config vitest.browser.config.ts src/components/widgets

# live surface, anonymous (empty campaign state)
pnpm exec playwright test e2e/console.spec.ts --grep "core surfaces"
```

Re-inspecting a populated gallery needs a signed-in lab; the supported path is
the browser-key lab bootstrap used by `e2e/console.spec.ts`. The audited
flagship campaign can be read with the operator bearer from
`/api/sessions/8b4ac43d-0001-4ae2-92c5-b83a66591c88/campaign`; rendering it
through `GenerativeUIStudio` reproduces the seven empty-state paragraphs.

## Related

[[ui-ux-vision]] · [[scientific-agentic-experience-triad]] ·
[[full-system-test-plan]] · [[production-readiness-audit-2026-10-26]] ·
[[observatory-spatial-representation-layer]] · [[agent-ux-control-plane]] ·
[[full-system-audit-2026-10-26]] · [[questions]]
