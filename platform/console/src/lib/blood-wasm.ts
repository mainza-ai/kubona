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
  kubona_wasm_fuzzy_score?: (qPtr: number, qLen: number, cPtr: number, cLen: number) => bigint;
  kubona_wasm_wcag_contrast?: (fr: number, fg: number, fb: number, br: number, bg: number, bb: number) => number;
  kubona_wasm_relative_luminance?: (r: number, g: number, b: number) => number;
  kubona_wasm_decimal_diff_mha?: (aPtr: number, aLen: number, bPtr: number, bLen: number) => number;
  kubona_wasm_rational_stoich_eq?: (na: bigint, da: bigint, nb: bigint, db: bigint) => number;
  kubona_wasm_bond_angle_deg?: (
    ax: number, ay: number, az: number,
    bx: number, by: number, bz: number,
    cx: number, cy: number, cz: number,
  ) => number;
  kubona_wasm_grammar_validate_chem?: (ptr: number, len: number) => number;
  kubona_wasm_tex_svg?: (ptr: number, len: number, outPtr: number, outLen: number) => number;
  kubona_wasm_md_html?: (ptr: number, len: number, outPtr: number, outLen: number) => number;
  kubona_wasm_syntax_json?: (lPtr: number, lLen: number, sPtr: number, sLen: number, outPtr: number, outLen: number) => number;
  kubona_wasm_text_diff_json?: (aPtr: number, aLen: number, bPtr: number, bLen: number, outPtr: number, outLen: number) => number;
  kubona_wasm_dag_json?: (ptr: number, len: number, outPtr: number, outLen: number) => number;
  kubona_wasm_fuzzy_rank_json?: (qPtr: number, qLen: number, iPtr: number, iLen: number, outPtr: number, outLen: number) => number;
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
  fuzzyScore: (query: string, candidate: string) => number | null;
  wcagContrast: (fg: [number, number, number], bg: [number, number, number]) => number | null;
  relativeLuminance: (rgb: [number, number, number]) => number | null;
  decimalDiffMha: (energyA: string, energyB: string) => number | null;
  rationalStoichEq: (numA: number, denA: number, numB: number, denB: number) => boolean;
  bondAngleDeg: (a: [number, number, number], b: [number, number, number], c: [number, number, number]) => number | null;
  validateChemGrammar: (jsonText: string) => boolean;
  renderTexSvg: (tex: string) => string | null;
  renderMdHtml: (markdown: string) => string | null;
  highlightSyntaxJson: (lang: string, source: string) => string | null;
  textDiffJson: (oldText: string, newText: string) => string | null;
  dagLayoutJson: (edgesLines: string) => string | null;
  fuzzyRankJson: (query: string, itemsLines: string) => string | null;
}

