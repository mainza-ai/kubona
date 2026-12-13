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
});
