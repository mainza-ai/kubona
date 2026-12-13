import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { DiscoveryRigorPanel } from './DiscoveryRigorPanel';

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

const WEALTH = { session_id: 's1', alpha_initial: 0.05, wealth_remaining: 0.05, tests_count: 0, rejections_count: 0 };
const PREREG = {
  id: 'pre_1', session_id: 's1', primary_endpoint: 'logical_error_rate', null_hypothesis: 'H0: no improvement',
  alpha_budget: 0.05, sample_size_rule: 'shots >= 2000', stop_rule: 'e_value >= 20',
  protocol_spec: { noise_model: 'si1000', decoder: 'bplsd', shots: 2000 },
  signature_hex: 'deadbeef', created_at: '2026-12-01T00:00:00Z',
};
const FRONTIER = {
  frontier: [{ run_id: 'run-1', code_canonical_hash: 'h1', code_family: 'bb', n: 72, k: 12, d_proved: 6, fom: 6, logical_error_rate: 0.01, ci_high: 0.02, noise_model: 'si1000', decoder: 'bposd' }],
  admitted_count: 1, unproved_distance_count: 2, rejected_untrusted_count: 1, dominated_count: 3,
};
const HYPOTHESES = [
  { id: 'H_bb', statement: 'BB codes beat surface codes', status: 'shortlisted' },
  { id: 'H_surface', statement: 'Surface codes match BB under matched noise', status: 'proposed' },
];

function installFetch(options: { preregs?: typeof PREREG[]; eigWarning?: boolean } = {}) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, body });
    const path = url.pathname;
    if (path.endsWith('/stats/alpha-wealth') && method === 'GET') return json({ ok: true, alpha_wealth: WEALTH });
    if (path.endsWith('/stats/alpha-wealth') && method === 'POST') {
      return json({ ok: true, step: { test_id: 't1', e_value: 5 }, alpha_wealth: { ...WEALTH, wealth_remaining: 0.04, tests_count: 1 } });
    }
    if (path.endsWith('/preregistrations') && method === 'GET') return json({ ok: true, preregistrations: options.preregs ?? [PREREG] });
    if (path.endsWith('/preregistrations') && method === 'POST') {
      return json({ ok: true, preregistration: { ...PREREG, id: 'pre_new' } }, 201);
    }
    if (path.endsWith('/discovery-loop/frontier')) return json({ ok: true, frontier: FRONTIER });
    if (path.endsWith('/api/qec/runs') || path === '/api/qec/runs') {
      return json({ runs: [
        { run_id: 'run-1', code_family: 'bb', n: 72, k: 12, d_proved: 6, noise_model: 'si1000', decoder: 'bposd', p_physical: 0.003, shots: 2000, logical_error_rate: 0.010, ci_high: 0.02 },
        { run_id: 'run-1b', code_family: 'bb', n: 72, k: 12, d_proved: 6, noise_model: 'si1000', decoder: 'bposd', p_physical: 0.003, shots: 2000, logical_error_rate: 0.012, ci_high: 0.02 },
      ] });
    }
    if (path.endsWith('/discovery-loop/eig')) {
      return json({
        ok: true,
        selected: {
          experiment_id: 'exp_matched', description: 'Matched comparison', rival_a: 'H_bb', rival_b: 'H_surface',
          expected_bits: 0.61, adjusted_bits: 0.61, estimated_usd: 0, eig_per_usd: 61, simulator_trust_factor: 1,
          ...(options.eigWarning ? { simulator_trust_warning: 'Simulator calibration drift above tolerance' } : {}),
        },
      });
    }
    if (path.endsWith('/stats/protocol-diff')) return json({ ok: true, diff: { changed: ['shots'], same: ['decoder'] } });
    if (path.endsWith('/stats/confirmatory-check')) return json({ ok: true, verdict: { verdict: 'confirmatory', e_value: 25 } });
    if (path.endsWith('/stats/ebh')) return json({ ok: true, ebh: { rejected: ['t1'], alpha: 0.05 } });
    if (path.endsWith('/discovery-loop/contradiction')) return json({ ok: true, specs: [{ kind: 'qec_memory_sim' }, { kind: 'vqe' }] });
    if (path.endsWith('/discovery-loop/review-tasks')) return json({ ok: true, tasks: [{ id: 'task-1' }, { id: 'task-2' }] });
    if (path.endsWith('/discovery-loop/taste-audit')) return json({ ok: true, report: { judge_agreement: 0.8, cases: 3 } });
    if (path.endsWith('/hypotheses')) return json({ hypotheses: HYPOTHESES });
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

