/**
 * Typed WebAssembly client for Kubona's pure-Blood browser compute module (`kubona_compute.wasm`).
 *
 * Wraps the zero-import (`{}`) `wasm32-unknown-unknown --emit cdylib` exports compiled from
 * `platform/blood/kubona-wasm/` for sub-millisecond in-browser QIR circuit analysis,
 * BioAlign v2 rigid TM-score estimation, canonical JSON evidence validation, and IFC checks.
 */

import { API_BASE } from './api';

export interface BloodWasmExports {
  memory: WebAssembly.Memory;
  __wasm_call_ctors?: () => void;
  blood_alloc: (len: number, align: number) => number;
  blood_free: (ptr: number, len: number) => void;
  kubona_wasm_qir_gate_count: (ptr: number, len: number) => bigint;
  kubona_wasm_qir_depth: (ptr: number, len: number) => bigint;
  kubona_wasm_bioalign_tm: (
    qPtr: number,
    qLen: number,
    tPtr: number,
    tLen: number,
  ) => number;
  kubona_wasm_evidence_check: (ptr: number, len: number) => bigint;
  kubona_wasm_ifc_public_to_restricted: () => number;
}

export interface WasmQirSummary {
  valid: boolean;
  totalGates: number;
  gateDepth: number;
}

export interface BloodWasmCompute {
  analyzeQir: (qasm: string) => WasmQirSummary;
  bioalignRigidTm: (queryFlatXyz: Float64Array, targetFlatXyz: Float64Array) => number | null;
  validateEvidenceJson: (jsonText: string) => boolean;
  verifyIfcMonotonicity: () => boolean;
}

const textEncoder = new TextEncoder();

export function wrapBloodWasmExports(raw: BloodWasmExports): BloodWasmCompute {
  if (typeof raw.__wasm_call_ctors === 'function') {
    raw.__wasm_call_ctors();
  }

  function withUtf8Buffer<T>(text: string, fn: (ptr: number, len: number) => T): T {
    const encoded = textEncoder.encode(text);
    const len = encoded.length;
    if (len === 0) {
      return fn(0, 0);
    }
    const ptr = raw.blood_alloc(len, 16) >>> 0;
    if (ptr === 0) {
      throw new Error('kubona_compute.wasm allocation failed');
    }
    try {
      new Uint8Array(raw.memory.buffer, ptr, len).set(encoded);
      return fn(ptr, len);
    } finally {
      raw.blood_free(ptr, len);
    }
  }

  return {
    analyzeQir(qasm: string): WasmQirSummary {
      return withUtf8Buffer(qasm, (ptr, len) => {
        const gates = Number(raw.kubona_wasm_qir_gate_count(ptr, len));
        const depth = Number(raw.kubona_wasm_qir_depth(ptr, len));
        if (gates < 0 || depth < 0) {
          return { valid: false, totalGates: 0, gateDepth: 0 };
        }
        return { valid: true, totalGates: gates, gateDepth: depth };
      });
    },

    bioalignRigidTm(queryFlatXyz: Float64Array, targetFlatXyz: Float64Array): number | null {
      if (
        queryFlatXyz.length === 0 ||
        targetFlatXyz.length === 0 ||
        queryFlatXyz.length % 3 !== 0 ||
        targetFlatXyz.length % 3 !== 0
      ) {
        return null;
      }
      const qPtr = raw.blood_alloc(queryFlatXyz.byteLength, 16) >>> 0;
      if (qPtr === 0) return null;
      let tPtr = 0;
      try {
        tPtr = raw.blood_alloc(targetFlatXyz.byteLength, 16) >>> 0;
        if (tPtr === 0) return null;
        // Refresh views after both allocations in case memory.grow() detached the prior buffer.
        new Float64Array(raw.memory.buffer, qPtr, queryFlatXyz.length).set(queryFlatXyz);
        new Float64Array(raw.memory.buffer, tPtr, targetFlatXyz.length).set(targetFlatXyz);
        const tm = raw.kubona_wasm_bioalign_tm(
          qPtr,
          queryFlatXyz.length,
          tPtr,
          targetFlatXyz.length,
        );
        return Number.isFinite(tm) && tm >= 0 ? tm : null;
      } finally {
        if (tPtr !== 0) raw.blood_free(tPtr, targetFlatXyz.byteLength);
        raw.blood_free(qPtr, queryFlatXyz.byteLength);
      }
    },

    validateEvidenceJson(jsonText: string): boolean {
      return withUtf8Buffer(jsonText, (ptr, len) => {
        return Number(raw.kubona_wasm_evidence_check(ptr, len)) === 67;
      });
    },

    verifyIfcMonotonicity(): boolean {
      return raw.kubona_wasm_ifc_public_to_restricted() === 1;
    },
  };
}

export async function createBloodWasmCompute(bytes: BufferSource): Promise<BloodWasmCompute> {
  const { instance } = await WebAssembly.instantiate(bytes, {});
  return wrapBloodWasmExports(instance.exports as unknown as BloodWasmExports);
}

let cachedPromise: Promise<BloodWasmCompute | null> | null = null;

export function loadBloodWasmCompute(
  url = '/wasm/kubona_compute.wasm',
  fallbackUrl?: string,
): Promise<BloodWasmCompute | null> {
  if (cachedPromise) return cachedPromise;
  const backendUrl = fallbackUrl ?? (API_BASE ? `${API_BASE}/api/wasm/kubona_compute.wasm` : '/api/wasm/kubona_compute.wasm');
  // Prefer live backend endpoint first when API_BASE is configured so Next.js static server
  // does not emit a noisy 404 before falling back to kubonad-blood.
  const candidates = API_BASE ? [backendUrl, url] : [url, backendUrl];
  cachedPromise = (async () => {
    for (const candidate of candidates) {
      if (!candidate) continue;
      try {
        const resp = await fetch(candidate);
        if (!resp.ok) continue;
        const bytes = await resp.arrayBuffer();
        if (bytes.byteLength < 8) continue;
        return await createBloodWasmCompute(bytes);
      } catch {
        // Try next candidate or gracefully disable browser Wasm acceleration.
      }
    }
    return null;
  })();
  return cachedPromise;
}

export function resetBloodWasmCacheForTest(): void {
  cachedPromise = null;
}
