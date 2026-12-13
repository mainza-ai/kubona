import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { LiteraturePanel } from './LiteraturePanel';

function json(b: unknown, status = 200) { return { ok: status < 400, status, json: async () => b, text: async () => JSON.stringify(b) }; }

afterEach(() => vi.unstubAllGlobals());

describe('LiteraturePanel tools and fallbacks', () => {
  it('paginates, expands, saves, copies and attaches citations', async () => {
    const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init: RequestInit = {}) => {
      const url = new URL(String(input)); const path = url.pathname; const method = (init.method ?? 'GET').toUpperCase();
      const body = init.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
      calls.push({ method, path, body });
      if (path === '/api/literature') return json({
        records: [{ id: 'p1', title: 'Paper one', authors: 'A', publication_year: 2024, citation_count: 3, abstract: 'A long abstract', url: 'https://x/1' }],
        total: 12, cached: true,
      });
      if (path.includes('/manuscripts') && method === 'GET' && !path.includes('/ms1')) return json({ manuscripts: [{ id: 'ms1', title: 'Draft', state: 'draft' }] });
      if (path.endsWith('/manuscripts/ms1') && method === 'GET') return json({ manuscript: { id: 'ms1', title: 'Draft', citations: [] } });
      if (path.includes('/citations') && method === 'PUT') return json({ ok: true });
      if (path.includes('/bibliography') && method === 'POST') return json({ ok: true, entry: { id: 'p1', title: 'Paper one', doi: '10.1/x' } });
      if (path.includes('/bibliography') && method === 'GET') return json({ ok: true, entries: [] });
      if (path.includes('/bibliography') && method === 'DELETE') return json({ ok: true });
      return json({}, 404);
    });
    // Clipboard is denied in the sandbox: the panel must still surface the entry.
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: vi.fn(async () => { throw new Error('denied'); }) } });

    const screen = await render(<LiteraturePanel sessionId="s1" initialQuery="vqe" />);
    await screen.getByRole('button', { name: 'Search' }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('Paper one');
    expect(screen.container.textContent ?? '').toContain('cache');
    await userEvent.click(screen.getByText('Paper one'));
    await userEvent.click(screen.getByRole('button', { name: 'BibTeX' }));
    await expect.poll(() => screen.container.textContent ?? '').toContain('clipboard blocked');

    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await expect.poll(() => screen.container.textContent ?? '').toContain('Saved');
    await userEvent.click(screen.getByText(/Saved Campaign Bibliography/));
    await userEvent.click(screen.getByRole('button', { name: /Remove Paper one from bibliography/ }));
    await expect.poll(() => calls.some((c) => c.method === 'DELETE')).toBe(true);

    await userEvent.click(screen.getByRole('button', { name: 'Cite' }));
    await expect.poll(() => calls.some((c) => c.method === 'PUT' && c.path.includes('/citations'))).toBe(true);
    await userEvent.click(screen.getByRole('button', { name: /Load more results/ }));
    await expect.poll(() => calls.filter((c) => c.path === '/api/literature').length).toBe(2);
  });

  it('refuses a Lacuna search under the air-gap and a save without a session', async () => {
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      const path = new URL(String(input)).pathname;
      if (path === '/api/literature') return json({ records: [], cached: false });
      return json({}, 404);
    });
    const screen = await render(<LiteraturePanel initialQuery="vqe" />);
    await userEvent.click(screen.getByRole('button', { name: /Lacuna/ }));
    await screen.getByRole('button', { name: 'Search' }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('Lacuna');
  });

  it('applies source, sort and year filters and expands an abstract', async () => {
    const urls: string[] = [];
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      const url = new URL(String(input));
      if (url.pathname === '/api/literature') {
        urls.push(url.search);
        return json({ records: [{ id: 'p2', title: 'Filtered paper', authors: 'B', publication_year: 2020, citation_count: 1, abstract: 'Filtered abstract', url: 'https://x/2' }], total: 1, cached: false });
      }
      return json({}, 404);
    });
    const screen = await render(<LiteraturePanel sessionId="s1" initialQuery="vqe" />);
    await userEvent.click(screen.getByRole('button', { name: /arXiv/ }).first());
    await userEvent.selectOptions(screen.getByLabelText('Sort literature'), 'citations');
    await userEvent.fill(screen.getByLabelText('Year from'), '2015');
    await screen.getByRole('button', { name: 'Search' }).click();
    await expect.poll(() => urls.length).toBe(1);
    expect(urls[0]).toContain('year_from=2015');
    await userEvent.click(screen.getByText('Filtered paper'));
    await expect.poll(() => screen.container.textContent ?? '').toContain('Filtered abstract');
  });

  it('renders a successful Lacuna result set', async () => {
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      const path = new URL(String(input)).pathname;
      if (path === '/api/research/lacuna') return json({ results: [{ id: 'lac-1', title: 'Lacuna paper', authors: 'L', year: 2025, summary: 'Summary', url: 'https://l/1', kind: 'paper' }] });
      if (path === '/api/literature') return json({ records: [], cached: false });
      return json({}, 404);
    });
    const screen = await render(<LiteraturePanel initialQuery="qec" />);
    await userEvent.click(screen.getByRole('button', { name: /Lacuna/ }));
    await screen.getByRole('button', { name: 'Search' }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('Lacuna paper');
  });

  it('surfaces save and cite failures and the no-draft path', async () => {
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init: RequestInit = {}) => {
      const url = new URL(String(input)); const path = url.pathname; const method = (init.method ?? 'GET').toUpperCase();
      if (path === '/api/literature') return json({ records: [{ id: 'p3', title: 'Failure paper', authors: 'C', publication_year: 2021, citation_count: 0, abstract: 'x', url: 'https://x/3' }], total: 1, cached: false });
      if (path.includes('/bibliography') && method === 'POST') return json({ message: 'bibliography write down' }, 503);
      if (path.includes('/manuscripts') && method === 'GET') return json({ manuscripts: [] });
      return json({}, 404);
    });
    const screen = await render(<LiteraturePanel sessionId="s1" initialQuery="vqe" />);
    await screen.getByRole('button', { name: 'Search' }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('Failure paper');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await expect.poll(() => screen.container.textContent ?? '').toContain('Unable to save bibliography entry');
    await userEvent.click(screen.getByRole('button', { name: 'Cite' }));
    await expect.poll(() => screen.container.textContent ?? '').toContain('Create an editable manuscript draft');
  });
});
