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

  it('summarizes BioAlign hits with the computational-only disclosure', () => {
    const text = summarizeJob(job('bio_align', {
      mode: 'search', claimable: false, experimental_validation: 'not_assessed',
      best: { target_id: 'near', tm_score: 0.7901, rmsd: 1.979, aligned_residues: 139 },
      hits: [{ target_id: 'near', tm_score: 0.7901, rmsd: 1.979, aligned_residues: 139 }],
    }));
    expect(text).toContain('BioAlign search');
    expect(text).toContain('best near');
    expect(text).toContain('TM 0.7901');
    expect(text).toContain('RMSD 1.979');
    expect(text).toContain('139 aligned');
    expect(text).toContain('computational only, not claimable');
    expect(summarizeJob(job('bio_align', { mode: 'align' }))).toBeNull();
  });

  it('summarizes new chemistry job kinds with their evidence disclosures', () => {
    const cc = summarizeJob(job('classical_challenger', {
      primary_method: 'fci', primary_energy_hartree: -1.13727, claimable: false,
      methods: [{ method: 'rhf', success: true }, { method: 'fci', success: true }],
    }));
    expect(cc).toContain('classical challenger fci -1.137270 Ha');
    expect(cc).toContain('2/2 methods');
    expect(cc).toContain('not claimable');
    const as = summarizeJob(job('chemistry_active_space', {
      recommended: { ncas: 4, nelecas: 4, selection_method: 'mp2_natural_orbital' },
      active_space_policy_hash: 'abcdef1234567890',
    }));
    expect(as).toContain('CAS(4,4)');
    expect(as).toContain('policy abcdef123456');
    expect(as).toContain('advisory only');
    const pb = summarizeJob(job('periodic_band_gap', { model: 'hubbard_1d', sites: 4, interacting_charge_gap_hartree: 0.5 }));
    expect(pb).toContain('periodic hubbard_1d sites=4');
    expect(pb).toContain('not DFT');
    const sqd = summarizeJob(job('sqd_offline', {
      energy: -1.1372, active_space_fci_energy: -1.13727, delta_mha: 0.07,
      subspace_method: 'ext', claimable: true, sqd: { subspace_method: 'ext' },
    }));
    expect(sqd).toContain('offline SQD');
    expect(sqd).toContain('ext');
    expect(sqd).toContain('claimable');
  });

  it('returns null when the required measurement is absent', () => {
    expect(summarizeJob(job('qec_memory_sim', { code_name: 'x' }))).toBeNull();
    expect(summarizeJob(job('unknown_kind', {}))).toBeNull();
  });
});


describe('measured summary null and fallback branches for new chemistry kinds', () => {
  it('returns null when required new-kind fields are absent', () => {
    expect(summarizeJob(job('bio_align', {}))).toBeNull();
    expect(summarizeJob(job('classical_challenger', { primary_energy_hartree: -1 }))).toBeNull();
    expect(summarizeJob(job('classical_challenger', { primary_method: 'fci' }))).toBeNull();
    expect(summarizeJob(job('chemistry_active_space', {}))).toBeNull();
    expect(summarizeJob(job('chemistry_active_space', { recommended: { ncas: 4 } }))).toBeNull();
    expect(summarizeJob(job('periodic_band_gap', {}))).toBeNull();
    expect(summarizeJob(job('sqd_offline', { energy: -1 }))).toBeNull();
    expect(summarizeJob(job('sqd_offline', { active_space_fci_energy: -1 }))).toBeNull();
  });

  it('renders fallbacks with missing optional fields and false claimable', () => {
    const bio = summarizeJob(job('bio_align', { best: { tm_score: 0.5 } }));
    expect(bio).toContain('BioAlign align');
    expect(bio).toContain('best ?');
    expect(bio).toContain('TM 0.5000');
    expect(bio).not.toContain('RMSD');
    const cc = summarizeJob(job('classical_challenger', { primary_method: 'mp2', primary_energy_hartree: -1, methods: 'bad' }));
    expect(cc).toContain('0/0 methods');
    const as = summarizeJob(job('chemistry_active_space', { recommended: { ncas: 2, nelecas: 2 } }));
    expect(as).toContain('CAS(2,2)');
    expect(as).not.toContain('policy');
    const pb = summarizeJob(job('periodic_band_gap', { interacting_charge_gap_hartree: 0.5 }));
    expect(pb).toContain('periodic model');
    expect(pb).not.toContain('sites=');
    const sqd = summarizeJob(job('sqd_offline', { energy: -1, active_space_fci_energy: -2, claimable: false }));
    expect(sqd).toContain('score');
    expect(sqd).toContain('not claimable');
    expect(sqd).not.toContain('Δ');
  });
});
