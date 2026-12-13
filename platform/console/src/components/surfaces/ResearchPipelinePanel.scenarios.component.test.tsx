import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { ResearchPipelinePanel } from './ResearchPipelinePanel';

function ok(payload: unknown) {
  return {
    ok: true, status: 200, statusText: 'OK',
    json: async () => payload, text: async () => JSON.stringify(payload),
    headers: new Headers({ 'Content-Type': 'application/json' }),
  };
}

function bad(status: number, payload: unknown) {
  return {
    ok: false, status, statusText: 'Error',
    json: async () => payload, text: async () => JSON.stringify(payload),
    headers: new Headers({ 'Content-Type': 'application/json' }),
  };
}

const HYPOTHESES = [
  {
    id: 'h-1', session_id: 's1', statement: 'Givens 1-CZ lowers H2 error', status: 'shortlisted',
    score: 4.5, source: 'llm', falsifier: '|Δ| > 1.6 mHa', novelty_status: 'novel', novelty_distance: 0.62,
  },
  {
    id: 'h-2', session_id: 's1', statement: 'TREX reduces bias', status: 'rejected', score: 1.2,
  },
  {
    id: 'h-3', session_id: 's1', statement: 'CDR is CPTP contractive', status: 'collapsed', score: 9.1,
  },
  {
    id: 'h-4', session_id: 's1', statement: 'Noise learner improves PEA', status: 'proposed', score: 2.2,
  },
];

const PLANS = [
  {
    id: 'plan-1', hypothesis_id: 'h-1', statement: 'Measure H2 with Givens', method: 'vqe',
    observable: 'energy', acceptance_metric: 'fci_exact_energy', tolerance: 0.01,
    stop_rule: 'one run', budget_usd: 1, status: 'proposed', risk: 'low',
  },
  {
    id: 'plan-2', statement: 'Repeat VQE', method: 'vqe_repeats', observable: 'energy',
    acceptance_metric: 'stderr', tolerance: 0.02, stop_rule: 'three runs', budget_usd: 2, status: 'approved',
  },
  {
    id: 'plan-3', statement: 'PES sweep', method: 'pes', observable: 'energy',
    acceptance_metric: 'curvature', tolerance: 0.05, stop_rule: 'done', budget_usd: 0, status: 'completed',
  },
];

const GRAPH = {
  session_id: 's1',
  nodes: [
    { id: 'n1', kind: 'hypothesis', label: 'Givens ansatz', status: 'shortlisted' },
    { id: 'n2', kind: 'plan', label: 'Measure H2' },
    { id: 'n3', kind: 'claim', label: 'Claim: 1.5 mHa' },
  ],
  edges: [
    { from: 'n1', to: 'n2', kind: 'tests' },
    { from: 'n2', to: 'n3', relation: 'supports' },
  ],
};

const KNOWLEDGE = [
  { id: 'k1', kind: 'negative_result', title: 'ZNE did not separate', statement: 'Intervals overlap.' },
  { id: 'k2', kind: 'claim', title: 'CDR passed', statement: '40/40 gates.' },
];

type Rows = typeof HYPOTHESES;

