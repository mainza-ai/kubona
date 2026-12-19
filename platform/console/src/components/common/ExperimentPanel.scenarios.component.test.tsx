import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { ExperimentPanel } from './ExperimentPanel';

function ok(payload: unknown) {
  return { ok: true, status: 200, json: async () => payload };
}

const KINDS = [
  'vqe',
  'geometry_optimization',
  'vqe_repeats',
  'pes',
  'qaoa',
  'lattice_dynamics',
  'excited_state',
  'reaction',
  'spin_chain',
  'thermodynamic_limit',
  'conjecture',
  'qec_code_eval',
  'qec_distance',
  'qec_memory_sim',
  'qec_campaign_b',
  'qec_campaign_a',
  'qec_magic_state_search',
  'bio_align',
];

const RESULT_BY_KIND: Record<string, Record<string, unknown>> = {
  vqe: { energy: -1.137, fci_exact_energy: -1.13727, delta_mha: 0.27, backend: 'aer' },
  geometry_optimization: { energy: -1.137, fci_exact_energy: -1.13727, optimized_bond_distance: 0.7414, claimable: true },
  vqe_repeats: { energy: -1.137, repeats: 3, between_run_standard_error: 0.002, claimable: true },
  pes: { points: [{ bond_distance: 0.5, energy: -1 }, { bond_distance: 0.7414, energy: -1.137 }] },
  qaoa: { energy: 5.5, optimal_cut: 6, approximation_ratio: 0.9167 },
  lattice_dynamics: { rows: 2, cols: 2, times: [{ total_magnetization: 0.1 }] },
  excited_state: { ground_energy: -1.137, excited_energy: -0.9, gap: 0.2, gap_exact: 0.21, claimable: true },
  reaction: { reaction_energy: 0.1, reaction_energy_exact: 0.11, uncertainty: 0.002, claimable: true },
  spin_chain: { model: 'tfim', n_sites: 4, energy: -1, energy_exact: -1.1, uncertainty: 0.01, claimable: true },
  thermodynamic_limit: { finite_size: [2, 4], thermodynamic_limit: { energy_per_site: -0.44 } },
  conjecture: { candidate_count: 2, candidates: [{ law: 'x^n+y^n' }], novelty_status: 'novel' },
  qec_code_eval: { code_name: 'steane_7_1_3', n: 7, k: 1, d: 3, d_kind: 'proved', fom: 1.29 },
  qec_distance: { code_name: 'steane_7_1_3', n: 7, k: 1, d: 3, d_kind: 'proved' },
  qec_memory_sim: { code_name: 'surface_d3', ler: 0.0166, ci_low: 0.0134, ci_high: 0.0205, d_circ: 3, decoder: 'pymatching' },
  qec_campaign_b: { best_code_name: 'bb18', n: 18, k: 4, d: 3, best_ler: 0.05 },
  qec_campaign_a: { best_code_name: 'bb18', n: 18, k: 4, d: 3, best_fom: 2, promoted: true },
  qec_magic_state_search: { code_name: 'rm15', n: 15, k: 1, d: 3, gamma: 2.4, verified: true },
  bio_align: { mode: 'align', claimable: false, experimental_validation: 'not_assessed', evidence_class: 'computational_structure_alignment', best: { target_id: 'target', tm_score: 0.91, rmsd: 0.5, aligned_residues: 12, sequence_identity: 1, coverage: 1 }, hits: [{ target_id: 'target', tm_score: 0.91, rmsd: 0.5, aligned_residues: 12 }] },
};

function installFetch() {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const parsed = new URL(String(url));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: parsed.pathname, body });
    if (method === 'POST' && parsed.pathname === '/api/experiments') {
      const spec = (body?.spec ?? {}) as Record<string, unknown>;
      const kind = String(spec.kind);
      return ok({ job: { id: `job-${kind}`, session_id: 's1', status: 'completed', job_type: kind, params_json: spec, result_json: RESULT_BY_KIND[kind] ?? {}, created_at: '', completed_at: '' } });
    }
    if (method === 'GET' && parsed.pathname === '/api/jobs') return ok({ jobs: [] });
    if (method === 'GET' && parsed.pathname.startsWith('/api/jobs/')) {
      return ok({ job: { id: 'job-1', session_id: 's1', status: 'completed', job_type: 'vqe', params_json: {}, result_json: RESULT_BY_KIND.vqe, created_at: '' } });
    }
    return { ok: false, status: 404, json: async () => ({}), text: async () => 'not found' };
  });
  return calls;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('ExperimentPanel kind sweep', () => {
  it('builds and submits a spec for every experiment kind', async () => {
    const calls = installFetch();
    const screen = await render(<ExperimentPanel sessionId="s1" tenantId="default" />);
    await expect.poll(() => screen.container.querySelector('[aria-label="Experiment kind"]')).toBeTruthy();
    for (const kind of KINDS) {
      await screen.getByLabelText('Experiment kind').selectOptions(kind);
      await new Promise((resolve) => setTimeout(resolve, 10));
      const run = Array.from(screen.container.querySelectorAll('button')).find((b) => (b.textContent ?? '').includes('Run experiment')) as HTMLButtonElement;
      expect(run, kind).toBeTruthy();
      await userEvent.click(run);
      await new Promise((resolve) => setTimeout(resolve, 40));
    }
    const posted = calls.filter((c) => c.method === 'POST' && c.path === '/api/experiments');
    expect(posted.length).toBe(KINDS.length);
    expect(posted.map((c) => (c.body?.spec as Record<string, unknown>).kind)).toEqual(KINDS);
  }, 60000);

});
