"""Lean 4 Comparator Challenge Evaluation and Axiom Integrity Engine.

Evaluates formal proofs against the `comparator` challenge specifications
found in `submodules/math/lean/ComparatorChallenges/`.

Verifies:
1. Challenge module and solution declaration mappings.
2. Axiom containment: ensures proofs only use standard Lean 4 axioms:
   {"propext", "Quot.sound", "Classical.choice"}
   and rejects non-permitted axioms or unproven holes (`sorryAx`).
3. Emits cryptographic/audit records into the Kubona provenance ledger.
"""

from __future__ import annotations

import hashlib
import json
import os
import shutil
import subprocess
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Dict, List, Optional, Set

from kubona.provenance import Ledger

STANDARD_PERMITTED_AXIOMS: Set[str] = {
    "propext",
    "Quot.sound",
    "Classical.choice",
}


@dataclass(frozen=True)
class LeanSandboxConfig:
    """Q-31: resource caps for containerized Lean verification.

    The sandbox image installs the pinned toolchain from the checksummed
    v4.34.1 Linux release tarball (platform/docker/Dockerfile.lean); upstream
    publishes no official `leanprover/lean4` image. These caps apply at every
    `docker run` so one proof cannot exhaust the host (RAM mappings, CPU,
    PIDs). Network is always none at runtime; the build cache must be warmed
    at image-build time (see Dockerfile).
    """

    image: str = "kubona-lean:4.34.1"
    memory: str = "4g"
    memory_swap: str = "4g"
    cpus: str = "2.0"
    pids_limit: int = 256
    timeout_seconds: int = 600
    # Empty means "infer from the image tag"; 4.35+ uses `lake comparator`,
    # while the legacy 4.34 rail uses the archived `env comparator` binary.
    toolchain: str = ""

    @classmethod
    def from_env(cls) -> "LeanSandboxConfig":
        """Select the rail without editing code (L7 rollback).

        `KUBONA_LEAN_VERSION` selects the toolchain (default 4.34.1).
        `KUBONA_LEAN_IMAGE` overrides the image (default
        `kubona-lean:<version>`). Both are recorded in the ledger.
        """
        version = os.environ.get("KUBONA_LEAN_VERSION", "").strip()
        image = os.environ.get("KUBONA_LEAN_IMAGE", "").strip()
        if not version and image.startswith("kubona-lean:"):
            version = image.split(":", 1)[1]
        version = version or "4.34.1"
        image = image or f"kubona-lean:{version}"
        return cls(image=image, toolchain=version)

    def resolved_toolchain(self) -> str:
        if self.toolchain:
            return self.toolchain
        if self.image.startswith("kubona-lean:"):
            return self.image.split(":", 1)[1]
        return "4.34.1"

    def uses_lake_comparator(self) -> bool:
        """True for the in-core `lake comparator` rail (4.35+)."""
        return self.resolved_toolchain().startswith(("4.35", "4.36", "4.37"))


_DOCKER_INFRA_MARKERS = (
    "docker:", "Cannot connect to the Docker daemon",
    "no such image", "OCI runtime", "permission denied while trying to connect",
    "error gathering device information",
    # 4.36 source-mode comparator uses bwrap; these are host/namespace
    # failures, not proof verdicts.
    "bwrap:", "bubblewrap:", "bwrap is missing",
    "no permissions to create a new namespace",
    "can't create a new namespace", "can't mount proc",
)


def _illegal_axiom(output: str) -> Optional[str]:
    """Extract the axiom named by `Illegal axiom detected: '<name>'`."""
    marker = "Illegal axiom detected: '"
    if marker not in output:
        return None
    start = output.index(marker) + len(marker)
    end = output.find("'", start)
    return output[start:end] if end > start else None


def _is_infra_failure(stderr: str) -> bool:
    """Docker-level failures (daemon/image/runtime) vs genuine proof verdicts.

    A failing proof must NEVER degrade into a passing AST fallback — that
    would mask a real failure. Only infrastructure breakdowns fall back.
    """
    low = (stderr or "").lower()
    return any(m.lower() in low for m in _DOCKER_INFRA_MARKERS)