function installFetch(overrides: {
  hypotheses?: Rows;
  planCreate?: (n: number) => ReturnType<typeof ok>;
  graph?: unknown;
  jobs?: unknown;
  knowledge?: typeof KNOWLEDGE;
} = {}) {
  const calls: Array<{ method: string; path: string; url: URL; body?: unknown }> = [];
  let planPosts = 0;
  let hypotheses = overrides.hypotheses ?? HYPOTHESES;
  const graph = overrides.graph !== undefined ? overrides.graph : GRAPH;
  const jobs = overrides.jobs ?? { jobs: [] };
  const knowledge = overrides.knowledge ?? KNOWLEDGE;
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, path: url.pathname, url, body });
    const path = url.pathname;
    if (path === '/api/sessions/s1/hypotheses' && method === 'GET') return ok({ hypotheses });
    if (path === '/api/sessions/s1/hypotheses' && method === 'POST') {
      hypotheses = [...hypotheses, { id: 'h-new', session_id: 's1', statement: 'New probe', status: 'proposed', score: 0 }];
      return ok({ hypotheses });
    }
    if (path === '/api/sessions/s1/hypotheses/tournament') {
      return ok({ hypotheses, rounds: 3 });
    }
    if (/^\/api\/sessions\/s1\/hypotheses\/[^/]+$/.test(path) && method === 'PATCH') {
      return ok({ ok: true, id: 'h-1', status: 'shortlisted' });
    }
    if (/^\/api\/sessions\/s1\/hypotheses\/[^/]+\/collapse$/.test(path)) {
      return ok({ ok: true, hypothesis: HYPOTHESES[0], claim: { id: 'c1' } });
    }
    if (path === '/api/sessions/s1/plans' && method === 'GET') return ok({ plans: PLANS });
    if (path === '/api/sessions/s1/plans' && method === 'POST') {
      planPosts += 1;
      if (overrides.planCreate) return overrides.planCreate(planPosts);
      return ok({ plan: { ...PLANS[0], id: 'plan-new' } });
    }
    if (/^\/api\/sessions\/s1\/plans\/[^/]+$/.test(path) && method === 'PATCH') return ok({ ok: true, id: 'plan-1', status: 'approved' });
    if (/^\/api\/sessions\/s1\/plans\/[^/]+\/execute$/.test(path)) return ok({ plan: PLANS[1], job_id: 'job-1', status: 'running' });
    if (path === '/api/sessions/s1/research-graph') return ok(graph);
    if (path === '/api/sessions/s1/lab-knowledge' && method === 'GET') return ok({ tenant_id: 'default', entries: knowledge });
    if (path === '/api/sessions/s1/lab-knowledge' && method === 'POST') {
      return ok({ ok: true, entry: { id: 'k-new', kind: (body as Record<string, unknown>)?.kind, title: 'Curator note', statement: 'Curator statement' } });
    }
    if (path === '/api/sessions/s1/lab-knowledge/k1' && method === 'DELETE') {
      return ok({ ok: true, entry: { id: 'k1', kind: 'negative_result', title: 'ZNE did not separate', statement: 'Intervals overlap.' } });
    }
    if (path === '/api/jobs') return ok({ total: 0, ...(jobs as Record<string, unknown>) });
    return bad(404, { message: 'unavailable' });
  });
  return calls;
}

function buttonByText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase().includes(text.toLowerCase())
  ) as HTMLButtonElement | undefined;
}

function buttonsByText(container: HTMLElement, text: string): HTMLButtonElement[] {
  return Array.from(container.querySelectorAll('button')).filter((button) =>
    (button.textContent ?? '').trim().toLowerCase().includes(text.toLowerCase())
  ) as HTMLButtonElement[];
}

function buttonByExactText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase() === text.toLowerCase()
  ) as HTMLButtonElement | undefined;
}

