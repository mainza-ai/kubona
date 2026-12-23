import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { PublicationPanel } from './PublicationPanel';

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

const SUMMARY = {
  id: 'ms_1', title: 'Measured H2 results', state: 'draft',
  content_hash: 'abcdef1234567890', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
};

const CITATION = {
  key: 'k1', title: 'Prior H2 study', authors: 'Doe, J.', year: 2024, doi: '10.1234/x', url: 'https://example.org',
};

function detail(over: Record<string, unknown> = {}) {
  return {
    manuscript: {
      ...SUMMARY,
      session_id: 's1',
      abstract: 'Measured results only.',
      build_hash: '',
      review: { recommendation: 'REVISE', mean_score: 6.9, hygiene: 4 },
      source_date_epoch: 1700000000,
      sections: [
        { slug: 'results', title: 'Results', latex: 'x', position: 0 },
        { slug: 'methods', title: 'Methods', latex: 'y', position: 1 },
      ],
      citations: [CITATION],
      artifacts: [{ name: 'main.pdf', sha256: 'f'.repeat(64), size: 10, created_at: '2026-12-01T00:00:00Z' }],
      signoff: null,
      ...over,
    },
    reviews: [
      { id: 'r1', reviewer: 'automated_peer_review', recommendation: 'REVISE', acceptable: false, mean_score: 6.9, hygiene: 4, content_hash: 'abcdef1234567890', created_at: '2026-12-01T00:00:00Z' },
    ],
    annotations: [],
    open_annotations: 0,
  };
}

