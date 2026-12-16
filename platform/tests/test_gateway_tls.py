"""TLS listener configuration for Python MCP gateway and console API."""
import pytest

from kubona.run import gateway_tls_kwargs
from kubona.console_api import console_tls_kwargs


def test_gateway_tls_requires_pair_and_passes_paths(monkeypatch):
    monkeypatch.delenv("KUBONA_GATEWAY_TLS_CERT", raising=False)
    monkeypatch.delenv("KUBONA_GATEWAY_TLS_KEY", raising=False)
    assert gateway_tls_kwargs() == {}
    monkeypatch.setenv("KUBONA_GATEWAY_TLS_CERT", "/certs/fullchain.pem")
    with pytest.raises(SystemExit, match="both"):
        gateway_tls_kwargs()
    monkeypatch.setenv("KUBONA_GATEWAY_TLS_KEY", "/certs/privkey.pem")
    assert gateway_tls_kwargs() == {"ssl_certfile": "/certs/fullchain.pem", "ssl_keyfile": "/certs/privkey.pem"}


def test_console_tls_requires_pair_and_passes_paths(monkeypatch):
    monkeypatch.delenv("KUBONA_CONSOLE_API_TLS_CERT", raising=False)
    monkeypatch.delenv("KUBONA_CONSOLE_API_TLS_KEY", raising=False)
    assert console_tls_kwargs() == {}
    monkeypatch.setenv("KUBONA_CONSOLE_API_TLS_KEY", "/certs/privkey.pem")
    with pytest.raises(SystemExit, match="both"):
        console_tls_kwargs()
    monkeypatch.setenv("KUBONA_CONSOLE_API_TLS_CERT", "/certs/fullchain.pem")
    assert console_tls_kwargs() == {"ssl_certfile": "/certs/fullchain.pem", "ssl_keyfile": "/certs/privkey.pem"}
