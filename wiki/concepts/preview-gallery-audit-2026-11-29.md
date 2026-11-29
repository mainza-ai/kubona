---
type: concept
name: Preview Gallery UI audit & implementation plan (2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [audit, console, ui, gallery, a11y, plan, surface-9]
sources: [source-gap-analysis-plan, source-architecture-paper]
status: tracked
---

# Preview Gallery UI audit & implementation plan (2026-11-29)

> **What this page is.** A code-plus-runtime audit of the console's **Preview
> Gallery** surface (`Proofs → Preview Gallery`, `proofsTab='gallery'`,
> component `GenerativeUIStudio`) at `de82c37c` on `develop`, with a
> dependency-ordered implementation plan. It is `tracked`, not `settled`:
> the findings are verified, the fixes are not landed. No product code was
> changed by this audit.

> **Register.** Everything below distinguishes *design intent* (the AX-triad
> Surface 9 specification) from *prototype fact* (what the shipped console
> renders). The component was deliberately rewritten in the 2026-10-26
> honesty pass to show absence instead of illustrative demos; this audit
> measures what that rewrite left behind.

## Verdict

The gallery is **honest but low-yield**. It never fabricates a number, and the
honesty rewrite (no fake Bloch spheres, no illustrative circuits, no reference
speeds) is correct and must be preserved. But on the repository's own flagship
campaign it renders **seven "not recorded" paragraphs and zero measured
receipts**, its only populated interactive surfaces are a proposal editor whose
changes go nowhere and a spend card whose enabled button is guaranteed to be
refused, and four of six widgets have no production data path at all.

| Dimension | Verdict |
|---|---|
| Truthfulness | **Good** — every empty state names what is absent; no template values (verified by fixture render and existing tests). |
| Information yield | **Poor** — flagship campaign: 6/6 widgets empty or proposal-only; 14 recorded experiments (12 kinds) and 16 signed receipts are ignored. |
| Governance | **Broken invariant** — the gallery signs spend mandates outside the single Action Gate and enables the action when `authorizeSpend` will refuse. |
| Interaction | **Partial** — filters work; sliders, downgrade, abort are dead or local-only; no per-widget link. |
| Accessibility | **Automated-clean, semantically incomplete** — axe 0 violations, but the filter group exposes no selected state. |
| Responsive | **Weak** — at 390×844 the header + pills consume 85% of the first viewport, and the Inspector FAB covers the first widget heading. |
| Coverage | **Thin** — 3 surface tests, no Lean 4 widget test, no E2E/a11y entry despite the test plan naming "gallery items". |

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

## Decisions required (filed as open questions)

| Question | Choice |
|---|---|
| **Q-62** | Should the Preview Gallery be read-only for spend (authorization only at the Action Gate), or may it sign with the same fail-closed predicates? |
| **Q-63** | Receipt hydration: client-side join over existing session/job/formal endpoints, or one server-side `/gallery` projection? |
| **Q-64** | Is "post-QIR" a served artifact, or should the circuit widget be renamed to "Compiled circuit (OpenQASM)" until QIR emission exists? |
| **Q-65** | Shadow tomography and manifold geometry: add production endpoints, or keep honest empty states with CTAs? |
| **Q-66** | Is the gallery campaign-scoped only, or should it list recent lab-wide receipts? |
| **Q-67** | Final user-facing name and IA for the surface (nav, H2, palette, shortcut ⌘8). |

## Verification checklist for the plan

- [ ] Flagship campaign: ≥6 receipt-backed entities; every value names its job/receipt.
- [ ] No enabled control is a no-op; the spend path has one friction point.
- [ ] `pnpm exec tsc --noEmit`, `pnpm lint`, `pnpm test`, `pnpm test:browser`, `pnpm build` green.
- [ ] Gallery in `e2e/console.spec.ts` (deep link + populated campaign) and `e2e/a11y.spec.ts`.
- [ ] `scripts/console-contract-inventory.py --check`, `scripts/console-openapi.mjs --check`, button/form/test-renderer ratchets unchanged or improved.
- [ ] axe 0 at 1440×900 and 390×844; keyboard state announced; no horizontal overflow; FAB does not cover content.
- [ ] No fabricated scientific values; empty states remain truthful when data is absent.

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
