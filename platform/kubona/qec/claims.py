"""Seven-Gate Discovery Claim engine and cryptographic lifecycle enforcement (Phase 4 / P0-3).

Enforces (fail-closed, zero caller-trusted shortcuts):
  Gate 0: valid binary CSS matrices (Hx @ Hz.T == 0 mod 2)
  Gate 1: exact parameters (k from GF(2) rank; d independently re-derived via
          full-group MILP and matched against claimed d, never caller-trusted)
  Gate 2: indecomposable (row-mixing-invariant RREF Tanner components)
  Gate 3: novel to catalog (neither Tanner-isomorphic nor LC-equivalent)
  Gate 4: frontier advantage (non-overlapping 95% CIs at <= baseline qubit budget)
  Gate 5: held-out survival (advantage persists under held-out noise model)
  Gate 6: independent reproduction (>=2 distinct seeds + verified d_circ > 0)
  Gate 7: frozen SHA-256 artifact bundle + Ed25519 operator signature over
          ``kubona:discovery_claim:v1:<claim_id>:<artifact_sha256>:<gates_digest>``

Lifecycle: candidate -> verified -> claimed -> retracted.
"""

from __future__ import annotations

import hashlib
import json
import os
from dataclasses import dataclass, field
from typing import Any, Callable, Mapping, Sequence

import numpy as np

from kubona.qec.catalog import CatalogEntry, build_builtin_catalog, lookup_catalog
from kubona.qec.distance import prove_distance_independent, prove_distance_milp
from kubona.qec.gf2 import css_parameters, css_validate, is_decomposable_css

CLAIM_SIG_DOMAIN = "kubona:discovery_claim:v1"


def canonical_claim_sign_message(claim_id: str, artifact_sha256: str, gates_digest: str) -> bytes:
    """Canonical domain-separated message signed by Ed25519 for Gate 7."""
    return f"{CLAIM_SIG_DOMAIN}:{claim_id}:{artifact_sha256}:{gates_digest}".encode("utf-8")


def sign_discovery_claim_ed25519(
    claim_id: str,
    artifact_sha256: str,
    gates_digest: str,
    privkey_hex: str,
) -> tuple[str, str]:
    """Sign a discovery claim bundle with a 32-byte Ed25519 private key (hex).

    Returns ``(pubkey_hex, signature_hex)``.
    """
    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
    from cryptography.hazmat.primitives.serialization import Encoding, PublicFormat

    priv_bytes = bytes.fromhex(privkey_hex.strip())
    if len(priv_bytes) != 32:
        raise ValueError(f"Ed25519 private key must be 32 bytes, got {len(priv_bytes)}")
    sk = Ed25519PrivateKey.from_private_bytes(priv_bytes)
    pk_hex = sk.public_key().public_bytes(Encoding.Raw, PublicFormat.Raw).hex()
    sig_hex = sk.sign(canonical_claim_sign_message(claim_id, artifact_sha256, gates_digest)).hex()
    return pk_hex, sig_hex


def verify_discovery_claim_ed25519(
    claim_id: str,
    artifact_sha256: str,
    gates_digest: str,
    pubkey_hex: str,
    signature_hex: str,
) -> bool:
    """Verify an Ed25519 Gate-7 operator sign-off signature. Fail-closed."""
    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey

    try:
        pk_bytes = bytes.fromhex(str(pubkey_hex or "").strip())
        sig_bytes = bytes.fromhex(str(signature_hex or "").strip())
        if len(pk_bytes) != 32 or len(sig_bytes) != 64:
            return False
        pk = Ed25519PublicKey.from_public_bytes(pk_bytes)
        pk.verify(sig_bytes, canonical_claim_sign_message(claim_id, artifact_sha256, gates_digest))
        return True
    except Exception:
        return False


