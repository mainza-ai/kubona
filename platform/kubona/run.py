"""Kubona `serve` entrypoint — bring the whole platform up as one system.

Boots:
  - a federated gateway with OAuth2-signed-token auth (production: persistent
    signing key, aud/nbf-verified; local/CI: dev token unless KUBONA_ENV=production)
  - all five MCP servers mounted (compiler, execution, cost, provenance, control)
  - the console REST API (read/approve-only control plane)

Run:  python -m kubona.run serve        (or `kubona serve` once installed)
Config via env: KUBONA_ENV, KUBONA_CONSOLE_TOKEN, KUBONA_CONSOLE_PORT,
KUBONA_STATE_DIR, KUBONA_LEDGER, KUBONA_SIGNING_KEY (optional PEM).
"""

from __future__ import annotations

import os
import sys
from pathlib import Path
from kubona import config
from kubona.mcp.gateway import KubonaGateway
from kubona.mcp.servers._mount import build_gateway
from kubona.security.oauth import (
    CompositeAuthProvider, OAuth2AccessTokenProvider, OAuth2TokenIssuer,
)


def _load_or_seed_signing_key() -> bytes:
    """Reuse a persisted Ed25519 private key so issued tokens survive restarts."""
    from kubona.security.oauth import load_or_seed_signing_key
    return load_or_seed_signing_key()


def build_auth():
    """Production auth: OAuth2-signed tokens + server-side opaque agent tokens.

    Fail-closed: in KUBONA_ENV=production with no token configured, callers get
    unauthorized (the gateway requires a verified token); the dev token is only
    used explicitly outside production.
    """
    from kubona.security.oauth import OpaqueTokenAuthProvider
    from kubona.security.opaque_tokens import OpaqueTokenStore

    # Default constructor resolves the keyring purpose `oauth` when
    # KUBONA_KEYRING_PATH is configured, else the sealed legacy PEM.
    issuer = OAuth2TokenIssuer()
    token_path = (os.environ.get("KUBONA_AGENT_TOKENS_PATH", "").strip()
                  or str(config.state_path("agent_tokens.json")))
    principals_path = (os.environ.get("KUBONA_AGENT_PRINCIPALS_PATH", "").strip()
                       or str(config.state_path("agent_principals.json")))
    from kubona.security.principals import PrincipalStore
    principal_store = PrincipalStore(principals_path)
    token_store = OpaqueTokenStore(token_path, principals_store=principal_store)
    if os.environ.get("KUBONA_AGENT_REQUIRE_PRINCIPAL") == "1":
        token_store.set_require_principal(True)
    opaque = OpaqueTokenAuthProvider(token_store)
    return CompositeAuthProvider(OAuth2AccessTokenProvider(issuer=issuer), opaque)


def make_gateway(*, require_auth: bool = True,
                 production: bool | None = None) -> KubonaGateway:
    """A gateway authenticated with the real OAuth2 issuer (not the dev shim).

    Single builder (W2.14): the mount table lives in
    `kubona.mcp.servers._mount.build_gateway` — this function only supplies
    the production auth + persistent audit export, so the production tool
    surface cannot drift from the tested one.

    `require_auth=False` is for local/CI-only smoke tests; production always
    requires auth.
    """
    use_prod = (config.is_production() if production is None else production)
    auth = build_auth()
    # persistent audit export (JSONL under the state root) so ops can review every call
    return build_gateway(
        require_auth=require_auth if not use_prod else True,
        auth=auth,
        audit_path=str(config.state_path("audit.jsonl")),
    )


def serve(*, host: str = "127.0.0.1", port: int | None = None) -> None:
    """Boot the console REST API (backed by the production-authorized gateway).

    `host`/`port` are threaded into the server (W2.14); `port=None` keeps
    the KUBONA_CONSOLE_PORT env default.
    """
    from kubona.logging import setup_logging
    setup_logging(log_dir=None)
    if config.is_production() and config.console_token() is None:
        raise SystemExit(
            "FAIL-CLOSED: KUBONA_ENV=production requires KUBONA_CONSOLE_TOKEN to be set."
        )
    from kubona.console_api import main

    main(host=host, port=port)  # console_api.main() runs uvicorn on host/port


def gateway_tls_kwargs() -> dict[str, str]:
    """TLS listener options for the Python MCP gateway (fail-closed pair).

    Set both KUBONA_GATEWAY_TLS_CERT and KUBONA_GATEWAY_TLS_KEY (PEM paths,
    0600 key) to serve HTTPS/TLS directly; or keep loopback HTTP behind the
    compose tls-proxy profile. One set without the other refuses to start.
    """
    cert = os.environ.get("KUBONA_GATEWAY_TLS_CERT", "").strip()
    key = os.environ.get("KUBONA_GATEWAY_TLS_KEY", "").strip()
    if bool(cert) != bool(key):
        raise SystemExit(
            "FAIL-CLOSED: set both KUBONA_GATEWAY_TLS_CERT and KUBONA_GATEWAY_TLS_KEY, or neither"
        )
    if cert:
        return {"ssl_certfile": cert, "ssl_keyfile": key}
    return {}


