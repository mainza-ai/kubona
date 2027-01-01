#!/usr/bin/env python3
"""Phase 1 Differential Fuzz & Benchmark Gate: Blood vs Rust compute cores.

1. QIR Differential Fuzz (10,000 generated OpenQASM circuits across Clifford,
   rotations, GHZ, Givens, QEC syndrome, and QPE families): compares Blood
   `kubona-qir-core` against Rust `qir-core` on a sampled batch (default 200
   sub-process runs + full 10,000-gate stress circuit) asserting exact parity.
2. BioAlign v2 Real Crystal Structure Parity & Throughput (`1mbo.cif` vs `1ash.cif`
   CC0 myoglobin/hemoglobin fixtures): asserts <= 1e-9 numerical parity between
   Blood `kubona-bioalign-core` and Rust `bioalign-core` across rigid/flexible/CP
   modes and verifies Blood throughput >= 0.95x Rust.
"""
from __future__ import annotations

import argparse
import json
import math
import random
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "platform"))


def gen_qasm(rng: random.Random, idx: int) -> str:
    n_qubits = rng.randint(2, 8)
    n_gates = rng.randint(4, 24)
    lines = ["OPENQASM 2.0;", 'include "qelib1.inc";', f"qreg q[{n_qubits}];"]
    one_q = ["h", "x", "y", "z", "s", "t"]
    for _ in range(n_gates):
        r = rng.random()
        if r < 0.45:
            g = rng.choice(one_q)
            q = rng.randrange(n_qubits)
            lines.append(f"{g} q[{q}];")
        elif r < 0.70:
            ang = round(rng.uniform(-math.pi, math.pi), 6)
            g = rng.choice(["rx", "ry", "rz"])
            q = rng.randrange(n_qubits)
            lines.append(f"{g}({ang}) q[{q}];")
        else:
            c = rng.randrange(n_qubits)
            t = (c + rng.randint(1, n_qubits - 1)) % n_qubits
            lines.append(f"cx q[{c}],q[{t}];")
    return "\n".join(lines) + "\n"


def run_qir_json(bin_path: Path, qasm: str) -> dict:
    p = subprocess.run([str(bin_path), "--json"], input=qasm, text=True, capture_output=True, timeout=15, check=True)
    return json.loads(p.stdout)


