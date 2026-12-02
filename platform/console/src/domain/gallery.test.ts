import { describe, expect, it } from 'vitest';
import {
  measuredRowsFromJobs,
  orderFormalReceipts,
  orderQecRuns,
  pickCircuitSource,
  receiptForJob,
  signedReceiptCount,
  summarizeClaim,
} from './gallery';
import type { CampaignState, Job } from '@/types';
import type { QecRunRecord } from '@/lib/api';

function job(over: Partial<Job> & { id: string; job_type: string }): Job {
  return {
    session_id: 's1',
    status: 'COMPLETED',
    params_json: {},
    created_at: '2026-11-29T00:00:00Z',
    completed_at: '2026-11-29T00:01:00Z',
    ...over,
  } as Job;
}

describe('gallery receipt selection', () => {
  it('picks the newest completed circuit and labels its real dialect', () => {
    const jobs = [
      job({ id: 'old', job_type: 'vqe_run', completed_at: '2026-11-29T00:01:00Z', result_json: { ansatz_qasm: 'OPENQASM 2.0;' } }),
      job({ id: 'new', job_type: 'qaoa_run', completed_at: '2026-11-29T00:05:00Z', result_json: { circuit_qasm: 'OPENQASM 2.0;\nt q[0];', backend: 'aer' } }),
      job({ id: 'running', job_type: 'vqe_run', status: 'RUNNING', completed_at: undefined, result_json: { ansatz_qasm: 'OPENQASM 2.0;' } }),
    ];
    const picked = pickCircuitSource(jobs);
    expect(picked?.jobId).toBe('new');
    expect(picked?.language).toBe('qasm');
    expect(picked?.backend).toBe('aer');
  });

  it('recognises a served QIR payload as QIR, not QASM', () => {
    const picked = pickCircuitSource([
      job({ id: 'qir', job_type: 'circuit_run', result_json: { qir: 'define void @main() { ret void }' } }),
    ]);
    expect(picked?.language).toBe('qir');
  });

  it('never selects an incomplete job or an oversized source', () => {
    expect(pickCircuitSource([job({ id: 'r', job_type: 'vqe_run', status: 'FAILED', result_json: { ansatz_qasm: 'x' } })])).toBeNull();
    expect(pickCircuitSource([job({ id: 'big', job_type: 'vqe_run', result_json: { ansatz_qasm: 'x'.repeat(60001) } })])).toBeNull();
  });

  it('summarizes the latest completed job per type, including QEC', () => {
    const rows = measuredRowsFromJobs([
      job({ id: 'v1', job_type: 'vqe_run', completed_at: '2026-11-29T00:01:00Z', result_json: { energy: -1.1, fci_exact_energy: -1.2 } }),
      job({ id: 'v2', job_type: 'vqe_run', completed_at: '2026-11-29T00:02:00Z', result_json: { energy: -1.15, fci_exact_energy: -1.2, delta_mha: 5 } }),
      job({
        id: 'q1', job_type: 'qec_memory_sim', completed_at: '2026-11-29T00:03:00Z',
        result_json: { code_name: 'weight5_bb', n: 18, k: 4, ler: 0.059, ci_low: 0.046, ci_high: 0.0754, decoder: 'bposd', d_circ: 3 },
      }),
    ]);
    const byType = Object.fromEntries(rows.map((row) => [row.type, row.text]));
    expect(byType.vqe_run).toContain('-1.150000');
    expect(byType.qec_memory_sim).toContain('weight5_bb');
    expect(byType.qec_memory_sim).toContain('0.0590');
    expect(byType.qec_memory_sim).toContain('bposd');
  });

  it('orders runs and receipts newest-first', () => {
    const runs = orderQecRuns([
      { run_id: 'old', created_at: '2026-01-01T00:00:00Z' } as QecRunRecord,
      { run_id: 'new', created_at: '2026-02-01T00:00:00Z' } as QecRunRecord,
    ]);
    expect(runs.map((r) => r.run_id)).toEqual(['new', 'old']);
    const receipts = orderFormalReceipts([
      { event_id: 1, timestamp: '2026-01-01T00:00:00Z' },
      { event_id: 2, timestamp: '2026-02-01T00:00:00Z' },
    ]);
    expect(receipts.map((r) => r.event_id)).toEqual([2, 1]);
  });
});

const campaign = {
  session_id: 's1',
  research_goal: 'H2',
  target_system: 'H2',
  quantum_factors: {},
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
    method: 'vqe', energy: -1.12, fci_exact_energy: -1.137, delta_mha: 17, uncertainty_mha: 3,
    chemical_accuracy: false, converged: true, measured: true, below_fci: false,
    job_id: 'job-1', backend: 'aer', claimable: true,
  },
  result_receipts: [
    { job_id: 'job-1', kind: 'vqe_run', result_receipt: { algorithm: 'ed25519', ledger_entry_hash: 'abcdef', result_sha256: '123456', signed: true } },
    { job_id: 'job-2', kind: 'vqe_run', result_receipt: { algorithm: 'ed25519', ledger_entry_hash: 'other', result_sha256: 'other', signed: false } },
  ],
  updated_at: '2026-01-01T00:00:00Z',
} as unknown as CampaignState;

describe('campaign claim summary', () => {
  it('prefers the measured block and binds the receipt', () => {
    const claim = summarizeClaim(campaign);
    expect(claim?.measured).toBe(true);
    expect(claim?.energy).toBe(-1.12);
    expect(claim?.deltaMha).toBe(17);
    expect(claim?.jobId).toBe('job-1');
    expect(claim?.provenanceHash).toBe('sha256:abc');
    expect(receiptForJob(campaign, 'job-1')?.signed).toBe(true);
    expect(receiptForJob(campaign, 'missing')).toBeNull();
    expect(signedReceiptCount(campaign)).toBe(1);
  });

  it('falls back to notebook plan values and marks them unmeasured', () => {
    const planOnly = { ...campaign, measurement: undefined } as unknown as CampaignState;
    const claim = summarizeClaim(planOnly);
    expect(claim?.measured).toBe(false);
    expect(claim?.energy).toBe(-1.1);
    expect(claim?.exact).toBe(-1.137);
  });

  it('returns null when no energy is recorded', () => {
    const empty = { ...campaign, measurement: undefined, notebook: null } as unknown as CampaignState;
    expect(summarizeClaim(empty)).toBeNull();
    expect(summarizeClaim(null)).toBeNull();
  });

  it('derives recorded qubit count and non-zero depth from OpenQASM source (E2E-08)', () => {
    const qasm = [
      'OPENQASM 2.0;',
      'include "qelib1.inc";',
      'qreg q[4];',
      'ry(0.5) q[0];',
      'ry(0.5) q[1];',
      'cx q[0], q[1];',
      'cx q[1], q[2];',
      'rz(0.2) q[2];',
    ].join('\n');
    const picked = pickCircuitSource([
      {
        id: 'job-vqe-1',
        session_id: 's1',
        job_type: 'vqe_run',
        status: 'COMPLETED',
        params_json: '{}',
        result_json: JSON.stringify({ ansatz_qasm: qasm, backend: 'qiskit-aer' }),
        created_at: '2026-12-02T00:00:00Z',
        completed_at: '2026-12-02T00:01:00Z',
      } as unknown as Job,
    ]);
    expect(picked?.qubits).toBe(4);
    expect(picked?.depth).toBe(4);
  });
});
