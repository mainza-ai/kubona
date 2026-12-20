# Kubona Observatory Console

Sovereign discovery console: icon dock, living arena, native co-pilot. Next.js 16 + React 19 + Tailwind v4 + vitest.

## Run it (local test stack)

The console was built against the **Go core** — not the Python bridge (different shapes: SSE events, `session_id` fields).

```bash
# 1. Backend — Go orchestrator on :8080
go build -o /tmp/kubonad ./cmd/kubonad   # from platform/core
/tmp/kubonad -port 8080

# 2. Frontend — from this directory (dev token required: the bridge/core
#    fail closed without `Authorization: Bearer`; unset in production)
NEXT_PUBLIC_KUBONA_CONSOLE_TOKEN=dev-token pnpm dev --port 3000
# Optional: exercise the versioned alias (server keeps /api live).
# NEXT_PUBLIC_KUBONA_API_VERSION=1
```

Open http://localhost:3000. Optional: a local LLM (platform-aware oMLX `:8787` / Ollama `:11434` / Strata `:47831` / LM Studio `:1234`, depending on configured model/env) powers chat/tribunal replies.

## Gates

```bash
pnpm run build   # production build (required green; bundle budgets checked by CI)
pnpm test        # vitest suite (Node; excludes *.component.test.tsx)
pnpm test:browser # component tests in real Chromium; once per machine:
                 #   pnpm exec playwright install chromium
pnpm test:coverage # combined Node + browser coverage floors
pnpm lint        # eslint, zero warnings
pnpm exec tsc --noEmit
```

## Test it

Ten adopted co-pilot scenarios (local simulation only, $0.00, no QPU):
[`wiki/concepts/local-simulation-test-scenarios.md`](../../wiki/concepts/local-simulation-test-scenarios.md).
Golden rule: if the Action Gate appears during testing, deny it or leave it pending.

## Runtime skills & decision evals

- **Settings → Runtime skills** shows the body-free skill catalogue and every
  rejected `SKILL.md` fault. User skills live in `~/.kubona/skills/`.
- `GET /api/skills` is the same catalogue (names/descriptions only); the
  copilot reads a body through the tool-gated `load_skill` rail, optionally
  scoped to a section heading.
- `kubonad eval-llm --role copilot --predictions recorded.json` scores
  sha-pinned decision fixtures with Brier/ECE; the bounded live path
  `kubonad eval-llm --role copilot --live --provider <provider> --model <model>
  --db <kubona.db>` calls only the scored fixtures (<=10 calls, explicit
  provider/model/token cap) and stores the measured report.
  `GET /api/evals/llm` and the model picker show
  `evaluated`/`unevaluated`/`stale`; on a fresh install `POST /api/llm/route`
  returns typed `409 needs_evaluation` with remediation and the onboarding
  checklist shows `llm_eval` warn until that eval is recorded.
- Local LLM discovery returns per-probe `http_status`/`reason` diagnostics;
  the scan panel shows failed probe reasons (e.g. host-header 403 bad-host)
  instead of an unexplained empty server list.

## Layout

- `src/app/page.tsx` — shell (dock + stage + co-pilot wiring, sessions, gate state)
- `src/components/sovereign/` — Dock, ArenaHud, SwarmUniverse, ProofDagView, ActionGate, WidgetStage (+ tests)
- `src/components/CopilotDrawer.tsx` — chat/tribunal logic in co-pilot skin
- `src/components/surfaces/` — prior instruments (recorder, manifold, fleet, proofs, mesh…)
- `src/lib/api.ts` — backend client (session cookie; `NEXT_PUBLIC_KUBONA_CONSOLE_TOKEN` is dev-only and refused in production builds)
- `src/lib/crypto/` — browser crypto facade (non-extractable WebCrypto Ed25519 + ML-DSA-65 where available, recovery v2, signature envelopes)
- `src/lib/readinessApi.ts` / `readinessContracts.ts` — lazily loaded readiness/crypto-audit/onboarding API helpers and schemas
