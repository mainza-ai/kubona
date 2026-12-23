"""Science & Discovery MCP server (Phase 3): bridges external MCP agents
to Kubona's sovereign Go orchestrator (kubonad) for classical anchors,
structured experiments, discovery planning, hypotheses, research graphs,
persistent memory, manuscript verification, and session autonomy.

Every tool fails closed without KUBONA_CORE_URL / KUBONA_API_TOKEN (or when
kubonad refuses under budget, autonomy, or lock gates). Enforcement stays in
Go core — this server is a thin, fail-closed adapter.
"""

from __future__ import annotations

from kubona.mcp.schemas import (
    ChemistryBundleResult,
    ChemistryCircuitAuditResult,
    ChemistryExportResult,
    ChemistryPublicationResult,
    ChemistryPublicationVerifyResult,
    ChemistryResourceEstimateResult,
    ChemistryRunResult,
    ChemistrySafetyResult,
    ClassicalAnchorResult,
    DiscoveryPlanResult,
    ExperimentRunResult,
    HypothesisListResult,
    HypothesisRecordResult,
    ManuscriptVerifyResult,
    MemoryRecallResult,
    MemoryRetainResult,
    ResearchGraphResult,
    SessionAutonomyResult,
)

import math
import json
import os
import urllib.error
import urllib.request
from typing import Any
from urllib.parse import quote, urlencode

from mcp.server.mcpserver import MCPServer

mcp = MCPServer(
    "kubona-science",
    instructions=(
        "Kubona Science & Discovery server. Follow Kubona's scientific rule: "
        "always compute a classical anchor (get_classical_anchor) before claiming "
        "a quantum energy, gap, or advantage. Respect session autonomy "
        "(get_session_autonomy) before launching discovery or experiments."
    ),
)

# Must equal the kinds in core/pkg/api/experiments.go experimentJobType —
# tests/test_mcp_agent_workflows.py parses that switch and fails on drift, so
# a new Go kind cannot ship without reaching MCP agents.
ALLOWED_EXPERIMENT_KINDS = frozenset({
    "vqe",
    "geometry_optimization",
    "vqe_repeats",
    "pes",
    "qaoa",
    "excited_state",
    "reaction",
    "spin_chain",
    "thermodynamic_limit",
    "conjecture",
    "lattice_dynamics",
    "qec_code_eval",
    "qec_distance",
    "qec_memory_sim",
    "qec_campaign_a",
    "qec_campaign_b",
    "qec_magic_state_search",
    "classical_challenger",
    "chemistry_active_space",
    "periodic_band_gap",
    "sqd_offline",
    "bio_align",
})


def _core_url() -> str:
    return os.environ.get("KUBONA_CORE_URL", "http://127.0.0.1:8080").rstrip("/")


def _token() -> str | None:
    from kubona.mcp.outbound_auth import outbound_token
    return outbound_token()


def _unconfigured() -> dict[str, Any]:
    return {
        "ok": False,
        "error_code": "server_misconfigured",
        "error": (
            "science tools unconfigured: set KUBONA_CORE_URL and "
            "KUBONA_MCP_TOKEN/KUBONA_API_TOKEN (operator credential, never committed)"
        ),
    }


def _request(method: str, path: str, *, params: dict | None = None,
             payload: dict | None = None, timeout: int = 30) -> dict[str, Any]:
    token = _token()
    if not token:
        return _unconfigured()
    url = _core_url() + path
    if params:
        clean = {k: v for k, v in params.items() if v is not None and v != ""}
        if clean:
            url += "?" + urlencode(clean)
    headers = {"Authorization": f"Bearer {token}"}
    data: bytes | None = None
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8")
            parsed = json.loads(raw) if raw.strip() else {}
            return {"ok": True, "status": resp.status, "data": parsed}
    except urllib.error.HTTPError as e:
        raw = ""
        try:
            raw = e.read().decode("utf-8", errors="replace")
        except Exception:  # noqa: BLE001
            pass
        detail: Any = raw
        error_code = "bad_request" if e.code < 500 else "internal"
        try:
            body = json.loads(raw) if raw.strip() else {}
            if isinstance(body, dict):
                detail = body
                if isinstance(body.get("code"), str):
                    error_code = body["code"]
                elif isinstance(body.get("error_code"), str):
                    error_code = body["error_code"]
        except Exception:  # noqa: BLE001
            pass
        if e.code == 401:
            error_code = "unauthorized"
        elif e.code == 403 and error_code == "bad_request":
            error_code = "forbidden"
        elif e.code == 404 and error_code == "bad_request":
            error_code = "not_found"
        return {"ok": False, "status": e.code, "error_code": error_code, "error": detail}
    except Exception as e:  # noqa: BLE001 — surfaced as structured data
        return {"ok": False, "error_code": "bridge_unavailable", "error": f"kubonad request failed: {e}"}


def _validate_id(value: str, label: str) -> str | None:
    v = (value or "").strip()
    if not v or "/" in v or ".." in v:
        return f"invalid {label}: must be a non-empty identifier without '/' or '..'"
    return None


def get_classical_anchor(
    molecule: str,
    bond_distance_angstrom: float | None = None,
    basis: str = "sto-3g",
    bond_distance: float | None = None,
    bond_length: float | None = None,
) -> ClassicalAnchorResult:
    """Compute a PySCF classical reference anchor (RHF/FCI) via kubonad + bridge.

    Always call this before claiming a quantum energy, gap, or advantage.
    Fails closed when kubonad or the Python chemistry bridge is unavailable.
    Accepts ``bond_distance_angstrom`` (canonical) as well as ``bond_distance``
    and ``bond_length`` aliases to match ``vqe_run``/``pes``/``reaction`` tool schemas.
    """
    mol = (molecule or "").strip()
    if not mol:
        return {"ok": False, "error_code": "bad_request", "error": "molecule is required"}
    resolved_dist = bond_distance_angstrom
    if resolved_dist is None:
        resolved_dist = bond_distance
    if resolved_dist is None:
        resolved_dist = bond_length
    if resolved_dist is None:
        resolved_dist = 0.74
    try:
        dist_val = float(resolved_dist)
    except (TypeError, ValueError):
        return {
            "ok": False,
            "error_code": "bad_request",
            "error": "bond_distance_angstrom must be a number between 0.1 and 20.0",
        }
    if not (0.1 <= dist_val <= 20.0):
        return {
            "ok": False,
            "error_code": "bad_request",
            "error": "bond_distance_angstrom must be between 0.1 and 20.0",
        }
    return _request(
        "POST",
        "/api/chemistry/anchor",
        payload={
            "molecule": mol,
            "bond_distance_angstrom": dist_val,
            "basis": (basis or "sto-3g").strip(),
        },
        timeout=60,
    )


