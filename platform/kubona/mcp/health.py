"""MCP capability/sidecar health discovery (E-02, E-13, E-18).

Served as the ``kubona://health`` MCP resource. Read-only: reports configured
availability and optional dependencies without leaking secret values or
network-probing external services.
"""

from __future__ import annotations

import importlib.util
import json
import os
import shutil
from pathlib import Path
from typing import Any

from kubona.safety import is_airgapped

SUPPORTED_PROTOCOL_VERSIONS = ("2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28")

_SERVER_DEPENDENCIES: dict[str, list[str]] = {
    "compiler": ["qir-core", "qiskit"],
    "control": ["kubonad", "supervisor"],
    "cost": ["kubonad", "ledger"],
    "crypto_audit": ["contracts"],
    "execution": ["quantum-bridge", "sandbox", "kubonad"],
    "literature": ["lacuna"],
    "provenance": ["kubonad", "ledger"],
    "science": ["quantum-bridge", "kubonad", "chemistry-worker"],
    "world": ["kubonad", "atlas"],
}

_TOOL_DEPENDENCIES: dict[str, list[str]] = {
    "execution/run_zne_job": ["quantum-bridge"],
    "science/get_classical_anchor": ["quantum-bridge", "pyscf"],
    "science/run_experiment": ["quantum-bridge"],
    "science/run_chemistry_worker_batch": ["chemistry-worker"],
    "science/run_chemistry_qpe": ["chemistry-worker"],
    "science/run_qec_chemistry": ["stim"],
    "science/fit_chemistry_mlip": ["numpy"],
    "science/run_chemistry_qse": ["numpy"],
    "science/run_chemistry_aimd": ["chemistry-worker"],
    "science/run_chemistry_nmr": ["chemistry-worker", "pyscf"],
    "science/run_chemistry_pbc_dft": ["chemistry-worker"],
    "science/run_chemistry_plane_wave_dft": ["chemistry-worker"],
    "science/build_chemistry_publication": ["chemistry-worker"],
    "science/verify_chemistry_publication": ["chemistry-worker"],
    "compiler/lower_circuit": ["qir-core"],
    "compiler/compile_circuit": ["qir-core", "qiskit"],
    "world/world_look": ["atlas"],
    "world/world_probe": ["atlas"],
    "world/world_anchor": ["atlas"],
    "world/world_gaze": ["atlas"],
    "world/world_summon": ["atlas"],
    "world/world_handoff": ["atlas"],
    "world/world_replay": ["atlas"],
}


def _command(name: str) -> bool:
    return shutil.which(name) is not None


def _module(name: str) -> bool:
    try:
        return importlib.util.find_spec(name) is not None
    except (ImportError, ValueError):
        return False


def _env_set(*names: str) -> bool:
    return any(bool((os.environ.get(n) or "").strip()) for n in names)


