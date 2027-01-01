#!/usr/bin/env python3
"""Generate a CycloneDX 1.7 CBOM for the Kubona repository.

Method: static, file-grounded inventory (read directly from the checkout at the
recorded commit; no codebase-memory graph). Locations are path:line anchors in
the tracked tree. The list is curated from the audit notes in ../notes/ and
../02-crypto-inventory.md; every path is checked before writing the BOM.

Usage:
    python3 generate_cbom.py [--out kubona-cbom.cdx.json] [--contracts-out ../../platform/contracts/kubona-cbom.cdx.json] [--check]

The tracked source copy lives at scripts/cbom/kubona-cbom.cdx.json; the
deployment copy under platform/contracts/ is what kubonad/preflight read from
/contracts. Both are written and checked together so they cannot drift.

Exit non-zero on a missing path, out-of-range line, or stale copy.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import subprocess
import sys
import uuid
from datetime import datetime, timezone
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]

# ---------------------------------------------------------------------------
# Curated inventory. Each entry:
#   ref, name, assetType, locations [path:line], props {key: value},
#   cryptoProperties fields (algorithmProperties / protocolProperties /
#   relatedCryptoMaterialProperties)
# ---------------------------------------------------------------------------

ALGORITHMS = [
    dict(
        ref="crypto-alg-ed25519",
        name="Ed25519",
        description="Edwards-curve signature (RFC 8032) used for lab admin/member identities, spend mandates (legacy Ed25519 plus dual ML-DSA in Go/Python/browser custody), tenant admin actions, grants/UCAN, ledger commit signatures (dual-signed schema 33), x402 payment receipts (payer Ed25519), webhook verification, manuscript/discovery signoffs. Legacy Ed25519 remains readable; new writes carry dual ML-DSA where supported.",
        alg=dict(primitive="signature", algorithmFamily="EdDSA",
                 parameterSetIdentifier="Ed25519", ellipticCurve="other/Ed25519",
                 cryptoFunctions=["keygen", "sign", "verify"],
                 classicalSecurityLevel=128, nistQuantumSecurityLevel=0,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/core/pkg/mandates/mandate.go:66",
            "platform/core/pkg/mandates/mandate.go:93",
            "platform/core/pkg/ledger/ledger.go:1222",
            "platform/core/pkg/ledger/verify.go:203",
            "platform/core/pkg/api/auth_session.go:285",
            "platform/core/pkg/tenants/tenants.go:205",
            "platform/core/pkg/tenants/grants.go:206",
            "platform/core/pkg/grants/grants.go:15",
            "platform/core/pkg/cost/payment.go:233",
            "platform/core/pkg/api/observatory_webhooks.go:122",
            "platform/core/pkg/api/formal_verification.go:141",
            "platform/core/pkg/api/allowances.go:253",
            "platform/core/pkg/api/missions.go:346",
            "platform/core/pkg/qec/discovery_claim.go:57",
            "platform/core/pkg/stats/prereg.go:116",
            "platform/core/pkg/jobs/jobs.go:1334",
            "platform/kubona/security/oauth.py:79",
            "platform/kubona/security/oauth.py:535",
            "platform/kubona/security/oauth.py:625",
            "platform/kubona/crypto/hybrid_transport.py:29",
            "platform/kubona/security/tenant.py:189",
            "platform/kubona/identity/registry.py:17",
            "platform/kubona/governance/delegation.py:26",
            "platform/kubona/cost/mandate.py:24",
            "platform/console/src/lib/custody.ts:1",
            "platform/console/src/lib/mandates.ts:1",
            "platform/console/src/lib/recovery.ts:1",
            "platform/blood/kubona-crypto/src/dual_sign.blood:1",
        ],
        props={"kubona:quantumStatus": "quantum-vulnerable",
               "kubona:pqReplacement": "ML-DSA-65 (FIPS 204), hybrid verify both",
               "kubona:migrationPriority": "P1",
               "kubona:note": "Shor breaks Ed25519 signing keys. Schema-33 ledger events/checkpoints, job result receipts, audit reports, Python delegations/spend mandates, and manuscripts/missions/claims/grants/allowances/tenant grants carry dual Ed25519+ML-DSA-65 signatures; OAuth JWT legacy EdDSA remains readable/issuable via vetted PyJWT, while `KUBONA_OAUTH_JWT_ALG=ML-DSA-65` issues RFC 9964 ML-DSA-65 tokens via vetted jwskate with keyring kid/rotation and dual-verify rollout (PQC-EXTRA-02/04/09)."},
    ),
    dict(
        ref="crypto-alg-x25519",
        name="X25519",
        description="Classical ECDH key agreement embedded in the pkg/crypto X25519+ML-KEM-768 hybrid envelope/stream backup format, Python hybrid transport demo/stand-in, age backup recipients and OpenSSH.",
        alg=dict(primitive="key-agree", algorithmFamily="ECDH",
                 parameterSetIdentifier="X25519", ellipticCurve="other/Curve25519",
                 cryptoFunctions=["keygen", "keyderive"],
                 classicalSecurityLevel=128, nistQuantumSecurityLevel=0,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/kubona/crypto/hybrid_transport.py:21",
            "platform/kubona/crypto/hybrid_transport.py:38",
            "platform/core/pkg/crypto/kem.go:16",
            "platform/core/pkg/crypto/envelope.go:62",
            "platform/docker/backup-loop.sh:55",
            "platform/core/cmd/kubonad/offhost_drill.go:124",
        ],
        props={"kubona:quantumStatus": "quantum-vulnerable",
               "kubona:pqReplacement": "X25519MLKEM768 (RFC 10024) at transport; hybrid KEM wrapping at rest",
               "kubona:migrationPriority": "P0",
               "kubona:note": "Used inside the production pkg/crypto X25519+ML-KEM-768 envelope/stream backup formats (RFC 10024 hybrid pattern), Python hybrid transport demo (deprecated non-production stand-in), age/OpenSSH legacy."},
    ),
    dict(
        ref="crypto-alg-ml-kem-768",
        name="ML-KEM-768",
        description="FIPS 203 module-lattice KEM. Used in pkg/crypto hybrid X25519+ML-KEM-768 envelope/stream backups and mandates v2, in legacy ML-KEM-only HybridSpendMandate v0 (readable), and in Python hybrid transport demo. Go crypto/mlkem is stdlib; Python cryptography 50 provides mlkem.",
        alg=dict(primitive="kem", algorithmFamily="ML-KEM",
                 parameterSetIdentifier="768",
                 cryptoFunctions=["keygen", "encapsulate", "decapsulate"],
                 classicalSecurityLevel=192, nistQuantumSecurityLevel=3,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/core/pkg/mandates/pqc.go:6",
            "platform/core/pkg/mandates/pqc.go:38",
            "platform/core/pkg/mandates/pqc.go:81",
            "platform/core/pkg/mandates/pqc.go:139",
            "platform/core/pkg/api/server.go:6817",
            "platform/core/pkg/api/server.go:7570",
            "platform/kubona/crypto/hybrid_transport.py:21",
            "platform/kubona/crypto/hybrid_transport.py:38",
        ],
        props={"kubona:quantumStatus": "quantum-resistant",
               "kubona:deploymentStatus": "partial",
               "kubona:note": "Legacy v0 HybridSpendMandate remains ML-KEM-768-only + Ed25519 inner; new v2 uses pkg/crypto hybrid X25519+ML-KEM-768 + dual-signed mandate (kid/alg metadata). Python transport combines X25519+ML-KEM-768 via HKDF-SHA384 as deprecated stand-in, not wired into serve-gateway. Monitor 2026 asymptotic lattice results (no practical impact)."},
    ),
    dict(
        ref="crypto-alg-hybrid-x25519-mlkem768",
        name="X25519+ML-KEM-768 hybrid envelope (Kubona crypto)",
        description="pkg/crypto hybrid envelope v1/v2-stream + Python demo: X25519 ECDH + ML-KEM-768 combined via HKDF-SHA384 and transcript-bound info; AES-256-GCM payload with header/AAD binding; used by backup `.kbenv`, hybrid mandates v2, experiment export recipient encryption, manuscript artifact at-rest encryption and test vectors. Python handshake remains a deprecated non-production stand-in.",
        alg=dict(primitive="combiner", algorithmFamily="ML-KEM",
                 parameterSetIdentifier="X25519MLKEM768",
                 cryptoFunctions=["keygen", "encapsulate", "decapsulate", "keyderive"],
                 classicalSecurityLevel=128, nistQuantumSecurityLevel=3,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/core/pkg/crypto/envelope.go:62",
            "platform/core/pkg/crypto/stream_envelope.go:64",
            "platform/core/pkg/mandates/pqc_v2.go:233",
            "platform/kubona/crypto/kem.py:122",
            "platform/kubona/crypto/hybrid_transport.py:25",
            "platform/kubona/crypto/hybrid_transport.py:109",
            "platform/kubona/mcp/http_gateway.py:96",
            "platform/kubona/run.py:97",
            "platform/blood/kubona-crypto/src/pqc_shim.c:76",
            "platform/blood/kubona-crypto/src/envelope.blood:10",
        ],
        props={"kubona:quantumStatus": "hybrid",
               "kubona:deploymentStatus": "at-rest-envelopes-production; python-wire-stand-in",
               "kubona:note": "Production pkg/crypto envelope/stream encryption (backups, export sharing, manuscript artifacts at rest) is hybrid with kid/alg metadata; Python secure_session is still None in serve_gateway and /mcp is loopback HTTP (deprecated stand-in). Python clients still lack negotiated TLS group telemetry (PQC-EXTRA-06)."},
    ),
    dict(
        ref="crypto-alg-aes-256-gcm",
        name="AES-256-GCM",
        description="AEAD used to seal provider keys/PQC seed/secrets at rest (enc:v2 prefix with AAD; legacy enc:v1 readable), encrypt pkg/crypto hybrid envelopes/stream backup chunks and spend-mandate envelopes, encrypt Python hybrid transport messages, and encrypt browser recovery v1/v2 kits.",
        alg=dict(primitive="ae", algorithmFamily="AES",
                 parameterSetIdentifier="256", mode="gcm",
                 cryptoFunctions=["encrypt", "decrypt"],
                 classicalSecurityLevel=256, nistQuantumSecurityLevel=5,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/core/pkg/llm/secretbox.go:4",
            "platform/core/pkg/llm/secretbox.go:81",
            "platform/core/pkg/mandates/pqc.go:4",
            "platform/core/pkg/mandates/pqc.go:89",
            "platform/kubona/crypto/hybrid_transport.py:23",
            "platform/kubona/crypto/hybrid_transport.py:81",
            "platform/console/src/lib/recovery.ts:2",
            "platform/console/src/lib/recovery.ts:45",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe",
               "kubona:note": "Symmetric 256-bit AEAD remains adequate (Grover halves margin). Nonce is 12-byte random per message; Go envelope uses recipient fingerprint as AAD."},
    ),
    dict(
        ref="crypto-alg-hkdf-sha256",
        name="HKDF-SHA256",
        description="Key derivation in Python hybrid transport (HKDF-SHA384 transcript binding) and legacy HKDF-SHA256 demo constants; new pkg/crypto envelopes and stream backups use HKDF-SHA384.",
        alg=dict(primitive="kdf", algorithmFamily="HKDF",
                 parameterSetIdentifier="SHA-256", cryptoFunctions=["keyderive"],
                 classicalSecurityLevel=256, nistQuantumSecurityLevel=5,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/kubona/crypto/hybrid_transport.py:24",
            "platform/kubona/crypto/hybrid_transport.py:89",
            "platform/kubona/crypto/hybrid_transport.py:95",
            "platform/kubona/crypto/hybrid_transport.py:96",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe",
               "kubona:note": "Proposed policy: standardize on HKDF-SHA384 for new envelope KDF (matches suggested metadata); existing demo uses SHA-256 and must be versioned, not silently changed."},
    ),
    dict(
        ref="crypto-alg-hmac-sha256",
        name="HMAC-SHA256",
        description="Shared-secret authentication: Go<->Python bridge session assertion MAC, lease signatures (keyring purpose=lease HMAC-SHA256 or KUBONA_LEASE_HMAC_KEY), MRTR approval request-state seal, session import manifest signatures (keyring purpose=import HMAC-SHA256 or KUBONA_IMPORT_HMAC_*), EPO OPS not used (Bearer).",
        alg=dict(primitive="mac", algorithmFamily="HMAC",
                 parameterSetIdentifier="SHA-256", cryptoFunctions=["sign", "verify"],
                 classicalSecurityLevel=256, nistQuantumSecurityLevel=5,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/core/cmd/kubonad/bridge_auth.go:27",
            "platform/bridge/server.py:222",
            "platform/core/pkg/api/server.go:6110",
            "platform/core/pkg/api/server.go:6201",
            "platform/kubona/mcp/approval.py:194",
            "platform/kubona/mcp/approval.py:205",
            "platform/core/pkg/session/migrate.go:262",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe",
               "kubona:note": "Symmetric MACs are PQ-safe; security reduces to shared-secret distribution/rotation. Bridge token doubles as API token by default in compose."},
    ),
    dict(
        ref="crypto-alg-sha256",
        name="SHA-256",
        description="Content integrity and hash-chain digest: Go ledger chain v1/v2, Python JSONL ledger, evidence_id, job hashes, backup sidecar, artifact/manuscript hashes, session token lookup hash.",
        alg=dict(primitive="hash", algorithmFamily="SHA-2",
                 parameterSetIdentifier="256", cryptoFunctions=["digest"],
                 classicalSecurityLevel=256, nistQuantumSecurityLevel=5,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/core/pkg/ledger/verify.go:44",
            "platform/core/pkg/ledger/verify.go:84",
            "platform/kubona/provenance/ledger.py:80",
            "platform/kubona/provenance/envelope.py:30",
            "platform/core/pkg/mandates/mandate.go:141",
            "platform/core/pkg/api/auth_session.go:143",
            "platform/core/pkg/ledger/ledger.go:168",
            "platform/core/cmd/kubonad/backup.go:119",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe",
               "kubona:note": "Hash chains provide tamper evidence but not authenticity: commit-class events must retain signatures. v1 chain digest uses '|' concatenation; v2 commits tenant/conf/id/timestamp/canonical payload."},
    ),
    dict(
        ref="crypto-alg-sha512",
        name="SHA-512 (Ed25519 internal)",
        description="Configured as the SHA-512 hash for @noble/ed25519 in the browser console (not a standalone protocol hash).",
        alg=dict(primitive="hash", algorithmFamily="SHA-2",
                 parameterSetIdentifier="512", cryptoFunctions=["digest"],
                 classicalSecurityLevel=512, nistQuantumSecurityLevel=5,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/console/src/lib/custody.ts:2",
            "platform/console/src/lib/mandates.ts:2",
            "platform/console/src/lib/custody.ts:5",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe"},
    ),
    dict(
        ref="crypto-alg-pbkdf2-hmac-sha256",
        name="PBKDF2-HMAC-SHA256 (600,000 iterations)",
        description="Passphrase KDF for the offline lab-admin Ed25519 recovery envelope (PBKDF2-SHA256 + AES-256-GCM, AAD binds tenant+public key).",
        alg=dict(primitive="kdf", algorithmFamily="PBKDF2",
                 parameterSetIdentifier="HMAC-SHA256/600000",
                 cryptoFunctions=["keyderive"], classicalSecurityLevel=256,
                 nistQuantumSecurityLevel=5,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/console/src/lib/recovery.ts:5",
            "platform/console/src/lib/recovery.ts:6",
            "platform/console/src/lib/recovery.ts:33",
            "platform/console/src/lib/recovery.ts:48",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe",
               "kubona:note": "Passphrase >=12 chars enforced; offline recovery kit JSON includes kdf/iterations metadata (algorithm-agile enough to raise iterations/rotate KDF later)."},
    ),
    dict(
        ref="crypto-alg-age",
        name="age v1 file encryption",
        description="Legacy/optional scheduled/off-host backup encryption via external age CLI (X25519 recipient + ChaCha20-Poly1305 stream; classical). Preferred `KUBONA_BACKUP_HYBRID_RECIPIENTS` path writes hybrid `.kbenv`; legacy `.age` artifacts remain readable/restorable after operator migration.",
        alg=dict(primitive="ae", algorithmFamily="ChaCha20",
                 parameterSetIdentifier="age-v1", cryptoFunctions=["encrypt", "decrypt"],
                 classicalSecurityLevel=128, nistQuantumSecurityLevel=0,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/docker/backup-loop.sh:41",
            "platform/docker/backup-loop.sh:49",
            "platform/core/cmd/kubonad/offhost_drill.go:124",
            "platform/core/cmd/kubonad/offhost_drill.go:135",
            "docs/backup-restore.md:39",
            "platform/docker/Dockerfile.kubonad:70",
        ],
        props={"kubona:quantumStatus": "quantum-vulnerable",
               "kubona:pqReplacement": "hybrid X25519+ML-KEM-768 envelope for backup data keys (age lacks PQ recipient today)",
               "kubona:migrationPriority": "P1",
               "kubona:note": "Backup requires encryption by default (recipients or explicit plaintext waiver). Hybrid `.kbenv` is available and verified; live deployment still age until hybrid recipient configured. PQ risk remains for age ciphertext harvest-now-decrypt-later."},
    ),
    dict(
        ref="crypto-alg-ml-dsa-65",
        name="ML-DSA-65",
        description="FIPS 204 module-lattice signature used in dual Ed25519+ML-DSA-65 envelopes (schema-33 ledger events/checkpoints, job/audit reports, Python delegations/spend mandates, derived-from-Ed25519-seed transitional keys) and RFC 9964 AKP JWT signatures for the OAuth ML-DSA-65 rollout (`KUBONA_OAUTH_JWT_ALG=ML-DSA-65` via vetted jwskate 0.14.0).",
        alg=dict(primitive="signature", algorithmFamily="ML-DSA",
                 parameterSetIdentifier="ML-DSA-65",
                 cryptoFunctions=["keygen", "sign", "verify"],
                 classicalSecurityLevel=192, nistQuantumSecurityLevel=3,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/core/pkg/crypto/sign.go:56",
            "platform/core/pkg/ledger/dual_sign.go:63",
            "platform/core/pkg/mandates/pqc_v2.go:41",
            "platform/kubona/crypto/sign.py:31",
            "platform/kubona/identity/registry.py:113",
            "platform/kubona/governance/delegation.py:188",
            "platform/console/src/lib/crypto/index.ts:99",
            "platform/kubona/security/oauth.py:535",
            "platform/kubona/security/oauth.py:625",
            "platform/kubona/crypto/keyring.py:247",
            "platform/kubona/crypto/keyring.py:324",
            "platform/blood/kubona-crypto/src/pqc_shim.c:115",
            "platform/blood/kubona-crypto/src/crypto.blood:37",
            "platform/blood/kubona-crypto/src/dual_sign.blood:1",
        ],
        props={"kubona:quantumStatus": "quantum-resistant",
               "kubona:deploymentStatus": "dual-verify-rollout",
               "kubona:note": "Dual-signature verification requires both Ed25519 and ML-DSA-65. Applied to ledger schema 33 events/checkpoints, job result receipts, audit reports, Python delegation/spend mandates, manuscripts/missions/claims/grants/allowances/tenant grants, UCAN grant envelopes, browser login challenges, external witness receipts, and RFC 9964 ML-DSA-65 OAuth JWTs (dual-verify with legacy EdDSA; keyring add-mldsa65; official Appendix A vector pinned). Legacy Ed25519 records remain verifiable; opaque kbt_ tokens remain primary agent auth."},
    ),
    dict(
        ref="crypto-alg-slh-dsa",
        name="SLH-DSA-SHA2-128s",
        description="FIPS 205 hash-based signature used for release manifests (scripts/pqc-sign-release.py + release.yml), manuscript/RO-Crate archival exports (pkg/archivalsign, kubonad manuscript-export --mldsa-key --slhdsa-key, archive-verify; HTTP RO-Crate/deposit ZIP sidecars under KUBONA_ARCHIVAL_*), and transparency checkpoint co-signatures (kubonad transparency --slhdsa-key/--slhdsa-pub).",
        alg=dict(primitive="signature", algorithmFamily="SLH-DSA",
                 parameterSetIdentifier="SLH-DSA-SHA2-128s",
                 cryptoFunctions=["keygen", "sign", "verify"],
                 classicalSecurityLevel=128, nistQuantumSecurityLevel=1,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "scripts/pqc-sign-release.py:1",
            "scripts/pqc-sign-release.py:26",
            "scripts/pqc-tls-negotiation-check.sh:16",
            ".github/workflows/release.yml:163",
            "platform/core/pkg/archivalsign/archivalsign.go:1",
            "platform/core/cmd/kubonad/manuscript_export.go:1",
            "platform/core/cmd/kubonad/archive_verify.go:1",
            "platform/core/pkg/ledger/dual_sign.go:1",
            "platform/core/cmd/kubonad/transparency.go:1",
            "platform/blood/kubona-archivalsign/src/archival.blood:1",
        ],
        props={"kubona:quantumStatus": "quantum-resistant",
               "kubona:deploymentStatus": "release-and-archive-and-checkpoints",
               "kubona:note": "ML-DSA-65 + SLH-DSA-SHA2-128s co-signatures cover releases, CLI + HTTP manuscript/RO-Crate/deposit archive manifests (offline archive-verify), and Merkle transparency checkpoints (optional schema-35 slhdsa_cosig_json; legacy dual checkpoints remain verifiable); image cosign remains classical ECDSA."},
    ),
    dict(
        ref="crypto-alg-hkdf-sha384",
        name="HKDF-SHA384",
        description="Key derivation for pkg/crypto hybrid envelopes/stream backups, ML-DSA-from-Ed25519 key derivation, Rust/Python parity vectors and backup wrapping.",
        alg=dict(primitive="kdf", algorithmFamily="HKDF",
                 parameterSetIdentifier="SHA-384", cryptoFunctions=["keyderive"],
                 classicalSecurityLevel=192, nistQuantumSecurityLevel=3,
                 executionEnvironment="software-plain-ram"),
        locations=[
            "platform/core/pkg/crypto/kem.go:100",
            "platform/core/pkg/crypto/sign.go:187",
            "platform/kubona/crypto/kem.py:43",
            "platform/kubona/crypto/sign.py:31",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe",
               "kubona:note": "Policy-standard KDF for new hybrid envelopes; legacy Python demo HKDF-SHA256 retained for old transcripts."},
    ),
]

PROTOCOLS = [
    dict(
        ref="crypto-proto-https-go-ingress",
        name="HTTP(S) ingress (kubonad)",
        description="Go net/http server: loopback plaintext by default; optional --tls-cert/--tls-key via ListenAndServeTLS with nil tls.Config (Go 1.27.5 defaults). Non-loopback plaintext refused unless KUBONA_ALLOW_PLAINTEXT=1. No mTLS, no explicit CurvePreferences, no TLS version pin beyond Go defaults.",
        proto=dict(type="tls", version="1.2/1.3"),
        locations=[
            "platform/core/cmd/kubonad/main.go:73",
            "platform/core/cmd/kubonad/main.go:227",
            "platform/core/cmd/kubonad/main.go:459",
            "platform/core/cmd/kubonad/main.go:464",
            "platform/console/src/lib/securityHeaders.ts:9",
            "platform/docker/compose.prod.yml:216",
            "platform/docker/compose.prod.yml:245",
        ],
        props={"kubona:quantumStatus": "hybrid-capable-by-library",
               "kubona:deploymentStatus": "local-http-default; TLS optional behind operator reverse proxy",
               "kubona:note": "Go 1.27.5 default CurvePreferences include X25519MLKEM768, SecP256r1MLKEM768, SecP384r1MLKEM1024 (verified locally: Go client/server negotiated X25519MLKEM768, curveID string 'X25519MLKEM768'). If operator supplies --tls-cert, Go server uses defaults and gains hybrid kex automatically; certificate signatures remain classical. If behind an external proxy/CDN, that proxy's TLS is the boundary."},
    ),
    dict(
        ref="crypto-proto-https-go-outbound",
        name="Outbound HTTPS (Go HTTP clients)",
        description="LLM provider calls, Atlas lens/webhooks/JWKS/assets, Zenodo, Hugging Face, Lacuna, OpenBao, alerts. Go clients use pkg/egress TLSClientConfig (TLS 1.2 floor, hybrid-capable defaults, downgrade telemetry) and egress.ValidateURL HTTPS/non-loopback-http checks; same-origin redirects; air-gap/cloud opt-in dial guard; optional TLS 1.3 Caddy proxy profile fronts kubonad/console.",
        proto=dict(type="tls", version="1.2/1.3"),
        locations=[
            "platform/core/pkg/llm/wire.go:315",
            "platform/core/pkg/llm/endpoint.go:73",
            "platform/core/pkg/llm/config.go:502",
            "platform/core/pkg/api/observatory_lens.go:137",
            "platform/core/pkg/api/observatory_webhooks.go:59",
            "platform/core/pkg/publish/publish.go:74",
            "platform/core/pkg/hf/hub.go:113",
            "platform/core/pkg/literature/lacuna.go:38",
            "platform/core/pkg/vault/broker.go:54",
            "platform/core/pkg/alerts/alerts.go:37",
        ],
        props={"kubona:quantumStatus": "hybrid-capable-by-library",
               "kubona:deploymentStatus": "depends-on-peer-support",
               "kubona:note": "Go 1.27 default TLS offers X25519MLKEM768/SecP256r1MLKEM768/SecP384r1MLKEM1024 to every HTTPS peer; peer must select hybrid. pkg/egress records negotiated group/version and logs downgrade warnings; provider matrix populated nightly (no regression compare/alert yet). Go HF still computes sha256 without expected publisher pin (PQC-EXTRA-08)."},
    ),
    dict(
        ref="crypto-proto-https-python-outbound",
        name="Outbound HTTPS (Python httpx/SDKs/urllib)",
        description="Quantum provider SDKs (qiskit-ibm-runtime, pytket-quantinuum, pyquil, dimod, etc.), LLM openai-compat/ollama (local HTTP), Hugging Face, OpenBao, Lacuna, EPO OPS, Zenodo, Atlas? (Go only), urllib core API calls. httpx defaults / urllib default context verify certs; several local endpoints use http:// explicitly.",
        proto=dict(type="tls", version="1.2/1.3"),
        locations=[
            "platform/kubona/secrets.py:94",
            "platform/kubona/secrets.py:120",
            "platform/kubona/llm/openai_compat.py:25",
            "platform/kubona/llm/ollama.py:22",
            "platform/kubona/mesh/hf_hub.py:196",
            "platform/kubona/intelligence/patents.py:120",
            "platform/kubona/literature/lacuna.py:230",
            "platform/kubona/providers/qiskit_provider.py:515",
            "platform/kubona/providers/tket_provider.py:152",
            "platform/docker/Dockerfile.bridge:17",
            "platform/docker/compose.prod.yml:260",
        ],
        props={"kubona:quantumStatus": "depends-on-python-openssl-and-peer",
               "kubona:deploymentStatus": "needs verification in image",
               "kubona:note": "Python 3.11-slim-bookworm links Debian OpenSSL (likely 3.0.x, no ML-KEM); cryptography 50.0.2 provides PQ primitives but httpx TLS uses the linked OpenSSL. Bridge image must be rebuilt on a distro/OpenSSL with ML-KEM (e.g. trixie/OpenSSL 3.5) or use a PQ TLS library. local http:// to Ollama/LM Studio/Stratus is loopback or host-gateway and outside container trust boundary."},
    ),
    dict(
        ref="crypto-proto-local-http-console",
        name="Console <-> kubonad local HTTP + session cookie",
        description="Browser fetch to http://localhost:8080 / 127.0.0.1 (compose publishes only loopback); httpOnly SameSite=Lax kubona_session cookie (32-byte random token; SHA-256 hash in SQLite); CSRF Origin/Sec-Fetch-Site checks; CORS allowlist; Axis CSP; HSTS only when non-local API URL; browser HTTP is plaintext on loopback. No WebSocket (SSE only) found in code.",
        proto=dict(type="tls", version="not used on loopback"),
        locations=[
            "platform/console/src/lib/api.ts:15",
            "platform/console/src/lib/api.ts:112",
            "platform/console/src/lib/api.ts:125",
            "platform/console/src/lib/useSessionStream.ts:1",
            "platform/core/pkg/api/auth_session.go:38",
            "platform/core/pkg/api/auth_session.go:143",
            "platform/console/next.config.ts:45",
            "platform/console/src/lib/securityHeaders.ts:9",
            "platform/docker/compose.prod.yml:245",
        ],
        props={"kubona:quantumStatus": "loopback-plaintext-by-design",
               "kubona:deploymentStatus": "local-private",
               "kubona:note": "No TLS in supported local compose path; confidentiality relies on host/loopback/SSH tunnel/WireGuard/Tailscale. For remote browser access over HTTPS, TLS is terminated by operator proxy with hybrid-capable stack; browsers already offer X25519MLKEM768. Session cookie/token is opaque-ish random bearer (PQ-safe primitive); CSRF/origin checks present. No WebSocket usage found; SSE fetch over same HTTP path."},
    ),
    dict(
        ref="crypto-proto-grpc-uds-bridge",
        name="Go <-> Python gRPC bridge over Unix domain socket",
        description="Production transport is UDS-exclusive, grpc.WithTransportCredentials(insecure.NewCredentials()); every RPC carries Bearer KUBONA_BRIDGE_TOKEN and HMAC-SHA256 session assertion over session_id, ceiling, spent, tenant, verified. Dev/CI loopback TCP allowed with token; non-loopback refused without token.",
        proto=dict(type="other", version="gRPC/HTTP2 over UDS"),
        locations=[
            "platform/core/cmd/kubonad/main.go:366",
            "platform/core/cmd/kubonad/bridge_auth.go:27",
            "platform/bridge/server.py:222",
            "platform/bridge/server.py:368",
            "platform/bridge/server.py:3238",
            "platform/docker/compose.prod.yml:61",
            "platform/docker/Dockerfile.bridge:107",
        ],
        props={"kubona:quantumStatus": "no-wire-crypto-uds-boundary",
               "kubona:deploymentStatus": "deployed-uds",
               "kubona:note": "No TLS between kubonad and bridge; trust is OS filesystem permissions on shared volume + shared bearer + HMAC. That is acceptable local-only if volume access is restricted to UID 1000; no per-tenant channel binding. PQ concern: token/HMAC symmetric are PQ-safe, but a future remote/mTLS bridge needs hybrid TLS."},
    ),
    dict(
        ref="crypto-proto-mcp-http-gateway",
        name="MCP/HTTP gateway (Python, :8123)",
        description="Starlette/uvicorn serving /rpc (plain bearer or optional hybrid envelope) and /mcp streamable HTTP (bearer + DNS rebinding protection). Production compose command `kubona.run serve-gateway` passes secure_session=None, so hybrid envelope mode is NOT active; HTTP plaintext on 127.0.0.1:8123.",
        proto=dict(type="tls", version="none (plain HTTP loopback)"),
        locations=[
            "platform/kubona/run.py:97",
            "platform/kubona/mcp/http_gateway.py:96",
            "platform/kubona/mcp/http_gateway.py:167",
            "platform/kubona/mcp/http_gateway.py:246",
            "platform/kubona/console_api.py:884",
            "platform/docker/compose.prod.yml:333",
            "platform/docker/compose.prod.yml:370",
        ],
        props={"kubona:quantumStatus": "plain-http-loopback; hybrid-demo-not-wired",
               "kubona:deploymentStatus": "local-private",
               "kubona:note": "Production auth is OAuth2 JWT (legacy EdDSA or RFC 9964 ML-DSA-65 rollout) plus opaque kbt_ agent tokens and break-glass static token gating; Python gateway/console have optional TLS listeners and compose TLS proxy. The hybrid envelope path works only when constructed with a session in tests."},
    ),
    dict(
        ref="crypto-proto-openbao-http",
        name="OpenBao/Vault HTTP API (loopback/profile)",
        description="Go vault client/broker and Python OpenBaoSecretSource call BAO_ADDR/KUBONA_OPENBAO_ADDR over http:// by default in compose/docs (loopback 127.0.0.1 or compose network openbao:8200); AppRole login, X-Vault-Token, KV-v2; prod profile docs require mounting cert/key for non-loopback TLS or SSH/WireGuard tunnel.",
        proto=dict(type="tls", version="optional/operator-configured"),
        locations=[
            "platform/kubona/secrets.py:94",
            "platform/kubona/secrets.py:120",
            "platform/core/pkg/vault/broker.go:54",
            "platform/core/pkg/vault/client.go:92",
            "platform/docker/docker-compose.vault.yml:1",
            "docs/openbao-production.md:60",
            "docs/openbao-production.md:65",
        ],
        props={"kubona:quantumStatus": "loopback-http-default; tls-operator",
               "kubona:deploymentStatus": "opt-in-profile",
               "kubona:note": "OpenBao stores provider credentials and lease secrets. Dev compose file is DEV ONLY with hardcoded root token. Production profile listener is loopback; non-loopback must terminate TLS."},
    ),
    dict(
        ref="crypto-proto-ssh-operator-access",
        name="SSH tunnel / operator access (OpenSSH)",
        description="Documented remote-access path: `ssh -L 3000:127.0.0.1:3000 -L 8080:127.0.0.1:8080 user@host`; local environment OpenSSH 10.6p1 defaults to mlkem768x25519-sha256 first. Not part of compose runtime.",
        proto=dict(type="ssh", version="OpenSSH 10.x"),
        locations=[
            "platform/docker/compose.prod.yml:9",
            "platform/docker/compose.prod.yml:15",
            "docs/local-deployment.md:1",
        ],
        props={"kubona:quantumStatus": "hybrid-by-openssh-default",
               "kubona:deploymentStatus": "operator-dependency",
               "kubona:note": "OpenSSH 10.0+ defaults to hybrid mlkem768x25519-sha256; verified local `ssh -G` lists mlkem768x25519-sha256 first. Host key signatures remain classical (ssh-ed25519/rsa) until PQ SSH certs mature."},
    ),
    dict(
        ref="crypto-proto-oauth-jwt-eddsa",
        name="Kubona HTTP bearer JWT (legacy EdDSA + RFC 9964 ML-DSA-65)",
        description="OAuth 2.1-shaped JWT issuer/verifier: legacy EdDSA/RFC 8037 via vetted PyJWT 2.15.1 and RFC 9964 AKP/ML-DSA-65 via vetted jwskate 0.14.0 (MIT) selected by `KUBONA_OAUTH_JWT_ALG` (default EdDSA; ML-DSA-65 opt-in rollout). Header pins alg/kid/typ; payload iss/aud/sub/role/scopes/tenant/iat/nbf/exp; MAX_TTL_S=900; strict expiry/60s nbf skew; application claim validation; dual-verify rollout accepts legacy EdDSA (including kid-less) and ML-DSA-65 while rejecting cross-alg relabeling, unknown/revoked kid, tamper and invalid claims. Keyring purpose oauth supports add-ed25519/add-mldsa65 active/verify-only rotation with public-key cross-check; sealed enc:v2 keys (keyring file/oauth-mldsa-key.json/signing-key.pem, atomic 0600); official RFC 9964 Appendix A ML-DSA-65 vector pinned. Opaque kbt_ tokens primary agent rail; used by MCP gateway OAuth2AccessTokenProvider.",
        proto=dict(type="other", version="JWT EdDSA/RFC 8037 (PyJWT) + RFC 9964 ML-DSA-65 (jwskate)"),
        locations=[
            "platform/kubona/security/oauth.py:79",
            "platform/kubona/security/oauth.py:243",
            "platform/kubona/security/oauth.py:368",
            "platform/kubona/security/oauth.py:535",
            "platform/kubona/security/oauth.py:625",
            "platform/kubona/security/oauth.py:689",
            "platform/kubona/crypto/keyring.py:247",
            "platform/kubona/crypto/keyring.py:324",
            "platform/kubona/config.py:88",
            "platform/kubona/config.py:93",
            "platform/kubona/mcp/http_gateway.py:44",
        ],
        props={"kubona:quantumStatus": "dual-verify-rollout (ML-DSA-65 target; legacy EdDSA readable)",
               "kubona:migrationPriority": "P1",
               "kubona:note": "RFC 9964 ML-DSA-65 implemented via vetted jwskate 0.14.0 (MIT); legacy EdDSA via vetted PyJWT. Keyring purpose oauth provides kid rotation/verify-only/revocation for both alg families; legacy kid-less EdDSA tokens remain readable; ML-DSA keys sealed enc:v2 and production refuses plaintext. Official RFC 9964 Appendix A interop vector + alg-confusion/tamper/rotation tests in test_oauth_mldsa.py. Composite JOSE remains deferred (non-RFC, no vetted lib; no custom crypto). Agents use opaque kbt_ server-side hashed tokens as primary rail."},
    ),
    dict(
        ref="crypto-proto-ucan-grants",
        name="UCAN 1.0 delegation chains + tenant grant signatures",
        description="Cross-lab grants: UCAN 1.0 DAG-CBOR sealed envelopes (go-ucan/go-did-it, Ed25519 did:key) wrapped in Kubona dual Ed25519+ML-DSA-65 grant envelopes (legacy raw envelopes still verifiable; RequireDual strict mode), attenuated offline up to 90d; separate admin-signed tenant_grants rows (grant|source|target|scopes|expiry) with optional dual Ed25519+ML-DSA-65 proof verified live in Go/Python, mirrored byte-identically across languages.",
        proto=dict(type="other", version="UCAN 1.0"),
        locations=[
            "platform/core/pkg/grants/grants.go:14",
            "platform/core/pkg/grants/grants.go:115",
            "platform/core/pkg/tenants/grants.go:185",
            "platform/kubona/security/tenant.py:180",
            "platform/core/pkg/api/grants.go:70",
        ],
        props={"kubona:quantumStatus": "classical-signature",
               "kubona:note": "Signatures are Ed25519 only. UCAN envelope encoding is fixed to Ed25519 DID keys; algorithm-agile migration would need a v2 grant proof carrying both algorithms (composite / dual signature) and verifier accepting either during transition."},
    ),
    dict(
        ref="crypto-proto-standard-webhooks-ed25519",
        name="Atlas Standard Webhooks (v1a Ed25519)",
        description="Public POST /api/observatory/webhooks verifies webhook-id/webhook-timestamp/webhook-signature (v1a, Ed25519) over '{id}.{timestamp}.{raw body}' against cached JWKS (24h cache, HTTPS fetch, refetch once on failure); 300s replay tolerance. Signature IS authentication.",
        proto=dict(type="other", version="Standard Webhooks v1a"),
        locations=[
            "platform/core/pkg/api/observatory_webhooks.go:45",
            "platform/core/pkg/api/observatory_webhooks.go:94",
            "platform/core/pkg/api/observatory_webhooks.go:122",
            "platform/docker/compose.prod.yml:294",
        ],
        props={"kubona:quantumStatus": "depends-on-atlas-jwks",
               "kubona:note": "Third-party boundary: Kubona cannot force Atlas to adopt ML-DSA JWKS; keep Ed25519 verification until provider offers composite/PQ, monitor JWKS keys, pin expected alg/kty and record in CBOM."},
    ),
    dict(
        ref="crypto-proto-x402-payment",
        name="x402 payment receipts (Ed25519)",
        description="Optional A2A/x402 rail: 402 challenge with 5-min TTL; payer signs sha256(challenge payload) with Ed25519; single-use authorize/settle state machine; payer key bound to tenant admin/member in production; settlement reference is local simulated hash and server-seals dual-signed `x402_payment_settled` ledger event.",
        proto=dict(type="other", version="x402-style"),
        locations=[
            "platform/core/pkg/cost/payment.go:74",
            "platform/core/pkg/cost/payment.go:223",
            "platform/core/pkg/cost/payment.go:233",
            "platform/core/pkg/api/server.go:7963",
        ],
        props={"kubona:quantumStatus": "classical-signature",
               "kubona:note": "Payer authorization remains Ed25519 only; ledger settlement proof is server-signed schema-33 dual signature and registered UCAN grant envelopes carry dual Ed25519+ML-DSA-65 co-signatures (legacy raw UCAN still readable). Off by default in production (KUBONA_A2A_ENABLED)."},
    ),
]

MATERIALS = [
    dict(
        ref="crypto-material-tenant-admin-key",
        name="Lab tenant admin Ed25519 keypair",
        description="Per-lab root identity. Public key hex stored in tenants.admin_pubkey_hex; private key minted in browser as non-extractable WebCrypto Ed25519 CryptoKey in IndexedDB (dev/tests: noble memory fallback), exported only for encrypted offline recovery. Signs login challenge, mandates, admin actions, discovery/manuscript signoffs.",
        rcm=dict(type="key", state="active", algorithmRef="crypto-alg-ed25519",
                 format="browser CryptoKey (non-extractable) / 32-byte public hex", size=32),
        locations=[
            "platform/console/src/lib/custody.ts:56",
            "platform/console/src/lib/custody.ts:66",
            "platform/console/src/lib/custody.ts:189",
            "platform/core/pkg/tenants/tenants.go:207",
            "platform/core/pkg/tenants/tenants.go:233",
            "platform/core/pkg/api/auth_session.go:285",
        ],
        props={"kubona:quantumStatus": "quantum-vulnerable",
               "kubona:note": "Browser custody holds Ed25519 + ML-DSA-65 keys with recovery v2; login challenge, spend mandate, admin action, grant, run-allowance, discovery-claim and manuscript sign flows emit dual signatures when custody has an ML key (legacy Ed25519-only login/mandate/recovery remain readable by design). CSP uses per-request script nonce, self-only style-src, and narrower style-src-attr unsafe-inline for React style attributes."},
    ),
    dict(
        ref="crypto-material-tenant-member-key",
        name="Lab member Ed25519 identity keys",
        description="Additional member identities per lab (roles owner|admin|reviewer|researcher|viewer) with pubkey_hex in tenant_members; login via same Ed25519 challenge; revoking member invalidates sessions.",
        rcm=dict(type="public-key", state="active", algorithmRef="crypto-alg-ed25519",
                 format="hex public key", size=32),
        locations=[
            "platform/core/pkg/tenants/members.go:3",
            "platform/core/pkg/tenants/members.go:46",
            "platform/core/pkg/tenants/members.go:99",
            "platform/core/pkg/tenants/members.go:116",
        ],
        props={"kubona:quantumStatus": "quantum-vulnerable",
               "kubona:note": "Same Ed25519-only auth as admin; no PQ key field."},
    ),
    dict(
        ref="crypto-material-reviewer-key",
        name="Reviewer / server Ed25519 signing seed",
        description="KUBONA_REVIEWER_PRIVKEY_HEX (32-byte seed or 64-byte key, hex) loaded into Server.signerPrivKey and tenantMgr signer; signs mandates, ledger commit events, mission reports, manuscript signoffs, workflow approvals. Dev allows ephemeral generated key unless production/require; KUBONA_ALLOW_EPHEMERAL_SIGNER=1 override.",
        rcm=dict(type="private-key", state="active", algorithmRef="crypto-alg-ed25519",
                 format="hex env seed", size=32),
        locations=[
            "platform/core/pkg/api/server.go:225",
            "platform/core/cmd/kubonad/keygen.go:18",
            "platform/core/pkg/api/server.go:433",
            "platform/core/pkg/api/server.go:450",
            "platform/core/pkg/api/server.go:1938",
            "platform/core/pkg/ledger/ledger.go:1194",
        ],
        props={"kubona:quantumStatus": "quantum-vulnerable",
               "kubona:note": "Reviewer/result/operator Ed25519 keys and lease/import HMAC keys resolve live from versioned keyring (pkg/keysource Go + kubona.crypto.keyring Python; sealed enc:v2 file, OpenBao KV-v2, or explicit env ref; add-ed25519/add-hmac incl. env-seed rotation; active-sign/verify-only rotation window; fail-closed public-key match); schema-33 ledger events include dual Ed25519+ML-DSA-65 metadata."},
    ),
    dict(
        ref="crypto-material-result-signing-key",
        name="Job result signing key (Ed25519)",
        description="KUBONA_RESULT_SIGNING_KEY_HEX, fallback KUBONA_REVIEWER_PRIVKEY_HEX; signs job_settled ledger events and emits result receipt 'algorithm: ed25519'.",
        rcm=dict(type="private-key", state="active", algorithmRef="crypto-alg-ed25519",
                 format="hex env seed", size=32),
        locations=[
            "platform/core/pkg/jobs/jobs.go:201",
            "platform/core/pkg/jobs/jobs.go:1334",
            "platform/core/pkg/jobs/jobs.go:1343",
        ],
        props={"kubona:quantumStatus": "quantum-vulnerable",
               "kubona:note": "Production requires result signer; job result receipts now include algorithm Ed25519+ML-DSA-65 and dual_signature metadata via schema-33 ledger event; standalone run-manifest/export dual-sign progress tracked in PQC-EXTRA-02/04."},
    ),
    dict(
        ref="crypto-material-oauth-issuer-key",
        name="OAuth2/JWT issuer keys (legacy Ed25519 + RFC 9964 ML-DSA-65)",
        description="OAuth signing keys: legacy Ed25519 state_root/signing-key.pem (PKCS8 PEM, plaintext migrated to enc:v2 when KUBONA_SECRET_KEY is set) plus RFC 9964 ML-DSA-65 state_root/oauth-mldsa-key.json (sealed enc:v2 private AKP JWK with AAD oauth-mldsa-key:v1:<kid>, 0600 atomic; production requires KUBONA_SECRET_KEY and refuses plaintext), or KUBONA_KEYRING_PATH purpose oauth records (Ed25519/ML-DSA-65 add-mldsa65, verify-only rotation window, public-key cross-check, revoked fail-closed).",
        rcm=dict(type="private-key", state="active", algorithmRef="crypto-alg-ed25519",
                 format="sealed enc:v2 key files (legacy PEM migrated; ML-DSA AKP JSON) or legacy PKCS8 PEM, atomic 0600", size=32),
        locations=[
            "platform/kubona/security/oauth.py:79",
            "platform/kubona/security/oauth.py:243",
            "platform/kubona/security/oauth.py:368",
            "platform/kubona/crypto/keyring.py:247",
            "platform/kubona/crypto/keyring.py:324",
            "platform/kubona/config.py:88",
            "platform/kubona/config.py:93",
        ],
        props={"kubona:quantumStatus": "dual-verify-rollout (legacy Ed25519 + ML-DSA-65)",
               "kubona:note": "Keys sealed enc:v2 with AAD and atomic 0600; keyring purpose oauth provides add-ed25519/add-mldsa65 kid rotation/verify-only/revoked fail-closed; production refuses unsealed ML-DSA key files. Creates an ML-DSA key only when KUBONA_OAUTH_JWT_ALG=ML-DSA-65 or explicitly requested."},
    ),
    dict(
        ref="crypto-material-pqc-recipient-key",
        name="Hybrid PQC recipient keypair (spend mandates)",
        description="X25519+ML-KEM-768 hybrid recipient keypair persisted sealed enc:v2 (kid + X25519/ML-KEM seeds) at KUBONA_PQC_KEY_PATH or <state_dir>/pqc_recipient_key.bin chmod 0600; legacy raw/old-sealed ML-KEM seed migrates deterministically to sealed hybrid preserving v0 decryptability. Public data served at GET /api/mandates/pqc-key; POST /api/mandates/pqc-verify accepts v2 hybrid envelope + dual-signed mandate or legacy v0.",
        rcm=dict(type="private-key", state="active", algorithmRef="crypto-alg-ml-kem-768",
                 format="sealed enc:v2 JSON-ish seed payload (kid+X25519/ML-KEM seeds), chmod 0600; legacy raw seed migrated; no ephemeral fallback in production", size=None),
        locations=[
            "platform/core/pkg/api/server.go:385",
            "platform/core/pkg/api/server.go:6817",
            "platform/core/pkg/api/server.go:6839",
            "platform/core/pkg/api/server.go:7570",
            "platform/core/pkg/mandates/pqc.go:62",
        ],
        props={"kubona:quantumStatus": "quantum-resistant",
               "kubona:note": "Production refuses unsealed legacy seed and migrates to sealed hybrid enc:v2; new v2 uses pkg/crypto hybrid envelope + dual-signed mandate. Keyring rotation/export CLI still open (PQC-EXTRA-03)."},
    ),
    dict(
        ref="crypto-material-api-token",
        name="Static API/console/bridge shared bearer tokens",
        description="KUBONA_API_TOKEN (Go edge + Python _ApiTokenBridgeAuth), KUBONA_CONSOLE_TOKEN (Python console_api; dev-token fallback outside production), KUBONA_BRIDGE_TOKEN (Go<->Python gRPC bearer + HMAC session assertion; compose defaults to KUBONA_API_TOKEN). Constant-time compare; static until operator rotates env.",
        rcm=dict(type="token", state="active", algorithmRef=None,
                 format="env string", size=None),
        locations=[
            "platform/core/pkg/api/auth_session.go:366",
            "platform/core/pkg/api/edge_auth.go:62",
            "platform/kubona/config.py:63",
            "platform/kubona/console_api.py:48",
            "platform/kubona/mcp/http_gateway.py:44",
            "platform/bridge/server.py:3182",
            "platform/docker/compose.prod.yml:67",
        ],
        props={"kubona:quantumStatus": "symmetric-shared-secret-pq-safe",
               "kubona:note": "Opaque scoped kbt_ tokens with hashed store/TTL/revocation now exist for Go API + Python MCP gateway, linked to owner-bound agent principals with live status/scope checks, per-principal rate + UTC-day call budget gate, and token-use audit events; static KUBONA_API_TOKEN is gated behind explicit production break-glass."},
    ),
    dict(
        ref="crypto-material-lease-hmac-key",
        name="Vault lease HMAC key",
        description="Vault lease issuance tuple scope:lease_id:expires_at is signed with HMAC-SHA256 using keyring purpose=lease alg=HMAC-SHA256 (live rotation, verify-only set) or legacy KUBONA_LEASE_HMAC_KEY (>=32 chars); missing/short key refuses lease issuance (503).",
        rcm=dict(type="secret-key", state="active", algorithmRef="crypto-alg-hmac-sha256",
                 format="env string", size=None),
        locations=[
            "platform/core/pkg/api/server.go:6182",
            "platform/core/pkg/api/server.go:6201",
            "platform/core/pkg/api/server.go:6203",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe",
               "kubona:note": "HMAC-SHA256 is PQ-safe; keyring purpose=lease supports active/verify-only rotation and kid-keyed records (legacy env remains fallback). Lease secrets themselves live in OpenBao KV-v2 or are refused when durable registry has no broker."},
    ),
    dict(
        ref="crypto-material-llm-api-keys",
        name="LLM provider API keys (at rest)",
        description="Saved provider keys in SQLite llm_settings JSON sealed enc:v2 (AES-256-GCM with AAD context) under KUBONA_SECRET_KEY; legacy enc:v1 readable/migrated by kubonad seal-secrets; preflight audits. Python settings.json seals llm_api_key enc:v2 via kubona.crypto. Env-only keys never enter ledger.",
        rcm=dict(type="credential", state="active", algorithmRef="crypto-alg-aes-256-gcm",
                 format="enc:v2 base64(nonce||ciphertext+tag) with AAD in SQLite and Python settings.json; legacy enc:v1 readable", size=None),
        locations=[
            "platform/core/pkg/llm/secretbox.go:20",
            "platform/core/pkg/llm/secretbox.go:47",
            "platform/core/pkg/llm/secretbox.go:81",
            "platform/core/pkg/llm/config.go:765",
            "platform/core/pkg/llm/config.go:826",
            "platform/core/cmd/kubonad/seal_secrets.go:18",
            "platform/core/cmd/kubonad/preflight.go:171",
            "platform/kubona/settings.py:142",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe",
               "kubona:note": "AES-256-GCM enc:v2 wrapping is PQ-safe for confidentiality; KUBONA_SECRET_KEY is still a static env key with no KMS envelope/rotation (PQC-EXTRA-03 keyring)."},
    ),
    dict(
        ref="crypto-material-quantum-provider-creds",
        name="Quantum provider credentials & leases",
        description="IBM/Quantinuum/Rigetti/IonQ/D-Wave tokens via KUBONA_{PROVIDER}_{KEY} env or OpenBao KV-v2 secret/data/quantum/<slug> (AppRole login, X-Vault-Token); vault leases short-lived single-use with optional OpenBao broker; sent to providers over SDK HTTPS.",
        rcm=dict(type="credential", state="active", algorithmRef=None,
                 format="env or OpenBao KV-v2", size=None),
        locations=[
            "platform/kubona/secrets.py:24",
            "platform/kubona/secrets.py:59",
            "platform/kubona/providers/qiskit_provider.py:582",
            "platform/kubona/providers/tket_provider.py:51",
            "platform/kubona/providers/ionq_provider.py:33",
            "platform/kubona/providers/pyquil_provider.py:41",
            "platform/kubona/providers/annealing_provider.py:38",
            "platform/core/pkg/vault/broker.go:30",
            "platform/docker/compose.prod.yml:75",
        ],
        props={"kubona:quantumStatus": "credential-transport-depends-on-provider-tls",
               "kubona:note": "Provider boundary: cannot control IBM/Quantinuum/Rigetti TLS; Python bridge OpenSSL version determines client PQ support. Hardware QPU dispatch/poll/cancel mint single-use short-lived provider leases bound to tenant/session/provider, stored only in the OpenBao KV-v2 broker and consumed read+delete by the bridge (fail-closed on missing/wrong-scope lease; no env fallback while a lease is active). Minimize metadata sent; no provider keys in job results."},
    ),
    dict(
        ref="crypto-material-session-cookie-token",
        name="Operator session token (cookie)",
        description="32 random bytes hex; only SHA-256 hash stored in auth_sessions.token_hash; httpOnly SameSite=Lax cookie kubona_session, default TTL 12h (KUBONA_SESSION_TTL), Secure via TLS or KUBONA_COOKIE_SECURE; revoked on logout/admin rotation/member revoke.",
        rcm=dict(type="token", state="active", algorithmRef="crypto-alg-sha256",
                 format="hex token in HttpOnly cookie; SHA-256 hash in SQLite", size=32),
        locations=[
            "platform/core/pkg/api/auth_session.go:38",
            "platform/core/pkg/api/auth_session.go:122",
            "platform/core/pkg/api/auth_session.go:143",
            "platform/core/pkg/api/auth_session.go:180",
            "platform/core/pkg/api/server.go:816",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe",
               "kubona:note": "Opaque random token + server-side hashed lookup is the recommended PQ-safe auth pattern; keep. Session TTL 12h is long; consider shorter + re-auth for high-value ops."},
    ),
    dict(
        ref="crypto-material-recovery-envelope",
        name="Encrypted offline recovery kit",
        description="Browser-downloaded JSON {version, tenant_id, public_key_hex, kdf:'PBKDF2-SHA256', iterations:600000, salt, iv, ciphertext, created_at}; AES-256-GCM AAD 'kubona-recovery-v1|tenant|pubkey'; passphrase >=12 chars.",
        rcm=dict(type="seed", state="active", algorithmRef="crypto-alg-pbkdf2-hmac-sha256",
                 format="JSON envelope (encrypted PKCS8 Ed25519 private key)", size=None),
        locations=[
            "platform/console/src/lib/recovery.ts:8",
            "platform/console/src/lib/recovery.ts:44",
            "platform/console/src/lib/recovery.ts:45",
            "platform/console/src/lib/recovery.ts:84",
        ],
        props={"kubona:quantumStatus": "symmetric-quantum-safe",
               "kubona:note": "v2 recovery envelope seals Ed25519 PKCS#8 + ML-DSA-65 PKCS#8/seed with algorithm metadata/AAD; v1 Ed25519 recovery remains readable. Passkey/WebAuthn evaluation and SLH-DSA archival key recovery remain follow-ups."},
    ),
    dict(
        ref="crypto-material-backup-age-key",
        name="Backup age recipient/identity (X25519)",
        description="age public recipient configured for backup-loop; identity file kept offline (~/.kubona/backup-age.key, 0600) and never mounted in daemon; optional plaintext backup if recipient unset and REQUIRE_ENCRYPTION=0.",
        rcm=dict(type="key", state="active", algorithmRef="crypto-alg-x25519",
                 format="age X25519 recipient (age1...) / identity file", size=32),
        locations=[
            "platform/docker/backup-loop.sh:14",
            "platform/docker/backup-loop.sh:41",
            "platform/core/cmd/kubonad/offhost_drill.go:31",
            "docs/backup-restore.md:45",
        ],
        props={"kubona:quantumStatus": "quantum-vulnerable",
               "kubona:note": "Hybrid X25519+ML-KEM-768 `.kbenv` backup envelope exists with sealed recipient keys; manuscript artifacts and sensitive manuscript metadata/text fields are encrypted at rest with AAD-bound hybrid envelopes (legacy plaintext readable); backup-loop hybrid precedence and `backup-restore-check.sh` .kbenv/.age decryption are verified; old `.age` artifacts remain readable/restorable after operator migration."},
    ),
    dict(
        ref="crypto-material-python-agent-keys",
        name="Python identity registry & spend delegation keys",
        description="IdentityRegistry JSON: Ed25519 pubkeys + dual-signed delegation records (Ed25519 + derived ML-DSA-65); legacy unsigned delegations readable but never authorize; SpendDelegationManager dual-signs full mandates (spent/parent bound) and migrates legacy Ed25519; create_identity_sealed seals PKCS8 PEM with enc:v2 (legacy PEM helper remains); OAuth signing key sealed separately.",
        rcm=dict(type="private-key", state="active", algorithmRef="crypto-alg-ed25519",
                 format="PEM/hex/JSON records", size=32),
        locations=[
            "platform/kubona/identity/registry.py:50",
            "platform/kubona/identity/registry.py:142",
            "platform/kubona/governance/delegation.py:81",
            "platform/kubona/cost/mandate.py:24",
            "platform/kubona/ledger/negative_results.py:89",
            "platform/kubona/qec/claims.py:46",
        ],
        props={"kubona:quantumStatus": "quantum-vulnerable",
               "kubona:note": "Delegations and spend mandates are dual-signed with tamper refusal; create_identity_sealed() seals identity PEM with enc:v2 and delegate accepts sealed keys; agent principal lifecycle/keyring rotation landed (PQC-EXTRA-03); OAuth JWT now supports RFC 9964 ML-DSA-65 via vetted jwskate dual-verify rollout; signed negative-result records carry optional dual Ed25519+ML-DSA-65 signatures with legacy readability."},
    ),
]

# ---------------------------------------------------------------------------
# Rendering helpers
# ---------------------------------------------------------------------------

def parse_locations(locs: list[str]) -> list[tuple[str, int]]:
    out = []
    for raw in locs:
        path, _, line = raw.rpartition(":")
        if not path:
            raise ValueError(f"bad location {raw!r} (want path:line)")
        p = REPO / path
        if not p.is_file():
            raise FileNotFoundError(f"location path missing: {path}")
        n = int(line)
        with open(p, "rb") as fh:
            total = fh.read().count(b"\n") + 1
        if n < 1 or n > total:
            raise ValueError(f"line out of range: {raw} (file has {total} lines)")
        out.append((path, n))
    return out


def base_component(ref, name, description, locs, props, asset_type, extra_crypto):
    occurrences = []
    for path, line in parse_locations(locs):
        occurrences.append({"location": path, "line": line})
    crypto_props = {"assetType": asset_type}
    crypto_props.update(extra_crypto)
    component = {
        "type": "cryptographic-asset",
        "bom-ref": ref,
        "name": name,
        "description": description,
        "cryptoProperties": crypto_props,
        "evidence": {"occurrences": occurrences},
        "properties": [{"name": k, "value": str(v)} for k, v in props.items()],
    }
    return component


def build() -> dict:
    # Deterministic content anchor instead of the volatile HEAD SHA: a CBOM
    # checked in as part of a commit cannot embed that commit's own hash, so
    # CI `--check` would always fail. Fingerprint the anchored source lines.
    ts = "2026-12-15T00:00:00Z"
    components = []
    for a in ALGORITHMS:
        components.append(base_component(
            a["ref"], a["name"], a["description"], a["locations"], a["props"],
            "algorithm", {"algorithmProperties": a["alg"]}))
    for p in PROTOCOLS:
        components.append(base_component(
            p["ref"], p["name"], p["description"], p["locations"], p["props"],
            "protocol", {"protocolProperties": p["proto"]}))
    for m in MATERIALS:
        rcm = dict(m["rcm"])
        if rcm.get("algorithmRef") is None:
            rcm.pop("algorithmRef", None)
        for k in [k for k, v in list(rcm.items()) if v is None]:
            rcm.pop(k)
        components.append(base_component(
            m["ref"], m["name"], m["description"], m["locations"], m["props"],
            "related-crypto-material", {"relatedCryptoMaterialProperties": rcm}))

    fp = hashlib.sha256()
    for c in components:
        for occ in c["evidence"]["occurrences"]:
            p = REPO / occ["location"]
            lines = p.read_text(encoding="utf-8", errors="replace").splitlines()
            text = lines[occ["line"] - 1].strip() if 0 < occ["line"] <= len(lines) else ""
            fp.update(f"{occ['location']}:{occ['line']}:{text}\n".encode("utf-8"))
    source_fp = fp.hexdigest()
    return {
        "bomFormat": "CycloneDX",
        "specVersion": "1.7",
        "serialNumber": "urn:uuid:" + str(uuid.uuid5(uuid.NAMESPACE_URL, f"kubona-cbom-{source_fp}")),
        "version": 1,
        "metadata": {
            "timestamp": ts,
            "lifecycles": [{"phase": "discovery"}],
            "component": {
                "type": "application",
                "bom-ref": "kubona-platform",
                "name": "kubona",
                "version": source_fp[:12],
                "description": "Kubona quantum-computing and AI science platform (Go orchestrator, Python bridge/mesh, Next.js console, Rust compiler cores).",
            },
            "properties": [
                {"name": "kubona:sourceFingerprint", "value": "sha256:" + source_fp},
                {"name": "kubona:method", "value": "static file-grounded code audit (no codebase-memory graph)"},
                {"name": "kubona:auditDate", "value": "2026-12-15"},
                {"name": "kubona:scope", "value": "tracked application source, Docker/Compose, CI/release workflows; excludes third-party binaries and operator-supplied certs"},
                {"name": "kubona:notes", "value": "See docs/crypto/CRYPTO_POLICY.md and the audit evidence for gaps."},
            ],
        },
        "components": components,
    }


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default=str(HERE / "kubona-cbom.cdx.json"))
    ap.add_argument("--contracts-out", default=str(REPO / "platform" / "contracts" / "kubona-cbom.cdx.json"))
    ap.add_argument("--check", action="store_true")
    args = ap.parse_args()
    bom = build()
    text = json.dumps(bom, indent=2, sort_keys=False) + "\n"
    out = Path(args.out)
    contracts_out = Path(args.contracts_out)
    if args.check:
        stale = []
        for target in (out, contracts_out):
            if not target.exists() or target.read_text() != text:
                stale.append(str(target))
        if stale:
            print("CBOM out of date: " + ", ".join(stale), file=sys.stderr)
            return 1
        print(f"CBOM up to date ({len(bom['components'])} assets): {out} + {contracts_out}")
        return 0
    for target in (out, contracts_out):
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text)
        print(f"wrote {target} ({len(bom['components'])} cryptographic assets)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
