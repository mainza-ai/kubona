"""CLI for the Python research worker.

Usage:
  python -m kubona.research qec-lab --distances 3,5 --shots 100
  python -m kubona.research barren-plateau --qubits 4 --depth 3
  python -m kubona.research symbolic-regression --input data.json
  python -m kubona.research mlip --input data.json
  python -m kubona.research lacuna-search --query "surface code" --type paper
"""

from __future__ import annotations

import argparse
import json
import sys
from typing import Any

from kubona.research import CAPABILITIES
from kubona.research.barren_plateau import gradient_variance
from kubona.research.benchmark_eval import run_eval
from kubona.research.gnn_mlip import screen_graphs
from kubona.research.lacuna import LacunaClient
from kubona.research.mlip import screen_candidates
from kubona.research.qec_lab import run_decoder_lab
from kubona.research.reproduce import default_image, run_reproduction
from kubona.research.symbolic_regression import discover_law


def _read_json(path: str | None) -> dict[str, Any]:
    if path:
        return json.loads(open(path, encoding="utf-8").read())
    return json.load(sys.stdin)


def main(argv: list[str] | None = None) -> int:
    p = argparse.ArgumentParser(prog="kubona-research")
    sub = p.add_subparsers(dest="cmd", required=True)
    sub.add_parser("capabilities")
    q = sub.add_parser("qec-lab")
    q.add_argument("--distances", default="3,5")
    q.add_argument("--rounds", type=int, default=3)
    q.add_argument("--shots", type=int, default=100)
    q.add_argument("--error", type=float, default=0.001)
    b = sub.add_parser("barren-plateau")
    b.add_argument("--qubits", type=int, default=4)
    b.add_argument("--depth", type=int, default=3)
    b.add_argument("--samples", type=int, default=24)
    s = sub.add_parser("symbolic-regression")
    s.add_argument("--input")
    m = sub.add_parser("mlip")
    m.add_argument("--input")
    g = sub.add_parser("graph-mlip")
    g.add_argument("--input")
    r = sub.add_parser("reproduce")
    r.add_argument("--manifest", required=True)
    r.add_argument("--root", required=True)
    r.add_argument("--image", default="")
    r.add_argument("--timeout", type=int, default=600)
    ev = sub.add_parser("benchmark-eval")
    ev.add_argument("--base-url", default="", help="explicit Kubona API base URL (required; loopback/local only unless KUBONA_BENCHMARK_ALLOW_REMOTE=1)")
    ev.add_argument("--provider", default="")
    ev.add_argument("--model", default="")
    ev.add_argument("--n", type=int, default=5)
    lac = sub.add_parser("lacuna-search")
    lac.add_argument("--query", required=True)
    lac.add_argument("--type", default="paper")
    lac.add_argument("--limit", type=int, default=5)
    lac.add_argument("--cache")
    args = p.parse_args(argv)

    if args.cmd == "capabilities":
        out = CAPABILITIES
    elif args.cmd == "qec-lab":
        out = run_decoder_lab([int(x) for x in args.distances.split(",")], rounds=args.rounds,
                              shots=args.shots, physical_error=args.error)
    elif args.cmd == "barren-plateau":
        out = gradient_variance(args.qubits, args.depth, args.samples)
    elif args.cmd == "symbolic-regression":
        data = _read_json(args.input)
        out = discover_law(data["x"], data["y"], max_terms=data.get("max_terms", 4))
    elif args.cmd == "mlip":
        data = _read_json(args.input)
        out = screen_candidates(data["train_descriptors"], data["train_energies"], data["candidates"])
    elif args.cmd == "graph-mlip":
        data = _read_json(args.input)
        out = screen_graphs(data["train"], data["energies"], data["candidates"])
    elif args.cmd == "reproduce":
        manifest = _read_json(args.manifest)
        out = run_reproduction(manifest, args.root, image=args.image or default_image(), timeout=args.timeout)
    elif args.cmd == "benchmark-eval":
        import os
        from urllib.parse import urlparse
        token = os.environ.get("KUBONA_API_TOKEN", "")
        base = (args.base_url or "").strip()
        if not base:
            print("benchmark-eval: --base-url is required (no implicit localhost/production default)", file=sys.stderr)
            return 2
        parsed = urlparse(base)
        if parsed.scheme not in ("http", "https") or not parsed.hostname:
            print(f"benchmark-eval: invalid --base-url {base!r}", file=sys.stderr)
            return 2
        loopback = parsed.hostname in ("localhost", "127.0.0.1", "::1")
        if not loopback and os.environ.get("KUBONA_BENCHMARK_ALLOW_REMOTE", "").strip() != "1":
            print("benchmark-eval: refusing non-loopback --base-url without KUBONA_BENCHMARK_ALLOW_REMOTE=1 (never send benchmark prompts to an unintended host)", file=sys.stderr)
            return 2
        provider, model = args.provider, args.model
        if not provider or not model:
            import urllib.request as _u
            with _u.urlopen(base.rstrip("/") + "/api/llm/settings") as r:
                st = json.load(r)
            provider, model = st["active_provider"], st["active_model"]
        out = run_eval(base, token, provider, model, n=args.n)
    elif args.cmd == "lacuna-search":
        client = LacunaClient(cache_path=args.cache)
        out = client.search(args.query, search_type=args.type, limit=args.limit)
        client.close()
    else:  # pragma: no cover
        return 2
    json.dump(out, sys.stdout, indent=2, sort_keys=True)
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