function fieldByLabel(container: HTMLElement, label: string): HTMLInputElement | HTMLSelectElement | null {
  const match = Array.from(container.querySelectorAll('label')).find((element) =>
    (element.textContent ?? '').trim().toLowerCase() === label.toLowerCase()
  );
  if (!match) return null;
  const id = match.getAttribute('for');
  return id ? (container.querySelector(`#${CSS.escape(id)}`) as HTMLInputElement | HTMLSelectElement | null) : null;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('ResearchPipelinePanel populated scenarios', () => {
  it('renders hypotheses with status, novelty, falsifier, and action affordances', async () => {
    installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Givens 1-CZ lowers H2 error');
    const text = screen.container.textContent ?? '';
    expect(text).toContain('Falsifier: |Δ| > 1.6 mHa');
    expect(text).toContain('lexical novelty: novel (0.62)');
    expect(text).toContain('score 4.50');
    expect(text).toContain('Hypotheses (4)');
    expect(screen.container.textContent).toContain('Collapse with evidence');
  });

  it('shortlists, rejects and collapses hypotheses through the API', async () => {
    const calls = installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Noise learner improves PEA');
    await userEvent.click(buttonByText(screen.container, 'Shortlist')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Hypothesis marked shortlisted');
    await userEvent.click(buttonByText(screen.container, 'Reject')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Hypothesis marked rejected');
    await userEvent.click(buttonByText(screen.container, 'Collapse with evidence')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Hypothesis collapsed with evidence');
    expect(calls.some((c) => c.method === 'PATCH' && /hypotheses\/h-1$/.test(c.path))).toBe(true);
    expect(calls.some((c) => c.method === 'POST' && c.path.endsWith('/h-1/collapse'))).toBe(true);
    expect(calls.some((c) => c.method === 'POST' && c.path.endsWith('/h-1/collapse') && (c.body as Record<string, unknown>).plan_id === 'plan-3')).toBe(false);
  });

  it('runs the Elo tournament and generates hypotheses', async () => {
    installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Run Elo tournament');
    await userEvent.click(buttonByText(screen.container, 'Run Elo tournament')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Elo tournament completed');
    await userEvent.click(buttonByText(screen.container, 'Generate hypotheses')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Generated');
  });

  it('validates a manual hypothesis before registering it', async () => {
    installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Author manual falsifiable hypothesis');
    const add = buttonByText(screen.container, 'Add manual hypothesis')!;
    expect(add.disabled).toBe(true);
    await userEvent.fill(fieldByLabel(screen.container, 'Hypothesis statement')!, 'Givens lowers error');
    await userEvent.fill(fieldByLabel(screen.container, 'Falsifier (required)')!, '|Δ| > 1.6 mHa');
    await userEvent.click(buttonByText(screen.container, 'Add manual hypothesis')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Registered manual falsifiable hypothesis');
  });

  it('blocks a plan registration with a bad tolerance and surfaces a prior-negative gate', async () => {
    installFetch({
      planCreate: (n) => (n === 1
        ? bad(422, { message: 'prior_negative: the lab already rejected this protocol' })
        : ok({ plan: { ...PLANS[0], id: 'plan-new' } })),
    });
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Plans (3)');
    await userEvent.click(buttonByText(screen.container, 'Plans (3)')!);
    await userEvent.fill(fieldByLabel(screen.container, 'Tolerance')!, '-1');
    await userEvent.click(buttonByText(screen.container, 'Register plan')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Tolerance must be >= 0');
    await userEvent.fill(fieldByLabel(screen.container, 'Tolerance')!, '0.01');
    await userEvent.click(buttonByText(screen.container, 'Register plan')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('prior_negative');
    const acknowledge = buttonByText(screen.container, 'Acknowledge prior negative');
    expect(acknowledge).toBeTruthy();
    await userEvent.click(acknowledge!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Pre-registered plan plan-new created');
  });

  it('renders more than 36 research nodes through the shared DAG layout', async () => {
    const nodes = Array.from({ length: 40 }, (_, i) => ({ id: `n${i}`, kind: i % 2 ? 'plan' : 'hypothesis', label: `node ${i}` }));
    const edges = Array.from({ length: 39 }, (_, i) => ({ from: `n${i}`, to: `n${i + 1}`, relation: 'supports' }));
    installFetch({ graph: { nodes, edges } });
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Research Graph');
    await userEvent.click(buttonByText(screen.container, 'Research Graph')!);
    await expect.poll(() => screen.container.querySelectorAll('[data-node]').length).toBe(40);
  });

  it('opens the spec fields per method and switches methods', async () => {
    installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Plans (3)');
    await userEvent.click(buttonByText(screen.container, 'Plans (3)')!);
    expect(fieldByLabel(screen.container, 'Spec molecule')).toBeTruthy();
    for (const method of ['vqe_repeats', 'pes', 'excited_state', 'spin_chain', 'qaoa', 'vqe']) {
      await userEvent.selectOptions(fieldByLabel(screen.container, 'Method') as HTMLSelectElement, method);
      await new Promise((resolve) => setTimeout(resolve, 10));
    }
    expect(fieldByLabel(screen.container, 'Spec molecule')).toBeTruthy();
  });

  it('approves, rejects and executes plans', async () => {
    const calls = installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Plans (3)');
    await userEvent.click(buttonByText(screen.container, 'Plans (3)')!);
    await userEvent.click(buttonByText(screen.container, 'Approve')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Plan approved');
    await userEvent.click(buttonByText(screen.container, 'Reject')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Plan rejected');
    await userEvent.click(buttonByText(screen.container, 'Execute plan')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Plan execution finished');
    expect(calls.some((c) => /plans\/plan-1\/execute$/.test(c.path))).toBe(true);
  });
});

describe('ResearchPipelinePanel graph and knowledge tabs', () => {
  it('renders the research graph, filters kinds, zooms and selects a node', async () => {
    installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Research Graph');
    await userEvent.click(buttonByText(screen.container, 'Research Graph')!);
    await expect.poll(() => screen.container.querySelector('[data-testid="research-graph-canvas"]')).toBeTruthy();
    expect(screen.container.textContent).toContain('Nodes: 3 · Edges: 2');
    await userEvent.click(buttonByText(screen.container, 'hypothesis')!);
    await new Promise((resolve) => setTimeout(resolve, 10));
    await userEvent.click(buttonByText(screen.container, 'All (3)')!);
    await userEvent.click(buttonByText(screen.container, '+')!);
    await userEvent.click(buttonByText(screen.container, '−')!);
    const node = screen.container.querySelector('[data-node="n1"]') as SVGGElement;
    expect(node).toBeTruthy();
    await userEvent.click(node);
    await expect.poll(() => screen.container.textContent ?? '').toContain('hypothesis · n1');
    expect(screen.container.textContent).toContain('n1 —[tests]→ n2');
    await userEvent.click(screen.container.querySelector('[data-node="n1"]') as SVGGElement);
    const orphan = screen.container.querySelector('[data-node="n3"]') as SVGGElement;
    await userEvent.click(orphan);
    await expect.poll(() => screen.container.textContent ?? '').toContain('claim · n3');
  });

  it('renders knowledge entries and searches by query', async () => {
    const calls = installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Lab Knowledge (2)');
    await userEvent.click(buttonByText(screen.container, 'Lab Knowledge (2)')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('ZNE did not separate');
    expect(screen.container.textContent).toContain('negative_result');
    await userEvent.fill(fieldByLabel(screen.container, 'Filter lab knowledge')!, 'CDR');
    await userEvent.click(buttonByExactText(screen.container, 'Search')!);
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(calls.some((c) => c.url.searchParams.get('q') === 'CDR')).toBe(true);
  });

  it('creates and retracts lab knowledge through the tenant route', async () => {
    const calls = installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Lab Knowledge (2)');
    await userEvent.click(buttonByText(screen.container, 'Lab Knowledge (2)')!);
    await userEvent.fill(fieldByLabel(screen.container, 'Title')!, 'Curator note');
    await userEvent.fill(fieldByLabel(screen.container, 'Statement')!, 'The d=5 surface reproduces at 2048 shots.');
    await userEvent.click(buttonByText(screen.container, 'Record knowledge')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Recorded lab knowledge k-new');
    const post = calls.find((c) => c.method === 'POST' && c.path === '/api/sessions/s1/lab-knowledge');
    expect(post?.body).toMatchObject({ kind: 'negative_result', statement: 'The d=5 surface reproduces at 2048 shots.' });

    await userEvent.click(buttonsByText(screen.container, 'Retract')[0]!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Retracted lab knowledge k1');
    expect(calls.some((c) => c.method === 'DELETE' && c.path === '/api/sessions/s1/lab-knowledge/k1')).toBe(true);
  });

  it('edits a QEC plan spec without falling back to H2', async () => {
    const calls = installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Plans (3)');
    await userEvent.click(buttonByText(screen.container, 'Plans (3)')!);
    await userEvent.selectOptions(fieldByLabel(screen.container, 'Method') as HTMLSelectElement, 'qec_memory_sim');
    await userEvent.fill(fieldByLabel(screen.container, 'Spec overrides (JSON, optional)')!, '{"code_family":"surface_d5","distance":5,"decoder":"bplsd","shots":4096}');
    await userEvent.click(buttonByText(screen.container, 'Register plan')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Pre-registered plan plan-new created');
    const post = calls.find((c) => c.method === 'POST' && c.path === '/api/sessions/s1/plans');
    const spec = (post?.body as Record<string, unknown>)?.spec as Record<string, unknown>;
    expect(spec).toMatchObject({ kind: 'qec_memory_sim', code_family: 'surface_d5', distance: 5, decoder: 'bplsd', shots: 4096 });
    expect(spec.molecule).toBeUndefined();
  });

  it('renders QEC claims from recorded jobs and the empty graph state', async () => {
    installFetch({
      graph: null,
      jobs: {
        jobs: [
          { id: 'j1', session_id: 's1', status: 'completed', job_type: 'qec_memory_sim', params_json: {}, result_json: { code_name: 'bb', ler: 0.01 }, created_at: '2026-12-01T00:00:00Z' },
          { id: 'j2', session_id: 's1', status: 'completed', job_type: 'vqe_run', params_json: {}, result_json: {}, created_at: '2026-12-01T00:00:00Z' },
        ],
      },
    });
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('QEC Claims (1)');
    await userEvent.click(buttonByText(screen.container, 'Research Graph')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Research graph unavailable');
  });

  it('renders the empty session state', async () => {
    installFetch();
    const screen = await render(<ResearchPipelinePanel sessionId={null} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('No session');
  });
});