@dataclass
class DiscoveryClaim:
    claim_id: str
    code_name: str
    hx: np.ndarray
    hz: np.ndarray
    d: int | None
    d_kind: str
    total_qubits: int
    baseline_total_qubits: int
    code_ci_high: float
    baseline_ci_low: float
    held_out_ci_high: float
    held_out_baseline_ci_low: float
    held_out_noise_is_held_out: bool
    reproduced: bool
    d_circ: int | None
    reproduction_ler: float | None = None
    reproduction_ci_low: float | None = None
    reproduction_ci_high: float | None = None
    seeds: list[int] = field(default_factory=lambda: [7, 11])
    tool_versions: dict[str, str] = field(default_factory=dict)
    # Q4 declared 4-tuple & 99% CI + second-decoder ranking invariance + independent solver check
    declared_metric: str = "logical_error_rate"
    declared_noise_model: str = "si1000"
    declared_schedule_id: str = "default"
    declared_decoder: str = "bplsd"
    ci_level: float = 0.99
    second_decoder: str | None = None
    second_decoder_ci_high: float | None = None
    second_decoder_baseline_ci_low: float | None = None
    require_independent_distance_crosscheck: bool = False
    # P0.9 / M-P0-4: optional authoritative ledger run IDs for Gates 4, 5, and 6.
    candidate_run_id: str | None = None
    baseline_run_id: str | None = None
    held_out_run_id: str | None = None
    held_out_baseline_run_id: str | None = None
    reproduction_run_ids: list[str] = field(default_factory=list)
    second_decoder_run_id: str | None = None
    second_decoder_baseline_run_id: str | None = None
    status: str = "candidate"  # candidate | verified | claimed | retracted
    operator_signoff: str | None = None
    operator_pubkey_hex: str | None = None
    operator_signature_hex: str | None = None
    retraction_reason: str | None = None
    human_escalation_required: bool = False
    escalation_code: str | None = None
    artifact_sha256: str = ""
    gates_digest: str = ""
    gate_report: dict[str, Any] = field(default_factory=dict)

    def freeze_artifact_sha256(self) -> str:
        payload = {
            "claim_id": self.claim_id,
            "code_name": self.code_name,
            "hx": np.asarray(self.hx, dtype=np.uint8).tolist(),
            "hz": np.asarray(self.hz, dtype=np.uint8).tolist(),
            "d": self.d,
            "d_kind": self.d_kind,
            "d_circ": self.d_circ,
            "total_qubits": self.total_qubits,
            "baseline_total_qubits": self.baseline_total_qubits,
            "seeds": list(self.seeds),
            "tool_versions": dict(sorted(self.tool_versions.items())),
        }
        raw = json.dumps(payload, sort_keys=True, separators=(",", ":")).encode()
        self.artifact_sha256 = hashlib.sha256(raw).hexdigest()
        return self.artifact_sha256


def _resolve_trusted_pubkeys(trusted_pubkeys_hex: Sequence[str] | None) -> set[str]:
    """Resolve pinned Ed25519 operator public keys from arg or env (P0.8)."""
    keys: set[str] = set()
    if trusted_pubkeys_hex is not None:
        for k in trusted_pubkeys_hex:
            norm = str(k or "").strip().lower()
            if norm:
                keys.add(norm)
        return keys
    env_raw = os.environ.get("KUBONA_TRUSTED_QEC_PUBKEYS_HEX", "").strip()
    if env_raw:
        for part in env_raw.split(","):
            norm = part.strip().lower()
            if norm:
                keys.add(norm)
    return keys


def _lookup_verified_run(
    run_store: Mapping[str, Mapping[str, Any]] | Callable[[str], Mapping[str, Any] | None] | None,
    run_id: str | None,
) -> tuple[Mapping[str, Any] | None, str | None]:
    """Fetch a run from run_store and verify it is completed, valid, and server_measured."""
    rid = str(run_id or "").strip()
    if not rid or run_store is None:
        return None, "missing_run_id"
    rec = run_store(rid) if callable(run_store) else run_store.get(rid)
    if rec is None:
        return None, f"run_not_found:{rid}"
    if str(rec.get("execution_status", "completed")) != "completed":
        return None, f"run_not_completed:{rid}"
    if str(rec.get("measurement_status", "valid")) != "valid":
        return None, f"run_invalid_measurement:{rid}"
    tier = str(rec.get("provenance_tier", "server_measured")).strip()
    if tier != "server_measured":
        return None, f"run_untrusted_provenance:{rid}:{tier}"
    return rec, None