def _configure_mcp_service_token() -> None:
    """Ensure production MCP tools have a scoped outbound kubonad credential.

    Explicit ``KUBONA_MCP_TOKEN`` wins. Otherwise in production (or when
    ``KUBONA_MCP_SERVICE_AUTO=1``) an owner-bound opaque token for the fixed
    ``agp_mcp_gateway`` principal is issued/rotated into a 0600 state file.
    ``KUBONA_MCP_SERVICE_AUTO=0`` keeps the legacy static-token fallback for
    an explicit break-glass deployment.
    """
    if os.environ.get("KUBONA_MCP_TOKEN", "").strip():
        return
    auto = os.environ.get("KUBONA_MCP_SERVICE_AUTO", "").strip().lower()
    if auto in ("0", "false", "no", "off"):
        return
    if not (config.is_production() or auto in ("1", "true", "yes", "on")):
        return
    from kubona.mcp.outbound_auth import ensure_service_token, service_token_file

    ensure_service_token()
    os.environ.setdefault("KUBONA_MCP_TOKEN_FILE", str(service_token_file()))


def serve_gateway(*, host: str | None = None, port: int | None = None) -> None:
    """Boot the HTTP gateway transport (streamable-HTTP MCP surface, G8).

    In production this is the network-facing entry point: OAuth2 bearer +
    opaque agent tokens, backed by the production-authorized gateway. TLS is
    terminated at the edge (compose tls-proxy profile fronts :8123 on TLS1.3)
    or directly when KUBONA_GATEWAY_TLS_CERT/KEY are configured.
    """
    from uvicorn import Config, Server

    from kubona.mcp.http_gateway import make_http_gateway

    _configure_mcp_service_token()
    if (os.environ.get("KUBONA_MCP_TOKEN_FILE", "").strip()
            and not os.environ.get("KUBONA_MCP_TOKEN", "").strip()):
        from kubona.mcp.outbound_auth import start_service_token_rotator

        start_service_token_rotator()
    tls_kwargs = gateway_tls_kwargs()
    gateway = make_gateway(require_auth=True)
    app = make_http_gateway(gateway, secure_session=None)  # TLS terminates the wire
    # W2.14: explicit `host=`/`port=` win; otherwise env defaults (never ignored).
    resolved_host = host if host is not None else os.environ.get("KUBONA_GATEWAY_HOST", "127.0.0.1")
    resolved_port = port if port is not None else int(os.environ.get("KUBONA_GATEWAY_PORT", "8123"))
    cfg = Config(app, host=resolved_host, port=resolved_port, log_level="warning", **tls_kwargs)
    Server(cfg).run()


def _doctor_providers() -> str:
    """Provider inventory (local registry read, no network, no keys)."""
    try:
        from kubona.providers import list_providers
        names = sorted(list_providers())
        return f"{len(names)} ({', '.join(names[:5])}{'...' if len(names) > 5 else ''})"
    except Exception as e:  # noqa: BLE001 — doctor reports, never crashes
        return f"unavailable: {e}"


def _doctor_ledger() -> str:
    """Sidecar ledger readability (parse check only, not chain validation:
    live daemons append concurrently, so a torn read must never report
    CORRUPT — counts + JSON shape only, chain validity stays with the
    ledger's own tests)."""
    import json

    try:
        path = config.ledger_path()
    except Exception as e:  # noqa: BLE001
        return f"unresolvable: {e}"
    if not path.exists():
        return "missing (fresh state — nothing recorded yet)"
    try:
        lines = [ln for ln in path.read_text().splitlines() if ln.strip()]
        for ln in lines:
            json.loads(ln)
        return f"{len(lines)} records, parseable"
    except Exception as e:  # noqa: BLE001
        return f"unreadable: {e}"


def _doctor_skill() -> str:
    """Operator-guidance surface health (repo checkouts carry it;
    package installs legitimately do not — reported neutrally)."""
    from pathlib import Path

    import kubona

    skill = Path(kubona.__file__).resolve().parents[2] / "skills" / "kubona" / "SKILL.md"
    if not skill.exists():
        return "absent (repo checkout only)"
    return f"present {skill.stat().st_size} bytes"


def _doctor_taxonomy() -> str:
    """Shared event taxonomy loads (agents depend on the closed kind set)."""
    import json
    from pathlib import Path

    import kubona

    contract = Path(kubona.__file__).resolve().parents[1] / "contracts" / "event-types.json"
    try:
        kinds = len(json.loads(contract.read_text())["types"])
        return f"{kinds} kinds"
    except Exception as e:  # noqa: BLE001
        return f"unreadable: {e}"


