"""Deterministic crypto audit scanner + CBOM diff + advisory report."""
from __future__ import annotations

import ast
import io
import json
import os
import re
import shutil
import tarfile
import tempfile
import tokenize
import zipfile
from pathlib import Path
from typing import Any

from kubona.crypto import hash_sha256, hexs

PACKAGE_DIR = Path(__file__).resolve().parents[2]
REPO_ROOT = Path(__file__).resolve().parents[3]


def _resolve_contract(env_name: str, filename: str, repo_rel: tuple[str, ...], extra: tuple[Path, ...] = ()) -> Path:
    """Resolve a tracked audit contract in both source checkout and slim images.

    The package lives at ``<repo>/platform/kubona/...`` in development but at
    ``/app/kubona/...`` inside the production MCP image. Resolve by explicit
    env override, KUBONA_CONTRACTS_DIR, package-adjacent contracts/, repo root,
    and container /app/contracts rather than assuming one directory depth.
    """
    candidates: list[Path] = []
    explicit = os.environ.get(env_name, "").strip()
    if explicit:
        candidates.append(Path(explicit))
    contracts_dir = os.environ.get("KUBONA_CONTRACTS_DIR", "").strip()
    if contracts_dir:
        candidates.append(Path(contracts_dir) / filename)
    candidates.append(PACKAGE_DIR / "contracts" / filename)
    candidates.append(REPO_ROOT.joinpath(*repo_rel))
    candidates.append(Path("/app/contracts") / filename)
    candidates.extend(extra)
    if explicit:
        return Path(explicit)
    for candidate in candidates:
        try:
            if candidate.is_file():
                return candidate
        except OSError:
            continue
    return candidates[0]


POLICY_PATH = _resolve_contract(
    "KUBONA_CRYPTO_POLICY_MD_PATH", "CRYPTO_POLICY.md",
    ("docs", "crypto", "CRYPTO_POLICY.md"),
    extra=(Path("docs/crypto/CRYPTO_POLICY.md"),),
)
CBOM_PATH = _resolve_contract(
    "KUBONA_CBOM_PATH", "kubona-cbom.cdx.json",
    ("scripts", "cbom", "kubona-cbom.cdx.json"),
    extra=(Path("scripts/cbom/kubona-cbom.cdx.json"),),
)
FIXTURES_PATH = _resolve_contract(
    "KUBONA_CRYPTO_AUDIT_FIXTURES_PATH", "crypto-audit-fixtures.json",
    ("platform", "contracts", "crypto-audit-fixtures.json"),
)
POLICY_PACK_PATH = _resolve_contract(
    "KUBONA_CRYPTO_POLICY_PACK_PATH", "crypto-policy.v1.json",
    ("platform", "contracts", "crypto-policy.v1.json"),
)
TOOL = {"name": "kubona-crypto-audit", "version": "0.1.0"}

SKIP_DIRS = {".git", "node_modules", ".venv", "venv", "__pycache__", "target", ".next", "dist", "dev-docs"}

