import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { BioAlignStudio } from './BioAlignStudio';
import { sampleBioPdb } from '@/lib/bioalign';
import type { Job } from '@/types';

type Call = { method: string; path: string; body?: Record<string, unknown> };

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

function makeResult(overrides: Record<string, unknown> = {}) {
  const pairs = [
    { query: '1', target: '2' },
    { query: '2', target: '3' },
    { query: '3', target: '4' },
    { query: '4', target: '5' },
    { query: '9', target: '10' },
    { query: '10', target: '11' },
  ];
  const hit = {
    rank: 1,
    query_id: 'query',
    target_id: 'target-1',
    tm_score: 0.79,
    tm_score_target: 0.82,
    rmsd: 1.98,
    aligned_residues: pairs.length,
    sequence_identity: 0.5,
    coverage: 0.92,
    query_coverage: 0.92,
    target_coverage: 0.95,
    query_length: 18,
    target_length: 18,
    query_range: { start: '1', end: '18' },
    target_range: { start: '1', end: '18' },
    rotation: [[1, 0, 0], [0, 1, 0], [0, 0, 1]],
    translation: [0, 0, 0],
    pairs,
    blocks: [],
    iterations: 3,
    descriptor: 'kubona-tmalign-style-v1',
  };
  return {
    success: true,
    kind: 'bio_align',
    mode: 'align',
    algorithm: {
      name: 'kubona-bioalign-tmalign-style',
      version: '1.0.0',
      deterministic: true,
      z_score: null,
      z_score_note: 'via-align Z-score is not reproduced.',
      tm_d0_formula: 'd0',
      tm_score_normalization: 'query',
    },
    evidence_class: 'computational_structure_alignment',
    experimental_validation: 'not_assessed',
    claimable: false,
    measured: false,
    hardware: false,
    discovery_claim: false,
    epistemic_note: 'A structural hit is a computational lead, not an experimental discovery.',
    query: { id: 'query', format: 'pdb', chain: 'A', residues_total: 18, residues_considered: 18, predicted_model: false, source_sha256: 'q-sha', warnings: [], confidence_mask: {} },
    targets: [{ id: 'target-1', format: 'pdb', chain: 'B', residues_total: 18, residues_considered: 18, predicted_model: false, source_sha256: 't-sha', warnings: [], confidence_mask: {} }],
    hits: [hit],
    best: hit,
    hit_count_total: 1,
    top_k: 8,
    input_sha256: 'input-sha-1234567890',
    limitations: ['C-alpha structural alignment only.'],
    ...overrides,
  };
}

function makeJob(id: string, status: string, result?: unknown): Job {
  return {
    id,
    session_id: 's1',
    status,
    job_type: 'bio_align',
    params_json: {},
    result_json: result as Job['result_json'],
    created_at: '2026-12-18T18:17:03Z',
    completed_at: status === 'COMPLETED' ? '2026-12-18T18:17:05Z' : '',
  };
}

