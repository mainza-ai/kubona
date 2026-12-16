# Provider TLS Capability Matrix

Probed 2026-12-16T04:03:42Z with `OpenSSL 3.5.10 1 Dec 2026 (Library: OpenSSL 3.5.10 1 Dec 2026)` via
`python3 scripts/provider-tls-probe.py` (TLS 1.3 handshake only, zero HTTP
requests, zero credentials, zero paid spend). Nightly CI repeats the probe and
uploads the JSON artifact; `scripts/provider-tls-probe.py --strict` is the
operator gate when an endpoint must be reachable.

| Provider | Host | Negotiated posture | Group | Protocol | Cipher |
|---|---|---|---|---|---|
| openai | `api.openai.com` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_256_GCM_SHA384 |
| anthropic | `api.anthropic.com` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_256_GCM_SHA384 |
| google-gemini | `generativelanguage.googleapis.com` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_256_GCM_SHA384 |
| nvidia-nim | `integrate.api.nvidia.com` | classical-only (downgrade) | classical (not printed) | TLSv1.3 | TLS_AES_128_GCM_SHA256 |
| xai | `api.x.ai` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_256_GCM_SHA384 |
| mistral | `api.mistral.ai` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_256_GCM_SHA384 |
| openrouter | `openrouter.ai` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_256_GCM_SHA384 |
| worldlabs-atlas | `api.atlas-beta.worldlabs.ai` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_256_GCM_SHA384 |
| zenodo | `zenodo.org` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_256_GCM_SHA384 |
| huggingface | `huggingface.co` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_128_GCM_SHA256 |
| github-api | `api.github.com` | classical-only (downgrade) | classical (not printed) | TLSv1.3 | TLS_AES_128_GCM_SHA256 |
| ibm-quantum-iam | `iam.cloud.ibm.com` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_256_GCM_SHA384 |
| lacuna | `lacuna.tiptreesystems.com` | hybrid | X25519MLKEM768 | TLSv1.3 | TLS_AES_256_GCM_SHA384 |

Notes:
- Hybrid = `X25519MLKEM768` negotiated with the client offering the hybrid
  group first.
- Classical-only entries are recorded downgrades (NVIDIA NIM and GitHub API
  completed TLS 1.3 without hybrid key exchange at probe time). Per policy
  this is an observable downgrade, not a Kubona build failure; minimize egress
  and re-probe nightly.
- Atlas is opt-in (`KUBONA_ATLAS_ENABLED=1`) and its API base URL override is
  validated HTTPS-only by `pkg/egress.ValidateURL`.
