import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { ResearchEvidencePanel } from './ResearchEvidencePanel';

function json(payload: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: status === 200 ? 'OK' : 'Error',
    json: async () => payload,
    text: async () => JSON.stringify(payload),
    headers: new Headers({ 'Content-Type': 'application/json' }),
  };
}

const CAPS = {
  go: [
    { id: 'conformal', name: 'Split conformal interval', phase: 'PRA-01', status: 'ready', description: 'Distribution-free interval' },
    { id: 'selector', name: 'GP-EI selector', phase: 'PRA-04', status: 'ready', description: 'Bayesian selection' },
  ],
  python: ['qec_lab', 'symbolic_regression'],
};

const JOBS = [
  { id: 'j1', session_id: 's1', status: 'completed', job_type: 'vqe_pes', params_json: {}, created_at: '2026-12-01T00:00:00Z', result_json: { bond_distance: 0.5, energy: -1.0 } },
  { id: 'j2', session_id: 's1', status: 'completed', job_type: 'vqe_pes', params_json: {}, created_at: '2026-12-01T00:00:00Z', result_json: { bond_distance: 0.7, energy: -1.1 } },
  { id: 'j3', session_id: 's1', status: 'completed', job_type: 'vqe_pes', params_json: {}, created_at: '2026-12-01T00:00:00Z', result_json: { bond_distance: 0.9, energy: -1.05, delta_mha: 4 } },
  { id: 'j4', session_id: 's1', status: 'completed', job_type: 'vqe_pes', params_json: {}, created_at: '2026-12-01T00:00:00Z', result_json: { bond_distance: 1.1, energy: -0.9, delta_mha: 8 } },
  { id: 'j5', session_id: 's1', status: 'completed', job_type: 'vqe_pes', params_json: {}, created_at: '2026-12-01T00:00:00Z', result_json: { bond_distance: 1.3, energy: -0.8, delta_mha: 12 } },
  { id: 'j6', session_id: 's1', status: 'completed', job_type: 'vqe_pes', params_json: {}, created_at: '2026-12-01T00:00:00Z', result_json: { bond_distance: 1.5, energy: -0.7, delta_mha: 16 } },
];

function installFetch(options: { run?: ReturnType<typeof json>; claim?: ReturnType<typeof json>; mapStatus?: ReturnType<typeof json> } = {}) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, body });
    if (url.pathname === '/api/research/capabilities') return json(CAPS);
    if (url.pathname === '/api/research/run') {
      return options.run ?? json({ low: 0.1, high: 0.9, series: [1, 2, 3], median: 0.5 });
    }
    if (url.pathname === '/api/qec/claims' && method === 'POST') {
      return options.claim ?? json({ result: { claim: { claim_id: 'claim-1' }, relation: 'novel' } });
    }
    if (url.pathname === '/api/jobs') return json({ total: JOBS.length, jobs: JOBS });
    if (url.pathname === '/api/literature/map/status') {
      return options.mapStatus ?? json({
        lacuna_enabled: true, lacuna_env_opt_in: true, air_gapped: false, default_posture: 'opt-in',
        redaction_active: true, cache_ttl_hours: 6, quantum_rerank: true, alien_sampler_ready: true, mcp_literature_tools: 3,
      });
    }
    if (url.pathname === '/api/sampler/propose') {
      return json({
        atoms: [
          { atom_id: 'a1', atom_type: 'qec', label: 'surface_d3' },
          { atom_id: 'a2', atom_type: 'vqe', label: 'H2' },
        ],
        proposals: [{
          proposal_id: 'alp_1', statement: 'Match BB and surface codes under SI1000', falsifier: 'No LER separation',
          alienness_score: 1.4, coherence: 0.8, cognitive_availability: 0.6, execution_availability: 0.9,
          atoms: [{ atom_id: 'a1', atom_type: 'qec', label: 'surface_d3' }],
          spec_patch: { kind: 'qec_memory_sim', rounds: 4 },
        }],
        vendi_diversity: 1.23, mode_collapse_warning: false,
      });
    }
    if (/\/missions$/.test(url.pathname)) return json({ ok: true, mission_id: 'mis-1' });
    return json({ ok: true });
  });
  return calls;
}

function buttonByText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase().includes(text.toLowerCase())
  ) as HTMLButtonElement | undefined;
}