# Closed deterministic rules. Each rule records only location/kind/redacted
# context — never a secret value.
RULES: list[tuple[str, str, str, re.Pattern[str], str]] = [
    ("CA001", "critical", "tls.verification-disabled", re.compile(r"InsecureSkipVerify\s*[:=]\s*true|rejectUnauthorized\s*[:=]\s*false|verify\s*=\s*False", re.I),
     "Re-enable certificate verification; never ship disabled TLS verification."),
    ("CA002", "critical", "secret.hardcoded", re.compile(r"(?i)(?:api[_-]?key|secret|password|token)\s*[:=]\s*['\"][A-Za-z0-9_+/=-]{12,}['\"]"),
     "Move credentials to env/OpenBao/KMS and rotate; never commit values."),
    ("CA003", "high", "signature.classical-only", re.compile(r"crypto/ed25519|@noble/ed25519|Ed25519PrivateKey|Ed25519PublicKey|ed25519\.Sign|ed25519\.Verify"),
     "Dual-sign with Ed25519 + ML-DSA-65 through a versioned signature envelope (alg/kid)."),
    ("CA004", "high", "kem.classical-only", re.compile(r"X25519|x25519|P-256|secp256r1|ECDH", re.I),
     "Use hybrid X25519+ML-KEM-768 envelope or TLS 1.3 X25519MLKEM768."),
    ("CA005", "high", "jwt.wildcard-or-unpinned", re.compile(r"scopes\s*=\s*\(\s*['\"]\*['\"]|algorithms?\s*=\s*\[\s*['\"]none['\"]", re.I),
     "Remove wildcard scopes / alg:none; use explicit allowlists and pinned algorithms."),
    ("CA006", "medium", "transport.plaintext-http", re.compile(r"http://(?!(?:127\.0\.0\.1|localhost|\[::1\]|openbao|kubonad|sandboxd)\b)[A-Za-z0-9.-]+"),
     "Use HTTPS for non-loopback endpoints; loopback http only behind explicit policy."),
    ("CA007", "medium", "secret.plaintext-at-rest", re.compile(r"settings\.json.*llm_api_key|\.write_bytes\(.*private|writeFileSync\(.*secret", re.I),
     "Seal secrets at rest (enc:v2 with kid/AAD) or KMS/OpenBao; 0600/0700 perms."),
    ("CA008", "low", "hash.classical-compat", re.compile(r"\bSHA-?1\b|\bMD5\b|\bsha1\b|\bmd5\b", re.I),
     "Replace MD5/SHA-1; allow only non-security stable IDs with usedforsecurity=False."),
    ("CA009", "high", "pqc.ephemeral-fallback", re.compile(r"falling back to ephemeral|GenerateRecipientKeypair\(\)|ed25519\.keygen\(\)", re.I),
     "Persist or seal keys; never fall back to ephemeral production signing/encryption keys."),
    ("CA010", "medium", "backup.plaintext-default", re.compile(r"BACKUP_REQUIRE_ENCRYPTION[^\n]*:-0|BACKUP_PLAINTEXT_ACK[^\n]*:-1"),
     "Require encryption by default; plaintext requires explicit one-time acknowledgement."),
]

CBOM_ALG_RE = re.compile(r"Ed25519|ML-KEM-768|X25519|AES-256-GCM|HMAC-SHA256|SHA-256|SHA-384|ML-DSA-65|SLH-DSA")

# A file implementing/importing a hybrid or dual-signature stack legitimately
# mentions classical components (X25519, Ed25519) alongside PQC counterparts.
# CA003/CA004 are only actionable HIGH findings outside such context and outside
# comments/docstrings; inside a hybrid context they are expected advisory info.
HYBRID_CONTEXT_RE = re.compile(
    r"ML-?KEM|MLKEM|ML-?DSA|MLDSA|SLH-?DSA|SLHDSA|X25519MLKEM768|hybrid",
    re.I,
)
COMMENT_OR_DOCSTRING_RULES = frozenset({"CA003", "CA004"})


def _docstring_lines(text: str) -> set[int]:
    """Line numbers occupied by module/class/function docstrings (Python AST)."""
    lines: set[int] = set()
    try:
        tree = ast.parse(text)
    except SyntaxError:
        return lines
    for node in ast.walk(tree):
        if isinstance(node, (ast.Module, ast.ClassDef, ast.FunctionDef, ast.AsyncFunctionDef)):
            body = getattr(node, "body", None) or []
            if body and isinstance(body[0], ast.Expr) and isinstance(body[0].value, ast.Constant) \
                    and isinstance(body[0].value.value, str):
                start = getattr(body[0], "lineno", 0)
                end = getattr(body[0], "end_lineno", start) or start
                lines.update(range(start, end + 1))
    return lines


def _comment_lines(text: str) -> set[int]:
    """Line numbers containing Python comments (tokenize, plus simple // / block fallback)."""
    lines: set[int] = set()
    try:
        for tok in tokenize.generate_tokens(io.StringIO(text).readline):
            if tok.type == tokenize.COMMENT:
                lines.add(tok.start[0])
    except (tokenize.TokenError, IndentationError):
        pass
    for i, line in enumerate(text.splitlines(), 1):
        stripped = line.strip()
        if stripped.startswith(("//", "#", "/*", "*")):
            lines.add(i)
    return lines


def _sha256_bytes(data: bytes) -> str:
    return hexs(hash_sha256(data))


