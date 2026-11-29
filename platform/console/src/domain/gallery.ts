'use client';

import { useEffect, useMemo, useState } from 'react';
import { fetchFormalVerifications, fetchQecRuns, type FormalVerificationEntry, type QecRunRecord } from '@/lib/api';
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
}

export interface GalleryMeasuredRow {
  type: string;
  text: string;
  at: string;
}

export interface GalleryReceipts {
  loading: boolean;
  jobs: Job[];
  formal: FormalVerificationEntry[];
  qecRuns: QecRunRecord[];
  circuit: GalleryCircuit | null;
  measuredRows: GalleryMeasuredRow[];
}

export const EMPTY_GALLERY_RECEIPTS: GalleryReceipts = {
  loading: false,
  jobs: [],
  formal: [],
  qecRuns: [],
  circuit: null,
  measuredRows: [],
};

const QASM_FIELDS = ['ansatz_qasm', 'circuit_qasm', 'qasm'] as const;
const QIR_FIELDS = ['qir', 'qir_code', 'qir_source'] as const;

function completedAt(job: Job): string {
  return typeof job.completed_at === 'string' ? job.completed_at : '';
}

function isCompleted(job: Job): boolean {
  return jobStatusLabel(job.status) === 'COMPLETED';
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
    best = {
      source,
      language,
      jobId: job.id,
      jobType: job.job_type,
      backend: str(result.backend) || str(result.resolved_backend) || str(result.measurement_backend) || null,
      completedAt: at || null,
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

async function loadReceipts(sessionId: string): Promise<Omit<GalleryReceipts, 'loading'>> {
  const [jobs, formal, qecRuns] = await Promise.all([
    fetchJobs(sessionId),
    fetchFormalVerifications(sessionId),
    fetchQecRuns({ session_id: sessionId, limit: 25 }),
  ]);
  return {
    jobs,
    formal: orderFormalReceipts(formal?.verifications ?? []),
    qecRuns: orderQecRuns(qecRuns),
    circuit: pickCircuitSource(jobs),
    measuredRows: measuredRowsFromJobs(jobs),
  };
}

/**
 * Poll while the surface is visible so a job that settles updates the gallery
 * without a reload. Hidden tabs skip the fetch; the next visible tick catches
 * up. A failed read clears the receipts rather than keeping stale numbers.
 */
export function useGalleryReceipts(sessionId: string | null): GalleryReceipts {
  // State is keyed by session so a session change reads as "loading" without a
  // synchronous setState inside the effect (React's cascading-render rule).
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
        if (!cancelled) setState({ sessionId, data: { loading: false, ...next } });
      } catch {
        if (!cancelled) setState({ sessionId, data: { ...EMPTY_GALLERY_RECEIPTS } });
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
