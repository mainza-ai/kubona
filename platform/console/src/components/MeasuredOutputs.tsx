'use client';

import React, { useEffect, useMemo, useState } from 'react';
import { fetchJobs, jobStatusLabel } from '@/domain/jobs';
import { subscribeInvalidation } from '@/lib/invalidation';
import { summarizeJob } from '@/lib/measured-summary';
import { classifyJobTargetScope, type CampaignTargetScope } from '@/lib/target-scope';
import { JobProgress } from './common/JobProgress';
import { ProvenanceBadge } from './common/ProvenanceBadge';
import { Button } from '@/components/ui/Button';
import type { Job } from '@/types';

// MeasuredOutputs: the job-result wiring. Notebook energies describe the
// plan; this table describes what actually ran, latest completed job per
// type, each figure bound to its job id. Empty sessions say so.
export interface MeasuredOutputsProps {
  sessionId: string | null;
  targetScope?: CampaignTargetScope;
}

export function MeasuredOutputs({ sessionId, targetScope }: MeasuredOutputsProps) {
  const [rows, setRows] = useState<Array<{ type: string; text: string; at: string; jobId: string }> | null>(null);
  const [excludedCount, setExcludedCount] = useState(0);
  // S8b/c: in-flight jobs render live progress (JobProgress polls the
  // record); completed jobs keep the measured table below. Active IDs
  // derive from the same fetch — one source, no second listing.
  const [activeIds, setActiveIds] = useState<string[] | null>(null);

  const scopeKey = useMemo(
    () =>
      JSON.stringify([
        targetScope?.targetMolecule ?? null,
        targetScope?.molecularFormula ?? null,
        targetScope?.targetSystem ?? null,
        targetScope?.researchGoal ?? null,
        targetScope?.anchorFci ?? null,
      ]),
    [
      targetScope?.targetMolecule,
      targetScope?.molecularFormula,
      targetScope?.targetSystem,
      targetScope?.researchGoal,
      targetScope?.anchorFci,
    ]
  );

  // Reset during render on session or scope change (same key-change pattern):
  // measured rows belong to exactly one scoped session — stale rows must not
  // render while the new session's jobs load.
  const [prevSessionKey, setPrevSessionKey] = useState<string>(`${sessionId ?? ''}::${scopeKey}`);
  const currentSessionKey = `${sessionId ?? ''}::${scopeKey}`;
  if (prevSessionKey !== currentSessionKey) {
    setPrevSessionKey(currentSessionKey);
    setRows(null);
    setExcludedCount(0);
    setActiveIds(null);
  }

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
      const jobs = await fetchJobs(sessionId);
      if (cancelled) return;
      const nextActiveIds = jobs
        .filter((j) => {
          const st = jobStatusLabel(j.status);
          if (st !== 'QUEUED' && st !== 'RUNNING') return false;
          return classifyJobTargetScope(j, targetScope).matches;
        })
        .map((j) => j.id);
      setActiveIds(nextActiveIds);
      const latest = new Map<string, Job>();
      let offTarget = 0;
      for (const j of jobs) {
        // R7: status is the gate, not timestamp presence — FAILED jobs
        // carry completed_at too and must never render as measured.
        if (jobStatusLabel(j.status) !== 'COMPLETED' || !j.result_json) continue;
        if (!classifyJobTargetScope(j, targetScope).matches) {
          offTarget += 1;
          continue;
        }
        const prev = latest.get(j.job_type);
        if (!prev || (prev.completed_at ?? '') < (j.completed_at ?? '')) latest.set(j.job_type, j);
      }
      const out: Array<{ type: string; text: string; at: string; jobId: string }> = [];
      for (const [type, job] of latest) {
        const text = summarizeJob(job);
        if (text) out.push({ type, text, at: job.completed_at ?? '', jobId: job.id });
      }
      out.sort((a, b) => a.type.localeCompare(b.type));
      setExcludedCount(offTarget);
      setRows(out);
      // Only poll while jobs are actively queued/running; settled sessions
      // refresh strictly via SSE invalidation events (zero idle polling).
      if (nextActiveIds.length > 0) {
        timer = setTimeout(load, 4000);
      }
    };
    void load();
    const unsub = subscribeInvalidation(['jobs', 'campaign'], () => {
      if (timer) {
        clearTimeout(timer);
        timer = null;
      }
      void load();
    });
    return () => {
      cancelled = true;
      unsub();
      if (timer) clearTimeout(timer);
    };
  }, [sessionId, scopeKey, targetScope]);

  if (!sessionId) return null;

  return (
    <MeasuredOutputsList
      rows={rows}
      activeIds={activeIds}
      excludedCount={excludedCount}
      sessionId={sessionId}
    />
  );
}

export interface MeasuredOutputsListProps {
  rows: Array<{ type: string; text: string; at: string; jobId?: string }> | null;
  activeIds?: string[] | null;
  excludedCount?: number;
  sessionId?: string | null;
  title?: string;
  description?: string;
  onOpenResults?: () => void;
}

/**
 * Presentational measured-outputs card. Results Studio supplies its own
 * polling; the Preview Gallery passes rows it already joined, so the same
 * summary is rendered without a second jobs fetch.
 */
export function MeasuredOutputsList({
  rows,
  activeIds = null,
  excludedCount = 0,
  sessionId = null,
  title = 'Measured outputs',
  description = 'Latest completed job per type — what ran, not what was planned. Notebook energies describe the plan.',
  onOpenResults,
}: MeasuredOutputsListProps) {
  return (
    <div data-provenance="measured" className="rounded-card border border-border bg-surface p-4 space-y-2">
      <div className="flex items-center gap-2">
        <div className="text-label font-semibold text-text">{title}</div>
        <ProvenanceBadge kind="measured" detail="Latest completed job per type." />
        {excludedCount > 0 && (
          <span className="ml-auto rounded-[var(--radius-inset)] border border-border bg-fill px-2 py-0.5 text-caption font-code text-muted">
            {`${excludedCount} off-target job${excludedCount === 1 ? '' : 's'} excluded`}
          </span>
        )}
      </div>
      <p className="text-[12px] text-muted">{description}</p>
      {rows === null && <p className="text-[12px] font-code text-muted">Loading job outputs…</p>}
      {rows !== null && rows.length === 0 && (
        <p className="text-[12px] font-code text-muted">No completed jobs yet — measured outputs appear here.</p>
      )}
      {activeIds !== null && activeIds.length > 0 && (
        <div className="space-y-1.5">
          {activeIds.map((id) => (
            <JobProgress key={id} jobId={id} sessionId={sessionId ?? ''} />
          ))}
        </div>
      )}
      {rows !== null && rows.length > 0 && (
        <ul className="space-y-1.5">
          {rows.map((r) => (
            <li
              key={r.type}
              className="flex items-baseline justify-between gap-3 rounded-control-compact bg-fill border border-border px-2.5 py-1.5"
            >
              <span className="text-[12px] font-code text-info-ink shrink-0">{r.type}</span>
              <span data-metric className="text-[12px] font-code text-label-secondary text-right">
                {r.text}
                {r.jobId ? <span className="block text-caption text-muted">job {r.jobId.slice(0, 8)}</span> : null}
              </span>
            </li>
          ))}
        </ul>
      )}
      {rows !== null && rows.length === 0 && onOpenResults && (
        <Button size="compact" variant="secondary" onClick={onOpenResults}>Open Results Studio</Button>
      )}
    </div>
  );
}