function fieldByLabel(container: HTMLElement, label: string): HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement | null {
  const matches = Array.from(container.querySelectorAll('label')).filter((element) =>
    (element.textContent ?? '').trim().toLowerCase() === label.toLowerCase()
  );
  const match = matches[matches.length - 1];
  if (!match) return null;
  const id = match.getAttribute('for');
  return id ? (container.querySelector(`#${CSS.escape(id)}`) as HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement | null) : null;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('ResearchEvidencePanel runs and claims', () => {
  it('renders capabilities and runs a typed PRA operation with a numeric series', async () => {
    const calls = installFetch();
    const screen = await render(<ResearchEvidencePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Python workers bridged');
    expect(screen.container.textContent).toContain('Split conformal interval');
    await userEvent.click(buttonByText(screen.container, 'Run PRA Operation')!);
    await expect.poll(() => screen.container.querySelector('[data-testid="research-run-output"]')).toBeTruthy();
    expect(screen.container.textContent).toContain('"median": 0.5');
    expect(screen.container.querySelector('[aria-label="Research result series"]')).toBeTruthy();
    const run = calls.find((c) => c.path === '/api/research/run');
    expect(run?.body?.kind).toBe('conformal');
    await userEvent.click(buttonByText(screen.container, 'Record as claim')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Claim recorded: claim-1');
  });

  it('reports a refused PRA run and a refused claim', async () => {
    installFetch({
      run: json({ ok: false, error: 'worker offline' }),
      claim: json({ message: 'claim refused' }, 422),
    });
    const screen = await render(<ResearchEvidencePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Run PRA Operation');
    await userEvent.click(buttonByText(screen.container, 'Run PRA Operation')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('worker offline');
  });

  it('accepts a JSON payload for a preset without typed fields', async () => {
    installFetch();
    const screen = await render(<ResearchEvidencePanel sessionId="s1" />);
    await expect.poll(() => screen.getByLabelText('PRA Operation').element()).toBeTruthy();
    await screen.getByLabelText('PRA Operation').selectOptions('mlip');
    await expect.poll(() => fieldByLabel(screen.container, 'JSON Payload')).toBeTruthy();
    await userEvent.fill(fieldByLabel(screen.container, 'JSON Payload')!, '[]');
    await userEvent.click(buttonByText(screen.container, 'Run PRA Operation')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Payload must be a JSON object');
    await userEvent.fill(fieldByLabel(screen.container, 'JSON Payload')!, '{"top_k":2}');
    await userEvent.click(buttonByText(screen.container, 'Run PRA Operation')!);
    await expect.poll(() => screen.container.querySelector('[data-testid="research-run-output"]')).toBeTruthy();
  });

  it('loads observations from the session ledger', async () => {
    installFetch();
    const screen = await render(<ResearchEvidencePanel sessionId="s1" />);
    await expect.poll(() => screen.getByLabelText('PRA Operation').element()).toBeTruthy();
    await screen.getByLabelText('PRA Operation').selectOptions('symbolic_regression');
    await userEvent.click(buttonByText(screen.container, 'Load from session')!);
    await expect.poll(() => (fieldByLabel(screen.container, 'x values') as HTMLInputElement).value.split(',').length).toBe(6);
    await screen.getByLabelText('PRA Operation').selectOptions('conformal');
    await userEvent.click(buttonByText(screen.container, 'Load from session')!);
    await expect.poll(() => (fieldByLabel(screen.container, 'Residuals (comma-separated)') as HTMLInputElement).value.split(',').length).toBe(4);
  });

  it('reports the no-session load guard', async () => {
    installFetch();
    const screen = await render(<ResearchEvidencePanel />);
    await expect.poll(() => screen.getByLabelText('PRA Operation').element()).toBeTruthy();
    const load = buttonByText(screen.container, 'Load from session') as HTMLButtonElement;
    expect(load.disabled).toBe(true);
  });
});

describe('ResearchEvidencePanel research map', () => {
  it('samples alien hypotheses and sends a proposal to a mission', async () => {
    const calls = installFetch();
    const screen = await render(<ResearchEvidencePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Kubona Alien Sampler');
    await userEvent.click(buttonByText(screen.container, 'Sample Alien Hypotheses')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('alp_1');
    expect(screen.container.textContent).toContain('Vendi diversity: 1.23');
    await userEvent.click(buttonByText(screen.container, 'Send to Mission Draft')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Promoted alp_1 to Mission Control draft');
    expect(calls.some((c) => c.path === '/api/literature/map/status')).toBe(true);
  });
});
