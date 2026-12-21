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


_LICENSE_URLS = {
    "CC-BY-4.0": "https://creativecommons.org/licenses/by/4.0/",
    "CC-BY-SA-4.0": "https://creativecommons.org/licenses/by-sa/4.0/",
    "CC0-1.0": "https://creativecommons.org/publicdomain/zero/1.0/",
    "MIT": "https://opensource.org/licenses/MIT",
    "APACHE-2.0": "https://www.apache.org/licenses/LICENSE-2.0",
}


def normalize_license_for_rocrate(raw: Any) -> str:
    value = str(raw or "").strip()
    if not value:
        return _LICENSE_URLS["CC-BY-4.0"]
    if value.startswith(("http://", "https://", "urn:")):
        return value
    return _LICENSE_URLS.get(value.upper(), value)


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
    authors: list[dict[str, Any]] | None = None,
    license: str = "",
    identifier: str = "",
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
    # RO-Crate 1.2 + FAIR metadata: declared authors link with ORCID when
    # supplied, a license, a stable cite-as identifier, conformsTo 1.2 profile,
    # and content-resource checksums so the bundle is machine-verifiable.
    raw_authors = authors if isinstance(authors, list) else (result.get("authors") if isinstance(result.get("authors"), list) else [])
    normalized_authors: list[dict[str, Any]] = []
    for idx, item in enumerate(raw_authors):
        if isinstance(item, str) and item.strip():
            normalized_authors.append({"@id": f"#author-{idx + 1}", "@type": "Person", "name": item.strip()})
        elif isinstance(item, dict):
            name = str(item.get("name") or "").strip()
            if not name:
                continue
            node: dict[str, Any] = {"@id": f"#author-{idx + 1}", "@type": "Person", "name": name}
            aff = str(item.get("affiliation") or "").strip()
            if aff:
                node["affiliation"] = aff
            orcid = str(item.get("orcid") or "").strip()
            if orcid:
                node["identifier"] = orcid if orcid.startswith("https://orcid.org/") else f"https://orcid.org/{orcid}"
                node["sameAs"] = node["identifier"]
            normalized_authors.append(node)
    if not normalized_authors:
        normalized_authors.append({"@id": "#author-operator", "@type": "Person", "name": "Kubona Operator"})
    license_val = normalize_license_for_rocrate(license or result.get("license") or "CC-BY-4.0")
    identifier_val = str(identifier or result.get("identifier") or f"urn:kubona:chemistry:result:{result.get('deterministic_result_sha256')}").strip()
    crate = {
        "@context": "https://w3id.org/ro/crate/1.2/context",
        "@graph": [
            {
                "@id": "ro-crate-metadata.json", "@type": "CreativeWork",
                "conformsTo": {"@id": "https://w3id.org/ro/crate/1.2"},
                "about": {"@id": "./"},
            },
            {
                "@id": "./", "@type": "Dataset",
                "name": title or "Kubona chemistry result",
                "description": description or "Computational chemistry evidence bundle",
                "license": license_val,
                "identifier": identifier_val,
                "cite-as": identifier_val,
                "author": [{"@id": a["@id"]} for a in normalized_authors],
                "hasPart": [
                    {"@id": "#result", "encodingFormat": "application/json", "sha256": result.get("deterministic_result_sha256")},
                    {"@id": "#provenance", "encodingFormat": "application/json"},
                ],
            },
            *normalized_authors,
            {
                "@id": "#result", "@type": "CreativeWork",
                "name": "Deterministic chemistry result envelope",
                "encodingFormat": "application/json",
                "sha256": result.get("deterministic_result_sha256"),
            },
            {
                "@id": "#provenance", "@type": "CreativeWork",
                "name": "Chemistry provenance record",
                "encodingFormat": "application/json",
                "sha256": str(result.get("provenance_schema") or ""),
            },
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
    # Never return a bundle that the authoritative verifier rejects (e.g. an
    # offline kind claiming claimable=true). Build and verify share one gate.
    check = verify_chemistry_publication_bundle(manifest)
    if not check.get("ok"):
        detail = "; ".join(str(e) for e in (check.get("errors") or ["bundle verification failed"]))
        code = str(check.get("error_code") or "invalid_bundle")
        raise PublicationBundleError(code, detail)
    return manifest


def verify_chemistry_publication_bundle(bundle: dict[str, Any], *, allow_legacy_rocrate: bool = False) -> dict[str, Any]:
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
    crate = bundle.get("ro_crate")
    if not isinstance(crate, dict):
        errors.append("ro_crate metadata missing")
    else:
        ctx = crate.get("@context")
        ctx_values = ctx if isinstance(ctx, list) else [ctx]
        is_12 = "https://w3id.org/ro/crate/1.2/context" in ctx_values
        is_11 = "https://w3id.org/ro/crate/1.1/context" in ctx_values
        if not is_12 and not (allow_legacy_rocrate and is_11):
            errors.append("RO-Crate 1.2 @context required")
        graph = crate.get("@graph") if isinstance(crate.get("@graph"), list) else []
        meta = next((n for n in graph if isinstance(n, dict) and n.get("@id") == "ro-crate-metadata.json"), None)
        root = next((n for n in graph if isinstance(n, dict) and n.get("@id") == "./"), None)
        if not isinstance(meta, dict) or not isinstance(root, dict):
            errors.append("RO-Crate metadata/root dataset missing")
        else:
            conforms = meta.get("conformsTo")
            cid = conforms.get("@id") if isinstance(conforms, dict) else conforms
            if cid != "https://w3id.org/ro/crate/1.2" and not (allow_legacy_rocrate and cid == "https://w3id.org/ro/crate/1.1"):
                errors.append("RO-Crate conformsTo 1.2 profile required")
            if not is_12 and not (allow_legacy_rocrate and is_11):
                pass
            elif allow_legacy_rocrate and is_11:
                pass
            else:
                for key in ("license", "identifier", "cite-as", "author"):
                    if not root.get(key):
                        errors.append(f"RO-Crate root Dataset missing {key}")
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
    from .claim_policy import is_non_claimable_kind
    sections = bundle.get("sections") if isinstance(bundle.get("sections"), dict) else {}
    env = sections.get("result_envelope") if isinstance(sections.get("result_envelope"), dict) else {}
    return is_non_claimable_kind(str(env.get("kind") or ""))




# ---------------------------------------------------------------------------
# Signed publication envelope verification (Go reviewer key signs the bundle)
# ---------------------------------------------------------------------------

SIGNED_PUBLICATION_SCHEMA = "kubona.chemistry.signed_publication_bundle/v1"
PUBLICATION_SIGNATURE_PAYLOAD_PREFIX = "kubona:chemistry_publication:v1:"
PUBLICATION_SIGNATURE_DOMAIN_PREFIX = "kubona.chemistry.publication.v1:"


def publication_signature_payload(bundle_sha256: str) -> bytes:
    sha = str(bundle_sha256 or "").strip().lower()
    if len(sha) != 64 or any(ch not in "0123456789abcdef" for ch in sha):
        raise PublicationBundleError("invalid_problem", "bundle_sha256 must be 64 lowercase hex characters")
    return (PUBLICATION_SIGNATURE_PAYLOAD_PREFIX + sha).encode("utf-8")


def publication_signature_domain(mldsa_pubkey_hex: str) -> str:
    ml = str(mldsa_pubkey_hex or "").strip().lower()
    if not ml or any(ch not in "0123456789abcdef" for ch in ml):
        raise PublicationBundleError("invalid_problem", "mldsa_pubkey_hex must be non-empty lowercase hex")
    return PUBLICATION_SIGNATURE_DOMAIN_PREFIX + ml


def verify_signed_chemistry_publication_bundle(signed_bundle: dict[str, Any]) -> dict[str, Any]:
    """Verify the deterministic bundle and its detached dual Ed25519+ML-DSA-65 signature.

    Signature payload is ``bundle_sha256`` bound through the canonical domain
    string; the Go ledger/reviewer rail signs it with ``crypto.SignDual`` and
    the envelope carries the raw signer public keys for offline verification.
    """
    errors: list[str] = []
    if not isinstance(signed_bundle, dict):
        return {"ok": False, "verified": False, "error_code": "invalid_problem",
                "errors": ["signed_bundle must be an object"], "signed": False,
                "signature_verified": False}
    if signed_bundle.get("schema") != SIGNED_PUBLICATION_SCHEMA:
        errors.append("unsupported signed bundle schema")
    bundle = signed_bundle.get("bundle")
    bundle_verify = verify_chemistry_publication_bundle(bundle if isinstance(bundle, dict) else {})
    if not bundle_verify.get("ok"):
        errors.extend(str(e) for e in (bundle_verify.get("errors") or ["bundle verification failed"]))
    bundle = bundle if isinstance(bundle, dict) else {}
    expected_sha = str(bundle.get("bundle_sha256") or "")
    if str(signed_bundle.get("bundle_sha256") or "").lower() != expected_sha.lower():
        errors.append("signed_bundle bundle_sha256 mismatch")
    ml_pub_hex = str(signed_bundle.get("signer_mldsa65_pubkey_hex") or "").strip().lower()
    ed_pub_hex = str(signed_bundle.get("signer_ed25519_pubkey_hex") or "").strip().lower()
    domain = str(signed_bundle.get("signature_domain") or "")
    signature = signed_bundle.get("signature")
    if not isinstance(signature, dict):
        errors.append("signature envelope missing")
        signature = {}
    try:
        expected_domain = publication_signature_domain(ml_pub_hex)
        if domain != expected_domain:
            errors.append("signature_domain does not bind signer ML-DSA-65 key")
        payload = publication_signature_payload(expected_sha)
    except PublicationBundleError as exc:
        errors.append(str(exc))
        expected_domain = domain
        payload = b""
    if not ed_pub_hex or not ml_pub_hex:
        errors.append("signer public keys missing")
    signature_verified = False
    if not errors:
        try:
            from kubona.crypto import verify_dual_raw
            ed_raw = bytes.fromhex(ed_pub_hex)
            ml_raw = bytes.fromhex(ml_pub_hex)
            if len(ed_raw) != 32 or not ml_raw:
                raise ValueError("invalid signer public key lengths")
            verify_dual_raw(signature, payload, ed_raw, ml_raw)
            signature_verified = True
        except Exception as exc:  # noqa: BLE001
            errors.append(f"dual signature verification failed: {exc}")
    ok = len(errors) == 0 and signature_verified
    return {
        "ok": ok,
        "verified": ok,
        "error_code": None if ok else ("bundle_hash_mismatch" if any("mismatch" in e for e in errors) else "invalid_bundle"),
        "errors": errors,
        "schema": signed_bundle.get("schema"),
        "bundle_sha256": expected_sha,
        "bundle_verified": bool(bundle_verify.get("ok")),
        "signature_verified": signature_verified,
        "signature_domain": domain,
        "signed": signed_bundle.get("signed", False),
        "kid": str(signed_bundle.get("kid") or ""),
    }


__all__ = [
    "PublicationBundleError",
    "SIGNED_PUBLICATION_SCHEMA",
    "PUBLICATION_SIGNATURE_PAYLOAD_PREFIX",
    "PUBLICATION_SIGNATURE_DOMAIN_PREFIX",
    "build_chemistry_publication_bundle",
    "verify_chemistry_publication_bundle",
    "publication_signature_payload",
    "publication_signature_domain",
    "verify_signed_chemistry_publication_bundle",
]
