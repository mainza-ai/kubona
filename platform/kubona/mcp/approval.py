"""MRTR approval retry for high-friction tool calls (Q-11).

When a tool is approval-gated, the first `call()` does NOT execute. It
returns an `input_required` envelope carrying an `elicitation/create`
form-mode request (MCP 2026-07-28) plus an opaque `requestState`. The client
(human console card or agent relay) gathers the decision and retries the same
method with `inputResponses` + echoed state; the gateway verifies (HMAC, TTL,
principal match, single-use nonce, cost acknowledgement) and only then
executes. Decline/cancel never executes.

The full approval packet lives wherever the human reads it (console card);
only the decision transits MCP — form mode MUST NOT carry secrets, URLs, or
payment credentials (URL mode would, but approvals need no secrets).
"""

from __future__ import annotations

import contextvars
import hashlib
import hmac
import json
import os
import secrets
import time
from contextlib import contextmanager
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Any, Callable


APPROVAL_METHOD = "elicitation/create"
DEFAULT_APPROVAL_TTL_S = 900  # 15 minutes: approvals rot fast
MAX_PENDING_NONCES = 10000

# Single shared const for the MRTR state-seal secret (Phase-0 money rail):
# the gateway approval builders, the execution submit gates, and every test
# fixture read this name — never re-list the string elsewhere.
APPROVAL_SECRET_ENV = "KUBONA_APPROVAL_SECRET"


def approval_secret_from_env() -> bytes | None:
    """Seal secret for approval requestState. None when unconfigured —
    callers fail closed for paid paths (the gateway refuses to seal) while
    free-tier auto-allows never need it."""
    raw = os.environ.get(APPROVAL_SECRET_ENV, "")
    if not raw or not raw.strip():
        return None
    # Reject low-entropy/human-short secrets: approvals protect spend.
    if len(raw.strip().encode("utf-8")) < 32:
        raise ValueError(
            f"{APPROVAL_SECRET_ENV} must be at least 32 bytes of high-entropy secret "
            "(generate with `openssl rand -base64 32`); refusing to seal approvals"
        )
    return raw.strip().encode("utf-8")


# Ambient gateway approval (Phase-0): after the gateway verifies an MRTR
# approval round (HMAC state, principal match, args digest, single-use
# nonce, exact cost ack), it executes the tool inside this context so the
# in-function paid-dispatch gate can honor the human decision without a
# second, weaker token. Direct calls never see it (default None) and must
# present a governance APPROVED approval instead. The record carries the
# verified server/tool/cost ceiling; the submit path re-checks scope + cover.
_GATEWAY_APPROVAL: contextvars.ContextVar[dict[str, Any] | None] = (
    contextvars.ContextVar("kubona_gateway_approval", default=None)
)


@contextmanager
def gateway_approved_call(record: dict[str, Any]):
    """Mark the enclosed tool execution as gateway-approved (MRTR-verified)."""
    token = _GATEWAY_APPROVAL.set(dict(record))
    try:
        yield record
    finally:
        _GATEWAY_APPROVAL.reset(token)


def current_gateway_approval() -> dict[str, Any] | None:
    """The ambient MRTR approval for this execution context, if any."""
    try:
        return _GATEWAY_APPROVAL.get()
    except LookupError:
        return None


@dataclass
class ApprovalPacket:
    """What a competent approver needs: reconstructible without five tabs."""

    packet_id: str
    agent_id: str
    server: str
    tool: str
    backend: str
    program_hash: str
    qubits: int = 0
    shots: int = 0
    cost_max_usd: float = 0.0
    budget_remaining_usd: float = 0.0
    cost_basis: str = ""
    blast_radius: str = ""
    reversibility: str = ""
    evidence: dict[str, Any] = field(default_factory=dict)
    alternatives: dict[str, Any] = field(default_factory=dict)
    expires_at: float = 0.0
    nonce: str = ""
    requestor: str = ""
    args: dict[str, Any] = field(default_factory=dict)

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


def build_packet(*, agent_id: str, server: str, tool: str, backend: str,
                 program_hash: str, cost_max_usd: float,
                 budget_remaining_usd: float = 0.0, cost_basis: str = "",
                 qubits: int = 0, shots: int = 0,
                 blast_radius: str = "spend only; no data egress",
                 reversibility: str = "irreversible spend once dequeued",
                 evidence: dict[str, Any] | None = None,
                 alternatives: dict[str, Any] | None = None,
                 ttl_s: int = DEFAULT_APPROVAL_TTL_S,
                 requestor: str = "",
                 args: dict[str, Any] | None = None) -> ApprovalPacket:
    """Build a packet. All spend fields required; no silent defaults for money."""
    if cost_max_usd <= 0:
        raise ValueError("cost_max_usd must be positive: approvals never authorize unbounded spend")
    return ApprovalPacket(
        packet_id=f"appr-{secrets.token_hex(8)}",
        agent_id=agent_id, server=server, tool=tool, backend=backend,
        program_hash=program_hash, qubits=qubits, shots=shots,
        cost_max_usd=round(float(cost_max_usd), 6),
        budget_remaining_usd=round(float(budget_remaining_usd), 6),
        cost_basis=cost_basis, blast_radius=blast_radius,
        reversibility=reversibility, evidence=evidence or {},
        alternatives=alternatives or {},
        expires_at=time.time() + ttl_s, nonce=secrets.token_hex(16),
        requestor=requestor,
        args=args or {},
    )


