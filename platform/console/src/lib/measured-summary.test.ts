import { describe, expect, it } from 'vitest';
import { summarizeJob } from './measured-summary';
import type { Job } from '@/types';

function job(job_type: string, result_json: Record<string, unknown>): Job {
  return {
    id: 'abcdef12-3456-7890-abcd-ef1234567890',
    session_id: 's1',
    status: 'COMPLETED',
    job_type,
    params_json: {},
    result_json,
    created_at: '2026-11-29T00:00:00Z',
    completed_at: '2026-11-29T00:01:00Z',
  } as unknown as Job;
}

describe('summarizeJob QEC coverage', () => {
  it('renders a proved-distance code evaluation', () => {
    const text = summarizeJob(job('qec_code_eval', {
      code_name: 'weight5_bb', n: 18, k: 4, d: 3, d_kind: 'proved', fom: 2,
    }));
    expect(text).toContain('weight5_bb');
    expect(text).toContain('[[18,4,3]]');
    expect(text).toContain('d proved');
    expect(text).toContain('FOM 2.00');
    expect(text).toContain('abcdef12');
  });

  it('renders a memory LER with its interval and decoder', () => {
    const text = summarizeJob(job('qec_memory_sim', {
      code_name: 'weight5_bb', n: 18, k: 4, ler: 0.059, ci_low: 0.046, ci_high: 0.0754,
      ci_level: 0.99, decoder: 'bposd', d_circ: 3,
    }));
    expect(text).toContain('LER 0.0590');
    expect(text).toContain('[0.0460, 0.0754]');
    expect(text).toContain('@ 99%');
    expect(text).toContain('bposd');
  });

  it('renders campaign A/B and magic-state rows without inventing fields', () => {
    const a = summarizeJob(job('qec_campaign_a', { code_name: 'weight5_bb', n: 18, k: 4, d: 3, evaluations: 4, promoted: true }));
    expect(a).toContain('4 evaluations');
    expect(a).toContain('promoted');
    const b = summarizeJob(job('qec_campaign_b', { code_name: 'weight5_bb', n: 18, k: 4, ler: 0.0625, p_physical: 0.003, decoder: 'bplsd' }));
    expect(b).toContain('LER 0.0625');
    expect(b).toContain('p=0.003');
    const magic = summarizeJob(job('qec_magic_state_search', { code_name: 'Reed-Muller', n: 15, k: 1, d: 3, gamma: 2.465, verified: true }));
    expect(magic).toContain('gamma 2.465');
    expect(magic).toContain('verified');
  });

  it('returns null when the required measurement is absent', () => {
    expect(summarizeJob(job('qec_memory_sim', { code_name: 'x' }))).toBeNull();
    expect(summarizeJob(job('unknown_kind', {}))).toBeNull();
  });
});