def _doctor_uv_lock_sync() -> tuple[str, bool]:
    """Verify key installed Python SDK versions match platform/uv.lock (P3-01)."""
    import importlib.metadata
    import re
    from pathlib import Path

    import kubona

    lock_path = Path(kubona.__file__).resolve().parents[1] / "uv.lock"
    if not lock_path.exists():
        return "uv.lock absent (package install)", True
    try:
        text = lock_path.read_text(encoding="utf-8")
        locked: dict[str, str] = {}
        for m in re.finditer(
            r'\[\[package\]\]\s+name\s*=\s*"([^"]+)"\s+version\s*=\s*"([^"]+)"',
            text,
        ):
            locked[m.group(1).lower()] = m.group(2)
        tracked = ("qiskit", "qiskit-ibm-runtime", "stim", "pymatching")
        drifts: list[str] = []
        checked = 0
        for pkg in tracked:
            expected = locked.get(pkg)
            if not expected:
                continue
            try:
                installed = importlib.metadata.version(pkg)
            except importlib.metadata.PackageNotFoundError:
                continue
            checked += 1
            if installed != expected:
                drifts.append(f"{pkg} installed={installed} != lock={expected}")
        if drifts:
            return "DRIFT — " + "; ".join(drifts), False
        return f"{checked} locked packages match uv.lock", True
    except Exception as e:  # noqa: BLE001
        return f"unreadable: {e}", False


def _load_dotenv_file(path: "Path") -> None:
    """Load KEY=VALUE lines without overriding the process environment."""
    from pathlib import Path

    try:
        for line in Path(path).read_text().splitlines():
            line = line.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            k, v = line.split("=", 1)
            k = k.strip()
            v = v.strip().strip('"\'')
            if k and not os.environ.get(k):
                os.environ[k] = v
    except Exception:
        return


def _contracts_dir() -> "Path":
    """Contracts directory (shipped in the repo/image, env-overridable)."""
    from pathlib import Path

    override = os.environ.get("KUBONA_CONTRACTS_DIR", "").strip()
    if override:
        return Path(override).expanduser()
    import kubona

    return Path(kubona.__file__).resolve().parents[1] / "contracts"


def _doctor_rate_card() -> tuple[str, bool]:
    """Rate-card freshness (hard boot gate). Returns (text, ok)."""
    import json
    from datetime import datetime, timedelta, timezone

    path = _contracts_dir() / "rate-cards.json"
    try:
        card = json.loads(path.read_text())
        effective = datetime.strptime(str(card["effective_date"]), "%Y-%m-%d").date()
        window = int(card["stale_after_days"])
        stale_on = effective + timedelta(days=window)
        today = datetime.now(timezone.utc).date()
        days = (stale_on - today).days
        text = f"{card.get('version', '?')} effective {effective} (stale {stale_on}, {days:+d}d)"
        if card.get("heuristic") is True:
            text += " · heuristic"
        if days < 0:
            return f"STALE — {text}; update before cloud/lens pricing", False
        return text, True
    except Exception as e:  # noqa: BLE001 — doctor reports, never crashes
        return f"unreadable: {e}", False


def _doctor_fk(db_path: "Path | None" = None) -> tuple[str, bool]:
    """FK orphan count on the Go ledger (read-only). Missing DB is not a failure."""
    import sqlite3

    if db_path is None:
        try:
            db_path = config.state_path("kubona.db")
        except Exception as e:  # noqa: BLE001
            return f"unresolvable: {e}", False
    if not db_path.exists():
        return "absent (fresh state — nothing to audit)", True
    try:
        conn = sqlite3.connect(f"file:{db_path}?mode=ro", uri=True)
        try:
            rows = conn.execute("PRAGMA foreign_key_check").fetchall()
        finally:
            conn.close()
        if rows:
            return f"{len(rows)} orphan row(s) — run `kubonad fk-quarantine --apply` after backup", False
        return f"clean ({db_path.name})", True
    except Exception as e:  # noqa: BLE001
        return f"unreadable: {e}", False


