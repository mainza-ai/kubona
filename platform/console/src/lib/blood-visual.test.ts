import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  checkBloodContrast,
  computeBloodDagLayout,
  computeBloodTextDiff,
  diffBloodVisualPngs,
  evalBloodLuaNotebook,
  evalBloodTimelineKeyframe,
  exportBloodCinemaReel,
  exportBloodDocumentary,
  exportBloodJournal16,
  fetchBloodAudioSfx,
  fetchBloodOtelTelemetry,
  fetchBloodShaderControls,
  fetchBloodShaderWgsl,
  fetchBloodTrieSummary,
  fetchBloodVisualScene,
  fetchBloodVisualTelemetry,
  fuzzyRankBlood,
  getBloodWasmBaseUrl,
  hasWebGpuSupport,
  highlightBloodCode,
  mutateBloodVisualScene,
  probeBloodVisualCapability,
  renderBloodPublicationChart,
  renderBloodShaderPng,
  renderBloodTexSvg,
  resetBloodVisualCapabilityCache,
  submitBloodAgentShader,
  subscribeBloodVisualScene,
} from './blood-visual';

describe('blood-visual client (VIS-05)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('detects WebGPU support safely without throwing in non-GPU runtimes', () => {
    expect(typeof hasWebGpuSupport()).toBe('boolean');
  });

  it('fetches canonical WGSL source and fails closed on non-200', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response('fn shade(uv: vec2f, px: vec2f) -> vec4f { return vec4f(1.0); }', { status: 200 }),
    );
    const wgsl = await fetchBloodShaderWgsl('orbital_density');
    expect(wgsl).toContain('fn shade');

    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(new Response('not found', { status: 404 }));
    await expect(fetchBloodShaderWgsl('orbital_density')).rejects.toThrow('HTTP 404');
  });

  it('renders deterministic CPU PNG and extracts cryptographic provenance headers', async () => {
    const pngBytes = new Uint8Array([0x89, 0x50, 0x4e, 0x47]);
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(pngBytes, {
        status: 200,
        headers: {
          'content-type': 'image/png',
          'x-kubona-evidence-id': 'ev_deadbeef',
          'x-kubona-png-sha256': 'abcd1234',
          'x-kubona-wgsl-bytes': '1200',
          'x-kubona-msl-bytes': '1400',
        },
      }),
    );
    const res = await renderBloodShaderPng('epistemic_orb', 64, 64, 0.25);
    expect(res.evidenceId).toBe('ev_deadbeef');
    expect(res.pngSha256).toBe('abcd1234');
    expect(res.wgslBytes).toBe(1200);
    expect(res.mslBytes).toBe(1400);
    expect(res.blob.size).toBe(4);
  });

  it('exports lossless FFV1 4D cinema reel and reads bleed-style scene snapshot', async () => {
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(new Uint8Array([0x4b, 0x42, 0x46, 0x31]), {
          status: 200,
          headers: {
            'x-kubona-cinema-format': 'ffv1_rgba8',
            'x-kubona-evidence-id': 'ev_reel_1',
            'x-kubona-payload-sha256': 'ff00ee11',
            'x-kubona-frames': '6',
          },
        }),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            ok: true,
            evidence_id: 'ev_scene_1',
            scene: {
              session_id: 'default',
              revision: 3,
              active_shader: 'orbital_density',
              molecule: 'H2',
              bond_distance: 0.735,
              antibonding_mix: 0.12,
              kappa: 0.18,
              focused_residues: [12, 45],
              wire_cut_qubits: [1],
            },
          }),
          { status: 200, headers: { 'content-type': 'application/json' } },
        ),
      );

    const reel = await exportBloodCinemaReel({ shaderId: 'orbital_density', format: 'ffv1' }, 'tok');
    expect(reel.format).toBe('ffv1_rgba8');
    expect(reel.frames).toBe(6);
    expect(reel.evidenceId).toBe('ev_reel_1');

    const scene = await fetchBloodVisualScene();
    expect(scene.ok).toBe(true);
    expect(scene.scene.revision).toBe(3);
    expect(scene.scene.wire_cut_qubits).toEqual([1]);
  });

  it('fetches controls_json manifest and renders vector-outlined publication charts (VIS2-01/03)', async () => {
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            v: 1,
            shader: 'pes_manifold_3d',
            name: 'PES 3D',
            about: '3D Morse PES',
            animated: true,
            size: 32,
            params: [{ key: 'bond_distance', type: 'f32', offset: 0, control: 'slider', default: 0.735 }],
          }),
          { status: 200, headers: { 'content-type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(new Uint8Array([0x89, 0x50, 0x4e, 0x47]), {
          status: 200,
          headers: {
            'content-type': 'image/png',
            'x-kubona-png-sha256': 'deadbeef0011',
            'x-kubona-figure-dims': '1040x620',
          },
        }),
      );

    const controls = await fetchBloodShaderControls('pes_manifold_3d');
    expect(controls.shader).toBe('pes_manifold_3d');
    expect(controls.params[0]?.offset).toBe(0);

    const chart = await renderBloodPublicationChart('qec_threshold', 1040, true);
    expect(chart.pngSha256).toBe('deadbeef0011');
    expect(chart.dims).toBe('1040x620');
    expect(chart.blob.size).toBe(4);
  });

  it('probes /api/capabilities for blood_visual support and caches cleanly without Go-E2E 404s', async () => {
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, engine: 'kubonad-blood', blood_visual: true }), { status: 200 }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, engine: 'kubonad-go' }), { status: 200 }),
      )
      .mockResolvedValueOnce(new Response('err', { status: 500 }))
      .mockRejectedValueOnce(new Error('offline'));

    expect(await probeBloodVisualCapability('http://blood-test.local')).toBe(true);
    // Cached hit does not re-fetch
    expect(await probeBloodVisualCapability('http://blood-test.local')).toBe(true);
    expect(await probeBloodVisualCapability('http://go-test.local')).toBe(false);
    expect(await probeBloodVisualCapability('http://err-test.local')).toBe(false);
    expect(await probeBloodVisualCapability('http://offline-test.local')).toBe(false);
  });

  it('throws on non-200 responses across render, cinema, controls, chart, and scene endpoints', async () => {
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response('fail', { status: 500 }))
      .mockResolvedValueOnce(new Response('fail', { status: 401 }))
      .mockResolvedValueOnce(new Response('fail', { status: 404 }))
      .mockResolvedValueOnce(new Response('fail', { status: 422 }))
      .mockResolvedValueOnce(new Response('fail', { status: 503 }));

    await expect(renderBloodShaderPng('orbital_density')).rejects.toThrow('HTTP 500');
    await expect(exportBloodCinemaReel({ shaderId: 'orbital_density', format: 'png' })).rejects.toThrow('HTTP 401');
    await expect(fetchBloodShaderControls('orbital_density')).rejects.toThrow('HTTP 404');
    await expect(renderBloodPublicationChart('energy_benchmark')).rejects.toThrow('HTTP 422');
    await expect(fetchBloodVisualScene()).rejects.toThrow('HTTP 503');
  });

  it('subscribes to bleed-style MCP SSE scene events and ignores malformed payloads', () => {
    const origEs = globalThis.EventSource;
    const handlers = new Map<string, (ev: MessageEvent) => void>();
    const close = vi.fn();
    class FakeEventSource {
      url: string;
      constructor(url: string) {
        this.url = url;
      }
      addEventListener(type: string, fn: (ev: MessageEvent) => void) {
        handlers.set(type, fn);
      }
      removeEventListener(type: string) {
        handlers.delete(type);
      }
      close = close;
    }
    Object.defineProperty(globalThis, 'EventSource', { value: FakeEventSource, configurable: true });
    try {
      const seen: number[] = [];
      const unsub = subscribeBloodVisualScene((s) => seen.push(s.revision), 'http://127.0.0.1:18080');
      const cb = handlers.get('scene');
      expect(cb).toBeDefined();
      cb?.({ data: JSON.stringify({ revision: 7, molecule: 'N2' }) } as MessageEvent);
      cb?.({ data: 'not-json' } as MessageEvent);
      cb?.({ data: JSON.stringify({ no_rev: true }) } as MessageEvent);
      expect(seen).toEqual([7]);
      unsub();
      expect(close).toHaveBeenCalled();
    } finally {
      Object.defineProperty(globalThis, 'EventSource', { value: origEs, configurable: true });
    }
  });

  it('covers Chromosphere 16-bit export, audio SFX, contrast, fuzzy, diff, highlight, DAG, TeX, Lua, agent-shader, SIMD diff, and scene mutations', async () => {
    resetBloodVisualCapabilityCache();
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(new Uint8Array([1, 2, 3]), {
          status: 200,
          headers: { 'x-kubona-evidence-id': 'ev_16', 'x-kubona-payload-sha256': 'aa11' },
        }),
      )
      .mockResolvedValueOnce(
        new Response(new Uint8Array([0x66, 0x4c, 0x61, 0x43]), {
          status: 200,
          headers: { 'x-kubona-audio-lufs': '-16.0' },
        }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, ratio: 18.4, aa_normal: true, aa_large: true, aaa_normal: true }), { status: 200 }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, engine: 'blood-pkg-fuzzy', query: 'qec', results: [{ index: 0, score: 42, text: 'QEC', positions: [0, 1, 2] }] }), { status: 200 }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, engine: 'blood-lcs', added: 1, removed: 1, unchanged: 1, hunks: [] }), { status: 200 }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, engine: 'blood-pkg-syntax', lang: 'blood', lines: [] }), { status: 200 }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, engine: 'blood-pkg-graph-mermaid', is_acyclic: true, scc_count: 2, shortest_path: ['a', 'b'], nodes: [] }), { status: 200 }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, engine: 'blood-pkg-math-tex', width: 80, height: 18, depth: 4, item_count: 3, svg: '<svg/>' }), { status: 200 }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, engine: 'blood-pkg-lua-sandbox', result: '20.307', is_number: true, number_value: 20.307, steps_budget: 50000, memory_cap_bytes: 262144 }), { status: 200 }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, shader_id: 'agent:diag', wgsl_bytes: 320, evidence_id: 'ev_ag', png_sha256: '1234', preview_png_b64: 'AA==' }), { status: 200 }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, engine: 'blood-simd-image-diff', width: 64, height: 48, exact: 3000, within_tolerance: 60, mismatched: 12, max_delta: 44, passed: false, heatmap_png_b64: 'AA==' }), { status: 200 }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true, evidence_id: 'ev_sc', scene: { session_id: 's', revision: 4, active_shader: 'heron_cryostat_156q', molecule: 'H2', bond_distance: 0.735, antibonding_mix: 0.1, kappa: 0.2, focused_residues: [], wire_cut_qubits: [] } }), { status: 200 }),
      );

    expect((await exportBloodJournal16('heron_cryostat_156q', 'tiff16')).evidenceId).toBe('ev_16');
    expect((await fetchBloodAudioSfx('verdict_proved', 'flac')).lufs).toBe('-16.0');
    expect((await checkBloodContrast('#ffffff', '#000000')).aaa_normal).toBe(true);
    expect((await fuzzyRankBlood('qec', ['QEC'])).results[0]?.score).toBe(42);
    expect((await computeBloodTextDiff('a', 'b')).added).toBe(1);
    expect((await highlightBloodCode('blood', 'fn main() {}')).lang).toBe('blood');
    expect((await computeBloodDagLayout(['a', 'b'], [{ from: 0, to: 1 }])).is_acyclic).toBe(true);
    expect((await renderBloodTexSvg('E=mc^2')).svg).toBe('<svg/>');
    expect((await evalBloodLuaNotebook('return 20.307')).number_value).toBeCloseTo(20.307);
    expect((await submitBloodAgentShader('diag', 'fn shade() {}', 'tok')).shader_id).toBe('agent:diag');
    expect((await diffBloodVisualPngs('orbital_density', 'pes_manifold_3d')).mismatched).toBe(12);
    expect((await mutateBloodVisualScene({ action: 'visual_lasso' }, 'tok')).scene.revision).toBe(4);
  });

  it('rejects non-200 responses on all new Chromosphere endpoints', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(() => Promise.resolve(new Response('err', { status: 500 })));
    await expect(exportBloodJournal16('orbital_density')).rejects.toThrow('HTTP 500');
    await expect(fetchBloodAudioSfx('verdict_proved')).rejects.toThrow('HTTP 500');
    await expect(checkBloodContrast('#fff', '#000')).rejects.toThrow('HTTP 500');
    await expect(fuzzyRankBlood('a', ['a'])).rejects.toThrow('HTTP 500');
    await expect(computeBloodTextDiff('a', 'b')).rejects.toThrow('HTTP 500');
    await expect(highlightBloodCode('blood', '')).rejects.toThrow('HTTP 500');
    await expect(computeBloodDagLayout([], [])).rejects.toThrow('HTTP 500');
    await expect(renderBloodTexSvg('x')).rejects.toThrow('HTTP 500');
    await expect(evalBloodLuaNotebook('return 1')).rejects.toThrow('HTTP 500');
    await expect(submitBloodAgentShader('x', '')).rejects.toThrow('HTTP 500');
    await expect(diffBloodVisualPngs('', '')).rejects.toThrow('HTTP 500');
    await expect(mutateBloodVisualScene({})).rejects.toThrow('HTTP 500');
  });

  it('handles explicit baseUrl, missing headers, capability variants, and getBloodWasmBaseUrl', async () => {
    expect(typeof getBloodWasmBaseUrl()).toBe('string');
    resetBloodVisualCapabilityCache();
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response(JSON.stringify({ blood_chromosphere: true }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ flags: { blood_visual: true } }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ engine: 'kubonad-blood' }), { status: 200 }))
      .mockResolvedValueOnce(new Response('bad', { status: 503 }))
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce(new Response(new Uint8Array([1]), { status: 200 }))
      .mockResolvedValueOnce(new Response(new Uint8Array([2]), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true, ratio: 4.5, aa_normal: true, aa_large: true, aaa_normal: false }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true, engine: 'f', query: 'a', results: [] }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true, engine: 'd', added: 0, removed: 0, unchanged: 1, hunks: [] }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true, engine: 's', lang: 'ts', lines: [] }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true, engine: 'g', is_acyclic: true, scc_count: 1, shortest_path: [], nodes: [] }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true, engine: 't', width: 1, height: 1, depth: 0, item_count: 0, svg: '' }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true, engine: 'l', result: '0', is_number: true, number_value: 0, steps_budget: 1, memory_cap_bytes: 1 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true, shader_id: 'agent:x', wgsl_bytes: 1, evidence_id: '', png_sha256: '', preview_png_b64: '' }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true, engine: 'i', width: 1, height: 1, exact: 1, within_tolerance: 0, mismatched: 0, max_delta: 0, passed: true, heatmap_png_b64: '' }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true, evidence_id: '', scene: { session_id: 's', revision: 1, active_shader: 'orbital_density', molecule: 'H2', bond_distance: 0.7, antibonding_mix: 0, kappa: 0, focused_residues: [], wire_cut_qubits: [] } }), { status: 200 }));

    expect(await probeBloodVisualCapability('http://a')).toBe(true);
    expect(await probeBloodVisualCapability('http://a')).toBe(true);
    expect(await probeBloodVisualCapability('http://b')).toBe(true);
    expect(await probeBloodVisualCapability('http://c')).toBe(true);
    expect(await probeBloodVisualCapability('http://d')).toBe(false);
    expect(await probeBloodVisualCapability('http://e')).toBe(false);

    const b = 'http://127.0.0.1:18080';
    expect((await exportBloodJournal16('orbital_density', 'png16', 64, 48, b)).evidenceId).toBe('');
    expect((await fetchBloodAudioSfx('verdict_proved', 'wav', b)).lufs).toBe('-16.0');
    expect((await checkBloodContrast('#111', '#fff', b)).ratio).toBe(4.5);
    expect((await fuzzyRankBlood('a', ['a'], 5, b)).results).toEqual([]);
    expect((await computeBloodTextDiff('a', 'a', b)).unchanged).toBe(1);
    expect((await highlightBloodCode('ts', 'x', b)).lang).toBe('ts');
    expect((await computeBloodDagLayout([], [], b)).scc_count).toBe(1);
    expect((await renderBloodTexSvg('x', 16, false, b)).width).toBe(1);
    expect((await evalBloodLuaNotebook('return 0', 0, 0, b)).number_value).toBe(0);
    expect((await submitBloodAgentShader('x', 'y', undefined, b)).shader_id).toBe('agent:x');
    expect((await diffBloodVisualPngs('a', 'b', b)).passed).toBe(true);
    expect((await mutateBloodVisualScene({ action: 'init' }, undefined, b)).scene.revision).toBe(1);

    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            ok: true,
            engine: 'kubonad-blood',
            otel: { service_name: 'kubonad.http', w3c_traceparent: true, spans_recorded: 5 },
            sketches: {
              requests_observed: 12,
              distinct_paths_hll: 4,
              latency_kll_ms: { p50: 1.2, p95: 3.4, p99: 5.6 },
              health_route_count_min: 3,
            },
          }),
          { status: 200 },
        ),
      )
      .mockResolvedValueOnce(new Response('fail', { status: 503 }));
    const otel = await fetchBloodOtelTelemetry(b);
    expect(otel.otel?.spans_recorded).toBe(5);
    expect(otel.requests_total).toBe(12);
    expect(otel.p95_ms).toBeCloseTo(3.4);
    expect(otel.hll_unique_sessions).toBe(4);
    await expect(fetchBloodOtelTelemetry(b)).rejects.toThrow('HTTP 503');
  });

  it('covers Phase 31/32 live visual telemetry, timeline keyframes, 4D documentary, and trie summary helpers', async () => {
    const b = 'http://127.0.0.1:18080';
    const telemPayload = {
      ok: true,
      chemistry: { has_anchor: true, molecule: 'H2', bond_distance: 0.735, fci_exact_energy: -1.1373, rhf_energy: -1.1167 },
      heron: { device: 'ibm_marrakesh', two_qubit_error: 0.0028, ecr_scale: 0.28, t1_us: 280.5, t2_us: 210.2, source: 'fidelity-devices.json' },
      bb72: { n: 72, k: 12, hx_rows: 36, hz_rows: 36, symplectic_orthogonal_mod2: true, qec_runs: 2, min_ler: 0.0024 },
      bioalign: { max_tm_score: 0.812 },
      lut_presets: ['aces_obsidian', 'cividis_colorblind', 'nature_print', 'plasma_thermal'],
    };
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response(JSON.stringify(telemPayload), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify(telemPayload), { status: 200 }))
      .mockResolvedValueOnce(new Response('err', { status: 503 }))
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ ok: true, engine: 'blood-pkg-timeline', frame_ix: 4, total_frames: 12, fps: 24, speed: 1, time_ns: 166666666, time_s: 0.167, param_value: 0.91 }),
          { status: 200 },
        ),
      )
      .mockResolvedValueOnce(new Response('err', { status: 422 }))
      .mockResolvedValueOnce(
        new Response(new Uint8Array([0x4b, 0x42, 0x44, 0x34]), {
          status: 200,
          headers: {
            'x-kubona-cinema-format': 'kbd4_ffv1_wav_documentary',
            'x-kubona-evidence-id': 'ev_doc_1',
            'x-kubona-payload-sha256': 'abcd',
            'x-kubona-frames': '8',
          },
        }),
      )
      .mockResolvedValueOnce(new Response(new Uint8Array([0x4b, 0x42, 0x44, 0x34]), { status: 200 }))
      .mockResolvedValueOnce(new Response('err', { status: 500 }))
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ ok: true, engine: 'blood-pkg-trie', trie_entries: 7, longest_prefix_match: 'qec', events_compact: '3', events_grouped: '3', shots_compact: '2.0K', min_ler_human: '0.24%' }),
          { status: 200 },
        ),
      )
      .mockResolvedValueOnce(new Response('err', { status: 502 }));

    expect((await fetchBloodVisualTelemetry('sess-1', b)).chemistry.molecule).toBe('H2');
    expect((await fetchBloodVisualTelemetry()).bb72.symplectic_orthogonal_mod2).toBe(true);
    await expect(fetchBloodVisualTelemetry('s', b)).rejects.toThrow('HTTP 503');

    expect((await evalBloodTimelineKeyframe({ frame_ix: 4, total_frames: 12 }, b)).param_value).toBeCloseTo(0.91);
    await expect(evalBloodTimelineKeyframe({ frame_ix: 0 })).rejects.toThrow('HTTP 422');

    const doc1 = await exportBloodDocumentary({ shaderId: 'orbital_density', lut: 'cividis_colorblind', frames: 8, width: 64, height: 48 }, b);
    expect(doc1.format).toBe('kbd4_ffv1_wav_documentary');
    expect(doc1.frames).toBe(8);
    expect(doc1.evidenceId).toBe('ev_doc_1');
    const doc2 = await exportBloodDocumentary({ shaderId: 'bb72_tanner_lattice' });
    expect(doc2.format).toBe('kbd4_ffv1_wav_documentary');
    expect(doc2.frames).toBe(6);
    await expect(exportBloodDocumentary({ shaderId: 'orbital_density' }, b)).rejects.toThrow('HTTP 500');

    expect((await fetchBloodTrieSummary('qec', b)).longest_prefix_match).toBe('qec');
    await expect(fetchBloodTrieSummary('qec')).rejects.toThrow('HTTP 502');
  });
});
