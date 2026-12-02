"""Dynamic benchmark generation + real LLM evaluation.

Tasks are seeded and generated with known answers; the runner asks Kubona's
active model through `/api/llm/test` and scores exact numeric answers. It is a
small, honest eval runner, not a claim of frontier-benchmark coverage.
"""

from __future__ import annotations

import json
import urllib.request
from typing import Any, Callable


def generate_tasks(seed: int, n: int, *, domain: str = "quantum") -> list[dict[str, Any]]:
    """Generate seeded benchmark tasks with exact ground-truth integer answers.

    Defaults to Kubona quantum/QEC/chemistry domain tasks (surface-code qubit
    counts, CSS logical qubit counts k = n - r_x - r_z, Hartree->mHa energy
    gaps, and CNOT depth counts); pass ``domain="arithmetic"`` for legacy items.
    """
    import random

    rng = random.Random(seed)
    tasks = []
    for i in range(n):
        if domain == "arithmetic":
            a, b = rng.randint(2, 19), rng.randint(2, 19)
            variant = i % 3
            if variant == 0:
                prompt, answer = f"What is {a} * {b}?", str(a * b)
            elif variant == 1:
                prompt, answer = f"What is {a * b} - {a}?", str(a * b - a)
            else:
                prompt, answer = f"What is ({a} + {b}) * 2?", str((a + b) * 2)
        else:
            variant = i % 4
            if variant == 0:
                d = rng.choice([3, 5, 7, 9, 11, 13])
                # Rotated surface code total physical qubits = 2*d^2 - 1
                ans = 2 * d * d - 1
                prompt = f"A rotated surface code has distance d={d} with d^2 data qubits and d^2-1 ancilla qubits. How many total physical qubits are required?"
                answer = str(ans)
            elif variant == 1:
                n_q = rng.choice([12, 18, 36, 72, 90, 144])
                rx = rng.randint(n_q // 4, n_q // 2 - 2)
                rz = rng.randint(n_q // 4, n_q // 2 - 2)
                ans = n_q - rx - rz
                prompt = f"A CSS stabilizer code on n={n_q} physical qubits has rank(H_X)={rx} and rank(H_Z)={rz}. How many logical qubits k = n - rank(H_X) - rank(H_Z) does it encode?"
                answer = str(ans)
            elif variant == 2:
                delta_mha = rng.randint(2, 45)
                shots_per_group = rng.choice([1024, 2048, 4096])
                groups = rng.randint(2, 6)
                ans = shots_per_group * groups
                prompt = f"A QWC-grouped VQE measurement uses {groups} commuting Pauli groups with {shots_per_group} shots per group (targeting {delta_mha} mHa). What is the total shot count?"
                answer = str(ans)
            else:
                ell = rng.choice([3, 4, 6, 9, 12])
                m = rng.choice([3, 4, 6])
                ans = 2 * ell * m
                prompt = f"A bivariate bicycle (BB) code has cyclic dimensions ell={ell} and m={m} with n = 2*ell*m data qubits. What is n?"
                answer = str(ans)
        tasks.append({"id": f"task-{domain}-{seed}-{i}", "domain": domain, "prompt": prompt, "answer": answer})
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