function installFetch(options: { detail?: ReturnType<typeof detail>; signoff?: boolean } = {}) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown>; authorization?: string }> = [];
  let annotations: Array<Record<string, unknown>> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const path = url.pathname;
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    const headerRecord = init?.headers as Record<string, string> | undefined;
    const authorization = headerRecord?.Authorization ?? headerRecord?.authorization;
    calls.push({ method, path, body, authorization });
    const detailWith = () => {
      const base = options.detail ?? detail();
      return {
        ...base,
        annotations,
        open_annotations: annotations.filter((a) => a.status === 'open').length,
        manuscript: { ...base.manuscript, citations: (base.manuscript as { citations: unknown[] }).citations },
      };
    };
    if (path === '/api/sessions/s1/manuscripts' && method === 'GET') return json({ manuscripts: [SUMMARY, { ...SUMMARY, id: 'ms_0', title: 'Parent revision', state: 'built' }] });
    if (path === '/api/sessions/s1/manuscripts' && method === 'POST') return json(detail({ state: 'draft', id: 'ms_2' }), 201);
    if (/^\/api\/sessions\/s1\/manuscripts\/[^/]+$/.test(path) && method === 'GET') return json(detailWith());
    if (/^\/api\/sessions\/s1\/manuscripts\/[^/]+$/.test(path) && method === 'DELETE') return json({ ok: true });
    if (/^\/api\/sessions\/s1\/manuscripts\/[^/]+$/.test(path) && (method === 'PATCH' || method === 'PUT')) return json(detailWith());
    if (path.endsWith('/build')) return json(detail({ state: 'built', build_hash: 'build-1' }));
    if (path.endsWith('/reviews')) return json(detail({ state: 'reviewed' }));
    if (path.endsWith('/verify')) {
      return json({
        report: {
          summary: { status: 'verified', numbers_checked: 2, citations_checked: 2, blocking: 0 },
          numbers: [{ text: '-1.137', status: 'matched' }, { text: '0.0042', status: 'unmatched' }],
          citations: [{ key: 'k1', status: 'verified' }, { key: 'k2', status: 'unresolved', note: 'no DOI' }],
        },
      });
    }
    if (path.endsWith('/signoff')) {
      return json(detail({
        state: 'signed',
        signoff: { signer_pubkey_hex: 'aa', signature_hex: 'bb', content_hash: 'abcdef1234567890', expiry: '2030-01-01T00:00:00Z', signed_at: '2026-12-01T00:00:00Z' },
      }));
    }
    if (path.endsWith('/detached-signature')) {
      return json({
        schema: 'kubona.manuscript.artifact_signature/v1',
        manuscript_id: 'ms_1',
        session_id: 's1',
        content_hash: 'abcdef1234567890',
        build_hash: 'build-1',
        manifest: {
          files: [{ name: 'main.pdf', sha256: 'f2129797326b894c2641e8dbedcebb44f87e459902cc2706e5754e237f71e888', size: 21 }],
        },
        manifest_sha256: 'b'.repeat(64),
        signature_algorithm: 'Ed25519+ML-DSA-65',
        signature_domain: 'kubona:manuscript-detached:v1',
        signature: {},
        signer_ed25519_pubkey_hex: 'a'.repeat(64),
        signer_mldsa65_pubkey_hex: 'c'.repeat(64),
        kid: 'ed25519:test',
        signed: true,
        trusted_signer: true,
      });
    }
    if (path.endsWith('/verify-signature')) {
      const hashes = (body?.artifact_hashes ?? {}) as Record<string, unknown>;
      const ok = hashes['main.pdf'] === 'f2129797326b894c2641e8dbedcebb44f87e459902cc2706e5754e237f71e888';
      if (!ok) return json({ message: 'artifact hash mismatch' }, 409);
      return json({
        ok: true, verified: true, signature_verified: true, files_verified: true,
        manuscript_id: 'ms_1', session_id: 's1', manifest_sha256: 'b'.repeat(64),
        signature_domain: 'kubona:manuscript-detached:v1', kid: 'ed25519:test',
        signer_ed25519_pubkey_hex: 'a'.repeat(64), signer_mldsa65_pubkey_hex: 'c'.repeat(64),
        trusted_signer: true, errors: [],
      });
    }
    if (path.endsWith('/deposit/validate')) {
      return json({
        ok: false, valid: false, dry_run: true, schema: 'kubona.zenodo.validate/v1',
        datacite_rules: '4.7', source: 'derived_from_manuscript',
        manuscript_id: 'ms_1', session_id: 's1', metadata: {},
        errors: [{ field: 'creators[0].orcid', code: 'invalid_format', message: 'creator ORCID must match https://orcid.org/0000-0000-0000-0000' }],
        warnings: ['creators: no ORCID declared (optional for Zenodo; recommended for FAIR attribution)'],
        error_count: 1, warning_count: 1,
      });
    }
    if (path.endsWith('/deposit/execute')) {
      return json({
        ok: true, state: 'published', replayed: false, already_published: false,
        manuscript_id: 'ms_1', content_hash: 'abcdef1234567890', deposit_id: '123',
        doi: '10.5281/zenodo.123', record_url: 'https://sandbox.zenodo.org/records/123',
        sandbox: true, ledger_receipt: 'receipt-sha256-test',
      });
    }
    if (path.endsWith('/deposit')) return json({ ok: true, manifest: {
      state: 'staged-needs-human-upload', files: ['main.pdf'], requires_human_upload: true, doi: null,
      zenodo_metadata: {
        title: 'Measured H2 results', description: 'Measured results only.',
        creators: [{ name: 'Kubona Operator', affiliation: 'Kubona Lab', orcid: '0000-0002-1825-0097' }],
        license: 'CC-BY-4.0', access_right: 'open', upload_type: 'publication',
        related_identifiers: [{ identifier: 'https://doi.org/10.1038/example', relation: 'cites' }],
      },
    } });
    if (path.endsWith('/bundle.zip') || (path.endsWith('/export') && url.searchParams.has('format'))) {
      return {
        ok: true, status: 200, statusText: 'OK', json: async () => ({}),
        blob: async () => new Blob(['zip']), text: async () => 'zip',
        headers: new Headers({ 'Content-Type': 'application/zip' }),
      };
    }
    if (path.endsWith('/export')) return json({
      export_version: 1,
      records: [{ id: 'r1' }],
      ro_crate_profile: 'https://w3id.org/ro/crate/1.2',
      ro_crate: { '@context': 'https://w3id.org/ro/crate/1.2/context', '@graph': [] },
      prov_json: {}, credit: { version: 'credit-v1', contributors: [] },
      manuscript_id: 'ms_1', session_id: 's1', content_hash: 'abcdef1234567890', artifact_hashes: {},
    });
    if (path === '/api/research/lacuna') {
      return json({ results: [{ id: 'lac-1', title: 'Lacuna frontier work', year: 2026, summary: 'x', url: '' }], source: 'lacuna' });
    }
    if (path.endsWith('/completeness')) {
      return json({
        completeness: {
          complete: false,
          blocking: [{ id: 'authors', severity: 'blocking', passed: false, detail: 'Add an affiliation' }],
          checks: [
            { id: 'title', severity: 'info', passed: true, detail: 'Title recorded' },
            { id: 'authors', severity: 'blocking', passed: false, detail: 'Add an affiliation' },
          ],
        },
      });
    }
    if (path.endsWith('/diff')) {
      return json({
        manuscript_id: 'ms_1', against_id: 'ms_0', sections_changed: 1, title_changed: true,
        abstract_changed: true, citations_added: [CITATION], citations_removed: [{ ...CITATION, key: 'old' }],
        title_diff: { base: 'Old title', current: 'Measured H2 results' },
        abstract_diff: '- old\n+ new',
        sections: [
          { slug: 'results', status: 'changed', delta_chars: 42, base_title: 'Results', cur_title: 'Results', unified_diff: '@@ -1 +1 @@\n-old\n+new', base_excerpt: 'old', cur_excerpt: 'new' },
          { slug: 'methods', status: 'unchanged', delta_chars: 0, base_title: 'Methods', cur_title: 'Methods', base_excerpt: 'same', cur_excerpt: 'same' },
        ],
      });
    }
    if (path.endsWith('/annotations') && method === 'GET') return json({ annotations });
    if (path.endsWith('/annotations') && method === 'POST') {
      const annotation = { id: `ann_${annotations.length + 1}`, manuscript_id: 'ms_1', author: 'operator', anchor: String(body?.anchor ?? 'general'), body: String(body?.body ?? ''), status: 'open', content_hash: 'abcdef1234567890', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' };
      annotations = [annotation, ...annotations];
      return json({ annotation }, 201);
    }
    if (/\/annotations\/[^/]+$/.test(path) && method === 'PATCH') {
      const id = path.split('/').pop();
      annotations = annotations.map((a) => (a.id === id ? { ...a, status: body?.status } : a));
      annotations = annotations.map((a) => (a.id === id ? { ...a, status: body?.status } : a));
      return json(detailWith());
    }
    if (path === '/api/literature') {
      return json({ cached: false, records: [{ id: 'W1', title: 'Prior work', authors: 'Doe, J.', abstract: '', url: '', publication_year: 2024, citation_count: 3 }] });
    }
    if (path.endsWith('/citations') && (method === 'PUT' || method === 'POST')) return json(detailWith());
    if (path.endsWith('/formal-verifications')) {
      return json({ verifications: [{ event_id: 780, theorem_names: ['ThreeStateSupercritical'], proof_hash: '4762a59cdeadbeef', comparator: 'lean4', kernel_verified: true, axioms: ['propext'] }] });
    }
    if (path.includes('/artifacts/')) {
      return { ok: true, status: 200, statusText: 'OK', json: async () => ({}), blob: async () => new Blob(['%PDF-1.4']), text: async () => '%PDF', headers: new Headers({ 'Content-Type': 'application/pdf' }) };
    }
    return json({ ok: true });
  });
  return calls;
}

