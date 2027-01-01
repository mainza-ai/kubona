import fs from 'node:fs';
import { describe, expect, it, vi } from 'vitest';
import {
  createBloodWasmCompute,
  loadBloodWasmCompute,
  resetBloodWasmCacheForTest,
  wrapBloodWasmExports,
  type BloodWasmExports,
} from './blood-wasm';

function makeMockExports(): { exports: BloodWasmExports; freed: Array<[number, number]> } {
  const memory = new WebAssembly.Memory({ initial: 2 });
  let bump = 1024;
  const freed: Array<[number, number]> = [];
  const dec = new TextDecoder();

  const exports: BloodWasmExports = {
    memory,
    __wasm_call_ctors: vi.fn(),
    blood_alloc(len: number) {
      const ptr = bump;
      bump += Math.ceil(len / 16) * 16;
      return ptr;
    },
    blood_free(ptr: number, len: number) {
      freed.push([ptr, len]);
    },
    kubona_wasm_qir_gate_count(ptr: number, len: number) {
      const txt = dec.decode(new Uint8Array(memory.buffer, ptr, len));
      return txt.includes('OPENQASM') ? BigInt(2) : BigInt(-1);
    },
    kubona_wasm_qir_depth(ptr: number, len: number) {
      const txt = dec.decode(new Uint8Array(memory.buffer, ptr, len));
      return txt.includes('OPENQASM') ? BigInt(2) : BigInt(-1);
    },
    kubona_wasm_bioalign_tm(qPtr: number, qLen: number, tPtr: number, tLen: number) {
      if (qLen === 0 || tLen === 0 || qLen % 3 !== 0 || tLen % 3 !== 0) return -1.0;
      const q = new Float64Array(memory.buffer, qPtr, qLen);
      const t = new Float64Array(memory.buffer, tPtr, tLen);
      return q[0] === t[0] ? 1.0 : 0.42;
    },
    kubona_wasm_evidence_check(ptr: number, len: number) {
      const txt = dec.decode(new Uint8Array(memory.buffer, ptr, len));
      try {
        JSON.parse(txt);
        return BigInt(67);
      } catch {
        return BigInt(-1);
      }
    },
    kubona_wasm_ifc_public_to_restricted() {
      return 1;
    },
  };
  return { exports, freed };
}

describe('blood-wasm client', () => {
  it('wraps Wasm32 exports, frees linear memory, and handles invalid inputs fail-closed', () => {
    const { exports, freed } = makeMockExports();
    const compute = wrapBloodWasmExports(exports);

    expect(exports.__wasm_call_ctors).toHaveBeenCalledTimes(1);
    expect(compute.verifyIfcMonotonicity()).toBe(true);
    expect(compute.analyzeQir('OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0],q[1];')).toEqual({
      valid: true,
      totalGates: 2,
      gateDepth: 2,
    });
    expect(compute.analyzeQir('INVALID')).toEqual({ valid: false, totalGates: 0, gateDepth: 0 });
    expect(compute.validateEvidenceJson('{"a":1}')).toBe(true);
    expect(compute.validateEvidenceJson('{bad')).toBe(false);

    const helix = new Float64Array([0, 0, 0, 3.8, 0, 0, 5.2, 3.5, 0.4]);
    expect(compute.bioalignRigidTm(helix, helix)).toBe(1.0);
    expect(compute.bioalignRigidTm(new Float64Array([1, 2]), helix)).toBeNull();
    expect(freed.length).toBeGreaterThanOrEqual(6);
  });

  it('degrades gracefully when kubona_compute.wasm is not served', async () => {
    resetBloodWasmCacheForTest();
    const origFetch = globalThis.fetch;
    globalThis.fetch = vi.fn(async () => new Response(null, { status: 404 })) as typeof fetch;
    try {
      const res = await loadBloodWasmCompute('/wasm/missing.wasm');
      expect(res).toBeNull();
    } finally {
      globalThis.fetch = origFetch;
      resetBloodWasmCacheForTest();
    }
  });

  it('executes real kubona_compute.wasm binary when KUBONA_BLOOD_WASM_PATH is provided', async () => {
    const wasmPath = process.env.KUBONA_BLOOD_WASM_PATH;
    if (!wasmPath || !fs.existsSync(wasmPath)) {
      return;
    }
    const bytes = fs.readFileSync(wasmPath);
    const compute = await createBloodWasmCompute(bytes);
    expect(compute.verifyIfcMonotonicity()).toBe(true);
    expect(compute.analyzeQir('OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0],q[1];')).toEqual({
      valid: true,
      totalGates: 2,
      gateDepth: 2,
    });
    expect(compute.validateEvidenceJson('{"b":2,"a":1}')).toBe(true);
    const helix = new Float64Array([
      0, 0, 0, 3.8, 0, 0, 5.2, 3.5, 0.4, 2.0, 5.1, 1.8, 0.1, 2.3, 3.2, 3.7, 1.1, 4.1,
    ]);
    const tm = compute.bioalignRigidTm(helix, helix);
    expect(tm).not.toBeNull();
    expect(tm!).toBeGreaterThan(0.99);
  });
});
