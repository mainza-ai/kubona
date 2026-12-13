import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { ResearchMapPanel } from './ResearchMapPanel';

afterEach(() => vi.unstubAllGlobals());

describe('ResearchMapPanel in a real browser (H-03)', () => {
  it('explains that a session is required instead of inventing atoms', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 503, json: async () => ({ message: 'map offline' }), text: async () => 'map offline',
    }));
    const screen = await render(<ResearchMapPanel />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Kubona Alien Sampler');
    await screen.getByRole('button', { name: 'Sample Alien Hypotheses' }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('Select an active campaign session');
    expect(screen.container.textContent ?? '').not.toContain('Sampled 0');
  });

  it('pins an atom, filters proposals and sends the focus with the next sample', async () => {
    const bodies: Array<Record<string, unknown>> = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const path = new URL(String(url)).pathname;
      const method = (init?.method ?? 'GET').toUpperCase();
      if (method === 'GET' && path.includes('/literature/map/status')) {
        return { ok: true, status: 200, json: async () => ({ enabled: true, air_gapped: false }) };
      }
      if (method === 'POST' && path === '/api/sampler/propose') {
        bodies.push(JSON.parse(String(init?.body)) as Record<string, unknown>);
        return {
          ok: true, status: 200,
          json: async () => ({
            atoms: [
              { atom_id: 'a1', atom_type: 'job', label: 'vqe', is_negative: false },
              { atom_id: 'a2', atom_type: 'qec', label: 'surface', is_negative: false },
            ],
            proposals: [
              { proposal_id: 'p1', statement: 's1', falsifier: 'f1', spec_patch: {}, alienness_score: 0.5, coherence: 0.7, cognitive_availability: 0.6, execution_availability: 0.9, atoms: [{ atom_id: 'a1', atom_type: 'job', label: 'vqe' }] },
              { proposal_id: 'p2', statement: 's2', falsifier: 'f2', spec_patch: {}, alienness_score: 0.6, coherence: 0.8, cognitive_availability: 0.5, execution_availability: 0.8, atoms: [{ atom_id: 'a2', atom_type: 'qec', label: 'surface' }] },
            ],
          }),
        };
      }
      return { ok: false, status: 404, json: async () => ({ message: 'unexpected' }) };
    });
    const screen = await render(<ResearchMapPanel sessionId="s1" />);
    await screen.getByRole('button', { name: 'Sample Alien Hypotheses' }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('p1');
    await screen.getByRole('button', { name: /qec:surface/ }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('showing 1 of 2');
    await screen.getByRole('button', { name: 'Sample Alien Hypotheses' }).click();
    await expect.poll(() => bodies.length).toBe(2);
    expect(bodies[1].focus_atom_ids).toEqual(['a2']);
  });
});
