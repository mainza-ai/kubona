"""Outbound TLS telemetry tests (PQC-EXTRA-06)."""
from __future__ import annotations

import logging

from kubona.tls_telemetry import (
    attach_tls_telemetry,
    extract_tls_info,
    inspect_ssl_object,
    record_outbound_tls,
)


class _FakeSSL:
    def __init__(self, version, cipher):
        self._version = version
        self._cipher = cipher

    def version(self):
        return self._version

    def cipher(self):
        return (self._cipher, self._version, 256)


class _FakeSSLWithGroup(_FakeSSL):
    def get_negotiated_group(self):
        return "X25519MLKEM768"


class _FakeSSLWithGroupMethod(_FakeSSL):
    """Python 3.15 SSLSocket.group() shape (no legacy getter)."""

    def group(self):
        return "X25519MLKEM768"


class _FakeStream:
    def __init__(self, ssl_obj):
        self._ssl = ssl_obj

    def get_extra_info(self, name):
        return self._ssl if name == "ssl_object" else None


class _FakeResponse:
    def __init__(self, ssl_obj):
        self.extensions = {"network_stream": _FakeStream(ssl_obj)}


def test_inspect_ssl_object_tls13_and_group_futureproofing():
    info = inspect_ssl_object(_FakeSSL("TLSv1.3", "TLS_AES_256_GCM_SHA384"))
    assert info["tls13"] is True and info["downgrade"] is False
    assert info["tls_group"] is None and info["tls_group_available"] is False
    info2 = inspect_ssl_object(_FakeSSLWithGroup("TLSv1.3", "TLS_AES_256_GCM_SHA384"))
    assert info2["tls_group"] == "X25519MLKEM768" and info2["tls_group_available"] is True
    info3 = inspect_ssl_object(_FakeSSLWithGroupMethod("TLSv1.3", "TLS_AES_256_GCM_SHA384"))
    assert info3["tls_group"] == "X25519MLKEM768" and info3["tls_group_available"] is True
    assert inspect_ssl_object(None) is None


def test_extract_and_record_tls_downgrade_warning(caplog):
    tls12 = extract_tls_info(_FakeResponse(_FakeSSL("TLSv1.2", "ECDHE-RSA-AES256-GCM-SHA384")))
    assert tls12["tls_version"] == "TLSv1.2" and tls12["downgrade"] is True
    logger = logging.getLogger("test.kubona.tls")
    with caplog.at_level(logging.INFO, logger="test.kubona.tls"):
        out = record_outbound_tls(
            _FakeResponse(_FakeSSL("TLSv1.3", "TLS_AES_256_GCM_SHA384")),
            purpose="unit", logger=logger,
        )
        assert out["tls13"] is True
        record_outbound_tls(_FakeResponse(_FakeSSL("TLSv1.2", "ECDHE-RSA")), purpose="unit", logger=logger)
    assert any("outbound_tls_downgrade" in r.message for r in caplog.records)
    assert any("outbound_tls" in r.message for r in caplog.records)


def test_attach_tls_telemetry_is_idempotent():
    class _Client:
        def __init__(self):
            self.event_hooks = {"response": []}

    c = _Client()
    attach_tls_telemetry(c, purpose="p1")
    attach_tls_telemetry(c, purpose="p2")
    assert len(c.event_hooks["response"]) == 1
    assert extract_tls_info(object()) is None
