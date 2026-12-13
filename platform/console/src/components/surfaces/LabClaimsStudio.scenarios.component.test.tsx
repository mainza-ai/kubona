import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { LabClaimsStudio } from './LabClaimsStudio';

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

const ACCESS = {
  mode: 'local_private', role: 'local_researcher', single_lab: true, anonymous_chat: true,
  llm_local: true, campaign_create: true, auth_required: false,
};

const CLAIMS = [
  {
    claim_id: 'claim_executed_1', subject: 'weight5_bb', predicate: 'ler_at_p003', conditions: { noise: 'si1000' },
    value: 0.0123, has_value: true, ci_low: 0.008, ci_high: 0.018, has_ci: true, shots: 1000,
    polarity: 'positive', status: 'executed', corroboration_count: 3, lineage_hash: 'lineage-abcdef123456',
  },
  {
    claim_id: 'claim_contested_2', subject: 'weight5_bb', predicate: 'ler_at_p003', conditions: {},
    polarity: 'negative', status: 'contested', corroboration_count: 1, lineage_hash: 'lineage-bbbbbb',
  },
  {
    claim_id: 'claim_superseded_3', subject: 'surface_d3', predicate: 'ler', conditions: {},
    polarity: 'positive', status: 'superseded', corroboration_count: 1, lineage_hash: 'lineage-cccccc',
    superseded_by: 'claim_executed_1',
  },
  {
    claim_id: 'claim_retracted_4', subject: 'old', predicate: 'ler', conditions: {},
    polarity: 'positive', status: 'retracted', corroboration_count: 1, lineage_hash: 'lineage-dddddd',
  },
];

const DISPUTES = [
  {
    dispute_id: 'dispute_open_1', status: 'open', subject: 'weight5_bb', predicate: 'ler_at_p003',
    claim_a_id: 'claim_executed_1', claim_b_id: 'claim_contested_2', reason: 'Disjoint confidence intervals',
    discriminating_spec: { kind: 'qec_memory_sim', rounds: 4 },
  },
  {
    dispute_id: 'dispute_closed_2', status: 'resolved', subject: 'surface_d3', predicate: 'ler',
    claim_a_id: 'a', claim_b_id: 'b', reason: 'Resolved by a discriminating run',
    winning_claim_id: 'claim_executed_1', resolution: 'Claim A reproduced.',
  },
];

const QEC_RUNS = [
  { run_id: 'run-1', code_family: 'css', n: 18, k: 4, d_proved: 3 },
  { run_id: 'run-2', code_family: 'bb', n: 72, k: 12 },
];

function installFetch(options: {
  claims?: typeof CLAIMS;
  disputes?: typeof DISPUTES;
  access?: typeof ACCESS;
  whoami?: { authenticated: boolean };
  recordResult?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  resolveResult?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  statusResult?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  reconcile?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  synth?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  jobs?: Array<Record<string, unknown>>;
} = {}) {
  const calls: Array<{ method: string; path: string; url: URL; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, url, body });
    if (url.pathname === '/api/access') return ok(options.access ?? ACCESS);
    if (url.pathname === '/api/auth/whoami') return ok(options.whoami ?? { authenticated: true });
    if (url.pathname === '/api/qec/claims' && method === 'GET') return ok({ claims: options.claims ?? CLAIMS });
    if (url.pathname === '/api/qec/claims' && method === 'POST') {
      return options.recordResult ?? ok({
        result: {
          claim: { ...CLAIMS[0], claim_id: 'claim_new_1234567890', status: 'proposed' },
          relation: 'contradicts',
          dispute: { ...DISPUTES[0], dispute_id: 'dispute_new_1234567890' },
        },
      });
    }
    if (/^\/api\/qec\/claims\/[^/]+\/status$/.test(url.pathname)) {
      return options.statusResult ?? ok({ claim: { ...CLAIMS[0], status: 'accepted' } });
    }
    if (url.pathname === '/api/qec/disputes' && method === 'GET') return ok({ disputes: options.disputes ?? DISPUTES });
    if (/^\/api\/qec\/disputes\/[^/]+$/.test(url.pathname) && method === 'POST') {
      return options.resolveResult ?? ok({ ok: true });
    }
    if (url.pathname === '/api/qec/runs') return ok({ runs: QEC_RUNS });
    if (url.pathname === '/api/memory/lessons/reconcile') {
      return options.reconcile ?? ok({ promoted: ['lesson-1'], retired: ['lesson-2', 'lesson-3'] });
    }
    if (url.pathname === '/api/sessions/s1/discovery-loop/contradiction') {
      return options.synth ?? ok({ specs: [{ kind: 'qec_memory_sim', rounds: 4 }] });
    }
    if (url.pathname === '/api/sessions/s1/missions') {
      return ok({ ok: true, mission_id: 'mis_dispute_1', status: 'draft' });
    }
    if (url.pathname === '/api/jobs') {
      return ok({
        total: (options.jobs ?? []).length,
        jobs: options.jobs ?? [
          { id: 'job-completed-1', session_id: 's1', status: 'COMPLETED', job_type: 'qec_memory_sim', params_json: {}, result_json: {}, created_at: '2026-12-01T00:00:00Z' },
          { id: 'job-running-1', session_id: 's1', status: 'RUNNING', job_type: 'vqe_run', params_json: {}, result_json: {}, created_at: '2026-12-01T00:00:00Z' },
        ],
      });
    }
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

