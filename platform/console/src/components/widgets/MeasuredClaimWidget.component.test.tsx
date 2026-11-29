import { describe, expect, it } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { MeasuredClaimWidget } from './MeasuredClaimWidget';
import type { CampaignState } from '@/types';

const campaign = {
  session_id: 's1',
  research_goal: 'H2',
  target_system: 'H2',
  quantum_factors: { qasm: 'OPENQASM 2.0;' },
  classical_anchor: {},
  trajectory: [],
  branches: [],
  epistemics: null,
  notebook: {
    id: 'nb', title: 'H2', created_at: '2026-01-01T00:00:00Z', classical_anchor: 'FCI',
    quantum_energy: -1.1, classical_energy: -1.137, delta_mha: 37, chemical_accuracy: false,
    provenance_hash: 'sha256:abc', epistemic_verdict: 'PROJECTION', sections: [],
  },
  measurement: {
    method: 'vqe', energy: -1.12, fci_exact_energy: -1.137, delta_mha: 17,
    uncertainty_mha: 3, chemical_accuracy: false, converged: true, measured: true,
    below_fci: false, job_id: 'job-1', backend: 'aer', claimable: true,
  },
  result_receipts: [{
    job_id: 'job-1', kind: 'vqe_run',
    result_receipt: { algorithm: 'ed25519', ledger_entry_hash: 'cafebabecafebabe', result_sha256: 'ab', signed: true },
  }],
  updated_at: '2026-01-01T00:00:00Z',
} as unknown as CampaignState;

describe('MeasuredClaimWidget in a real browser', () => {
  it('renders the measured claim with its job, anchor, and signed receipt', async () => {
    const screen = await render(<MeasuredClaimWidget campaign={campaign} />);
    const text = screen.container.textContent ?? '';
    expect(text).toContain('Measured claim');
    expect(text).toContain('-1.120000 Ha');
    expect(text).toContain('-1.137000 Ha');
    expect(text).toContain('17.000 mHa');
    expect(text).toContain('± 3.000 mHa');
    expect(text).toContain('job-1');
    expect(text).toContain('aer');
    expect(text).toContain('sha256:abc');
    expect(text).toContain('signed · ed25519 · cafebabecafebabe');
    expect(text).toContain('MEASURED');
  });

  it('marks notebook-only plan values as proposed, not measured', async () => {
    const planOnly = { ...campaign, measurement: undefined } as unknown as CampaignState;
    const screen = await render(<MeasuredClaimWidget campaign={planOnly} />);
    const text = screen.container.textContent ?? '';
    expect(text).toContain('Plan values — not a measured result');
    expect(text).toContain('PROPOSED');
    expect(text).not.toContain('signed ·');
    expect(text).toContain('not recorded');
  });

  it('offers next actions when no claim is recorded', async () => {
    let launched = 0;
    let opened = 0;
    const screen = await render(
      <MeasuredClaimWidget
        campaign={null}
        onLaunchExperiment={() => { launched += 1; }}
        onOpenResults={() => { opened += 1; }}
      />,
    );
    expect(screen.container.textContent).toContain('No measured claim is recorded for this campaign.');
    await screen.getByRole('button', { name: 'Launch an experiment' }).click();
    await screen.getByRole('button', { name: 'Open Results Studio' }).click();
    expect(launched).toBe(1);
    expect(opened).toBe(1);
  });
});
