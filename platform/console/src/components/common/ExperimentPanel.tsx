'use client';

import React, { useEffect, useRef, useState } from 'react';
import { Play } from 'lucide-react';
import { cancelQuantumJob, fetchJob, fetchJobs, jobStatusLabel, runExperiment } from '@/lib/api';
import { publishInvalidation, subscribeInvalidation } from '@/domain/invalidation';
import { newWriteRequestId } from '@/domain/write-settlement';
import { asRecord } from '@/lib/guards';
import { formatDecimal, formatPercent } from '@/lib/format-science';
import { Checkbox, Field, Select, TextArea } from '@/components/ui/Forms';
import { Badge } from '@/components/ui/Badge';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import { Button } from '@/components/ui/Button';
import type { Job } from '@/types';
import { HardwareLaunchPanel } from './HardwareLaunchPanel';

const PROMOTABLE_HARDWARE_JOB_TYPES = ['spin_chain', 'vqe_run', 'qaoa_run', 'vqe_pes'];

type Kind =
  | 'vqe'
  | 'geometry_optimization'
  | 'vqe_repeats'
  | 'pes'
  | 'qaoa'
  | 'excited_state'
  | 'reaction'
  | 'spin_chain'
  | 'thermodynamic_limit'
  | 'lattice_dynamics'
  | 'conjecture'
  | 'qec_code_eval'
  | 'qec_distance'
  | 'qec_memory_sim'
  | 'qec_campaign_b'
  | 'qec_campaign_a'
  | 'qec_magic_state_search'
  | 'bio_align'
  | 'classical_challenger'
  | 'chemistry_active_space'
  | 'periodic_band_gap'
  | 'sqd_offline';

const CHEMISTRY_KINDS = new Set<Kind>(['classical_challenger', 'chemistry_active_space', 'periodic_band_gap', 'sqd_offline']);

function exampleBioPdb(chain = 'A', phase = 0): string {
  const lines: string[] = [];
  const rounded = (value: number): string => String(Math.round(value * 1000) / 1000);
  for (let i = 0; i < 12; i += 1) {
    const angle = ((i + phase) * 100 * Math.PI) / 180;
    const x = rounded(2.3 * Math.cos(angle));
    const y = rounded(2.3 * Math.sin(angle));
    const z = rounded(1.5 * i);
    const resname = ['ALA', 'GLY', 'SER', 'LEU', 'VAL', 'GLU'][i % 6];
    lines.push(`ATOM  ${String(i + 1).padStart(5)}  CA  ${resname} ${chain}${String(i + 1).padStart(4)}    ${x.padStart(8)}${y.padStart(8)}${z.padStart(8)}  1.00${`${20 + i}.00`.padStart(6)}           C`);
  }
  lines.push('END');
  return lines.join('\n');
}

type QecPreset =
  | 'bb_72'
  | 'gross_144'
  | 'weight5_bb'
  | 'pbb'
  | 'hgp'
  | 'lifted_product'
  | 'color_code_666'
  | 'surface_d3'
  | 'surface_d5'
  | 'surface_d7'
  | 'custom_bb';

const NON_VARIATIONAL_KINDS: ReadonlySet<Kind> = new Set<Kind>([
  'conjecture',
  'thermodynamic_limit',
  'lattice_dynamics',
  'bio_align',
  'classical_challenger',
  'chemistry_active_space',
  'periodic_band_gap',
  'sqd_offline',
  'qec_code_eval',
  'qec_distance',
  'qec_memory_sim',
  'qec_campaign_b',
  'qec_campaign_a',
  'qec_magic_state_search',
]);

function parseTermPairs(raw: string): number[][] {
  return raw
    .split(';')
    .map((part) => part.trim())
    .filter(Boolean)
    .map((part) => part.split(/[,\s]+/).filter(Boolean).map((n) => Number(n)))
    .filter((pair) => pair.length === 2 && Number.isFinite(pair[0]) && Number.isFinite(pair[1]));
}

function num(r: Job | null, key: string): number | null {
  const result = r?.result_json as Record<string, unknown> | undefined;
  const value = result?.[key];
  return typeof value === 'number' && Number.isFinite(value) ? value : null;
}

function resultRecord(job: Job | null): Record<string, unknown> | null {
  const value = job?.result_json;
  return value && typeof value === 'object' ? value as Record<string, unknown> : null;
}

