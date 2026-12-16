"""Compatibility re-export of the legacy hybrid transport.

The implementation lives under ``kubona.crypto`` (facade boundary) and remains
DEPRECATED/NON-PRODUCTION; this module keeps existing imports stable.
"""
from kubona.crypto.hybrid_transport import (  # noqa: F401
    HYBRID_SUITE,
    HybridKeyPair,
    HybridPublic,
    HybridSession,
    TransportError,
    handshake_initiator,
    handshake_responder,
)

__all__ = [
    "HYBRID_SUITE", "HybridKeyPair", "HybridPublic", "HybridSession",
    "TransportError", "handshake_initiator", "handshake_responder",
]