def _doctor_backups() -> tuple[str, bool]:
    """Scheduled-backup freshness/failure. Absence is optional, not fatal."""
    import re
    from datetime import datetime, timedelta, timezone

    raw_dir = os.environ.get("KUBONA_BACKUP_DIR", "").strip()
    try:
        backup_dir = Path(raw_dir) if raw_dir else config.state_path("backups")
    except Exception as e:  # noqa: BLE001
        return f"unresolvable: {e}", False
    if not backup_dir.exists():
        return "absent (backup profile not enabled)", True
    pattern = re.compile(r"\.backup-(\d{8}T\d{6}Z)(?:\.age)?$")
    newest = None
    count = 0
    try:
        for entry in backup_dir.iterdir():
            if not entry.is_file():
                continue
            m = pattern.search(entry.name)
            if not m:
                continue
            count += 1
            try:
                at = datetime.strptime(m.group(1), "%Y%m%dT%H%M%SZ").replace(tzinfo=timezone.utc)
            except ValueError:
                continue
            if newest is None or at > newest:
                newest = at
    except Exception as e:  # noqa: BLE001
        return f"unreadable: {e}", False
    if count == 0 or newest is None:
        return f"no verified backups in {backup_dir}", False
    max_age_text = os.environ.get("KUBONA_BACKUP_MAX_AGE", "26h").strip()
    try:
        unit = max_age_text[-1]
        amount = int(max_age_text[:-1])
        if unit == "h":
            max_age = timedelta(hours=amount)
        elif unit == "m":
            max_age = timedelta(minutes=amount)
        elif unit == "d":
            max_age = timedelta(days=amount)
        else:
            raise ValueError("use h/m/d suffix")
    except Exception:
        return f"invalid KUBONA_BACKUP_MAX_AGE={max_age_text!r}", False
    age = datetime.now(timezone.utc) - newest
    if age > max_age:
        return f"STALE — newest {newest.isoformat()} ({age} old, max {max_age_text})", False
    # A failed attempt newer than the last success is a silent backup outage.
    success = backup_dir / ".last-success"
    failure = backup_dir / ".last-failure"
    if failure.exists() and (not success.exists() or failure.stat().st_mtime > success.stat().st_mtime):
        return f"last attempt FAILED; newest copy {age} old", False
    return f"{count} verified artifact(s); newest {age} old (max {max_age_text})", True


def _doctor_llm() -> tuple[str, bool]:
    """Effective LLM posture from the Go settings DB when present, else env.

    L-06: for a configured local provider, probe the engine's /models endpoint
    and report the HTTP status/transport failure (and Host alias retry detail)
    rather than printing an apparently healthy active=... posture. A dead
    local engine is a doctor warning; cloud fallback still requires the
    explicit KUBONA_LLM_CLOUD=1 opt-in.
    """
    import json
    import sqlite3
    import urllib.error
    import urllib.parse
    import urllib.request

    provider = os.environ.get("KUBONA_LLM_PROVIDER", "strata") or "strata"
    air_gap = "unknown"
    codesign = "unassigned"
    snap = None
    settings_note = ""
    try:
        db = config.state_path("kubona.db")
        if db.exists():
            conn = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
            try:
                row = conn.execute(
                    "SELECT value_json FROM llm_settings WHERE key = 'active_settings'"
                ).fetchone()
            finally:
                conn.close()
            if row:
                snap = json.loads(row[0])
                provider = snap.get("active_provider", provider)
                air_gap = "on" if snap.get("air_gapped") else "off"
                role = (snap.get("role_assignments") or {}).get("codesign") or {}
                if role:
                    codesign = f"{role.get('provider', '?')}/{role.get('model', '?')}"
        else:
            settings_note = "settings not initialized (fresh state)"
    except Exception as e:  # noqa: BLE001
        if "no such table" in str(e):
            settings_note = "settings not initialized (fresh state)"
        else:
            return f"{provider}; settings unreadable: {e}", False

    local_providers = {"strata", "omlx", "ollama", "lmstudio"}
    cloud_fallback = os.environ.get("KUBONA_LLM_CLOUD") == "1"
    cloud = "opted_in" if cloud_fallback else "not opted in"
    if snap is not None:
        active_cfg = (snap.get("providers") or {}).get(provider) or {}
        is_local = bool(active_cfg.get("is_local", provider in local_providers))
    else:
        active_cfg = {}
        is_local = provider in local_providers

    parts = [f"active={provider}", f"air-gap={air_gap}", f"codesign={codesign}", f"cloud={cloud}"]
    if settings_note:
        parts.append(settings_note)
    if cloud_fallback and is_local:
        parts.append("cloud_fallback=active")

    ok = True
    if is_local:
        base_url = str(active_cfg.get("base_url") or "").strip()
        if not base_url:
            env_names = {
                "strata": ("STRATA_BASE_URL", "http://127.0.0.1:47831/v1"),
                "omlx": ("OMLX_BASE_URL", "http://127.0.0.1:8787/v1"),
                "ollama": ("OLLAMA_BASE_URL", "http://127.0.0.1:11434/v1"),
                "lmstudio": ("LMSTUDIO_BASE_URL", "http://127.0.0.1:1234/v1"),
            }
            env_name, fallback = env_names.get(provider, ("", ""))
            base_url = (os.environ.get(env_name, "").strip() if env_name else "") or fallback
        if base_url:
            parsed = urllib.parse.urlparse(base_url)
            probe_url = base_url.rstrip("/") + "/models"
            headers = {}
            host = (parsed.hostname or "").lower()
            if host == "host.docker.internal":
                # Mirror the Go guarded HTTP client: host-local engines may
                # reject the Docker alias Host header with 403 bad-host.
                alias = "localhost" + (f":{parsed.port}" if parsed.port else "")
                headers["Host"] = alias
            req = urllib.request.Request(probe_url, headers=headers, method="GET")
            try:
                with urllib.request.urlopen(req, timeout=1.5) as resp:
                    resp.read(256)
                    if 200 <= resp.status < 300:
                        parts.append(f"local={base_url} reachable")
                    else:
                        ok = False
                        parts.append(f"local={base_url} UNREACHABLE (HTTP {resp.status})")
            except urllib.error.HTTPError as e:
                ok = False
                detail = ""
                try:
                    detail = e.read(160).decode("utf-8", errors="replace").strip()
                except Exception:  # noqa: BLE001
                    pass
                http_hint = "bad-host rejected; host alias applied" if host == "host.docker.internal" else ""
                reason = f"HTTP {e.code}" + (f": {detail}" if detail else "")
                if http_hint:
                    reason += f" ({http_hint})"
                parts.append(f"local={base_url} UNREACHABLE ({reason})")
            except Exception as e:  # noqa: BLE001
                ok = False
                parts.append(f"local={base_url} UNREACHABLE ({e})")
            if not ok:
                parts.append(
                    "remediation: start the local engine or configure a reachable provider; "
                    "cloud fallback requires KUBONA_LLM_CLOUD=1 (see docs/local-deployment.md#4-local-llm-default)"
                )
    return "; ".join(parts), ok

