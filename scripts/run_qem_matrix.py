#!/usr/bin/env python3
"""Run the offline no-spend QEM matrix and write a reproducible JSON report.

Usage: python3 scripts/run_qem_matrix.py [--config PATH] [--out PATH] [--seed N] [--shots N] [--no-archive]
Exit non-zero on refusal/error. Default output is stdout JSON; offline only.
"""
from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    # If invoked with a bare system interpreter, re-exec into the repo venv
    # when present so pinned dependencies (cryptography/numpy/scipy) resolve.
    try:
        import importlib.util
        if importlib.util.find_spec("cryptography") is None:
            venv_py = root / "platform" / ".venv" / "bin" / "python"
            if venv_py.exists() and Path(sys.executable).resolve() != venv_py.resolve():
                import os
                os.execv(str(venv_py), [str(venv_py), str(Path(__file__).resolve()), *sys.argv[1:]])
    except OSError:
        pass
    sys.path.insert(0, str(root / "platform"))
    ap = argparse.ArgumentParser()
    ap.add_argument("--config", default=str(root / "benchmarks" / "qem" / "matrix_v1.json"))
    ap.add_argument("--out", default="")
    ap.add_argument("--seed", type=int, default=None)
    ap.add_argument("--shots", type=int, default=None)
    ap.add_argument("--no-archive", action="store_true")
    args = ap.parse_args()
    from kubona.chemistry.qem_matrix import run_qem_matrix

    res = run_qem_matrix(config_path=args.config, seed_override=args.seed,
                         shots_override=args.shots, archive=not args.no_archive)
    text = json.dumps(res, sort_keys=True, indent=2)
    if args.out:
        Path(args.out).write_text(text + "\n", encoding="utf-8")
    else:
        print(text)
    return 0 if res.get("success") else 1


if __name__ == "__main__":
    raise SystemExit(main())
