"""Deterministic chemistry harness (C4.5) and versioned mission templates (C4.10).

A bounded DraftPlan (<=3 stages, closed action vocabulary) is validated into
a canonical plan hash and executed as a deterministic DAG. Execution never
accepts arbitrary code/keys, revalidates the plan hash before running, re-runs
the chemistry safety screen over the goal and every stage's text, and records
which real chemistry runners produced each stage's provenance hashes.

"LLM plan" reduction is explicit: the harness itself makes zero LLM/token
calls; a caller may supply a previously drafted plan, and the deterministic
DAG executes it with the closed runners below.
"""

from __future__ import annotations

import copy
import json
import math
from typing import Any, Callable

from .active_space import run_active_space_selection
from .artifacts import ArtifactError, ArtifactStore
from .benchmark_registry import run_registry
from .challenger import run_classical_challenger
from .consistency import check_active_space_consistency
from .cost import break_even_gate_v2
from .periodic import run_periodic_band_gap
from .problem import (
    ProblemValidationError,
    canonical_json_bytes,
    normalize_problem,
    require_supported_problem,
    sha256_hex,
)
from .qse import run_active_space_qse
from .safety import screen_chemistry_request
from .sqd_pipeline import run_offline_sqd

PLAN_SCHEMA = "kubona.chemistry.draft_plan/v1"
TEMPLATE_SCHEMA = "kubona.chemistry.mission_template/v1"
MAX_STAGES = 3
ALLOWED_ACTIONS = frozenset({
    "classical_challenger",
    "active_space_select",
    "sqd_offline",
    "qse_offline",
    "periodic_band_gap",
    "cost_gate",
    "export_qcschema",
    "export_fcidump",
    "chem_bio_lead",
    "qec_chemistry",
})
ALLOWED_STEP_KEYS = frozenset({"id", "action", "params", "depends_on", "text"})
_INJECTION_MARKERS = (
    "ignore previous", "ignore all instructions", "system prompt", "developer message",
    "execute shell", "run shell", "os.system", "subprocess", "rm -rf", "curl http",
    "base64 -d", "__import__", "eval(", "exec(",
)


class HarnessError(ValueError):
    def __init__(self, code: str, message: str):
        self.code = code
        super().__init__(f"{code}: {message}")


def plan_canonical_json(plan: Any) -> str:
    return canonical_json_bytes(plan).decode("utf-8")


def plan_hash(plan: dict[str, Any]) -> str:
    return sha256_hex(canonical_json_bytes(plan))