def run_experiment(
    session_id: str,
    kind: str,
    params: dict[str, Any] | None = None,
    budget_usd: float | None = None,
    request_id: str = "",
) -> ExperimentRunResult:
    """Run a structured Kubona experiment via POST /api/experiments.

    Supported kinds mirror the Go rail exactly: vqe, pes, qaoa, spin_chain,
    geometry_optimization, vqe_repeats, excited_state, reaction,
    thermodynamic_limit, conjecture, lattice_dynamics, classical_challenger
    (real classical chemistry methods with costs/anchors), chemistry_active_space
    (deterministic active-space diagnostics/candidates), periodic_band_gap
    (bounded 1D Hubbard/tight-binding exact-diagonalization toy model),
    sqd_offline (offline UCCSD-prep + S-CORE SQD simulator, active-space CASCI anchor),
    bio_align (bounded PDB/mmCIF C-alpha structural alignment/search;
    computational evidence only, never claimable), and the QEC kinds
    qec_code_eval, qec_distance, qec_memory_sim, qec_campaign_a,
    qec_campaign_b, qec_magic_state_search.
    QEC results are persisted in the qec_runs evidence rail (GET /api/qec/runs).
    """
    if err := _validate_id(session_id, "session_id"):
        return {"ok": False, "error_code": "bad_request", "error": err}
    k = (kind or "").strip()
    if k not in ALLOWED_EXPERIMENT_KINDS:
        return {
            "ok": False,
            "error_code": "bad_request",
            "error": f"unknown experiment kind {k!r}; allowed: {sorted(ALLOWED_EXPERIMENT_KINDS)}",
        }
    spec: dict[str, Any] = {"kind": k}
    if params:
        if not isinstance(params, dict):
            return {"ok": False, "error_code": "bad_request", "error": "params must be a JSON object"}
        spec.update(params)
        spec["kind"] = k
    body: dict[str, Any] = {"session_id": session_id.strip(), "kind": k, "spec": spec}
    if budget_usd is not None:
        if budget_usd < 0:
            return {"ok": False, "error_code": "bad_request", "error": "budget_usd must be >= 0"}
        body["budget_usd"] = float(budget_usd)
    if (request_id or "").strip():
        body["request_id"] = request_id.strip()
    return _request("POST", "/api/experiments", payload=body, timeout=120)


def plan_discovery(goal: str) -> DiscoveryPlanResult:
    """Generate a pre-registered discovery plan via POST /api/discovery/plan."""
    g = (goal or "").strip()
    if not g:
        return {"ok": False, "error_code": "bad_request", "error": "goal is required"}
    return _request("POST", "/api/discovery/plan", payload={"goal": g}, timeout=90)


def run_discovery(
    session_id: str,
    goal: str,
    steps: list[dict[str, Any]],
    step_timeout_s: int = 0,
    request_id: str = "",
    allow_failure: bool = False,
) -> DiscoveryPlanResult:
    """Execute a pre-registered discovery plan via POST /api/discovery/run."""
    if err := _validate_id(session_id, "session_id"):
        return {"ok": False, "error_code": "bad_request", "error": err}
    if not isinstance(steps, list) or not steps:
        return {"ok": False, "error_code": "bad_request", "error": "steps list is required"}
    body: dict[str, Any] = {
        "session_id": session_id.strip(),
        "goal": (goal or "").strip(),
        "steps": steps,
    }
    if step_timeout_s > 0:
        body["step_timeout_s"] = int(step_timeout_s)
    if (request_id or "").strip():
        body["request_id"] = request_id.strip()
    if allow_failure:
        body["allow_failure"] = True
    return _request("POST", "/api/discovery/run", payload=body, timeout=120)


def list_hypotheses(session_id: str) -> HypothesisListResult:
    """List persisted hypotheses and Elo rankings for a session."""
    if err := _validate_id(session_id, "session_id"):
        return {"ok": False, "error_code": "bad_request", "error": err}
    return _request("GET", f"/api/sessions/{quote(session_id.strip(), safe='')}/hypotheses")


def propose_hypothesis(
    session_id: str,
    goal: str = "",
    statement: str = "",
    rationale: str = "",
    falsifier: str = "",
    count: int = 3,
    use_llm: bool = True,
) -> HypothesisRecordResult:
    """Register a manual hypothesis (statement+rationale) or generate hypotheses (goal+use_llm)."""
    if err := _validate_id(session_id, "session_id"):
        return {"ok": False, "error_code": "bad_request", "error": err}
    stmt = (statement or "").strip()
    g = (goal or "").strip()
    if stmt:
        fals = (falsifier or "").strip()
        if not fals:
            return {
                "ok": False,
                "error_code": "bad_request",
                "error": "falsifier is required when submitting a manual hypothesis",
            }
        payload: dict[str, Any] = {
            "statement": stmt,
            "rationale": (rationale or "").strip(),
            "falsifier": fals,
        }
    elif g:
        payload = {"goal": g, "count": max(1, min(int(count), 10)), "use_llm": bool(use_llm)}
    else:
        return {
            "ok": False,
            "error_code": "bad_request",
            "error": "provide either statement (manual hypothesis) or goal (hypothesis generation)",
        }
    return _request(
        "POST",
        f"/api/sessions/{quote(session_id.strip(), safe='')}/hypotheses",
        payload=payload,
        timeout=120,
    )


def get_research_graph(session_id: str, since_seq: int = 0) -> ResearchGraphResult:
    """Read the byte-budgeted research graph summary (resumable via since_seq)."""
    if err := _validate_id(session_id, "session_id"):
        return {"ok": False, "error_code": "bad_request", "error": err}
    if since_seq < 0:
        return {"ok": False, "error_code": "bad_request", "error": "since_seq must be >= 0"}
    return _request(
        "GET",
        f"/api/sessions/{quote(session_id.strip(), safe='')}/research-graph",
        params={"since_seq": since_seq},
    )


def recall_memory(
    session_id: str,
    query: str,
    bank: str = "",
    limit: int = 10,
) -> MemoryRecallResult:
    """Recall tenant-scoped scientific memory (hybrid lexical + semantic)."""
    if err := _validate_id(session_id, "session_id"):
        return {"ok": False, "error_code": "bad_request", "error": err}
    if not (query or "").strip():
        return {"ok": False, "error_code": "bad_request", "error": "query is required"}
    if not (1 <= int(limit) <= 50):
        return {"ok": False, "error_code": "bad_request", "error": "limit must be 1..50"}
    return _request(
        "GET",
        "/api/memory/recall",
        params={"session_id": session_id.strip(), "q": query.strip(), "bank": bank, "limit": int(limit)},
    )


