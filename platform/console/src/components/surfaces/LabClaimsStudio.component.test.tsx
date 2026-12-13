import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { LabClaimsStudio } from './LabClaimsStudio';

afterEach(() => vi.unstubAllGlobals());

describe('LabClaimsStudio in a real browser (H-03)', () => {
  it('renders the record form with empty placeholders, no synthetic claim defaults', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 503, json: async () => ({ message: 'claims offline' }), text: async () => 'claims offline',
    }));
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Subject');
    expect(screen.getByLabelText('Subject')).toBeTruthy();
    expect((screen.getByLabelText('Predicate').element() as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('Value').element() as HTMLInputElement).value).toBe('');
    expect(screen.container.textContent ?? '').not.toContain('undefined');
  });
});

describe('LabClaimsStudio status actions (F-09)', () => {
  it('promotes a proposed claim through the status route', async () => {
    const calls: Array<{ method: string; path: string; body?: string }> = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const path = new URL(String(url)).pathname;
      calls.push({ method: String(init?.method ?? 'GET'), path, body: init?.body ? String(init.body) : undefined });
      const claim = { claim_id: 'c1', session_id: 's1', subject: 'code', predicate: 'ler', conditions: {}, polarity: 'positive', evidence_run_ids: [], lineage_hash: 'abc123', corroboration_count: 1, status: 'proposed' };
      if (path.endsWith('/claims/c1/status')) return { ok: true, status: 200, json: async () => ({ ok: true, claim: { ...claim, status: 'accepted' } }), text: async () => '{}' };
      if (path.endsWith('/claims')) return { ok: true, status: 200, json: async () => ({ ok: true, claims: [claim] }), text: async () => '{}' };
      if (path.endsWith('/disputes')) return { ok: true, status: 200, json: async () => ({ ok: true, disputes: [] }), text: async () => '{}' };
      if (path.endsWith('/qec/runs')) return { ok: true, status: 200, json: async () => ({ ok: true, runs: [] }), text: async () => '{}' };
      return { ok: false, status: 404, json: async () => ({}), text: async () => '{}' };
    });
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Promote');
    await screen.getByRole('button', { name: 'Promote' }).click();
    await expect.poll(() => calls.filter((c) => c.path.endsWith('/claims/c1/status')).length).toBe(1);
    expect(JSON.parse(String(calls.find((c) => c.path.endsWith('/claims/c1/status'))?.body))).toMatchObject({ status: 'accepted' });
  });
});
