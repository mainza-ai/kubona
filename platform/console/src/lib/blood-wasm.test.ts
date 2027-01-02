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
  const memory = new WebAssembly.Memory({ initial: 24 });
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
    kubona_wasm_fuzzy_score: () => BigInt(92),
    kubona_wasm_wcag_contrast: () => 14.2,
    kubona_wasm_relative_luminance: () => 0.45,
    kubona_wasm_decimal_diff_mha: () => 0.94,
    kubona_wasm_rational_stoich_eq: () => 1,
    kubona_wasm_bond_angle_deg: () => 104.5,
    kubona_wasm_grammar_validate_chem: () => 1,
    kubona_wasm_tex_svg: (_p, _l, outPtr) => {
      const b = new TextEncoder().encode('<svg/>');
      new Uint8Array(memory.buffer, outPtr, b.length).set(b);
      return b.length;
    },
    kubona_wasm_md_html: (_p, _l, outPtr) => {
      const b = new TextEncoder().encode('<p>ok</p>');
      new Uint8Array(memory.buffer, outPtr, b.length).set(b);
      return b.length;
    },
    kubona_wasm_syntax_json: (_lp, _ll, _sp, _sl, outPtr) => {
      const b = new TextEncoder().encode('{"ok":true}');
      new Uint8Array(memory.buffer, outPtr, b.length).set(b);
      return b.length;
    },
    kubona_wasm_text_diff_json: (_ap, _al, _bp, _bl, outPtr) => {
      const b = new TextEncoder().encode('{"ok":true,"inserted":1}');
      new Uint8Array(memory.buffer, outPtr, b.length).set(b);
      return b.length;
    },
    kubona_wasm_dag_json: (_p, _l, outPtr) => {
      const b = new TextEncoder().encode('{"ok":true,"is_acyclic":true}');
      new Uint8Array(memory.buffer, outPtr, b.length).set(b);
      return b.length;
    },
    kubona_wasm_fuzzy_rank_json: (_qp, _ql, _ip, _il, outPtr) => {
      const b = new TextEncoder().encode('{"ok":true,"results":[]}');
      new Uint8Array(memory.buffer, outPtr, b.length).set(b);
      return b.length;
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
    expect(compute.fuzzyScore('heron', 'IBM Heron')).toBe(92);
    expect(compute.wcagContrast([255, 255, 255], [0, 0, 0])).toBeCloseTo(14.2);
    expect(compute.relativeLuminance([128, 128, 128])).toBeCloseTo(0.45);
    expect(compute.decimalDiffMha('-1.1373', '-1.1364')).toBeCloseTo(0.94);
    expect(compute.rationalStoichEq(2, 4, 1, 2)).toBe(true);
    expect(compute.bondAngleDeg([1, 0, 0], [0, 0, 0], [0, 1, 0])).toBeCloseTo(104.5);
    expect(compute.validateChemGrammar('{"molecule":"H2"}')).toBe(true);
    expect(compute.renderTexSvg('E=mc^2')).toBe('<svg/>');
    expect(compute.renderMdHtml('# Hi')).toBe('<p>ok</p>');
    expect(compute.highlightSyntaxJson('blood', 'fn main() {}')).toBe('{"ok":true}');
    expect(compute.textDiffJson('a', 'b')).toContain('"inserted":1');
    expect(compute.dagLayoutJson('a->b')).toContain('"is_acyclic":true');
    expect(compute.fuzzyRankJson('q', 'q\nr')).toContain('"results":[]');
    expect(freed.length).toBeGreaterThanOrEqual(6);

    // Exercise fail-closed branches when optional Wasm32 exports are absent or return error codes
    const minimal = wrapBloodWasmExports({
      memory: exports.memory,
      blood_alloc: exports.blood_alloc,
      blood_free: exports.blood_free,
      kubona_wasm_qir_gate_count: () => BigInt(-1),
      kubona_wasm_qir_depth: () => BigInt(-1),
      kubona_wasm_bioalign_tm: () => Number.NaN,
      kubona_wasm_evidence_check: () => BigInt(-1),
      kubona_wasm_ifc_public_to_restricted: () => 0,
    });
    expect(minimal.verifyIfcMonotonicity()).toBe(false);
    expect(minimal.bioalignRigidTm(helix, helix)).toBeNull();
    expect(minimal.fuzzyScore('a', 'b')).toBeNull();
    expect(minimal.wcagContrast([0, 0, 0], [255, 255, 255])).toBeNull();
    expect(minimal.relativeLuminance([0, 0, 0])).toBeNull();
    expect(minimal.decimalDiffMha('1', '2')).toBeNull();
    expect(minimal.rationalStoichEq(1, 2, 1, 2)).toBe(false);
    expect(minimal.bondAngleDeg([1, 0, 0], [0, 0, 0], [0, 1, 0])).toBeNull();
    expect(minimal.validateChemGrammar('{}')).toBe(false);
    expect(minimal.renderTexSvg('x')).toBeNull();
    expect(minimal.renderMdHtml('x')).toBeNull();
    expect(minimal.highlightSyntaxJson('ts', 'x')).toBeNull();
    expect(minimal.textDiffJson('a', 'b')).toBeNull();
    expect(minimal.dagLayoutJson('a->b')).toBeNull();
    expect(minimal.fuzzyRankJson('a', 'b')).toBeNull();

    // Exercise error/boundary return paths when exports are present
    const failing = wrapBloodWasmExports({
      ...exports,
      kubona_wasm_fuzzy_score: () => BigInt(0),
      kubona_wasm_wcag_contrast: () => 1.0,
      kubona_wasm_relative_luminance: () => 0.0,
      kubona_wasm_decimal_diff_mha: () => Number.NaN,
      kubona_wasm_rational_stoich_eq: () => 0,
      kubona_wasm_bond_angle_deg: () => -1,
      kubona_wasm_grammar_validate_chem: () => 0,
      kubona_wasm_tex_svg: () => 0,
      kubona_wasm_md_html: () => 0,
      kubona_wasm_syntax_json: () => 0,
      kubona_wasm_text_diff_json: () => 0,
      kubona_wasm_dag_json: () => 0,
      kubona_wasm_fuzzy_rank_json: () => 0,
    });
    expect(failing.fuzzyScore('a', 'b')).toBe(0);
    expect(failing.wcagContrast([0, 0, 0], [0, 0, 0])).toBe(1.0);
    expect(failing.relativeLuminance([0, 0, 0])).toBe(0.0);
    expect(failing.decimalDiffMha('x', 'y')).toBeNull();
    expect(failing.rationalStoichEq(1, 2, 3, 4)).toBe(false);
    expect(failing.bondAngleDeg([0, 0, 0], [0, 0, 0], [0, 0, 0])).toBeNull();
    expect(failing.validateChemGrammar('bad')).toBe(false);
    expect(failing.renderTexSvg('bad')).toBeNull();
    expect(failing.renderMdHtml('')).toBeNull();
    expect(failing.highlightSyntaxJson('ts', '')).toBeNull();
    expect(failing.textDiffJson('', '')).toBeNull();
    expect(failing.dagLayoutJson('')).toBeNull();
    expect(failing.fuzzyRankJson('', '')).toBeNull();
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