def elicitation_form(packet: ApprovalPacket) -> dict[str, Any]:
    """Flat form-mode elicitation params (spec: flat primitives only)."""
    return {
        "method": APPROVAL_METHOD,
        "params": {
            "mode": "form",
            "message": (
                f"{packet.tool} on {packet.backend}: "
                f"spend up to ${packet.cost_max_usd:.2f} "
                f"(${packet.budget_remaining_usd:.2f} budget left). "
                f"{packet.reversibility}. Expires "
                f"{time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime(packet.expires_at))} "
                f"nonce {packet.nonce[:8]}. See console card {packet.packet_id} for evidence."
            ),
            "requestedSchema": {
                "type": "object",
                "properties": {
                    "decision": {
                        "type": "string",
                        "enum": ["approve_once", "approve_up_to_max", "deny"],
                        "description": "Approve this exact job only, up to the stated max, or deny",
                    },
                    "cost_ack_usd": {
                        "type": "number",
                        "minimum": packet.cost_max_usd,
                        "maximum": packet.cost_max_usd,
                        "description": "Re-type the maximum spend to prove you read it",
                    },
                    "reason": {
                        "type": "string",
                        "maxLength": 280,
                        "description": "Required when denying; returned to the agent",
                    },
                },
                "required": ["decision", "cost_ack_usd"],
            },
        },
    }


def _canonical_state(packet: ApprovalPacket, sub: str) -> bytes:
    args_digest = hashlib.sha256(json.dumps(packet.args, sort_keys=True).encode()).hexdigest()
    return json.dumps({
        "args_digest": args_digest,
        "cost_max_usd": packet.cost_max_usd,
        "exp": packet.expires_at,
        "nonce": packet.nonce,
        "packet_id": packet.packet_id,
        "server": packet.server,
        "sub": sub,
        "tool": packet.tool,
    }, sort_keys=True).encode()


def seal_state(packet: ApprovalPacket, sub: str, secret: bytes) -> str:
    """Opaque requestState: HMAC-bound, echoed verbatim, never parsed by clients."""
    body = _canonical_state(packet, sub)
    sig = hmac.new(secret, body, hashlib.sha256).hexdigest()
    return sig + "." + body.decode()


def open_state(state: str, secret: bytes, now: float | None = None) -> dict[str, Any]:
    """Verify and decode requestState. Raises ValueError on any failure."""
    now = time.time() if now is None else now
    try:
        sig, body = state.split(".", 1)
    except ValueError:
        raise ValueError("malformed request state")
    expect = hmac.new(secret, body.encode(), hashlib.sha256).hexdigest()
    if not hmac.compare_digest(expect, sig):
        raise ValueError("request state signature mismatch")
    try:
        data = json.loads(body)
    except json.JSONDecodeError:
        raise ValueError("request state undecodable")
    if not isinstance(data, dict) or data.get("exp", 0) <= now:
        raise ValueError("approval expired")
    for key in ("packet_id", "sub", "server", "tool", "nonce"):
        if not data.get(key):
            raise ValueError(f"request state missing {key}")
    return data


class ApprovalRegistry:
    """Single-use nonce tracking with TTL sweep, bounded size, optional disk.

    With a path, consumed live nonces are persisted atomically (0600) so a
    restart or another worker sharing the state root cannot replay a sealed
    requestState. A persistence failure refuses the approval (fail closed).
    """

    def __init__(self, path: str | os.PathLike | None = None) -> None:
        self._consumed: dict[str, float] = {}
        self._path = Path(path) if path is not None else None
        if self._path is not None:
            self._load()

    def _load(self) -> None:
        if self._path is None or not self._path.exists():
            return
        from kubona.config import atomic_write_text  # noqa: F401 - ensures shared helper import
        raw = json.loads(self._path.read_text())
        if not isinstance(raw, dict):
            raise ValueError("approval replay store corrupt: expected object")
        self._consumed = {str(k): float(v) for k, v in raw.items()}

    def _persist(self) -> None:
        if self._path is None:
            return
        self._path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        tmp = self._path.with_name(self._path.name + ".tmp")
        tmp.write_text(json.dumps(self._consumed, sort_keys=True))
        tmp.chmod(0o600)
        tmp.replace(self._path)

    def _sweep(self, now: float) -> bool:
        expired = [n for n, exp in self._consumed.items() if exp <= now]
        for n in expired:
            del self._consumed[n]
        # Never evict a still-live consumed nonce to make room: eviction is a
        # replay oracle. Refuse new approvals until the live window drains.
        if len(self._consumed) >= MAX_PENDING_NONCES:
            raise ValueError(
                "approval replay registry at capacity with live nonces: refusing new approvals"
            )
        return bool(expired)

    def consume(self, nonce: str, ttl_s: int = DEFAULT_APPROVAL_TTL_S,
                now: float | None = None) -> None:
        """Mark a nonce used. Raises on replay."""
        now = time.time() if now is None else now
        swept = self._sweep(now)
        if nonce in self._consumed:
            if swept:
                self._persist()
            raise ValueError("approval already consumed (replay refused)")
        self._consumed[nonce] = now + ttl_s
        try:
            self._persist()
        except Exception:
            del self._consumed[nonce]
            raise


PacketBuilder = Callable[..., ApprovalPacket | None]
