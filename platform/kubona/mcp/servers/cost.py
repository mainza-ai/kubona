"""Cost-governance MCP server — Phase 1.

Tools: create_session, estimate_cost (pre-flight), request_approval /
hold_approval / approve_approval / reject_approval (two-stage gate),
session_burn_rate (real-time telemetry), quote_payment / verify_payment
(x402-compatible payment interface).
"""

from __future__ import annotations

from kubona.mcp.schemas import (
    ApprovalTransitionResult,
    BurnRateResult,
    CodesignClaimResult,
    CodesignFrontierResult,
    CodesignRunResult,
    CodesignSpecResult,
    CostEstimateResult,
    PaymentQuoteResult,
    PaymentVerifyResult,
    SessionCreateResult,
)

from typing import Any

import asyncio
import threading

from mcp.server.mcpserver import MCPServer

from kubona.circuits import parse_qasm2
from kubona.cost.payment import payments_for
from kubona.schema import load_provider
from kubona.mcp.servers._stores import GOVERNANCE as _gov, SESSIONS as _sessions
from kubona.mcp import go_plane

mcp = MCPServer(
    "kubona-cost",
    instructions=(
        "Kubona Cost Governance server: create ceilinged sessions (`create_session`), "
        "run pre-flight estimates (`estimate_cost` — always heuristic; ceilings bind), "
        "monitor burn (`session_burn_rate`), and manage staged approvals or x402 quotes. "
        "NaN, Inf, and negative amounts fail closed everywhere."
    ),
)


# Stored quotes (W0.16): verify_payment checks the proof against the amount
# OWED (the stored quote for this session), never a caller-supplied amount —
# the old code re-quoted from caller input, so a $100 job verified with a
# $0.01 proof. Mismatched or missing stored quotes refuse.
_quotes: dict[str, float] = {}
_quotes_lock = threading.Lock()


def create_session(name: str, owner: str, budget_ceiling_usd: float | None = None) -> SessionCreateResult:
    """Open a session with a hard budget ceiling (None = default ceiling).

    Plane discipline (E-01): when the authoritative Go plane is configured the
    session is minted by kubonad so REST/Console/MCP share one session id and
    spend book. The in-process Python store is used only when the local plane
    is explicitly selected with KUBONA_MCP_PLANE=local.
    """
    plane = go_plane.resolve_plane()
    if plane == go_plane.PLANE_GO:
        return go_plane.create_session(name, owner, budget_ceiling_usd)
    if plane != go_plane.PLANE_LOCAL:
        return go_plane.plane_unconfigured_error()
    s = _sessions.create(name=name, owner=owner, budget_ceiling_usd=budget_ceiling_usd)
    return {"ok": True, "session_id": s.session_id, "budget_ceiling_usd": s.budget_ceiling_usd,
            "authoritative_plane": "local", "authoritative": False,
            "note": "local in-process dev plane explicitly selected (KUBONA_MCP_PLANE=local)"}


def estimate_cost(circuit_qasm: str, provider: str = "local-simulator", shots: int = 1024,
                  session_id: str | None = None) -> CostEstimateResult:
    """Estimate cost + pre-flight verdict against a session's ceiling."""
    circuit = parse_qasm2(circuit_qasm)
    capability = load_provider(provider)
    if session_id:
        if go_plane.resolve_plane() == go_plane.PLANE_GO:
            found = go_plane.get_session(session_id)
            if not found.get("ok"):
                return {"ok": False, "error": f"unknown session_id {session_id!r}", "error_code": "not_found"}
            sess = found["session"]
            est = capability.cost_estimate(shots, circuit)
            limit = float(sess.get("spend_limit_usd") or 0.0)
            spent = float(sess.get("current_spend_usd") or 0.0)
            estimated = float(est.get("estimated_usd") or 0.0)
            ok = (limit <= 0 and estimated <= 0.0) or (limit > 0 and spent + estimated <= limit)
            return {"ok": True, "provider": provider, "session_id": session_id,
                    "preflight_ok": ok,
                    "reason": "free tier" if estimated <= 0.0 else (
                        "within session ceiling" if ok else "estimate exceeds session remaining budget"),
                    "estimate": est, "authoritative_plane": "go"}
        session = _sessions.get(session_id)
        pf = _gov.preflight(capability, circuit, shots, session)
        return {"provider": provider, "session_id": session_id,
                "preflight_ok": pf["ok"], "reason": pf["reason"], "estimate": pf["estimate"]}
    est = capability.cost_estimate(shots, circuit)
    return {"provider": provider, "preflight_ok": est["estimated_usd"] == 0.0,
            "reason": "free tier" if est["estimated_usd"] == 0.0 else "session required for paid providers",
            "estimate": est}


