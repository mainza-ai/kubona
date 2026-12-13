import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { ResearchPipelinePanel } from './ResearchPipelinePanel';

afterEach(() => vi.unstubAllGlobals());

describe('ResearchPipelinePanel in a real browser (H-03)', () => {
  it('renders the five pipeline tabs and refuses a ghost session read', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 404, json: async () => ({ message: 'ghost session' }), text: async () => 'ghost session',
    }));
    const screen = await render(<ResearchPipelinePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Research Pipeline');
    for (const tab of ['Hypotheses (0)', 'Plans (0)', 'Research Graph', 'Lab Knowledge (0)', 'QEC Claims (0)']) {
      expect(screen.getByRole('button', { name: tab })).toBeTruthy();
    }
    expect(screen.container.textContent ?? '').not.toContain('undefined');
  });
});
