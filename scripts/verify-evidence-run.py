#!/usr/bin/env python3
"""Validate a Kubona live-browser evidence run directory.

This is the evidence gate for the comprehensive live-browser experiment. It
cross-checks the runner JSON against the artifacts on disk (PDFs, RO-Crates,
screenshots, remaining-surface run, manifest hashes) and enforces the scientific
and integrity invariants that were previously only described in prose:

* VQE claimability requires convergence + a 95% CI wholly inside 1.6 mHa.
* PES has 4 points spanning 0.70-1.80 A with finite energies/anchors.
* QAOA ratio equals cut/optimum with a CI bracketing it.
* QEC BB-72 distance is proved d=6 with a complete certificate + independent check.
* QEC memory CI is 95% and brackets LER; ledger rows cannot be `contradicts`
  against a non-measured baseline or invalid/degenerate.
* Publications have verification counts with 0 blocking findings, staged-only
  deposit manifests, matching PDF/RO-Crate/build hashes, non-empty PDF metadata,
  no stale 0.0000 LER text, and verified Ed25519 signoffs.
* Extended experiments are non-degenerate and carry numeric result values.
* Surface screenshots have control assertions and only declared duplicate aliases.

Usage:
  python3 scripts/verify-evidence-run.py --evidence-dir DIR [--write-manifest]
"""
from __future__ import annotations

import argparse
import hashlib
import json
import re
import shutil
import subprocess
from datetime import datetime, timezone
from pathlib import Path
from typing import Any


EXPECTED_DOC_TYPES = ["white_paper", "academic_preprint", "discovery_dossier"]
EXTENDED_KINDS = {
    "geometry_optimization", "vqe_repeats", "excited_state", "reaction", "spin_chain",
    "thermodynamic_limit", "lattice_dynamics", "qec_code_eval", "qec_campaign_a",
    "qec_campaign_b", "qec_magic_state_search",
}
EXPECTED_STEP_NAMES = {
    "00_stack_preflight", "01_lab_provisioning_and_login", "02_create_campaign_ui",
    "03_readiness_and_pqc_posture", "04a_experiment_vqe_h2", "04b_experiment_pes_h2",
    "04c_experiment_qaoa", "04d_experiment_qec_distance", "04e_experiment_qec_memory",
    "04f_experiment_conjecture", "05_qec_ledger", "06_circuit_codesign",
    "07_lab_claims_disputes_ui", "08_mission_control_ui", "09_research_evidence_kernel",
    "10_publication_workflow", "11_guardrails_and_dispatch_ui", "12_pqc_audit_cli_and_upload",
    "14_extended_experiment_kinds", "15_auth_lifecycle", "13_surface_sweep",
}


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def resolve_out(base: Path, value: str | None) -> Path | None:
    if not value:
        return None
    p = Path(value)
    return p if p.is_absolute() else (base / p).resolve()


def check_vqe_result(result: dict[str, Any]) -> list[str]:
    errors: list[str] = []
    if result.get("measured") is not True:
        errors.append("VQE result not measured")
    delta = result.get("delta_mha")
    ci95 = result.get("ci95_mha")
    if not isinstance(delta, (int, float)) or not isinstance(ci95, (int, float)):
        errors.append("VQE missing numeric delta_mha/ci95_mha")
        return errors
    ci_upper = delta + ci95
    recorded_upper = result.get("ci95_upper_delta_mha")
    if isinstance(recorded_upper, (int, float)) and abs(recorded_upper - ci_upper) > 1e-6:
        errors.append(f"VQE ci95_upper_delta_mha mismatch: {recorded_upper} != {ci_upper}")
    converged = result.get("converged") is True
    stat_bounded = (delta + ci95 <= 1.6)
    if result.get("claimable") is True and (not converged or not stat_bounded):
        errors.append(
            f"VQE claimable invariant violated: claimable=true converged={converged} "
            f"delta+ci95={ci_upper:.4f} (>1.6 allowed only if not claimable)"
        )
    if result.get("chemical_accuracy_statistically_bounded") is not None:
        if bool(result.get("chemical_accuracy_statistically_bounded")) != stat_bounded:
            errors.append("VQE chemical_accuracy_statistically_bounded mismatch")
    if result.get("chemical_accuracy_point_estimate") is not None:
        if bool(result.get("chemical_accuracy_point_estimate")) != (delta <= 1.6):
            errors.append("VQE chemical_accuracy_point_estimate mismatch")
    if result.get("chemical_accuracy") is True and result.get("claimable") is not True:
        errors.append("VQE chemical_accuracy=true while claimable!=true")
    return errors