/** Human submission surface for the real experiment rail. */
export function ExperimentPanel({
  sessionId,
  tenantId,
  campaignTarget,
}: {
  sessionId: string | null;
  tenantId?: string | null;
  campaignTarget?: string | null;
}) {
  const [kind, setKind] = useState<Kind>('vqe');
  const [molecule, setMolecule] = useState(() => {
    const raw = (campaignTarget || '').toUpperCase();
    if (raw.includes('LIH')) return 'LiH';
    if (raw.includes('BEH2')) return 'BeH2';
    if (raw.includes('H2O')) return 'H2O';
    return 'H2';
  });
  const EQUILIBRIUM_BOND: Record<string, string> = {
    H2: '0.7414',
    LiH: '1.5957',
    BeH2: '1.3300',
    H2O: '0.9572',
  };
  const [customAtom, setCustomAtom] = useState('H 0 0 0; H 0 0 0.7414');
  const [customLabel, setCustomLabel] = useState('');
  const [ncas, setNcas] = useState('2');
  const [nelecas, setNelecas] = useState('2');
  const [chemBasis, setChemBasis] = useState('sto-3g');
  const [chemCharge, setChemCharge] = useState('0');
  const [chemSpin, setChemSpin] = useState('0');
  const [chemPeriodicSites, setChemPeriodicSites] = useState('4');
  const [chemPeriodicOnsite, setChemPeriodicOnsite] = useState('2');
  const [chemPeriodicElectrons, setChemPeriodicElectrons] = useState('4');
  const [chemSubspaceMethod, setChemSubspaceMethod] = useState<'score' | 'ext' | 'trim'>('score');
  const [bond, setBond] = useState(() => {
    const raw = (campaignTarget || '').toUpperCase();
    if (raw.includes('LIH')) return '1.5957';
    if (raw.includes('BEH2')) return '1.3300';
    if (raw.includes('H2O')) return '0.9572';
    return '0.7414';
  });
  const [rMin, setRMin] = useState('0.5');
  const [rMax, setRMax] = useState('2.5');
  const [pesSteps, setPesSteps] = useState('6');
  const [shots, setShots] = useState('16384');
  const [layers, setLayers] = useState('2');
  const [iterations, setIterations] = useState('80');
  const [fullSpace, setFullSpace] = useState(false);
  const [fullSpacePool, setFullSpacePool] = useState<'uccsd' | 'ceo'>('ceo');
  const [model, setModel] = useState('tfim');
  const [nSites, setNSites] = useState('4');
  const [coupling, setCoupling] = useState('1');
  const [field, setField] = useState('0.8');
  const [anisotropy, setAnisotropy] = useState('1');
  const [periodic, setPeriodic] = useState(true);
  const [thermoSizes, setThermoSizes] = useState('8, 12, 16');
  const [bondDim, setBondDim] = useState('32');
  const [sweeps, setSweeps] = useState('8');
  const [targetError, setTargetError] = useState('0.001');
  const [stateMode, setStateMode] = useState<'vqe' | 'exact'>('vqe');
  const [penalty, setPenalty] = useState('10');
  const [productDistance, setProductDistance] = useState('10');
  const [conjValues, setConjValues] = useState('1, 1, 2, 3, 5, 8, 13, 21, 34');
  const [holdout, setHoldout] = useState('2');
  const [bioMode, setBioMode] = useState<'align' | 'search'>('align');
  const [bioQuery, setBioQuery] = useState(() => exampleBioPdb('A'));
  const [bioTarget, setBioTarget] = useState(() => exampleBioPdb('B'));
  const [bioTargets, setBioTargets] = useState(() => JSON.stringify([{ id: 'target-1', data: exampleBioPdb('B'), format: 'pdb' }]));
  const [bioMask, setBioMask] = useState(true);
  const [repeats, setRepeats] = useState('3');
  const [latticeRows, setLatticeRows] = useState('2');
  const [latticeCols, setLatticeCols] = useState('2');
  const [initialField, setInitialField] = useState('1');
  const [quenchField, setQuenchField] = useState('0.2');
  const [latticeTimes, setLatticeTimes] = useState('0, 0.5, 1');
  const [qecPreset, setQecPreset] = useState<QecPreset>('bb_72');
  const [qecEll, setQecEll] = useState('6');
  const [qecM, setQecM] = useState('6');
  const [qecATerms, setQecATerms] = useState('3,0; 0,1; 0,2');
  const [qecBTerms, setQecBTerms] = useState('0,3; 1,0; 2,0');
  const [qecProveDistance, setQecProveDistance] = useState<'proved' | 'upper_bound'>('proved');
  const [qecIndependentCheck, setQecIndependentCheck] = useState(true);
  const [qecExportDrat, setQecExportDrat] = useState(false);
  const [qecNoiseModel, setQecNoiseModel] = useState<'si1000' | 'uniform_depolarizing' | 'heron_calibration' | 'biased'>('si1000');
  const [qecPhysicalError, setQecPhysicalError] = useState('0.003');
  const [qecBiasEta, setQecBiasEta] = useState('100');
  const [qecRounds, setQecRounds] = useState('3');
  const [qecShots, setQecShots] = useState('1000');
  const [qecDecoder, setQecDecoder] = useState<'auto' | 'pymatching' | 'bposd' | 'bplsd' | 'ebposd'>('auto');
  const [qecSchedule, setQecSchedule] = useState<'serial' | 'interleaved_depth8'>('serial');
  const [qecBasis, setQecBasis] = useState<'z' | 'x'>('z');
  const [qecPerLayerIdle, setQecPerLayerIdle] = useState(true);
  const [qecCampBNumSchedules, setQecCampBNumSchedules] = useState('4');
  const [qecCampAGenerations, setQecCampAGenerations] = useState('2');
  const [qecCampAPopulation, setQecCampAPopulation] = useState('4');
  const [qecCampAMaxWeight, setQecCampAMaxWeight] = useState('5');
  const [qecMagicCode, setQecMagicCode] = useState<'reed_muller_15_1_3' | 'triorthogonal_15_1_3' | 'color_d3'>('reed_muller_15_1_3');
  const [busy, setBusy] = useState(false);
  const [confirmCancel, setConfirmCancel] = useState(false);
  const [job, setJob] = useState<Job | null>(null);
  const [watchJobId, setWatchJobId] = useState<string | null>(null);
  const [existingJobs, setExistingJobs] = useState<Job[]>([]);
  // A-10: the only real Heron calibration source is a recorded snapshot in a
  // completed job. Never a hard-coded profile.
  const [heronCalibrationId, setHeronCalibrationId] = useState<string | null>(null);
  const [selectedParentId, setSelectedParentId] = useState<string>('');
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);
  useEffect(() => {
    if (!sessionId) return;
    let cancelled = false;
    void fetchJobs(sessionId).then((list) => {
      if (cancelled || !mountedRef.current) return;
      const promotable = list.filter(
        (j) =>
          jobStatusLabel(j.status) === 'COMPLETED' &&
          PROMOTABLE_HARDWARE_JOB_TYPES.includes(j.job_type),
      );
      setExistingJobs(promotable);
      const calJob = list.find((j) => {
        if (jobStatusLabel(j.status) !== 'COMPLETED') return false;
        const noise = asRecord(asRecord(j.result_json)?.noise);
        return typeof noise?.calibration_snapshot_id === 'string' && noise.calibration_snapshot_id !== '';
      });
      const calNoise = calJob ? asRecord(asRecord(calJob.result_json)?.noise) : null;
      setHeronCalibrationId(calNoise ? String(calNoise.calibration_snapshot_id) : null);
    });
    return () => {
      cancelled = true;
    };
  }, [sessionId]);
  const [error, setError] = useState<string | null>(null);

  const submit = async () => {
    if (!sessionId) { setError('select a campaign first'); return; }
    if (kind === 'qec_memory_sim' && qecNoiseModel === 'heron_calibration' && !heronCalibrationId) {
      setError('No recorded Heron calibration snapshot in this campaign: refusing to simulate with a fabricated profile.');
      return;
    }
    setBusy(true); setError(null); setJob(null);
    const spec: Record<string, unknown> = { kind };
    if (kind === 'reaction') {
      spec.molecule = molecule;
      spec.reactant_distance = Number(bond);
      spec.product_distance = Number(productDistance);
      spec.layers = Number(layers);
      spec.shots = Number(shots);
      spec.max_iterations = Number(iterations);
    } else if (kind === 'geometry_optimization') {
      spec.molecule = molecule;
      if (molecule === 'custom') {
        spec.atom = customAtom.trim();
        if (customLabel.trim()) {
          spec.label = customLabel.trim();
          spec.molecule_label = customLabel.trim();
        }
        spec.ncas = Number(ncas);
        spec.nelecas = Number(nelecas);
        spec.basis = 'sto-3g';
        spec.charge = 0;
        spec.spin = 0;
      } else {
        spec.initial_bond_distance = Number(bond);
      }
      spec.layers = Number(layers);
      spec.shots = Number(shots);
      spec.max_iterations = Number(iterations);
    } else if (kind === 'vqe_repeats') {
      spec.molecule = molecule;
      spec.bond_distance = Number(bond);
      spec.layers = Number(layers);
      spec.shots = Number(shots);
      spec.max_iterations = Number(iterations);
      spec.repeats = Number(repeats);
    } else if (kind === 'lattice_dynamics') {
      spec.rows = Number(latticeRows);
      spec.cols = Number(latticeCols);
      spec.coupling = Number(coupling);
      spec.initial_field = Number(initialField);
      spec.quench_field = Number(quenchField);
      spec.times = latticeTimes.split(/[,\s]+/).filter(Boolean).map(Number);
    } else if (kind === 'excited_state') {
      spec.molecule = molecule;
      spec.bond_distance = Number(bond);
      spec.layers = Number(layers);
      spec.shots = Number(shots);
      spec.max_iterations = Number(iterations);
      spec.penalty = Number(penalty);
    } else if (kind === 'qaoa') {
      spec.layers = Number(layers);
      spec.shots = Number(shots);
      spec.max_iterations = Number(iterations);
    } else if (kind === 'spin_chain') {
      spec.model = model;
      spec.n_sites = Number(nSites);
      spec.coupling = Number(coupling);
      spec.field = Number(field);
      spec.anisotropy = Number(anisotropy);
      spec.periodic = periodic;
      spec.layers = Number(layers);
      spec.shots = Number(shots);
      spec.max_iterations = Number(iterations);
      spec.target_error = Number(targetError);
      spec.state_mode = stateMode;
    } else if (kind === 'thermodynamic_limit') {
      spec.model = model;
      spec.sizes = thermoSizes.split(/[,\s]+/).filter(Boolean).map(Number);
      spec.coupling = Number(coupling);
      if (model !== 'heisenberg') {
        spec.field = Number(field);
      }
      if (model === 'xxz') {
        spec.anisotropy = Number(anisotropy);
      }
      spec.bond_dim = Number(bondDim);
      spec.sweeps = Number(sweeps);
    } else if (kind === 'conjecture') {
      spec.values = conjValues.split(/[,\s]+/).filter(Boolean);
      spec.holdout = Number(holdout);
      spec.max_order = 6;
      spec.max_degree = 6;
    } else if (kind === 'bio_align') {
      spec.mode = bioMode;
      spec.mask_low_confidence = bioMask;
      spec.query = { id: 'query', format: 'auto', data: bioQuery };
      if (bioMode === 'search') {
        try {
          const parsed = JSON.parse(bioTargets) as unknown;
          if (!Array.isArray(parsed) || parsed.length === 0) {
            setError('BioAlign search targets must be a non-empty JSON array of structure objects');
            setBusy(false);
            return;
          }
          spec.targets = parsed;
        } catch {
          setError('BioAlign search targets are not valid JSON');
          setBusy(false);
          return;
        }
      } else {
        spec.target = { id: 'target', format: 'auto', data: bioTarget };
      }
    } else if (kind === 'periodic_band_gap') {
      spec.model = 'hubbard_1d';
      spec.sites = Number(chemPeriodicSites);
      spec.onsite = Number(chemPeriodicOnsite);
      spec.electrons = Number(chemPeriodicElectrons);
      spec.boundary = 'open';
      spec.hopping = 1.0;
    } else if (CHEMISTRY_KINDS.has(kind)) {
      const atomText = customAtom.trim();
      if (!atomText || !atomText.includes(';')) {
        setError('Chemistry kinds require an explicit PySCF atom geometry (e.g. H 0 0 0; H 0 0 0.7414)');
        setBusy(false);
        return;
      }
      const formula = customLabel.trim() || undefined;
      spec.schema = 'kubona.chemistry.problem/v1';
      spec.system = {
        ...(formula ? { formula } : {}),
        charge: Number(chemCharge),
        spin: Number(chemSpin),
        geometry: { format: 'atom', data: atomText, units: 'angstrom' },
      };
      spec.method = {
        driver: kind === 'classical_challenger' ? 'rhf' : 'vqe',
        basis: chemBasis,
        active_space: { ncas: Number(ncas), nelecas: Number(nelecas), selection_method: 'manual', orbitals: 'canonical' },
      };
      if (kind === 'classical_challenger') spec.methods = ['rhf', 'mp2', 'fci'];
      if (kind === 'sqd_offline') {
        spec.shots = Math.max(128, Number(shots));
        spec.max_iterations = Math.min(500, Math.max(1, Number(iterations)));
        spec.sqd_iterations = 3;
        spec.max_subspace_dim = 64;
        spec.subspace_method = chemSubspaceMethod;
      }
    } else if (kind === 'qec_code_eval' || kind === 'qec_distance') {
      if (qecPreset === 'surface_d3' || qecPreset === 'surface_d5' || qecPreset === 'surface_d7') {
        spec.family = 'rotated_surface';
        spec.distance = qecPreset === 'surface_d7' ? 7 : qecPreset === 'surface_d5' ? 5 : 3;
        spec.code_name = qecPreset;
      } else if (qecPreset === 'weight5_bb' || qecPreset === 'pbb' || qecPreset === 'hgp' || qecPreset === 'lifted_product' || qecPreset === 'color_code_666') {
        spec.family = qecPreset;
        spec.code_name = qecPreset;
      } else {
        spec.family = 'bb';
        spec.ell = Number(qecEll);
        spec.m = Number(qecM);
        spec.a_terms = parseTermPairs(qecATerms);
        spec.b_terms = parseTermPairs(qecBTerms);
        spec.code_name = qecPreset === 'bb_72' ? 'bravyi2024_bb_72_12_6' : qecPreset === 'gross_144' ? 'bravyi2024_gross_144_12_12' : `BB(${qecEll},${qecM})`;
      }
      spec.prove_distance = kind === 'qec_distance' || qecProveDistance === 'proved';
      spec.independent_crosscheck = qecIndependentCheck;
      spec.export_drat = qecExportDrat;
      spec.time_limit_s = 30;
    } else if (kind === 'qec_memory_sim') {
      spec.noise_model = qecNoiseModel;
      spec.physical_error_rate = Number(qecPhysicalError);
      if (qecNoiseModel === 'heron_calibration' && heronCalibrationId) {
        spec.calibration_snapshot_id = heronCalibrationId;
      } else if (qecNoiseModel === 'biased') {
        spec.eta = Number(qecBiasEta);
      }
      spec.rounds = Number(qecRounds);
      spec.shots = Number(qecShots);
      spec.decoder = qecDecoder;
      spec.schedule = qecSchedule;
      spec.basis = qecBasis;
      spec.per_layer_idle = qecPerLayerIdle;
      if (qecPreset === 'surface_d3' || qecPreset === 'surface_d5' || qecPreset === 'surface_d7') {
        spec.family = 'rotated_surface';
        spec.distance = qecPreset === 'surface_d7' ? 7 : qecPreset === 'surface_d5' ? 5 : 3;
        spec.code_name = qecPreset;
      } else if (qecPreset === 'weight5_bb' || qecPreset === 'pbb' || qecPreset === 'hgp' || qecPreset === 'lifted_product' || qecPreset === 'color_code_666') {
        spec.family = qecPreset;
        spec.code_name = qecPreset;
      } else {
        spec.family = 'bb';
        spec.ell = Number(qecEll);
        spec.m = Number(qecM);
        spec.a_terms = parseTermPairs(qecATerms);
        spec.b_terms = parseTermPairs(qecBTerms);
        spec.code_name = qecPreset === 'bb_72' ? 'bravyi2024_bb_72_12_6' : qecPreset === 'gross_144' ? 'bravyi2024_gross_144_12_12' : `BB(${qecEll},${qecM})`;
      }
    } else if (kind === 'qec_campaign_b') {
      spec.family = qecPreset === 'bb_72' || qecPreset === 'gross_144' || qecPreset === 'custom_bb' ? 'bb' : qecPreset;
      spec.rounds = Number(qecRounds);
      spec.shots = Number(qecShots);
      spec.p_physical = Number(qecPhysicalError);
      spec.physical_error_rate = Number(qecPhysicalError);
      spec.decoder = qecDecoder === 'auto' ? 'bplsd' : qecDecoder;
      spec.n_schedules = Number(qecCampBNumSchedules);
      spec.noise_model = qecNoiseModel;
      if (qecNoiseModel === 'biased') spec.eta = Number(qecBiasEta);
    } else if (kind === 'qec_campaign_a') {
      spec.ell = Number(qecEll) || 3;
      spec.m = Number(qecM) || 3;
      spec.generations = Number(qecCampAGenerations);
      spec.population = Number(qecCampAPopulation);
      spec.max_weight = Number(qecCampAMaxWeight);
      spec.seed = 42;
    } else if (kind === 'qec_magic_state_search') {
      spec.code_name = qecMagicCode;
      spec.p_physical = Number(qecPhysicalError);
      spec.rounds = Number(qecRounds);
    } else if (molecule === 'custom') {
      if (kind !== 'vqe') {
        setError('custom geometry is supported for VQE and geometry optimization only');
        setBusy(false);
        return;
      }
      spec.molecule = 'custom';
      spec.atom = customAtom.trim();
      if (customLabel.trim()) {
        spec.label = customLabel.trim();
        spec.molecule_label = customLabel.trim();
      }
      spec.ncas = Number(ncas);
      spec.nelecas = Number(nelecas);
      spec.basis = 'sto-3g';
      spec.charge = 0;
      spec.spin = 0;
      spec.shots = Number(shots);
      spec.layers = Number(layers);
      spec.max_iterations = Number(iterations);
    } else {
      spec.molecule = molecule;
      spec.bond_distance = Number(bond);
      spec.shots = Number(shots);
      spec.layers = Number(layers);
      spec.max_iterations = Number(iterations);
      spec.full_space = fullSpace;
      if (fullSpace) spec.full_space_pool = fullSpacePool;
      if (kind === 'pes') {
        const parsedSteps = Math.max(2, Math.min(20, Math.round(Number(pesSteps) || 6)));
        spec.r_min = Number(rMin); spec.r_max = Number(rMax); spec.steps = parsedSteps;
      }
    }
    const out = await runExperiment(sessionId, spec, `ui-experiment-${newWriteRequestId()}`);
    if (!out.ok || !out.job) {
      setError(out.error || 'experiment refused');
      setBusy(false);
      return;
    }
    setJob(out.job);
    setWatchJobId(out.job.id);
    publishInvalidation(new Set(['campaign', 'jobs', 'obligations', 'loops', 'cost']));
    setBusy(false);
  };

  useEffect(() => {
    if (!watchJobId || !sessionId) return;
    let alive = true;
    const refresh = async () => {
      const updated = await fetchJob(watchJobId, sessionId);
      if (!alive || !updated) return;
      setJob(updated);
      const st = jobStatusLabel(updated.status).toUpperCase();
      if (st !== 'QUEUED' && st !== 'RUNNING') setWatchJobId(null);
    };
    const unsub = subscribeInvalidation(['jobs'], refresh);
    void refresh();
    // Bounded polling fallback: SSE invalidation is the fast path, but a
    // dropped stream event must never leave the result card stuck on RUNNING.
    const poll = setInterval(() => { void refresh(); }, 1500);
    const timer = setTimeout(() => {
      if (alive) setError('The job is still queued; the server will refresh this card when it settles.');
    }, 120_000);
    return () => { alive = false; unsub(); clearInterval(poll); clearTimeout(timer); };
  }, [watchJobId, sessionId]);

  const energy = num(job, 'energy');
  const exact = num(job, 'energy_exact');
  const uncertainty = num(job, 'uncertainty');
  const delta = num(job, 'delta_mha');
  const gap = num(job, 'gap');
  const cut = num(job, 'optimal_cut');
  const candidateCount = num(job, 'candidate_count');
  const result = resultRecord(job);
  const candidates = Array.isArray(result?.candidates)
    ? result.candidates as Array<{ law?: string; status?: string; predictions?: string[] }>
    : [];
  const claimable = result?.claimable === true;
  const statusLabel = jobStatusLabel(job?.status);
  return (
    <div className="rounded-card border border-border-strong bg-surface p-4 space-y-3 text-text" aria-label="Experiment launcher">
      <div>
        <span className="text-label font-semibold text-text">Real experiment launcher</span>
        <p className="text-[12px] text-muted">Submits a ledger-bound VQE/PES/QAOA/spin-chain/conjecture/BioAlign job. Results are read from the job record; BioAlign is computational evidence only (never claimable); no client-side simulation.</p>
      </div>
      <div className="grid grid-cols-2 gap-2 text-[12px]">
        <label className="space-y-1">Kind
          <select
            aria-label="Experiment kind"
            value={kind}
            onChange={(e) => {
              const nextKind = e.target.value as Kind;
              setKind(nextKind);
              if (molecule === 'custom' && nextKind !== 'vqe' && nextKind !== 'geometry_optimization') {
                setMolecule('H2');
              }
            }}
            className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text"
          >
            <option value="vqe">VQE</option><option value="geometry_optimization">Geometry optimization</option>
            <option value="vqe_repeats">Repeated VQE (variance)</option>
            <option value="pes">PES</option><option value="qaoa">QAOA MaxCut</option>
            <option value="lattice_dynamics">2D TFIM quench dynamics</option>
            <option value="excited_state">Excited state (H2/LiH/BeH2/H2O)</option>
            <option value="reaction">Reaction energy (H2/LiH/BeH2/H2O)</option>
            <option value="spin_chain">Spin chain</option><option value="thermodynamic_limit">DMRG / thermodynamic limit</option><option value="conjecture">Math conjecture</option><option value="bio_align">BioAlign protein structure (PDB/mmCIF)</option>
            <option value="classical_challenger">Chemistry · classical challenger ladder</option>
            <option value="chemistry_active_space">Chemistry · deterministic active-space workbench</option>
            <option value="periodic_band_gap">Chemistry · periodic toy-model band gap</option>
            <option value="sqd_offline">Chemistry · offline SQD (UCCSD + S-CORE/Ext/Trim)</option>
            <option value="qec_code_eval">QEC code eval (BB / CSS / Q1 families)</option>
            <option value="qec_distance">QEC exact distance (HiGHS MILP + DRAT)</option>
            <option value="qec_memory_sim">QEC memory simulation (Stim / Heron-r2 / Biased)</option>
            <option value="qec_campaign_b">QEC Campaign B · Schedule &amp; Decoder Search</option>
            <option value="qec_campaign_a">QEC Campaign A · OpenEvolve Code Search</option>
            <option value="qec_magic_state_search">QEC Magic-State / Transversal Search</option>
          </select>
        </label>
        {kind === 'qec_code_eval' || kind === 'qec_distance' || kind === 'qec_memory_sim' ? (
          <>
            <Select
              label="QEC preset"
              value={qecPreset}
              onChange={(e) => {
                const v = e.target.value as QecPreset;
                setQecPreset(v);
                if (v === 'bb_72') {
                  setQecEll('6'); setQecM('6'); setQecATerms('3,0; 0,1; 0,2'); setQecBTerms('0,3; 1,0; 2,0');
                } else if (v === 'gross_144') {
                  setQecEll('12'); setQecM('6'); setQecATerms('3,0; 0,1; 0,2'); setQecBTerms('0,3; 1,0; 2,0');
                } else if (v === 'weight5_bb') {
                  setQecEll('3'); setQecM('3'); setQecATerms('0,0; 1,0; 0,1'); setQecBTerms('0,0; 2,0');
                }
              }}
              options={[
                { value: 'bb_72', label: 'Bravyi 2024 BB [[72,12,6]]' },
                { value: 'gross_144', label: 'Gross BB [[144,12,12]]' },
                { value: 'weight5_bb', label: 'Weight-5 BB [[18,4,3]] (Q1)' },
                { value: 'pbb', label: 'PBB Planar BB [[18,4,3]] (Q1)' },
                { value: 'hgp', label: 'Hypergraph Product [[13,1,3]] (Q1)' },
                { value: 'lifted_product', label: 'Lifted Product [[18,2,3]] (Q1)' },
                { value: 'color_code_666', label: '6.6.6 Color Code d=3 (Q1)' },
                { value: 'surface_d3', label: 'Rotated Surface d=3 (baseline)' },
                { value: 'surface_d5', label: 'Rotated Surface d=5 (baseline)' },
                { value: 'surface_d7', label: 'Rotated Surface d=7 (baseline)' },
                { value: 'custom_bb', label: 'Custom BB(ell, m)' },
              ]}
            />
            {(qecPreset === 'bb_72' || qecPreset === 'gross_144' || qecPreset === 'custom_bb') && (
              <>
                <Field label="ell" value={qecEll} onChange={(e) => setQecEll(e.target.value)} />
                <Field label="m" value={qecM} onChange={(e) => setQecM(e.target.value)} />
                <Field label="A terms (a,b; ...)" value={qecATerms} onChange={(e) => setQecATerms(e.target.value)} />
                <Field label="B terms (a,b; ...)" value={qecBTerms} onChange={(e) => setQecBTerms(e.target.value)} />
              </>
            )}
            {(kind === 'qec_code_eval' || kind === 'qec_distance') && (
              <>
                {kind === 'qec_code_eval' && (
                  <Select
                    label="Distance mode"
                    value={qecProveDistance}
                    onChange={(e) => setQecProveDistance(e.target.value as 'proved' | 'upper_bound')}
                    options={[
                      { value: 'proved', label: 'Exact HiGHS MILP (proved)' },
                      { value: 'upper_bound', label: 'Fast BP-OSD (upper_bound)' },
                    ]}
                  />
                )}
                <Checkbox
                  className="col-span-2"
                  label="Independent GF(2) distance cross-check & CodeTables bound"
                  checked={qecIndependentCheck}
                  onChange={(e) => setQecIndependentCheck(e.target.checked)}
                />
                <Checkbox
                  className="col-span-2"
                  label="Export DRAT/SAT distance certificate"
                  checked={qecExportDrat}
                  onChange={(e) => setQecExportDrat(e.target.checked)}
                />
              </>
            )}
            {kind === 'qec_memory_sim' && (
              <>
                <Select
                  className="col-span-2"
                  label="Noise model"
                  value={qecNoiseModel}
                  onChange={(e) => setQecNoiseModel(e.target.value as typeof qecNoiseModel)}
                  options={[
                    ...(heronCalibrationId
                      ? [{ value: 'heron_calibration', label: `IBM Heron r2 (ledger snapshot ${heronCalibrationId.slice(0, 14)}…)` }]
                      : []),
                    { value: 'si1000', label: 'SI1000 superconducting' },
                    { value: 'biased', label: 'Biased Z-dominant (eta)' },
                    { value: 'uniform_depolarizing', label: 'Uniform depolarizing' },
                  ]}
                />
                {!heronCalibrationId && (
                  <p className="col-span-2 text-caption text-muted">
                    Heron calibration is unavailable: no completed job in this campaign carries a recorded calibration snapshot.
                  </p>
                )}
                {qecNoiseModel !== 'heron_calibration' && (
                  <Field label="Physical error p" value={qecPhysicalError} onChange={(e) => setQecPhysicalError(e.target.value)} />
                )}
                {qecNoiseModel === 'biased' && (
                  <Field label="Bias eta (pZ / pX)" value={qecBiasEta} onChange={(e) => setQecBiasEta(e.target.value)} />
                )}
                <Field label="Rounds" value={qecRounds} onChange={(e) => setQecRounds(e.target.value)} />
                <Field label="QEC shots" value={qecShots} onChange={(e) => setQecShots(e.target.value)} />
                <Select
                  label="Decoder"
                  value={qecDecoder}
                  onChange={(e) => setQecDecoder(e.target.value as typeof qecDecoder)}
                  options={[
                    { value: 'auto', label: 'Auto (PyMatching / BP-OSD)' },
                    { value: 'pymatching', label: 'PyMatching (MWPM)' },
                    { value: 'bposd', label: 'BP-OSD (32 iter)' },
                    { value: 'bplsd', label: 'BP+LSD (localized statistics)' },
                    { value: 'ebposd', label: 'EBP+OSD (5 iter)' },
                  ]}
                />
                <Select
                  label="Schedule"
                  value={qecSchedule}
                  onChange={(e) => setQecSchedule(e.target.value as 'serial' | 'interleaved_depth8')}
                  options={[
                    { value: 'serial', label: 'Serial CSS extraction' },
                    { value: 'interleaved_depth8', label: 'Interleaved depth-8 schedule' },
                  ]}
                />
                <Select
                  label="Basis"
                  value={qecBasis}
                  onChange={(e) => setQecBasis(e.target.value as 'z' | 'x')}
                  options={[
                    { value: 'z', label: 'Z memory basis' },
                    { value: 'x', label: 'X memory basis' },
                  ]}
                />
                <Checkbox
                  className="col-span-2"
                  label="Per-layer idle T1/T2 depolarization"
                  checked={qecPerLayerIdle}
                  onChange={(e) => setQecPerLayerIdle(e.target.checked)}
                />
              </>
            )}
          </>
        ) : kind === 'qec_campaign_b' ? (
          <>
            <Select
              label="Code family"
              value={qecPreset}
              onChange={(e) => setQecPreset(e.target.value as QecPreset)}
              options={[
                { value: 'weight5_bb', label: 'Weight-5 BB [[18,4,3]]' },
                { value: 'hgp', label: 'Hypergraph Product [[13,1,3]]' },
                { value: 'color_code_666', label: '6.6.6 Color Code d=3' },
                { value: 'bb_72', label: 'Bravyi BB [[72,12,6]]' },
              ]}
            />
            <Field label="Schedules to rank" value={qecCampBNumSchedules} onChange={(e) => setQecCampBNumSchedules(e.target.value)} />
            <Field label="Physical error p" value={qecPhysicalError} onChange={(e) => setQecPhysicalError(e.target.value)} />
            <Field label="Rounds" value={qecRounds} onChange={(e) => setQecRounds(e.target.value)} />
            <Field label="Shots / schedule" value={qecShots} onChange={(e) => setQecShots(e.target.value)} />
            <Select
              label="Decoder"
              value={qecDecoder}
              onChange={(e) => setQecDecoder(e.target.value as typeof qecDecoder)}
              options={[
                { value: 'bplsd', label: 'BP+LSD' },
                { value: 'bposd', label: 'BP-OSD' },
                { value: 'pymatching', label: 'PyMatching' },
              ]}
            />
          </>
        ) : kind === 'qec_campaign_a' ? (
          <>
            <Field label="BB ell" value={qecEll} onChange={(e) => setQecEll(e.target.value)} />
            <Field label="BB m" value={qecM} onChange={(e) => setQecM(e.target.value)} />
            <Field label="Generations" value={qecCampAGenerations} onChange={(e) => setQecCampAGenerations(e.target.value)} />
            <Field label="Population" value={qecCampAPopulation} onChange={(e) => setQecCampAPopulation(e.target.value)} />
            <Field label="Max check weight" value={qecCampAMaxWeight} onChange={(e) => setQecCampAMaxWeight(e.target.value)} />
          </>
        ) : kind === 'qec_magic_state_search' ? (
          <>
            <Select
              label="Triorthogonal / transversal code"
              value={qecMagicCode}
              onChange={(e) => setQecMagicCode(e.target.value as typeof qecMagicCode)}
              options={[
                { value: 'reed_muller_15_1_3', label: 'Reed-Muller [[15,1,3]] (15-to-1 T)' },
                { value: 'triorthogonal_15_1_3', label: 'Triorthogonal [[15,1,3]]' },
                { value: 'color_d3', label: 'Steane / Color d=3 (transversal Clifford)' },
              ]}
            />
            <Field label="Physical error p" value={qecPhysicalError} onChange={(e) => setQecPhysicalError(e.target.value)} />
            <Field label="Rounds" value={qecRounds} onChange={(e) => setQecRounds(e.target.value)} />
          </>
        ) : kind === 'spin_chain' ? (
          <>
            <label className="space-y-1">Model
              <select aria-label="Spin model" value={model} onChange={(e) => setModel(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text">
                <option value="tfim">Transverse-field Ising</option>
                <option value="heisenberg">Heisenberg</option>
                <option value="xxz">XXZ</option>
              </select>
            </label>
            <label className="space-y-1">Sites
              <input aria-label="Spin sites" value={nSites} onChange={(e) => setNSites(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Coupling J
              <input aria-label="Spin coupling" value={coupling} onChange={(e) => setCoupling(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Field h
              <input aria-label="Spin field" value={field} onChange={(e) => setField(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            {model === 'xxz' && (
              <label className="space-y-1">Anisotropy Δ
                <input aria-label="Spin anisotropy" value={anisotropy} onChange={(e) => setAnisotropy(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
              </label>
            )}
            <label className="col-span-2 flex items-center gap-2 text-[12px] text-muted">
              <input type="checkbox" aria-label="Periodic boundary" checked={periodic} onChange={(e) => setPeriodic(e.target.checked)} />
              Periodic boundary
            </label>
            <label className="space-y-1">Target error
              <input aria-label="Spin target error" value={targetError} onChange={(e) => setTargetError(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">State mode
              <select aria-label="Spin state mode" value={stateMode} onChange={(e) => setStateMode(e.target.value as 'vqe' | 'exact')} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text">
                <option value="vqe">VQE (variational, may not reach ground)</option>
                <option value="exact">Exact state preparation + shot readout</option>
              </select>
            </label>
          </>
        ) : kind === 'lattice_dynamics' ? (
          <>
            <label className="space-y-1">Rows
              <input aria-label="Lattice rows" value={latticeRows} onChange={(e) => setLatticeRows(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Columns
              <input aria-label="Lattice columns" value={latticeCols} onChange={(e) => setLatticeCols(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Coupling J
              <input aria-label="Lattice coupling" value={coupling} onChange={(e) => setCoupling(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Initial field
              <input aria-label="Initial field" value={initialField} onChange={(e) => setInitialField(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Quench field
              <input aria-label="Quench field" value={quenchField} onChange={(e) => setQuenchField(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="col-span-2 space-y-1">Times
              <input aria-label="Lattice times" value={latticeTimes} onChange={(e) => setLatticeTimes(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
          </>
        ) : kind === 'thermodynamic_limit' ? (
          <>
            <label className="space-y-1">Model
              <select aria-label="Thermodynamic model" value={model} onChange={(e) => setModel(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text">
                <option value="tfim">Transverse-field Ising</option>
                <option value="heisenberg">Heisenberg</option>
                <option value="xxz">XXZ (finite-size only)</option>
              </select>
            </label>
            <label className="space-y-1">Sizes
              <input aria-label="Thermodynamic sizes" value={thermoSizes} onChange={(e) => setThermoSizes(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Coupling J
              <input aria-label="Thermodynamic coupling" value={coupling} onChange={(e) => setCoupling(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            {model !== 'heisenberg' && (
              <label className="space-y-1">Field h
                <input aria-label="Thermodynamic field" value={field} onChange={(e) => setField(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
              </label>
            )}
            {model === 'xxz' && (
              <label className="space-y-1">Anisotropy Δ
                <input aria-label="Thermodynamic anisotropy" value={anisotropy} onChange={(e) => setAnisotropy(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
              </label>
            )}
            <label className="space-y-1">Bond dimension
              <input aria-label="DMRG bond dimension" value={bondDim} onChange={(e) => setBondDim(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Sweeps
              <input aria-label="DMRG sweeps" value={sweeps} onChange={(e) => setSweeps(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <p className="col-span-2 text-caption text-muted">Open boundary; exact thermodynamic values only for TFIM and isotropic Heisenberg. No finite-size extrapolation is promoted to a limit.</p>
          </>
        ) : kind === 'conjecture' ? (
          <>
            <label className="col-span-2 space-y-1">Exact sequence terms
              <textarea aria-label="Sequence terms" value={conjValues} onChange={(e) => setConjValues(e.target.value)} rows={2} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Holdout terms
              <input aria-label="Holdout terms" value={holdout} onChange={(e) => setHoldout(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
          </>
        ) : kind === 'bio_align' ? (
          <>
            <Select
              label="BioAlign mode"
              value={bioMode}
              onChange={(e) => setBioMode(e.target.value as 'align' | 'search')}
              options={[
                { value: 'align', label: 'Align query vs one target' },
                { value: 'search', label: 'Search query vs target list' },
              ]}
            />
            <Checkbox
              className="col-span-2"
              label="Mask low-confidence pLDDT stretches on predicted models (Viterbi heuristic)"
              checked={bioMask}
              onChange={(e) => setBioMask(e.target.checked)}
            />
            <TextArea
              label="Query structure (PDB or mmCIF)"
              className="col-span-2"
              value={bioQuery}
              onChange={(e) => setBioQuery(e.target.value)}
              rows={3}
              spellCheck={false}
            />
            {bioMode === 'align' ? (
              <TextArea
                label="Target structure (PDB or mmCIF)"
                className="col-span-2"
                value={bioTarget}
                onChange={(e) => setBioTarget(e.target.value)}
                rows={3}
                spellCheck={false}
              />
            ) : (
              <TextArea
                label="Targets JSON array"
                className="col-span-2"
                value={bioTargets}
                onChange={(e) => setBioTargets(e.target.value)}
                rows={3}
                spellCheck={false}
              />
            )}
            <p className="col-span-2 text-caption text-muted">
              C-alpha structural alignment (TM-align-style TM-score/RMSD). Computational evidence only: results are always claimable=false and not experimentally validated; no Z-score is claimed.
            </p>
          </>
        ) : kind === 'qaoa' ? (
          <p className="col-span-2 text-caption text-muted">8-node, 12-edge 3-regular MaxCut benchmark graph (exact classical optimum = 10).</p>
        ) : kind === 'periodic_band_gap' ? (
          <>
            <Field label="Hubbard sites (2..6)" value={chemPeriodicSites} onChange={(e) => setChemPeriodicSites(e.target.value)} />
            <Field label="Onsite U (>=0)" value={chemPeriodicOnsite} onChange={(e) => setChemPeriodicOnsite(e.target.value)} />
            <Field label="Electrons" value={chemPeriodicElectrons} onChange={(e) => setChemPeriodicElectrons(e.target.value)} />
            <p className="col-span-2 text-caption text-muted">1D extended Hubbard/tight-binding exact diagonalization toy model; explicitly not plane-wave DFT.</p>
          </>
        ) : CHEMISTRY_KINDS.has(kind) ? (
          <>
            <div className="col-span-2">
              <Field label="Formula label (optional)" aria-label="Custom molecule label" value={customLabel} onChange={(e) => setCustomLabel(e.target.value)} />
            </div>
            <label className="col-span-2 space-y-1">PySCF atom geometry
              <textarea aria-label="Custom atom geometry" value={customAtom} onChange={(e) => setCustomAtom(e.target.value)} rows={2} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <Select label="Basis" value={chemBasis} onChange={(e) => setChemBasis(e.target.value)} options={[
              { value: 'sto-3g', label: 'sto-3g' }, { value: '3-21g', label: '3-21g' }, { value: '6-31g', label: '6-31g' },
              { value: '6-31g*', label: '6-31g*' }, { value: '6-31+g*', label: '6-31+g*' },
              { value: 'cc-pvdz', label: 'cc-pvdz' }, { value: 'cc-pvtz', label: 'cc-pvtz' }, { value: 'def2-svp', label: 'def2-svp' },
            ]} />
            <Field label="Charge (-2..2)" value={chemCharge} onChange={(e) => setChemCharge(e.target.value)} />
            <Field label="Spin 2S (0..4)" value={chemSpin} onChange={(e) => setChemSpin(e.target.value)} />
            <Field label="Active orbitals (ncas)" value={ncas} onChange={(e) => setNcas(e.target.value)} />
            <Field label="Active electrons (nelecas)" value={nelecas} onChange={(e) => setNelecas(e.target.value)} />
            {kind === 'sqd_offline' && (
              <Select label="SQD subspace method" value={chemSubspaceMethod} onChange={(e) => setChemSubspaceMethod(e.target.value as typeof chemSubspaceMethod)} options={[
                { value: 'score', label: 'S-CORE score (multi-batch)' },
                { value: 'ext', label: 'ExtSQD coupling expansion' },
                { value: 'trim', label: 'TrimSQD CI-weight pruning' },
              ]} />
            )}
            <Field label="Shots" value={shots} onChange={(e) => setShots(e.target.value)} />
            <p className="col-span-2 text-caption text-muted">
              Canonical ChemistryProblem v1; ancestry/provenance hashes are computed by the bridge. Advisory/classical/offline results are claimable=false; no client-side simulation.
            </p>
          </>
        ) : (
          <>
            <label className="space-y-1">Molecule
              <select aria-label="Experiment molecule" value={molecule} onChange={(e) => { const next = e.target.value; setMolecule(next); if (EQUILIBRIUM_BOND[next]) setBond(EQUILIBRIUM_BOND[next]); if (next === 'H2') setFullSpace(false); if (next === 'H2') { setRMin('0.6'); setRMax('0.9'); } else if (next === 'H2O') { setRMin('0.8'); setRMax('1.2'); } else { setRMin('1.2'); setRMax('2.0'); } }} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text">
                <option value="H2">H2</option><option value="LiH">LiH</option><option value="BeH2">BeH2</option><option value="H2O">H2O</option>
                {(kind === 'vqe' || kind === 'geometry_optimization') && (
                  <option value="custom">Custom PySCF geometry</option>
                )}
              </select>
            </label>
            {molecule !== 'custom' && (
              <label className="space-y-1">Bond distance (Å)
                <input aria-label="Bond distance" value={bond} onChange={(e) => setBond(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
              </label>
            )}
            {molecule === 'custom' && (kind === 'vqe' || kind === 'geometry_optimization') && (
              <>
                <div className="col-span-2">
                  <Field
                    label="Molecule label (optional)"
                    aria-label="Custom molecule label"
                    placeholder="e.g. N2 (CAS 4,4)"
                    value={customLabel}
                    onChange={(e) => setCustomLabel(e.target.value)}
                  />
                </div>
                <label className="col-span-2 space-y-1">PySCF atom geometry
                  <textarea aria-label="Custom atom geometry" value={customAtom} onChange={(e) => setCustomAtom(e.target.value)} rows={2} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
                </label>
                <label className="space-y-1">Active orbitals (ncas)
                  <input aria-label="Active orbitals" value={ncas} onChange={(e) => setNcas(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
                </label>
                <label className="space-y-1">Active electrons (nelecas)
                  <input aria-label="Active electrons" value={nelecas} onChange={(e) => setNelecas(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
                </label>
              </>
            )}
            {kind === 'pes' && (
              <>
                <label className="space-y-1">PES r min (Å)
                  <input aria-label="PES r min" value={rMin} onChange={(e) => setRMin(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
                </label>
                <label className="space-y-1">PES r max (Å)
                  <input aria-label="PES r max" value={rMax} onChange={(e) => setRMax(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
                </label>
                <Field
                  label="PES steps"
                  type="number"
                  min={2}
                  max={20}
                  value={pesSteps}
                  onChange={(e) => setPesSteps(e.target.value)}
                />
              </>
            )}
            {(kind === 'vqe' || kind === 'pes') && molecule !== 'custom' && (
              <label className="col-span-2 flex items-center gap-2 text-[12px] text-muted">
                <input type="checkbox" aria-label="Full orbital space" checked={fullSpace} disabled={molecule === 'H2'} onChange={(e) => setFullSpace(e.target.checked)} />
                Full orbital space (LiH/BeH2/H2O; slower, refuses above the CPU qubit cap)
              </label>
            )}
            {fullSpace && (
              <label className="col-span-2 space-y-1">Full-space operator pool
                <select aria-label="Full-space operator pool" value={fullSpacePool} onChange={(e) => setFullSpacePool(e.target.value as 'uccsd' | 'ceo')} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text">
                  <option value="ceo">CEO-ADAPT-VQE · coupled exchange pool (validated)</option>
                  <option value="uccsd">ADAPT-VQE · UCCSD pool (validated reference)</option>
                </select>
              </label>
            )}
          </>
        )}
        {!NON_VARIATIONAL_KINDS.has(kind) && (
          <>
            <label className="space-y-1">Experiment shots
              <input aria-label="Experiment shots" value={shots} onChange={(e) => setShots(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Layers
              <input aria-label="Layers" value={layers} onChange={(e) => setLayers(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            <label className="space-y-1">Max iterations
              <input aria-label="Max iterations" value={iterations} onChange={(e) => setIterations(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
            </label>
            {kind === 'vqe' && (
              <p className="col-span-2 text-caption text-muted">
                {molecule === 'H2'
                  ? 'Statistical power guide: ≥73,000 shots targets 95% CI ≤ 1.6 mHa for claimable VQE accuracy on H2 STO-3G.'
                  : molecule === 'H2O' || molecule === 'custom'
                    ? 'Active-space depth advisory: 8+ qubit CAS(4,4) circuits require ≥200 optimizer iterations for tight convergence.'
                    : 'Active-space VQE compares directly against exact PySCF CASCI and full-space FCI references.'}
              </p>
            )}
          </>
        )}
        {kind === 'vqe_repeats' && (
          <label className="space-y-1">Repeats
            <input aria-label="VQE repeats" value={repeats} onChange={(e) => setRepeats(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
          </label>
        )}
        {kind === 'excited_state' && (
          <label className="space-y-1">Deflation penalty
            <input aria-label="Deflation penalty" value={penalty} onChange={(e) => setPenalty(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
          </label>
        )}
        {kind === 'reaction' && molecule === 'H2' && (
          <label className="space-y-1">Product distance (Å)
            <input aria-label="Product distance" value={productDistance} onChange={(e) => setProductDistance(e.target.value)} className="w-full rounded-chip bg-field border border-border px-2 py-1 text-text" />
          </label>
        )}
      </div>
      {error && <p role="alert" className="text-[12px] text-danger-ink">{error}</p>}
      <div className="sticky bottom-0 z-10 -mx-4 px-4 pt-2.5 pb-1 bg-surface/95 border-t border-border flex items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Button size="compact" variant="primary" onClick={() => void submit()} disabled={busy || !sessionId}>
            <Play className="w-3.5 h-3.5" /> {busy ? 'Running…' : 'Run experiment'}
          </Button>
          {job && (statusLabel === 'QUEUED' || statusLabel === 'RUNNING') && (
            <Button
              size="compact"
              danger
              onClick={() => setConfirmCancel(true)}
            >
              Cancel
            </Button>
          )}
        </div>
        {NON_VARIATIONAL_KINDS.has(kind) && (
          <span className="text-caption font-code text-muted">Zero QPU spend · local verifier</span>
        )}
      </div>
      {(() => {
        const justCompletedPromotable =
          job && statusLabel === 'COMPLETED' && PROMOTABLE_HARDWARE_JOB_TYPES.includes(job.job_type)
            ? job
            : null;
        const campaignPromotable = sessionId ? existingJobs : [];
        const selectedExisting =
          campaignPromotable.find((j) => j.id === selectedParentId) || campaignPromotable[0] || null;
        const hardwareSourceJob = justCompletedPromotable || selectedExisting;
        if (!hardwareSourceJob) return null;
        return (
          <div className="space-y-2">
            {!justCompletedPromotable && campaignPromotable.length > 0 && (
              <Select
                label="Promote completed simulator job to QPU"
                aria-label="Parent simulator job for QPU promotion"
                value={hardwareSourceJob.id}
                onChange={(e) => setSelectedParentId(e.target.value)}
                options={campaignPromotable.map((pj) => ({
                  value: pj.id,
                  label: `${pj.job_type} · ${pj.id.slice(0, 8)} (COMPLETED)`,
                }))}
              />
            )}
            <HardwareLaunchPanel sessionId={sessionId} tenantId={tenantId} sourceJob={hardwareSourceJob} />
          </div>
        );
      })()}
      {job && (() => {
        const jobKind = (() => {
          const jt = String(job.job_type || '').toLowerCase();
          if (jt === 'conjecture_run') return 'conjecture';
          if (jt === 'qaoa_run' || jt === 'qaoa_hardware') return 'qaoa';
          if (jt === 'vqe_run' || jt === 'vqe_hardware') return 'vqe';
          if (jt === 'pes_scan') return 'pes';
          if (jt === 'reaction_energy') return 'reaction';
          if (jt === 'spin_chain_hardware') return 'spin_chain';
          return jt || kind;
        })();
        const formatDemProximity = (v: unknown): string => {
          if (typeof v === 'number' && Number.isFinite(v)) return v.toFixed(4);
          if (typeof v === 'string') return v;
          if (v && typeof v === 'object') {
            const obj = v as Record<string, unknown>;
            for (const key of ['mean_proximity', 'proximity', 'score', 'ratio', 'overlap', 'mean', 'value']) {
              const cand = obj[key];
              if (typeof cand === 'number' && Number.isFinite(cand)) return cand.toFixed(4);
            }
            const pairs = Object.entries(obj)
              .filter(([, val]) => typeof val === 'number' || typeof val === 'string' || typeof val === 'boolean')
              .slice(0, 3)
              .map(([k, val]) => `${k}=${typeof val === 'number' ? Number(val).toFixed(3) : String(val)}`);
            if (pairs.length > 0) return pairs.join(', ');
          }
          return 'recorded';
        };
        return (
        <div className="rounded-row bg-card border border-border p-2 text-[12px] font-code text-text space-y-0.5">
          <div>job {job.id.slice(0, 8)} · {job.job_type} · {statusLabel}</div>
          {statusLabel === 'COMPLETED' && jobKind === 'reaction' && result?.reaction_energy != null && (() => {
            const rxn = typeof result.reaction_energy === 'number' ? result.reaction_energy : null;
            const exactRxn = typeof result.reaction_energy_exact === 'number' ? result.reaction_energy_exact : null;
            return <div>reaction ΔE {rxn?.toFixed(6)} Ha vs exact {exactRxn?.toFixed(6)} · {result.claimable === true ? 'claimable' : 'not claimable'}</div>;
          })()}
          {statusLabel === 'COMPLETED' && jobKind === 'excited_state' && result?.ground_energy != null && (() => {
            const g = typeof result.ground_energy === 'number' ? result.ground_energy : null;
            const e = typeof result.excited_energy === 'number' ? result.excited_energy : null;
            const gap = typeof result.gap === 'number' ? result.gap : null;
            return <div>excited state: ground {g?.toFixed(6)} · excited {e?.toFixed(6)}{gap != null ? ` · gap ${gap.toFixed(5)}` : ''} · {result.claimable === true ? 'claimable' : 'not claimable'}</div>;
          })()}
          {statusLabel === 'COMPLETED' && jobKind === 'spin_chain' && energy != null && exact != null && (
            <div>spin E {energy.toFixed(6)} vs exact {exact.toFixed(6)}{uncertainty != null ? ` ± ${uncertainty.toFixed(6)}` : ''}{gap != null ? ` · gap ${gap.toFixed(4)}` : ''} · {claimable ? 'claimable' : 'not claimable'}{result?.state_mode === 'exact' ? ' · exact-state readout' : result?.ground_state_reached === false ? ' · VQE state not ground' : ''}</div>
          )}
          {statusLabel === 'COMPLETED' && jobKind === 'thermodynamic_limit' && (() => {
            const finite = Array.isArray(result?.finite_size) ? result.finite_size as Array<Record<string, unknown>> : [];
            const limit = result?.thermodynamic_limit && typeof result.thermodynamic_limit === 'object' ? result.thermodynamic_limit as Record<string, unknown> : null;
            const limitEnergy = typeof limit?.energy_per_site === 'number' ? limit.energy_per_site : null;
            return <div>{finite.length} sizes · DMRG bond dim {String(result?.bond_dim ?? '?')} · {limitEnergy != null ? `exact limit ${limitEnergy.toFixed(6)} / site` : 'no exact limit'} · exact classical baseline, not a measurement</div>;
          })()}
          {statusLabel === 'COMPLETED' && jobKind === 'conjecture' && candidateCount != null && (
            <div>
              {candidateCount} candidate(s) · {String(result?.novelty_status || 'unclassified')}; not a theorem/claim.
              {candidates.slice(0, 2).map((c, i) => <div key={i}>{c.law}{c.status ? ` [${c.status}]` : ''}</div>)}
            </div>
          )}
          {statusLabel === 'COMPLETED' && jobKind === 'bio_align' && result != null && (() => {
            const best = result.best && typeof result.best === 'object' ? result.best as Record<string, unknown> : null;
            const hits = Array.isArray(result.hits) ? result.hits as Array<Record<string, unknown>> : [];
            if (!best) return <div>BioAlign {String(result.mode ?? 'align')} · no hit recorded · computational only</div>;
            const tm = typeof best.tm_score === 'number' ? best.tm_score : null;
            const rmsd = typeof best.rmsd === 'number' ? best.rmsd : null;
            const aligned = typeof best.aligned_residues === 'number' ? best.aligned_residues : null;
            const identity = typeof best.sequence_identity === 'number' ? best.sequence_identity : null;
            const cover = typeof best.coverage === 'number' ? best.coverage : null;
            return (
              <div className="space-y-0.5">
                <div>
                  BioAlign {String(result.mode ?? 'align')} · best target {String(best.target_id ?? '—')}
                  {tm != null ? ` · TM-score ${formatDecimal(tm, 4)}` : ''}
                  {rmsd != null ? ` · RMSD ${formatDecimal(rmsd, 3)} Å` : ''}
                  {aligned != null ? ` · ${aligned} aligned` : ''}
                  {identity != null ? ` · identity ${formatPercent(identity, 1)}` : ''}
                  {cover != null ? ` · cover ${formatPercent(cover, 1)}` : ''}
                </div>
                <div>Computational structural similarity only; not an experimental discovery · {String(result.experimental_validation ?? 'not_assessed')} · {result.claimable === true ? 'CLAIMABLE' : 'claimable=false'} · Z-score not reported</div>
                {hits.length > 1 && (
                  <div>{hits.slice(0, 3).map((h, i) => `${i + 1}. ${String(h.target_id ?? '?')} TM ${typeof h.tm_score === 'number' ? formatDecimal(h.tm_score, 3) : '—'}`).join(' · ')}</div>
                )}
              </div>
            );
          })()}
          {statusLabel === 'COMPLETED' && jobKind === 'geometry_optimization' && (result?.optimized_bond_distance != null || Array.isArray(result?.optimized_geometry)) && (() => {
            const geometry = Array.isArray(result?.optimized_geometry) ? result.optimized_geometry : [];
            const relaxation = result?.relaxation && typeof result.relaxation === 'object' ? result.relaxation as Record<string, unknown> : null;
            const where = result.optimized_bond_distance != null
              ? `optimized R ${Number(result.optimized_bond_distance).toFixed(6)} Å`
              : `${geometry.length} atoms relaxed`;
            const steps = typeof relaxation?.iterations === 'number' ? ` · BFGS ${relaxation.iterations} steps` : '';
            return <div>{where}{steps} · VQE {typeof result.energy === 'number' ? result.energy.toFixed(6) : '—'} Ha vs FCI {typeof result.fci_exact_energy === 'number' ? result.fci_exact_energy.toFixed(6) : '—'} · {result.claimable === true ? 'claimable' : 'not claimable'}</div>;
          })()}
          {statusLabel === 'COMPLETED' && jobKind === 'vqe_repeats' && result?.repeats != null && (
            <div>{String(result.repeats)} repeats · mean {typeof result.energy === 'number' ? result.energy.toFixed(6) : '—'} Ha · between-run SE {typeof result.between_run_standard_error === 'number' ? (result.between_run_standard_error * 1000).toFixed(3) : '—'} mHa · {result.claimable === true ? 'claimable' : 'not claimable'}</div>
          )}
          {statusLabel === 'COMPLETED' && jobKind === 'lattice_dynamics' && Array.isArray(result?.times) && result.times.length > 0 && (() => {
            const last = result.times[result.times.length - 1] as Record<string, unknown>;
            return <div>2D quench · {String(result.rows)}×{String(result.cols)} · final total magnetization {typeof last.total_magnetization === 'number' ? last.total_magnetization.toFixed(4) : '—'} · exact, not claimable</div>;
          })()}
          {statusLabel === 'COMPLETED' && (jobKind === 'qec_code_eval' || jobKind === 'qec_distance') && result?.n != null && (
            <div className="flex flex-wrap items-center gap-1.5">
              <span>[[{String(result.n)}, {String(result.k)}, {String(result.d ?? '?')}]]</span>
              <Badge tone={result.d_kind === 'proved' ? 'success' : 'warning'}>
                {result.d_kind === 'proved' ? 'PROVED' : 'UPPER BOUND'}
              </Badge>
              {typeof result.fom === 'number' && <span>· FOM {result.fom.toFixed(2)}</span>}
              <span>· {result.decomposable ? 'decomposable' : 'indecomposable'}</span>
              {result.catalog_known === true && <span>· catalog: {String(result.catalog_match ?? 'known')}</span>}
            </div>
          )}
          {statusLabel === 'COMPLETED' && jobKind === 'qec_memory_sim' && typeof result?.ler === 'number' && (
            <div className="space-y-1">
              <div className="flex flex-wrap items-center gap-1.5">
                <span>LER {result.ler.toFixed(4)}</span>
                {typeof result.ci_low === 'number' && typeof result.ci_high === 'number' && (
                  <span>[{result.ci_low.toFixed(4)}, {result.ci_high.toFixed(4)}]</span>
                )}
                {result.d_circ != null && <span>· d_circ {String(result.d_circ)}</span>}
                {result.linked_d_proved != null && <span>· d_proved {String(result.linked_d_proved)}</span>}
                {typeof result.decoder_latency_us === 'number' && <span>· {result.decoder_latency_us.toFixed(1)} µs/shot</span>}
                <Badge tone="neutral">{String(result.decoder ?? 'auto')}</Badge>
              </div>
              {typeof result.hook_error_warning === 'string' && result.hook_error_warning.trim() !== '' && (
                <div
                  role="alert"
                  data-testid="qec-hook-error-warning"
                  className="rounded-row border border-warning-edge bg-warning-wash px-2 py-1.5 text-warning-ink"
                >
                  {result.hook_error_warning}
                </div>
              )}
            </div>
          )}
          {statusLabel === 'COMPLETED' && jobKind === 'qec_campaign_b' && result != null && (
            <div className="flex flex-wrap items-center gap-1.5 min-w-0 max-w-full">
              <span className="break-all">Campaign B · {String(result.best_schedule ?? 'ranked')}</span>
              {typeof result.ler === 'number' && <span>· best LER {result.ler.toFixed(4)}</span>}
              {result.dem_proximity_interleaved != null && (
                <span className="inline-block max-w-full rounded-chip border border-info-edge bg-info-wash px-2 py-0.5 text-caption text-info-ink whitespace-normal break-words leading-snug">
                  DEM prox {formatDemProximity(result.dem_proximity_interleaved)}
                </span>
              )}
            </div>
          )}
          {statusLabel === 'COMPLETED' && jobKind === 'qec_campaign_a' && result != null && (() => {
            const degenerate = result.degenerate === true
              || String(result.scientific_outcome ?? '').toLowerCase() === 'degenerate_k0'
              || Number(result.k ?? 0) <= 0;
            return (
              <div className="flex flex-wrap items-center gap-1.5">
                <span>Campaign A · {String(result.code_name ?? 'evolved')}</span>
                {degenerate ? (
                  <Badge tone="danger">Degenerate / invalid — no valid code promoted</Badge>
                ) : (
                  <>
                    {result.n != null && <span>· [[{String(result.n)},{String(result.k ?? '?')},{String(result.d ?? '?')}]]</span>}
                    {result.promoted ? <Badge tone="success">promoted</Badge> : null}
                  </>
                )}
                {typeof result.evaluations === 'number' && <Badge tone="info">{result.evaluations} evals · archive {String(result.archive_size ?? '?')}</Badge>}
              </div>
            );
          })()}
          {statusLabel === 'COMPLETED' && jobKind === 'qec_magic_state_search' && result != null && (
            <div className="flex flex-wrap items-center gap-1.5">
              <span>Magic-State · {String(result.code_name ?? qecMagicCode)}</span>
              <Badge tone={result.verified ? 'success' : 'neutral'}>
                {result.verified ? 'Verified' : 'Checked'}
              </Badge>
              {typeof result.gamma === 'number' && <span>· γ={result.gamma.toFixed(2)}</span>}
            </div>
          )}
          {statusLabel === 'COMPLETED' && (jobKind === 'vqe' || jobKind === 'qaoa') && result != null && (() => {
            const opt = asRecord(result.optimizer);
            const converged = result.converged === true;
            const optimizerStatus = String(
              result.optimizer_status ?? opt.status ?? (converged ? 'converged' : 'max_iterations'),
            );
            const budgetReached = result.optimizer_budget_reached === true
              || (!converged && optimizerStatus !== 'converged');
            const evaluations = typeof opt.evaluations === 'number' ? opt.evaluations : null;
            const maxIterations = typeof opt.max_iterations === 'number' ? opt.max_iterations : null;
            const evalsLabel = evaluations != null
              ? `${evaluations}${maxIterations != null ? `/${maxIterations}` : ''} evals`
              : null;
            const zBelow = num(job, 'z_below_fci');
            const fciDelta = delta != null ? `Δ ${formatDecimal(delta, 3)} mHa` : null;
            const ciUpper = num(job, 'ci95_upper_delta_mha');
            const pointEstimateOk = result.chemical_accuracy_point_estimate === true
              || (typeof result.chemical_accuracy_statistically_bounded === 'boolean'
                ? result.chemical_accuracy_statistically_bounded === true
                : claimable);
            const statBounded = result.chemical_accuracy_statistically_bounded === true;
            const ratio = num(job, 'approximation_ratio');
            return (
              <div data-testid="optimizer-convergence-status" className="space-y-0.5">
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge tone={budgetReached ? 'warning' : 'success'}>
                    Optimizer {budgetReached ? 'budget reached (max iterations)' : 'converged'}
                  </Badge>
                  {evalsLabel && <span className="text-muted">{evalsLabel}</span>}
                  {jobKind === 'vqe' && (
                    <span>
                      {budgetReached ? 'stopped at optimizer budget; ' : 'optimizer converged; '}
                      {claimable
                        ? 'claimable chemical accuracy'
                        : pointEstimateOk && !statBounded
                          ? 'point estimate only (95% CI crosses 1.6 mHa); not claimable'
                          : pointEstimateOk
                            ? 'point estimate within 1.6 mHa; not claimable'
                            : 'not claimable'}
                      {fciDelta ? ` · ${fciDelta}` : ''}
                      {ciUpper != null ? ` · 95% upper Δ ${formatDecimal(ciUpper, 3)} mHa` : ''}
                    </span>
                  )}
                  {jobKind === 'qaoa' && (
                    <span>
                      ratio {formatDecimal(ratio, 4)} · {claimable ? 'claimable' : 'not claimable'}
                    </span>
                  )}
                </div>
                {jobKind === 'vqe' && zBelow != null && zBelow > 0 && (
                  <div className="text-muted">
                    Statistical below-FCI flag: no (raw energy sits {formatDecimal(zBelow, 2)}σ below FCI, under the 3σ shot-noise threshold).
                  </div>
                )}
              </div>
            );
          })()}
          {statusLabel === 'COMPLETED' && !['spin_chain', 'excited_state', 'reaction', 'conjecture', 'bio_align', 'geometry_optimization', 'vqe_repeats', 'lattice_dynamics', 'qec_code_eval', 'qec_distance', 'qec_memory_sim', 'qec_campaign_b', 'qec_campaign_a', 'qec_magic_state_search', 'classical_challenger', 'chemistry_active_space', 'periodic_band_gap', 'sqd_offline'].includes(jobKind) && energy != null && <div>{jobKind === 'qaoa' ? `MaxCut ${energy.toFixed(4)}` : `${energy.toFixed(6)} Ha${uncertainty != null ? ` ± ${(uncertainty * 1000).toFixed(3)} mHa` : ''}${delta != null ? ` · Δ ${delta.toFixed(3)} mHa` : ''}`}</div>}
          {statusLabel === 'COMPLETED' && cut != null && <div>classical optimum {cut}</div>}
          {statusLabel === 'COMPLETED' && result != null && jobKind === 'classical_challenger' && (
            <div className="space-y-0.5">
              <div>primary {String(result.primary_method ?? '—')} · {typeof result.primary_energy_hartree === 'number' ? `${formatDecimal(result.primary_energy_hartree, 6)} Ha` : '—'} · {Array.isArray(result.methods) ? `${result.methods.length} methods requested` : ''}</div>
              <div className="text-caption text-muted">classical evidence only · claimable=false</div>
            </div>
          )}
          {statusLabel === 'COMPLETED' && result != null && jobKind === 'chemistry_active_space' && (() => {
            const rec = asRecord(result.recommended);
            return (
              <div className="space-y-0.5">
                <div>candidate {String(rec.selection_method ?? '—')} · CAS({String(rec.nelecas ?? '?')},{String(rec.ncas ?? '?')})</div>
                <div className="text-caption text-muted break-all">policy hash {String(result.active_space_policy_hash ?? '—')} · advisory only, not auto-applied</div>
              </div>
            );
          })()}
          {statusLabel === 'COMPLETED' && result != null && jobKind === 'periodic_band_gap' && (
            <div className="space-y-0.5">
              <div>{String(result.model ?? 'model')} · sites {String(result.sites ?? '?')} · charge gap {typeof result.interacting_charge_gap_hartree === 'number' ? `${formatDecimal(result.interacting_charge_gap_hartree, 6)} Ha` : '—'}</div>
              <div className="text-caption text-muted">exact diagonalization toy model · not DFT · claimable=false</div>
            </div>
          )}
          {statusLabel === 'COMPLETED' && result != null && jobKind === 'sqd_offline' && (
            <div className="space-y-0.5">
              <div>offline SQD {typeof result.energy === 'number' ? `${formatDecimal(result.energy, 6)} Ha` : '—'} vs active-space CASCI {typeof result.active_space_fci_energy === 'number' ? `${formatDecimal(result.active_space_fci_energy, 6)} Ha` : '—'} · {String(result.subspace_method ?? 'score')}</div>
              <div className="text-caption text-muted">simulator only · claimable={String(Boolean(result.claimable))}</div>
            </div>
          )}
          {statusLabel === 'FAILED' && <div className="text-danger-ink">failed — see job record</div>}
        </div>
        );
      })()}
      <ConfirmDialog
        open={confirmCancel}
        title="Cancel this experiment?"
        body="Cancellation is final for queued work and requests a vendor cancel for a dispatched job; measured usage is still settled. The job row stays in the ledger."
        confirmLabel="Cancel experiment"
        danger
        busy={busy}
        onCancel={() => setConfirmCancel(false)}
        onConfirm={async () => {
          setConfirmCancel(false);
          if (!job) return;
          await cancelQuantumJob(job.id, 'cancelled from Experiment Panel');
          if (sessionId) {
            const updated = await fetchJob(job.id, sessionId);
            if (updated) setJob(updated);
          }
          setBusy(false);
        }}
      />
    </div>
  );
}
