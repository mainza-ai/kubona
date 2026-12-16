"""Provider boundary scrub checks (PQC 07 Part B.3 / PQC-EXTRA-08)."""
from __future__ import annotations

import json

from kubona.safety import (
    opaque_job_ref,
    safe_outbound_log_metadata,
    scrub_llm_prompts,
    scrub_provider_label,
)


def test_scrub_provider_label_removes_internal_identifiers_and_terms():
    raw = "sess_abc123 tenant Default Lab molecule aspirin /Users/alice/secret sk-1234567890abcdef"
    out = scrub_provider_label(raw, sensitive_terms=["aspirin", "Default Lab"])
    for forbidden in ("sess_abc123", "Default Lab", "aspirin", "/Users/alice", "sk-1234567890abcdef"):
        assert forbidden not in out
    assert "redacted" in out
    assert scrub_provider_label(" \n\t ") == "kubona"


def test_opaque_job_ref_has_no_session_or_tenant_and_is_unique():
    a, b = opaque_job_ref("qpu"), opaque_job_ref("qpu")
    assert a != b
    for value in (a, b):
        assert value.startswith("qpu-") and len(value) == 4 + 16
        assert "sess_" not in value and "tenant" not in value


def test_scrub_llm_prompts_removes_secrets_pii_and_paths():
    system, prompt = scrub_llm_prompts(
        "You are an assistant for tenant_id=acme-lab. Email bob@example.com",
        "Key sk-abcdef1234567890 leaked at /home/operator/project and sess_123456789",
    )
    joined = system + " " + prompt
    for forbidden in ("acme-lab", "bob@example.com", "sk-abcdef1234567890", "/home/operator", "sess_123456789"):
        assert forbidden not in joined
    assert len(system) <= 4000 and len(prompt) <= 4000


def test_safe_outbound_log_metadata_is_allowlisted_only():
    meta = safe_outbound_log_metadata(
        provider="openai / secret",
        endpoint="https://api.example.com/v1/chat?api_key=sk-leak",
        purpose="llm-complete",
        payload=b"secret prompt",
        tls_group="X25519MLKEM768",
    )
    assert set(meta) == {
        "provider", "endpoint_host", "purpose", "payload_bytes",
        "content_sha256", "tls_group",
    }
    assert meta["endpoint_host"] == "api.example.com"
    assert meta["payload_bytes"] == len(b"secret prompt")
    assert meta["tls_group"] == "X25519MLKEM768"
    assert "secret prompt" not in json.dumps(meta)
    assert "sk-leak" not in json.dumps(meta)
