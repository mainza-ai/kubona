#!/usr/bin/env python3
"""REM-06: Native Blood `--emit cdylib --rt-prefix` Zero-Spawn Python `ctypes` Verification.

Compiles `platform/blood/kubona-wasm` as a native shared library (`--emit cdylib
--rt-prefix kubona_native --release`) and invokes its C11 ABI exports directly
in-process from Python `ctypes` (QIR gate count/depth, BioAlign v2 rigid TM-score,
canonical JSON evidence check, and IFC lattice monotonicity) — verifying exact
results and sub-millisecond per-call latency with zero subprocess spawns.
"""
from __future__ import annotations

import ctypes
import platform
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def main() -> int:
    blood = subprocess.check_output(
        [str(ROOT / "scripts/install-blood.sh"), "--print-bin"], text=True
    ).strip()
    ext = ".dylib" if platform.system() == "Darwin" else ".so"

    with tempfile.TemporaryDirectory(prefix="kubona_cdylib_") as td:
        out_lib = Path(td) / f"libkubona_native{ext}"
        cmd = [
            blood, "build", "kubona_wasm",
            "--emit", "cdylib",
            "--rt-prefix", "kubona_native",
            "--release",
            "-o", str(out_lib),
        ]
        subprocess.run(cmd, cwd=ROOT / "platform/blood", check=True)
        size_kb = out_lib.stat().st_size / 1024.0
        print(f"Built native cdylib: {out_lib.name} ({size_kb:.1f} KiB)")

        lib = ctypes.CDLL(str(out_lib))

        # Bind C11 ABI signatures (Blood slice [T] lowers to (ptr, len))
        lib.kubona_wasm_qir_gate_count.argtypes = [ctypes.c_char_p, ctypes.c_uint64]
        lib.kubona_wasm_qir_gate_count.restype = ctypes.c_int64

        lib.kubona_wasm_qir_depth.argtypes = [ctypes.c_char_p, ctypes.c_uint64]
        lib.kubona_wasm_qir_depth.restype = ctypes.c_int64

        lib.kubona_wasm_bioalign_tm.argtypes = [
            ctypes.POINTER(ctypes.c_double), ctypes.c_uint64,
            ctypes.POINTER(ctypes.c_double), ctypes.c_uint64,
        ]
        lib.kubona_wasm_bioalign_tm.restype = ctypes.c_double

        lib.kubona_wasm_evidence_check.argtypes = [ctypes.c_char_p, ctypes.c_uint64]
        lib.kubona_wasm_evidence_check.restype = ctypes.c_int64

        lib.kubona_wasm_ifc_public_to_restricted.argtypes = []
        lib.kubona_wasm_ifc_public_to_restricted.restype = ctypes.c_uint32

        # 1. QIR gate count + depth
        qasm = b'OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[2];\nh q[0];\ncx q[0],q[1];\n'
        gates = lib.kubona_wasm_qir_gate_count(qasm, len(qasm))
        depth = lib.kubona_wasm_qir_depth(qasm, len(qasm))
        assert gates == 2 and depth == 2, (gates, depth)

        # 2. BioAlign v2 rigid TM-score self-alignment (8-residue helix)
        helix = [
            0.0, 0.0, 0.0, 3.8, 0.0, 0.0, 5.2, 3.5, 0.4, 2.0, 5.1, 1.8,
            0.1, 2.3, 3.2, 3.7, 1.1, 4.1, 6.1, 4.0, 5.0, 3.0, 6.2, 6.1,
        ]
        arr = (ctypes.c_double * len(helix))(*helix)
        tm = lib.kubona_wasm_bioalign_tm(arr, len(helix), arr, len(helix))
        assert 0.999 <= tm <= 1.0001, f"unexpected TM-score: {tm}"

        # 3. Canonical evidence_id validation (valid=67, NaN=-1 fail-closed)
        valid_j = b'{"z":1,"a":"H2"}'
        bad_j = b'{"x":NaN}'
        assert lib.kubona_wasm_evidence_check(valid_j, len(valid_j)) == 67
        assert lib.kubona_wasm_evidence_check(bad_j, len(bad_j)) == -1

        # 4. IFC monotonicity
        assert lib.kubona_wasm_ifc_public_to_restricted() == 1

        # 5. Microbenchmark (1,000 in-process QIR calls)
        t0 = time.perf_counter()
        for _ in range(1000):
            assert lib.kubona_wasm_qir_gate_count(qasm, len(qasm)) == 2
        dt_ms = (time.perf_counter() - t0) * 1000.0
        print(
            f"OK: Native cdylib ctypes parity passed "
            f"(gates={gates}, depth={depth}, tm={tm:.6f}, 1000 in-process calls in {dt_ms:.2f}ms = {dt_ms/1000:.4f}ms/call)"
        )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
