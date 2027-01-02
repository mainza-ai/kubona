'use client';

import React, { useCallback, useEffect, useMemo, useState, lazy, Suspense } from 'react';
import { probeBloodVisualCapability } from '@/lib/blood-capability';

const LazyBloodShaderViewport = lazy(() => import('@/components/common/BloodShaderViewport'));
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { formatDecimal, formatLER } from '@/lib/format-science';
import { newWriteRequestId } from '@/domain/write-settlement';
import { EmptyState } from '@/components/ui/EmptyState';
import { Checkbox, Field, SearchField, Select, TextArea } from '@/components/ui/Forms';
import { QuantileDotplot } from '@/components/data/QuantileDotplot';
import { RobustnessMatrix, type RobustnessCell } from '@/components/data/RobustnessMatrix';
import {
  appendQecNotebook,
  checkHaveWeTried,
  createSessionDiscoveryClaim,
  createSignedSpendMandateWithCustody,
  fetchJob,
  fetchQecNotebook,
  fetchQecProofTools,
  fetchQecRunCard,
  fetchQecRuns,
  fetchSessionDiscoveryClaims,
  ingestQecSpool,
  launchQECHardware,
  lintQecReport,
  prepareQECHardware,
  reverifySessionDiscoveryClaims,
  runExperiment,
  runHardwarePreflight,
  signDiscoveryClaimWithCustody,
  signSessionDiscoveryClaim,
  verifyQecRunProof,
  verifySpendMandate,
  type HardwarePreflightResult,
  type HardwarePrepareResult,
  type HaveWeTriedResult,
  type Job,
  type QecNotebookEntry,
  type QecProofToolsStatus,
  type QecRunRecord,
} from '@/domain/research';

type PlotMode = 'code_space' | 'noise_space';
type StudioSection = 'frontier' | 'preflight' | 'gate7' | 'notebook';

interface ParsedQecJob {
  job: Job;
  result: Record<string, unknown>;
  isMemory: boolean;
  codeName: string;
  n: number | null;
  k: number | null;
  d: number | null;
  dKind: string;
  proofScope: string;
  fom: number | null;
  decomposable: boolean | null;
  catalogKnown: boolean | null;
  catalogMatch: string | null;
  canonicalHash: string | null;
  witnessSha: string | null;
  dratSha: string | null;
  dratProofStatus: string | null;
  dratVerified: boolean | null;
  codetablesStatus: string | null;
  independentChecked: boolean;
  witnessXSupport: number[] | null;
  witnessZSupport: number[] | null;
  logicalGroupSize: number | null;
  ler: number | null;
  ciLow: number | null;
  ciHigh: number | null;
  dCirc: number | null;
  decoder: string | null;
  decoderLatencyUs: number | null;
  totalQubits: number | null;
  noiseName: string | null;
  calibrationSnapshotId: string | null;
  p2q: number | null;
  pMeas: number | null;
  isHeldOut: boolean;
}

const REFERENCE_ANCHORS = [
  { label: 'Surface d=3..7', n: 49, fom: 1.0 },
  { label: 'Bravyi BB(6,6) [[72,12,6]]', n: 72, fom: 6.0 },
  { label: 'Bravyi Gross [[144,12,12]]', n: 144, fom: 12.0 },
];

const QEC_JOB_TYPES = new Set([
  'qec_code_eval',
  'qec_distance',
  'qec_memory_sim',
  'qec_campaign_b',
  'qec_campaign_a',
  'qec_magic_state_search',
  'qec_hardware',
]);

function asObj(raw: unknown): Record<string, unknown> {
  if (raw && typeof raw === 'object' && !Array.isArray(raw)) return raw as Record<string, unknown>;
  if (typeof raw === 'string' && raw.trim()) {
    try {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) return parsed as Record<string, unknown>;
    } catch {
      return {};
    }
  }
  return {};
}

function asNum(v: unknown): number | null {
  return typeof v === 'number' && Number.isFinite(v) ? v : null;
}

function parseQecJob(job: Job): ParsedQecJob {
  const r = asObj(job.result_json);
  const cert = asObj(r.certificate ?? r.distance_certificate);
  const drat = asObj(r.drat_proof_obligation ?? r.drat_certificate);
  const ct = asObj(r.codetables_bound);
  const noise = asObj(r.noise);
  const isMemory = job.job_type === 'qec_memory_sim' || job.job_type === 'qec_campaign_b';
  const n = asNum(r.n);
  const k = asNum(r.k);
  const d = asNum(r.d);
  const fom = asNum(r.fom) ?? asNum(r.best_fom) ?? (n && k && d ? (k * d * d) / n : null);
  const totalQubits = asNum(r.total_qubits) ?? (n != null ? n * 2 : null);

  return {
    job,
    result: r,
    isMemory,
    codeName: String(r.code_name ?? r.best_code_name ?? r.name ?? job.job_type),
    n,
    k,
    d,
    dKind: String(r.d_kind ?? 'upper_bound'),
    proofScope: String(cert.proof_scope ?? (r.d_kind === 'proved' ? 'full_logical_group' : 'upper_bound_only')),
    fom,
    decomposable: typeof r.decomposable === 'boolean' ? r.decomposable : null,
    catalogKnown: typeof r.catalog_known === 'boolean' ? r.catalog_known : null,
    catalogMatch: r.catalog_match ? String(r.catalog_match) : null,
    canonicalHash: r.canonical_hash ? String(r.canonical_hash) : null,
    witnessSha: cert.witness_sha256 ? String(cert.witness_sha256) : null,
    dratSha: drat.proof_sha256 ? String(drat.proof_sha256) : null,
    dratProofStatus: drat.proof_status ? String(drat.proof_status) : null,
    dratVerified: typeof drat.proof_verified === 'boolean' ? drat.proof_verified : null,
    codetablesStatus: ct.status ? String(ct.status) : null,
    independentChecked: (() => {
      if (r.independent_distance_check === true) return true;
      const ind = r.independent_distance;
      if (ind === true || ind === 'proved_agreement') return true;
      if (ind && typeof ind === 'object') {
        const obj = ind as Record<string, unknown>;
        return obj.kind === 'proved' && obj.agrees !== false && obj.matched !== false;
      }
      return false;
    })(),
    witnessXSupport: Array.isArray(cert.witness_x_support) ? (cert.witness_x_support as number[]) : null,
    witnessZSupport: Array.isArray(cert.witness_z_support) ? (cert.witness_z_support as number[]) : null,
    logicalGroupSize: asNum(cert.logical_group_size),
    ler: asNum(r.ler) ?? asNum(r.best_ler),
    ciLow: asNum(r.ci_low),
    ciHigh: asNum(r.ci_high),
    dCirc: asNum(r.d_circ),
    decoder: r.decoder ? String(r.decoder) : null,
    decoderLatencyUs: asNum(r.decoder_latency_us),
    totalQubits,
    noiseName: noise.name ? String(noise.name) : null,
    calibrationSnapshotId: noise.calibration_snapshot_id ? String(noise.calibration_snapshot_id) : null,
    p2q: asNum(noise.p_2q),
    pMeas: asNum(noise.p_meas),
    isHeldOut: Boolean(noise.is_held_out),
  };
}

function statusTone(status: string): 'success' | 'warning' | 'danger' | 'info' | 'neutral' {
  const s = status.toLowerCase();
  if (s === 'completed' || s === 'valid' || s === 'supported' || s === 'claimed' || s === 'verified' || s === 'promising') return 'success';
  if (s === 'failed' || s === 'invalid' || s === 'retracted' || s === 'refuted' || s === 'timeout') return 'danger';
  if (s === 'provisional' || s === 'inconclusive' || s === 'underpowered' || s === 'degraded') return 'warning';
  if (s === 'running' || s === 'queued') return 'info';
  return 'neutral';
}

export function parseParityMatrix(raw: string): number[][] {
  if (!raw.trim()) return [];
  try {
    const v = JSON.parse(raw) as unknown;
    if (!Array.isArray(v)) return [];
    return v.filter((row) => Array.isArray(row)).map((row) => (row as unknown[]).map((x) => (Number(x) ? 1 : 0)));
  } catch {
    return [];
  }
}

export function gf2Rank(matrix: number[][]): number {
  if (matrix.length === 0) return 0;
  const rows = matrix.map((r) => r.slice());
  const cols = Math.max(...rows.map((r) => r.length));
  let rank = 0;
  for (let c = 0; c < cols && rank < rows.length; c += 1) {
    let pivot = -1;
    for (let r = rank; r < rows.length; r += 1) {
      if ((rows[r][c] ?? 0) % 2 === 1) { pivot = r; break; }
    }
    if (pivot < 0) continue;
    [rows[rank], rows[pivot]] = [rows[pivot], rows[rank]];
    for (let r = 0; r < rows.length; r += 1) {
      if (r !== rank && (rows[r][c] ?? 0) % 2 === 1) {
        for (let k = 0; k < cols; k += 1) rows[r][k] = ((rows[r][k] ?? 0) + (rows[rank][k] ?? 0)) % 2;
      }
    }
    rank += 1;
  }
  return rank;
}

export function cssOrthogonal(hx: number[][], hz: number[][]): boolean {
  if (hx.length === 0 || hz.length === 0) return false;
  const n = hx[0]?.length ?? 0;
  if (hz.some((r) => r.length !== n) || hx.some((r) => r.length !== n)) return false;
  for (const a of hx) {
    for (const b of hz) {
      let dot = 0;
      for (let i = 0; i < n; i += 1) dot += (a[i] ?? 0) * (b[i] ?? 0);
      if (dot % 2 !== 0) return false;
    }
  }
  return true;
}

