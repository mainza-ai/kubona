#!/usr/bin/env python3
"""Real-life PRA scenario test against a running Kubona stack.

Exercises:
  - GET /api/research/capabilities
  - every Go research operation through POST /api/research/run
  - Python science worker CLI operations (QEC, barren plateau, symbolic, MLIP, Lacuna)
  - live local LLM /api/llm/test
  - persistent twin + negative-result storage
  - Lacuna sidecar route and air-gap refusal
  - hash-verified reproduction (and the disabled execution gate)

Environment:
  KUBONA_BASE_URL   default http://127.0.0.1:8080
  KUBONA_API_TOKEN  operator bearer (required for writes/tests)
  KUBONA_PYTHON     default platform/.venv/bin/python
  KUBONA_SKIP_DOCKER=1 to skip the container reproduction leg
"""

from __future__ import annotations

import hashlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
import uuid
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BASE = os.environ.get("KUBONA_BASE_URL", "http://127.0.0.1:8080").rstrip("/")
TOKEN = os.environ.get("KUBONA_API_TOKEN", "")
PYTHON = os.environ.get("KUBONA_PYTHON", str(ROOT / "platform" / ".venv" / "bin" / "python"))
PASS: list[str] = []
FAIL: list[str] = []
SKIP: list[str] = []


def skip(name: str, detail: str) -> None:
    SKIP.append(f"{name}: {detail}")
    print(f"SKIP {name}: {detail}")


def check(name: str, cond: bool, detail: str = "") -> None:
    if cond:
        PASS.append(name)
        print(f"PASS {name}")
    else:
        FAIL.append(f"{name}: {detail}")
        print(f"FAIL {name}: {detail}")


def req(method: str, path: str, body: dict | None = None, token: bool = True) -> tuple[int, dict]:
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        r.add_header("Content-Type", "application/json")
    if token and TOKEN:
        r.add_header("Authorization", "Bearer " + TOKEN)
    try:
        with urllib.request.urlopen(r, timeout=300) as resp:
            raw = resp.read().decode()
            return resp.status, json.loads(raw) if raw else {}
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, {"raw": raw}


def run(kind: str, payload: dict) -> tuple[int, dict]:
    return req("POST", "/api/research/run", {"kind": kind, "payload": payload})


def wait_job(session_id: str, job_id: str, timeout: int = 120) -> dict:
    deadline = time.time() + timeout
    while time.time() < deadline:
        code, out = req("GET", f"/api/jobs/{job_id}?session_id={session_id}")
        job = out.get("job", {}) if isinstance(out, dict) else {}
        if code == 200 and job.get("status") in ("completed", "failed", "cancelled"):
            return job
        time.sleep(0.5)
    raise TimeoutError(f"job {job_id} did not settle")


def stream_chat(session_id: str, content: str) -> dict:
    body = json.dumps({"session_id": session_id, "role": "user", "content": content}).encode()
    r = urllib.request.Request(BASE + f"/api/chat/stream?session_id={session_id}", data=body, method="POST")
    r.add_header("Content-Type", "application/json")
    r.add_header("Authorization", "Bearer " + TOKEN)
    done = None
    with urllib.request.urlopen(r, timeout=180) as resp:
        event = ""
        for raw in resp:
            line = raw.decode().strip()
            if line.startswith("event:"):
                event = line.split(":", 1)[1].strip()
            elif line.startswith("data:") and event == "done":
                done = json.loads(line.split(":", 1)[1].strip())
    if done is None:
        raise RuntimeError("chat stream ended without a done event")
    return done


def py(args: list[str], inp: dict | None = None) -> tuple[int, dict | list | str]:
    cmd = [PYTHON, "-m", "kubona.research", *args]
    proc = subprocess.run(cmd, cwd=str(ROOT / "platform"), capture_output=True, text=True,
                          input=json.dumps(inp) if inp else None, timeout=300)
    try:
        out = json.loads(proc.stdout) if proc.stdout.strip() else {}
    except Exception:
        out = proc.stdout
    return proc.returncode, out


