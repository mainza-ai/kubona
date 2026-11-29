"""Dynamic benchmark generation + real LLM evaluation.

Tasks are seeded and generated with known answers; the runner asks Kubona's
active model through `/api/llm/test` and scores exact numeric answers. It is a
small, honest eval runner, not a claim of frontier-benchmark coverage.
"""

from __future__ import annotations

import json
import urllib.request
from typing import Any, Callable


def generate_tasks(seed: int, n: int) -> list[dict[str, Any]]:
    import random

    rng = random.Random(seed)
    tasks = []
    for i in range(n):
        a, b = rng.randint(2, 19), rng.randint(2, 19)
        variant = i % 3
        if variant == 0:
            prompt, answer = f"What is {a} * {b}?", str(a * b)
        elif variant == 1:
            prompt, answer = f"What is {a * b} - {a}?", str(a * b - a)
        else:
            prompt, answer = f"What is ({a} + {b}) * 2?", str((a + b) * 2)
        tasks.append({"id": f"task-{seed}-{i}", "prompt": prompt, "answer": answer})
    return tasks


def evaluate_tasks(
    tasks: list[dict[str, Any]],
    ask: Callable[[str], str],
) -> dict[str, Any]:
    rows = []
    correct = 0
    for t in tasks:
        reply = ask(t["prompt"] + " Reply with only the integer.")
        parsed = "".join(ch for ch in reply if ch.isdigit() or ch == "-").strip()
        ok = parsed == t["answer"]
        correct += int(ok)
        rows.append({"id": t["id"], "prompt": t["prompt"], "expected": t["answer"],
                     "reply": reply[:200], "correct": ok})
    return {
        "schema_version": 1,
        "kind": "dynamic_benchmark_eval",
        "n": len(tasks),
        "correct": correct,
        "accuracy": correct / len(tasks) if tasks else 0.0,
        "rows": rows,
        "measured": True,
    }


def ask_llm(base_url: str, token: str, provider: str, model: str, prompt: str) -> str:
    body = json.dumps({"role": "copilot", "provider": provider, "model": model, "prompt": prompt}).encode()
    req = urllib.request.Request(base_url.rstrip("/") + "/api/llm/test", data=body, method="POST",
                                 headers={"Content-Type": "application/json",
                                          "Authorization": "Bearer " + token})
    with urllib.request.urlopen(req, timeout=180) as resp:
        out = json.load(resp)
    if not out.get("success"):
        raise RuntimeError(out.get("error") or "LLM test failed")
    return str(out.get("reply") or "")


def run_eval(base_url: str, token: str, provider: str, model: str, *, seed: int = 7, n: int = 5) -> dict[str, Any]:
    tasks = generate_tasks(seed, n)
    return evaluate_tasks(tasks, lambda prompt: ask_llm(base_url, token, provider, model, prompt))
