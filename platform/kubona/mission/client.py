"""Minimal authenticated Kubona API client for the mission runner."""

from __future__ import annotations

import json
import os
import time
import urllib.error
import urllib.request


class KubonaClient:
    def __init__(self, base_url: str | None = None, token: str | None = None, timeout: int = 300):
        self.base = (base_url or os.environ.get("KUBONA_BASE_URL", "http://127.0.0.1:8080")).rstrip("/")
        self.token = token or os.environ.get("KUBONA_API_TOKEN", "")
        self.timeout = timeout

    def req(self, method: str, path: str, body=None):
        data = json.dumps(body).encode() if body is not None else None
        r = urllib.request.Request(self.base + path, data=data, method=method)
        if data is not None:
            r.add_header("Content-Type", "application/json")
        if self.token:
            r.add_header("Authorization", "Bearer " + self.token)
        try:
            with urllib.request.urlopen(r, timeout=self.timeout) as resp:
                raw = resp.read().decode()
                return resp.status, json.loads(raw) if raw else {}
        except urllib.error.HTTPError as e:
            raw = e.read().decode()
            try:
                return e.code, json.loads(raw)
            except Exception:
                return e.code, {"error": raw}

    def create_session(self, title: str) -> str:
        code, out = self.req("POST", "/api/sessions", {"title": title})
        if code != 201 or not out.get("id"):
            raise RuntimeError(f"session create failed: {code} {out}")
        return out["id"]

    def set_autonomy(self, session_id: str, budget: float) -> None:
        body = {"stages": {"hypothesize": "act", "plan": "act", "execute": "act", "collapse": "act"},
                "max_act_budget_usd": max(1.0, budget), "agentic_enabled": True}
        code, out = self.req("PUT", f"/api/sessions/{session_id}/autonomy", body)
        if code != 200:
            raise RuntimeError(f"autonomy setup failed: {code} {out}")

    def agentic(self, session_id: str) -> dict:
        code, out = self.req("GET", f"/api/sessions/{session_id}/agentic")
        if code != 200:
            raise RuntimeError(f"agentic read failed: {code} {out}")
        return out

    def generate_hypotheses(self, session_id: str, goal: str) -> dict:
        return self.req("POST", f"/api/sessions/{session_id}/hypotheses",
                        {"goal": goal, "count": 12, "use_llm": True})

    def tournament(self, session_id: str, rounds: int = 3) -> dict:
        code, out = self.req("POST", f"/api/sessions/{session_id}/hypotheses/tournament", {"rounds": rounds})
        return out if code == 200 else {}

    def shortlist(self, session_id: str, hypothesis_id: str) -> None:
        code, out = self.req("PATCH", f"/api/sessions/{session_id}/hypotheses/{hypothesis_id}",
                             {"status": "shortlisted"})
        if code != 200:
            raise RuntimeError(f"shortlist failed: {code} {out}")

    def create_plan(self, session_id: str, hypothesis_id: str, budget: float) -> dict:
        return self.req("POST", f"/api/sessions/{session_id}/plans", {
            "hypothesis_id": hypothesis_id, "observable": "energy",
            "acceptance_metric": "fci_exact_energy", "tolerance": 0.02,
            "stop_rule": "one run; reject if outside tolerance", "budget_usd": budget,
        })

    def approve_plan(self, session_id: str, plan_id: str) -> None:
        code, out = self.req("PATCH", f"/api/sessions/{session_id}/plans/{plan_id}", {"status": "approved"})
        if code != 200:
            raise RuntimeError(f"plan approve failed: {code} {out}")

    def execute_plan(self, session_id: str, plan_id: str) -> dict:
        return self.req("POST", f"/api/sessions/{session_id}/plans/{plan_id}/execute", {})

    def plans(self, session_id: str) -> list[dict]:
        code, out = self.req("GET", f"/api/sessions/{session_id}/plans")
        return out.get("plans", []) if code == 200 else []

    def session(self, session_id: str) -> dict:
        code, body = self.req("GET", f"/api/sessions/{session_id}")
        return body if code == 200 else {}

    def claims(self, session_id: str) -> list[dict]:
        code, out = self.req("GET", f"/api/sessions/{session_id}/claims")
        return out.get("claims", []) if code == 200 else []

    def wait_plan(self, session_id: str, plan_id: str, timeout: int = 240) -> dict:
        deadline = time.time() + timeout
        while time.time() < deadline:
            for p in self.plans(session_id):
                if p.get("id") == plan_id and p.get("status") in ("completed", "failed", "rejected"):
                    return p
            time.sleep(0.5)
        raise TimeoutError(f"plan {plan_id} did not settle")

    def experiment(self, session_id: str, spec: dict, budget_usd: float = 1.0) -> tuple[int, dict]:
        return self.req("POST", "/api/experiments", {
            "session_id": session_id, "spec": spec,
            "budget_usd": budget_usd,
            "request_id": f"mission-exp-{os.getpid()}-{time.time_ns()}",
        })

    def job(self, session_id: str, job_id: str) -> tuple[int, dict]:
        return self.req("GET", f"/api/jobs/{job_id}?session_id={session_id}")

    def wait_job(self, session_id: str, job_id: str, timeout: int = 300) -> dict:
        deadline = time.time() + timeout
        last: dict = {}
        while time.time() < deadline:
            code, body = self.job(session_id, job_id)
            last = body.get("job", {}) if code == 200 else last
            status = str(last.get("status", "")).lower()
            if status in ("completed", "failed", "cancelled"):
                return last
            time.sleep(0.5)
        return last

    def qec_run(self, run_id: str) -> dict:
        code, body = self.req("GET", f"/api/qec/runs/{run_id}")
        return body.get("run", {}) if code == 200 else {}

    def qec_claim(self, session_id: str, body: dict) -> tuple[int, dict]:
        return self.req("POST", "/api/qec/claims", {"session_id": session_id, **body})

    def llm_test(self, provider: str, model: str, prompt: str) -> dict:
        code, out = self.req("POST", "/api/llm/test",
                             {"role": "copilot", "provider": provider, "model": model, "prompt": prompt})
        if code != 200:
            return {"success": False, "error": f"HTTP {code}", "raw": out}
        return out

    def push_mission(self, session_id: str, mission: dict) -> tuple[int, dict]:
        return self.req("POST", f"/api/sessions/{session_id}/missions", {"mission": mission})

    def post_formal_attestation(self, session_id: str, attestation: dict) -> tuple[int, dict]:
        return self.req("POST", f"/api/sessions/{session_id}/formal-verifications", attestation)