def sidecar_health() -> dict[str, Any]:
    """Current availability of optional sidecars/dependencies (no secret values)."""
    from kubona.literature.lacuna import is_lacuna_enabled

    airgapped = is_airgapped()
    fixture = (os.environ.get("KUBONA_LACUNA_FIXTURE") or "").strip()
    fixture_exists = bool(fixture) and Path(fixture).is_file()
    cache_path = Path(os.environ.get("KUBONA_STATE_DIR") or Path.home() / ".kubona") / "literature_cache.db"
    cache_entries = 0
    if cache_path.is_file():
        try:
            import sqlite3
            with sqlite3.connect(f"file:{cache_path}?mode=ro", uri=True) as conn:
                row = conn.execute("SELECT COUNT(*) FROM literature_cache").fetchone()
                cache_entries = int(row[0]) if row else 0
        except Exception:
            cache_entries = 0
    lacuna_enabled = is_lacuna_enabled()
    offline_cache = (os.environ.get("KUBONA_LACUNA_OFFLINE_CACHE") or "").strip().lower() in ("1", "true", "yes") or (fixture_exists and lacuna_enabled)
    literature_available = (lacuna_enabled and not airgapped) or offline_cache
    reason = None
    if airgapped:
        reason = "sovereign air-gap is engaged"
    elif not lacuna_enabled and not offline_cache:
        reason = "KUBONA_LACUNA_ENABLED is not set (default-off literature sidecar)"
    enablement = []
    if not literature_available:
        if not lacuna_enabled:
            enablement.append("set KUBONA_LACUNA_ENABLED=1")
        if airgapped:
            enablement.append("disable the runtime air-gap only for the authorized isolated run")
        enablement.extend(["optionally set KUBONA_LACUNA_FIXTURE=/path/to/fixture.json for offline mode", "or KUBONA_LACUNA_OFFLINE_CACHE=1 to serve the local TTL cache only"])

    docker = _command("docker")
    qir_binary = _env_set("KUBONA_QIR_CORE", "KUBONA_QIR_CORE_BIN") or _command("qir-core")
    sidecars = {
        "kubonad": {
            "available": bool((os.environ.get("KUBONA_API_URL") or "").strip() or _command("kubonad")),
            "configured": bool((os.environ.get("KUBONA_API_URL") or "").strip()),
            "api_url": (os.environ.get("KUBONA_API_URL") or "http://127.0.0.1:8080").rstrip("/"),
        },
        "quantum-bridge": {
            "available": bool((os.environ.get("KUBONA_BRIDGE_SOCKET") or "").strip() or _command("kubona")),
            "configured": bool((os.environ.get("KUBONA_BRIDGE_SOCKET") or "").strip()),
        },
        "lacuna": {
            "available": literature_available,
            "enabled": lacuna_enabled and not airgapped,
            "air_gapped": airgapped,
            "disabled_reason": reason,
            "enablement_steps": enablement,
            "endpoint_configured": bool((os.environ.get("KUBONA_LACUNA_ENDPOINT") or "").strip()),
            "offline_cache_enabled": offline_cache,
            "fixture_configured": fixture_exists,
            "cache_path": str(cache_path),
            "cache_entries": cache_entries,
            "cache_ttl_hours": 24,
            "required_env": ["KUBONA_LACUNA_ENABLED=1", "air-gap off (or offline cache/fixture mode)"],
        },
        "sandbox": {
            "available": docker,
            "docker_present": docker,
            "image": (os.environ.get("KUBONA_SANDBOX_IMAGE") or "kubona-quantum-runner:1.2.0"),
        },
        "worker-commands": (lambda: {
            "available": qir_binary or _command("cadical") or _command("drat-trim"),
            "qir_core": qir_binary,
            "lean": _command("lean"),
            "lake": _command("lake"),
            "cadical": _command("cadical") or _command("kissat"),
            "drat_trim": _command("drat-trim"),
            "llvm_verifier_configured": bool((os.environ.get("KUBONA_LLVM_VERIFIER") or "").strip()),
            "llvm_verifier_available": bool(
                (os.environ.get("KUBONA_LLVM_VERIFIER") or "").strip()
                and shutil.which((os.environ.get("KUBONA_LLVM_VERIFIER") or "").strip())
            ),
            "llvm_as": _command("llvm-as"),
            "opt": _command("opt"),
            "docker": docker,
        })(),
        "python-packages": {
            "available": _module("numpy") and _module("qiskit"),
            "numpy": _module("numpy"),
            "scipy": _module("scipy"),
            "qiskit": _module("qiskit"),
            "qiskit_aer": _module("qiskit_aer"),
            "pyscf": _module("pyscf"),
            "stim": _module("stim"),
            "pymatching": _module("pymatching"),
            "trexio": _module("trexio"),
            "torch": _module("torch"),
            "rdkit": _module("rdkit"),
            "pennylane": _module("pennylane"),
        },
        "atlas": {
            "available": _env_set("WORLDLABS_API_KEY", "ATLAS_API_KEY", "KUBONA_ATLAS_API_KEY"),
            "configured": _env_set("WORLDLABS_API_KEY", "ATLAS_API_KEY", "KUBONA_ATLAS_API_KEY"),
        },
        "qpu-providers": {
            "available": _env_set("KUBONA_IBM_QUANTUM_TOKEN", "QISKIT_IBM_TOKEN") or _env_set("DWAVE_API_TOKEN") or _env_set("IQM_TOKEN"),
            "ibm": {"configured": _env_set("KUBONA_IBM_QUANTUM_TOKEN", "QISKIT_IBM_TOKEN"), "spend_gate": "mandate + positive budget required"},
            "dwave": {"configured": _env_set("DWAVE_API_TOKEN")},
            "iqm": {"configured": _env_set("IQM_TOKEN")},
            "spend_note": "QPU dispatch remains $0 by default; requires explicit mandate and operator approval",
        },
        "llm": {
            "available": True,
            "configured_provider": (os.environ.get("KUBONA_LLM_PROVIDER") or "local-default").strip(),
            "cloud_enabled": (os.environ.get("KUBONA_LLM_CLOUD") or "0").strip().lower() in ("1", "true", "yes"),
            "max_tokens": (os.environ.get("KUBONA_LLM_MAX_TOKENS") or "").strip() or None,
        },
    }
    return {
        "ok": True,
        "air_gapped": airgapped,
        "sidecars": sidecars,
        "supported_protocol_versions": list(SUPPORTED_PROTOCOL_VERSIONS),
    }