def check_pes_result(result: dict[str, Any]) -> list[str]:
    errors: list[str] = []
    pts = result.get("points")
    if not isinstance(pts, list) or len(pts) != 4:
        return [f"PES expected 4 points, got {len(pts) if isinstance(pts, list) else pts!r}"]
    dists = []
    for p in pts:
        if not isinstance(p, dict):
            errors.append("PES point is not object")
            continue
        try:
            d = float(p["bond_distance"])
            e = float(p["energy"])
            f = float(p["fci_exact_energy"])
            if not all(v == v and abs(v) != float("inf") for v in (d, e, f)):
                raise ValueError("non-finite")
            dists.append(d)
        except (KeyError, TypeError, ValueError):
            errors.append(f"PES point missing finite bond_distance/energy/fci_exact_energy: {p!r}")
    if dists:
        if abs(min(dists) - 0.7) > 1e-6 or abs(max(dists) - 1.8) > 1e-6:
            errors.append(f"PES range mismatch: {min(dists)}..{max(dists)}")
    return errors


def check_qaoa_result(result: dict[str, Any]) -> list[str]:
    errors: list[str] = []
    ratio = result.get("approximation_ratio")
    cut = result.get("cut_value")
    opt = result.get("optimal_cut")
    if not all(isinstance(v, (int, float)) for v in (ratio, cut, opt)) or not opt:
        return ["QAOA missing numeric ratio/cut/optimal_cut"]
    if abs(float(ratio) - float(cut) / float(opt)) > 1e-9:
        errors.append(f"QAOA ratio mismatch: {ratio} != {cut}/{opt}")
    ci = result.get("ratio_ci95")
    if not (isinstance(ci, list) and len(ci) == 2 and all(isinstance(x, (int, float)) for x in ci)
            and ci[0] <= ratio <= ci[1]):
        errors.append(f"QAOA ratio CI missing/invalid: {ci!r}")
    return errors


def check_qec_distance_result(result: dict[str, Any]) -> list[str]:
    errors: list[str] = []
    if (result.get("n"), result.get("k"), result.get("d"), result.get("d_kind")) != (72, 12, 6, "proved"):
        errors.append(f"QEC BB-72 mismatch: {result.get('n')},{result.get('k')},{result.get('d')},{result.get('d_kind')}")
    cert = result.get("certificate") or {}
    if cert.get("all_optimal") is not True or cert.get("logical_group_size") != 4095:
        errors.append("QEC distance MILP certificate incomplete")
    wx = cert.get("witness_x_support")
    wz = cert.get("witness_z_support")
    if not (isinstance(wx, list) and len(wx) == 6 and isinstance(wz, list) and len(wz) == 6):
        errors.append("QEC distance witness support weight != 6")
    indep = result.get("independent_distance") or {}
    if indep.get("value") != 6 or indep.get("kind") != "proved":
        errors.append(f"QEC independent distance mismatch: {indep!r}")
    return errors


def check_qec_memory_result(result: dict[str, Any]) -> list[str]:
    errors: list[str] = []
    ler, lo, hi = result.get("ler"), result.get("ci_low"), result.get("ci_high")
    if not all(isinstance(v, (int, float)) for v in (ler, lo, hi)) or not (lo <= ler <= hi):
        errors.append(f"QEC memory CI invalid: {ler!r} [{lo!r},{hi!r}]")
    if result.get("ci_level") != 0.95:
        errors.append(f"QEC memory ci_level != 0.95: {result.get('ci_level')!r}")
    if not (result.get("d_circ") == 5 and result.get("linked_d_proved") == 6):
        errors.append(f"QEC hook linkage mismatch: d_circ={result.get('d_circ')} linked={result.get('linked_d_proved')}")
    if "hook_error_warning" not in str(result.get("hook_error_warning") or ""):
        errors.append("QEC memory missing hook_error_warning")
    return errors


def check_conjecture_result(result: dict[str, Any]) -> list[str]:
    errors: list[str] = []
    if result.get("measured") is not False:
        errors.append("conjecture must have measured=false")
    candidates = result.get("candidates") if isinstance(result.get("candidates"), list) else []
    cand0 = candidates[0] if candidates and isinstance(candidates[0], dict) else {}
    proof_status = result.get("proof_status", cand0.get("proof_status"))
    holdout_verified = result.get("holdout_verified", cand0.get("holdout_verified"))
    if proof_status != "not-a-proof":
        errors.append("conjecture proof_status must be not-a-proof")
    if result.get("novelty_status") != "known":
        errors.append("Fibonacci conjecture novelty_status must be known")
    if holdout_verified is not True or not result.get("known_oeis_match"):
        errors.append("conjecture missing holdout_verified/known_oeis_match")
    return errors


