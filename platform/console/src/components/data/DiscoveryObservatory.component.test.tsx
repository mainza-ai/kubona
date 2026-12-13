import { describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { DiscoveryObservatory } from './DiscoveryObservatory';

describe('DiscoveryObservatory in a real browser', () => {
  it('renders 11 paper mission stages, EIG rival discriminator, and clickable ledger run links', async () => {
    const onInspectRun = vi.fn();
    const screen = await render(
      <DiscoveryObservatory
        missionId="mis_paper_01"
        domain="paper"
        completedSteps={3}
        measuredSpendUsd={0}
        evidenceBasis="ledger_jobs"
        eigSelection={{
          experimentId: 'exp_bb72_vs_surf',
          rivalA: 'H_bb72',
          rivalB: 'H_surface_d7',
          expectedBits: 0.713,
          adjustedBits: 0.642,
          estimatedUsd: 0,
          simulatorTrustWarning: 'simulator calibration residual exceeds tolerance',
        }}
        evidenceRunIds={['run_001', 'run_002']}
        onInspectRun={onInspectRun}
      />,
    );

    const list = screen.getByRole('list', { name: 'paper mission stages' }).element();
    expect(list.querySelectorAll('li').length).toBe(11);
    expect(list.querySelectorAll('li[data-state="done"]').length).toBe(3);
    expect(list.querySelector('li[data-stage="preregister"]')?.getAttribute('data-state')).toBe('active');
    expect(screen.getByTestId('eig-discriminator-card').element().textContent).toContain('H_bb72');

    await userEvent.click(screen.getByRole('button', { name: 'run_001' }));
    expect(onInspectRun).toHaveBeenCalledWith('run_001');
  });
});

  it('renders a domain-specific rail from recorded step kinds (F-32)', async () => {
    const screen = await render(
      <DiscoveryObservatory
        missionId="mis_qec_01"
        domain="qec"
        completedSteps={0}
        measuredSpendUsd={0}
        completedStepKinds={['propose', 'review']}
      />,
    );
    const list = screen.getByRole('list', { name: 'qec mission stages' }).element();
    expect(Array.from(list.querySelectorAll('li')).map((li) => li.getAttribute('data-stage'))).toEqual([
      'propose', 'review', 'execute', 'verify', 'verdict',
    ]);
    expect(list.querySelector('li[data-stage="propose"]')?.getAttribute('data-state')).toBe('done');
    expect(list.querySelector('li[data-stage="review"]')?.getAttribute('data-state')).toBe('done');
    expect(list.querySelector('li[data-stage="execute"]')?.getAttribute('data-state')).toBe('active');
    expect(list.textContent).not.toContain('triage');
  });
