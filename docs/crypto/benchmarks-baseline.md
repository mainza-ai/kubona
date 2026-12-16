# Benchmarks & Capability Probes (2026-12-15)

Host: macOS (Darwin arm64), commit `687b5889`. Measurements are single-process, warm-up-free microbenchmarks intended as order-of-magnitude evidence for planning; rerun on target deployment hardware/containers for release budgets. Scripts were run from `/tmp` and are not required for the repository; commands are reproduced below.

## 1. Toolchain and algorithm availability

| Check | Command | Result |
|---|---|---|
| Go | `go version` | `go version go1.27.5 darwin/arm64` |
| Python system | `python3 --version` | `Python 3.15.3` |
| Python venv (`platform/.venv`) | `.venv/bin/python -c 'import cryptography; print(cryptography.__version__)'` | `50.0.2` |
| Python PQ modules | import `cryptography.hazmat.primitives.asymmetric.mlkem`, `mldsa`, `slhdsa` | `mlkem`/`mldsa` import OK; **`slhdsa` not available** in 50.0.2 (`ImportError`) |
| OpenSSL | `openssl version` | `OpenSSL 3.5.10 1 Dec 2026 (Library: OpenSSL 3.5.10 1 Dec 2026)` |
| OpenSSL KEM list | `openssl list -kem-algorithms \| grep -iE 'ML-KEM\|MLKEM'` | `X25519MLKEM768` (default), `SecP256r1MLKEM768`, `SecP384r1MLKEM1024`, `X448MLKEM1024`, `ML-KEM-512/768/1024` |
| OpenSSL signature list | `openssl list -signature-algorithms \| grep -iE 'ML-DSA\|SLH-DSA'` | ML-DSA-44/65/87, all SLH-DSA-SHA2/SHAKE 128s/f,192s/f,256s/f |
| OpenSSH | `ssh -V` | `OpenSSH_10.6p1, LibreSSL 3.3.6` |
| OpenSSH KEX order | `ssh -G localhost \| grep '^kexalgorithms'` | first: `mlkem768x25519-sha256`, then `sntrup761x25519-sha512`, `sntrup761x25519-sha512@openssh.com`, `curve25519-sha256`, ... |
| Node | `node --version` | `v26.15.0` |
| Docker | `docker --version` | `Docker version 29.10.1, build c48360f` |

## 2. Go 1.27.5 default TLS negotiation probe

A temporary `/tmp/tlscheck/main.go` generated an ECDSA P-256 self-signed cert, started `tls.Listen` with `&tls.Config{Certificates: ...}` (nil `CurvePreferences` = Go defaults) and dialed with `tls.Dial("tcp", ..., &tls.Config{InsecureSkipVerify:true})`.