def check_qec_ledger_rows(runs: list[dict[str, Any]]) -> list[str]:
    errors: list[str] = []
    for r in runs or []:
        rid = r.get("run_id") or r.get("id")
        if str(r.get("scientific_outcome") or "").lower() == "contradicts":
            errors.append(f"qec_run {rid} scientific_outcome=contradicts")
        if r.get("baseline_run_id"):
            base = next((b for b in runs if (b.get("run_id") or b.get("id")) == r.get("baseline_run_id")), None)
            if not base or int(base.get("shots") or 0) <= 0:
                errors.append(f"qec_run {rid} baseline={r.get('baseline_run_id')} is not a measured run")
        if r.get("measurement_status") == "invalid":
            errors.append(f"qec_run {rid} measurement_status=invalid")
        if "ci_level" not in r or not isinstance(r.get("ci_level"), (int, float)):
            errors.append(f"qec_run {rid} missing ci_level")
    return errors


def check_publication(pub: dict[str, Any], base: Path) -> list[str]:
    errors: list[str] = []
    doc = pub.get("docType") or "<unknown>"
    if pub.get("create_status") not in (200, 201):
        errors.append(f"{doc}: create_status={pub.get('create_status')}")
    if pub.get("verify_status") != 200:
        errors.append(f"{doc}: verify_status={pub.get('verify_status')}")
    vs = pub.get("verify_summary") or {}
    try:
        nc = int(vs.get("numbers_checked", 0) or 0)
        cc = int(vs.get("citations_checked", 0) or 0)
        bl = int(vs.get("blocking", 0) or 0)
    except (TypeError, ValueError):
        nc = cc = bl = -1
    if not (nc > 0 and cc > 0 and bl == 0):
        errors.append(f"{doc}: verification counts invalid numbers={nc} citations={cc} blocking={bl}")
    for field in ("build_status", "signoff_status", "deposit_status"):
        if pub.get(field) != 200:
            errors.append(f"{doc}: {field}={pub.get(field)}")
    manifest = pub.get("deposit_manifest") or {}
    if manifest.get("state") != "staged-needs-human-upload" or manifest.get("auto_publish") is not False \
            or manifest.get("requires_human_upload") is not True or manifest.get("doi") is not None:
        errors.append(f"{doc}: deposit manifest not staged-only: {manifest!r}")
    pdf_path = resolve_out(base, pub.get("pdf_file"))
    rc_path = resolve_out(base, pub.get("export_file"))
    if not pdf_path or not pdf_path.is_file():
        errors.append(f"{doc}: PDF missing: {pub.get('pdf_file')}")
    if not rc_path or not rc_path.is_file():
        errors.append(f"{doc}: RO-Crate missing: {pub.get('export_file')}")
    if pdf_path and pdf_path.is_file():
        pdf_sha = sha256_file(pdf_path)
        if pub.get("pdf_sha256") != pdf_sha:
            errors.append(f"{doc}: recorded pdf_sha256 mismatch")
        if pub.get("build_hash") and pub.get("build_hash") != pdf_sha:
            errors.append(f"{doc}: build_hash != PDF sha256")
        meta = pub.get("pdf_metadata") or {}
        if not meta.get("title") or not meta.get("author") or not meta.get("subject") or not (int(meta.get("pages") or 0) > 0):
            errors.append(f"{doc}: PDF metadata incomplete: {meta!r}")
        if shutil.which("pdfinfo"):
            out = subprocess.run(["pdfinfo", str(pdf_path)], capture_output=True, text=True, timeout=30)
            if out.returncode != 0:
                errors.append(f"{doc}: pdfinfo failed")
            else:
                for label in ("Title", "Author", "Subject"):
                    m = re.search(rf"^{label}:\s*(.+)$", out.stdout, re.M)
                    if not m or not m.group(1).strip():
                        errors.append(f"{doc}: built PDF missing metadata {label}")
        if shutil.which("pdftotext"):
            txt = subprocess.run(["pdftotext", "-layout", str(pdf_path), "-"], capture_output=True, text=True, timeout=60)
            if txt.returncode != 0:
                errors.append(f"{doc}: pdftotext failed")
            else:
                if re.search(r"LER\s*0\.0000\b", txt.stdout):
                    errors.append(f"{doc}: PDF contains stale LER 0.0000")
    if rc_path and rc_path.is_file():
        try:
            rc = json.loads(rc_path.read_text())
        except Exception as exc:  # noqa: BLE001
            errors.append(f"{doc}: RO-Crate unreadable: {exc}")
            rc = None
        if rc is not None:
            if pub.get("export_sha256") != sha256_file(rc_path):
                errors.append(f"{doc}: recorded export_sha256 mismatch")
            if pub.get("pdf_sha256") and (rc.get("artifact_hashes") or {}).get("artifacts/main.pdf") != pub.get("pdf_sha256"):
                errors.append(f"{doc}: RO-Crate PDF hash mismatch")
            if pub.get("content_hash") and rc.get("content_hash") != pub.get("content_hash"):
                errors.append(f"{doc}: RO-Crate content_hash mismatch")
            graph = (rc.get("ro_crate") or {}).get("@graph") or []
            sign = next((n for n in graph if isinstance(n, dict) and n.get("@id") == "#signoff"), None)
            if not sign:
                errors.append(f"{doc}: RO-Crate missing #signoff")
            else:
                try:
                    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
                    pubkey = Ed25519PublicKey.from_public_bytes(bytes.fromhex(sign["signer"]))
                    payload = (
                        f"kubona:manuscript_signoff:v1:{rc.get('session_id')}:{rc.get('manuscript_id')}:"
                        f"{sign.get('contentHash')}:{sign.get('expiry')}"
                    ).encode()
                    pubkey.verify(bytes.fromhex(sign["signature"]), payload)
                except ImportError:
                    pass
                except Exception as exc:  # noqa: BLE001
                    errors.append(f"{doc}: Ed25519 signoff verification failed: {exc}")
    return errors


