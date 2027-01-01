import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  exportBloodCinemaReel,
  fetchBloodShaderControls,
  fetchBloodShaderWgsl,
  fetchBloodVisualScene,
  hasWebGpuSupport,
  probeBloodVisualCapability,
  renderBloodPublicationChart,
  renderBloodShaderPng,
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
});
