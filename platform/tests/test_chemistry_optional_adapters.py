"""C2.9 optional adapter feature detection + fail-closed refusals."""

from __future__ import annotations

import pytest

from kubona.chemistry import (
    OptionalAdapterUnavailable,
    optional_adapter_status,
    require_optional_adapter,
)


def test_optional_status_reports_absent_and_refuses_without_fabrication():
    status = optional_adapter_status()
    assert status["schema"] == "kubona.chemistry.optional_adapters/v1"
    assert status["default_off"] is True
    assert status["core_requires_none"] is True
    assert status["adopted_optional_adapters"] == []
    assert "qdk_chemistry" in status["adapters"]
    for row in status["adapters"].values():
        assert row["load_bearing"] is False and row["enabled"] is False
        assert isinstance(row["installed"], bool)
    # In the pinned environment these optional packages are absent (or if ever added,
    # they still require explicit adoption and this adapter refuses until enabled).
    for name in ("qdk_chemistry", "trexio", "qcelemental", "qiskit_sqd", "ffsim"):
        with pytest.raises(OptionalAdapterUnavailable) as ei:
            require_optional_adapter(name, {"probe": True})
        assert ei.value.code == "unsupported_method"
        assert name in str(ei.value)
    with pytest.raises(OptionalAdapterUnavailable):
        require_optional_adapter("unknown_adapter")