def _go_approval_event(action: str, payload: dict) -> dict[str, Any]:
    rec = go_plane.write_record("mcp_approval", {"action": action, **payload})
    if not rec.get("ok"):
        return rec
    return rec


def request_approval(session_id: str, amount_usd: float, reason: str) -> ApprovalTransitionResult:
    if go_plane.resolve_plane() == go_plane.PLANE_GO:
        found = go_plane.get_session(session_id)
        if not found.get("ok"):
            return {"ok": False, "error": f"unknown session_id {session_id!r}", "error_code": "not_found"}
        if amount_usd is None or amount_usd != amount_usd or amount_usd in (float("inf"), float("-inf")) or amount_usd < 0:
            return {"ok": False, "error": "approval amount must be finite and >= 0", "error_code": "bad_request"}
        import uuid
        approval_id = uuid.uuid4().hex[:16]
        rec = _go_approval_event("requested", {"approval_id": approval_id, "session_id": session_id,
                                               "amount_usd": float(amount_usd), "reason": reason, "state": "requested"})
        if not rec.get("ok"):
            return rec
        return {"ok": True, "approval_id": approval_id, "state": "requested", "authoritative_plane": "go",
                "ledger_record_hash": rec.get("record_hash")}
    a = _gov.request_approval(session_id, amount_usd, reason)
    return {"ok": True, "approval_id": a.approval_id, "state": a.state}


def hold_approval(approval_id: str, reviewer: str = "operator") -> ApprovalTransitionResult:
    if go_plane.resolve_plane() == go_plane.PLANE_GO:
        rec = _go_approval_event("held", {"approval_id": approval_id, "reviewer": reviewer, "state": "held"})
        if not rec.get("ok"):
            return rec
        return {"ok": True, "approval_id": approval_id, "state": "held", "authoritative_plane": "go",
                "ledger_record_hash": rec.get("record_hash")}
    a = _gov.hold_approval(approval_id, reviewer)
    return {"ok": True, "approval_id": a.approval_id, "state": a.state}


def approve_approval(approval_id: str, reviewer: str = "operator", note: str | None = None,
                     tenant_id: str = "", job_hash: str = "") -> ApprovalTransitionResult:
    """Approve a held/requested approval. tenant_id + job_hash are required
    (the mandate binds them); the operator key comes from
    KUBONA_OPERATOR_PRIVKEY_HEX — unset refuses instead of minting
    unsigned (W0.9)."""
    from kubona.cost.mandate import operator_key_from_env
    try:
        key = operator_key_from_env()
    except ValueError as e:
        return {"ok": False, "error": str(e)}
    if go_plane.resolve_plane() == go_plane.PLANE_GO:
        if not tenant_id or not job_hash:
            return {"ok": False, "error": "approve on the Go plane requires tenant_id and job_hash", "error_code": "bad_request"}
        rec = _go_approval_event("approved", {"approval_id": approval_id, "reviewer": reviewer,
                                              "note": note or "", "tenant_id": tenant_id,
                                              "job_hash": job_hash, "state": "approved"})
        if not rec.get("ok"):
            return rec
        return {"ok": True, "approval_id": approval_id, "state": "approved", "authoritative_plane": "go",
                "ledger_record_hash": rec.get("record_hash")}
    try:
        a = _gov.approve(approval_id, reviewer, note,
                         tenant_id=tenant_id, job_hash=job_hash, signing_key=key)
    except RuntimeError as e:
        return {"ok": False, "error": str(e)}
    return {"ok": True, "approval_id": a.approval_id, "state": a.state}


def reject_approval(approval_id: str, reviewer: str = "operator", note: str = "") -> ApprovalTransitionResult:
    if go_plane.resolve_plane() == go_plane.PLANE_GO:
        rec = _go_approval_event("rejected", {"approval_id": approval_id, "reviewer": reviewer,
                                              "note": note, "state": "rejected"})
        if not rec.get("ok"):
            return rec
        return {"ok": True, "approval_id": approval_id, "state": "rejected", "authoritative_plane": "go",
                "ledger_record_hash": rec.get("record_hash")}
    a = _gov.reject(approval_id, reviewer, note)
    return {"ok": True, "approval_id": a.approval_id, "state": a.state}


