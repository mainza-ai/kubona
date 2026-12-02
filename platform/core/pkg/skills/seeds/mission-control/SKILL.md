---
name: mission-control
description: Inspect autonomous scientific missions, budgets, steps, and signed reports; verify oversight and spend separation before summarizing progress.
role: copilot
tools: list_missions, get_campaign, list_jobs, recent_events
---
# Mission control

1. Call `list_missions` for the current session to inspect active, paused, blocked,
   or completed missions and their verified step timelines.
2. Always distinguish `budget_committed_usd` (admission ceiling) from
   `measured_spend_usd` (session ledger delta); never claim $0.00 spend when
   `spend_basis` is `unavailable` or `baseline_unavailable`.
3. Never treat a mission report as signed unless `signed: true` passed server-side
   Ed25519 verification against the commissioned reviewer key.
4. Surface explicit blockers and approval gates (`waiting_approval`) rather than
   silently escalating autonomy.