const textEncoder = new TextEncoder();
const textDecoder = new TextDecoder();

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

    fuzzyScore(query: string, candidate: string): number | null {
      if (typeof raw.kubona_wasm_fuzzy_score !== 'function') return null;
      return withUtf8Buffer(query, (qPtr, qLen) =>
        withUtf8Buffer(candidate, (cPtr, cLen) => Number(raw.kubona_wasm_fuzzy_score!(qPtr, qLen, cPtr, cLen))),
      );
    },

    wcagContrast(fg: [number, number, number], bg: [number, number, number]): number | null {
      if (typeof raw.kubona_wasm_wcag_contrast !== 'function') return null;
      return raw.kubona_wasm_wcag_contrast(fg[0], fg[1], fg[2], bg[0], bg[1], bg[2]);
    },

    relativeLuminance(rgb: [number, number, number]): number | null {
      if (typeof raw.kubona_wasm_relative_luminance !== 'function') return null;
      return raw.kubona_wasm_relative_luminance(rgb[0], rgb[1], rgb[2]);
    },

    decimalDiffMha(energyA: string, energyB: string): number | null {
      if (typeof raw.kubona_wasm_decimal_diff_mha !== 'function') return null;
      return withUtf8Buffer(energyA, (aPtr, aLen) =>
        withUtf8Buffer(energyB, (bPtr, bLen) => {
          const v = raw.kubona_wasm_decimal_diff_mha!(aPtr, aLen, bPtr, bLen);
          return Number.isFinite(v) && v >= 0 ? v : null;
        }),
      );
    },

    rationalStoichEq(numA: number, denA: number, numB: number, denB: number): boolean {
      if (typeof raw.kubona_wasm_rational_stoich_eq !== 'function') return false;
      return raw.kubona_wasm_rational_stoich_eq(BigInt(numA), BigInt(denA), BigInt(numB), BigInt(denB)) === 1;
    },

    bondAngleDeg(a: [number, number, number], b: [number, number, number], c: [number, number, number]): number | null {
      if (typeof raw.kubona_wasm_bond_angle_deg !== 'function') return null;
      const v = raw.kubona_wasm_bond_angle_deg(a[0], a[1], a[2], b[0], b[1], b[2], c[0], c[1], c[2]);
      return Number.isFinite(v) && v >= 0 ? v : null;
    },

    validateChemGrammar(jsonText: string): boolean {
      if (typeof raw.kubona_wasm_grammar_validate_chem !== 'function') return false;
      return withUtf8Buffer(jsonText, (ptr, len) => raw.kubona_wasm_grammar_validate_chem!(ptr, len) === 1);
    },

    renderTexSvg(tex: string): string | null {
      if (typeof raw.kubona_wasm_tex_svg !== 'function') return null;
      return withUtf8Buffer(tex, (ptr, len) => {
        const cap = 65536;
        const outPtr = raw.blood_alloc(cap, 16) >>> 0;
        if (outPtr === 0) return null;
        try {
          const n = raw.kubona_wasm_tex_svg!(ptr, len, outPtr, cap) >>> 0;
          if (n === 0 || n > cap) return null;
          return textDecoder.decode(new Uint8Array(raw.memory.buffer, outPtr, n));
        } finally {
          raw.blood_free(outPtr, cap);
        }
      });
    },

    renderMdHtml(markdown: string): string | null {
      if (typeof raw.kubona_wasm_md_html !== 'function') return null;
      return withUtf8Buffer(markdown, (ptr, len) => {
        const cap = 65536;
        const outPtr = raw.blood_alloc(cap, 16) >>> 0;
        if (outPtr === 0) return null;
        try {
          const n = raw.kubona_wasm_md_html!(ptr, len, outPtr, cap) >>> 0;
          if (n === 0 || n > cap) return null;
          return textDecoder.decode(new Uint8Array(raw.memory.buffer, outPtr, n));
        } finally {
          raw.blood_free(outPtr, cap);
        }
      });
    },

    highlightSyntaxJson(lang: string, source: string): string | null {
      if (typeof raw.kubona_wasm_syntax_json !== 'function') return null;
      return withUtf8Buffer(lang, (lPtr, lLen) =>
        withUtf8Buffer(source, (sPtr, sLen) => {
          const cap = 65536;
          const outPtr = raw.blood_alloc(cap, 16) >>> 0;
          if (outPtr === 0) return null;
          try {
            const n = raw.kubona_wasm_syntax_json!(lPtr, lLen, sPtr, sLen, outPtr, cap) >>> 0;
            if (n === 0 || n > cap) return null;
            return textDecoder.decode(new Uint8Array(raw.memory.buffer, outPtr, n));
          } finally {
            raw.blood_free(outPtr, cap);
          }
        }),
      );
    },

    textDiffJson(oldText: string, newText: string): string | null {
      if (typeof raw.kubona_wasm_text_diff_json !== 'function') return null;
      return withUtf8Buffer(oldText, (aPtr, aLen) =>
        withUtf8Buffer(newText, (bPtr, bLen) => {
          const cap = 65536;
          const outPtr = raw.blood_alloc(cap, 16) >>> 0;
          if (outPtr === 0) return null;
          try {
            const n = raw.kubona_wasm_text_diff_json!(aPtr, aLen, bPtr, bLen, outPtr, cap) >>> 0;
            if (n === 0 || n > cap) return null;
            return textDecoder.decode(new Uint8Array(raw.memory.buffer, outPtr, n));
          } finally {
            raw.blood_free(outPtr, cap);
          }
        }),
      );
    },

    dagLayoutJson(edgesLines: string): string | null {
      if (typeof raw.kubona_wasm_dag_json !== 'function') return null;
      return withUtf8Buffer(edgesLines, (ptr, len) => {
        const cap = 65536;
        const outPtr = raw.blood_alloc(cap, 16) >>> 0;
        if (outPtr === 0) return null;
        try {
          const n = raw.kubona_wasm_dag_json!(ptr, len, outPtr, cap) >>> 0;
          if (n === 0 || n > cap) return null;
          return textDecoder.decode(new Uint8Array(raw.memory.buffer, outPtr, n));
        } finally {
          raw.blood_free(outPtr, cap);
        }
      });
    },

    fuzzyRankJson(query: string, itemsLines: string): string | null {
      if (typeof raw.kubona_wasm_fuzzy_rank_json !== 'function') return null;
      return withUtf8Buffer(query, (qPtr, qLen) =>
        withUtf8Buffer(itemsLines, (iPtr, iLen) => {
          const cap = 65536;
          const outPtr = raw.blood_alloc(cap, 16) >>> 0;
          if (outPtr === 0) return null;
          try {
            const n = raw.kubona_wasm_fuzzy_rank_json!(qPtr, qLen, iPtr, iLen, outPtr, cap) >>> 0;
            if (n === 0 || n > cap) return null;
            return textDecoder.decode(new Uint8Array(raw.memory.buffer, outPtr, n));
          } finally {
            raw.blood_free(outPtr, cap);
          }
        }),
      );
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
