import { describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { QuantileDotplot } from './QuantileDotplot';

describe('QuantileDotplot in a real browser', () => {
  it('renders 20 quantile dots, exact ciLevel label (99% CI), accessible svg description, and clickable provenance run link', async () => {
    const onInspect = vi.fn();
    const screen = await render(
      <QuantileDotplot
        label="BB(6,6) Logical Error Rate"
        estimate={0.0024}
        ciLow={0.0018}
        ciHigh={0.0031}
        ciLevel={0.99}
        threshold={0.004}
        thresholdLabel="surface d=7"
        provenance="measured"
        runId="qec_run_abcdef123456"
        onInspectRun={onInspect}
      />,
    );

    const svg = screen.getByRole('img').element();
    expect(svg.querySelectorAll('circle').length).toBe(20);
    const descId = svg.getAttribute('aria-describedby');
    expect(descId).toBeTruthy();
    expect(document.getElementById(descId!)?.textContent).toContain('99% CI');
    expect(document.getElementById(descId!)?.textContent).toContain('20 equal-probability quantile dots');

    await userEvent.click(screen.getByRole('button', { name: /run qec_run_abcd/i }));
    expect(onInspect).toHaveBeenCalledWith('qec_run_abcdef123456');
  });

  it('degrades gracefully when bounds are non-finite', async () => {
    const screen = await render(
      <QuantileDotplot label="Incomplete Run" estimate={Number.NaN} ciLow={0} ciHigh={0.1} />,
    );
    await expect.element(screen.getByTestId('quantile-dotplot-empty')).toBeVisible();
  });
});
