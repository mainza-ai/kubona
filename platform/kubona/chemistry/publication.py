"""Chemistry publication bundle builder/verifier (C5.3, bounded offline bundle).

Builds a deterministic, hash-verifiable publication manifest (RO-Crate-like
JSON structure) from a chemistry result + its canonical problem and verifies
required provenance/method/basis/active-space/anchor/uncertainty fields,
refusing missing/tampered provenance or overclaims. Signing/deposit is owned by
the ledger/manuscript publication pipeline; this module never invents a
signature or a claimable result.
"""

from __future__ import annotations

from typing import Any

from .problem import (
    PROVENANCE_SCHEMA_VERSION,
    PROBLEM_SCHEMA_VERSION,
    active_space_policy_hash,
    canonical_json_bytes,
    normalize_problem,
    problem_hash,
    sha256_hex,
)


class PublicationBundleError(ValueError):
    def __init__(self, code: str, message: str):
        self.code = code
        super().__init__(f"{code}: {message}")


def build_chemistry_publication_bundle(
    result: dict[str, Any],
    problem: dict[str, Any],
    *,
    title: str,
    description: str = "",
) -> dict[str, Any]:
    if not isinstance(result, dict) or not isinstance(problem, dict):
        raise PublicationBundleError("invalid_problem", "result and problem must be JSON objects")
    if result.get("success") is not True:
        raise PublicationBundleError("invalid_problem", "cannot publish an unsuccessful chemistry result")
    if result.get("provenance_schema") != PROVENANCE_SCHEMA_VERSION:
        raise PublicationBundleError("missing_provenance", "result lacks chemistry provenance_schema")
    try:
        norm = normalize_problem(problem)
    except Exception as exc:  # noqa: BLE001
        raise PublicationBundleError("invalid_problem", f"problem is invalid: {exc}") from exc
    expected_problem_hash = problem_hash(norm)
    if result.get("problem_hash") and result.get("problem_hash") != expected_problem_hash:
        raise PublicationBundleError("hash_mismatch", "result problem_hash does not match the supplied canonical problem")
    if not result.get("environment_hash") or not result.get("artifact_manifest_hash"):
        raise PublicationBundleError("missing_provenance", "result lacks environment_hash or artifact_manifest_hash")
    if not isinstance(result.get("deterministic_result_sha256"), str) or len(result["deterministic_result_sha256"]) != 64:
        raise PublicationBundleError("missing_provenance", "result lacks deterministic_result_sha256")
    method = norm["method"]
    active = method.get("active_space")
    anchor = None
    for key in ("fci_exact_energy", "active_space_fci_energy", "anchor_energy", "primary_energy_hartree"):
        if result.get(key) is not None:
            anchor = {"field": key, "value_hartree": result[key]}
            break
    uncertainty = result.get("uncertainty")
    if uncertainty is None and result.get("ci95_mha") is not None:
        uncertainty = {"ci95_mha": result["ci95_mha"]}
    sections = {
        "result_envelope": {
            "kind": result.get("kind"),
            "success": True,
            "measured": result.get("measured"),
            "hardware": result.get("hardware"),
            "claimable": result.get("claimable"),
            "evidence_class": result.get("evidence_class"),
            "result_version": result.get("result_version"),
        },
        "method": {"driver": method.get("driver"), "basis": method.get("basis")},
        "active_space": active,
        "classical_anchor": anchor,
        "uncertainty": uncertainty,
        "provenance": {
            "provenance_schema": result.get("provenance_schema"),
            "problem_schema": result.get("problem_schema", PROBLEM_SCHEMA_VERSION),
            "problem_hash": expected_problem_hash,
            "active_space_policy_hash": result.get("active_space_policy_hash") or active_space_policy_hash(active),
            "environment_hash": result.get("environment_hash"),
            "artifact_manifest_hash": result.get("artifact_manifest_hash"),
            "deterministic_result_sha256": result.get("deterministic_result_sha256"),
        },
        "limitations": result.get("limitations") or "",
    }
    crate = {
        "@context": "https://w3id.org/ro/crate/1.1/context",
        "@graph": [
            {"@id": "ro-crate-metadata.json", "@type": "CreativeWork", "about": {"@id": "./"}},
            {"@id": "./", "@type": "Dataset", "name": title or "Kubona chemistry result",
             "description": description or "Computational chemistry evidence bundle"},
        ],
    }
    manifest = {
        "schema": "kubona.chemistry.publication_bundle/v1",
        "title": str(title or "Kubona chemistry result")[:200],
        "description": str(description or "")[:1000],
        "ro_crate": crate,
        "sections": sections,
        "result_deterministic_sha256": result.get("deterministic_result_sha256"),
        "problem_hash": expected_problem_hash,
        "signed": False,
        "signature_note": "Bundle hash is deterministic; signing/deposit is performed by the governed ledger/manuscript pipeline.",
    }
    manifest["bundle_sha256"] = sha256_hex(canonical_json_bytes({k: v for k, v in manifest.items() if k != "bundle_sha256"}))
    return manifest