def check_console_errors(console_errors: list[Any], expected_patterns: list[Any]) -> list[str]:
    errors: list[str] = []
    patterns = [str(p) for p in (expected_patterns or [])]
    for ce in console_errors or []:
        text_ce = str(ce)
        allowed_401 = ("401" in text_ce) and (
            "unauthorized" in text_ce.lower() or "Failed to fetch labs" in text_ce or "Failed to load resource" in text_ce
        )
        if not (allowed_401 or any(p and p in text_ce for p in patterns)):
            errors.append(f"unexpected console error: {text_ce[:160]}")
    return errors


def check_extended_run(run: dict[str, Any]) -> list[str]:
    errors: list[str] = []
    kind = str(run.get("kind") or "<unknown>")
    if run.get("status") != "completed" or run.get("ok") is not True:
        errors.append(f"extended {kind}: status={run.get('status')} ok={run.get('ok')}")
    if kind == "qec_campaign_a":
        if run.get("degenerate") is True or not (int(run.get("n") or 0) > 0 and int(run.get("k") or 0) > 0 and run.get("d") is not None):
            errors.append(f"extended qec_campaign_a degenerate: n={run.get('n')} k={run.get('k')} d={run.get('d')}")
        if run.get("scientific_outcome") == "degenerate_k0":
            errors.append("extended qec_campaign_a outcome degenerate_k0")
    if kind == "qec_campaign_b":
        if run.get("ci_level") != 0.95 or not (int(run.get("n") or 0) > 0 and int(run.get("k") or 0) > 0):
            errors.append("extended qec_campaign_b missing valid ci_level/params")
    if kind == "qec_magic_state_search":
        if run.get("verified") is not True or run.get("d_kind") != "proved":
            errors.append("extended qec_magic_state_search not verified/proved")
    if kind in ("thermodynamic_limit", "lattice_dynamics"):
        if run.get("measured") is not False:
            errors.append(f"extended {kind} must declare measured=false")
    if kind == "qec_code_eval":
        if not (int(run.get("n") or 0) > 0 and int(run.get("k") or 0) > 0 and run.get("d") is not None):
            errors.append("extended qec_code_eval invalid")
    if not run.get("result_sha256"):
        errors.append(f"extended {kind} missing result_sha256/numeric result snapshot")
    return errors


def check_pdf_stale_text(text: str) -> list[str]:
    errors: list[str] = []
    if re.search(r"LER\s*0\.0000\b", text):
        errors.append("PDF text contains stale LER 0.0000")
    if re.search(r"(?m)^\s*[0-9a-f]{8}\s+pes\s+H2 R=", text):
        errors.append("PDF PES datasheet row mislabelled with a single bond distance instead of scan range")
    if re.search(r"\[\[\d+,\s*\d+,\s*\?\]\]", text):
        errors.append("PDF QEC target contains unresolved distance placeholder [[n,k,?]]")
    return errors