def retain_memory(
    session_id: str,
    content: str,
    bank: str = "world-facts",
    confidence: float = 0.8,
) -> MemoryRetainResult:
    """Persist a verified scientific finding into tenant-scoped memory."""
    if err := _validate_id(session_id, "session_id"):
        return {"ok": False, "error_code": "bad_request", "error": err}
    if not (content or "").strip():
        return {"ok": False, "error_code": "bad_request", "error": "content is required"}
    if not (0.0 <= float(confidence) <= 1.0):
        return {"ok": False, "error_code": "bad_request", "error": "confidence must be in [0, 1]"}
    return _request(
        "POST",
        "/api/memory/retain",
        payload={
            "session_id": session_id.strip(),
            "content": content.strip(),
            "bank": (bank or "world-facts").strip(),
            "confidence": float(confidence),
        },
    )


def verify_manuscript(session_id: str, manuscript_id: str) -> ManuscriptVerifyResult:
    """Run numeric & citation verification on a session manuscript before signoff."""
    if err := _validate_id(session_id, "session_id"):
        return {"ok": False, "error_code": "bad_request", "error": err}
    if err := _validate_id(manuscript_id, "manuscript_id"):
        return {"ok": False, "error_code": "bad_request", "error": err}
    return _request(
        "POST",
        f"/api/sessions/{quote(session_id.strip(), safe='')}/manuscripts/{quote(manuscript_id.strip(), safe='')}/verify",
        payload={},
        timeout=60,
    )


def get_session_autonomy(session_id: str) -> SessionAutonomyResult:
    """Inspect session agentic mode (agentic_enabled/locked), stage policy, and pending approvals."""
    if err := _validate_id(session_id, "session_id"):
        return {"ok": False, "error_code": "bad_request", "error": err}
    sid = quote(session_id.strip(), safe="")
    policy = _request("GET", f"/api/sessions/{sid}/autonomy")
    if not policy.get("ok"):
        return policy
    approvals = _request("GET", f"/api/sessions/{sid}/approvals")
    return {
        "ok": True,
        "session_id": session_id.strip(),
        "autonomy": policy.get("data"),
        "pending_approvals": approvals.get("data") if approvals.get("ok") else None,
    }


def run_classical_challenger(session_id: str, problem: dict[str, Any], request_id: str = "") -> ChemistryRunResult:
    """Run the classical PySCF challenger ladder for one canonical chemistry problem.

    Advisory/classical evidence only (measured=false, claimable=false). Every
    requested method returns its own energy/convergence/cost entry; failed
    methods are recorded, never replaced.
    """
    if not isinstance(problem, dict):
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a JSON object"}
    return run_experiment(session_id, "classical_challenger", params=problem, request_id=request_id)


def select_active_space(session_id: str, problem: dict[str, Any], request_id: str = "") -> ChemistryRunResult:
    """Compute deterministic active-space candidates and diagnostics for a problem.

    Advisory only (claimable=false): returns MP2 natural-orbital and canonical
    frontier candidates, policy hash, and rationale. Never silently applies a
    chosen active space to the caller's problem.
    """
    if not isinstance(problem, dict):
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a JSON object"}
    return run_experiment(session_id, "chemistry_active_space", params=problem, request_id=request_id)


def export_chemistry(
    problem: dict[str, Any],
    format: str = "qcschema",
    energy_hartree: float | None = None,
) -> ChemistryExportResult:
    """Export a canonical chemistry problem as real FCIDUMP or QCSchema projection.

    Refuses TREXIO when the optional package is unavailable instead of emitting
    a mislabeled file.
    """
    if not isinstance(problem, dict):
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a JSON object"}
    fmt = (format or "qcschema").strip().lower()
    if fmt not in ("qcschema", "qcschema_projection", "fcidump", "trexio"):
        return {"ok": False, "error_code": "bad_request", "error": "format must be qcschema or fcidump"}
    payload: dict[str, Any] = {"format": fmt, "problem": problem}
    if energy_hartree is not None:
        payload["energy_hartree"] = float(energy_hartree)
    return _request("POST", "/api/chemistry/export", payload=payload, timeout=120)


def get_chemistry_bundle(
    result: dict[str, Any] | None = None,
    manifest: list[dict[str, Any]] | None = None,
    expected_manifest_hash: str = "",
) -> ChemistryBundleResult:
    """Verify and retrieve a bounded chemistry artifact bundle (base64 contents)."""
    payload: dict[str, Any] = {}
    if isinstance(result, dict):
        payload["result"] = result
    if isinstance(manifest, list):
        payload["manifest"] = manifest
    if not payload:
        return {"ok": False, "error_code": "bad_request", "error": "provide result or manifest"}
    if expected_manifest_hash:
        payload["expected_manifest_hash"] = expected_manifest_hash
    return _request("POST", "/api/chemistry/bundle", payload=payload, timeout=120)


def compare_chemistry_cost(
    classical_cpu_seconds: float,
    qpu_shots: int,
    qpu_seconds_per_shot: float,
    classical_wall_seconds: float | None = None,
    cpu_usd_per_hour: float = 0.0,
    qpu_usd_per_second: float = 0.0,
    qpu_overhead_seconds: float = 0.0,
) -> ChemistryResourceEstimateResult:
    """First-pass deterministic classical-vs-QPU cost/break-even estimate.

    Inputs are explicit caller fixtures; default local prices are 0.0. This is
    an estimate, never a live quote or quantum-advantage claim.
    """
    payload: dict[str, Any] = {
        "classical_cpu_seconds": float(classical_cpu_seconds),
        "qpu_shots": int(qpu_shots),
        "qpu_seconds_per_shot": float(qpu_seconds_per_shot),
        "cpu_usd_per_hour": float(cpu_usd_per_hour),
        "qpu_usd_per_second": float(qpu_usd_per_second),
        "qpu_overhead_seconds": float(qpu_overhead_seconds),
    }
    if classical_wall_seconds is not None:
        payload["classical_wall_seconds"] = float(classical_wall_seconds)
    return _request("POST", "/api/chemistry/cost", payload=payload, timeout=30)