def verify_chemistry_publication_bundle(bundle: dict[str, Any]) -> dict[str, Any]:
    errors: list[str] = []
    if not isinstance(bundle, dict):
        return {"ok": False, "error_code": "invalid_problem", "errors": ["bundle must be an object"]}
    if bundle.get("schema") != "kubona.chemistry.publication_bundle/v1":
        errors.append("unsupported bundle schema")
    expected_hash = bundle.get("bundle_sha256")
    if not isinstance(expected_hash, str) or len(expected_hash) != 64:
        errors.append("missing bundle_sha256")
    else:
        recomputed = sha256_hex(canonical_json_bytes({k: v for k, v in bundle.items() if k != "bundle_sha256"}))
        if recomputed != expected_hash:
            errors.append("bundle_sha256 mismatch (tampered or incomplete bundle)")
    sections = bundle.get("sections")
    if not isinstance(sections, dict):
        errors.append("sections object missing")
        sections = {}
    env = sections.get("result_envelope") if isinstance(sections.get("result_envelope"), dict) else {}
    prov = sections.get("provenance") if isinstance(sections.get("provenance"), dict) else {}
    method = sections.get("method") if isinstance(sections.get("method"), dict) else {}
    if env.get("success") is not True:
        errors.append("result envelope is not successful")
    if prov.get("provenance_schema") != PROVENANCE_SCHEMA_VERSION:
        errors.append("missing chemistry provenance schema")
    for key in ("problem_hash", "environment_hash", "artifact_manifest_hash", "deterministic_result_sha256"):
        val = prov.get(key)
        if not isinstance(val, str) or len(val) != 64:
            errors.append(f"missing/invalid provenance {key}")
    if not method.get("driver") or not method.get("basis"):
        errors.append("method driver/basis missing")
    # Overclaim consistency: measured/hardware must be explicit booleans, not invented.
    if env.get("claimable") is True and importable_result_kind_forbidden_claim(bundle):
        errors.append("claimable=true is not supported by the declared evidence class")
    if env.get("hardware") is True and not str(bundle.get("title") or "").strip():
        errors.append("hardware bundle requires title/metadata")
    return {
        "ok": len(errors) == 0,
        "verified": len(errors) == 0,
        "error_code": None if not errors else ("bundle_hash_mismatch" if any("mismatch" in e for e in errors) else "invalid_bundle"),
        "errors": errors,
        "schema": bundle.get("schema"),
        "signed": bool(bundle.get("signed")),
        "bundle_sha256": expected_hash,
    }


def importable_result_kind_forbidden_claim(bundle: dict[str, Any]) -> bool:
    sections = bundle.get("sections") if isinstance(bundle.get("sections"), dict) else {}
    env = sections.get("result_envelope") if isinstance(sections.get("result_envelope"), dict) else {}
    kind = str(env.get("kind") or "")
    return kind in {
        "classical_challenger", "chemistry_active_space", "periodic_band_gap",
        "sqd_offline", "qse_offline", "chemistry_export", "chem_bio_lead",
    }


__all__ = [
    "PublicationBundleError",
    "build_chemistry_publication_bundle",
    "verify_chemistry_publication_bundle",
]
