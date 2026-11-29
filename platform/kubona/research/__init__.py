"""Kubona research worker (PRA science-specific operations).

The Go evidence kernel owns calibrated intervals, routing, gates, and storage.
This package owns the operations that need numerical/scientific libraries:
QEC decoder benchmarking, barren-plateau diagnostics, symbolic regression,
MLIP screening, and the Lacuna sidecar client.
"""

from __future__ import annotations

CAPABILITIES = [
    {"id": "PRA-10", "name": "Lacuna sidecar", "status": "python"},
    {"id": "PRA-14", "name": "containerized reproduction", "status": "python"},
    {"id": "PRA-16", "name": "QEC decoder lab", "status": "python"},
    {"id": "PRA-19", "name": "barren-plateau diagnostics", "status": "python"},
    {"id": "PRA-21", "name": "GNN/MLIP screening", "status": "python"},
    {"id": "PRA-23", "name": "symbolic regression", "status": "python"},
]