def check_screenshot_duplicates(inventory: list[dict[str, Any]], expected_aliases: list[dict[str, Any]]) -> list[str]:
    errors: list[str] = []
    by_file = {str(item.get("file")): str(item.get("sha256")) for item in (inventory or [])}
    allowed = set()
    for alias in expected_aliases or []:
        file_s = str(alias.get("file"))
        of_s = str(alias.get("alias_of"))
        pair = tuple(sorted([file_s, of_s]))
        allowed.add(pair)
        if file_s not in by_file or of_s not in by_file:
            errors.append(f"declared screenshot alias targets missing inventory entry: {file_s} -> {of_s}")
        elif by_file[file_s] != by_file[of_s]:
            errors.append(f"declared screenshot alias is not byte-identical: {file_s} != {of_s}")
    by_sha: dict[str, str] = {}
    for item in inventory or []:
        name = str(item.get("file"))
        sha = str(item.get("sha256"))
        if sha in by_sha:
            pair = tuple(sorted([by_sha[sha], name]))
            if pair not in allowed:
                errors.append(f"unexpected duplicate screenshot hash: {by_sha[sha]} == {name}")
        else:
            by_sha[sha] = name
    return errors


def validate_results(doc: dict[str, Any], base: Path, *, require_remaining: bool = True) -> tuple[list[str], list[str]]:
    errors: list[str] = []
    checks: list[str] = []
    if not doc.get("run_id") or not doc.get("lab_id") or not doc.get("session_id"):
        errors.append("results missing run_id/lab_id/session_id")
    dep = doc.get("deployment") or {}
    if not re.fullmatch(r"[0-9a-f]{7,40}", str(dep.get("commit") or "")):
        errors.append(f"results deployment commit invalid: {dep!r}")
    steps = doc.get("steps") or []
    names = [s.get("name") for s in steps if isinstance(s, dict)]
    if len(steps) < 21 or not EXPECTED_STEP_NAMES.issubset(set(names)):
        errors.append(f"results steps incomplete: n={len(steps)} missing={sorted(EXPECTED_STEP_NAMES - set(names))}")
    for s in steps:
        if s.get("status") != "PASS":
            errors.append(f"non-PASS step {s.get('name')}: {s.get('status')}")
        if s.get("gaps"):
            errors.append(f"step {s.get('name')} carries gaps: {len(s.get('gaps') or [])}")
    if doc.get("gaps"):
        errors.append(f"results top-level gaps non-empty: {len(doc.get('gaps') or [])}")
    if doc.get("page_errors"):
        errors.append(f"page_errors non-empty: {len(doc.get('page_errors') or [])}")
    expected_errs = doc.get("expected_errors") or []
    for he in doc.get("http_errors") or []:
        if not any(he.get("status") == x.get("status") and (x.get("method") or he.get("method")) == he.get("method")
                   and str(he.get("url") or "").endswith(str(x.get("url_suffix") or "")) for x in expected_errs):
            errors.append(f"unexpected http error: {he!r}")
    errors.extend(check_console_errors(
        doc.get("console_errors") or [],
        doc.get("expected_console_error_patterns") or [],
    ))
    jobs = doc.get("jobs_summary") or []
    if len(jobs) != 18 or any(str(j.get("status")).lower() != "completed" for j in jobs):
        errors.append(f"jobs_summary expected 18 completed, got {len(jobs)}")
    checks.append("steps/jobs/error-allowlist")

    exps = {str(e.get("label")): e for e in doc.get("experiments") or []}
    if len(exps) != 6:
        errors.append(f"expected 6 core experiments, got {len(exps)}")
    for label, fn in [
        ("H2 VQE", check_vqe_result),
        ("H2 PES", check_pes_result),
        ("QAOA p=2", check_qaoa_result),
        ("QEC distance BB-72", check_qec_distance_result),
        ("QEC memory BB-72", check_qec_memory_result),
        ("Conjecture Fibonacci", check_conjecture_result),
    ]:
        if label not in exps:
            errors.append(f"missing core experiment {label}")
            continue
        errs = fn(exps[label].get("result") or {})
        errors.extend(f"{label}: {e}" for e in errs)
    checks.append("core scientific invariants")

    pubs = doc.get("publications") or []
    if sorted(p.get("docType") for p in pubs if isinstance(p, dict)) != sorted(EXPECTED_DOC_TYPES):
        errors.append(f"publication doc types incomplete: {[p.get('docType') for p in pubs]}")
    for pub in pubs:
        if isinstance(pub, dict):
            errors.extend(check_publication(pub, base))
    checks.append("publication artifacts/signoffs/staged deposit")

    ext = doc.get("extended_experiments") or []
    if len(ext) != 11 or {str(e.get("kind")) for e in ext} != EXTENDED_KINDS:
        errors.append(f"extended_experiments expected 11 canonical kinds, got {[e.get('kind') for e in ext]}")
    for run in ext:
        if isinstance(run, dict):
            errors.extend(check_extended_run(run))
    checks.append("extended experiment validity/values")

    for step in steps:
        data = step.get("data") or {}
        if step.get("name") == "05_qec_ledger":
            errors.extend(check_qec_ledger_rows(data.get("runs") or []))
        if step.get("name") == "12_pqc_audit_cli_and_upload":
            summary = data.get("report_summary") or {}
            if int(summary.get("high") or 0) != 0:
                errors.append(f"crypto audit high findings not triaged: {summary}")
            if not data.get("audit_report_sha256"):
                errors.append("crypto audit evidence sha256 missing")
    checks.append("qec ledger + crypto triage")

    ss = doc.get("surface_sweep") or {}
    obs = ss.get("observations") or []
    mobile = ss.get("mobile") or []
    if len(obs) != 22 or len(mobile) != 7:
        errors.append(f"surface sweep expected 22 desktop / 7 mobile, got {len(obs)}/{len(mobile)}")
    for o in obs:
        if o.get("error_boundary") or o.get("page_errors") or o.get("http_errors"):
            errors.append(f"surface {o.get('url')} boundary/page/http errors")
        c = o.get("counts") or {}
        if not (int(c.get("buttons") or 0) > 0) or int(c.get("overflowX") or 0) > 1:
            errors.append(f"surface {o.get('url')} controls/overflow assertion failed")
        if not o.get("screenshot_sha256"):
            errors.append(f"surface {o.get('url')} screenshot hash missing")
    for m in mobile:
        ov = m.get("overflow") or {}
        if int(ov.get("scrollWidth") or 0) > int(ov.get("innerWidth") or 0) + 1:
            errors.append(f"mobile overflow {m.get('url')}")
        if not m.get("screenshot_sha256"):
            errors.append(f"mobile {m.get('url')} screenshot hash missing")
    inv = doc.get("screenshot_inventory") or []
    errors.extend(check_screenshot_duplicates(inv, doc.get("expected_screenshot_aliases") or []))
    shots_dir = base / "screenshots"
    if shots_dir.is_dir():
        disk = {f"screenshots/{p.name}": sha256_file(p) for p in shots_dir.glob("*.png")}
        inv_map = {str(x.get("file")): str(x.get("sha256")) for x in inv}
        if disk != inv_map:
            missing = sorted(set(disk) - set(inv_map))
            extra = sorted(set(inv_map) - set(disk))
            mism = sorted(k for k in set(disk) & set(inv_map) if disk[k] != inv_map[k])
            errors.append(f"screenshot inventory mismatch disk: missing={missing[:3]} extra={extra[:3]} hash_mismatch={mism[:3]}")
    else:
        errors.append("screenshots directory missing")
    checks.append("surface sweep/control assertions/screenshot aliases")

    if require_remaining:
        rem_path = base / "remaining-surfaces.json"
        if not rem_path.is_file():
            errors.append("remaining-surfaces.json missing")
        else:
            try:
                rem = json.loads(rem_path.read_text())
                rerrs, rchecks = validate_remaining(rem, base, main_commit=dep.get("commit"))
                errors.extend(rerrs)
                checks.extend(rchecks)
            except Exception as exc:  # noqa: BLE001
                errors.append(f"remaining-surfaces invalid: {exc}")
    return errors, checks


