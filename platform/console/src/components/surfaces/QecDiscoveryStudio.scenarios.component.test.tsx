import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { QecDiscoveryStudio } from './QecDiscoveryStudio';
import type { Job } from '@/types';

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

function makeJob(id: string, jobType: string, result: Record<string, unknown>): Job {
  return {
    id,
    session_id: 's1',
    status: 'completed',
    job_type: jobType,
    params_json: {},
    result_json: result,
    created_at: '2026-12-01T00:00:00Z',
    completed_at: '2026-12-01T00:01:00Z',
  } as unknown as Job;
}

const JOBS: Job[] = [
  makeJob('job-code-1', 'qec_code_eval', {
    code_name: 'steane_7_1_3', n: 7, k: 1, d: 3, d_kind: 'proved', fom: 1.29,
    decomposable: false, catalog_known: true, catalog_match: 'steane_7_1_3',
    canonical_hash: 'hash-1',
    certificate: {
      proof_scope: 'full_logical_group', logical_group_size: 63,
      witness_x_support: [0, 1, 2], witness_z_support: [3, 4, 5], witness_sha256: 'abc123def456',
    },
    drat_certificate: { proof_sha256: 'drat-999' },
    codetables_bound: { status: 'matched' },
    independent_distance_check: 'proved_agreement',
  }),
  makeJob('job-code-2', 'qec_distance', {
    code_name: 'bb_72_12_6', n: 72, k: 12, best_fom: 6, best_code_name: 'bb_72_12_6',
    independent_distance: { kind: 'proved', agrees: true },
  }),
  makeJob('job-mem-1', 'qec_memory_sim', {
    code_name: 'surface_d3', ler: 0.0166, ci_low: 0.0134, ci_high: 0.0205, ci_level: 0.95,
    d_circ: 3, decoder: 'pymatching', decoder_latency_us: 14.2,
    noise: { name: 'heron_cal', calibration_snapshot_id: 'cal_8f65', p_2q: 0.0018, p_meas: 0.011, is_held_out: true },
  }),
  makeJob('job-camp-a', 'qec_campaign_a', { best_code_name: 'weight5_bb', n: 18, k: 4, d: 3, best_fom: 2, promoted: true }),
  makeJob('job-camp-b', 'qec_campaign_b', { best_code_name: 'weight5_bb', n: 18, k: 4, best_ler: 0.059 }),
  makeJob('job-magic', 'qec_magic_state_search', { code_name: 'reed_muller', n: 15, k: 1, d: 3, gamma: 2.465, verified: true }),
];

const RUNS = [
  {
    run_id: 'qec_run_1', experiment_key: 'expkey-1', code_family: 'surface', n: 9, k: 1, d_proved: 3, schedule_id: 'sched-1',
    decoder: 'pymatching', noise_model: 'si1000', p_physical: 0.003, rounds: 2, basis: 'z',
    shots: 1000, logical_error_rate: 0.0123, errors: 12, ci_low: 0.0069, ci_high: 0.0216,
    ci_level: 0.95, execution_status: 'completed', measurement_status: 'measured',
    scientific_outcome: 'ok', runtime_s: 0.5, claimable: false, claim_policy_version: 'kubona.qec.claimability/v1',
  },
  {
    run_id: 'qec_run_2', experiment_key: 'expkey-2', code_family: 'bb', n: 72, k: 12, d_proved: 6, schedule_id: 'sched-2',
    decoder: 'bplsd', noise_model: 'si1000', p_physical: 0.001, rounds: 0, basis: 'x',
    shots: 0, logical_error_rate: 0, errors: 0, ci_low: 0, ci_high: 0, ci_level: 0.99,
    execution_status: 'completed', measurement_status: 'measured',
    scientific_outcome: 'ok', runtime_s: 0, claimable: false, claim_policy_version: 'kubona.qec.claimability/v1',
  },
];

const CLAIMS = [
  {
    claim_id: 'claim-candidate-1', status: 'candidate', code_name: 'steane_7_1_3', summary: 'Draft claim',
    artifact_sha256: 'artifact-1', gates_digest: 'gates-1',
  },
  { claim_id: 'claim-verified-1', status: 'verified', code_name: 'bb_72', summary: 'Verified claim' },
  { claim_id: 'claim-claimed-1', status: 'claimed', code_name: 'surface' },
  { claim_id: 'claim-retracted-1', status: 'retracted', code_name: 'old' },
];

