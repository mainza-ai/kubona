---
type: concept
name: Kubona ultimate enhancement plan (2026-12-04)
date: 2026-12-04
updated: 2026-12-06
tags: [kubona, audit, mission, discovery, publication, trust, ui, plan, althea]
sources: [source-architecture-paper, source-frontier-repo-audit-2026, source-autonomous-science-frontier-2026]
status: tracked
---

# Kubona ultimate enhancement plan (2026-12-04)

A fresh audit of `develop` at `c3a95a84` (Althea, 2026-12-04) changes the
priority order. Kubona's provenance machinery is strong, but **several of its
strongest trust signals can be set by the client**, so they look stronger than
they are. The copilot cannot run the lifecycle, and the statistical/novelty
loop is still open. The plan is therefore trust first, then reliability, then
statistical integrity, then the closed loop, then a real target, then the
interface and publication.

Operational report:
[`docs/kubona-ultimate-enhancement-plan-2026-12-04.md`](../../docs/kubona-ultimate-enhancement-plan-2026-12-04.md).
Checklist:
[`docs/kubona-ultimate-plan-checklist-2026-12-04.md`](../../docs/kubona-ultimate-plan-checklist-2026-12-04.md).
Inventory: [`docs/kubona-function-inventory-2026-12-03.md`](../../docs/kubona-function-inventory-2026-12-03.md).

## The verdict

- **Real:** exact QEC distance by MILP, Stim/sinter LERs, classical anchors,
  numeric/citation verification, Ed25519 ledger, RO-Crate/PROV/CRediT, the
  generated/accessible token system.
- **Not real enough:** a client can save a mission `completed` with arbitrary
  spend; the server signs client-written report content and labels it
  `measured`; the console shows "Ed25519 verified" from a boolean; Python QEC
  Gate 7 trusts the claim's own key; the deposit **bundle** GET bypasses the
  gates; blackboard outcomes are hard-coded and a missing LER becomes `0.0`.
- **Absent:** copilot lifecycle tools, a paper mission, prereg/ protocol diff,
  FDR accounting, a novelty certificate, a forced baseline, EIG selection,
  belief states with rivals, review→experiments, taste audit, venue tooling.
- **UI:** strong token/contrast/motion base, but hard-coded provenance,
  unknown-as-healthy, FCI labelled MEASURED, α vs α², one root ErrorBoundary,
  dead mission SSE, 769 one-off sizes, no visual-regression tests.

A signed PDF is provenance, not correctness. Do not build discovery features on
signals a client can set.

## Verified defects (file:line)

| # | Defect | Evidence |
|---|---|---|
| T1 | Server signs client-written mission report | `missions.go:1030,1058-1060` |
| T2 | Mission status/spend client-settable | `missions.go:618-686` |
| T3 | "Ed25519 verified" unverified in browser | `MissionControlPanel.tsx:350-352` |
| T4 | Mission steps have no autonomy/approval gate | `mission_jobs.go:185` (no gate in mission files) |
| T5 | One approved plan authorises arbitrary steps | `discovery_protocol.go:420-427,462` |
| T6 | Autonomy policy fails open | `autonomy.go:377-386` |
| T7 | QEC Gate 7 trusts the claim's own key | `claims.py:359-365` |
| T8 | Gate 4 baseline is caller-supplied | `claims.py:94-96,247-262` |
| T9 | Blackboard outcomes hard-coded; missing LER → 0 | `blackboard.go:362,400-401` |
| T10 | Deposit bundle bypasses gates | `manuscript_archives.go:245-261` |
| T11 | QEC provenance mostly empty | `jobs.go:1439-1469` |
| T12 | Mission SSE named events vs `onmessage` | `missions.go:738`; `MissionControlPanel.tsx:94` |
| T13 | Resume never reads checkpoint; clone not terminal-only | `missions.go:1158-1162`; no reader |
| T14 | Fixed H2 target in autoresearch | `harness.go:193-199,923` |
| T15 | Novelty/sampler/anchor residuals | `hypotheses.go:219`; `sampler.py:90` vs `server.py:1599`; `campaign_synth.go:365` |

## The plan