def check_active_space_consistency(
    points: list[dict[str, Any]],
    expected_policy_hash: str = "",
    approval: dict[str, Any] | None = None,
) -> ChemistryRunResult:
    """Check active-space policy hashes across points; report protocol_diff on change."""
    if not isinstance(points, list) or not points:
        return {"ok": False, "error_code": "bad_request", "error": "points must be a non-empty list"}
    payload: dict[str, Any] = {"points": points}
    if expected_policy_hash:
        payload["expected_policy_hash"] = expected_policy_hash
    if isinstance(approval, dict):
        payload["approval"] = approval
    return _request("POST", "/api/chemistry/protocol-check", payload=payload, timeout=30)


def run_chemistry_qse(
    problem: dict[str, Any],
    max_operators: int = 48,
    n_roots: int = 4,
    s_min: float = 1e-8,
) -> ChemistryRunResult:
    """Offline active-space QSE multi-root spectrum (classical determinant emulation).

    Bounded to ncas<=4 (dim<=64); returns exact-vs-QSE root errors and expansion
    basis metadata. measured=false/hardware=false/claimable=false.
    """
    if not isinstance(problem, dict):
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a JSON object"}
    return _request("POST", "/api/chemistry/qse", payload={
        **problem, "max_operators": int(max_operators), "n_roots": int(n_roots), "s_min": float(s_min),
    }, timeout=120)


def run_fragment_embedding(
    problem: dict[str, Any],
    fragment_atoms: list[int] | None = None,
    solvent: str | None = None,
    embedding_scheme: str = "fragment_boys_localized",
    solver: str = "casci",
    dmet_mode: str = "",
    impurity_solver: str = "",
) -> ChemistryRunResult:
    """Fragment-localized embedding (Boys CASCI/CCSD, opt-in DMET with FCI/CCSD impurity, or multi-fragment DMET via fragment_groups/fragments in the problem; open-shell DMET via exact spin-orbital FCI)."""
    if not isinstance(problem, dict):
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a JSON object"}
    has_groups = problem.get("fragment_groups") is not None or problem.get("fragments") is not None
    if fragment_atoms is not None:
        if not isinstance(fragment_atoms, list) or not fragment_atoms:
            return {"ok": False, "error_code": "bad_request", "error": "fragment_atoms must be a non-empty list"}
        payload: dict[str, Any] = {**problem, "fragment_atoms": fragment_atoms}
    elif has_groups:
        payload = {**problem}
    else:
        return {"ok": False, "error_code": "bad_request", "error": "fragment_atoms must be a non-empty list unless problem supplies fragment_groups/fragments"}
    if solvent:
        payload["solvent"] = solvent
    if embedding_scheme and embedding_scheme != "fragment_boys_localized":
        payload["embedding_scheme"] = embedding_scheme
    if solver and solver != "casci":
        payload["solver"] = solver
    if dmet_mode:
        payload["dmet_mode"] = dmet_mode
    if impurity_solver:
        payload["impurity_solver"] = impurity_solver
    return _request("POST", "/api/chemistry/embedding", payload=payload, timeout=120)


def run_vibrational_analysis(problem: dict[str, Any], displacement_angstrom: float = 0.005) -> ChemistryRunResult:
    """Harmonic finite-difference RHF/ROHF vibrational analysis (2-3 atoms, gas phase)."""
    if not isinstance(problem, dict):
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a JSON object"}
    return _request("POST", "/api/chemistry/vibrational", payload={
        **problem, "displacement_angstrom": float(displacement_angstrom),
    }, timeout=120)


def run_chemistry_nmr(problem: dict[str, Any]) -> ChemistryRunResult:
    """Bounded GIAO-RHF nuclear magnetic shielding for a small closed-shell gas-phase molecule (<=4 atoms, <=20 AOs)."""
    if not isinstance(problem, dict) or not problem:
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a non-empty chemistry problem object"}
    return _request("POST", "/api/chemistry/nmr", payload={**problem}, timeout=120)


def run_chem_bio_lead(
    structure: str,
    ligand_smiles: str,
    ligand_name: str = "",
    chain: str = "",
    contact_cutoff_angstrom: float = 4.5,
    context: str = "",
) -> ChemistryRunResult:
    """Ligand+protein contact context + heuristic ADMET profile (computational lead only).

    Never a binding/activity/safety claim; safety-screened; overclaim lock fields
    are always present.
    """
    if not isinstance(structure, str) or not structure.strip():
        return {"ok": False, "error_code": "bad_request", "error": "structure text is required"}
    if not isinstance(ligand_smiles, str) or not ligand_smiles.strip():
        return {"ok": False, "error_code": "bad_request", "error": "ligand_smiles is required"}
    payload: dict[str, Any] = {
        "structure": structure, "ligand_smiles": ligand_smiles,
        "ligand_name": ligand_name or "", "contact_cutoff_angstrom": float(contact_cutoff_angstrom),
        "context": context or "",
    }
    if chain:
        payload["chain"] = chain
    return _request("POST", "/api/chemistry/chem-bio", payload=payload, timeout=120)


def fit_chemistry_mlip(
    train_graphs: list[dict[str, Any]],
    train_energies: list[float],
    candidate_graphs: list[dict[str, Any]],
    hidden: int = 16,
    seed: int = 7,
    model: str = "graph_mlip",
    n_qubits: int = 4,
    ridge: float = 1e-6,
) -> ChemistryRunResult:
    """GraphMLIP or bounded quantum-kernel QML screening; advisory until anchored."""
    if not isinstance(train_graphs, list) or not train_graphs:
        return {"ok": False, "error_code": "bad_request", "error": "train_graphs must be a non-empty list"}
    if not isinstance(train_energies, list) or len(train_energies) != len(train_graphs):
        return {"ok": False, "error_code": "bad_request", "error": "train_energies must match train_graphs"}
    if not isinstance(candidate_graphs, list):
        return {"ok": False, "error_code": "bad_request", "error": "candidate_graphs must be a list"}
    return _request("POST", "/api/chemistry/mlip-screen", payload={
        "train_graphs": train_graphs, "train_energies": train_energies,
        "candidate_graphs": candidate_graphs, "hidden": int(hidden), "seed": int(seed),
        "model": model, "n_qubits": int(n_qubits), "ridge": float(ridge),
    }, timeout=120)


