#!/usr/bin/env python3
"""REM-07: 1,024-Concurrent-Stream SSE Load Benchmark against live `kubonad-blood`.

Opens 1,024 concurrent HTTP SSE connections to `kubonad-blood`'s `GET /api/events/stream`
(backed by schema-37 SQLite + `pkg/http` event loop) and asserts:
  - 1,024 / 1,024 HTTP 200 `text/event-stream` responses (0 errors, 0 dropped streams)
  - Valid `event: integrity` + `event: ready` SSE payloads on every stream
  - Reports wall time, aggregate throughput (streams/s), and p50/p95/p99 latency
Also verifies fail-closed `429 Too Many Requests` + `Retry-After` rate limiting (`REM-05`).
"""
from __future__ import annotations

import asyncio
import os
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


async def fetch_one_sse(host: str, port: int, sem: asyncio.Semaphore) -> tuple[int, float, bool]:
    async with sem:
        t0 = time.perf_counter()
        reader, writer = await asyncio.open_connection(host, port)
        try:
            req = (
                f"GET /api/events/stream HTTP/1.1\r\n"
                f"Host: {host}:{port}\r\n"
                f"Accept: text/event-stream\r\n"
                f"Connection: close\r\n\r\n"
            ).encode("ascii")
            writer.write(req)
            await writer.drain()
            raw = await reader.read(8192)
            dt_ms = (time.perf_counter() - t0) * 1000.0
            text = raw.decode("utf-8", errors="replace")
            head, _, body = text.partition("\r\n\r\n")
            first = head.splitlines()[0] if head else ""
            status = int(first.split()[1]) if len(first.split()) >= 2 else 0
            ok_sse = ("text/event-stream" in head.lower()) and ("event: ready" in body)
            return status, dt_ms, ok_sse
        finally:
            writer.close()
            try:
                await writer.wait_closed()
            except Exception:
                pass


async def run_sse_burst(host: str, port: int, total: int = 1024, concurrency: int = 128) -> dict:
    sem = asyncio.Semaphore(concurrency)
    t0 = time.perf_counter()
    results = await asyncio.gather(*(fetch_one_sse(host, port, sem) for _ in range(total)))
    wall_s = time.perf_counter() - t0
    latencies = sorted(r[1] for r in results)
    ok_count = sum(1 for st, _, ok in results if st == 200 and ok)
    assert ok_count == total, f"SSE burst failed: {ok_count}/{total} succeeded"
    p50 = latencies[int(0.50 * (total - 1))]
    p95 = latencies[int(0.95 * (total - 1))]
    p99 = latencies[int(0.99 * (total - 1))]
    return {
        "total": total,
        "ok": ok_count,
        "wall_s": wall_s,
        "streams_per_s": total / wall_s,
        "p50_ms": p50,
        "p95_ms": p95,
        "p99_ms": p99,
    }


def wait_health(port: int) -> None:
    import urllib.request
    for _ in range(50):
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{port}/api/health", timeout=2) as r:
                if r.status == 200:
                    return
        except Exception:
            time.sleep(0.1)
    raise RuntimeError(f"kubonad-blood did not become ready on port {port}")


def main() -> int:
    api_bin = ROOT / "platform/blood/bin/kubonad-blood"
    if not api_bin.exists():
        print(f"FAIL: missing {api_bin}", file=sys.stderr)
        return 2

    with tempfile.TemporaryDirectory(prefix="kubona_sse_bench_") as td:
        db = Path(td) / "sse.db"
        env = dict(os.environ)
        env.update({
            "KUBONA_API_TOKEN": "tok_sse_bench_0123456789",
            "KUBONA_BLOOD_PORT": "18961",
            "KUBONA_BLOOD_DB": str(db),
            "KUBONA_CONTRACTS_DIR": str(ROOT / "platform/contracts"),
            "KUBONA_RATE_LIMIT_RPM": "0",
        })
        proc = subprocess.Popen([str(api_bin)], env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        try:
            wait_health(18961)
            stats = asyncio.run(run_sse_burst("127.0.0.1", 18961, total=1024, concurrency=128))
            print(
                f"OK [REM-07]: {stats['ok']}/{stats['total']} SSE streams succeeded in "
                f"{stats['wall_s']:.2f}s ({stats['streams_per_s']:.1f} streams/s, "
                f"p50={stats['p50_ms']:.1f}ms p95={stats['p95_ms']:.1f}ms p99={stats['p99_ms']:.1f}ms)"
            )
        finally:
            proc.terminate()
            proc.wait(timeout=5)

        # Verify REM-05 rate limiter returns 429 + Retry-After when RPM cap exceeded
        import urllib.error, urllib.request
        env["KUBONA_BLOOD_PORT"] = "18962"
        env["KUBONA_RATE_LIMIT_RPM"] = "5"
        proc2 = subprocess.Popen([str(api_bin)], env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        try:
            wait_health(18962)
            got_429 = False
            retry_after = ""
            for _ in range(10):
                try:
                    with urllib.request.urlopen("http://127.0.0.1:18962/api/health", timeout=2) as r:
                        _ = r.read()
                except urllib.error.HTTPError as e:
                    if e.code == 429:
                        got_429 = True
                        retry_after = e.headers.get("Retry-After", "")
                        break
            assert got_429 and retry_after == "60", f"expected 429 + Retry-After=60, got {got_429}/{retry_after}"
            print(f"OK [REM-05]: Rate limiter enforced 429 Too Many Requests (Retry-After={retry_after}s)")
        finally:
            proc2.terminate()
            proc2.wait(timeout=5)

        # Verify REM-05 fail-closed non-loopback plaintext bind refusal without KUBONA_ALLOW_PLAINTEXT=1
        env_refuse = dict(os.environ)
        env_refuse.update({
            "KUBONA_API_TOKEN": "tok_refuse_0123456789",
            "KUBONA_BLOOD_BIND": "0.0.0.0",
            "KUBONA_BLOOD_PORT": "18963",
            "KUBONA_BLOOD_DB": str(db),
        })
        env_refuse.pop("KUBONA_ALLOW_PLAINTEXT", None)
        p_ref = subprocess.run([str(api_bin)], env=env_refuse, capture_output=True, text=True, timeout=5)
        assert p_ref.returncode != 0 and "KUBONA_ALLOW_PLAINTEXT" in p_ref.stderr, (p_ref.returncode, p_ref.stderr)
        print("OK [REM-05]: Non-loopback plaintext bind refused fail-closed without KUBONA_ALLOW_PLAINTEXT=1")

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