def _contract_path() -> Path:
    env = (os.environ.get("KUBONA_CONTRACTS_DIR") or "").strip()
    if env:
        return Path(env) / "mcp-catalog.json"
    return Path(__file__).resolve().parents[2] / "contracts" / "mcp-catalog.json"


def tool_health() -> dict[str, Any]:
    """Per-server/per-tool profile, scope and optional-dependency matrix."""
    from kubona.mcp.unified import PROFILES, _profile_allows
    from kubona.security.policy import TOOL_SCOPES

    catalog_path = _contract_path()
    tools: list[dict[str, Any]] = []
    if catalog_path.is_file():
        try:
            for item in json.loads(catalog_path.read_text(encoding="utf-8")).get("tools", []):
                server = str(item.get("server") or "")
                name = str(item.get("name") or "")
                key = f"{server}/{name}"
                profiles = [p for p in PROFILES if _profile_allows(p, server, name)]
                deps = sorted(set(_SERVER_DEPENDENCIES.get(server, [])) | set(_TOOL_DEPENDENCIES.get(key, [])))
                tools.append({
                    "server": server,
                    "name": name,
                    "profiles": profiles,
                    "required_scopes": list(TOOL_SCOPES.get(key, [])),
                    "optional_dependencies": deps,
                    "trust_property": item.get("trust_property"),
                    "error_codes": list(item.get("error_codes") or []),
                })
        except (OSError, ValueError):
            tools = []
    servers: dict[str, dict[str, Any]] = {}
    for t in tools:
        servers.setdefault(t["server"], {"tools": [], "profiles": set()})
        servers[t["server"]]["tools"].append(t["name"])
        servers[t["server"]]["profiles"].update(t["profiles"])
    for name, meta in servers.items():
        meta["profiles"] = sorted(meta["profiles"])
        meta["dependencies"] = _SERVER_DEPENDENCIES.get(name, [])
    health = sidecar_health()
    return {
        "ok": True,
        "contract": "kubona.mcp.health/v1",
        "supported_protocol_versions": list(SUPPORTED_PROTOCOL_VERSIONS),
        "protocol_compatibility": {
            "2025-11-25": {
                "transport": "streamable-http",
                "handshake": "initialize (server negotiates <= 2025-11-25)",
                "tasks_extension": "evaluated: not advertised as a core dependency; long-running chemistry/QEC jobs use polling (submit_job wait=false -> get_job_status -> cancel_job), which maps directly to task poll/cancel semantics without a breaking wire change",
            },
            "2026-07-28": {
                "transport": "streamable-http",
                "handshake": "none: stateless per-request `_meta` envelope (`io.modelcontextprotocol/protocolVersion`, clientInfo, clientCapabilities) and MCP-Protocol-Version/MCP-Method headers",
                "tasks_extension": "not part of the stateless core; polling job tools are normative (`submit_job wait=false` returns job_id, `get_job_status` polls, `cancel_job` cancels)",
                "capability_cache_hints": "supported by the pinned MCP SDK 2.3.0",
            },
            "older_handshake_versions": ["2025-03-26", "2025-06-18"],
            "compatibility_policy": "existing 2025-era clients keep the initialize handshake and the 96-tool surface unchanged; 2026-07-28 clients use stateless requests; unknown future revisions refuse with typed -32022 UNSUPPORTED_PROTOCOL_VERSION rather than downgrading",
        },
        "servers": {k: servers[k] for k in sorted(servers)},
        "tools": sorted(tools, key=lambda t: (t["server"], t["name"])),
        "sidecars": health["sidecars"],
        "air_gapped": health["air_gapped"],
    }


def health_resource_text() -> str:
    return json.dumps(tool_health(), indent=2, sort_keys=True, default=str)
