"""Test-session defaults.

Production MCP state-plane resolution is fail-closed unless explicitly chosen.
Unit tests run the isolated in-process Python plane, so opt into it here only
when the test environment did not already select a plane.
"""

from __future__ import annotations

import os

import pytest


@pytest.fixture(autouse=True, scope="session")
def _explicit_local_mcp_plane():
    os.environ.setdefault("KUBONA_MCP_PLANE", "local")
    yield