def _redact_snippet(line: str) -> str:
    # Never include a value that matched CA002 or any bearer/key shape.
    cleaned = re.sub(r"(?i)((?:api[_-]?key|secret|password|token)\s*[:=]\s*)(['\"]?)[^\s,'\"]+", r"\1\2[REDACTED]", line)
    cleaned = re.sub(r"\b(?:sk|pk|tok|kbt)_[A-Za-z0-9_-]{8,}\b", "[REDACTED]", cleaned)
    cleaned = re.sub(r"\b(?:Bearer|Basic)\s+\S+", "Bearer [REDACTED]", cleaned)
    return cleaned.strip()[:180]


def _load_cbom_algorithms() -> list[str]:
    if not CBOM_PATH.exists():
        return []
    try:
        bom = json.loads(CBOM_PATH.read_text())
        return sorted({c.get("name", "") for c in bom.get("components", []) if c.get("name")})
    except Exception:  # noqa: BLE001
        return []


def scan_path(path: str | os.PathLike, *, max_files: int = 2000, max_bytes: int = 1_000_000) -> dict[str, Any]:
    root = Path(path).resolve()
    if not root.exists():
        raise ValueError(f"scan path does not exist: {root}")
    files: list[Path] = []
    if root.is_file():
        files = [root]
    else:
        for p in sorted(root.rglob("*")):
            if not p.is_file() or any(part in SKIP_DIRS for part in p.parts):
                continue
            files.append(p)
            if len(files) > max_files:
                raise ValueError(f"scan file limit {max_files} exceeded: refusing")
    findings: list[dict[str, Any]] = []
    coverage_gaps: list[str] = []
    input_digest = b"\x00" * 32
    alg_hits: set[str] = set()
    scanned_files = 0
    for p in files:
        rel = str(p.relative_to(root)) if not root.is_file() else p.name
        try:
            size = p.stat().st_size
        except OSError:
            coverage_gaps.append(f"{rel}: unreadable")
            continue
        if size > max_bytes:
            coverage_gaps.append(f"{rel}: exceeds {max_bytes} byte scan limit")
            continue
        try:
            raw = p.read_bytes()
        except OSError:
            coverage_gaps.append(f"{rel}: unreadable")
            continue
        if b"\x00" in raw[:4096]:
            coverage_gaps.append(f"{rel}: binary content (not deep-scanned)")
            continue
        scanned_files += 1
        input_digest = hash_sha256(input_digest + rel.encode("utf-8") + b"\x00" + raw)
        try:
            text = raw.decode("utf-8", "replace")
        except Exception:  # noqa: BLE001
            coverage_gaps.append(f"{rel}: undecodable text")
            continue
        for alg in CBOM_ALG_RE.findall(text):
            alg_hits.add(alg)
        doc_lines = _docstring_lines(text)
        comment_lines = _comment_lines(text)
        hybrid_context = bool(HYBRID_CONTEXT_RE.search(text))
        for lineno, line in enumerate(text.splitlines(), 1):
            for rule_id, severity, rule, pattern, remediation in RULES:
                if pattern.search(line):
                    if rule_id in COMMENT_OR_DOCSTRING_RULES and (lineno in doc_lines or lineno in comment_lines):
                        continue
                    finding_severity = severity
                    triage = ""
                    finding_remediation = remediation
                    if rule_id in COMMENT_OR_DOCSTRING_RULES and hybrid_context:
                        finding_severity = "info"
                        triage = "expected_hybrid_component"
                        finding_remediation = (
                            "Expected classical component of a hybrid/dual-signature implementation; "
                            "verify every standalone classical-only path has a PQC counterpart."
                        )
                    findings.append({
                        "id": "", "rule_id": rule_id, "rule": rule, "severity": finding_severity,
                        "location": {"file": rel, "line": lineno},
                        "evidence": _redact_snippet(line),
                        "confidence": 0.9,
                        "remediation": finding_remediation,
                        "policy_ref": "docs/crypto/CRYPTO_POLICY.md",
                        **({"triage": triage} if triage else {}),
                    })
    findings.sort(key=lambda f: (f["location"]["file"], f["location"]["line"], f["rule_id"]))
    for i, f in enumerate(findings, 1):
        f["id"] = f"CA-{i:04d}"
    cbom_algs = _load_cbom_algorithms()
    known = " ".join(cbom_algs).lower()
    unregistered = sorted(a for a in alg_hits if a.lower() not in known and a not in {"SHA-256", "SHA-384"})
    summary = {sev: sum(1 for f in findings if f["severity"] == sev) for sev in ("critical", "high", "medium", "low", "info")}
    summary["findings_total"] = len(findings)
    summary["coverage_gaps"] = len(coverage_gaps)
    summary["scanned_files"] = scanned_files
    return {
        "report_version": 1,
        "advisory_only": True,
        "disclaimer": "Advisory engineering assessment, not a certification or compliance guarantee.",
        "tool": {**TOOL, "policy_sha256": _sha256_bytes(POLICY_PATH.read_bytes()) if POLICY_PATH.exists() else "",
                 "cbom_sha256": _sha256_bytes(CBOM_PATH.read_bytes()) if CBOM_PATH.exists() else ""},
        "input": {"path": str(path), "content_sha256": hexs(input_digest), "file_count": len(files)},
        "summary": summary,
        "cbom_diff": {"discovered_algorithms": sorted(alg_hits), "unregistered_in_cbom": unregistered},
        "findings": findings,
        "coverage_gaps": coverage_gaps,
    }