def _doctor_keys() -> tuple[str, bool]:
    """Presence/shape only — never print key values."""
    import binascii

    reviewer = os.environ.get("KUBONA_REVIEWER_PRIVKEY_HEX", "").strip()
    operator = os.environ.get("KUBONA_OPERATOR_PRIVKEY_HEX", "").strip()
    ibm = os.environ.get("KUBONA_IBM_QISKIT_TOKEN", "").strip()
    if reviewer:
        try:
            raw = binascii.unhexlify(reviewer)
            if len(raw) not in (32, 64):
                raise ValueError(f"{len(raw)} bytes (want 32-byte seed or 64-byte key)")
            reviewer_state = f"configured ({len(raw)}B)"
        except Exception as e:  # noqa: BLE001
            reviewer_state = f"INVALID: {e}"
    else:
        reviewer_state = "absent"
    text = f"reviewer={reviewer_state}; operator={'configured' if operator else 'absent'}; IBM-QPU={'configured' if ibm else 'absent'}"
    # Reviewer is the mandate-signing blocker; QPU is optional for local-only
    # deployments, so its absence is reported but does not fail --strict.
    ok = reviewer_state.startswith("configured")
    return text, ok


def _doctor_http() -> tuple[str, bool]:
    """Local daemon readiness; a stopped stack is reported, not treated as fatal."""
    import urllib.error
    import urllib.request

    try:
        with urllib.request.urlopen("http://127.0.0.1:8080/api/ready", timeout=2) as r:
            return f"ready (HTTP {r.status})", r.status == 200
    except urllib.error.URLError as e:
        return f"not running ({e.reason})", True
    except Exception as e:  # noqa: BLE001
        return f"unreachable: {e}", True


def _doctor_bridge() -> tuple[str, bool]:
    sock = os.environ.get("KUBONA_BRIDGE_SOCKET", "").strip()
    addr = os.environ.get("KUBONA_BRIDGE_ADDR", "").strip()
    if sock:
        from pathlib import Path

        return (f"UDS {sock} ({'present' if Path(sock).exists() else 'missing'})", Path(sock).exists())
    if addr:
        return f"TCP {addr} (configured; fleet probe owns liveness)", True
    return "unconfigured (compose uses /run/kubona/bridge.sock)", True


