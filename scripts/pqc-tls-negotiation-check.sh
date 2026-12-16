#!/usr/bin/env bash
# TLS 1.3 hybrid X25519MLKEM768 negotiation gate (PQC policy Phase 0/1).
# Starts a throwaway OpenSSL s_server with an ephemeral self-signed cert,
# negotiates with a hybrid-only client, and asserts the negotiated group.
# Also asserts the OpenSSL stack exposes ML-DSA-65 and SLH-DSA-SHA2-128s.
set -euo pipefail

for bin in openssl; do command -v "$bin" >/dev/null || { echo "missing $bin" >&2; exit 1; }; done
openssl version | grep -Eq 'OpenSSL (3\.5|3\.[6-9]|[4-9]\.)' || {
  echo "FAIL: OpenSSL >= 3.5 required for hybrid TLS default, got: $(openssl version)" >&2
  exit 1
}
openssl list -signature-algorithms 2>/dev/null | grep -q 'ML-DSA-65' || {
  echo "FAIL: OpenSSL lacks ML-DSA-65" >&2; exit 1;
}
openssl list -signature-algorithms 2>/dev/null | grep -q 'SLH-DSA-SHA2-128s' || {
  echo "FAIL: OpenSSL lacks SLH-DSA-SHA2-128s" >&2; exit 1;
}

D="$(mktemp -d)"
SERVER_PID=""
cleanup() {
  if [ -n "$SERVER_PID" ]; then kill "$SERVER_PID" 2>/dev/null || true; wait "$SERVER_PID" 2>/dev/null || true; fi
  rm -rf "$D"
}
trap cleanup EXIT

PORT="$(python3 - <<'PY'
import socket
s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()
PY
)"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
  -keyout "$D/key.pem" -out "$D/cert.pem" -days 1 -subj '/CN=localhost' >/dev/null 2>&1
openssl s_server -accept "127.0.0.1:$PORT" -cert "$D/cert.pem" -key "$D/key.pem" \
  -tls1_3 -groups X25519MLKEM768 -www >"$D/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if python3 - "$PORT" <<'PY'
import socket,sys
s=socket.socket(); s.settimeout(0.2)
try: s.connect(("127.0.0.1",int(sys.argv[1])))
except OSError: sys.exit(1)
finally: s.close()
PY
  then break; fi
  sleep 0.1
done
OUT="$(printf 'GET / HTTP/1.0\r\n\r\n' | openssl s_client -connect "127.0.0.1:$PORT" -tls1_3 \
  -groups X25519MLKEM768 -CAfile "$D/cert.pem" 2>&1 || true)"
printf '%s\n' "$OUT" | grep -q 'Negotiated TLS1.3 group: X25519MLKEM768' || {
  echo "FAIL: hybrid TLS group not negotiated" >&2
  printf '%s\n' "$OUT" | tail -30 >&2
  exit 1
}
printf '%s\n' "$OUT" | grep -q 'Protocol *: TLSv1.3' || {
  echo "FAIL: negotiated version is not TLS 1.3" >&2; exit 1;
}
echo "pqc-tls-negotiation: OK (TLSv1.3, X25519MLKEM768, ML-DSA-65 and SLH-DSA-SHA2-128s available)"
