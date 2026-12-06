import { describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { RobustnessMatrix } from './RobustnessMatrix';

describe('RobustnessMatrix in a real browser', () => {
  it('renders decoder × noise grid with sticky headers, best cell marker, and run inspection', async () => {
    const onSelectRun = vi.fn();
    const screen = await render(
      <RobustnessMatrix
        onSelectRun={onSelectRun}
        cells={[
          {
            runId: 'run_bposd_si1000',
            decoder: 'bp_osd',
            noiseModel: 'si1000',
            seedsCount: 3,
            shots: 4000,
            ler: 0.0021,
            ciLow: 0.0014,
            ciHigh: 0.0031,
            provenance: 'measured',
          },
          {
            runId: 'run_pym_si1000',
            decoder: 'pymatching',
            noiseModel: 'si1000',
            seedsCount: 3,
            shots: 4000,
            ler: 0.0064,
            ciLow: 0.0049,
            ciHigh: 0.0082,
            provenance: 'measured',
          },
          {
            runId: 'run_bposd_depol',
            decoder: 'bp_osd',
            noiseModel: 'depolarizing',
            seedsCount: 2,
            shots: 2000,
            ler: 0.0045,
            ciLow: 0.0031,
            ciHigh: 0.0065,
            provenance: 'reproduced',
          },
        ]}
      />,
    );

    const region = screen.getByRole('region', { name: /Multiverse Robustness Matrix/i }).element();
    expect(region.getAttribute('tabindex')).toBe('0');
    expect(region.querySelectorAll('td[data-best="true"]').length).toBe(1);
    await expect.element(screen.getByText('— not run')).toBeVisible();
    // Sparse 3/4 matrix must NOT over-claim REPRODUCED in the section header.
    const matrixRoot = screen.getByTestId('robustness-matrix').element();
    const headerBadge = matrixRoot.querySelector('div > div > span[data-provenance]');
    expect(headerBadge?.getAttribute('data-provenance')).toBe('measured');

    const inspectButtons = screen.getByRole('button', { name: 'inspect' }).all();
    await userEvent.click(inspectButtons[0]);
    expect(onSelectRun).toHaveBeenCalledWith('run_bposd_depol');
  });
});
