import { describe, expect, it } from 'vitest';
import { summarizeJob, num, str } from './measured-summary';
import type { Job } from '@/types';

function job(job_type: string, result_json: Record<string, unknown>, extra: Partial<Job> = {}): Job {
  return {
    id: 'abcdef12-3456-7890-abcd-ef1234567890',
    session_id: 's1',
    status: 'COMPLETED',
    job_type,
    params_json: {},
    result_json,
    created_at: '2026-11-29T00:00:00Z',
    completed_at: '2026-11-29T00:01:00Z',
    ...extra,
  } as unknown as Job;
}

describe('measured-summary primitives', () => {
  it('accepts only finite numbers and strings', () => {
    expect(num(1.5)).toBe(1.5);
    expect(num('1.5')).toBeNull();
    expect(num(Number.NaN)).toBeNull();
    expect(num(Infinity)).toBeNull();
    expect(num(null)).toBeNull();
    expect(str('x')).toBe('x');
    expect(str(3)).toBe('');
  });

  it('refuses a job whose result reports failure', () => {
    expect(summarizeJob(job('vqe_run', { success: false, energy: -1.1 }))).toBeNull();
  });
});

describe('measured-summary circuit and hardware rows', () => {
  it('summarizes QAOA hardware cuts with and without a ratio', () => {
    const withRatio = summarizeJob(job('circuit_run', {
      qaoa_meta: { layers: 2 }, measured_cut: 12.3456, approximation_ratio: 0.9876, resolved_backend: 'ibm_fez',
    }));
    expect(withRatio).toContain('QAOA hardware cut 12.3456');
    expect(withRatio).toContain('ratio 0.9876');
    expect(withRatio).toContain('ibm_fez');
    const noRatio = summarizeJob(job('circuit_run', { qaoa_meta: {}, measured_cut: 3, backend: 'ibm_kingston' }));
    expect(noRatio).toContain('QAOA hardware cut 3.0000');
    expect(noRatio).toContain('ibm_kingston');
  });

  it('summarizes raw counts with backend fallbacks, shots and compiler suffixes', () => {
    const counted = summarizeJob(job('circuit_run', {
      counts: { '00': 400, '11': 600, bad: 'x' }, backend: 'ibm_fez', compiler_used: 'qiskit', fallback_estimate: true,
    }, { compiler_used: 'qiskit', fallback_estimate: true }));
    expect(counted).toContain('1000 shots');
    expect(counted).toContain('compiled qiskit (estimate)');
    const provider = summarizeJob(job('circuit_run', { counts: {}, provider: 'quera', shots: 512 }));
    expect(provider).toContain('quera');
    expect(provider).toContain('512 shots');
    const paramsProvider = summarizeJob(job('circuit_run', { counts: {} }, { params_json: { provider: 'ionq' } }));
    expect(paramsProvider).toContain('ionq');
    const unknown = summarizeJob(job('circuit_run', { counts: {} }));
    expect(unknown).toContain('unknown backend');
    const compiled = summarizeJob(job('circuit_run', { counts: {}, resolved_backend: 'ibm' }, { compiler_used: 'tket' }));
    expect(compiled).toContain('compiled tket');
  });

  it('summarizes hardware VQE with uncertainty, FCI, delta and calibration state', () => {
    const text = summarizeJob(job('hardware_experiment', {
      energy: -1.137, uncertainty: 0.004, delta_mha: 0.27, fci_exact_energy: -1.13727,
      simulated_optimizer: false, calibration_fresh: false,
    }));
    expect(text).toContain('hardware VQE -1.137000 Ha');
    expect(text).toContain('4.000 mHa');
    expect(text).toContain('vs FCI -1.137270');
    expect(text).toContain('Δ 0.270 mHa');
    expect(text).toContain('hardware-in-the-loop optimizer');
    expect(text).toContain('calibration STALE');
    const minimal = summarizeJob(job('hardware_experiment', { energy: -1 }));
    expect(minimal).toContain('local optimizer');
    expect(summarizeJob(job('hardware_experiment', {}))).toBeNull();
  });

  it('summarizes QAOA hardware rows from cut or energy', () => {
    const cut = summarizeJob(job('qaoa_hardware', { measured_cut: 9.5, approximation_ratio: 0.9, simulated_optimizer: false }));
    expect(cut).toContain('hardware QAOA cut 9.5000');
    expect(cut).toContain('hardware-in-the-loop optimizer');
    const energy = summarizeJob(job('qaoa_hardware', { energy: 4 }));
    expect(energy).toContain('4.0000');
    expect(energy).toContain('local optimizer');
    expect(summarizeJob(job('qaoa_hardware', {}))).toBeNull();
  });
});

