import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { GenerativeUIStudio } from './GenerativeUIStudio';
import type { CampaignState } from '@/types';

// Surface 9 in a real browser: the gallery is a ledger-reading surface, so the
// tests stub the three receipt transports (jobs, formal verifications, QEC
// runs) and assert what the DOM actually renders for proposal-only and
// populated campaigns.

function json(body: unknown, status = 200) {
  return { ok: status < 400, status, json: async () => body } as unknown as Response;
}

function installFetch(over: {
  jobs?: unknown[];
  formal?: unknown[];
  qec?: unknown[];
  onJobs?: () => void;
} = {}) {
  const calls: Array<{ method: string; url: string }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const method = (init?.method ?? 'GET').toUpperCase();
    calls.push({ method, url });
    if (url.includes('/formal-verifications')) return json({ session_id: 'sess-test-01', verifications: over.formal ?? [] });
    if (url.includes('/api/qec/runs')) return json({ count: (over.qec ?? []).length, ok: true, runs: over.qec ?? [] });
    if (url.includes('/api/jobs')) {
      over.onJobs?.();
      return json({ jobs: over.jobs ?? [] });
    }
    return json({});
  });
  return calls;
}

const baseCampaign: CampaignState = {
  session_id: 'sess-test-01',
  research_goal: 'Lithium Hydride equilibrium state VQE',
  target_system: 'Lithium Hydride (LiH)',
  smiles: '[Li][H]',
  quantum_factors: {
    target_molecule: 'LiH',
    molecular_formula: 'LiH',
    bond_distance: 1.5957,
    active_electrons: 4,
    active_orbitals: 4,
    fermion_mapping: 'Parity',
    qubit_count: 4,
    circuit_depth: 8,
    two_qubit_gates: 3,
    ansatz_family: 'TwoLocal',
    recommended_backend: 'local_simulator',
    estimated_spend_usd: 0,
    qasm: 'OPENQASM 2.0;',
    dag_nodes: [],
    dag_edges: [],
    wire_cuts: [],
  },
  classical_anchor: {
    method: 'PySCF STO-3G FCI',
    fci_exact_energy: -7.88239,
    chemical_accuracy_limit: 1.6,
    anchor_computed: true,
  },
  trajectory: [],
  branches: [],
  epistemics: null,
  notebook: null,
  updated_at: '2026-10-18T00:00:00Z',
};

const populated: CampaignState = {
  ...baseCampaign,
  measurement: {
    method: 'vqe', energy: -7.88192, fci_exact_energy: -7.88239, delta_mha: 0.47,
    uncertainty_mha: 0.2, chemical_accuracy: true, converged: true, measured: true,
    below_fci: false, job_id: 'job-vqe-1', backend: 'aer', claimable: true,
  },
  notebook: {
    id: 'nb-1', title: 'LiH Notebook', created_at: '2026-10-18T00:00:00Z',
    classical_anchor: 'PySCF FCI', quantum_energy: -7.88192, classical_energy: -7.88239,
    delta_mha: 0.47, chemical_accuracy: true, provenance_hash: 'sha256:70a69dd84d5bfcf47',
    epistemic_verdict: 'PROJECTION', sections: [],
  },
  result_receipts: [{
    job_id: 'job-vqe-1', kind: 'vqe_run',
    result_receipt: { algorithm: 'ed25519', ledger_entry_hash: 'cafebabecafebabe', result_sha256: '1234', signed: true },
  }],
};

const completedJob = (over: Record<string, unknown>) => ({
  id: 'abcdef12-3456-7890-abcd-ef1234567890',
  session_id: 'sess-test-01',
  status: 'COMPLETED',
  job_type: 'vqe_run',
  params_json: {},
  created_at: '2026-11-29T00:00:00Z',
  completed_at: '2026-11-29T00:01:00Z',
  ...over,
});