def main() -> int:
    if not TOKEN:
        print("KUBONA_API_TOKEN is required", file=sys.stderr)
        return 2
    code, caps = req("GET", "/api/research/capabilities", token=False)
    check("capabilities endpoint", code == 200 and len(caps.get("go", [])) == 24 and len(caps.get("python", [])) == 6, str(caps)[:300])

    # Phase A.
    residuals = [float(i + 1) for i in range(20)]
    code, out = run("conformal", {"residuals": residuals, "alpha": 0.1, "predictions": [10]})
    check("conformal interval", code == 200 and out.get("quantile") == 19 and out.get("intervals"), str(out)[:200])

    cases = []
    for i in range(12):
        cases.append({"id": f"c{i}", "chosen": "A" if i % 3 else "B",
                      "a_position": "first" if i % 2 else "second",
                      "a_labeled_expert": bool(i % 2),
                      "human_choice": "A" if i % 3 else "B"})
    code, out = run("judge", cases)
    check("judge calibration", code == 200 and out.get("scored") == 12, str(out)[:200])

    code, out = run("precision", {"variance": 4, "target_half_width": 0.5, "min_shots": 100, "max_shots": 10000})
    check("adaptive precision", code == 200 and out.get("shots") == 100, str(out)[:200])

    code, out = run("selector", {"observations": [
        {"x": [-1], "y": 1.69}, {"x": [0], "y": 0.09}, {"x": [1], "y": 0.49}, {"x": [2], "y": 2.89}],
        "candidates": [{"id": "left", "x": [-0.8]}, {"id": "near", "x": [0.3]}]})
    check("experiment selector", code == 200 and out.get("id") == "near", str(out)[:200])
    order = [0, 10, 3, 13, 1, 8, 5, 15, 2, 11, 4, 14, 6, 9, 7, 12]
    backtest = [{"x": [i / 4 - 1.5], "y": ((i / 4 - 1.5) - 0.3) ** 2} for i in order]
    code, out = run("selector_backtest", {"observations": backtest, "cost_weight": 0})
    check("selector shadow backtest", code == 200 and "promoted" in out and out.get("steps", 0) > 0,
          str(out)[:250])

    code, out = run("routing", {"role": "critic", "min_score": 0.6, "models": [
        {"model": "local", "provider": "omlx", "scores": {"critic": 0.8}, "local": True},
        {"model": "cloud", "provider": "nvidia", "scores": {"critic": 0.9}, "local": False}]})
    check("capability routing", code == 200 and out.get("model") == "cloud", str(out)[:200])

    code, out = run("process", [{"name": "a", "verified": True}, {"name": "b", "verified": False}])
    check("process eval", code == 200 and out.get("eligible") is False, str(out)[:200])
    code, out = run("best_of_n", [
        {"id": "honest", "outcome": 1, "process": {"steps": 2, "verified": 2, "weighted": 1, "eligible": True}},
        {"id": "lucky", "outcome": 99, "process": {"steps": 2, "verified": 1, "weighted": 0.5, "eligible": False}}])
    check("best-of-N ranking", code == 200 and out[0].get("id") == "honest", str(out)[:200])

    code, out = run("context", [{"id": "c", "kind": "constraint", "tokens": 1}, {"id": "b", "kind": "background", "tokens": 1}])
    check("context layout", code == 200 and out.get("head", [{}])[0].get("id") == "c", str(out)[:200])
    code, out = run("recall", [{"position": 0.1, "found": True}, {"position": 0.5, "found": False}])
    check("positional recall", code == 200 and out.get("head") == 1, str(out)[:200])

    # Phase B.
    code, out = run("negatives_add", {"path": "/tmp/evil.jsonl", "item": {"cause": "other", "summary": "e2e negative"}})
    check("negative add", code == 200 and out.get("id"), str(out)[:200])
    code, listed = run("negatives_list", {"path": "/tmp/evil.jsonl", "cause": "other"})
    check("negative list", code == 200 and any(x.get("summary") == "e2e negative" for x in listed), str(listed)[:200])

    code, out = run("causal", {"nodes": ["noise", "readout", "energy"],
                               "edges": [{"from": "noise", "to": "readout"}, {"from": "readout", "to": "energy"}],
                               "target": "energy"})
    check("causal intervention", code == 200 and out == ["readout"], str(out)[:200])

    code, out = run("causal_save", {"id": "e2e-graph", "nodes": ["noise", "readout"],
                                     "edges": [{"from": "noise", "to": "readout"}]})
    check("causal persistence save", code == 200 and len(out.get("edges", [])) == 1, str(out)[:200])
    code, out = run("causal_get", {"id": "e2e-graph"})
    check("causal persistence get", code == 200 and out.get("nodes", {}).get("noise") is True, str(out)[:200])
    code, out = run("causal_list", {})
    check("causal persistence list", code == 200 and "e2e-graph" in out, str(out)[:200])

    code, out = run("hypothesis", {"evidence": {"novelty": .8, "feasibility": .8, "falsifiability": .8,
                                                "source_receipts": 1, "prediction": "energy < -1", "executable": True}})
    check("hypothesis gate", code == 200 and out.get("pass") is True, str(out)[:200])

    code, out = run("debate", {"rounds": [{"votes": ["a", "a", "b"]}, {"votes": ["a", "a", "a"]}],
                               "threshold": 0.7, "max_rounds": 2})
    check("debate budget", code == 200 and out.get("consensus") is True, str(out)[:200])

    code, out = run("memory", {"items": [{"id": "e", "tier": "episodic", "content": "x", "importance": 1,
                                          "created_at": "2026-01-01T00:00:00Z"}], "max_items": 1})
    check("tiered memory recall", code == 200 and out[0].get("id") == "e", str(out)[:200])

    code, out = run("benchmark", {"seed": 7, "n": 3, "templates": ["solve {{draw}}"]})
    check("dynamic benchmark", code == 200 and len(out) == 3, str(out)[:200])
    code, out = py(["benchmark-eval", "--base-url", BASE, "--n", "3"])
    check("dynamic LLM benchmark eval", code == 0 and out.get("n") == 3
          and 0 <= out.get("accuracy", -1) <= 1, str(out)[:250])

    code, out = run("resources", {"logical_qubits": 10, "logical_t_count": 100, "logical_clifford_count": 50,
                                  "code_distance": 5, "physical_error_rate": 0.001, "threshold": 0.01})
    check("QEC resource estimate", code == 200 and out.get("physical_qubits_total", 0) > 10, str(out)[:200])

    code, out = run("routing_cost", {"coupling": {"adjacency": {"0": [1], "1": [0, 2], "2": [1]}},
                                     "interactions": [[0, 2], [0, 9]]})
    check("routing overhead", code == 200 and out.get("swaps") == 1 and out.get("unroutable") == 1, str(out)[:200])

    code, out = run("mitigation", {"drift": 0.3})
    check("mitigation selection", code == 200 and out.get("method") == "cdr", str(out)[:200])

    backend = "e2e-" + str(int(time.time()))
    code, out = run("twin", {"state": {"backend": backend, "metrics": {"t1": 100}}})
    check("twin save", code == 200 and out.get("tracked") is True, str(out)[:200])
    code, out = run("twin_get", {"backend": backend})
    check("twin persistence", code == 200 and out.get("state", {}).get("metrics", {}).get("t1") == 100, str(out)[:200])

    claim_text = "e2e claim"
    h = hashlib.sha256(("lab-a\x00c1\x00" + claim_text).encode()).hexdigest()
    code, fc = run("federated_add_claim", {"tenant": "lab-a", "claim_id": "e2e-c1", "text": "persisted claim"})
    check("federated claim persist", code == 200 and fc.get("hash") and not fc.get("text"), str(fc)[:200])
    code, out = run("federated_grant", {"from": "lab-a", "to": "lab-b", "scope": "read"})
    check("federated grant persist", code == 200 and out.get("ok") is True, str(out)[:200])
    code, out = run("federated_check", {"requester": "lab-b", "scope": "read", "hash": fc.get("hash")})
    check("federated check persist", code == 200 and len(out) == 1, str(out)[:200])

    code, out = run("federated", {"claims": [{"tenant": "lab-a", "claim_id": "c1", "text": claim_text}],
                                  "grants": [{"from": "lab-a", "to": "lab-b", "scope": "read"}],
                                  "requester": "lab-b", "scope": "read", "hash": h})
    check("federated claim", code == 200 and len(out) == 1 and out[0].get("hash") == h, str(out)[:200])

    # Reproduction: create a file inside the running container, hash it, and
    # ask the API to verify the manifest. Execution stays disabled by default.
    if os.environ.get("KUBONA_SKIP_DOCKER") == "1" or not shutil.which("docker"):
        skip("artifact hash verification", "Docker CLI/socket unavailable; run on a Docker host")
    else:
        try:
            cid = subprocess.check_output(["docker", "ps", "-q", "--filter", "name=kubona-prod-kubonad-1"],
                                          text=True).strip()
            if cid:
                root = "/tmp/kubona-e2e-repro"
                subprocess.run(["docker", "exec", cid, "sh", "-c",
                                f"mkdir -p {root} && printf 'repro-real' > {root}/artifact.txt"],
                               check=True, capture_output=True)
                digest = hashlib.sha256(b"repro-real").hexdigest()
                code, out = run("reproduce", {"manifest": {"files": {"artifact.txt": digest},
                                                           "command": ["cat", "artifact.txt"]}, "root": root})
                check("artifact hash verification", code == 200 and out.get("match") is True, str(out)[:200])
        except Exception as e:
            check("artifact hash verification", False, str(e))
    code, out = run("reproduce_run", {"manifest": {"files": {"artifact.txt": "x"}}, "root": "/tmp"})
    check("reproduction execution gate", code == 400 and "disabled" in json.dumps(out), str(out)[:200])

    # Python worker.
    code, out = py(["capabilities"])
    check("python capabilities", code == 0 and len(out) == 6, str(out)[:200])
    code, out = py(["qec-lab", "--distances", "3", "--rounds", "2", "--shots", "10"])
    check("QEC decoder lab", code == 0 and out.get("rows") and out["rows"][0].get("measured") is True, str(out)[:200])
    code, out = py(["barren-plateau", "--qubits", "3", "--depth", "2", "--samples", "8"])
    check("barren plateau", code == 0 and "gradient_variance" in out, str(out)[:200])
    with tempfile.TemporaryDirectory() as td:
        data = Path(td) / "symbolic.json"
        data.write_text(json.dumps({"x": [i / 2 for i in range(-8, 9)], "y": [2 * (i / 2) + 3 * (i / 2) ** 2 for i in range(-8, 9)]}))
        code, out = py(["symbolic-regression", "--input", str(data)])
        check("symbolic regression", code == 0 and out.get("status") == "candidate", str(out)[:200])
        mdata = Path(td) / "mlip.json"
        mdata.write_text(json.dumps({"train_descriptors": [[i, i * i] for i in range(8)],
                                     "train_energies": [i * i for i in range(8)],
                                     "candidates": [[1, 1], [2, 4]]}))
        code, out = py(["mlip", "--input", str(mdata)])
        check("MLIP screening", code == 0 and len(out.get("ranked", [])) > 0, str(out)[:200])
        gdata = Path(td) / "gnn.json"
        gdata.write_text(json.dumps({
            "train": [{"coords": [[0, 0, 0], [1.0 + i * 0.1, 0, 0]], "charges": [1, 1]} for i in range(8)],
            "energies": [float(i) for i in range(8)],
            "candidates": [{"coords": [[0, 0, 0], [1.2, 0, 0]], "charges": [1, 1]}],
        }))
        code, out = py(["graph-mlip", "--input", str(gdata)])
        check("GNN MLIP screening", code == 0 and out.get("kind") == "gnn_mlip_screening", str(out)[:200])
        if not shutil.which("docker"):
            skip("containerized reproduction execution", "Docker CLI/socket unavailable; run on a Docker host")
        else:
            repro = Path(td) / "repro"
            repro.mkdir()
            (repro / "artifact.txt").write_text("repro-real")
            manifest = Path(td) / "manifest.json"
            manifest.write_text(json.dumps({
                "files": {"artifact.txt": hashlib.sha256(b"repro-real").hexdigest()},
                "command": ["cat", "artifact.txt"],
            }))
            code, out = py(["reproduce", "--manifest", str(manifest), "--root", str(repro), "--image", "alpine:latest"])
            check("containerized reproduction execution", code == 0 and out.get("exit_code") == 0
                  and "repro-real" in out.get("stdout", ""), str(out)[:300])

    code, out = py(["lacuna-search", "--query", "surface code", "--limit", "1", "--cache", "/tmp/kubona-e2e-lacuna.json"])
    check("Lacuna CLI search", code == 0 and bool(out), str(out)[:200])
    code, out = req("POST", "/api/research/lacuna", {"query": "surface code", "limit": 1})
    check("Lacuna API search", code == 200 and out.get("source") == "lacuna", str(out)[:200])

    code, out = req("POST", "/api/llm/route", {"role": "critic"})
    check("live role-route refusal without eval cards", code == 404 and out.get("code") == "not_found", str(out)[:200])

    code, sess = req("POST", "/api/sessions", {"title": "PRA e2e memory"})
    sid = sess.get("id") if isinstance(sess, dict) else None
    check("session create", code in (200, 201) and bool(sid), str(sess)[:200])
    if sid:
        code, job_out = req("POST", "/api/experiments", {
            "session_id": sid,
            "spec": {"kind": "spin_chain", "model": "tfim", "n_sites": 3, "coupling": 1,
                     "field": 0.7, "periodic": False, "layers": 2, "shots": 512,
                     "max_iterations": 20, "seed": 5},
            "budget_usd": 1, "request_id": f"complex-spin-{time.time_ns()}",
        })
        job_id = job_out.get("job", {}).get("id") if isinstance(job_out, dict) else None
        check("real measured job submit", code == 201 and bool(job_id), str(job_out)[:250])
        if job_id:
            job = wait_job(sid, job_id)
            result = job.get("result_json") or {}
            check("real measured job completed", job.get("status") == "completed"
                  and result.get("energy") is not None and result.get("result_receipt"),
                  str(job)[:300])

        code, hyp = req("POST", f"/api/sessions/{sid}/hypotheses",
                        {"goal": "Test the H2 bond length with a measured VQE and classical anchor",
                         "count": 4, "use_llm": True})
        check("LLM hypothesis generation", code == 201 and hyp.get("llm", {}).get("used") is True
              and len(hyp.get("hypotheses", [])) > 0, str(hyp)[:350])

        done = stream_chat(sid, "In one sentence, state a falsifiable H2 VQE test with a classical anchor.")
        assistant = done.get("assistant") or {}
        citations = assistant.get("citations") or done.get("citations") or {}
        check("LLM chat with tool citations", bool(assistant.get("content"))
              and len(citations.get("observations", [])) >= 1, str(done)[:350])

        code, trib = req("POST", "/api/chat/tribunal", {
            "session_id": sid,
            "prompt": "Review the measured spin-chain campaign and propose a falsifiable next experiment with a classical anchor.",
        })
        check("LLM tribunal with process+consensus", code == 200
              and trib.get("process_eval", {}).get("steps") == 4
              and "consensus" in trib.get("tribunal_consensus", {})
              and any(t.get("content") for t in trib.get("tribunal", {}).get("turns", [])),
              str(trib)[:400])

        code, out = req("POST", "/api/memory/retain", {"session_id": sid, "content": f"pra tier probe {uuid.uuid4().hex}"})
        check("memory retain", code in (200, 201), str(out)[:200])
        code, out = req("POST", "/api/memory/consolidate", {"session_id": sid, "episodic_age": "1ns", "semantic_age": "1ns"})
        check("memory tier consolidation", code == 200 and out.get("count", 0) >= 1, str(out)[:200])
        code, out = req("POST", "/api/memory/consolidate", {"session_id": sid, "episodic_age": "1ns", "semantic_age": "1ns"})
        check("memory strategic consolidation", code == 200 and out.get("count", 0) >= 1, str(out)[:200])

    _, settings = req("GET", "/api/llm/settings", token=False)
    provider, model = settings.get("active_provider"), settings.get("active_model")
    code, out = req("POST", "/api/llm/test", {"role": "copilot", "provider": provider,
                                               "model": model,
                                               "prompt": "Reply with exactly: pra-e2e-ok"})
    check("live primary inference", code == 200 and out.get("success") is True,
          f"{provider}/{model} {str(out)[:300]}")
    omlx_model = os.environ.get("OMLX_MODEL", "Inkling-2-Mini-Uncensored-MLX-oQ8")
    code, local = req("POST", "/api/llm/test", {"role": "copilot", "provider": "omlx",
                                                 "model": omlx_model,
                                                 "prompt": "Reply with exactly: pra-e2e-local-ok"})
    check("live local fallback inference", code == 200 and local.get("success") is True
          and local.get("cost_usd") == 0, str(local)[:300])

    print(f"\n{len(PASS)} passed, {len(FAIL)} failed, {len(SKIP)} skipped")
    for f in FAIL:
        print(" -", f)
    for f in SKIP:
        print(" ~", f)
    return 1 if FAIL else 0


if __name__ == "__main__":
    raise SystemExit(main())