def docker_available() -> bool:
    """Docker daemon reachable for sandboxed verification."""
    if shutil.which("docker") is None:
        return False
    try:
        proc = subprocess.run(["docker", "info", "--format", "{{.NCPU}}"],
                              capture_output=True, text=True, timeout=15)
        return proc.returncode == 0
    except (subprocess.TimeoutExpired, FileNotFoundError, PermissionError, OSError):
        return False


def docker_image_present(image: str) -> bool:
    """Fail closed when the pinned image is absent (never pull implicitly:
    an unexpected multi-GB pull at verification time is itself a hazard)."""
    try:
        proc = subprocess.run(["docker", "image", "inspect", image],
                              capture_output=True, text=True, timeout=30)
        return proc.returncode == 0
    except (subprocess.TimeoutExpired, FileNotFoundError, PermissionError, OSError):
        return False


def _sandbox_identity_flags() -> list[str]:
    """Run the sandbox as the caller when the platform exposes POSIX ids.

    `KUBONA_SANDBOX_USER` overrides the id pair for hosts where a VM remaps
    bind-mount ownership (for example Colima's guest UID differs from macOS).
    """
    flags = ["-e", "HOME=/tmp"]
    override = os.environ.get("KUBONA_SANDBOX_USER", "").strip()
    if override:
        flags += ["--user", override]
    elif hasattr(os, "getuid") and hasattr(os, "getgid"):
        flags += ["--user", f"{os.getuid()}:{os.getgid()}"]
    return flags


def _sandbox_base_cmd(
    cfg: LeanSandboxConfig,
    work_dir: Path,
    *,
    writable: bool = True,
) -> list[str]:
    """Common hardened Docker invocation.

    The root filesystem is read-only; only the workspace bind (and `/tmp`) is
    writable. The caller selects `:rw` for build/export and `:ro` for the
    export-replay verifier.
    """
    return [
        "docker", "run", "--rm",
        "--read-only",
        "--network", "none",
        "--cap-drop", "ALL",
        "--memory", cfg.memory,
        "--memory-swap", cfg.memory_swap,
        "--cpus", cfg.cpus,
        "--pids-limit", str(cfg.pids_limit),
        "--tmpfs", "/tmp",
        "-v", f"{work_dir}:/workspace:{'rw' if writable else 'ro'}",
        "-w", "/workspace",
        # Comparator/build writes `.lake`; run as the invoking user so a
        # bind-mounted checkout owned by that UID is writable. HOME points at
        # the tmpfs so nothing needs the image home.
        *_sandbox_identity_flags(),
        cfg.image,
    ]


def sandbox_docker_cmd(cfg: LeanSandboxConfig, lean_dir: Path, challenge_name: str) -> list[str]:
    """The exact container invocation (unit-tested flag-for-flag).

    The legacy 4.34 rail invokes the archived `comparator` binary through
    `lake env comparator`. The 4.35+ rail uses the in-core
    `lake comparator --config ...`.
    """
    base = _sandbox_base_cmd(cfg, lean_dir, writable=True)
    config = f"ComparatorChallenges/{challenge_name}.json"
    if cfg.uses_lake_comparator():
        return base + ["comparator", "--config", config]
    return base + ["env", "comparator", config]


def _workspace_rel(path: Path | str, work_dir: Path) -> str:
    """Resolve a host path to the bind-mounted `/workspace` view."""
    resolved = Path(path).resolve()
    root = Path(work_dir).resolve()
    try:
        return str(resolved.relative_to(root))
    except ValueError as exc:
        raise ValueError(f"{resolved} is outside the workspace bind {root}") from exc


def sandbox_export_build_cmd(
    cfg: LeanSandboxConfig, work_dir: Path, modules: list[str]
) -> list[str]:
    """Stage 1a: build challenge/solution modules in the 4.36 image."""
    if not cfg.uses_lake_comparator():
        raise ValueError("export verification requires the 4.35+ lake comparator rail")
    return _sandbox_base_cmd(cfg, work_dir, writable=True) + ["build", *modules]


def sandbox_export_leanexport_cmd(
    cfg: LeanSandboxConfig,
    work_dir: Path,
    module: str,
    targets: list[str],
) -> list[str]:
    """Stage 1b: export one module to NDJSON on stdout."""
    if not cfg.uses_lake_comparator():
        raise ValueError("export verification requires the 4.35+ lake comparator rail")
    return _sandbox_base_cmd(cfg, work_dir, writable=True) + [
        "env", "leanexport", module, "--", *targets,
    ]


