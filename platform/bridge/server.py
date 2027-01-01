"""
Python gRPC Server implementing QuantumBridgeService (proto/kubona.proto).
Exposes circuit execution, circuit cutting, classical chemistry anchors, epistemic evaluation,
and live scientific literature grounding.
"""
from __future__ import annotations

import functools
import contextlib
import hashlib
import hmac
import logging
import os
import queue
import sys
import threading
import time
from pathlib import Path
from concurrent import futures
import grpc

_DIR = Path(__file__).resolve().parent
if str(_DIR) not in sys.path:
    sys.path.insert(0, str(_DIR))
if str(_DIR / "proto") not in sys.path:
    sys.path.insert(0, str(_DIR / "proto"))

from proto import kubona_pb2, kubona_pb2_grpc  # noqa: E402
from chemistry import (  # noqa: E402
    evaluate_candidate_pipeline,
    evaluate_molecular_admet,
    solve_classical_anchor,
)
from epistemics import evaluate_claim_credibility  # noqa: E402
from executor import execute_qasm, cut_circuit_qasm  # noqa: E402
from simulator import trim_memory  # noqa: E402
from literature import get_last_literature_outages, merge_rank, search_arxiv, search_openalex, strip_jats, to_records  # noqa: E402
from krylov import solve_quantum_krylov  # noqa: E402
from mitigation import mitigate_circuit  # noqa: E402
from advantage_step import run_advantage_step  # noqa: E402

logging.basicConfig(level=logging.INFO, format="%(asctime)s [%(levelname)s] %(message)s")
logger = logging.getLogger("kubona-bridge")

# Bounded semaphore for heavy compute RPCs (RunExperiment, ExecuteQuantumKrylov,
# EvaluateDiscoveryPipeline, ComposeManuscript) so lightweight status, cancel,
# classical anchor, and literature RPCs always retain free gRPC worker threads.
_HEAVY_COMPUTE_SEM = threading.Semaphore(
    max(1, int(os.getenv("KUBONA_BRIDGE_HEAVY_CONCURRENCY", "6")))
)

# D-01: one shared canary executor. The old per-call ThreadPoolExecutor
# abandoned its worker thread on timeout (the thread kept running the canary
# after the RPC returned) and leaked a pool per call.
_CANARY_EXECUTOR = futures.ThreadPoolExecutor(
    max_workers=max(1, int(os.getenv("KUBONA_BRIDGE_CANARY_WORKERS", "2"))),
    thread_name_prefix="bridge-canary",
)


class ComputeSaturated(RuntimeError):
    """Raised when the bounded compute admission cannot grant a slot.

    gRPC callers receive RESOURCE_EXHAUSTED (mapped by the Go edge to a typed
    429 + Retry-After); direct in-process callers get this exception so the
    refusal is never mistaken for a queued run.
    """


def _retry_after_seconds() -> int:
    raw = os.getenv("KUBONA_BRIDGE_RETRY_AFTER_S", "2").strip()
    try:
        return max(1, int(raw))
    except ValueError:
        return 2


def _saturated_message(label: str) -> str:
    return (
        f"bridge compute is saturated ({label}); retry after "
        f"{_retry_after_seconds()}s — status/cancel/control RPCs stay responsive"
    )


def _acquire_compute(context, label: str) -> bool:
    """Non-blocking admission (D-01). Never parks a gRPC worker thread."""
    if _HEAVY_COMPUTE_SEM.acquire(blocking=False):
        return True
    message = _saturated_message(label)
    abort = getattr(context, "abort", None)
    if callable(abort):
        abort(grpc.StatusCode.RESOURCE_EXHAUSTED, message)
    return False


@contextlib.contextmanager
def _admission(context, label: str):
    if not _acquire_compute(context, label):
        raise ComputeSaturated(_saturated_message(label))
    try:
        yield
    finally:
        _HEAVY_COMPUTE_SEM.release()


def _admit_compute(fn):
    """Decorator: bounded, non-blocking admission around a compute handler.

    Excess calls abort immediately with RESOURCE_EXHAUSTED instead of
    occupying a gRPC thread, so QuantumJobStatus keeps its latency budget
    under a burst of slow experiments.
    """

    @functools.wraps(fn)
    def wrapped(self, request, context):
        with _admission(context, fn.__name__):
            return fn(self, request, context)

    return wrapped


def _trim_after_compute(fn):
    """D-03: always trim the simulation arena after a compute RPC.

    Applies on success and on error (the RPC returns a structured failure
    envelope rather than raising). A trim failure never masks the RPC outcome.
    """

    @functools.wraps(fn)
    def wrapped(self, request, context):
        try:
            return fn(self, request, context)
        finally:
            try:
                trim_memory()
            except Exception:  # noqa: BLE001 - trimming must never mask the result
                pass

    return wrapped


# Workflow gateway scopes (least privilege for bridge-executed workflows).
# Everything the workflow tools legitimately need (compiler reads, submit +
# read, cost reads + session management, provider catalog, provenance,
# observatory, loop management) — and deliberately NOT execution:override
# (cancel others' jobs), control:override (kill/pause others' loops) or
# cost:approve (approve spend). The old scopes=("*") made every bridged
# workflow god-mode; a forgotten kwargs change must never do that again.
_WORKFLOW_GATEWAY_SCOPES = (
    "compiler:read",
    "execution:submit", "execution:read",
    "cost:read", "cost:manage",
    "providers:read",
    "provenance:read", "provenance:write",
    "world:read", "world:write",
    "science:read", "science:execute",
    "control:read", "control:manage",
)


class _BridgeTokenAuth:
    """Authenticate the bridge-to-kubonad transport token as a per-caller operator.

    The bridge is a private compute plane. kubonad is the only intended
    caller, and it presents KUBONA_BRIDGE_TOKEN. The principal is scoped to
    the workflow tools above and labeled per caller (tenant/session) so
    audit entries attribute the bridged execution — never a bare god-mode
    ("*") principal shared by every caller.
    """

    def __init__(self, token: str, sub: str = "kubonad-bridge",
                 scopes: tuple = _WORKFLOW_GATEWAY_SCOPES, tenant: str = "default"):
        self._token = token
        self._sub = sub
        self._scopes = scopes
        self._tenant = tenant

    def verify(self, token: str):
        from kubona.core.auth import AuthError, Principal
        if not self._token or not hmac.compare_digest(token or "", self._token):
            raise AuthError("invalid or missing bridge token")
        return Principal(sub=self._sub, role="operator", scopes=tuple(self._scopes),
                         tenant=self._tenant)


def _workflow_auth(caller_label: str, tenant: str = "default"):
    """Gateway auth for one bridged workflow execution, fail-closed.

    The bridge token is required in ALL envs (no dev fallback): without it
    there is no authenticated principal to run workflow tools under.
    """
    token = os.getenv("KUBONA_BRIDGE_TOKEN", "")
    if not token:
        return None, ("bridge token is not configured: refusing "
                      "unauthenticated workflow execution")
    label = (caller_label or "").strip() or "uncategorized"
    return _BridgeTokenAuth(token, sub=f"kubonad-bridge:{label}", tenant=tenant or "default"), ""


# Must match cmd/kubonad/bridge_auth.go byte-for-byte. The shared vector in
# both test suites catches drift before it can authorize a wrong ceiling.
# D-04: streaming RPCs need a stream handler on the auth-deny path too;
# a unary handler there makes gRPC fail with an internal code instead of
# UNAUTHENTICATED.
_STREAM_METHODS = {"/kubona.QuantumBridgeService/StreamExperiment"}

_SESSION_ASSERTION_METHODS = {
    "/kubona.QuantumBridgeService/QuantumSubmit",
    "/kubona.QuantumBridgeService/WorkflowRun",
    "/kubona.QuantumBridgeService/RunWorkflowStep",
}


def _session_assertion_payload(request) -> str:
    return (f"{getattr(request, 'session_id', '')}|"
            f"{float(getattr(request, 'session_budget_ceiling_usd', 0.0) or 0.0):.6f}|"
            f"{float(getattr(request, 'session_spent_usd', 0.0) or 0.0):.6f}|"
            f"{getattr(request, 'tenant_id', '') or ''}|"
            f"{'true' if getattr(request, 'session_verified', False) else 'false'}")


def _session_assertion_mac(token: str, request) -> str:
    return hmac.new(token.encode(), _session_assertion_payload(request).encode(),
                    hashlib.sha256).hexdigest()


def _extract_traceparent(context) -> tuple[str, str]:
    """M4: Extract W3C traceparent and 128-bit trace_id from incoming gRPC metadata."""
    try:
        meta = dict(context.invocation_metadata() or ())
    except Exception:
        return "", ""
    tp = str(meta.get("traceparent", "") or "").strip()
    parts = tp.split("-")
    if len(parts) >= 4 and len(parts[1]) == 32 and len(parts[2]) == 16:
        return tp, parts[1]
    return tp, ""


def _verify_session_assertion(request, context, token: str) -> None:
    """Refuse a session mirror whose money/tenant fields are not Go-signed."""
    if not getattr(request, "session_verified", False):
        return
    md = dict(getattr(context, "invocation_metadata", lambda: ())() or ())
    got = md.get("x-kubona-session-assertion", "")
    want = _session_assertion_mac(token, request)
    if not got or not hmac.compare_digest(got, want):
        context.abort(grpc.StatusCode.UNAUTHENTICATED,
                      "session assertion missing or invalid: refusing self-declared money/tenant")


# Simulator-class backends are zero-cost local execution (mirrors Go
# jobs.isSimulatorBackend + Python execution._LOCAL_ONLY_PROVIDERS). Every
# other backend string names metered hardware and additionally requires a
# verified spend mandate — the bridge never relies solely on the Go edge
# for money.
_FREE_SIMULATOR_BACKENDS = frozenset({
    "", "local-simulator", "local_simulator",
    "aer", "qiskit-aer", "qiskit-aer-simulator",
    "statevector", "statevector_simulator",
    "gpu_simulator", "gpu-simulator",
})


def _is_paid_backend(provider: str) -> bool:
    return (provider or "").strip().lower() not in _FREE_SIMULATOR_BACKENDS


class _MandateRefused(ValueError):
    """Spend-mandate verification refused (fail-closed money gate)."""


def _verify_spend_mandate(mandate_ref_json: str, *, tenant_id: str,
                           session_id: str, qasm: str,
                           estimated_cost_usd: float,
                           expected_job_hash: str = "") -> None:
    """Verify the spend mandate inside QuantumSubmit before dispatch.

    Tenant + job-hash binding, budget cover, expiry, and Ed25519 signature
    (mirrors Go verifyMandateRef / Python verify_mandate). Raises
    _MandateRefused on invalid/missing mandate — the caller gets ok=False,
    never an enqueue.
    """
    from kubona.cost.mandate import (
        SpendMandate, canonical_job_binding, verify_mandate,
    )

    if not (mandate_ref_json or "").strip():
        raise _MandateRefused(
            "a signed spend mandate is required for paid-backend dispatch "
            "(mandate_ref_json missing)")
    try:
        import json as _json
        data = _json.loads(mandate_ref_json)
        mandate = SpendMandate(
            tenant_id=data["tenant_id"],
            job_hash=data["job_hash"],
            max_budget_usd=float(data["max_budget_usd"]),
            expiry_timestamp=data["expiry_timestamp"],
            public_key_hex=data["public_key_hex"],
            signature_hex=data["signature_hex"],
        )
    except Exception as e:
        raise _MandateRefused(
            f"mandate_ref_json must be the signed mandate JSON: {e}")
    if not mandate.signature_hex or not mandate.job_hash or not mandate.public_key_hex:
        raise _MandateRefused("unsigned or unbound mandate refused")
    target_hash = (expected_job_hash or "").strip() or canonical_job_binding(
        "circuit_run", session_id or "", qasm or ""
    )
    ok, reason = verify_mandate(mandate, tenant_id or "",
                                target_hash, float(estimated_cost_usd or 0.0))
    if not ok:
        raise _MandateRefused(f"spend mandate invalid: {reason}")


def _job_recorded_session(job_id: str):
    """Authoritative (server-side) session/tenant for a job, from the record.

    Returns (session_id, tenant_id); tenant comes from the session store's
    meta (never from request fields). Raises KeyError for unknown jobs.
    """
    from kubona.mcp.servers import execution as _exec

    job = _exec._runner.store.get(job_id)
    if job is None:
        raise KeyError(f"unknown job_id {job_id!r}")
    session_id = job.session_id or ""
    tenant_id = ""
    if session_id:
        try:
            sess = _exec._sessions.get(session_id)
            tenant_id = str((getattr(sess, "meta", None) or {}).get("tenant_id", "") or "")
        except KeyError:
            tenant_id = ""
    return session_id, tenant_id


def _enforce_job_ownership(job_id: str, caller_session_id: str,
                            caller_tenant_id: str):
    """Enforce caller session/tenant against the job's recorded session.

    The job's session/tenant are derived server-side from the job record
    (never from the request). A caller claim that mismatches the record
    refuses fail-closed. An absent claim is the Go-edge path (kubonad
    authorizes status/cancel via JobSession + authorizeSessionRead before
    proxying) and is allowed here — the bridge check is defense-in-depth
    for direct bridge callers, never a bypass.
    Returns (job, "") when allowed, (None, reason) when refused.
    """
    from kubona.mcp.servers import execution as _exec

    job = _exec._runner.store.get(job_id)
    if job is None:
        return None, "unknown job_id"
    recorded_session, recorded_tenant = _job_recorded_session(job_id)
    caller_session_id = (caller_session_id or "").strip()
    caller_tenant_id = (caller_tenant_id or "").strip()
    if caller_session_id and caller_session_id != recorded_session:
        return None, ("caller session does not own this job: refusing "
                       "cross-session read/cancel")
    if caller_tenant_id and caller_tenant_id != (recorded_tenant or ""):
        return None, ("caller tenant does not own this job: refusing "
                       "cross-tenant read/cancel")
    return job, ""


class _AuthInterceptor(grpc.ServerInterceptor):
    """Require `authorization: Bearer <KUBONA_BRIDGE_TOKEN>` on every RPC."""

    def __init__(self, token: str):
        self._token = token

    def intercept_service(self, continuation, handler_call_details):
        md = dict(handler_call_details.invocation_metadata or ())
        got = md.get("authorization", "")
        if not self._token or not hmac.compare_digest(got, f"Bearer {self._token}"):
            def _deny(request, context):
                context.abort(grpc.StatusCode.UNAUTHENTICATED,
                              "bridge authentication required")
            if str(getattr(handler_call_details, "method", "")) in _STREAM_METHODS:
                return grpc.unary_stream_rpc_method_handler(_deny)
            return grpc.unary_unary_rpc_method_handler(_deny)
        handler = continuation(handler_call_details)
        method = getattr(handler_call_details, "method", "")
        if handler is not None and method in _SESSION_ASSERTION_METHODS:
            inner = handler.unary_unary
            def _wrapped(request, context):
                _verify_session_assertion(request, context, self._token)
                return inner(request, context)
            return grpc.unary_unary_rpc_method_handler(
                _wrapped,
                request_deserializer=handler.request_deserializer,
                response_serializer=handler.response_serializer)
        return handler



_QEC_RESULT_KINDS = {
    "qec_code_eval", "qec_distance", "qec_memory_sim",
    "qec_campaign_a", "qec_campaign_b", "qec_magic_state_search",
}


def _enrich_qec_result_contract(result, kind):
    """Uniform evidence fields across all six QEC result kinds (E-08).

    claimable is always false for these simulator/computation results (never a
    hardware/QPU claim); evidence_class, limitations and the shared policy
    version are explicit and forced over any producer-supplied claim flag.
    """
    if not isinstance(result, dict) or kind not in _QEC_RESULT_KINDS:
        return result
    from kubona.qec.policy import apply_qec_claim_policy
    result.setdefault("measured", bool(result.get("measured", False)))
    if kind in ("qec_code_eval", "qec_distance"):
        # Algebraic/computational code property: record shots metadata explicitly
        # as non-shot unless the result itself is a sampling run.
        result.setdefault("shots", 0)
        result.setdefault("noise_model", str(result.get("noise_model") or "algebraic_exact"))
        result.setdefault("decoder", str(result.get("decoder") or "exact_distance"))
    if kind == "qec_magic_state_search":
        # Bounded exact-stabilizer search: algebraic, non-shot metadata explicit.
        result.setdefault("shots", 0)
        result.setdefault("noise_model", "exact_stabilizer")
        result.setdefault("decoder", "exact_stabilizer_verifier")
        result.setdefault("noise", {"name": "exact_stabilizer", "p_2q": 0.0})
    return apply_qec_claim_policy(result, kind)


