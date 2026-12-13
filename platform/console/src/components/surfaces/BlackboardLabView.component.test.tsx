import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { BlackboardLabView } from './BlackboardLabView';

afterEach(() => vi.unstubAllGlobals());

describe('BlackboardLabView in a real browser (H-03)', () => {
  it('renders the typed envelope composer and an honest empty stream', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 503, json: async () => ({ message: 'ledger offline' }), text: async () => 'ledger offline',
    }));
    const screen = await render(<BlackboardLabView sessionId={null} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Typed Lab Blackboard');
    expect(screen.getByRole('button', { name: /Post envelope/i })).toBeTruthy();
    expect(screen.container.textContent ?? '').toContain('Blackboard Stream (0)');
  });

  it('runs a chemistry proposal through the same coordinator cycle', async () => {
    const posts: Array<Record<string, unknown>> = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const parsed = new URL(String(url));
      const method = (init?.method ?? 'GET').toUpperCase();
      const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
      if (method === 'GET') {
        return { ok: true, status: 200, json: async () => ({ messages: [], tasks: [], runs: [], entries: [], claims: [], knowledge: [] }) };
      }
      if (parsed.pathname === '/api/lab/cycle') {
        posts.push(body ?? {});
        return { ok: true, status: 200, json: async () => ({ report: { executed_runs: 1 } }) };
      }
      return { ok: true, status: 200, json: async () => ({ ok: true }) };
    });
    const screen = await render(<BlackboardLabView sessionId="s1" campaignId="c1" />);
    await screen.getByLabelText('Cycle proposal domain').selectOptions('chemistry');
    await screen.getByRole('button', { name: /Run Blinded Coordinator Cycle/i }).click();
    await expect.poll(() => posts.length).toBe(1);
    const proposals = posts[0].proposals as Array<Record<string, unknown>>;
    expect(proposals[0].domain).toBe('chemistry');
    expect((proposals[0].spec as Record<string, unknown>).molecule).toBe('H2');
    await expect.poll(() => screen.container.textContent ?? '').toContain('Chemistry proposal ran');
  });
});