describe('measured-summary chemistry rows', () => {
  it('summarizes geometry optimization', () => {
    const text = summarizeJob(job('geometry_optimization', {
      energy: -1.1, fci_exact_energy: -1.137, optimized_bond_distance: 0.7414, claimable: true,
    }));
    expect(text).toContain('R=0.74140 Å');
    expect(text).toContain('claimable');
    const bare = summarizeJob(job('geometry_optimization', { energy: -1.1, fci_exact_energy: -1.137, claimable: false }));
    expect(bare).toContain('not claimable');
    expect(summarizeJob(job('geometry_optimization', { energy: -1.1 }))).toBeNull();
  });

  it('summarizes repeated VQE', () => {
    const text = summarizeJob(job('vqe_repeats', {
      energy: -1.1, between_run_standard_error: 0.002, repeats: 4, claimable: true,
    }));
    expect(text).toContain('4 runs');
    expect(text).toContain('between-run SE 2.000 mHa');
    const bare = summarizeJob(job('vqe_repeats', { energy: -1.1 }));
    expect(bare).toContain('? runs');
    expect(summarizeJob(job('vqe_repeats', {}))).toBeNull();
  });

  it('summarizes thermodynamic limits', () => {
    const text = summarizeJob(job('thermodynamic_limit', {
      finite_size: [2, 4, 6], thermodynamic_limit: { energy_per_site: -0.4433 },
    }));
    expect(text).toContain('3 sizes');
    expect(text).toContain('exact limit');
    const bare = summarizeJob(job('thermodynamic_limit', { finite_size: [2] }));
    expect(bare).toContain('no exact limit');
    expect(summarizeJob(job('thermodynamic_limit', { finite_size: [] }))).toBeNull();
    expect(summarizeJob(job('thermodynamic_limit', {}))).toBeNull();
  });

  it('summarizes lattice dynamics', () => {
    const text = summarizeJob(job('lattice_dynamics', {
      rows: 2, cols: 3, times: [{ total_magnetization: 0.1234 }],
    }));
    expect(text).toContain('2×3');
    expect(text).toContain('final total Mz 0.1234');
    const bare = summarizeJob(job('lattice_dynamics', { times: [{}] }));
    expect(bare).toContain('1 times');
    expect(summarizeJob(job('lattice_dynamics', { times: [] }))).toBeNull();
  });

  it('summarizes spin chains with modes and gaps', () => {
    const text = summarizeJob(job('spin_chain', {
      model: 'tfim', n_sites: 4, energy: -1, energy_exact: -1.1, uncertainty: 0.01, gap: 0.2,
      claimable: true, state_mode: 'exact',
    }));
    expect(text).toContain('tfim n=4');
    expect(text).toContain('± 0.010000');
    expect(text).toContain('gap 0.2000');
    expect(text).toContain('exact-state readout');
    const notGround = summarizeJob(job('spin_chain', {
      model: 'xxz', energy: -1, energy_exact: -1.1, ground_state_reached: false, claimable: false,
    }));
    expect(notGround).toContain('VQE state not ground');
    expect(summarizeJob(job('spin_chain', { energy: -1 }))).toBeNull();
  });

  it('summarizes reactions', () => {
    const text = summarizeJob(job('reaction', {
      reaction_energy: 0.1, reaction_energy_exact: 0.11, uncertainty: 0.002, reaction: 'H2 + F', claimable: true,
    }));
    expect(text).toContain('H2 + F');
    expect(text).toContain('claimable');
    const fallback = summarizeJob(job('reaction', { reaction_energy: 0.1, reaction_energy_exact: 0.11 }));
    expect(fallback).toContain('H2 -> 2 H');
    expect(summarizeJob(job('reaction', { reaction_energy: 0.1 }))).toBeNull();
  });

  it('summarizes excited states', () => {
    const text = summarizeJob(job('excited_state', {
      ground_energy: -1.1, excited_energy: -0.9, gap: 0.2, gap_exact: 0.21, claimable: true,
    }));
    expect(text).toContain('gap 0.20000');
    expect(text).toContain('vs exact 0.21000');
    const bare = summarizeJob(job('excited_state', { ground_energy: -1.1, excited_energy: -0.9 }));
    expect(bare).toContain('not claimable');
    expect(summarizeJob(job('excited_state', { ground_energy: -1.1 }))).toBeNull();
  });

  it('summarizes hardware spin chains', () => {
    const text = summarizeJob(job('spin_chain_hardware', {
      model: 'tfim', n_sites: 4, energy: -1, energy_exact: -1.1, uncertainty: 0.02,
      claimable: true, calibration_fresh: false, backend: 'ibm_fez',
    }));
    expect(text).toContain('ibm_fez');
    expect(text).toContain('calibration STALE');
    const bare = summarizeJob(job('spin_chain_hardware', { energy: -1, energy_exact: -1.1 }));
    expect(bare).toContain('hardware');
    expect(summarizeJob(job('spin_chain_hardware', { energy: -1 }))).toBeNull();
  });

  it('summarizes conjectures', () => {
    const text = summarizeJob(job('conjecture_run', {
      candidate_count: 2, candidates: [{ law: 'x^n + y^n' }], novelty_status: 'novel',
    }));
    expect(text).toContain('2 candidate(s)');
    expect(text).toContain('x^n + y^n');
    expect(text).toContain('novel');
    const bare = summarizeJob(job('conjecture_run', { candidate_count: 1 }));
    expect(bare).toContain('unclassified');
    expect(summarizeJob(job('conjecture_run', {}))).toBeNull();
  });
});