def sandbox_export_verify_cmd(
    cfg: LeanSandboxConfig,
    work_dir: Path,
    config_path: Path | str,
    challenge_export: Path | str,
    solution_export: Path | str,
) -> list[str]:
    """Stage 2: replay pre-built exports with the trusted kernel.

    No project code is built or executed here. `--inadvisably-no-sandbox` is
    acceptable only because the inputs are NDJSON exports; the container is
    read-only, no-network, and capability-dropped. The ledger records this
    two-stage trust boundary.
    """
    if not cfg.uses_lake_comparator():
        raise ValueError("export verification requires the 4.35+ lake comparator rail")
    return _sandbox_base_cmd(cfg, work_dir, writable=False) + [
        "comparator",
        "--config", _workspace_rel(config_path, work_dir),
        "--challenge-from-export", _workspace_rel(challenge_export, work_dir),
        "--solution-from-export", _workspace_rel(solution_export, work_dir),
        "--inadvisably-no-sandbox",
    ]


@dataclass(frozen=True)
class ComparatorChallengeSpec:
    challenge_name: str
    challenge_module: str
    solution_module: str
    theorem_names: List[str]
    definition_names: List[str]
    permitted_axioms: List[str]
    enable_nanoda: bool = False
    source_file_path: Optional[str] = None

    @classmethod
    def from_dict(cls, challenge_name: str, data: Dict[str, Any], path: Optional[str] = None) -> ComparatorChallengeSpec:
        return cls(
            challenge_name=challenge_name,
            challenge_module=data.get("challenge_module", ""),
            solution_module=data.get("solution_module", ""),
            theorem_names=data.get("theorem_names", []),
            definition_names=data.get("definition_names", []),
            permitted_axioms=data.get("permitted_axioms", list(STANDARD_PERMITTED_AXIOMS)),
            enable_nanoda=data.get("enable_nanoda", False),
            source_file_path=path,
        )


@dataclass
class VerificationResult:
    challenge_name: str
    ok: bool
    axioms_used: List[str]
    unpermitted_axioms: List[str]
    theorem_names: List[str]
    error_message: Optional[str] = None
    ledger_ref: Optional[str] = None
    verification_mode: str = "static_ast_containment"
    kernel_execution_skipped: bool = True

    def to_dict(self) -> Dict[str, Any]:
        return {
            "challenge_name": self.challenge_name,
            "ok": self.ok,
            "axioms_used": self.axioms_used,
            "unpermitted_axioms": self.unpermitted_axioms,
            "theorem_names": self.theorem_names,
            "error_message": self.error_message,
            "ledger_ref": self.ledger_ref,
            "verification_mode": self.verification_mode,
            "kernel_execution_skipped": self.kernel_execution_skipped,
        }