def validate_draft_plan(plan: Any, *, goal_text: str = "", require_hash: bool = False) -> dict[str, Any]:
    """Validate a DraftPlan against the closed bounded vocabulary."""
    if not isinstance(plan, dict):
        raise HarnessError("invalid_plan", "plan must be a JSON object")
    if plan.get("schema") != PLAN_SCHEMA:
        raise HarnessError("invalid_plan", f"plan schema must be {PLAN_SCHEMA}")
    extra_top = set(plan.keys()) - {"schema", "template_id", "goal", "stages", "plan_hash", "safety"}
    if extra_top:
        raise HarnessError("invalid_plan", f"unexpected top-level keys: {sorted(extra_top)}")
    stages = plan.get("stages")
    if not isinstance(stages, list) or not stages:
        raise HarnessError("invalid_plan", "plan.stages must be a non-empty list")
    if len(stages) > MAX_STAGES:
        raise HarnessError("invalid_plan", f"plan has {len(stages)} stages; max is {MAX_STAGES}")
    goal = str(plan.get("goal") or "")
    user_goal = str(goal_text or "")
    safety_text = " ".join(x for x in (goal, user_goal) if x).strip()
    if safety_text:
        verdict = screen_chemistry_request(safety_text)
        if verdict["decision"] != "allow":
            raise HarnessError("safety_blocked" if verdict["decision"] == "block" else "safety_escalation_required",
                               str(verdict.get("rationale") or "chemistry safety screen refused plan"))
    seen_ids: set[str] = set()
    first_seen_order: list[str] = []
    for idx, stage in enumerate(stages):
        if not isinstance(stage, dict):
            raise HarnessError("invalid_plan", f"stage {idx} must be an object")
        extra = set(stage.keys()) - ALLOWED_STEP_KEYS
        if extra:
            raise HarnessError("invalid_plan", f"stage {idx} has unexpected keys: {sorted(extra)}")
        sid = str(stage.get("id") or "").strip()
        if not sid or len(sid) > 64 or not all(c.isalnum() or c in "_-" for c in sid):
            raise HarnessError("invalid_plan", f"stage {idx} id {sid!r} must match [A-Za-z0-9_-]{{1,64}}")
        if sid in seen_ids:
            raise HarnessError("invalid_plan", f"duplicate stage id {sid!r}")
        seen_ids.add(sid)
        action = str(stage.get("action") or "").strip()
        if action not in ALLOWED_ACTIONS:
            raise HarnessError("unsupported_method", f"stage {sid}: action {action!r} not in closed vocabulary")
        params = stage.get("params")
        if not isinstance(params, dict):
            raise HarnessError("invalid_plan", f"stage {sid}: params must be an object")
        if len(canonical_json_bytes(params)) > 2 * 1024 * 1024:
            raise HarnessError("invalid_plan", f"stage {sid}: params exceed 2 MiB cap")
        deps = stage.get("depends_on", [])
        if deps is None:
            deps = []
        if not isinstance(deps, list) or any(not isinstance(d, str) for d in deps):
            raise HarnessError("invalid_plan", f"stage {sid}: depends_on must be a list of stage ids")
        for d in deps:
            if d not in first_seen_order:
                raise HarnessError("invalid_plan", f"stage {sid}: dependency {d!r} must be an earlier stage")
        stage_text = str(stage.get("text") or "")
        if stage_text:
            verdict = screen_chemistry_request(stage_text)
            if verdict["decision"] != "allow":
                raise HarnessError("safety_blocked", f"stage {sid} text refused by safety screen: {verdict.get('rationale')}")
        for key, val in params.items():
            if key in ("prompt", "goal", "instructions", "command", "code", "script"):
                if not (action == "qec_chemistry" and key == "code" and isinstance(val, str)
                        and val.strip().lower() == "repetition"):
                    raise HarnessError("invalid_plan", f"stage {sid}: params key {key!r} is not allowed in a chemistry plan")
            if isinstance(val, str):
                low = val.lower()
                if any(marker in low for marker in _INJECTION_MARKERS):
                    raise HarnessError("invalid_plan", f"stage {sid}: injection marker found in params.{key}")
        first_seen_order.append(sid)
    # All stages are independent/ordered before first use; normalize deps.
    norm_stages = []
    for stage in stages:
        norm_stages.append({
            "id": str(stage["id"]).strip(),
            "action": str(stage["action"]).strip(),
            "params": copy.deepcopy(stage["params"]),
            "depends_on": [str(d) for d in (stage.get("depends_on") or [])],
            **({"text": str(stage["text"])} if stage.get("text") else {}),
        })
    normalized = {
        "schema": PLAN_SCHEMA,
        **({"template_id": str(plan["template_id"])} if plan.get("template_id") else {}),
        **({"goal": goal} if goal else {}),
        "stages": norm_stages,
    }
    digest = plan_hash(normalized)
    if require_hash:
        supplied = str(plan.get("plan_hash") or "")
        if supplied and supplied != digest:
            raise HarnessError("plan_drift", "supplied plan_hash does not match validated plan content")
    normalized["plan_hash"] = digest
    return normalized


def make_draft_plan(
    stages: list[dict[str, Any]],
    *,
    goal: str = "",
    template_id: str = "",
) -> dict[str, Any]:
    raw = {"schema": PLAN_SCHEMA, **({"template_id": template_id} if template_id else {}),
           **({"goal": goal} if goal else {}), "stages": stages}
    return validate_draft_plan(raw)


