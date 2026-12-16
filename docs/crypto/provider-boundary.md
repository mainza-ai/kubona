# Provider boundary and client-side encryption / HE decision

**Status:** implemented scrub/telemetry helpers 2026-12-16; client-side
encryption / homomorphic-encryption decision recorded (not a default path).

## Implemented boundary controls

- Shared helper `platform/kubona/safety/provider_boundary.py`:
  - `opaque_job_ref()` creates random provider-facing job/display references
    with no session/tenant IDs (`job-<16 hex>`).
  - `scrub_provider_label()` strips session/tenant/lab IDs, UUIDs, internal
    paths, secrets, and caller-supplied sensitive terms (e.g. molecule names)
    before any provider-facing label is emitted.
  - `scrub_llm_prompts()` is the single LLM text scrub used by both the
    OpenAI-compatible and Ollama adapters (credentials, PII, UUIDs, internal
    IDs, local paths, bounded length).
  - `safe_outbound_log_metadata()` allowlists only provider, endpoint host,
    purpose, payload byte count, truncated content SHA-256, and negotiated TLS
    group — never headers, tokens, prompts, or raw payloads.
- Provider QPU submissions send only circuit/ISA payload plus shots; Qiskit
  Runtime calls in `platform/kubona/providers/qiskit_provider.py` pass no
  tenant/session/molecule labels or job names.
- Atlas asset uploads use opaque UUID filenames (already landed) and guard
  redirects/content-type/size on the image proxy.
- Provider TLS probe + baseline regression file (`provider-tls-baseline.json`)
  detect negotiated-group downgrades; Go HF downloads enforce optional
  `expected_sha256`.

## Checklist coverage (07 Part B.3)

| Item | Status |
|---|---|
| Replace `session_id` substrings in provider display/job names with opaque `job_ref` | DONE — `opaque_job_ref()` helper + QPU calls carry no labels; Atlas filename UUID |
| Strip tenant/user/agent/molecule names unless explicit opt-in | DONE — `scrub_provider_label(..., sensitive_terms=...)`; tested |
| LLM: only needed messages, redact secrets/emails/UUIDs/internal IDs/paths, bound size | DONE — shared `scrub_llm_prompts()` in both Python adapters; Go cloud prompt screen |
| Log only metadata (provider, host, TLS group, payload size, purpose, hashed content id) | DONE — `safe_outbound_log_metadata()` allowlist; tested |
| Atlas prompt preview/edit + filename scrub | DONE — canonical prompt preview is editable in the Observatory lens UI and sent through server secret-scan/spend rails; upload filenames use opaque UUIDs |

## Client-side encryption / homomorphic-encryption (HE) decision

- **Not adopted as a default or required dependency.** Homomorphic encryption
  cannot execute today's gate-model circuits on hosted QPUs: providers must
  transpile/compile against proprietary calibration data and return
  measurement bitstrings, which would require a blind/verifiable quantum
  computation protocol that is not production-ready. FHE for LLM inference is
  orders of magnitude too slow for interactive roles and is not offered by
  the pinned local/cloud providers.
- **Proprietary chemistry posture:** keep sensitive workloads local-first
  (local simulators/air-gap) or share only hybrid-envelope-encrypted bundles
  with named recipients (`kubona.crypto.seal_envelope` /
  `kubonad envelope`). Hosted QPU/LLM jobs carry only the minimal circuit /
  redacted prompt boundary above with no molecule or tenant identifiers.
- **Research track only:** revisit client-side encrypted inference or blind
  quantum computation only if a vetted provider/API exposes a concrete
  protocol; no custom crypto or unvetted HE library enters the dependency set.