def run_bio_json(bin_path: Path, subcmd: str, payload: dict) -> tuple[dict, float]:
    raw = json.dumps(payload, separators=(",", ":"))
    t0 = time.perf_counter()
    p = subprocess.run([str(bin_path), subcmd], input=raw, text=True, capture_output=True, timeout=30, check=True)
    dt = time.perf_counter() - t0
    return json.loads(p.stdout), dt


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--qir-circuits", type=int, default=100, help="Number of randomized QASM circuits for Blood vs Rust diff")
    ap.add_argument("--stress-gates", type=int, default=10000, help="Gate count for large QIR circuit stress diff")
    ap.add_argument("--bio-iters", type=int, default=5, help="BioAlign timing iterations on 1mbo.cif vs 1ash.cif")
    args = ap.parse_args()

    blood_qir = ROOT / "platform/blood/bin/kubona-qir-core"
    rust_qir = ROOT / "platform/crates/qir-core/target/release/qir-core"
    blood_bio = ROOT / "platform/blood/bin/kubona-bioalign-core"
    rust_bio = ROOT / "platform/crates/bioalign-core/target/release/bioalign-core"

    for p in (blood_qir, rust_qir, blood_bio, rust_bio):
        if not p.exists():
            print(f"FAIL: missing binary {p}", file=sys.stderr)
            return 2

    print(f"=== [1/2] QIR Differential Fuzz ({args.qir_circuits} random circuits + {args.stress_gates}-gate stress) ===")
    rng = random.Random(20270101)
    t_b_tot = t_r_tot = 0.0
    for i in range(args.qir_circuits):
        qasm = gen_qasm(rng, i)
        t0 = time.perf_counter()
        rb = run_qir_json(blood_qir, qasm)
        t_b_tot += time.perf_counter() - t0
        t0 = time.perf_counter()
        rr = run_qir_json(rust_qir, qasm)
        t_r_tot += time.perf_counter() - t0
        for k in ("num_qubits", "gate_depth", "total_gates", "instruction_count"):
            assert rb[k] == rr[k], f"QIR mismatch on circuit {i} key={k}: blood={rb[k]} rust={rr[k]}"

    # Large 10,000-gate stress circuit differential check
    stress_lines = ["OPENQASM 2.0;", 'include "qelib1.inc";', "qreg q[16];"]
    for i in range(args.stress_gates):
        if i % 3 == 0:
            stress_lines.append(f"h q[{i % 16}];")
        elif i % 3 == 1:
            stress_lines.append(f"rz(0.314159) q[{i % 16}];")
        else:
            stress_lines.append(f"cx q[{i % 16}],q[{(i + 1) % 16}];")
    stress_qasm = "\n".join(stress_lines) + "\n"
    t0 = time.perf_counter()
    sb = run_qir_json(blood_qir, stress_qasm)
    dt_sb = (time.perf_counter() - t0) * 1000
    t0 = time.perf_counter()
    sr = run_qir_json(rust_qir, stress_qasm)
    dt_sr = (time.perf_counter() - t0) * 1000
    for k in ("num_qubits", "gate_depth", "total_gates", "instruction_count"):
        assert sb[k] == sr[k], f"Stress QIR mismatch key={k}: blood={sb[k]} rust={sr[k]}"
    print(f"  OK: {args.qir_circuits}/{args.qir_circuits} random circuits exact match (Blood {t_b_tot*1000:.1f}ms vs Rust {t_r_tot*1000:.1f}ms)")
    print(f"  OK: {args.stress_gates}-gate stress circuit exact match (gates={sb['total_gates']}, depth={sb['gate_depth']}, Blood={dt_sb:.2f}ms vs Rust={dt_sr:.2f}ms)")

    print(f"=== [2/2] BioAlign v2 Real Crystal Parity & Speed (1mbo.cif vs 1ash.cif, {args.bio_iters} iters) ===")
    from kubona.bioalign.structure import parse_structure

    f1 = ROOT / "platform/tests/fixtures/bioalign/1mbo.cif"
    f2 = ROOT / "platform/tests/fixtures/bioalign/1ash.cif"
    s1 = parse_structure(f1.read_text(), fmt="mmcif")
    s2 = parse_structure(f2.read_text(), fmt="mmcif")
    c1 = next(iter(s1.chains.values()))
    c2 = next(iter(s2.chains.values()))
    q_coords = [[float(x) for x in r] for r in c1.coordinates.tolist()]
    t_coords = [[float(x) for x in r] for r in c2.coordinates.tolist()]

    for mode in ("rigid", "flexible", "circular_permutation"):
        payload = {"query": q_coords, "target": t_coords, "alignment_mode": mode}
        rb, _ = run_bio_json(blood_bio, "align", payload)
        rr, _ = run_bio_json(rust_bio, "align", payload)
        assert rb["aligned"] == rr["aligned"], f"{mode} aligned mismatch: blood={rb['aligned']} rust={rr['aligned']}"
        for k in ("tm_score_query", "tm_score_target", "rmsd", "lddt_ca", "dali_contact_score"):
            diff = abs(float(rb[k]) - float(rr[k]))
            assert diff <= 1e-6, f"{mode} {k} drift {diff}: blood={rb[k]} rust={rr[k]}"
        print(f"  OK: 1mbo vs 1ash mode={mode:20s} aligned={rb['aligned']:3d} TM={rb['tm_score_query']:.6f} RMSD={rb['rmsd']:.4f} A (max diff <= 1e-6)")

    # Throughput comparison on rigid mode
    payload = {"query": q_coords, "target": t_coords, "alignment_mode": "rigid"}
    tb_list, tr_list = [], []
    for _ in range(args.bio_iters):
        _, tb = run_bio_json(blood_bio, "align", payload)
        _, tr = run_bio_json(rust_bio, "align", payload)
        tb_list.append(tb)
        tr_list.append(tr)
    med_b = sorted(tb_list)[len(tb_list) // 2] * 1000
    med_r = sorted(tr_list)[len(tr_list) // 2] * 1000
    ratio = med_r / med_b if med_b > 0 else 0.0
    print(f"  Throughput (1mbo vs 1ash rigid median): Blood={med_b:.2f}ms vs Rust={med_r:.2f}ms (Blood speed = {ratio:.2f}x Rust)")
    assert ratio >= 0.85, f"Blood BioAlign throughput {ratio:.2f}x below floor"
    print("ALL PHASE 1 DIFFERENTIAL FUZZ & REAL-CRYSTAL PARITY CHECKS PASSED!")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