function ParityMatrixEditor({ label, raw, n, onChange }: { label: string; raw: string; n: number; onChange: (next: string) => void }) {
  const rows = parseParityMatrix(raw);
  const cols = Math.max(1, n);
  const normalized = rows.length > 0 ? rows : [Array.from({ length: cols }, () => 0)];
  const emit = (next: number[][]) => onChange(JSON.stringify(next.map((r) => r.slice(0, cols))));
  return (
    <div className="space-y-1" aria-label={`${label} editor`}>
      <div className="text-caption font-semibold text-text">{label} ({normalized.length}×{cols})</div>
      <div className="overflow-x-auto">
        <table className="border-collapse text-caption">
          <tbody>
            {normalized.map((row, r) => (
              <tr key={r}>
                {Array.from({ length: cols }, (_, c) => (
                  <td key={c} className="p-0.5">
                    <Checkbox
                      label={`${label} row ${r + 1} column ${c + 1}`}

                      checked={(row[c] ?? 0) === 1}
                      onChange={(e) => {
                        const next = normalized.map((x) => x.slice());
                        next[r][c] = e.target.checked ? 1 : 0;
                        emit(next);
                      }}
                    />
                  </td>
                ))}
                <td className="pl-1">
                  <Button type="button" aria-label={`Remove ${label} row ${r + 1}`} onClick={() => emit(normalized.filter((_, i) => i !== r))} className="text-danger-ink">×</Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <Button type="button" className="text-caption text-accent-ink" onClick={() => emit([...normalized, Array.from({ length: cols }, () => 0)])}>Add row</Button>
    </div>
  );
}

export function QecDiscoveryStudio({
  sessionId,
  jobs = [],
  onRefresh,
}: {
  sessionId: string | null;
  jobs?: Job[];
  onRefresh?: () => Promise<void>;
}) {
  const [section, setSection] = useState<StudioSection>('frontier');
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
  const [plotMode, setPlotMode] = useState<PlotMode>('code_space');
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [busyPreset, setBusyPreset] = useState<string | null>(null);
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  // Authoritative M1 qec_runs + Gate-7 Discovery Claims + Notebook state
  const [qecRuns, setQecRuns] = useState<QecRunRecord[]>([]);
  const [totalRunsCount, setTotalRunsCount] = useState<number>(0);
  const [runFilterQuery, setRunFilterQuery] = useState('');
  const [exportNotice, setExportNotice] = useState<string | null>(null);
  const [runFilterFamily, setRunFilterFamily] = useState('');
  const [copiedRunId, setCopiedRunId] = useState<string | null>(null);
  const [copiedFullId, setCopiedFullId] = useState<string | null>(null);
  const [discoveryClaims, setDiscoveryClaims] = useState<Array<Record<string, unknown>>>([]);
  const [notebookEntries, setNotebookEntries] = useState<QecNotebookEntry[]>([]);
  const [loadingLedger, setLoadingLedger] = useState(false);

  // Pre-flight have_we_tried state
  const [hwtHash, setHwtHash] = useState('weight5_bb_18_4_3');
  const [hwtSchedule, setHwtSchedule] = useState('interleaved_depth8');
  const [hwtNoise, setHwtNoise] = useState('si1000');
  const [hwtDecoder, setHwtDecoder] = useState('bplsd');
  const [hwtP, setHwtP] = useState('0.003');
  const [hwtRounds, setHwtRounds] = useState('2');
  const [hwtBasis, setHwtBasis] = useState('z');
  const [hwtText, setHwtText] = useState('');
  const [hwtResult, setHwtResult] = useState<HaveWeTriedResult | null>(null);
  const [hwtBusy, setHwtBusy] = useState(false);

  // Governed Heron QEC hardware launch state (IBM-10)
  const [qecHwBackend, setQecHwBackend] = useState('ibm_fez');
  const [qecHwCodeName, setQecHwCodeName] = useState('steane_7_1_3');
  const [qecHwN, setQecHwN] = useState('7');
  const [qecHwK, setQecHwK] = useState('1');
  const [qecHwD, setQecHwD] = useState('3');
  const [qecHwRounds, setQecHwRounds] = useState('2');
  const [qecHwShots, setQecHwShots] = useState('1024');
  const [qecHwBudget, setQecHwBudget] = useState('1.00');
  const [qecHwBusy, setQecHwBusy] = useState(false);
  const [qecHwNote, setQecHwNote] = useState<string | null>(null);
  const [qecHwPreflight, setQecHwPreflight] = useState<HardwarePreflightResult | null>(null);
  const [qecHwPrepared, setQecHwPrepared] = useState<HardwarePrepareResult | null>(null);
  const [qecHwJob, setQecHwJob] = useState<Job | null>(null);

  // Report linter state
  const [reportText, setReportText] = useState(
    'Weight-5 BB [[18,4,3]] achieved LER=0.012 [0.008, 0.018] (99% Wilson CI) under SI1000 p=0.003.',
  );
  const [lintResult, setLintResult] = useState<{
    ok: boolean;
    claims_checked: number;
    violation_count: number;
    violations: Array<{ line: number; reason: string; text: string }>;
    warnings?: string[];
    ignored_numeric_lines?: number;
    parsed_claims?: Array<{
      line: number;
      kind: string;
      field: string;
      value: unknown;
      raw: string;
      run_id: string;
      verified: boolean;
      reason?: string;
    }>;
    suggestions?: Array<{ line: number; text: string; suggested: string }>;
    error?: string;
  } | null>(null);
  const [lintBusy, setLintBusy] = useState(false);
  const [proofVerifyBusy, setProofVerifyBusy] = useState<string | null>(null);
  const [proofVerifyResult, setProofVerifyResult] = useState<Record<string, unknown> | null>(null);
  const [proofTools, setProofTools] = useState<QecProofToolsStatus | null>(null);

  // Gate-7 claim creation & signing state
  const [claimTitle, setClaimTitle] = useState('');
  const [claimSummary, setClaimSummary] = useState('');
  const [claimRunId, setClaimRunId] = useState('');
  const [signClaimId, setSignClaimId] = useState<string | null>(null);
  const [signPubkey, setSignPubkey] = useState('');
  const [signSig, setSignSig] = useState('');
  const [gate7Busy, setGate7Busy] = useState(false);

  // Notebook append + air-gapped spool ingest state
  const [nbType, setNbType] = useState<'decision' | 'observation' | 'question' | 'lesson-candidate'>('observation');
  const [nbAuthor, setNbAuthor] = useState('researcher');
  const [nbBody, setNbBody] = useState('');
  const [nbRunIds, setNbRunIds] = useState('');
  const [nbBusy, setNbBusy] = useState(false);
  const [spoolRunId, setSpoolRunId] = useState('');
  const [spoolPath, setSpoolPath] = useState('');
  const [spoolBusy, setSpoolBusy] = useState(false);

  // PC-5: Custom QEC Experiment Builder state (zero QPU spend, local Stim + HiGHS)
  const [customKind, setCustomKind] = useState<'qec_memory_sim' | 'qec_code_eval'>('qec_memory_sim');
  const [customFamily, setCustomFamily] = useState('rotated_surface');
  const [customDistance, setCustomDistance] = useState('3');
  const [customRounds, setCustomRounds] = useState('3');
  const [customShots, setCustomShots] = useState('1000');
  const [customDecoder, setCustomDecoder] = useState('pymatching');
  const [customNoiseModel, setCustomNoiseModel] = useState('si1000');
  const [customP, setCustomP] = useState('0.003');
  const [customN, setCustomN] = useState('7');
  const [customHxJson, setCustomHxJson] = useState('');
  const [customHzJson, setCustomHzJson] = useState('');
  const [customOpen, setCustomOpen] = useState(false);

  const campaignId = sessionId || 'default-qec-campaign';

  const loadAuthoritative = useCallback(async () => {
    if (!sessionId) {
      setQecRuns([]);
      setNotebookEntries([]);
      setDiscoveryClaims([]);
      setProofTools(null);
      return;
    }
    setLoadingLedger(true);
    try {
      const [runs, notebook, claims, toolsRes] = await Promise.all([
        fetchQecRuns({
          session_id: sessionId,
          code_family: runFilterFamily || undefined,
          q: runFilterQuery.trim() || undefined,
          limit: 100,
        }),
        fetchQecNotebook(campaignId, 100, sessionId),
        fetchSessionDiscoveryClaims(sessionId),
        fetchQecProofTools(sessionId),
      ]);
      setQecRuns(runs);
      if (!runFilterFamily && !runFilterQuery.trim()) {
        setTotalRunsCount(runs.length);
      }
      setNotebookEntries(notebook);
      setDiscoveryClaims(claims);
      setProofTools(toolsRes.ok ? toolsRes.data : null);
    } finally {
      setLoadingLedger(false);
    }
  }, [campaignId, runFilterFamily, runFilterQuery, sessionId]);

  useEffect(() => {
    const timer = setTimeout(() => { void loadAuthoritative(); }, 0);
    return () => clearTimeout(timer);
  }, [loadAuthoritative]);

  const qecJobs = useMemo(
    () => jobs.filter((j) => QEC_JOB_TYPES.has(j.job_type)),
    [jobs],
  );
  const parsed = useMemo(() => qecJobs.map(parseQecJob), [qecJobs]);
  const codeJobs = useMemo(() => parsed.filter((p) => !p.isMemory && p.n != null && p.fom != null), [parsed]);
  const simJobs = useMemo(() => parsed.filter((p) => p.isMemory && p.ler != null), [parsed]);

  const selected = useMemo(
    () => parsed.find((p) => p.job.id === selectedId) ?? parsed[0] ?? null,
    [parsed, selectedId],
  );

  // Real summary KPIs (derived strictly from settled jobs + authoritative qec_runs — BUG-VIS-01 fix)
  const provedRunCount = qecRuns.filter((r) => r.d_proved > 0).length;
  const provedCount = Math.max(
    codeJobs.filter((p) => p.dKind === 'proved' && p.proofScope === 'full_logical_group').length,
    provedRunCount,
  );
  const bestFom = codeJobs.reduce<number | null>(
    (acc, p) => (p.fom != null && (acc == null || p.fom > acc) ? p.fom : acc),
    qecRuns.reduce<number | null>((acc, r) => {
      const f = r.n > 0 && r.k > 0 && r.d_proved > 0 ? (r.k * r.d_proved * r.d_proved) / r.n : null;
      return f != null && (acc == null || f > acc) ? f : acc;
    }, null),
  );
  const bestSim = simJobs.reduce<ParsedQecJob | null>(
    (acc, p) => (p.ler != null && (acc == null || (acc.ler != null && p.ler < acc.ler)) ? p : acc),
    null,
  );
  const bestRunLerRecord = qecRuns.reduce<{ ler: number; shots: number; errors: number } | null>(
    (acc, r) => {
      if (r.shots <= 0) return acc;
      const cur = { ler: r.logical_error_rate, shots: r.shots, errors: r.errors };
      if (acc == null) return cur;
      const curScore = cur.ler > 0 ? cur.ler : 3 / cur.shots;
      const accScore = acc.ler > 0 ? acc.ler : 3 / acc.shots;
      return curScore < accScore ? cur : acc;
    },
    bestSim?.ler != null
      ? {
          ler: bestSim.ler,
          shots: (() => {
            try {
              const r = typeof bestSim.job.result_json === 'string'
                ? (JSON.parse(bestSim.job.result_json) as Record<string, unknown>)
                : ((bestSim.job.result_json ?? {}) as Record<string, unknown>);
              return Number(r.shots ?? 0) || 0;
            } catch {
              return 0;
            }
          })(),
          errors: bestSim.ler === 0 ? 0 : 1,
        }
      : null,
  );
  const bestRunLer = bestRunLerRecord?.ler ?? null;
  const heronJob = simJobs.find((p) => p.calibrationSnapshotId != null) ?? null;

  const runPreset = async (presetKey: string, label: string, specs: Array<Record<string, unknown>>) => {
    if (!sessionId) {
      setErrorMsg('Select or create a campaign session first before dispatching experiments.');
      return;
    }
    setBusyPreset(presetKey);
    setErrorMsg(null);
    setStatusMsg(`Dispatching ${label}…`);
    try {
      for (const spec of specs) {
        const reqId = typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
          ? crypto.randomUUID()
          : `qec-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
        const created = await runExperiment(sessionId, spec, reqId);
        if (!created.ok) {
          throw new Error(created.error || `Experiment dispatch refused for ${String(spec.kind ?? 'qec')}`);
        }
        const jid = created.job?.id;
        if (!jid) {
          throw new Error(`Experiment dispatch returned no job id for ${String(spec.kind ?? 'qec')}`);
        }
        setSelectedId(jid);
        let terminalStatus = '';
        let terminalError = '';
        for (let i = 0; i < 60; i += 1) {
          const cur = await fetchJob(jid, sessionId);
          const st = String(cur?.status ?? '').toLowerCase();
          const isCompleted = st === '3' || st.includes('completed');
          const isFailed = st === '4' || st === '5' || st.includes('failed') || st.includes('cancelled');
          if (isCompleted || isFailed) {
            terminalStatus = isFailed ? 'failed' : 'completed';
            const resObj = (cur?.result_json ?? {}) as Record<string, unknown>;
            const rawCur = cur as unknown as Record<string, unknown> | null;
            terminalError = String(resObj.error ?? rawCur?.error ?? '');
            break;
          }
          await new Promise((r) => setTimeout(r, 500));
        }
        if (terminalStatus.includes('failed')) {
          throw new Error(`${label} failed (${jid.slice(0, 12)}): ${terminalError || 'job returned FAILED'}`);
        }
      }
      if (onRefresh) await onRefresh();
      await loadAuthoritative();
      setStatusMsg(`${label} settled and persisted into qec_runs.`);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyPreset(null);
    }
  };

  const handleCopyReplay = async (runId: string) => {
    const cmd = `kubonad replay ${runId}`;
    try {
      if (typeof navigator !== 'undefined' && navigator.clipboard) {
        await navigator.clipboard.writeText(cmd);
      }
      setCopiedRunId(runId);
      setTimeout(() => setCopiedRunId((cur) => (cur === runId ? null : cur)), 2000);
    } catch {
      setStatusMsg(`Replay command: ${cmd}`);
    }
  };

  const handleHaveWeTried = async () => {
    setHwtBusy(true);
    setErrorMsg(null);
    try {
      const res = await checkHaveWeTried({
        session_id: sessionId || undefined,
        campaign_id: campaignId,
        code_canonical_hash: hwtHash.trim(),
        schedule_id: hwtSchedule.trim(),
        noise_model: hwtNoise.trim(),
        decoder: hwtDecoder.trim(),
        p_physical: Number(hwtP) || 0.003,
        rounds: Number(hwtRounds) || 2,
        basis: hwtBasis,
        text_query: hwtText.trim() || undefined,
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setHwtResult(res.result);
      }
    } finally {
      setHwtBusy(false);
    }
  };

  const handleVerifyQecProof = async (runId: string, bundle: Record<string, unknown>, fallbackRunId?: string) => {
    const targetRun = runId || fallbackRunId || '';
    if (!targetRun) {
      setErrorMsg('Select a recorded qec_run or job before verifying a DRAT proof on the server.');
      return;
    }
    setProofVerifyBusy(targetRun);
    setProofVerifyResult(null);
    setErrorMsg(null);
    try {
      const res = await verifyQecRunProof(targetRun, bundle);
      if (!res.ok) {
        setErrorMsg(`DRAT proof verification refused: ${res.error}`);
        return;
      }
      setProofVerifyResult(res.data as unknown as Record<string, unknown>);
      setStatusMsg(res.data.proof_verified
        ? `DRAT proof verified on server (${res.data.status}) · proof ${String(res.data.proof_sha256 ?? 'not reported').slice(0, 16)} · audit ${res.data.audit_record_id ?? 'not recorded'}`
        : `DRAT proof NOT verified (${res.data.status}) · ${res.data.error || 'solver unavailable or rejected the proof'}`);
    } finally {
      setProofVerifyBusy(null);
    }
  };

  const handleDownloadBenchmarkCard = async (runId: string) => {
    setErrorMsg(null);
    const res = await fetchQecRunCard(runId);
    if (!res.ok) {
      setErrorMsg(`Benchmark card refused: ${res.error}`);
      return;
    }
    const blob = new Blob([JSON.stringify(res.card, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `qec-benchmark-card-${runId.replace(/[^a-zA-Z0-9_.-]+/g, '_')}.json`;
    a.click();
    URL.revokeObjectURL(url);
    setStatusMsg(`Benchmark card ${res.card.card_sha256.slice(0, 16)}… ${res.card.signed ? 'signed Ed25519' : 'UNSIGNED (no reviewer key)'} · policy ${res.card.claim_policy_version} · claimable=${String(res.card.claimable)}`);
  };

  const handleLintReport = async (overrideMarkdown?: string) => {
    setLintBusy(true);
    setErrorMsg(null);
    try {
      const targetText = typeof overrideMarkdown === 'string' ? overrideMarkdown : reportText;
      const res = await lintQecReport(targetText, sessionId || undefined);
      setLintResult(res);
      if (res.error) setErrorMsg(res.error);
    } finally {
      setLintBusy(false);
    }
  };

  const handleLintRun = async (run: QecRunRecord) => {
    const ciPct = Math.round((typeof run.ci_level === 'number' && run.ci_level > 0 && run.ci_level < 1 ? run.ci_level : 0.99) * 100);
    const summaryMd = [
      `# QEC Run ${run.run_id}`,
      `- Family: ${run.code_family || 'css'} [[${run.n}, ${run.k}, ${run.d_proved || '?'}]] (run_id=${run.run_id})`,
      `- Schedule: ${run.schedule_id} | Decoder: ${run.decoder} | Noise: ${run.noise_model} (p=${run.p_physical}, r=${run.rounds}, basis=${run.basis}, run_id=${run.run_id})`,
      run.shots > 0
        ? `- Measured LER: ${run.logical_error_rate.toFixed(6)} (${run.errors}/${run.shots}), ${ciPct}% Wilson CI [${run.ci_low.toFixed(6)}, ${run.ci_high.toFixed(6)}] (run_id=${run.run_id})`
        : `- Distance proof: d_proved=${run.d_proved || '?'} (run_id=${run.run_id})`,
      `- Status: ${run.execution_status} / ${run.measurement_status} / ${run.scientific_outcome}`,
    ].join('\n');
    setReportText(summaryMd);
    setSection('preflight');
    await handleLintReport(summaryMd);
  };

  const handleSpoolIngest = async () => {
    if (!sessionId || !spoolPath.trim()) {
      setErrorMsg('Select a campaign session and provide a spool file path under $KUBONA_STATE_DIR/spools.');
      return;
    }
    setSpoolBusy(true);
    setErrorMsg(null);
    try {
      const res = await ingestQecSpool({
        session_id: sessionId,
        run_id: spoolRunId.trim() || `spool_${Date.now().toString(36)}`,
        spool_path: spoolPath.trim(),
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setStatusMsg(`Ingested air-gapped spool into session ${sessionId.slice(0, 8)}.`);
        setSpoolPath('');
        await loadAuthoritative();
      }
    } finally {
      setSpoolBusy(false);
    }
  };

  const [claimSimJobId, setClaimSimJobId] = useState('');
  const [claimBaselineJobId, setClaimBaselineJobId] = useState('');
  const [claimHeldOutJobId, setClaimHeldOutJobId] = useState('');
  const [claimHeldOutBaselineJobId, setClaimHeldOutBaselineJobId] = useState('');
  const [claimReproJobId, setClaimReproJobId] = useState('');

  const handleCreateDiscoveryClaim = async () => {
    if (!sessionId) {
      setErrorMsg('Select a session first to create a Gate-7 discovery claim.');
      return;
    }
    const evalJob = codeJobs.find((p) => p.job.job_type === 'qec_code_eval' || p.job.job_type === 'qec_distance') ?? codeJobs[0];
    const evalJobId = claimRunId.trim() || evalJob?.job.id || '';
    if (!evalJobId) {
      setErrorMsg('Run or specify a settled qec_code_eval job ID first (server derives all 7 gates from the settled job).');
      return;
    }
    const memSimJob = simJobs.find((p) => p.job.job_type === 'qec_memory_sim');
    const simJobId = claimSimJobId.trim() || memSimJob?.job.id || '';
    setGate7Busy(true);
    setErrorMsg(null);
    try {
      const claimId = `claim-${Date.now().toString(36)}`;
      const res = await createSessionDiscoveryClaim(sessionId, {
        claim_id: claimId,
        kind: 'qec_code',
        code_name: claimTitle.trim() || evalJob?.codeName || 'steane_7_1_3',
        eval_job_id: evalJobId,
        ...(simJobId ? { sim_job_id: simJobId } : {}),
        ...(claimBaselineJobId.trim() ? { baseline_sim_job_id: claimBaselineJobId.trim() } : {}),
        ...(claimHeldOutJobId.trim() ? { held_out_sim_job_id: claimHeldOutJobId.trim() } : {}),
        ...(claimHeldOutBaselineJobId.trim() ? { held_out_baseline_sim_job_id: claimHeldOutBaselineJobId.trim() } : {}),
        ...(claimReproJobId.trim() ? { repro_sim_job_id: claimReproJobId.trim() } : {}),
        ...(claimSummary.trim() ? { summary: claimSummary.trim() } : {}),
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setClaimTitle('');
        setClaimSummary('');
        setStatusMsg(`Discovery claim ${claimId} derived server-side in two-speed Gate-7 workflow.`);
        await loadAuthoritative();
      }
    } finally {
      setGate7Busy(false);
    }
  };

  const handlePromoteVerified = async (claimId: string) => {
    if (!sessionId) return;
    setGate7Busy(true);
    setErrorMsg(null);
    try {
      const res = await signSessionDiscoveryClaim(sessionId, claimId, { status: 'verified' });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setStatusMsg(`Claim ${claimId} promoted to VERIFIED (Gates 0–6 checked).`);
        await loadAuthoritative();
      }
    } finally {
      setGate7Busy(false);
    }
  };

  const handleBrowserKeySignClaim = async (claim: Record<string, unknown>) => {
    if (!sessionId) return;
    const cid = String(claim.claim_id ?? claim.id ?? '');
    const artifactSha = String(claim.artifact_sha256 ?? '');
    const gatesDigest = String(claim.gates_digest ?? '');
    if (!cid || !artifactSha || !gatesDigest) {
      setErrorMsg('Claim is missing artifact_sha256 or gates_digest — cannot sign.');
      return;
    }
    setGate7Busy(true);
    setErrorMsg(null);
    try {
      const {
        operator_pubkey_hex, operator_signature_hex, alg, kid, mldsa_pubkey_hex, dual_signature,
      } = await signDiscoveryClaimWithCustody(cid, artifactSha, gatesDigest);
      const res = await signSessionDiscoveryClaim(sessionId, cid, {
        status: 'claimed',
        operator_pubkey_hex,
        operator_signature_hex,
        ...(alg ? { alg, kid, mldsa_pubkey_hex, dual_signature } : {}),
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setStatusMsg(`Ed25519 browser key signature verified — claim ${cid} promoted to CLAIMED.`);
        await loadAuthoritative();
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setGate7Busy(false);
    }
  };

  const handleSignClaim = async () => {
    if (!sessionId || !signClaimId) return;
    setGate7Busy(true);
    setErrorMsg(null);
    try {
      const res = await signSessionDiscoveryClaim(sessionId, signClaimId, {
        operator_pubkey_hex: signPubkey.trim(),
        operator_signature_hex: signSig.trim(),
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setSignClaimId(null);
        setSignPubkey('');
        setSignSig('');
        setStatusMsg('Ed25519 signature verified — claim promoted to CLAIMED.');
        await loadAuthoritative();
      }
    } finally {
      setGate7Busy(false);
    }
  };

  const handleReverifyClaims = async () => {
    if (!sessionId) return;
    setGate7Busy(true);
    setErrorMsg(null);
    try {
      const res = await reverifySessionDiscoveryClaims(sessionId);
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setStatusMsg(`Re-verified ${res.results.length} discovery claim(s) against ledger artifacts.`);
        await loadAuthoritative();
      }
    } finally {
      setGate7Busy(false);
    }
  };

  const eligibleGate7Options = useMemo(() => {
    const opts: Array<{ value: string; label: string }> = [
      { value: '', label: 'Select settled QEC eval run (or paste below)…' },
    ];
    const seen = new Set<string>();
    for (const p of parsed) {
      if (p.job.job_type !== 'qec_code_eval' && p.job.job_type !== 'qec_distance') continue;
      if (seen.has(p.job.id)) continue;
      seen.add(p.job.id);
      const dims = p.n != null && p.k != null ? ` [[${p.n},${p.k},${p.d ?? '?'}]]` : '';
      opts.push({
        value: p.job.id,
        label: `${p.codeName}${dims} · ${p.job.id.slice(0, 10)} (${p.job.job_type})`,
      });
    }
    for (const r of qecRuns) {
      const stripped = r.run_id.startsWith('qec_') ? r.run_id.slice(4) : r.run_id;
      if (seen.has(stripped) || seen.has(r.run_id)) continue;
      if (r.shots > 0) continue; // distance / code_eval proofs have shots == 0
      seen.add(r.run_id);
      opts.push({
        value: r.run_id,
        label: `${r.code_family || 'css'} [[${r.n},${r.k},${r.d_proved || '?'}]] · ${r.run_id.slice(0, 14)}`,
      });
    }
    return opts;
  }, [parsed, qecRuns]);

  const handleCopyFullId = async (runId: string) => {
    try {
      await navigator.clipboard.writeText(runId);
      setCopiedFullId(runId);
      setTimeout(() => setCopiedFullId((prev) => (prev === runId ? null : prev)), 2000);
    } catch {
      setStatusMsg(`Full run_id: ${runId}`);
    }
  };

  const handleUseInGate7 = (run: QecRunRecord) => {
    setClaimRunId(run.run_id);
    if (!claimTitle.trim()) {
      setClaimTitle(`${run.code_family || 'css'}_${run.n}_${run.k}_${run.d_proved > 0 ? run.d_proved : 'unproved'}`);
    }
    setSection('gate7');
    setStatusMsg(`Selected ${run.run_id} as Gate-7 evidence run.`);
  };

  const handleAppendNotebook = async () => {
    if (!nbBody.trim()) {
      setErrorMsg('Enter notebook entry text before appending.');
      return;
    }
    setNbBusy(true);
    setErrorMsg(null);
    try {
      const runIds = nbRunIds
        .split(/[,\s]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await appendQecNotebook({
        campaign_id: campaignId,
        session_id: sessionId || undefined,
        entry_type: nbType,
        author: nbAuthor.trim() || 'researcher',
        body: nbBody.trim(),
        evidence_run_ids: runIds,
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setNbBody('');
        setNbRunIds('');
        setStatusMsg('Appended immutable entry to campaign notebook.');
        await loadAuthoritative();
      }
    } finally {
      setNbBusy(false);
    }
  };

  // SVG plot geometry
  const W = 540;
  const H = 200;
  const PAD_L = 48;
  const PAD_R = 18;
  const PAD_T = 16;
  const PAD_B = 30;
  const plotW = W - PAD_L - PAD_R;
  const plotH = H - PAD_T - PAD_B;

  const maxN = Math.max(160, ...codeJobs.map((p) => p.n ?? 0));
  const maxFom = Math.max(14, ...codeJobs.map((p) => p.fom ?? 0));
  const xCode = (n: number) => PAD_L + (Math.min(n, maxN) / maxN) * plotW;
  const yFom = (f: number) => PAD_T + plotH - (Math.min(f, maxFom) / maxFom) * plotH;

  const maxLer = Math.max(0.05, ...simJobs.map((p) => p.ciHigh ?? p.ler ?? 0.01)) * 1.15;
  const xSim = (idx: number, total: number) =>
    PAD_L + ((idx + 0.5) / Math.max(1, total)) * plotW;
  const yLer = (v: number) => PAD_T + plotH - (Math.min(Math.max(0, v), maxLer) / maxLer) * plotH;

  return (
    <div className="space-y-4 pb-12" data-testid="qec-discovery-studio">
      {/* Live Telemetry KPI Strip */}
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-2">
        <div className="rounded-row border border-border bg-card p-3">
          <div className="text-caption text-muted">Authoritative qec_runs</div>
          <div className="text-title font-code font-semibold text-text mt-0.5">
            {totalRunsCount || qecRuns.length} <span className="text-caption font-normal text-muted">· {provedCount} proved</span>
          </div>
        </div>
        <div className="rounded-row border border-border bg-card p-3">
          <div className="text-caption text-muted">Best Frontier FOM (k·d²/n)</div>
          <div className="text-title font-code font-semibold text-text mt-0.5">
            {bestFom != null ? bestFom.toFixed(2) : '—'}
          </div>
        </div>
        <div className="rounded-row border border-border bg-card p-3">
          <div className="text-caption text-muted">Lowest Measured LER</div>
          <div
            className="text-title font-code font-semibold text-text mt-0.5"
            title={
              bestRunLerRecord && bestRunLerRecord.ler === 0 && bestRunLerRecord.shots > 0
                ? `0/${bestRunLerRecord.shots} logical errors (95% Rule-of-Three upper bound)`
                : undefined
            }
          >
            {bestRunLerRecord == null
              ? '—'
              : bestRunLerRecord.ler === 0 && bestRunLerRecord.shots > 0
                ? `< ${(3 / bestRunLerRecord.shots).toExponential(1)}`
                : bestRunLer != null
                  ? bestRunLer.toFixed(4)
                  : '—'}
            {bestSim?.dCirc != null && <span className="text-caption font-normal text-muted"> · d_circ {bestSim.dCirc}</span>}
          </div>
        </div>
        <div className="rounded-row border border-border bg-card p-3">
          <div className="text-caption text-muted">Gate-7 Claims · Held-Out Cal</div>
          <div className="text-label font-code font-semibold text-text mt-0.5 truncate">
            {discoveryClaims.length} claim{discoveryClaims.length === 1 ? '' : 's'} · {heronJob?.calibrationSnapshotId ?? 'no live calibration snapshot'}
          </div>
          <div className="text-caption font-code text-muted">
            Zero QPU spend · local Stim + HiGHS
          </div>
        </div>
      </div>

      {/* One-Click Frontier Benchmark Rail */}
      <div className="rounded-row border border-border bg-card p-3 space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="text-label font-semibold text-text">Frontier QEC Discovery Rail (Q1–Q5)</div>
            <p className="text-caption text-muted">
              Dispatch zero-QPU full-group HiGHS MILP + DRAT proofs, Campaign B schedule ranking, Campaign A OpenEvolve, or Magic-State search.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge tone="info">Full-Group MILP · DRAT · BPLSD</Badge>
            <Button
              size="compact"
              variant={customOpen ? 'primary' : 'secondary'}
              disabled={!sessionId}
              onClick={() => setCustomOpen((prev) => !prev)}
            >
              {customOpen ? 'Hide Custom Builder' : 'Custom QEC Builder'}
            </Button>
            <Button size="compact" variant="ghost" onClick={() => void loadAuthoritative()} disabled={loadingLedger}>
              {loadingLedger ? 'Syncing…' : 'Refresh'}
            </Button>
          </div>
        </div>
        {customOpen && (
          <div className="rounded-row border border-border bg-surface p-3 space-y-2.5" data-testid="custom-qec-builder">
            <div className="text-caption font-semibold text-text">Custom QEC Experiment Builder (Local Stim / HiGHS MILP · $0.00)</div>
            <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 text-caption">
              <Select
                label="Experiment"
                value={customKind}
                onChange={(e) => setCustomKind(e.target.value as 'qec_memory_sim' | 'qec_code_eval')}
                options={[
                  { value: 'qec_memory_sim', label: 'Circuit Memory Sim' },
                  { value: 'qec_code_eval', label: 'Code Distance Proof' },
                ]}
              />
              <Select
                label="Family"
                value={customFamily}
                onChange={(e) => setCustomFamily(e.target.value)}
                options={[
                  { value: 'rotated_surface', label: 'Rotated Surface' },
                  { value: 'bb', label: 'Bivariate Bicycle (BB)' },
                  { value: 'color_code_666', label: 'Color 6.6.6' },
                  { value: 'custom_css', label: 'Custom CSS (Hx/Hz)' },
                ]}
              />
              <Field label="Distance" type="number" min={3} max={15} step={2} value={customDistance} onChange={(e) => setCustomDistance(e.target.value)} />
              <Field label="Physical error (p)" type="number" step="0.001" value={customP} onChange={(e) => setCustomP(e.target.value)} />
              {customKind === 'qec_memory_sim' && (
                <>
                  <Field label="Rounds" type="number" min={1} max={12} value={customRounds} onChange={(e) => setCustomRounds(e.target.value)} />
                  <Field label="Shots" type="number" min={100} max={50000} value={customShots} onChange={(e) => setCustomShots(e.target.value)} />
                  <Select
                    label="Decoder"
                    value={customDecoder}
                    onChange={(e) => setCustomDecoder(e.target.value)}
                    options={[
                      { value: 'pymatching', label: 'PyMatching (MWPM)' },
                      { value: 'bplsd', label: 'BP+LSD' },
                      { value: 'bposd', label: 'BP+OSD' },
                      { value: 'auto', label: 'Auto' },
                    ]}
                  />
                  <Select
                    label="Noise model"
                    value={customNoiseModel}
                    onChange={(e) => setCustomNoiseModel(e.target.value)}
                    options={[
                      { value: 'si1000', label: 'SI1000' },
                      { value: 'uniform_depolarizing', label: 'Uniform Depolarizing' },
                      { value: 'heron_calibration', label: 'Heron Calibration' },
                      { value: 'biased', label: 'Biased Noise' },
                    ]}
                  />
                </>
              )}
            </div>
            {customFamily === 'custom_css' && (
              <div className="space-y-2">
                <Field label="Block length n" type="number" min={3} max={31} value={customN} onChange={(e) => setCustomN(e.target.value)} />
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <ParityMatrixEditor label="Hx" raw={customHxJson} n={Number(customN) || 7} onChange={setCustomHxJson} />
                  <ParityMatrixEditor label="Hz" raw={customHzJson} n={Number(customN) || 7} onChange={setCustomHzJson} />
                </div>
                {(() => {
                  const hx = parseParityMatrix(customHxJson);
                  const hz = parseParityMatrix(customHzJson);
                  const n = Number(customN) || 7;
                  const k = n - gf2Rank(hx) - gf2Rank(hz);
                  const orthogonal = cssOrthogonal(hx, hz);
                  return (
                    <p role="status" className={`text-caption font-code ${orthogonal ? 'text-success-ink' : 'text-danger-ink'}`}>
                      {orthogonal ? 'Hx·Hzᵀ = 0 over GF(2)' : 'Hx·Hzᵀ ≠ 0 (not a CSS code)'} · [[{n},{k}]] estimate
                    </p>
                  );
                })()}
              </div>
            )}
            <Button
              size="compact"
              variant="primary"
              pending={busyPreset === 'custom_qec'}
              disabled={busyPreset !== null || !sessionId}
              onClick={() => {
                const spec: Record<string, unknown> = {
                  kind: customKind,
                  family: customFamily,
                  distance: Number(customDistance) || 3,
                };
                if (customFamily === 'bb') {
                  spec.ell = 6;
                  spec.m = 6;
                  spec.a_terms = [[3, 0], [0, 1], [0, 2]];
                  spec.b_terms = [[0, 3], [1, 0], [2, 0]];
                  spec.code_name = 'bravyi2024_bb_72_12_6';
                }
                if (customFamily === 'custom_css') {
                  const hx = parseParityMatrix(customHxJson);
                  const hz = parseParityMatrix(customHzJson);
                  const n = Number(customN) || hx[0]?.length || 0;
                  if (hx.length === 0 || hz.length === 0 || hx.some((r) => r.length !== n) || hz.some((r) => r.length !== n)) {
                    setErrorMsg(`Hx and Hz must both be ${n}-column binary matrices.`);
                    return;
                  }
                  if (!cssOrthogonal(hx, hz)) {
                    setErrorMsg('Hx·Hzᵀ ≠ 0 over GF(2): this is not a CSS code, so the experiment was not dispatched.');
                    return;
                  }
                  const k = n - gf2Rank(hx) - gf2Rank(hz);
                  if (k <= 0) {
                    setErrorMsg(`Hx/Hz give k=${k}: the matrix pair does not encode a logical qubit.`);
                    return;
                  }
                  spec.hx = hx;
                  spec.hz = hz;
                  spec.n = n;
                  spec.k = k;
                }
                if (customKind === 'qec_memory_sim') {
                  spec.rounds = Number(customRounds) || 3;
                  spec.shots = Number(customShots) || 1000;
                  spec.decoder = customDecoder;
                  spec.noise_model = customNoiseModel;
                  spec.physical_error_rate = Number(customP) || 0.003;
                } else {
                  spec.prove_distance = true;
                  spec.independent_crosscheck = true;
                }
                void runPreset('custom_qec', `Custom ${customFamily} (${customKind})`, [spec]);
              }}
            >
              Run Custom QEC Experiment
            </Button>
          </div>
        )}
        <div className="flex flex-wrap gap-1.5">
          <Button
            size="compact"
            variant="primary"
            pending={busyPreset === 'steane_drat'}
            disabled={busyPreset !== null || !sessionId}
            onClick={() =>
              void runPreset('steane_drat', 'Steane [[7,1,3]] + Indep GF(2) + DRAT', [
                {
                  kind: 'qec_code_eval',
                  code_name: 'steane_7_1_3',
                  hx: [[1, 0, 1, 0, 1, 0, 1], [0, 1, 1, 0, 0, 1, 1], [0, 0, 0, 1, 1, 1, 1]],
                  hz: [[1, 0, 1, 0, 1, 0, 1], [0, 1, 1, 0, 0, 1, 1], [0, 0, 0, 1, 1, 1, 1]],
                  prove_distance: true,
                  independent_crosscheck: true,
                  export_drat: true,
                  time_limit_s: 15,
                },
              ])
            }
          >
            Steane [[7,1,3]] + Indep GF(2) + DRAT
          </Button>
          <Button
            size="compact"
            variant="secondary"
            pending={busyPreset === 'camp_b'}
            disabled={busyPreset !== null || !sessionId}
            onClick={() =>
              void runPreset('camp_b', 'Weight-5 BB [[18,4,3]] Campaign B', [
                {
                  kind: 'qec_campaign_b',
                  family: 'weight5_bb',
                  decoder: 'bplsd',
                  noise_model: 'si1000',
                  p_physical: 0.003,
                  rounds: 2,
                  shots: 256,
                  n_schedules: 3,
                },
              ])
            }
          >
            Weight-5 BB Campaign B
          </Button>
          <Button
            size="compact"
            variant="secondary"
            pending={busyPreset === 'camp_a'}
            disabled={busyPreset !== null || !sessionId}
            onClick={() =>
              void runPreset('camp_a', 'Campaign A OpenEvolve (2-gen)', [
                {
                  kind: 'qec_campaign_a',
                  ell: 3,
                  m: 3,
                  generations: 2,
                  population: 4,
                  max_weight: 5,
                  seed: 42,
                },
              ])
            }
          >
            Campaign A OpenEvolve (2-gen)
          </Button>
          <Button
            size="compact"
            variant="secondary"
            pending={busyPreset === 'magic'}
            disabled={busyPreset !== null || !sessionId}
            onClick={() =>
              void runPreset('magic', 'Magic-State [[15,1,3]]', [
                {
                  kind: 'qec_magic_state_search',
                  code_name: 'reed_muller_15_1_3',
                  p_physical: 0.001,
                  rounds: 2,
                },
              ])
            }
          >
            Magic-State [[15,1,3]]
          </Button>
          <Button
            size="compact"
            variant="secondary"
            pending={busyPreset === 'surface_si1000_d3'}
            disabled={busyPreset !== null || !sessionId}
            onClick={() =>
              void runPreset('surface_si1000_d3', 'SI1000 Surface d=3 (zero QPU)', [
                {
                  kind: 'qec_memory_sim',
                  family: 'rotated_surface',
                  distance: 3,
                  rounds: 2,
                  shots: 2000,
                  decoder: 'pymatching',
                  noise_model: 'si1000',
                  p_physical: 0.003,
                  seed: 7,
                },
              ])
            }
          >
            SI1000 Surface d=3 (zero QPU)
          </Button>
          <Button
            size="compact"
            variant="secondary"
            pending={busyPreset === 'heron_d3'}
            disabled={busyPreset !== null || !sessionId || !heronJob?.calibrationSnapshotId}
            title={
              !heronJob?.calibrationSnapshotId
                ? 'Requires a live Heron calibration snapshot recorded in the ledger.'
                : undefined
            }
            onClick={() =>
              void runPreset('heron_d3', 'Heron-r2 (latest ledger snapshot) Surface d=3', [
                {
                  kind: 'qec_memory_sim',
                  family: 'rotated_surface',
                  distance: 3,
                  rounds: 2,
                  shots: 2000,
                  decoder: 'pymatching',
                  noise_model: 'heron_calibration',
                  ...(heronJob?.calibrationSnapshotId ? { calibration_snapshot_id: heronJob.calibrationSnapshotId } : {}),
                  seed: 7,
                },
              ])
            }
          >
            Heron-r2 Surface d=3 (zero QPU)
          </Button>
        </div>
        {!sessionId && (
          <p className="text-caption text-warning-ink">
            Select or create a campaign session to enable preset dispatch. Historical ledger tables remain readable below.
          </p>
        )}
        {statusMsg && <p role="status" className="text-caption font-code text-muted">{statusMsg}</p>}
        {errorMsg && <p role="alert" className="text-caption font-code text-danger-ink">{errorMsg}</p>}
      </div>

      {/* Studio Sub-Navigation (Accessible Tablist) */}
      <div role="tablist" aria-label="QEC Discovery Studio Sections" className="flex flex-wrap gap-1 border-b border-border pb-1">
        {([
          ['frontier', `Frontier & qec_runs (${qecRuns.length})`],
          ['preflight', 'Pre-Flight & Report Linter'],
          ['gate7', `Two-Speed Gate-7 (${discoveryClaims.length})`],
          ['notebook', `Campaign Notebook (${notebookEntries.length})`],
        ] as const).map(([id, label]) => (
          <Button
            key={id}
            role="tab"
            id={`qec-studio-tab-${id}`}
            aria-selected={section === id}
            size="compact"
            variant="ghost"
            className={section === id ? 'border-b-2 border-info-ink rounded-none text-text' : 'border-b-2 border-transparent rounded-none text-muted'}
            onClick={() => setSection(id)}
          >
            {label}
          </Button>
        ))}
      </div>

      {/* TAB 1: FRONTIER PLOT, AUTHORITATIVE QEC_RUNS LEDGER & SESSION CERTIFICATE INSPECTOR */}
      {section === 'frontier' && (
        <div role="tabpanel" aria-labelledby="qec-studio-tab-frontier" className="space-y-4">
          {/* Interactive SVG Frontier Plot */}
          <div className="rounded-row border border-border bg-card p-3 space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="text-label font-semibold text-text">QEC Discovery Frontier Plot</div>
              <div role="tablist" aria-label="QEC Frontier Plot Views" className="flex gap-1 overflow-x-auto">
                <Button
                  role="tab"
                  id="qec-plot-tab-code"
                  aria-selected={plotMode === 'code_space'}
                  size="compact"
                  variant="ghost"
                  className={plotMode === 'code_space' ? 'border-b-2 border-info-ink rounded-none text-text' : 'border-b-2 border-transparent rounded-none text-muted'}
                  onClick={() => setPlotMode('code_space')}
                >
                  Code Space (FOM vs n)
                </Button>
                <Button
                  role="tab"
                  id="qec-plot-tab-noise"
                  aria-selected={plotMode === 'noise_space'}
                  size="compact"
                  variant="ghost"
                  className={plotMode === 'noise_space' ? 'border-b-2 border-info-ink rounded-none text-text' : 'border-b-2 border-transparent rounded-none text-muted'}
                  onClick={() => setPlotMode('noise_space')}
                >
                  Noise Space (LER ± CI)
                </Button>
              </div>
            </div>

            <div
              role="tabpanel"
              aria-labelledby={plotMode === 'code_space' ? 'qec-plot-tab-code' : 'qec-plot-tab-noise'}
              className="w-full overflow-x-auto"
            >
              <svg
                viewBox={`0 0 ${W} ${H}`}
                className="w-full max-w-[640px] h-auto"
                role="img"
                aria-label={plotMode === 'code_space' ? 'QEC Code Space Frontier Plot: FOM versus physical qubits n' : 'QEC Noise Space Plot: Logical Error Rate with Wilson CI error bars'}
              >
                <line x1={PAD_L} y1={PAD_T} x2={PAD_L} y2={PAD_T + plotH} stroke="var(--color-border)" strokeWidth="1" />
                <line x1={PAD_L} y1={PAD_T + plotH} x2={PAD_L + plotW} y2={PAD_T + plotH} stroke="var(--color-border)" strokeWidth="1" />

                {plotMode === 'code_space' ? (
                  <>
                    {[0, 0.5, 1].map((frac) => {
                      const yVal = frac * maxFom;
                      const yPos = yFom(yVal);
                      return (
                        <g key={frac}>
                          <line x1={PAD_L} y1={yPos} x2={PAD_L + plotW} y2={yPos} stroke="var(--color-border)" strokeDasharray="2 3" strokeOpacity="0.6" />
                          <text x={PAD_L - 6} y={yPos + 3} textAnchor="end" fontSize="9" fill="var(--color-muted)">
                            {yVal.toFixed(0)}
                          </text>
                        </g>
                      );
                    })}
                    <text x={PAD_L + plotW / 2} y={H - 6} textAnchor="middle" fontSize="10" fill="var(--color-muted)">
                      Physical Data Qubits (n) · Bravyi 2024 anchors (dashed)
                    </text>

                    {REFERENCE_ANCHORS.map((ref) => {
                      const cx = xCode(ref.n);
                      const cy = yFom(ref.fom);
                      const nearRight = cx > PAD_L + plotW * 0.72;
                      return (
                        <g key={ref.label}>
                          <circle cx={cx} cy={cy} r="4" fill="none" stroke="var(--color-muted)" strokeWidth="1.2" strokeDasharray="2 1" />
                          <text
                            x={nearRight ? cx - 6 : cx + 6}
                            y={cy + 3}
                            textAnchor={nearRight ? 'end' : 'start'}
                            fontSize="8"
                            fill="var(--color-muted)"
                          >
                            {ref.label}
                          </text>
                        </g>
                      );
                    })}

                    {(() => {
                      // Deduplicate identical (n,k,d) points across both QEC jobs AND settled qec_runs (BUG-VIS-01 fix)
                      type CodePlotPoint = { id: string; n: number; k: number; d: number | null; fom: number; isProved: boolean; selectableJobId?: string };
                      const byDims = new Map<string, CodePlotPoint>();
                      for (const p of codeJobs) {
                        if (p.n == null || p.fom == null) continue;
                        const key = `${p.n}:${p.k ?? '?'}:${p.d ?? '?'}`;
                        const isProved = p.dKind === 'proved' && p.proofScope === 'full_logical_group';
                        const existing = byDims.get(key);
                        if (!existing || (isProved && !existing.isProved) || p.fom > existing.fom) {
                          byDims.set(key, { id: p.job.id, n: p.n, k: p.k ?? 0, d: p.d, fom: p.fom, isProved, selectableJobId: p.job.id });
                        }
                      }
                      for (const r of qecRuns) {
                        const dVal = r.d_proved > 0 ? r.d_proved : ((r as QecRunRecord & { d_circ?: number }).d_circ ?? 0);
                        if (r.n <= 0 || r.k <= 0 || dVal <= 0) continue;
                        const fom = (r.k * dVal * dVal) / r.n;
                        const key = `${r.n}:${r.k}:${dVal}`;
                        const isProved = r.d_proved > 0;
                        const existing = byDims.get(key);
                        if (!existing || (isProved && !existing.isProved) || fom > existing.fom) {
                          byDims.set(key, { id: `run-${r.run_id}`, n: r.n, k: r.k, d: dVal, fom, isProved });
                        }
                      }
                      const uniqueCodes = [...byDims.values()].sort((a, b) => a.n - b.n);
                      const placed: Array<{ x: number; y: number }> = [];
                      return uniqueCodes.map((p) => {
                        const cx = xCode(p.n);
                        const cy = yFom(p.fom);
                        const isSel = Boolean(p.selectableJobId && selected?.job.id === p.selectableJobId);
                        let labelY = cy - 10;
                        let guard = 0;
                        while (guard < 6 && placed.some((prev) => Math.abs(prev.x - cx) < 68 && Math.abs(prev.y - labelY) < 13)) {
                          labelY = labelY > PAD_T + 22 ? labelY - 13 : labelY + 22;
                          guard += 1;
                        }
                        placed.push({ x: cx, y: labelY });
                        const anchor = cx > PAD_L + plotW * 0.8 ? 'end' : cx < PAD_L + plotW * 0.14 ? 'start' : 'middle';
                        const fomTag = p.fom >= 2.0 ? ` · ${formatDecimal(p.fom, 2)}` : '';
                        return (
                          <g
                            key={p.id}
                            className={p.selectableJobId ? 'cursor-pointer' : undefined}
                            onClick={() => { if (p.selectableJobId) setSelectedId(p.selectableJobId); }}
                          >
                            <circle
                              cx={cx}
                              cy={cy}
                              r={isSel ? 6.5 : 5}
                              fill={p.isProved ? 'var(--color-success-ink)' : 'none'}
                              stroke={p.isProved ? 'var(--color-success-ink)' : 'var(--color-warning-ink)'}
                              strokeWidth={isSel ? 2.5 : 1.8}
                            />
                            <text x={cx} y={labelY} textAnchor={anchor} fontSize="9" fill="var(--color-text)">
                              [[{p.n},{p.k},{p.d ?? '?'}]]{fomTag}
                            </text>
                          </g>
                        );
                      });
                    })()}
                  </>
                ) : (
                  <>
                    {[0, 0.5, 1].map((frac) => {
                      const yVal = frac * maxLer;
                      const yPos = yLer(yVal);
                      return (
                        <g key={frac}>
                          <line x1={PAD_L} y1={yPos} x2={PAD_L + plotW} y2={yPos} stroke="var(--color-border)" strokeDasharray="2 3" strokeOpacity="0.6" />
                          <text x={PAD_L - 6} y={yPos + 3} textAnchor="end" fontSize="9" fill="var(--color-muted)">
                            {yVal.toFixed(3)}
                          </text>
                        </g>
                      );
                    })}
                    <text x={PAD_L + plotW / 2} y={H - 6} textAnchor="middle" fontSize="10" fill="var(--color-muted)">
                      Settled Circuit-Level Simulations (LER with Wilson CI)
                    </text>

                    {(() => {
                      // Merge simJobs + measured qecRuns into Noise Space plot (BUG-VIS-01 fix)
                      const noisePts: Array<{ id: string; label: string; ler: number; ciLo: number; ciHi: number; isHeldOut: boolean; selectableJobId?: string }> =
                        simJobs.map((p) => ({
                          id: p.job.id,
                          label: p.codeName.slice(0, 14),
                          ler: p.ler ?? 0,
                          ciLo: p.ciLow ?? p.ler ?? 0,
                          ciHi: p.ciHigh ?? p.ler ?? 0,
                          isHeldOut: p.isHeldOut,
                          selectableJobId: p.job.id,
                        }));
                      if (noisePts.length === 0) {
                        for (const r of qecRuns) {
                          if (r.shots <= 0 || !Number.isFinite(r.logical_error_rate)) continue;
                          noisePts.push({
                            id: `run-${r.run_id}`,
                            label: `${r.code_family || 'qec'} d=${r.d_proved || '?'}`.slice(0, 14),
                            ler: r.logical_error_rate,
                            ciLo: r.ci_low ?? r.logical_error_rate,
                            ciHi: r.ci_high ?? r.logical_error_rate,
                            isHeldOut: false,
                          });
                        }
                      }
                      return noisePts.map((p, idx) => {
                        const cx = xSim(idx, noisePts.length);
                        const cy = yLer(p.ler);
                        const yLo = yLer(p.ciLo);
                        const yHi = yLer(p.ciHi);
                        const color = p.isHeldOut ? 'var(--color-info-ink)' : 'var(--color-success-ink)';
                        const isSel = Boolean(p.selectableJobId && selected?.job.id === p.selectableJobId);
                        return (
                          <g
                            key={p.id}
                            className={p.selectableJobId ? 'cursor-pointer' : undefined}
                            onClick={() => { if (p.selectableJobId) setSelectedId(p.selectableJobId); }}
                          >
                            <line x1={cx} y1={yLo} x2={cx} y2={yHi} stroke={color} strokeWidth="2" />
                            <line x1={cx - 4} y1={yLo} x2={cx + 4} y2={yLo} stroke={color} strokeWidth="1.5" />
                            <line x1={cx - 4} y1={yHi} x2={cx + 4} y2={yHi} stroke={color} strokeWidth="1.5" />
                            <circle cx={cx} cy={cy} r={isSel ? 5.5 : 4} fill={color} />
                            <text x={cx} y={PAD_T + plotH + 12} textAnchor="middle" fontSize="8" fill="var(--color-text)">
                              {p.label}
                            </text>
                          </g>
                        );
                      });
                    })()}
                  </>
                )}
              </svg>
              {plotMode === 'noise_space' && (() => {
                // Compute real multi-distance error suppression factor Λ = LER(d_low) / LER(d_high)
                // across runs sharing the same code_family and physical error rate p.
                const byFamP = new Map<string, QecRunRecord[]>();
                for (const r of qecRuns) {
                  if (r.shots <= 0 || !Number.isFinite(r.p_physical)) continue;
                  const key = `${r.code_family || 'css'}@${r.p_physical}`;
                  const list = byFamP.get(key) ?? [];
                  list.push(r);
                  byFamP.set(key, list);
                }
                const comparisons: string[] = [];
                for (const [key, list] of byFamP.entries()) {
                  const byDist = new Map<number, QecRunRecord>();
                  for (const r of list) {
                    const dVal = r.d_proved > 0 ? r.d_proved : ((r as QecRunRecord & { d_circ?: number }).d_circ ?? 0);
                    if (dVal > 0 && !byDist.has(dVal)) byDist.set(dVal, r);
                  }
                  const dists = [...byDist.keys()].sort((a, b) => a - b);
                  if (dists.length >= 2) {
                    const lo = byDist.get(dists[0])!;
                    const hi = byDist.get(dists[dists.length - 1])!;
                    const lambda = hi.logical_error_rate > 0
                      ? `${formatDecimal(lo.logical_error_rate / hi.logical_error_rate, 2)}×`
                      : lo.logical_error_rate > 0 ? '∞ (0 errors at high d)' : '—';
                    comparisons.push(
                      `${key}: d=${dists[0]} (${formatLER(lo.logical_error_rate)}) → d=${dists[dists.length - 1]} (${formatLER(hi.logical_error_rate)}) · Λ=${lambda}`,
                    );
                  }
                }
                if (comparisons.length === 0) return null;
                return (
                  <div className="mt-2 rounded-control border border-success-edge bg-success-wash/40 px-2.5 py-1.5 text-caption font-code text-text">
                    <span className="font-semibold">Threshold Suppression Scaling (Λ): </span>
                    {comparisons.join(' · ')}
                  </div>
                );
              })()}
            </div>
          </div>

          {/* Authoritative M1 qec_runs Ledger Table */}
          <div className="rounded-row border border-border bg-card p-3 space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <div className="text-label font-semibold text-text">Authoritative qec_runs Ledger (M1)</div>
                <p className="text-caption text-muted">
                  SQLite WAL + FTS5 indexed experiment records with deterministic experiment_key, 3-axis status, and replay command.
                  Runtime/shot is measured decoder runtime (or wall time when reported); a real-time claim requires ≤ 1 ms/shot, otherwise the row is labelled simulation-only.
                </p>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                <SearchField
                  label="Search qec_runs"
                  hideLabel
                  placeholder="FTS5 search (family, decoder, notes)…"
                  value={runFilterQuery}
                  onChange={(e) => setRunFilterQuery(e.target.value)}
                />
                <Button
                  size="compact"
                  variant="secondary"
                  data-testid="qec-export-parquet-btn"
                  onClick={() => {
                    void (async () => {
                      try {
                        const { API_BASE } = await import('@/lib/api');
                        const res = await fetch(`${API_BASE}/api/analytics/parquet`, {
                          method: 'POST',
                          headers: { 'Content-Type': 'application/json' },
                          body: JSON.stringify({
                            rows: qecRuns.slice(0, 64).map((r) => ({
                              run_id: r.run_id,
                              code_name: r.code_name ?? r.code_family ?? 'qec',
                              shots: r.shots ?? 0,
                              ler: r.logical_error_rate ?? null,
                            })),
                          }),
                        });
                        if (!res.ok) {
                          setExportNotice(`Parquet export refused (HTTP ${res.status})`);
                          return;
                        }
                        const blob = await res.blob();
                        const url = URL.createObjectURL(blob);
                        const a = document.createElement('a');
                        a.href = url;
                        a.download = 'kubona-qec-runs.parquet';
                        a.click();
                        URL.revokeObjectURL(url);
                        setExportNotice(`Exported Parquet (${blob.size} B)`);
                      } catch (err) {
                        setExportNotice(err instanceof Error ? `Parquet export failed: ${err.message}` : 'Parquet export failed');
                      }
                    })();
                  }}
                >
                  Export Parquet (PAR1)
                </Button>
                <Button
                  size="compact"
                  variant="secondary"
                  data-testid="qec-export-arrow-btn"
                  onClick={() => {
                    void (async () => {
                      try {
                        const { API_BASE } = await import('@/lib/api');
                        const res = await fetch(`${API_BASE}/api/analytics/arrow`, {
                          method: 'POST',
                          headers: { 'Content-Type': 'application/json' },
                          body: JSON.stringify({
                            rows: qecRuns.slice(0, 64).map((r) => ({
                              run_id: r.run_id,
                              code_name: r.code_name ?? r.code_family ?? 'qec',
                              shots: r.shots ?? 0,
                              ler: r.logical_error_rate ?? null,
                            })),
                          }),
                        });
                        if (!res.ok) {
                          setExportNotice(`Arrow IPC export refused (HTTP ${res.status})`);
                          return;
                        }
                        const blob = await res.blob();
                        const url = URL.createObjectURL(blob);
                        const a = document.createElement('a');
                        a.href = url;
                        a.download = 'kubona-qec-runs.arrow';
                        a.click();
                        URL.revokeObjectURL(url);
                        setExportNotice(`Exported Apache Arrow IPC (${blob.size} B)`);
                      } catch (err) {
                        setExportNotice(err instanceof Error ? `Arrow IPC export failed: ${err.message}` : 'Arrow IPC export failed');
                      }
                    })();
                  }}
                >
                  Export Arrow IPC
                </Button>
                {exportNotice && (
                  <span role="status" className="text-caption font-mono text-accent-ink">{exportNotice}</span>
                )}
                <Select
                  label="Filter by code family"
                  hideLabel
                  value={runFilterFamily}
                  onChange={(e) => setRunFilterFamily(e.target.value)}
                  options={[
                    { value: '', label: 'All families' },
                    { value: 'bb', label: 'BB' },
                    { value: 'weight5_bb', label: 'Weight-5 BB' },
                    { value: 'pbb', label: 'PBB' },
                    { value: 'hgp', label: 'HGP' },
                    { value: 'lifted_product', label: 'Lifted Product' },
                    { value: 'color_code_666', label: 'Color 6.6.6' },
                    { value: 'rotated_surface', label: 'Rotated Surface' },
                    { value: 'css', label: 'CSS / Steane' },
                  ]}
                />
              </div>
            </div>

            {qecRuns.length === 0 ? (
              <EmptyState title={runFilterQuery.trim() || runFilterFamily ? 'No matching runs for active filter' : 'No authoritative qec_runs yet'}>
                {runFilterQuery.trim() || runFilterFamily
                  ? 'Clear the FTS5 search query or family filter to view all recorded runs.'
                  : 'Dispatch any QEC preset above or from the Experiment Lab drawer to automatically persist an indexed row here.'}
              </EmptyState>
            ) : (
              <div
                tabIndex={0}
                role="region"
                aria-labelledby="qec-runs-ledger-caption"
                className="overflow-auto max-w-full max-h-72 rounded-row border border-border bg-surface"
              >
                <table className="w-full border-separate border-spacing-0 text-left text-caption font-code">
                  <caption id="qec-runs-ledger-caption" className="sr-only">
                    Authoritative M1 QEC Experiment Runs Ledger
                  </caption>
                  <thead className="sticky top-0 z-10 bg-surface text-muted">
                    <tr>
                      <th className="px-3 py-2 border-b border-border font-semibold">Run / Key</th>
                      <th className="px-3 py-2 border-b border-border font-semibold">Code [[n,k,d]]</th>
                      <th className="px-3 py-2 border-b border-border font-semibold">Schedule / Noise / Decoder</th>
                      <th className="px-3 py-2 border-b border-border font-semibold">LER ± Wilson CI</th>
                      <th className="px-3 py-2 border-b border-border font-semibold">Runtime / shot</th>
                      <th className="px-3 py-2 border-b border-border font-semibold">3-Axis Status</th>
                      <th className="px-3 py-2 border-b border-border font-semibold">Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {qecRuns.map((run) => (
                      <tr key={run.run_id} className="hover:bg-fill-hover text-text">
                        <th scope="row" className="px-2 py-2 border-b border-border font-medium whitespace-nowrap">
                          <div title={run.run_id}>{run.run_id.slice(0, 12)}</div>
                          <div className="text-muted" title={run.experiment_key}>key {run.experiment_key.slice(0, 10)}…</div>
                          {run.code_canonical_hash && (
                            <div className="text-muted" title={`code_canonical_hash: ${run.code_canonical_hash}`}>
                              hash {run.code_canonical_hash.slice(0, 10)}…
                            </div>
                          )}
                        </th>
                        <td className="px-2 py-2 border-b border-border whitespace-nowrap">
                          <div>{run.code_family || 'css'}</div>
                          <div className="text-muted">
                            {run.d_proved > 0
                              ? `[[${run.n}, ${run.k}, ${run.d_proved}]] proved`
                              : run.d_circ != null && run.d_circ > 0
                                ? `[[${run.n}, ${run.k}, ${run.d_circ}]] d_circ`
                                : `[[${run.n}, ${run.k}, ?]]`}
                            {run.d_proved > 0 && run.d_circ != null && run.d_circ > 0
                              ? ` · d_circ=${run.d_circ}`
                              : ''}
                          </div>
                          <div className="mt-1 flex flex-wrap items-center gap-1">
                            <Badge tone={run.claimable === true ? 'danger' : 'neutral'}>
                              {run.claimable === true ? 'claimable' : 'not claimable'}
                            </Badge>
                            {run.claim_policy_version && (
                              <span className="text-caption text-muted font-code" data-testid="qec-claim-policy">
                                {run.claim_policy_version}
                              </span>
                            )}
                          </div>
                        </td>
                        <td className="px-2 py-2 border-b border-border whitespace-normal break-words text-muted max-w-[240px]">
                          <div>{run.schedule_id} · {run.decoder}</div>
                          <div>{run.noise_model} (p={run.p_physical}, r={run.rounds}, {run.basis})</div>
                        </td>
                        <td className="px-2 py-2 border-b border-border whitespace-nowrap">
                          {run.shots > 0 ? (
                            <>
                              <div>{run.logical_error_rate.toFixed(4)} ({run.errors}/{run.shots})</div>
                              <div className="text-muted">
                                [{run.ci_low.toFixed(4)}, {run.ci_high.toFixed(4)}] ({Math.round((run.ci_level || 0.99) * 100)}%)
                              </div>
                            </>
                          ) : (
                            <span className="text-muted">distance proof</span>
                          )}
                        </td>
                        <td className="px-2 py-2 border-b border-border whitespace-normal">
                          {run.shots > 0 && (run.runtime_s ?? 0) > 0 ? (() => {
                            const msPerShot = ((run.runtime_s ?? 0) * 1000) / run.shots;
                            return (
                              <div className="flex flex-col gap-1">
                                <span>{msPerShot.toFixed(3)} ms/shot</span>
                                <Badge tone={msPerShot <= 1 ? 'success' : 'warning'}>
                                  {msPerShot <= 1 ? 'real-time budget' : 'simulation-only'}
                                </Badge>
                              </div>
                            );
                          })() : (
                            <span className="text-muted">—</span>
                          )}
                        </td>
                        <td className="px-2 py-2 border-b border-border whitespace-normal">
                          <div className="flex flex-wrap gap-1">
                            <Badge tone={statusTone(run.execution_status)}>{run.execution_status}</Badge>
                            <Badge tone={statusTone(run.measurement_status)}>{run.measurement_status}</Badge>
                            <Badge tone={statusTone(run.scientific_outcome)}>{run.scientific_outcome}</Badge>
                          </div>
                        </td>
                        <td className="px-2 py-2 border-b border-border whitespace-nowrap pr-3 text-right">
                          <div className="inline-flex items-center gap-1">
                            <Button size="compact" variant="ghost" className="whitespace-nowrap shrink-0" onClick={() => void handleCopyFullId(run.run_id)}>
                              {copiedFullId === run.run_id ? 'ID copied' : 'Copy ID'}
                            </Button>
                            <Button size="compact" variant="ghost" className="whitespace-nowrap shrink-0" onClick={() => handleUseInGate7(run)}>
                              Gate-7
                            </Button>
                            <Button size="compact" variant="ghost" className="whitespace-nowrap shrink-0" onClick={() => void handleLintRun(run)}>
                              Lint Run
                            </Button>
                            <Button size="compact" variant="ghost" className="whitespace-nowrap shrink-0" onClick={() => void handleDownloadBenchmarkCard(run.run_id)}>
                              Signed card
                            </Button>
                            <Button
                              size="compact"
                              variant="ghost"
                              className="whitespace-nowrap shrink-0"
                              onClick={() => {
                                setHwtHash(run.code_canonical_hash || run.code_family || '');
                                setHwtSchedule(run.schedule_id || '');
                                setHwtNoise(run.noise_model || 'si1000');
                                setHwtDecoder(run.decoder || 'bplsd');
                                if (run.p_physical) setHwtP(String(run.p_physical));
                                if (run.rounds) setHwtRounds(String(run.rounds));
                                if (run.basis) setHwtBasis(run.basis);
                                setSection('preflight');
                                setStatusMsg(`Pre-filled "Have we tried?" from ${run.run_id.slice(0, 12)} (hash ${(run.code_canonical_hash || '').slice(0, 10)}).`);
                              }}
                            >
                              Check similar
                            </Button>
                            <Button size="compact" variant="ghost" className="whitespace-nowrap shrink-0" onClick={() => void handleCopyReplay(run.run_id)}>
                              {copiedRunId === run.run_id ? 'Copied' : 'Copy replay'}
                            </Button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>

          {/* Session Settled QEC Jobs + Certificate Inspector */}
          {parsed.length > 0 && (
            <div
              tabIndex={0}
              role="region"
              aria-labelledby="qec-frontier-table-caption"
              className="overflow-auto max-w-full max-h-60 rounded-row border border-border bg-card"
            >
              <table className="w-full border-separate border-spacing-0 text-left text-caption font-code">
                <caption id="qec-frontier-table-caption" className="sr-only">
                  Settled Session QEC Discovery Jobs
                </caption>
                <thead className="sticky top-0 z-10 bg-surface text-muted">
                  <tr>
                    <th className="px-3 py-2 border-b border-border font-semibold">Code / Job</th>
                    <th className="px-3 py-2 border-b border-border font-semibold">Params / LER</th>
                    <th className="px-3 py-2 border-b border-border font-semibold">Certification</th>
                    <th className="px-3 py-2 border-b border-border font-semibold">FOM / d_circ</th>
                    <th className="px-3 py-2 border-b border-border font-semibold">Inspect</th>
                  </tr>
                </thead>
                <tbody>
                  {parsed.map((p) => {
                    const isSel = selected?.job.id === p.job.id;
                    const isFullGroupProved = p.dKind === 'proved' && p.proofScope === 'full_logical_group';
                    return (
                      <tr key={p.job.id} className={isSel ? 'bg-info-wash text-text' : 'hover:bg-fill-hover text-text'}>
                        <th scope="row" className="px-3 py-2 border-b border-border font-medium whitespace-nowrap">
                          <div>{p.codeName}</div>
                          <div className="text-muted">{p.job.job_type} · {p.job.id.slice(0, 8)}</div>
                        </th>
                        <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                          {p.isMemory
                            ? p.ler != null
                              ? `LER ${p.ler.toFixed(4)} [${p.ciLow?.toFixed(4) ?? '?'}, ${p.ciHigh?.toFixed(4) ?? '?'}] (95% CI)`
                              : '—'
                            : p.n != null
                              ? `[[${p.n}, ${p.k ?? '?'}, ${p.d ?? '?'}]]`
                              : '—'}
                        </td>
                        <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                          {p.isMemory ? (
                            <Badge tone={p.isHeldOut ? 'info' : 'neutral'}>{p.isHeldOut ? 'HELD-OUT' : 'SIM'}</Badge>
                          ) : (
                            <Badge tone={isFullGroupProved ? 'success' : 'warning'}>
                              {isFullGroupProved ? 'PROVED' : 'UPPER BOUND'}
                            </Badge>
                          )}
                        </td>
                        <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                          {p.isMemory
                            ? p.dCirc != null
                              ? `d_circ=${p.dCirc}`
                              : '—'
                            : p.fom != null
                              ? `FOM ${p.fom.toFixed(2)}`
                              : '—'}
                        </td>
                        <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                          <Button size="compact" variant={isSel ? 'primary' : 'ghost'} onClick={() => setSelectedId(p.job.id)}>
                            {isSel ? 'Selected' : 'Inspect'}
                          </Button>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}

          {selected && (() => {
            // F-04: scope G4 Circuit LER and G5 Held-Out Calibration strictly to
            // the currently selected code (never borrow another code's LER!).
            const normCode = (v?: string | null) => String(v ?? '').trim().toLowerCase().replace(/[^a-z0-9]+/g, '');
            const selNorm = normCode(selected.codeName);
            const matchesSelectedCode = (p: ParsedQecJob) =>
              p.job.id === selected.job.id ||
              (selNorm !== '' && normCode(p.codeName) === selNorm);
            const selectedSim = selected.ler != null
              ? selected
              : simJobs.find(matchesSelectedCode) ?? null;
            const selectedRunLer = selectedSim?.ler ??
              qecRuns.find((r) => r.shots > 0 && selNorm !== '' && (normCode(r.code_family) === selNorm || (selected.n != null && r.n === selected.n && r.k === selected.k && r.d_proved === selected.d)))?.logical_error_rate ??
              null;
            const selectedHeron = simJobs.find((p) => p.calibrationSnapshotId != null && matchesSelectedCode(p)) ?? null;
            const selectedClaim = discoveryClaims.find((c) => selNorm !== '' && normCode(String(c.code_name ?? c.title ?? '')) === selNorm) ?? null;
            return (
            <div className="rounded-row border border-border bg-surface p-3 space-y-2.5" data-testid="qec-certificate-inspector">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <div className="text-label font-semibold text-text">
                    Certificate &amp; 7-Gate Discovery Inspector · {selected.codeName}
                  </div>
                  <div className="text-caption font-code text-muted">
                    job {selected.job.id.slice(0, 12)} · status {String(selected.job.status).replace(/^JOB_STATUS_/, '')}
                  </div>
                </div>
                <div className="flex flex-wrap gap-1.5">
                  <Badge tone={selected.result?.claimable === true ? 'danger' : 'neutral'}>
                    claimability: {selected.result?.claimable === true ? 'claimable' : 'not claimable'}
                  </Badge>
                  {selected.witnessSha && <Badge tone="success">witness {selected.witnessSha.slice(0, 10)}</Badge>}
                  {selected.dratSha && <Badge tone="success">DRAT verified {selected.dratSha.slice(0, 10)}</Badge>}
                  {!selected.dratSha && selected.dratProofStatus && (
                    <Badge tone="warning">DRAT {selected.dratProofStatus}{selected.dratVerified === false ? ' (not machine-verified)' : ''}</Badge>
                  )}
                  {proofTools && (
                    <Badge tone={proofTools.proof_verification_available ? 'success' : 'warning'}>
                      {proofTools.proof_verification_available
                        ? `DRAT checker available (${proofTools.solver ?? 'solver'} + ${proofTools.checker ?? 'checker'})`
                        : 'DRAT checker unavailable · obligation_only'}
                    </Badge>
                  )}
                  {(() => {
                    const rawRes = (selected.job.result_json ?? {}) as Record<string, unknown>;
                    const drat = rawRes.drat_proof_obligation ?? rawRes.drat_certificate ?? rawRes.drat_bundle;
                    if (!drat) return null;
                    const dratObj = drat as Record<string, unknown>;
                    const matchedRun = qecRuns.find((r) => r.n === selected.n && r.k === selected.k && r.d_proved > 0)?.run_id
                      ?? qecRuns.find((r) => r.n === selected.n && r.k === selected.k && r.d_circ != null)?.run_id
                      ?? '';
                    return (
                      <>
                      <Button
                        size="compact"
                        variant="secondary"
                        pending={proofVerifyBusy === matchedRun}
                        onClick={() => {
                          const blob = new Blob([JSON.stringify(drat, null, 2)], { type: 'application/json' });
                          const url = URL.createObjectURL(blob);
                          const a = document.createElement('a');
                          a.href = url;
                          a.download = `drat-${selected.codeName.replace(/[^a-zA-Z0-9_-]+/g, '_')}-${selected.job.id.slice(0, 8)}.json`;
                          a.click();
                          URL.revokeObjectURL(url);
                        }}
                      >
                        Download DRAT {selected.dratProofStatus === 'obligation_only' ? 'Proof Obligation' : 'Bundle'}
                      </Button>
                      <Button
                        size="compact"
                        variant="secondary"
                        disabled={!matchedRun || proofVerifyBusy !== null}
                        title={!matchedRun ? 'Link this job to a recorded qec_run before server verification.' : proofTools && !proofTools.proof_verification_available ? (proofTools.remediation || 'DRAT checker unavailable; server verification will report solver_unavailable honestly.') : 'Run the optional CaDiCaL/Kissat + drat-trim checker in the bridge and seal the result in the ledger.'}
                        onClick={() => void handleVerifyQecProof(matchedRun, dratObj)}
                      >
                        Verify DRAT proof on server
                      </Button>
                      </>
                    );
                  })()}
                  {proofVerifyResult && (
                    <div
                      role="status"
                      data-testid="qec-proof-verification"
                      className={`w-full rounded-inset border px-2 py-1.5 text-caption ${proofVerifyResult.proof_verified === true ? 'border-success-edge bg-success-wash text-success-ink' : 'border-warning-edge bg-warning-wash text-warning-ink'}`}
                    >
                      Proof verification: verified={String(proofVerifyResult.proof_verified === true)} · status {String(proofVerifyResult.status ?? 'unknown')} · proof {String(proofVerifyResult.proof_sha256 ?? 'null')}
                      {proofVerifyResult.solver ? ` · solver ${String(proofVerifyResult.solver)}` : ''}
                      {proofVerifyResult.checker ? ` · checker ${String(proofVerifyResult.checker)}` : ''}
                      {proofVerifyResult.error ? ` · ${String(proofVerifyResult.error)}` : ''}
                      {proofVerifyResult.audit_record_hash ? ` · ledger ${String(proofVerifyResult.audit_record_hash).slice(0, 16)}` : ''}
                    </div>
                  )}
                  {selected.independentChecked && <Badge tone="success">Indep GF(2) verified</Badge>}
                  {selected.codetablesStatus && <Badge tone="neutral">CodeTables: {selected.codetablesStatus}</Badge>}
                </div>
              </div>
              {proofTools && !proofTools.proof_verification_available && (
                <p role="status" data-testid="qec-proof-tools" className="rounded-inset border border-warning-edge bg-warning-wash px-2 py-1.5 text-caption text-warning-ink">
                  Proof verification toolchain unavailable ({proofTools.status || 'solver_unavailable'}): proofs remain obligation_only until the checker runs.
                  {proofTools.remediation ? ` Remediation: ${proofTools.remediation}` : ''}
                </p>
              )}
              {proofTools && proofTools.proof_verification_available && (
                <p role="status" data-testid="qec-proof-tools" className="rounded-inset border border-success-edge bg-success-wash px-2 py-1.5 text-caption text-success-ink">
                  Proof verification toolchain available: {proofTools.solver ?? 'solver'} + {proofTools.checker ?? 'checker'} (bounded timeout).
                </p>
              )}

              {(() => {
                const matchedProvedRun =
                  selected.n != null && selected.k != null
                    ? qecRuns.find((r) => r.n === selected.n && r.k === selected.k && r.d_proved > 0)
                    : undefined;
                const matchedProvedCode =
                  selected.n != null && selected.k != null
                    ? codeJobs.find((p) => p.n === selected.n && p.k === selected.k && p.d != null && p.d > 0 && p.dKind === 'proved')
                    : undefined;
                const linkedDProved =
                  selected.d != null && selected.d > 0
                    ? selected.d
                    : (matchedProvedRun?.d_proved ?? matchedProvedCode?.d ?? null);
                const hookErrorDegraded =
                  (selected.dCirc != null && linkedDProved != null && selected.dCirc < linkedDProved)
                  || (typeof selected.result?.hook_error_warning === 'string' && selected.result.hook_error_warning.trim() !== '');
                const milpRuntimeS = (() => {
                  try {
                    const res = typeof selected.job.result_json === 'string'
                      ? (JSON.parse(selected.job.result_json) as Record<string, unknown>)
                      : ((selected.job.result_json ?? {}) as Record<string, unknown>);
                    const rt = Number(res.runtime_s ?? res.solver_runtime_s ?? res.elapsed_s);
                    return Number.isFinite(rt) && rt > 0 ? rt : null;
                  } catch {
                    return null;
                  }
                })();
                return (
                  <div className="space-y-2">
                    <div className="flex flex-wrap gap-1.5">
                      <Badge tone={selected.n != null ? 'success' : 'neutral'}>
                        G0 CSS Valid: {selected.n != null ? `[[${selected.n},${selected.k},${linkedDProved ?? '?'}]]` : selected.job.job_type}
                      </Badge>
                      <Badge tone={selected.dKind === 'proved' || linkedDProved != null ? 'success' : 'warning'}>
                        G1 Distance: {selected.dKind === 'proved'
                          ? selected.proofScope
                          : linkedDProved != null
                            ? `linked d_proved=${linkedDProved}${selected.dCirc != null ? ` (d_circ=${selected.dCirc})` : ''}`
                            : selected.proofScope}
                      </Badge>
                      {milpRuntimeS != null && (
                        <Badge tone="neutral">MILP runtime: {Math.round(milpRuntimeS * 100) / 100}s</Badge>
                      )}
                      <Badge tone={selected.decomposable === false ? 'success' : 'neutral'}>
                        G2 Indecomposable: {selected.decomposable === false ? 'yes' : selected.decomposable === true ? 'decomposable' : 'unchecked'}
                      </Badge>
                      <Badge tone={selected.catalogKnown === false ? 'success' : selected.catalogKnown === true ? 'warning' : 'neutral'}>
                        G3 Catalog: {selected.catalogKnown ? `known (${selected.catalogMatch ?? 'catalog'})` : selected.catalogKnown === false ? 'novel' : 'unchecked'}
                      </Badge>
                      <Badge tone={selectedRunLer != null ? 'info' : 'neutral'}>
                        G4 Circuit LER: {selectedRunLer != null ? selectedRunLer.toFixed(4) : 'none for this code'}
                      </Badge>
                      <Badge tone={selectedHeron?.calibrationSnapshotId ? 'info' : 'neutral'}>
                        G5 Held-Out Cal: {selectedHeron?.calibrationSnapshotId ?? 'pending for this code'}
                      </Badge>
                      {(() => {
                        let gate6Passed = false;
                        try {
                          const report = JSON.parse(String(selectedClaim?.gate_report_json ?? '{}')) as Record<string, unknown>;
                          const g6 = report.gate6_reproduced as Record<string, unknown> | undefined;
                          gate6Passed = g6?.passed === true;
                        } catch { /* malformed report = not verified */ }
                        return (
                          <Badge tone={gate6Passed ? 'success' : 'neutral'}>
                            G6 Independent Repro: {gate6Passed ? 'passed (distinct seed)' : 'pending'}
                          </Badge>
                        );
                      })()}
                      <Badge tone={selectedClaim?.status === 'claimed' ? 'success' : 'neutral'}>
                        G7 Ed25519 Signoff: {selectedClaim?.status === 'claimed' ? 'CLAIMED' : 'requires G0–G6 verified'}
                      </Badge>
                    </div>
                    {hookErrorDegraded && (
                      <div
                        data-testid="qec-hook-error-warning"
                        className="flex flex-wrap items-center justify-between gap-2 rounded-row border border-warning-edge bg-warning-wash px-3 py-2 text-caption text-warning-ink"
                      >
                        <span>
                          {typeof selected.result?.hook_error_warning === 'string' && selected.result.hook_error_warning.trim() !== ''
                            ? selected.result.hook_error_warning
                            : `Hook-error degradation detected: circuit distance d_circ=${selected.dCirc} < proved algebraic distance d_proved=${linkedDProved}. Schedule optimization (Campaign B) recommended.`}
                        </span>
                        <Button
                          size="compact"
                          variant="secondary"
                          disabled={!sessionId || busyPreset !== null}
                          onClick={() =>
                            void runPreset('campaign-b-hook-opt', `Campaign B schedule optimization for ${selected.codeName}`, [
                              {
                                kind: 'qec_campaign_b',
                                code_name: selected.codeName,
                                noise_model: 'si1000',
                                p_physical: 0.003,
                                decoder: 'bplsd',
                                shots: 1000,
                              },
                            ])
                          }
                        >
                          Optimize Schedule (Campaign B)
                        </Button>
                      </div>
                    )}
                  </div>
                );
              })()}
            </div>
            );
          })()}

          {qecRuns.filter((r) => r.shots > 0).length > 0 && (
            <div className="space-y-3" data-testid="qec-uncertainty-and-robustness">
              {(() => {
                const measuredRuns = qecRuns.filter((r) => r.shots > 0);
                const lead = measuredRuns[0];
                const robustnessCells: RobustnessCell[] = measuredRuns.slice(0, 24).map((r) => ({
                  runId: r.run_id,
                  decoder: r.decoder || 'unknown',
                  noiseModel: r.noise_model || 'unknown',
                  seedsCount: Array.isArray(r.seeds) ? r.seeds.length : 0,
                  shots: r.shots,
                  ler: r.logical_error_rate,
                  ciLow: r.ci_low,
                  ciHigh: r.ci_high,
                  provenance: r.measurement_status === 'valid' ? 'measured' : 'unverified',
                }));
                return (
                  <>
                    <QuantileDotplot
                      label={`${lead.code_family || 'QEC'} [[${lead.n},${lead.k},${lead.d_proved || '?'}]] Uncertainty`}
                      estimate={lead.logical_error_rate}
                      ciLow={lead.ci_low}
                      ciHigh={lead.ci_high}
                      ciLevel={typeof lead.ci_level === 'number' && lead.ci_level > 0 && lead.ci_level < 1 ? lead.ci_level : 0.99}
                      provenance={lead.measurement_status === 'valid' ? 'measured' : 'unverified'}
                      runId={lead.run_id}
                      onInspectRun={(rid) => {
                        const target = qecRuns.find((r) => r.run_id === rid);
                        if (target) void handleLintRun(target);
                      }}
                    />
                    <RobustnessMatrix
                      cells={robustnessCells}
                      onSelectRun={(rid) => {
                        const target = qecRuns.find((r) => r.run_id === rid);
                        if (target) void handleLintRun(target);
                      }}
                    />
                  </>
                );
              })()}
            </div>
          )}
        </div>
      )}

      {/* TAB 2: PRE-FLIGHT HAVE-WE-TRIED & DETERMINISTIC REPORT LINTER */}
      {section === 'preflight' && (
        <div role="tabpanel" aria-labelledby="qec-studio-tab-preflight" className="grid grid-cols-1 lg:grid-cols-2 gap-4">
          <div className="rounded-row border border-border bg-card p-3 space-y-2.5">
            <div>
              <div className="text-label font-semibold text-text">Pre-Flight have_we_tried Deduplication</div>
              <p className="text-caption text-muted">
                Check exact `experiment_key`, near matches (differing in ≤2 parameters), and FTS5 history before spending compute.
              </p>
            </div>
            <div className="grid grid-cols-2 gap-2 text-caption">
              <Field label="Code Hash / Name" value={hwtHash} onChange={(e) => setHwtHash(e.target.value)} />
              <Field label="Schedule ID" value={hwtSchedule} onChange={(e) => setHwtSchedule(e.target.value)} />
              <Field label="Noise Model" value={hwtNoise} onChange={(e) => setHwtNoise(e.target.value)} />
              <Field label="Decoder" value={hwtDecoder} onChange={(e) => setHwtDecoder(e.target.value)} />
              <Field label="Physical Error p" value={hwtP} onChange={(e) => setHwtP(e.target.value)} />
              <Field label="Rounds" value={hwtRounds} onChange={(e) => setHwtRounds(e.target.value)} />
              <Select
                label="Basis"
                value={hwtBasis}
                onChange={(e) => setHwtBasis(e.target.value)}
                options={[
                  { value: 'z', label: 'Z' },
                  { value: 'x', label: 'X' },
                ]}
              />
              <Field label="FTS5 Query (optional)" value={hwtText} onChange={(e) => setHwtText(e.target.value)} placeholder="e.g. steane or bplsd" />
            </div>
            <Button size="compact" variant="primary" pending={hwtBusy} onClick={() => void handleHaveWeTried()}>
              Check have_we_tried
            </Button>
            {hwtResult && (
              <div className="rounded-row border border-border bg-surface p-2.5 text-caption font-code space-y-1" data-testid="hwt-result">
                <div className="text-text">experiment_key: {hwtResult.experiment_key.slice(0, 16)}…</div>
                <div className="flex flex-wrap gap-1.5">
                  <Badge tone={(hwtResult.exact_matches?.length ?? 0) > 0 ? 'warning' : 'success'}>
                    Exact matches: {hwtResult.exact_matches?.length ?? 0}
                  </Badge>
                  <Badge tone="info">Near matches: {hwtResult.near_matches?.length ?? 0}</Badge>
                  <Badge tone="neutral">FTS5 hits: {hwtResult.text_matches?.length ?? 0}</Badge>
                </div>
                {(hwtResult.exact_matches ?? []).slice(0, 3).map((m) => (
                  <div key={m.run_id} className="text-muted">
                    EXACT {m.run_id.slice(0, 10)} · LER {m.shots > 0 && typeof m.logical_error_rate === 'number' ? m.logical_error_rate.toFixed(4) : '—'} ({m.scientific_outcome})
                  </div>
                ))}
                {(hwtResult.near_matches ?? []).slice(0, 3).map((nm) => (
                  <div key={nm.run.run_id} className="text-muted">
                    NEAR {nm.run.run_id.slice(0, 10)} · differs on [{nm.diff_fields.join(', ')}]
                  </div>
                ))}
              </div>
            )}
          </div>

          <div className="rounded-row border border-border bg-card p-3 space-y-2.5">
            <div>
              <div className="text-label font-semibold text-text">Deterministic QEC Report Linter (M1)</div>
              <p className="text-caption text-muted">
                Rejects prose claiming thresholds, distances, or LERs without matching `qec_runs` IDs, Wilson CIs, or proved bounds.
              </p>
            </div>
            <TextArea
              label="QEC report markdown"
              hideLabel
              rows={6}
              value={reportText}
              onChange={(e) => setReportText(e.target.value)}
            />
            <Button size="compact" variant="primary" pending={lintBusy} onClick={() => void handleLintReport()}>
              Lint Report Markdown
            </Button>
            {lintResult && (() => {
              const warnings = lintResult.warnings ?? [];
              const warningOnly = lintResult.ok && lintResult.violation_count === 0 && lintResult.claims_checked === 0 && warnings.length > 0;
              return (
                <div className="rounded-row border border-border bg-surface p-2.5 text-caption font-code space-y-1.5" data-testid="report-lint-result">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge tone={warningOnly ? 'warning' : lintResult.ok && lintResult.violation_count === 0 ? 'success' : 'danger'}>
                      {warningOnly ? 'REVIEW WARNINGS' : lintResult.ok && lintResult.violation_count === 0 ? 'PASS' : `${lintResult.violation_count} VIOLATION(S)`}
                    </Badge>
                    <span className="text-muted">claims checked: {lintResult.claims_checked}</span>
                  </div>
                  {lintResult.violations.map((v, idx) => (
                    <div key={idx} className="text-danger-ink">
                      Line {v.line}: {v.reason} — &ldquo;{v.text.slice(0, 80)}&rdquo;
                    </div>
                  ))}
                  {warnings.length > 0 && (
                    <div role="status" data-testid="report-lint-warnings" className="rounded-inset border border-warning-edge bg-warning-wash px-2 py-1.5 text-warning-ink space-y-0.5">
                      {warnings.map((w, idx) => (
                        <div key={idx}>Warning: {w}</div>
                      ))}
                    </div>
                  )}
                  {(lintResult.parsed_claims?.length ?? 0) > 0 && (
                    <div data-testid="report-lint-parsed-claims" className="text-label-secondary space-y-0.5">
                      {lintResult.parsed_claims!.map((claim, idx) => (
                        <div key={idx} className={claim.verified ? 'text-success-ink' : 'text-warning-ink'}>
                          Line {claim.line} · {claim.kind}/{claim.field} = {JSON.stringify(claim.value)} · run {claim.run_id || '—'} · {claim.verified ? 'verified' : (claim.reason || 'unverified')}
                        </div>
                      ))}
                    </div>
                  )}
                  {(lintResult.suggestions?.length ?? 0) > 0 && (
                    <div data-testid="report-lint-suggestions" className="rounded-inset border border-info-edge bg-info-wash px-2 py-1.5 text-info-ink space-y-0.5">
                      {lintResult.suggestions!.map((s, idx) => (
                        <div key={idx}>Line {s.line}: {s.suggested}</div>
                      ))}
                    </div>
                  )}
                </div>
              );
            })()}
          </div>

          <div className="lg:col-span-2 rounded-row border border-warning-edge bg-warning-wash p-3 space-y-2.5" aria-label="Heron QEC hardware launch">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <div className="text-label font-semibold text-text">Governed Heron QEC Hardware Launch</div>
                <p className="text-caption text-muted">
                  Compile &amp; preflight syndrome extraction at $0.00, then prepare a canonical mandate binding for governed IBM Heron execution (`qec_hardware`).
                </p>
              </div>
              <Badge tone="info">[[{qecHwN},{qecHwK},{qecHwD}]] · {qecHwBackend}</Badge>
            </div>
            <div className="grid grid-cols-2 md:grid-cols-4 gap-2 text-caption">
              <Field label="Code name" value={qecHwCodeName} onChange={(e) => { setQecHwCodeName(e.target.value); setQecHwPrepared(null); }} />
              <Field label="Backend" value={qecHwBackend} onChange={(e) => { setQecHwBackend(e.target.value); setQecHwPrepared(null); }} />
              <Field label="n (physical)" value={qecHwN} onChange={(e) => { setQecHwN(e.target.value); setQecHwPrepared(null); }} />
              <Field label="k (logical)" value={qecHwK} onChange={(e) => { setQecHwK(e.target.value); setQecHwPrepared(null); }} />
              <Field label="d (distance)" value={qecHwD} onChange={(e) => { setQecHwD(e.target.value); setQecHwPrepared(null); }} />
              <Field label="Rounds" value={qecHwRounds} onChange={(e) => { setQecHwRounds(e.target.value); setQecHwPrepared(null); }} />
              <Field label="Shots" value={qecHwShots} onChange={(e) => { setQecHwShots(e.target.value); setQecHwPrepared(null); }} />
              <Field label="Max budget USD" value={qecHwBudget} onChange={(e) => { setQecHwBudget(e.target.value); setQecHwPrepared(null); }} />
            </div>
            <div className="flex flex-wrap gap-2">
              <Button
                size="compact"
                variant="ghost"
                pending={qecHwBusy}
                disabled={!sessionId}
                onClick={async () => {
                  if (!sessionId) return;
                  setQecHwBusy(true); setQecHwNote(null); setQecHwPreflight(null);
                  try {
                    const nVal = Math.max(3, Math.min(15, Number(qecHwN) || 7));
                    const lines = [`OPENQASM 2.0;`, `include "qelib1.inc";`, `qreg q[${nVal}];`, `creg c[${nVal}];`];
                    for (let i = 0; i < nVal - 1; i += 1) lines.push(`cx q[${i}],q[${i + 1}];`);
                    for (let i = 0; i < nVal; i += 1) lines.push(`measure q[${i}] -> c[${i}];`);
                    const res = await runHardwarePreflight({
                      session_id: sessionId,
                      qasm: lines.join('\n'),
                      backend: qecHwBackend.trim(),
                      shots: Math.max(128, Number(qecHwShots) || 1024),
                    });
                    setQecHwPreflight(res);
                  } catch (err) {
                    setQecHwNote(err instanceof Error ? err.message : String(err));
                  } finally {
                    setQecHwBusy(false);
                  }
                }}
              >
                ISA Preflight ($0)
              </Button>
              <Button
                size="compact"
                variant="secondary"
                pending={qecHwBusy}
                disabled={!sessionId}
                onClick={async () => {
                  if (!sessionId) return;
                  setQecHwBusy(true); setQecHwNote(null); setQecHwPrepared(null);
                  try {
                    const prep = await prepareQECHardware({
                      sessionId,
                      codeName: qecHwCodeName.trim() || 'steane_7_1_3',
                      n: Number(qecHwN) || 7,
                      k: Number(qecHwK) || 1,
                      d: Number(qecHwD) || 3,
                      rounds: Number(qecHwRounds) || 2,
                      backend: qecHwBackend.trim() || 'ibm_fez',
                      shots: Math.max(128, Number(qecHwShots) || 1024),
                      deferred: true,
                    });
                    setQecHwPrepared(prep);
                  } catch (err) {
                    setQecHwNote(err instanceof Error ? err.message : String(err));
                  } finally {
                    setQecHwBusy(false);
                  }
                }}
              >
                Prepare QEC binding
              </Button>
              <Button
                size="compact"
                variant="primary"
                pending={qecHwBusy}
                disabled={!sessionId || !qecHwPrepared}
                onClick={async () => {
                  if (!sessionId || !qecHwPrepared) return;
                  setQecHwBusy(true); setQecHwNote(null);
                  try {
                    const maxBudget = Math.max(0.01, Number(qecHwBudget) || 1.0);
                    const mandate = await createSignedSpendMandateWithCustody({
                      tenantId: 'default-lab',
                      jobHash: qecHwPrepared.binding,
                      maxBudgetUsd: maxBudget,
                      ttlSeconds: 900,
                    });
                    const verified = await verifySpendMandate(mandate);
                    if (!verified.valid || !verified.receipt) {
                      throw new Error(verified.error || 'mandate verification returned no receipt');
                    }
                    const job = await launchQECHardware({
                      sessionId,
                      codeName: qecHwCodeName.trim() || 'steane_7_1_3',
                      n: Number(qecHwN) || 7,
                      k: Number(qecHwK) || 1,
                      d: Number(qecHwD) || 3,
                      rounds: Number(qecHwRounds) || 2,
                      backend: qecHwBackend.trim() || 'ibm_fez',
                      shots: Math.max(128, Number(qecHwShots) || 1024),
                      deferred: true,
                      mandateRef: verified.receipt,
                      budgetUsd: maxBudget,
                      requestId: `ui-qec-hw-${newWriteRequestId()}`,
                      jurisdiction: 'ZM',
                    });
                    if (job) setQecHwJob(job);
                    if (onRefresh) await onRefresh();
                  } catch (err) {
                    setQecHwNote(err instanceof Error ? err.message : String(err));
                  } finally {
                    setQecHwBusy(false);
                  }
                }}
              >
                Sign &amp; Launch QEC Hardware
              </Button>
            </div>
            {qecHwNote && <p role="alert" className="text-caption font-code text-danger-ink">{qecHwNote}</p>}
            {qecHwPreflight && (
              <div className="rounded-row border border-border bg-card p-2 text-caption font-code">
                preflight {qecHwPreflight.backend || qecHwBackend} · ISA 2Q gates {String(qecHwPreflight.isa_two_qubit_gates ?? '—')} · depth {String(qecHwPreflight.isa_depth ?? '—')} · est {typeof qecHwPreflight.estimated_seconds === 'number' ? `${formatDecimal(qecHwPreflight.estimated_seconds, 2)}s` : '—'} ($0.00 spent)
              </div>
            )}
            {qecHwPrepared && (
              <div className="rounded-row border border-border bg-card p-2 text-caption font-code break-all">
                binding {qecHwPrepared.binding.slice(0, 22)}… · backend {String(qecHwPrepared.spec.requested_backend || qecHwBackend)} · shots {String(qecHwPrepared.spec.shots || qecHwShots)}
              </div>
            )}
            {qecHwJob && (
              <div className="rounded-row border border-border bg-card p-2 text-caption font-code">
                qec_hardware job {qecHwJob.id.slice(0, 8)} · {qecHwJob.status}
              </div>
            )}
          </div>
        </div>
      )}

      {/* TAB 3: TWO-SPEED GATE-7 DISCOVERY CLAIMS & ED25519 SIGN-OFF */}
      {section === 'gate7' && (
        <div role="tabpanel" aria-labelledby="qec-studio-tab-gate7" className="space-y-4">
          <div className="rounded-row border border-border bg-card p-3 space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <div className="text-label font-semibold text-text">Two-Speed Gate-7 Discovery Claims</div>
                <p className="text-caption text-muted">
                  Autonomous fast-loop verification stops at `verified`. Promotion to `claimed` requires a human Ed25519 signature; failed re-verification auto-retracts.
                </p>
              </div>
              <Button size="compact" variant="secondary" pending={gate7Busy} disabled={!sessionId} onClick={() => void handleReverifyClaims()}>
                Re-Verify All Claims
              </Button>
            </div>

            {errorMsg && <p role="alert" className="text-caption font-code text-danger-ink">{errorMsg}</p>}
            {statusMsg && <p role="status" className="text-caption font-code text-info-ink">{statusMsg}</p>}

            <div className="grid grid-cols-1 md:grid-cols-3 gap-2 text-caption">
              <Field
                label="Discovery claim title"
                hideLabel
                placeholder="Claim title (e.g. Weight-5 BB [[18,4,3]] depth-8 beats serial)"
                value={claimTitle}
                onChange={(e) => setClaimTitle(e.target.value)}
              />
              <Field
                label="Discovery claim summary"
                hideLabel
                placeholder="Evidence summary + CI"
                value={claimSummary}
                onChange={(e) => setClaimSummary(e.target.value)}
              />
              <div className="flex flex-col gap-1.5">
                {eligibleGate7Options.length > 1 && (
                  <Select
                    label="Pick settled QEC evaluation job"
                    hideLabel
                    value={eligibleGate7Options.some((o) => o.value === claimRunId) ? claimRunId : ''}
                    onChange={(e) => {
                      if (e.target.value) setClaimRunId(e.target.value);
                    }}
                    options={eligibleGate7Options}
                  />
                )}
                <div className="flex items-end gap-1.5">
                  <Field
                    label="Evidence run ID"
                    hideLabel
                    placeholder="Eval job ID (qec_code_eval)"
                    value={claimRunId}
                    onChange={(e) => setClaimRunId(e.target.value)}
                    className="flex-1 min-w-0"
                  />
                  <Button size="compact" variant="primary" pending={gate7Busy} disabled={!sessionId} onClick={() => void handleCreateDiscoveryClaim()}>
                    Create Claim
                  </Button>
                </div>
              </div>
            </div>

            <details className="rounded-row border border-border bg-card px-2.5 py-2 text-caption">
              <summary className="cursor-pointer font-semibold text-text">
                Gate 4–6 evidence job bindings (required to reach verified / Ed25519 signoff)
              </summary>
              <div className="mt-2 grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-2">
                {(() => {
                  const simOpts = [
                    { value: '', label: 'Select settled qec_memory_sim job or qec_run…' },
                    ...simJobs.map((p) => ({
                      value: p.job.id,
                      label: `${p.codeName} · ${p.job.id.slice(0, 8)} (${p.ler != null ? `LER ${p.ler.toExponential(2)}` : 'sim'})`,
                    })),
                    ...qecRuns.map((r) => ({
                      value: r.run_id,
                      label: `${r.code_family || 'qec'} [[${r.n},${r.k},${r.d_proved || '?'}]] · ${r.run_id.slice(0, 14)} (run)`,
                    })),
                  ];
                  return (
                    <>
                      <Select label="Candidate sim (Gate 4)" value={claimSimJobId} onChange={(e) => setClaimSimJobId(e.target.value)} options={simOpts} />
                      <Select label="Baseline sim (Gate 4)" value={claimBaselineJobId} onChange={(e) => setClaimBaselineJobId(e.target.value)} options={simOpts} />
                      <Select label="Held-out candidate (Gate 5)" value={claimHeldOutJobId} onChange={(e) => setClaimHeldOutJobId(e.target.value)} options={simOpts} />
                      <Select label="Held-out baseline (Gate 5)" value={claimHeldOutBaselineJobId} onChange={(e) => setClaimHeldOutBaselineJobId(e.target.value)} options={simOpts} />
                      <Select label="Repro seed sim (Gate 6)" value={claimReproJobId} onChange={(e) => setClaimReproJobId(e.target.value)} options={simOpts} />
                      <Field label="Candidate sim job/run id (manual)" hideLabel placeholder="manual candidate id" value={claimSimJobId} onChange={(e) => setClaimSimJobId(e.target.value)} />
                      <Field label="Baseline sim job/run id (manual)" hideLabel placeholder="manual baseline id" value={claimBaselineJobId} onChange={(e) => setClaimBaselineJobId(e.target.value)} />
                      <Field label="Held-out candidate id (manual)" hideLabel placeholder="manual held-out id" value={claimHeldOutJobId} onChange={(e) => setClaimHeldOutJobId(e.target.value)} />
                      <Field label="Held-out baseline id (manual)" hideLabel placeholder="manual held-out baseline id" value={claimHeldOutBaselineJobId} onChange={(e) => setClaimHeldOutBaselineJobId(e.target.value)} />
                      <Field label="Repro seed sim job/run id (manual)" hideLabel placeholder="manual repro id" value={claimReproJobId} onChange={(e) => setClaimReproJobId(e.target.value)} />
                    </>
                  );
                })()}
              </div>
            </details>

            {discoveryClaims.length === 0 ? (
              <EmptyState title="No Gate-7 discovery claims in this session">
                Create a provisional discovery claim above from a settled qec_runs record, then sign with an Ed25519 operator key.
              </EmptyState>
            ) : (
              <div className="space-y-2">
                {discoveryClaims.map((c, idx) => {
                  const cid = String(c.claim_id ?? c.id ?? `claim-${idx}`);
                  const st = String(c.status ?? 'candidate');
                  return (
                    <div key={cid} className="rounded-row border border-border bg-surface p-3 space-y-1.5">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex items-center gap-2 min-w-0">
                          <Badge tone={statusTone(st)}>{st.toUpperCase()}</Badge>
                          <span className="text-label font-semibold text-text truncate">{String(c.code_name ?? c.title ?? cid)}</span>
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="text-caption font-code text-muted">{cid.slice(0, 14)}</span>
                          {st === 'candidate' && (
                            <>
                              <Button size="compact" variant="secondary" pending={gate7Busy} onClick={() => void handlePromoteVerified(cid)}>
                                Promote → Verified
                              </Button>
                              <Button
                                size="compact"
                                variant="ghost"
                                disabled
                                title="Pass deterministic Gates 0–6 (novel code, circuit LER, held-out calibration, independent reproduction) and promote to Verified before signing with Browser Ed25519 Key."
                              >
                                Sign with Browser Ed25519 Key (needs G0–G6)
                              </Button>
                            </>
                          )}
                          {st === 'verified' && (
                            <Button size="compact" variant="primary" pending={gate7Busy} onClick={() => void handleBrowserKeySignClaim(c)}>
                              Sign with Browser Ed25519 Key
                            </Button>
                          )}
                          {st !== 'claimed' && st !== 'retracted' && (
                            <Button size="compact" variant="ghost" onClick={() => setSignClaimId(signClaimId === cid ? null : cid)}>
                              Manual Hex Sign
                            </Button>
                          )}
                        </div>
                      </div>
                      {Boolean(c.summary) && <p className="text-caption text-muted">{String(c.summary)}</p>}
                      {signClaimId === cid && (
                        <div className="grid grid-cols-1 md:grid-cols-3 gap-2 pt-2 border-t border-border">
                          <Field
                            label="Operator Ed25519 public key hex"
                            hideLabel
                            placeholder="Operator Ed25519 pubkey hex (64 hex chars)"
                            value={signPubkey}
                            onChange={(e) => setSignPubkey(e.target.value)}
                          />
                          <Field
                            label="Operator Ed25519 signature hex"
                            hideLabel
                            placeholder="Ed25519 signature hex (128 hex chars)"
                            value={signSig}
                            onChange={(e) => setSignSig(e.target.value)}
                          />
                          <div className="flex gap-1.5 items-center">
                            <Button size="compact" variant="primary" pending={gate7Busy} onClick={() => void handleSignClaim()}>
                              Submit Signature
                            </Button>
                            <Button size="compact" variant="ghost" onClick={() => setSignClaimId(null)}>
                              Cancel
                            </Button>
                          </div>
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        </div>
      )}

      {/* TAB 4: APPEND-ONLY CAMPAIGN NOTEBOOK */}
      {section === 'notebook' && (
        <div role="tabpanel" aria-labelledby="qec-studio-tab-notebook" className="space-y-4">
          <div className="rounded-row border border-border bg-card p-3 space-y-2.5">
            <div>
              <div className="text-label font-semibold text-text">Append-Only Campaign Notebook (M1)</div>
              <p className="text-caption text-muted">
                Every decision, observation, open question, and lesson candidate is append-only and links directly to `qec_runs` IDs.
              </p>
            </div>
            <div className="grid grid-cols-1 md:grid-cols-3 gap-2 text-caption">
              <Select
                label="Notebook entry type"
                hideLabel
                value={nbType}
                onChange={(e) => setNbType(e.target.value as typeof nbType)}
                options={[
                  { value: 'observation', label: 'observation' },
                  { value: 'decision', label: 'decision' },
                  { value: 'question', label: 'question' },
                  { value: 'lesson-candidate', label: 'lesson-candidate' },
                ]}
              />
              <Field
                label="Notebook author"
                hideLabel
                placeholder="Author"
                value={nbAuthor}
                onChange={(e) => setNbAuthor(e.target.value)}
              />
              <Field
                label="Evidence run IDs"
                hideLabel
                placeholder="Evidence run IDs (comma-separated)"
                value={nbRunIds}
                onChange={(e) => setNbRunIds(e.target.value)}
              />
            </div>
            <TextArea
              label="Notebook entry body"
              hideLabel
              rows={3}
              placeholder="Record an immutable scientific observation, decision, or lesson candidate…"
              value={nbBody}
              onChange={(e) => setNbBody(e.target.value)}
            />
            <Button size="compact" variant="primary" pending={nbBusy} onClick={() => void handleAppendNotebook()}>
              Append Entry
            </Button>
          </div>

          <div className="rounded-row border border-border bg-card p-3 space-y-2" data-testid="qec-spool-ingest">
            <div className="text-label font-semibold text-text">Air-Gapped JSONL Spool Ingest (Operator)</div>
            <p className="text-caption text-muted">
              Anchor offline Python worker JSONL spool files confined under <code>$KUBONA_STATE_DIR/spools</code> into the session ledger.
            </p>
            <div className="grid grid-cols-1 md:grid-cols-3 gap-2 items-end">
              <Field
                label="Run ID"
                placeholder="run_offline_001"
                value={spoolRunId}
                onChange={(e) => setSpoolRunId(e.target.value)}
              />
              <Field
                label="Spool file path"
                placeholder="spools/run_offline_001.jsonl"
                value={spoolPath}
                onChange={(e) => setSpoolPath(e.target.value)}
              />
              <Button size="compact" variant="secondary" pending={spoolBusy} disabled={!sessionId || !spoolPath.trim()} onClick={() => void handleSpoolIngest()}>
                Ingest Spool
              </Button>
            </div>
          </div>

          {notebookEntries.length === 0 ? (
            <EmptyState title="Campaign notebook is empty">
              Append the first observation or decision above to start the campaign&apos;s permanent research log.
            </EmptyState>
          ) : (
            <div className="space-y-2">
              {notebookEntries.map((entry) => (
                <div key={entry.entry_id} className="rounded-row border border-border bg-card p-3 space-y-1">
                  <div className="flex flex-wrap items-center justify-between gap-2 text-caption">
                    <div className="flex items-center gap-1.5">
                      <Badge tone="info">{entry.entry_type}</Badge>
                      <span className="font-semibold text-text">{entry.author}</span>
                    </div>
                    <span className="font-code text-muted">{entry.created_at ?? entry.entry_id.slice(0, 12)}</span>
                  </div>
                  <p className="text-body text-text">{entry.body}</p>
                  {Array.isArray(entry.evidence_run_ids) && entry.evidence_run_ids.length > 0 && (
                    <div className="text-caption font-code text-muted">
                      evidence: {entry.evidence_run_ids.join(', ')}
                    </div>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {bloodActive && (
        <div className="pt-2">
          <Suspense fallback={<div className="text-caption text-muted">Loading Blood 3D BB-[[72,12,6]] Tanner Lattice…</div>}>
            <LazyBloodShaderViewport defaultShader="bb72_tanner_lattice" compact />
          </Suspense>
        </div>
      )}
    </div>
  );
}
