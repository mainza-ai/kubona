'use client';

import { useEffect, useMemo, useState } from 'react';
import {
  fetchFormalVerifications,
  fetchQecRuns,
  fetchSessionMissions,
  type FormalVerificationEntry,
  type MissionRecord,
  type QecRunRecord,
} from '@/lib/api';
import { fetchJobs, jobStatusLabel } from '@/domain/jobs';
import { asRecord } from '@/lib/guards';
import { num, str, summarizeJob } from '@/lib/measured-summary';
import type { CampaignState, Job } from '@/types';

/**
 * Preview Gallery receipt wiring.
 *
 * The gallery is a read-only catalog over evidence the ledger already holds:
 * completed jobs, formal-verification receipts, and authoritative QEC runs.
 * It joins those existing session endpoints client-side (no new server
 * projection) and never synthesizes a value: an absent source yields an empty
 * selection, which the widgets render as an honest empty state.
 *
 * Scope is campaign/session only (Q-66). Reads are session-scoped on the Go
 * edge, so this never crosses tenants; a refused read degrades to empty.
 */

export interface GalleryCircuit {
  /** Recorded circuit text (OpenQASM today; QIR if a backend ever serves it). */
  source: string;
  language: 'qasm' | 'qir';
  jobId: string;
  jobType: string;
  backend: string | null;
  completedAt: string | null;
  /** Recorded qubit count from job result or parsed from OpenQASM qreg/qubit declarations. */
  qubits: number | null;
  /** Recorded circuit depth from job result or computed conservatively from OpenQASM gates. */
  depth: number | null;
}

export interface GalleryMeasuredRow {
  type: string;
  text: string;
  at: string;
}

export interface GalleryConformalItem {
  jobId: string;
  jobType: string;
  estimate: number;
  ciLow: number;
  ciHigh: number;
  unit: string;
  label: string;
}

export interface GalleryQemAblation {
  jobId: string;
  method: string;
  backend: string;
  rawErrorMha: number | null;
  mitigatedErrorMha: number | null;
  powerGateVerdict: string | null;
}

export interface GalleryReceipts {
  loading: boolean;
  error: string | null;
  jobs: Job[];
  formal: FormalVerificationEntry[];
  qecRuns: QecRunRecord[];
  missions: MissionRecord[];
  circuit: GalleryCircuit | null;
  oversizedCircuit: { jobId: string; byteLength: number } | null;
  measuredRows: GalleryMeasuredRow[];
  conformalIntervals: GalleryConformalItem[];
  qemAblations: GalleryQemAblation[];
}

export const EMPTY_GALLERY_RECEIPTS: GalleryReceipts = {
  loading: false,
  error: null,
  jobs: [],
  formal: [],
  qecRuns: [],
  missions: [],
  circuit: null,
  oversizedCircuit: null,
  measuredRows: [],
  conformalIntervals: [],
  qemAblations: [],
};

const QASM_FIELDS = ['ansatz_qasm', 'circuit_qasm', 'qasm'] as const;
const QIR_FIELDS = ['qir', 'qir_code', 'qir_source'] as const;

function completedAt(job: Job): string {
  return typeof job.completed_at === 'string' ? job.completed_at : '';
}

function isCompleted(job: Job): boolean {
  return jobStatusLabel(job.status) === 'COMPLETED';
}

function parseQasmMetrics(source: string): { qubits: number | null; depth: number | null } {
  let qubits = 0;
  // OpenQASM 2.0: qreg q[4];   OpenQASM 3.0: qubit[4] q;
  for (const match of source.matchAll(/\bqreg\s+[A-Za-z_]\w*\s*\[\s*(\d+)\s*\]\s*;/g)) {
    qubits += Number.parseInt(match[1], 10) || 0;
  }
  for (const match of source.matchAll(/\bqubit\s*\[\s*(\d+)\s*\]\s+[A-Za-z_]\w*\s*;/g)) {
    qubits += Number.parseInt(match[1], 10) || 0;
  }
  // Compute per-qubit layer depth conservatively from non-directive statements.
  const qubitLayer = new Map<string, number>();
  let maxDepth = 0;
  for (const rawLine of source.split(/\r?\n/)) {
    const line = rawLine.replace(/\/\/.*$/, '').trim();
    if (
      !line ||
      /^(OPENQASM|include|qreg|creg|qubit|bit|gate|barrier|measure|reset|\{|\})\b/i.test(line)
    ) {
      continue;
    }
    const targets = [...line.matchAll(/\b([A-Za-z_][A-Za-z0-9_]*\s*\[\s*\d+\s*\])/g)].map((m) =>
      m[1].replace(/\s+/g, ''),
    );
    if (targets.length === 0) continue;
    let nextLayer = 1;
    for (const t of targets) {
      nextLayer = Math.max(nextLayer, (qubitLayer.get(t) ?? 0) + 1);
    }
    for (const t of targets) {
      qubitLayer.set(t, nextLayer);
    }
    if (nextLayer > maxDepth) maxDepth = nextLayer;
  }
  return {
    qubits: qubits > 0 ? qubits : null,
    depth: maxDepth > 0 ? maxDepth : null,
  };
}

