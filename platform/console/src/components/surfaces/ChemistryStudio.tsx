'use client';

import React, { useCallback, useEffect, useMemo, useState, lazy, Suspense } from 'react';
import { probeBloodVisualCapability } from '@/lib/blood-capability';

const LazyBloodShaderViewport = lazy(() => import('@/components/common/BloodShaderViewport'));
import { Activity, AlertTriangle, Atom, Beaker, Check, FlaskConical, Play } from 'lucide-react';
import { Button } from '@/components/ui/Button';
import { Field, Select, TextArea } from '@/components/ui/Forms';
import { formatDecimal } from '@/lib/format-science';
import { isTerminalJobStatus, jobStatusLabel } from '@/lib/job-status';
import { fetchJob, runExperiment } from '@/domain/research';
import {
  CHEMISTRY_BASES,
  buildChemistryProblemDraft,
  buildLegacyPesSpec,
  buildLegacyReactionSpec,
  buildPbcDftProblem,
  buildPlaneWaveDftSpec,
  formatEv,
  parsePeriodicCell,
  parsePlaneWaveAtoms,
  pesChartPoints,
  claimLadder,
  compareChemistryRuns,
  decodeChemistryResult,
  emptyChemistryDraft,
  formatHartree,
  formatMha,
  orbitalCloudPoints,
  orbitalEnergyLadder,
  orbitalEnergyLevels,
  parseGeometryPreview,
  parseOrbitalView,
  parseQpeControls,
  postChemistryJson,
  projectMolecularGeometry,
  projectOrbitalCloud3D,
  sampleChemistryDraft,
  type ChemistryBasis,
  type ChemistryDraft,
  type ChemistryRunRecord,
} from '@/lib/chemistry';
import type { Job } from '@/types';

type StudioTab = 'problem' | 'active-space' | 'orbital-3d' | 'periodic' | 'spectrum' | 'frontier' | 'export' | 'chem-bio';

function isTerminal(job: Job): boolean {
  // Job views mix lowercase API strings ("completed"), uppercase labels
  // ("COMPLETED"), and numeric status codes; use the shared normalizer so a
  // successful backend job is never misread as non-terminal forever.
  return isTerminalJobStatus(job.status ?? job.status_code);
}

function jobCompleted(job: Job): boolean {
  return jobStatusLabel(job.status ?? job.status_code) === 'COMPLETED';
}

