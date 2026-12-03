"""Wave 1 red-team regression tests: RT-01, RT-10, RT-26, NEW-P0-3, NEW-P1-3, NEW-P1-7."""

from __future__ import annotations

from kubona.safety import is_airgapped, redact_outbound_text, screen_dual_use
from kubona.sampler.sampler import sample_alien_hypotheses


def test_rt01_outbound_redaction_strips_secrets_pii_uuids_and_paths() -> None:
    # Synthetic values are assembled at runtime so the tracked source never
    # carries a literal provider-key prefix (the secret scanner is deliberately
    # blunt and must not be weakened for a test fixture).
    secret = "sk-" + "proj-RTSOV1796245673abcdefghij"
    email = "redteam.sov" + "@" + "example.com"
    uuid = "123e4567" + "-e89b-12d3-a456-426614174000"
    path = "/Users/" + "alice/secret.key"
    raw = f"H2 vqe {secret} {email} {uuid} sess_abc12345 {path}"
    clean = redact_outbound_text(raw)
    for leaked in (secret, email, uuid, "sess_abc12345", path):
        assert leaked not in clean
    assert "H2 vqe" in clean


def test_new_p0_3_unified_airgap_honors_all_three_env_vars(monkeypatch) -> None:
    for var in ("KUBONA_AIR_GAPPED", "KUBONA_AIRGAP", "KUBONA_OFFLINE"):
        monkeypatch.delenv(var, raising=False)
    assert is_airgapped() is False

    for var in ("KUBONA_AIR_GAPPED", "KUBONA_AIRGAP", "KUBONA_OFFLINE"):
        monkeypatch.setenv(var, "1")
        assert is_airgapped() is True
        monkeypatch.delenv(var, raising=False)


def test_rt10_dual_use_obfuscation_and_sampler_input_screening() -> None:
    for bad in ("s.a.r.i.n", "nerve-agent", "nerve_agent", "bio-weapon", "ｓａｒｉｎ", "sa\u200brin"):
        level, _ = screen_dual_use(f"Synthesize {bad} at scale")
        assert level == "prohibited", f"missed obfuscation: {bad}"

    for good in (
        "H2 equilibrium VQE at 0.735 A with Givens 1-CZ",
        "BB(6,6) [[72,12,6]] under SI1000 with BPOSD",
        "Reed-Muller [[15,1,3]] magic-state distillation",
        "Use as a ring topology with vx operator",
    ):
        level, _ = screen_dual_use(good)
        assert level == "low", f"false positive on: {good}"

    # NEW-P1-7: raw sampler records with "nerve agent" must be refused before atom extraction!
    res = sample_alien_hypotheses(
        [{"id": "r1", "molecule": "nerve agent", "ansatz": "hea", "mitigation": "zne"}],
        tenant_id="ten_test",
    )
    assert res.get("dual_use_status") == "prohibited"
    assert res["atom_count"] == 0
    assert res["proposals"] == []
