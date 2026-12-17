import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  deleteSessionBibliographyEntry,
  fetchResearchCatalog,
  fetchSessionBibliography,
  runResearchOperation,
  saveSessionBibliographyEntry,
  searchLacuna,
} from './api';

afterEach(() => {
  vi.unstubAllGlobals();
});

function stubJson(status: number, body: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      ok: status >= 200 && status < 300,
      status,
      json: async () => body,
    })),
  );
}

function stubThrow(err: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => {
      throw err;
    }),
  );
}

describe('PC-8/PC-9 research, Lacuna, and bibliography API helpers', () => {
  it('covers fetchResearchCatalog ok, empty arrays, and HTTP error', async () => {
    stubJson(200, { go: [{ id: 'g1', name: 'EIG', phase: 'P3', status: 'ready', description: 'd' }], python: ['vqe'] });
    const cat = await fetchResearchCatalog();
    expect(cat.go).toHaveLength(1);
    expect(cat.python).toEqual(['vqe']);

    stubJson(200, { go: [], python: [] });
    expect(await fetchResearchCatalog()).toEqual({ go: [], python: [] });

    stubJson(500, { message: 'catalog down' });
    await expect(fetchResearchCatalog()).rejects.toThrow('catalog down');

    stubJson(503, {});
    await expect(fetchResearchCatalog()).rejects.toThrow('HTTP 503');
  });

  it('covers runResearchOperation ok, refusal, and transport error', async () => {
    stubJson(200, { ok: true, result: { score: 0.9 } });
    expect((await runResearchOperation('eig', { k: 1 })).ok).toBe(true);

    stubJson(400, { error: 'bad op' });
    expect(await runResearchOperation('eig', {})).toEqual({ ok: false, error: 'bad op' });

    stubJson(500, {});
    expect(await runResearchOperation('eig', {})).toEqual({ ok: false, error: 'HTTP 500' });

    stubThrow(new Error('timeout'));
    expect(await runResearchOperation('eig', {})).toEqual({ ok: false, error: 'timeout' });

    stubThrow('raw');
    expect(await runResearchOperation('eig', {})).toEqual({ ok: false, error: 'raw' });
  });

  it('covers searchLacuna ok, air-gapped 403, generic refusal, and throw', async () => {
    stubJson(200, { ok: true, results: [{ id: 'p1', title: 'BB codes' }], source: 'lacuna-live' });
    expect(await searchLacuna('qldpc')).toEqual({
      ok: true,
      results: [{ id: 'p1', title: 'BB codes' }],
      source: 'lacuna-live',
    });

    stubJson(200, { ok: true, results: [] });
    const empty = await searchLacuna('none');
    expect(empty.ok && empty.source).toBe('lacuna');

    stubJson(403, { message: 'literature search is blocked by the sovereign air-gap' });
    expect(await searchLacuna('qldpc')).toEqual({
      ok: false,
      error: 'literature search is blocked by the sovereign air-gap',
      airGapped: true,
    });

    // Q-70 default-off refusal mentions "with air-gap off" as remediation:
    // that must NOT be classified as an air-gap block.
    stubJson(403, { message: 'Lacuna sidecar is disabled by default (set KUBONA_LACUNA_ENABLED=1 with air-gap off to opt in)' });
    expect(await searchLacuna('qldpc')).toEqual({
      ok: false,
      error: 'Lacuna sidecar is disabled by default (set KUBONA_LACUNA_ENABLED=1 with air-gap off to opt in)',
      airGapped: false,
    });

    stubJson(502, {});
    expect(await searchLacuna('qldpc')).toEqual({
      ok: false,
      error: 'HTTP 502',
      airGapped: false,
    });

    stubThrow(new Error('unreachable'));
    expect(await searchLacuna('qldpc')).toEqual({ ok: false, error: 'unreachable' });
  });

  it('covers session bibliography list, save, and delete across ok, error, and throw branches', async () => {
    stubJson(200, { ok: true, count: 1, entries: [{ id: 'e1', title: 'Paper 1' }] });
    expect(await fetchSessionBibliography('s1')).toEqual({ ok: true, entries: [{ id: 'e1', title: 'Paper 1' }] });
    stubJson(404, { message: 'unknown session' });
    expect(await fetchSessionBibliography('s1')).toEqual({ ok: false, error: 'unknown session' });
    stubJson(500, {});
    expect(await fetchSessionBibliography('s1')).toEqual({ ok: false, error: 'HTTP 500' });
    stubThrow(new Error('net'));
    expect(await fetchSessionBibliography('s1')).toEqual({ ok: false, error: 'net' });

    const entry = { id: 'e1', title: 'Paper 1', publication_year: 2025, year: '2025' };
    stubJson(200, { ok: true, count: 1, entry, entries: [entry] });
    expect(await saveSessionBibliographyEntry('s1', entry)).toEqual({ ok: true, entry });
    stubJson(400, { error: 'missing title' });
    expect(await saveSessionBibliographyEntry('s1', entry)).toEqual({ ok: false, error: 'missing title' });
    stubJson(500, {});
    expect(await saveSessionBibliographyEntry('s1', entry)).toEqual({ ok: false, error: 'HTTP 500' });
    stubThrow(new Error('save err'));
    expect(await saveSessionBibliographyEntry('s1', entry)).toEqual({ ok: false, error: 'save err' });

    stubJson(200, { ok: true, deleted: true, count: 0, entries: [] });
    expect(await deleteSessionBibliographyEntry('s1', 'e1')).toEqual({ ok: true });
    stubJson(400, { message: 'bad id' });
    expect(await deleteSessionBibliographyEntry('s1', 'e1')).toEqual({ ok: false, error: 'bad id' });
    stubJson(500, {});
    expect(await deleteSessionBibliographyEntry('s1', 'e1')).toEqual({ ok: false, error: 'HTTP 500' });
    stubThrow(new Error('del err'));
    expect(await deleteSessionBibliographyEntry('s1', 'e1')).toEqual({ ok: false, error: 'del err' });
  });
});
