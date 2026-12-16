# Contribution Governance — the Tool-Surface Security Boundary

Status: **implemented** (Phase 4 provider-registration SDK and contract tests landed). This document defines the boundary for third-party provider/tool contributions.

## The boundary

- **The MCP tool surface is security-sensitive** (credentials, spend, approvals).
  Contributions to the *core* tool surface follow a stricter bar than
  contributions to *providers* (which are data + an isolated plugin).
- **Providers are data + plugin.** A provider contribution touches
  `kubona/schema/providers/<name>.json` (capability data) and an isolated plugin
  module. It cannot modify gateway, cost-governance, provenance, or auth code.
- **Sandbox-first:** every provider PR must include a sandbox smoke-test result
  (see `kubona.sdk.register_provider(sandbox_test=True)`); real-hardware
  credentials are never part of the repo.
- **Crypto boundary:** provider code must use `kubona.crypto` / the outbound
  egress helpers, never direct primitive imports or ad-hoc crypto. Secrets and
  provider metadata must go through the provider-boundary scrub helpers.

## Review process

1. Contributor runs `register_provider(...)` against their capability JSON +
   plugin; commits the generated schema file + plugin + a passing canary for
   their provider (or a documented "unreachable without credentials" flag).
2. Maintainer review checklist:
   - [ ] schema valid (pydantic), no pricing/TP misinformation
   - [ ] plugin imports cleanly without credentials; fails closed otherwise
   - [ ] no changes outside `schema/providers/` + the plugin module
   - [ ] no direct crypto/primitive imports; crypto-import-lint passes
   - [ ] outbound calls use HTTPS validation, TLS telemetry, air-gap/redaction
         gates and provider metadata scrubbing
   - [ ] canary result recorded in the ledger (kind="canary")
   - [ ] license of any vendored SDK is OSI-approved (open-source-first rule)
3. Merge requires the correctness-regression harness green on the canary tier
   and the normal CI gates (`test:boundary`).
4. Unlisted third-party providers remain catalogued capability rows that fail
   closed with an actionable refusal until their adapter passes this process.

## Extensibility validation (Phase-4 gate)

The provider-registration SDK (`platform/kubona/sdk/register.py` +
`conformance.py`) proves that onboarding is a data + isolated plugin change,
not a core rewrite. The first third-party provider merge remains gated on the
same checklist; until then only reviewed built-in adapters are dispatch-ready.