/** Latest completed job that recorded a circuit, labelled by its real dialect. */
export function pickCircuitSource(jobs: Job[]): GalleryCircuit | null {
  let best: GalleryCircuit | null = null;
  for (const job of jobs) {
    if (!isCompleted(job)) continue;
    const result = asRecord(job.result_json);
    let source = '';
    let language: 'qasm' | 'qir' = 'qasm';
    for (const field of QIR_FIELDS) {
      const candidate = str(result[field]).trim();
      if (candidate) { source = candidate; language = 'qir'; break; }
    }
    if (!source) {
      for (const field of QASM_FIELDS) {
        const candidate = str(result[field]).trim();
        if (candidate) { source = candidate; language = 'qasm'; break; }
      }
    }
    if (!source) continue;
    const at = completedAt(job);
    if (best && (best.completedAt ?? '') >= at) continue;
    const parsed =
      language === 'qasm' && source.length <= 60000
        ? parseQasmMetrics(source)
        : { qubits: null, depth: null };
    const recordedQubits = num(result.n_qubits) ?? num(result.qubits) ?? num(result.num_qubits) ?? parsed.qubits;
    const recordedDepth = num(result.circuit_depth) ?? num(result.depth) ?? parsed.depth;
    best = {
      source,
      language,
      jobId: job.id,
      jobType: job.job_type,
      backend: str(result.backend) || str(result.resolved_backend) || str(result.measurement_backend) || null,
      completedAt: at || null,
      qubits: recordedQubits != null && recordedQubits > 0 ? Math.round(recordedQubits) : null,
      depth: recordedDepth != null && recordedDepth > 0 ? Math.round(recordedDepth) : null,
    };
  }
  if (best && best.source.length > 60000) {
    // Never truncate silently: a capped source is not the recorded artifact.
    return null;
  }
  return best;
}

/** Latest completed job per type, in the same shape Results Studio renders. */
export function measuredRowsFromJobs(jobs: Job[]): GalleryMeasuredRow[] {
  const latest = new Map<string, Job>();
  for (const job of jobs) {
    if (!isCompleted(job) || !job.result_json) continue;
    const prev = latest.get(job.job_type);
    if (!prev || completedAt(prev) < completedAt(job)) latest.set(job.job_type, job);
  }
  const rows: GalleryMeasuredRow[] = [];
  for (const [type, job] of latest) {
    const text = summarizeJob(job);
    if (text) rows.push({ type, text, at: completedAt(job) });
  }
  rows.sort((a, b) => a.type.localeCompare(b.type));
  return rows;
}

/** Newest first; keep every run (the widget summarizes and caps the list). */
export function orderQecRuns(runs: QecRunRecord[]): QecRunRecord[] {
  return [...runs].sort((a, b) => String(b.created_at ?? '').localeCompare(String(a.created_at ?? '')));
}

export function orderFormalReceipts(entries: FormalVerificationEntry[]): FormalVerificationEntry[] {
  return [...entries].sort((a, b) => String(b.timestamp ?? '').localeCompare(String(a.timestamp ?? '')));
}

export interface GalleryClaim {
  measured: boolean;
  energy: number | null;
  exact: number | null;
  deltaMha: number | null;
  uncertaintyMha: number | null;
  jobId: string | null;
  backend: string | null;
  chemicalAccuracy: boolean | null;
  claimable: boolean | null;
  provenanceHash: string | null;
  verdict: string | null;
}

