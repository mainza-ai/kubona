import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { OversightGovernancePanel } from './OversightGovernancePanel';

afterEach(() => vi.unstubAllGlobals());

describe('OversightGovernancePanel in a real browser (H-03)', () => {
  it('renders stage policy controls with an honest offline state', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 503, json: async () => ({ message: 'overseer offline' }), text: async () => 'overseer offline',
    }));
    const screen = await render(<OversightGovernancePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Stage Autonomy');
    expect(screen.getByLabelText('hypothesize stage policy')).toBeTruthy();
    expect(screen.getByRole('button', { name: /Save stage policy/i })).toBeTruthy();
    expect(screen.getByRole('button', { name: /Emergency Pause/i })).toBeTruthy();
  });
});