function installFetch(options: {
  claims?: typeof CLAIMS;
  experiment?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  hwt?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  lint?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  createClaim?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  sign?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  revert?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  notebookGet?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  notebookPost?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  spool?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  runs?: typeof RUNS;
  proofTools?: ReturnType<typeof ok> | ReturnType<typeof bad>;
} = {}) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, body });
    if (url.pathname === '/api/qec/runs' && method === 'GET') { const runs = options.runs ?? RUNS; return ok({ ok: true, count: runs.length, runs }); }
    if (url.pathname === '/api/qec/runs/proof-tools' && method === 'GET') {
      return options.proofTools ?? ok({
        ok: true, schema: 'kubona.qec.proof_tools/v1',
        solver_available: false, checker_available: false, proof_verification_available: false,
        solver: null, checker: null, status: 'solver_unavailable',
        required: ['cadical or kissat', 'drat-trim'], missing: ['cadical or kissat', 'drat-trim'],
        remediation: 'Install cadical or kissat and drat-trim in the bridge host/container; proofs remain obligation_only.',
      });
    }
    if (/^\/api\/jobs\/[^/]+$/.test(url.pathname)) {
      return ok({ job: { ...JOBS[0], id: url.pathname.split('/').pop(), status: 'completed' } });
    }
    if (url.pathname === '/api/experiments') {
      return options.experiment ?? ok({ job: { ...JOBS[0], id: 'job-new-1', status: 'queued' } });
    }
    if (url.pathname === '/api/qec/have-we-tried') {
      return options.hwt ?? ok({
        result: {
          experiment_key: 'key-abcdef123456',
          exact_matches: [{ run_id: 'run-exact-1', logical_error_rate: 0.01, scientific_outcome: 'ok' }],
          near_matches: [{ run: { run_id: 'run-near-1' }, diff_fields: ['rounds', 'basis'] }],
          text_matches: [{ run_id: 'run-text-1' }],
        },
      });
    }
    if (/^\/api\/qec\/runs\/[^/]+\/verify-proof$/.test(url.pathname) && method === 'POST') {
      return ok({ ok: true, run_id: 'qec_run_steane', proof_verified: false, status: 'solver_unavailable',
        proof_sha256: null, solver: null, checker: null, error: 'caDiCaL/Kissat not installed',
        audit_record_id: 'prov-9', audit_record_hash: 'h'.repeat(64), audit_event_id: 9 });
    }
    if (/^\/api\/qec\/runs\/[^/]+\/card$/.test(url.pathname) && method === 'POST') {
      return ok({ ok: true, card: {
        schema: 'kubona.qec.benchmark_card/v1', run_id: 'qec_run_1', claimable: false,
        claim_policy_version: 'kubona.qec.claimability/v1', signed: true,
        card_sha256: 'c'.repeat(64), generated_at: '2026-12-23T00:00:00Z',
      } });
    }
    if (url.pathname === '/api/qec/report-lint') {
      return options.lint ?? ok({
        ok: false, claims_checked: 2, violation_count: 1,
        violations: [{ line: 3, reason: 'threshold without run_id', text: 'we beat the threshold of 1e-3 easily' }],
      });
    }
    if (url.pathname === '/api/qec/spool/ingest') return options.spool ?? ok({ ok: true, anchored: 3 });
    if (url.pathname === '/api/qec/notebook' && method === 'GET') {
      return options.notebookGet ?? ok({
        ok: true, campaign_id: 's1',
        entries: [
          { entry_id: 'nb-1', entry_type: 'decision', author: 'researcher', body: 'Run the d=5 surface next', evidence_run_ids: ['qec_run_1'], created_at: '2026-12-01T00:00:00Z' },
          { entry_id: 'nb-2', entry_type: 'observation', author: 'reviewer', body: 'LER moved down' },
        ],
      });
    }
    if (url.pathname === '/api/qec/notebook' && method === 'POST') {
      return options.notebookPost ?? ok({ entry: { entry_id: 'nb-new', entry_type: 'observation', author: 'researcher', body: 'x', created_at: '2026-12-01T00:00:00Z' } });
    }
    if (url.pathname === '/api/sessions/s1/discovery-claims' && method === 'GET') {
      return ok({ claims: options.claims ?? CLAIMS });
    }
    if (url.pathname === '/api/sessions/s1/discovery-claims' && method === 'POST') {
      return options.createClaim ?? ok({ claim: { claim_id: 'claim-new', status: 'candidate' } });
    }
    if (/^\/api\/sessions\/s1\/discovery-claims\/[^/]+\/sign$/.test(url.pathname)) {
      return options.sign ?? ok({ claim: { claim_id: 'claim-candidate-1', status: 'verified' } });
    }
    if (url.pathname === '/api/sessions/s1/discovery-claims/reverify') {
      return options.revert ?? ok({ results: [{ claim_id: 'claim-candidate-1', status: 'verified' }] });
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

function buttonByExactText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase() === text.toLowerCase()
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

function byPlaceholder(container: HTMLElement, placeholder: string): HTMLInputElement | HTMLTextAreaElement | null {
  return container.querySelector(`[placeholder="${placeholder}"]`) as HTMLInputElement | HTMLTextAreaElement | null;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('QecDiscoveryStudio frontier and runs', () => {
  it('renders run KPIs, the settled runs table and the noise plot', async () => {
    installFetch();
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Authoritative qec_runs');
    const text = screen.container.textContent ?? '';
    expect(text).toContain('qec_run_1');
    expect(text).toContain('distance proof');
    expect(text).toContain('ms/shot');
    expect(text).toContain('Gate-7 Claims · Held-Out Cal');
    const noiseTab = screen.getByRole('tab', { name: /Noise Space/ });
    await userEvent.click(noiseTab);
    await new Promise((resolve) => setTimeout(resolve, 20));
    const selected = Array.from(screen.container.querySelectorAll('[role="tab"][aria-selected="true"]')).map((el) => el.textContent ?? '');
    expect(selected.join(' ')).toContain('Noise Space');
  });

  it('selects a settled job, uses a run in Gate-7 and lints a run', async () => {
    installFetch();
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('qec_run_1');
    const inspect = buttonsByText(screen.container, 'Inspect')[0];
    await userEvent.click(inspect!);
    await new Promise((resolve) => setTimeout(resolve, 20));
    await userEvent.click(buttonByExactText(screen.container, 'Gate-7')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Gate-7 evidence run');
    await userEvent.click(buttonByText(screen.container, 'Frontier & qec_runs')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Lint Run');
    await userEvent.click(buttonsByText(screen.container, 'Lint Run')[0]!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('VIOLATION');
    expect(screen.container.textContent).toContain('threshold without run_id');
  });

  it('dispatches the preset rails', async () => {
    const calls = installFetch();
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Frontier QEC Discovery Rail');
    for (const preset of ['Steane', 'Campaign B', 'Campaign A', 'Magic']) {
      const button = buttonByText(screen.container, preset);
      expect(button, preset).toBeTruthy();
      await userEvent.click(button!);
      await expect.poll(() => screen.container.textContent ?? '').toContain('settled and persisted');
      await new Promise((resolve) => setTimeout(resolve, 10));
    }
    expect(calls.filter((c) => c.path === '/api/experiments').length).toBeGreaterThanOrEqual(4);
  });

  it('reports a refused preset dispatch', async () => {
    installFetch({ experiment: bad(422, { message: 'budget policy refuses dispatch' }) });
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Steane');
    await userEvent.click(buttonByText(screen.container, 'Steane')!);
    await new Promise((resolve) => setTimeout(resolve, 20));
  });

  it('builds a custom memory experiment and refuses an invalid CSS pair', async () => {
    const calls = installFetch();
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Custom QEC Builder');
    await userEvent.click(buttonByText(screen.container, 'Custom QEC Builder')!);
    await expect.poll(() => screen.container.querySelector('[data-testid="custom-qec-builder"]')).toBeTruthy();
    await userEvent.click(buttonByText(screen.container, 'Run Custom QEC Experiment')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('settled and persisted');
    await userEvent.selectOptions(fieldByLabel(screen.container, 'Family') as HTMLSelectElement, 'custom_css');
    await userEvent.click(buttonByText(screen.container, 'Run Custom QEC Experiment')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('binary matrices');
    expect(calls.some((c) => c.path === '/api/experiments')).toBe(true);
  });
});

describe('QecDiscoveryStudio preflight', () => {
  it('checks have_we_tried and lints a report', async () => {
    const calls = installFetch();
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Pre-Flight & Report Linter');
    await userEvent.click(buttonByText(screen.container, 'Pre-Flight & Report Linter')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Pre-Flight have_we_tried Deduplication');
    await userEvent.fill(fieldByLabel(screen.container, 'Code Hash / Name')!, 'hash-1');
    await userEvent.fill(fieldByLabel(screen.container, 'FTS5 Query (optional)')!, 'steane');
    await userEvent.click(buttonByText(screen.container, 'Check have_we_tried')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Exact matches: 1');
    expect(screen.container.textContent).toContain('NEAR run-near-1');
    await userEvent.fill(fieldByLabel(screen.container, 'QEC report markdown')!, '# report');
    await userEvent.click(buttonByText(screen.container, 'Lint Report Markdown')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('1 VIOLATION(S)');
    const hwt = calls.find((c) => c.path === '/api/qec/have-we-tried');
    expect(hwt?.body).toMatchObject({ code_canonical_hash: 'hash-1', text_query: 'steane' });
  });

  it('surfaces warning-only report lint as REVIEW WARNINGS, never an unqualified PASS', async () => {
    installFetch({
      lint: ok({
        ok: true, claims_checked: 0, violation_count: 0, violations: [],
        warnings: ['numeric QEC terms found on 1 line(s) but no recognized claim pattern matched; claims_checked=0'],
        ignored_numeric_lines: 1,
        parsed_claims: [],
        suggestions: [{ line: 1, text: 'Measured LER 0.0117', suggested: 'LER = 0.0117 run_id = <recorded qec_run_id>' }],
      }),
    });
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Pre-Flight & Report Linter');
    await userEvent.click(buttonByText(screen.container, 'Pre-Flight & Report Linter')!);
    await userEvent.click(buttonByText(screen.container, 'Lint Report Markdown')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('REVIEW WARNINGS');
    const box = screen.container.querySelector('[data-testid="report-lint-result"]') as HTMLElement;
    expect(box.textContent).toContain('numeric QEC terms found');
    expect(box.textContent).toContain('claims checked: 0');
    expect(box.querySelector('[data-testid="report-lint-warnings"]')).not.toBeNull();
    expect(box.querySelector('[data-testid="report-lint-suggestions"]')?.textContent ?? '').toContain('LER = 0.0117 run_id = <recorded qec_run_id>');
  });

  it('reports a refused have_we_tried and a clean lint', async () => {
    installFetch({
      hwt: bad(503, { message: 'search index unavailable' }),
      lint: ok({ ok: true, claims_checked: 3, violation_count: 0, violations: [], warnings: [], ignored_numeric_lines: 0 }),
    });
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Pre-Flight & Report Linter');
    await userEvent.click(buttonByText(screen.container, 'Pre-Flight & Report Linter')!);
    await userEvent.click(buttonByText(screen.container, 'Check have_we_tried')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('search index unavailable');
    await userEvent.click(buttonByText(screen.container, 'Lint Report Markdown')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('PASS');
    expect(screen.container.textContent).toContain('claims checked: 3');
  });

  it('downloads a signed benchmark card and reports its verification metadata', async () => {
    const calls = installFetch();
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 10000 }).toContain('qec_run_1');
    const cardBtn = Array.from(screen.container.querySelectorAll('button')).find((b) => /Signed card/.test(b.textContent ?? '')) as HTMLButtonElement;
    expect(cardBtn).toBeTruthy();
    await userEvent.click(cardBtn);
    await expect.poll(() => calls.some((c) => c.method === 'POST' && /\/api\/qec\/runs\/qec_run_1\/card$/.test(c.path)), { timeout: 5000 }).toBe(true);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toMatch(/Benchmark card .* signed Ed25519/);
  });
});


  it('renders non-claimable qec_runs rows with resolved d_circ and DRAT obligation status/download', async () => {
    const calls = installFetch({ runs: [RUNS[0], {
      ...RUNS[0], run_id: 'qec_run_steane', n: 7, k: 1, d_proved: 3, code_family: 'steane',
      claimable: false, claim_policy_version: 'kubona.qec.claimability/v1',
    }] });
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={[{
      ...makeJob('job-obligation', 'qec_code_eval', {
        code_name: 'steane_7_1_3', n: 7, k: 1, d: 3, d_kind: 'proved', fom: 1.29,
        claimable: false, drat_proof_obligation: {
          schema: 'kubona-drat-proof-obligation-bundle-v2', proof_status: 'obligation_only', proof_verified: false,
          proof_sha256: null, dimacs_cnf: 'p cnf 1 1', claim_id: 'steane',
        },
      }),
    }]} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 10000 }).toContain('not claimable');
    expect(screen.container.textContent ?? '').toContain('kubona.qec.claimability/v1');
    expect(screen.container.textContent ?? '').toContain('[[9, 1, 3]] proved');
    expect(screen.container.textContent ?? '').toContain('DRAT');
    expect(screen.container.textContent ?? '').toContain('obligation_only');
    expect(screen.container.textContent ?? '').toContain('Download DRAT Proof Obligation');
    expect(screen.container.querySelector('[data-testid="qec-runs"]')).toBeNull();
    const verifyBtn = Array.from(screen.container.querySelectorAll('button')).find((b) => /Verify DRAT proof on server/.test(b.textContent ?? '')) as HTMLButtonElement;
    expect(verifyBtn).toBeTruthy();
    expect(verifyBtn.disabled).toBe(false);
    await userEvent.click(verifyBtn);
    await expect.poll(() => screen.container.querySelector('[data-testid="qec-proof-tools"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('obligation_only');
    expect(screen.container.querySelector('[data-testid="qec-proof-tools"]')?.textContent ?? '').toContain('drat-trim');
    expect(screen.container.querySelector('[data-testid="qec-proof-tools"]')?.textContent ?? '').toContain('Remediation');
    await expect.poll(() => screen.container.querySelector('[data-testid="qec-proof-verification"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('verified=false');
    expect(screen.container.querySelector('[data-testid="qec-proof-verification"]')?.textContent ?? '').toContain('solver_unavailable');
    const verifyCall = calls.find((c) => c.method === 'POST' && /\/verify-proof$/.test(c.path));
    expect(verifyCall?.body?.bundle).toMatchObject({ schema: 'kubona-drat-proof-obligation-bundle-v2' });
    expect(screen.container.querySelector('[data-testid="qec-proof-verification"]')?.textContent ?? '').not.toContain('verified=true');
  });

  it('shows available DRAT solver/checker tooling from the proof-tools endpoint', async () => {
    installFetch({ proofTools: ok({
      ok: true, schema: 'kubona.qec.proof_tools/v1',
      solver_available: true, checker_available: true, proof_verification_available: true,
      solver: 'cadical', checker: 'drat-trim', status: 'available',
      required: ['cadical or kissat', 'drat-trim'], missing: [], remediation: '',
    }) });
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.querySelector('[data-testid="qec-proof-tools"]')?.textContent ?? '', { timeout: 10000 })
      .toContain('Proof verification toolchain available');
    expect(screen.container.querySelector('[data-testid="qec-proof-tools"]')?.textContent ?? '').toContain('cadical + drat-trim');
  });

describe('QecDiscoveryStudio gate-7 claims', () => {
  it('renders every claim state and promotes a candidate', async () => {
    const calls = installFetch();
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Two-Speed Gate-7 (4)');
    await userEvent.click(buttonByText(screen.container, 'Two-Speed Gate-7')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('CANDIDATE');
    expect(screen.container.textContent).toContain('VERIFIED');
    expect(screen.container.textContent).toContain('CLAIMED');
    expect(screen.container.textContent).toContain('RETRACTED');
    await userEvent.click(buttonByText(screen.container, 'Promote → Verified')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('promoted to VERIFIED');
    expect(calls.some((c) => c.path.endsWith('/claim-candidate-1/sign') && c.body?.status === 'verified')).toBe(true);
  });

  it('re-verifies claims and creates a new one from the selected run', async () => {
    const calls = installFetch();
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Two-Speed Gate-7 (4)');
    await userEvent.click(buttonByText(screen.container, 'Two-Speed Gate-7')!);
    await userEvent.click(buttonByText(screen.container, 'Re-Verify All Claims')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Re-verified 1 discovery claim');
    await userEvent.fill(byPlaceholder(screen.container, 'Eval job ID (qec_code_eval)')!, 'job-code-1');
    await userEvent.fill(byPlaceholder(screen.container, 'Evidence summary + CI')!, 'Held-out seeds agree at 2 sigma.');
    await userEvent.click(buttonByText(screen.container, 'Create Claim')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('derived server-side');
    const post = calls.find((c) => c.method === 'POST' && c.path === '/api/sessions/s1/discovery-claims');
    expect(post?.body).toMatchObject({ summary: 'Held-out seeds agree at 2 sigma.' });
    await userEvent.click(buttonByText(screen.container, 'Frontier & qec_runs')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('G6 Independent Repro');
  });

  it('refuses a manual signature through the backend error', async () => {
    installFetch({ sign: bad(401, { message: 'signature does not verify' }) });
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Two-Speed Gate-7 (4)');
    await userEvent.click(buttonByText(screen.container, 'Two-Speed Gate-7')!);
    await userEvent.click(buttonsByText(screen.container, 'Manual Hex Sign')[0]!);
    await expect.poll(() => byPlaceholder(screen.container, 'Ed25519 signature hex (128 hex chars)')).toBeTruthy();
    await userEvent.fill(byPlaceholder(screen.container, 'Operator Ed25519 pubkey hex (64 hex chars)')!, 'aa');
    await userEvent.fill(byPlaceholder(screen.container, 'Ed25519 signature hex (128 hex chars)')!, 'bb');
    await userEvent.click(buttonByText(screen.container, 'Submit Signature')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('signature does not verify');
  });

  it('shows the empty Gate-7 state and requires an eval job id', async () => {
    installFetch({ claims: [] });
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={[]} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Two-Speed Gate-7 (0)');
    await userEvent.click(buttonByText(screen.container, 'Two-Speed Gate-7')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('No Gate-7 discovery claims');
    await userEvent.click(buttonByText(screen.container, 'Create Claim')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Run or specify a settled qec_code_eval job ID');
  });
});

describe('QecDiscoveryStudio notebook and spool', () => {
  it('renders notebook entries and appends a new observation', async () => {
    const calls = installFetch();
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Campaign Notebook (2)');
    await userEvent.click(buttonByText(screen.container, 'Campaign Notebook')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Run the d=5 surface next');
    expect(screen.container.textContent).toContain('evidence: qec_run_1');
    await userEvent.click(buttonByText(screen.container, 'Append Entry')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Enter notebook entry text before appending');
    await userEvent.fill(byPlaceholder(screen.container, 'Record an immutable scientific observation, decision, or lesson candidate…')!, 'd=5 reduced LER');
    await userEvent.selectOptions(fieldByLabel(screen.container, 'Notebook entry type') as HTMLSelectElement, 'decision');
    await userEvent.click(buttonByText(screen.container, 'Append Entry')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Appended immutable entry');
    const post = calls.find((c) => c.method === 'POST' && c.path === '/api/qec/notebook');
    expect(post?.body).toMatchObject({ entry_type: 'decision', body: 'd=5 reduced LER' });
  });

  it('ingests an air-gapped spool and renders an empty notebook state', async () => {
    const calls = installFetch({ notebookGet: ok({ ok: true, campaign_id: 's1', entries: [] }) });
    const screen = await render(<QecDiscoveryStudio sessionId="s1" jobs={JOBS} onRefresh={async () => {}} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Campaign Notebook (0)');
    await userEvent.click(buttonByText(screen.container, 'Campaign Notebook')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Campaign notebook is empty');
    await userEvent.fill(byPlaceholder(screen.container, 'spools/run_offline_001.jsonl')!, 'spools/run_offline_001.jsonl');
    await userEvent.click(buttonByText(screen.container, 'Ingest Spool')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Ingested air-gapped spool');
    expect(calls.some((c) => c.path === '/api/qec/spool/ingest' && c.body?.spool_path === 'spools/run_offline_001.jsonl')).toBe(true);
  });
});
