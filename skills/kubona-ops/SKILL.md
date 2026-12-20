---
name: kubona-ops
description: Operate, inspect, and troubleshoot a local-private Kubona deployment (Docker Compose, kubona.run doctor, SQLite/JSONL ledger forensics, sleeping loop settlement, backups, and error-catalog recovery).
---

# kubona-ops: Local-Private Stack & Forensics

Version 2026-12-20. Use this skill when checking stack health, diagnosing
failed jobs or blocked deletes, inspecting the SQLite/JSONL ledgers, or
running backup/restore procedures.

## Stack Health & Preflight
```sh
# 1. Local Python runtime & ledger sanity
platform/.venv/bin/python -m kubona.run doctor

# 2. Live production Compose stack (loopback-only: :8080, :3000, :8123)
curl -sf http://127.0.0.1:8080/health && echo
curl -sf http://127.0.0.1:8080/api/ready && echo
curl -sf http://127.0.0.1:8123/health && echo
```

`/health` on :8123 includes non-secret `service_token` expiry/status when the
managed production MCP service token is configured (no token material).
`kubona.run doctor` probes the configured local LLM engine's `/v1/models`
endpoint (using the loopback Host alias for `host.docker.internal`) and reports
per-probe HTTP status/reason; a dead local engine is a warning and cloud
fallback still requires `KUBONA_LLM_CLOUD=1`. For fresh installs, the onboarding
`llm_eval` item and `POST /api/llm/route` report `needs_evaluation` until a
bounded eval is recorded; run `kubonad eval-llm --role copilot --live
--provider <provider> --model <model> --db <kubona.db>` or supply a recorded
prediction file.

## Ledger Forensics (Tail First, Never `cat`)
- **Python rail (last 20 records):**
  ```sh
  tail -n 20 ~/.kubona/ledger.jsonl | jq -c '{kind, record_id, label}'
  ```
- **Go SQLite rail (event distribution):**
  ```sh
  sqlite3 ~/.kubona/kubona.db "SELECT event_type, COUNT(*) FROM ledger_events GROUP BY 1 ORDER BY 2 DESC LIMIT 10;"
  ```
- **QEC evidence by session (authoritative runs, tail first):**
  ```sh
  sqlite3 ~/.kubona/kubona.db "SELECT run_id, code_family, schedule_id, p_physical, logical_error_rate, scientific_outcome FROM qec_runs ORDER BY created_at DESC LIMIT 10;"
  ```
- **Job state by ID:**
  ```sh
  sqlite3 ~/.kubona/kubona.db "SELECT id, status, reserved_tenant, reserved_amount FROM jobs WHERE id='<job_id>';"
  ```
- **Tribunal transcript (`authored=0` is template fallback, never evidence):**
  ```sh
  sqlite3 ~/.kubona/kubona.db "SELECT payload FROM ledger_events WHERE session_id='<sid>' AND event_type='tribunal_turn' ORDER BY id;" | jq -c '{turn_index, role, verdict}'
  ```

## High-Frequency Failure Recovery Playbook
Always consult `kubona://contracts/error-catalog` (`platform/contracts/error-catalog.csv`)
for the full closed vocabulary. Common incidents:

| Error Code | HTTP | Retryable? | Action |
|---|---|---|---|
| `delete_blocked` | 409 | No | Check `list_loops` / `GET /api/autoresearch/loops` for `running`, `paused`, or restart-orphan `sleeping` loops. Stop them (`POST /api/autoresearch/loops/{id}/stop` or `kill_loop`), then retry delete. |
| `publication_evidence_present` | 409 | No | Export manuscripts first (`kubonad manuscript-export`), then pass `?acknowledge_publication_loss=1`. |
| `request_conflict` | 409 | No | Same `request_id` was sent with a different payload. Mint a fresh `request_id`; never retry the same ID. |
| `request_in_progress` | 409 | Yes | Poll the same `request_id` until settled. |
| `revision_conflict` / `precondition_required` | 409 / 428 | No | Re-read the record and send the current `expected_revision`. |
| `bridge_unavailable` | 502 | Yes | Check `bridge` container health and `unix:///run/kubona/bridge.sock`; sim-only paths stay open. |
| `storage_blocked` | 503 | Yes | Free disk space above the resume threshold; reads stay available. |
| `agentic_disabled` / `agentic_locked` | 403 / 409 | No | Operator must toggle Auto Agent on or clear the halt lock in the console. |
| `external_worker` | 501 | No | The research op needs the Python worker (`python -m kubona.research …`); start it or pick a Go-side op. |
| `comparator_unconfigured` | 503 | No | Set `KUBONA_COMPARATOR_PUBKEY_HEX`; never attest a proof without the pinned comparator. |
| `prior_negative_exists` | 409 | No | Read the negative-result registry and revise or acknowledge; do not rerun the same setup blind. |
| `needs_evaluation` | 409 | No | Run a bounded decision eval (`kubonad eval-llm --role copilot --live ...`) for the role/provider/model before `POST /api/llm/route` routing. |

## Runtime Skills (in-app copilot)
- `GET /api/skills` is the body-free catalogue; bodies load only through the
  tool-gated `load_skill`, so a catalogue read never floods context.
- Operator writes: `POST /api/skills` installs one validated `SKILL.md`
  (`{name, content}`), `PUT /api/skills/{name}` enables/disables it, and
  `DELETE /api/skills/{name}` removes a user skill. Seed skills cannot be
  removed; a malformed skill fails closed at load.
- Skills live under the server state directory (`KUBONA_SKILLS_DIR` /
  user dir); inspect through the API, never by rewriting seed files.

## Missions & Air-Gapped Spools
- Mission documents live under `KUBONA_STATE_DIR/missions/*.json` but are
  owned by the server: read them through
  `GET /api/sessions/{sessionId}/missions`, never by editing files.
- An air-gapped Python spool is anchored with
  `POST /api/qec/spool/ingest` after its hash-chain verifies; a broken chain
  refuses and must be re-exported, never patched.

## Backup & Restore
- Pre-migration snapshots are taken automatically before ledger schema bumps.
- Restore and verify via `kubonad restore` (see `docs/local-deployment.md`).
- Never edit `raw/` or mutate `~/.kubona/kubona.db` directly; use API/CLI rails so hash chains remain intact.
