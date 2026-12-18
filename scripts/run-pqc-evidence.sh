#!/usr/bin/env bash
# Capture reproducible PQC + deployment evidence logs for a live-browser run.
# Usage: scripts/run-pqc-evidence.sh --out /abs/or/repo/relative/logs/pqc
# Zero QPU/cloud spend; all commands are local tests/checks/read-only probes.
set -u
OUT=""
while [ $# -gt 0 ]; do
  case "$1" in
    --out) OUT="${2:-}"; shift 2 ;;
    *) echo "unknown arg: $1" >&2; exit 2 ;;
  esac
done
if [ -z "$OUT" ]; then echo "usage: $0 --out DIR" >&2; exit 2; fi
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
if [ "${OUT#/}" = "$OUT" ]; then OUT="$ROOT/$OUT"; fi
mkdir -p "$OUT"
FAIL=0
run_log() {
  local name="$1"; shift
  local log="$OUT/$name.log"
  {
    echo "# captured_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "# cwd=$PWD"
    printf '# cmd='; printf '%q ' "$@"; echo
    "$@" 2>&1
    local ec=$?
    printf '\n# exit=%s\n' "$ec"
  } >"$log" 2>&1
  # capture the actual command exit from the terminating sentinel line
  local ec
  ec=$(tail -1 "$log" | sed 's/^# exit=//')
  if [ "$ec" != "0" ]; then FAIL=1; echo "FAIL $name exit=$ec"; else echo "PASS $name"; fi
}
cd "$ROOT" || exit 1

run_log crypto_facade_python bash -lc "cd '$ROOT/platform' && .venv/bin/python -m pytest tests/test_crypto_facade.py tests/test_crypto_kat.py tests/test_crypto_audit_agent.py tests/test_hybrid_transport.py tests/test_mandate_crypto.py tests/test_delegation_crypto.py tests/test_gateway_tls.py tests/test_outbound_tls.py tests/test_provider_tls_probe.py tests/test_security_hardening.py tests/test_http_transport.py tests/test_auth_hardening.py tests/test_oauth_mldsa.py tests/test_gateway_auth.py tests/test_gateway_approval.py tests/test_event_taxonomy.py tests/test_audit_export.py -q"
run_log crypto_oauth_auth_python bash -lc "cd '$ROOT/platform' && .venv/bin/python -m pytest tests/test_oauth_jose.py tests/test_grants_dual.py tests/test_phase1_authz.py tests/test_phase2_grants.py tests/test_keyring_signing.py tests/test_secrets_bao.py tests/test_provider_boundary.py tests/test_provider_leases.py tests/test_audit.py tests/test_control_tenants.py tests/test_doctor_backups.py bridge/test_quantum_rpc.py -q"
run_log crypto_go bash -lc "cd '$ROOT/platform/core' && go test ./pkg/crypto ./pkg/mandates ./pkg/ledger ./pkg/tenants ./pkg/grants ./pkg/witness ./pkg/archivalsign ./pkg/verify ./pkg/cost ./pkg/secret ./pkg/keysource -count=1"
run_log crypto_console bash -lc "cd '$ROOT/platform/console' && pnpm exec vitest run src/lib/crypto src/lib/adminAction.test.ts src/lib/mandates.test.ts src/lib/securityHeaders.test.ts src/lib/recovery.test.ts src/lib/custody.test.ts"
run_log crypto_bench bash -lc "cd '$ROOT' && platform/.venv/bin/python scripts/crypto-bench.py --runs 3 --out '$OUT/crypto-bench.json'"
run_log crypto_import_lint platform/.venv/bin/python scripts/crypto-import-lint.py --strict
run_log crypto_policy_pack platform/.venv/bin/python scripts/crypto-policy-pack.py --check
run_log cbom_generate_check platform/.venv/bin/python scripts/cbom/generate_cbom.py --check
run_log cbom_validate platform/.venv/bin/python scripts/cbom/validate_cbom.py
run_log crypto_audit_cli platform/.venv/bin/python scripts/crypto-audit-agent.py --path platform/kubona/crypto --out "$OUT/crypto-audit-report.json" --markdown "$OUT/crypto-audit-report.md"
run_log tls_negotiation bash scripts/pqc-tls-negotiation-check.sh
run_log deployment_preflight docker exec kubona-prod-kubonad-1 kubonad preflight
run_log deployment_health bash -lc "curl -fsS --max-time 5 http://127.0.0.1:8080/api/health && echo && curl -fsS --max-time 5 http://127.0.0.1:8080/api/crypto/policy"
run_log deployment_containers bash -lc "docker ps --format '{{.Names}}\t{{.Status}}\t{{.Image}}' | grep '^kubona-prod-' | sort"
run_log deployment_freshness bash scripts/deploy-freshness.sh
run_log deployment_local_check bash scripts/local-deployment-check.sh --allow-multi-lab
run_log compose_config bash -lc "docker compose --env-file .env -f platform/docker/compose.prod.yml --profile backup config -q && echo compose_config_ok"

if [ "$FAIL" != "0" ]; then
  echo "run-pqc-evidence: one or more checks failed; inspect $OUT/*.log" >&2
  exit 1
fi
echo "run-pqc-evidence: all checks passed; logs in $OUT"