function installFetch(options: {
  submit: (body: Record<string, unknown>) => ReturnType<typeof json>;
  poll: (callIndex: number) => ReturnType<typeof json>;
  extra?: (call: Call) => ReturnType<typeof json> | null;
}) {
  const calls: Call[] = [];
  let pollCount = 0;
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const parsed = new URL(String(url));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
    const call = { method, path: parsed.pathname, body };
    calls.push(call);
    if (method === 'POST' && parsed.pathname === '/api/experiments') return options.submit(body ?? {});
    if (method === 'GET' && parsed.pathname.startsWith('/api/jobs/')) {
      const result = options.poll(pollCount);
      pollCount += 1;
      return result;
    }
    const extra = options.extra?.(call);
    if (extra) return extra;
    return json({ message: 'not found' }, 404);
  });
  return calls;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('BioAlignStudio in a real browser', () => {
  it('starts without a fabricated observation; loads the synthetic demo, runs, links blocks, and exposes the evidence gate', async () => {
    let submitted: Record<string, unknown> | null = null;
    const calls = installFetch({
      submit: (body) => {
        submitted = body;
        return json({ job: makeJob('job-bio-align-1', 'JOB_STATUS_QUEUED') }, 201);
      },
      poll: () => json({ job: makeJob('job-bio-align-1', 'JOB_STATUS_COMPLETED', makeResult()) }),
    });
    const screen = await render(<BioAlignStudio sessionId="s1" jobs={[]} />);
    expect(screen.container.textContent ?? '').toContain('No computational observation yet');
    expect((screen.getByRole('button', { name: /Run BioAlign/ }).element() as HTMLButtonElement).disabled).toBe(true);

    await screen.getByRole('button', { name: /Load synthetic helix demo/ }).click();
    expect((screen.getByLabelText('Query structure (PDB or mmCIF)').element() as HTMLTextAreaElement).value).toContain('KUBONA SYNTHETIC HELIX DEMO');
    expect(screen.container.textContent ?? '').toContain('18 Cα');
    expect((screen.getByRole('button', { name: /Run BioAlign/ }).element() as HTMLButtonElement).disabled).toBe(false);

    await screen.getByRole('button', { name: /Run BioAlign/ }).click();
    await expect.poll(() => calls.some((call) => call.method === 'POST' && call.path === '/api/experiments')).toBe(true);
    const postBody = calls.find((call) => call.method === 'POST' && call.path === '/api/experiments')?.body ?? {};
    expect(postBody.session_id).toBe('s1');
    const spec = postBody.spec as Record<string, unknown>;
    expect(spec.kind).toBe('bio_align');
    expect(spec.mode).toBe('align');
    expect(spec.include_pairs).toBe(true);
    expect(spec.mask_low_confidence).toBe(true);
    expect((spec.query as Record<string, unknown>).id).toBe('query');
    expect((spec.target as Record<string, unknown>).id).toBe('target-1');
    expect(typeof (spec.query as Record<string, unknown>).data).toBe('string');
    expect((submitted as Record<string, unknown> | null)?.session_id).toBe('s1');

    await expect.poll(() => screen.container.textContent ?? '', { timeout: 15000 }).toContain('similarity, not proof');
    const text = screen.container.textContent ?? '';
    expect(text).toContain('0.7900');
    expect(text).toContain('0.8200');
    expect(text).toContain('1.980 Å');
    expect(text).toContain('claimable=false');
    expect(text).toContain('measured=false');
    expect(text).toContain('experimental_validation=not_assessed');
    expect(text).toContain('Experimental finding');
    expect(text).toContain('No Z-score');
    expect(text).toContain('Copy validation brief');
    expect(text).toContain('NOT A DISCOVERY');
    expect(text).not.toContain('LER 0.0000');

    // Linked alignment block buttons update the focus readout and highlight state.
    const block2 = screen.getByRole('button', { name: /B2 · 2 pairs/ });
    await block2.click();
    await expect.poll(() => screen.container.querySelector('[data-testid="bio-residue-focus"]')?.textContent ?? '').toContain('residue 9');
    expect(block2.element().getAttribute('aria-pressed')).toBe('true');

    // Viewer is keyboard focusable and announces its linked-view role.
    const svg = screen.container.querySelector('svg[aria-label*="Interactive C-alpha structure viewer"]');
    expect(svg).not.toBeNull();
    expect(svg?.getAttribute('tabindex')).toBe('0');
  });

  it('supports ranked search, adds a target, and switches the active lead', async () => {
    const calls = installFetch({
      submit: () => json({ job: makeJob('job-bio-search-1', 'JOB_STATUS_QUEUED') }, 201),
      poll: () => {
        const base = makeResult({ mode: 'search' });
        const first = base.hits[0];
        const second = { ...first, rank: 2, target_id: 'target-2', tm_score: 0.61, tm_score_target: 0.63, rmsd: 2.4, aligned_residues: 5 };
        return json({
          job: makeJob('job-bio-search-1', 'JOB_STATUS_COMPLETED', {
            ...base,
            targets: [
              ...base.targets,
              { id: 'target-2', format: 'pdb', chain: 'C', residues_total: 18, residues_considered: 18, predicted_model: false, source_sha256: 't2-sha', warnings: [], confidence_mask: {} },
            ],
            hits: [first, second],
            best: first,
            hit_count_total: 2,
            mode: 'search',
          }),
        });
      },
    });
    const screen = await render(<BioAlignStudio sessionId="s1" jobs={[]} />);
    await screen.getByRole('button', { name: /Load synthetic helix demo/ }).click();
    await screen.getByRole('radio', { name: /Search/ }).click();
    expect(screen.getByLabelText('Target 1 structure (PDB or mmCIF)')).toBeTruthy();
    await screen.getByRole('button', { name: /Add target/ }).click();
    await screen.getByLabelText('Target 2 structure (PDB or mmCIF)').fill(sampleBioPdb('C', 0, 18, 5));

    await screen.getByRole('button', { name: /Run BioAlign/ }).click();
    await expect.poll(() => calls.some((call) => call.method === 'POST' && call.path === '/api/experiments')).toBe(true);
    const spec = (calls.find((call) => call.method === 'POST' && call.path === '/api/experiments')?.body?.spec ?? {}) as Record<string, unknown>;
    expect(spec.mode).toBe('search');
    expect(Array.isArray(spec.targets)).toBe(true);
    expect((spec.targets as unknown[]).length).toBe(2);

    await expect.poll(() => screen.container.textContent ?? '', { timeout: 15000 }).toContain('similarity, not proof');
    expect(screen.container.querySelector('[data-testid="bio-lead-target"]')?.textContent).toBe('target-1');
    const candidate2 = screen.getByRole('button', { name: /#2 target-2/ });
    await candidate2.click();
    await expect.poll(() => screen.container.querySelector('[data-testid="bio-lead-target"]')?.textContent).toBe('target-2');
    expect(candidate2.element().getAttribute('aria-pressed')).toBe('true');
    expect(screen.container.textContent ?? '').toContain('0.6100');
  });

  it('restores a saved completed observation and its inputs from the session job record', async () => {
    const params = {
      kind: 'bio_align',
      mode: 'align',
      mask_low_confidence: true,
      include_pairs: true,
      query: { id: 'query', format: 'pdb', data: sampleBioPdb('A'), chain: 'A' },
      target: { id: 'target-1', format: 'pdb', data: sampleBioPdb('B', 0, 18, 3), chain: 'B' },
    };
    const saved: Job = {
      ...makeJob('job-bio-saved-1', 'JOB_STATUS_COMPLETED', makeResult()),
      params_json: params,
    };
    const screen = await render(<BioAlignStudio sessionId="s1" jobs={[saved]} />);
    await expect.poll(() => screen.container.querySelector('[data-testid="bio-lead-target"]')?.textContent, { timeout: 10000 }).toBe('target-1');
    const text = screen.container.textContent ?? '';
    expect(text).toContain('0.7900');
    expect(text).toContain('claimable=false');
    expect((screen.getByLabelText('Query structure (PDB or mmCIF)').element() as HTMLTextAreaElement).value).toContain('KUBONA SYNTHETIC HELIX DEMO');
    expect(screen.getByLabelText('Saved BioAlign observations')).toBeTruthy();
  });

  it('refuses an overclaiming result payload instead of rendering it as valid', async () => {
    installFetch({
      submit: () => json({ job: makeJob('job-bio-invalid', 'JOB_STATUS_QUEUED') }, 201),
      poll: () => json({ job: makeJob('job-bio-invalid', 'JOB_STATUS_COMPLETED', makeResult({ claimable: true })) }),
    });
    const screen = await render(<BioAlignStudio sessionId="s1" jobs={[]} />);
    await screen.getByRole('button', { name: /Load synthetic helix demo/ }).click();
    await screen.getByRole('button', { name: /Run BioAlign/ }).click();
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 15000 }).toContain('Result refused');
    const text = screen.container.textContent ?? '';
    expect(text).toContain('claimable=false');
    expect(text).not.toContain('0.7900');
    expect(screen.container.querySelector('[data-testid="bio-lead-target"]')).toBeNull();
  });

  it('disables Run on known short/invalid previews and surfaces server pLDDT mask counts inline', async () => {
    const masked = makeResult({
      query: {
        id: 'query', format: 'pdb', chain: 'A', residues_total: 60, residues_considered: 45,
        predicted_model: true, source_sha256: 'q-sha', warnings: [],
        confidence_mask: { applied: true, masked: 15, method: 'viterbi_two_state', threshold: 62,
          masked_residue_count: 15, masked_residue_indices: [31, 32, 33], masked_residue_labels: ['31', '32', '33'] },
      },
    });
    const saved: Job = {
      ...makeJob('job-bio-masked-1', 'JOB_STATUS_COMPLETED', masked),
      params_json: {
        kind: 'bio_align', mode: 'align', mask_low_confidence: true, include_pairs: true,
        query: { id: 'query', format: 'pdb', data: sampleBioPdb('A', 0, 60), chain: 'A' },
        target: { id: 'target-1', format: 'pdb', data: sampleBioPdb('B', 0, 60, 3), chain: 'B' },
      },
    };
    const screen = await render(<BioAlignStudio sessionId="s1" jobs={[saved]} />);
    await expect.poll(() => screen.container.querySelector('[data-testid="bio-mask-summary"]')?.textContent ?? '', { timeout: 10000 })
      .toContain('Query: 45/60 Cα kept · 15 masked (viterbi_two_state)');
    expect(screen.container.querySelector('[data-testid="bio-masked-residues"]')?.textContent ?? '').toContain('31, 32, 33');

    await screen.getByRole('button', { name: 'Clear', exact: true }).click();
    const queryArea = screen.getByLabelText('Query structure (PDB or mmCIF)') as unknown as { fill: (value: string) => Promise<void> };
    await queryArea.fill(sampleBioPdb('A', 0, 3));
    await expect.poll(() => screen.container.textContent ?? '').toContain('at least 10');
    expect((screen.getByRole('button', { name: /Run BioAlign/ }).element() as HTMLButtonElement).disabled).toBe(true);
  });

  it('saves the falsifier draft as a proposed hypothesis through the governed rail, never a claim', async () => {
    const calls = installFetch({
      submit: () => json({ message: 'not used' }, 500),
      poll: () => json({ message: 'not used' }, 500),
      extra: (call) => {
        if (call.method === 'POST' && call.path === '/api/sessions/s1/hypotheses') {
          return json({
            hypotheses: [{ id: 'hyp_bio_1', statement: 'test', falsifier: 'x', status: 'proposed', source: 'manual', score: 0.5 }],
            llm: { requested: false, used: false },
          }, 201);
        }
        return null;
      },
    });
    const saved: Job = {
      ...makeJob('job-bio-hyp-1', 'JOB_STATUS_COMPLETED', makeResult()),
      params_json: {
        kind: 'bio_align', mode: 'align', mask_low_confidence: true, include_pairs: true,
        query: { id: 'query', format: 'pdb', data: sampleBioPdb('A'), chain: 'A' },
        target: { id: 'target-1', format: 'pdb', data: sampleBioPdb('B', 0, 18, 3), chain: 'B' },
      },
    };
    const screen = await render(<BioAlignStudio sessionId="s1" jobs={[saved]} />);
    await expect.poll(() => screen.getByRole('button', { name: /Save as hypothesis draft/ }).element()).toBeTruthy();
    const falsifierArea = screen.getByLabelText('Proposed falsifying test') as unknown as { fill: (value: string) => Promise<void> };
    await falsifierArea.fill('Independent binding assay with a negative control: activity absent refutes the conjectured function.');
    await expect.poll(() => screen.container.querySelector('[data-testid="bio-falsifier-unsaved"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('Unsaved local draft');
    await screen.getByRole('button', { name: /Save as hypothesis draft/ }).click();
    await expect.poll(() => screen.container.querySelector('[data-testid="bio-hypothesis-status"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('Saved proposed hypothesis hyp_bio_1');
    const statusText = screen.container.querySelector('[data-testid="bio-hypothesis-status"]')?.textContent ?? '';
    expect(statusText).toContain('status proposed');
    expect(statusText).toContain('not a claim or discovery');
    expect(screen.container.querySelector('[data-testid="bio-falsifier-unsaved"]')).toBeNull();
    const post = calls.find((call) => call.method === 'POST' && call.path === '/api/sessions/s1/hypotheses');
    expect(post).toBeTruthy();
    expect(post?.body?.experiment_kind).toBe('bio_align');
    expect(post?.body?.falsifier).toContain('Independent binding assay');
    expect(String(post?.body?.statement)).toContain('target-1');
    expect(String(post?.body?.rationale)).toContain('claimable=false');
    expect(String(post?.body?.experiment_hint)).toContain('input_sha256=');
  });

  it('renders v2 diagnostics, exports, opt-in fetch refusal, and typed bio conjecture lifecycle', async () => {
    const conjecture = {
      id: 'bioc_test_1',
      tenant_id: 'default',
      session_id: 's1',
      title: 'Structural lead: query vs target-1',
      hypothesis: 'Test binding',
      status: 'untested',
      claimable: false,
      experimental_validation: 'not_assessed',
      biosecurity_screen: 'passed',
      null_result_preserved: true,
      created_at: '2026-12-23T00:00:00Z',
      updated_at: '2026-12-23T00:00:00Z',
      history: [{ from: '', to: 'untested', at: '2026-12-23T00:00:00Z' }],
    };
    installFetch({
      submit: () => json({ message: 'not used' }, 500),
      poll: () => json({ message: 'not used' }, 500),
      extra: (call) => {
        if (call.method === 'GET' && call.path === '/api/bio/conjectures') return json({ count: 0, conjectures: [] });
        if (call.method === 'POST' && call.path === '/api/bio/conjectures') return json({ conjecture }, 201);
        if (call.method === 'GET' && call.path === '/api/bio/conjectures/bioc_test_1') return json({ conjecture });
        if (call.method === 'POST' && call.path === '/api/bio/fetch') {
          return json({ message: 'external fetch disabled by default' }, 403);
        }
        return null;
      },
    });
    const base = makeResult();
    const v2Result = {
      ...base,
      pae_analysis: { domain_count: 2, domains: [{ domain_index: 1, start_index: 1, end_index: 10, length: 10, mean_intra_pae: 2.5 }] },
      multimer: { mm_tm_score_query: 0.98, complex_rmsd: 0.9, chain_pairs: [{ query_chain: 'A', target_chain: 'B', tm_score_query: 0.98, quaternary_shift_deg: 1.5 }] },
      local_motif: { found: true, motif_rmsd: 1.32, aligned_residues: 18 },
      msta: { structure_count: 3, anchor_id: 'query', aligned_fasta: '>query\nACDE\n' },
      hits: [{
        ...base.hits[0],
        alignment_mode_used: 'flexible',
        lddt_ca: 0.82,
        dali_contact_score: 990.5,
        empirical_z: 12.1,
        permutation_cut_point: 75,
        domains: [{ q_start: '1', q_end: '10', t_start: '1', t_end: '10', rmsd: 1.2 }],
        hinges: [{ query_residue: '10', rotation_deg: 122.4 }],
        target_diagnostics: { chirality_warning: 'D-mirror detected', coiled_coil_warning: 'Coiled-coil detected' },
        superposed_pdb: 'REMARK 1 KUBONA BIOALIGN SUPERPOSED\nEND\n',
      }],
    };
    const saved: Job = {
      ...makeJob('job-bio-v2-1', 'JOB_STATUS_COMPLETED', v2Result),
      params_json: {
        kind: 'bio_align', mode: 'align', mask_low_confidence: true, include_pairs: true,
        query: { id: 'query', format: 'pdb', data: sampleBioPdb('A'), chain: 'A' },
        target: { id: 'target-1', format: 'pdb', data: sampleBioPdb('B', 0, 18, 3), chain: 'B' },
      },
    };
    const screen = await render(<BioAlignStudio sessionId="s1" jobs={[saved]} />);
    await expect.poll(() => screen.container.querySelector('[data-testid="bio-chirality-warning"]')?.textContent ?? '').toContain('D-mirror');
    expect(screen.container.querySelector('[data-testid="bio-coiled-coil-warning"]')?.textContent ?? '').toContain('Coiled-coil');
    expect(screen.container.querySelector('[data-testid="bio-cp-badge"]')?.textContent ?? '').toContain('75');
    expect(screen.container.querySelector('[data-testid="bio-flexible-domains"]')?.textContent ?? '').toContain('122.4');
    expect(screen.container.querySelector('[data-testid="bio-pae-domains"]')?.textContent ?? '').toContain('PAE domains (2)');
    expect(screen.container.querySelector('[data-testid="bio-multimer-summary"]')?.textContent ?? '').toContain('mmTM');
    expect(screen.container.querySelector('[data-testid="bio-motif-summary"]')?.textContent ?? '').toContain('1.320');
    expect(screen.container.querySelector('[data-testid="bio-msta-summary"]')?.textContent ?? '').toContain('MSTA anchor');
    expect(screen.container.querySelector('[data-testid="bio-download-pdb"]')).not.toBeNull();

    // Opt-in fetch refusal surfaces cleanly
    await screen.getByLabelText('PDB or AlphaFold accession').fill('1MBO');
    await screen.getByRole('button', { name: 'Query', exact: true }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('Fetch refused');

    // Typed bio conjecture registration + detail inspect
    await screen.getByTestId('bio-register-conjecture').click();
    await expect.poll(() => screen.container.querySelector('[data-testid="bio-conjectures-list"]')?.textContent ?? '').toContain('Structural lead');
    await screen.getByRole('button', { name: /Structural lead: query vs target-1/ }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('transitions=1');
  });

  it('clusters live settled alignments via Blood pkg/kmeans and surfaces HTTP errors', async () => {
    let kmeansCalls = 0;
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url.includes('/api/bio/kmeans')) {
        kmeansCalls += 1;
        if (kmeansCalls === 1) {
          return Promise.resolve(
            new Response(
              JSON.stringify({
                ok: true,
                clustered: true,
                inertia: 0.0412,
                clusters: [
                  { id: 'target-1', cluster: 0, tm_score: 0.92, rmsd: 0.78 },
                  { id: 'target-2', cluster: 1, tm_score: 0.64, rmsd: 2.15 },
                ],
              }),
              { status: 200, headers: { 'Content-Type': 'application/json' } },
            ),
          );
        }
        return Promise.resolve(new Response('err', { status: 503 }));
      }
      return Promise.resolve(new Response(JSON.stringify({ ok: true, structures: [], conjectures: [] }), { status: 200 }));
    });

    const saved = makeJob('job-kmeans-1', 'JOB_STATUS_COMPLETED', makeResult());
    const screen = await render(<BioAlignStudio sessionId="s1" jobs={[saved]} />);
    await expect.element(screen.getByTestId('bioalign-kmeans-constellation')).toBeVisible();
    await expect.poll(() => screen.getByTestId('bioalign-kmeans-constellation').element().textContent ?? '').toContain('C1 · TM 0.920');
    await screen.getByRole('button', { name: 'Cluster Cohort' }).click();
    await expect.poll(() => screen.getByTestId('bioalign-kmeans-constellation').element().textContent ?? '').toContain('HTTP 503');
  });
});
