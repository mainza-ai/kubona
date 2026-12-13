import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { LabClaimsStudio } from './LabClaimsStudio';

afterEach(() => vi.unstubAllGlobals());

describe('LabClaimsStudio in a real browser (H-03)', () => {
  it('renders the record form with empty placeholders, no synthetic claim defaults', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 503, json: async () => ({ message: 'claims offline' }), text: async () => 'claims offline',
    }));
    const screen = await render(<LabClaimsStudio sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Subject');
    expect(screen.getByLabelText('Subject')).toBeTruthy();
    expect((screen.getByLabelText('Predicate').element() as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('Value').element() as HTMLInputElement).value).toBe('');
    expect(screen.container.textContent ?? '').not.toContain('undefined');
  });
});
