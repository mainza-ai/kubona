#!/usr/bin/env bash
# Kubona Blood Crypto Audit Readiness Gate (Phase 5 / PQC Policy P0-P3).
# Verifies all cryptographic invariants across Blood, Go, Python, and CBOM:
#   1. Facade-only import lint (`scripts/crypto-import-lint.py --check`, 0 violations)
#   2. CycloneDX 1.7 CBOM freshness & schema validation (`generate_cbom.py --check` + `validate_cbom.py`)
#   3. Live Blood AWS-LC PQC unit & vector suite (`kubona-crypto`: X25519+ML-KEM-768,
#      ML-DSA-65, dual Ed25519+ML-DSA-65, TLS 1.3 X25519MLKEM768 0x11EC, enc:v2 0600 keyring, .kbenv)
#   4. Live Blood RFC 9964 ML-DSA-65 + legacy EdDSA dual-verify & UCAN 1.0 suite (`kubona-auth`)
#   5. Live Blood FIPS 205 SLH-DSA-SHA2-128s archival co-signing suite (`kubona-archivalsign`, OpenSSL 3.5+)
#   6. Zero unaudited `tls.Unaudited` or `SignedCookie` references in `platform/blood/`
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

PY="python3"
if [ -x "$ROOT/platform/.venv/bin/python" ]; then
    PY="$ROOT/platform/.venv/bin/python"
fi

BLOOD="${BLOOD:-$("$ROOT/scripts/install-blood.sh" --print-bin)}"

echo "=== [1/6] Crypto-agility facade-only import lint ==="
"$PY" scripts/crypto-import-lint.py --check

echo "=== [2/6] CycloneDX 1.7 CBOM freshness & validation ==="
"$PY" scripts/cbom/generate_cbom.py --check
"$PY" scripts/cbom/validate_cbom.py

echo "=== [3/6] Blood AWS-LC PQC facade + dual-sign + keyring + .kbenv vectors ==="
(cd platform/blood && "$BLOOD" test kubona_crypto)

echo "=== [4/6] Blood RFC 9964 ML-DSA-65 + EdDSA dual-verify + UCAN 1.0 ==="
(cd platform/blood && "$BLOOD" test kubona_auth)

echo "=== [5/6] Blood FIPS 205 SLH-DSA-SHA2-128s archival co-signing ==="
(cd platform/blood && "$BLOOD" test kubona_archivalsign)

echo "=== [6/6] Static policy check: zero unaudited TLS or keyed-BLAKE3 signed cookies ==="
if grep -rnE 'tls\.Unaudited|SignedCookie|signed_cookie' platform/blood --include='*.blood'; then
    echo "FAIL: forbidden unaudited crypto reference found in platform/blood" >&2
    exit 1
fi

echo "ALL KUBONA BLOOD CRYPTO AUDIT READINESS CHECKS PASSED!"