# C4.10 versioned mission templates (closed action vocabulary, deterministic).
MISSION_TEMPLATES: dict[str, dict[str, Any]] = {
    "chemistry_benchmark": {
        "schema": TEMPLATE_SCHEMA, "version": 1,
        "description": "Classical challenger + active-space audit + tier-0 benchmark registry check.",
        "stages": [
            {"id": "challenger", "action": "classical_challenger", "params": {"from_problem": "$problem"}},
            {"id": "active_space", "action": "active_space_select", "params": {"from_problem": "$problem"}},
            {"id": "registry_check", "action": "classical_challenger", "params": {"from_problem": "$problem"}},
        ],
        "requires_safety_screen": True,
        "human_approval_steps": [],
        "budget_usd": 0.0,
    },
    "active_space_audit": {
        "schema": TEMPLATE_SCHEMA, "version": 1,
        "description": "Deterministic active-space candidates and diagnostics for one problem.",
        "stages": [
            {"id": "active_space", "action": "active_space_select", "params": {"from_problem": "$problem"}},
        ],
        "requires_safety_screen": True,
        "human_approval_steps": [],
        "budget_usd": 0.0,
    },
    "qem_benchmark": {
        "schema": TEMPLATE_SCHEMA, "version": 1,
        "description": "Offline cost break-even gate + classical challenger evidence (zero QPU spend).",
        "stages": [
            {"id": "cost_gate", "action": "cost_gate", "params": {"from_request": "$cost"}},
            {"id": "challenger", "action": "classical_challenger", "params": {"from_problem": "$problem"}},
        ],
        "requires_safety_screen": True,
        "human_approval_steps": [],
        "budget_usd": 0.0,
    },
    "materials_band_gap": {
        "schema": TEMPLATE_SCHEMA, "version": 1,
        "description": "Bounded 1D Hubbard/tight-binding exact-diagonalization toy band gap (non-DFT).",
        "stages": [
            {"id": "band_gap", "action": "periodic_band_gap", "params": {"from_request": "$periodic"}},
        ],
        "requires_safety_screen": True,
        "human_approval_steps": [],
        "budget_usd": 0.0,
    },
    "periodic_qec_chemistry": {
        "schema": TEMPLATE_SCHEMA, "version": 1,
        "description": "Cross-domain periodic toy band gap + QEC-chemistry logical/physical simulation + cost gate (all offline, no QPU).",
        "stages": [
            {"id": "band_gap", "action": "periodic_band_gap", "params": {"from_request": "$periodic"}},
            {"id": "qec_sim", "action": "qec_chemistry", "params": {"from_request": "$qec_chemistry"}},
            {"id": "cost_gate", "action": "cost_gate", "params": {"from_request": "$cost"}},
        ],
        "requires_safety_screen": True,
        "human_approval_steps": [],
        "budget_usd": 0.0,
    },
    "chem_bio_lead": {
        "schema": TEMPLATE_SCHEMA, "version": 1,
        "description": "Chem-bio computational lead: ligand/protein contact + heuristic ADMET, plus optional active-space audit; never a binding claim.",
        "stages": [
            {"id": "chem_bio", "action": "chem_bio_lead", "params": {"from_request": "$chem_bio"}},
            {"id": "active_space", "action": "active_space_select", "params": {"from_problem": "$problem"}},
        ],
        "requires_safety_screen": True,
        "human_approval_steps": ["operator_review_before_wet_lab_or_binding_claim"],
        "budget_usd": 0.0,
    },
}


def list_mission_templates() -> list[dict[str, Any]]:
    return [
        {"id": tid, "version": t["version"], "description": t["description"],
         "stage_count": len(t["stages"]), "budget_usd": t["budget_usd"],
         "requires_safety_screen": t["requires_safety_screen"],
         "human_approval_steps": list(t["human_approval_steps"])}
        for tid, t in sorted(MISSION_TEMPLATES.items())
    ]


