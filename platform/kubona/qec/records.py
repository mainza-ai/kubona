"""Milestone M1: Experiment records, content-addressed artifact store, replay,
Parquet & RO-Crate export, and deterministic report linting.

All hashes match Go ``core/pkg/ledger/qec_runs.go`` byte-for-byte.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import json
import math
import os
import re
import sqlite3
import subprocess
import sys
import tempfile
import time
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Any, Callable, Sequence


def _canonical_json(obj: Any) -> str:
    if isinstance(obj, str):
        raw = obj.strip()
        if not raw:
            return "{}"
        try:
            obj = json.loads(raw)
        except Exception:
            return raw
    if obj is None:
        return "{}"
    return json.dumps(obj, sort_keys=True, separators=(",", ":"))


def compute_experiment_key(
    code_canonical_hash: str,
    schedule_id: str,
    noise_model: str,
    noise_params: dict[str, Any] | str | None,
    decoder: str,
    decoder_params: dict[str, Any] | str | None,
    p_physical: float,
    rounds: int,
    basis: str = "z",
) -> str:
    """Deterministic experiment fingerprint matching Go ComputeExperimentKey."""
    b = (basis or "z").strip().lower() or "z"
    p_str = f"{float(p_physical):.12g}"
    parts = [
        (code_canonical_hash or "").strip(),
        (schedule_id or "").strip(),
        (noise_model or "").strip().lower(),
        _canonical_json(noise_params),
        (decoder or "").strip().lower(),
        _canonical_json(decoder_params),
        p_str,
        str(int(rounds)),
        b,
    ]
    payload = "kubona:expkey:v1|" + "|".join(parts)
    return hash_sha256_hex(payload.encode("utf-8"))


def current_git_sha(repo_root: str | Path | None = None) -> tuple[str, str]:
    """Return (git_sha, dirty_diff_sha256); returns ('unknown', '') offline/no-git."""
    cwd = str(repo_root) if repo_root else None
    try:
        sha = subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=cwd, stderr=subprocess.DEVNULL, text=True
        ).strip()
        diff = subprocess.check_output(
            ["git", "diff", "HEAD"], cwd=cwd, stderr=subprocess.DEVNULL
        )
        dirty_hash = hash_sha256_hex(diff) if diff else ""
        return sha, dirty_hash
    except Exception:
        return "unknown", ""


@dataclass
class RunManifest:
    run_id: str
    experiment_key: str
    code_canonical_hash: str
    schedule_id: str
    noise_model: str
    decoder: str
    p_physical: float
    rounds: int
    basis: str
    seeds: list[int]
    git_sha: str = ""
    dirty_diff_hash: str = ""
    python_version: str = field(default_factory=lambda: sys.version.split()[0])
    tool_versions: dict[str, str] = field(default_factory=dict)
    blobs: dict[str, str] = field(default_factory=dict)  # logical_name -> sha256
    summary: dict[str, Any] = field(default_factory=dict)
    created_at: float = field(default_factory=time.time)

    def to_canonical_bytes(self) -> bytes:
        return json.dumps(asdict(self), sort_keys=True, separators=(",", ":")).encode("utf-8")

    def manifest_sha256(self) -> str:
        return hash_sha256_hex(self.to_canonical_bytes())


class ArtifactStore:
    """Content-addressed immutable artifact store at ``<root>/sha256/<digest>``."""

    def __init__(self, root: str | Path):
        self.root = Path(root)
        self.blobs_dir = self.root / "sha256"
        self.manifests_dir = self.root / "manifests"
        self.blobs_dir.mkdir(parents=True, exist_ok=True)
        self.manifests_dir.mkdir(parents=True, exist_ok=True)

    def put_bytes(self, data: bytes) -> str:
        digest = hash_sha256_hex(data)
        target = self.blobs_dir / digest
        if not target.exists():
            fd, tmp = tempfile.mkstemp(prefix=f".{digest[:12]}.", dir=str(self.blobs_dir))
            try:
                os.write(fd, data)
                os.fsync(fd)
                os.close(fd)
                os.replace(tmp, target)
            except BaseException:
                try:
                    os.close(fd)
                except OSError:
                    pass
                try:
                    os.unlink(tmp)
                except OSError:
                    pass
                raise
        return digest

    def put_json(self, obj: Any) -> str:
        raw = json.dumps(obj, sort_keys=True, separators=(",", ":")).encode("utf-8")
        return self.put_bytes(raw)

    def get_bytes(self, digest: str) -> bytes:
        path = self.blobs_dir / digest
        if not path.is_file():
            raise FileNotFoundError(f"artifact blob {digest} not found in {self.blobs_dir}")
        data = path.read_bytes()
        actual = hash_sha256_hex(data)
        if actual != digest:
            raise ValueError(f"artifact corruption detected for {digest}: actual sha256={actual}")
        return data

    def write_manifest(self, manifest: RunManifest) -> str:
        if not manifest.seeds:
            raise ValueError("manifest.seeds must be non-empty")
        raw = manifest.to_canonical_bytes()
        digest = self.put_bytes(raw)
        ref_path = self.manifests_dir / f"{manifest.run_id}.json"
        fd, tmp = tempfile.mkstemp(prefix=f".{manifest.run_id}.", dir=str(self.manifests_dir))
        try:
            os.write(fd, raw)
            os.fsync(fd)
            os.close(fd)
            os.replace(tmp, ref_path)
        except BaseException:
            try:
                os.close(fd)
            except OSError:
                pass
            try:
                os.unlink(tmp)
            except OSError:
                pass
            raise
        return digest

    def load_manifest(self, run_id: str) -> RunManifest:
        ref_path = self.manifests_dir / f"{run_id}.json"
        if not ref_path.is_file():
            raise FileNotFoundError(f"manifest for run_id={run_id!r} not found")
        data = json.loads(ref_path.read_text(encoding="utf-8"))
        return RunManifest(**data)

    def verify_manifest(self, run_id: str) -> dict[str, Any]:
        """Verify manifest integrity and every referenced blob digest (fail-closed)."""
        m = self.load_manifest(run_id)
        verified_blobs = {}
        for name, digest in m.blobs.items():
            blob = self.get_bytes(digest)
            verified_blobs[name] = len(blob)
        return {
            "ok": True,
            "run_id": m.run_id,
            "manifest_sha256": m.manifest_sha256(),
            "experiment_key": m.experiment_key,
            "blobs_verified": verified_blobs,
        }

    def replay_manifest(
        self,
        run_id: str,
        executor: Callable[[RunManifest, dict[str, bytes]], dict[str, Any]],
    ) -> dict[str, Any]:
        """Re-execute a recorded run strictly from its verified manifest & blobs."""
        m = self.load_manifest(run_id)
        blobs = {name: self.get_bytes(digest) for name, digest in m.blobs.items()}
        replayed = executor(m, blobs)
        # Check deterministic hash equality or statistical CI containment
        orig_hash = m.summary.get("output_sha256")
        rep_hash = replayed.get("output_sha256")
        deterministic_match = (orig_hash is not None and orig_hash == rep_hash)
        ci_match = None
        if "ci_low" in m.summary and "ci_high" in m.summary and "ler" in replayed:
            lo = float(m.summary["ci_low"])
            hi = float(m.summary["ci_high"])
            rep_ler = float(replayed["ler"])
            rep_lo = float(replayed.get("ci_low", rep_ler))
            rep_hi = float(replayed.get("ci_high", rep_ler))
            ci_match = (rep_lo <= hi) and (lo <= rep_hi)
        return {
            "run_id": run_id,
            "manifest_sha256": m.manifest_sha256(),
            "deterministic_match": deterministic_match,
            "ci_overlap_match": ci_match,
            "replayed": replayed,
        }


def export_runs_parquet(db_path: str | Path, out_path: str | Path) -> dict[str, Any]:
    """Export ``qec_runs`` from SQLite to Parquet (via pyarrow) or JSONL fallback."""
    conn = sqlite3.connect(f"file:{Path(db_path)}?mode=ro", uri=True)
    conn.row_factory = sqlite3.Row
    try:
        rows = [dict(r) for r in conn.execute("SELECT * FROM qec_runs ORDER BY created_at ASC")]
    finally:
        conn.close()
    out = Path(out_path)
    out.parent.mkdir(parents=True, exist_ok=True)
    try:
        import pyarrow as pa
        import pyarrow.parquet as pq

        if rows:
            table = pa.Table.from_pylist(rows)
        else:
            table = pa.table({"run_id": pa.array([], type=pa.string())})
        pq.write_table(table, out)
        return {"ok": True, "format": "parquet", "rows": len(rows), "path": str(out)}
    except ImportError:
        jsonl_out = out.with_suffix(".jsonl")
        with jsonl_out.open("w", encoding="utf-8") as f:
            for r in rows:
                f.write(json.dumps(r, sort_keys=True) + "\n")
        return {"ok": True, "format": "jsonl_fallback", "rows": len(rows), "path": str(jsonl_out)}


def export_claim_rocrate(
    claim: dict[str, Any],
    runs: Sequence[dict[str, Any]],
    out_dir: str | Path,
) -> dict[str, Any]:
    """Export a portable RO-Crate + W3C PROV-JSON bundle for any QEC DiscoveryClaim."""
    dest = Path(out_dir)
    dest.mkdir(parents=True, exist_ok=True)
    claim_id = str(claim.get("claim_id") or "claim")
    graph: list[dict[str, Any]] = [
        {
            "@id": "ro-crate-metadata.json",
            "@type": "CreativeWork",
            "conformsTo": {"@id": "https://w3id.org/ro/crate/1.2"},
            "about": {"@id": "./"},
        },
        {
            "@id": "./",
            "@type": "Dataset",
            "name": f"Kubona QEC DiscoveryClaim {claim_id}",
            "license": claim.get("license") or "https://creativecommons.org/licenses/by/4.0/",
            "identifier": claim.get("identifier") or claim_id,
            "cite-as": claim.get("cite-as") or claim_id,
            "author": [{"@id": "#author-operator"}],
            "hasPart": [
                {"@id": "claim.json"},
                *[{"@id": f"runs/{r.get('run_id', idx)}.json", "encodingFormat": "application/json",
                   "sha256": hash_sha256_hex(json.dumps(r, sort_keys=True, indent=2).encode("utf-8"))}
                  for idx, r in enumerate(runs)],
            ],
        },
        {
            "@id": "#author-operator", "@type": "Person", "name": "Kubona Operator",
        },
        {
            "@id": "claim.json",
            "@type": "CreativeWork",
            "identifier": claim_id,
            "sha256": claim.get("artifact_sha256", ""),
            "status": claim.get("status", "candidate"),
        },
    ]
    runs_dir = dest / "runs"
    runs_dir.mkdir(exist_ok=True)
    prov_entities: dict[str, Any] = {f"kubona:claim/{claim_id}": {"prov:type": "DiscoveryClaim"}}
    prov_derivations: dict[str, Any] = {}
    for idx, r in enumerate(runs):
        rid = str(r.get("run_id") or f"run_{idx}")
        (runs_dir / f"{rid}.json").write_text(json.dumps(r, sort_keys=True, indent=2), encoding="utf-8")
        prov_entities[f"kubona:run/{rid}"] = {
            "prov:type": "QecRunAttempt",
            "kubona:experiment_key": r.get("experiment_key", ""),
            "kubona:execution_status": r.get("execution_status", ""),
        }
        prov_derivations[f"kubona:derivation/{idx}"] = {
            "prov:generatedEntity": f"kubona:claim/{claim_id}",
            "prov:usedEntity": f"kubona:run/{rid}",
        }

    (dest / "claim.json").write_text(json.dumps(claim, sort_keys=True, indent=2), encoding="utf-8")
    rocrate = {"@context": "https://w3id.org/ro/crate/1.2/context", "@graph": graph}
    (dest / "ro-crate-metadata.json").write_text(json.dumps(rocrate, sort_keys=True, indent=2), encoding="utf-8")
    prov = {
        "prefix": {"kubona": "https://kubona.ai/ns/"},
        "entity": prov_entities,
        "wasDerivedFrom": prov_derivations,
    }
    (dest / "prov.json").write_text(json.dumps(prov, sort_keys=True, indent=2), encoding="utf-8")
    return {
        "ok": True,
        "claim_id": claim_id,
        "run_count": len(runs),
        "bundle_dir": str(dest),
        "rocrate_path": str(dest / "ro-crate-metadata.json"),
        "prov_path": str(dest / "prov.json"),
    }


_LER_RE = re.compile(r"\b(?:ler|logical_error_rate)\s*[=:]\s*([0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?)\b", re.IGNORECASE)
_RUN_ID_RE = re.compile(r"\brun_id\s*[=:]\s*([A-Za-z0-9_.-]+)\b", re.IGNORECASE)
_THRESHOLD_RE = re.compile(r"\bthreshold\s*[=:]\s*([0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?)\b", re.IGNORECASE)
_NUMERIC_QEC_TERMS_RE = re.compile(r"(?i)\b(?:ler|logical_error_rate|threshold|distance|ci_low|ci_high)\b[^\n]*\d")


def lint_report_numbers(
    report_markdown: str,
    runs_by_id: dict[str, dict[str, Any]],
    *,
    rel_tol: float = 0.02,
) -> dict[str, Any]:
    """Fail-closed report lint: every LER and threshold claim cites a real run_id and matches recorded fields.

    When numeric QEC terms appear without any recognized claim pattern, emit
    an explicit warning instead of silently reporting zero claims checked.
    """
    violations: list[dict[str, Any]] = []
    warnings: list[str] = []
    checked = 0
    ignored_numeric_lines = 0
    for idx, line in enumerate(report_markdown.splitlines(), start=1):
        m_num = _LER_RE.search(line)
        m_thr = _THRESHOLD_RE.search(line)
        if not m_num and not m_thr:
            if _NUMERIC_QEC_TERMS_RE.search(line):
                ignored_numeric_lines += 1
            continue
        checked += 1
        m_ref = _RUN_ID_RE.search(line)
        if not m_ref:
            violations.append({"line": idx, "reason": "missing_run_id_citation", "text": line.strip()})
            continue
        rid = m_ref.group(1)
        rec = runs_by_id.get(rid)
        if rec is None:
            violations.append({"line": idx, "reason": f"unknown_run_id:{rid}", "text": line.strip()})
            continue
        if m_num:
            reported = float(m_num.group(1))
            recorded = float(rec.get("logical_error_rate", rec.get("ler", float("nan"))))
            tol = max(1e-6, abs(recorded) * rel_tol)
            if not math.isfinite(recorded) or abs(reported - recorded) > tol:
                violations.append({
                    "line": idx,
                    "reason": f"value_mismatch(reported={reported},recorded={recorded},run_id={rid})",
                    "text": line.strip(),
                })
        if m_thr:
            reported_thr = float(m_thr.group(1))
            recorded_thr = rec.get("threshold")
            if recorded_thr is None:
                warnings.append(f"line {idx}: threshold claim cites run {rid} with no recorded threshold field; not verified")
            else:
                try:
                    recorded_f = float(recorded_thr)
                except (TypeError, ValueError):
                    recorded_f = float("nan")
                tol = max(1e-6, abs(recorded_f) * rel_tol) if math.isfinite(recorded_f) else 0.0
                if not math.isfinite(recorded_f) or abs(reported_thr - recorded_f) > tol:
                    violations.append({
                        "line": idx,
                        "reason": f"threshold_mismatch(reported={reported_thr},recorded={recorded_f},run_id={rid})",
                        "text": line.strip(),
                    })
    if checked == 0 and ignored_numeric_lines > 0:
        warnings.append(
            f"numeric QEC terms found on {ignored_numeric_lines} line(s) but no recognized ler/logical_error_rate/threshold=value claim pattern matched; claims_checked=0"
        )
    parsed_claims: list[dict[str, Any]] = []
    suggestions: list[dict[str, Any]] = []
    number_re = re.compile(r"[0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?", re.IGNORECASE)
    for idx, line in enumerate(report_markdown.splitlines(), start=1):
        m_num = _LER_RE.search(line)
        m_thr = _THRESHOLD_RE.search(line)
        if not m_num and not m_thr:
            if _NUMERIC_QEC_TERMS_RE.search(line):
                num = number_re.search(line)
                suggested = (
                    f"LER = {num.group(0)} run_id = <recorded qec_run_id>" if num
                    else "LER = <recorded value> run_id = <recorded qec_run_id>"
                )
                suggestions.append({
                    "line": idx, "text": line.strip(),
                    "suggested": suggested + " (or remove unsupported numeric QEC prose)",
                })
            continue
        m_ref = _RUN_ID_RE.search(line)
        rid = m_ref.group(1) if m_ref else ""
        rec = runs_by_id.get(rid) if rid else None
        base_reason = "" if rec is not None else ("missing_run_id_citation" if not m_ref else f"unknown_run_id:{rid}")
        if m_num:
            claim = {
                "line": idx, "kind": "ler", "field": "logical_error_rate",
                "value": float(m_num.group(1)), "raw": m_num.group(0), "run_id": rid, "verified": False,
            }
            if rec is None:
                claim["reason"] = base_reason
            else:
                recorded = float(rec.get("logical_error_rate", rec.get("ler", float("nan"))))
                tol = max(1e-6, abs(recorded) * rel_tol) if math.isfinite(recorded) else 0.0
                if math.isfinite(recorded) and abs(float(m_num.group(1)) - recorded) <= tol:
                    claim["verified"] = True
                else:
                    claim["reason"] = "value_mismatch"
            parsed_claims.append(claim)
        if m_thr:
            claim = {
                "line": idx, "kind": "threshold", "field": "threshold",
                "value": float(m_thr.group(1)), "raw": m_thr.group(0), "run_id": rid, "verified": False,
            }
            if rec is None:
                claim["reason"] = base_reason
            elif rec.get("threshold") is None:
                claim["reason"] = "no_recorded_threshold"
            else:
                try:
                    recorded_f = float(rec.get("threshold"))
                except (TypeError, ValueError):
                    recorded_f = float("nan")
                tol = max(1e-6, abs(recorded_f) * rel_tol) if math.isfinite(recorded_f) else 0.0
                if math.isfinite(recorded_f) and abs(float(m_thr.group(1)) - recorded_f) <= tol:
                    claim["verified"] = True
                else:
                    claim["reason"] = "threshold_mismatch"
            parsed_claims.append(claim)
    return {
        "ok": len(violations) == 0,
        "claims_checked": checked,
        "violation_count": len(violations),
        "violations": violations,
        "warnings": warnings,
        "ignored_numeric_lines": ignored_numeric_lines,
        "parsed_claims": parsed_claims,
        "suggestions": suggestions,
    }
