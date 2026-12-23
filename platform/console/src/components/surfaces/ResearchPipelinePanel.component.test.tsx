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
    const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input)).pathname;
      const method = (init?.method ?? 'GET').toUpperCase();
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ method, path, body });
      if (method === 'POST' && path === '/api/sessions/s1/manuscripts') {
        return { ok: true, status: 201, json: async () => ({
          manuscript: { id: 'ms_plan_1', session_id: 's1', title: 'Run VQE', state: 'draft', content_hash: 'hash', sections: [], citations: [], artifacts: [] },
          reviews: [], annotations: [], open_annotations: 0,
        }) };
      }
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
    await screen.getByRole('button', { name: /Plans \(1\)/ }).click();
    await expect.poll(() => Array.from(screen.container.querySelectorAll('button')).some((b) => /Draft manuscript from plan/.test(b.textContent ?? ''))).toBe(true);
    const draft = Array.from(screen.container.querySelectorAll('button')).find((b) => /Draft manuscript from plan/.test(b.textContent ?? '')) as HTMLButtonElement;
    await draft.click();
    await expect.poll(() => calls.some((c) => c.method === 'POST' && c.path === '/api/sessions/s1/manuscripts'), { timeout: 5000 }).toBe(true);
    const create = calls.find((c) => c.method === 'POST' && c.path === '/api/sessions/s1/manuscripts');
    expect(create?.body?.evidence_refs).toEqual(['plan:plan-abc12345']);
    expect(create?.body?.review_track).toBe('empirical_simulation');
    expect(create?.body?.title).toBe('Run VQE');
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Created manuscript draft ms_plan_1');
  });
});