def session_burn_rate(session_id: str) -> BurnRateResult:
    if go_plane.resolve_plane() == go_plane.PLANE_GO:
        return go_plane.session_burn_rate(session_id)
    try:
        br = _gov.burn_rate(session_id)
        return {"ok": True, **br}
    except KeyError:
        return {"ok": False, "error": f"unknown session_id {session_id!r}"}


def quote_payment(session_id: str, amount_usd: float) -> PaymentQuoteResult:
    if go_plane.resolve_plane() == go_plane.PLANE_GO:
        found = go_plane.get_session(session_id)
        if not found.get("ok"):
            return {"ok": False, "error": f"unknown session_id {session_id!r}", "error_code": "not_found"}
    """x402-compatible quote: the request IS the transaction (HTTP 402)."""
    try:
        _sessions.get(session_id)
    except KeyError:
        return {"ok": False, "error": f"unknown session_id {session_id!r}"}
    try:
        pay = payments_for(amount_usd)
    except ValueError as e:
        return {"ok": False, "error": str(e)}
    quote = pay.quote(job_ref=session_id, amount_usd=amount_usd)
    with _quotes_lock:
        _quotes[session_id] = quote.amount_usd
    return {"ok": True, **quote.to_dict()}


def verify_payment(session_id: str, proof: str, amount_usd: float) -> PaymentVerifyResult:
    if go_plane.resolve_plane() == go_plane.PLANE_GO:
        found = go_plane.get_session(session_id)
        if not found.get("ok"):
            return {"ok": False, "error": f"unknown session_id {session_id!r}", "error_code": "not_found"}
    """Verify a proof against the STORED quote for this session (W0.16)."""
    try:
        _sessions.get(session_id)
    except KeyError:
        return {"ok": False, "error": f"unknown session_id {session_id!r}"}
    with _quotes_lock:
        owed = _quotes.get(session_id)
    if owed is None:
        return {"ok": False, "error": "no stored quote for this session: quote first, then verify"}
    if amount_usd != owed:
        return {"ok": False,
                "error": f"verify amount ${amount_usd} does not match quoted ${owed}: refusing"}
    pay = payments_for(owed)
    quote = pay.quote(job_ref=session_id, amount_usd=owed)
    return pay.verify(proof, quote)