/**
 * The campaign's primary measured claim. Reads only fields the campaign
 * records; a notebook-only campaign still yields the plan's energies, but the
 * `measured` flag stays false unless the measurement block says otherwise.
 */
export function summarizeClaim(campaign: CampaignState | null | undefined): GalleryClaim | null {
  if (!campaign) return null;
  const measurement = campaign.measurement;
  const notebook = campaign.notebook;
  const energy = num(measurement?.energy) ?? num(notebook?.quantum_energy) ?? null;
  const exact = num(measurement?.fci_exact_energy) ?? num(measurement?.energy_exact) ?? num(notebook?.classical_energy) ?? null;
  const delta = num(measurement?.delta_mha) ?? num(notebook?.delta_mha) ?? null;
  const uncertainty = num(measurement?.uncertainty_mha);
  if (energy === null && exact === null && delta === null) return null;
  return {
    measured: measurement?.measured === true,
    energy,
    exact,
    deltaMha: delta,
    uncertaintyMha: uncertainty,
    jobId: measurement?.job_id ? String(measurement.job_id) : null,
    backend: measurement?.backend ? String(measurement.backend) : null,
    chemicalAccuracy: typeof measurement?.chemical_accuracy === 'boolean'
      ? measurement.chemical_accuracy
      : (typeof notebook?.chemical_accuracy === 'boolean' ? notebook.chemical_accuracy : null),
    claimable: typeof measurement?.claimable === 'boolean' ? measurement.claimable : null,
    provenanceHash: notebook?.provenance_hash ?? null,
    verdict: notebook?.epistemic_verdict ?? null,
  };
}

/** Signed receipt for one job, if the campaign recorded one. */
export function receiptForJob(campaign: CampaignState | null | undefined, jobId: string | null) {
  if (!campaign || !jobId) return null;
  const ref = (campaign.result_receipts ?? []).find((r) => r.job_id === jobId);
  return ref?.result_receipt ?? null;
}

export function signedReceiptCount(campaign: CampaignState | null | undefined): number {
  return (campaign?.result_receipts ?? []).filter((r) => r.result_receipt?.signed === true).length;
}

export function detectOversizedCircuit(jobs: Job[]): { jobId: string; byteLength: number } | null {
  let latest: { jobId: string; byteLength: number; at: string } | null = null;
  for (const job of jobs) {
    if (!isCompleted(job)) continue;
    const result = asRecord(job.result_json);
    let source = '';
    for (const field of [...QIR_FIELDS, ...QASM_FIELDS]) {
      const candidate = str(result[field]).trim();
      if (candidate) { source = candidate; break; }
    }
    if (!source) continue;
    const at = completedAt(job);
    if (!latest || latest.at < at) {
      latest = { jobId: job.id, byteLength: source.length, at };
    }
  }
  return latest && latest.byteLength > 60000
    ? { jobId: latest.jobId, byteLength: latest.byteLength }
    : null;
}

export function extractConformalIntervals(jobs: Job[]): GalleryConformalItem[] {
  const out: GalleryConformalItem[] = [];
  for (const job of jobs) {
    if (!isCompleted(job)) continue;
    const r = asRecord(job.result_json);
    const ciLow = num(r.ci_low);
    const ciHigh = num(r.ci_high);
    const ler = num(r.ler);
    const shotsVal = num(r.shots);
    const isDistanceOnly = job.job_type === 'qec_code_eval' || job.job_type === 'qec_distance';
    if (ciLow != null && ciHigh != null && ler != null && !isDistanceOnly && (shotsVal == null || shotsVal > 0)) {
      out.push({
        jobId: job.id,
        jobType: job.job_type,
        estimate: ler,
        ciLow,
        ciHigh,
        unit: 'LER',
        label: str(r.code_name) || job.job_type,
      });
      continue;
    }
    const delta = num(r.delta_mha);
    const ci95 = num(r.ci95_mha);
    if (delta != null && ci95 != null) {
      out.push({
        jobId: job.id,
        jobType: job.job_type,
        estimate: delta,
        ciLow: delta - ci95,
        ciHigh: delta + ci95,
        unit: 'mHa',
        label: str(r.molecule) || job.job_type,
      });
    }
  }
  return out;
}

