import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { QecDiscoveryStudio } from './QecDiscoveryStudio';
import type { Job } from '@/types';

function makeJob(id: string, jobType: string, result: Record<string, unknown>): Job {
  return {
    id,
    session_id: 'sess-qec',
    status: 'completed',
    job_type: jobType,
    params_json: {},
    result_json: result,
    created_at: '2026-11-24T00:00:00Z',
    completed_at: '2026-11-24T00:00:05Z',
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('QecDiscoveryStudio in a real browser', () => {
  it('renders KPI strip, SVG Frontier Plot, responsive table, and full-group MILP certificate inspector', async () => {
    const jobs: Job[] = [
      makeJob('job-bb72', 'qec_code_eval', {
        code_name: 'bravyi2024_bb_72_12_6',
        n: 72,
        k: 12,
        d: 6,
        d_kind: 'proved',
        fom: 6.0,
        decomposable: false,
        catalog_known: true,
        catalog_match: 'bravyi2024_bb_72_12_6',
        certificate: {
          proof_scope: 'full_logical_group',
          logical_group_size: 4095,
          witness_x_support: [0, 3, 7, 11, 14, 19],
          witness_z_support: [1, 4, 8, 12, 15, 20],
          witness_sha256: 'deadbeef1234567890abcdef',
        },
      }),
      makeJob('job-heron-d3', 'qec_memory_sim', {
        code_name: 'surface_d3',
        ler: 0.0166,
        ci_low: 0.0134,
        ci_high: 0.0205,
        d_circ: 3,
        decoder: 'pymatching',
        decoder_latency_us: 14.2,
        noise: {
          name: 'heron_cal_ibm_kingston_cal_8f65e57d6f49',
          calibration_snapshot_id: 'cal_8f65e57d6f49',
          p_2q: 0.0018203,
          p_meas: 0.011475,
          is_held_out: true,
        },
      }),
    ];

    const screen = await render(
      <QecDiscoveryStudio sessionId="sess-qec" jobs={jobs} onRefresh={async () => {}} />,
    );

    const text = screen.container.textContent ?? '';
    expect(text).toContain('Authoritative qec_runs');
    expect(text).toContain('Best Frontier FOM');
    expect(text).toContain('Lowest Measured LER');
    expect(text).toContain('6.00');
    expect(text).toContain('0.0166');
    expect(text).toContain('cal_8f65e57d6f49');
    expect(text).toContain('PROVED');
    expect(text).toContain('full_logical_group');
    expect(text).toContain('deadbeef12');

    // Switch SVG Frontier Plot to Noise Space tab and verify accessible aria-selected transition
    const noiseTab = screen.getByRole('tab', { name: /Noise Space/ });
    await noiseTab.click();
    expect(noiseTab.element().getAttribute('aria-selected')).toBe('true');
    expect(screen.container.textContent ?? '').toContain('LER with Wilson CI');
  });

  it('disables Heron-r2 without a live calibration snapshot and dispatches SI1000 Surface d=3 via /api/experiments', async () => {
    const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const parsed = new URL(String(url));
      const method = (init?.method ?? 'GET').toUpperCase();
      calls.push({
        method,
        path: parsed.pathname,
        body: init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined,
      });
      if (method === 'POST' && parsed.pathname === '/api/experiments') {
        return { ok: true, status: 200, json: async () => ({ job: makeJob('job-live-si1000', 'qec_memory_sim', { ler: 0.015 }) }) };
      }
      if (method === 'GET' && parsed.pathname.startsWith('/api/jobs/')) {
        return { ok: true, status: 200, json: async () => ({ job: makeJob('job-live-si1000', 'qec_memory_sim', { ler: 0.015 }) }) };
      }
      return { ok: false, status: 404, json: async () => ({ error: 'not found' }) };
    });

    const onRefresh = vi.fn(async () => {});
    const screen = await render(
      <QecDiscoveryStudio sessionId="sess-qec" jobs={[]} onRefresh={onRefresh} />,
    );

    // GA-01: Heron-r2 preset must be disabled when no live calibration snapshot exists.
    await expect.element(screen.getByRole('button', { name: /Heron-r2 Surface d=3/ })).toBeDisabled();

    await screen.getByRole('button', { name: /SI1000 Surface d=3/ }).click();
    await expect.poll(() => onRefresh.mock.calls.length, { timeout: 10000 }).toBe(1);
    const post = calls.find((c) => c.method === 'POST' && c.path === '/api/experiments');
    expect(post).toBeTruthy();
    const spec = (post?.body as { spec?: Record<string, unknown> })?.spec;
    expect(spec?.kind).toBe('qec_memory_sim');
    expect(spec?.noise_model).toBe('si1000');
    // P5.0: never fabricate a hard-coded calibration_snapshot_id when no live snapshot exists.
    expect(spec?.calibration_snapshot_id).toBeUndefined();
    expect(screen.container.textContent ?? '').not.toContain('cal_8f65e57d6f49');
  });

  it('runs zero-spend ISA preflight, prepares binding, and launches QEC hardware in Pre-Flight tab', async () => {
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const parsed = new URL(String(url));
      const method = (init?.method ?? 'GET').toUpperCase();
      if (method === 'POST' && parsed.pathname === '/api/experiments/hardware/preflight') {
        return { ok: true, status: 200, json: async () => ({ success: true, backend: 'ibm_fez', isa_two_qubit_gates: 6, isa_depth: 14, estimated_seconds: 1.2 }) };
      }
      if (method === 'POST' && parsed.pathname === '/api/experiments/qec/hardware/prepare') {
        return { ok: true, status: 200, json: async () => ({ binding: 'qec-bind-999999999999999999999', spec: { requested_backend: 'ibm_fez', shots: 1024 } }) };
      }
      if (method === 'POST' && parsed.pathname === '/api/mandates/verify') {
        return { ok: true, status: 200, json: async () => ({ valid: true, receipt: 'rcpt-qec-1' }) };
      }
      if (method === 'POST' && parsed.pathname === '/api/experiments/qec/hardware') {
        return { ok: true, status: 200, json: async () => ({ job: makeJob('job-qec-hw-1', 'qec_hardware', { hardware_job_id: 'ibm-qec-1' }) }) };
      }
      return { ok: false, status: 404, json: async () => ({ error: 'not found' }) };
    });

    const onRefresh = vi.fn(async () => {});
    const screen = await render(<QecDiscoveryStudio sessionId="sess-qec" jobs={[]} onRefresh={onRefresh} />);
    await screen.getByRole('tab', { name: /Pre-Flight/ }).click();
    await expect.poll(() => screen.container.textContent).toContain('Governed Heron QEC Hardware Launch');

    await screen.getByRole('button', { name: /ISA Preflight/ }).click();
    await expect.poll(() => screen.container.textContent).toContain('ISA 2Q gates 6');

    await screen.getByRole('button', { name: /Prepare QEC binding/ }).click();
    await expect.poll(() => screen.container.textContent).toContain('qec-bind-9999999999999');

    await screen.getByRole('button', { name: /Sign & Launch QEC Hardware/ }).click();
    await expect.poll(() => screen.container.textContent).toContain('qec_hardware job job-qec-');
    expect(onRefresh).toHaveBeenCalled();

    // Exercise input edits & refusal branch for preflight/prepare error handling
    const qecHwCard = screen.getByLabelText('Heron QEC hardware launch');
    await qecHwCard.getByLabelText('Code name').fill('rep_3_1_3');
    await qecHwCard.getByLabelText('Backend').fill('ibm_marrakesh');
    await qecHwCard.getByLabelText('n (physical)').fill('3');
    await qecHwCard.getByLabelText('k (logical)').fill('1');
    await qecHwCard.getByLabelText('d (distance)').fill('3');
    await qecHwCard.getByLabelText('Rounds').fill('3');
    await qecHwCard.getByLabelText('Shots').fill('512');
    await qecHwCard.getByLabelText('Max budget USD').fill('2.00');

    vi.stubGlobal('fetch', async () => ({ ok: false, status: 400, json: async () => ({ error: 'qec preflight refused' }) }));
    await screen.getByRole('button', { name: /ISA Preflight/ }).click();
    await expect.poll(() => screen.container.textContent).toContain('qec preflight refused');
    await screen.getByRole('button', { name: /Prepare QEC binding/ }).click();
    await expect.poll(() => screen.container.textContent).toContain('qec preflight refused');
  });

  it('exports QEC ledger tables as Parquet (PAR1) and Apache Arrow IPC and surfaces errors', async () => {
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:qec');
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    let parquetCalls = 0;
    let arrowCalls = 0;
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes('/api/analytics/parquet')) {
        parquetCalls += 1;
        if (parquetCalls === 1) {
          return new Response(new Uint8Array([0x50, 0x41, 0x52, 0x31]), { status: 200 });
        }
        return new Response('err', { status: 503 });
      }
      if (url.includes('/api/analytics/arrow')) {
        arrowCalls += 1;
        if (arrowCalls === 1) {
          return new Response(new Uint8Array([0x41, 0x52, 0x52, 0x4f, 0x57, 0x31]), { status: 200 });
        }
        return new Response('err', { status: 500 });
      }
      return new Response(JSON.stringify({ ok: true, runs: [], claims: [], disputes: [], entries: [] }), { status: 200 });
    });

    const screen = await render(<QecDiscoveryStudio sessionId="sess-qec" jobs={[]} />);
    await screen.getByRole('button', { name: /Export Parquet/ }).click();
    await screen.getByRole('button', { name: /Export Parquet/ }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('Parquet export refused (HTTP 503)');

    await screen.getByRole('button', { name: /Export Arrow IPC/ }).click();
    await screen.getByRole('button', { name: /Export Arrow IPC/ }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('Arrow IPC export refused (HTTP 500)');
  });
});
