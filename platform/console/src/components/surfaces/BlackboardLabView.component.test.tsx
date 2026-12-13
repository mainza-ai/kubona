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
});