def scan_archive(archive_path: str | os.PathLike, *, max_files: int = 2000,
                 max_bytes: int = 1_000_000, max_total_bytes: int = 128 * 1024 * 1024) -> dict[str, Any]:
    """Safely extract a local zip/tar archive into an isolated temp dir (no
    network, no symlinks/devices, traversal/size/file-count caps) and scan."""
    src = Path(archive_path).resolve()
    if not src.is_file():
        raise ValueError(f"archive does not exist: {src}")
    raw_hash = hexs(hash_sha256(src.read_bytes() if src.stat().st_size <= 16 * 1024 * 1024 else b""))
    tmp = Path(tempfile.mkdtemp(prefix="kubona-crypto-audit-"))
    try:
        total = 0
        members = 0
        names = {str(src.name)}
        if zipfile.is_zipfile(src):
            with zipfile.ZipFile(src) as zf:
                for info in zf.infolist():
                    if info.is_dir():
                        continue
                    name = info.filename
                    _validate_member_name(name)
                    if (info.external_attr >> 16) & 0o170000 == 0o120000:
                        raise ValueError(f"archive symlink refused: {name!r}")
                    members += 1
                    total += info.file_size
                    if members > max_files:
                        raise ValueError(f"archive member limit {max_files} exceeded")
                    if total > max_total_bytes:
                        raise ValueError(f"archive expanded size limit {max_total_bytes} exceeded")
                    dest = tmp.joinpath(*Path(name).parts)
                    dest.parent.mkdir(parents=True, exist_ok=True)
                    with zf.open(info) as fin, dest.open("wb") as fout:
                        shutil.copyfileobj(fin, fout)
                    names.add(name)
        else:
            try:
                tf = tarfile.open(src, mode="r:*")
            except tarfile.TarError as exc:
                raise ValueError(f"unsupported archive format: {exc}") from exc
            with tf:
                for member in tf.getmembers():
                    if member.isdir():
                        continue
                    if member.issym() or member.islnk() or member.ischr() or member.isblk() or member.isfifo():
                        raise ValueError(f"archive special member refused: {member.name!r}")
                    _validate_member_name(member.name)
                    members += 1
                    total += member.size
                    if members > max_files:
                        raise ValueError(f"archive member limit {max_files} exceeded")
                    if total > max_total_bytes:
                        raise ValueError(f"archive expanded size limit {max_total_bytes} exceeded")
                    dest = tmp.joinpath(*Path(member.name).parts)
                    dest.parent.mkdir(parents=True, exist_ok=True)
                    fin = tf.extractfile(member)
                    if fin is None:
                        continue
                    with fin, dest.open("wb") as fout:
                        shutil.copyfileobj(fin, fout)
                    names.add(member.name)
        report = scan_path(tmp, max_files=max_files, max_bytes=max_bytes)
        report["input"]["archive_path"] = str(archive_path)
        report["input"]["archive_sha256"] = raw_hash
        report["input"]["archive_members"] = members
        report["input"]["archive_expanded_bytes"] = total
        return report
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def _validate_member_name(name: str) -> None:
    if not name or "\x00" in name or name.startswith("/") or "\\" in name:
        raise ValueError(f"archive member path refused: {name!r}")
    parts = Path(name).parts
    if any(part in ("..", "") for part in parts) or Path(name).is_absolute():
        raise ValueError(f"archive member traversal refused: {name!r}")