def validate_remaining(doc: dict[str, Any], base: Path, main_commit: str | None = None) -> tuple[list[str], list[str]]:
    errors: list[str] = []
    checks: list[str] = []
    phases = doc.get("phases") or []
    if len(phases) != 11:
        errors.append(f"remaining phases expected 11, got {len(phases)}")
    for p in phases:
        if p.get("status") != "PASS":
            errors.append(f"remaining phase non-PASS {p.get('name')}: {p.get('status')}")
        if p.get("gaps"):
            errors.append(f"remaining phase {p.get('name')} carries gaps")
    if doc.get("gaps"):
        errors.append(f"remaining gaps non-empty: {len(doc.get('gaps') or [])}")
    if doc.get("page_errors"):
        errors.append(f"remaining page_errors non-empty: {len(doc.get('page_errors') or [])}")
    if doc.get("http_errors_5xx"):
        errors.append(f"remaining 5xx non-empty: {len(doc.get('http_errors_5xx') or [])}")
    if doc.get("unexpected_console_errors"):
        errors.append(f"remaining unexpected console errors: {doc.get('unexpected_console_errors')[:2]}")
    dep = doc.get("deployment") or {}
    if not re.fullmatch(r"[0-9a-f]{7,40}", str(dep.get("commit") or "")):
        errors.append(f"remaining deployment commit invalid: {dep!r}")
    if main_commit and dep.get("commit") and dep.get("commit") != main_commit:
        errors.append(f"remaining commit {dep.get('commit')} != main commit {main_commit}")
    by_name = {p.get("name"): p for p in phases if isinstance(p, dict)}
    tr = by_name.get("10_tribunal_llm", {}).get("data") or {}
    if not (tr.get("turns") == 4 and tr.get("authored_turns") is not None and tr.get("fallback_turns") is not None
            and int(tr.get("authored_turns") or 0) + int(tr.get("fallback_turns") or 0) == 4
            and isinstance(tr.get("consensus_passed"), bool)):
        errors.append(f"tribunal outcome fields incomplete: { {k: tr.get(k) for k in ('turns','authored_turns','fallback_turns','consensus_passed')} }")
    mission = by_name.get("06_mission_approve_pause_resume_checkpoint_fork", {}).get("data") or {}
    term = ((mission.get("step") or {}).get("terminal") or {})
    ev = term.get("evidence") or {}
    if not (term.get("status") == "completed" and isinstance(ev.get("ler"), (int, float)) and ev.get("measured") is True):
        errors.append("remaining mission terminal step missing completed measured LER")
    inv = doc.get("screenshot_inventory") or []
    shots_dir = base / "remaining-surfaces"
    if shots_dir.is_dir():
        disk = {f"remaining-surfaces/{p.name}": sha256_file(p) for p in shots_dir.glob("*.png")}
        inv_map = {str(x.get("file")): str(x.get("sha256")) for x in inv}
        if disk != inv_map:
            errors.append(f"remaining screenshot inventory mismatch disk: n={len(disk)}/{len(inv_map)}")
    else:
        errors.append("remaining-surfaces directory missing")
    checks.append("remaining phases/tribunal/mission/screenshots")
    return errors, checks


