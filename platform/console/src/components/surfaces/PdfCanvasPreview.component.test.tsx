import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { PdfCanvasPreview } from './PdfCanvasPreview';

afterEach(() => vi.unstubAllGlobals());

describe('PdfCanvasPreview in a real browser (H-03)', () => {
  it('states a missing compiled PDF and offers Retry instead of a blank frame', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 404, json: async () => ({ message: 'no build' }), text: async () => 'no build',
    }));
    const screen = await render(<PdfCanvasPreview sessionId="s1" manuscriptId="ms1" buildHash="h1" />);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('could not be previewed');
    expect(screen.getByRole('button', { name: /Retry/i })).toBeTruthy();
    expect(screen.container.querySelector('iframe')).toBeNull();
  });
});