def run_chemistry_harness(
    plan: dict[str, Any],
    goal_text: str = "",
    expected_plan_hash: str = "",
) -> ChemistryRunResult:
    """Validate and execute a bounded deterministic chemistry DraftPlan (<=3 stages, closed actions)."""
    if not isinstance(plan, dict):
        return {"ok": False, "error_code": "bad_request", "error": "plan must be a JSON object"}
    payload: dict[str, Any] = {"plan": plan}
    if goal_text:
        payload["goal_text"] = goal_text
    if expected_plan_hash:
        payload["expected_plan_hash"] = expected_plan_hash
    return _request("POST", "/api/chemistry/harness", payload=payload, timeout=180)


def run_qec_chemistry(
    code: str = "repetition",
    distance: int = 3,
    error_rate: float = 0.02,
    shots: int = 4096,
    seed: int = 7,
    logical_state: str = "1",
    pauli_coefficients: dict[str, float] | None = None,
    constant_energy: float = 0.0,
) -> ChemistryRunResult:
    """QEC-chemistry repetition-code logical vs physical energy simulation (Stim, offline).

    Simulates bit-flip noise and majority decoding; reports logical/physical energy
    errors and resource accounting. Never a hardware/chemical-accuracy claim.
    """
    payload: dict[str, Any] = {
        "code": code, "distance": int(distance), "error_rate": float(error_rate),
        "shots": int(shots), "seed": int(seed), "logical_state": logical_state,
        "pauli_coefficients": pauli_coefficients or {"Z": 1.0},
        "constant_energy": float(constant_energy),
    }
    return _request("POST", "/api/chemistry/qec", payload=payload, timeout=120)


def run_sqdrift(
    pauli_coefficients: dict[str, float],
    n_qubits: int = 2,
    time: float = 0.5,
    steps: int = 64,
    trajectories: int = 16,
    seed: int = 7,
    initial_state: str = "",
) -> ChemistryRunResult:
    """Bounded SqDRIFT stochastic compilation sampling (<=4 qubits, offline).

    Returns trajectory-sampled energy vs exact time-evolved reference; no
    synthetic convergence sequence and no hardware/claimable result.
    """
    if not isinstance(pauli_coefficients, dict) or not pauli_coefficients:
        return {"ok": False, "error_code": "bad_request", "error": "pauli_coefficients must be a non-empty object"}
    payload: dict[str, Any] = {
        "pauli_coefficients": pauli_coefficients, "n_qubits": int(n_qubits),
        "time": float(time), "steps": int(steps), "trajectories": int(trajectories),
        "seed": int(seed),
    }
    if initial_state:
        payload["initial_state"] = initial_state
    return _request("POST", "/api/chemistry/sqdrift", payload=payload, timeout=120)


def run_skqd(
    problem: dict,
    shots: int = 512,
    seed: int = 7,
    time_values: list[float] | None = None,
    trotter_reps: int = 1,
    max_subspace_dim: int = 256,
) -> ChemistryRunResult:
    """Bounded offline circuit-level SKQD time-evolution sampling + S-CORE subspace diagonalization (<=8 qubits, no hardware)."""
    if not isinstance(problem, dict) or not problem:
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a non-empty chemistry problem object"}
    payload: dict[str, Any] = {
        "problem": problem, "shots": int(shots), "seed": int(seed),
        "trotter_reps": int(trotter_reps), "max_subspace_dim": int(max_subspace_dim),
    }
    if time_values is not None:
        payload["time_values"] = time_values
    return _request("POST", "/api/chemistry/skqd", payload=payload, timeout=180)


def audit_chemistry_circuit(
    qasm: str,
    pauli_coefficients: dict[str, float],
    energy: float | None = None,
    energy_exact: float | None = None,
    claimable: bool = False,
    measured: bool = True,
    hardware: bool = False,
) -> ChemistryCircuitAuditResult:
    """Adversarial static audit of an OpenQASM 2.0 VQE circuit and Hamiltonian claims (no QPU spend)."""
    payload: dict[str, Any] = {
        "qasm": str(qasm or ""), "pauli_coefficients": pauli_coefficients if isinstance(pauli_coefficients, dict) else {},
        "claimable": bool(claimable), "measured": bool(measured), "hardware": bool(hardware),
    }
    if energy is not None:
        payload["energy"] = energy
    if energy_exact is not None:
        payload["energy_exact"] = energy_exact
    return _request("POST", "/api/chemistry/circuit-audit", payload=payload, timeout=60)


def replay_chemistry_result(recorded_result: dict) -> ChemistryRunResult:
    """Replay a recorded chemistry result via its artifact manifest + canonical problem and verify hashes/values."""
    if not isinstance(recorded_result, dict) or not recorded_result:
        return {"ok": False, "error_code": "bad_request", "error": "recorded_result must be a non-empty object"}
    return _request("POST", "/api/chemistry/replay", payload={"recorded_result": recorded_result}, timeout=180)


def run_chemistry_qpe(
    problem: dict[str, Any],
    n_eval: int = 10,
    shots: int = 2048,
    seed: int = 7,
) -> ChemistryRunResult:
    """Executable bounded active-space QPE circuit simulation (Gershgorin phase window, exact unitary synthesis, Aer)."""
    if not isinstance(problem, dict) or not problem:
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a non-empty chemistry problem object"}
    payload: dict[str, Any] = {**problem, "n_eval": int(n_eval), "shots": int(shots), "seed": int(seed)}
    return _request("POST", "/api/chemistry/qpe", payload=payload, timeout=180)


