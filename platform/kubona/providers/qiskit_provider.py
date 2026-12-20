"""Qiskit-backed provider adapter (optional dependency).

Second Phase-0 implementation target per the roadmap: Qiskit + local/GPU simulator.
Qiskit/Aer are NOT hard dependencies — import only when this plugin is used.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import logging
import math
import os
import time
from pathlib import Path
from typing import Any

from kubona.circuits import Circuit
from kubona.schema import ProviderCapability

from .base import Provider, ProviderError

logger = logging.getLogger("kubona.providers.qiskit")


def _record_warning(warnings_out: list[str] | None, context: str, exc: Exception) -> None:
    """Log a non-fatal provider degradation and optionally attach to result warnings[]."""
    msg = f"{context}: {exc}"
    logger.warning("qiskit_provider %s", msg)
    if warnings_out is not None:
        warnings_out.append(msg)


def _aer_memory_mb() -> int:
    """Container-aware Aer ceiling; 0 means unset (Aer's host-memory default
    is exactly the footgun this avoids)."""
    raw = (os.getenv("KUBONA_AER_MAX_MEMORY_MB") or "").strip()
    if raw:
        try:
            return max(0, int(raw))
        except ValueError:
            pass
    for path in ("/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"):
        try:
            value = Path(path).read_text().strip()
        except OSError:
            continue
        if value and value != "max":
            try:
                return max(512, int(int(value) / (1024 * 1024) * 0.8))
            except ValueError:
                pass
    return 0


def _transpile_level(default: int = 2) -> int:
    raw = (os.getenv("KUBONA_TRANSPILE_LEVEL") or "").strip()
    if raw:
        try:
            return max(0, min(3, int(raw)))
        except ValueError:
            pass
    return max(0, min(3, default))



def _extract_usage_seconds(
    job: Any,
    *,
    retry_attempts: int = 0,
    retry_delay: float = 1.5,
) -> float | None:
    """Extract measured QPU execution seconds from an IBM Runtime job (W5-07/W6-04).

    On Open Plan / Runtime v2 (qiskit-ibm-runtime 0.52+), ``job.usage()`` may
    return 0 or None for a few seconds right after ``DONE`` while IBM's billing
    meter finalizes, and ``job.metrics()`` reports ``usage.qpu_charge_time_seconds``
    (plus ``usage.quantum_seconds``, ``bss.seconds``, ``execution.execution_spans``,
    and ``circuits_execution_time_ns``). When ``retry_attempts > 0``, perform a
    short bounded re-poll so settled ledger rows capture the real QPU seconds.
    """
    raw_usage: float | None = None
    exec_ns_fallback: float | None = None

    for attempt in range(max(0, int(retry_attempts)) + 1):
        if attempt > 0 and retry_delay > 0:
            time.sleep(retry_delay)
        try:
            u = job.usage()
            if u is not None:
                raw_usage = float(u)
                if raw_usage > 0.0:
                    return raw_usage
        except Exception as exc:
            logger.warning("qiskit_provider job.usage() failed (attempt %d): %s", attempt + 1, exc)
        try:
            metrics = job.metrics() if callable(getattr(job, "metrics", None)) else None
            if isinstance(metrics, dict):
                u_block = metrics.get("usage")
                if isinstance(u_block, dict):
                    for key in ("qpu_charge_time_seconds", "quantum_seconds", "seconds"):
                        val = u_block.get(key)
                        if val is not None and float(val) > 0.0:
                            return float(val)
                bss = metrics.get("bss")
                if isinstance(bss, dict) and bss.get("seconds") is not None and float(bss["seconds"]) > 0.0:
                    return float(bss["seconds"])
                exec_block = metrics.get("execution")
                if isinstance(exec_block, dict):
                    spans = exec_block.get("execution_spans")
                    if spans is not None:
                        dur = getattr(spans, "duration", None)
                        if dur is not None and float(dur) > 0.0:
                            return float(dur)
                ns = metrics.get("circuits_execution_time_ns")
                if ns is not None and float(ns) > 0.0:
                    exec_ns_fallback = round(float(ns) / 1e9, 3)
        except Exception as exc:
            logger.warning("qiskit_provider job.metrics() failed (attempt %d): %s", attempt + 1, exc)

    if exec_ns_fallback is not None and exec_ns_fallback > 0.0:
        return exec_ns_fallback
    return raw_usage


def _snapshot_from_properties(props: Any, backend_name: str) -> dict[str, Any] | None:
    """Median calibration from BackendProperties; missing values are skipped,
    never zero-filled. Kept separate so tests exercise the real parsing."""
    import statistics
    n = len(props.qubits)

    def _vals(fn):
        out = []
        for q in range(n):
            try:
                v = fn(q)
            except Exception as exc:
                logger.debug("qiskit_provider property read failed for qubit %d: %s", q, exc)
                continue
            if v is not None:
                out.append(v)
        return out

    t1_vals, t2_vals, ro_vals = _vals(props.t1), _vals(props.t2), _vals(props.readout_error)
    if not t1_vals or not t2_vals or not ro_vals:
        return None
    t1 = statistics.median(t1_vals)
    t2 = statistics.median(t2_vals)
    ro = statistics.median(ro_vals)
    # Representative native 1q gates; id/rx/rz are virtual and measure/reset
    # are not coherent gate errors.
    oneq = [g.parameters[0].value for g in props.gates
            if len(getattr(g, "qubits", [])) == 1
            and str(g.name).rstrip("0123456789") in ("sx", "x")]
    twoq = [g.parameters[0].value for g in props.gates if len(getattr(g, "qubits", [])) == 2]
    # R-B: capture compact per-qubit T1/T2/readout/1Q error alongside device medians
    sx_by_q: dict[int, float] = {}
    for g in getattr(props, "gates", []) or []:
        qs = getattr(g, "qubits", [])
        if len(qs) == 1 and str(getattr(g, "name", "")).rstrip("0123456789") in ("sx", "x"):
            params = getattr(g, "parameters", [])
            if params and getattr(params[0], "value", None) is not None:
                sx_by_q[int(qs[0])] = round(float(params[0].value), 6)
    per_qubit: dict[str, dict[str, float]] = {}
    for q in range(n):
        entry: dict[str, float] = {}
        try:
            v_t1 = props.t1(q)
            if v_t1 is not None:
                entry["t1_us"] = round(float(v_t1 * 1e6), 3)
        except Exception as exc:
            logger.debug("qiskit_provider t1(%d) read failed: %s", q, exc)
        try:
            v_t2 = props.t2(q)
            if v_t2 is not None:
                entry["t2_us"] = round(float(v_t2 * 1e6), 3)
        except Exception as exc:
            logger.debug("qiskit_provider t2(%d) read failed: %s", q, exc)
        try:
            v_ro = props.readout_error(q)
            if v_ro is not None:
                entry["readout_error"] = round(float(v_ro), 6)
        except Exception as exc:
            logger.debug("qiskit_provider readout_error(%d) read failed: %s", q, exc)
        if q in sx_by_q:
            entry["sx_error"] = sx_by_q[q]
        if entry:
            per_qubit[str(q)] = entry
    snap: dict[str, Any] = {
        "qubits": int(n), "t1_us": float(t1 * 1e6), "t2_us": float(t2 * 1e6),
        "readout_error": float(ro), "source": f"backend-properties:{backend_name}"}
    if per_qubit:
        snap["per_qubit"] = per_qubit
    measured = getattr(props, "last_update_date", None)
    if measured is not None:
        snap["calibrated_at"] = measured.isoformat() if hasattr(measured, "isoformat") else str(measured)
        if snap["calibrated_at"]:
            # BackendProperties dates are sometimes naive; make the timezone
            # explicit so Go's RFC3339 age parser does not silently lose the
            # freshness classification.
            if "T" in snap["calibrated_at"] and not snap["calibrated_at"].endswith(("Z", "+00:00")) and "+" not in snap["calibrated_at"][10:]:
                snap["calibrated_at"] += "+00:00"
            snap["version"] = "live-" + snap["calibrated_at"]
            _dig = hash_sha256_hex(f"{backend_name}|{snap['version']}|{snap['calibrated_at']}".encode("utf-8"))[:12]
            snap["snapshot_id"] = f"cal_{_dig}"
            snap["backend"] = backend_name
    if oneq:
        snap["single_qubit_error"] = float(statistics.median(oneq))
    if twoq:
        snap["two_qubit_error"] = float(statistics.median(twoq))
    return snap


def _snapshot_from_target(target: Any, backend_name: str) -> dict[str, Any] | None:
    """Fallback per-qubit calibration extractor from Qiskit BackendV2 Target (H4).

    Used when ``backend.properties()`` returns None or omits per-qubit data on
    newer IBM Runtime backends. Never invents values; missing fields are skipped.
    """
    import statistics

    if target is None:
        return None
    qprops = getattr(target, "qubit_properties", None)
    if not qprops:
        return None
    n = len(qprops)
    t1_vals: list[float] = []
    t2_vals: list[float] = []
    ro_vals: list[float] = []
    sx_vals: list[float] = []
    per_qubit: dict[str, dict[str, float]] = {}

    meas_map = target.get("measure", {}) if hasattr(target, "get") else {}
    sx_map = target.get("sx", {}) if hasattr(target, "get") else {}
    if not meas_map and hasattr(target, "__contains__"):
        try:
            meas_map = target["measure"] if "measure" in target else {}
        except Exception as exc:
            logger.warning("qiskit_provider target['measure'] fallback failed: %s", exc)
            meas_map = {}
    if not sx_map and hasattr(target, "__contains__"):
        try:
            sx_map = target["sx"] if "sx" in target else {}
        except Exception as exc:
            logger.warning("qiskit_provider target['sx'] fallback failed: %s", exc)
            sx_map = {}

    for q in range(n):
        qp = qprops[q]
        entry: dict[str, float] = {}
        v_t1 = getattr(qp, "t1", None)
        if v_t1 is not None:
            t1_vals.append(float(v_t1))
            entry["t1_us"] = round(float(v_t1) * 1e6, 3)
        v_t2 = getattr(qp, "t2", None)
        if v_t2 is not None:
            t2_vals.append(float(v_t2))
            entry["t2_us"] = round(float(v_t2) * 1e6, 3)
        mp = meas_map.get((q,)) if isinstance(meas_map, dict) else None
        if mp is not None and getattr(mp, "error", None) is not None:
            ro_vals.append(float(mp.error))
            entry["readout_error"] = round(float(mp.error), 6)
        sp = sx_map.get((q,)) if isinstance(sx_map, dict) else None
        if sp is not None and getattr(sp, "error", None) is not None:
            sx_vals.append(float(sp.error))
            entry["sx_error"] = round(float(sp.error), 6)
        if entry:
            per_qubit[str(q)] = entry

    if not per_qubit:
        return None
    snap: dict[str, Any] = {
        "qubits": int(n),
        "source": f"backend-target:{backend_name}",
        "backend": backend_name,
        "calibration_timestamp_source": "backend_target_unavailable",
        "per_qubit": per_qubit,
    }
    if t1_vals:
        snap["t1_us"] = float(statistics.median(t1_vals) * 1e6)
    if t2_vals:
        snap["t2_us"] = float(statistics.median(t2_vals) * 1e6)
    if ro_vals:
        snap["readout_error"] = float(statistics.median(ro_vals))
    if sx_vals:
        snap["single_qubit_error"] = float(statistics.median(sx_vals))
    return snap


IBM_PAYG_LIST_USD_PER_SEC = 1.60


def _extract_pub_counts(pub_result: Any) -> dict[str, int]:
    """Extract normalized bitstring counts from any SamplerV2 PUB result (IBM-03).

    Supports circuits with default ``meas`` register, OpenQASM ``creg c[n]``,
    multi-register QEC syndrome+data layouts (via ``join_data()``), or any
    custom BitArray field without crashing post-billing on missing ``.meas``.
    """
    data = getattr(pub_result, "data", None)
    if data is None:
        raise ProviderError("SamplerV2 PUB result carries no data bin")
    bit_array = None
    if hasattr(data, "meas"):
        bit_array = getattr(data, "meas")
    elif hasattr(data, "c"):
        bit_array = getattr(data, "c")
    else:
        keys: list[str] = []
        if hasattr(data, "keys"):
            try:
                keys = list(data.keys())
            except Exception:
                keys = []
        if len(keys) > 1 and hasattr(pub_result, "join_data"):
            try:
                bit_array = pub_result.join_data()
            except Exception:
                bit_array = None
        if bit_array is None and len(keys) > 1 and hasattr(data, "join_data"):
            try:
                bit_array = data.join_data()
            except Exception:
                bit_array = None
        if bit_array is None:
            for k in keys:
                cand = getattr(data, str(k), None)
                if cand is not None and hasattr(cand, "get_counts"):
                    bit_array = cand
                    break
    if bit_array is None or not hasattr(bit_array, "get_counts"):
        avail = list(data.keys()) if hasattr(data, "keys") else []
        raise ProviderError(
            f"SamplerV2 DataBin exposes no BitArray with get_counts (fields={avail!r})"
        )
    return {
        "".join(str(b) for b in k): int(v)
        for k, v in bit_array.get_counts().items()
    }


class QiskitProvider(Provider):
    def __init__(self, capability: ProviderCapability, secrets=None, backend_name: str | None = None):
        self.capability = capability
        self._secrets = secrets
        self._backend_name = backend_name
        # Vendor plan is an authorization fact, not a rate guess: Open Plan
        # QPU time is free, so a usage meter must settle to $0 rather than
        # list-price dollars. Detected once from the authenticated instance list.
        self._plan: str | None = None
        self._pricing_type: str | None = None
        try:
            from qiskit import QuantumCircuit  # noqa: F401
            from qiskit_aer import AerSimulator  # noqa: F401
            self._ready = True
        except ImportError as e:  # pragma: no cover
            self._ready = False
            self._import_error = str(e)

    def _ensure_ready(self) -> None:
        if not self._ready:
            raise ProviderError(
                "qiskit provider requires optional deps: pip install 'kubona-platform[qiskit]' "
                f"(missing: {self._import_error})"
            )

    # -- circuit -> Qiskit QuantumCircuit (shared by Aer and IBM Runtime paths) --
    # Explicit gate allowlist + arity check (W2.18): the old hasattr duck-typing
    # accepted any attribute (including non-gate helpers) and forwarded params
    # unchecked — a 2-param gate handed 3 params failed deep inside Qiskit.
    # Anything outside _QISKIT_GATES refuses with ProviderError (fail-closed).
    #
    # Scope note: this is the SDK CONVERSION set (gates with explicit branches
    # or direct QuantumCircuit methods below) — deliberately NOT the hardware
    # basis set from the capability JSON. Basis lowering stays the compiler
    # server's job; the provider converts, it does not silently recompile.
    _QISKIT_GATES = frozenset({
        "h", "x", "y", "z", "s", "sdg", "t", "tdg", "id",
        "rx", "ry", "rz", "p", "u1", "u2", "u3",
        "cx", "cz", "swap", "cp", "sx", "ecr",
    })
    _PARAM_ARITY: dict[str, int] = {
        "u3": 3, "u2": 2, "u1": 1, "p": 1,
        "rx": 1, "ry": 1, "rz": 1, "rxx": 1, "ryy": 1, "rzz": 1,
        "cp": 1, "crx": 1, "cry": 1, "crz": 1,
    }

    def _to_qiskit(self, circuit: Circuit):
        import math
        from qiskit import QuantumCircuit as QKCircuit

        from .base import ProviderError

        qc = QKCircuit(circuit.num_qubits)
        for g in circuit.gates:
            qs = list(g.qubits)
            name = g.name
            if not qs:
                raise ProviderError(
                    f"gate {name!r} has no qubits (zero-qubit gate): refusing")
            if name not in self._QISKIT_GATES:
                raise ProviderError(
                    f"gate {name!r} has no explicit Qiskit conversion in this "
                    f"provider (convertible: {sorted(self._QISKIT_GATES)}); "
                    "transpile first (compiler server) or pick another provider"
                )
            arity = self._PARAM_ARITY.get(name, 0)
            if len(g.params) != arity:
                raise ProviderError(
                    f"gate {name!r} takes {arity} parameter(s), got {len(g.params)}: "
                    "refusing unchecked params")
            if name == "u3":
                qc.u(*g.params, qs[0])
            elif name == "u2":
                qc.u(math.pi / 2, g.params[0], g.params[1], qs[0])
            elif name == "u1":
                qc.p(g.params[0], qs[0])
            elif name == "id":
                qc.id(qs[0])
            else:
                fn = getattr(qc, name, None)
                if not callable(fn):
                    raise ProviderError(
                        f"gate {name!r} is declared native but has no Qiskit "
                        "method in this SDK version: refusing duck-typed call"
                    )
                if g.params:
                    fn(*g.params, *qs)
                else:
                    fn(*qs)
        qc.measure_all()  # counts require classical registers
        return qc

    def submit(self, circuit: Circuit, shots: int, seed: int | None = None,
               allow_sim_fallback: bool = False,
               on_hardware_job=None,
               wait_for_result: bool = True,
               service_factory=None) -> dict[str, Any]:
        """Run on real IBM hardware via Qiskit Runtime when credentials exist.

        No quantum-washing (W2.18): when this capability is a HARDWARE
        modality (anything but statevector/gpu simulator), a missing
        credential or backend REFUSES — the old code silently ran Aer and
        returned simulator counts for a hardware request. Pass
        `allow_sim_fallback=True` to explicitly opt into the Aer path (the
        result carries `"sim_fallback": True` so the downgrade is labeled,
        never silent). Simulator-tier capabilities (qiskit-aer-simulator)
        run Aer directly with no flag — no downgrade is involved.
        """
        self._ensure_ready()
        if isinstance(shots, bool) or not isinstance(shots, int) or shots <= 0 or shots > 1_000_000:
            raise ProviderError(f"shots must be a positive int in 1..1,000,000, got {shots!r}")
        qc = self._to_qiskit(circuit)

        modality = getattr(self.capability.modality, "value",
                           str(self.capability.modality))
        is_simulator = modality in ("statevector_simulator", "gpu_simulator")
        token = self._credential()
        if token and self.backend_name and not is_simulator:
            return self._submit_ibm_runtime(
                qc, shots, token,
                on_hardware_job=on_hardware_job,
                wait_for_result=wait_for_result,
                service_factory=service_factory,
            )
        if is_simulator or allow_sim_fallback:
            # credential-free Aer path (open-source first, per maintainer direction)
            from qiskit_aer import AerSimulator

            backend = AerSimulator(seed_simulator=seed, max_memory_mb=_aer_memory_mb())
            job = backend.run(qc, shots=shots)
            counts = job.result().get_counts()
            out: dict[str, Any] = {"counts": counts, "shots": shots, "seed": seed,
                                   "backend": "qiskit-aer", "hardware": False}
            if not is_simulator:
                out["sim_fallback"] = True  # explicitly opted-in downgrade, labeled
            return out
        raise ProviderError(
            f"provider {self.capability.provider!r} is a hardware modality "
            f"({modality}) but no credential (KUBONA_IBM_QISKIT_TOKEN) or "
            "backend is configured: refusing silent Aer downgrade "
            "(pass allow_sim_fallback=True to explicitly run the simulator)")

    def cancel(self, hardware_job_id: str, service_factory=None) -> dict[str, Any]:
        """Vendor recall via Qiskit Runtime (verified API: job.cancel() +
        POST /jobs/{id}/cancel). service_factory injects the service in
        tests (no live calls in the suite); production builds it from the
        stored credential. Cancelling is best-effort once running — always
        re-check job status afterwards."""
        token = self._credential()
        if not token:
            raise ProviderError(
                "cannot recall without credentials: KUBONA_IBM_QISKIT_TOKEN unset")
        try:
            service = self._service(token, service_factory)
            job = service.job(hardware_job_id)
            cancelled = job.cancel()  # IBM's cancel() returns None; don't claim acceptance
            if cancelled is not None:
                cancelled = bool(cancelled)
        except ImportError as e:
            raise ProviderError(f"qiskit-ibm-runtime not installed: {e}")
        except Exception as e:  # noqa: BLE001 — vendor refusal is data, not a crash
            raise ProviderError(f"ibm recall refused for job {hardware_job_id!r}: {e}")
        return {"provider": self.capability.provider, "hardware_job_id": hardware_job_id,
                "recall_requested": True, "cancel_accepted": cancelled,
                "note": "cancel is best-effort once running; re-check job status"}

    def _channel(self) -> str:
        """Runtime channel; Qiskit 2.x uses ibm_quantum_platform. The legacy
        ibm_quantum channel was retired, so it is an explicit override only."""
        import os
        value = os.environ.get("KUBONA_IBM_QISKIT_CHANNEL", "").strip()
        return value or "ibm_quantum_platform"

    def _service(self, token: str, service_factory=None):
        if service_factory is not None:
            return service_factory(token)
        import os
        from qiskit_ibm_runtime import QiskitRuntimeService
        kwargs = {"channel": self._channel(), "token": token}
        instance = os.environ.get("KUBONA_IBM_QISKIT_INSTANCE", "").strip()
        if instance:
            kwargs["instance"] = instance
        svc = QiskitRuntimeService(**kwargs)
        self._detect_plan(svc)
        return svc

    def resolve_backend(self, service_factory=None):
        """Public backend resolution for callers that must pre-compile an ISA
        template (e.g. hardware vnCDR needs the device coupling map/layout)."""
        self._ensure_ready()
        token = self._credential()
        if not token:
            raise ProviderError(
                "cannot resolve a hardware backend without credentials: KUBONA_IBM_QISKIT_TOKEN unset"
            )
        return self._resolve_backend(self._service(token, service_factory))

    def select_initial_layout(self, qc, backend=None, service_factory=None):
        """Low-error connected physical subgraph for ``qc`` (public wrapper)."""
        if backend is None:
            backend = self.resolve_backend(service_factory)
        return self._calibrated_initial_layout(qc, backend)

    def _resolve_backend(self, service):
        """Return the explicitly requested backend (failing closed if unknown or
        unavailable — N-01), or the least-busy operational hardware backend ONLY
        when no specific backend name was requested.
        """
        name = (self.backend_name or "").strip()
        if name:
            if name.lower() in ("ibm_heron", "ibm-heron", "ibm_qiskit", "ibm-qiskit"):
                raise ProviderError(
                    f"requested IBM backend {name!r} is the logical fidelity catalog name, not a runnable provider backend; "
                    "choose a concrete backend id from GET /api/quantum/ibm/status (for example ibm_fez or ibm_kingston)"
                )
            try:
                backend = service.backend(name)
            except Exception as exc:
                raise ProviderError(
                    f"requested IBM backend {name!r} is unavailable or unknown: {exc}"
                ) from exc
            if backend is None:
                raise ProviderError(f"requested IBM backend {name!r} returned None")
            return backend
        try:
            return service.least_busy(operational=True, simulator=False)
        except Exception as exc:
            logger.warning("qiskit_provider service.least_busy() failed, falling back to alphabetical backend: %s", exc)
        candidates = sorted(
            (b for b in service.backends(simulator=False, operational=True)),
            key=lambda b: getattr(b, "name", ""),
        )
        if not candidates:
            raise ProviderError("no operational IBM hardware backend is available")
        return candidates[0]

    def _credential(self) -> str | None:
        # R12: no caching of the default store. An explicitly injected
        # store (constructor arg — tests, deliberate wiring) is honored;
        # otherwise the store is built fresh per call so rotation stays
        # visible: a rotated env var, a newly set BAO_ADDR, or a revoked
        # Bao lease bites on the next submit, not on process restart.
        # from_env() is env reads + object construction (no I/O until
        # .get), so per-call construction costs nothing measurable.
        if self._secrets is not None:
            return self._secrets.get("ibm-qiskit", "token")
        from kubona.secrets import SecretStore
        # Bao-backed when BAO_ADDR is set (authoritative, fail-closed),
        # environment otherwise.
        return SecretStore.from_env().get("ibm-qiskit", "token")

    @property
    def backend_name(self) -> str | None:
        import os
        if self._backend_name:
            return self._backend_name
        override = os.environ.get("KUBONA_IBM_QISKIT_BACKEND", "").strip()
        if override:
            return override
        return self.capability.backend or None

    def _calibrated_initial_layout(self, qc, backend) -> list[int] | None:
        """Pick a globally low-error connected physical subgraph for this circuit (R1).

        Evaluates connected n-qubit subgraphs seeded from every physical qubit
        on the device, scoring readout error (with a strong >3% outlier penalty),
        minimum-spanning-tree 2Q gate error, and T2 coherence time. This avoids
        the single-edge greedy trap that previously locked 4-qubit TFIM and
        8-qubit QAOA into high-readout clusters (e.g. [58,71,70,69]).
        """
        n = qc.num_qubits
        if n <= 0:
            return None
        props = None
        try:
            props = backend.properties() if hasattr(backend, "properties") else None
        except Exception as exc:
            logger.warning("qiskit_provider backend.properties() failed during layout selection: %s", exc)
            props = None
        target = getattr(backend, "target", None)
        try:
            nphys = int(backend.num_qubits)
        except Exception as exc:
            logger.warning("qiskit_provider backend.num_qubits unreadable during layout selection: %s", exc)
            return None
        if n > nphys:
            return None

        readout: list[float] = []
        t1_us: list[float] = []
        t2_us: list[float] = []
        if props is not None:
            try:
                for q in range(nphys):
                    ro = props.readout_error(q)
                    readout.append(float(ro) if ro is not None else 0.05)
                    t1 = props.t1(q) if hasattr(props, "t1") else None
                    t1_us.append(float(t1) * 1e6 if t1 is not None else 150.0)
                    t2 = props.t2(q) if hasattr(props, "t2") else None
                    t2_us.append(float(t2) * 1e6 if t2 is not None else 100.0)
            except Exception as exc:
                logger.warning("qiskit_provider props qubit calibration parse failed, falling back to target: %s", exc)
                readout, t1_us, t2_us = [], [], []
        if not readout and target is not None:
            qprops = getattr(target, "qubit_properties", None) or []
            meas_map = {}
            try:
                meas_map = target["measure"] if "measure" in target else {}
            except Exception as exc:
                logger.warning("qiskit_provider target['measure'] read failed during layout selection: %s", exc)
                meas_map = {}
            for q in range(nphys):
                mp = meas_map.get((q,)) if isinstance(meas_map, dict) else None
                ro = getattr(mp, "error", None) if mp is not None else None
                readout.append(float(ro) if ro is not None else 0.05)
                qp = qprops[q] if q < len(qprops) else None
                t1 = getattr(qp, "t1", None) if qp is not None else None
                t1_us.append(float(t1) * 1e6 if t1 is not None else 150.0)
                t2 = getattr(qp, "t2", None) if qp is not None else None
                t2_us.append(float(t2) * 1e6 if t2 is not None else 100.0)
        if len(readout) != nphys:
            return None

        coupling = getattr(backend, "coupling_map", None)
        if coupling is None and target is not None:
            try:
                coupling = target.build_coupling_map()
            except Exception as exc:
                logger.warning("qiskit_provider target.build_coupling_map() failed: %s", exc)
                coupling = None
        edges: dict[frozenset[int], float] = {}
        edge_dur_ns: dict[frozenset[int], float] = {}
        adj: dict[int, set[int]] = {q: set() for q in range(nphys)}
        if coupling is not None:
            for a, b in coupling:
                ia, ib = int(a), int(b)
                if ia == ib or not (0 <= ia < nphys and 0 <= ib < nphys):
                    continue
                adj[ia].add(ib)
                adj[ib].add(ia)
                key = frozenset((ia, ib))
                best = edges.get(key, float("inf"))
                best_dur = edge_dur_ns.get(key, float("inf"))
                for gate in ("cx", "ecr", "cz"):
                    err = None
                    dur = None
                    if props is not None:
                        try:
                            err = float(props.gate_error(gate, [ia, ib]))
                        except Exception as exc:
                            logger.debug("qiskit_provider gate_error(%s, [%d,%d]) unavailable: %s", gate, ia, ib, exc)
                            err = None
                        try:
                            d_sec = props.gate_length(gate, [ia, ib])
                            if d_sec is not None:
                                dur = float(d_sec) * 1e9
                        except Exception as exc:
                            logger.debug("qiskit_provider gate_length(%s, [%d,%d]) unavailable: %s", gate, ia, ib, exc)
                            dur = None
                    if err is None and target is not None:
                        try:
                            gmap = target[gate] if gate in target else {}
                            gp = gmap.get((ia, ib)) if isinstance(gmap, dict) else None
                            if gp is not None:
                                if getattr(gp, "error", None) is not None:
                                    err = float(gp.error)
                                if dur is None and getattr(gp, "duration", None) is not None:
                                    dur = float(gp.duration) * 1e9
                        except Exception as exc:
                            logger.debug("qiskit_provider target[%s] lookup failed: %s", gate, exc)
                            err = None
                    if err is not None:
                        best = min(best, err)
                    if dur is not None and dur > 0:
                        best_dur = min(best_dur, dur)
                edges[key] = best if best < float("inf") else 0.01
                if best_dur < float("inf"):
                    edge_dur_ns[key] = best_dur

        def node_cost(q: int) -> float:
            ro = readout[q]
            outlier_pen = 10.0 * max(0.0, ro - 0.03)
            # Penalize short T1 and T2 (T1 asymmetry drives non-unital chemistry bias).
            coherence_pen = 6.0 / max(t1_us[q], 5.0) + 10.0 / max(t2_us[q], 5.0)
            # Spectator crosstalk proxy: average 2Q error on incident couplers.
            inc = [edges[frozenset((q, nb))] for nb in adj[q] if frozenset((q, nb)) in edges]
            xtalk_pen = 0.25 * (sum(inc) / len(inc)) if inc else 0.0
            return 2.0 * ro + outlier_pen + coherence_pen + xtalk_pen

        def edge_cost(u: int, v: int) -> float:
            key = frozenset((u, v))
            e_err = edges.get(key, 0.5)
            dur = edge_dur_ns.get(key, 100.0)
            # Add decoherence-during-gate penalty: dur_us / min(T1, T2)
            t_eff = max(min(t1_us[u], t2_us[u], t1_us[v], t2_us[v]), 5.0)
            dur_pen = (dur * 1e-3) / t_eff
            return 1.5 * e_err + 0.5 * dur_pen

        if n == 1:
            return [min(range(nphys), key=node_cost)]

        def subgraph_cost(nodes: list[int]) -> float:
            # Node cost + MST 2Q edge cost (error + gate-duration decoherence) via Prim's.
            total = sum(node_cost(q) for q in nodes)
            in_tree = {nodes[0]}
            remaining = set(nodes[1:])
            mst_cost = 0.0
            while remaining:
                best_e = float("inf")
                best_v = None
                for u in in_tree:
                    for v in remaining:
                        if frozenset((u, v)) in edges:
                            e = edge_cost(u, v)
                            if e < best_e:
                                best_e = e
                                best_v = v
                if best_v is None:
                    best_v = min(remaining, key=node_cost)
                    best_e = 0.75
                in_tree.add(best_v)
                remaining.remove(best_v)
                mst_cost += best_e
            return total + mst_cost

        best_layout: list[int] | None = None
        best_score = float("inf")
        # Multi-seed global search across every physical qubit
        for seed_q in range(nphys):
            selected = [seed_q]
            sel_set = {seed_q}
            while len(selected) < n:
                frontier = set()
                for s in selected:
                    frontier.update(adj[s])
                frontier -= sel_set
                if not frontier:
                    frontier = set(range(nphys)) - sel_set
                nxt = min(
                    frontier,
                    key=lambda q: node_cost(q) + min(
                        (edge_cost(q, s) for s in selected if frozenset((q, s)) in edges),
                        default=0.75,
                    ),
                )
                selected.append(nxt)
                sel_set.add(nxt)
            sc = subgraph_cost(selected)
            if sc < best_score:
                best_score = sc
                best_layout = selected
        return best_layout

    def _calibrated_paired_layout(self, n_logical: int, backend) -> list[int] | None:
        """Select a ``2 * n_logical`` physical layout for 2-copy Transversal Virtual Distillation.

        Returns ``[a_0, ..., a_{n-1}, b_0, ..., b_{n-1}]`` maximizing direct
        physical coupling between copies (``a_i - b_i``) and within each copy
        while minimizing readout, 2Q gate, and coherence costs. On heavy-hex
        topologies where a full ladder does not exist, falls back gracefully to
        the best connected ``2*n`` subgraph ordered so cross-copy pairs stay
        graph-adjacent (shortest SWAP distance).
        """
        from qiskit import QuantumCircuit
        n = int(n_logical)
        if n <= 0:
            return None
        base = self._calibrated_initial_layout(QuantumCircuit(2 * n), backend)
        if not base or len(base) != 2 * n:
            return base
        # On 2-qubit systems (4 physical qubits in a path p0-p1-p2-p3), map
        # copy A = [p0, p1] and copy B = [p3, p2] or [p2, p3] so (a1, b1) share
        # a direct physical coupler and intra-copy (a0,a1) & (b0,b1) are direct!
        if n == 2:
            target = getattr(backend, "target", None)
            coupling = getattr(backend, "coupling_map", None)
            if coupling is None and target is not None:
                try:
                    coupling = target.build_coupling_map()
                except Exception as exc:
                    logger.warning("qiskit_provider target.build_coupling_map() failed for 4q permutation: %s", exc)
                    coupling = None
            if coupling is not None:
                edge_set = {frozenset((int(u), int(v))) for u, v in coupling}
                sub = list(base)
                # Try all 24 permutations of the 4 physical qubits to maximize
                # direct couplers for (a0,a1), (b0,b1), (a0,b0), (a1,b1).
                import itertools
                best_perm = sub
                best_hits = -1
                for perm in itertools.permutations(sub):
                    a0, a1, b0, b1 = perm
                    hits = (
                        (2 if frozenset((a0, a1)) in edge_set else 0)
                        + (2 if frozenset((b0, b1)) in edge_set else 0)
                        + (1 if frozenset((a0, b0)) in edge_set else 0)
                        + (1 if frozenset((a1, b1)) in edge_set else 0)
                    )
                    if hits > best_hits:
                        best_hits = hits
                        best_perm = list(perm)
                return best_perm
        return base

    def _layout_quality(self, layout: list[int] | None, backend) -> dict[str, Any] | None:
        """Calibration summary for the chosen physical qubits (post-hoc trust)."""
        if not layout:
            return None
        readouts: dict[str, float] = {}
        t2s: list[float] = []
        try:
            props = backend.properties() if hasattr(backend, "properties") else None
            if props is not None:
                for q in layout:
                    readouts[str(q)] = float(props.readout_error(q))
                    if hasattr(props, "t2"):
                        t2 = props.t2(q)
                        if t2 is not None:
                            t2s.append(round(float(t2) * 1e6, 3))
        except Exception as exc:
            logger.warning("qiskit_provider layout quality readout parse failed: %s", exc)
            readouts = {}
        if not readouts:
            return None
        return {
            "physical_qubits": list(layout),
            "readout_error": readouts,
            "max_readout_error": max(readouts.values()) if readouts else None,
            "sum_readout_error": round(sum(readouts.values()), 6),
            "min_t2_us": min(t2s) if t2s else None,
            "suspicious": any(v > 0.05 for v in readouts.values()),
            "source": f"backend-properties:{getattr(backend, 'name', 'backend')}",
        }

    def _transpile_for_backend(self, qc, backend, initial_layout=None):
        # ISA is mandatory on IBM hardware; transpile locally before Sampler.
        from qiskit.transpiler import generate_preset_pass_manager
        layout = initial_layout
        if layout is None:
            layout = self._calibrated_initial_layout(qc, backend)
        return generate_preset_pass_manager(
            optimization_level=_transpile_level(2), backend=backend, initial_layout=layout
        ).run(qc)

    # B-01: circuits that were compiled for the device elsewhere (ISA-RZ CDR,
    # virtual-RZ training templates) arrive as logical-width QASM2 with
    # ``sx`` rewritten to ``rx(pi/2)``. Hardware rejects them as non-ISA: the
    # sampler needs the device width and only native operations. This pass
    # embeds a logical circuit onto its physical layout and translates the
    # known-safe gates, WITHOUT routing or re-optimising (optimization_level=0
    # semantics), so fold depth and 1Q/2Q counts stay bit-for-bit identical.
    _ISA_FALLBACK_OPS = frozenset({"rz", "sx", "x", "cz", "barrier", "measure", "delay"})

    def _complete_isa_circuit(self, qc, backend, initial_layout=None):
        from qiskit import QuantumCircuit
        from qiskit.circuit.library import SXGate, RZGate, XGate

        target = getattr(backend, "target", None)
        width = getattr(target, "num_qubits", None) if target is not None else None
        if not isinstance(width, int) or width <= 0:
            width = getattr(backend, "num_qubits", None)
        if not isinstance(width, int) or width <= 0:
            raise ProviderError("backend exposes no target width; cannot verify ISA submission")
        allowed = set(getattr(target, "operation_names", []) or []) if target is not None else set(self._ISA_FALLBACK_OPS)
        allowed |= self._ISA_FALLBACK_OPS

        n = int(qc.num_qubits)
        if n > width:
            raise ProviderError(f"pre-transpiled circuit uses {n} qubits but backend has {width}")
        if initial_layout is not None:
            layout = [int(p) for p in initial_layout]
            if len(layout) != n:
                raise ProviderError(
                    f"initial_layout length {len(layout)} does not match the {n}-qubit circuit"
                )
            if len(set(layout)) != n or any(p < 0 or p >= width for p in layout):
                raise ProviderError(f"initial_layout {layout} is not a distinct set within [0, {width})")
        elif n == width:
            layout = list(range(width))
        else:
            raise ProviderError(
                f"pre-transpiled {n}-qubit circuit needs initial_layout to embed onto a {width}-qubit backend"
            )

        full = QuantumCircuit(width)
        for creg in qc.cregs:
            full.add_register(creg)

        def _canonical(operation, name):
            params = list(getattr(operation, "params", []) or [])
            if name in ("id",):
                return None
            if name in ("u1", "p"):
                return ("rz", [float(params[0])] if params else [0.0])
            if name == "rx" and len(params) == 1:
                theta = float(params[0])
                if abs(abs(theta) - math.pi / 2.0) <= 1e-6:
                    return ("sx", [])
                raise ProviderError(
                    f"pre-transpiled rx({theta}) is not a native IBM gate; only rx(+-pi/2) maps to sx"
                )
            return (name, params)

        for inst in qc.data:
            name = str(getattr(inst.operation, "name", "")).lower()
            canon = _canonical(inst.operation, name)
            if canon is None:
                continue
            gate_name, params = canon
            if gate_name not in allowed and gate_name not in ("barrier", "measure"):
                raise ProviderError(
                    f"pre-transpiled circuit carries non-ISA operation {name!r} "
                    f"(backend basis: {sorted(allowed)})"
                )
            qubits = []
            for q in inst.qubits:
                logical = int(qc.find_bit(q).index)
                qubits.append(full.qubits[layout[logical]])
            clbits = [full.clbits[int(qc.find_bit(c).index)] for c in inst.clbits]
            if gate_name == "sx" and not params:
                full.append(SXGate(), qubits, clbits)
            elif gate_name == "rz":
                full.append(RZGate(float(params[0])), qubits, clbits)
            elif gate_name == "x":
                full.append(XGate(), qubits, clbits)
            else:
                full.append(inst.operation, qubits, clbits)
        return full

    def _layout_summary(self, original, isa) -> dict[str, Any] | None:
        """Logical→physical mapping for post-hoc device/layout diagnosis."""
        layout = getattr(isa, "layout", None)
        if layout is None or getattr(layout, "initial_layout", None) is None:
            return None
        out: dict[str, Any] = {"initial": {}, "final": {}, "physical_qubits": []}
        try:
            physical: list[int] = []
            for i, q in enumerate(original.qubits):
                phys = int(layout.initial_layout[q])
                out["initial"][str(i)] = phys
                physical.append(phys)
            out["physical_qubits"] = physical
        except Exception as exc:
            logger.warning("qiskit_provider initial_layout summary extraction failed: %s", exc)
            return None
        try:
            if getattr(layout, "final_layout", None) is not None:
                for i, q in enumerate(original.qubits):
                    out["final"][str(i)] = int(layout.final_layout[q])
        except Exception as exc:
            logger.warning("qiskit_provider final_layout summary extraction failed: %s", exc)
            out["final"] = {}
        return out

    def _validate_job_limits(self, qc, shots: int, backend) -> None:
        # IBM validates after transpilation: <=10M executions (circuit x shots)
        # and <=5M two-qubit gates per circuit. Fail locally with a clear
        # message instead of queueing a guaranteed validation failure.
        if shots > 10_000_000:
            raise ProviderError("Sampler executions exceed the 10M per-job IBM limit")
        num_qubits = getattr(backend, "num_qubits", None)
        if isinstance(num_qubits, int) and qc.num_qubits > num_qubits:
            raise ProviderError(
                f"circuit uses {qc.num_qubits} qubits but {getattr(backend, 'name', 'backend')} "
                f"has {num_qubits}")
        twoq = sum(1 for inst in qc.data if len(inst.qubits) == 2)
        if twoq > 5_000_000:
            raise ProviderError("circuit exceeds the 5M two-qubit-gate IBM limit")

    def _detect_plan(self, service) -> None:
        if service is None:
            return
        import os
        target_instance = ""
        try:
            if hasattr(service, "active_instance"):
                ai = service.active_instance()
                target_instance = str(ai or "").strip()
        except Exception:
            target_instance = ""
        if not target_instance:
            target_instance = os.environ.get("KUBONA_IBM_QISKIT_INSTANCE", "").strip()
        try:
            instances = [inst for inst in (service.instances() or []) if isinstance(inst, dict)]
        except Exception as exc:  # noqa: BLE001 — unknown plan keeps list-price estimates
            logger.warning("qiskit_provider plan detection failed; retaining list-price card: %s", exc)
            return
        if not instances:
            return
        matched = None
        if target_instance:
            for inst in instances:
                crn = str(inst.get("crn") or "").strip()
                name = str(inst.get("name") or "").strip()
                if target_instance in (crn, name) or (crn and target_instance in crn):
                    matched = inst
                    break
        if matched is None:
            # Prefer a non-free paid instance only if exclusively present; otherwise first entry.
            matched = instances[0]
        plan = str(matched.get("plan") or "").strip().lower() or None
        pricing_type = str(matched.get("pricing_type") or "").strip().lower() or None
        if plan:
            self._plan = plan
        if pricing_type:
            self._pricing_type = pricing_type

    def _check_remaining_quota(self, service, estimated_seconds: float) -> dict[str, Any] | None:
        """Fail closed before QPU submission if free service.usage() shows insufficient quota (IBM-04)."""
        if service is None or not hasattr(service, "usage"):
            return None
        try:
            usage = service.usage()
        except Exception as exc:
            logger.debug("qiskit_provider service.usage() unavailable: %s", exc)
            return None
        if not isinstance(usage, dict):
            return None
        limit_s = usage.get("usage_limit_seconds")
        consumed_s = usage.get("usage_consumed_seconds")
        remaining_s = usage.get("usage_remaining_seconds")
        if remaining_s is None and limit_s is not None and consumed_s is not None:
            try:
                remaining_s = max(0.0, float(limit_s) - float(consumed_s))
            except (TypeError, ValueError):
                remaining_s = None
        if remaining_s is not None:
            try:
                rem = float(remaining_s)
                if rem < max(1.0, float(estimated_seconds)):
                    raise ProviderError(
                        f"IBM_QUOTA_EXCEEDED: remaining IBM Runtime quota ({rem:.1f}s) "
                        f"is below estimated job duration ({float(estimated_seconds):.1f}s); "
                        "refusing dispatch before spend"
                    )
            except (TypeError, ValueError):
                pass
        return usage

    def account_status(self, service_factory=None) -> dict[str, Any]:
        """Read-only zero-spend IBM Quantum account, plan, quota, and fleet status (IBM-15)."""
        token = self._credential()
        if not token and service_factory is None:
            return {
                "ok": False,
                "configured": False,
                "credential_state": "credentialless",
                "plan": self._plan or "unknown",
                "error": "KUBONA_IBM_QISKIT_TOKEN unset",
                "backends": [],
            }
        try:
            service = self._service(token or "", service_factory)
            self._detect_plan(service)
            usage = service.usage() if hasattr(service, "usage") else {}
            active_inst = service.active_instance() if hasattr(service, "active_instance") else ""
            raw_backends = service.backends(simulator=False, operational=True) if hasattr(service, "backends") else []
            backends_out = []
            for b in raw_backends:
                name = str(getattr(b, "name", ""))
                n_qubits = int(getattr(b, "num_qubits", 0) or 0)
                pending = None
                try:
                    st = b.status()
                    pending = int(getattr(st, "pending_jobs", 0))
                except Exception:
                    pending = None
                backends_out.append({
                    "name": name,
                    "num_qubits": n_qubits,
                    "pending_jobs": pending,
                    "operational": True,
                })
            backends_out.sort(key=lambda x: (x["pending_jobs"] is None, x["pending_jobs"] or 0, x["name"]))
            usage_dict = usage if isinstance(usage, dict) else {}
            consumed_s = usage_dict.get("usage_consumed_seconds")
            limit_s = usage_dict.get("usage_limit_seconds")
            remaining_s = usage_dict.get("usage_remaining_seconds")
            if remaining_s is None and limit_s is not None and consumed_s is not None:
                try:
                    remaining_s = max(0.0, float(limit_s) - float(consumed_s))
                except (TypeError, ValueError):
                    remaining_s = None
            is_free = self._plan in ("open", "free") or self._pricing_type == "free"
            return {
                "ok": True,
                "configured": True,
                "credential_state": "live_verified",
                "plan": self._plan or "unknown",
                "is_free_plan": is_free,
                "pricing_type": self._pricing_type or ("free" if is_free else "paid"),
                "active_instance": str(active_inst or ""),
                "usage": usage_dict,
                "usage_consumed_seconds": consumed_s,
                "usage_limit_seconds": limit_s,
                "usage_remaining_seconds": remaining_s,
                "backends": backends_out,
                "per_second_usd": 0.0 if is_free else (
                    self.capability.pricing.per_second_usd
                    if self.capability.pricing.per_second_usd > 0
                    else IBM_PAYG_LIST_USD_PER_SEC
                ),
            }
        except Exception as exc:
            return {
                "ok": False,
                "configured": True,
                "credential_state": "error",
                "plan": self._plan or "unknown",
                "error": str(exc),
                "backends": [],
            }

    def _actual_usd(self, usage_seconds: float) -> float | None:
        # Open Plan has no per-second charge. Do not bill the local ledger
        # list-price dollars for free vendor time.
        if self._plan in ("open", "free") or self._pricing_type == "free":
            return 0.0
        pricing = self.capability.pricing
        per_sec = pricing.per_second_usd if (pricing.model == "per_second" and pricing.per_second_usd > 0) else 0.0
        if per_sec <= 0 and self._plan and self._plan not in ("open", "free"):
            # Paid IBM plan detected dynamically while static rate card is Open Plan:
            # bill at IBM list PAYG rate ($1.60/s) rather than silently recording $0.00 (IBM-02).
            per_sec = IBM_PAYG_LIST_USD_PER_SEC
        if per_sec <= 0:
            return None
        return round(max(1.0, float(usage_seconds)) * per_sec, 6)

    def _max_execution_seconds(self) -> int:
        import os
        raw = os.environ.get("KUBONA_IBM_MAX_EXECUTION_SECONDS", "600").strip()
        try:
            n = int(raw)
        except ValueError:
            return 600
        return min(max(n, 1), 10800)

    @staticmethod
    def _make_sampler_v2(backend):
        """Construct SamplerV2 compatible with qiskit-ibm-runtime >=0.29 (mode=) and legacy stubs (backend=)."""
        from qiskit_ibm_runtime import SamplerV2
        try:
            return SamplerV2(mode=backend)
        except TypeError:
            return SamplerV2(backend=backend)

    def _submit_ibm_runtime(self, qc, shots: int, token: str,
                            on_hardware_job=None,
                            wait_for_result: bool = True,
                            service_factory=None) -> dict[str, Any]:
        """Real IBM hardware via Qiskit Runtime (channel: ibm_quantum_platform)."""
        layout = None
        if service_factory is None:
            service = self._service(token)
            self._detect_plan(service)
            self._check_remaining_quota(service, 2.0)
            backend = self._resolve_backend(service)
            if hasattr(backend, "target"):
                try:
                    from qiskit_ibm_runtime.executor_sampler import Sampler
                    sampler = Sampler(mode=backend)
                    sampler.options.max_execution_time = self._max_execution_seconds()
                except (ImportError, ModuleNotFoundError):
                    sampler = self._make_sampler_v2(backend)
                original = qc
                chosen = self._calibrated_initial_layout(original, backend)
                qc = self._transpile_for_backend(original, backend, chosen)
                layout = self._layout_summary(original, qc)
                if layout is not None:
                    layout["quality"] = self._layout_quality(chosen, backend)
                self._validate_job_limits(qc, shots, backend)
            else:
                # Test/older stub that does not expose BackendV2.target.
                sampler = self._make_sampler_v2(backend)
                layout = None
        else:
            service = service_factory(token)
            backend = self._resolve_backend(service)
            if hasattr(backend, "target"):
                original = qc
                chosen = self._calibrated_initial_layout(original, backend)
                qc = self._transpile_for_backend(original, backend, chosen)
                layout = self._layout_summary(original, qc)
                if layout is not None:
                    layout["quality"] = self._layout_quality(chosen, backend)
                self._validate_job_limits(qc, shots, backend)
            if hasattr(service, "sampler"):
                sampler = service.sampler(backend)
            else:
                sampler = self._make_sampler_v2(backend)
        job = sampler.run([qc], shots=shots)
        job_id = str(job.job_id())
        # Durable pin before the result wait and before any ack. The
        # callback remains for the in-process job store.
        from kubona.hardware_pin import persist_vendor_job
        persist_vendor_job(job_id)
        if on_hardware_job is not None:
            on_hardware_job(job_id)
        if not wait_for_result:
            return {
                "status": "running",
                "deferred": True,
                "shots": shots,
                "backend": getattr(backend, "name", str(backend)),
                "job_id": job_id,
                "hardware_job_id": job_id,
                "hardware": True,
                "channel": self._channel(),
                "layout": layout,
            }
        result = job.result()
        counts = _extract_pub_counts(result[0])
        out: dict[str, Any] = {
            "counts": counts, "shots": shots,
            "backend": getattr(backend, "name", self.backend_name),
            "job_id": job_id, "hardware": True,
            "channel": self._channel(), "layout": layout,
        }
        warnings: list[str] = []
        try:
            cal_snap = _snapshot_from_properties(
                backend.properties(),
                str(getattr(backend, "name", self.backend_name or "")),
            )
            if cal_snap:
                out["calibration"] = cal_snap
        except Exception as exc:
            _record_warning(warnings, "calibration_snapshot", exc)
        try:
            usage = _extract_usage_seconds(job, retry_attempts=0 if service_factory is not None else 4)
            if usage is not None:
                out["usage_seconds"] = float(usage)
                actual = self._actual_usd(float(usage))
                if actual is not None:
                    out["actual_usd"] = actual
        except Exception as exc:
            _record_warning(warnings, "usage_seconds", exc)
        if warnings:
            out["warnings"] = warnings
        return out

    def submit_batch(self, qasm_list: list[str], shots: int = 4096,
                     seed: int = 7, service_factory=None,
                     shots_per_circuit: list[int] | None = None,
                     already_transpiled: bool = False,
                     initial_layout: list[int] | None = None,
                     wait_for_result: bool = True,
                     dry_run: bool = False,
                     use_session: bool = False) -> dict[str, Any]:
        """Submit multiple measurement circuits as one Runtime job.

        This is the provider primitive behind one governed hardware experiment:
        one vendor job id, one usage reading, one settlement. It is explicitly
        job/batch mode (Open Plan compatible), never a session.

        When ``shots_per_circuit`` is provided with heterogeneous shot counts,
        realizes per-circuit budgets via bounded GCD uniform-shot replication
        (``<= 64`` expanded PUBs to minimize Runtime compilation overhead) and
        count merging. When ``already_transpiled=True``, submits pre-compiled
        ISA circuits verbatim (preserving 100% identical virtual-RZ schedules).
        """
        self._ensure_ready()
        if not isinstance(qasm_list, list) or not qasm_list:
            raise ProviderError("hardware batch needs at least one circuit")
        if not isinstance(shots, int) or isinstance(shots, bool) or shots < 1:
            raise ProviderError(f"shots must be an integer >= 1, got {shots!r}")
        resolved_shots: list[int] | None = None
        if shots_per_circuit is not None:
            if not isinstance(shots_per_circuit, list) or len(shots_per_circuit) != len(qasm_list):
                raise ProviderError(
                    f"shots_per_circuit length ({len(shots_per_circuit) if isinstance(shots_per_circuit, list) else 'invalid'}) "
                    f"must match qasm_list length ({len(qasm_list)})"
                )
            resolved_shots = []
            for s in shots_per_circuit:
                if not isinstance(s, int) or isinstance(s, bool) or s < 1:
                    raise ProviderError(f"shots_per_circuit entries must be ints >= 1, got {s!r}")
                resolved_shots.append(int(s))
        token = self._credential()
        if not token:
            raise ProviderError("cannot submit hardware batch without credentials: KUBONA_IBM_QISKIT_TOKEN unset")
        try:
            from qiskit import qasm2
        except ImportError as e:
            raise ProviderError(f"qiskit qasm2 unavailable: {e}")
        service = self._service(token, service_factory)
        self._detect_plan(service)
        est_sec = max(2.0, float(len(qasm_list)) * max(1.0, float(shots) / 4096.0) * 0.6)
        if not dry_run:
            self._check_remaining_quota(service, est_sec)
        backend = self._resolve_backend(service)
        session_ctx = None
        mode_target = backend
        if use_session:
            if self._plan in ("open", "free") or self._pricing_type == "free":
                raise ProviderError("IBM Runtime Session mode is forbidden on Open Plan; use Job Mode")
            try:
                from qiskit_ibm_runtime import Session
                session_ctx = Session(backend=backend, max_time=self._max_execution_seconds())
                mode_target = session_ctx
            except Exception as exc:
                raise ProviderError(f"failed to open paid IBM Session: {exc}") from exc
        try:
            from qiskit_ibm_runtime.executor_sampler import Sampler
            sampler = Sampler(mode=mode_target)
        except (ImportError, ModuleNotFoundError):
            try:
                from qiskit_ibm_runtime import SamplerV2 as Sampler
                try:
                    sampler = Sampler(mode=mode_target)
                except TypeError:
                    sampler = Sampler(backend=mode_target)
            except (ImportError, ModuleNotFoundError) as e:
                if session_ctx is not None:
                    session_ctx.close()
                raise ProviderError(f"qiskit-ibm-runtime not installed: {e}")
        # G2 + Phase 0: explicitly configure XY4 ALAP dynamical decoupling and
        # active-accum gate + measurement Pauli twirling with deterministic
        # randomization counts so Runtime never falls back to unconfigured defaults.
        batch_warnings: list[str] = []
        error_suppression: dict[str, Any] = {
            "dynamical_decoupling": False,
            "dynamical_decoupling_sequence": None,
            "dynamical_decoupling_scheduling": None,
            "dynamical_decoupling_slack": None,
            "gate_twirling": False,
            "measure_twirling": False,
            "twirling_strategy": None,
            "twirling_num_randomizations": None,
        }
        opts = getattr(sampler, "options", None)
        if opts is not None:
            if hasattr(opts, "max_execution_time"):
                try:
                    opts.max_execution_time = self._max_execution_seconds()
                except Exception as exc:
                    _record_warning(batch_warnings, "max_execution_time", exc)
            dd = getattr(opts, "dynamical_decoupling", None)
            if dd is not None and hasattr(dd, "enable"):
                try:
                    dd.enable = True
                    if hasattr(dd, "sequence_type"):
                        dd.sequence_type = "XY4"
                    if hasattr(dd, "scheduling_method"):
                        dd.scheduling_method = "alap"
                        error_suppression["dynamical_decoupling_scheduling"] = "alap"
                    if hasattr(dd, "extra_slack_distribution"):
                        dd.extra_slack_distribution = "middle"
                        error_suppression["dynamical_decoupling_slack"] = "middle"
                    error_suppression["dynamical_decoupling"] = True
                    error_suppression["dynamical_decoupling_sequence"] = "XY4"
                except Exception as exc:
                    _record_warning(batch_warnings, "dynamical_decoupling_options", exc)
            tw = getattr(opts, "twirling", None)
            if tw is not None:
                try:
                    if hasattr(tw, "enable_gates"):
                        tw.enable_gates = True
                        error_suppression["gate_twirling"] = True
                    if hasattr(tw, "enable_measure"):
                        tw.enable_measure = True
                        error_suppression["measure_twirling"] = True
                    if hasattr(tw, "strategy"):
                        tw.strategy = "active-accum"
                        error_suppression["twirling_strategy"] = "active-accum"
                    # Explicitly pin randomization count (32 twirls per PUB keeps
                    # coherent-to-Pauli averaging tight without inflating QPU time).
                    if hasattr(tw, "num_randomizations"):
                        n_rand = 32 if int(shots) >= 1024 else 16
                        tw.num_randomizations = n_rand
                        error_suppression["twirling_num_randomizations"] = n_rand
                except Exception as exc:
                    _record_warning(batch_warnings, "twirling_options", exc)
        circuits = []
        layout = None
        layout_quality = None
        transpile_meta = None
        transpile_samples: list[dict[str, int]] = []
        cached_layouts: dict[int, list[int] | None] = {}
        for idx_c, qasm in enumerate(qasm_list):
            qc = qasm2.loads(str(qasm))
            original = qc
            if hasattr(backend, "target"):
                if already_transpiled:
                    chosen = list(initial_layout) if initial_layout is not None else None
                    qc = self._complete_isa_circuit(original, backend, chosen)
                else:
                    n_q = int(original.num_qubits)
                    if initial_layout is not None and len(initial_layout) == n_q:
                        chosen = list(initial_layout)
                    else:
                        if n_q not in cached_layouts:
                            cached_layouts[n_q] = self._calibrated_initial_layout(original, backend)
                        chosen = cached_layouts[n_q]
                    qc = self._transpile_for_backend(original, backend, chosen)
                if layout is None:
                    layout = self._layout_summary(original, qc)
                    if layout is None and chosen is not None:
                        layout = {
                            "initial": {str(i): int(p) for i, p in enumerate(chosen)},
                            "final": {},
                            "physical_qubits": [int(p) for p in chosen],
                        }
                    if layout_quality is None:
                        phys = layout.get("physical_qubits") if isinstance(layout, dict) else chosen
                        layout_quality = self._layout_quality(phys, backend)
                try:
                    def _twoq(circuit):
                        return sum(
                            1 for inst in circuit.data
                            if len(inst.qubits) >= 2
                            and str(getattr(inst.operation, "name", "")) not in ("barrier", "measure", "reset")
                        )

                    def _oneq_pulses(circuit):
                        return sum(
                            1 for inst in circuit.data
                            if len(inst.qubits) == 1
                            and str(getattr(inst.operation, "name", "")) in ("sx", "x", "rx", "ry", "u", "u2", "u3")
                        )
                    transpile_samples.append({
                        "logical_depth": int(original.depth()),
                        "logical_two_qubit_gates": int(_twoq(original)),
                        "transpiled_depth": int(qc.depth()),
                        "transpiled_two_qubit_gates": int(_twoq(qc)),
                        "transpiled_one_qubit_pulses": int(_oneq_pulses(qc)),
                    })
                except Exception as exc:
                    _record_warning(batch_warnings, f"transpile_metrics_circuit_{idx_c}", exc)
            circuit_shots = resolved_shots[idx_c] if resolved_shots is not None else shots
            self._validate_job_limits(qc, circuit_shots, backend)
            circuits.append(qc)
        if transpile_samples:
            transpile_meta = {
                "circuits": len(transpile_samples),
                "already_transpiled": bool(already_transpiled),
                "min_transpiled_depth": min(s["transpiled_depth"] for s in transpile_samples),
                "max_transpiled_depth": max(s["transpiled_depth"] for s in transpile_samples),
                "min_transpiled_two_qubit_gates": min(s["transpiled_two_qubit_gates"] for s in transpile_samples),
                "max_transpiled_two_qubit_gates": max(s["transpiled_two_qubit_gates"] for s in transpile_samples),
                "per_circuit_depth": [s["transpiled_depth"] for s in transpile_samples],
                "per_circuit_two_qubit_gates": [s["transpiled_two_qubit_gates"] for s in transpile_samples],
                "per_circuit_one_qubit_pulses": [s["transpiled_one_qubit_pulses"] for s in transpile_samples],
                "first": transpile_samples[0],
            }
        expanded_reps: list[int] | None = None
        pub_base_shots: int | None = None
        if resolved_shots is not None and len(set(resolved_shots)) > 1:
            # IBM qiskit_ibm_runtime executor_sampler enforces uniform shots across
            # PUBs in one job. Cap expanded PUBs at <= 64 (previously 400 -> 152 PUBs
            # wasting ~3.5x Runtime wall-clock framing overhead on Heron).
            max_pubs = max(64, len(circuits))
            base = math.gcd(*resolved_shots)
            if base < 1 or sum(s // base for s in resolved_shots) > max_pubs:
                # Choose clean base shots so sum(reps) <= max_pubs while honoring ratios
                raw_base = max(1, int(math.ceil(sum(resolved_shots) / float(max_pubs))))
                # Round up to nearest multiple of 512 when feasible for clean twirl binning
                base = int(math.ceil(raw_base / 512.0)) * 512 if raw_base >= 512 else raw_base
                expanded_reps = [max(1, int(round(s / float(base)))) for s in resolved_shots]
            else:
                expanded_reps = [s // base for s in resolved_shots]
            pub_base_shots = int(base)
            expanded_circuits: list[Any] = []
            for qc_item, reps in zip(circuits, expanded_reps):
                expanded_circuits.extend([qc_item] * reps)
            if dry_run:
                if session_ctx is not None:
                    session_ctx.close()
                isa_2q = transpile_meta.get("max_transpiled_two_qubit_gates") if isinstance(transpile_meta, dict) else None
                isa_d = transpile_meta.get("max_transpiled_depth") if isinstance(transpile_meta, dict) else None
                phys_layout = layout.get("physical_qubits") if isinstance(layout, dict) else layout
                return {
                    "success": True,
                    "dry_run": True,
                    "counts": [],
                    "shots": shots,
                    "seed": seed,
                    "backend": getattr(backend, "name", self.backend_name),
                    "hardware": True,
                    "channel": self._channel(),
                    "layout": layout,
                    "physical_layout": phys_layout,
                    "layout_quality": layout_quality,
                    "transpile": transpile_meta,
                    "isa_two_qubit_gates": isa_2q,
                    "isa_depth": isa_d,
                    "error_suppression": error_suppression,
                    "plan": self._plan,
                    "estimated_seconds": est_sec,
                    "estimated_usd": self._actual_usd(est_sec),
                    "actual_usd": 0.0,
                    "expanded_pubs": len(expanded_circuits),
                }
            job = sampler.run(expanded_circuits, shots=pub_base_shots)
        else:
            uniform_shots = resolved_shots[0] if resolved_shots is not None else shots
            if dry_run:
                if session_ctx is not None:
                    session_ctx.close()
                isa_2q = transpile_meta.get("max_transpiled_two_qubit_gates") if isinstance(transpile_meta, dict) else None
                isa_d = transpile_meta.get("max_transpiled_depth") if isinstance(transpile_meta, dict) else None
                phys_layout = layout.get("physical_qubits") if isinstance(layout, dict) else layout
                return {
                    "success": True,
                    "dry_run": True,
                    "counts": [],
                    "shots": shots,
                    "seed": seed,
                    "backend": getattr(backend, "name", self.backend_name),
                    "hardware": True,
                    "channel": self._channel(),
                    "layout": layout,
                    "physical_layout": phys_layout,
                    "layout_quality": layout_quality,
                    "transpile": transpile_meta,
                    "isa_two_qubit_gates": isa_2q,
                    "isa_depth": isa_d,
                    "error_suppression": error_suppression,
                    "plan": self._plan,
                    "estimated_seconds": est_sec,
                    "estimated_usd": self._actual_usd(est_sec),
                    "actual_usd": 0.0,
                    "expanded_pubs": len(circuits),
                }
            job = sampler.run(circuits, shots=uniform_shots)
        job_id = str(job.job_id())
        from kubona.hardware_pin import persist_vendor_batch, persist_vendor_job
        persist_vendor_job(job_id)
        pub_layout = {
            "n_circuits": len(circuits),
            "shots": int(shots),
            "expanded_reps": list(expanded_reps) if expanded_reps is not None else None,
            "pub_base_shots": pub_base_shots,
            "shots_per_circuit": resolved_shots,
            "already_transpiled": bool(already_transpiled),
            "layout": layout,
        }
        persist_vendor_batch(job_id, pub_layout)
        if not wait_for_result:
            # D-05: deferred mode returns the vendor handle immediately; the Go
            # runner persists it and polls QuantumJobStatus until DONE, where
            # poll_hardware_job merges every PUB back onto its logical circuit.
            return {
                "success": True,
                "deferred": True,
                "status": "queued",
                "counts": [],
                "shots": shots,
                "seed": seed,
                "backend": getattr(backend, "name", self.backend_name),
                "job_id": job_id,
                "hardware_job_id": job_id,
                "hardware": True,
                "channel": self._channel(),
                "layout": layout,
                "layout_quality": layout_quality,
                "transpile": transpile_meta,
                "error_suppression": error_suppression,
                "plan": self._plan,
                "pub_layout": pub_layout,
            }
        try:
            result = job.result()
            counts_out = []
            if expanded_reps is not None:
                cursor = 0
                for reps in expanded_reps:
                    merged: dict[str, int] = {}
                    for _ in range(reps):
                        pub_counts_i = _extract_pub_counts(result[cursor])
                        cursor += 1
                        for bs, v in pub_counts_i.items():
                            merged[bs] = merged.get(bs, 0) + int(v)
                    counts_out.append(merged)
            else:
                for i in range(len(circuits)):
                    counts_out.append(_extract_pub_counts(result[i]))
        except Exception as e:  # noqa: BLE001 — vendor result is data
            raise ProviderError(f"hardware batch result read failed for job {job_id!r}: {e}")
        finally:
            if session_ctx is not None:
                try:
                    session_ctx.close()
                except Exception:
                    pass
        out: dict[str, Any] = {
            "success": True,
            "counts": counts_out,
            "shots": shots,
            "seed": seed,
            "backend": getattr(backend, "name", self.backend_name),
            "job_id": job_id,
            "hardware_job_id": job_id,
            "hardware": True,
            "channel": self._channel(),
            "layout": layout,
            "layout_quality": layout_quality,
            "transpile": transpile_meta,
            "error_suppression": error_suppression,
            "plan": self._plan,
        }
        if resolved_shots is not None:
            out["shots_per_circuit"] = (
                [int(r * pub_base_shots) for r in expanded_reps]
                if (expanded_reps is not None and pub_base_shots is not None)
                else resolved_shots
            )
            if expanded_reps is not None and pub_base_shots is not None:
                out["pub_base_shots"] = pub_base_shots
                out["expanded_pubs"] = int(sum(expanded_reps))
        try:
            bname = str(getattr(backend, "name", self.backend_name or ""))
            props = backend.properties() if hasattr(backend, "properties") else None
            cal_snap = _snapshot_from_properties(props, bname) if props is not None else None
            if cal_snap is None or not cal_snap.get("per_qubit"):
                t_snap = _snapshot_from_target(getattr(backend, "target", None), bname)
                if cal_snap is None:
                    cal_snap = t_snap
                elif t_snap and t_snap.get("per_qubit"):
                    cal_snap["per_qubit"] = t_snap["per_qubit"]
            if cal_snap:
                out["calibration"] = cal_snap
        except Exception as exc:
            _record_warning(batch_warnings, "batch_calibration_snapshot", exc)
        try:
            usage = _extract_usage_seconds(job, retry_attempts=0 if service_factory is not None else 4)
            if usage is not None:
                out["usage_seconds"] = float(usage)
                actual = self._actual_usd(float(usage))
                if actual is not None:
                    out["actual_usd"] = actual
        except Exception as exc:
            _record_warning(batch_warnings, "batch_usage_seconds", exc)
        if batch_warnings:
            out["warnings"] = batch_warnings
        return out

    def poll_hardware_job(self, hardware_job_id: str, service_factory=None) -> dict[str, Any]:
        """Non-blocking vendor status poll for an IBM Runtime job."""
        if not hardware_job_id or not str(hardware_job_id).strip():
            raise ProviderError("hardware_job_id is required")
        token = self._credential()
        if not token:
            raise ProviderError(
                "cannot poll without credentials: KUBONA_IBM_QISKIT_TOKEN unset"
            )
        try:
            service = self._service(token, service_factory)
            self._detect_plan(service)
            job = service.job(hardware_job_id)
            raw_status = job.status()
        except ImportError as e:
            raise ProviderError(f"qiskit-ibm-runtime not installed: {e}")
        except Exception as e:  # noqa: BLE001
            raise ProviderError(f"ibm status poll failed for job {hardware_job_id!r}: {e}")

        status_str = getattr(raw_status, "name", str(raw_status)).strip().lower()
        if status_str in ("done", "completed"):
            try:
                result = job.result()
                try:
                    n_pubs = len(result)
                except TypeError:
                    n_pubs = 1
                pub_counts: list[dict[str, int]] = []
                for idx in range(n_pubs):
                    pub_counts.append(_extract_pub_counts(result[idx]))
                counts: dict[str, int] = {}
                for pub_counts_i in pub_counts:
                    for key, value in pub_counts_i.items():
                        counts[key] = counts.get(key, 0) + int(value)
            except Exception as e:  # noqa: BLE001
                raise ProviderError(
                    f"ibm job {hardware_job_id!r} reported {status_str} but result read failed: {e}"
                )
            from kubona.hardware_pin import load_vendor_batch
            pub_layout = load_vendor_batch(hardware_job_id)
            counts_per_circuit: list[dict[str, int]] | None = None
            reps = (pub_layout or {}).get("expanded_reps")
            if pub_layout and isinstance(reps, list) and reps:
                counts_per_circuit = []
                cursor = 0
                for rep in reps:
                    merged: dict[str, int] = {}
                    for _ in range(int(rep)):
                        if cursor >= len(pub_counts):
                            break
                        for key, value in pub_counts[cursor].items():
                            merged[key] = merged.get(key, 0) + int(value)
                        cursor += 1
                    counts_per_circuit.append(merged)
            elif pub_layout and int(pub_layout.get("n_circuits") or 0) == len(pub_counts):
                counts_per_circuit = list(pub_counts)
            poll_warnings: list[str] = []
            backend_name = self.backend_name
            try:
                backend_obj = getattr(job, "backend", None)
                if callable(backend_obj):
                    backend_obj = backend_obj()
                backend_name = getattr(backend_obj, "name", backend_name)
            except Exception as exc:  # noqa: BLE001 — a display label must not fail settlement
                _record_warning(poll_warnings, "poll_backend_label", exc)
            result = {
                "status": "completed",
                "vendor_status": status_str,
                "hardware_job_id": hardware_job_id,
                "result": {
                    "counts": counts,
                    "pub_counts": pub_counts,
                    "counts_per_circuit": counts_per_circuit,
                    "pub_layout": pub_layout,
                    "backend": backend_name,
                    "job_id": hardware_job_id,
                    "hardware": True,
                    "channel": self._channel(),
                },
            }
            try:
                usage = _extract_usage_seconds(job, retry_attempts=0 if service_factory is not None else 4)
                if usage is not None:
                    result["result"]["usage_seconds"] = float(usage)
                    actual = self._actual_usd(float(usage))
                    if actual is not None:
                        result["result"]["actual_usd"] = actual
            except Exception as exc:
                _record_warning(poll_warnings, "poll_usage_seconds", exc)
            if poll_warnings:
                result["warnings"] = poll_warnings
            return result
        if status_str in ("error", "failed"):
            err_fn = getattr(job, "error_message", None)
            err_msg = err_fn() if callable(err_fn) else err_fn
            out = {
                "status": "failed",
                "vendor_status": status_str,
                "hardware_job_id": hardware_job_id,
                "error": str(err_msg or f"ibm runtime job {hardware_job_id} failed ({status_str})"),
            }
            fail_warnings: list[str] = []
            try:
                usage = _extract_usage_seconds(job)
                if usage is not None:
                    out["usage_seconds"] = float(usage)
                    actual = self._actual_usd(float(usage))
                    if actual is not None:
                        out["actual_usd"] = actual
            except Exception as exc:
                _record_warning(fail_warnings, "failed_job_usage_seconds", exc)
            if fail_warnings:
                out["warnings"] = fail_warnings
            return out
        if status_str in ("cancelled", "canceled"):
            out = {
                "status": "cancelled",
                "vendor_status": status_str,
                "hardware_job_id": hardware_job_id,
            }
            cancel_warnings: list[str] = []
            try:
                usage = _extract_usage_seconds(job)
                if usage is not None:
                    out["usage_seconds"] = float(usage)
                    actual = self._actual_usd(float(usage))
                    if actual is not None:
                        out["actual_usd"] = actual
            except Exception as exc:
                _record_warning(cancel_warnings, "cancelled_job_usage_seconds", exc)
            if cancel_warnings:
                out["warnings"] = cancel_warnings
            return out
        return {
            "status": "running",
            "vendor_status": status_str,
            "hardware_job_id": hardware_job_id,
        }

    def health(self) -> dict[str, Any]:
        return {"provider": self.capability.provider, "ready": self._ready,
                "hardware_ready": self._credential() is not None and bool(self.backend_name)}

    def vendor_plan(self) -> dict[str, Any] | None:
        """Authenticated vendor plan/pricing posture, or None when unknown.

        Pre-dispatch estimates use this to distinguish an Open Plan/free
        instance from pay-as-you-go list price. Missing credentials or an
        unreadable instance list returns None (never a guessed free plan).
        """
        token = self._credential()
        if not token:
            return None
        try:
            service = self._service(token)
            self._detect_plan(service)
            if not self._plan and not self._pricing_type:
                return None
            return {"plan": self._plan, "pricing_type": self._pricing_type,
                    "free": self._plan in ("open", "free") or self._pricing_type == "free"}
        except Exception as exc:
            logger.warning("qiskit_provider vendor_plan lookup failed: %s", exc)
            return None

    def queue_snapshot(self) -> dict[str, Any] | None:
        """Live vendor queue depth, or None when unmeasurable.

        IBM exposes ``pending_jobs`` but no public job ETA; the bridge returns
        the measured queue depth and an explicit unknown/reason for ETA. It
        never invents seconds from a pending count.
        """
        try:
            token = self._credential()
            if not token:
                return None
            service = self._service(token)
            backend = self._resolve_backend(service)
            status = backend.status()
            return {
                "backend": str(backend.name),
                "pending_jobs": int(status.pending_jobs),
                "operational": bool(status.operational),
                "status": str(getattr(status, "status_msg", "") or ""),
                "eta_seconds": None,
                "eta_reason": "vendor does not expose a public job ETA",
                "source": "live-backend-status",
            }
        except Exception as exc:
            logger.warning("qiskit_provider queue_snapshot lookup failed: %s", exc)
            return None

    def calibration_snapshot(self) -> dict[str, Any] | None:
        """Live backend calibration medians (Q-14), or None when unmeasurable.

        Best-effort read of backend.properties(); any failure (no credential,
        stale backend name, network error, missing package) returns None —
        unknown, never a fabricated number.
        """
        try:
            token = self._credential()
            if not token or not self.backend_name:
                return None
            service = self._service(token)
            backend = self._resolve_backend(service)
            props = backend.properties()
            if props is None:
                return None
            return _snapshot_from_properties(props, backend.name)
        except Exception as exc:
            logger.warning("qiskit_provider calibration_snapshot lookup failed: %s", exc)
            return None