def serve_platform(
    *,
    host: str = "127.0.0.1",
    port: int | None = None,
    bridge_addr: str = "",
) -> int:
    """Supervise the full local platform stack: Python gRPC bridge + Go kubonad."""
    import shutil
    import signal
    import subprocess
    import time

    from kubona import config
    from kubona.crypto import token_hex
    from kubona.logging import setup_logging
    setup_logging(log_dir=None)

    core_dir = Path(__file__).resolve().parents[1] / "core"
    platform_dir = Path(__file__).resolve().parents[1]
    kubonad_bin = shutil.which("kubonad")
    kubonad_cmd = [kubonad_bin] if kubonad_bin else ["go", "run", "./cmd/kubonad"]

    bind_port = port if port is not None else int(os.environ.get("KUBONA_PORT", "8080"))
    run_dir = config.state_path("run")
    run_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
    try:
        os.chmod(run_dir, 0o700)
    except OSError:
        pass
    default_sock = str(run_dir / "bridge.sock")
    bridge_sock = bridge_addr or os.environ.get("KUBONA_BRIDGE_SOCKET") or default_sock
    bridge_token = os.environ.get("KUBONA_BRIDGE_TOKEN") or token_hex(32)

    bridge_env = os.environ.copy()
    bridge_env["KUBONA_BRIDGE_SOCKET"] = bridge_sock
    bridge_env["KUBONA_BRIDGE_TOKEN"] = bridge_token
    kubonad_env = os.environ.copy()
    kubonad_env["KUBONA_BRIDGE_SOCKET"] = bridge_sock
    kubonad_env["KUBONA_BRIDGE_TOKEN"] = bridge_token
    kubonad_cmd = [*kubonad_cmd, "-bind", host, "-port", str(bind_port)]

    bridge_proc = subprocess.Popen(
        [sys.executable, "-m", "bridge.server"],
        cwd=str(platform_dir),
        env=bridge_env,
    )
    deadline = time.monotonic() + 10.0
    sock_path = Path(bridge_sock)
    while time.monotonic() < deadline and bridge_proc.poll() is None:
        if sock_path.exists():
            break
        time.sleep(0.1)
    kubonad_proc = subprocess.Popen(
        kubonad_cmd,
        cwd=str(core_dir),
        env=kubonad_env,
    )

    def _shutdown(*_args: object) -> None:
        for proc in (kubonad_proc, bridge_proc):
            if proc.poll() is None:
                proc.terminate()

    prev_sigint = signal.signal(signal.SIGINT, _shutdown)
    prev_sigterm = signal.signal(signal.SIGTERM, _shutdown)
    try:
        while True:
            k_rc = kubonad_proc.poll()
            b_rc = bridge_proc.poll()
            if k_rc is not None or b_rc is not None:
                _shutdown()
                return k_rc if k_rc not in (None, 0) else (b_rc or 0)
            time.sleep(0.5)
    finally:
        signal.signal(signal.SIGINT, prev_sigint)
        signal.signal(signal.SIGTERM, prev_sigterm)
        for proc in (kubonad_proc, bridge_proc):
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()


def _eval_cli(args: list[str]) -> int:
    """H-10: run a licence-checked code corpus through the pinned sandbox.

    One ledger record per task carries the image plus solution/tests hashes.
    Missing daemon/image, a network attempt, a non-admissible corpus or a test
    failure all exit non-zero; there is no host-side fallback.
    """
    import argparse
    import json

    from kubona.eval.codeexec import PyexecSandboxConfig, run_codeexec_suite
    from kubona.eval.humaneval import load_code_tasks, wrap_for_harness

    parser = argparse.ArgumentParser(prog="kubona eval")
    parser.add_argument("--corpus", default="", help="code-task corpus JSON (licence-gated)")
    parser.add_argument("--task", default="", help="run one named task")
    parser.add_argument("--limit", type=int, default=0, help="max tasks (0 = all)")
    parser.add_argument("--image", default=PyexecSandboxConfig().image)
    args = parser.parse_args(args)

    corpus = Path(args.corpus) if args.corpus else (
        Path(__file__).resolve().parent / "eval" / "corpora" / "humaneval.json"
    )
    try:
        tasks = load_code_tasks(corpus)
    except (OSError, ValueError) as exc:
        print(f"eval: corpus refused: {exc}")
        return 1
    names = [args.task] if args.task else sorted(tasks)
    if args.task and args.task not in tasks:
        print(f"eval: unknown task {args.task!r}")
        return 1
    if args.limit > 0:
        names = names[: args.limit]
    rendered = []
    for name in names:
        pair = wrap_for_harness(tasks[name])
        pair["name"] = name
        rendered.append(pair)
    cfg = PyexecSandboxConfig(image=args.image)
    summary = run_codeexec_suite(rendered, cfg)
    print(json.dumps(summary, indent=2, sort_keys=True))
    if summary.get("skip"):
        print("eval: FAILED CLOSED — the pinned sandbox was unavailable; nothing passed")
        return 1
    return 0 if summary.get("ok") else 1