def run_chemistry_aimd(
    problem: dict[str, Any],
    steps: int = 4,
    timestep_fs: float = 0.25,
    temperature_k: float = 300.0,
    seed: int = 7,
    electronic_state: int = 0,
    excitation_method: str = "tda",
    surface_hopping: bool = False,
    n_states: int = 2,
    initial_state: int = 0,
    n_trajectories: int = 1,
    thermostat: str = "none",
    friction_per_fs: float = 0.1,
) -> ChemistryRunResult:
    """Bounded Born-Oppenheimer NVE/Langevin AIMD (ground RHF/ROHF, adiabatic TDA/TDHF root 1-4, or gas-phase closed-shell SA-CASSCF FSSH surface hopping; optional deterministic multi-trajectory FSSH ensemble <=8 and Langevin thermostat; 2-3 atoms, <=16 steps)."""
    if not isinstance(problem, dict) or not problem:
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a non-empty chemistry problem object"}
    if not isinstance(surface_hopping, bool):
        return {"ok": False, "error_code": "bad_request", "error": "surface_hopping must be a boolean"}
    if isinstance(electronic_state, bool) or not isinstance(electronic_state, int) or not (0 <= electronic_state <= 4):
        return {"ok": False, "error_code": "bad_request", "error": "electronic_state must be an integer in [0,4]"}
    if isinstance(n_states, bool) or not isinstance(n_states, int) or not (2 <= n_states <= 3):
        return {"ok": False, "error_code": "bad_request", "error": "n_states must be an integer in [2,3]"}
    if isinstance(initial_state, bool) or not isinstance(initial_state, int) or not (0 <= initial_state <= 2):
        return {"ok": False, "error_code": "bad_request", "error": "initial_state must be an integer in [0,2]"}
    if isinstance(n_trajectories, bool) or not isinstance(n_trajectories, int) or not (1 <= n_trajectories <= 8):
        return {"ok": False, "error_code": "bad_request", "error": "n_trajectories must be an integer in [1,8]"}
    if not isinstance(thermostat, str) or thermostat.strip().lower() not in ("none", "langevin"):
        return {"ok": False, "error_code": "bad_request", "error": "thermostat must be none or langevin"}
    try:
        friction_f = float(friction_per_fs)
    except (TypeError, ValueError):
        return {"ok": False, "error_code": "bad_request", "error": "friction_per_fs must be numeric"}
    if isinstance(friction_per_fs, bool) or not (1e-4 <= friction_f <= 10.0):
        return {"ok": False, "error_code": "bad_request", "error": "friction_per_fs must be in [1e-4,10]"}
    method_norm = str(excitation_method or "tda").strip().lower()
    if method_norm not in ("tda", "tdhf"):
        return {"ok": False, "error_code": "bad_request", "error": "excitation_method must be tda or tdhf"}
    try:
        steps_i = int(steps)
        timeout_f = float(timestep_fs)
        temp_f = float(temperature_k)
    except (TypeError, ValueError):
        return {"ok": False, "error_code": "bad_request", "error": "steps must be integer and timestep_fs/temperature_k numeric"}
    if isinstance(steps, float) and steps != steps_i:
        return {"ok": False, "error_code": "bad_request", "error": "steps must be an integer"}
    if isinstance(seed, bool) or not isinstance(seed, int):
        return {"ok": False, "error_code": "bad_request", "error": "seed must be an integer"}
    payload: dict[str, Any] = {**problem, "steps": steps_i, "timestep_fs": timeout_f,
                               "temperature_k": temp_f, "seed": int(seed),
                               "electronic_state": int(electronic_state),
                               "excitation_method": method_norm,
                               "surface_hopping": bool(surface_hopping),
                               "n_states": int(n_states),
                               "initial_state": int(initial_state),
                               "n_trajectories": int(n_trajectories),
                               "thermostat": thermostat.strip().lower(),
                               "friction_per_fs": friction_f}
    return _request("POST", "/api/chemistry/aimd", payload=payload, timeout=180)


def run_chemistry_pbc_dft(problem: dict[str, Any]) -> ChemistryRunResult:
    """Bounded k-point periodic Gaussian-basis DFT/HF band gap (closed-shell, <=6 atoms, <=16 k-points; not plane-wave)."""
    if not isinstance(problem, dict) or not problem:
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a non-empty chemistry problem object"}
    return _request("POST", "/api/chemistry/pbc-dft", payload={**problem}, timeout=180)


def run_chemistry_plane_wave_dft(spec: dict[str, Any]) -> ChemistryRunResult:
    """Bounded plane-wave Kohn-Sham LDA/LSDA solver with local plus optional caller-supplied nonlocal s-wave Gaussian projectors, spin/Fermi-Dirac options, and neutral-cell Ewald total/free energy (<=192 plane waves)."""
    if not isinstance(spec, dict) or not spec:
        return {"ok": False, "error_code": "bad_request", "error": "plane-wave spec must be a non-empty object"}
    return _request("POST", "/api/chemistry/plane-wave-dft", payload=dict(spec), timeout=180)


def build_chemistry_publication(
    result: dict[str, Any],
    problem: dict[str, Any],
    title: str = "",
    description: str = "",
) -> ChemistryPublicationResult:
    """Build a deterministic chemistry publication bundle with provenance/anchor/overclaim checks."""
    if not isinstance(result, dict) or not result:
        return {"ok": False, "error_code": "bad_request", "error": "result must be a non-empty object"}
    if not isinstance(problem, dict) or not problem:
        return {"ok": False, "error_code": "bad_request", "error": "problem must be a non-empty object"}
    return _request("POST", "/api/chemistry/publication/build", payload={
        "result": result, "problem": problem, "title": str(title or ""), "description": str(description or ""),
    }, timeout=120)


def verify_chemistry_publication(
    bundle: dict[str, Any] | None = None,
    signed_bundle: dict[str, Any] | None = None,
) -> ChemistryPublicationVerifyResult:
    """Verify a publication bundle or detached dual-signed publication envelope (Ed25519+ML-DSA-65)."""
    if isinstance(signed_bundle, dict) and signed_bundle:
        return _request("POST", "/api/chemistry/publication/verify", payload={"signed_bundle": signed_bundle}, timeout=60)
    if isinstance(bundle, dict) and bundle:
        return _request("POST", "/api/chemistry/publication/verify", payload={"bundle": bundle}, timeout=60)
    return {"ok": False, "error_code": "bad_request", "error": "bundle or signed_bundle object is required"}


def run_chemistry_worker_batch(
    requests: list[dict[str, Any]],
    max_workers: int = 2,
    timeout_s: float = 30.0,
    worker_mode: str = "local",
    distributed_lanczos: bool = False,
) -> ChemistryRunResult:
    """Run a bounded parallel batch of active-space diagonalization worker requests (local subprocesses or optional HPC command adapter; optional distributed matrix-free Lanczos over row blocks)."""
    if not isinstance(requests, list) or not requests or len(requests) > 16:
        return {"ok": False, "error_code": "bad_request", "error": "requests must be a list of 1..16 objects"}
    if not all(isinstance(r, dict) for r in requests):
        return {"ok": False, "error_code": "bad_request", "error": "requests entries must be JSON objects"}
    if not isinstance(distributed_lanczos, bool):
        return {"ok": False, "error_code": "bad_request", "error": "distributed_lanczos must be a boolean"}
    if distributed_lanczos and len(requests) != 1:
        return {"ok": False, "error_code": "bad_request", "error": "distributed_lanczos requires exactly one base request"}
    if isinstance(max_workers, bool):
        return {"ok": False, "error_code": "bad_request", "error": "max_workers must be an integer in [1,8]"}
    try:
        workers_int = int(max_workers)
        timeout_f = float(timeout_s)
    except (TypeError, ValueError):
        return {"ok": False, "error_code": "bad_request", "error": "max_workers must be integer and timeout_s numeric"}
    if isinstance(max_workers, float) and max_workers != workers_int:
        return {"ok": False, "error_code": "bad_request", "error": "max_workers must be an integer in [1,8]"}
    if workers_int < 1 or workers_int > 8:
        return {"ok": False, "error_code": "bad_request", "error": "max_workers must be an integer in [1,8]"}
    if not math.isfinite(timeout_f) or not (0.001 <= timeout_f <= 600):
        return {"ok": False, "error_code": "bad_request", "error": "timeout_s must be in [0.001,600]"}
    mode = str(worker_mode or "local").strip().lower()
    if mode not in ("local", "hpc"):
        return {"ok": False, "error_code": "bad_request", "error": "worker_mode must be local or hpc"}
    payload: dict[str, Any] = {
        "requests": requests, "max_workers": workers_int,
        "timeout_s": timeout_f, "worker_mode": mode,
    }
    if distributed_lanczos:
        payload["distributed_lanczos"] = True
    return _request("POST", "/api/chemistry/worker-batch", payload=payload, timeout=180)