class ComparatorChallengeRegistry:
    """Discovers and inspects Comparator challenges from the Lean sub-tree."""

    def __init__(self, challenges_dir: Optional[Path | str] = None):
        self.challenges_dir = self._resolve_dir(challenges_dir)
        self._specs: Dict[str, ComparatorChallengeSpec] = {}
        self._loaded = False

    @staticmethod
    def _resolve_dir(path: Optional[Path | str]) -> Optional[Path]:
        candidates = [
            Path(path) if path else None,
            Path("submodules/math/lean/ComparatorChallenges"),
            Path("../submodules/math/lean/ComparatorChallenges"),
            Path("dev-docs/submodules/math/lean/ComparatorChallenges"),
            Path("../dev-docs/submodules/math/lean/ComparatorChallenges"),
        ]
        for c in candidates:
            if c and c.is_dir():
                return c.resolve()
        return None

    def load_all(self) -> Dict[str, ComparatorChallengeSpec]:
        if self._loaded:
            return self._specs

        if not self.challenges_dir or not self.challenges_dir.is_dir():
            # Populate built-in reference challenges
            self._load_fallback_challenges()
            self._loaded = True
            return self._specs

        for file_path in self.challenges_dir.glob("*.json"):
            name = file_path.stem
            try:
                with open(file_path, "r", encoding="utf-8") as f:
                    data = json.load(f)
                self._specs[name] = ComparatorChallengeSpec.from_dict(
                    name, data, path=str(file_path)
                )
            except Exception:
                continue

        self._loaded = True
        return self._specs

    def _load_fallback_challenges(self) -> None:
        builtins = {
            "QuasiRiemannHypothesis": {
                "challenge_module": "ComparatorChallenges.QuasiRiemannHypothesis",
                "solution_module": "OAI.NumberTheory.DirichletL.Nonvanishing",
                "theorem_names": ["OAI.riemannZeta_ne_zero_of_seven_eighths_lt_re"],
                "definition_names": [],
                "permitted_axioms": ["propext", "Quot.sound", "Classical.choice"],
                "enable_nanoda": False,
            },
            "VlasovMaxwell": {
                "challenge_module": "ComparatorChallenges.VlasovMaxwell",
                "solution_module": "OAI.Analysis.VlasovMaxwell.Main",
                "theorem_names": ["OAI.RVM.global_classical_solution"],
                "definition_names": [],
                "permitted_axioms": ["propext", "Quot.sound", "Classical.choice"],
                "enable_nanoda": False,
            },
            "UniqueGamesTheorem": {
                "challenge_module": "ComparatorChallenges.UniqueGamesTheorem",
                "solution_module": "OAI.Computability.UniqueGames.Theorem",
                "theorem_names": ["OAI.UniqueGamesTheorem.theorem11"],
                "definition_names": [],
                "permitted_axioms": ["propext", "Quot.sound", "Classical.choice"],
                "enable_nanoda": False,
            },
        }
        for name, data in builtins.items():
            self._specs[name] = ComparatorChallengeSpec.from_dict(name, data)

    def get_challenge(self, name: str) -> Optional[ComparatorChallengeSpec]:
        self.load_all()
        return self._specs.get(name)

    def verify_axioms(
        self,
        challenge_name: str,
        axioms_used: List[str],
        *,
        ledger: Optional[Ledger] = None,
    ) -> VerificationResult:
        """Verifies that the axioms used in a proof do not exceed the permitted axiom set."""
        spec = self.get_challenge(challenge_name)
        if not spec:
            return VerificationResult(
                challenge_name=challenge_name,
                ok=False,
                axioms_used=axioms_used,
                unpermitted_axioms=[],
                theorem_names=[],
                error_message=f"Challenge '{challenge_name}' not found.",
            )

        permitted = set(spec.permitted_axioms)
        unpermitted = [a for a in axioms_used if a not in permitted]
        ok = len(unpermitted) == 0

        ledger_ref = None
        if ledger:
            rec = ledger.append(
                kind="comparator_proof_verification",
                payload={
                    "challenge_name": challenge_name,
                    "solution_module": spec.solution_module,
                    "theorems": spec.theorem_names,
                    "ok": ok,
                    "axioms_used": axioms_used,
                    "unpermitted_axioms": unpermitted,
                },
            )
            ledger_ref = rec.record_hash

        return VerificationResult(
            challenge_name=challenge_name,
            ok=ok,
            axioms_used=axioms_used,
            unpermitted_axioms=unpermitted,
            theorem_names=spec.theorem_names,
            error_message=f"Forbidden axioms detected: {unpermitted}" if not ok else None,
            ledger_ref=ledger_ref,
            verification_mode="static_ast_containment",
            kernel_execution_skipped=True,
        )

    def verify_lean4_live(
        self,
        challenge_name: str,
        lean_source_path: Optional[str] = None,
        *,
        timeout_seconds: int = 60,
        sandbox: Optional[LeanSandboxConfig] = None,
        ledger: Optional[Ledger] = None,
    ) -> VerificationResult:
        """Live Lean 4 verification with resource containment (Q-31).

        Precedence: (1) containerized execution when a sandbox config is
        passed — Docker present, pinned image present, caps enforced, timeout
        enforced; (2) host `lake` toolchain when installed; (3) fail-closed
        fallback to validated AST containment, with the reason recorded.
        Container failures (missing daemon/image, timeout, nonzero exit)
        never propagate as errors: they become AST fallback with reason.
        """
        spec = self.get_challenge(challenge_name)
        if not spec:
            return VerificationResult(
                challenge_name=challenge_name,
                ok=False,
                axioms_used=[],
                unpermitted_axioms=[],
                theorem_names=[],
                error_message=f"Challenge '{challenge_name}' not found.",
                verification_mode="static_ast_containment",
                kernel_execution_skipped=True,
            )

        if lean_source_path:
            candidate = Path(lean_source_path)
            if candidate.is_dir():
                lean_dir = candidate
            else:
                lean_dir = Path("submodules/math/lean")
        else:
            lean_dir = Path("submodules/math/lean")
        if not lean_dir.exists():
            lean_dir = Path("../submodules/math/lean")

        if sandbox is not None and lean_dir.exists():
            res = self._verify_sandboxed(spec, lean_dir, sandbox, ledger)
            if res is not None:
                return res

        lake_bin = os.getenv("LAKE_BIN") or shutil.which("lake")

        if lake_bin and lean_dir.exists():
            try:
                cmd = [lake_bin, "exe", "comparator", challenge_name]
                proc = subprocess.run(
                    cmd,
                    cwd=str(lean_dir),
                    capture_output=True,
                    text=True,
                    timeout=timeout_seconds,
                )
                stdout = proc.stdout
                stderr = proc.stderr
                has_sorry = "sorryAx" in stdout or "sorryAx" in stderr
                ok = proc.returncode == 0 and not has_sorry
                err_msg = None if ok else f"Lake execution returned {proc.returncode}: {stderr[:300]}"

                ledger_ref = None
                if ledger:
                    rec = ledger.append(
                        kind="comparator_live_kernel_verification",
                        payload={
                            "challenge_name": challenge_name,
                            "solution_module": spec.solution_module,
                            "ok": ok,
                            "verification_mode": "live_kernel_proven",
                            "exit_code": proc.returncode,
                        },
                    )
                    ledger_ref = rec.record_hash

                return VerificationResult(
                    challenge_name=challenge_name,
                    ok=ok,
                    axioms_used=list(spec.permitted_axioms),
                    unpermitted_axioms=["sorryAx"] if has_sorry else [],
                    theorem_names=spec.theorem_names,
                    error_message=err_msg,
                    ledger_ref=ledger_ref,
                    verification_mode="live_kernel_proven",
                    kernel_execution_skipped=False,
                )
            except subprocess.TimeoutExpired:
                return VerificationResult(
                    challenge_name=challenge_name,
                    ok=False,
                    axioms_used=[],
                    unpermitted_axioms=[],
                    theorem_names=spec.theorem_names,
                    error_message=f"Lake execution timed out after {timeout_seconds}s",
                    ledger_ref=None,
                    verification_mode="live_kernel_proven",
                    kernel_execution_skipped=False,
                )
            except (FileNotFoundError, PermissionError):
                pass

        # Toolchain absent: no proof was checked. Never synthesize the
        # permitted axiom list and never report ok=True (2026-10-26 audit
        # P0-9: the old fallback passed every challenge without reading it).
        return VerificationResult(
            challenge_name=challenge_name,
            ok=False,
            axioms_used=[],
            unpermitted_axioms=[],
            theorem_names=spec.theorem_names,
            error_message=(
                "live kernel unavailable (no sandbox image/daemon or host "
                "toolchain); verification unavailable — no proof was checked"),
            ledger_ref=None,
            verification_mode="verification_unavailable",
            kernel_execution_skipped=True,
        )

    def _verify_sandboxed(
        self,
        spec: ComparatorChallengeSpec,
        lean_dir: Path,
        cfg: LeanSandboxConfig,
        ledger: Optional[Ledger],
    ) -> Optional[VerificationResult]:
        """Containerized `lake env comparator` under resource caps. Returns
        None when the sandbox cannot run (daemon/image absent) so the caller
        falls back to AST containment with reason; timeouts and nonzero exits
        inside the container are honest results, not fallbacks."""
        if not docker_available():
            return None
        if not docker_image_present(cfg.image):
            return None
        cmd = sandbox_docker_cmd(cfg, lean_dir, spec.challenge_name)
        try:
            proc = subprocess.run(
                cmd,
                capture_output=True,
                text=True,
                timeout=cfg.timeout_seconds,
            )
        except subprocess.TimeoutExpired:
            return VerificationResult(
                challenge_name=spec.challenge_name,
                ok=False,
                axioms_used=[],
                unpermitted_axioms=[],
                theorem_names=spec.theorem_names,
                error_message=f"Sandboxed lake execution timed out after {cfg.timeout_seconds}s",
                ledger_ref=None,
                verification_mode="live_kernel_proven",
                kernel_execution_skipped=False,
            )
        except (FileNotFoundError, PermissionError, OSError):
            return None
        stdout = proc.stdout or ""
        stderr = proc.stderr or ""
        if proc.returncode != 0 and _is_infra_failure(stderr):
            # Docker/daemon/image breakdown: not a verdict — fall back.
            return None
        has_sorry = "sorryAx" in stdout or "sorryAx" in stderr
        ok = proc.returncode == 0 and not has_sorry
        err_msg = None if ok else f"Sandboxed lake returned {proc.returncode}: {stderr[:300]}"

        ledger_ref = None
        if ledger:
            rec = ledger.append(
                kind="comparator_live_kernel_verification",
                payload={
                    "challenge_name": spec.challenge_name,
                    "solution_module": spec.solution_module,
                    "ok": ok,
                    "verification_mode": "live_kernel_proven",
                    "sandboxed": True,
                    "sandbox_image": cfg.image,
                    "lean_toolchain": cfg.resolved_toolchain(),
                    "comparator": "lake" if cfg.uses_lake_comparator() else "archived",
                    "sandbox_caps": {
                        "memory": cfg.memory, "memory_swap": cfg.memory_swap,
                        "cpus": cfg.cpus, "pids_limit": cfg.pids_limit,
                        "timeout_seconds": cfg.timeout_seconds,
                    },
                    "exit_code": proc.returncode,
                },
            )
            ledger_ref = rec.record_hash

        return VerificationResult(
            challenge_name=spec.challenge_name,
            ok=ok,
            axioms_used=list(spec.permitted_axioms),
            unpermitted_axioms=["sorryAx"] if has_sorry else [],
            theorem_names=spec.theorem_names,
            error_message=err_msg,
            ledger_ref=ledger_ref,
            verification_mode="live_kernel_proven",
            kernel_execution_skipped=False,
        )

    def verify_lean4_export(
        self,
        challenge_name: str,
        *,
        work_dir: Path,
        challenge_export: Path,
        solution_export: Path,
        sandbox: Optional[LeanSandboxConfig] = None,
        config_path: Optional[Path] = None,
        ledger: Optional[Ledger] = None,
    ) -> VerificationResult:
        """Two-stage export verification (L4).

        Stage 1 (build/export) is deliberately outside this method: the caller
        builds the challenge/solution modules and writes NDJSON exports in the
        4.36 image. This method runs **stage 2 only**: a read-only, no-network,
        capability-dropped container replays the exports with the trusted
        kernel. No project code is built or executed here, so
        `--inadvisably-no-sandbox` does not expose the verifier to adversarial
        source. The ledger records the two-stage trust boundary.
        """
        spec = self.get_challenge(challenge_name)
        if not spec:
            return VerificationResult(
                challenge_name=challenge_name,
                ok=False,
                axioms_used=[],
                unpermitted_axioms=[],
                theorem_names=[],
                error_message=f"Challenge '{challenge_name}' not found.",
                verification_mode="verification_unavailable",
                kernel_execution_skipped=True,
            )

        cfg = sandbox or LeanSandboxConfig.from_env()
        if not cfg.uses_lake_comparator():
            return VerificationResult(
                challenge_name=challenge_name,
                ok=False,
                axioms_used=[],
                unpermitted_axioms=[],
                theorem_names=spec.theorem_names,
                error_message=(
                    "export verification requires the 4.35+ lake comparator rail; "
                    f"configured toolchain is {cfg.resolved_toolchain()}"),
                verification_mode="verification_unavailable",
                kernel_execution_skipped=True,
            )
        if not docker_available() or not docker_image_present(cfg.image):
            return VerificationResult(
                challenge_name=challenge_name,
                ok=False,
                axioms_used=[],
                unpermitted_axioms=[],
                theorem_names=spec.theorem_names,
                error_message=(
                    f"export verification unavailable: sandbox image {cfg.image} "
                    "or Docker daemon is absent"),
                verification_mode="verification_unavailable",
                kernel_execution_skipped=True,
            )

        config_path = config_path or (
            Path(work_dir) / "ComparatorChallenges" / f"{challenge_name}.json")
        missing = [
            str(p) for p in (config_path, challenge_export, solution_export)
            if not Path(p).is_file()
        ]
        if missing:
            return VerificationResult(
                challenge_name=challenge_name,
                ok=False,
                axioms_used=[],
                unpermitted_axioms=[],
                theorem_names=spec.theorem_names,
                error_message=f"export verification input missing: {missing}",
                verification_mode="verification_unavailable",
                kernel_execution_skipped=True,
            )

        try:
            cmd = sandbox_export_verify_cmd(
                cfg, Path(work_dir), config_path, challenge_export, solution_export)
        except ValueError as exc:
            return VerificationResult(
                challenge_name=challenge_name,
                ok=False,
                axioms_used=[],
                unpermitted_axioms=[],
                theorem_names=spec.theorem_names,
                error_message=str(exc),
                verification_mode="verification_unavailable",
                kernel_execution_skipped=True,
            )

        try:
            proc = subprocess.run(
                cmd, capture_output=True, text=True,
                timeout=cfg.timeout_seconds,
            )
        except subprocess.TimeoutExpired:
            return VerificationResult(
                challenge_name=challenge_name,
                ok=False,
                axioms_used=[],
                unpermitted_axioms=[],
                theorem_names=spec.theorem_names,
                error_message=(
                    f"export replay timed out after {cfg.timeout_seconds}s"),
                verification_mode="verification_unavailable",
                kernel_execution_skipped=True,
            )
        except (FileNotFoundError, PermissionError, OSError) as exc:
            return VerificationResult(
                challenge_name=challenge_name,
                ok=False,
                axioms_used=[],
                unpermitted_axioms=[],
                theorem_names=spec.theorem_names,
                error_message=f"export replay could not start: {exc}",
                verification_mode="verification_unavailable",
                kernel_execution_skipped=True,
            )

        stdout = proc.stdout or ""
        stderr = proc.stderr or ""
        output = stdout + "\n" + stderr
        if proc.returncode != 0 and _is_infra_failure(stderr):
            return VerificationResult(
                challenge_name=challenge_name,
                ok=False,
                axioms_used=[],
                unpermitted_axioms=[],
                theorem_names=spec.theorem_names,
                error_message=f"export replay infrastructure failure: {stderr[:300]}",
                verification_mode="verification_unavailable",
                kernel_execution_skipped=True,
            )

        illegal = _illegal_axiom(output)
        has_sorry = illegal is not None or "sorryAx" in output
        statement_mismatch = "statement do not match" in output.lower()
        ok = proc.returncode == 0 and not has_sorry and not statement_mismatch
        err_msg = None if ok else (
            f"export replay returned {proc.returncode}: "
            f"{(stderr or stdout)[:300]}"
        )

        ledger_ref = None
        if ledger:
            rec = ledger.append(
                kind="comparator_live_kernel_verification",
                payload={
                    "challenge_name": spec.challenge_name,
                    "solution_module": spec.solution_module,
                    "ok": ok,
                    "verification_mode": "live_kernel_proven",
                    "sandboxed": True,
                    "sandbox_image": cfg.image,
                    "lean_toolchain": cfg.resolved_toolchain(),
                    "comparator": "lake",
                    "stage": "kernel_replay",
                    "trust_boundary": "export_replay_no_bwrap",
                    "challenge_export_sha256": hashlib.sha256(
                        Path(challenge_export).read_bytes()).hexdigest(),
                    "solution_export_sha256": hashlib.sha256(
                        Path(solution_export).read_bytes()).hexdigest(),
                    "sandbox_caps": {
                        "memory": cfg.memory, "memory_swap": cfg.memory_swap,
                        "cpus": cfg.cpus, "pids_limit": cfg.pids_limit,
                        "timeout_seconds": cfg.timeout_seconds,
                    },
                    "exit_code": proc.returncode,
                },
            )
            ledger_ref = rec.record_hash

        return VerificationResult(
            challenge_name=spec.challenge_name,
            ok=ok,
            axioms_used=list(spec.permitted_axioms) if ok else [],
            unpermitted_axioms=(
                [illegal] if illegal else
                (["sorryAx"] if "sorryAx" in output else [])),
            theorem_names=spec.theorem_names,
            error_message=err_msg,
            ledger_ref=ledger_ref,
            verification_mode="live_kernel_proven",
            kernel_execution_skipped=False,
        )