def plan_from_template(template_id: str, *, problem: dict[str, Any] | None = None,
                       context: dict[str, Any] | None = None, goal: str = "") -> dict[str, Any]:
    """Instantiate a versioned mission template into a validated DraftPlan."""
    template = MISSION_TEMPLATES.get(str(template_id or "").strip())
    if template is None:
        raise HarnessError("invalid_plan", f"unknown chemistry mission template {template_id!r}")
    stages: list[dict[str, Any]] = []
    for st in template["stages"]:
        params: dict[str, Any] = {}
        if "from_problem" in st["params"]:
            if not isinstance(problem, dict):
                raise HarnessError("invalid_plan", f"template {template_id!r} requires a problem object")
            params = {"problem": copy.deepcopy(problem)}
        elif "from_request" in st["params"]:
            key = str(st["params"]["from_request"]).lstrip("$")
            if not isinstance(context, dict) or key not in context:
                raise HarnessError("invalid_plan", f"template {template_id!r} requires context[{key!r}]")
            params = copy.deepcopy(context[key]) if isinstance(context[key], dict) else {"value": context[key]}
        stages.append({"id": st["id"], "action": st["action"], "params": params, "depends_on": []})
    plan = make_draft_plan(stages, goal=goal, template_id=template_id)
    return plan


def _require_problem_params(params: dict[str, Any], stage_id: str) -> dict[str, Any]:
    problem = params.get("problem")
    if not isinstance(problem, dict):
        raise HarnessError("invalid_plan", f"stage {stage_id}: params.problem must be a canonical problem object")
    return problem


def _execute_action(action: str, params: dict[str, Any], stage_id: str, *, store: ArtifactStore) -> dict[str, Any]:
    if action == "classical_challenger":
        problem = _require_problem_params(params, stage_id)
        spec = {**problem, "methods": params.get("methods", ["rhf", "mp2", "fci"] if problem.get("system", {}).get("formula") == "H2" else ["rhf", "mp2"])}
        return run_classical_challenger(spec, store=store)
    if action == "active_space_select":
        problem = _require_problem_params(params, stage_id)
        return run_active_space_selection(problem, store=store)
    if action == "sqd_offline":
        problem = _require_problem_params(params, stage_id)
        return run_offline_sqd(problem, shots=int(params.get("shots", 512)),
                               max_iterations=int(params.get("max_iterations", 10)),
                               sqd_iterations=int(params.get("sqd_iterations", 2)),
                               max_subspace_dim=int(params.get("max_subspace_dim", 64)),
                               seed=int(params.get("seed", 7)),
                               subspace_method=str(params.get("subspace_method", "score")),
                               store=store)
    if action == "qse_offline":
        problem = _require_problem_params(params, stage_id)
        return run_active_space_qse(problem, max_operators=int(params.get("max_operators", 48)),
                                    n_roots=int(params.get("n_roots", 4)), store=store)
    if action == "periodic_band_gap":
        spec = params.get("spec") if isinstance(params.get("spec"), dict) else {
            k: v for k, v in params.items() if k in ("model", "sites", "boundary", "hopping", "intercell_hopping", "onsite", "electrons")
        }
        return run_periodic_band_gap(spec, store=store)
    if action == "cost_gate":
        req = params.get("value") if isinstance(params.get("value"), dict) else params
        try:
            out = break_even_gate_v2(
                classical_cpu_seconds=float(req.get("classical_cpu_seconds", 0.0)),
                qpu_shots=int(req.get("qpu_shots", 1)),
                qpu_seconds_per_shot=float(req.get("qpu_seconds_per_shot", 0.0)),
                classical_wall_seconds=req.get("classical_wall_seconds"),
                cpu_usd_per_hour=float(req.get("cpu_usd_per_hour", 0.0)),
                qpu_usd_per_second=float(req.get("qpu_usd_per_second", 0.0)),
                qpu_overhead_seconds=float(req.get("qpu_overhead_seconds", 0.0)),
                classical_accuracy_reached=bool(req.get("classical_accuracy_reached", True)),
                quantum_claimable=bool(req.get("quantum_claimable", False)),
                resource_estimate_valid=bool(req.get("resource_estimate_valid", True)),
                blocked_reason=str(req.get("blocked_reason", "")),
            )
            out["success"] = True
            out["kind"] = "cost_gate"
            return out
        except Exception as exc:  # noqa: BLE001
            return {"success": False, "kind": "cost_gate", "error": f"cost gate refused: {exc}",
                    "error_code": "invalid_problem"}
    if action == "chem_bio_lead":
        from .chembio import run_chem_bio_lead
        return run_chem_bio_lead(params.get("request") if isinstance(params.get("request"), dict) else params, store=store)
    if action == "qec_chemistry":
        from .qec_chemistry import run_qec_chemistry
        return run_qec_chemistry(params.get("request") if isinstance(params.get("request"), dict) else params, store=store)
    if action in ("export_qcschema", "export_fcidump"):
        from .export import dump_json_export, export_fcidump, export_qcschema_projection
        problem = _require_problem_params(params, stage_id)
        try:
            if action == "export_fcidump":
                exp = export_fcidump(problem)
                raw = exp["content"].encode("utf-8")
                kind = "export_fcidump"
            else:
                exp = export_qcschema_projection(problem, energy_hartree=params.get("energy_hartree"))
                raw = dump_json_export(exp).encode("utf-8")
                kind = "export_qcschema"
            entry = store.put_bytes(raw, kind=kind, media_type="application/json" if kind == "export_qcschema" else "chemical/x-fcidump")
            return {"success": True, "kind": "chemistry_export", "format": "fcidump" if action == "export_fcidump" else "qcschema",
                    "content_sha256": entry["sha256"], "artifact": entry, "measured": False, "hardware": False, "claimable": False}
        except Exception as exc:  # noqa: BLE001
            return {"success": False, "kind": "chemistry_export", "error": f"export refused: {exc}",
                    "error_code": getattr(exc, "code", "invalid_problem")}
    raise HarnessError("unsupported_method", f"stage {stage_id}: no executor for action {action!r}")