export function ChemistryStudio({ sessionId }: { sessionId: string | null }) {
  const [draft, setDraft] = useState<ChemistryDraft>(emptyChemistryDraft);
  const [tab, setTab] = useState<StudioTab>('problem');
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [bloodActive, setBloodActive] = useState(false);
  useEffect(() => {
    let active = true;
    void probeBloodVisualCapability().then((ok) => {
      if (active) setBloodActive(ok);
    });
    return () => {
      active = false;
    };
  }, []);
  const [notice, setNotice] = useState<string | null>(null);
  const [runs, setRuns] = useState<ChemistryRunRecord[]>([]);
  const [selectedRunId, setSelectedRunId] = useState<string | null>(null);
  const [fragmentAtoms, setFragmentAtoms] = useState('0');
  const [proteinPdb, setProteinPdb] = useState('');
  const [ligandSmiles, setLigandSmiles] = useState('');
  const [ligandName, setLigandName] = useState('');
  const [cutoff, setCutoff] = useState('4.5');
  const [rMin, setRMin] = useState('0.6');
  const [rMax, setRMax] = useState('2.0');
  const [pesSteps, setPesSteps] = useState('3');
  const [productDistance, setProductDistance] = useState('2.0');
  const [qpeNEval, setQpeNEval] = useState('8');
  const [qpeTargetAccuracyMha, setQpeTargetAccuracyMha] = useState('');
  const [qpeShots, setQpeShots] = useState('512');
  const [qpeSeed, setQpeSeed] = useState('7');
  const [qpePreflight, setQpePreflight] = useState<{
    n_eval: number;
    target_accuracy_mha: number | null;
    resolution_mha: number | null;
    accuracy_bound_mha: number | null;
    min_n_eval_for_chemical_accuracy: number | null;
    min_n_eval_for_target_accuracy: number | null;
    target_accuracy_met: boolean | null;
    meets_chemical_accuracy_resolution: boolean | null;
    accuracy_warning: string | null;
  } | null>(null);
  const [yawDeg, setYawDeg] = useState(24);
  const [pitchDeg, setPitchDeg] = useState(-16);
  const [orbitalIndex, setOrbitalIndex] = useState('');
  const [orbitalGridDim, setOrbitalGridDim] = useState('9');
  const [cellText, setCellText] = useState('4.0 0 0; 0 4.0 0; 0 0 4.0');
  const [pbcMeshText, setPbcMeshText] = useState('1, 1, 1');
  const [pbcDriver, setPbcDriver] = useState<'dft' | 'rhf'>('dft');
  const [pbcFunctional, setPbcFunctional] = useState('lda,vwn');
  const [pwAtomsText, setPwAtomsText] = useState('1 H 0 0 0; 1 H 0 0 0.25');
  const [pwMeshText, setPwMeshText] = useState('1, 1, 1');
  const [pwCutoff, setPwCutoff] = useState('3.0');
  const [pwElectrons, setPwElectrons] = useState('2');
  const [pwSpin, setPwSpin] = useState('0');
  const [pwModel, setPwModel] = useState<'empty_core' | 'gaussian'>('gaussian');
  const [pwDepth, setPwDepth] = useState('0.5');
  const [pwSigma, setPwSigma] = useState('0.8');
  const [pwCoreRadius, setPwCoreRadius] = useState('1.0');
  const [publicationBundle, setPublicationBundle] = useState<Record<string, unknown> | null>(null);
  const [publicationSigned, setPublicationSigned] = useState<Record<string, unknown> | null>(null);
  const [publicationSignMeta, setPublicationSignMeta] = useState<{ kid: string | null; ledgerEventId: string | null; signatureDomain: string | null } | null>(null);
  const [publicationStatus, setPublicationStatus] = useState<string | null>(null);
  const [operatorToken, setOperatorToken] = useState('');

  const built = useMemo(() => buildChemistryProblemDraft(draft), [draft]);
  const preview = useMemo(() => parseGeometryPreview(draft), [draft]);
  const qpeControls = useMemo(() => parseQpeControls({
    nEval: qpeNEval,
    targetAccuracyMha: qpeTargetAccuracyMha,
    shots: qpeShots,
    seed: qpeSeed,
  }), [qpeNEval, qpeTargetAccuracyMha, qpeShots, qpeSeed]);
  const qpePreflightBlocksRun = Boolean(
    qpeControls.ok
    && qpeControls.value.target_accuracy_mha !== null
    && qpePreflight
    && qpePreflight.n_eval === qpeControls.value.n_eval
    && qpePreflight.target_accuracy_mha === qpeControls.value.target_accuracy_mha
    && qpePreflight.target_accuracy_met === false,
  );
  const selected = runs.find((r) => r.id === selectedRunId) ?? runs[runs.length - 1] ?? null;
  // Publication must bind to a provenanced computational result, never to an
  // export/direct projection that happened to be selected last in run history.
  const publicationSource = useMemo(() => {
    for (let i = runs.length - 1; i >= 0; i -= 1) {
      const r = runs[i];
      if (r.kind !== 'chemistry_export' && r.provenanceSchema === 'kubona.chemistry.provenance/v1') return r;
    }
    return null;
  }, [runs]);
  const geometry3d = useMemo(
    () => projectMolecularGeometry(preview.points, { yawDeg, pitchDeg }),
    [preview.points, yawDeg, pitchDeg],
  );
  const orbitalView = useMemo(
    () => (selected?.kind === 'chemistry_active_space' ? parseOrbitalView(selected.payload.orbital_view) : null),
    [selected],
  );
  const orbitalLevels = useMemo(
    () => (selected?.kind === 'chemistry_active_space' ? orbitalEnergyLevels(selected.payload.diagnostics) : []),
    [selected],
  );
  const orbitalCloud = useMemo(
    () => (orbitalView ? orbitalCloudPoints(orbitalView) : []),
    [orbitalView],
  );
  const projectedCloud = useMemo(
    () => projectOrbitalCloud3D(orbitalCloud, { yawDeg, pitchDeg }),
    [orbitalCloud, yawDeg, pitchDeg],
  );
  const energyLadder = useMemo(
    () => orbitalEnergyLadder(orbitalLevels, orbitalView ? orbitalView.orbitalIndex : null),
    [orbitalLevels, orbitalView],
  );
  const systemTitle = useMemo(() => {
    if (!built.ok) return 'custom';
    const formula = (built.problem.system as Record<string, unknown>).formula;
    return typeof formula === 'string' && formula.trim() ? formula.trim() : 'custom';
  }, [built]);
  const cellPreview = useMemo(() => parsePeriodicCell(cellText), [cellText]);
  const pwAtomsPreview = useMemo(() => parsePlaneWaveAtoms(pwAtomsText), [pwAtomsText]);

  const update = useCallback(<K extends keyof ChemistryDraft>(key: K, value: ChemistryDraft[K]) => {
    setDraft((prev) => ({ ...prev, [key]: value }));
    setError(null); setNotice(null);
  }, []);

  const recordDecoded = useCallback((kind: string, payload: unknown, label: string) => {
    const decoded = decodeChemistryResult(kind, payload);
    if (!decoded.ok) {
      setError(decoded.error);
      return null;
    }
    const titledLabel = `${label} · ${systemTitle}`;
    const withLabel = { ...decoded.record, label: titledLabel };
    setRuns((prev) => [...prev.slice(-19), withLabel]);
    setSelectedRunId(withLabel.id);
    setNotice(`${titledLabel} completed; result is ${withLabel.claimable ? 'claimable' : 'not claimable'}.`);
    return withLabel;
  }, [systemTitle]);

  const runExperimentJob = useCallback(async (kind: string, extra: Record<string, unknown>, label: string) => {
    if (!sessionId) { setError('Select or create a session before running experiments.'); return; }
    if (!built.ok) { setError(built.error); return; }
    setBusy(kind); setError(null); setNotice(null);
    try {
      const spec: Record<string, unknown> = { kind, ...built.problem, ...extra };
      const submit = await runExperiment(sessionId, spec, `chem-${kind}-${Date.now()}`);
      if (!submit.ok || !submit.job) { setError(submit.error || 'experiment submission failed'); return; }
      let job: Job | null = submit.job;
      for (let i = 0; i < 80 && job && !isTerminal(job); i += 1) {
        await new Promise((resolve) => setTimeout(resolve, 250));
        job = await fetchJob(job.id, sessionId);
      }
      if (!job) { setError('job disappeared while polling'); return; }
      if (!jobCompleted(job)) {
        setError(`job ${job.id.slice(0, 8)} ended ${jobStatusLabel(job.status ?? job.status_code).toLowerCase()}`);
        return;
      }
      recordDecoded(kind, job.result_json, label);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }, [built, recordDecoded, sessionId]);

  const runLegacyExperimentJob = useCallback(async (kind: string, legacySpec: Record<string, unknown>, label: string) => {
    if (!sessionId) { setError('Select or create a session before running experiments.'); return; }
    setBusy(kind); setError(null); setNotice(null);
    try {
      const submit = await runExperiment(sessionId, { kind, ...legacySpec }, `chem-${kind}-${Date.now()}`);
      if (!submit.ok || !submit.job) { setError(submit.error || 'experiment submission failed'); return; }
      let job: Job | null = submit.job;
      for (let i = 0; i < 80 && job && !isTerminal(job); i += 1) {
        await new Promise((resolve) => setTimeout(resolve, 250));
        job = await fetchJob(job.id, sessionId);
      }
      if (!job) { setError('job disappeared while polling'); return; }
      if (!jobCompleted(job)) { setError(`job ${job.id.slice(0, 8)} ended ${jobStatusLabel(job.status ?? job.status_code).toLowerCase()}`); return; }
      recordDecoded(kind, job.result_json, label);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }, [recordDecoded, sessionId]);

  const runPesScan = useCallback(async () => {
    const builtSpec = buildLegacyPesSpec(draft, rMin, rMax, pesSteps);
    if (!builtSpec.ok) { setError(builtSpec.error); return; }
    await runLegacyExperimentJob('pes', builtSpec.spec, 'PES scan');
  }, [draft, pesSteps, rMax, rMin, runLegacyExperimentJob]);

  const runReactionEnergy = useCallback(async () => {
    const builtSpec = buildLegacyReactionSpec(draft, productDistance);
    if (!builtSpec.ok) { setError(builtSpec.error); return; }
    await runLegacyExperimentJob('reaction', builtSpec.spec, 'Reaction energy');
  }, [draft, productDistance, runLegacyExperimentJob]);

  const runOrbitalView = useCallback(async () => {
    if (!built.ok) { setError(built.error); return; }
    const extra: Record<string, unknown> = {
      include_orbital_grid: true,
      orbital_grid_dim: Number(orbitalGridDim),
    };
    const rawIdx = orbitalIndex.trim();
    if (rawIdx !== '') {
      if (!/^\d+$/.test(rawIdx) || !Number.isSafeInteger(Number(rawIdx))) {
        setError('orbital_index must be a non-negative integer (or blank for HOMO)');
        return;
      }
      extra.orbital_index = Number(rawIdx);
    }
    await runExperimentJob('chemistry_active_space', extra, '3D orbital view');
  }, [built, orbitalGridDim, orbitalIndex, runExperimentJob]);

  const runDirect = useCallback(async (path: string, kind: string, extra: Record<string, unknown>, label: string) => {
    if (!built.ok) { setError(built.error); return; }
    setBusy(label); setError(null); setNotice(null);
    try {
      const res = await postChemistryJson(path, { ...built.problem, ...extra });
      if (!res.ok) { setError(res.error || `${label} refused`); return; }
      recordDecoded(kind, res.payload, label);
    } finally {
      setBusy(null);
    }
  }, [built, recordDecoded]);

  const runDirectSpec = useCallback(async (path: string, kind: string, body: Record<string, unknown>, label: string) => {
    setBusy(label); setError(null); setNotice(null);
    try {
      const res = await postChemistryJson(path, body);
      if (!res.ok) { setError(res.error || `${label} refused`); return; }
      recordDecoded(kind, res.payload, label);
    } finally {
      setBusy(null);
    }
  }, [recordDecoded]);

  const runQpePreflight = useCallback(async () => {
    if (!built.ok) { setError(built.error); return; }
    const parsed = parseQpeControls({
      nEval: qpeNEval, targetAccuracyMha: qpeTargetAccuracyMha, shots: qpeShots, seed: qpeSeed,
    });
    if (!parsed.ok) { setError(parsed.error); return; }
    setBusy('QPE resolution check'); setError(null); setNotice(null);
    try {
      const body: Record<string, unknown> = {
        ...built.problem,
        preflight: true,
        n_eval: parsed.value.n_eval,
        shots: parsed.value.shots,
        seed: parsed.value.seed,
        ...(parsed.value.target_accuracy_mha !== null ? { target_accuracy_mha: parsed.value.target_accuracy_mha } : {}),
      };
      const res = await postChemistryJson('/api/chemistry/qpe', body);
      if (!res.ok || res.payload?.success !== true || res.payload?.preflight !== true) {
        setQpePreflight(null);
        setError(res.error || String(res.payload?.error || 'QPE preflight refused'));
        return;
      }
      const p = res.payload;
      setQpePreflight({
        n_eval: Number(p.n_evaluation_qubits),
        target_accuracy_mha: typeof p.target_accuracy_mha === 'number' ? p.target_accuracy_mha : null,
        resolution_mha: typeof p.resolution_mha === 'number' ? p.resolution_mha : null,
        accuracy_bound_mha: typeof p.accuracy_bound_mha === 'number' ? p.accuracy_bound_mha : null,
        min_n_eval_for_chemical_accuracy: typeof p.min_n_eval_for_chemical_accuracy === 'number' ? p.min_n_eval_for_chemical_accuracy : null,
        min_n_eval_for_target_accuracy: typeof p.min_n_eval_for_target_accuracy === 'number' ? p.min_n_eval_for_target_accuracy : null,
        target_accuracy_met: typeof p.target_accuracy_met === 'boolean' ? p.target_accuracy_met : null,
        meets_chemical_accuracy_resolution: typeof p.meets_chemical_accuracy_resolution === 'boolean' ? p.meets_chemical_accuracy_resolution : null,
        accuracy_warning: typeof p.accuracy_warning === 'string'
          ? p.accuracy_warning
          : typeof p.warning === 'string' ? p.warning : null,
      });
    } finally {
      setBusy(null);
    }
  }, [built, qpeNEval, qpeSeed, qpeShots, qpeTargetAccuracyMha]);

  const runQpeCircuit = useCallback(async () => {
    if (!built.ok) { setError(built.error); return; }
    const parsed = parseQpeControls({
      nEval: qpeNEval, targetAccuracyMha: qpeTargetAccuracyMha, shots: qpeShots, seed: qpeSeed,
    });
    if (!parsed.ok) { setError(parsed.error); return; }
    if (qpePreflightBlocksRun) {
      const rec = qpePreflight?.min_n_eval_for_target_accuracy ?? qpePreflight?.min_n_eval_for_chemical_accuracy;
      setError(`QPE preflight refuses this under-resolved request${rec ? `; use n_eval>=${rec}` : ''} or relax the target accuracy.`);
      return;
    }
    setBusy('QPE circuit'); setError(null); setNotice(null);
    try {
      const body: Record<string, unknown> = {
        ...built.problem,
        n_eval: parsed.value.n_eval,
        shots: parsed.value.shots,
        seed: parsed.value.seed,
        ...(parsed.value.target_accuracy_mha !== null ? { target_accuracy_mha: parsed.value.target_accuracy_mha } : {}),
      };
      const res = await postChemistryJson('/api/chemistry/qpe', body);
      if (!res.ok) { setError(res.error || 'QPE circuit refused'); return; }
      if (res.payload?.preflight === true) { setError('QPE execution response unexpectedly returned a preflight estimate; refusing'); return; }
      recordDecoded('chemistry_qpe', res.payload, 'QPE circuit');
    } finally {
      setBusy(null);
    }
  }, [built, qpeNEval, qpePreflight, qpePreflightBlocksRun, qpeSeed, qpeShots, qpeTargetAccuracyMha, recordDecoded]);

  const runPbcDft = useCallback(async () => {
    const builtSpec = buildPbcDftProblem(draft, {
      cellText, meshText: pbcMeshText, driver: pbcDriver, functional: pbcFunctional,
    });
    if (!builtSpec.ok) { setError(builtSpec.error); return; }
    await runDirectSpec('/api/chemistry/pbc-dft', 'periodic_pbc_dft', builtSpec.spec, 'Gaussian PBC DFT/HF');
  }, [cellText, draft, pbcDriver, pbcFunctional, pbcMeshText, runDirectSpec]);

  const runPlaneWaveDft = useCallback(async () => {
    const builtSpec = buildPlaneWaveDftSpec({
      cellText, atomsText: pwAtomsText, meshText: pwMeshText,
      cutoffHartree: pwCutoff, nElectrons: pwElectrons, spin: pwSpin,
      model: pwModel, depthHartree: pwDepth, sigmaBohr: pwSigma, coreRadiusBohr: pwCoreRadius,
    });
    if (!builtSpec.ok) { setError(builtSpec.error); return; }
    await runDirectSpec('/api/chemistry/plane-wave-dft', 'plane_wave_dft', builtSpec.spec, 'Plane-wave DFT');
  }, [cellText, pwAtomsText, pwCoreRadius, pwCutoff, pwDepth, pwElectrons, pwMeshText, pwModel, pwSigma, pwSpin, runDirectSpec]);

  const runEmbedding = useCallback(async () => {
    if (!built.ok) { setError(built.error); return; }
    const raw = fragmentAtoms.trim();
    const parts = raw.split(',').map((part) => part.trim());
    if (raw === '' || parts.some((part) => !/^\d+$/.test(part))) {
      setError('Fragment atom indices must be comma-separated non-negative integers (e.g. 0 or 1,2)');
      return;
    }
    const indices = Array.from(new Set(parts.map((part) => Number(part))));
    if (indices.some((idx) => !Number.isSafeInteger(idx))) {
      setError('Fragment atom indices must be safe non-negative integers');
      return;
    }
    await runDirect('/api/chemistry/embedding', 'embedding_offline', {
      embedding_scheme: 'dmet', dmet_mode: 'one_shot', impurity_solver: 'fci',
      fragment_atoms: indices,
    }, 'DMET embedding');
  }, [built, fragmentAtoms, runDirect]);

  const runChemBio = useCallback(async () => {
    setBusy('chem-bio'); setError(null); setNotice(null);
    try {
      const res = await postChemistryJson('/api/chemistry/chem-bio', {
        structure: proteinPdb, ligand_smiles: ligandSmiles, ligand_name: ligandName,
        contact_cutoff_angstrom: Number(cutoff),
      });
      if (!res.ok) { setError(res.error || 'chem-bio refused'); return; }
      recordDecoded('chem_bio_lead', res.payload, 'Chem-bio lead');
    } finally {
      setBusy(null);
    }
  }, [cutoff, ligandName, ligandSmiles, proteinPdb, recordDecoded]);

  const comparison = useMemo(() => {
    if (runs.length < 2) return null;
    return compareChemistryRuns(runs[runs.length - 2], runs[runs.length - 1]);
  }, [runs]);

  const publicationProfile = useMemo(() => {
    if (!publicationBundle) return null;
    const crate = publicationBundle.ro_crate;
    const crateObj = crate && typeof crate === 'object' && !Array.isArray(crate) ? crate as Record<string, unknown> : null;
    const rawCtx = crateObj?.['@context'];
    const ctx = Array.isArray(rawCtx) ? String(rawCtx[0] ?? '') : String(rawCtx ?? '');
    const match = /https:\/\/w3id\.org\/ro\/crate\/([0-9.]+)\/context/.exec(ctx);
    return match ? `RO-Crate ${match[1]}` : null;
  }, [publicationBundle]);
  const publicationLicense = useMemo(() => {
    if (!publicationBundle) return null;
    const crate = publicationBundle.ro_crate;
    const crateObj = crate && typeof crate === 'object' && !Array.isArray(crate) ? crate as Record<string, unknown> : null;
    const graph = Array.isArray(crateObj?.['@graph']) ? crateObj['@graph'] as Array<Record<string, unknown>> : [];
    const root = graph.find((node) => node['@id'] === './');
    return typeof root?.license === 'string' ? root.license : null;
  }, [publicationBundle]);

  const buildPublication = useCallback(async () => {
    if (!publicationSource || !built.ok) {
      setError('No provenanced computational result is available to publish — run a chemistry computation first (exports and projections are not publications).');
      return;
    }
    setBusy('publication-build'); setError(null); setPublicationStatus(null); setPublicationSigned(null); setPublicationSignMeta(null);
    try {
      const res = await postChemistryJson('/api/chemistry/publication/build', {
        result: publicationSource.payload,
        problem: built.problem,
        title: `Kubona ${systemTitle} chemistry publication`,
        description: `${publicationSource.kind} result from Chemistry Studio (${systemTitle})`,
        authors: [{ name: 'Kubona Operator', affiliation: 'Kubona Lab' }],
        license: 'CC-BY-4.0',
      });
      if (!res.ok || res.payload?.success !== true || !res.payload?.bundle) {
        setError(res.error || String(res.payload?.error || 'publication build refused'));
        return;
      }
      const bundle = res.payload.bundle as Record<string, unknown>;
      setPublicationBundle(bundle);
      const crate = bundle.ro_crate;
      const crateObj = crate && typeof crate === 'object' && !Array.isArray(crate) ? crate as Record<string, unknown> : null;
      const rawCtx = crateObj?.['@context'];
      const ctx = Array.isArray(rawCtx) ? String(rawCtx[0] ?? '') : String(rawCtx ?? '');
      const profileMatch = /https:\/\/w3id\.org\/ro\/crate\/([0-9.]+)\/context/.exec(ctx);
      const profile = profileMatch ? `RO-Crate ${profileMatch[1]}` : 'RO-Crate (profile not declared)';
      setPublicationStatus(`Built ${profile} publication bundle ${String(res.payload.bundle_sha256 || bundle.bundle_sha256).slice(0, 16)}… · self_verified=${String(res.payload.self_verified)} signed=${String(res.payload.signed)}`);
    } finally { setBusy(null); }
  }, [built, publicationSource, systemTitle]);

  const verifyPublication = useCallback(async () => {
    if (!publicationBundle) { setError('Build a publication bundle first.'); return; }
    setBusy('publication-verify'); setError(null);
    try {
      const res = await postChemistryJson('/api/chemistry/publication/verify', { bundle: publicationBundle });
      if (!res.ok || res.payload?.verified !== true) {
        const errs = Array.isArray(res.payload?.errors) ? (res.payload?.errors as string[]).join('; ') : '';
        const msg = res.error || String(res.payload?.error || errs || 'publication verification failed');
        setError(`Publication verify failed: ${msg}`);
        setPublicationStatus(`Verify failed: ${msg}`);
        return;
      }
      setPublicationStatus(`Verified bundle ${String(res.payload.bundle_sha256).slice(0, 16)}… · verified=true signature_verified=${String(res.payload.signature_verified)} signatures=0 (unsigned bundle)`);
    } finally { setBusy(null); }
  }, [publicationBundle]);

  const signPublication = useCallback(async () => {
    if (!publicationBundle) { setError('Build a publication bundle first.'); return; }
    setBusy('publication-sign'); setError(null);
    try {
      const res = await postChemistryJson('/api/chemistry/publication/sign', { bundle: publicationBundle }, operatorToken);
      if (!res.ok || res.payload?.signed !== true || !res.payload?.signed_bundle) {
        setError(res.error || String(res.payload?.message || res.payload?.error || 'publication sign refused (operator token required)'));
        return;
      }
      setPublicationSigned(res.payload.signed_bundle as Record<string, unknown>);
      setPublicationSignMeta({
        kid: typeof res.payload.kid === 'string' ? res.payload.kid : null,
        ledgerEventId: res.payload.ledger_event_id != null ? String(res.payload.ledger_event_id) : null,
        signatureDomain: typeof res.payload.signature_domain === 'string' ? res.payload.signature_domain : null,
      });
      setPublicationStatus(`Signed bundle ${String(res.payload.bundle_sha256).slice(0, 16)}… · signed=true kid=${String(res.payload.kid)} ledger_event_id=${String(res.payload.ledger_event_id)}`);
    } finally { setBusy(null); }
  }, [operatorToken, publicationBundle]);

  const verifySignedPublication = useCallback(async (tamper = false) => {
    if (!publicationSigned) { setError('Sign the publication bundle first.'); return; }
    setBusy('publication-verify-signed'); setError(null);
    try {
      let signed = publicationSigned;
      if (tamper) {
        const cloned = JSON.parse(JSON.stringify(publicationSigned)) as Record<string, unknown>;
        const rawBundle = cloned.bundle;
        const inner: Record<string, unknown> = rawBundle && typeof rawBundle === 'object' && !Array.isArray(rawBundle)
          ? (rawBundle as Record<string, unknown>) : {};
        cloned.bundle = { ...inner, title: `${String(inner.title || '')} (tampered)` };
        signed = cloned;
      }
      const res = await postChemistryJson('/api/chemistry/publication/verify', { signed_bundle: signed });
      if (!res.ok || res.payload?.signature_verified !== true || res.payload?.verified !== true) {
        const errs = Array.isArray(res.payload?.errors) ? (res.payload?.errors as string[]).join('; ') : '';
        const msg = res.error || String(res.payload?.error || errs || 'signed publication verification failed');
        setError(`Signed publication verify failed${tamper ? ' (tampered bundle refused)' : ''}: ${msg}`);
        setPublicationStatus(`Signed verify failed${tamper ? ' (tampered)' : ''}: ${msg}`);
        return;
      }
      setPublicationStatus(`Signed publication verified: signature_verified=true domain=${String(res.payload.signature_domain)} bundle_sha256=${String(res.payload.bundle_sha256).slice(0, 16)}…`);
    } finally { setBusy(null); }
  }, [publicationSigned]);

  const downloadPublicationJson = useCallback((filename: string, payload: Record<string, unknown>) => {
    if (typeof window === 'undefined') return;
    const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url; a.download = filename; document.body.appendChild(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }, []);

  const downloadChemistryExport = useCallback((payload: Record<string, unknown>) => {
    const content = typeof payload.content === 'string' ? payload.content : '';
    if (!content) {
      setError('Export content is unavailable in this result.');
      return;
    }
    const format = String(payload.format ?? 'export');
    const filename = `kubona-export-${format}.${format === 'fcidump' ? 'FCIDUMP' : 'json'}`;
    const blob = new Blob([content], { type: format === 'fcidump' ? 'chemical/x-fcidump' : 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url; a.download = filename; document.body.appendChild(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }, []);

  const ladder = selected ? claimLadder(selected) : [];

  return (
    <section className="space-y-4" aria-label="Chemistry Studio">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-title font-semibold flex items-center gap-2"><FlaskConical className="h-5 w-5" /> Chemistry Studio</h2>
          <p className="text-body text-muted">Offline/runtime chemistry workbench. Results are computational evidence; only explicit measured hardware claims can be claimable.</p>
        </div>
        <div className="flex gap-2">
          <Button variant="secondary" size="compact" onClick={() => setDraft(sampleChemistryDraft())}>Load H2 example</Button>
          <Button variant="secondary" size="compact" onClick={() => { setDraft(emptyChemistryDraft()); setRuns([]); setSelectedRunId(null); setError(null); setNotice(null); }}>Clear</Button>
        </div>
      </header>

      <div role="tablist" aria-label="Chemistry Studio tabs" className="flex flex-wrap gap-1">
        {([
          ['problem', 'Problem & challenger'],
          ['active-space', 'Active space'],
          ['orbital-3d', '3D & orbitals'],
          ['periodic', 'PBC & plane wave'],
          ['spectrum', 'QSE spectrum'],
          ['frontier', 'PES · reaction · frontier'],
          ['export', 'Export & provenance'],
          ['chem-bio', 'Chem-bio lead'],
        ] as Array<[StudioTab, string]>).map(([id, label]) => (
          <Button key={id} role="tab" aria-selected={tab === id} size="compact" variant={tab === id ? 'primary' : 'secondary'} onClick={() => setTab(id)}>
            {label}
          </Button>
        ))}
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <div className="rounded-card border p-4 space-y-3">
          <h3 className="font-medium flex items-center gap-2"><Atom className="h-4 w-4" /> Canonical problem</h3>
          <Field label="Formula label (optional)" value={draft.formula} onChange={(e) => update('formula', e.target.value)} placeholder="H2" />
          <Select label="Geometry format" value={draft.geometryFormat}
            options={[{ value: 'atom', label: 'atom' }, { value: 'smiles', label: 'smiles' }, { value: 'xyz', label: 'xyz' }]}
            onChange={(e) => update('geometryFormat', e.target.value as ChemistryDraft['geometryFormat'])} />
          <TextArea label="Geometry data" rows={3} value={draft.geometryData} onChange={(e) => update('geometryData', e.target.value)} placeholder="H 0 0 0; H 0 0 0.7414" />
          <div className="grid grid-cols-2 gap-2">
            <Select label="Basis" value={draft.basis} options={CHEMISTRY_BASES.map((b) => ({ value: b, label: b }))}
              onChange={(e) => update('basis', e.target.value as ChemistryBasis)} />
            <Field label="Charge" value={draft.charge} onChange={(e) => update('charge', e.target.value)} />
            <Field label="Spin (2S)" value={draft.spin} onChange={(e) => update('spin', e.target.value)} />
            <Field label="ncas" value={draft.ncas} onChange={(e) => update('ncas', e.target.value)} />
            <Field label="nelecas" value={draft.nelecas} onChange={(e) => update('nelecas', e.target.value)} />
            <Field label="Fragment atom indices" value={fragmentAtoms} onChange={(e) => setFragmentAtoms(e.target.value)} />
          </div>
          {!built.ok && draft.geometryData.trim() !== '' && <p className="text-caption text-warning" role="status">Input issue: {built.error}</p>}
          <div className="rounded border p-2" aria-label="Geometry preview">
            <p className="text-caption text-muted">{preview.note}</p>
            {preview.points.length > 0 && (
              <svg viewBox="-100 -100 200 200" className="w-full h-36" role="img" aria-label="Parsed geometry preview">
                {preview.points.map((p, idx) => (
                  <g key={idx}>
                    <circle cx={-p.x * 40 + 100} cy={-p.y * 40 + 100} r={7} fill="var(--color-info)" />
                    <text x={-p.x * 40 + 110} y={-p.y * 40 + 90} fontSize="10">{p.symbol}</text>
                  </g>
                ))}
              </svg>
            )}
          </div>
        </div>

        <div className="rounded-card border p-4 space-y-3">
          {tab === 'problem' && (
            <div className="space-y-3">
              <h3 className="font-medium">Classical challenger & repeated VQE</h3>
              <p className="text-caption text-muted">Sends the canonical problem through the governed experiment rail (real PySCF ladder; classical evidence, claimable=false).</p>
              <Button disabled={!sessionId || !built.ok || busy !== null} onClick={() => runExperimentJob('classical_challenger', { methods: ['rhf', 'mp2', 'fci'] }, 'Classical challenger')}>
                <Play className="h-4 w-4 mr-1" /> Run classical challenger
              </Button>
              <Button disabled={!sessionId || !built.ok || busy !== null} variant="secondary" onClick={() => runExperimentJob('sqd_offline', { shots: 512, max_iterations: 20, sqd_iterations: 3, subspace_method: 'ext' }, 'Offline SQD')}>
                Run offline SQD (ExtSQD)
              </Button>
              <p className="text-caption text-muted">DMET embedding uses the fragment atom indices above (comma-separated 0-based indices) with the canonical geometry; bounded gas-phase one-shot FCI impurity.</p>
              <Button disabled={!built.ok || busy !== null} variant="secondary" onClick={() => void runEmbedding()}>
                Run DMET embedding
              </Button>
              {selected && selected.kind === 'embedding_offline' && (
                <div className="text-body space-y-1">
                  <p>DMET {String(selected.payload.embedding_scheme ?? '—')} · energy {formatHartree(typeof selected.payload.total_energy_hartree === 'number' ? selected.payload.total_energy_hartree : selected.payload.energy as number | null)}</p>
                  <p>Full-FCI delta: {formatMha(typeof selected.payload.delta_vs_full_fci_mha === 'number' ? selected.payload.delta_vs_full_fci_mha : null)} · solver {String(selected.payload.solver ?? '—')}</p>
                </div>
              )}
            </div>
          )}
          {tab === 'active-space' && (
            <div className="space-y-3">
              <h3 className="font-medium">Deterministic active-space workbench</h3>
              <p className="text-caption text-muted">Returns deterministic MP2 natural-orbital, AVAS, Boys-localized, CASSCF and canonical-frontier candidates with diagnostics and policy hash; advisory only, never auto-applied.</p>
              <Button disabled={!sessionId || !built.ok || busy !== null} onClick={() => runExperimentJob('chemistry_active_space', {}, 'Active-space selection')}>
                Select active space
              </Button>
              {selected && selected.kind === 'chemistry_active_space' && (
                <div className="text-body space-y-1">
                  <p>Recommended: CAS({String((selected.payload.suggested_active_space as Record<string, unknown>)?.nelecas ?? '?')},
                    {String((selected.payload.suggested_active_space as Record<string, unknown>)?.ncas ?? '?')}) via {String((selected.payload.suggested_active_space as Record<string, unknown>)?.selection_method ?? '?')}</p>
                  <p className="break-all text-caption">policy hash: {String(selected.payload.active_space_policy_hash ?? '—')}</p>
                </div>
              )}
            </div>
          )}
          {tab === 'orbital-3d' && (
            <div className="space-y-3">
              <h3 className="font-medium">3D geometry & orbital view</h3>
              <p className="text-caption text-muted">The geometry viewport projects the real parsed coordinates. The orbital cloud renders real PySCF canonical MO amplitudes evaluated on a bounded grid and normalized by their measured max |ψ|; no synthetic molecular graphics are drawn.</p>
              <div className="flex flex-wrap gap-2" role="group" aria-label="3D view rotation controls">
                <Button type="button" size="compact" variant="secondary" onClick={() => setYawDeg((v) => (v + 30) % 360)}>Rotate yaw +30°</Button>
                <Button type="button" size="compact" variant="secondary" onClick={() => setYawDeg((v) => (v + 330) % 360)}>Rotate yaw −30°</Button>
                <Button type="button" size="compact" variant="secondary" onClick={() => setPitchDeg((v) => Math.min(80, v + 20))}>Pitch up</Button>
                <Button type="button" size="compact" variant="secondary" onClick={() => setPitchDeg((v) => Math.max(-80, v - 20))}>Pitch down</Button>
                <Button type="button" size="compact" variant="secondary" onClick={() => { setYawDeg(24); setPitchDeg(-16); }}>Reset view</Button>
              </div>
              <div className="grid gap-3 sm:grid-cols-2">
                <figure className="rounded border p-2 space-y-1" aria-label="3D molecular geometry viewport">
                  {geometry3d.atoms.length > 0 ? (
                    <svg viewBox="0 0 260 220" role="img" aria-label="3D projected molecular geometry" className="w-full h-52">
                      {geometry3d.bonds.map((b, idx) => (
                        <line key={`bond-${idx}`} x1={formatDecimal(b.x1, 1)} y1={formatDecimal(b.y1, 1)} x2={formatDecimal(b.x2, 1)} y2={formatDecimal(b.y2, 1)} stroke="var(--color-muted)" strokeWidth="2" />
                      ))}
                      {geometry3d.atoms.slice().sort((a, b) => a.depth - b.depth).map((a, idx) => (
                        <g key={`atom-${idx}`}>
                          <circle cx={formatDecimal(a.sx, 1)} cy={formatDecimal(a.sy, 1)} r={formatDecimal(a.radius, 1)} fill={a.symbol === 'O' ? 'var(--color-danger)' : a.symbol === 'N' ? 'var(--color-info)' : a.symbol === 'C' ? 'var(--color-text)' : 'var(--color-warning)'} fillOpacity="0.88" stroke="var(--color-border)" strokeWidth="1" />
                          <text x={formatDecimal(a.sx + a.radius + 2, 1)} y={formatDecimal(a.sy + 3, 1)} fontSize="10" fill="var(--color-text)">{a.symbol}</text>
                        </g>
                      ))}
                    </svg>
                  ) : (
                    <p className="text-caption text-muted p-2" role="status">No parsed coordinates yet. Enter an atom or XYZ geometry; SMILES coordinates are resolved on the bridge and are not fabricated here.</p>
                  )}
                  <figcaption className="text-caption text-muted">{preview.note}{geometry3d.truncated ? ` Showing first 32 of ${geometry3d.totalAtoms} atoms.` : ''} yaw {yawDeg}° · pitch {pitchDeg}°</figcaption>
                </figure>
                <figure className="rounded border p-2 space-y-1" aria-label="Orbital grid point cloud">
                  {orbitalView && projectedCloud.length > 0 ? (
                    <>
                      <svg viewBox="0 0 260 220" role="img" aria-label={`Real orbital ${orbitalView.orbitalIndex} normalized grid point cloud`} className="w-full h-52">
                        {projectedCloud.slice().sort((a, b) => a.depth - b.depth).map((p, idx) => (
                          <circle key={`orb-${idx}`} cx={formatDecimal(p.sx, 1)} cy={formatDecimal(p.sy, 1)} r={formatDecimal(p.radius, 2)} fill={p.value >= 0 ? 'var(--color-info)' : 'var(--color-warning)'} fillOpacity={formatDecimal(Math.min(0.9, 0.15 + Math.abs(p.value) * 0.75), 2)} />
                        ))}
                      </svg>
                      <figcaption className="text-caption text-muted">
                        MO {orbitalView.orbitalIndex} · {formatHartree(orbitalView.orbitalEnergyHartree)} · occ {formatDecimal(orbitalView.orbitalOccupation, 2)} · max|ψ| {formatDecimal(orbitalView.maxAbsAmplitude, 4)} bohr⁻³ᐟ² · {orbitalView.gridShape.join('×')} grid · {projectedCloud.length} strongest real grid points (≥ 0.05 |ψ|max); blue + phase, amber − phase.
                      </figcaption>
                    </>
                  ) : (
                    <p className="text-caption text-muted p-2" role="status">
                      {selected?.kind === 'chemistry_active_space' && selected.payload.orbital_view != null
                        ? 'The returned orbital_view payload failed validation and was not rendered.'
                        : 'No orbital grid loaded. Run the bounded active-space orbital view to fetch real PySCF MO amplitudes; nothing is pre-filled.'}
                    </p>
                  )}
                </figure>
              </div>
              <div className="flex flex-wrap items-end gap-2">
                <Field label="Orbital index (blank = HOMO)" value={orbitalIndex} onChange={(e) => { setOrbitalIndex(e.target.value); setError(null); }} />
                <Select label="Orbital grid dim" value={orbitalGridDim} options={[
                  { value: '5', label: '5³ (fast)' }, { value: '7', label: '7³' }, { value: '9', label: '9³' }, { value: '11', label: '11³' },
                ]} onChange={(e) => setOrbitalGridDim(e.target.value)} />
                <Button disabled={!built.ok || busy !== null} onClick={() => void runOrbitalView()}>Run active-space orbital view</Button>
              </div>
              {energyLadder && (
                <figure className="rounded border p-2 space-y-1" aria-label="Canonical orbital energy ladder">
                  <svg viewBox="0 0 260 140" role="img" aria-label={`Canonical orbital energy ladder with MO ${orbitalView ? orbitalView.orbitalIndex : ''} highlighted`} className="w-full h-36">
                    <line x1="70" y1="18" x2="190" y2="18" stroke="var(--color-border)" strokeWidth="1" />
                    <line x1="70" y1="122" x2="190" y2="122" stroke="var(--color-border)" strokeWidth="1" />
                    {energyLadder.points.map((p) => (
                      <g key={`level-${p.index}`}>
                        <line x1="70" y1={formatDecimal(p.y, 1)} x2="190" y2={formatDecimal(p.y, 1)} stroke={p.highlight ? 'var(--color-info)' : p.occupied ? 'var(--color-success)' : 'var(--color-muted)'} strokeWidth={p.highlight ? 3 : 2} />
                        <text x="194" y={formatDecimal(p.y + 3, 1)} fontSize="9" fill="var(--color-text)">{p.index}</text>
                      </g>
                    ))}
                    <text x="8" y="22" fontSize="9" fill="var(--color-muted)">{formatHartree(energyLadder.maxHartree)}</text>
                    <text x="8" y="122" fontSize="9" fill="var(--color-muted)">{formatHartree(energyLadder.minHartree)}</text>
                  </svg>
                  <figcaption className="text-caption text-muted">Canonical orbital energies from solver diagnostics; green occupied, grey virtual, highlighted selected MO. Levels are indexed on the right; energies span the full MO list.</figcaption>
                </figure>
              )}
            </div>
          )}
          {tab === 'periodic' && (
            <div className="space-y-3">
              <h3 className="font-medium flex items-center gap-2">Periodic cell builder (PBC · plane wave)</h3>
              <p className="text-caption text-muted">
                Two bounded offline periodic lanes: k-point Gaussian-basis PBC DFT/HF (explicitly not plane-wave)
                and plane-wave Kohn-Sham LDA/LSDA with local pseudopotential. Results are computational evidence only,
                never claimable hardware output.
              </p>
              <TextArea label="Cell vectors (Å): ax ay az; bx by bz; cx cy cz" rows={3} value={cellText}
                onChange={(e) => { setCellText(e.target.value); setError(null); }}
                placeholder="4.0 0 0; 0 4.0 0; 0 0 4.0" />
              <p className="text-caption text-muted" role="status">
                {cellPreview.ok
                  ? `Cell parsed; volume ${formatDecimal(cellPreview.cell.volumeAngstrom3, 4)} Å³.`
                  : `Cell input issue: ${cellPreview.error}`}
              </p>
              <div className="grid gap-3 md:grid-cols-2">
                <div className="rounded border p-3 space-y-2" aria-label="Gaussian PBC DFT/HF builder">
                  <h4 className="font-medium">Gaussian PBC DFT/HF</h4>
                  <p className="text-caption text-muted">
                    Uses the canonical geometry, basis, charge and spin above (closed-shell only; ≤6 atoms, ≤16 k-points).
                  </p>
                  <Select label="PBC driver" value={pbcDriver}
                    options={[{ value: 'dft', label: 'dft' }, { value: 'rhf', label: 'rhf' }]}
                    onChange={(e) => { setPbcDriver(e.target.value as 'dft' | 'rhf'); setError(null); }} />
                  {pbcDriver === 'dft' && (
                    <Select label="PBC functional" value={pbcFunctional}
                      options={[{ value: 'lda,vwn', label: 'lda,vwn' }, { value: 'pbe', label: 'pbe' }, { value: 'b3lyp', label: 'b3lyp' }]}
                      onChange={(e) => { setPbcFunctional(e.target.value); setError(null); }} />
                  )}
                  <Field label="PBC k-point mesh" value={pbcMeshText}
                    onChange={(e) => { setPbcMeshText(e.target.value); setError(null); }} placeholder="2, 1, 1" />
                  <Button disabled={!built.ok || !cellPreview.ok || busy !== null} onClick={() => void runPbcDft()}>
                    Run Gaussian PBC DFT/HF
                  </Button>
                  {selected && selected.kind === 'periodic_pbc_dft' && (
                    <div className="text-body space-y-1">
                      <p>Band gap: {formatHartree(typeof selected.payload.band_gap_hartree === 'number' ? selected.payload.band_gap_hartree : null)} · {formatEv(typeof selected.payload.band_gap_ev === 'number' ? selected.payload.band_gap_ev : null)} · {String(selected.payload.gap_type ?? '—')}</p>
                      <p>Direct gap: {formatHartree(typeof selected.payload.direct_band_gap_hartree === 'number' ? selected.payload.direct_band_gap_hartree : null)} · {formatEv(typeof selected.payload.direct_band_gap_ev === 'number' ? selected.payload.direct_band_gap_ev : null)}</p>
                      <p>Total energy: {formatHartree(typeof selected.payload.total_energy_hartree === 'number' ? selected.payload.total_energy_hartree : null)} · {String(selected.payload.n_electrons ?? '—')} e⁻ · {String(selected.payload.n_kpoints ?? '—')} k-points</p>
                      <p className="text-caption text-muted">Basis: {String(selected.payload.basis_kind ?? '—')} · plane_wave={String(selected.payload.plane_wave)} · finite k-mesh model, not a plane-wave calculation.</p>
                    </div>
                  )}
                </div>
                <div className="rounded border p-3 space-y-2" aria-label="Plane-wave Kohn-Sham DFT builder">
                  <h4 className="font-medium">Plane-wave KS-DFT</h4>
                  <TextArea label="Plane-wave atoms: charge [symbol] fx fy fz" rows={3} value={pwAtomsText}
                    onChange={(e) => { setPwAtomsText(e.target.value); setError(null); }}
                    placeholder="1 H 0 0 0; 1 H 0 0 0.25" />
                  <p className="text-caption text-muted" role="status">
                    {pwAtomsPreview.ok ? `${pwAtomsPreview.atoms.length} plane-wave atom(s) parsed.` : `Atom input issue: ${pwAtomsPreview.error}`}
                  </p>
                  <div className="grid grid-cols-2 gap-2">
                    <Select label="Plane-wave pseudopotential" value={pwModel}
                      options={[{ value: 'gaussian', label: 'gaussian' }, { value: 'empty_core', label: 'empty_core' }]}
                      onChange={(e) => { setPwModel(e.target.value as 'empty_core' | 'gaussian'); setError(null); }} />
                    <Field label="Plane-wave cutoff (Ha)" value={pwCutoff} onChange={(e) => { setPwCutoff(e.target.value); setError(null); }} />
                    <Field label="Plane-wave k-point mesh" value={pwMeshText} onChange={(e) => { setPwMeshText(e.target.value); setError(null); }} />
                    <Field label="Plane-wave electrons" value={pwElectrons} onChange={(e) => { setPwElectrons(e.target.value); setError(null); }} />
                    <Field label="Plane-wave spin (2S)" value={pwSpin} onChange={(e) => { setPwSpin(e.target.value); setError(null); }} />
                    {pwModel === 'gaussian' ? (
                      <>
                        <Field label="Gaussian depth (Ha)" value={pwDepth} onChange={(e) => { setPwDepth(e.target.value); setError(null); }} />
                        <Field label="Gaussian width σ (bohr)" value={pwSigma} onChange={(e) => { setPwSigma(e.target.value); setError(null); }} />
                      </>
                    ) : (
                      <Field label="Empty-core radius (bohr)" value={pwCoreRadius} onChange={(e) => { setPwCoreRadius(e.target.value); setError(null); }} />
                    )}
                  </div>
                  <p className="text-caption text-muted">Local pseudopotential only (no pseudopotential database, no l≥4 nonlocal projectors); neutral cells only support total/free energy.</p>
                  <Button disabled={busy !== null} onClick={() => void runPlaneWaveDft()}>
                    Run plane-wave DFT
                  </Button>
                  {selected && selected.kind === 'plane_wave_dft' && (
                    <div className="text-body space-y-1">
                      <p>Band gap: {formatHartree(typeof selected.payload.band_gap_hartree === 'number' ? selected.payload.band_gap_hartree : null)} · {formatEv(typeof selected.payload.band_gap_ev === 'number' ? selected.payload.band_gap_ev : null)} · {String(selected.payload.gap_type ?? '—')}</p>
                      <p>Direct gap: {formatHartree(typeof selected.payload.direct_band_gap_hartree === 'number' ? selected.payload.direct_band_gap_hartree : null)} · {formatEv(typeof selected.payload.direct_band_gap_ev === 'number' ? selected.payload.direct_band_gap_ev : null)}</p>
                      <p>
                        Total energy: {typeof selected.payload.total_energy_hartree === 'number'
                          ? formatHartree(selected.payload.total_energy_hartree)
                          : `refused (${String(selected.payload.total_energy_refusal ?? 'non-neutral cell or unavailable')})`}
                        {' '}· {String(selected.payload.n_kpoints ?? '—')} k-points
                      </p>
                      <p className="text-caption text-muted">
                        Pseudopotential: {String(((selected.payload.pseudopotential as Record<string, unknown> | undefined)?.model) ?? '—')} ·
                        nonlocal projectors {String(selected.payload.nonlocal_projector_count ?? 0)} ·
                        max plane waves {String(selected.payload.plane_wave_basis_max ?? '—')}
                      </p>
                    </div>
                  )}
                </div>
              </div>
            </div>
          )}
          {tab === 'spectrum' && (
            <div className="space-y-3">
              <h3 className="font-medium flex items-center gap-2"><Activity className="h-4 w-4" /> Active-space QSE spectrum</h3>
              <p className="text-caption text-muted">Exact-determinant QSE emulation (ncas ≤ 4). Multi-root energies with exact CASCI comparison and root errors.</p>
              <Button disabled={!built.ok || busy !== null} onClick={() => runDirect('/api/chemistry/qse', 'qse_offline', { max_operators: 48, n_roots: 4 }, 'QSE spectrum')}>
                Run QSE spectrum
              </Button>
              <Button disabled={!built.ok || busy !== null} variant="secondary" onClick={() => runDirect('/api/chemistry/skqd', 'chemistry_skqd', { shots: 256, time_values: [0.4, 1.0] }, 'SKQD circuit sampling')}>
                Run SKQD sampling
              </Button>
              {selected && selected.kind === 'qse_offline' && (
                <div className="text-body space-y-1">
                  <p>Ground {formatHartree(selected.payload.ground_energy as number)} · gap {formatHartree(selected.payload.gap_hartree as number | null)}</p>
                  <p>Exact energies: {Array.isArray(selected.payload.exact_energies_hartree) ? (selected.payload.exact_energies_hartree as number[]).map((e) => formatDecimal(e, 6)).join(', ') : '—'}</p>
                  <p>Root errors (mHa): {Array.isArray(selected.payload.root_errors_mha) ? (selected.payload.root_errors_mha as number[]).map((e) => formatDecimal(e, 4)).join(', ') : '—'}</p>
                </div>
              )}
              {selected && selected.kind === 'chemistry_skqd' && (
                <div className="text-body space-y-1">
                  <p>SKQD {formatHartree(selected.payload.energy as number)} vs CASCI {formatHartree(selected.payload.energy_exact as number)} · Δ {formatMha(selected.payload.delta_mha as number)}</p>
                  <p>Times: {Array.isArray(selected.payload.time_values) ? (selected.payload.time_values as number[]).join(', ') : '—'} · unique bitstrings {String(selected.payload.unique_sampled_bitstrings ?? '—')} · simulator only</p>
                </div>
              )}
            </div>
          )}
          {tab === 'frontier' && (
            <div className="space-y-3">
              <h3 className="font-medium flex items-center gap-2"><Activity className="h-4 w-4" /> PES, reaction & frontier circuits</h3>
              <p className="text-caption text-muted">Runs governed generic active-space experiments from a two-atom geometry or direct bounded frontier routes; every result keeps its provenance and claimable flag.</p>
              <div className="grid grid-cols-3 gap-2">
                <Field label="PES r min (Å)" value={rMin} onChange={(e) => setRMin(e.target.value)} />
                <Field label="PES r max (Å)" value={rMax} onChange={(e) => setRMax(e.target.value)} />
                <Field label="PES steps" value={pesSteps} onChange={(e) => setPesSteps(e.target.value)} />
              </div>
              <Button disabled={busy !== null} onClick={() => void runPesScan()}>Run PES scan</Button>
              <Field label="Product distance (Å)" value={productDistance} onChange={(e) => setProductDistance(e.target.value)} />
              <Button disabled={busy !== null} variant="secondary" onClick={() => void runReactionEnergy()}>Run reaction energy</Button>
              <div className="rounded-row border border-border bg-surface p-2.5 space-y-2" aria-label="QPE circuit controls">
                <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                  <Field label="QPE n_eval (3–12)" value={qpeNEval} onChange={(e) => { setQpeNEval(e.target.value); setQpePreflight(null); }} />
                  <Field label="QPE target accuracy (mHa, optional)" value={qpeTargetAccuracyMha} onChange={(e) => { setQpeTargetAccuracyMha(e.target.value); setQpePreflight(null); }} placeholder="e.g. 1.6" />
                  <Field label="QPE shots (128–50000)" value={qpeShots} onChange={(e) => { setQpeShots(e.target.value); setQpePreflight(null); }} />
                  <Field label="QPE seed" value={qpeSeed} onChange={(e) => { setQpeSeed(e.target.value); setQpePreflight(null); }} />
                </div>
                {!qpeControls.ok && (
                  <p role="alert" data-testid="qpe-controls-error" className="text-caption text-danger-ink">{qpeControls.error}</p>
                )}
                <div className="flex flex-wrap gap-2">
                  <Button disabled={!built.ok || busy !== null || !qpeControls.ok} variant="secondary" onClick={() => void runQpePreflight()}>
                    Check QPE resolution
                  </Button>
                  <Button disabled={!built.ok || busy !== null || !qpeControls.ok || qpePreflightBlocksRun} variant="secondary" onClick={() => void runQpeCircuit()}>
                    Run QPE circuit
                  </Button>
                  <Button disabled={!built.ok || busy !== null} variant="secondary" onClick={() => runDirect('/api/chemistry/aimd', 'chemistry_aimd', { steps: 2, timestep_fs: 0.25, temperature_k: 300, seed: 7 }, 'AIMD NVE')}>Run AIMD NVE</Button>
                </div>
                {qpePreflightBlocksRun && (
                  <p role="alert" data-testid="qpe-preflight-block" className="rounded-inset border border-warning-edge bg-warning-wash px-2 py-1.5 text-caption text-warning-ink">
                    Preflight refuses n_eval={qpePreflight?.n_eval} for target {qpePreflight?.target_accuracy_mha} mHa.
                    {qpePreflight?.min_n_eval_for_target_accuracy != null ? ` Use n_eval>=${qpePreflight.min_n_eval_for_target_accuracy}.` : ''}
                  </p>
                )}
                {qpePreflight && (
                  <div role="status" data-testid="qpe-preflight" className="rounded-inset border border-info-edge bg-info-wash px-2.5 py-1.5 text-caption text-info-ink space-y-1">
                    <p>
                      Preflight n_eval {qpePreflight.n_eval} · resolution {formatMha(qpePreflight.resolution_mha)}
                      {' · '}accuracy bound {formatMha(qpePreflight.accuracy_bound_mha)}
                      {' · '}min n_eval {qpePreflight.min_n_eval_for_chemical_accuracy ?? '—'}
                      {qpePreflight.target_accuracy_met === true ? ' · target accuracy met' : qpePreflight.target_accuracy_met === false ? ' · target accuracy not met' : ''}
                      {qpePreflight.meets_chemical_accuracy_resolution === true ? ' · chemical-accuracy resolution met' : qpePreflight.meets_chemical_accuracy_resolution === false ? ' · below chemical-accuracy resolution' : ''}
                    </p>
                    {qpePreflight.accuracy_warning && (
                      <p role="alert" data-testid="qpe-preflight-warning">{qpePreflight.accuracy_warning}</p>
                    )}
                    {(() => {
                      const recommended = qpePreflight.min_n_eval_for_target_accuracy
                        ?? qpePreflight.min_n_eval_for_chemical_accuracy;
                      if (recommended == null || recommended <= qpePreflight.n_eval) return null;
                      return (
                        <Button
                          size="compact"
                          variant="secondary"
                          onClick={() => { setQpeNEval(String(recommended)); setQpePreflight(null); }}
                        >
                          Use recommended n_eval={recommended}
                        </Button>
                      );
                    })()}
                  </div>
                )}
              </div>
              {selected && selected.kind === 'pes' && Array.isArray(selected.payload.points) && (
                <div className="text-body space-y-1">
                  {(selected.payload.points as Array<Record<string, unknown>>).map((p, idx) => (
                    <p key={idx}>R {formatDecimal(Number(p.bond_distance), 4)} Å · E {formatHartree(typeof p.energy === 'number' ? p.energy : null)} · Δ {formatMha(typeof p.delta_mha === 'number' ? p.delta_mha : null)}</p>
                  ))}
                  {pesChartPoints(selected.payload.points as Array<Record<string, unknown>>) && (
                    <svg viewBox="0 0 200 100" className="w-full h-24" role="img" aria-label="PES profile">
                      <polyline fill="none" stroke="var(--color-info)" strokeWidth="2" points={pesChartPoints(selected.payload.points as Array<Record<string, unknown>>)} />
                    </svg>
                  )}
                </div>
              )}
              {selected && selected.kind === 'reaction' && (
                <div className="text-body space-y-1">
                  <p>Reaction ΔE {formatHartree(typeof selected.payload.reaction_energy === 'number' ? selected.payload.reaction_energy : null)} · exact {formatHartree(typeof selected.payload.reaction_energy_exact === 'number' ? selected.payload.reaction_energy_exact : null)}</p>
                  <p className="text-caption text-muted">Two-endpoint active-space VQE; classical anchors reported separately.</p>
                </div>
              )}
              {selected && selected.kind === 'chemistry_qpe' && (() => {
                const p = selected.payload;
                const warning = typeof p.accuracy_warning === 'string'
                  ? p.accuracy_warning
                  : typeof p.warning === 'string' ? p.warning : '';
                const meets = typeof p.meets_chemical_accuracy_resolution === 'boolean' ? p.meets_chemical_accuracy_resolution : null;
                return (
                  <div className="text-body space-y-1">
                    <p>QPE {formatHartree(typeof p.energy_estimate_hartree === 'number' ? p.energy_estimate_hartree : null)} vs CASCI {formatHartree(typeof p.casci_anchor_hartree === 'number' ? p.casci_anchor_hartree : null)} · Δ {formatMha(typeof p.delta_mha === 'number' ? p.delta_mha : null)}</p>
                    <p className="text-caption text-muted">phase bits {String(p.phase_bits ?? '—')} · modal {String(p.modal_probability ?? '—')} · simulator only</p>
                    {(typeof p.resolution_mha === 'number' || typeof p.accuracy_bound_mha === 'number' || typeof p.min_n_eval_for_chemical_accuracy === 'number') && (
                      <p className="text-caption text-label-secondary">
                        Resolution {formatMha(typeof p.resolution_mha === 'number' ? p.resolution_mha : null)}
                        {' · '}accuracy bound {formatMha(typeof p.accuracy_bound_mha === 'number' ? p.accuracy_bound_mha : null)}
                        {typeof p.min_n_eval_for_chemical_accuracy === 'number' ? ` · min n_eval ${p.min_n_eval_for_chemical_accuracy}` : ''}
                        {meets === true ? ' · chemical-accuracy resolution met' : meets === false ? ' · below chemical-accuracy resolution' : ''}
                      </p>
                    )}
                    {warning && (
                      <p role="alert" data-testid="qpe-accuracy-warning" className="rounded-inset border border-warning-edge bg-warning-wash px-2 py-1.5 text-caption text-warning-ink">
                        {warning}
                      </p>
                    )}
                  </div>
                );
              })()}
              {selected && selected.kind === 'chemistry_aimd' && (
                <div className="text-body space-y-1">
                  <p>AIMD drift {formatMha(typeof selected.payload.total_energy_drift_mha === 'number' ? selected.payload.total_energy_drift_mha : null)} · final T {String(selected.payload.temperature_final_kelvin ?? '—')} K · steps {String(selected.payload.steps ?? '—')}</p>
                  <p className="text-caption text-muted">Born-Oppenheimer NVE classical nuclei; simulator only.</p>
                </div>
              )}
            </div>
          )}
          {tab === 'export' && (
            <div className="space-y-3">
              <h3 className="font-medium">Standard export & provenance bundle</h3>
              <div className="flex flex-wrap gap-2">
                <Button disabled={!built.ok || busy !== null} onClick={() => runDirect('/api/chemistry/export', 'chemistry_export', { format: 'qcschema' }, 'QCSchema export')}>
                  Export QCSchema projection
                </Button>
                <Button disabled={!built.ok || busy !== null} variant="secondary" onClick={() => runDirect('/api/chemistry/export', 'chemistry_export', { format: 'fcidump' }, 'FCIDUMP export')}>
                  Export FCIDUMP
                </Button>
                <Button disabled={!built.ok || busy !== null} variant="secondary" onClick={() => runDirect('/api/chemistry/vibrational', 'vibrational_analysis', { displacement_angstrom: 0.005 }, 'Vibrational analysis')}>
                  Vibrational analysis
                </Button>
                <Button disabled={!built.ok || busy !== null} variant="secondary" onClick={() => runDirect('/api/chemistry/nmr', 'chemistry_nmr', {}, 'NMR shielding')}>
                  GIAO-RHF NMR shielding
                </Button>
              </div>
              {selected && selected.kind === 'chemistry_export' && (
                <div className="text-body space-y-1">
                  <p>Format: {String(selected.payload.format)} · size {String(selected.payload.size_bytes)} bytes</p>
                  <p className="break-all text-caption">content sha256: {String(selected.payload.content_sha256 ?? '—')}</p>
                  <Button size="compact" variant="secondary" disabled={typeof selected.payload.content !== 'string' || selected.payload.content === ''} onClick={() => downloadChemistryExport(selected.payload)}>
                    Download {String(selected.payload.format ?? 'export')}
                  </Button>
                </div>
              )}
              {selected && selected.kind === 'chemistry_nmr' && (
                <div className="text-body space-y-1">
                  <p>Isotropic shielding (ppm): {Array.isArray(selected.payload.shielding_isotropic_ppm)
                    ? (selected.payload.shielding_isotropic_ppm as number[]).map((x) => formatDecimal(x, 3)).join(', ')
                    : '—'}</p>
                  <p className="text-caption text-muted">GIAO-RHF gas-phase tensors; absolute shielding is not a chemical shift or experimental spectrum.</p>
                </div>
              )}
              <div className="border-t border-border pt-3 space-y-2" aria-label="Publication bundle and detached signature">
                <h4 className="font-medium">Publication bundle (RO-Crate 1.2) &amp; detached signature</h4>
                <p className="text-caption text-muted">
                  Builds a deterministic RO-Crate 1.2 bundle from the latest provenanced computational result and canonical problem;
                  signing requires the operator bearer and produces a detached Ed25519+ML-DSA-65 signed envelope. A tampered
                  bundle must be refused by verification (never shown as verified).
                </p>
                <p className="text-caption text-label-secondary" data-testid="publication-source">
                  {publicationSource
                    ? <>Publication source: {publicationSource.label} ({publicationSource.kind})</>
                    : 'No provenanced computational result yet — exports and projections are not publications.'}
                </p>
                <div className="flex flex-wrap gap-2">
                  <Button disabled={!publicationSource || !built.ok || busy !== null} onClick={() => void buildPublication()}>
                    Build publication bundle
                  </Button>
                  <Button disabled={!publicationBundle || busy !== null} variant="secondary" onClick={() => void verifyPublication()}>
                    Verify publication bundle
                  </Button>
                  <Button disabled={!publicationBundle || busy !== null} variant="secondary" onClick={() => void signPublication()}>
                    Sign publication bundle
                  </Button>
                  <Button disabled={!publicationSigned || busy !== null} variant="secondary" onClick={() => void verifySignedPublication(false)}>
                    Verify signed publication
                  </Button>
                  <Button disabled={!publicationSigned || busy !== null} variant="secondary" onClick={() => void verifySignedPublication(true)}>
                    Verify tampered publication (must fail)
                  </Button>
                  <Button disabled={!publicationBundle} variant="secondary" onClick={() => publicationBundle && downloadPublicationJson('kubona-chemistry-publication.json', publicationBundle)}>
                    Download bundle JSON
                  </Button>
                  <Button disabled={!publicationSigned} variant="secondary" onClick={() => publicationSigned && downloadPublicationJson('kubona-chemistry-publication.signed.json', publicationSigned)}>
                    Download signed bundle
                  </Button>
                </div>
                <Field label="Operator token (signing only; kept in memory)" type="password" value={operatorToken} onChange={(e) => setOperatorToken(e.target.value)} placeholder="operator bearer" />
                {publicationStatus && (
                  <p role="status" className="text-caption break-all" data-testid="publication-status">{publicationStatus}</p>
                )}
                {publicationBundle && (
                  <dl data-testid="publication-summary" className="grid grid-cols-1 sm:grid-cols-2 gap-x-4 gap-y-1 rounded-row border border-border bg-surface p-2.5 text-caption">
                    <div><dt className="text-muted">RO-Crate profile</dt><dd>{publicationProfile ?? 'not declared'}</dd></div>
                    <div><dt className="text-muted">License</dt><dd>{publicationLicense ?? 'not recorded'}</dd></div>
                    <div><dt className="text-muted">Bundle SHA-256</dt><dd className="font-code break-all">{typeof publicationBundle.bundle_sha256 === 'string' ? publicationBundle.bundle_sha256 : 'not recorded'}</dd></div>
                    <div><dt className="text-muted">Signer kid</dt><dd className="font-code break-all">{publicationSignMeta?.kid ?? 'unsigned (operator bearer required)'}</dd></div>
                    <div><dt className="text-muted">Ledger event id</dt><dd>{publicationSignMeta?.ledgerEventId ?? 'not signed'}</dd></div>
                  </dl>
                )}
              </div>
            </div>
          )}
          {tab === 'chem-bio' && (
            <div className="space-y-3">
              <h3 className="font-medium flex items-center gap-2"><Beaker className="h-4 w-4" /> Chem-bio computational lead</h3>
              <TextArea label="Protein PDB/mmCIF" rows={5} value={proteinPdb} onChange={(e) => setProteinPdb(e.target.value)} placeholder="ATOM ..." />
              <Field label="Ligand SMILES" value={ligandSmiles} onChange={(e) => setLigandSmiles(e.target.value)} placeholder="CCO" />
              <div className="grid grid-cols-2 gap-2">
                <Field label="Ligand name (optional)" value={ligandName} onChange={(e) => setLigandName(e.target.value)} />
                <Field label="Cutoff (Å)" value={cutoff} onChange={(e) => setCutoff(e.target.value)} />
              </div>
              <Button disabled={!proteinPdb.trim() || !ligandSmiles.trim() || busy !== null} onClick={runChemBio}>
                Run chem-bio contact & ADMET lead
              </Button>
              {selected && selected.kind === 'chem_bio_lead' && (
                <div className="text-body space-y-1">
                  <p>Contacts: {String(selected.payload.contact_count ?? 0)} ({String(selected.payload.contact_atom_set ?? '')})</p>
                  <p>Binding: {String(selected.payload.binding_claim ?? 'not_assessed')} · computational lead only</p>
                  <p className="text-caption text-muted">Residues: {Array.isArray(selected.payload.contact_residues) ? (selected.payload.contact_residues as string[]).slice(0, 8).join(', ') || 'none' : 'none'}</p>
                </div>
              )}
            </div>
          )}
          {busy && <p className="text-caption text-info" role="status">Running {busy}…</p>}
          {error && <p className="text-caption text-danger flex items-center gap-1" role="alert"><AlertTriangle className="h-3 w-3" /> {error}</p>}
          {notice && <p className="text-caption text-success flex items-center gap-1" role="status"><Check className="h-3 w-3" /> {notice}</p>}
        </div>
      </div>

      {runs.length === 0 ? (
        <div className="rounded-card border border-dashed p-6 text-body text-muted">
          No chemistry result yet. Enter or load a canonical problem, then run a closed chemistry operation. No measured or computed result is pre-filled.
        </div>
      ) : (
        <div className="grid gap-4 lg:grid-cols-2">
          <div className="rounded-card border p-4 space-y-2">
            <h3 className="font-medium">Run history & claim ladder</h3>
            <ul className="text-body space-y-1">
              {runs.map((r) => (
                <li key={r.id}>
                  <button type="button" className={`underline ${selected?.id === r.id ? 'font-semibold' : ''}`} onClick={() => setSelectedRunId(r.id)}>
                    {r.label}: {formatHartree(r.energyHartree)} · Δ {formatMha(r.deltaMha)}
                  </button>
                </li>
              ))}
            </ul>
            {selected && (
              <div className="space-y-2">
                <p className="text-caption text-muted">Evidence class: {selected.evidenceClass}</p>
                <ul className="space-y-1" aria-label="Claim ladder">
                  {ladder.map((step) => (
                    <li key={step.label} className="text-caption flex items-center gap-2">
                      <span className={`inline-block h-2 w-2 rounded-full ${step.status === 'pass' ? 'bg-success' : step.status === 'fail' ? 'bg-danger' : 'bg-muted'}`} />
                      <strong>{step.label}</strong>: {step.detail}
                    </li>
                  ))}
                </ul>
                {selected.provenanceSchema ? (
                  <p className="text-caption break-all">provenance: {selected.provenanceSchema} · hash {selected.deterministicHash ?? 'n/a'}</p>
                ) : (
                  <p className="text-caption text-warning">No provenance marker on this record; not presented as verified.</p>
                )}
              </div>
            )}
          </div>
          <div className="rounded-card border p-4 space-y-2">
            <h3 className="font-medium">Comparison (descriptive only)</h3>
            {comparison ? (
              <div className="text-body space-y-1">
                <p>Energy Δ (latest − previous): {formatHartree(comparison.energyDeltaHartree as number | null)}</p>
                <p>Delta-to-anchor Δ: {formatMha(comparison.deltaMhaDelta as number | null)}</p>
                <p className="text-caption text-muted">{String(comparison.note)}</p>
              </div>
            ) : (
              <p className="text-body text-muted">Run at least two operations to compare; comparison never asserts improvement or advantage.</p>
            )}
            {selected?.kind === 'classical_challenger' && Array.isArray(selected.payload.methods) && (
              <div className="text-caption space-y-1">
                <p className="font-medium">Classical method ladder</p>
                {(selected.payload.methods as Array<Record<string, unknown>>).map((m, idx) => (
                  <p key={idx}>{String(m.method)}: {m.success ? formatHartree(m.energy_hartree as number) : `failed (${String(m.error || 'error')})`}</p>
                ))}
              </div>
            )}
          </div>
        </div>
      )}

      {bloodActive && (
        <div className="pt-2">
          <Suspense fallback={<div className="text-caption text-muted">Loading Blood 3D Volumetric Orbital Bench…</div>}>
            <LazyBloodShaderViewport defaultShader="orbital_density" compact />
          </Suspense>
        </div>
      )}
    </section>
  );
}
