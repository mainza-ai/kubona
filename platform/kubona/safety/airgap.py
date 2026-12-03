"""Single canonical air-gap posture check across all Python modules.

Honors all three historical environment variables (`KUBONA_AIR_GAPPED`,
`KUBONA_AIRGAP`, and `KUBONA_OFFLINE`) so setting any of them consistently
blocks outbound network calls everywhere.
"""

from __future__ import annotations

import os

_TRUTHY = frozenset({"1", "true", "yes", "on"})


def is_airgapped() -> bool:
    """Return True if any Kubona air-gap / offline environment variable is enabled."""
    for name in ("KUBONA_AIR_GAPPED", "KUBONA_AIRGAP", "KUBONA_OFFLINE"):
        if (os.environ.get(name) or "").strip().lower() in _TRUTHY:
            return True
    return False