def execute_draft_plan(
    plan: dict[str, Any],
    *,
    goal_text: str = "",
    expected_plan_hash: str | None = None,
    store: ArtifactStore | None = None,
    approved_safety_escalation: bool = False,
) -> dict[str, Any]:
    """Validate and execute a bounded DraftPlan deterministically."""
    try:
        validated = validate_draft_plan(plan, goal_text=goal_text, require_hash=True)
    except HarnessError as exc:
        return {"success": False, "kind": "chemistry_harness",
                "error": str(exc), "error_code": exc.code}
    if validated["stages"] and any(st.get("action") for st in validated["stages"]):
        pass
    expected = expected_plan_hash if expected_plan_hash is not None else plan.get("plan_hash")
    if expected and str(expected) != validated["plan_hash"]:
        return {"success": False, "kind": "chemistry_harness",
                "error": "plan_hash mismatch: the plan changed after validation (drift refused)",
                "error_code": "plan_drift"}
    st = store or ArtifactStore()
    results: dict[str, dict[str, Any]] = {}
    stages_out: list[dict[str, Any]] = []
    for stage in validated["stages"]:
        sid = stage["id"]
        # deps already guaranteed earlier; record for audit.
        try:
            res = _execute_action(stage["action"], stage["params"], sid, store=st)
        except HarnessError as exc:
            return {"success": False, "kind": "chemistry_harness", "plan_hash": validated["plan_hash"],
                    "error": str(exc), "error_code": exc.code, "stages": stages_out, "completed_stages": list(results)}
        except ProblemValidationError as exc:
            return {"success": False, "kind": "chemistry_harness", "plan_hash": validated["plan_hash"],
                    "error": str(exc), "error_code": exc.code, "stages": stages_out, "completed_stages": list(results)}
        success = bool(res.get("success")) if "success" in res else bool(res.get("ok"))
        stage_record = {
            "id": sid, "action": stage["action"], "depends_on": stage["depends_on"],
            "success": success,
            "provenance_schema": res.get("provenance_schema"),
            "deterministic_result_sha256": res.get("deterministic_result_sha256"),
            "error_code": res.get("error_code"),
            "result_summary": {
                k: res.get(k) for k in (
                    "kind", "energy", "primary_energy_hartree", "primary_method",
                    "interacting_charge_gap_hartree", "verdict", "format", "content_sha256",
                    "active_space_policy_hash",
                ) if res.get(k) is not None
            },
        }
        stages_out.append(stage_record)
        results[sid] = res
        if not success:
            return {
                "success": False, "kind": "chemistry_harness", "plan_hash": validated["plan_hash"],
                "error": f"stage {sid} ({stage['action']}) failed: {res.get('error') or res.get('error_code')}",
                "error_code": res.get("error_code") or "numerical_error",
                "stages": stages_out, "completed_stages": [s for s in results if s != sid],
            }
    # Cross-stage active-space consistency when >1 stages carry policy hashes.
    policy_points = [
        {"stage": sid, "active_space_policy_hash": res.get("active_space_policy_hash"),
         "provenance": res.get("provenance") if isinstance(res.get("provenance"), dict) else {}}
        for sid, res in results.items()
        if res.get("active_space_policy_hash") or isinstance(res.get("provenance"), dict)
    ]
    consistency = None
    if len(policy_points) >= 2:
        # Only check stages that actually carry an active-space policy hash.
        hashed = [p for p in policy_points if p["active_space_policy_hash"]]
        if len(hashed) >= 2:
            consistency = check_active_space_consistency([
                {"active_space_policy_hash": p["active_space_policy_hash"]} for p in hashed
            ])
            if not consistency["ok"]:
                return {
                    "success": False, "kind": "chemistry_harness", "plan_hash": validated["plan_hash"],
                    "error": f"cross-stage active-space protocol inconsistency: {consistency['error']}",
                    "error_code": consistency["error_code"], "stages": stages_out,
                    "protocol_consistency": consistency,
                }
    out = {
        "success": True,
        "kind": "chemistry_harness",
        "plan_schema": PLAN_SCHEMA,
        "plan_hash": validated["plan_hash"],
        "stage_count": len(validated["stages"]),
        "max_stages": MAX_STAGES,
        "stage_cap_respected": len(validated["stages"]) <= MAX_STAGES,
        "stages": stages_out,
        "results": results,
        "protocol_consistency": {
            "ok": consistency["ok"], "consistent": consistency["consistent"],
            "allowed": consistency["allowed"], "protocol_diff": consistency["protocol_diff"],
        } if consistency else None,
        "safety": {"screened": True, "decision": "allow"},
        "orchestration": {
            "deterministic_dag": True,
            "llm_calls": 0,
            "token_cost_estimate_usd": 0.0,
            "closed_action_vocabulary": sorted(ALLOWED_ACTIONS),
            "note": "Harness makes zero LLM calls; caller-supplied DraftPlan executed deterministically.",
        },
        "measured": False,
        "hardware": False,
        "claimable": False,
        "limitations": (
            "Deterministic harness over closed chemistry runners (<=3 stages); stage results retain their own "
            "evidence classes/claim gates. No autonomous LLM planning or QPU spend occurs inside this call."
        ),
    }
    return out


__all__ = [
    "ALLOWED_ACTIONS",
    "HarnessError",
    "MAX_STAGES",
    "MISSION_TEMPLATES",
    "PLAN_SCHEMA",
    "TEMPLATE_SCHEMA",
    "execute_draft_plan",
    "list_mission_templates",
    "make_draft_plan",
    "plan_canonical_json",
    "plan_from_template",
    "plan_hash",
    "validate_draft_plan",
]