describe('measured-summary QAOA, VQE and PES rows', () => {
  it('summarizes QAOA MaxCut runs', () => {
    const text = summarizeJob(job('qaoa_run', {
      energy: 5.5, optimal_cut: 6, approximation_ratio: 0.9167,
    }));
    expect(text).toContain('QAOA MaxCut 5.500');
    expect(text).toContain('vs classical 6');
    expect(text).toContain('ratio 0.9167');
    const measured = summarizeJob(job('qaoa_run', { measured_cut: 4 }));
    expect(measured).toContain('QAOA MaxCut 4.000');
    expect(summarizeJob(job('qaoa_run', {}))).toBeNull();
  });

  it('summarizes VQE runs with uncertainty, anchor, delta and full-space status', () => {
    const text = summarizeJob(job('vqe_run', {
      energy: -1.1, uncertainty: 0.003, fci_exact_energy: -1.137, delta_mha: 37,
      full_space_status: 'outside_target', backend: 'aer',
    }));
    expect(text).toContain('VQE -1.100000 Ha');
    expect(text).toContain('3.000 mHa');
    expect(text).toContain('vs FCI -1.137000 Ha');
    expect(text).toContain('Δ 37.000 mHa');
    expect(text).toContain('full-space outside target');
    expect(text).toContain('aer');
    const within = summarizeJob(job('vqe_run', { energy: -1.1, full_space_status: 'within_target' }));
    expect(within).toContain('simulator');
    expect(within).not.toContain('full-space');
    expect(summarizeJob(job('vqe_run', {}))).toBeNull();
  });

  it('summarizes VQE PES points', () => {
    const text = summarizeJob(job('vqe_pes', {
      points: [
        { bond_distance: 0.5, energy: -1.0, delta_mha: 40 },
        { bond_distance: 0.7414, energy: -1.137, delta_mha: 0.3 },
        { bond_distance: 1.5, energy: -1.05, delta_mha: 5 },
      ],
    }));
    expect(text).toContain('3 points');
    expect(text).toContain('min E R=0.7414 Å');
    expect(text).toContain('closest R=0.7414 Å');
    const hardware = summarizeJob(job('hardware_pes', { points: [{}] }));
    expect(hardware).toContain('1 points');
    expect(summarizeJob(job('vqe_pes', { points: [] }))).toBeNull();
  });

  it('summarizes krylov and classical anchors', () => {
    expect(summarizeJob(job('krylov_solve', { ground_state_energy: -1.137 }))).toContain('ground state -1.13700');
    expect(summarizeJob(job('krylov_json', {}))).toBeNull();
    expect(summarizeJob(job('classical_anchor', { fci_exact_energy: -1.137, molecule: 'H2' }))).toContain('H2 FCI');
    expect(summarizeJob(job('classical_anchor', { fci_exact_energy: -1.137 }))).toContain('molecule FCI');
    expect(summarizeJob(job('classical_anchor', {}))).toBeNull();
  });

  it('summarizes claim, mitigation, cut and sweep rows', () => {
    expect(summarizeJob(job('claim_eval', { passes_chemical_accuracy: true, delta_mha: 0.4 }))).toContain('PASSED');
    expect(summarizeJob(job('claim_eval', { passes_chemical_accuracy: false }))).toContain('FAILED');
    expect(summarizeJob(job('mitigate', { mitigated_value: -1.1, method_used: 'ZNE' }))).toContain('ZNE: mitigated -1.100000');
    expect(summarizeJob(job('mitigate_json', { mitigated_value: -1.1 }))).toContain('mitigation: mitigated');
    expect(summarizeJob(job('mitigate', {}))).toBeNull();
    expect(summarizeJob(job('circuit_cut', { fragments: [1, 2, 3] }))).toContain('cut into 3 fragments');
    expect(summarizeJob(job('circuit_cut', {}))).toContain('cut into 0 fragments');
    const sweep = summarizeJob(job('pes_sweep', {
      points: [
        { r: 0.5, fci_energy: -1.0 },
        { r: 0.7414, fci_energy: -1.137 },
        { r: 1.2 },
      ],
    }));
    expect(sweep).toContain('2/3 geometries');
    expect(sweep).toContain('near R=0.7414 Å');
    expect(summarizeJob(job('pes_sweep', { points: [{ r: 1 }] }))).toBeNull();
  });
});