def codesign_rerun(
    session_id: str,
    spec_kind: str = "and2",
    budget_steps: int = 4,
    seed: int = 7,
    num_tests: int = 64,
    max_failures: int = 0,
    kappa: int = 1,
    max_tokens_per_step: int = 512,
    max_usd: float = 0.0,
    request_id: str | None = None,
) -> CodesignRunResult:
    """Run the governed circuit-proposal rerun through the Go API.

    This is the scoped agent rail for C5b: the MCP server never holds an LLM
    key and never calls a model directly. It forwards to
    `POST /api/codesign/rerun` with the operator bearer; the Go core owns the
    role/settings, BYOK estimate, bounds, and sealed receipt.

    `request_id` is returned (generated if absent) so a caller can retry the
    same receipt after a transient failure instead of double-spending.
    """
    import json
    import os
    import urllib.error
    import urllib.request
    import uuid

    from kubona.mcp.outbound_auth import outbound_token
    token = outbound_token()
    if not token:
        return {"ok": False, "error": "KUBONA_MCP_TOKEN/KUBONA_API_TOKEN absent: rerun requires operator auth (no anonymous spend)"}
    if not session_id.strip():
        return {"ok": False, "error": "session_id is required: rerun is spend-attributed"}
    if not 1 <= budget_steps <= 48:
        return {"ok": False, "error": "budget_steps must be in [1,48]: refusing"}
    if not 1 <= max_tokens_per_step <= 1024:
        return {"ok": False, "error": "max_tokens_per_step must be in [1,1024]: refusing"}
    if not 1 <= num_tests <= 512:
        return {"ok": False, "error": "num_tests must be in [1,512]: refusing"}
    if not 0 <= max_failures <= num_tests:
        return {"ok": False, "error": "max_failures must be in [0,num_tests]: refusing"}
    if not 1 <= kappa <= 3:
        return {"ok": False, "error": "kappa must be in [1,3]: refusing"}
    if seed < 0:
        return {"ok": False, "error": "seed must be >= 0: refusing"}
    if max_usd < 0:
        return {"ok": False, "error": "max_usd must be >= 0: refusing"}
    rid = request_id or uuid.uuid4().hex
    body = {
        "session_id": session_id,
        "request_id": rid,
        "spec_kind": spec_kind,
        "budget_steps": budget_steps,
        "seed": seed,
        "num_tests": num_tests,
        "max_failures": max_failures,
        "kappa": kappa,
        "max_tokens_per_step": max_tokens_per_step,
        "max_usd": max_usd,
    }
    base = os.environ.get("KUBONA_API_URL", "http://127.0.0.1:8080").rstrip("/")
    req = urllib.request.Request(
        f"{base}/api/codesign/rerun",
        data=json.dumps(body).encode("utf-8"),
        headers={
            "Content-Type": "application/json",
            "Authorization": f"Bearer {token}",
        },
        method="POST",
    )
    try:
        with urllib.request.urlopen(req, timeout=660) as resp:
            out = json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", "replace")
        try:
            err = json.loads(raw)
            msg = err.get("message") or err.get("error") or raw[:280]
        except Exception:
            msg = raw[:280]
        return {"ok": False, "error": str(msg)[:280], "request_id": rid, "http_status": e.code}
    except Exception as e:  # noqa: BLE001 — transport refusal, never a fake success
        return {"ok": False, "error": f"rerun API unreachable: {e}"[:280], "request_id": rid}
    if not isinstance(out, dict) or out.get("ok") is not True:
        msg = out.get("message") or out.get("error") if isinstance(out, dict) else "unparseable response"
        return {"ok": False, "error": str(msg)[:280], "request_id": rid}
    return out


