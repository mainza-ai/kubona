---
type: concept
tags: [frontier, deferred-work, lean, scope, references]
date: 2026-12-13
updated: 2026-12-13
status: adopted
sources: [source-architecture-paper, source-frontier-repo-audit-2026]
---

# Frontier decisions: deferred register, external currency, scope, references

> Decision date: 2026-12-13. These close the remaining operator-gated Wave-I
> decision items (I-13…I-16). Each is a refusal or a scheduling choice, not a
> missing implementation.

## I-13 — Deferred-program register

The wiki's deferred batch is reconciled as follows; the rest stay retired
until a trigger is met.

| Program | Disposition | Trigger / condition |
|---|---|---|
| IdP / external SSO | keep-conditional | a multi-tenant deployment with an external identity provider |
| pgvector sidecar | keep-conditional | a memory experiment that needs vector search (Q-34) |
| sharding / federation | keep-conditional | a second live daemon with shared tenants |
| LLVM lowering | retire | no caller; QIR rail covers the need |
| KEMTLS | track | post-quantum transport work; no product surface |
| CKT | retire | no caller |
| GQE transformer | keep-conditional | a measured training corpus large enough to train it |
| Bemba/Typst | keep-conditional | a Bemba corpus or a Typst publication request |
| multi-geometry | keep-conditional | a molecule outside the supported set |
| loop load/chaos, cgroup kill | track | performance/ops program |
| peercred auth | track | a non-Docker host transport |
| workspace-files v2, bundle export | keep-conditional | a real user request |
| sidecar rotation | keep-conditional | a second broker sidecar |
| S8c hub | track | a hub deployment |
| P1-4 consolidation | keep-conditional | measured memory pressure |

## I-14 — External dependency currency

- `submodules/math` remains an **untracked, stale** read mirror (upstream is
  newer). It is never committed; the Lean corpus used by the comparator is
  the pinned release tarball/image, not this submodule.
- Lean **4.34.1 is the default**. `kubona-lean:4.36.0` is an opt-in image with
  a verified five-kernel proof replay; the default switches only after the
  `openai/math` corpus and `OAI.*` build are green on 4.36 (see
  [[lean-4-36-migration-audit-2026-11-29]]).

## I-15 — Scope declaration

The ML self-reliance R-series, mission-mode M-series, and research-frontier
programs are **in scope** for the production-completion program; each has
explicit checklist items and acceptance tests. Anything not listed in
`wiki/questions.md` or the plan is out of scope until added there.

## I-16 — Frontier-reference refresh

At each Wave-I item start the reference is re-checked against Lacuna. The
2026-12-13 pass confirmed:
- *Fully Parallelized BP Decoding for Quantum LDPC Codes Can Outperform
  BP-OSD* (2025, arXiv 2507.00254) is the current comparator for I-05.
- Mid-circuit-measurement mitigation remains the reference for D-08; the
  landed decomposition is exact unitary QPD, so it needs no measurement
  channel.
- No newer reference displaces the benchmark, QIR, or MLIP items marked as
  catalogue/conditional.