describe('measured-summary QEC fallbacks', () => {
  it('falls back to family names and omits absent dimensions', () => {
    expect(summarizeJob(job('qec_code_eval', { code_family: 'bb', n: 18 }))).toContain('QEC bb');
    expect(summarizeJob(job('qec_distance', { d: 4, d_kind: 'lower_bound' }))).toContain('QEC code');
    expect(summarizeJob(job('qec_code_eval', { code_name: 'x', d: 3, d_kind: 'proved' }))).toContain('d proved');
    expect(summarizeJob(job('qec_code_eval', { code_name: 'x' }))).not.toContain('· d ');
  });

  it('omits the interval when one bound is missing and labels the level', () => {
    const partial = summarizeJob(job('qec_memory_sim', { code_name: 'c', ler: 0.01, ci_low: 0.005 }));
    expect(partial).not.toContain('[');
    const full = summarizeJob(job('qec_memory_sim', { ler: 0.01, ci_low: 0.005, ci_high: 0.02 }));
    expect(full).toContain('[0.0050, 0.0200]');
    expect(full).not.toContain('@');
  });

  it('covers campaign and magic-state fallback labels', () => {
    expect(summarizeJob(job('qec_campaign_a', { code_family: 'bb' }))).toContain('QEC campaign A bb');
    expect(summarizeJob(job('qec_campaign_a', {}))).toContain('QEC code');
    expect(summarizeJob(job('qec_campaign_b', { code_family: 'bb', ler: 0.1 }))).toContain('QEC campaign B bb');
    expect(summarizeJob(job('qec_campaign_b', { ler: 0.1 }))).toContain('QEC campaign B');
    expect(summarizeJob(job('qec_magic_state_search', { gamma: 1.5 }))).toContain('magic-state code');
    expect(summarizeJob(job('qec_magic_state_search', { gamma: 1.5 }))).toContain('checked');
  });
});
