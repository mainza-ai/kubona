#!/usr/bin/env python3
"""Run scenario_e2e_complex.py against a disposable local kubonad + real bridge.

This is the disposable wrapper for E-12: it builds/runs a temporary kubonad on
an isolated port with a temporary ledger/state directory and invokes the live
scenario suite against it. The bridge must be a REAL gRPC bridge socket/token
(the scenario executes a real QEC experiment job); no mocks. The production
live stack is never touched.
"""

from __future__ import annotations

import argparse
import os
import secrets
import signal
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CORE = ROOT / "platform" / "core"
SCENARIO = ROOT / "scripts" / "scenario_e2e_complex.py"


def wait_for(url: str, timeout: float = 90.0) -> None:
    deadline = time.time() + timeout
    last: Exception | None = None
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=2) as response:
                if response.status < 500:
                    return
        except Exception as exc:  # noqa: BLE001
            last = exc
        time.sleep(0.5)
    raise RuntimeError(f"timed out waiting for {url}: {last}")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=18081)
    parser.add_argument("--python", default=os.environ.get("KUBONA_PYTHON") or str(ROOT / "platform" / ".venv" / "bin" / "python"))
    parser.add_argument("--keep", action="store_true", help="keep temporary state dir for inspection")
    args = parser.parse_args()

    bridge_socket = os.environ.get("KUBONA_BRIDGE_SOCKET", "").strip()
    bridge_token = (os.environ.get("KUBONA_BRIDGE_TOKEN") or os.environ.get("KUBONA_API_TOKEN") or "").strip()
    if not bridge_socket:
        print("scenario-isolated: KUBONA_BRIDGE_SOCKET is required (real bridge; no mocks)", file=sys.stderr)
        return 2
    if not bridge_token:
        print("scenario-isolated: KUBONA_BRIDGE_TOKEN is required", file=sys.stderr)
        return 2

    tmp = Path(tempfile.mkdtemp(prefix="kubona-scenario-isolated-"))
    db = tmp / "kubona.db"
    state = tmp / "state"
    state.mkdir()
    token = "isolated-scenario-token-" + secrets.token_hex(8)
    bin_path = tmp / "kubonad"
    build = subprocess.run(["go", "build", "-o", str(bin_path), "./cmd/kubonad"],
                           cwd=CORE, capture_output=True, text=True)
    if build.returncode != 0:
        print(build.stdout + build.stderr, file=sys.stderr)
        return build.returncode

    env = os.environ.copy()
    env.update({
        "KUBONA_ENV": "production",
        "KUBONA_ALLOW_STATIC_API_TOKEN": "1",
        "KUBONA_SINGLE_LAB": "1",
        "KUBONA_API_TOKEN": token,
        "KUBONA_BRIDGE_SOCKET": bridge_socket,
        "KUBONA_BRIDGE_TOKEN": bridge_token,
        "KUBONA_STATE_DIR": str(state),
        "KUBONA_RATE_CARD_PATH": str(ROOT / "platform" / "contracts" / "rate-cards.json"),
        "KUBONA_LEASE_HMAC_KEY": secrets.token_hex(32),
    })
    if not env.get("KUBONA_REVIEWER_PRIVKEY_HEX"):
        # Deterministic test-only key generated inside the disposable process env;
        # never persisted outside this temp invocation and never used by the live stack.
        env["KUBONA_ALLOW_EPHEMERAL_SIGNER"] = "1"
    proc = subprocess.Popen(
        [str(bin_path), "--db", str(db), "--bind", "127.0.0.1", "--port", str(args.port)],
        cwd=CORE, env=env, stdout=(tmp / "kubonad.log").open("w"), stderr=subprocess.STDOUT,
        start_new_session=True,
    )
    try:
        wait_for(f"http://127.0.0.1:{args.port}/api/health")
        run_env = env | {
            "KUBONA_BASE_URL": f"http://127.0.0.1:{args.port}",
            "KUBONA_API_TOKEN": token,
            "PYTHONPATH": str(ROOT / "platform"),
        }
        result = subprocess.run([args.python, str(SCENARIO)], cwd=ROOT, env=run_env)
        return result.returncode
    except Exception as exc:  # noqa: BLE001
        print(f"scenario-isolated: {exc}", file=sys.stderr)
        try:
            log = (tmp / "kubonad.log").read_text(encoding="utf-8")
            print(log[-4000:], file=sys.stderr)
        except OSError:
            pass
        return 1
    finally:
        try:
            os.killpg(os.getpgid(proc.pid), signal.SIGTERM)
            proc.wait(timeout=10)
        except Exception:  # noqa: BLE001
            try:
                os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
            except ProcessLookupError:
                pass
        if args.keep:
            print(f"scenario-isolated: state left at {tmp}")
        else:
            shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
