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
    // PRA-01 exposes typed fields, not a raw JSON textarea.
    const residuals = screen.getByLabelText('Residuals (comma-separated)');
    expect((residuals.element() as HTMLInputElement).value).toContain('0.12');
    expect(screen.container.textContent ?? '').not.toContain('JSON Payload');
    await select.selectOptions('symbolic_regression');
    const xs = screen.getByLabelText('x values');
    expect((xs.element() as HTMLInputElement).value.split(',').length).toBe(10);
    expect(screen.container.textContent ?? '').not.toContain('undefined');
  });
});
