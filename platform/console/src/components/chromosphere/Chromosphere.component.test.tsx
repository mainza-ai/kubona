import React from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import BloodDiffViewer from './BloodDiffViewer';
import BloodLuaNotebook from './BloodLuaNotebook';
import BloodNativePanel from './BloodNativePanel';
import ChromosphereAgentOverlay from './ChromosphereAgentOverlay';
import BloodShaderViewport from '@/components/common/BloodShaderViewport';
import { resetBloodVisualCapabilityCache } from '@/lib/blood-visual';

describe('Chromosphere & Co-Optical Symbiosis components in a real browser', () => {
  beforeEach(() => {
    resetBloodVisualCapabilityCache();
  });
  afterEach(() => {
    resetBloodVisualCapabilityCache();
    vi.restoreAllMocks();
  });

  it('renders BloodDiffViewer across blood-pure-lcs-diff lines format and local fallback', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.includes('/api/capabilities')) {
        return Promise.resolve(new Response(JSON.stringify({ ok: true, blood_visual: true }), { status: 200 }));
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            ok: true,
            engine: 'blood-pure-lcs-diff',
            inserted: 1,
            deleted: 1,
            equal: 1,
            lines: [
              { kind: 'equal', text: 'same' },
              { kind: 'delete', text: 'old' },
              { kind: 'insert', text: 'new' },
            ],
          }),
          { status: 200 },
        ),
      );
    });

    const screen = await render(<BloodDiffViewer baselineText={'same\nold'} candidateText={'same\nnew'} />);
    await expect.element(screen.getByTestId('blood-diff-viewer')).toBeVisible();
    await expect.element(screen.getByText('blood-pure-lcs-diff')).toBeVisible();

    vi.restoreAllMocks();
    resetBloodVisualCapabilityCache();
    vi.spyOn(globalThis, 'fetch').mockImplementation(() =>
      Promise.resolve(new Response(JSON.stringify({ ok: true, blood_visual: false }), { status: 200 })),
    );
    const s2 = await render(<BloodDiffViewer baselineText={'a\nb'} candidateText={'a\nc'} />);
    await expect.element(s2.getByText('local-fallback')).toBeVisible();
  });

  it('renders BloodLuaNotebook presets, Lua + TeX evaluation, and error handling', async () => {
    let luaCalls = 0;
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.includes('/api/capabilities')) {
        return Promise.resolve(new Response(JSON.stringify({ ok: true, blood_visual: true }), { status: 200 }));
      }
      if (url.includes('/api/lua/eval')) {
        luaCalls += 1;
        if (luaCalls === 1) {
          return Promise.resolve(
            new Response(
              JSON.stringify({
                ok: true,
                engine: 'blood-pkg-lua-sandbox',
                result: '20.307',
                is_number: true,
                number_value: 20.307,
                steps_budget: 50000,
                memory_cap_bytes: 262144,
              }),
              { status: 200 },
            ),
          );
        }
        return Promise.resolve(new Response('refused', { status: 422 }));
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            ok: true,
            engine: 'blood-pkg-math-tex',
            width: 120,
            height: 24,
            depth: 4,
            item_count: 5,
            svg: '<svg data-testid="tex-svg"><text>E</text></svg>',
          }),
          { status: 200 },
        ),
      );
    });

    const screen = await render(<BloodLuaNotebook fciHa={-1.137306} rhfHa={-1.116999} />);
    await expect.element(screen.getByTestId('blood-lua-notebook')).toBeVisible();
    await screen.getByRole('button', { name: /BB-\[\[72,12,6\]\]/i }).click();
    await screen.getByRole('button', { name: /Run Blood Lua/i }).click();
    await expect.element(screen.getByText(/Result: 20\.307/)).toBeVisible();
    await expect.element(screen.getByTestId('blood-tex-svg-output')).toBeVisible();

    await screen.getByRole('button', { name: /Run Blood Lua/i }).click();
    await expect.element(screen.getByText(/HTTP 422/i)).toBeVisible();
  });

  it('returns null for BloodNativePanel when blood_visual capability is absent', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(() =>
      Promise.resolve(new Response(JSON.stringify({ ok: true, blood_visual: false }), { status: 200 })),
    );
    const screen = await render(<BloodNativePanel height={200} />);
    await expect.poll(() => screen.container.innerHTML).toBe('');
  });

  it('surfaces fail-closed error state and dispatches Z-scale callbacks in BloodNativePanel', async () => {
    const onScaleSelect = vi.fn();
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.includes('/api/capabilities')) {
        return Promise.resolve(new Response(JSON.stringify({ ok: true, blood_visual: true }), { status: 200 }));
      }
      return Promise.resolve(new Response('missing', { status: 503 }));
    });
    const screen = await render(<BloodNativePanel height={240} onScaleSelect={onScaleSelect} />);
    await expect.element(screen.getByTestId('blood-ui-web-native-hud')).toBeVisible();
    await expect.element(screen.getByText(/Native Wasm HUD unavailable/i)).toBeVisible();
    await screen.getByRole('button', { name: 'Z3' }).click();
    expect(onScaleSelect).toHaveBeenCalledWith(2);
  });

  it('mounts persistent Machado CVD SVG filter defs on data-cvd-preview toggle', async () => {
    const { ensureCvdFilterSvg } = await import('@/lib/appearance');
    document.getElementById('kubona-cvd-filters')?.remove();
    document.documentElement.setAttribute('data-cvd-preview', 'deuteranopia');
    ensureCvdFilterSvg(document);
    const svg = document.getElementById('kubona-cvd-filters');
    expect(svg).toBeTruthy();
    expect(document.getElementById('kubona-cvd-protanopia')).toBeTruthy();
    expect(document.getElementById('kubona-cvd-deuteranopia')).toBeTruthy();
    expect(document.getElementById('kubona-cvd-tritanopia')).toBeTruthy();
    document.documentElement.removeAttribute('data-cvd-preview');
  });

  it('exercises Co-Optical Agent Presence, Lasso, Agent WGSL, SIMD Swipe-Curtain/Heatmap, Carry AI, and Tape', async () => {
    const onSwitchShader = vi.fn();
    const onStatus = vi.fn();
    const pngBlob = new Uint8Array([0x89, 0x50, 0x4e, 0x47]);
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.includes('/api/visual/agent-shader')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              ok: true,
              shader_id: 'agent:diagnostic_curvature',
              wgsl_bytes: 412,
              evidence_id: 'ev_diag1',
              png_sha256: 'deadbeef1234',
              preview_png_b64: 'AA==',
            }),
            { status: 200 },
          ),
        );
      }
      if (url.includes('/api/visual/diff')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              ok: true,
              engine: 'blood-simd-image-diff',
              width: 64,
              height: 48,
              exact: 2000,
              within_tolerance: 500,
              mismatched: 572,
              max_delta: 210,
              passed: false,
              heatmap_png_b64: 'AA==',
            }),
            { status: 200 },
          ),
        );
      }
      if (url.includes('/api/visual/render')) {
        return Promise.resolve(new Response(pngBlob, { status: 200, headers: { 'content-type': 'image/png' } }));
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            ok: true,
            evidence_id: 'ev_sc2',
            scene: {
              session_id: 's',
              revision: 2,
              active_shader: 'orbital_density',
              molecule: 'H2',
              bond_distance: 0.735,
              antibonding_mix: 0.1,
              kappa: 0.2,
              focused_residues: [],
              wire_cut_qubits: [],
            },
          }),
          { status: 200 },
        ),
      );
    });

    const screen = await render(
      <ChromosphereAgentOverlay
        activeShader="orbital_density"
        evidenceId="ev_test"
        onSwitchShader={onSwitchShader}
        onStatus={onStatus}
      />,
    );

    await expect.element(screen.getByTestId('agent-cursor-chemist')).toBeVisible();
    await screen.getByRole('button', { name: 'Lasers On' }).click();
    await screen.getByRole('button', { name: 'Lasers Off' }).click();

    await screen.getByTestId('co-optical-agent-shader-btn').click();
    await expect.poll(() => onSwitchShader.mock.calls[0]?.[0]).toBe('agent:diagnostic_curvature');

    await screen.getByTestId('co-optical-ghost-diff-btn').click();
    await expect.element(screen.getByTestId('co-optical-swipe-curtain')).toBeVisible();
    await screen.getByRole('button', { name: 'Show SIMD Heatmap' }).click();
    await expect.element(screen.getByRole('button', { name: 'Showing SIMD Heatmap' })).toBeVisible();
    await screen.getByRole('button', { name: 'Dismiss' }).click();

    await screen.getByTestId('co-optical-carry-toggle').click();
    await screen.getByRole('button', { name: /Steer Agents/i }).click();
    await expect.element(screen.getByTestId('co-optical-agent-status')).toBeVisible();

    await screen.getByRole('button', { name: /Tape \(3\)/i }).click();
    await expect.element(screen.getByTestId('co-optical-flight-tape')).toBeVisible();

    await screen.getByTestId('co-optical-lasso-toggle').click();
    await expect.element(screen.getByRole('button', { name: /Lasso Active/i })).toBeVisible();

    await screen.getByRole('button', { name: 'Collapse Carry AI composer' }).click();
  });

  it('exercises BloodShaderViewport 5-scale zoom, Loupe, Vernier, Refraction, 16-bit/FLAC/Cinema exports', async () => {
    const pngBytes = new Uint8Array([0x89, 0x50, 0x4e, 0x47]);
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.includes('/api/capabilities')) {
        return Promise.resolve(new Response(JSON.stringify({ ok: true, blood_visual: true }), { status: 200 }));
      }
      if (url.includes('target=controls')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              v: 1,
              shader: 'orbital_density',
              name: 'Orbital',
              about: 'Orbital',
              animated: true,
              size: 16,
              params: [{ key: 'bond_distance', type: 'f32', offset: 0, control: 'slider', min: 0.4, max: 2.4, default: 0.735 }],
            }),
            { status: 200 },
          ),
        );
      }
      if (url.includes('/api/visual/shaders/')) {
        return Promise.resolve(new Response('fn shade(uv: vec2f, px: vec2f) -> vec4f { return vec4f(1.0); }', { status: 200 }));
      }
      if (url.includes('/api/visual/telemetry')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              ok: true,
              chemistry: { has_anchor: true, molecule: 'H2', bond_distance: 0.735, fci_exact_energy: -1.1373, rhf_energy: -1.1167 },
              heron: { device: 'ibm_marrakesh', two_qubit_error: 0.0028, ecr_scale: 0.28, t1_us: 280.5, t2_us: 210.2, source: 'fidelity-devices.json' },
              bb72: { n: 72, k: 12, hx_rows: 36, hz_rows: 36, symplectic_orthogonal_mod2: true, qec_runs: 2, min_ler: 0.0024 },
              bioalign: { max_tm_score: 0.812 },
              lut_presets: ['aces_obsidian', 'cividis_colorblind', 'nature_print', 'plasma_thermal'],
            }),
            { status: 200 },
          ),
        );
      }
      if (url.includes('/api/visual/timeline/eval')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({ ok: true, engine: 'blood-pkg-timeline', frame_ix: 4, total_frames: 12, fps: 24, speed: 1, time_ns: 166666666, time_s: 0.167, param_value: 0.91 }),
            { status: 200 },
          ),
        );
      }
      if (url.includes('/api/math/tex')) {
        return Promise.resolve(
          new Response(JSON.stringify({ ok: true, engine: 'blood-pkg-math-tex', width: 100, height: 18, depth: 3, item_count: 4, svg: '<svg><text>E</text></svg>' }), { status: 200 }),
        );
      }
      if (url.includes('/api/graph/dag')) {
        return Promise.resolve(
          new Response(JSON.stringify({ ok: true, engine: 'blood-pkg-graph-mermaid', is_acyclic: true, scc_count: 3, shortest_path: ['ledger', 'vqe', 'fci'], nodes: [] }), { status: 200 }),
        );
      }
      if (url.includes('/api/visual/scene')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              ok: true,
              evidence_id: 'ev_sc',
              scene: {
                session_id: 's',
                revision: 3,
                active_shader: 'orbital_density',
                molecule: 'H2',
                bond_distance: 0.735,
                antibonding_mix: 0.1,
                kappa: 0.2,
                focused_residues: [45],
                wire_cut_qubits: [],
              },
            }),
            { status: 200 },
          ),
        );
      }
      return Promise.resolve(
        new Response(pngBytes, {
          status: 200,
          headers: {
            'content-type': 'image/png',
            'x-kubona-evidence-id': 'ev_vp1',
            'x-kubona-png-sha256': 'abcd1234',
            'x-kubona-payload-sha256': 'ef567890',
            'x-kubona-frames': '6',
            'x-kubona-audio-lufs': '-16.0',
          },
        }),
      );
    });

    const screen = await render(<BloodShaderViewport defaultShader="orbital_density" compact={false} />);
    await expect.element(screen.getByTestId('blood-shader-viewport')).toBeVisible();
    await screen.getByTestId('chromosphere-loupe-toggle').click();
    await expect.element(screen.getByTestId('chromosphere-provenance-loupe')).toBeVisible();
    await screen.getByTestId('chromosphere-tools-drawer-toggle').click();
    await expect.element(screen.getByTestId('chromosphere-tools-drawer')).toBeVisible();
    await screen.getByRole('button', { name: /Vernier/i }).click();
    await expect.element(screen.getByTestId('chromosphere-vernier-inspector')).toBeVisible();
    await screen.getByRole('button', { name: 'Cycle Refraction' }).click();
    await screen.getByRole('button', { name: '3 · Hardware' }).click();
    await screen.getByRole('button', { name: 'Capture Proof' }).click();
    await screen.getByRole('button', { name: '16-bit PNG' }).click();
    await screen.getByRole('button', { name: '16-bit TIFF' }).click();
    await screen.getByRole('button', { name: 'FLAC Audio' }).click();
    await screen.getByRole('button', { name: '4D GIF' }).click();
    await screen.getByRole('button', { name: 'Lossless FFV1' }).click();
    await screen.getByRole('button', { name: '4D Documentary' }).click();
    await screen.getByRole('button', { name: 'Play 4D' }).click();
    await screen.getByRole('button', { name: 'Pause 4D' }).click();
    await expect.element(screen.getByTestId('chromosphere-chrono-scrubber')).toBeVisible();
    await screen.getByRole('button', { name: 'Render Chart PNG' }).click();
    await screen.getByLabelText('Scientific Color LUT').selectOptions('cividis_colorblind');
    await screen.getByLabelText('Scientific Color LUT').selectOptions('nature_print');
    await screen.getByLabelText('Scientific Color LUT').selectOptions('plasma_thermal');
    await screen.getByLabelText('Scientific Color LUT').selectOptions('aces_obsidian');

    // Switch through Quantum, BB-72, Epistemic & BioAlign shaders to exercise live telemetry HUD & sliders
    await screen.getByRole('button', { name: '2 · Quantum' }).click();
    await screen.getByLabelText('Blood WGSL Optical Instrument').selectOptions('bb72_tanner_lattice');
    await screen.getByRole('button', { name: '5 · Epistemic' }).click();
    await screen.getByLabelText('Blood WGSL Optical Instrument').selectOptions('bioalign_contact');
    await screen.getByLabelText('Blood WGSL Optical Instrument').selectOptions('orbital_density');
    await screen.getByLabelText('Molecular Species').selectOptions('2');
  });

  it('returns null for BloodShaderViewport when blood_visual is unavailable', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(() =>
      Promise.resolve(new Response(JSON.stringify({ ok: true, blood_visual: false }), { status: 200 })),
    );
    const screen = await render(<BloodShaderViewport defaultShader="orbital_density" compact />);
    await expect.poll(() => screen.container.innerHTML).toBe('');
  });

  it('exercises StatusStrip Blood Audio SFX toggle and AppearanceSettings CVD + Blood WCAG audit', async () => {
    const { StatusStrip } = await import('@/components/shell/StatusStrip');
    const { AppearanceSettings } = await import('@/components/surfaces/AppearanceSettings');
    const { CommandPalette } = await import('@/components/CommandPalette');
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.includes('/api/capabilities')) {
        return Promise.resolve(new Response(JSON.stringify({ ok: true, blood_visual: true }), { status: 200 }));
      }
      if (url.includes('/api/visual/contrast-check')) {
        return Promise.resolve(
          new Response(JSON.stringify({ ok: true, ratio: 18.4, aa_normal: true, aa_large: true, aaa_normal: true }), { status: 200 }),
        );
      }
      if (url.includes('/api/search/fuzzy')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              ok: true,
              engine: 'blood-pkg-fuzzy',
              query: 'qec',
              results: [{ index: 0, score: 120, text: 'Active Research Arena', positions: [0, 1, 2] }],
            }),
            { status: 200 },
          ),
        );
      }
      if (url.includes('/api/search/trie-humanize')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              ok: true,
              engine: 'blood-pkg-trie',
              trie_entries: 7,
              longest_prefix_match: 'qec',
              events_compact: '3',
              events_grouped: '3',
              shots_compact: '2.0K',
              min_ler_human: '0.24%',
            }),
            { status: 200 },
          ),
        );
      }
      if (url.includes('/api/math/tex')) {
        return Promise.resolve(
          new Response(JSON.stringify({ ok: true, engine: 'blood-pkg-math-tex', width: 90, height: 18, depth: 3, item_count: 3, svg: '<svg><text>LER</text></svg>' }), { status: 200 }),
        );
      }
      if (url.includes('/api/visual/audio-sfx')) {
        return Promise.resolve(new Response(new Uint8Array([0x52, 0x49, 0x46, 0x46]), { status: 200 }));
      }
      return Promise.resolve(new Response(JSON.stringify({ ok: true }), { status: 200 }));
    });

    const st = await render(<StatusStrip loops={[]} streamLive />);
    await expect.element(st.getByTestId('chromosphere-kernel-badge')).toBeVisible();
    await st.getByTestId('status-strip-audio-toggle').click();
    await st.getByTestId('status-strip-audio-toggle').click();

    const ap = await render(<AppearanceSettings />);
    await expect.element(ap.getByTestId('blood-wcag-contrast-audit')).toBeVisible();
    await ap.getByTestId('cvd-preview-protanopia').click();
    await ap.getByTestId('cvd-preview-none').click();

    const onSelect = vi.fn();
    const onClose = vi.fn();
    const cp = await render(
      <CommandPalette
        isOpen
        onClose={onClose}
        onSelectSurface={onSelect}
        onNewCampaign={vi.fn()}
        onEmergencyAbort={vi.fn()}
        onOpenAbout={vi.fn()}
      />,
    );
    await cp.getByLabelText('Search surfaces and actions').fill('qec');
    await expect.element(cp.getByTestId('command-palette-inline-preview')).toBeVisible();
    await expect.element(cp.getByText(/blood-pkg-fuzzy/i).first()).toBeVisible();
  });
});
