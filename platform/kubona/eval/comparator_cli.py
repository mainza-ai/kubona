"""Operator-run signed comparator attestation (A3).

The Lean comparator runs in the pinned Docker sandbox (Q-31). This CLI is the
only supported producer of a `formal_verification` record: it refuses unless
the kernel actually ran (`live_kernel_proven`), signs the canonical payload
with the comparator key, and prints the attestation for the API to verify.

It deliberately does not fall back to static AST containment: a static check
must never become a kernel-proof claim.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import argparse
import json
import os
import sys
from pathlib import Path
from typing import Any, Dict, Optional

from kubona.eval.comparator_eval import (
    ComparatorChallengeRegistry,
    LeanSandboxConfig,
    VerificationResult,
    docker_available,
    docker_image_present,
)


class AttestationError(Exception):
    """A refusal that must not be converted into a weaker record."""


def canonical_json(payload: Dict[str, Any]) -> bytes:
    return json.dumps(payload, sort_keys=True, separators=(",", ":")).encode()


def build_attestation(
    result: VerificationResult,
    *,
    session_id: str,
    challenge: str,
    lean_toolchain: str = "4.34.1",
    challenge_digest: str = "",
    sandbox_mode: str = "container",
    kernel_sandbox: str = "disabled",
    sandbox_image: str = "",
    isolation_note: str = "",
) -> Dict[str, Any]:
    """Build the signed payload for a genuine kernel proof.

    Refuses anything weaker than `live_kernel_proven` with a clean axiom set.
    The proof hash is deterministic over the challenge, theorem names, axioms,
    and toolchain, so re-running the same proof yields the same identifier.
    """
    if result.verification_mode != "live_kernel_proven":
        raise AttestationError(
            f"comparator mode {result.verification_mode!r} is not a kernel proof; "
            "static containment cannot be attested as live_kernel_proven"
            + (f": {result.error_message}" if result.error_message else ""))
    if not result.ok:
        raise AttestationError(f"comparator rejected the proof: {result.error_message or 'unknown reason'}")
    if result.unpermitted_axioms:
        raise AttestationError(f"unpermitted axioms: {result.unpermitted_axioms}")
    allowed = {"propext", "Quot.sound", "Classical.choice"}
    outside = sorted(a for a in result.axioms_used if a not in allowed)
    if outside:
        raise AttestationError(f"axioms outside the standard whitelist: {outside}")
    if not session_id.strip():
        raise AttestationError("session_id is required")
    if not challenge.strip():
        raise AttestationError("challenge is required")

    material = "|".join([
        challenge,
        ",".join(sorted(result.theorem_names)),
        ",".join(sorted(result.axioms_used)),
        lean_toolchain,
    ])
    payload = {
        "kind": "formal_verification",
        "session_id": session_id,
        "challenge": challenge,
        "proof_hash": hash_sha256_hex(material.encode("utf-8")),
        "verdict": "live_kernel_proven",
        "sorry_ax_count": 0,
        "axioms_clean": True,
        "axioms_used": sorted(result.axioms_used),
        "theorem_names": sorted(result.theorem_names),
        "lean_toolchain": lean_toolchain,
        "challenge_digest": challenge_digest,
        "sandbox_mode": sandbox_mode,
        "kernel_sandbox": kernel_sandbox,
        "sandbox_image": sandbox_image,
        "isolation_note": isolation_note,
    }
    return payload


def sign_attestation(payload: Dict[str, Any], privkey_hex: str) -> Dict[str, Any]:
    from kubona.crypto import ed25519_from_seed, ed25519_public_bytes, sign_ed25519
    try:
        key = ed25519_from_seed(bytes.fromhex(privkey_hex))
    except Exception as exc:  # noqa: BLE001 - refuse malformed key material
        raise AttestationError(f"invalid comparator private key: {exc}") from exc
    signature = sign_ed25519(key, canonical_json(payload))
    return {
        "payload": payload,
        "signature_hex": signature.hex(),
        "pubkey_hex": ed25519_public_bytes(key).hex(),
    }


def _resolve_input(path: Path, work_dir: Path) -> Path:
    """Resolve a CLI input against the workspace, never the caller's cwd.

    A relative --challenge-export previously vanished from cwd and surfaced as
    a generic 'verification_unavailable' (E2E audit FORMAL-02)."""
    return path if path.is_absolute() else (work_dir / path).resolve()


def _challenge_digest(lean_dir: Optional[Path], challenge: str) -> str:
    if not lean_dir:
        return ""
    for name in (f"{challenge}.lean", f"{challenge}.json"):
        path = lean_dir / "ComparatorChallenges" / name
        if path.is_file():
            return hash_sha256_hex(path.read_bytes())
    return ""


def main(argv: Optional[list[str]] = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--challenge", required=True, help="Comparator challenge name")
    parser.add_argument("--session", required=True, help="Kubona session id the proof is for")
    parser.add_argument("--out", help="write the attestation JSON here (default: stdout)")
    parser.add_argument("--lean-dir", default="submodules/math/lean",
                        help="Lean project root (default: submodules/math/lean)")
    cfg = LeanSandboxConfig.from_env()
    parser.add_argument("--image", default=cfg.image, help="pinned sandbox image")
    parser.add_argument("--toolchain", default=None,
                        help="Lean toolchain label recorded in the attestation")
    parser.add_argument("--mode", choices=("source", "export"), default="source",
                        help="source-mode comparator or two-stage export replay")
    parser.add_argument("--work-dir", default="submodules/math/lean",
                        help="export workspace (default: submodules/math/lean)")
    parser.add_argument("--config", default=None,
                        help="comparator JSON (default: ComparatorChallenges/<challenge>.json)")
    parser.add_argument("--challenge-export", default=None,
                        help="stage-2 challenge NDJSON export")
    parser.add_argument("--solution-export", default=None,
                        help="stage-2 solution NDJSON export")
    args = parser.parse_args(argv)

    privkey = os.environ.get("KUBONA_COMPARATOR_PRIVKEY_HEX", "").strip()
    if not privkey:
        print("comparator-cli: KUBONA_COMPARATOR_PRIVKEY_HEX is not set", file=sys.stderr)
        return 2
    if not docker_available():
        print("comparator-cli: Docker is not available; refusing to attest a kernel proof", file=sys.stderr)
        return 2
    if not docker_image_present(args.image):
        print(f"comparator-cli: sandbox image {args.image} is absent; build it first "
              "(platform/docker/Dockerfile.lean)", file=sys.stderr)
        return 2

    lean_dir = Path(args.lean_dir)
    challenge_root = (Path(args.work_dir) if args.mode == "export" else lean_dir)
    registry = ComparatorChallengeRegistry(
        challenge_root / "ComparatorChallenges"
        if (challenge_root / "ComparatorChallenges").is_dir() else None
    )
    if registry.get_challenge(args.challenge) is None:
        print(f"comparator-cli: unknown challenge {args.challenge!r}", file=sys.stderr)
        return 2

    # An explicit image override implies its tag unless --toolchain was also
    # supplied. This keeps `--image kubona-lean:4.36.0` from silently using the
    # legacy 4.34 command shape.
    toolchain = args.toolchain or cfg.resolved_toolchain()
    if (args.toolchain is None and args.image.startswith("kubona-lean:")
            and args.image != cfg.image):
        toolchain = args.image.split(":", 1)[1]
    sandbox_cfg = LeanSandboxConfig(image=args.image, toolchain=toolchain)

    if args.mode == "export":
        if not args.challenge_export or not args.solution_export:
            print("comparator-cli: --mode export requires --challenge-export "
                  "and --solution-export", file=sys.stderr)
            return 2
        work_dir = Path(args.work_dir).resolve()
        config_path = (_resolve_input(Path(args.config), work_dir) if args.config else
                       work_dir / "ComparatorChallenges" / f"{args.challenge}.json")
        result = registry.verify_lean4_export(
            args.challenge,
            work_dir=work_dir,
            challenge_export=_resolve_input(Path(args.challenge_export), work_dir),
            solution_export=_resolve_input(Path(args.solution_export), work_dir),
            sandbox=sandbox_cfg,
            config_path=config_path,
        )
        digest_dir = work_dir
    else:
        result = registry.verify_lean4_live(
            args.challenge,
            lean_source_path=str(lean_dir),
            timeout_seconds=sandbox_cfg.timeout_seconds,
            sandbox=sandbox_cfg,
        )
        digest_dir = lean_dir
    try:
        export_mode = args.mode == "export"
        payload = build_attestation(
            result,
            session_id=args.session,
            challenge=args.challenge,
            lean_toolchain=toolchain,
            challenge_digest=_challenge_digest(digest_dir, args.challenge),
            sandbox_mode="container",
            kernel_sandbox="disabled" if export_mode else "landrun",
            sandbox_image=args.image,
            isolation_note=(
                "export replay: read-only, no-network, cap-drop container; kernel sandbox disabled by design for NDJSON replay"
                if export_mode else
                "source mode: container isolation; kernel sandbox per the image's landrun/bwrap profile"
            ),
        )
        attestation = sign_attestation(payload, privkey)
    except AttestationError as exc:
        print(f"comparator-cli: {exc}", file=sys.stderr)
        return 2

    raw = json.dumps(attestation, indent=2, sort_keys=True)
    if args.out:
        Path(args.out).write_text(raw + "\n", encoding="utf-8")
        print(f"comparator-cli: wrote {args.out}")
    else:
        print(raw)
    return 0


if __name__ == "__main__":  # pragma: no cover - CLI entry point
    raise SystemExit(main())
