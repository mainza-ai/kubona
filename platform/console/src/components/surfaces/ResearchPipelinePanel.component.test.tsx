import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { ResearchPipelinePanel } from './ResearchPipelinePanel';

afterEach(() => vi.unstubAllGlobals());

describe('ResearchPipelinePanel in a real browser (H-03)', () => {
  it('renders the five pipeline tabs and refuses a ghost session read', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 404, json: async () => ({ message: 'ghost session' }), text: async () => 'ghost session',
    }));
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Research Pipeline');
    for (const tab of ['Hypotheses (0)', 'Plans (0)', 'Research Graph', 'Lab Knowledge (0)', 'QEC Claims (0)']) {
      expect(screen.getByRole('button', { name: tab })).toBeTruthy();
    }
    expect(screen.container.textContent ?? '').not.toContain('undefined');
  });

  it('links a shortlisted hypothesis to its registered/completed plan and job result', async () => {
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      const path = new URL(String(input)).pathname;
      if (path.endsWith('/hypotheses')) return { ok: true, status: 200, json: async () => ({ hypotheses: [{
        id: 'hyp-1', statement: 'Givens lowers H2 error', falsifier: 'Measured |Delta| > 1.6 mHa', score: 0.9, status: 'shortlisted',
      }] }) };
      if (path.endsWith('/plans')) return { ok: true, status: 200, json: async () => ({ plans: [{
        id: 'plan-abc12345', hypothesis_id: 'hyp-1', statement: 'Run VQE', method: 'vqe', observable: 'energy',
        acceptance_metric: 'fci_exact_energy', tolerance: 0.01, stop_rule: 'one run', budget_usd: 0.1,
        status: 'completed', job_id: 'job-1234567890abcdef', result: '{"success":true}',
      }] }) };
      if (path.endsWith('/research-graph')) return { ok: true, status: 200, json: async () => ({ session_id: 's1', nodes: [], edges: [] }) };
      if (path.endsWith('/lab-knowledge')) return { ok: true, status: 200, json: async () => ({ tenant_id: 'default', entries: [] }) };
      return { ok: true, status: 200, json: async () => ({ jobs: [] }) };
    });
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('plan plan-abc12345 · completed');
    const link = screen.container.querySelector('[data-testid="hypothesis-plan-link"]') as HTMLElement | null;
    expect(link?.textContent).toContain('job job-12345678');
    expect(link?.textContent).toContain('result recorded');
  });
});