def _cli(argv: list[str] | None = None) -> int:
    if argv is None:
        argv = sys.argv
    cmd = argv[1] if len(argv) > 1 else "serve"
    if cmd == "serve":
        serve()
        return 0
    if cmd in ("up", "serve-platform"):
        return serve_platform()
    if cmd in ("serve-gateway", "gateway"):
        serve_gateway()
        return 0
    if cmd == "serve-mcp":
        return _serve_mcp_cli(argv[2:])
    if cmd == "mcp-config":
        return _mcp_config_cli(argv[2:])
    if cmd == "doctor":
        args = argv[2:]
        strict = "--strict" in args
        if "--env-file" in args:
            i = args.index("--env-file")
            if i + 1 < len(args):
                _load_dotenv_file(args[i + 1])
        failures: list[str] = []

        def report(label: str, value: tuple[str, bool] | str, ok: bool = True) -> None:
            if isinstance(value, tuple):
                text, passed = value
            else:
                text, passed = value, ok
            print(f"{label}: {text}")
            if not passed:
                failures.append(label)

        print("state root:", config.state_root())
        print("ledger:", config.ledger_path())
        print("production:", config.is_production())
        print("token configured:", config.console_token() is not None)
        print("signing key:", config.signing_key_path())
        print("providers:", _doctor_providers())
        print("ledger check:", _doctor_ledger())
        print("skill:", _doctor_skill())
        print("taxonomy:", _doctor_taxonomy())
        report("rate card", _doctor_rate_card())
        report("uv.lock sync", _doctor_uv_lock_sync())
        report("fk orphans", _doctor_fk())
        report("llm", _doctor_llm())
        report("backups", _doctor_backups())
        report("keys", _doctor_keys())
        report("bridge", _doctor_bridge())
        report("daemon", _doctor_http())
        if strict and failures:
            print("doctor: FAILED —", ", ".join(failures))
            return 1
        if failures:
            print("doctor: warnings —", ", ".join(failures))
        return 0
    if cmd == "bench":
        import json

        from kubona.benchmarks.suite import run_full_benchmark_suite

        inject = "--inject-regression" in argv[2:]
        report = run_full_benchmark_suite(inject_regression=inject)
        print(json.dumps(report.to_dict(), indent=2, sort_keys=True))
        return 0 if report.all_passed else 1
    if cmd == "eval":
        return _eval_cli(argv[2:])
    if cmd == "mandate-check":
        return _mandate_check(argv[2:])
    if cmd == "research":
        from kubona.research.cli import main as research_main
        return research_main(argv[2:])
    if cmd == "mission":
        from kubona.mission.cli import main as mission_main
        return mission_main(argv[2:])
    raise SystemExit(f"unknown command: {cmd} (expected: serve | doctor | mandate-check | research | mission)")


def _mandate_check(args: list[str]) -> int:
    """Offline mandate first-move (L4): shape validity by crypto, admission
    by receipt lookup — reported as SEPARATE fields (LC5). Never touches
    the network and never writes. Exit 0 = answered (even when invalid);
    exit 2 = usage error.
    """
    import argparse
    import json
    import sqlite3
    from pathlib import Path

    ap = argparse.ArgumentParser(prog="kubona.run mandate-check")
    ap.add_argument("--mandate", required=True, help="mandate JSON file")
    ap.add_argument("--tenant", required=True)
    ap.add_argument("--job-hash", required=True)
    ap.add_argument("--cost", required=True, type=float)
    ap.add_argument("--db", default="", help="Go ledger SQLite (default ~/.kubona/kubona.db)")
    ap.add_argument("--window", type=int, default=1000, help="recent receipts scanned")
    try:
        ns = ap.parse_args(args)
    except SystemExit:
        return 2
    try:
        with open(ns.mandate, encoding="utf-8") as mf:
            raw = json.loads(mf.read())
    except (OSError, ValueError) as e:
        print(json.dumps({"error": f"mandate file unreadable: {e}"}))
        return 2

    from kubona.cost.mandate import SpendMandate, verify_mandate

    try:
        fields = ("tenant_id", "job_hash", "max_budget_usd",
                  "expiry_timestamp", "public_key_hex", "signature_hex")
        mandate = SpendMandate(**{k: raw[k] for k in fields},
                               alg=tuple(raw.get("alg") or ()),
                               kid=str(raw.get("kid") or ""),
                               mldsa_pubkey_hex=str(raw.get("mldsa_pubkey_hex") or ""),
                               dual_signature=raw.get("dual_signature"))
    except (KeyError, TypeError) as e:
        print(json.dumps({"shape_valid": False, "reason": f"mandate shape: {e}"}))
        return 0
    valid, reason = verify_mandate(mandate, ns.tenant, ns.job_hash, ns.cost)
    out: dict = {"shape_valid": valid, "reason": reason}

    # Admission !== shape: a valid mandate spends nothing until a
    # mandate_verified receipt cites it. Absence in the window is not
    # proof of absence — the window and db path ride along.
    state_db = str(config.state_path("kubona.db"))
    default_db = state_db if os.path.exists(state_db) else str(Path.home() / ".kubona" / "kubona.db")
    db = ns.db or os.environ.get("KUBONA_LEDGER_DB") or default_db
    out["db"] = db
    out["admitted"] = False
    if os.path.exists(db):
        try:
            conn = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
            rows = conn.execute(
                "SELECT payload FROM ledger_events WHERE event_type LIKE 'mandate_verified%'"
                " ORDER BY id DESC LIMIT ?", (ns.window,)).fetchall()
            conn.close()
            for (payload,) in rows:
                try:
                    if json.loads(payload).get("signature_hex") == mandate.signature_hex:
                        out["admitted"] = True
                        break
                except ValueError:
                    continue
            if not out["admitted"]:
                out["admission_note"] = (
                    f"no receipt in recent {ns.window} (not proof of absence — "
                    "check full history or admit first)")
        except Exception as e:  # noqa: BLE001 — report, never crash the check
            out["admission_note"] = f"receipt lookup failed: {e}"
    else:
        out["admission_note"] = "ledger db missing (fresh state — nothing admitted yet)"
    print(json.dumps(out, indent=2))
    return 0