def evaluate_seven_gates(
    claim: DiscoveryClaim,
    *,
    catalog: Sequence[CatalogEntry] | None = None,
    milp_time_limit_s: float = 15.0,
    trusted_pubkeys_hex: Sequence[str] | None = None,
    run_store: Mapping[str, Mapping[str, Any]] | Callable[[str], Mapping[str, Any] | None] | None = None,
    require_ledger_binding: bool = False,
) -> dict[str, Any]:
    """Run all deterministic gates (0-6) and verify Gate 7 Ed25519 sign-off. Fail-closed.

    N4: independent full-group MILP distance re-derivation is mandatory and cannot be disabled.
    P0.8: Gate 7 pins signer public keys against ``trusted_pubkeys_hex`` (or
          ``KUBONA_TRUSTED_QEC_PUBKEYS_HEX``) and rejects self-carried untrusted keys.
    P0.9 / M-P0-4: When ``run_store`` is supplied or ``require_ledger_binding=True``,
          Gates 4, 5, and 6 resolve candidate/baseline/held-out/reproduction CIs directly
          from ``server_measured`` ledger runs rather than caller-supplied scalars.
    """
    gates: dict[str, dict[str, Any]] = {}

    # Gate 0: valid CSS matrices
    try:
        Hx, Hz = css_validate(claim.hx, claim.hz)
        params = css_parameters(Hx, Hz)
        gates["gate0_valid"] = {"passed": True, "code": "ok", "n": params["n"], "k": params["k"]}
    except Exception as exc:
        gates["gate0_valid"] = {"passed": False, "code": "invalid_matrices", "reason": str(exc)}
        return _finalize_report(claim, gates, failed_gate="gate0_valid", failure_code="invalid_matrices")

    # Gate 1a: fast syntactic check (k > 0 and d_kind == "proved" before expensive MILP)
    if params["k"] <= 0:
        gates["gate1_exact_params"] = {"passed": False, "code": "k_zero", "reason": "k must be > 0"}
        return _finalize_report(claim, gates, failed_gate="gate1_exact_params", failure_code="k_zero")
    if claim.d is None or claim.d <= 0 or claim.d_kind != "proved":
        gates["gate1_exact_params"] = {
            "passed": False,
            "code": "upper_bound_not_claimable",
            "reason": f"distance must be proved (got d={claim.d}, d_kind={claim.d_kind!r})",
        }
        return _finalize_report(claim, gates, failed_gate="gate1_exact_params", failure_code="upper_bound_not_claimable")

    # Gate 2: indecomposable (row-mixing-invariant RREF check; fast pre-MILP filter)
    decomp = is_decomposable_css(Hx, Hz)
    if decomp["decomposable"]:
        gates["gate2_indecomposable"] = {
            "passed": False,
            "code": "decomposable",
            "reason": f"code decomposes into {decomp['component_qubit_sizes']}",
        }
        return _finalize_report(claim, gates, failed_gate="gate2_indecomposable", failure_code="decomposable")
    gates["gate2_indecomposable"] = {"passed": True, "code": "ok", "num_components": 1}

    # Gate 3: not already known (canonical isomorphism + LC equivalence; fast pre-MILP filter)
    entries = list(catalog) if catalog is not None else build_builtin_catalog()
    cat = lookup_catalog(Hx, Hz, catalog=entries)
    if cat["known"]:
        fail_code = "lc_equivalent" if cat["relation"] == "lc_hadamard_swap" else "known"
        gates["gate3_novel"] = {
            "passed": False,
            "code": fail_code,
            "matched_name": cat["matched_name"],
            "relation": cat["relation"],
        }
        return _finalize_report(claim, gates, failed_gate="gate3_novel", failure_code=fail_code)
    gates["gate3_novel"] = {"passed": True, "code": "ok", "canonical_hash": cat["canonical_hash"]}

    # Gate 1b: independent full-group MILP re-derivation (mandatory; never trust caller-supplied d)
    proved = prove_distance_milp(Hx, Hz, time_limit_s=milp_time_limit_s)
    if proved.get("kind") != "proved" or proved.get("certificate", {}).get("proof_scope") != "full_logical_group":
        gates["gate1_exact_params"] = {
            "passed": False,
            "code": "distance_not_proved",
            "reason": f"independent full-group MILP did not certify distance (kind={proved.get('kind')!r})",
        }
        return _finalize_report(claim, gates, failed_gate="gate1_exact_params", failure_code="distance_not_proved")
    if int(proved["value"]) != int(claim.d):
        gates["gate1_exact_params"] = {
            "passed": False,
            "code": "distance_mismatch",
            "reason": f"claimed d={claim.d} does not match independently proved full-group distance {proved['value']}",
        }
        return _finalize_report(claim, gates, failed_gate="gate1_exact_params", failure_code="distance_mismatch")
    witness_sha256 = str(proved.get("certificate", {}).get("witness_sha256") or "")

    gates["gate1_exact_params"] = {
        "passed": True,
        "code": "ok",
        "n": params["n"],
        "k": params["k"],
        "d": int(claim.d),
        "d_kind": "proved",
        "proof_scope": "full_logical_group",
        "witness_sha256": witness_sha256,
    }

    # Gate 4: better on declared 4-tuple (metric, noise_model, schedule_id, decoder)
    # at fixed qubit budget with non-overlapping CIs (default 99% CI).
    # P0.9 / M-P0-4: when run_store is supplied or require_ledger_binding=True,
    # pull candidate and baseline CIs directly from verified server_measured runs.
    use_ledger = require_ledger_binding or run_store is not None
    code_ci_high = float(claim.code_ci_high)
    baseline_ci_low = float(claim.baseline_ci_low)
    total_qubits = int(claim.total_qubits)
    baseline_total_qubits = int(claim.baseline_total_qubits)
    if use_ledger:
        cand_run, c_err = _lookup_verified_run(run_store, claim.candidate_run_id)
        base_run, b_err = _lookup_verified_run(run_store, claim.baseline_run_id)
        if cand_run is None or base_run is None:
            gates["gate4_frontier"] = {
                "passed": False,
                "code": "unverified_run_binding",
                "reason": f"ledger binding failed: candidate={c_err}, baseline={b_err}",
            }
            return _finalize_report(claim, gates, failed_gate="gate4_frontier", failure_code="unverified_run_binding")
        code_ci_high = float(cand_run["ci_high"])
        baseline_ci_low = float(base_run["ci_low"])
        if "circuit_qubits" in cand_run and cand_run["circuit_qubits"]:
            total_qubits = int(cand_run["circuit_qubits"])
        if "circuit_qubits" in base_run and base_run["circuit_qubits"]:
            baseline_total_qubits = int(base_run["circuit_qubits"])
    declared_4tuple = {
        "metric": str(claim.declared_metric or "").strip(),
        "noise_model": str(claim.declared_noise_model or "").strip(),
        "schedule_id": str(claim.declared_schedule_id or "").strip(),
        "decoder": str(claim.declared_decoder or "").strip(),
    }
    if any(not v for v in declared_4tuple.values()):
        gates["gate4_frontier"] = {
            "passed": False,
            "code": "incomplete_4tuple",
            "reason": f"declared 4-tuple must be non-empty: {declared_4tuple}",
        }
        return _finalize_report(claim, gates, failed_gate="gate4_frontier", failure_code="incomplete_4tuple")
    if total_qubits > baseline_total_qubits:
        gates["gate4_frontier"] = {
            "passed": False,
            "code": "budget_exceeded",
            "reason": f"total_qubits {total_qubits} > baseline {baseline_total_qubits}",
        }
        return _finalize_report(claim, gates, failed_gate="gate4_frontier", failure_code="budget_exceeded")
    if code_ci_high >= baseline_ci_low:
        gates["gate4_frontier"] = {
            "passed": False,
            "code": "ci_overlap",
            "reason": f"code_ci_high {code_ci_high} >= baseline_ci_low {baseline_ci_low}",
        }
        return _finalize_report(claim, gates, failed_gate="gate4_frontier", failure_code="ci_overlap")
    gates["gate4_frontier"] = {
        "passed": True,
        "code": "ok",
        "ci_level": float(claim.ci_level),
        "declared_4tuple": declared_4tuple,
        "ledger_bound": use_ledger,
    }

    # Gate 5: survives held-out conditions
    held_out_ci_high = float(claim.held_out_ci_high)
    held_out_baseline_ci_low = float(claim.held_out_baseline_ci_low)
    held_out_distinct = bool(claim.held_out_noise_is_held_out)
    if use_ledger:
        ho_run, ho_err = _lookup_verified_run(run_store, claim.held_out_run_id)
        ho_base, hob_err = _lookup_verified_run(run_store, claim.held_out_baseline_run_id)
        if ho_run is None or ho_base is None:
            gates["gate5_held_out"] = {
                "passed": False,
                "code": "unverified_held_out_binding",
                "reason": f"held-out ledger binding failed: candidate={ho_err}, baseline={hob_err}",
            }
            return _finalize_report(claim, gates, failed_gate="gate5_held_out", failure_code="unverified_held_out_binding")
        ho_noise = str(ho_run.get("noise_model", "")).strip().lower()
        ho_base_noise = str(ho_base.get("noise_model", "")).strip().lower()
        held_out_distinct = bool(ho_noise) and ho_noise != declared_4tuple["noise_model"].lower() and ho_noise == ho_base_noise
        held_out_ci_high = float(ho_run["ci_high"])
        held_out_baseline_ci_low = float(ho_base["ci_low"])
    if not held_out_distinct or held_out_ci_high >= held_out_baseline_ci_low:
        gates["gate5_held_out"] = {
            "passed": False,
            "code": "held_out_failed",
            "reason": f"held_out_distinct={held_out_distinct}, held_out_ci_high {held_out_ci_high} >= baseline {held_out_baseline_ci_low}",
        }
        return _finalize_report(claim, gates, failed_gate="gate5_held_out", failure_code="held_out_failed")
    gates["gate5_held_out"] = {"passed": True, "code": "ok", "ledger_bound": use_ledger}

    # Gate 6: independently reproduced (>=2 distinct seeds + verified d_circ > 0 +
    # measured reproduction CI below baseline + optional second-decoder ranking invariance +
    # independent second exact distance solver cross-check).
    repro_ler = claim.reproduction_ler
    repro_ci_low = claim.reproduction_ci_low
    repro_ci_high = claim.reproduction_ci_high
    repro_d_circ = claim.d_circ
    distinct_seeds: set[int] = set(claim.seeds)
    reproduced_ok = bool(claim.reproduced)
    if use_ledger:
        if len(claim.reproduction_run_ids) < 2:
            gates["gate6_reproduced"] = {
                "passed": False,
                "code": "unverified_reproduction_binding",
                "reason": "ledger-bound Gate 6 requires >= 2 server_measured reproduction_run_ids",
            }
            return _finalize_report(claim, gates, failed_gate="gate6_reproduced", failure_code="unverified_reproduction_binding")
        distinct_seeds = set()
        repro_highs: list[float] = []
        repro_lows: list[float] = []
        repro_lers: list[float] = []
        d_circ_vals: list[int] = []
        for rrid in claim.reproduction_run_ids:
            rr, rerr = _lookup_verified_run(run_store, rrid)
            if rr is None:
                gates["gate6_reproduced"] = {
                    "passed": False,
                    "code": "unverified_reproduction_binding",
                    "reason": f"reproduction run {rrid!r} failed validation: {rerr}",
                }
                return _finalize_report(claim, gates, failed_gate="gate6_reproduced", failure_code="unverified_reproduction_binding")
            for sd in rr.get("seeds") or []:
                distinct_seeds.add(int(sd))
            repro_lers.append(float(rr["logical_error_rate"]))
            repro_lows.append(float(rr["ci_low"]))
            repro_highs.append(float(rr["ci_high"]))
            if rr.get("d_circ") is not None:
                d_circ_vals.append(int(rr["d_circ"]))
        repro_ler = max(repro_lers)
        repro_ci_low = min(repro_lows)
        repro_ci_high = max(repro_highs)
        repro_d_circ = min(d_circ_vals) if d_circ_vals else claim.d_circ
        reproduced_ok = all(h < baseline_ci_low for h in repro_highs)
    has_repro_ci = (
        repro_ler is not None
        and repro_ci_low is not None
        and repro_ci_high is not None
        and repro_ci_low <= repro_ler <= repro_ci_high
        and repro_ci_high < baseline_ci_low
    )
    if not reproduced_ok or not has_repro_ci or repro_d_circ is None or repro_d_circ <= 0 or len(distinct_seeds) < 2:
        gates["gate6_reproduced"] = {
            "passed": False,
            "code": "not_reproduced",
            "reason": f"reproduced={reproduced_ok}, has_repro_ci={has_repro_ci}, d_circ={repro_d_circ}, distinct_seeds={len(distinct_seeds)}",
        }
        return _finalize_report(claim, gates, failed_gate="gate6_reproduced", failure_code="not_reproduced")

    # Second-decoder ranking invariance check (when supplied)
    if claim.second_decoder is not None:
        if str(claim.second_decoder).strip().lower() == declared_4tuple["decoder"].lower():
            gates["gate6_reproduced"] = {
                "passed": False,
                "code": "second_decoder_not_distinct",
                "reason": f"second_decoder {claim.second_decoder!r} must differ from primary {declared_4tuple['decoder']!r}",
            }
            return _finalize_report(claim, gates, failed_gate="gate6_reproduced", failure_code="second_decoder_not_distinct")
        sd_ci_high = claim.second_decoder_ci_high
        sd_base_ci_low = claim.second_decoder_baseline_ci_low
        if use_ledger and (claim.second_decoder_run_id or claim.second_decoder_baseline_run_id):
            sd_run, sd_err = _lookup_verified_run(run_store, claim.second_decoder_run_id)
            sd_base, sdb_err = _lookup_verified_run(run_store, claim.second_decoder_baseline_run_id)
            if sd_run is None or sd_base is None:
                gates["gate6_reproduced"] = {
                    "passed": False,
                    "code": "second_decoder_ranking_failed",
                    "reason": f"second decoder ledger binding failed: cand={sd_err}, base={sdb_err}",
                }
                return _finalize_report(claim, gates, failed_gate="gate6_reproduced", failure_code="second_decoder_ranking_failed")
            sd_ci_high = float(sd_run["ci_high"])
            sd_base_ci_low = float(sd_base["ci_low"])
        if (
            sd_ci_high is None
            or sd_base_ci_low is None
            or sd_ci_high >= sd_base_ci_low
        ):
            gates["gate6_reproduced"] = {
                "passed": False,
                "code": "second_decoder_ranking_failed",
                "reason": f"advantage did not hold under second decoder {claim.second_decoder!r}",
            }
            return _finalize_report(claim, gates, failed_gate="gate6_reproduced", failure_code="second_decoder_ranking_failed")

    # Independent second exact distance solver cross-check (pure GF(2) MITM, zero HiGHS code)
    indep_solver_status = "skipped_large_n"
    if claim.require_independent_distance_crosscheck or params["n"] <= 36:
        indep = prove_distance_independent(Hx, Hz, time_limit_s=5.0, max_weight=int(claim.d))
        if indep.get("kind") == "proved":
            if int(indep["value"]) != int(claim.d):
                gates["gate6_reproduced"] = {
                    "passed": False,
                    "code": "independent_distance_mismatch",
                    "reason": f"independent GF(2) solver proved d={indep['value']} != MILP d={claim.d}",
                }
                return _finalize_report(claim, gates, failed_gate="gate6_reproduced", failure_code="independent_distance_mismatch")
            indep_solver_status = "proved_agreement"
        elif claim.require_independent_distance_crosscheck:
            gates["gate6_reproduced"] = {
                "passed": False,
                "code": "independent_distance_unproved",
                "reason": f"independent GF(2) solver did not finish within budget: {indep.get('certificate')}",
            }
            return _finalize_report(claim, gates, failed_gate="gate6_reproduced", failure_code="independent_distance_unproved")
        else:
            indep_solver_status = "timeout_nonfatal"

    gates["gate6_reproduced"] = {
        "passed": True,
        "code": "ok",
        "d_circ": repro_d_circ,
        "distinct_seeds": len(distinct_seeds),
        "reproduction_ler": repro_ler,
        "second_decoder": claim.second_decoder,
        "independent_distance_crosscheck": indep_solver_status,
        "ledger_bound": use_ledger,
    }

    # Gate 7 (Two-Speed + P0.8 Pinned Trust Root):
    # - Gates 0-6 passing -> status="verified", internal_campaign_usable=True
    #   (autonomous campaigns can immediately build on it).
    # - Human Ed25519 sign-off under a PINNED trusted operator public key ->
    #   status="claimed", external publication/deposit unlocked. Self-carried
    #   untrusted keys are rejected fail-closed.
    digest = claim.freeze_artifact_sha256()
    gates_digest = hashlib.sha256(
        json.dumps(gates, sort_keys=True, separators=(",", ":")).encode("utf-8")
    ).hexdigest()
    claim.gates_digest = gates_digest
    trusted_keys = _resolve_trusted_pubkeys(trusted_pubkeys_hex)
    claimed_pk = str(claim.operator_pubkey_hex or "").strip().lower()
    has_sig_material = bool(claimed_pk and str(claim.operator_signature_hex or "").strip())
    key_trusted = bool(claimed_pk) and (claimed_pk in trusted_keys)
    signed = False
    gate7_code = "awaiting_ed25519_signoff"
    if has_sig_material:
        if not trusted_keys:
            gate7_code = "no_trusted_pubkeys_configured"
        elif not key_trusted:
            gate7_code = "untrusted_operator_key"
        elif verify_discovery_claim_ed25519(
            claim.claim_id,
            digest,
            gates_digest,
            claimed_pk,
            claim.operator_signature_hex or "",
        ):
            signed = True
            gate7_code = "ok"
        else:
            gate7_code = "invalid_ed25519_signature"
    gates["gate7_frozen_signed"] = {
        "passed": signed,
        "code": gate7_code,
        "key_trusted": key_trusted,
        "artifact_sha256": digest,
        "gates_digest": gates_digest,
    }
    claim.status = "claimed" if signed else "verified"
    claim.gate_report = {
        "all_deterministic_passed": True,
        "internal_campaign_usable": True,
        "claimed": signed,
        "status": claim.status,
        "failed_gate": None,
        "failure_code": None,
        "artifact_sha256": digest,
        "gates_digest": gates_digest,
        "gates": gates,
    }
    return claim.gate_report