def render_markdown(report: dict[str, Any]) -> str:
    lines = [
        "# Kubona Crypto Audit Report (advisory)",
        "",
        f"> {report['disclaimer']}",
        "",
        f"- Policy SHA-256: `{report['tool']['policy_sha256']}`",
        f"- CBOM SHA-256: `{report['tool']['cbom_sha256']}`",
        f"- Files scanned: {report['summary']['scanned_files']}",
        f"- Findings: {report['summary']['findings_total']} "
        f"(critical={report['summary']['critical']}, high={report['summary']['high']}, "
        f"medium={report['summary']['medium']}, low={report['summary']['low']})",
        f"- Coverage gaps: {report['summary']['coverage_gaps']}",
        "",
        "## Findings",
        "",
    ]
    if not report["findings"]:
        lines.append("No findings for the scanned patterns. This is not proof of cryptographic safety.")
    for f in report["findings"]:
        lines += [
            f"### {f['id']} — {f['rule']} ({f['severity']})",
            f"- Location: `{f['location']['file']}:{f['location']['line']}`",
            f"- Rule: `{f['rule_id']}` · confidence {f['confidence']}",
            f"- Evidence (redacted): `{f['evidence']}`",
            f"- Remediation: {f['remediation']}",
            "",
        ]
    if report["coverage_gaps"]:
        lines += ["## Coverage gaps", ""] + [f"- {g}" for g in report["coverage_gaps"]] + [""]
    return "\n".join(lines)


def sign_report(report_bytes: bytes, ed25519_seed_file: str, mldsa_seed_file: str, kid: str = "crypto-audit") -> dict[str, Any]:
    """Dual-sign a canonical report with Ed25519 + ML-DSA-65 via kubona.crypto."""
    from kubona.crypto import ed25519_from_seed, mldsa65_from_seed, sign_dual

    ed_seed = Path(ed25519_seed_file).read_bytes()
    ml_seed = Path(mldsa_seed_file).read_bytes()
    if len(ed_seed) != 32 or len(ml_seed) != 32:
        raise ValueError("signing seed files must each contain exactly 32 bytes")
    ed_priv = ed25519_from_seed(ed_seed)
    ml_priv = mldsa65_from_seed(ml_seed)
    return sign_dual("kubona:crypto-audit-report:v1", report_bytes, kid, ed_priv, ml_priv)


def export_cbom() -> dict[str, Any]:
    """Return the tracked CycloneDX CBOM plus its digest for advisory consumers."""
    if not CBOM_PATH.exists():
        raise ValueError("tracked CBOM is missing")
    raw = CBOM_PATH.read_bytes()
    try:
        bom = json.loads(raw.decode("utf-8"))
    except Exception as exc:  # noqa: BLE001
        raise ValueError(f"tracked CBOM is unparseable: {exc}") from exc
    components = bom.get("components") if isinstance(bom.get("components"), list) else []
    return {
        "ok": True,
        "cbom_sha256": _sha256_bytes(raw),
        "component_count": len(components),
        "bom": bom,
    }