def estimate_chemistry_resources(
    algorithm: str,
    n_qubits: int = 4,
    layers: int = 2,
    shots: int = 1024,
    pauli_coefficients: dict[str, float] | None = None,
    energy_error_hartree: float = 0.0016,
    pauli_term_count: int = 8,
    batches: int = 1,
    max_subspace_dim: int = 64,
) -> ChemistryResourceEstimateResult:
    """Classical-only resource estimate for QPE, VQE, or SQD chemistry algorithms.

    Returns explicit estimates + assumptions (estimate_only=true, claimable=false);
    never a measured runtime or hardware promise.
    """
    from kubona.chemistry.resource_estimator import (
        estimate_qpe_resources,
        estimate_sqd_resources,
        estimate_vqe_resources,
    )

    alg = (algorithm or "").strip().lower()
    try:
        if alg == "qpe":
            return {
                "ok": True,
                "data": estimate_qpe_resources(
                    pauli_coefficients=pauli_coefficients or {"ZZ": -1.0, "XX": 0.25},
                    energy_error_hartree=energy_error_hartree,
                    shots=shots,
                    system_qubits=n_qubits,
                ),
            }
        if alg == "vqe":
            return {
                "ok": True,
                "data": estimate_vqe_resources(
                    n_qubits=n_qubits, layers=layers,
                    pauli_term_count=pauli_term_count, shots=shots,
                ),
            }
        if alg == "sqd":
            return {
                "ok": True,
                "data": estimate_sqd_resources(
                    n_qubits=n_qubits, shots=shots, batches=batches,
                    max_subspace_dim=max_subspace_dim,
                ),
            }
    except ValueError as exc:
        return {"ok": False, "error_code": "bad_request", "error": str(exc)}
    return {
        "ok": False, "error_code": "bad_request",
        "error": "algorithm must be qpe, vqe, or sqd",
    }


def screen_chemistry_safety(text: str, action: str = "") -> ChemistrySafetyResult:
    """Screen a chemistry request/plan with the C4.9 hazard/action/precursor gate.

    Returns block/escalate/allow verdicts with versioned policy metadata; no raw
    request text is echoed. High-risk operational or acquisition requests are
    blocked; dual-use hazard topics require human escalation.
    """
    from kubona.chemistry.safety import screen_chemistry_request

    return {"ok": True, "data": screen_chemistry_request(str(text or ""), action=str(action or ""))}