def build_claims_report(results: dict[str, Any], remaining: dict[str, Any]) -> dict[str, Any]:
    pubs = results.get("publications") or []
    ext = results.get("extended_experiments") or []
    rem_phases = {p.get("name"): p for p in (remaining.get("phases") or []) if isinstance(p, dict)}
    tr = (rem_phases.get("10_tribunal_llm", {}).get("data") or {})
    mission = ((rem_phases.get("06_mission_approve_pause_resume_checkpoint_fork", {}).get("data") or {}).get("step") or {}).get("terminal") or {}
    mev = mission.get("evidence") or {}
    crypto_step = next((s for s in results.get("steps") or [] if s.get("name") == "12_pqc_audit_cli_and_upload"), {})
    return {
        "schema": "kubona.evidence-claims.v1",
        "generated_at": datetime.now(timezone.utc).isoformat().replace("+00:00", "Z"),
        "main_run": {
            "run_id": results.get("run_id"), "lab_id": results.get("lab_id"),
            "session_id": results.get("session_id"), "deployment": results.get("deployment"),
            "steps": len(results.get("steps") or []), "gaps": len(results.get("gaps") or []),
            "jobs_completed": sum(1 for j in results.get("jobs_summary") or [] if str(j.get("status")).lower() == "completed"),
        },
        "remaining_run": {
            "run_id": remaining.get("run_id"), "lab_id": remaining.get("lab_id"),
            "session_id": remaining.get("session_id"), "deployment": remaining.get("deployment"),
            "phases": len(remaining.get("phases") or []), "gaps": len(remaining.get("gaps") or []),
            "tribunal": {k: tr.get(k) for k in ("turns", "authored_turns", "fallback_turns", "consensus_passed")},
            "mission_terminal": {"status": mission.get("status"), "job_id": mev.get("job_id"), "ler": mev.get("ler"), "shots": mev.get("shots")},
        },
        "publications": [
            {k: p.get(k) for k in ("docType", "manuscript_id", "manuscript_title", "verify_status", "build_status",
                                   "signoff_status", "deposit_status", "content_hash", "build_hash", "pdf_sha256",
                                   "export_sha256", "pdf_file", "export_file")}
            for p in pubs if isinstance(p, dict)
        ],
        "extended_experiments": [
            {k: e.get(k) for k in ("kind", "status", "ok", "measured", "claimable", "category", "n", "k", "d",
                                   "d_kind", "ler", "ci_low", "ci_high", "ci_level", "converged", "result_sha256")}
            for e in ext if isinstance(e, dict)
        ],
        "crypto_audit": (crypto_step.get("data") or {}).get("report_summary"),
        "screenshots": {
            "main_count": len(results.get("screenshot_inventory") or []),
            "remaining_count": len(remaining.get("screenshot_inventory") or []),
            "expected_aliases": results.get("expected_screenshot_aliases") or [],
        },
    }