def explain_finding(finding: dict[str, Any], *, include_llm: bool = False) -> dict[str, Any]:
    """Explain one finding deterministically, optionally enriching with a local LLM.

    Only redacted fields already present in the report are sent to a local
    OpenAI-compatible model when explicitly opted in via
    KUBONA_CRYPTO_AUDIT_LLM=1. Failures fall back to the deterministic
    explanation with an explicit llm_error; no invented explanation is emitted.
    """
    if not isinstance(finding, dict) or not finding.get("rule_id") or not finding.get("rule"):
        raise ValueError("finding must include rule_id and rule")
    rule_id = str(finding["rule_id"])
    rule = str(finding["rule"])
    severity = str(finding.get("severity", "info"))
    remediation = str(finding.get("remediation", ""))
    location = finding.get("location") if isinstance(finding.get("location"), dict) else {}
    base = {
        "ok": True,
        "advisory_only": True,
        "finding_id": finding.get("id", ""),
        "rule_id": rule_id,
        "rule": rule,
        "severity": severity,
        "location": {"file": location.get("file", ""), "line": location.get("line", 0)},
        "summary": f"{rule_id} ({rule}, {severity}) at {location.get('file', '?')}:{location.get('line', '?')}",
        "why": remediation,
        "policy_ref": finding.get("policy_ref", "docs/crypto/CRYPTO_POLICY.md"),
        "verification": [
            "confirm the flagged location and surrounding context",
            "apply the remediation through a vetted facade/configuration",
            "rerun the deterministic crypto audit and security tests",
        ],
        "llm_used": False,
    }
    if not include_llm:
        return base
    import os

    if os.environ.get("KUBONA_CRYPTO_AUDIT_LLM", "") != "1":
        base["llm_note"] = "local LLM explainer disabled (set KUBONA_CRYPTO_AUDIT_LLM=1 to opt in)"
        return base
    try:
        from kubona.llm.openai_compat import OpenAICompatLLM

        base_url = os.environ.get("KUBONA_LLM_BASE_URL", "").strip()
        model = os.environ.get("KUBONA_LLM_MODEL", "").strip() or None
        if not base_url:
            raise ValueError("KUBONA_LLM_BASE_URL unset")
        llm = OpenAICompatLLM(base_url, default_model=model, provider="local-crypto-audit")
        prompt = (
            "Explain this redacted crypto audit finding and its remediation in 2-3 sentences. "
            "Do not invent facts beyond the JSON.\n"
            + json.dumps({
                "rule_id": rule_id, "rule": rule, "severity": severity,
                "remediation": remediation, "policy_ref": base["policy_ref"],
                "evidence": finding.get("evidence", ""),
            }, sort_keys=True)
        )
        text = llm.complete(
            "You are a concise cryptographic engineering assistant. Advisory only.",
            prompt,
            max_tokens=180,
            json_mode=False,
        )
        base["llm_explanation"] = str(text or "").strip()[:2000]
        base["llm_used"] = bool(base["llm_explanation"])
        if not base["llm_explanation"]:
            base["llm_error"] = "local LLM returned an empty explanation"
    except Exception as exc:  # noqa: BLE001 - optional enrichment, deterministic result remains
        base["llm_error"] = str(exc)[:300]
    return base


def evaluate_fixture_corpus(fixtures_path: str | os.PathLike | None = None) -> dict[str, Any]:
    """Run the tracked fixture corpus and report deterministic scanner metrics."""
    src = Path(fixtures_path) if fixtures_path is not None else FIXTURES_PATH
    payload = json.loads(src.read_text())
    cases = payload.get("cases")
    if not isinstance(cases, list) or not cases:
        raise ValueError("fixture corpus has no cases")
    total_expected = 0
    detected_expected = 0
    false_positives = 0
    per_case: list[dict[str, Any]] = []
    for case in cases:
        if not isinstance(case, dict) or not case.get("id") or not case.get("filename"):
            raise ValueError("fixture case requires id and filename")
        if Path(str(case["filename"])).is_absolute() or ".." in Path(str(case["filename"])).parts:
            raise ValueError(f"unsafe fixture filename: {case['filename']!r}")
        expected = set(case.get("expected_rules") or [])
        with tempfile.TemporaryDirectory(prefix="kubona-audit-fixture-") as td:
            path = Path(td) / str(case["filename"])
            path.write_text(str(case.get("content", "")))
            report = scan_path(td)
        found = {f["rule"] for f in report["findings"]}
        hit = expected & found
        extra = found - expected
        total_expected += len(expected)
        detected_expected += len(hit)
        false_positives += len(extra)
        per_case.append({
            "id": case["id"], "expected": sorted(expected), "detected": sorted(found),
            "missed": sorted(expected - found), "false_positives": sorted(extra),
        })
    precision = detected_expected / (detected_expected + false_positives) if (detected_expected + false_positives) else 1.0
    recall = detected_expected / total_expected if total_expected else 1.0
    f1 = (2 * precision * recall / (precision + recall)) if (precision + recall) else 0.0
    return {
        "ok": not any(c["missed"] or c["false_positives"] for c in per_case),
        "corpus": str(src),
        "cases": len(cases),
        "expected_findings": total_expected,
        "detected_expected": detected_expected,
        "false_positives": false_positives,
        "precision": round(precision, 4),
        "recall": round(recall, 4),
        "f1": round(f1, 4),
        "per_case": per_case,
    }