Output:
```
client version=0x304 curveID=0x58323531394d4c4b454d373638 cipher=0x1301
server negotiated version=0x304 curveID=0x58323531394d4c4b454d373638 cipher=0x1301 sni=""
```
`version=0x304` = TLS 1.3; `cipher=0x1301` = `TLS_AES_128_GCM_SHA256`; the Go `CurveID` string printed as hex equals ASCII `X25519MLKEM768` (Go's Stringer with `%x` prints the name bytes). **Default Go client⇄server negotiated hybrid X25519MLKEM768 with no TLS tuning.** `go doc crypto/tls Config.CurvePreferences` confirms defaults include X25519MLKEM768 since Go 1.24 and SecP256r1MLKEM768/SecP384r1MLKEM1024 since Go 1.26; `GODEBUG=tlsmlkem=0` disables defaults.

## 3. OpenSSL 3.5.10 hybrid handshake probe

```
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -keyout /tmp/pqcsrv.key -out /tmp/pqcsrv.crt -days 1 -nodes -subj '/CN=localhost'
openssl s_server -accept 127.0.0.1:54443 -cert /tmp/pqcsrv.crt -key /tmp/pqcsrv.key -tls1_3 -groups X25519MLKEM768 -www &
printf 'GET / HTTP/1.0\r\n\r\n' | openssl s_client -connect 127.0.0.1:54443 -tls1_3 -groups X25519MLKEM768
```
Output excerpt:
```
Negotiated TLS1.3 group: X25519MLKEM768
New, TLSv1.3, Cipher is TLS_AES_256_GCM_SHA384
Protocol: TLSv1.3
```
Confirms OpenSSL 3.5.10 server/client can negotiate hybrid group; not a statement about Kubona's container Python OpenSSL (inferred older/debian bookworm).

## 4. Python `cryptography 50.0.2` primitive timings

`/tmp/pqc_bench.py` used `time.perf_counter_ns`, median/min/max over N iterations on Python 3.11 (`platform/.venv`, `cryptography 50.0.2`; default Rust/OpenSSL backend). One run; not controlled for frequency scaling/other load.

| Operation | N | Median (ms) | Min (ms) | Max (ms) | Output size |
|---|---:|---:|---:|---:|---|
| ML-KEM-768 keygen | 1 | 2.3937 | — | — | pk 1184 B |
| ML-KEM-768 encapsulate | 300 | 0.0110 | 0.0103 | 0.0465 | ct 1088 B |
| ML-KEM-768 decapsulate | 300 | 0.0168 | 0.0147 | 0.0674 | 32 B shared |
| ML-DSA-65 keygen | 1 | 0.1445 | — | — | pk 1952 B |
| ML-DSA-65 sign (1 KiB msg) | 200 | 0.3664 | 0.1530 | 2.0984 | sig 3309 B |
| ML-DSA-65 verify (1 KiB msg) | 200 | 0.0819 | 0.0814 | 0.1023 | — |
| Ed25519 keygen | 1 | 0.0675 | — | — | pk 32 B |
| Ed25519 sign (1 KiB msg) | 1000 | 0.0239 | 0.0237 | 0.0315 | sig 64 B |
| Ed25519 verify (1 KiB msg) | 1000 | 0.0673 | 0.0671 | 0.0843 | — |
| X25519 exchange | 1000 | 0.0239 | 0.0236 | 0.0572 | 32 B shared |
| AES-256-GCM encrypt 16 KiB | 1000 | 0.0024 | — | — | ct+16 B tag |
| AES-256-GCM decrypt 16 KiB | 1000 | 0.0024 | — | — | plaintext |

Initial keygen timings include one-time backend/library setup (not representative); steady-state sign/verify/encaps/decaps are representative. Sizes match FIPS 203/204 and RFC 9964 tables. ML-DSA-65 is ~15× slower sign and ~12× slower verify than Ed25519 but still sub-millisecond; **cost in Kubona is storage/protocol size, not CPU**.

## 5. Existing test suites run

### Go (`platform/core`)
```
go test ./pkg/mandates -run 'TestHybridSpendMandate|TestMLKEM' -count=1 -v
```
All 6 tests PASS (`TestHybridSpendMandateEndToEnd`, `Tampering`, `RecipientMismatch`, `TestMLKEM768ParameterSizes`, `TestMLKEMCiphertextAndNonceShape`, `TestMLKEMWrongKeyDecapsulationFails`), `ok .../pkg/mandates 0.133s`.

```
go test ./pkg/ledger ./pkg/tenants ./pkg/grants ./pkg/api \
 -run 'TestVerifyChain|TestPQC|TestPQCPublicKey|TestAuth|TestSession|TestRoutePolicy|TestAdminAction|TestGrant|TestHybrid' -count=1
```
Result: `ok pkg/ledger 0.349s`, `ok pkg/tenants 0.352s`, `ok pkg/grants 0.180s`, `ok pkg/api 5.392s`.

### Python (`platform`)
```
KUBONA_STATE_DIR="$(mktemp -d)" .venv/bin/python -m pytest -q \
 tests/test_hybrid_transport.py tests/test_security_hardening.py \
 tests/test_http_transport.py tests/test_auth_hardening.py
```
Result: **27 passed in 3.53s**.

### CBOM generation/validation
```
python3 dev-docs/pqc/cbom/generate_cbom.py && platform/.venv/bin/python dev-docs/pqc/cbom/validate_cbom.py
```
Result: `wrote .../kubona-cbom.cdx.json (37 cryptographic assets)`; `VALID CycloneDX 1.7 CBOM: 37 cryptographic assets, 240 file:line evidence anchors`; `--check` up to date.

## 6. What was NOT benchmarked (follow-ups)
- Container images' actual `ssl.OPENSSL_VERSION` / TLS negotiation (base image was not pulled here; inferred risk).
- Go stdlib `crypto/mlkem`/`crypto/mldsa` microbenchmarks (run `go test -bench` once wrapped in `pkg/crypto`).
- Real TLS handshake latency through Kubona proxies/middleboxes/ClientHello fragmentation; provider endpoints IBM/Quantinuum/LLM/Atlas negotiation (no live provider calls/spend made).
- Long-run nonce/collision and memory/CPU under concurrent gateway load; benchmark budgets must be established on release hardware.

## Python facade baseline and KAT (2026-12-16)

Measured locally with `platform/.venv/bin/python scripts/crypto-bench.py --runs 2`
(v1 heuristic CI budgets in the script: envelope seal/open 750 ms, dual
sign/verify 750 ms, 1000-leaf Merkle build 1500 ms — generous to catch
order-of-magnitude regressions, not hardware certification):

| Operation | Median (ms) |
|---|---:|
| `seal_envelope` + `open_envelope` (small hybrid envelope) | 1.101 |
| `sign_dual` + `verify_dual` | 0.943 |
| 1000 Merkle appends + root | 1.331 |

Curated KATs live in `platform/tests/test_crypto_kat.py`: NIST SP 800-38D
AES-256-GCM vectors, RFC 8032 Ed25519 test vector 1, FIPS 180-4 SHA-256 /
domain SHA-384 references, and FIPS 203/204 ML-KEM-768 / ML-DSA-65 key and
signature size checks. CI runs this test and a `--runs 1` benchmark smoke in
the `crypto-cbom` job.
