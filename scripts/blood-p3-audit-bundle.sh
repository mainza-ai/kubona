#!/usr/bin/env bash
# Kubona Blood P3 Third-Party Audit Readiness Evidence Bundle (REM-09).
#
# Executes every deterministic, fail-closed cryptographic, formal verification,
# route parity, differential fuzzing, cdylib, and concurrency gate and writes a
# machine-readable JSON audit receipt ready for independent P3 security review.
#
# Usage:
#   ./scripts/blood-p3-audit-bundle.sh [--out <receipt.json>] [--with-upstream-wycheproof <blood-repo-dir>]
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BLOOD="$("${ROOT}/scripts/install-blood.sh" --print-bin)"
OUT_JSON=""
BLOOD_REPO_DIR=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --out)
      OUT_JSON="$2"
      shift 2
      ;;
    --with-upstream-wycheproof)
      BLOOD_REPO_DIR="$2"
      shift 2
      ;;
    -h|--help)
      echo "Usage: $0 [--out <receipt.json>] [--with-upstream-wycheproof <blood-repo-dir>]"
      exit 0
      ;;
    *)
      echo "blood-p3-audit-bundle: unknown arg: $1" >&2
      exit 2
      ;;
  esac
done

echo "=== [P3 1/6] Cryptographic policy, CBOM 1.7, AWS-LC PQC + RFC 8032/9964 + FIPS 203/204/205 ==="
"${ROOT}/scripts/blood-crypto-audit.sh"

echo "=== [P3 2/6] 233/233 (100%) Native Go Route Pattern Parity Gate ==="
python3 "${ROOT}/scripts/blood-route-parity.py" --strict

echo "=== [P3 3/6] Formal SMT Proofs (4) & SimFs Power-Loss Crash Durability (kubona-verify) ==="
(cd "${ROOT}/platform/blood" && "${BLOOD}" test kubona-verify)

echo "=== [P3 4/6] Differential QIR Fuzz (100 circuits + 10k-gate stress) & BioAlign Real-Crystal Parity ==="
"${ROOT}/platform/.venv/bin/python" "${ROOT}/scripts/blood-core-bench.py"

echo "=== [P3 5/6] Native cdylib ctypes Parity & 1,024-Stream Concurrent SSE + Rate-Limiter Gate ==="
"${ROOT}/platform/.venv/bin/python" "${ROOT}/scripts/blood-cdylib-check.py"
"${ROOT}/platform/.venv/bin/python" "${ROOT}/scripts/blood-sse-load-bench.py"

WYCHEPROOF_STATUS="not_requested"
WYCHEPROOF_PASSED=0
if [ -n "${BLOOD_REPO_DIR}" ]; then
  echo "=== [P3 6/6] Upstream Blood C2SP/Wycheproof 53-Suite Vector Harness ==="
  WWORK="$(mktemp -d)"
  trap 'rm -rf "${WWORK}"' EXIT
  mkdir -p "${WWORK}/pkg" "${WWORK}/tools"
  cp -R "${BLOOD_REPO_DIR}/std" "${WWORK}/std"
  cp -R "${BLOOD_REPO_DIR}/pkg/verify" "${WWORK}/pkg/verify"
  cp -R "${BLOOD_REPO_DIR}/pkg/tls" "${WWORK}/pkg/tls"
  cp -R "${BLOOD_REPO_DIR}/tools/wycheproof" "${WWORK}/tools/wycheproof"
  printf 'Workspace { members: ["std", "pkg/verify", "pkg/tls", "tools/wycheproof"] }\n' > "${WWORK}/workspace.blood"
  (
    cd "${WWORK}"
    export BLOOD_STD_STORE=0
    "${BLOOD}" load --db .db .
    "${BLOOD}" check --db .db tools/wycheproof/
    "${BLOOD}" test --db .db tools/wycheproof/
    "${BLOOD}" build --db .db wycheproof.main -o wycheproof
  )
  git clone --depth 1 --filter=blob:none --sparse https://github.com/C2SP/wycheproof.git "${WWORK}/wycheproof-vectors"
  git -C "${WWORK}/wycheproof-vectors" sparse-checkout set testvectors_v1
  git -C "${WWORK}/wycheproof-vectors" fetch --depth 1 origin cb2308fa39a7451e03405ef4796d62dc9924d82d
  git -C "${WWORK}/wycheproof-vectors" checkout --detach cb2308fa39a7451e03405ef4796d62dc9924d82d
  WOUT="$("${WWORK}/wycheproof" --vectors-dir "${WWORK}/wycheproof-vectors/testvectors_v1" | tail -n 1)"
  echo "${WOUT}"
  WYCHEPROOF_STATUS="passed"
  WYCHEPROOF_PASSED="$(echo "${WOUT}" | sed -E 's/.*passed=([0-9]+).*/\1/')"
else
  echo "=== [P3 6/6] Upstream Blood C2SP/Wycheproof (skipped; pass --with-upstream-wycheproof <dir> to run) ==="
fi

RECEIPT_JSON="$(python3 - "${ROOT}" "${WYCHEPROOF_STATUS}" "${WYCHEPROOF_PASSED}" <<'PY'
import datetime, json, subprocess, sys
from pathlib import Path
root, w_status, w_passed = Path(sys.argv[1]), sys.argv[2], int(sys.argv[3])
sha = subprocess.check_output(["git", "-C", str(root), "rev-parse", "HEAD"], text=True).strip()
cbom = json.loads((root / "platform/contracts/kubona-cbom.cdx.json").read_text())
receipt = {
    "schema": "kubona.blood.p3_audit_receipt/v1",
    "generated_at_utc": datetime.datetime.now(datetime.timezone.utc).isoformat(),
    "git_commit": sha,
    "blood_toolchain": "v0.0.29",
    "cbom_spec": cbom.get("specVersion"),
    "cbom_assets": len(cbom.get("components", [])),
    "checks": {
        "crypto_policy_and_vectors": "passed",
        "route_parity_233_of_233": "passed",
        "formal_smt_and_simfs_crash": "passed",
        "differential_qir_and_bioalign_bench": "passed",
        "native_cdylib_ctypes": "passed",
        "sse_1024_and_rate_limiter": "passed",
        "upstream_c2sp_wycheproof": {"status": w_status, "vectors_passed": w_passed},
    },
    "note": "Automated audit evidence bundle for independent P3 security review; does not replace an external human audit.",
}
print(json.dumps(receipt, indent=2))
PY
)"

if [ -n "${OUT_JSON}" ]; then
  printf '%s\n' "${RECEIPT_JSON}" > "${OUT_JSON}"
  echo "Wrote P3 audit receipt -> ${OUT_JSON}"
else
  printf '%s\n' "${RECEIPT_JSON}"
fi
echo "ALL KUBONA BLOOD P3 AUDIT BUNDLE GATES PASSED!"