async function openAudits(container: HTMLElement) {
  const summary = Array.from(container.querySelectorAll('summary')).find((s) => (s.textContent ?? '').includes('Advanced P2/P3 Audits'));
  if (summary) await userEvent.click(summary);
  await new Promise((resolve) => setTimeout(resolve, 20));
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('DiscoveryRigorPanel populated state', () => {
  it('renders alpha wealth, preregistrations, frontier and hypothesis-derived rivals', async () => {
    installFetch();
    const screen = await render(<DiscoveryRigorPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('admitted 1');
    const text = screen.container.textContent ?? '';
    expect(text).toContain('wealth 0.0500 / 0.05');
    expect(text).toContain('pre_1');
    expect(text).toContain('RECORDED');
    expect(text).toContain('dominated 3');
    expect(text).toContain('untrusted rejected 1');
    expect(text).toContain('bb [[72,12,6]] · FOM 6.00');
    expect(text).toContain('H_bb vs H_surface');
  });

  it('renders the no-session warning', async () => {
    installFetch();
    const screen = await render(<DiscoveryRigorPanel sessionId={undefined} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Select or create a campaign session');
  });

  it('derives rivals from the frontier when no hypotheses exist', async () => {
    installFetch({ preregs: [] });
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      const path = new URL(String(input)).pathname;
      if (path.endsWith('/stats/alpha-wealth')) return json({ ok: true, alpha_wealth: WEALTH });
      if (path.endsWith('/preregistrations')) return json({ ok: true, preregistrations: [] });
      if (path.endsWith('/discovery-loop/frontier')) return json({ ok: true, frontier: FRONTIER });
      if (path.endsWith('/hypotheses')) return json({ hypotheses: [] });
      return json({ ok: true });
    });
    const screen = await render(<DiscoveryRigorPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('H_bb vs H_baseline');
  });
});

describe('DiscoveryRigorPanel preregistration and EIG', () => {
  it('validates alpha and shots, then commits a preregistration', async () => {
    const calls = installFetch();
    const screen = await render(<DiscoveryRigorPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Commit Ed25519 Preregistration');
    await userEvent.fill(fieldByLabel(screen.container, 'Alpha budget')!, '2');
    await userEvent.click(buttonByText(screen.container, 'Commit Ed25519 Preregistration')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('alpha_budget must be in (0, 1)');
    await userEvent.fill(fieldByLabel(screen.container, 'Alpha budget')!, '0.05');
    await userEvent.fill(fieldByLabel(screen.container, 'Decoder')!, 'bplsd');
    await userEvent.fill(fieldByLabel(screen.container, 'Shots')!, '4');
    await userEvent.click(buttonByText(screen.container, 'Commit Ed25519 Preregistration')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('shots must be >= 16');
    await userEvent.fill(fieldByLabel(screen.container, 'Shots')!, '2000');
    await userEvent.click(buttonByText(screen.container, 'Commit Ed25519 Preregistration')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Committed Ed25519-sealed preregistration pre_new');
    const post = calls.find((c) => c.method === 'POST' && c.path.endsWith('/preregistrations'));
    expect(post?.body).toMatchObject({ alpha_budget: 0.05, protocol_spec: { shots: 2000 } });
  });

  it('runs EIG selection and surfaces a trust warning', async () => {
    installFetch({ eigWarning: true });
    const screen = await render(<DiscoveryRigorPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Run EIG Rival Selection');
    await expect.poll(() => screen.container.textContent ?? '').toContain('1 measured EIG candidate');
    expect(screen.container.textContent).toContain('residual');
    await userEvent.click(buttonByText(screen.container, 'Run EIG Rival Selection')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('EIG selected exp_matched');
    expect(screen.container.textContent).toContain('Discriminates H_bb vs H_surface');
    expect(screen.container.textContent).toContain('Simulator calibration drift above tolerance');
  });
});

describe('DiscoveryRigorPanel advanced audits', () => {
  it('records an e-GAI test, protocol diff, confirmatory check and e-BH', async () => {
    installFetch();
    const screen = await render(<DiscoveryRigorPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Advanced P2/P3 Audits');
    await openAudits(screen.container);
    await userEvent.click(buttonByText(screen.container, 'Record e-GAI Test')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Enter valid e_value');
    await userEvent.fill(fieldByLabel(screen.container, 'e-value')!, '5');
    await userEvent.fill(fieldByLabel(screen.container, 'α spend')!, '0.01');
    await userEvent.click(buttonByText(screen.container, 'Record e-GAI Test')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Recorded e-GAI test');
    expect(screen.container.textContent).toContain('Alpha-Wealth e-GAI Step');
    await userEvent.click(buttonByText(screen.container, 'Protocol Diff')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Protocol diff checked against pre_1');
    await userEvent.click(buttonByText(screen.container, 'Confirmatory Check')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Confirmatory claim gate evaluated');
    const verdict = screen.container.querySelector('[data-testid="rigor-audit-output"]')?.textContent ?? '';
    expect(verdict).toContain('verdict');
    expect(verdict).toContain('25');
    expect(verdict).not.toContain('{"');
    await userEvent.fill(fieldByLabel(screen.container, 'e-BH e-values (comma-separated)')!, 'x');
    await userEvent.click(buttonByText(screen.container, 'Run e-BH FDR')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Enter comma-separated non-negative e-values');
    await userEvent.fill(fieldByLabel(screen.container, 'e-BH e-values (comma-separated)')!, '1, 2, x');
    await userEvent.click(buttonByText(screen.container, 'Run e-BH FDR')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Evaluated e-BH across 2 e-values');
  });

  it('synthesizes contradictions, converts reviews to tasks and runs the taste audit', async () => {
    installFetch();
    const screen = await render(<DiscoveryRigorPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Advanced P2/P3 Audits');
    await openAudits(screen.container);
    await userEvent.click(buttonByText(screen.container, 'Synthesize Contradictions')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Synthesized 2 discriminating experiment spec');
    await userEvent.fill(fieldByLabel(screen.container, 'Peer-review critique')!, 'The energy is not attributable');
    await userEvent.click(buttonByText(screen.container, 'Review → Tasks')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Converted review critique into 2 actionable task');
    const judge = screen.container.querySelector('textarea') as HTMLTextAreaElement;
    await userEvent.fill(judge, 'not-json');
    await userEvent.click(buttonByText(screen.container, 'Run Taste Audit')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Judge cases must be valid JSON');
    await userEvent.fill(judge, JSON.stringify(Array.from({ length: 10 }, (_, i) => ({
      id: `c${i + 1}`, chosen: i % 2 === 0 ? 'A' : 'B', a_position: i % 2 === 0 ? 'first' : 'second',
      a_labeled_expert: true, human_choice: i % 2 === 0 ? 'A' : 'B',
    }))));
    await userEvent.click(buttonByText(screen.container, 'Run Taste Audit')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Judge calibration taste audit completed');
    expect(screen.container.textContent).toContain('Automated Judge Taste Audit');
  });

  it('refuses a protocol diff before any preregistration exists', async () => {
    installFetch({ preregs: [] });
    const screen = await render(<DiscoveryRigorPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Advanced P2/P3 Audits');
    await openAudits(screen.container);
    await userEvent.click(buttonByText(screen.container, 'Protocol Diff')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Commit a preregistration first');
  });
});