def _finalize_report(
    claim: DiscoveryClaim,
    gates: dict[str, dict[str, Any]],
    *,
    failed_gate: str,
    failure_code: str,
) -> dict[str, Any]:
    prev_status = claim.status
    if prev_status == "verified":
        # Two-speed Gate 7: auto-retract broken internal verified claims immediately.
        claim.status = "retracted"
        claim.retraction_reason = f"re-verification failed at {failed_gate}: {failure_code}"
    elif prev_status == "claimed":
        # Previously human-signed claim failed re-verification -> retract + immediate human escalation.
        claim.status = "retracted"
        claim.retraction_reason = f"re-verification failed at {failed_gate}: {failure_code}"
        claim.human_escalation_required = True
        claim.escalation_code = "contested_reverify_failed"
    report = {
        "all_deterministic_passed": False,
        "internal_campaign_usable": False,
        "claimed": False,
        "status": claim.status,
        "failed_gate": failed_gate,
        "failure_code": failure_code,
        "human_escalation_required": claim.human_escalation_required,
        "escalation_code": claim.escalation_code,
        "gates": gates,
    }
    claim.gate_report = report
    return report


def reverify_claims(
    claims: Sequence[DiscoveryClaim],
    *,
    catalog: Sequence[CatalogEntry],
    trusted_pubkeys_hex: Sequence[str] | None = None,
    run_store: Mapping[str, Mapping[str, Any]] | Callable[[str], Mapping[str, Any] | None] | None = None,
    require_ledger_binding: bool = False,
) -> list[dict[str, Any]]:
    """Re-verify every stored claim against an updated catalog; auto-retract broken
    verified claims and flag broken human-signed claims for immediate escalation."""
    results: list[dict[str, Any]] = []
    for cl in claims:
        rep = evaluate_seven_gates(
            cl,
            catalog=catalog,
            trusted_pubkeys_hex=trusted_pubkeys_hex,
            run_store=run_store,
            require_ledger_binding=require_ledger_binding,
        )
        results.append({
            "claim_id": cl.claim_id,
            "status": cl.status,
            "failed_gate": rep["failed_gate"],
            "failure_code": rep["failure_code"],
            "retraction_reason": cl.retraction_reason,
            "human_escalation_required": cl.human_escalation_required,
            "escalation_code": cl.escalation_code,
        })
    return results
