import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  fetchAllResearchCapabilities,
  fetchLiteratureMapStatus,
  fetchResearchCapabilities,
  proposeAlienHypotheses,
  runResearchEvidenceOp,
} from './research-evidence';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('research-evidence helpers', () => {
  it('fetches Go and Python research capabilities and runs PRA operations', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL): Promise<Partial<Response>> => {
        const url = String(input);
        if (url.includes('/api/research/capabilities')) {
          return {
            ok: true,
            status: 200,
            headers: new Headers({ 'Content-Type': 'application/json' }),
            json: async () => ({
              go: [{ kind: 'qec_threshold', domain: 'qec', summary: 'threshold' }],
              python: ['codesign_sweep'],
            }),
            text: async (): Promise<string> => '{}',
          };
        }
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'Content-Type': 'application/json' }),
          json: async () => ({ ok: true, result: { threshold: 0.01 } }),
          text: async (): Promise<string> => '{}',
        };
      }),
    );

    const go = await fetchResearchCapabilities();
    expect(go).toHaveLength(1);
    const all = await fetchAllResearchCapabilities();
    expect(all.python).toEqual(['codesign_sweep']);
    const op = await runResearchEvidenceOp('qec_threshold', { code: 'surface' });
    expect(op.ok).toBe(true);
  });

  it('handles LiteratureMapStatus success, non-ok, and transport error', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({
      ok: true,
      status: 200,
      json: async () => ({ lacuna_enabled: true, air_gapped: false }),
    })));
    const ok = await fetchLiteratureMapStatus();
    expect(ok?.lacuna_enabled).toBe(true);

    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 503 })));
    expect(await fetchLiteratureMapStatus()).toBeNull();

    vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('offline'); }));
    expect(await fetchLiteratureMapStatus()).toBeNull();
  });

  it('handles proposeAlienHypotheses success, refusals, and network errors', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({
      ok: true,
      status: 200,
      json: async () => ({ proposals: [{ title: 'Novel ansatz' }] }),
    })));
    const ok = await proposeAlienHypotheses({ session_id: 's1' });
    expect(ok.ok).toBe(true);

    vi.stubGlobal('fetch', vi.fn(async () => ({
      ok: false,
      status: 422,
      json: async () => ({ message: 'insufficient evidence' }),
    })));
    const msgErr = await proposeAlienHypotheses({ session_id: 's1' });
    expect(msgErr).toEqual({ ok: false, error: 'insufficient evidence' });

    vi.stubGlobal('fetch', vi.fn(async () => ({
      ok: false,
      status: 400,
      json: async () => ({ error: 'bad_request' }),
    })));
    const errField = await proposeAlienHypotheses({ session_id: 's1' });
    expect(errField).toEqual({ ok: false, error: 'bad_request' });

    vi.stubGlobal('fetch', vi.fn(async () => ({
      ok: false,
      status: 502,
      json: async () => { throw new SyntaxError('not json'); },
    })));
    const httpErr = await proposeAlienHypotheses({ session_id: 's1' });
    expect(httpErr).toEqual({ ok: false, error: 'HTTP 502' });

    vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('socket closed'); }));
    expect(await proposeAlienHypotheses({})).toEqual({ ok: false, error: 'socket closed' });

    vi.stubGlobal('fetch', vi.fn(async () => { throw 'raw_throw'; }));
    expect(await proposeAlienHypotheses({})).toEqual({ ok: false, error: 'raw_throw' });
  });
});