function buttonByText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase().includes(text.toLowerCase())
  ) as HTMLButtonElement | undefined;
}

function buttonByExactText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase() === text.toLowerCase()
  ) as HTMLButtonElement | undefined;
}

function buttonsByText(container: HTMLElement, text: string): HTMLButtonElement[] {
  return Array.from(container.querySelectorAll('button')).filter((button) =>
    (button.textContent ?? '').trim().toLowerCase().includes(text.toLowerCase())
  ) as HTMLButtonElement[];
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
  vi.restoreAllMocks();
});

describe('PublicationPanel draft editing', () => {
  it('edits a draft, inserts a citation, saves overrides and adds references', async () => {
    const calls = installFetch();
    const screen = await render(<PublicationPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Measured H2 results');
    await userEvent.click(buttonByText(screen.container, 'Edit draft')!);
    await expect.poll(() => fieldByLabel(screen.container, 'Draft title')).toBeTruthy();
    await userEvent.fill(fieldByLabel(screen.container, 'Draft title')!, 'Revised H2 results');
    await userEvent.fill(fieldByLabel(screen.container, 'Draft abstract')!, 'Revised abstract with citation');
    await userEvent.selectOptions(screen.getByLabelText('Citation to insert').element() as HTMLSelectElement, 'k1');
    await userEvent.selectOptions(screen.getByLabelText('Citation target section').element() as HTMLSelectElement, 'results');
    await userEvent.click(buttonByText(screen.container, 'Insert')!);
    const overrides = Array.from(screen.container.querySelectorAll('summary')).find((s) => (s.textContent ?? '').includes('Narrative section overrides'))!;
    await userEvent.click(overrides);
    await userEvent.fill(fieldByLabel(screen.container, 'Override: results')!, 'Custom results prose');
    await userEvent.click(buttonByText(screen.container, 'Save draft')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Draft updated');
    const update = calls.find((c) => c.method === 'PUT' && c.path === '/api/sessions/s1/manuscripts/ms_1');
    expect(update?.body).toMatchObject({ title: 'Revised H2 results' });
  });

  it('searches OpenAlex and Lacuna, adds a reference and a manual citation', async () => {
    const calls = installFetch();
    const screen = await render(<PublicationPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('References');
    await userEvent.fill(fieldByLabel(screen.container, 'Literature search')!, 'weight5 bb');
    await userEvent.click(buttonByText(screen.container, 'Search')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Prior work');
    await userEvent.click(buttonByText(screen.container, 'Lacuna')!);
    await userEvent.click(buttonByText(screen.container, 'Search')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Lacuna frontier work');
    await userEvent.click(buttonByExactText(screen.container, 'Add')!);
    await new Promise((resolve) => setTimeout(resolve, 20));
    const manual = Array.from(screen.container.querySelectorAll('summary')).find((s) => (s.textContent ?? '').includes('Add manual reference'))!;
    await userEvent.click(manual);
    await userEvent.fill(fieldByLabel(screen.container, 'DOI')!, '10.1038/manual');
    await userEvent.fill(fieldByLabel(screen.container, 'Title')!, 'Manual paper');
    await userEvent.fill(fieldByLabel(screen.container, 'Authors')!, 'A. Author');
    await userEvent.fill(fieldByLabel(screen.container, 'Year')!, '2025');
    await userEvent.click(buttonByExactText(screen.container, 'Add')!);
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(calls.some((c) => c.path === '/api/literature')).toBe(true);
  });

  it('resolves a review note and reports verification findings', async () => {
    const calls = installFetch();
    const screen = await render(<PublicationPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Review notes');
    await userEvent.fill(fieldByLabel(screen.container, 'Review note')!, 'Explain the gap');
    await userEvent.click(buttonByText(screen.container, 'Add note')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('1 open');
    await userEvent.click(buttonByText(screen.container, 'Mark addressed')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('0 open');
    await userEvent.click(buttonByText(screen.container, 'Verify numbers & citations')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Numeric & citation verification');
    expect(screen.container.textContent).toContain('0.0042 (unmatched)');
    expect(screen.container.textContent).toContain('k2: unresolved — no DOI');
    expect(calls.some((c) => c.path.endsWith('/annotations') && c.method === 'POST')).toBe(true);
  });

  it('compares revisions in both views and exports the RO-Crate bundle', async () => {
    installFetch();
    const screen = await render(<PublicationPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Measured H2 results');
    await userEvent.click(buttonByText(screen.container, 'Compare revisions')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('1 section(s) changed');
    expect(screen.container.textContent).toContain('+42 chars');
    await userEvent.click(buttonByText(screen.container, 'Side-by-side view')!);
    await new Promise((resolve) => setTimeout(resolve, 20));
    await userEvent.click(buttonByText(screen.container, 'Unified view')!);
    await userEvent.click(buttonByText(screen.container, 'Export RO-Crate / PROV')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Exported RO-Crate 1.2 + W3C PROV-JSON + CRediT bundle.');
    expect(screen.container.textContent ?? '').not.toContain('RO-Crate 1.1');
  });
});

describe('PublicationPanel built and signed states', () => {
  it('renders completeness, proofs, archives and a new revision', async () => {
    const calls = installFetch({ detail: detail({ state: 'built', build_hash: 'build-1' }) });
    const screen = await render(<PublicationPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Measured H2 results');
    await expect.poll(() => screen.container.textContent ?? '').toContain('Publication completeness');
    expect(screen.container.textContent).toContain('1 blocking');
    expect(screen.container.textContent).toContain('Add an affiliation');
    const proofs = Array.from(screen.container.querySelectorAll('summary')).find((s) => (s.textContent ?? '').includes('Formal verifications'))!;
    await userEvent.click(proofs);
    await expect.poll(() => screen.container.textContent ?? '').toContain('ThreeStateSupercritical');
    await userEvent.click(buttonByText(screen.container, 'Refresh proofs')!);
    await new Promise((resolve) => setTimeout(resolve, 20));
    await userEvent.click(buttonByText(screen.container, 'New editable revision')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Created fresh editable revision draft');
    expect(calls.some((c) => c.method === 'POST' && c.path === '/api/sessions/s1/manuscripts')).toBe(true);
  });

  it('downloads each archival bundle once signed off', async () => {
    installFetch({
      detail: detail({
        state: 'signed',
        signoff: { signer_pubkey_hex: 'aa', signature_hex: 'bb', content_hash: 'abcdef1234567890', expiry: '2030-01-01T00:00:00Z', signed_at: '2026-12-01T00:00:00Z' },
        review: { recommendation: 'ACCEPT', mean_score: 8.4, hygiene: 5 },
      }),
    });
    const screen = await render(<PublicationPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Measured H2 results');
    for (const bundle of ['RO-Crate ZIP', 'arXiv .tar.gz', 'Zenodo bundle']) {
      const button = buttonByText(screen.container, bundle) as HTMLButtonElement | undefined;
      expect(button, bundle).toBeTruthy();
      expect(button!.disabled).toBe(false);
      await userEvent.click(button!);
      await expect.poll(() => screen.container.textContent ?? '').toContain(`${bundle} downloaded`);
      await new Promise((resolve) => setTimeout(resolve, 20));
    }
  });

  it('stages a formal deposit with an ACCEPT review and signoff', async () => {
    const calls = installFetch({
      detail: detail({
        state: 'signed',
        signoff: { signer_pubkey_hex: 'aa', signature_hex: 'bb', content_hash: 'abcdef1234567890', expiry: '2030-01-01T00:00:00Z', signed_at: '2026-12-01T00:00:00Z' },
        review: { recommendation: 'ACCEPT', mean_score: 8.4, hygiene: 5 },
      }),
    });
    const screen = await render(<PublicationPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Measured H2 results');
    const deposit = buttonByText(screen.container, 'Stage deposit')!;
    expect(deposit.disabled).toBe(false);
    await userEvent.click(deposit);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Staged Zenodo deposit manifest');
    expect(calls.some((c) => c.path.endsWith('/deposit') && c.body?.track === 'formal')).toBe(true);
    const checklist = screen.container.querySelector('[data-testid="deposit-checklist"]') as HTMLElement | null;
    expect(checklist?.textContent).toContain('Creator with ORCID: recorded');
    expect(checklist?.textContent).toContain('License: recorded');
    expect(checklist?.textContent).toContain('DOI: not minted — staged for human upload');
  });

  it('deletes a draft through the confirm dialog', async () => {
    const calls = installFetch();
    const screen = await render(<PublicationPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Delete draft');
    await userEvent.click(buttonByText(screen.container, 'Delete draft')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Delete unsigned manuscript draft?');
    await userEvent.click(buttonsByText(screen.container, 'Delete draft').pop()!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Draft deleted');
    expect(calls.some((c) => c.method === 'DELETE')).toBe(true);
  });

  it('exposes opt-in external deposit dry-run validation and confirm-gated execution', async () => {
    const calls = installFetch({ detail: detail({ state: 'signed' }) });
    const screen = await render(<PublicationPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Opt-in external deposit adapter');

    await userEvent.click(buttonByText(screen.container, 'Validate deposit metadata (dry-run)')!);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Dry-run refused');
    const valBox = screen.container.querySelector('[data-testid="deposit-validation"]') as HTMLElement | null;
    expect(valBox?.textContent ?? '').toContain('creators[0].orcid');
    expect(valBox?.textContent ?? '').toContain('invalid_format');
    expect(valBox?.textContent ?? '').toContain('no external call made');
    expect(calls.some((c) => c.path.endsWith('/deposit/validate') && c.method === 'POST')).toBe(true);

    const execButton = buttonByText(screen.container, 'Execute external deposit') as HTMLButtonElement;
    expect(execButton.disabled).toBe(true);
    expect(screen.container.textContent ?? '').toContain('kept in memory');
    const tokenField = fieldByLabel(screen.container, 'Deposit operator bearer (execution only; kept in memory)')!;
    await userEvent.fill(tokenField, 'op-secret-token');
    expect(execButton.disabled).toBe(true);
    const confirm = screen.container.querySelector('input[aria-label="Confirm operator-authorised external deposit"]') as HTMLInputElement;
    expect(confirm).toBeTruthy();
    await userEvent.click(confirm);
    expect(execButton.disabled).toBe(false);
    await userEvent.click(execButton);
    await expect.poll(() => screen.container.querySelector('[data-testid="deposit-execution"]')?.textContent ?? '', { timeout: 5000 }).toContain('state published');
    const execCall = calls.find((c) => c.path.endsWith('/deposit/execute'));
    expect(execCall?.body?.confirm).toBe(true);
    expect(execCall?.authorization).toBe('Bearer op-secret-token');
    expect(screen.container.querySelector('[data-testid="deposit-execution"]')?.textContent ?? '').toContain('10.5281/zenodo.123');
    expect(JSON.stringify({ ...window.localStorage })).not.toContain('op-secret-token');
    expect(JSON.stringify({ ...window.sessionStorage })).not.toContain('op-secret-token');
  });

  it('verifies a downloaded artifact locally against the signed manifest and refuses tampered bytes', async () => {
    installFetch({ detail: detail({
      state: 'signed',
      signoff: { signer_pubkey_hex: 'aa', signature_hex: 'bb', content_hash: 'abcdef1234567890', expiry: '2030-01-01T00:00:00Z', signed_at: '2026-12-01T00:00:00Z' },
    }) });
    const screen = await render(<PublicationPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 10000 }).toContain('Verify a downloaded artifact against the signed manifest');
    const input = screen.container.querySelector('[data-testid="local-artifact-verifier"] input[type="file"]') as HTMLInputElement;
    expect(input).toBeTruthy();
    const good = new File([new TextEncoder().encode('signed artifact bytes')], 'main.pdf', { type: 'application/pdf' });
    await userEvent.upload(input, good);
    await expect.poll(() => screen.container.querySelector('[data-testid="local-artifact-check"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('Local artifact verified');
    const verifiedText = screen.container.querySelector('[data-testid="local-artifact-check"]')?.textContent ?? '';
    expect(verifiedText).toContain('signature_verified=true');
    expect(verifiedText).toContain('f2129797326b894c');
    const tampered = new File([new TextEncoder().encode('tampered bytes')], 'main.pdf', { type: 'application/pdf' });
    await userEvent.upload(input, tampered);
    await expect.poll(() => screen.container.querySelector('[data-testid="local-artifact-check"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('Local artifact refused');
    expect(screen.container.querySelector('[data-testid="local-artifact-check"]')?.textContent ?? '').toContain('does not match signed manifest');
  });
});