class QuantumBridgeServicer(kubona_pb2_grpc.QuantumBridgeServiceServicer):
    # Failure contract: handlers whose response carries success/error_message
    # return a structured failure (success=False + cause) on unexpected
    # exceptions — never an unstructured gRPC UNKNOWN, and never a fake
    # success. EvaluateWavefunction and GroundLiterature have NO success
    # field in their proto messages, so raising (UNKNOWN, handled
    # fail-closed by Go callers) is their honest failure mode; wrapping
    # GroundLiterature to return empty records would read an outage as
    # "no literature found". Each wrapped handler keeps its own envelope.
    @_trim_after_compute
    @_admit_compute
    def ExecuteCircuit(self, request, context):
        logger.info(f"ExecuteCircuit called for Job {request.job_id}")
        try:
            # W1.4: executor requires an explicit seed (no unseeded sampling).
            # The proto carries no seed field, so derive deterministically
            # from job_id (same job -> same seed, reproducible; empty -> 7).
            import hashlib as _hl
            _jid = request.job_id or ""
            _seed = int(_hl.sha256(_jid.encode()).hexdigest()[:8], 16) % (2 ** 31) if _jid else 7
            from executor import route_backend
            backend = request.requested_backend or "aer_simulator"
            if route_backend(backend).startswith("hardware:"):
                return kubona_pb2.CircuitExecutionResponse(
                    job_id=request.job_id,
                    success=False,
                    error_message=(
                        "hardware dispatch is not served by ExecuteCircuit: use the "
                        "governed QuantumSubmit rail (cost/session/idempotency apply)"
                    ),
                )
            res = execute_qasm(
                qasm=request.qasm,
                shots=request.shots if request.shots > 0 else 1024,
                requested_backend=backend,
                allow_fallback=request.allow_classical_fallback,
                caller_jurisdictions=list(request.caller_jurisdictions),
                caller_export_class=request.caller_export_class or "any",
                export_reviewed=request.export_reviewed,
                seed=_seed,
            )
        except Exception as e:
            logger.exception("ExecuteCircuit failed for Job %s", request.job_id)
            return kubona_pb2.CircuitExecutionResponse(
                job_id=request.job_id,
                success=False,
                error_message=f"circuit execution failed: {e}",
            )
        finally:
            trim_memory()
        return kubona_pb2.CircuitExecutionResponse(
            job_id=request.job_id,
            success=res["success"],
            resolved_backend=res["resolved_backend"],
            degradation_level=res["degradation_level"],
            degradation_reason=res["degradation_reason"],
            counts=res["counts"],
            statevector_real=res["statevector_real"],
            statevector_imag=res["statevector_imag"],
            meyer_wallach_entanglement=res["meyer_wallach"],
            execution_time_ms=res["execution_time_ms"],
            error_message=res["error_message"],
            hardware_job_id=res.get("hardware_job_id") or "",
        )

    @_trim_after_compute
    @_admit_compute
    def CutCircuit(self, request, context):
        logger.info(f"CutCircuit called with max_qubits={request.max_subcircuit_qubits}")
        try:
            res = cut_circuit_qasm(request.qasm, request.max_subcircuit_qubits or 2)
        except Exception as e:
            logger.exception("CutCircuit failed")
            return kubona_pb2.CircuitCutResponse(
                success=False,
                error_message=f"circuit cutting failed: {e}",
            )
        def _frags(entries: list[dict]) -> list:
            return [
                kubona_pb2.SubcircuitFragment(
                    fragment_id=f["fragment_id"],
                    qasm=f["qasm"],
                    cut_qubits=f["cut_qubits"],
                )
                for f in entries
            ]

        fragments = _frags(res.get("fragments", []))
        subexperiments = [
            kubona_pb2.CutSubExperiment(
                coefficient=float(sub.get("coefficient") or 0.0),
                fragments=_frags(sub.get("fragments") or []),
            )
            for sub in res.get("subexperiments", [])
        ]
        return kubona_pb2.CircuitCutResponse(
            success=res["success"],
            fragments=fragments,
            total_cuts=res["total_cuts"],
            error_message=res["error_message"],
            sampling_overhead_kappa=float(res.get("sampling_overhead_kappa", 1.0)),
            subexperiments=subexperiments,
        )

    def ComputeClassicalAnchor(self, request, context):
        logger.info(f"ComputeClassicalAnchor called for {request.molecule} at R={request.bond_distance}")
        try:
            # W1.8: basis_set travels the wire now (was silently dropped).
            basis = (getattr(request, "basis_set", "") or "").strip() or "sto-3g"
            res = solve_classical_anchor(request.molecule, request.bond_distance, basis=basis)
            return kubona_pb2.ClassicalAnchorResponse(
                molecule=res["molecule"],
                bond_distance=res["bond_distance"],
                rhf_energy=res["rhf_energy"],
                fci_exact_energy=res["fci_exact_energy"],
                nuclear_repulsion=res["nuclear_repulsion"],
                orbital_energies=res["orbital_energies"],
                success=True,
                error_message="",
                method=str(res.get("method") or "fci"),
            )
        except Exception as e:
            return kubona_pb2.ClassicalAnchorResponse(
                molecule=request.molecule,
                bond_distance=request.bond_distance,
                success=False,
                error_message=str(e),
            )

    def EvaluateMolecularADMET(self, request, context):
        # T-01a: chemistry over the typed rail. The science payload rides
        # as JSON (evolving Dict[str, Any]) — the proto carries transport
        # framing only. Structured failure per the servicer contract.
        logger.info("EvaluateMolecularADMET called")
        try:
            import json as _json

            res = evaluate_molecular_admet(request.smiles)
            return kubona_pb2.ChemistryADMETResponse(
                success=True,
                result_json=_json.dumps(res),
                error_message="",
            )
        except Exception as e:
            logger.exception("EvaluateMolecularADMET failed")
            return kubona_pb2.ChemistryADMETResponse(
                success=False,
                result_json="",
                error_message=str(e),
            )

    def EvaluateDiscoveryPipeline(self, request, context):
        # T-01a: same framing as ADMET; the pipeline ranks caller-supplied
        # candidates (name + smiles each) — no chemistry is invented here.
        logger.info(f"EvaluateDiscoveryPipeline called for {request.target}")
        try:
            import json as _json

            cands = [{"name": c.name, "smiles": c.smiles} for c in request.candidates]
            with _admission(context, "EvaluateDiscoveryPipeline"):
                res = evaluate_candidate_pipeline(request.target, cands)
            return kubona_pb2.DiscoveryPipelineResponse(
                success=True,
                result_json=_json.dumps(res),
                error_message="",
            )
        except Exception as e:
            logger.exception("EvaluateDiscoveryPipeline failed")
            return kubona_pb2.DiscoveryPipelineResponse(
                success=False,
                result_json="",
                error_message=str(e),
            )

    def EvaluateCodesign(self, request, context):
        # T-01b: closed-vocabulary dispatch into codesign_ops — the
        # operation selects a function, never caller-supplied code.
        # Structured failure per the servicer failure contract.
        logger.info(f"EvaluateCodesign called for operation {request.operation}")
        try:
            import json as _json

            from codesign_ops import run_op

            body = _json.loads(request.request_json or "{}")
            res = run_op(request.operation, body)
            if not res.get("ok"):
                return kubona_pb2.CodesignResponse(
                    success=False,
                    result_json="",
                    error_message=str(res.get("error", "evaluation refused")),
                )
            return kubona_pb2.CodesignResponse(
                success=True,
                result_json=_json.dumps(res),
                error_message="",
            )
        except Exception as e:
            logger.exception("EvaluateCodesign failed")
            return kubona_pb2.CodesignResponse(
                success=False,
                result_json="",
                error_message=str(e),
            )

    # -- Human quantum dispatch (R-34) + provider cancel (R-33) --
    # Thin transport over the MCP execution rail: the SAME submit_job the
    # agents use (jurisdiction, preflight, fidelity, spend-at-dispatch,
    # async-only QPU). No parallel governance exists here by construction.
    def QuantumSubmit(self, request, context):
        import hashlib as _hl
        import json as _json

        from kubona.mcp.servers import execution as _exec
        from kubona.secrets import provider_lease

        lease_id = getattr(request, "provider_lease_id", "") or ""
        lease_provider = request.provider or "local-simulator"
        try:
            if not request.idempotency_key:
                return kubona_pb2.QuantumSubmitResponse(
                    ok=False, error_message="idempotency_key is required: "
                    "retries without a key risk double hardware spend", job_id="")
            # Restart-resilient idempotency: the key lives in job meta
            # (persisted store), so a retry after process restart replays
            # the original job_id instead of double-submitting.
            body_hash = _hl.sha256(
                (request.qasm + "\x00" + request.provider + "\x00" + str(request.shots)).encode()
            ).hexdigest()
            prior = _exec._runner.store.find_by_idempotency(request.idempotency_key)
            if prior is not None:
                if prior.meta.get("body_hash") == body_hash:
                    return kubona_pb2.QuantumSubmitResponse(
                        ok=True, error_message="", job_id=prior.job_id,
                        estimate_json=_json.dumps(prior.meta.get("estimate", {})),
                        fidelity_json="", queued=prior.status == "queued",
                        session_id=prior.session_id,
                        idempotent_replay=True)
                return kubona_pb2.QuantumSubmitResponse(
                    ok=False, error_message="idempotency_key reuse with a different body: "
                    "replay the original request or mint a new key", job_id="")

            # Cross-rail session authority (F-NEW-01 / F-NEW-05): when Go Core
            # has verified the session in SQLite, mirror its authoritative
            # budget ceiling and spent_usd into Python's SessionStore before
            # submit_job runs preflight.
            if request.session_id and getattr(request, "session_verified", False):
                if not os.getenv("KUBONA_BRIDGE_TOKEN") and os.getenv("KUBONA_ENV") == "production":
                    return kubona_pb2.QuantumSubmitResponse(
                        ok=False,
                        error_message="session_verified requires authenticated KUBONA_BRIDGE_TOKEN in production",
                    )
                from kubona.mcp.servers import cost as _cost
                raw_ceiling = getattr(request, "session_budget_ceiling_usd", 0.0)
                ceiling_usd = float(raw_ceiling) if raw_ceiling and raw_ceiling > 0 else _exec.IMPLICIT_SESSION_CEILING_USD
                spent_usd = max(0.0, float(getattr(request, "session_spent_usd", 0.0) or 0.0))
                _exec._sessions.sync_external_session(
                    session_id=request.session_id,
                    budget_ceiling_usd=ceiling_usd,
                    spent_usd=spent_usd,
                    tenant_id=getattr(request, "tenant_id", "") or "",
                    spend_prepaid=True,
                )
                _cost._sessions.sync_external_session(
                    session_id=request.session_id,
                    budget_ceiling_usd=ceiling_usd,
                    spent_usd=spent_usd,
                    tenant_id=getattr(request, "tenant_id", "") or "",
                    spend_prepaid=True,
                )

            caller_jurisdictions = list(getattr(request, "caller_jurisdictions", None) or [])
            caller_export_class = getattr(request, "caller_export_class", "") or "any"
            require_review = bool(getattr(request, "require_review", False))

            # Spend-mandate gate (money): for any paid backend the bridge
            # verifies the mandate itself before dispatch — it never relies
            # solely on the Go edge. Free simulators proceed without one;
            # dry-run is the pre-mandate estimate panel and skips the gate.
            effective_session_id = request.session_id or None
            if not request.dry_run and _is_paid_backend(request.provider):
                seed = int(_hl.sha256(request.idempotency_key.encode()).hexdigest()[:8], 16) % (2 ** 31)
                from kubona.mcp.go_plane import internal_local_plane as _internal_local_plane
                with _internal_local_plane():
                    pre = _exec.submit_job_with_provider_lease(
                        circuit_qasm=request.qasm, provider=request.provider or "local-simulator",
                        shots=request.shots if request.shots > 0 else 1024,
                        session_id=request.session_id or None,
                        caller_jurisdictions=caller_jurisdictions,
                        caller_export_class=caller_export_class,
                        require_review=require_review,
                        wait=False, seed=seed,
                        estimate_only=True,
                        idempotency_key=None,
                        idempotency_body_hash=None,
                        provider_lease_id=lease_id,
                    )
                if not pre.get("ok"):
                    return kubona_pb2.QuantumSubmitResponse(
                        ok=False, error_message=str(pre.get("error", "submit refused")),
                        job_id="")
                effective_session_id = pre.get("session_id") or request.session_id or ""
                try:
                    est_cost = float((pre.get("estimate") or {}).get("estimated_usd", 0.0) or 0.0)
                except (TypeError, ValueError):
                    est_cost = 0.0
                effective_tenant = (getattr(request, "tenant_id", "") or "").strip()
                if not effective_tenant and effective_session_id:
                    try:
                        sess = _exec._sessions.get(effective_session_id)
                        effective_tenant = str((getattr(sess, "meta", None) or {}).get("tenant_id", "") or "")
                    except KeyError:
                        effective_tenant = ""
                try:
                    _verify_spend_mandate(
                        getattr(request, "mandate_ref_json", "") or "",
                        tenant_id=effective_tenant,
                        session_id=effective_session_id or "",
                        qasm=request.qasm,
                        estimated_cost_usd=est_cost,
                    )
                except _MandateRefused as e:
                    return kubona_pb2.QuantumSubmitResponse(
                        ok=False, error_message=f"spend mandate refused: {e}", job_id="")

            # wait is forced async for QPU inside submit_job; the bridge
            # never blocks on hardware. Seed derives from the idempotency
            # key: same key -> same seed -> reproducible retry.
            seed = int(_hl.sha256(request.idempotency_key.encode()).hexdigest()[:8], 16) % (2 ** 31)
            from kubona.mcp.go_plane import internal_local_plane as _internal_local_plane
            with _internal_local_plane():
                out = _exec.submit_job_with_provider_lease(
                    circuit_qasm=request.qasm, provider=request.provider or "local-simulator",
                    shots=request.shots if request.shots > 0 else 1024,
                    session_id=effective_session_id,
                    caller_jurisdictions=caller_jurisdictions,
                    caller_export_class=caller_export_class,
                    require_review=require_review,
                    wait=False, seed=seed,
                    estimate_only=bool(request.dry_run),
                    idempotency_key=request.idempotency_key,
                    idempotency_body_hash=body_hash,
                    provider_lease_id=lease_id,
                )
            if not out.get("ok"):
                return kubona_pb2.QuantumSubmitResponse(
                    ok=False, error_message=str(out.get("error", "submit refused")),
                    job_id=out.get("job_id", ""))
            if request.dry_run:
                return kubona_pb2.QuantumSubmitResponse(
                    ok=True, error_message="", job_id="",
                    estimate_json=_json.dumps(out.get("estimate", {})),
                    fidelity_json=_json.dumps(out.get("fidelity", {})),
                    queued=False, session_id=out.get("session_id", ""))
            # Tenant attribution (cross-book audit join): advisory merge
            # into session meta — never fails the dispatch.
            if request.tenant_id and out.get("session_id"):
                try:
                    sess = _exec._sessions.get(out["session_id"])
                    meta = dict(getattr(sess, "meta", None) or {})
                    meta.setdefault("tenant_id", request.tenant_id)
                    meta.setdefault("origin", "quantum-bridge-rpc")
                    _exec._sessions.update(out["session_id"], meta=meta)
                except Exception:
                    logger.warning("tenant attribution merge failed for session %s",
                                   out.get("session_id"))
            return kubona_pb2.QuantumSubmitResponse(
                ok=True, error_message="", job_id=out.get("job_id", ""),
                estimate_json=_json.dumps(out.get("estimate", {})),
                fidelity_json=_json.dumps(out.get("fidelity", {})),
                queued=True, session_id=out.get("session_id", ""))
        except Exception as e:
            logger.exception("QuantumSubmit failed")
            return kubona_pb2.QuantumSubmitResponse(
                ok=False, error_message=f"quantum submit failed: {e}", job_id="")

    def QuantumJobStatus(self, request, context):
        import json as _json

        from kubona.mcp.servers import execution as _exec

        try:
            # Ownership: the caller's session/tenant (when presented) must
            # match the job's recorded session — derived server-side from
            # the job record, never from request fields.
            _, refusal = _enforce_job_ownership(
                request.job_id,
                getattr(request, "caller_session_id", "") or "",
                getattr(request, "caller_tenant_id", "") or "")
            if refusal:
                return kubona_pb2.QuantumJobStatusResponse(
                    ok=False, error_message=refusal, job_id=request.job_id,
                    status="", result_json="", estimate_json="")
            job_obj = _exec._runner.store.get(request.job_id)
            lease_id = getattr(request, "provider_lease_id", "") or ""
            from kubona.secrets import provider_lease
            with provider_lease(job_obj.provider if job_obj is not None else "", lease_id):
                from kubona.mcp.go_plane import internal_local_plane as _internal_local_plane
                with _internal_local_plane():
                    st = _exec.get_job_status(request.job_id)
                if not st.get("ok"):
                    return kubona_pb2.QuantumJobStatusResponse(
                        ok=False, error_message=str(st.get("error", "unknown job")), job_id=request.job_id,
                        status="", result_json="", estimate_json="")
                from kubona.mcp.go_plane import internal_local_plane as _internal_local_plane
                with _internal_local_plane():
                    res = _exec.get_result(request.job_id)
            payload: dict = {}
            hw = st.get("hardware_job_id")
            if hw:
                payload["hardware_job_id"] = str(hw)
            if st.get("layout"):
                payload["layout"] = st.get("layout")
            for key in ("usage_seconds", "actual_usd"):
                if st.get(key) is not None:
                    payload[key] = st.get(key)
            if res.get("ok"):
                payload["result"] = res.get("result", {})
            elif res.get("error"):
                payload["error"] = str(res.get("error"))
            return kubona_pb2.QuantumJobStatusResponse(
                ok=True, error_message="", job_id=request.job_id,
                status=st.get("status", ""),
                result_json=_json.dumps(payload) if payload else "",
                estimate_json="",
                session_id=str(st.get("session_id", "")))
        except Exception as e:
            logger.exception("QuantumJobStatus failed")
            return kubona_pb2.QuantumJobStatusResponse(
                ok=False, error_message=f"job status failed: {e}", job_id=request.job_id,
                status="", result_json="", estimate_json="")

    def QuantumCancel(self, request, context):
        from kubona.mcp.servers import execution as _exec

        try:
            if not request.job_id:
                return kubona_pb2.QuantumCancelResponse(
                    ok=False, error_message="job_id is required", job_id="",
                    provider_recall_attempted=False, provider_recall_status="")
            # Ownership before the fence: a mismatched caller must not
            # cancel (or fence) another session's job.
            _, refusal = _enforce_job_ownership(
                request.job_id,
                getattr(request, "caller_session_id", "") or "",
                getattr(request, "caller_tenant_id", "") or "")
            if refusal:
                return kubona_pb2.QuantumCancelResponse(
                    ok=False, error_message=refusal, job_id=request.job_id,
                    provider_recall_attempted=False, provider_recall_status="")
            job_obj = _exec._runner.store.get(request.job_id)
            lease_id = getattr(request, "provider_lease_id", "") or ""
            from kubona.secrets import provider_lease
            with provider_lease(job_obj.provider if job_obj is not None else "", lease_id):
                from kubona.mcp.go_plane import internal_local_plane as _internal_local_plane
                with _internal_local_plane():
                    rec = _exec.request_provider_recall(request.job_id)
            return kubona_pb2.QuantumCancelResponse(
                ok=bool(rec.get("ok")), error_message=str(rec.get("error") or rec.get("note", "")),
                job_id=request.job_id,
                provider_recall_attempted=bool(rec.get("provider_recall_attempted")),
                provider_recall_status=str(rec.get("provider_recall", rec.get("status", ""))))
        except Exception as e:
            logger.exception("QuantumCancel failed")
            return kubona_pb2.QuantumCancelResponse(
                ok=False, error_message=f"quantum cancel failed: {e}", job_id=request.job_id,
                provider_recall_attempted=False, provider_recall_status="")

    def RunCanary(self, request, context):
        import concurrent.futures as _fut
        import json as _json

        from kubona.canary import canary as _canary

        try:
            providers = [p for p in request.providers if p] or None
            max_seconds = request.max_seconds if request.max_seconds > 0 else 60
            fut = _CANARY_EXECUTOR.submit(_canary.run_all, None, providers)
            try:
                results = fut.result(timeout=max_seconds)
            except _fut.TimeoutError:
                fut.cancel()
                return kubona_pb2.CanaryRunResponse(
                    ok=False, error_message=f"canary exceeded {max_seconds}s: "
                    "treat as unmeasured, fall back to declared catalog", results_json="")
            return kubona_pb2.CanaryRunResponse(
                ok=True, error_message="", results_json=_json.dumps(results, default=str))
        except Exception as e:
            logger.exception("RunCanary failed")
            return kubona_pb2.CanaryRunResponse(
                ok=False, error_message=f"canary failed: {e}", results_json="")

    def EvaluateWavefunction(self, request, context):
        logger.info(f"EvaluateWavefunction called for Claim {request.claim_id}")
        try:
            res = evaluate_claim_credibility(
                claim_id=request.claim_id,
                statement=request.statement,
                quantum_value=request.quantum_value,
                classical_anchor_value=request.classical_anchor_value,
                source_platforms=list(request.source_platforms),
                total_engagement=request.total_engagement,
                contradiction_signal=request.contradiction_signal,
                anchor_method=(getattr(request, "anchor_method", "") or "unknown"),
                claim_type=(getattr(request, "claim_type", "") or "measured"),
            )
        except Exception as e:
            logger.exception("EvaluateWavefunction failed for Claim %s", request.claim_id)
            return kubona_pb2.ClaimEvaluationResponse(
                claim_id=request.claim_id,
                success=False,
                error_message=f"claim evaluation failed: {e}",
            )
        return kubona_pb2.ClaimEvaluationResponse(
            claim_id=res["claim_id"],
            corroborated_amplitude=res["corroborated_amplitude"],
            contested_amplitude=res["contested_amplitude"],
            unverified_amplitude=res["unverified_amplitude"],
            passes_chemical_accuracy=res["passes_chemical_accuracy"],
            delta_mha=res["delta_mha"],
            quantum_advantage_claimed=res["quantum_advantage_claimed"],
            quantum_advantage_verified=res["quantum_advantage_verified"],
            verdict_reason=res["verdict_reason"],
            success=True,
            error_message="",
        )

    def GroundLiterature(self, request, context):
        from kubona.safety import is_airgapped, redact_outbound_text
        from kubona.safety.redaction import query_log_digest

        raw_query = (request.query or "").strip()
        query = redact_outbound_text(raw_query)
        logger.info("GroundLiterature called (%s)", query_log_digest(query))
        limit = request.limit if request.limit > 0 else 5
        offset = max(0, int(getattr(request, "offset", 0) or 0))
        sort = str(getattr(request, "sort", "") or "relevance").strip().lower()
        source = str(getattr(request, "source", "") or "").strip().lower()
        year_min = int(getattr(request, "year_min", 0) or 0)
        year_max = int(getattr(request, "year_max", 0) or 0)
        raw_results = []
        air_gapped = is_airgapped()
        # W3-07 / N-05: DOI-first Crossref resolution so canonical publisher DOIs
        # (e.g. Nature / PRL) resolve deterministically instead of being shadowed
        # by loose arXiv keyword hits.
        doi_norm = query
        for prefix in ("https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "doi:"):
            if doi_norm.lower().startswith(prefix):
                doi_norm = doi_norm[len(prefix):].strip()
                break
        # Strictly validate DOI shape before contacting Crossref / DataCite.
        import re as _re
        doi_valid = bool(_re.match(r"^10\.\d{4,9}/[-._;()/:A-Za-z0-9]+$", doi_norm))
        fetch_n = limit + offset
        # arXiv DOIs are DataCite, not Crossref. Extract the arXiv identifier
        # and query the arXiv API directly so the preprint record is returned
        # with its canonical title (the verifier accepts the arXiv↔publisher
        # version-of-record equivalence).
        if not air_gapped and doi_valid and doi_norm.lower().startswith("10.48550/arxiv.") and source in ("", "arxiv"):
            arxiv_id = doi_norm.lower().split("arxiv.", 1)[1].strip()
            if arxiv_id:
                raw_results.extend(search_arxiv(arxiv_id, max_results=fetch_n))
        if not air_gapped and doi_valid and source in ("", "crossref"):
            try:
                import json
                import urllib.request
                import urllib.parse
                cr_url = f"https://api.crossref.org/works/{urllib.parse.quote(doi_norm, safe='/')}"
                req_cr = urllib.request.Request(cr_url, headers={"User-Agent": "Kubona/1.0 (mailto:ops@kubona.ai)"})
                with urllib.request.urlopen(req_cr, timeout=6) as resp_cr:
                    payload = json.loads(resp_cr.read().decode("utf-8"))
                msg = payload.get("message") if isinstance(payload, dict) else None
                if isinstance(msg, dict):
                    titles = msg.get("title") or []
                    title_s = str(titles[0]).strip() if titles else ""
                    if title_s:
                        authors_list = []
                        for a in (msg.get("author") or [])[:8]:
                            if isinstance(a, dict):
                                nm = " ".join(x for x in (a.get("given", ""), a.get("family", "")) if x).strip()
                                if nm:
                                    authors_list.append(nm)
                        year_val = 0
                        for date_key in ("published-print", "published-online", "issued", "created"):
                            dp = (msg.get(date_key) or {}).get("date-parts") or []
                            if dp and isinstance(dp[0], list) and dp[0]:
                                year_val = int(dp[0][0])
                                break
                        raw_results.append({
                            "id": str(msg.get("DOI") or doi_norm),
                            "title": title_s,
                            "authors": authors_list,
                            # B-11: Crossref returns JATS-tagged abstracts; strip the markup
                            # instead of discarding the abstract.
                            "abstract": strip_jats(msg.get("abstract")),
                            "url": str(msg.get("URL") or f"https://doi.org/{doi_norm}"),
                            "year": year_val,
                            "cited_by_count": int(msg.get("is-referenced-by-count") or 0),
                            "source": "Crossref",
                            "cached": False,
                        })
            except Exception as exc:  # noqa: BLE001 — fall back to arXiv/OpenAlex
                logger.info("Crossref DOI lookup fell back (%s, err_type=%s)", query_log_digest(doi_norm), type(exc).__name__)
        # B-11: merge every requested source (the old code only consulted
        # OpenAlex when arXiv returned nothing) and rank/filter once.
        if not air_gapped and source in ("", "arxiv"):
            raw_results.extend(search_arxiv(query, max_results=fetch_n))
        if not air_gapped and source in ("", "openalex"):
            raw_results.extend(search_openalex(query, max_results=fetch_n))

        merged = merge_rank(
            raw_results, year_min=year_min, year_max=year_max,
            sort=sort, offset=offset, limit=limit,
        )
        records = [
            kubona_pb2.LiteratureRecord(
                id=rec["id"],
                title=rec["title"],
                authors=rec["authors"],
                abstract_text=rec["abstract"],
                url=rec["url"],
                publication_year=rec["year"],
                citation_count=rec["cited_by_count"],
            )
            for rec in to_records(merged)
        ]

        # cached=True only when every record came from the local cache —
        # a live or fallback fetch is never labeled cached.
        all_cached = bool(records) and all(bool(r.get("cached", False)) for r in merged)
        # B-11: an outage is reported, never disguised as an empty result.
        return kubona_pb2.LiteratureGroundingResponse(
            records=records, cached=all_cached, outages=get_last_literature_outages(),
        )

    def ExecuteQuantumKrylov(self, request, context):
        logger.info(f"ExecuteQuantumKrylov called for {request.molecule} at R={request.bond_distance}")
        # W1.8: the solver is classical emulation — a metered-hardware
        # backend here would label emulation as hardware compute
        # (quantum-washing). Hardware dispatch goes through circuit_run.
        backend = (getattr(request, "requested_backend", "") or "").strip().lower()
        if backend and backend not in ("local_simulator", "local-simulator", "aer",
                                       "qiskit-aer", "statevector", "statevector_simulator",
                                       "gpu_simulator", "simulator"):
            return kubona_pb2.QuantumKrylovResponse(
                success=False,
                error_message=(f"backend {request.requested_backend!r} is not a simulator: "
                               "krylov runs as classical emulation, hardware dispatch "
                               "goes through circuit_run"),
            )
        if context is not None and not context.is_active():
            return kubona_pb2.QuantumKrylovResponse(
                success=False,
                error_message="RPC cancelled by caller before krylov execution",
            )
        try:
            with _admission(context, "ExecuteQuantumKrylov"):
                if context is not None and not context.is_active():
                    return kubona_pb2.QuantumKrylovResponse(
                        success=False,
                        error_message="RPC cancelled by caller while awaiting compute slot",
                    )
                res = solve_quantum_krylov(
                    molecule=request.molecule if request.molecule else "H2",
                    bond_distance=request.bond_distance if request.bond_distance > 0 else 0.7414,
                    subspace_dim=request.subspace_dimension if request.subspace_dimension > 0 else 4,
                    time_step=request.time_step if request.time_step > 0 else 0.2,
                    shots=request.shots if request.shots > 0 else 1024,
                    # B-04: the RPC used to leave active_space off (every non-H2
                    # molecule fell into the refusing analytical corridor) and
                    # never passed the target/reference selection.
                    active_space=True,
                    atom=(getattr(request, "atom", "") or None),
                    basis=(getattr(request, "basis", "") or "sto-3g"),
                    ncas=(int(request.ncas) if getattr(request, "ncas", 0) > 0 else None),
                    nelecas=(int(request.nelecas) if getattr(request, "nelecas", 0) > 0 else None),
                    charge=int(getattr(request, "charge", 0) or 0),
                    spin=int(getattr(request, "spin", 0) or 0),
                    execution_mode=str(getattr(request, "execution_mode", "") or "classical_expm"),
                )
        except Exception as e:
            logger.exception("ExecuteQuantumKrylov failed for %s", request.molecule)
            return kubona_pb2.QuantumKrylovResponse(
                success=False,
                error_message=f"krylov solve failed: {e}",
            )
        # J5: solver attribution rides the response so downstream folds
        # can tell a real numerical solve from the analytical corridor
        # schedule (solve_quantum_krylov tags res["solver"]).
        # W1.2: refusal/heuristic paths carry None for uncomputed numbers
        # (proto doubles cannot be null) — map None to 0.0; the solver +
        # success/error_message carry the honest signal.
        return kubona_pb2.QuantumKrylovResponse(
            solver=res.get("solver", ""),
            success=res["success"],
            ground_state_energy=res.get("ground_state_energy") or 0.0,
            classical_fci_energy=res.get("classical_fci_energy") or 0.0,
            subspace_eigenvalues=res.get("subspace_eigenvalues") or [],
            subspace_dimension=res.get("subspace_dimension") or 0,
            meyer_wallach_entanglement=res.get("meyer_wallach") or 0.0,
            execution_time_ms=res["execution_time_ms"],
            error_message=res["error_message"],
            # B-04: the classical expm emulation is never a measurement.
            measured=bool(res.get("measured", False)),
            evidence_mode=str(res.get("simulation_mode") or "classical_expm"),
        )

    @_trim_after_compute
    @_admit_compute
    def MitigateCircuit(self, request, context):
        import json as _json
        logger.info(f"MitigateCircuit called with method={request.method}")
        scales = list(request.scale_factors) if request.scale_factors else [1.0, 1.5, 2.0]
        pauli_coeffs = None
        raw_paulis = (getattr(request, "pauli_coefficients_json", "") or "").strip()
        if raw_paulis:
            try:
                parsed = _json.loads(raw_paulis)
                if not isinstance(parsed, dict) or not parsed:
                    raise ValueError("pauli_coefficients_json must be a non-empty JSON object")
                pauli_coeffs = {str(k).strip().upper(): float(v) for k, v in parsed.items()}
            except Exception as exc:
                return kubona_pb2.MitigationResponse(
                    success=False,
                    method_used=request.method if request.method else "ZNE",
                    error_message=f"invalid pauli_coefficients_json: {exc}",
                )
        device_name = (getattr(request, "device_name", "") or "").strip() or None
        try:
            res = mitigate_circuit(
                qasm=request.qasm,
                method=request.method if request.method else "ZNE",
                scale_factors=scales,
                shots=request.shots if request.shots > 0 else 1024,
                device_name=device_name,
                pauli_coefficients=pauli_coeffs,
            )
        except Exception as e:
            logger.exception("MitigateCircuit failed with method=%s", request.method)
            return kubona_pb2.MitigationResponse(
                success=False,
                method_used=request.method if request.method else "ZNE",
                error_message=f"error mitigation failed: {e}",
            )
        return kubona_pb2.MitigationResponse(
            success=res["success"],
            unmitigated_value=res["unmitigated_value"],
            mitigated_value=res["mitigated_value"],
            error_bound=res["error_bound"] if res.get("error_bound") is not None else 0.0,
            method_used=res["method_used"],
            error_message=res["error_message"],
            sampling_overhead_kappa=float(res.get("sampling_overhead_kappa", 0.0)),
            execution_time_ms=float(res.get("execution_time_ms") or 0.0),
        )

    def ComposeManuscript(self, request, context):
        """Compose/compile a manuscript over the request JSON.

        Stateless compute: identity, tenancy, persistence, evidence
        resolution, and signoff live in the Go API. Refusals are typed
        (invalid_request / build_unavailable / build_failed) so the caller
        can map them onto HTTP without guessing from prose.
        """
        import base64 as _b64
        import json as _json

        try:
            req = _json.loads(request.request_json or "{}")
        except Exception as e:  # noqa: BLE001 - malformed input refuses
            return kubona_pb2.ManuscriptResponse(
                ok=False, error_code="invalid_request",
                error_message=f"invalid manuscript request JSON: {e}")
        if not isinstance(req, dict):
            return kubona_pb2.ManuscriptResponse(
                ok=False, error_code="invalid_request",
                error_message="manuscript request must be a JSON object")

        import manuscript_ops

        try:
            with _admission(context, "ComposeManuscript"):
                result = manuscript_ops.run(req)
            artifacts = []
            build = result.get("build")
            if isinstance(build, dict):
                for entry in build.get("artifacts") or []:
                    if not isinstance(entry, dict):
                        continue
                    try:
                        raw = _b64.b64decode(str(entry.get("content_b64") or ""), validate=True)
                    except Exception:  # noqa: BLE001 - refuse a malformed artifact
                        return kubona_pb2.ManuscriptResponse(
                            ok=False, error_code="internal",
                            error_message="manuscript build produced a non-base64 artifact")
                    artifacts.append(kubona_pb2.ManuscriptArtifact(
                        name=str(entry.get("name") or ""),
                        content=raw,
                        sha256=str(entry.get("sha256") or ""),
                    ))
                build.pop("artifacts", None)
            payload_json = _json.dumps(result, sort_keys=True, allow_nan=False)
            return kubona_pb2.ManuscriptResponse(
                ok=bool(result.get("ok")),
                error_code=str(result.get("error_code") or ""),
                error_message=str(result.get("error") or ""),
                response_json=payload_json,
                artifacts=artifacts,
            )
        except Exception as e:  # noqa: BLE001 - typed gRPC envelope, never unhandled UNKNOWN
            logger.exception("ComposeManuscript failed")
            return kubona_pb2.ManuscriptResponse(
                ok=False,
                error_code="internal",
                error_message=f"manuscript composition failed: {e}",
            )

    def StreamExperiment(self, request, context):
        """D-04: run a multi-point experiment and yield progress frames.

        PES points are computed in a worker thread and streamed as they land;
        the client may cancel between frames, which sets the cooperative
        cancel event and stops the next optimizer iteration.
        """
        import json as _json

        from experiments import ExperimentCancelled, run_pes

        try:
            spec = _json.loads(request.spec_json or "{}")
        except Exception as e:  # noqa: BLE001
            yield kubona_pb2.ExperimentEvent(
                sequence=1, stage="failed", progress=0.0,
                result_json="", error_message=f"invalid experiment spec JSON: {e}")
            return
        if not isinstance(spec, dict):
            yield kubona_pb2.ExperimentEvent(
                sequence=1, stage="failed", progress=0.0,
                result_json="", error_message="experiment spec must be a JSON object")
            return
        kind = str(spec.get("kind") or "").strip().lower()
        if kind != "pes":
            resp = self.RunExperiment(request, context)
            yield kubona_pb2.ExperimentEvent(
                sequence=1,
                stage="completed" if resp.ok else "failed",
                progress=1.0,
                result_json=resp.result_json,
                error_message=resp.error_message,
            )
            return

        cancel_event = threading.Event()
        if context is not None and hasattr(context, "add_callback"):
            context.add_callback(cancel_event.set)
        events: "queue.Queue[dict | None]" = queue.Queue()

        def _progress(ev: dict) -> None:
            events.put(ev)

        def _worker() -> None:
            try:
                res = run_pes(
                    molecule=str(spec.get("molecule") or "H2"),
                    r_min=float(spec.get("r_min", 0.5)),
                    r_max=float(spec.get("r_max", 2.0)),
                    steps=int(spec.get("steps", 5)),
                    layers=int(spec.get("layers", 2)),
                    shots=int(spec.get("shots", 4096)),
                    seed=int(spec.get("seed", 7)),
                    max_iterations=int(spec.get("max_iterations", 60)),
                    full_space=bool(spec.get("full_space", False)),
                    full_space_pool=str(spec.get("full_space_pool") or "ceo"),
                    progress_cb=_progress,
                    cancel_event=cancel_event,
                )
                events.put({
                    "stage": "completed" if res.get("success") else "failed",
                    "progress": 1.0,
                    "result_json": _json.dumps(res, default=str),
                    "error_message": str(res.get("error") or ""),
                })
            except ExperimentCancelled:
                events.put({"stage": "cancelled", "progress": 0.0,
                            "error_message": "experiment cancelled by caller"})
            except Exception as e:  # noqa: BLE001 — typed event, never a silent hang
                logger.exception("StreamExperiment worker failed")
                events.put({"stage": "failed", "progress": 0.0,
                            "error_message": f"experiment failed: {e}"})
            finally:
                events.put(None)

        with _admission(context, "StreamExperiment"):
            thread = threading.Thread(target=_worker, name="bridge-stream-pes", daemon=True)
            thread.start()
            sequence = 0
            try:
                while True:
                    if context is not None and not context.is_active():
                        cancel_event.set()
                        break
                    try:
                        ev = events.get(timeout=0.2)
                    except queue.Empty:
                        continue
                    if ev is None:
                        break
                    sequence += 1
                    yield kubona_pb2.ExperimentEvent(
                        sequence=sequence,
                        stage=str(ev.get("stage") or ""),
                        progress=float(ev.get("progress") or 0.0),
                        result_json=str(ev.get("result_json") or ""),
                        error_message=str(ev.get("error_message") or ""),
                    )
            finally:
                cancel_event.set()
                thread.join(timeout=2.0)
                try:
                    trim_memory()
                except Exception:
                    pass

    @_trim_after_compute
    def RunExperiment(self, request, context):
        """Execute a bounded real experiment (VQE/PES) in this compute plane.

        The spec is a versioned JSON object; the closed dispatcher refuses
        unknown kinds and unsupported molecules instead of borrowing numbers.
        Provenance is written by the Go job/settlement rail that calls us.
        """
        import json as _json

        try:
            spec = _json.loads(request.spec_json or "{}")
        except Exception as e:
            return kubona_pb2.ExperimentResponse(
                ok=False, error_message=f"invalid experiment spec JSON: {e}", result_json="")
        if not isinstance(spec, dict):
            return kubona_pb2.ExperimentResponse(
                ok=False, error_message="experiment spec must be a JSON object", result_json="")
        # Go edge injects the authenticated tenant scope as a reserved internal
        # field; pop it before any compute handler and bind the artifact store.
        _chem_tenant_id = spec.pop("_kubona_tenant_id", None)
        if _chem_tenant_id is not None and (
            not isinstance(_chem_tenant_id, str) or not _chem_tenant_id
            or len(_chem_tenant_id) > 64
            or any(ch not in "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-" for ch in _chem_tenant_id)
            or _chem_tenant_id in (".", "..")
        ):
            return kubona_pb2.ExperimentResponse(
                ok=False, error_message="invalid tenant scope marker", result_json="")
        def _chem_store():
            from kubona.chemistry.artifacts import ArtifactStore
            return ArtifactStore(tenant_id=_chem_tenant_id) if _chem_tenant_id else ArtifactStore()
        kind = str(spec.get("kind") or "").strip().lower()
        _HARDWARE_EXPERIMENT_KINDS = {
            "vqe_hardware",
            "vqe_hardware_loop",
            "qaoa_hardware",
            "qaoa_hardware_loop",
            "hardware_pes",
            "spin_chain_hardware",
        }
        if kind in _HARDWARE_EXPERIMENT_KINDS:
            mandate_raw = spec.get("mandate_ref_json") or spec.get("mandate_ref") or ""
            if isinstance(mandate_raw, dict):
                mandate_raw = _json.dumps(mandate_raw)
            has_allowance = bool(str(spec.get("run_allowance_id") or "").strip())
            if not mandate_raw and not has_allowance and os.getenv("KUBONA_ENV") == "production":
                return kubona_pb2.ExperimentResponse(
                    ok=False,
                    error_message=f"{kind} requires mandate_ref or run_allowance_id on the bridge in production",
                    result_json="",
                )
            if mandate_raw:
                mandate_str = str(mandate_raw).strip()
                estimated_cost = float(spec.get("max_cost_usd", 0.0) or 0.0)
                if mandate_str.startswith("{"):
                    try:
                        _verify_spend_mandate(
                            mandate_str,
                            tenant_id=str(spec.get("tenant_id") or ""),
                            session_id=request.session_id or "",
                            qasm=str(spec.get("qasm") or spec.get("fidelity_qasm") or ""),
                            estimated_cost_usd=estimated_cost,
                            expected_job_hash=str(spec.get("job_hash") or ""),
                        )
                    except _MandateRefused as exc:
                        return kubona_pb2.ExperimentResponse(
                            ok=False,
                            error_message=f"hardware experiment mandate refused: {exc}",
                            result_json="",
                        )
                else:
                    # Go kubonad verifies the Ed25519 mandate and passes the
                    # 64-char hex ledger receipt as mandate_ref.
                    is_hex_receipt = (
                        len(mandate_str) == 64
                        and all(c in "0123456789abcdefABCDEF" for c in mandate_str)
                    )
                    if not is_hex_receipt:
                        return kubona_pb2.ExperimentResponse(
                            ok=False,
                            error_message=(
                                "hardware experiment mandate refused: mandate_ref must be "
                                "a signed mandate JSON or a 64-char hex ledger receipt"
                            ),
                            result_json="",
                        )
        if context is not None and not context.is_active():
            return kubona_pb2.ExperimentResponse(
                ok=False,
                error_message="RPC cancelled by caller before experiment execution",
                result_json="",
            )
        from kubona.hardware_pin import bind_vendor_pin, reset_vendor_pin
        pin_token = bind_vendor_pin(str(spec.get("kubona_job_id") or ""), request.session_id or "")
        _heavy_acquired = _acquire_compute(context, "RunExperiment")
        if not _heavy_acquired:
            return kubona_pb2.ExperimentResponse(
                ok=False, error_message=_saturated_message("RunExperiment"), result_json="")
        # D-02: cooperative cancellation. The gRPC callback fires on client
        # cancel; long optimizer loops poll the event and stop promptly.
        cancel_event = threading.Event()
        if context is not None and hasattr(context, "add_callback"):
            context.add_callback(cancel_event.set)
        try:
            if context is not None and not context.is_active():
                return kubona_pb2.ExperimentResponse(
                    ok=False,
                    error_message="RPC cancelled by caller while awaiting compute slot",
                    result_json="",
                )
            if kind == "vqe":
                from experiments import run_vqe
                result = run_vqe(
                    molecule=str(spec.get("molecule") or "H2"),
                    bond_distance=float(spec.get("bond_distance", 0.7414)),
                    layers=int(spec.get("layers", 2)),
                    shots=int(spec.get("shots", 65536)),
                    seed=int(spec.get("seed", 7)),
                    max_iterations=int(spec.get("max_iterations", 120)),
                    full_space=bool(spec.get("full_space", False)),
                    full_space_pool=str(spec.get("full_space_pool") or "ceo"),
                    atom=spec.get("atom") or None,
                    smiles=str(spec.get("smiles") or ""),
                    xyz=str(spec.get("xyz") or ""),
                    basis=str(spec.get("basis") or "sto-3g"),
                    charge=int(spec.get("charge", 0)),
                    spin=int(spec.get("spin", 0)),
                    ncas=spec.get("ncas"),
                    nelecas=spec.get("nelecas"),
                    ansatz_family=str(spec.get("ansatz_family") or "hardware_efficient"),
                    mapper_mode=str(spec.get("mapper_mode") or "jordan_wigner"),
                    label=str(spec.get("label") or spec.get("molecule_label") or ""),
                    cancel_event=cancel_event,
                )
            elif kind == "geometry_optimization":
                from experiments import run_geometry_optimization
                result = run_geometry_optimization(
                    molecule=str(spec.get("molecule") or "H2"),
                    initial_bond_distance=float(spec.get("initial_bond_distance", spec.get("bond_distance", 0.7414))),
                    layers=int(spec.get("layers", 2)),
                    shots=int(spec.get("shots", 8192)),
                    seed=int(spec.get("seed", 7)),
                    max_iterations=int(spec.get("max_iterations", 80)),
                    max_geometry_steps=int(spec.get("max_geometry_steps", 100)),
                    atom=spec.get("atom") or None,
                    smiles=str(spec.get("smiles") or ""),
                    xyz=str(spec.get("xyz") or ""),
                    basis=str(spec.get("basis") or "sto-3g"),
                    charge=int(spec.get("charge", 0)),
                    spin=int(spec.get("spin", 0)),
                    ncas=spec.get("ncas"),
                    nelecas=spec.get("nelecas"),
                )
            elif kind == "vqe_repeats":
                from experiments import run_repeated_vqe
                result = run_repeated_vqe(
                    molecule=str(spec.get("molecule") or "H2"),
                    bond_distance=float(spec.get("bond_distance", 0.7414)),
                    layers=int(spec.get("layers", 2)),
                    shots=int(spec.get("shots", 8192)),
                    seed=int(spec.get("seed", 7)),
                    max_iterations=int(spec.get("max_iterations", 80)),
                    repeats=int(spec.get("repeats", 3)),
                    atom=spec.get("atom") or None,
                    smiles=str(spec.get("smiles") or ""),
                    xyz=str(spec.get("xyz") or ""),
                    basis=str(spec.get("basis") or "sto-3g"),
                    charge=int(spec.get("charge", 0)),
                    spin=int(spec.get("spin", 0)),
                    ncas=spec.get("ncas"),
                    nelecas=spec.get("nelecas"),
                )
            elif kind == "pes":
                from experiments import run_pes
                result = run_pes(
                    molecule=str(spec.get("molecule") or "H2"),
                    r_min=float(spec.get("r_min", 0.5)),
                    r_max=float(spec.get("r_max", 2.0)),
                    steps=int(spec.get("steps", 5)),
                    layers=int(spec.get("layers", 2)),
                    shots=int(spec.get("shots", 16384)),
                    seed=int(spec.get("seed", 7)),
                    max_iterations=int(spec.get("max_iterations", 80)),
                    full_space=bool(spec.get("full_space", False)),
                    full_space_pool=str(spec.get("full_space_pool") or "ceo"),
                    atom=spec.get("atom") or None,
                    basis=str(spec.get("basis") or "sto-3g"),
                    charge=int(spec.get("charge", 0)),
                    spin=int(spec.get("spin", 0)),
                    ncas=spec.get("ncas"),
                    nelecas=spec.get("nelecas"),
                )
            elif kind == "classical_challenger":
                from kubona.chemistry.challenger import run_classical_challenger
                result = run_classical_challenger(spec, store=_chem_store())
            elif kind == "chemistry_active_space":
                from kubona.chemistry.active_space import run_active_space_selection
                result = run_active_space_selection(spec, store=_chem_store())
            elif kind == "chemistry_export":
                import base64 as _b64
                from kubona.chemistry.artifacts import ArtifactStore
                from kubona.chemistry.export import (
                    dump_json_export, export_fcidump, export_qcschema_projection,
                )
                from kubona.chemistry.problem import sha256_hex
                fmt = str(spec.get("format") or "qcschema").strip().lower()
                problem_in = spec.get("problem") if isinstance(spec.get("problem"), dict) else {
                    k: v for k, v in spec.items() if k not in ("kind", "format", "energy_hartree")
                }
                result = None
                exp = None
                content_text = ""
                content_bytes = b""
                out_obj = None
                try:
                    if fmt == "fcidump":
                        exp = export_fcidump(problem_in)
                        content_text = exp["content"]
                        content_bytes = content_text.encode("utf-8")
                    elif fmt in ("qcschema", "qcschema_projection"):
                        exp = export_qcschema_projection(
                            problem_in,
                            energy_hartree=spec.get("energy_hartree"),
                            name=spec.get("name"),
                        )
                        content_text = dump_json_export(exp)
                        content_bytes = content_text.encode("utf-8")
                        out_obj = exp
                    elif fmt == "trexio":
                        result = {
                            "success": False, "kind": "chemistry_export",
                            "error": "TREXIO export unavailable: the optional trexio package is not installed; refusing to emit a mislabeled file",
                            "error_code": "unsupported_method",
                        }
                    else:
                        result = {
                            "success": False, "kind": "chemistry_export",
                            "error": f"unsupported export format {fmt!r}; allowed fcidump|qcschema",
                            "error_code": "unsupported_input",
                        }
                    if result is None:
                        store_entry = _chem_store().put_bytes(
                            content_bytes,
                            kind=f"export_{fmt}",
                            media_type="chemical/x-fcidump" if fmt == "fcidump" else "application/json",
                        )
                        result = {
                            "success": True,
                            "kind": "chemistry_export",
                            "format": fmt,
                            "format_version": exp.get("format_version"),
                            "content": content_text,
                            "content_sha256": sha256_hex(content_bytes),
                            "size_bytes": len(content_bytes),
                            "artifact": store_entry,
                            "measured": False,
                            "hardware": False,
                            "claimable": False,
                            "evidence_class": "chemistry_standard_export",
                            "limitations": (
                                "Real serialization of the computed geometry/integrals; "
                                "FCIDUMP/QCSchema projection only. TREXIO is refused when absent."
                            ),
                        }
                        if fmt == "fcidump":
                            result["parsed"] = exp.get("parsed")
                            result["method"] = exp.get("method")
                        else:
                            result["export"] = out_obj
                except Exception as exc:  # noqa: BLE001
                    result = {
                        "success": False, "kind": "chemistry_export",
                        "error": f"chemistry export refused: {type(exc).__name__}: {exc}",
                        "error_code": getattr(exc, "code", "invalid_problem"),
                    }
            elif kind == "chemistry_artifact_get":
                import base64 as _b64
                from kubona.chemistry.artifacts import ArtifactError, ArtifactStore
                try:
                    raw = _chem_store().get_bytes(str(spec.get("sha256") or ""))
                    result = {
                        "success": True, "kind": "chemistry_artifact_get",
                        "sha256": str(spec.get("sha256") or "").lower(),
                        "size_bytes": len(raw),
                        "content_b64": _b64.b64encode(raw).decode("ascii"),
                    }
                except ArtifactError as exc:
                    result = {"success": False, "kind": "chemistry_artifact_get",
                              "error": str(exc), "error_code": exc.code}
            elif kind == "chemistry_artifact_bundle":
                import base64 as _b64
                from kubona.chemistry.artifacts import (
                    ArtifactError, normalize_manifest,
                )
                try:
                    manifest = spec.get("manifest")
                    recorded_result = spec.get("result")
                    if isinstance(recorded_result, dict):
                        manifest = recorded_result.get("artifact_manifest")
                        if spec.get("expected_manifest_hash"):
                            expected_hash = str(spec.get("expected_manifest_hash"))
                        else:
                            expected_hash = recorded_result.get("artifact_manifest_hash")
                    else:
                        expected_hash = spec.get("expected_manifest_hash")
                    if not isinstance(manifest, list) or not manifest:
                        raise ArtifactError("invalid_problem", "artifact bundle requires a non-empty manifest")
                    if len(manifest) > 64:
                        raise ArtifactError("invalid_problem", "artifact manifest exceeds 64 entries")
                    clean, digest = normalize_manifest(manifest)
                    if expected_hash and str(expected_hash).lower() != digest:
                        raise ArtifactError("replay_mismatch", "manifest digest does not match expected_manifest_hash")
                    store = _chem_store()
                    store.verify_manifest(clean)
                    entries = []
                    total = 0
                    for item in clean:
                        raw = store.get_bytes(item["sha256"])
                        total += len(raw)
                        if total > 16 * 1024 * 1024:
                            raise ArtifactError("invalid_problem", "artifact bundle exceeds 16 MiB total cap")
                        entries.append({**item, "content_b64": _b64.b64encode(raw).decode("ascii")})
                    result = {
                        "success": True, "kind": "chemistry_artifact_bundle",
                        "manifest_hash": digest, "entry_count": len(entries),
                        "total_bytes": total, "artifacts": entries,
                        "verified": True,
                    }
                except ArtifactError as exc:
                    result = {"success": False, "kind": "chemistry_artifact_bundle",
                              "error": str(exc), "error_code": exc.code}
            elif kind == "chemistry_cost":
                from kubona.chemistry.cost import compare_classical_to_qpu
                try:
                    result = {
                        "success": True, "kind": "chemistry_cost",
                        **compare_classical_to_qpu(
                            classical_cpu_seconds=spec.get("classical_cpu_seconds"),
                            classical_wall_seconds=spec.get("classical_wall_seconds"),
                            qpu_shots=spec.get("qpu_shots"),
                            qpu_seconds_per_shot=spec.get("qpu_seconds_per_shot"),
                            cpu_usd_per_hour=float(spec.get("cpu_usd_per_hour", 0.0)),
                            qpu_usd_per_second=float(spec.get("qpu_usd_per_second", 0.0)),
                            qpu_overhead_seconds=float(spec.get("qpu_overhead_seconds", 0.0)),
                        ),
                    }
                except Exception as exc:  # noqa: BLE001
                    result = {"success": False, "kind": "chemistry_cost",
                              "error": f"cost comparison refused: {exc}", "error_code": "invalid_problem"}
            elif kind == "chemistry_protocol_check":
                from kubona.chemistry.consistency import check_active_space_consistency
                points = spec.get("points") or spec.get("results") or []
                consistency = check_active_space_consistency(
                    points,
                    expected_policy_hash=spec.get("expected_policy_hash"),
                    approval=spec.get("approval"),
                )
                # A completed check is a transport success even when its
                # verdict is ok=false (unapproved protocol diff); the Go route
                # returns the documented 200 check envelope so callers inspect
                # ok/consistent/allowed/protocol_diff. Malformed request input
                # remains a typed refusal (success=false -> 400).
                check_completed = (
                    consistency.get("ok") is True
                    or consistency.get("error_code") == "protocol_diff_unapproved"
                )
                result = {
                    "success": bool(check_completed),
                    "kind": "chemistry_protocol_check",
                    **consistency,
                }
            elif kind == "periodic_band_gap":
                from kubona.chemistry.periodic import run_periodic_band_gap
                result = run_periodic_band_gap(spec, store=_chem_store())
            elif kind == "chemistry_pbc_dft":
                from kubona.chemistry.pbc import run_pbc_dft
                result = run_pbc_dft(spec, store=_chem_store())
            elif kind == "chemistry_plane_wave_dft":
                from kubona.chemistry.plane_wave import run_plane_wave_dft
                result = run_plane_wave_dft(spec, store=_chem_store())
            elif kind == "sqd_offline":
                from kubona.chemistry.sqd_pipeline import run_offline_sqd
                result = run_offline_sqd(
                    spec,
                    shots=int(spec.get("shots", 2048)),
                    max_iterations=int(spec.get("max_iterations", 40)),
                    sqd_iterations=int(spec.get("sqd_iterations", 5)),
                    n_batches=int(spec.get("n_batches", 4)),
                    max_subspace_dim=int(spec.get("max_subspace_dim", 256)),
                    seed=int(spec.get("seed", 7)),
                    subspace_method=str(spec.get("subspace_method") or "score"),
                    state_prep=str(spec.get("state_prep") or "uccsd"),
                    lucj_reps=int(spec.get("lucj_reps", 1)),
                    store=_chem_store(),
                )
            elif kind == "chemistry_publication_build":
                from kubona.chemistry.publication import (
                    PublicationBundleError, build_chemistry_publication_bundle,
                )
                try:
                    bundle = build_chemistry_publication_bundle(
                        spec.get("result"), spec.get("problem"),
                        title=str(spec.get("title") or ""),
                        description=str(spec.get("description") or ""),
                        authors=spec.get("authors") if isinstance(spec.get("authors"), list) else None,
                        license=str(spec.get("license") or ""),
                        identifier=str(spec.get("identifier") or ""),
                    )
                    # Builder self-verifies the deterministic bundle before
                    # returning it: verified=true means self_verified (not
                    # externally signed). signature_verified stays false.
                    result = {
                        "success": True, "kind": "chemistry_publication_build",
                        "bundle": bundle, "bundle_sha256": bundle["bundle_sha256"],
                        "signed": False, "self_verified": True,
                        "verified": True, "signature_verified": False,
                        "verification_note": "deterministic bundle self-verified; not externally signed",
                    }
                except PublicationBundleError as exc:
                    result = {"success": False, "kind": "chemistry_publication_build",
                              "error": str(exc), "error_code": exc.code}
                except Exception as exc:  # noqa: BLE001
                    result = {"success": False, "kind": "chemistry_publication_build",
                              "error": f"publication build failed: {type(exc).__name__}: {exc}",
                              "error_code": "invalid_problem"}
            elif kind == "chemistry_publication_verify":
                from kubona.chemistry.publication import (
                    verify_chemistry_publication_bundle, verify_signed_chemistry_publication_bundle,
                )
                signed_in = spec.get("signed_bundle")
                if isinstance(signed_in, dict):
                    out = verify_signed_chemistry_publication_bundle(signed_in)
                else:
                    out = verify_chemistry_publication_bundle(spec.get("bundle"))
                    out.setdefault("signature_verified", False)
                result = {
                    "success": bool(out.get("ok")),
                    "kind": "chemistry_publication_verify",
                    "self_verified": bool(out.get("ok")) and not bool(out.get("signature_verified")),
                    **out,
                }
                if not out.get("ok"):
                    result["error"] = "; ".join(str(e) for e in (out.get("errors") or ["publication verification failed"]))
                    result["error_code"] = out.get("error_code") or "invalid_problem"
            elif kind == "chemistry_worker_batch":
                from kubona.chemistry.worker import (
                    DistributedChemistryDiagonalizer, HpcCommandWorker, ParallelChemistryWorker,
                )
                worker_mode = str(spec.get("worker_mode") or "local").strip().lower()
                raw_workers = spec.get("max_workers", 2)
                distributed = spec.get("distributed_lanczos", False)
                if not isinstance(distributed, bool):
                    result = {"success": False, "kind": "chemistry_worker_batch",
                              "error": "distributed_lanczos must be a boolean", "error_code": "invalid_problem"}
                elif isinstance(raw_workers, bool) or not isinstance(raw_workers, (int, float)) or raw_workers != int(raw_workers):
                    result = {"success": False, "kind": "chemistry_worker_batch",
                              "error": "max_workers must be an integer in [1,8]", "error_code": "invalid_problem"}
                elif worker_mode not in ("local", "hpc"):
                    result = {"success": False, "kind": "chemistry_worker_batch",
                              "error": "worker_mode must be local or hpc", "error_code": "invalid_problem"}
                else:
                    try:
                        factory = None if worker_mode == "local" else (lambda: HpcCommandWorker())
                        if distributed:
                            reqs = spec.get("requests")
                            if not isinstance(reqs, list) or len(reqs) != 1 or not isinstance(reqs[0], dict):
                                result = {"success": False, "kind": "chemistry_worker_batch",
                                          "error": "distributed_lanczos requires exactly one base diagonalization request",
                                          "error_code": "invalid_problem", "distributed": True}
                            else:
                                diag = DistributedChemistryDiagonalizer(
                                    max_workers=int(raw_workers), worker_factory=factory,
                                )
                                dist_out = diag.diagonalize(
                                    reqs[0], timeout_s=float(spec.get("timeout_s", 30.0)),
                                    max_workers=int(raw_workers), max_iterations=spec.get("max_iterations"),
                                    seed=spec.get("seed", 7),
                                )
                                result = {
                                    "success": bool(dist_out.get("ok")),
                                    "kind": "chemistry_worker_batch",
                                    "worker_mode": worker_mode,
                                    "distributed": True,
                                    **dist_out,
                                }
                                if not dist_out.get("ok"):
                                    result["error"] = str(dist_out.get("error") or "distributed diagonalization refused")
                                    result["error_code"] = str(dist_out.get("error_code") or "invalid_problem")
                        else:
                            pool = ParallelChemistryWorker(max_workers=int(raw_workers), worker_factory=factory)
                            batch = pool.submit_batch(
                                spec.get("requests"), timeout_s=float(spec.get("timeout_s", 30.0)),
                                max_workers=int(raw_workers),
                            )
                            result = {
                                "success": bool(batch.get("ok")),
                                "kind": "chemistry_worker_batch",
                                "worker_mode": worker_mode,
                                **batch,
                            }
                            if not batch.get("ok"):
                                result["error"] = str(batch.get("error") or "batch refused")
                                result["error_code"] = str(batch.get("error_code") or "invalid_problem")
                    except Exception as exc:  # noqa: BLE001
                        result = {"success": False, "kind": "chemistry_worker_batch",
                                  "error": f"worker batch refused: {type(exc).__name__}: {exc}",
                                  "error_code": "invalid_problem"}
            elif kind == "qec_proof_tools":
                try:
                    from kubona.qec.formal import proof_tools_availability
                    tools = proof_tools_availability()
                    result = {"success": True, "kind": "qec_proof_tools", **tools}
                except Exception as exc:  # noqa: BLE001
                    result = {"success": False, "kind": "qec_proof_tools",
                              "error": f"proof tools probe failed: {type(exc).__name__}: {exc}",
                              "error_code": "invalid_problem"}
            elif kind == "qec_verify_drat_proof":
                bundle = spec.get("bundle")
                raw_timeout = spec.get("timeout_s", 30)
                if not isinstance(bundle, dict) or not isinstance(bundle.get("dimacs_cnf"), str):
                    result = {"success": False, "kind": "qec_verify_drat_proof",
                              "error": "bundle with dimacs_cnf is required", "error_code": "invalid_problem"}
                elif isinstance(raw_timeout, bool) or not isinstance(raw_timeout, (int, float)) or int(raw_timeout) < 1 or int(raw_timeout) > 120:
                    result = {"success": False, "kind": "qec_verify_drat_proof",
                              "error": "timeout_s must be an integer in [1,120]", "error_code": "invalid_problem"}
                else:
                    try:
                        from kubona.qec.formal import run_distance_certificate
                        check = run_distance_certificate(bundle, timeout_seconds=int(raw_timeout))
                        result = {
                            "success": True, "kind": "qec_verify_drat_proof",
                            "proof_verified": bool(check.get("ok") is True),
                            "status": str(check.get("status") or ("verified_unsat" if check.get("ok") else "unverified")),
                            "proof_sha256": check.get("proof_sha256"),
                            "trimmed_proof_sha256": check.get("trimmed_proof_sha256"),
                            "cnf_sha256": check.get("cnf_sha256"),
                            "solver": check.get("solver"),
                            "checker": check.get("checker"),
                            "error": check.get("error") or "",
                            "limitations": "Proof verification runs the optional external CaDiCaL/Kissat + drat-trim toolchain; absence or rejection is never reported as verified.",
                        }
                    except Exception as exc:  # noqa: BLE001
                        result = {"success": False, "kind": "qec_verify_drat_proof",
                                  "error": f"proof verification failed: {type(exc).__name__}: {exc}",
                                  "error_code": "invalid_problem"}
            elif kind == "chemistry_qpe":
                from kubona.chemistry.qpe import run_qpe
                result = run_qpe(
                    spec,
                    n_eval=spec.get("n_eval"),
                    shots=int(spec.get("shots", 2048)),
                    seed=int(spec.get("seed", 7)),
                    target_accuracy_mha=spec.get("target_accuracy_mha"),
                    preflight=spec.get("preflight", False),
                    store=_chem_store(),
                )
            elif kind == "chemistry_qse":
                from kubona.chemistry.qse import run_active_space_qse
                result = run_active_space_qse(
                    spec,
                    max_operators=int(spec.get("max_operators", 48)),
                    n_roots=int(spec.get("n_roots", 4)),
                    s_min=float(spec.get("s_min", 1e-8)),
                    store=_chem_store(),
                )
            elif kind == "chemistry_embedding":
                from kubona.chemistry.embedding import run_fragment_embedding
                result = run_fragment_embedding(spec, store=_chem_store())
            elif kind == "chemistry_vibrational":
                from kubona.chemistry.dynamics import run_vibrational_analysis
                result = run_vibrational_analysis(
                    spec,
                    displacement_angstrom=float(spec.get("displacement_angstrom", 0.005)),
                    store=_chem_store(),
                )
            elif kind == "chemistry_aimd":
                from kubona.chemistry.dynamics import run_aimd
                result = run_aimd(
                    spec,
                    steps=spec.get("steps", 4),
                    timestep_fs=spec.get("timestep_fs", 0.25),
                    temperature_k=spec.get("temperature_k", 300.0),
                    seed=spec.get("seed", 7),
                    electronic_state=spec.get("electronic_state", 0),
                    excitation_method=spec.get("excitation_method", "tda"),
                    surface_hopping=spec.get("surface_hopping", False),
                    n_states=spec.get("n_states", 2),
                    initial_state=spec.get("initial_state", 0),
                    n_trajectories=spec.get("n_trajectories", 1),
                    thermostat=spec.get("thermostat", "none"),
                    friction_per_fs=spec.get("friction_per_fs", 0.1),
                    ncas=spec.get("ncas"),
                    nelecas=spec.get("nelecas"),
                    store=_chem_store(),
                )
            elif kind == "chemistry_nmr":
                from kubona.chemistry.nmr import run_nmr_shielding
                result = run_nmr_shielding(spec, store=_chem_store())
            elif kind == "chemistry_chem_bio":
                from kubona.chemistry.chembio import run_chem_bio_lead
                result = run_chem_bio_lead(spec, store=_chem_store())
            elif kind == "chemistry_mlip_screen":
                from kubona.chemistry.mlip import fit_and_predict_chem_mlip
                result = fit_and_predict_chem_mlip(
                    spec.get("train_graphs") or [],
                    spec.get("train_energies") or [],
                    spec.get("candidate_graphs") or [],
                    hidden=int(spec.get("hidden", 16)),
                    seed=int(spec.get("seed", 7)),
                    model=str(spec.get("model") or "graph_mlip"),
                    n_qubits=int(spec.get("n_qubits", 4)),
                    ridge=float(spec.get("ridge", 1e-6)),
                )
                if isinstance(result, dict) and "success" not in result:
                    # Normalize the legacy `ok` result field at the transport
                    # boundary so RunExperiment's resp.ok matches the envelope
                    # while preserving ok/error_code for the Go refusal mapper.
                    result = {**result, "success": bool(result.get("ok"))}
            elif kind == "chemistry_harness":
                from kubona.chemistry.harness import execute_draft_plan
                plan_in = spec.get("plan") if isinstance(spec.get("plan"), dict) else {}
                result = execute_draft_plan(
                    plan_in,
                    goal_text=str(spec.get("goal_text") or ""),
                    expected_plan_hash=spec.get("expected_plan_hash") or None,
                    store=_chem_store(),
                )
            elif kind == "chemistry_qec":
                from kubona.chemistry.qec_chemistry import run_qec_chemistry
                result = run_qec_chemistry(spec, store=_chem_store())
            elif kind == "chemistry_sqdrift":
                from kubona.chemistry.skqd import run_sqdrift
                result = run_sqdrift(spec, store=_chem_store())
            elif kind == "chemistry_skqd":
                from kubona.chemistry.skqd import run_skqd
                result = run_skqd(
                    spec,
                    shots=int(spec.get("shots", 512)),
                    seed=int(spec.get("seed", 7)),
                    time_values=spec.get("time_values"),
                    trotter_reps=int(spec.get("trotter_reps", 1)),
                    max_subspace_dim=int(spec.get("max_subspace_dim", 256)),
                    store=_chem_store(),
                )
            elif kind == "chemistry_circuit_audit":
                from kubona.chemistry.adversarial import audit_vqe_circuit_result
                result = audit_vqe_circuit_result(spec)
            elif kind == "chemistry_replay":
                from kubona.chemistry.replay import ReplayError, replay_result_from_manifest
                try:
                    summary = replay_result_from_manifest(spec.get("recorded_result"), store=_chem_store())
                    result = {**summary, "success": True, "kind": "chemistry_replay", "replayed_kind": summary.get("kind")}
                except ReplayError as exc:
                    result = {"success": False, "kind": "chemistry_replay",
                              "error": str(exc), "error_code": exc.code}
                except Exception as exc:  # noqa: BLE001
                    result = {"success": False, "kind": "chemistry_replay",
                              "error": f"replay failed: {type(exc).__name__}: {exc}",
                              "error_code": "replay_mismatch"}
            elif kind == "calibration":
                from kubona.providers.qiskit_provider import QiskitProvider
                from kubona.schema import load_provider
                backend = str(spec.get("backend") or "").strip()
                if not backend:
                    reset_vendor_pin(pin_token)
                    return kubona_pb2.ExperimentResponse(
                        ok=False, error_message="calibration refresh requires a backend", result_json="")
                provider = QiskitProvider(load_provider("ibm-qiskit"), backend_name=backend)
                snapshot = provider.calibration_snapshot()
                if snapshot is None:
                    reset_vendor_pin(pin_token)
                    return kubona_pb2.ExperimentResponse(
                        ok=False, error_message="provider returned no calibration snapshot", result_json="")
                # Sync live calibration into Python's FidelityAccountingEngine
                # DEVICE_CATALOG so QuantumSubmit dry-run/dispatch sees the
                # refreshed IBM Heron profile immediately (CAL-02).
                try:
                    from kubona.fidelity.accounting import (
                        PROVIDER_DEVICE_MAP,
                        update_device_profile,
                    )
                    canonical_device = PROVIDER_DEVICE_MAP.get("ibm-qiskit", "ibm_heron")
                    update_device_profile(canonical_device, snapshot, aliases=(backend,))
                except Exception as cal_err:
                    logger.warning("live calibration catalog sync skipped for %s: %s", backend, cal_err)
                result = {
                    "success": True,
                    "kind": "calibration",
                    "result_version": "experiment-result-v1",
                    "backend": backend,
                    "provider": "ibm-qiskit",
                    "snapshot": snapshot,
                    "queue": provider.queue_snapshot(),
                }
            elif kind == "ibm_status":
                from kubona.providers.qiskit_provider import QiskitProvider
                from kubona.schema import load_provider
                backend = str(spec.get("backend") or "").strip() or None
                provider = QiskitProvider(load_provider("ibm-qiskit"), backend_name=backend)
                status = provider.account_status()
                result = {
                    "success": True,
                    "kind": "ibm_status",
                    "result_version": "experiment-result-v1",
                    **status,
                }
            elif kind == "mcp_tool":
                # REM-01: Execute any of the 96 reviewed Python scientific MCP tools
                # proxied from Blood `kubona-mcp` over the authenticated 0600 UDS bridge.
                from kubona.mcp.result_contract import normalize_result
                from kubona.mcp.servers._mount import build_gateway

                tool_name = str(spec.get("tool") or "").strip()
                raw_args = spec.get("arguments")
                if not tool_name:
                    reset_vendor_pin(pin_token)
                    return kubona_pb2.ExperimentResponse(
                        ok=False, error_message="mcp_tool requires non-empty tool name", result_json="")
                if raw_args is None:
                    raw_args = {}
                if not isinstance(raw_args, dict):
                    reset_vendor_pin(pin_token)
                    return kubona_pb2.ExperimentResponse(
                        ok=False, error_message="mcp_tool arguments must be a JSON object", result_json="")
                gw = getattr(self, "_blood_mcp_gateway", None)
                if gw is None:
                    gw = build_gateway(require_auth=False)
                    self._blood_mcp_gateway = gw
                target_server = None
                for sname, tools_map in gw._registry.items():
                    if tool_name in tools_map:
                        target_server = sname
                        break
                if target_server is None:
                    reset_vendor_pin(pin_token)
                    return kubona_pb2.ExperimentResponse(
                        ok=False, error_message=f"unknown MCP catalog tool: {tool_name}", result_json="")
                raw_out = gw.call(target_server, tool_name, dict(raw_args))
                result = normalize_result(target_server, tool_name, raw_out, plane="bridge-uds")
            elif kind == "hardware_preflight":
                from kubona.providers.qiskit_provider import QiskitProvider
                from kubona.schema import load_provider
                backend = str(spec.get("backend") or spec.get("requested_backend") or "").strip() or None
                qasm = str(spec.get("qasm") or "").strip()
                shots = int(spec.get("shots", 1024))
                seed = int(spec.get("seed", 7))
                if not qasm:
                    reset_vendor_pin(pin_token)
                    return kubona_pb2.ExperimentResponse(
                        ok=False, error_message="hardware_preflight requires qasm", result_json="")
                provider = QiskitProvider(load_provider("ibm-qiskit"), backend_name=backend)
                dry = provider.submit_batch([qasm], shots=shots, seed=seed, dry_run=True)
                result = {
                    "success": True,
                    "kind": "hardware_preflight",
                    "result_version": "experiment-result-v1",
                    **dry,
                }
            elif kind == "qec_hardware":
                from experiments import run_qec_hardware
                result = run_qec_hardware(
                    code_name=str(spec.get("code_name") or "steane_7_1_3"),
                    n=int(spec.get("n", 7)),
                    k=int(spec.get("k", 1)),
                    d=int(spec.get("d", 3)),
                    rounds=int(spec.get("rounds", 2)),
                    shots=int(spec.get("shots", 1024)),
                    seed=int(spec.get("seed", 7)),
                    decoder=str(spec.get("decoder") or "pymatching"),
                    backend=str(spec.get("requested_backend") or spec.get("backend") or "").strip() or None,
                    qasm=str(spec.get("qasm") or "").strip() or None,
                    deferred=bool(spec.get("deferred", False)),
                )
            elif kind == "krylov":
                from krylov import solve_quantum_krylov
                result = solve_quantum_krylov(
                    molecule=str(spec.get("molecule") or "H2"),
                    bond_distance=float(spec.get("bond_distance", 0.7414)),
                    subspace_dim=int(spec.get("subspace_dimension", 4)),
                    time_step=float(spec.get("time_step", 0.2)),
                    shots=int(spec.get("shots", 1024)),
                    active_space=bool(spec.get("active_space", True)),
                    atom=spec.get("atom") or None,
                    basis=str(spec.get("basis") or "sto-3g"),
                    ncas=spec.get("ncas"),
                    nelecas=spec.get("nelecas"),
                )
            elif kind == "mitigate":
                from mitigation import mitigate_circuit
                result = mitigate_circuit(
                    qasm=str(spec.get("qasm") or ""),
                    method=str(spec.get("method") or "ZNE"),
                    scale_factors=spec.get("scale_factors") or [1.0, 1.5, 2.0],
                    shots=int(spec.get("shots", 1024)),
                )
            elif kind == "qaoa":
                from experiments import run_qaoa
                result = run_qaoa(
                    layers=int(spec.get("layers", 2)),
                    shots=int(spec.get("shots", 4096)),
                    seed=int(spec.get("seed", 7)),
                    max_iterations=int(spec.get("max_iterations", 80)),
                    graph_seed=int(spec.get("graph_seed", 3)),
                    restarts=int(spec.get("restarts", 0)),
                    nodes=spec.get("nodes"),
                    edges=spec.get("edges"),
                    linear=spec.get("linear"),
                )
            elif kind == "excited_state":
                from experiments import run_excited_state
                result = run_excited_state(
                    molecule=str(spec.get("molecule") or "H2"),
                    bond_distance=float(spec.get("bond_distance", 0.7414)),
                    layers=int(spec.get("layers", 2)),
                    shots=int(spec.get("shots", 16384)),
                    seed=int(spec.get("seed", 7)),
                    max_iterations=int(spec.get("max_iterations", 80)),
                    penalty=float(spec.get("penalty", 10.0)),
                    atom=spec.get("atom") or None,
                    smiles=str(spec.get("smiles") or ""),
                    xyz=str(spec.get("xyz") or ""),
                    basis=str(spec.get("basis") or "sto-3g"),
                    charge=int(spec.get("charge", 0)),
                    spin=int(spec.get("spin", 0)),
                    ncas=spec.get("ncas"),
                    nelecas=spec.get("nelecas"),
                )
            elif kind == "reaction":
                from experiments import run_reaction_energy
                result = run_reaction_energy(
                    molecule=str(spec.get("molecule") or "H2"),
                    reactant_distance=float(spec.get("reactant_distance", 0.7414)),
                    product_distance=float(spec.get("product_distance", 10.0)),
                    layers=int(spec.get("layers", 2)),
                    shots=int(spec.get("shots", 8192)),
                    seed=int(spec.get("seed", 7)),
                    max_iterations=int(spec.get("max_iterations", 80)),
                    reactant_atom=spec.get("reactant_atom") or spec.get("reactant") or None,
                    reactant_smiles=str(spec.get("reactant_smiles") or ""),
                    reactant_xyz=str(spec.get("reactant_xyz") or ""),
                    product_atom=spec.get("product_atom") or spec.get("product") or None,
                    product_smiles=str(spec.get("product_smiles") or ""),
                    product_xyz=str(spec.get("product_xyz") or ""),
                    basis=str(spec.get("basis") or "sto-3g"),
                    charge=int(spec.get("charge", 0)),
                    spin=int(spec.get("spin", 0)),
                    ncas=spec.get("ncas"),
                    nelecas=spec.get("nelecas"),
                )
            elif kind == "spin_chain":
                from lattice_experiment import run_spin_chain
                result = run_spin_chain(
                    model=str(spec.get("model") or "tfim"),
                    n_sites=int(spec.get("n_sites", 4)),
                    coupling=float(spec.get("coupling", 1.0)),
                    field=float(spec.get("field", 1.0)),
                    anisotropy=float(spec.get("anisotropy", 1.0)),
                    periodic=bool(spec.get("periodic", True)),
                    layers=int(spec.get("layers", 2)),
                    shots=int(spec.get("shots", 8192)),
                    seed=int(spec.get("seed", 7)),
                    max_iterations=int(spec.get("max_iterations", 160)),
                    target_error=float(spec.get("target_error", 1e-3)),
                    state_mode=str(spec.get("state_mode") or "vqe"),
                    ansatz=str(spec.get("ansatz") or ""),
                    restarts=int(spec.get("restarts", 0)),
                )
            elif kind == "thermodynamic_limit":
                from lattice_experiment import run_thermodynamic_limit
                result = run_thermodynamic_limit(
                    model=str(spec.get("model") or "tfim"),
                    sizes=spec.get("sizes"),
                    coupling=float(spec.get("coupling", 1.0)),
                    field=float(spec.get("field", 1.0)),
                    anisotropy=float(spec.get("anisotropy", 1.0)),
                    bond_dim=int(spec.get("bond_dim", 32)),
                    cutoff=float(spec.get("cutoff", 1e-10)),
                    sweeps=int(spec.get("sweeps", 8)),
                    tolerance=float(spec.get("tolerance", 1e-8)),
                )
            elif kind == "spin_chain_hardware":
                from lattice_experiment import run_spin_chain_hardware
                result = run_spin_chain_hardware(
                    qasm=str(spec.get("qasm") or ""),
                    pauli_coefficients=spec.get("pauli_coefficients") or {},
                    n_sites=int(spec.get("n_sites", 0)),
                    energy_exact=float(spec.get("energy_exact", 0.0)),
                    model=str(spec.get("model") or "tfim"),
                    coupling=float(spec.get("coupling", 1.0)),
                    field=float(spec.get("field", 0.0)),
                    anisotropy=float(spec.get("anisotropy", 1.0)),
                    periodic=bool(spec.get("periodic", True)),
                    layers=int(spec.get("layers", 2)),
                    shots=int(spec.get("shots", 4096)),
                    seed=int(spec.get("seed", 7)),
                    target_error=float(spec.get("target_error", 1e-3)),
                    backend=spec.get("requested_backend"),
                    state_mode=str(spec.get("state_mode") or "vqe"),
                    source_job_id=str(spec.get("source_job_id") or ""),
                    mitigation=spec.get("mitigation"),
                    mitigation_scales=spec.get("mitigation_scales"),
                    extrapolator=str(spec.get("extrapolator") or "linear"),
                )
            elif kind == "lattice_dynamics":
                from lattice_experiment import run_lattice_dynamics
                result = run_lattice_dynamics(
                    rows=int(spec.get("rows", 2)),
                    cols=int(spec.get("cols", 2)),
                    coupling=float(spec.get("coupling", 1.0)),
                    initial_field=float(spec.get("initial_field", 1.0)),
                    quench_field=float(spec.get("quench_field", 0.2)),
                    times=spec.get("times"),
                    periodic=bool(spec.get("periodic", True)),
                )
            elif kind == "conjecture":
                from kubona.science.conjecture import discover_sequence_laws
                holdout = spec.get("holdout")
                result = discover_sequence_laws(
                    spec.get("values") or [],
                    holdout=None if holdout is None else int(holdout),
                    max_order=int(spec.get("max_order", 6)),
                    max_degree=int(spec.get("max_degree", 6)),
                    literature_search=bool(spec.get("literature_search", False)),
                )
            elif kind == "hardware_pes":
                from experiments import run_hardware_pes
                result = run_hardware_pes(
                    points=spec.get("points") or [],
                    molecule=str(spec.get("molecule") or "H2"),
                    shots=int(spec.get("shots", 4096)),
                    seed=int(spec.get("seed", 7)),
                    backend=spec.get("requested_backend"),
                    mitigation=spec.get("mitigation"),
                    mitigation_scales=spec.get("mitigation_scales"),
                    extrapolator=str(spec.get("extrapolator") or "linear"),
                    source_job_id=str(spec.get("source_job_id") or ""),
                )
            elif kind in ("vqe_hardware", "vqe_hardware_loop"):
                from experiments import run_vqe_hardware, run_vqe_hardware_loop
                if kind == "vqe_hardware_loop" or bool(spec.get("loop")):
                    result = run_vqe_hardware_loop(
                        theta=spec.get("theta"),
                        pauli_coefficients=spec.get("pauli_coefficients"),
                        layers=int(spec.get("layers", 2)),
                        shots=int(spec.get("shots", 4096)),
                        seed=int(spec.get("seed", 7)),
                        bond_distance=float(spec.get("bond_distance", 0.7414)),
                        fci_exact_energy=spec.get("fci_exact_energy"),
                        backend=spec.get("requested_backend"),
                        molecule=str(spec.get("molecule") or "H2"),
                        ansatz_qpy=spec.get("ansatz_qpy"),
                        constant_energy=float(spec.get("constant_energy", 0.0)),
                        max_iterations=int(spec.get("max_iterations", 8)),
                        optimizer=str(spec.get("optimizer") or "spsa"),
                    )
                else:
                    result = run_vqe_hardware(
                        theta=spec.get("theta"),
                        pauli_coefficients=spec.get("pauli_coefficients"),
                        layers=int(spec.get("layers", 2)),
                        shots=int(spec.get("shots", 4096)),
                        seed=int(spec.get("seed", 7)),
                        bond_distance=float(spec.get("bond_distance", 0.7414)),
                        fci_exact_energy=spec.get("fci_exact_energy"),
                        backend=spec.get("requested_backend"),
                        molecule=str(spec.get("molecule") or "H2"),
                        ansatz_qasm=spec.get("qasm") or spec.get("ansatz_qasm"),
                        constant_energy=float(spec.get("constant_energy", 0.0)),
                        mitigation=spec.get("mitigation"),
                        mitigation_scales=spec.get("mitigation_scales"),
                        extrapolator=str(spec.get("extrapolator") or "linear"),
                        cdr_training_circuits=int(spec.get("cdr_training_circuits") or 12),
                        cdr_mode=str(spec.get("cdr_mode") or "global"),
                        live_readout_cal=spec.get("live_readout_cal"),
                        readout_mitigation=bool(spec.get("readout_mitigation", True)),
                        symmetry_verification=spec.get("symmetry_verification"),
                        target_shots=spec.get("target_shots"),
                        qwc_grouping=spec.get("qwc_grouping"),
                        enforce_power_gate=bool(spec.get("enforce_power_gate", True)),
                        ansatz_family=spec.get("ansatz_family"),
                        sqd_batches=int(spec.get("sqd_batches") or 4),
                        sqd_max_subspace_dim=int(spec.get("sqd_max_subspace_dim") or 256),
                        sqd_iterations=int(spec.get("sqd_iterations") or 5),

                        sqd_integrals=spec.get("sqd_integrals"),
                        sqd_basis=str(spec.get("basis") or "sto-3g"),
                        sqd_charge=int(spec.get("charge") or 0),
                        sqd_spin=int(spec.get("spin") or 0),
                        sqd_atom=(str(spec.get("atom")).strip() if spec.get("atom") else None),
                    )
            elif kind in ("qaoa_hardware", "qaoa_hardware_loop"):
                from experiments import run_qaoa_hardware, run_qaoa_hardware_loop
                graph = spec.get("graph") or {
                    "nodes": spec.get("nodes", 0),
                    "edges": spec.get("edges", []),
                }
                if kind == "qaoa_hardware_loop" or bool(spec.get("loop")):
                    result = run_qaoa_hardware_loop(
                        nodes=int(graph.get("nodes", 0)),
                        edges=graph.get("edges") or [],
                        optimal_cut=float(spec.get("optimal_cut", 0)),
                        layers=int(spec.get("layers", 2)),
                        shots=int(spec.get("shots", 4096)),
                        seed=int(spec.get("seed", 7)),
                        max_iterations=int(spec.get("max_iterations", 8)),
                        backend=spec.get("requested_backend"),
                        linear=spec.get("linear"),
                    )
                else:
                    qaoa_kwargs = {}
                    if spec.get("cvar_alpha") is not None:
                        qaoa_kwargs["cvar_alpha"] = float(spec["cvar_alpha"])
                    if spec.get("live_readout_cal") is not None:
                        qaoa_kwargs["live_readout_cal"] = bool(spec["live_readout_cal"])
                    elif spec.get("readout_mitigation") is not None:
                        qaoa_kwargs["live_readout_cal"] = bool(spec["readout_mitigation"])
                    result = run_qaoa_hardware(
                        qasm=spec.get("qasm") or "",
                        optimal_cut=int(spec.get("optimal_cut", 0)),
                        nodes=int(graph.get("nodes", 0)),
                        edges=graph.get("edges") or [],
                        shots=int(spec.get("shots", 4096)),
                        seed=int(spec.get("seed", 7)),
                        energy_exact=float(spec.get("energy_exact", 0.0)),
                        backend=spec.get("requested_backend"),
                        **qaoa_kwargs,
                    )
            elif kind in ("qec_code_eval", "qec_distance"):
                import numpy as _np
                from kubona.qec import evaluate_bb_code, evaluate_css_code
                from kubona.qec.canon import bb_canonical_polynomials, canonical_fingerprint
                from kubona.qec.catalog import check_codetables_bound
                from kubona.qec.codes import (
                    build_bb_code,
                    build_color_code_666,
                    build_hgp_code,
                    build_lifted_product_code,
                    build_pbb_code,
                    build_rotated_surface_code,
                    build_weight5_bb_code,
                )
                from kubona.qec.distance import prove_distance_independent
                from kubona.qec.formal import export_drat_distance_certificate

                prove_dist = True if kind == "qec_distance" else bool(spec.get("prove_distance", True))
                time_limit_s = float(spec.get("time_limit_s", 20.0))
                bposd_trials = int(spec.get("bposd_trials", 32))
                check_catalog = bool(spec.get("check_catalog", True))
                family = str(spec.get("family") or "").strip().lower()
                hx_mat = None
                hz_mat = None

                if family == "pbb":
                    ell, m = int(spec.get("ell", 3)), int(spec.get("m", 3))
                    a_terms = [tuple(int(x) for x in pair) for pair in (spec.get("a_terms") or [[0, 0], [1, 0], [0, 1]])]
                    b_terms = [tuple(int(x) for x in pair) for pair in (spec.get("b_terms") or [[0, 0], [1, 1]])]
                    c_terms = [tuple(int(x) for x in pair) for pair in (spec.get("c_terms") or [[0, 0]])]
                    pbb = build_pbb_code(ell, m, a_terms, b_terms, c_terms)
                    result = {
                        "result_version": "experiment-result-v1",
                        "success": True,
                        "kind": kind,
                        "code_family": "pbb",
                        "code_name": str(spec.get("code_name") or f"PBB({ell},{m})"),
                        "n": int(pbb["n"]),
                        "k": int(pbb["k"]),
                        "d": None,
                        "d_kind": "upper_bound",
                        "is_css": bool(pbb["is_css"]),
                        "symplectic_valid": bool(pbb["symplectic_valid"]),
                        "canonical_hash": str(pbb.get("symplectic_fingerprint") or ""),
                        "code_canonical_hash": str(pbb.get("symplectic_fingerprint") or ""),
                        "measured": True,
                        "hardware": False,
                    }
                elif family == "weight5_bb":
                    ell, m = int(spec.get("ell", 3)), int(spec.get("m", 3))
                    a_terms = [tuple(int(x) for x in pair) for pair in (spec.get("a_terms") or [[0, 0], [1, 0], [0, 1]])]
                    b_terms = [tuple(int(x) for x in pair) for pair in (spec.get("b_terms") or [[0, 0], [1, 1]])]
                    hx_mat, hz_mat = build_weight5_bb_code(ell, m, a_terms, b_terms)
                    result = evaluate_css_code(
                        hx_mat, hz_mat,
                        name=str(spec.get("code_name") or f"W5-BB({ell},{m})"),
                        prove_distance=prove_dist,
                        time_limit_s=time_limit_s,
                        bposd_trials=bposd_trials,
                        check_catalog=check_catalog,
                    )
                    result["code_family"] = "weight5_bb"
                    result["bb_canonical"] = bb_canonical_polynomials(ell, m, a_terms, b_terms)
                elif family == "hgp":
                    h1 = _np.asarray(spec.get("h1") or [[1, 1, 0], [0, 1, 1]], dtype=_np.uint8)
                    h2 = _np.asarray(spec.get("h2") or [[1, 1, 0], [0, 1, 1]], dtype=_np.uint8)
                    hx_mat, hz_mat = build_hgp_code(h1, h2)
                    result = evaluate_css_code(
                        hx_mat, hz_mat,
                        name=str(spec.get("code_name") or f"HGP({hx_mat.shape[1]})"),
                        prove_distance=prove_dist,
                        time_limit_s=time_limit_s,
                        bposd_trials=bposd_trials,
                        check_catalog=check_catalog,
                    )
                    result["code_family"] = "hgp"
                elif family == "lifted_product":
                    lift = int(spec.get("lift_size", 3))
                    a_proto = spec.get("a_proto") or [[0, 1], [1, 2]]
                    b_proto = spec.get("b_proto") or [[0, 1], [2, 0]]
                    hx_mat, hz_mat = build_lifted_product_code(lift, a_proto, b_proto)
                    result = evaluate_css_code(
                        hx_mat, hz_mat,
                        name=str(spec.get("code_name") or f"LP(L={lift})"),
                        prove_distance=prove_dist,
                        time_limit_s=time_limit_s,
                        bposd_trials=bposd_trials,
                        check_catalog=check_catalog,
                    )
                    result["code_family"] = "lifted_product"
                elif family in ("surface", "rotated_surface"):
                    dist = int(spec.get("distance", 3))
                    hx_mat, hz_mat = build_rotated_surface_code(dist)
                    result = evaluate_css_code(
                        hx_mat, hz_mat,
                        name=str(spec.get("code_name") or f"surface_d{dist}"),
                        prove_distance=prove_dist,
                        time_limit_s=time_limit_s,
                        bposd_trials=bposd_trials,
                        check_catalog=check_catalog,
                    )
                    result["code_family"] = "rotated_surface"
                elif family in ("color", "color_666", "color_code_666"):
                    dist = int(spec.get("distance", 3))
                    hx_mat, hz_mat = build_color_code_666(dist)
                    result = evaluate_css_code(
                        hx_mat, hz_mat,
                        name=str(spec.get("code_name") or f"color_666_d{dist}"),
                        prove_distance=prove_dist,
                        time_limit_s=time_limit_s,
                        bposd_trials=bposd_trials,
                        check_catalog=check_catalog,
                    )
                    result["code_family"] = "color_code_666"
                elif "ell" in spec and "m" in spec:
                    ell, m = int(spec["ell"]), int(spec["m"])
                    a_terms = [tuple(int(x) for x in pair) for pair in (spec.get("a_terms") or [])]
                    b_terms = [tuple(int(x) for x in pair) for pair in (spec.get("b_terms") or [])]
                    hx_mat, hz_mat = build_bb_code(ell, m, a_terms, b_terms)
                    result = evaluate_bb_code(
                        ell,
                        m,
                        a_terms,
                        b_terms,
                        name=str(spec.get("code_name") or f"BB({ell},{m})"),
                        prove_distance=prove_dist,
                        time_limit_s=time_limit_s,
                        bposd_trials=bposd_trials,
                        check_catalog=check_catalog,
                    )
                    result["code_family"] = "bb"
                    result["bb_canonical"] = bb_canonical_polynomials(ell, m, a_terms, b_terms)
                elif "hx" in spec and "hz" in spec:
                    hx_mat = _np.asarray(spec["hx"], dtype=_np.uint8)
                    hz_mat = _np.asarray(spec["hz"], dtype=_np.uint8)
                    result = evaluate_css_code(
                        hx_mat,
                        hz_mat,
                        name=str(spec.get("code_name") or "custom_css"),
                        prove_distance=prove_dist,
                        time_limit_s=time_limit_s,
                        bposd_trials=bposd_trials,
                        check_catalog=check_catalog,
                    )
                    result["code_family"] = "custom_css"
                else:
                    raise ValueError(f"{kind} requires family, (ell, m, a_terms, b_terms), or (hx, hz)")

                if hx_mat is not None and hz_mat is not None:
                    result["code_canonical_hash"] = result.get("canonical_hash") or canonical_fingerprint(hx_mat, hz_mat)
                    if result.get("n") and result.get("k") and result.get("d"):
                        result["codetables_bound"] = check_codetables_bound(int(result["n"]), int(result["k"]), int(result["d"]))
                    if bool(spec.get("independent_crosscheck")) or (prove_dist and int(hx_mat.shape[1]) <= 24):
                        indep = prove_distance_independent(hx_mat, hz_mat, time_limit_s=min(5.0, time_limit_s))
                        result["independent_distance"] = indep
                    if bool(spec.get("export_drat")) and result.get("d") and result.get("d_kind") == "proved":
                        obligation = export_drat_distance_certificate(
                            hx_mat, hz_mat, int(result["d"]), claim_id=str(spec.get("code_name") or "")
                        )
                        result["drat_proof_obligation"] = obligation
                        result["proof_status"] = "obligation_only"
                        result["proof_verified"] = False
                        result["proof_sha256"] = None
                        result["proof_obligation_sha256"] = obligation.get("cnf_problem_sha256")
                        import shutil as _shutil
                        if _shutil.which("cadical") or _shutil.which("kissat"):
                            if _shutil.which("drat-trim"):
                                from kubona.qec.formal import run_distance_certificate
                                check = run_distance_certificate(
                                    obligation, timeout_seconds=max(5, min(30, int(time_limit_s)))
                                )
                                result["proof_verification"] = check
                                if check.get("ok") and check.get("proof_sha256"):
                                    result["proof_status"] = "verified_proof"
                                    result["proof_verified"] = True
                                    result["proof_sha256"] = check["proof_sha256"]
                                else:
                                    result["proof_status"] = "obligation_only"
                                    result["proof_verified"] = False
                result["code_n"] = int(result.get("n") or 0)
                if int(result.get("k") or 0) <= 0:
                    # NEW-P0-3: never present a k=0 degenerate stabilizer state as a valid error-correcting code.
                    result["degenerate"] = True
                    result["d"] = None
                    result["d_kind"] = "degenerate_k0"
                    result["measurement_status"] = "invalid"
                    result["scientific_outcome"] = "degenerate_k0"
                result["kind"] = kind
            elif kind == "qec_memory_sim":
                import numpy as _np
                from kubona.qec import (
                    build_bb_code,
                    build_css_memory_circuit,
                    build_surface_code_memory_circuit,
                    heron_calibration_noise,
                    load_heron_calibration_from_ledger,
                    si1000_noise,
                    simulate_memory_circuit,
                    uniform_depolarizing_noise,
                )
                from kubona.qec.canon import canonical_fingerprint
                from kubona.qec.circuits import biased_noise, build_bb_depth8_circuit
                from kubona.qec.codes import (
                    build_color_code_666,
                    build_hgp_code,
                    build_lifted_product_code,
                    build_rotated_surface_code,
                    build_weight5_bb_code,
                )

                noise_kind = str(spec.get("noise_model") or "si1000").lower()
                p_err = float(spec.get("physical_error_rate", spec.get("p_physical", 0.003)))
                if noise_kind == "heron_calibration":
                    cal_block = spec.get("calibration")
                    if not isinstance(cal_block, dict):
                        snap_id = str(spec.get("calibration_snapshot_id") or "").strip()
                        db_path = str(spec.get("ledger_db_path") or os.environ.get("KUBONA_DB_PATH") or "/home/kubona/.kubona/kubona.db")
                        cal_block = load_heron_calibration_from_ledger(snap_id, db_path)
                    nm = heron_calibration_noise(cal_block, cycle_us=float(spec.get("cycle_us", 1.0)))
                elif noise_kind == "uniform_depolarizing":
                    nm = uniform_depolarizing_noise(p_err)
                elif noise_kind in ("biased", "biased_noise"):
                    eta = float(spec.get("eta", 10.0))
                    nm = biased_noise(p_err, eta=eta)
                elif noise_kind in ("si1000", "si_1000", "sd6", "circuit_level", "phenomenological", "code_capacity"):
                    nm = si1000_noise(p_err)
                else:
                    raise ValueError(
                        f"unknown QEC noise_model {noise_kind!r}; expected one of "
                        "si1000, uniform_depolarizing, biased, heron_calibration, sd6, phenomenological, code_capacity"
                    )

                rounds = int(spec.get("rounds", 3))
                shots = int(spec.get("shots", 1000))
                seed = int(spec.get("seed", 7))
                decoder = str(spec.get("decoder") or "auto")
                basis = str(spec.get("basis") or "z").lower()
                schedule = str(spec.get("schedule") or "serial").lower()
                per_layer_idle = bool(spec.get("per_layer_idle", False))
                family = str(spec.get("family") or "").lower()
                resolved_family = family
                code_n = 0
                code_hash = ""
                schedule_id = "css_serial_v1"

                if family in ("surface", "rotated_surface"):
                    dist = int(spec.get("distance", 3))
                    circ, meta = build_surface_code_memory_circuit(dist, rounds=rounds, noise=nm)
                    code_name = str(spec.get("code_name") or f"surface_d{dist}")
                    hx_s, hz_s = build_rotated_surface_code(dist)
                    code_n = int(hx_s.shape[1])
                    resolved_family = "rotated_surface"
                    code_hash = canonical_fingerprint(hx_s, hz_s)
                    schedule_id = f"surface_d{dist}_memory"
                elif family in ("color", "color_666", "color_code_666"):
                    dist = int(spec.get("distance", 3))
                    hx, hz = build_color_code_666(dist)
                    code_n = int(hx.shape[1])
                    resolved_family = "color_code_666"
                    circ, meta = build_css_memory_circuit(hx, hz, rounds=rounds, noise=nm, basis=basis, per_layer_idle=per_layer_idle)
                    code_name = str(spec.get("code_name") or f"color_666_d{dist}")
                    code_hash = canonical_fingerprint(hx, hz)
                elif family == "hgp":
                    h1 = _np.asarray(spec.get("h1") or [[1, 1, 0], [0, 1, 1]], dtype=_np.uint8)
                    h2 = _np.asarray(spec.get("h2") or [[1, 1, 0], [0, 1, 1]], dtype=_np.uint8)
                    hx, hz = build_hgp_code(h1, h2)
                    code_n = int(hx.shape[1])
                    resolved_family = "hgp"
                    circ, meta = build_css_memory_circuit(hx, hz, rounds=rounds, noise=nm, basis=basis, per_layer_idle=per_layer_idle)
                    code_name = str(spec.get("code_name") or f"HGP({hx.shape[1]})")
                    code_hash = canonical_fingerprint(hx, hz)
                elif family == "lifted_product":
                    lift = int(spec.get("lift_size", 3))
                    a_proto = spec.get("a_proto") or [[0, 1], [1, 2]]
                    b_proto = spec.get("b_proto") or [[0, 1], [2, 0]]
                    hx, hz = build_lifted_product_code(lift, a_proto, b_proto)
                    code_n = int(hx.shape[1])
                    resolved_family = "lifted_product"
                    circ, meta = build_css_memory_circuit(hx, hz, rounds=rounds, noise=nm, basis=basis, per_layer_idle=per_layer_idle)
                    code_name = str(spec.get("code_name") or f"LP(L={lift})")
                    code_hash = canonical_fingerprint(hx, hz)
                elif family == "weight5_bb" or ("ell" in spec and "m" in spec):
                    ell, m = int(spec.get("ell", 3)), int(spec.get("m", 3))
                    default_a = [[0, 0], [1, 0], [0, 1]]
                    default_b = [[0, 0], [1, 1]] if family == "weight5_bb" else [[0, 0], [2, 0], [0, 2]]
                    a_terms = [tuple(int(x) for x in pair) for pair in (spec.get("a_terms") or default_a)]
                    b_terms = [tuple(int(x) for x in pair) for pair in (spec.get("b_terms") or default_b)]
                    hx, hz = build_weight5_bb_code(ell, m, a_terms, b_terms) if family == "weight5_bb" else build_bb_code(ell, m, a_terms, b_terms)
                    code_n = int(hx.shape[1])
                    resolved_family = "weight5_bb" if family == "weight5_bb" else "bb"
                    code_hash = canonical_fingerprint(hx, hz)
                    if schedule in ("interleaved", "interleaved_depth8", "depth8"):
                        circ, meta = build_bb_depth8_circuit(ell, m, a_terms, b_terms, rounds=rounds, noise=nm, basis=basis)
                        schedule_id = str(meta.get("schedule_id") or "bb_interleaved")
                    else:
                        circ, meta = build_css_memory_circuit(hx, hz, rounds=rounds, noise=nm, basis=basis, per_layer_idle=per_layer_idle)
                    code_name = str(spec.get("code_name") or f"{'W5-' if family == 'weight5_bb' else ''}BB({ell},{m})")
                elif "hx" in spec and "hz" in spec:
                    hx = _np.asarray(spec["hx"], dtype=_np.uint8)
                    hz = _np.asarray(spec["hz"], dtype=_np.uint8)
                    code_n = int(hx.shape[1])
                    resolved_family = family or "custom_css"
                    circ, meta = build_css_memory_circuit(hx, hz, rounds=rounds, noise=nm, basis=basis, per_layer_idle=per_layer_idle)
                    code_name = str(spec.get("code_name") or "custom_css")
                    code_hash = canonical_fingerprint(hx, hz)
                else:
                    raise ValueError("qec_memory_sim requires family, (ell,m,a_terms,b_terms), or (hx,hz)")
                result = simulate_memory_circuit(
                    circ,
                    shots=shots,
                    rounds=rounds,
                    num_logicals=int(meta["k"]),
                    decoder=decoder,
                    seed=seed,
                    code_name=code_name,
                    noise_meta=meta["noise"],
                    basis=basis,
                )
                result["code_canonical_hash"] = code_hash
                result["code_family"] = resolved_family
                result["n"] = code_n
                result["code_n"] = code_n
                result["circuit_qubits"] = int(circ.num_qubits)
                result["schedule_id"] = schedule_id
                result["basis"] = basis
                result["p_physical"] = p_err
                if int(meta.get("k", 0)) <= 0:
                    result["degenerate"] = True
                    result["scientific_outcome"] = "degenerate_k0"
            elif kind == "qec_campaign_b":
                from kubona.qec.campaigns import run_campaign_b_weight5_schedule_search

                ell = int(spec.get("ell", 3))
                m = int(spec.get("m", 3))
                a_terms = [tuple(int(x) for x in pair) for pair in (spec.get("a_terms") or [[0, 0], [1, 0], [0, 1]])]
                b_terms = [tuple(int(x) for x in pair) for pair in (spec.get("b_terms") or [[0, 0], [1, 1]])]
                camp_b_p = float(spec.get("physical_error_rate", spec.get("p_physical", 0.005)))
                out = run_campaign_b_weight5_schedule_search(
                    ell=ell,
                    m=m,
                    a_terms=a_terms,
                    b_terms=b_terms,
                    p=camp_b_p,
                    rounds=int(spec.get("rounds", 2)),
                    shots=int(spec.get("shots", 500)),
                    decoder=str(spec.get("decoder") or "bplsd"),
                    seed=int(spec.get("seed", 7)),
                )
                best_res = out["interleaved_result"] if out["best_schedule"] != "css_serial_v1" else out["serial_result"]
                result = {
                    "result_version": "experiment-result-v1",
                    "success": True,
                    "kind": "qec_campaign_b",
                    "code_family": "weight5_bb",
                    "code_name": str(spec.get("code_name") or f"W5-BB({ell},{m})"),
                    "code_canonical_hash": out["code_canonical_hash"],
                    "n": out["n"],
                    "k": out["k"],
                    "best_schedule": out["best_schedule"],
                    "schedule_id": out["best_schedule"],
                    "ler": best_res["ler"],
                    "ci_low": best_res["ci_low"],
                    "ci_high": best_res["ci_high"],
                    "ci_level": best_res.get("ci_level", 0.95),
                    "ci99_low": best_res["ci99_low"],
                    "ci99_high": best_res["ci99_high"],
                    "shots": best_res["shots"],
                    "errors": best_res["errors"],
                    "decoder": best_res["decoder"],
                    "noise_model": str(spec.get("noise_model") or "si1000"),
                    "rounds": int(spec.get("rounds", 2)),
                    "p_physical": camp_b_p,
                    "seed": int(spec.get("seed", 7)),
                    "dem_proximity_serial": out["dem_proximity_serial"],
                    "dem_proximity_interleaved": out["dem_proximity_interleaved"],
                    "serial_result": out["serial_result"],
                    "interleaved_result": out["interleaved_result"],
                    "runtime_s": out["runtime_s"],
                    "measured": True,
                    "hardware": False,
                }
            elif kind == "qec_campaign_a":
                from kubona.qec.campaigns import run_campaign_a_joint_code_schedule_search

                max_weight = int(spec.get("max_weight", 5))
                weight_b = int(spec.get("weight_b", 2))
                weight_a = int(spec.get("weight_a", max(1, max_weight - weight_b)))
                num_islands = int(spec.get("num_islands", spec.get("population", 2)))
                generations = int(spec.get("generations", 2))
                out = run_campaign_a_joint_code_schedule_search(
                    ell=int(spec.get("ell", 3)),
                    m=int(spec.get("m", 3)),
                    weight_a=weight_a,
                    weight_b=weight_b,
                    generations=min(4, max(1, generations)),
                    num_islands=min(4, max(1, num_islands)),
                    p=float(spec.get("physical_error_rate", 0.005)),
                    rounds=int(spec.get("rounds", 2)),
                    shots=int(spec.get("shots", 300)),
                    seed=int(spec.get("seed", 7)),
                )
                prom = out.get("promoted") or {}
                n_val = int(prom.get("n") or 0)
                k_val = int(prom.get("k") or 0)
                d_val = prom.get("d_exact")
                valid = bool(prom) and n_val > 0 and k_val > 0 and d_val is not None
                result = {
                    "result_version": "experiment-result-v1",
                    "success": valid,
                    "kind": "qec_campaign_a",
                    "code_family": "weight5_bb_evolve",
                    "code_name": f"OpenEvolve-W5-BB({spec.get('ell', 3)},{spec.get('m', 3)})",
                    "code_canonical_hash": str(prom.get("program_hash") or f"campA_{spec.get('ell', 3)}_{spec.get('m', 3)}"),
                    "n": n_val,
                    "k": k_val,
                    "d": d_val,
                    "d_kind": str(prom.get("d_kind") or "upper_bound"),
                    "evaluations": out["evaluations"],
                    "archive_size": out["archive_size"],
                    "promoted": prom,
                    "generations": min(4, max(1, generations)),
                    "num_islands": min(4, max(1, num_islands)),
                    "weight_a": weight_a,
                    "weight_b": weight_b,
                    "degenerate": not valid,
                    "measurement_status": "valid" if valid else "invalid",
                    "scientific_outcome": "not-assessed" if valid else "degenerate_k0",
                    "seed": int(spec.get("seed", 7)),
                    "runtime_s": out["runtime_s"],
                    "measured": True,
                    "hardware": False,
                }
            elif kind == "qec_magic_state_search":
                from kubona.qec.magic_state import (
                    reed_muller_15_1_3_factory,
                    search_magic_state_parity_matrix,
                )

                req_code = str(spec.get("code_name") or "").strip().lower()
                if req_code in ("reed_muller_15_1_3", "rm_15_1_3", "15_1_3", "15-to-1"):
                    ms = reed_muller_15_1_3_factory()
                    result = {
                        "result_version": "experiment-result-v1",
                        "success": True,
                        "kind": "qec_magic_state_search",
                        "code_family": "reed_muller_magic_state",
                        "code_name": ms["code_name"],
                        "backend": "Exact Stabilizer Verifier",
                        "n": ms["n"],
                        "code_n": ms["n"],
                        "k": ms["k"],
                        "r": ms["r"],
                        "d": ms["d_lower_bound"],
                        "d_kind": "proved" if ms["verified"] else "lower_bound_classical",
                        "d_lower_bound": ms["d_lower_bound"],
                        "d_x": ms["d_x"],
                        "d_z": ms["d_z"],
                        "css_orthogonal": ms["css_orthogonal"],
                        "triorthogonal": bool(ms.get("triorthogonal", False)),
                        "triorthogonality": ms.get("triorthogonality"),
                        "gamma": ms["gamma"],
                        "verified": ms["verified"],
                        "scientific_outcome": "supports" if ms["verified"] else "inconclusive",
                        "seed": int(spec.get("seed", 7)),
                        "measured": True,
                        "hardware": False,
                    }
                else:
                    ms = search_magic_state_parity_matrix(
                        n=int(spec.get("n", 15)),
                        r=int(spec.get("r", 4)),
                        seed=int(spec.get("seed", 7)),
                    )
                    result = {
                        "result_version": "experiment-result-v1",
                        "success": True,
                        "kind": "qec_magic_state_search",
                        "code_family": "magic_state_factory",
                        "code_name": f"MagicState[[{ms['n']},{ms['k']},>={ms['d_lower_bound']}]]",
                        "backend": "Exact Stabilizer Verifier",
                        "n": ms["n"],
                        "code_n": ms["n"],
                        "k": ms["k"],
                        "r": ms["r"],
                        "d": ms["d_lower_bound"] if ms["verified"] else None,
                        "d_kind": "proved" if ms["verified"] else "lower_bound_classical",
                        "d_lower_bound": ms["d_lower_bound"],
                        "classical_distance_ge_3": bool(ms.get("classical_distance_ge_3", False)),
                        "triorthogonal": bool(ms.get("triorthogonal", False)),
                        "triorthogonality": ms.get("triorthogonality"),
                        "gamma": ms["gamma"],
                        "verified": ms["verified"],
                        "scientific_outcome": "supports" if ms["verified"] else "inconclusive",
                        "note": str(ms.get("note") or ""),
                        "seed": int(spec.get("seed", 7)),
                        "measured": True,
                        "hardware": False,
                    }
            elif kind == "pra_worker":
                worker_kind = str(spec.get("worker_kind") or "").strip().lower()
                payload = spec.get("payload") if isinstance(spec.get("payload"), dict) else {}
                if worker_kind == "qec_lab":
                    from kubona.research.qec_lab import run_decoder_lab
                    raw_dists = payload.get("distances")
                    if not raw_dists and payload.get("distance") is not None:
                        raw_dists = [int(payload["distance"])]
                    phys_err = payload.get("physical_error")
                    if phys_err is None:
                        phys_err = payload.get("p", 0.001)
                    result = run_decoder_lab(
                        distances=[int(d) for d in (raw_dists or [3, 5])],
                        rounds=int(payload.get("rounds", 3)),
                        shots=int(payload.get("shots", 100)),
                        physical_error=float(phys_err),
                        seed=int(payload.get("seed", 7)),
                        decoder=str(payload.get("decoder") or "pymatching"),
                    )
                elif worker_kind == "barren_plateau":
                    from kubona.research.barren_plateau import gradient_variance
                    depth_val = payload.get("depth")
                    if depth_val is None:
                        depth_val = payload.get("layers", 3)
                    result = gradient_variance(
                        n_qubits=int(payload.get("n_qubits", 4)),
                        depth=int(depth_val),
                        samples=int(payload.get("samples", 24)),
                        seed=int(payload.get("seed", 7)),
                        qasm=payload.get("qasm"),
                        pauli=payload.get("pauli"),
                    )
                elif worker_kind == "symbolic_regression":
                    import numpy as _np
                    from kubona.research.symbolic_regression import discover_law
                    result = discover_law(
                        _np.asarray(payload.get("x") or [], dtype=float),
                        _np.asarray(payload.get("y") or [], dtype=float),
                        max_terms=int(payload.get("max_terms", 4)),
                        threshold=float(payload.get("threshold", 0.05)),
                        holdout=float(payload.get("holdout", 0.25)),
                    )
                elif worker_kind == "mlip":
                    from kubona.research.gnn_mlip import anchor_screen_graphs, screen_graphs
                    mlip_kwargs = dict(
                        train_graphs=list(payload.get("train_graphs") or []),
                        train_energies=[float(v) for v in (payload.get("train_energies") or [])],
                        candidates=list(payload.get("candidates") or []),
                        top_k=int(payload.get("top_k", 5)),
                        hidden=int(payload.get("hidden", 16)),
                    )
                    if bool(payload.get("anchor")):
                        # WIK-02 / PRA-21: anchor the top-K against real reference
                        # energies (table, callable, or the PySCF HF rail).
                        mlip_kwargs["basis"] = str(payload.get("basis") or "sto-3g")
                        if isinstance(payload.get("reference_energies"), list):
                            mlip_kwargs["reference_energies"] = payload["reference_energies"]
                        result = anchor_screen_graphs(**mlip_kwargs)
                    else:
                        result = screen_graphs(**mlip_kwargs)
                elif worker_kind == "benchmark_eval":
                    from kubona.research.benchmark_eval import generate_tasks
                    tasks = generate_tasks(
                        seed=int(payload.get("seed", 7)),
                        n=int(payload.get("n", 5)),
                        domain=str(payload.get("domain") or "quantum"),
                    )
                    result = {"schema_version": 1, "kind": "dynamic_benchmark_tasks", "tasks": tasks, "measured": False}
                elif worker_kind == "lacuna":
                    # The sidecar client is the only reviewed Lacuna path: it
                    # redacts the query, refuses under air-gap, and carries the
                    # cache/circuit breaker. `kubona.research.literature_kg`
                    # never existed, so this worker failed at import.
                    import os as _os
                    from kubona.research.lacuna import DEFAULT_ENDPOINT, LacunaClient, LacunaRefused

                    endpoint = _os.environ.get("KUBONA_LACUNA_ENDPOINT") or DEFAULT_ENDPOINT
                    client = LacunaClient(endpoint=endpoint)
                    try:
                        result = client.search(
                            str(payload.get("query") or ""),
                            search_type=str(payload.get("search_type") or "paper"),
                            limit=int(payload.get("limit", 5)),
                        )
                    except LacunaRefused as exc:
                        result = {
                            "success": False,
                            "refused": True,
                            "measured": False,
                            "error": str(exc),
                            "reason": str(exc),
                            "endpoint": endpoint,
                        }
                    finally:
                        client.close()
                elif worker_kind == "coset_ensemble":
                    from kubona.research.qec_lab import run_coset_ensemble_benchmark
                    result = run_coset_ensemble_benchmark(
                        distance=int(payload.get("distance", 3)),
                        rounds=int(payload.get("rounds", 3)),
                        shots=int(payload.get("shots", 100)),
                        physical_error=float(payload.get("physical_error", payload.get("p", 0.003))),
                        seed=int(payload.get("seed", 7)),
                    )
                elif worker_kind == "mission_blame":
                    from kubona.mission.blame import classify_failure
                    raw_exit = payload.get("exit_code")
                    verdict = classify_failure(
                        reason=str(payload.get("reason") or ""),
                        completed_cleanly=bool(payload.get("completed_cleanly", False)),
                        exit_code=int(raw_exit) if raw_exit is not None else None,
                    )
                    result = {
                        "layer": verdict.layer,
                        "action": verdict.action,
                        "confidence": verdict.confidence,
                        "matched_rule": verdict.matched_rule,
                        "should_mutate_code": verdict.should_mutate_code,
                        "should_retry_identical": verdict.should_retry_identical,
                    }
                elif worker_kind == "circuit_prover":
                    from kubona.mission.math_service import audit_formalization
                    verdict = audit_formalization(
                        informal=str(payload.get("informal") or ""),
                        lean_source=str(payload.get("lean_source") or ""),
                    )
                    result = {
                        "pass_audit": verdict.pass_audit,
                        "reasons": verdict.reasons,
                        "conditions": verdict.conditions,
                        "counterexample_checked": verdict.counterexample_checked,
                    }
                elif worker_kind == "cut_gnn_qem":
                    import numpy as _np
                    from kubona.mitigation.cut_gnn_qem import DriftRobustCutGNNMitigator, SubcircuitSample
                    raw_train = list(payload.get("train_samples") or [])
                    raw_eval = list(payload.get("eval_samples") or [])
                    mit = DriftRobustCutGNNMitigator(
                        hidden_dim=int(payload.get("hidden_dim", 8)),
                        seed=int(payload.get("seed", 42)),
                    )
                    train_objs = [
                        SubcircuitSample(
                            node_features=_np.asarray(s["node_features"], dtype=float),
                            adjacency=_np.asarray(s["adjacency"], dtype=float),
                            noisy_expectation=float(s["noisy_expectation"]),
                            ideal_expectation=float(s["ideal_expectation"]),
                        )
                        for s in raw_train
                    ]
                    fit_metrics = mit.fit(
                        train_objs,
                        drift_eps=float(payload.get("drift_eps", 0.05)),
                        l2_reg=float(payload.get("l2_reg", 1e-2)),
                    )
                    preds = [
                        float(mit.predict(
                            SubcircuitSample(
                                node_features=_np.asarray(s["node_features"], dtype=float),
                                adjacency=_np.asarray(s["adjacency"], dtype=float),
                                noisy_expectation=float(s["noisy_expectation"]),
                            )
                        ))
                        for s in raw_eval
                    ]
                    result = {"fit": fit_metrics, "predictions": preds, "measured": False}
                elif worker_kind == "mcweeny_purify":
                    import numpy as _np
                    from kubona.mitigation.rdm_purification import mcweeny_purify_1rdm, purify_2rdm_n_representable
                    mode = str(payload.get("mode") or "1rdm").strip().lower()
                    if mode == "2rdm":
                        d2 = _np.asarray(payload.get("rdm2") or [], dtype=float)
                        raw_out = purify_2rdm_n_representable(
                            d2,
                            n_spin_orbitals=int(payload.get("n_spin_orbitals", 4)),
                            n_electrons=int(payload.get("n_electrons", 2)),
                            max_iter=int(payload.get("max_iter", 80)),
                        )
                        purified = _np.asarray(raw_out.pop("purified_2rdm")).tolist()
                        contracted = _np.asarray(raw_out.pop("contracted_1rdm")).tolist()
                        result = {
                            "mode": "2rdm",
                            "purified": purified,
                            "contracted_1rdm": contracted,
                            "diagnostics": raw_out,
                        }
                    else:
                        d1 = _np.asarray(payload.get("rdm1") or [], dtype=float)
                        raw_out = mcweeny_purify_1rdm(
                            d1,
                            n_electrons=int(payload.get("n_electrons", max(1, round(float(_np.trace(d1)))))),
                            max_iter=int(payload.get("max_iter", 25)),
                        )
                        purified = _np.asarray(raw_out.pop("purified_rdm1")).tolist()
                        result = {"mode": "1rdm", "purified": purified, "diagnostics": raw_out}
                elif worker_kind == "alien_sampler":
                    from kubona.sampler.sampler import sample_alien_hypotheses
                    result = sample_alien_hypotheses(
                        records=list(payload.get("records") or []),
                        tenant_id=str(payload.get("tenant_id") or "default"),
                        k=int(payload.get("k", 5)),
                        beta=float(payload.get("beta", 1.5)),
                        budget_usd=float(payload.get("budget_usd", 0.0)),
                        max_qubits=int(payload.get("max_qubits", 16)),
                        focus_atom_ids=list(payload.get("focus_atom_ids") or []),
                    )
                elif worker_kind == "lean_verify_proof":
                    from kubona.mission.lean_prover import LeanProverService, export_comparator_bundle
                    # NEW-P0-2: Never accept caller-supplied Docker image or
                    # use_docker=False host execution overrides from API payloads.
                    svc = LeanProverService(use_docker=True)
                    src = str(payload.get("lean_source") or "")
                    v = svc.verify_proof(src, allow_sorry=bool(payload.get("allow_sorry", False)))
                    thm = str(payload.get("theorem_name") or "").strip()
                    if thm:
                        v["comparator_bundle"] = export_comparator_bundle(thm, src)
                    result = v
                elif worker_kind == "lean_sorry2lemma":
                    from kubona.mission.lean_prover import sorry2lemma
                    result = sorry2lemma(str(payload.get("lean_source") or ""))
                elif worker_kind == "lean_merge":
                    from kubona.mission.lean_prover import merge_proofs
                    merged = merge_proofs(
                        str(payload.get("skeleton") or ""),
                        dict(payload.get("lemma_proofs") or {}),
                    )
                    result = {"merged_source": merged}
                elif worker_kind == "lean_premise_search":
                    from kubona.mission.lean_prover import PremiseGraphIndex
                    idx = PremiseGraphIndex.from_kubona_library()
                    if len(idx.nodes) == 0:
                        result = {
                            "ok": False,
                            "success": False,
                            "error": "premise_index_unavailable",
                            "index_path": str(getattr(idx, "source_path", "")),
                            "goal": str(payload.get("goal") or ""),
                            "premises": [],
                        }
                    else:
                        result = {
                            "ok": True,
                            "goal": str(payload.get("goal") or ""),
                            "index_nodes": len(idx.nodes),
                            "premises": idx.retrieve(
                                str(payload.get("goal") or ""),
                                top_k=int(payload.get("top_k", 5)),
                            ),
                        }
                elif worker_kind == "lean_audit_deep":
                    from kubona.mission.lean_prover import audit_formalization_deep
                    result = audit_formalization_deep(
                        informal=str(payload.get("informal") or ""),
                        lean_source=str(payload.get("lean_source") or ""),
                    )
                else:
                    raise ValueError(f"unknown pra_worker kind {worker_kind!r}")
                if isinstance(result, dict):
                    result.setdefault("success", True)
            elif kind == "mission_step":
                import hashlib
                from kubona.mission.blame import classify_failure

                domain = str(spec.get("domain") or "experiment").strip().lower()
                objective = str(spec.get("objective") or "").strip()
                step_index = int(spec.get("step_index", 1))
                payload = spec.get("payload") if isinstance(spec.get("payload"), dict) else {}
                fail_reason = str(payload.get("simulate_failure") or "").strip()
                if fail_reason and os.getenv("KUBONA_ALLOW_SIMULATE_FAILURE", "0") == "1":
                    verdict = classify_failure(
                        reason=fail_reason,
                        completed_cleanly=bool(payload.get("completed_cleanly", False)),
                    )
                    result = {
                        "success": True,
                        "status": "failed",
                        "summary": f"{domain} step #{step_index} failed ({verdict.layer})",
                        "reason": fail_reason,
                        "blame": {
                            "layer": verdict.layer,
                            "action": verdict.action,
                            "confidence": verdict.confidence,
                            "matched_rule": verdict.matched_rule,
                            "should_mutate_code": verdict.should_mutate_code,
                            "should_retry_identical": verdict.should_retry_identical,
                        },
                        "folded_card": {
                            "folded": True,
                            "step_index": step_index,
                            "domain": domain,
                            "outcome": "failed",
                            "blame_layer": verdict.layer,
                            "repair_action": verdict.action,
                        },
                    }
                elif domain == "ml":
                    # RT-02: Fail closed honestly when no labeled dataset (>=4)
                    # or external ML training/eval adapter is configured.
                    records = payload.get("records") if isinstance(payload.get("records"), list) else []
                    if len(records) < 4:
                        reason = "no ML training/eval adapter configured (>=4 labeled dataset records required)"
                        result = {
                            "success": True,
                            "status": "blocked",
                            "summary": f"ml step #{step_index} blocked: {reason}",
                            "reason": reason,
                            "evidence": {"domain": "ml", "measured": False, "record_count": len(records), "evidence_mode": "in_process"},
                            "blame": {
                                "layer": "adapter_missing",
                                "action": "configure_ml_adapter",
                                "confidence": 1.0,
                                "should_mutate_code": False,
                                "should_retry_identical": False,
                            },
                            "folded_card": {
                                "folded": True,
                                "step_index": step_index,
                                "domain": "ml",
                                "outcome": "blocked",
                                "reason": reason,
                            },
                        }
                    else:
                        # The real ML rail: datasets.build_experiment_dataset ->
                        # predictors.train_advisory_predictor -> registry. The
                        # adapter previously imported a nonexistent
                        # `kubona.ml.dataset`/`kubona.ml.trainer` pair and
                        # called register() with the wrong signature, so a
                        # mission with enough records still failed at import.
                        from kubona.config import state_path
                        from kubona.ml.datasets import build_experiment_dataset
                        from kubona.ml.predictors import train_advisory_predictor
                        from kubona.ml.registry import ModelRegistry, PromotionRefusedError

                        tenant = str(spec.get("tenant_id") or "default")
                        task = str(payload.get("task") or "failure_probability").strip() or "failure_probability"
                        ds = build_experiment_dataset(records, tenant_id=tenant, task=task)
                        trained, metrics = train_advisory_predictor(ds)
                        reg = ModelRegistry(state_path("ml-registry"))
                        card = reg.register(
                            task=str(metrics.get("task") or task),
                            tenant_id=tenant,
                            dataset_id=ds.dataset_id,
                            dataset_sha256=ds.content_sha256,
                            weights=trained.to_weights_dict(),
                            brier_score=float(metrics["brier_score"]),
                            ece=float(metrics["ece"]),
                            accuracy=float(metrics["accuracy"]),
                            advisory_only=True,
                            notes="mission step (advisory only)",
                        )
                        promoted = False
                        promote_reason = ""
                        try:
                            card = reg.promote(str(card.task), card.model_id)
                            promoted = True
                        except PromotionRefusedError as exc:
                            promote_reason = str(exc)
                        result = {
                            "success": True,
                            "status": "completed",
                            "summary": (
                                f"Trained ML advisory model {card.model_id} "
                                f"(Brier={card.brier_score:.4f}, ECE={card.ece:.4f}, "
                                f"{'promoted' if promoted else 'registered, not promoted'})"
                            ),
                            "reason": promote_reason,
                            "evidence": {
                                "domain": "ml",
                                "measured": True,
                                "evidence_mode": "in_process",
                                "model_id": card.model_id,
                                "task": card.task,
                                "dataset_id": ds.dataset_id,
                                "dataset_sha256": ds.content_sha256,
                                "record_count": ds.record_count,
                                "brier_score": card.brier_score,
                                "ece": card.ece,
                                "accuracy": card.accuracy,
                                "advisory_only": True,
                                "promoted": promoted,
                                "promotion_reason": promote_reason,
                            },
                            "folded_card": {
                                "folded": True,
                                "step_index": step_index,
                                "domain": "ml",
                                "outcome": "completed",
                                "model_id": card.model_id,
                                "promoted": promoted,
                            },
                        }
                elif domain == "math":
                    lean_src = str(payload.get("lean_source") or "").strip()
                    if not lean_src:
                        reason = "math step requires payload.lean_source or configured Lean comparator"
                        result = {
                            "success": True,
                            "status": "blocked",
                            "summary": f"math step #{step_index} blocked: {reason}",
                            "reason": reason,
                            "evidence": {"domain": "math", "measured": False, "evidence_mode": "in_process"},
                            "blame": {
                                "layer": "environment_missing",
                                "action": "supply_lean_source",
                                "confidence": 1.0,
                                "should_mutate_code": False,
                                "should_retry_identical": False,
                            },
                            "folded_card": {
                                "folded": True,
                                "step_index": step_index,
                                "domain": "math",
                                "outcome": "blocked",
                                "reason": reason,
                            },
                        }
                    else:
                        from kubona.mission.lean_prover import LeanProverService, audit_formalization_deep

                        svc = LeanProverService(use_docker=True)
                        ver = svc.verify_proof(lean_src, allow_sorry=False)
                        audit = audit_formalization_deep(informal=objective, lean_source=lean_src)
                        proof_sha = hashlib.sha256(lean_src.encode("utf-8")).hexdigest()
                        ok_math = bool(ver.get("kernel_verified")) and bool(audit.get("pass_audit"))
                        st = "completed" if ok_math else "failed"
                        reason = "" if ok_math else (ver.get("errors") or "; ".join(audit.get("reasons") or []) or "Lean verification failed")
                        result = {
                            "success": True,
                            "status": st,
                            "summary": f"Lean kernel verification {'passed' if ok_math else 'failed'} ({len(ver.get('verified_theorems') or [])} theorem(s))",
                            "reason": reason,
                            "evidence": {
                                "domain": "math",
                                "measured": ok_math,
                                "proof_sha256": proof_sha,
                                "kernel_verified": bool(ver.get("kernel_verified")),
                                "verified_theorems": ver.get("verified_theorems") or [],
                                "axioms_by_theorem": ver.get("axioms_by_theorem") or {},
                                "audit_passed": bool(audit.get("pass_audit")),
                            },
                            "folded_card": {
                                "folded": True,
                                "step_index": step_index,
                                "domain": "math",
                                "outcome": st,
                                "proof_sha256": proof_sha[:12],
                            },
                        }
                elif domain == "advantage":
                    result = run_advantage_step(payload, step_index)
                elif domain == "qec":
                    # Real local Stim circuit-level QEC memory benchmark ($0.00 QPU spend)
                    from kubona.qec.circuits import build_surface_code_memory_circuit, uniform_depolarizing_noise
                    from kubona.qec.sim import simulate_memory_circuit

                    dist = max(3, int(payload.get("distance", 3)))
                    if dist % 2 == 0:
                        dist += 1
                    rounds = max(1, min(10, int(payload.get("rounds", 2))))
                    shots = max(128, min(4096, int(payload.get("shots", 500))))
                    p_err = float(payload.get("physical_error_rate", 0.003))
                    seed = int(payload.get("seed", 7))
                    circ, meta = build_surface_code_memory_circuit(
                        distance=dist,
                        rounds=rounds,
                        noise=uniform_depolarizing_noise(p_err),
                    )
                    sim = simulate_memory_circuit(
                        circ,
                        shots=shots,
                        decoder="pymatching",
                        seed=seed,
                        rounds=rounds,
                        code_name=f"rotated_surface_d{dist}",
                    )
                    ler_val = float(sim["ler"])
                    ci_lo = float(sim["ci_low"])
                    ci_hi = float(sim["ci_high"])
                    run_hash = hashlib.sha256(
                        f"qec:{dist}:{rounds}:{shots}:{p_err}:{seed}:{ler_val}".encode()
                    ).hexdigest()[:12]
                    run_id = f"qec_step_{run_hash}"
                    result = {
                        "success": True,
                        "status": "completed",
                        "summary": (
                            f"Measured rotated_surface d={dist} (r={rounds}, {shots} shots): "
                            f"LER={ler_val:.4f} [{ci_lo:.4f}, {ci_hi:.4f}]"
                        ),
                        "evidence": {
                            "domain": "qec",
                            "measured": True,
                            "evidence_mode": "in_process",
                            "run_id": run_id,
                            "code_family": "rotated_surface",
                            "n": dist * dist,
                            "k": 1,
                            "d": dist,
                            "circuit_qubits": int(circ.num_qubits),
                            "d_circ": int(sim.get("d_circ") or dist),
                            "ler": ler_val,
                            "ci_low": ci_lo,
                            "ci_high": ci_hi,
                            "shots": shots,
                            "decoder": "pymatching",
                            "backend": "stim",
                        },
                        "folded_card": {
                            "folded": True,
                            "step_index": step_index,
                            "domain": "qec",
                            "outcome": "completed",
                            "run_id": run_id,
                            "ler": round(ler_val, 5),
                        },
                    }
                else:
                    # Experiment domain: run the real local-simulator VQE that
                    # `kind == "vqe"` runs, anchored to the exact FCI value
                    # ($0.00 QPU spend). This adapter previously called
                    # `run_vqe_experiment`, which has never existed in
                    # experiments.py, so every experiment mission step failed
                    # with an ImportError. Keep the same validated entry point
                    # as the manual rail.
                    from experiments import run_vqe

                    backend_req = str(payload.get("backend") or "local_simulator").strip().lower()
                    if backend_req not in ("local_simulator", "local-simulator", "aer", "qiskit-aer-simulator"):
                        raise ValueError(
                            f"mission experiment step only runs the local simulator; refusing backend {backend_req!r}"
                        )
                    mol = str(payload.get("molecule") or "H2").strip().upper()
                    bond = float(payload.get("bond_distance", 0.735))
                    shots = max(256, min(8192, int(payload.get("shots", 2048))))
                    seed = int(payload.get("seed", 7))
                    layers = max(1, min(4, int(payload.get("layers", 2))))
                    max_iterations = max(1, min(120, int(payload.get("max_iterations", 40))))
                    vqe_res = run_vqe(
                        molecule=mol,
                        bond_distance=bond,
                        layers=layers,
                        shots=shots,
                        seed=seed,
                        max_iterations=max_iterations,
                        ansatz_family=str(payload.get("ansatz_family") or "hardware_efficient"),
                    )
                    if not vqe_res.get("success"):
                        raise RuntimeError(f"local VQE refused: {vqe_res.get('error') or 'unknown error'}")
                    res_sha = hashlib.sha256(
                        _json.dumps(vqe_res, sort_keys=True, default=str).encode()
                    ).hexdigest()
                    e_meas = float(vqe_res.get("energy_measured", vqe_res.get("energy")))
                    e_exact = float(vqe_res.get("fci_exact_energy", vqe_res.get("energy_exact")))
                    uncertainty = float(vqe_res.get("uncertainty") or 0.0)
                    delta_mha = abs(e_meas - e_exact) * 1000.0
                    claimable = bool(vqe_res.get("claimable"))
                    result = {
                        "success": True,
                        "status": "completed",
                        "summary": f"Measured {mol} VQE (R={bond:.3f} A, {shots} shots): E={e_meas:.6f} Ha vs exact {e_exact:.6f} Ha (|Δ|={delta_mha:.2f} mHa, claimable={claimable})",
                        "evidence": {
                            "domain": domain,
                            "measured": True,
                            "molecule": mol,
                            "bond_distance": bond,
                            "energy_ha": e_meas,
                            "exact_energy_ha": e_exact,
                            "uncertainty_ha": uncertainty,
                            "ci95_mha": vqe_res.get("ci95_mha"),
                            "delta_mha": round(delta_mha, 4),
                            "claimable": claimable,
                            "chemical_accuracy_limit_mha": 1.6,
                            "shots": shots,
                            "seed": seed,
                            "layers": vqe_res.get("layers", layers),
                            "ansatz_family": vqe_res.get("ansatz_family"),
                            "backend": str(vqe_res.get("backend") or "qiskit-aer-simulator"),
                            "hardware": False,
                            "result_sha256": res_sha,
                        },
                        "folded_card": {
                            "folded": True,
                            "step_index": step_index,
                            "domain": domain,
                            "outcome": "completed",
                            "result_sha256": res_sha[:12],
                            "delta_mha": round(delta_mha, 3),
                            "claimable": claimable,
                        },
                    }
            elif kind == "bio_align":
                from kubona.bioalign import run_bio_align
                result = run_bio_align(spec)
            else:
                return kubona_pb2.ExperimentResponse(
                    ok=False,
                    error_message=f"unknown experiment kind {kind!r}: use vqe, geometry_optimization, vqe_repeats, pes, qaoa, excited_state, reaction, spin_chain, thermodynamic_limit, lattice_dynamics, conjecture, spin_chain_hardware, vqe_hardware, vqe_hardware_loop, qaoa_hardware, qaoa_hardware_loop, qec_code_eval, qec_distance, qec_memory_sim, qec_campaign_a, qec_campaign_b, qec_magic_state_search, or bio_align",
                    result_json="")
        except Exception as e:
            from experiments import ExperimentCancelled
            if isinstance(e, ExperimentCancelled) or cancel_event.is_set():
                logger.info("RunExperiment cancelled cooperatively")
                if context is not None and hasattr(context, "abort"):
                    context.abort(grpc.StatusCode.CANCELLED, "experiment cancelled by caller")
                return kubona_pb2.ExperimentResponse(
                    ok=False, error_message="experiment cancelled by caller", result_json="")
            logger.exception("RunExperiment failed")
            return kubona_pb2.ExperimentResponse(
                ok=False, error_message=f"experiment failed: {e}", result_json="")
        finally:
            if _heavy_acquired:
                _HEAVY_COMPUTE_SEM.release()
            reset_vendor_pin(pin_token)
            try:
                trim_memory()
            except Exception:
                pass
        # D-09: stamp active live calibration metadata onto every hardware result
        # so provenance never carries null calibration fields after a fresh refresh.
        if kind in _HARDWARE_EXPERIMENT_KINDS and isinstance(result, dict):
            if result.get("calibration") is None or result.get("calibration_fresh") is None:
                try:
                    import datetime as _dt
                    import time as _time
                    from kubona.fidelity.accounting import (
                        DEFAULT_MAX_CALIBRATION_AGE_HOURS,
                        DEVICE_CATALOG,
                        PROVIDER_DEVICE_MAP,
                    )
                    req_backend = str(result.get("backend") or spec.get("requested_backend") or "").strip()
                    canon = PROVIDER_DEVICE_MAP.get("ibm-qiskit", "ibm_heron")
                    prof = DEVICE_CATALOG.get(req_backend) or DEVICE_CATALOG.get(canon)
                    if prof is not None:
                        age_h = max(0.0, (_time.time() - float(prof.last_calibrated_epoch)) / 3600.0)
                        fresh = age_h <= DEFAULT_MAX_CALIBRATION_AGE_HOURS
                        result["calibration"] = {
                            "device": prof.device_name,
                            "backend": req_backend or prof.device_name,
                            "qubits": prof.qubits,
                            "t1_us": prof.t1_us,
                            "t2_us": prof.t2_us,
                            "single_qubit_error": prof.single_qubit_error,
                            "two_qubit_error": prof.two_qubit_error,
                            "readout_error": prof.readout_error,
                            "source": prof.source,
                            "version": prof.version,
                            "calibrated_at": prof.calibrated_at,
                        }
                        result["calibration_fresh"] = fresh
                        result["calibration_age_hours"] = round(age_h, 4)
                        result["calibration_max_age_hours"] = DEFAULT_MAX_CALIBRATION_AGE_HOURS
                        result["calibration_checked_at"] = _dt.datetime.now(_dt.timezone.utc).isoformat()
                except Exception as cal_stamp_err:
                    logger.warning("calibration metadata stamp skipped: %s", cal_stamp_err)
            # N-07 / N-16: ensure requested_backend is recorded and per-point PES
            # entries inherit parent batch hardware_job_id & calibration metadata.
            if result.get("requested_backend") is None and spec.get("requested_backend"):
                result["requested_backend"] = str(spec.get("requested_backend"))
            if isinstance(result.get("points"), list):
                parent_hw_id = result.get("hardware_job_id")
                parent_cal_fresh = result.get("calibration_fresh")
                parent_cal_age = result.get("calibration_age_hours")
                parent_backend = result.get("backend")
                for pt in result["points"]:
                    if not isinstance(pt, dict):
                        continue
                    if pt.get("hardware_job_id") is None and parent_hw_id:
                        pt["hardware_job_id"] = parent_hw_id
                    if pt.get("calibration_fresh") is None and parent_cal_fresh is not None:
                        pt["calibration_fresh"] = parent_cal_fresh
                    if pt.get("calibration_age_hours") is None and parent_cal_age is not None:
                        pt["calibration_age_hours"] = parent_cal_age
                    if pt.get("backend") is None and parent_backend:
                        pt["backend"] = parent_backend
        result = _enrich_qec_result_contract(result, kind)
        return kubona_pb2.ExperimentResponse(
            ok=bool(result.get("success")),
            error_message=str(result.get("error") or result.get("error_message") or ""),
            result_json=_json.dumps(result),
        )

    @_trim_after_compute
    @_admit_compute
    def RunWorkflowStep(self, request, context):
        """Execute exactly one non-job workflow step for the Go orchestrator.

        The Go worker owns step sequencing, per-step budgets, retry policy, and
        compensation; this RPC never runs a whole workflow. Job steps are
        submitted through the Go jobs rail and do not use this handler.
        """
        import json as _json
        import uuid as _uuid

        from kubona.mcp.servers import execution as _exec
        from kubona.mcp.servers._mount import build_gateway
        from kubona.provenance import Ledger
        from kubona.workflows.engine import WorkflowEngine, parse_workflow

        try:
            label = (f"step:{getattr(request, 'tenant_id', '') or 'no-tenant'}:"
                     f"{getattr(request, 'session_id', '') or 'no-session'}")
            auth, refusal = _workflow_auth(label, tenant=getattr(request, "tenant_id", "") or "default")
            if auth is None:
                return kubona_pb2.WorkflowStepResponse(ok=False, error_message=refusal)
            if request.session_id and getattr(request, "session_verified", False):
                if not os.getenv("KUBONA_BRIDGE_TOKEN") and os.getenv("KUBONA_ENV") == "production":
                    return kubona_pb2.WorkflowStepResponse(
                        ok=False,
                        error_message="session_verified requires authenticated KUBONA_BRIDGE_TOKEN in production",
                    )
                from kubona.mcp.servers import cost as _cost
                raw_ceiling = getattr(request, "session_budget_ceiling_usd", 0.0)
                ceiling_usd = float(raw_ceiling) if raw_ceiling and raw_ceiling > 0 else _exec.IMPLICIT_SESSION_CEILING_USD
                spent_usd = max(0.0, float(getattr(request, "session_spent_usd", 0.0) or 0.0))
                owner = f"kubonad-bridge:{label}"
                for store in (_exec._sessions, _cost._sessions):
                    store.sync_external_session(
                        session_id=request.session_id,
                        owner=owner,
                        budget_ceiling_usd=ceiling_usd,
                        spent_usd=spent_usd,
                        tenant_id=getattr(request, "tenant_id", "") or "",
                        spend_prepaid=True,
                    )
            raw_step = _json.loads(request.step_json or "{}")
            if not isinstance(raw_step, dict) or not raw_step.get("id") or not raw_step.get("tool"):
                return kubona_pb2.WorkflowStepResponse(ok=False, error_message="step needs id and tool")
            step_id = str(raw_step["id"])
            wf = {
                "name": "step:" + step_id,
                "version": 1,
                "workflow_id": request.workflow_id or _uuid.uuid4().hex[:16],
                "steps": [raw_step],
            }
            parsed = parse_workflow(wf)
            inputs = _json.loads(request.inputs_json) if request.inputs_json else {}
            bridge_token = os.getenv("KUBONA_BRIDGE_TOKEN", "")
            token = request.token or bridge_token
            gw = build_gateway(require_auth=True, auth=auth)
            res = WorkflowEngine(gateway=gw, ledger=Ledger()).run(
                parsed, token=token, session_id=request.session_id or None,
                inputs=inputs, dry_run=False, force=True,
            )
            if not res.get("ok"):
                return kubona_pb2.WorkflowStepResponse(
                    ok=False, step_id=step_id,
                    error_message=str(res.get("error", "workflow step failed")),
                    step_records=list(res.get("step_records", [])),
                    spent_usd=float(res.get("spent_usd", 0.0)),
                )
            last = res.get("last_results") or {}
            result = last.get(step_id, {})
            return kubona_pb2.WorkflowStepResponse(
                ok=True, step_id=step_id,
                result_json=_json.dumps(result),
                spent_usd=float(res.get("spent_usd", 0.0)),
                step_records=list(res.get("step_records", [])),
            )
        except Exception as e:
            logger.exception("RunWorkflowStep failed")
            return kubona_pb2.WorkflowStepResponse(ok=False, error_message=f"workflow step failed: {e}")

    def WorkflowPlan(self, request, context):
        import json as _json

        from kubona.mcp.servers._mount import build_gateway
        from kubona.provenance import Ledger
        from kubona.workflows.engine import WorkflowEngine, parse_workflow

        logger.info("WorkflowPlan called for session %s", request.session_id)
        try:
            # Authenticated planning: no unauthenticated compute, even dry-run.
            # The plan never touches tools, but the transport bearer plus a
            # configured bridge token are still required to reach it.
            auth, refusal = _workflow_auth(
                f"plan:{getattr(request, 'session_id', '') or 'no-session'}")
            if auth is None:
                return kubona_pb2.WorkflowPlanResponse(
                    ok=False,
                    error_message=refusal,
                    workflow_id="",
                    planned_steps_json="",
                    unresolved_references=[],
                    compensations_planned_json="",
                )
            raw_wf = _json.loads(request.workflow_json)
            wf = parse_workflow(raw_wf)
            inputs = _json.loads(request.inputs_json) if request.inputs_json else {}
            gw = build_gateway(require_auth=True, auth=auth)
            ledger = Ledger()
            engine = WorkflowEngine(gateway=gw, ledger=ledger)
            from kubona.mcp.go_plane import internal_local_plane as _internal_local_plane
            with _internal_local_plane():
                res = engine.run(wf, token=os.getenv("KUBONA_BRIDGE_TOKEN", ""),
                                 session_id=request.session_id or None,
                                 inputs=inputs, dry_run=True, force=True)
            return kubona_pb2.WorkflowPlanResponse(
                ok=bool(res.get("ok", False)),
                error_message="",
                workflow_id=str(res.get("workflow_id", wf.workflow_id)),
                planned_steps_json=_json.dumps(res.get("steps", [])),
                unresolved_references=list(res.get("unresolved", [])),
                compensations_planned_json=_json.dumps(res.get("compensations_planned", [])),
            )
        except Exception as e:
            logger.exception("WorkflowPlan failed")
            return kubona_pb2.WorkflowPlanResponse(
                ok=False,
                error_message=f"workflow plan failed: {e}",
                workflow_id="",
                planned_steps_json="",
                unresolved_references=[],
                compensations_planned_json="",
            )

    @_trim_after_compute
    @_admit_compute
    def WorkflowRun(self, request, context):
        import json as _json

        from kubona.mcp.servers import execution as _exec
        from kubona.mcp.servers._mount import build_gateway
        from kubona.provenance import Ledger
        from kubona.workflows.engine import WorkflowEngine, parse_workflow

        logger.info("WorkflowRun called for session %s", request.session_id)
        try:
            label = (f"run:{getattr(request, 'tenant_id', '') or 'no-tenant'}:"
                     f"{getattr(request, 'session_id', '') or 'no-session'}")
            # Authenticate before mirroring any Go session state.
            auth, refusal = _workflow_auth(label, tenant=getattr(request, "tenant_id", "") or "default")
            if auth is None:
                return kubona_pb2.WorkflowRunResponse(
                    ok=False,
                    error_message=refusal,
                    workflow_id="",
                )
            if request.session_id and getattr(request, "session_verified", False):
                if not os.getenv("KUBONA_BRIDGE_TOKEN") and os.getenv("KUBONA_ENV") == "production":
                    return kubona_pb2.WorkflowRunResponse(
                        ok=False,
                        error_message="session_verified requires authenticated KUBONA_BRIDGE_TOKEN in production",
                        workflow_id="",
                    )
                from kubona.mcp.servers import cost as _cost
                raw_ceiling = getattr(request, "session_budget_ceiling_usd", 0.0)
                ceiling_usd = float(raw_ceiling) if raw_ceiling and raw_ceiling > 0 else _exec.IMPLICIT_SESSION_CEILING_USD
                spent_usd = max(0.0, float(getattr(request, "session_spent_usd", 0.0) or 0.0))
                # The workflow gateway authenticates as kubonad-bridge:<label>;
                # the mirrored session must be owned by that principal or
                # submit_job refuses it as an unknown session. Mark it
                # Go-prepaid so the Python rail never double-charges it.
                owner = f"kubonad-bridge:{label}"
                for store in (_exec._sessions, _cost._sessions):
                    store.sync_external_session(
                        session_id=request.session_id,
                        owner=owner,
                        budget_ceiling_usd=ceiling_usd,
                        spent_usd=spent_usd,
                        tenant_id=getattr(request, "tenant_id", "") or "",
                        spend_prepaid=True,
                    )

            raw_wf = _json.loads(request.workflow_json)
            wf = parse_workflow(raw_wf)
            inputs = _json.loads(request.inputs_json) if request.inputs_json else {}
            bridge_token = os.getenv("KUBONA_BRIDGE_TOKEN", "")
            token = request.token or bridge_token
            gw = build_gateway(require_auth=True, auth=auth)
            ledger = Ledger()
            engine = WorkflowEngine(gateway=gw, ledger=ledger)
            from kubona.mcp.go_plane import internal_local_plane as _internal_local_plane
            with _internal_local_plane():
                res = engine.run(wf, token=token, session_id=request.session_id or None,
                                 inputs=inputs, dry_run=False, force=bool(request.force))
            if not res.get("ok"):
                return kubona_pb2.WorkflowRunResponse(
                    ok=False,
                    error_message=str(res.get("error", "workflow execution failed")),
                    workflow_id=str(res.get("workflow_id", wf.workflow_id)),
                    steps_completed=0,
                    step_records=list(res.get("step_records", [])),
                    last_results_json=_json.dumps(res.get("last_results", {})),
                    spent_usd=float(res.get("spent_usd", 0.0)),
                    compensations_json=_json.dumps(res.get("compensations", [])),
                )
            return kubona_pb2.WorkflowRunResponse(
                ok=True,
                error_message="",
                workflow_id=str(res.get("workflow_id", wf.workflow_id)),
                steps_completed=int(res.get("steps", 0)),
                step_records=list(res.get("step_records", [])),
                last_results_json=_json.dumps(res.get("last_results", {})),
                spent_usd=float(res.get("spent_usd", 0.0)),
                compensations_json=_json.dumps(res.get("compensations", [])),
            )
        except Exception as e:
            logger.exception("WorkflowRun failed")
            return kubona_pb2.WorkflowRunResponse(
                ok=False,
                error_message=f"workflow run failed: {e}",
                workflow_id="",
                steps_completed=0,
                step_records=[],
                last_results_json="",
                spent_usd=0.0,
                compensations_json="",
            )


def _bridge_rss_bytes() -> int:
    try:
        fields = Path("/proc/self/statm").read_text().split()
        return int(fields[1]) * os.sysconf("SC_PAGE_SIZE")
    except (OSError, ValueError, IndexError):
        pass
    try:
        import resource
        import sys as _sys
        rss = int(resource.getrusage(resource.RUSAGE_SELF).ru_maxrss)
        # ru_maxrss is bytes on Darwin, KiB on Linux.
        return rss if _sys.platform == "darwin" else rss * 1024
    except Exception:
        return 0


def start_rss_reporter(interval: float = 15.0) -> None:
    """Publish the bridge RSS for the Go /metrics gauge (no proto field)."""
    import json as _json
    import threading

    state = Path(os.environ.get("KUBONA_STATE_DIR", str(Path.home() / ".kubona")))
    try:
        state.mkdir(parents=True, exist_ok=True)
    except OSError:
        return
    target = state / "bridge-rss.json"

    def loop() -> None:
        while True:
            rss = _bridge_rss_bytes()
            if rss > 0:
                tmp = target.with_suffix(".tmp")
                try:
                    tmp.write_text(_json.dumps({"rss_bytes": rss, "at": time.time()}))
                    os.replace(tmp, target)
                except OSError:
                    pass
            time.sleep(interval)

    threading.Thread(target=loop, name="bridge-rss", daemon=True).start()


def serve(port: int = 50051, socket_path: str | None = None,
          bind: str | None = None, token: str | None = None):
    start_rss_reporter()
    bind = bind if bind is not None else os.getenv("KUBONA_BRIDGE_BIND", "127.0.0.1")
    token = token if token is not None else os.getenv("KUBONA_BRIDGE_TOKEN", "")
    sock = socket_path or os.getenv("KUBONA_BRIDGE_SOCKET")

    if os.getenv("KUBONA_ENV") == "production" and not token:
        raise SystemExit(
            "refusing bridge start in KUBONA_ENV=production without KUBONA_BRIDGE_TOKEN: "
            "bridge auth and session-assertion HMAC require KUBONA_BRIDGE_TOKEN even over UDS"
        )

    if not token and not sock and bind not in ("127.0.0.1", "localhost", "::1"):
        raise SystemExit(
            "refusing non-loopback bridge without KUBONA_BRIDGE_TOKEN: "
            "set the token (compose does) or bind 127.0.0.1"
        )

    # P0 confinement: in production a TCP bridge is refused outright — the
    # only production transport is UDS-exclusive (both ends already support
    # it: the socket branch below and kubonad's KUBONA_BRIDGE_SOCKET dial).
    # Loopback TCP + token remains allowed for dev/CI.
    if os.getenv("KUBONA_ENV") == "production" and not sock and port > 0:
        raise SystemExit(
            "refusing TCP bridge in KUBONA_ENV=production: use UDS-exclusive "
            "mode (KUBONA_BRIDGE_SOCKET) — loopback+token is dev/CI only"
        )

    interceptors = [_AuthInterceptor(token)] if token else []
    max_msg_bytes = 64 * 1024 * 1024  # covers 32 MiB manuscript artifact cap + overhead
    max_workers = max(8, int(os.getenv("KUBONA_BRIDGE_MAX_WORKERS", "16")))
    server = grpc.server(
        futures.ThreadPoolExecutor(max_workers=max_workers),
        interceptors=interceptors,
        options=[
            ("grpc.max_send_message_length", max_msg_bytes),
            ("grpc.max_receive_message_length", max_msg_bytes),
        ],
    )
    kubona_pb2_grpc.add_QuantumBridgeServiceServicer_to_server(QuantumBridgeServicer(), server)

    if sock:
        if sock.startswith("unix://"):
            sock = sock[7:]
        sock_dir = os.path.dirname(os.path.abspath(sock))
        if sock_dir:
            os.makedirs(sock_dir, exist_ok=True, mode=0o700)
        if os.path.exists(sock):
            try:
                os.unlink(sock)
            except OSError:
                pass
        # UDS mode is exclusive: do not also open a TCP port (the old
        # behaviour left an unauthenticated TCP door beside the 0600 socket).
        old_umask = os.umask(0o077)
        try:
            server.add_insecure_port(f"unix://{sock}")
        finally:
            os.umask(old_umask)
        logger.info("Bridge transport mode: uds-exclusive (unix://%s, TCP disabled, token %s)",
                    sock, 'set' if token else 'NOT SET')
        port = 0

    if port > 0:
        server.add_insecure_port(f"{bind}:{port}")
        logger.info("Bridge transport mode: loopback-tcp (%s:%d, token %s)",
                    bind, port, 'set' if token else 'NOT SET: loopback/dev only')

    server.start()

    if sock and os.path.exists(sock):
        try:
            os.chmod(sock, 0o600)
        except OSError:
            pass

    return server

if __name__ == "__main__":
    server = serve()
    try:
        server.wait_for_termination()
    except KeyboardInterrupt:
        server.stop(0)
