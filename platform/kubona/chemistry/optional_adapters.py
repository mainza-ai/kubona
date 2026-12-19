"""Optional chemistry adapter feature detection (C2.9, fail-closed).

Optional integrations (QDK/Chemistry, QC-AFQMC, TREXIO, qcelemental, upstream
SQD/Fermions) are never core dependencies. This module reports what is
installed and refuses any optional operation when its package is absent or not
wired, never fabricating an adapter result.
"""

from __future__ import annotations

import importlib.util
from importlib import metadata
from typing import Any

OPTIONAL_ADAPTERS: dict[str, dict[str, Any]] = {
    "qdk_chemistry": {"modules": ("qdk", "qsharp"), "license": "MIT (upstream QDK)", "task": "C2.9",
                      "note": "optional resource-estimate adapter; absent from pinned env"},
    "qc_afqmc": {"modules": ("pyscf_afqmc",), "license": "review required before adoption", "task": "C2.9",
                 "note": "sidecar/extra only; fail closed if absent"},
    "qiskit_sqd": {"modules": ("qiskit_addon_sqd", "qiskit_sqd"), "license": "Apache-2.0", "task": "C2.0/C2.1",
                   "note": "optional upstream SQD integration; clean-room S-CORE remains default"},
    "ffsim": {"modules": ("ffsim",), "license": "Apache-2.0", "task": "C2.0/C2.1",
              "note": "optional fermionic simulation library; absent"},
    "qiskit_fermions": {"modules": ("qiskit_fermions",), "license": "Apache-2.0", "task": "C2.0/C2.1",
                        "note": "optional Qiskit Fermions layer; absent"},
    "trexio": {"modules": ("trexio",), "license": "BSD-3-Clause", "task": "C4.2",
               "note": "optional TREXIO export/import; absent -> explicit refusal"},
    "qcelemental": {"modules": ("qcelemental",), "license": "BSD-3-Clause", "task": "C4.2",
                    "note": "optional QCSchema validator; absent -> projection only"},
}


def _version(pkg: str) -> str | None:
    try:
        return metadata.version(pkg)
    except Exception:  # noqa: BLE001
        return None


def optional_adapter_status() -> dict[str, Any]:
    rows: dict[str, Any] = {}
    for name, meta in OPTIONAL_ADAPTERS.items():
        installed_modules = []
        for mod in meta["modules"]:
            try:
                spec = importlib.util.find_spec(mod)
            except Exception:  # noqa: BLE001
                spec = None
            if spec is not None:
                installed_modules.append(mod)
        rows[name] = {
            "adapter": name,
            "modules": list(meta["modules"]),
            "installed": bool(installed_modules),
            "installed_modules": installed_modules,
            "versions": {m: _version(m) for m in installed_modules},
            "license": meta["license"],
            "task": meta["task"],
            "note": meta["note"],
            "load_bearing": False,
            "enabled": False,
        }
    return {
        "schema": "kubona.chemistry.optional_adapters/v1",
        "default_off": True,
        "adapters": rows,
        "adopted_optional_adapters": [k for k, v in rows.items() if v["enabled"]],
        "core_requires_none": True,
    }


class OptionalAdapterUnavailable(RuntimeError):
    def __init__(self, adapter: str, message: str):
        self.code = "unsupported_method"
        self.adapter = adapter
        super().__init__(f"{self.code}: {message}")


def require_optional_adapter(name: str, request: dict[str, Any] | None = None) -> dict[str, Any]:
    """Resolve one optional adapter or refuse with a typed error.

    No optional adapter is enabled/wired in the pinned offline environment; if
    one becomes installed, it must still be explicitly adopted with licence/
    SBOM tests before enablement, so this refuses with concrete status.
    """
    status = optional_adapter_status()["adapters"]
    if name not in status:
        raise OptionalAdapterUnavailable(name, f"unknown optional adapter {name!r}; known: {sorted(status)}")
    row = status[name]
    if not row["installed"]:
        raise OptionalAdapterUnavailable(
            name,
            f"optional adapter {name!r} is unavailable: package(s) {row['modules']} not installed in the pinned environment",
        )
    raise OptionalAdapterUnavailable(
        name,
        f"optional adapter {name!r} package is installed but not enabled/adopted (requires pinned licence/SBOM + adapter tests)",
    )


__all__ = [
    "OPTIONAL_ADAPTERS",
    "OptionalAdapterUnavailable",
    "optional_adapter_status",
    "require_optional_adapter",
]
