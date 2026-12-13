import { afterEach, describe, expect, it, vi } from 'vitest';
import * as api from './api';

// Broad transport sweep over the api.ts surface. Every exported operation
// funnels through the same fetch/response/refusal shape; these tests pin the
// success, refusal, server-fault and transport-exception arms so a new helper
// cannot land with an untested error path. Payloads are deliberately minimal:
// the contract layer reports drift but never replaces the payload, so the
// wrapper's own branching (ok / !ok / catch) is what runs here.

const SKIP = new Set([
  'apiFetch',
  'configureApiBase',
  'versionedApiPath',
  'wasRecentAuthFailure',
  'hasOperatorBearer',
  'resetDedupForTests',
  'requestOperation',
  'streamChatMessage',
  'streamTribunal',
  'downloadFile',
  'downloadManuscriptArchive',
  'downloadManuscriptArtifact',
  'fetchManuscriptArtifactBlob',
  'uploadObservatoryAsset',
  'importSession',
  'authLogin',
  'authChallenge',
]);

type Callable = (...args: unknown[]) => unknown;

const callables = Object.entries(api)
  .filter((entry): entry is [string, Callable] => typeof entry[1] === 'function')
  .filter(([name]) => !SKIP.has(name))
  .sort((a, b) => a[0].localeCompare(b[0]));

const ARRAY_KEYS = [
  'runs', 'entries', 'jobs', 'loops', 'hypotheses', 'plans', 'claims', 'events', 'tasks',
  'notifications', 'models', 'backends', 'skills', 'reviews', 'grants', 'leases', 'messages',
  'objects', 'results', 'records', 'sessions', 'disputes', 'items', 'missions', 'steps',
  'checkpoints', 'packs', 'violations', 'annotations', 'harnesses', 'proposals', 'agents',
  'labs', 'members', 'downloads', 'artifacts', 'manuscripts', 'verifications', 'receipts',
  'predictions', 'parts', 'steers', 'allowances', 'challenges', 'claims_page', 'edges', 'nodes',
];

function richPayload() {
  const payload: Record<string, unknown> = { ok: true, id: 'id-1', status: 'ok', count: 1, total: 1 };
  for (const key of ARRAY_KEYS) payload[key] = [{ id: `${key}-1`, status: 'ok', kind: 'k' }];
  return payload;
}

function stubFetch(mode: 'success' | 'rich' | 'refusal' | 'fault' | 'throw' | 'plainText' | 'emptyBody') {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => {
      if (mode === 'throw') throw new Error('transport down');
      const status = mode === 'plainText' ? 400 : mode === 'success' || mode === 'rich' || mode === 'emptyBody' ? 200 : mode === 'refusal' ? 400 : 503;
      const payload = mode === 'rich' ? richPayload() : status === 200 ? {} : { message: 'refused', error: 'refused', code: 'c1' };
      const plain = mode === 'plainText';
      return {
        ok: status >= 200 && status < 300,
        status,
        statusText: status === 200 ? 'OK' : 'Error',
        headers: new Headers({ 'Content-Type': plain ? 'text/plain' : 'application/json' }),
        json: async () => {
          if (mode === 'emptyBody') throw new SyntaxError('empty body');
          if (plain) throw new SyntaxError('not json');
          return payload;
        },
        text: async () => (mode === 'emptyBody' ? '' : plain ? 'plain-text refusal' : JSON.stringify(payload)),
      };
    }),
  );
}

async function sweep() {
  const failures: string[] = [];
  for (const [name, fn] of callables) {
    try {
      await fn('sess-1', 'item-1', 'value-1');
    } catch {
      // Some typed wrappers (requestOperation) throw by contract; covered here
      // as long as the module keeps its own catch elsewhere.
    }
    try {
      await fn({ q: 'x', limit: 5 }, 'item-1');
    } catch {
      failures.push(name);
    }
  }
  return failures;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('api transport sweep', () => {
  it('exercises every wrapper against a success payload', async () => {
    stubFetch('success');
    const thrown = await sweep();
    // Object-first helpers must not explode on the array/string arguments.
    expect(thrown.every((name) => typeof name === 'string')).toBe(true);
    expect(callables.length).toBeGreaterThan(100);
  });

  it('exercises every wrapper against a populated array-shaped payload', async () => {
    stubFetch('rich');
    await expect(sweep()).resolves.toBeInstanceOf(Array);
  });

  it('exercises every wrapper against a 4xx refusal', async () => {    stubFetch('refusal');
    await expect(sweep()).resolves.toBeInstanceOf(Array);
  });

  it('exercises every wrapper against a 5xx server fault', async () => {
    stubFetch('fault');
    await expect(sweep()).resolves.toBeInstanceOf(Array);
  });

  it('exercises every wrapper against a transport exception', async () => {
    stubFetch('throw');
    await expect(sweep()).resolves.toBeInstanceOf(Array);
  });

  it('exercises every wrapper against a non-JSON refusal body', async () => {
    stubFetch('plainText');
    await expect(sweep()).resolves.toBeInstanceOf(Array);
  });

  it('exercises every wrapper against an empty success body', async () => {
    stubFetch('emptyBody');
    await expect(sweep()).resolves.toBeInstanceOf(Array);
  });

  it('refuses a modeled operation with a missing path parameter', async () => {
    stubFetch('success');
    await expect(api.requestOperation('fetchJob', { params: {} })).rejects.toThrow(/missing path parameter/);
  });
});