def _serve_mcp_cli(args: list[str]) -> int:
    """Run the unified, profile-scoped Kubona MCP server over stdio."""
    import argparse

    from kubona.mcp.unified import PROFILES, build_unified_mcp_server

    ap = argparse.ArgumentParser(prog="kubona.run serve-mcp")
    ap.add_argument(
        "--profile",
        default=os.environ.get("KUBONA_MCP_PROFILE", "all"),
        choices=sorted(PROFILES),
        help="Tool profile to expose (reduces context flooding)",
    )
    ap.add_argument(
        "--no-auth",
        action="store_true",
        help="Disable gateway bearer verification (local dev/offline only)",
    )
    ns = ap.parse_args(args)
    require_auth = not ns.no_auth
    token = os.environ.get("KUBONA_MCP_TOKEN") or os.environ.get("KUBONA_API_TOKEN")
    gw = make_gateway(require_auth=require_auth)
    server = build_unified_mcp_server(gw, profile=ns.profile, default_token=token)
    server.run()
    return 0


def _mcp_config_cli(args: list[str]) -> int:
    """Print copy-pasteable MCP client configuration for popular AI agent hosts.

    Never emits live secret values — always uses placeholder env references.
    """
    import argparse
    import json
    from pathlib import Path

    from kubona.mcp.unified import PROFILES

    ap = argparse.ArgumentParser(prog="kubona.run mcp-config")
    ap.add_argument(
        "--client",
        default="claude-code",
        choices=("claude-code", "claude-desktop", "cursor", "codex", "antigravity"),
        help="Target AI agent host",
    )
    ap.add_argument(
        "--transport",
        default="http",
        choices=("http", "stdio"),
        help="MCP transport: http (Streamable HTTP /mcp) or stdio",
    )
    ap.add_argument(
        "--profile",
        default="science",
        choices=sorted(PROFILES),
        help="Tool profile (default: science)",
    )
    ap.add_argument(
        "--url",
        default="http://127.0.0.1:8123/mcp",
        help="Streamable HTTP MCP endpoint URL (used with --transport http)",
    )
    ns = ap.parse_args(args)

    repo_root = Path(__file__).resolve().parents[2]
    python_bin = str(repo_root / "platform" / ".venv" / "bin" / "python")
    url = ns.url
    if ns.profile != "all" and "profile=" not in url:
        sep = "&" if "?" in url else "?"
        url = f"{url}{sep}profile={ns.profile}"

    if ns.client == "codex":
        if ns.transport == "http":
            print(
                "[mcp_servers.kubona]\n"
                f'url = "{url}"\n'
                'bearer_token_env_var = "KUBONA_API_TOKEN"\n'
            )
        else:
            print(
                "[mcp_servers.kubona]\n"
                f'command = "{python_bin}"\n'
                f'args = ["-m", "kubona.run", "serve-mcp", "--profile", "{ns.profile}"]\n'
                f'cwd = "{repo_root / "platform"}"\n'
                'env = { KUBONA_CORE_URL = "http://127.0.0.1:8080", KUBONA_API_TOKEN = "${KUBONA_API_TOKEN}" }\n'
            )
        return 0

    if ns.transport == "http":
        entry: dict = {
            "type": "http" if ns.client == "claude-code" else "streamable-http",
            "url": url,
            "headers": {"Authorization": "Bearer ${KUBONA_API_TOKEN}"},
        }
    else:
        entry = {
            "command": python_bin,
            "args": ["-m", "kubona.run", "serve-mcp", "--profile", ns.profile],
            "cwd": str(repo_root / "platform"),
            "env": {
                "KUBONA_CORE_URL": "http://127.0.0.1:8080",
                "KUBONA_API_TOKEN": "${KUBONA_API_TOKEN}",
            },
        }
    print(json.dumps({"mcpServers": {"kubona": entry}}, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(_cli(sys.argv))
