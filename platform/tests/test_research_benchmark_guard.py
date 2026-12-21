"""E-10: benchmark-eval requires an explicit loopback base URL and never
falls back to an implicit production/default endpoint."""

from __future__ import annotations

import pytest

from kubona.research import cli as research_cli


def test_benchmark_eval_requires_explicit_base_url(capsys):
    assert research_cli.main(["benchmark-eval", "--n", "1"]) == 2
    err = capsys.readouterr().err
    assert "--base-url is required" in err


def test_benchmark_eval_refuses_remote_without_opt_in(monkeypatch, capsys):
    monkeypatch.delenv("KUBONA_BENCHMARK_ALLOW_REMOTE", raising=False)
    assert research_cli.main(["benchmark-eval", "--base-url", "https://example.invalid", "--n", "1"]) == 2
    assert "non-loopback" in capsys.readouterr().err


def test_benchmark_eval_invalid_url_refuses(capsys):
    assert research_cli.main(["benchmark-eval", "--base-url", "not-a-url", "--n", "1"]) == 2
    assert "invalid --base-url" in capsys.readouterr().err


def test_benchmark_eval_explicit_loopback_dispatches(monkeypatch, capsys):
    import kubona.research.cli as cli

    seen = {}
    def fake_run_eval(base_url, token, provider, model, *, n=5):
        seen.update(base_url=base_url, token=token, provider=provider, model=model, n=n)
        return {"n": n, "accuracy": 1.0}
    monkeypatch.setenv("KUBONA_API_TOKEN", "tok")
    monkeypatch.setattr(cli, "run_eval", fake_run_eval)
    assert cli.main(["benchmark-eval", "--base-url", "http://127.0.0.1:18080", "--provider", "nvidia", "--model", "m", "--n", "2"]) == 0
    out = capsys.readouterr().out
    assert seen == {"base_url": "http://127.0.0.1:18080", "token": "tok", "provider": "nvidia", "model": "m", "n": 2}
    assert '"accuracy": 1.0' in out