| Phase | Goal | First gate |
|---|---|---|
| **P0 Trust** | Only the server sets status/spend/report; sign only computed content; pin Gate 7 keys; derive outcomes; gate the bundle; fill provenance | A client POST `completed` is 403; a random QEC key fails; a missing LER is unknown |
| **P1 Lifecycle** | Mission/paper lifecycle tools, SSE, checkpoints, step reconciliation, tests | A copilot runs a paper mission end-to-end under HTTP gates |
| **P2 Statistics** | Pre-registration, protocol diff, alpha wealth/FDR, baseline reproduction, novelty certificate | A confirmatory claim has all four |
| **P3 Closed loop** | EIG experiments over rivals, belief state, contradiction→experiment, review→tasks, taste audit, frontier map | Every experiment names the rival it discriminates |
| **P4 Real target** | Parameterized harness, QEC co-design, external benchmarks | One certified co-design vs surface baseline |
| **P5 Interface** | Truthfulness first, then scientific-state tokens, provenance-first evidence, quantile dotplots, robustness panel, Discovery Observatory, mobile check-in | No fake provenance; axe 0; visual regression per surface |
| **P6 Publication** | Venue profiles, claim–evidence matrix, calibrated review, rebuttal, submission, post-publication | A venue-ready package with a signed artifact |
| **P7 Safety/ops** | Dual-use at publication, oversight capacity, replay, retraction, injection, backups | Every published claim replays without an LLM |

## UI direction

**Provenance-first scientific instrument.** Keep the calm graphite/neutral base,
Geist + JetBrains Mono, and generated tokens. Add scientific-state tokens
(measured/estimated/modelled/catalog/unverified/contested/reproduced), a
provenance-first evidence view, uncertainty as a first-class visual (quantile
dotplots, gradient intervals), a robustness panel (decoder × noise × seed), a
data-bound Discovery Observatory, and a paper-theater publication surface.
Remove emoji avatars, traffic lights, glow orbs, cockpit copy, hard-coded
provenance, and unknown-as-healthy. Bind or retire the Orbital view.

## Operator decisions

1. **"Published":** arXiv/Zenodo/workshop vs peer-reviewed venue.
2. **Claim autonomy:** human sign-off at problem selection, novelty, final
   claim (recommended) vs autonomous with auto-retraction.
3. **Compute/LLM budget:** circuit-level LER near 10⁻⁶ needs ~10⁸ samples/point.
4. **First frontier:** QEC co-design under hardware constraints vs another
   domain.

## Evidence limits

Althea's 1 GB sandbox could not run the full suites (48/49 Go packages, filtered
`pkg/api`, 69 Python tests passed; full suites OOM). Our larger host and CI run
the full gates green at the same commit. Her UI report is code-only and her
screenshots are fixture-based; our 16 live screenshots complement but do not
replace a rendered audit of every state.

> ⚑ Implementation update (2026-12-06, `develop`, Waves 0A–7, `\$0.00` QPU spend):
> All P0–P7 core waves landed on `develop` with automated regression tests and zero
> QPU spend: Wave 0A–0B P0 trust gates (`60cd70d2`, schema 24), Wave 1 copilot
> lifecycle tools + SSE `Last-Event-ID` + checkpoints + `domain: paper` + FIDES IFC
> (`736549ff`), Wave 2 UI truthfulness + scientific-state tokens + per-surface
> `ErrorBoundary` + `format-science.ts` (`17cbeaff`), Wave 3 P2 statistical rigor
> (`pkg/stats`, schema 25, `e2212bde`), Wave 4 P3 closed-loop EIG + beliefs +
> PremiseCheck + taste audit + Pareto frontier (`pkg/discovery`, `d44f016c`), Wave 5
> P4 parameterized autoresearch + BP+ decoder DSL/MAP-Elites/certified qLDPC +
> external benchmark suite (`ddc99ac8`), Wave 6 P5 `QuantileDotplot`,
> `RobustnessMatrix`, `DiscoveryObservatory`, and multi-viewport WCAG 2.1 AA guard
> (`4c412338`), and Wave 7 P6/P7 Paperena decoupled validity/value review, venue
> profiles, rebuttals, `DEHARM-SCORE` decomposed dual-use, quiet-oversight
> persistence guards, and deterministic zero-LLM offline replay verification.
> Live external arXiv/Zenodo submission and editorial serif typography polish remain
> explicit follow-ups in the checklist.