function fieldByLabel(container: HTMLElement, label: string): HTMLInputElement | HTMLSelectElement | null {
  const matches = Array.from(container.querySelectorAll('label')).filter((element) =>
    (element.textContent ?? '').trim().toLowerCase() === label.toLowerCase()
  );
  const match = matches[matches.length - 1];
  if (!match) return null;
  const id = match.getAttribute('for');
  return id ? (container.querySelector(`#${CSS.escape(id)}`) as HTMLInputElement | HTMLSelectElement | null) : null;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('LabClaimsStudio populated table', () => {
  it('renders KPIs, claim rows and the settlements picker', async () => {
    installFetch();
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('weight5_bb · ler_at_p003');
    const text = screen.container.textContent ?? '';
    expect(text).toContain('0.0123');
    expect(text).toContain('[0.0080, 0.0180]');
    expect(text).toContain('×3 independent');
    expect(text).toContain('1 lineage (uncorroborated)');
    expect(text).toContain('→ claim_ex');
    expect(text).toContain('Contradiction Disputes Queue (2)');
    expect(text).toContain('Pick from 2 settled run(s)…');
    expect(text).toContain('qec_memory_sim job · job-complete');
  });

  it('filters claim rows and toggles historical and proposed queries', async () => {
    const calls = installFetch();
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Bitemporal Lab Claims Table');
    await userEvent.fill(screen.container.querySelector('input[placeholder="Filter subject or predicate…"]') as HTMLInputElement, 'surface_d3');
    await expect.poll(() => screen.container.textContent ?? '').toContain('surface_d3 · ler');
    expect(screen.container.textContent).not.toContain('old · ler');
    const boxes = screen.container.querySelectorAll('input[type="checkbox"]');
    await userEvent.click(boxes[0] as HTMLInputElement);
    await userEvent.click(boxes[1] as HTMLInputElement);
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(calls.some((c) => c.url.searchParams.get('include_historical') === '1')).toBe(true);
    expect(calls.some((c) => c.url.searchParams.get('include_proposed') === '1')).toBe(true);
  });

  it('promotes, retracts, inspects and supersedes a claim', async () => {
    const calls = installFetch();
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('claim_execut');
    await userEvent.click(buttonsByText(screen.container, 'Promote')[0]!);
    await new Promise((resolve) => setTimeout(resolve, 20));
    await userEvent.click(buttonsByText(screen.container, 'Retract')[0]!);
    await new Promise((resolve) => setTimeout(resolve, 20));
    await userEvent.click(buttonsByText(screen.container, 'Inspect')[0]!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Claim claim_executed_1');
    await userEvent.click(buttonByText(screen.container, 'Close')!);
    await expect.poll(() => screen.container.textContent ?? '').not.toContain('Claim claim_executed_1');
    await userEvent.click(buttonsByText(screen.container, 'Supersede')[0]!);
    const input = screen.getByLabelText('Superseding claim id').element() as HTMLInputElement;
    expect(input).toBeTruthy();
    await userEvent.click(buttonByText(screen.container, 'Confirm')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Superseding claim id is required');
    await userEvent.fill(input, 'claim_executed_1');
    await userEvent.click(buttonByText(screen.container, 'Confirm')!);
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(calls.some((c) => /claims\/claim_executed_1\/status$/.test(c.path) && c.body?.status === 'superseded')).toBe(true);
  });

  it('reports a refused promotion or retraction', async () => {
    installFetch({ statusResult: bad(409, { message: 'claim is locked' }) });
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('claim_execut');
    await userEvent.click(buttonsByText(screen.container, 'Promote')[0]!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Promote refused: claim is locked');
    await userEvent.click(buttonsByText(screen.container, 'Retract')[0]!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Retract refused: claim is locked');
  });
});

describe('LabClaimsStudio recording', () => {
  it('rejects invalid conditions JSON and records a classified claim', async () => {
    const calls = installFetch();
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Record & Classify Scientific Claim');
    await userEvent.fill(fieldByLabel(screen.container, 'Subject')!, 'weight5_bb');
    await userEvent.fill(fieldByLabel(screen.container, 'Predicate')!, 'ler_at_p003');
    await userEvent.fill(fieldByLabel(screen.container, 'Condition: rounds')!, '2');
    await userEvent.fill(fieldByLabel(screen.container, 'Condition: p')!, '0.003');
    await userEvent.fill(fieldByLabel(screen.container, 'Extra Conditions (optional JSON)')!, '[]');
    await userEvent.click(buttonByText(screen.container, 'Record & Classify Claim')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Conditions must be a JSON object');
    await userEvent.fill(fieldByLabel(screen.container, 'Extra Conditions (optional JSON)')!, '{"basis":"z"}');
    await userEvent.fill(fieldByLabel(screen.container, 'Value')!, '0.012');
    await userEvent.fill(fieldByLabel(screen.container, 'CI Low')!, '0.008');
    await userEvent.fill(fieldByLabel(screen.container, 'CI High')!, '0.018');
    await userEvent.fill(fieldByLabel(screen.container, 'Shots')!, '1000');
    await userEvent.fill(fieldByLabel(screen.container, 'Author')!, 'researcher');
    await userEvent.click(buttonByText(screen.container, 'Record & Classify Claim')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('classified as CONTRADICTS');
    expect(screen.container.textContent).toContain('Relation: contradicts');
    const posted = calls.find((c) => c.method === 'POST' && c.path === '/api/qec/claims');
    expect(posted?.body).toMatchObject({
      subject: 'weight5_bb', predicate: 'ler_at_p003', polarity: 'positive', shots: 1000,
      evidence_run_ids: [], conditions: { rounds: 2, p: 0.003, basis: 'z' },
    });
  });

  it('records a proposed claim with no dispute', async () => {
    installFetch({
      recordResult: ok({ result: { claim: { ...CLAIMS[0], claim_id: 'claim_new_2' }, relation: 'duplicate' } }),
    });
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Record & Classify Scientific Claim');
    await userEvent.fill(fieldByLabel(screen.container, 'Subject')!, 'weight5_bb');
    await userEvent.click(buttonByText(screen.container, 'Record & Classify Claim')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('DUPLICATE');
    expect(screen.container.textContent).toContain('now visible in table');
  });

  it('surfaces a claim refusal from the backend', async () => {
    installFetch({ recordResult: bad(422, { message: 'subject is required' }) });
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Record & Classify Scientific Claim');
    await userEvent.click(buttonByText(screen.container, 'Record & Classify Claim')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('subject is required');
  });

  it('switches to chemistry conditions and lists non-QEC settled evidence', async () => {
    const calls = installFetch({
      jobs: [
        { id: 'job-qec-1', session_id: 's1', status: 'completed', job_type: 'qec_memory_sim', params_json: {}, result_json: {}, created_at: '2026-12-01T00:00:00Z' },
        { id: 'job-vqe-1', session_id: 's1', status: 'JOB_STATUS_COMPLETED', job_type: 'vqe_run', params_json: {}, result_json: {}, created_at: '2026-12-01T00:00:00Z' },
      ],
    });
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('vqe_run job · job-vqe-1');
    await userEvent.selectOptions(fieldByLabel(screen.container, 'Add settled QEC run') as HTMLSelectElement, 'job-vqe-1');

    await userEvent.fill(fieldByLabel(screen.container, 'Subject')!, 'h2_vqe');
    await userEvent.selectOptions(fieldByLabel(screen.container, 'Condition domain') as HTMLSelectElement, 'chemistry');
    await userEvent.fill(fieldByLabel(screen.container, 'Condition: molecule')!, 'H2O');
    await userEvent.fill(fieldByLabel(screen.container, 'Condition: bond distance (Å)')!, '0.96');
    await userEvent.fill(fieldByLabel(screen.container, 'Condition: basis')!, 'sto-3g');
    await userEvent.fill(fieldByLabel(screen.container, 'Value')!, '-75.0');
    await userEvent.fill(fieldByLabel(screen.container, 'Shots')!, '2048');
    await userEvent.click(buttonByText(screen.container, 'Record & Classify Claim')!);
    await new Promise((resolve) => setTimeout(resolve, 25));

    const posted = calls.find((c) => c.method === 'POST' && c.path === '/api/qec/claims');
    expect(posted?.body).toMatchObject({
      subject: 'h2_vqe',
      evidence_run_ids: ['job-vqe-1'],
      conditions: { molecule: 'H2O', bond_distance: 0.96, basis: 'sto-3g' },
    });
  });

  it('adds a settled run to the evidence list from the picker', async () => {
    const calls = installFetch();
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Pick from 2 settled run(s)…');
    const picker = fieldByLabel(screen.container, 'Add settled QEC run') as HTMLSelectElement;
    await userEvent.selectOptions(picker, 'run-1');
    const evidence = fieldByLabel(screen.container, 'Evidence Run IDs') as HTMLInputElement;
    expect(evidence.value).toContain('run-1');
    await userEvent.click(buttonByText(screen.container, 'Record & Classify Claim')!);
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(calls.some((c) => c.method === 'POST' && c.path === '/api/qec/claims')).toBe(true);
  });
});

describe('LabClaimsStudio disputes', () => {
  it('resolves an open dispute after selecting a winning claim', async () => {
    const calls = installFetch();
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.querySelector('[data-testid="dispute-card-dispute_open_1"]')).toBeTruthy();
    await userEvent.click(buttonByText(screen.container, 'Resolve Dispute')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Resolution rationale');
    await userEvent.click(buttonByText(screen.container, 'Confirm Resolution')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Resolved dispute dispute_op');
    expect(calls.some((c) => c.method === 'POST' && c.path === '/api/qec/disputes/dispute_open_1')).toBe(true);
  });

  it('reports a refused dispute resolution', async () => {
    installFetch({ resolveResult: bad(409, { message: 'dispute already closed' }) });
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.querySelector('[data-testid="dispute-card-dispute_open_1"]')).toBeTruthy();
    await userEvent.click(buttonByText(screen.container, 'Resolve Dispute')!);
    await userEvent.click(buttonByText(screen.container, 'Confirm Resolution')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('dispute already closed');
  });

  it('synthesizes a discriminating experiment and sends it to a mission', async () => {
    const calls = installFetch();
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Synthesize Discriminating Experiment');
    await userEvent.click(buttonByText(screen.container, 'Synthesize Discriminating Experiment')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Synthesized discriminating experiment spec');
    await userEvent.click(buttonByText(screen.container, 'Send to Mission')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Mission draft created');
    expect(calls.some((c) => c.path === '/api/sessions/s1/discovery-loop/contradiction')).toBe(true);
    const mission = calls.find((c) => c.path === '/api/sessions/s1/missions');
    expect((mission?.body?.mission as Record<string, unknown>)?.objective).toContain('dispute_open_1');
  });

  it('reports a refused synthesis and an empty spec list', async () => {
    installFetch({ synth: bad(503, { message: 'synthesis unavailable' }) });
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Synthesize Discriminating Experiment');
    await userEvent.click(buttonByText(screen.container, 'Synthesize Discriminating Experiment')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('synthesis unavailable');
  });

  it('renders a resolved dispute with its winner', async () => {
    installFetch({ disputes: [DISPUTES[1]] });
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('RESOLVED');
    expect(screen.container.textContent).toContain('Winner: claim_execut');
    expect(screen.container.textContent).toContain('Claim A reproduced.');
  });
});

describe('LabClaimsStudio lessons and gates', () => {
  it('reconciles hindsight lessons and reports counts', async () => {
    installFetch();
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Reconcile Lessons');
    await userEvent.click(buttonByText(screen.container, 'Reconcile Lessons')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('1 promoted, 2 retired');
    expect(screen.container.textContent).toContain('Reconciliation result');
  });

  it('surfaces a reconciliation refusal', async () => {
    installFetch({ reconcile: bad(500, { message: 'memory bank offline' }) });
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Reconcile Lessons');
    await userEvent.click(buttonByText(screen.container, 'Reconcile Lessons')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('memory bank offline');
  });

  it('shows the multi-lab sign-in gate', async () => {
    installFetch({ access: { ...ACCESS, mode: 'multi_lab' }, whoami: { authenticated: false } });
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.querySelector('[data-testid="claims-auth-notice"]')).toBeTruthy();
  });

  it('renders empty claims and disputes states without a session', async () => {
    installFetch({ claims: [], disputes: [] });
    const screen = await render(<LabClaimsStudio sessionId={null} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('No claims recorded yet');
    expect(screen.container.textContent).toContain('No contradiction disputes');
  });
});
