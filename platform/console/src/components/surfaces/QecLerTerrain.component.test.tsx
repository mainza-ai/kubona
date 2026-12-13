import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { QecLerTerrain } from './QecLerTerrain';

const runs = [
  { run_id: 'r1', code_family: 'surface', n: 9, k: 1, d_proved: 3, noise_model: 'si1000', decoder: 'bplsd', p_physical: 0.003, rounds: 3, basis: 'z', seeds: [1], shots: 2000, errors: 20, logical_error_rate: 0.01, ci_low: 0.006, ci_high: 0.016, ci_level: 0.95, execution_status: 'completed', measurement_status: 'valid', scientific_outcome: 'supports', experiment_key: 'k1' },
  { run_id: 'r2', code_family: 'surface', n: 25, k: 1, d_proved: 5, noise_model: 'si1000', decoder: 'bplsd', p_physical: 0.005, rounds: 5, basis: 'z', seeds: [1], shots: 2000, errors: 4, logical_error_rate: 0.002, ci_low: 0.001, ci_high: 0.004, ci_level: 0.95, execution_status: 'completed', measurement_status: 'valid', scientific_outcome: 'supports', experiment_key: 'k2' },
];

function stub(body: unknown) {
  vi.stubGlobal('fetch', vi.fn(async () => ({
    ok: true, status: 200, json: async () => body,
    text: async () => JSON.stringify(body), headers: new Headers({ 'Content-Type': 'application/json' }),
  })));
}

afterEach(() => vi.unstubAllGlobals());

describe('QecLerTerrain (F-16)', () => {
  it('renders a measured LER terrain and never invents a point', async () => {
    stub({ runs });
    const screen = await render(<QecLerTerrain sessionId="s1" target="surface code" />);
    await expect.poll(() => screen.container.querySelector('[data-testid="qec-ler-terrain"]')).toBeTruthy();
    const text = screen.container.textContent ?? '';
    expect(text).toContain('2 settled runs');
    expect(text).toContain('surface');
    expect(text).toContain('0.0100');
    expect(text).toContain('non-chemistry 3D mode');
  });

  it('shows the honest empty state when no runs are measured', async () => {
    stub({ runs: [] });
    const screen = await render(<QecLerTerrain sessionId="s1" target="surface code" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('No measured QEC runs');
  });
});
