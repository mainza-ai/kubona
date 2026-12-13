import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { KeyRecoveryPanel } from './KeyRecoveryPanel';

afterEach(() => vi.unstubAllGlobals());

describe('KeyRecoveryPanel in a real browser (H-03)', () => {
  it('refuses rotation without a selected lab instead of silently doing nothing', async () => {
    vi.stubGlobal('fetch', async () => ({ ok: false, status: 404, json: async () => ({}), text: async () => '{}' }));
    const screen = await render(<KeyRecoveryPanel labs={[]} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Admin key recovery & rotation');
    const rotate = screen.getByRole('button', { name: /Rotate/i });
    expect((rotate.element() as HTMLButtonElement).disabled).toBe(true);
    expect(screen.container.textContent ?? '').not.toContain('undefined');
  });
});
