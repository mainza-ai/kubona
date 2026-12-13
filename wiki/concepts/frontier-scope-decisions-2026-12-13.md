---
type: concept
tags: [frontier, providers, payments, qir, decisions]
date: 2026-12-13
updated: 2026-12-13
status: adopted
sources: [source-architecture-paper, source-frontier-repo-audit-2026]
---

# Frontier scope decisions (I-01, I-08, I-12)

> Decision date: 2026-12-13. These close the operator-gated Wave-I items that
> are **refusals by design**, not missing engineering. The platform keeps the
> honest catalogue and fails closed instead of shipping a half-wired rail.

## I-01 — No second quantum provider

Decision: **none for now**. IBM remains the only vendor-reachable provider.
Every other vendor row stays `catalog_not_wired` in the fleet projection and
its console label says "Catalog / Not Wired". No provider is added, and no
caller may infer availability from the catalogue.

Rationale: the provider-capability schema already distinguishes catalogue
from dispatch ([provider-capability-schema]); wiring a second vendor without a
paid-evidence and settlement path would repeat the quantum-washing failure
the audit rejected. Revisit only with an operator budget and a settlement
plan.

## I-08 — `ifc-core` stays retired

Decision: **retire** the Rust `ifc-core` crate as a shipping dependency. The
Go `pkg/ifc` lattice is the single integrity implementation used by the agent
engine; the Rust crate remains source material, not a bound library.

Rationale: two IFC implementations would fork the conformance vectors and the
taint semantics. One implementation with tests is the constraint.

## I-12 — x402 payments stay disabled

Decision: **leave x402 disabled**. The A2A rail is opt-in and refuses
settlement without a real verifier; the console never offers a paid x402
action. Activation needs staffing, a chain, and a settlement contract — an
operator decision recorded here, not a code gap.

## Consequences

- `/api/quantum/backends` and `/api/fleet` remain the source of truth for
  "wired vs catalogue".
- No route advertises x402 as available; the A2A card keeps the capability
  behind its disabled default.
- `ifc-core` is not built into the bridge; `pkg/ifc` carries the labels.
