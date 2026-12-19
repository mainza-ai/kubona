import { asRecord } from '@/lib/guards';
import { formatDecimal } from '@/lib/format-science';
import type { Job } from '@/types';

// Per-job measured summary, shared by Results Studio and the Preview Gallery.
// One row per job type: the latest COMPLETED job only. Every figure names the
// job it came from; energies never float unattributed. QEC rows are included
// so a QEC-only campaign is not silently empty.
export function num(v: unknown): number | null {
  return typeof v === 'number' && Number.isFinite(v) ? v : null;
}

export function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

// One measured row per job type: latest COMPLETED job only. Every figure
// names the job it came from; energies never float unattributed.
export function summarizeJob(job: Job): string | null {
  const r = asRecord(job.result_json);
  if (r.success === false) return null;
  const short = String(job.id).slice(0, 8);
  switch (job.job_type) {
    case 'circuit_run': {
      const counts = asRecord(r.counts);
      const cut = num(r.measured_cut);
      if (r.qaoa_meta && cut !== null) {
        const ratio = num(r.approximation_ratio);
        return `QAOA hardware cut ${cut.toFixed(4)}${ratio !== null ? ` · ratio ${ratio.toFixed(4)}` : ''} · ${str(r.resolved_backend) || str(r.backend) || str(r.provider) || 'hardware'} · job ${short}`;
      }
      const countedShots = Object.values(counts).reduce<number>(
        (a, v) => a + (typeof v === 'number' ? v : 0),
        0
      );
      const shots = countedShots > 0 ? countedShots : (num(r.shots) ?? 0);
      const backend =
        str(r.resolved_backend) ||
        str(r.backend) ||
        str(r.provider) ||
        str(asRecord(job.params_json).provider) ||
        'unknown backend';
      const compiler = job.compiler_used
        ? ` · compiled ${job.compiler_used}${job.fallback_estimate ? ' (estimate)' : ''}`
        : '';
      return `counts on ${backend} · ${shots} shots · job ${short}${compiler}`;
    }
    case 'hardware_experiment': {
      const e = num(r.energy);
      if (e === null) return null;
      const unc = num(r.uncertainty);
      const delta = num(r.delta_mha);
      const fci = num(r.fci_exact_energy);
      return `hardware VQE ${e.toFixed(6)} Ha${unc !== null ? ` ± ${(unc * 1000).toFixed(3)} mHa` : ''}${fci !== null ? ` vs FCI ${fci.toFixed(6)}` : ''}${delta !== null ? ` · Δ ${delta.toFixed(3)} mHa` : ''} · ${r.simulated_optimizer === false ? 'hardware-in-the-loop optimizer' : 'local optimizer'}${r.calibration_fresh === false ? ' · calibration STALE' : ''} · job ${short}`;
    }
    case 'qaoa_hardware': {
      const cut = num(r.measured_cut) ?? num(r.energy);
      if (cut === null) return null;
      const ratio = num(r.approximation_ratio);
      return `hardware QAOA cut ${cut.toFixed(4)}${ratio !== null ? ` · ratio ${ratio.toFixed(4)}` : ''} · ${r.simulated_optimizer === false ? 'hardware-in-the-loop optimizer' : 'local optimizer'} · job ${short}`;
    }
    case 'geometry_optimization': {
      const e = num(r.energy);
      const exact = num(r.fci_exact_energy);
      const rOpt = num(r.optimized_bond_distance);
      if (e === null || exact === null) return null;
      return `geometry optimized${rOpt !== null ? ` at R=${rOpt.toFixed(5)} Å` : ''} · VQE ${e.toFixed(6)} Ha vs FCI ${exact.toFixed(6)} · ${r.claimable === true ? 'claimable' : 'not claimable'} · job ${short}`;
    }
    case 'vqe_repeats': {
      const e = num(r.energy);
      const se = num(r.between_run_standard_error);
      if (e === null) return null;
      return `repeated VQE ${String(r.repeats ?? '?')} runs · mean ${e.toFixed(6)} Ha${se !== null ? ` · between-run SE ${(se * 1000).toFixed(3)} mHa` : ''} · ${r.claimable === true ? 'claimable' : 'not claimable'} · job ${short}`;
    }
    case 'thermodynamic_limit': {
      const finite = Array.isArray(r.finite_size) ? r.finite_size : [];
      const limit = r.thermodynamic_limit && typeof r.thermodynamic_limit === 'object' ? r.thermodynamic_limit as Record<string, unknown> : null;
      const limitEnergy = num(limit?.energy_per_site);
      if (finite.length === 0) return null;
      return `DMRG ${finite.length} sizes${limitEnergy !== null ? ` · exact limit ${limitEnergy.toFixed(6)} / site` : ' · no exact limit'} · classical baseline · job ${short}`;
    }
    case 'lattice_dynamics': {
      const times = Array.isArray(r.times) ? r.times : [];
      if (times.length === 0) return null;
      const last = asRecord(times[times.length - 1]);
      const mag = num(last.total_magnetization);
      return `2D TFIM quench ${String(r.rows)}×${String(r.cols)} · ${times.length} times${mag !== null ? ` · final total Mz ${mag.toFixed(4)}` : ''} · exact, not claimable · job ${short}`;
    }
    case 'spin_chain': {
      const e = num(r.energy);
      const exact = num(r.energy_exact);
      if (e === null || exact === null) return null;
      const unc = num(r.uncertainty);
      const gap = num(r.gap);
      return `spin chain ${str(r.model)} n=${num(r.n_sites) ?? '?'} E ${e.toFixed(6)} vs exact ${exact.toFixed(6)}${unc !== null ? ` ± ${unc.toFixed(6)}` : ''}${gap !== null ? ` · gap ${gap.toFixed(4)}` : ''} · ${r.claimable === true ? 'claimable' : 'not claimable'}${r.state_mode === 'exact' ? ' · exact-state readout' : r.ground_state_reached === false ? ' · VQE state not ground' : ''} · job ${short}`;
    }
    case 'reaction': {
      const e = num(r.reaction_energy);
      const exact = num(r.reaction_energy_exact);
      if (e === null || exact === null) return null;
      const unc = num(r.uncertainty);
      return `reaction ${str(r.reaction) || 'H2 -> 2 H'} ΔE ${e.toFixed(6)} Ha vs exact ${exact.toFixed(6)}${unc !== null ? ` ± ${unc.toFixed(6)}` : ''} · ${r.claimable === true ? 'claimable' : 'not claimable'} · job ${short}`;
    }
    case 'excited_state': {
      const g = num(r.ground_energy);
      const e = num(r.excited_energy);
      const gap = num(r.gap);
      if (g === null || e === null) return null;
      const gapExact = num(r.gap_exact);
      return `excited state ground ${g.toFixed(6)} · excited ${e.toFixed(6)}${gap !== null ? ` · gap ${gap.toFixed(5)}` : ''}${gapExact !== null ? ` vs exact ${gapExact.toFixed(5)}` : ''} · ${r.claimable === true ? 'claimable' : 'not claimable'} · job ${short}`;
    }
    case 'spin_chain_hardware': {
      const e = num(r.energy);
      const exact = num(r.energy_exact);
      if (e === null || exact === null) return null;
      const unc = num(r.uncertainty);
      return `hardware spin chain ${str(r.model)} n=${num(r.n_sites) ?? '?'} E ${e.toFixed(6)} vs exact ${exact.toFixed(6)}${unc !== null ? ` ± ${unc.toFixed(6)}` : ''} · ${r.claimable === true ? 'claimable' : 'not claimable'}${r.calibration_fresh === false ? ' · calibration STALE' : ''} · ${str(r.backend) || 'hardware'} · job ${short}`;
    }
    case 'conjecture_run': {
      const count = num(r.candidate_count);
      if (count === null) return null;
      const candidates = Array.isArray(r.candidates) ? r.candidates : [];
      const first = asRecord(candidates[0]);
      const law = str(first.law);
      return `math conjecture ${count} candidate(s)${law ? ` · ${law}` : ''} · ${str(r.novelty_status) || 'unclassified'} · finite-scope, not a theorem · job ${short}`;
    }
    case 'qaoa_run':
    case 'qaoa_hardware': {
      const ratio = num(r.approximation_ratio);
      const cut = num(r.energy) ?? num(r.measured_cut);
      const optimal = num(r.optimal_cut);
      if (cut === null) return null;
      return `QAOA MaxCut ${cut.toFixed(3)}${optimal !== null ? ` vs classical ${optimal}` : ''}${ratio !== null ? ` · ratio ${ratio.toFixed(4)}` : ''} · job ${short}`;
    }
    case 'vqe_run': {
      const e = num(r.energy);
      const fci = num(r.fci_exact_energy);
      const delta = num(r.delta_mha);
      if (e === null) return null;
      const unc = num(r.uncertainty);
      const fullSpace = str(r.full_space_status);
      return `VQE ${e.toFixed(6)} Ha${unc !== null ? ` ± ${(unc * 1000).toFixed(3)} mHa` : ''}${fci !== null ? ` vs FCI ${fci.toFixed(6)} Ha` : ''}${delta !== null ? ` · Δ ${delta.toFixed(3)} mHa` : ''}${fullSpace && fullSpace !== 'within_target' ? ` · full-space ${fullSpace.replace(/_/g, ' ')}` : ''} · ${str(r.backend) || 'simulator'} · job ${short}`;
    }
    case 'vqe_pes':
    case 'hardware_pes': {
      const pts = Array.isArray(r.points) ? r.points : [];
      if (pts.length === 0) return null;
      let min = asRecord(pts[0]);
      let closest = asRecord(pts[0]);
      for (const p of pts) {
        const rec = asRecord(p);
        if ((num(rec.energy) ?? Infinity) < (num(min.energy) ?? Infinity)) min = rec;
        if ((num(rec.delta_mha) ?? Infinity) < (num(closest.delta_mha) ?? Infinity)) closest = rec;
      }
      const minR = num(min.bond_distance);
      const closeR = num(closest.bond_distance);
      return `VQE PES ${pts.length} points${minR !== null ? ` · min E R=${minR.toFixed(4)} Å` : ''}${closeR !== null ? ` · closest R=${closeR.toFixed(4)} Å` : ''} · job ${short}`;
    }
    case 'krylov_solve':
    case 'krylov_json': {
      const e = num(r.ground_state_energy);
      if (e === null) return null;
      return `ground state ${e.toFixed(5)} Ha (classical emulation) · job ${short}`;
    }
    case 'classical_anchor': {
      const fci = num(r.fci_exact_energy);
      const mol = str(r.molecule) || 'molecule';
      if (fci === null) return null;
      return `${mol} FCI ${fci.toFixed(5)} Ha · job ${short}`;
    }
    case 'claim_eval': {
      const pass = r.passes_chemical_accuracy === true;
      const delta = num(r.delta_mha);
      return `claim ${pass ? 'PASSED' : 'FAILED'}${delta !== null ? ` · Δ ${delta.toFixed(2)} mHa` : ''} · job ${short}`;
    }
    case 'mitigate':
    case 'mitigate_json': {
      const mit = num(r.mitigated_value);
      const method = str(r.method_used) || 'mitigation';
      if (mit === null) return null;
      return `${method}: mitigated ${mit.toFixed(6)} · job ${short}`;
    }
    case 'circuit_cut': {
      const frags = Array.isArray(r.fragments) ? r.fragments.length : 0;
      return `cut into ${frags} fragments · job ${short}`;
    }
    case 'pes_sweep': {
      const pts = Array.isArray(r.points) ? r.points : [];
      const measured = pts.filter((p) => num(asRecord(p).fci_energy) !== null);
      if (measured.length === 0) return null;
      let best = asRecord(measured[0]);
      for (const p of measured) {
        const rec_p = asRecord(p);
        if ((num(rec_p.fci_energy) ?? Infinity) < (num(best.fci_energy) ?? Infinity)) best = rec_p;
      }
      const bestR = num(best.r);
      return `${measured.length}/${pts.length} geometries · coarse min${bestR !== null ? ` near R=${bestR.toFixed(4)} Å` : ''} · job ${short}`;
    }
    case 'qec_code_eval':
    case 'qec_distance': {
      const code = str(r.code_name) || str(r.code_family) || 'QEC code';
      const n = num(r.n), k = num(r.k), d = num(r.d);
      const dKind = str(r.d_kind) === 'proved' ? 'proved' : str(r.d_kind) || 'unproved';
      const fom = num(r.fom);
      const dims = n !== null && k !== null
        ? ` [[${n},${k}${d !== null ? `,${d}` : ''}]]`
        : '';
      return `QEC ${code}${dims}${d !== null ? ` · d ${dKind}` : ''}${fom !== null ? ` · FOM ${fom.toFixed(2)}` : ''} · job ${short}`;
    }
    case 'qec_memory_sim': {
      const code = str(r.code_name) || str(r.code_family) || 'QEC memory';
      const n = num(r.n), k = num(r.k);
      const ler = num(r.ler);
      const lo = num(r.ci_low), hi = num(r.ci_high);
      const level = num(r.ci_level);
      const decoder = str(r.decoder);
      const dCirc = num(r.d_circ);
      const dims = n !== null && k !== null ? ` [[${n},${k}]]` : '';
      if (ler === null) return null;
      return `QEC memory ${code}${dims} · LER ${ler.toFixed(4)}${lo !== null && hi !== null ? ` [${lo.toFixed(4)}, ${hi.toFixed(4)}]${level !== null ? ` @ ${(level * 100).toFixed(0)}%` : ''}` : ''}${decoder ? ` · ${decoder}` : ''}${dCirc !== null ? ` d_circ=${dCirc}` : ''} · job ${short}`;
    }
    case 'qec_campaign_a': {
      const code = str(r.code_name) || str(r.code_family) || 'QEC code';
      const n = num(r.n), k = num(r.k), d = num(r.d);
      const evals = num(r.evaluations);
      const dims = n !== null && k !== null ? ` [[${n},${k}${d !== null ? `,${d}` : ''}]]` : '';
      return `QEC campaign A ${code}${dims}${evals !== null ? ` · ${evals} evaluations` : ''}${r.promoted === true ? ' · promoted' : ''} · job ${short}`;
    }
    case 'qec_campaign_b': {
      const code = str(r.code_name) || str(r.code_family) || 'QEC campaign B';
      const n = num(r.n), k = num(r.k);
      const ler = num(r.ler);
      const p = num(r.p_physical);
      const decoder = str(r.decoder);
      if (ler === null) return null;
      return `QEC campaign B ${code}${n !== null && k !== null ? ` [[${n},${k}]]` : ''} · LER ${ler.toFixed(4)}${p !== null ? ` @ p=${p}` : ''}${decoder ? ` · ${decoder}` : ''} · job ${short}`;
    }
    case 'qec_magic_state_search': {
      const code = str(r.code_name) || 'magic-state code';
      const n = num(r.n), k = num(r.k), d = num(r.d);
      const gamma = num(r.gamma);
      const dims = n !== null && k !== null ? ` [[${n},${k}${d !== null ? `,${d}` : ''}]]` : '';
      return `magic-state ${code}${dims}${gamma !== null ? ` · gamma ${gamma.toFixed(3)}` : ''} · ${r.verified === true ? 'verified' : 'checked'} · job ${short}`;
    }
    case 'bio_align': {
      const hits = Array.isArray(r.hits) ? r.hits.map((h) => asRecord(h)) : [];
      const best = asRecord(r.best ?? hits[0]);
      const tm = num(best.tm_score);
      if (tm === null) return null;
      const rmsd = num(best.rmsd);
      const aligned = num(best.aligned_residues);
      return `BioAlign ${str(r.mode) || 'align'} · best ${str(best.target_id) || '?'} · TM ${formatDecimal(tm, 4)}${rmsd !== null ? ` · RMSD ${formatDecimal(rmsd, 3)} Å` : ''}${aligned !== null ? ` · ${aligned} aligned` : ''} · computational only, not claimable · job ${short}`;
    }
    case 'classical_challenger': {
      const primary = str(r.primary_method);
      const e = num(r.primary_energy_hartree);
      if (!primary || e === null) return null;
      const methods = Array.isArray(r.methods) ? r.methods.map((m) => asRecord(m)) : [];
      const ok = methods.filter((m) => m.success === true).length;
      return `classical challenger ${primary} ${e.toFixed(6)} Ha · ${ok}/${methods.length} methods · classical only, not claimable · job ${short}`;
    }
    case 'chemistry_active_space': {
      const rec = asRecord(r.recommended ?? asRecord(r.suggested_active_space));
      const ncas = num(rec.ncas);
      const nelecas = num(rec.nelecas);
      if (ncas === null || nelecas === null) return null;
      const method = str(rec.selection_method);
      const policy = str(r.active_space_policy_hash).slice(0, 12);
      return `active-space candidate CAS(${nelecas},${ncas})${method ? ` ${method}` : ''}${policy ? ` · policy ${policy}` : ''} · advisory only, not claimable · job ${short}`;
    }
    case 'periodic_band_gap': {
      const gap = num(r.interacting_charge_gap_hartree);
      if (gap === null) return null;
      const model = str(r.model) || 'model';
      const sites = num(r.sites);
      return `periodic ${model}${sites !== null ? ` sites=${sites}` : ''} · charge gap ${gap.toFixed(6)} Ha · exact diagonalization toy model, not DFT · job ${short}`;
    }
    case 'sqd_offline': {
      const e = num(r.energy);
      const exact = num(r.active_space_fci_energy) ?? num(r.energy_exact);
      if (e === null || exact === null) return null;
      const delta = num(r.delta_mha);
      const method = str(asRecord(r.sqd).subspace_method) || str(r.subspace_method) || 'score';
      return `offline SQD ${e.toFixed(6)} Ha vs active-space CASCI ${exact.toFixed(6)}${delta !== null ? ` · Δ ${delta.toFixed(3)} mHa` : ''} · ${method} · ${r.claimable === true ? 'claimable' : 'not claimable'} · job ${short}`;
    }
    default:
      return null;
  }
}

