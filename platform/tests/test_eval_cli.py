"""H-10: `kubona eval` refuses a non-admissible corpus before any container."""

from __future__ import annotations

import json
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from kubona.run import _eval_cli  # noqa: E402


def test_eval_refuses_a_non_permitted_corpus(tmp_path, capsys):
    corpus = tmp_path / "bad.json"
    corpus.write_text(json.dumps({
        "_meta": {"license": "proprietary", "provenance": {"source": "vendor"}},
        "t1": {"prompt": "def f():\n    return 1\n", "tests": "assert f() == 1",
               "reference": "", "entry_point": "f"},
    }))
    code = _eval_cli(["--corpus", str(corpus)])
    out = capsys.readouterr().out
    assert code == 1
    assert "corpus refused" in out
    assert "not admissible" in out


def test_eval_refuses_an_unknown_task(tmp_path, capsys):
    corpus = tmp_path / "ok.json"
    corpus.write_text(json.dumps({
        "_meta": {"license": "Apache-2.0", "provenance": "upstream", "source_url": "https://example.test", "retrieved_at": "2026-12-13"},
        "t1": {"prompt": "def f():\n    return 1\n", "tests": "assert f() == 1",
               "reference": "", "entry_point": "f"},
    }))
    code = _eval_cli(["--corpus", str(corpus), "--task", "missing"])
    assert code == 1
    assert "unknown task" in capsys.readouterr().out