const qasm = 'OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[4];\nh q[0];\nt q[0];\ntdg q[1];';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('Preview Gallery (Surface 9) in a real browser', () => {
  it('renders one named surface with a real filter group and honest empty cards', async () => {
    installFetch();
    const screen = await render(<GenerativeUIStudio campaign={baseCampaign} />);

    const text = screen.container.textContent ?? '';
    expect(text).toContain('Preview Gallery');
    expect(text).not.toContain('Surface 9');
    expect(screen.getByRole('group', { name: 'Gallery view' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'All' }).element().getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('button', { name: 'Circuit' }).element().getAttribute('aria-pressed')).toBe('false');

    expect(text).toContain('No measured claim is recorded for this campaign.');
    expect(text).toContain('No completed jobs yet');
    expect(text).toContain('No authoritative QEC run is recorded for this campaign.');
    expect(text).toContain('CASSCF(4e, 4o)');
    expect(text).toContain('No compiled circuit is recorded for this campaign.');
    expect(text).toContain('No comparator receipt');
    // F-19: the states widgets live only in the dedicated view (the old
    // duplicate "unwired preview" disclosure is gone).
    expect(text).not.toContain('unwired preview');
    await screen.getByRole('button', { name: 'Quantum States' }).click();
    await expect.poll(() => document.body.textContent ?? '').toContain('No shadow-tomography execution is recorded for this campaign.');
    expect(document.body.textContent ?? '').toContain('No epistemic manifold geometry is recorded for this campaign.');
    expect(text).toContain('No mandate required');
    // No illustrative demo values may leak into the gallery.
    expect(text).not.toContain('14.8x');
    expect(text).not.toContain('99.2%');
    expect(text).not.toContain('4.2x');
  });

  it('renders the measured claim, per-job rows, circuit, formal receipt, and QEC run', async () => {
    installFetch({
      jobs: [
        completedJob({ result_json: { ansatz_qasm: qasm, backend: 'aer', energy: -7.88192, fci_exact_energy: -7.88239, delta_mha: 0.47 } }),
        completedJob({
          id: 'qec-1', job_type: 'qec_memory_sim', result_json: {
            code_name: 'weight5_bb', n: 18, k: 4, ler: 0.059, ci_low: 0.046, ci_high: 0.0754,
            ci_level: 0.99, decoder: 'bposd', d_circ: 3,
          },
        }),
      ],
      formal: [{
        event_id: 780, timestamp: '2026-11-18T00:00:00Z', proof_hash: '4762a59cdeadbeef',
        theorem_names: ['ThreeStateSupercritical'], axioms_used: ['propext', 'Quot.sound'],
        verdict: 'live_kernel_proven',
      }],
      qec: [{
        run_id: 'qec_abc', code_family: 'weight5_bb', n: 18, k: 4, d_proved: 0,
        decoder: 'bposd', noise_model: 'heron_calibration', p_physical: 0.003, rounds: 2,
        shots: 1024, errors: 8, logical_error_rate: 0.059, ci_low: 0.046, ci_high: 0.0754,
        ci_level: 0.99, seeds: [7], execution_status: 'completed', measurement_status: 'valid',
        scientific_outcome: 'supports', created_at: '2026-11-29T00:00:00Z', experiment_key: 'k',
        code_canonical_hash: 'h', schedule_id: 's', basis: 'z',
      }],
    });
    const screen = await render(<GenerativeUIStudio campaign={populated} />);

    await vi.waitFor(() => expect(screen.container.textContent).toContain('Compiled Quantum Circuit (OpenQASM)'));
    const text = screen.container.textContent ?? '';
    expect(text).toContain('-7.881920 Ha');
    expect(text).toContain('0.470 mHa');
    expect(text).toContain('signed · ed25519 · cafebabecafebabe');
    expect(text).toContain('weight5_bb');
    expect(text).toContain('LER 0.0590');
    expect(text).toContain('4762a59cdeadbeef');
    expect(text).toContain('ThreeStateSupercritical');
    expect(text).toContain('live_kernel_proven');
    // OpenQASM T-count is derived from the recorded statements (t + tdg).
    const circuitCard = screen.container.querySelector('[data-provenance="recorded"]');
    expect(circuitCard?.textContent).toContain('T-Count');
    expect(circuitCard?.textContent).toContain('2');
    expect(circuitCard?.textContent).toContain('RECORDED');
  });

  it('filters by evidence class and reports the selected view to assistive tech', async () => {
    installFetch();
    const screen = await render(<GenerativeUIStudio campaign={baseCampaign} />);

    await screen.getByRole('button', { name: 'Circuit' }).click();
    await expect.poll(() => screen.container.querySelectorAll('h3')).toHaveLength(1);
    expect(screen.container.textContent).toContain('No compiled circuit is recorded');
    expect(screen.getByRole('button', { name: 'Circuit' }).element().getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('button', { name: 'All' }).element().getAttribute('aria-pressed')).toBe('false');

    await screen.getByRole('button', { name: 'Formal Proofs' }).click();
    await expect.poll(() => screen.container.querySelectorAll('h3')).toHaveLength(1);
    expect(screen.container.textContent).toContain('Lean 4 Goal Tree Inspector');
  });

  it('honours a controlled view and reports changes without local state', async () => {
    installFetch();
    const onViewChange = vi.fn();
    const screen = await render(
      <GenerativeUIStudio campaign={baseCampaign} view="spend" onViewChange={onViewChange} />,
    );
    expect(screen.container.textContent).toContain('Spend mandate');
    expect(screen.container.textContent).not.toContain('Molecular Active Space');
    await screen.getByRole('button', { name: 'Claims & Receipts' }).click();
    expect(onViewChange).toHaveBeenCalledWith('receipts');
  });

  it('routes metered authorization to the Action Gate and disables an unbound proposal', async () => {
    installFetch();
    const onReviewAtGate = vi.fn();
    const metered: CampaignState = {
      ...baseCampaign,
      quantum_factors: {
        ...baseCampaign.quantum_factors,
        recommended_backend: 'ibm_fez',
        estimated_spend_usd: 1.25,
        qasm: 'OPENQASM 2.0;',
      },
    };
    const screen = await render(
      <GenerativeUIStudio campaign={metered} tenantId="lab-1" view="spend" onReviewAtGate={onReviewAtGate} />,
    );
    const review = screen.getByRole('button', { name: 'Review at Action Gate' }).element() as HTMLButtonElement;
    expect(review.disabled).toBe(false);
    review.click();
    expect(onReviewAtGate).toHaveBeenCalledTimes(1);
    expect(screen.container.textContent).not.toContain('Authorize via Ed25519 Card');
    await screen.unmount();

    const unbound: CampaignState = {
      ...metered,
      quantum_factors: { ...metered.quantum_factors, qasm: '' },
    };
    const screen2 = await render(
      <GenerativeUIStudio campaign={unbound} tenantId="lab-1" view="spend" onReviewAtGate={onReviewAtGate} />,
    );
    const disabled = screen2.getByRole('button', { name: 'Review at Action Gate' }).element() as HTMLButtonElement;
    expect(disabled.disabled).toBe(true);
    expect(screen2.container.textContent).toContain('a bound program (no QASM)');
  });

  it('shows the no-campaign state without inventing a widget', async () => {
    const screen = await render(<GenerativeUIStudio campaign={null} />);
    const text = screen.container.textContent ?? '';
    expect(text).toContain('No campaign is selected.');
    expect(text).not.toContain('synthetic demo');
    expect(text).not.toContain('Molecular Active Space');
  });
});
