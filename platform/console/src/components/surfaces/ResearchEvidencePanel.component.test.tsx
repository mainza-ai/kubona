import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { ResearchEvidencePanel } from './ResearchEvidencePanel';

afterEach(() => vi.unstubAllGlobals());

describe('ResearchEvidencePanel in a real browser (H-03)', () => {
  it('renders the preset-driven evidence workspace and survives capability refusal', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false,
      status: 503,
      json: async () => ({ message: 'worker offline' }),
      text: async () => 'worker offline',
    }));
    const screen = await render(<ResearchEvidencePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Research Evidence');
    const select = screen.getByLabelText('PRA Operation');
    expect(select.element().tagName).toBe('SELECT');
    // PRA-01 is the default and its payload sample is editable, not raw JSON typing.
    const payload = screen.getByLabelText('JSON Payload');
    expect((payload.element() as HTMLTextAreaElement).value).toContain('"residuals"');
    expect(screen.container.textContent ?? '').not.toContain('undefined');
  });
});
