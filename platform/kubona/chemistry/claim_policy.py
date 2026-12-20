"""Shared chemistry claim-policy contract loader (2026-12-20 audit L-05).

The single source for which offline/simulated solver result kinds may never
be promoted to ``claimable=true`` lives in
``platform/contracts/chemistry-claim-policy-v1.json``. Python backend gates and
publication verification load it here; the Console TypeScript mirror in
``platform/console/src/lib/generated/chemistryClaimPolicy.ts`` is generated
from the same contract and checked in CI so the two cannot drift apart.
"""

from __future__ import annotations

import json
import os
from pathlib import Path

SCHEMA = "kubona.chemistry.claim-policy/v1"


def contract_path() -> Path:
    contracts_dir = os.environ.get("KUBONA_CONTRACTS_DIR", "").strip()
    if contracts_dir:
        return Path(contracts_dir) / "chemistry-claim-policy-v1.json"
    return Path(__file__).resolve().parents[2] / "contracts" / "chemistry-claim-policy-v1.json"


def load_policy() -> dict:
    path = contract_path()
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as exc:
        raise RuntimeError(f"chemistry claim policy contract unreadable: {path}: {exc}") from exc
    if not isinstance(raw, dict) or raw.get("schema") != SCHEMA:
        raise RuntimeError(f"chemistry claim policy contract has unsupported schema: {path}")
    kinds = raw.get("non_claimable_kinds")
    if (not isinstance(kinds, list) or not kinds
            or any(not isinstance(k, str) or not k.strip() for k in kinds)
            or len(set(kinds)) != len(kinds)):
        raise RuntimeError("chemistry claim policy non_claimable_kinds must be a unique non-empty string list")
    if raw.get("offline_claimable") is not False:
        raise RuntimeError("chemistry claim policy requires offline_claimable=false")
    return raw


_POLICY = load_policy()
NON_CLAIMABLE_KINDS = frozenset(_POLICY["non_claimable_kinds"])
POLICY_VERSION = str(_POLICY.get("policy_version") or "")
OFFLINE_CLAIMABLE = False


def is_non_claimable_kind(kind: str) -> bool:
    return str(kind or "") in NON_CLAIMABLE_KINDS


__all__ = [
    "NON_CLAIMABLE_KINDS",
    "OFFLINE_CLAIMABLE",
    "POLICY_VERSION",
    "SCHEMA",
    "contract_path",
    "is_non_claimable_kind",
    "load_policy",
]
