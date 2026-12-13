import { describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { DiscoveryRigorPanel } from './DiscoveryRigorPanel';

describe('DiscoveryRigorPanel in a real browser', () => {
  it('loads P2 alpha-wealth and P3 frontier, and executes EIG rival selection', async () => {
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const parsed = new URL(String(url));
      const method = (init?.method ?? 'GET').toUpperCase();
      if (method === 'GET' && parsed.pathname.endsWith('/stats/alpha-wealth')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            ok: true,
            alpha_wealth: { session_id: 's1', alpha_initial: 0.05, wealth_remaining: 0.05, tests_count: 0, rejections_count: 0 },
          }),
        };
      }
      if (method === 'GET' && parsed.pathname.endsWith('/preregistrations')) {
        return { ok: true, status: 200, json: async () => ({ ok: true, preregistrations: [] }) };
      }
      if (method === 'GET' && parsed.pathname.endsWith('/discovery-loop/frontier')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            ok: true,
            frontier: {
              frontier: [{ run_id: 'qec_1', code_canonical_hash: 'h1', code_family: 'bb', n: 72, k: 12, d_proved: 6, fom: 6, logical_error_rate: 0.01, ci_high: 0.02, noise_model: 'si1000', decoder: 'bposd' }],
              admitted_count: 1,
              unproved_distance_count: 2,
              rejected_untrusted_count: 0,
              dominated_count: 0,
            },
          }),
        };
      }
      if (method === 'GET' && parsed.pathname === '/api/qec/runs') {
        return { ok: true, status: 200, json: async () => ({ runs: [
          { run_id: 'qec_1', code_family: 'bb', n: 72, k: 12, d_proved: 6, noise_model: 'si1000', decoder: 'bposd', p_physical: 0.003, shots: 2000, logical_error_rate: 0.01, ci_high: 0.02 },
        ] }) };
      }
      if (method === 'POST' && parsed.pathname.endsWith('/discovery-loop/eig')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            ok: true,
            selected: {
              experiment_id: 'exp_si1000_matched_2000',
              description: 'Matched SI1000 comparison',
              rival_a: 'H_bb',
              rival_b: 'H_surface',
              expected_bits: 0.61,
              adjusted_bits: 0.61,
              estimated_usd: 0,
              eig_per_usd: 61,
              simulator_trust_factor: 1,
            },
          }),
        };
      }
      return { ok: false, status: 404, json: async () => ({ error: 'not found' }) };
    });

    const screen = await render(<DiscoveryRigorPanel sessionId="s1" />);
    await expect.element(screen.getByText(/admitted 1/)).toBeVisible();
    await expect.element(screen.getByText(/unproved distance: 2/)).toBeVisible();

    await userEvent.click(screen.getByRole('button', { name: 'Run EIG Rival Selection' }));
    await expect.element(screen.getByTestId('rigor-eig-result')).toBeVisible();
    expect(screen.getByTestId('rigor-eig-result').element().textContent).toContain('H_bb vs H_surface');
  });
});