export function extractQemAblations(jobs: Job[]): GalleryQemAblation[] {
  const out: GalleryQemAblation[] = [];
  for (const job of jobs) {
    if (!isCompleted(job)) continue;
    const r = asRecord(job.result_json);
    const mitObj = asRecord(r.mitigation);
    const method = str(r.mitigation_method)
      || str(r.mitigation)
      || str(mitObj.method)
      || str(mitObj.strategy);
    if (!method) continue;
    const pg = asRecord(r.power_gate);
    out.push({
      jobId: job.id,
      method,
      backend: str(r.backend) || str(r.resolved_backend) || 'simulator',
      rawErrorMha: num(r.raw_delta_mha) ?? num(r.unmitigated_delta_mha) ?? num(mitObj.raw_delta_mha),
      mitigatedErrorMha: num(r.delta_mha) ?? num(r.mitigated_delta_mha) ?? num(mitObj.mitigated_delta_mha),
      powerGateVerdict: str(pg.verdict)
        || (typeof pg.power_ok === 'boolean' ? (pg.power_ok ? 'PASS' : 'UNDERPOWERED') : null)
        || (typeof pg.sufficient === 'boolean' ? (pg.sufficient ? 'PASS' : 'UNDERPOWERED') : null),
    });
  }
  return out;
}

async function loadReceipts(sessionId: string): Promise<Omit<GalleryReceipts, 'loading' | 'error'>> {
  const [jobs, formal, qecRuns, missions] = await Promise.all([
    fetchJobs(sessionId),
    fetchFormalVerifications(sessionId),
    fetchQecRuns({ session_id: sessionId, limit: 25 }),
    fetchSessionMissions(sessionId).catch(() => [] as MissionRecord[]),
  ]);
  return {
    jobs,
    formal: orderFormalReceipts(formal?.verifications ?? []),
    qecRuns: orderQecRuns(qecRuns),
    missions,
    circuit: pickCircuitSource(jobs),
    oversizedCircuit: detectOversizedCircuit(jobs),
    measuredRows: measuredRowsFromJobs(jobs),
    conformalIntervals: extractConformalIntervals(jobs),
    qemAblations: extractQemAblations(jobs),
  };
}

/**
 * Poll while the surface is visible so a job that settles updates the gallery
 * without a reload. Hidden tabs skip the fetch; the next visible tick catches
 * up. A failed read clears stale receipts and surfaces an explicit error banner.
 */
export function useGalleryReceipts(sessionId: string | null): GalleryReceipts {
  const [state, setState] = useState<{ sessionId: string | null; data: GalleryReceipts }>({
    sessionId: null,
    data: EMPTY_GALLERY_RECEIPTS,
  });

  useEffect(() => {
    if (!sessionId) return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const load = async () => {
      if (cancelled) return;
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        timer = setTimeout(load, 15000);
        return;
      }
      try {
        const next = await loadReceipts(sessionId);
        if (!cancelled) setState({ sessionId, data: { loading: false, error: null, ...next } });
      } catch (err) {
        const msg = err instanceof Error ? err.message : 'failed to read gallery receipts';
        if (!cancelled) setState({ sessionId, data: { ...EMPTY_GALLERY_RECEIPTS, error: msg } });
      }
      if (!cancelled) timer = setTimeout(load, 15000);
    };
    void load();
    return () => {
      cancelled = true;
      if (timer) clearTimeout(timer);
    };
  }, [sessionId]);

  if (!sessionId) return EMPTY_GALLERY_RECEIPTS;
  if (state.sessionId !== sessionId) return { ...EMPTY_GALLERY_RECEIPTS, loading: true };
  return state.data;
}

/** Structured summary counts for the header. */
export function useReceiptCounts(receipts: GalleryReceipts): {
  jobs: number;
  measuredRows: number;
  qecRuns: number;
  formal: number;
} {
  return useMemo(() => ({
    jobs: receipts.jobs.length,
    measuredRows: receipts.measuredRows.length,
    qecRuns: receipts.qecRuns.length,
    formal: receipts.formal.length,
  }), [receipts.jobs.length, receipts.measuredRows.length, receipts.qecRuns.length, receipts.formal.length]);
}