def _codesign_api_call(
    method: str,
    path: str,
    body: dict | None = None,
    *,
    require_token: bool = False,
    timeout: int = 120,
) -> dict[str, Any]:
    """Shared HTTP helper for Codesign MCP tools talking to kubonad."""
    import json
    import os
    import urllib.error
    import urllib.request

    from kubona.mcp.outbound_auth import outbound_token
    token = outbound_token()
    if require_token and not token:
        return {"ok": False, "error": "KUBONA_MCP_TOKEN/KUBONA_API_TOKEN absent: this operation requires operator auth"}
    base = os.environ.get("KUBONA_API_URL", "http://127.0.0.1:8080").rstrip("/")
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    data = json.dumps(body).encode("utf-8") if body is not None else None
    req = urllib.request.Request(f"{base}{path}", data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            out = json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", "replace")
        try:
            err = json.loads(raw)
            msg = err.get("message") or err.get("error") or raw[:280]
        except Exception:
            msg = raw[:280]
        return {"ok": False, "error": str(msg)[:280], "http_status": e.code}
    except Exception as e:  # noqa: BLE001 — transport refusal, never a fake success
        return {"ok": False, "error": f"codesign API unreachable: {e}"[:280]}
    if not isinstance(out, dict):
        return {"ok": False, "error": "unparseable response from kubonad"}
    return out


def codesign_spec(spec_kind: str = "and2") -> CodesignSpecResult:
    """Return metadata and supported kinds for a Kickmix circuit specification."""
    from kubona.codesign.specs import NAMED_KINDS, build_spec

    try:
        spec = build_spec(spec_kind)
    except Exception as e:
        return {
            "ok": False,
            "error": str(e),
            "supported_kinds": list(NAMED_KINDS),
        }
    return {
        "ok": True,
        "spec_kind": spec_kind,
        "num_qubits": spec.num_qubits,
        "inputs": list(spec.inputs),
        "outputs": list(spec.outputs),
        "ancillas": list(spec.ancillas),
        "exhaustive_domain_size": 1 << len(spec.inputs),
        "supported_kinds": list(NAMED_KINDS),
    }


def codesign_evaluate(
    spec_kind: str,
    artifact: list,
    session_id: str = "",
    num_tests: int = 64,
    kappa: int = 1,
    seed: int = 7,
) -> CodesignRunResult:
    """Evaluate a Kickmix circuit artifact via kubonad; receipts in SQLite when session_id is set."""
    if not spec_kind.strip():
        return {"ok": False, "error": "spec_kind is required"}
    if not isinstance(artifact, list) or not artifact:
        return {"ok": False, "error": "artifact must be a non-empty list of [op, qubits, cond] tuples"}
    payload: dict = {
        "spec_kind": spec_kind,
        "artifact": artifact,
        "num_tests": num_tests,
        "kappa": kappa,
        "seed": seed,
    }
    if session_id.strip():
        payload["session_id"] = session_id.strip()
    return _codesign_api_call("POST", "/api/codesign/evaluate", payload, require_token=bool(session_id.strip()))


def codesign_frontier(entries: list, kappa: int = 1) -> CodesignFrontierResult:
    """Score a batch of circuit metrics onto the MAP-Elites and Pareto frontiers."""
    if not isinstance(entries, list) or not entries:
        return {"ok": False, "error": "entries must be a non-empty list"}
    return _codesign_api_call("POST", "/api/codesign/frontier", {"entries": entries, "kappa": kappa})


def codesign_verify(session_id: str, run_id: str) -> CodesignRunResult:
    """Fetch a persisted session-scoped codesign run receipt and its verification details."""
    import urllib.parse

    if not session_id.strip() or not run_id.strip():
        return {"ok": False, "error": "session_id and run_id are required"}
    q = urllib.parse.urlencode({"session_id": session_id.strip()})
    rid = urllib.parse.quote(run_id.strip(), safe="")
    return _codesign_api_call("GET", f"/api/codesign/runs/{rid}?{q}", require_token=True)


def codesign_claim(
    session_id: str,
    claim_id: str,
    code_name: str,
    eval_run_id: str,
    baseline_run_id: str,
    repro_run_id: str,
    held_out_run_id: str = "",
) -> CodesignClaimResult:
    """Register a server-derived circuit discovery claim (C0-C7) from session-owned codesign runs."""
    if not all(x.strip() for x in (session_id, claim_id, code_name, eval_run_id, baseline_run_id, repro_run_id)):
        return {
            "ok": False,
            "error": "session_id, claim_id, code_name, eval_run_id, baseline_run_id, and repro_run_id are required",
        }
    import urllib.parse

    sid = urllib.parse.quote(session_id.strip(), safe="")
    payload: dict = {
        "claim_id": claim_id.strip(),
        "kind": "circuit",
        "code_name": code_name.strip(),
        "eval_run_id": eval_run_id.strip(),
        "baseline_run_id": baseline_run_id.strip(),
        "repro_run_id": repro_run_id.strip(),
    }
    if held_out_run_id.strip():
        payload["held_out_run_id"] = held_out_run_id.strip()
    return _codesign_api_call("POST", f"/api/sessions/{sid}/discovery-claims", payload, require_token=True)


for fn, desc in [
    (create_session, "Open a session with a hard budget ceiling."),
    (estimate_cost, "Estimate cost + pre-flight verdict for a circuit on a provider."),
    (request_approval, "Request spend approval (stage 1: REVIEW)."),
    (hold_approval, "Hold an approval for review (stage 2: HOLD)."),
    (approve_approval, "Approve a held/requested approval."),
    (reject_approval, "Reject an approval with a note."),
    (session_burn_rate, "Real-time burn-rate telemetry for a session."),
    (quote_payment, "x402-compatible price quote (the request is the transaction)."),
    (verify_payment, "Verify an x402 payment proof."),
    (codesign_rerun, "Run the governed circuit-proposal rerun via the Go API (BYOK estimate)."),
    (codesign_spec, "Inspect a Kickmix circuit specification and its exhaustive domain size."),
    (codesign_evaluate, "Evaluate a Kickmix circuit artifact and optionally persist a session-scoped receipt."),
    (codesign_frontier, "Project circuit candidates onto the MAP-Elites and Pareto frontiers."),
    (codesign_verify, "Retrieve a persisted session-scoped codesign run receipt by run_id."),
    (codesign_claim, "Create a server-derived circuit discovery claim (C0-C7) from persisted codesign runs."),
]:
    mcp.add_tool(fn, name=fn.__name__, description=desc)

if __name__ == "__main__":
    asyncio.run(mcp.run_stdio_async())