def write_manifest(evidence_dir: Path, results: dict[str, Any], remaining: dict[str, Any] | None) -> dict[str, Any]:
    files = []
    for p in sorted(evidence_dir.rglob("*")):
        if not p.is_file() or p.name == "MANIFEST.json":
            continue
        rel = p.relative_to(evidence_dir).as_posix()
        files.append({
            "path": rel, "size": p.stat().st_size, "sha256": sha256_file(p),
            "mtime_utc": datetime.fromtimestamp(p.stat().st_mtime, timezone.utc).isoformat().replace("+00:00", "Z"),
            "kind": p.suffix.lstrip(".") or "file",
        })
    manifest = {
        "schema": "kubona.evidence-manifest.v1",
        "generated_at": datetime.now(timezone.utc).isoformat().replace("+00:00", "Z"),
        "run_id": results.get("run_id"), "deployment": results.get("deployment"),
        "remaining_run_id": (remaining or {}).get("run_id"),
        "files": files,
    }
    (evidence_dir / "MANIFEST.json").write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
    return manifest


def validate_evidence(evidence_dir: Path, *, write_outputs: bool = False) -> dict[str, Any]:
    results_path = evidence_dir / "results.json"
    if not results_path.is_file():
        return {"ok": False, "errors": [f"missing {results_path}"], "checks": []}
    try:
        results = json.loads(results_path.read_text())
    except Exception as exc:  # noqa: BLE001
        return {"ok": False, "errors": [f"results.json unreadable: {exc}"], "checks": []}
    errors, checks = validate_results(results, evidence_dir)
    remaining = None
    rem_path = evidence_dir / "remaining-surfaces.json"
    if rem_path.is_file():
        try:
            remaining = json.loads(rem_path.read_text())
        except Exception as exc:  # noqa: BLE001
            errors.append(f"remaining-surfaces.json unreadable: {exc}")
    if remaining is not None:
        claims = build_claims_report(results, remaining)
        claims_path = evidence_dir / "claims.json"
        if claims_path.is_file():
            try:
                existing = json.loads(claims_path.read_text())
                for key in ("main_run", "remaining_run", "publications", "extended_experiments"):
                    if existing.get(key) != claims.get(key):
                        errors.append(f"claims.json drift in {key}")
            except Exception as exc:  # noqa: BLE001
                errors.append(f"claims.json unreadable: {exc}")
        if write_outputs:
            claims_path.write_text(json.dumps(claims, indent=2, sort_keys=True) + "\n")
    manifest_path = evidence_dir / "MANIFEST.json"
    if manifest_path.is_file():
        try:
            manifest = json.loads(manifest_path.read_text())
            listed = {f["path"]: f["sha256"] for f in manifest.get("files") or []}
            disk = {p.relative_to(evidence_dir).as_posix(): sha256_file(p)
                    for p in evidence_dir.rglob("*") if p.is_file() and p.name != "MANIFEST.json"}
            if listed != disk:
                errors.append("MANIFEST.json does not match evidence directory hashes")
        except Exception as exc:  # noqa: BLE001
            errors.append(f"MANIFEST.json unreadable: {exc}")
    elif not write_outputs:
        errors.append("MANIFEST.json missing (run with --write-manifest first)")
    if write_outputs:
        write_manifest(evidence_dir, results, remaining)
    return {"ok": not errors, "errors": errors, "checks": checks, "evidence_dir": str(evidence_dir)}


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--evidence-dir", required=True)
    ap.add_argument("--write-manifest", action="store_true", help="write claims.json + MANIFEST.json after validation")
    ap.add_argument("--json", action="store_true")
    args = ap.parse_args(argv)
    ev = Path(args.evidence_dir).resolve()
    out = validate_evidence(ev, write_outputs=args.write_manifest)
    if args.json:
        print(json.dumps(out, indent=2, sort_keys=True))
    else:
        if out["ok"]:
            print(f"verify-evidence-run: OK ({ev}) checks={','.join(out['checks'])}")
        else:
            print(f"verify-evidence-run: FAIL ({ev}) {len(out['errors'])} error(s)")
            for err in out["errors"]:
                print(f"  - {err}")
    return 0 if out["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