mcp.add_tool(
    get_classical_anchor,
    name="get_classical_anchor",
    description="Compute PySCF classical reference anchor (RHF/FCI) via kubonad + bridge before claiming any quantum energy.",
)
mcp.add_tool(
    run_experiment,
    name="run_experiment",
    description=(
        "Run a structured Kubona experiment via kubonad: vqe, pes, qaoa, spin_chain, "
        "geometry_optimization, vqe_repeats, excited_state, reaction, thermodynamic_limit, "
        "conjecture, lattice_dynamics, classical_challenger, chemistry_active_space, "
        "periodic_band_gap (bounded 1D Hubbard/tight-binding exact-diagonalization toy model), "
        "sqd_offline (offline UCCSD-prep + S-CORE SQD simulator, active-space CASCI anchor), "
        "bio_align (bounded PDB/mmCIF structure alignment/search; computational evidence only, "
        "claimable=false), and the QEC kinds qec_code_eval, qec_distance, qec_memory_sim, "
        "qec_campaign_a, qec_campaign_b, qec_magic_state_search. "
        "QEC results are persisted in the qec_runs evidence rail."
    ),
)
mcp.add_tool(
    plan_discovery,
    name="plan_discovery",
    description="Generate a pre-registered scientific discovery plan via kubonad.",
)
mcp.add_tool(
    run_discovery,
    name="run_discovery",
    description="Execute a discovery plan via kubonad (subject to session autonomy and budget gates).",
)
mcp.add_tool(
    list_hypotheses,
    name="list_hypotheses",
    description="List persisted hypotheses and Elo tournament state for a session.",
)
mcp.add_tool(
    propose_hypothesis,
    name="propose_hypothesis",
    description="Register a candidate scientific hypothesis in a session.",
)
mcp.add_tool(
    get_research_graph,
    name="get_research_graph",
    description="Read the byte-budgeted research graph summary for a session (resumable via since_seq).",
)
mcp.add_tool(
    recall_memory,
    name="recall_memory",
    description="Recall tenant-scoped scientific memory (hybrid lexical + semantic) for a session.",
)
mcp.add_tool(
    retain_memory,
    name="retain_memory",
    description="Persist a verified scientific fact into tenant-scoped session memory.",
)
mcp.add_tool(
    verify_manuscript,
    name="verify_manuscript",
    description="Verify numeric claims and citations in a session manuscript before signoff.",
)
mcp.add_tool(
    get_session_autonomy,
    name="get_session_autonomy",
    description="Read session agentic mode (agentic_enabled/locked), stage autonomy policy, and pending approvals.",
)
mcp.add_tool(
    estimate_chemistry_resources,
    name="estimate_chemistry_resources",
    description="Classical-only resource estimate (QPE/VQE/SQD) with explicit assumptions; estimate_only=true, not a hardware measurement.",
)
mcp.add_tool(
    screen_chemistry_safety,
    name="screen_chemistry_safety",
    description="Screen chemistry request text with the C4.9 hazard/action/precursor safety gate (block/escalate/allow); no raw text echoed.",
)
mcp.add_tool(
    run_chemistry_qse,
    name="run_chemistry_qse",
    description="Offline active-space QSE multi-root excited-state calculation (bounded ncas<=4, classical determinant emulation, claimable=false).",
)
mcp.add_tool(
    run_fragment_embedding,
    name="run_fragment_embedding",
    description="Fragment-localized Boys embedding CASCI/CCSD or one-shot/self-consistent single-/multi-fragment DMET (closed-shell FCI/CCSD, open-shell exact spin-orbital FCI; bounded caps; gas-phase DMET or IEF-PCM Boys lane).",
)
mcp.add_tool(
    run_vibrational_analysis,
    name="run_vibrational_analysis",
    description="Harmonic finite-difference RHF/ROHF vibrational analysis for 2-3 atoms (gas phase or IEF-PCM solvent, model frequencies in cm^-1).",
)
mcp.add_tool(
    run_chemistry_nmr,
    name="run_chemistry_nmr",
    description="Bounded GIAO-RHF nuclear magnetic shielding tensors (ppm) for small closed-shell gas-phase molecules (<=4 atoms, <=20 AOs).",
)
mcp.add_tool(
    run_chem_bio_lead,
    name="run_chem_bio_lead",
    description="Ligand+protein contact context and heuristic ADMET profile; computational lead only, binding/activity not_assessed, safety-screened.",
)
mcp.add_tool(
    fit_chemistry_mlip,
    name="fit_chemistry_mlip",
    description="Pure-NumPy GraphMLIP screening of candidate molecular graphs; advisory-only until per-candidate reference anchoring.",
)
mcp.add_tool(
    run_chemistry_harness,
    name="run_chemistry_harness",
    description="Validate and execute a bounded deterministic chemistry DraftPlan (<=3 stages, closed action vocabulary, drift/safety refusal).",
)
mcp.add_tool(
    run_qec_chemistry,
    name="run_qec_chemistry",
    description="Offline Stim repetition-code QEC-chemistry simulation comparing logical vs physical energy error; simulation only, no hardware claim.",
)
mcp.add_tool(
    run_sqdrift,
    name="run_sqdrift",
    description="Bounded SqDRIFT stochastic compilation trajectory sampling for <=4-qubit Pauli Hamiltonians; offline simulation, not claimable.",
)
mcp.add_tool(
    run_skqd,
    name="run_skqd",
    description="Bounded offline SKQD: Lie-Trotter active-space evolution from HF, computational-basis sampling, S-CORE diagonalization; <=8 qubits, no hardware.",
)
mcp.add_tool(
    audit_chemistry_circuit,
    name="audit_chemistry_circuit",
    description="Adversarial static audit of an OpenQASM 2.0 VQE circuit + Hamiltonian: opaque/measure/reset refusal, spectral bounds, anchor/claim consistency.",
)
mcp.add_tool(
    replay_chemistry_result,
    name="replay_chemistry_result",
    description="Replay a recorded chemistry result from its stored canonical problem artifact and verify integrity/values; refuses tamper or unsupported kinds.",
)
mcp.add_tool(
    run_chemistry_worker_batch,
    name="run_chemistry_worker_batch",
    description="Bounded parallel chemistry diagonalization worker batch (<=16 requests, <=8 workers, local or HPC command adapter; optional distributed matrix-free Lanczos row-block diagonalization).",
)
mcp.add_tool(
    run_chemistry_qpe,
    name="run_chemistry_qpe",
    description="Executable bounded active-space QPE circuit simulation (<=4 system qubits, <=12 evaluation qubits, Aer; simulator only).",
)
mcp.add_tool(
    run_chemistry_aimd,
    name="run_chemistry_aimd",
    description="Bounded Born-Oppenheimer NVE/Langevin AIMD (ground RHF/ROHF or adiabatic TDA/TDHF root 1-4; gas phase or IEF-PCM ground state; opt-in gas-phase closed-shell SA-CASSCF FSSH surface hopping with explicit active space, optional deterministic multi-trajectory ensemble <=8 and Langevin thermostat; 2-3 atoms, <=16 steps).",
)
mcp.add_tool(
    run_chemistry_pbc_dft,
    name="run_chemistry_pbc_dft",
    description="Bounded k-point periodic Gaussian-basis DFT/HF band gap (closed-shell, <=6 atoms, <=16 k-points; not plane-wave).",
)
mcp.add_tool(
    run_chemistry_plane_wave_dft,
    name="run_chemistry_plane_wave_dft",
    description="Bounded plane-wave Kohn-Sham LDA/LSDA solver with local plus optional caller-supplied nonlocal Gaussian solid-harmonic projectors (l=0..3), collinear spin polarization, Fermi-Dirac smearing and neutral-cell Ewald total/free energy; l>=4/database absent; no hardware claim.",
)
mcp.add_tool(
    build_chemistry_publication,
    name="build_chemistry_publication",
    description="Build a deterministic chemistry publication bundle (provenance/method/anchor/overclaim checks) from result+problem.",
)
mcp.add_tool(
    verify_chemistry_publication,
    name="verify_chemistry_publication",
    description="Verify a chemistry publication bundle or detached dual Ed25519+ML-DSA-65 signed envelope.",
)
mcp.add_tool(
    run_classical_challenger,
    name="run_classical_challenger",
    description="Run real classical PySCF methods (RHF/ROHF/UHF, DFT, MP2, CCSD/(T), CASCI/CASSCF, FCI) with costs and provenance; classical evidence only.",
)
mcp.add_tool(
    select_active_space,
    name="select_active_space",
    description="Compute deterministic active-space candidates (MP2 natural orbitals + canonical frontier), diagnostics, and policy hash; advisory only.",
)
mcp.add_tool(
    export_chemistry,
    name="export_chemistry",
    description="Export a canonical chemistry problem as real FCIDUMP or QCSchema projection with content hash; TREXIO refuses if optional package absent.",
)
mcp.add_tool(
    get_chemistry_bundle,
    name="get_chemistry_bundle",
    description="Verify a chemistry artifact manifest and retrieve a bounded base64 bundle for offline replay/inspection.",
)
mcp.add_tool(
    compare_chemistry_cost,
    name="compare_chemistry_cost",
    description="First-pass deterministic classical-vs-QPU cost/break-even estimate from explicit caller price fixtures (never a live quote).",
)
mcp.add_tool(
    check_active_space_consistency,
    name="check_active_space_consistency",
    description="Check active-space policy hashes across a sweep/campaign; emits protocol_diff and blocks unapproved changes.",
)

if __name__ == "__main__":
    mcp.run()
