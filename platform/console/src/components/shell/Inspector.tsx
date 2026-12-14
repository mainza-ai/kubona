'use client';

import React, { useEffect, useRef, useState, type ReactNode } from 'react';
import type { CampaignState, Task, Job } from '@/types';
import type { WorkbenchObject } from '@/components/workbench/workbench-model';
import { cancelQuantumJob, createJobAnnotation, fetchJobAnnotations, jobStatusLabel, type JobAnnotationRecord } from '@/lib/api';
import { Button } from '@/components/ui/Button';
import { Field } from '@/components/ui/Forms';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import ConfirmDialog from '@/components/common/ConfirmDialog';

export type InspectorTab = 'details' | 'evidence' | 'jobs' | 'copilot';

const TABS: Array<{ id: InspectorTab; label: string }> = [
  { id: 'details', label: 'Details' },
  { id: 'evidence', label: 'Evidence' },
  { id: 'jobs', label: 'Jobs' },
  { id: 'copilot', label: 'Copilot' },
];
const MIN_WIDTH = 320;
const COPILOT_MIN_WIDTH = 360;
const MAX_WIDTH = 420;
const INSPECTOR_DEFAULT_WIDTH = 380;
const COPILOT_DEFAULT_WIDTH = 440;
const WIDTH_KEYS: Record<InspectorTab, string> = {
  details: 'kubona.inspector.width',
  evidence: 'kubona.inspector.evidence.width',
  jobs: 'kubona.inspector.jobs.width',
  copilot: 'kubona.copilot.width',
};

function readStoredWidth(tab: InspectorTab): number {
  const fallback = tab === 'copilot' ? COPILOT_DEFAULT_WIDTH : INSPECTOR_DEFAULT_WIDTH;
  if (typeof window === 'undefined' || !window.localStorage) return fallback;
  try {
    const raw = window.localStorage.getItem(WIDTH_KEYS[tab]);
    if (raw === null) return fallback;
    const stored = Number(raw);
    return Number.isFinite(stored) ? stored : fallback;
  } catch {
    return fallback;
  }
}

function num(value: unknown, digits = 5): string {
  return typeof value === 'number' && Number.isFinite(value) ? value.toFixed(digits) : 'UNVERIFIED';
}

function Fact({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0">
      <dt className="text-muted">{label}</dt>
      <dd className="m-0 min-w-0 font-mono text-text break-all">{value}</dd>
    </div>
  );
}

function JobAnnotationsPanel({ sessionId, jobId }: { sessionId: string; jobId: string }) {
  const [items, setItems] = useState<JobAnnotationRecord[]>([]);
  const [draft, setDraft] = useState('');
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    let live = true;
    void fetchJobAnnotations(sessionId, jobId).then((rows) => {
      if (live) setItems(rows);
    });
    return () => { live = false; };
  }, [sessionId, jobId]);

  const handleAdd = async () => {
    const text = draft.trim();
    if (!text) return;
    setSaving(true);
    setErr(null);
    const res = await createJobAnnotation(sessionId, jobId, text);
    setSaving(false);
    if (!res.ok) {
      setErr(res.error);
      return;
    }
    setDraft('');
    setItems((prev) => [res.annotation, ...prev]);
  };

  return (
    <div className="border-t border-border pt-3 space-y-2" data-testid="job-annotations-panel">
      <div className="text-label font-semibold text-text">Scientific Annotations ({items.length})</div>
      <div className="flex gap-1.5 items-center">
        <Field
          label="Add job annotation"
          hideLabel
          type="text"
          placeholder="Record a durable note on this run…"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); void handleAdd(); } }}
          className="flex-1 min-w-0"
        />
        <Button type="button" size="compact" variant="secondary" disabled={saving || !draft.trim()} onClick={() => void handleAdd()}>
          {saving ? 'Saving…' : 'Annotate'}
        </Button>
      </div>
      {err && <p role="alert" className="text-label text-danger-ink">{err}</p>}
      {items.length > 0 && (
        <ul className="space-y-1.5 text-label">
          {items.map((a) => (
            <li key={a.annotation_id} className="rounded-control border border-border bg-card px-2 py-1.5 space-y-0.5">
              <div className="text-text">{a.body}</div>
              <div className="font-mono text-caption text-muted">{a.author} · {a.status}</div>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

export const Inspector = React.memo(function Inspector({
  open, tab, onTab, onClose, campaign, selectedObject, jobs, tasks = [], jobsStatus = 'ready', jobsError = null, onRefreshJobs, onCreateTask, onTaskStatus, copilot, expanded = false, onOpenObject, onFocusObject, onFocusJob, onRemoveObject,
}: {
  open: boolean;
  tab: InspectorTab;
  onTab: (tab: InspectorTab) => void;
  onClose: () => void;
  campaign: CampaignState | null;
  selectedObject: WorkbenchObject | null;
  jobs: Job[];
  tasks?: Task[];
  onCreateTask?: (object: WorkbenchObject) => void;
  onTaskStatus?: (taskId: string, status: 'open' | 'done') => void;
  jobsStatus?: 'idle' | 'loading' | 'ready' | 'stale' | 'refused';
  jobsError?: string | null;
  onRefreshJobs?: () => void;
  onFocusJob?: (job: Job) => void;
  copilot: ReactNode;
  expanded?: boolean;
  onOpenObject?: (object: WorkbenchObject) => void;
  onFocusObject?: (object: WorkbenchObject) => void;
  onRemoveObject?: (object: WorkbenchObject) => void;
}) {
  const [widths, setWidths] = useState<Record<InspectorTab, number>>(() => ({
    details: readStoredWidth('details'),
    evidence: readStoredWidth('evidence'),
    jobs: readStoredWidth('jobs'),
    copilot: readStoredWidth('copilot'),
  }));
  const [cancelJobId, setCancelJobId] = useState<string | null>(null);
  const [viewportWidth, setViewportWidth] = useState(() => (
    typeof window === 'undefined' ? 1440 : window.innerWidth
  ));
  const drag = useRef<{ x: number; width: number } | null>(null);
  const width = widths[tab];
  const minWidth = tab === 'copilot' ? COPILOT_MIN_WIDTH : MIN_WIDTH;
  const baseMax = tab === 'copilot'
    ? Math.min(760, Math.max(420, Math.round(viewportWidth * 0.55)))
    : MAX_WIDTH;
  const expandedMax = tab === 'copilot'
    ? Math.min(900, Math.max(640, Math.round(viewportWidth * 0.72)))
    : 700;
  const maxWidth = expanded ? expandedMax : baseMax;
  const defaultWidth = tab === 'copilot' ? COPILOT_DEFAULT_WIDTH : INSPECTOR_DEFAULT_WIDTH;
  const effectiveWidth = Math.min(maxWidth, Math.max(minWidth, expanded ? Math.max(width, 640) : width));
  const setWidth = (value: number) => {
    setWidths((previous) => ({ ...previous, [tab]: value }));
  };

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onResize = () => setViewportWidth(window.innerWidth);
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);

  useEffect(() => {
    if (typeof window === 'undefined' || !window.localStorage) return;
    try {
      window.localStorage.setItem(WIDTH_KEYS[tab], String(Math.round(Math.min(maxWidth, Math.max(minWidth, width)))));
    } catch { /* storage denied */ }
  }, [tab, width, minWidth, maxWidth]);

  if (!open) return null;
  const anchor = campaign?.classical_anchor;
  const epistemics = campaign?.epistemics;
  const notebook = campaign?.notebook;

  return (
    <>
      <div aria-hidden onClick={onClose} className="fixed inset-0 z-40 bg-black/60 lg:hidden" />
      <aside
        aria-label="Inspector"
        style={{ '--inspector-width': `${effectiveWidth}px` } as React.CSSProperties}
        className="fixed inset-y-0 right-0 z-50 flex w-full shrink-0 flex-col overflow-hidden border-l border-border bg-chrome shadow-[var(--shadow-float)] lg:static lg:z-auto lg:w-[var(--inspector-width)]"
      >
        <div
          role="separator"
          aria-orientation="vertical"
          aria-label={tab === 'copilot' ? 'Resize Copilot' : 'Resize inspector'}
          aria-valuemin={minWidth}
          aria-valuemax={maxWidth}
          aria-valuenow={Math.round(effectiveWidth)}
          aria-valuetext={`${Math.round(effectiveWidth)} pixels`}
          tabIndex={0}
          title="Drag to resize; double-click to reset; Home/End for min/max"
          onPointerDown={(event) => {
            event.currentTarget.setPointerCapture(event.pointerId);
            drag.current = { x: event.clientX, width };
          }}
          onPointerMove={(event) => {
            if (!drag.current) return;
            setWidth(Math.min(maxWidth, Math.max(minWidth, drag.current.width + (drag.current.x - event.clientX))));
          }}
          onPointerUp={() => { drag.current = null; }}
          onPointerCancel={() => { drag.current = null; }}
          onDoubleClick={() => setWidth(defaultWidth)}
          onKeyDown={(event) => {
            if (event.key === 'ArrowLeft') setWidth(Math.min(maxWidth, width + 16));
            if (event.key === 'ArrowRight') setWidth(Math.max(minWidth, width - 16));
            if (event.key === 'Home') setWidth(minWidth);
            if (event.key === 'End') setWidth(maxWidth);
          }}
          className="group absolute inset-y-0 left-0 hidden w-2 cursor-col-resize bg-transparent hover:bg-accent/30 focus-visible:bg-accent/40 focus-visible:outline-none lg:block"
        >
          <span aria-hidden className="absolute inset-y-0 left-1/2 w-px -translate-x-1/2 bg-border group-hover:bg-accent/70" />
        </div>
        <header className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2 min-w-0">
          <div role="tablist" aria-label="Inspector sections" className="flex min-w-0 flex-1 flex-wrap items-center gap-1">
            {TABS.map((item) => (
              <button
                key={item.id}
                type="button"
                role="tab"
                aria-selected={tab === item.id}
                onClick={() => onTab(item.id)}
                className={`rounded-control-compact px-2 py-1 text-[12px] font-medium whitespace-nowrap ${tab === item.id ? 'bg-lit-soft text-text' : 'text-muted hover:bg-fill hover:text-text'}`}
              >
                {item.label}
              </button>
            ))}
          </div>
          {tab === 'copilot' && effectiveWidth >= 420 && (
            <div role="group" aria-label="Copilot width presets" className="flex shrink-0 items-center gap-1">
              <Button type="button" size="compact" variant="ghost" onClick={() => setWidth(420)} title="Narrow Copilot">Narrow</Button>
              <Button type="button" size="compact" variant="ghost" onClick={() => setWidth(640)} title="Wide Copilot">Wide</Button>
              <Button type="button" size="compact" variant="ghost" onClick={() => setWidth(defaultWidth)} title="Reset Copilot width">Reset</Button>
            </div>
          )}
          <button type="button" onClick={onClose} aria-label="Close inspector" className="shrink-0 rounded-control-compact px-2 py-1 text-[12px] text-muted hover:bg-fill hover:text-text">Close</button>
        </header>

        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-4 text-label-secondary">
          {tab === 'details' && (
            <section role="tabpanel" aria-label="Details" className="space-y-4">
              {selectedObject ? (
                <>
                  <div>
                    <div className="text-[12px] uppercase tracking-wide text-faint">{selectedObject.label}</div>
                    <h2 className="mt-1 text-body-large font-semibold text-text">{selectedObject.title}</h2>
                    <p className="mt-1 text-[12px] leading-relaxed text-muted">{selectedObject.detail}</p>
                  </div>
                  <dl className="space-y-2 text-[12px]">{selectedObject.facts.map((fact) => <Fact key={fact.label} label={fact.label} value={fact.value} />)}</dl>
                  {selectedObject.ref?.domain === 'job' && (() => {
                    const matchedJob = jobs.find((j) => j.id === selectedObject.ref!.id);
                    if (!matchedJob?.result_json) return null;
                    let r: Record<string, unknown> | null = null;
                    try {
                      r = typeof matchedJob.result_json === 'object'
                        ? (matchedJob.result_json as Record<string, unknown>)
                        : (JSON.parse(String(matchedJob.result_json)) as Record<string, unknown>);
                    } catch { r = null; }
                    if (!r) return null;
                    const extraFacts: Array<{ label: string; value: string }> = [];
                    const molLabel = String(r.molecule_label ?? r.label ?? r.molecule ?? '').trim();
                    if (molLabel) extraFacts.push({ label: 'Molecule', value: molLabel });
                    if (typeof r.casci_delta_mha === 'number' && Number.isFinite(r.casci_delta_mha)) {
                      extraFacts.push({ label: 'Active-space CASCI Δ', value: `${Math.round(r.casci_delta_mha * 1000) / 1000} mHa` });
                    }
                    if (typeof r.full_fci_delta_mha === 'number' && Number.isFinite(r.full_fci_delta_mha)) {
                      extraFacts.push({ label: 'Full-FCI Δ', value: `${Math.round(r.full_fci_delta_mha * 1000) / 1000} mHa` });
                    }
                    if (typeof r.z_below_fci === 'number' && Number.isFinite(r.z_below_fci)) {
                      extraFacts.push({ label: 'Variational z (below FCI)', value: `${Math.round(r.z_below_fci * 100) / 100}σ` });
                    }
                    const countsMap = r.counts_by_term;
                    if (countsMap && typeof countsMap === 'object' && !Array.isArray(countsMap)) {
                      extraFacts.push({ label: 'QWC measurement groups', value: String(Object.keys(countsMap as Record<string, unknown>).length) });
                    }
                    const qasm = typeof r.circuit_qasm === 'string' ? r.circuit_qasm : (typeof r.qasm === 'string' ? r.qasm : '');
                    if (extraFacts.length === 0 && !qasm) return null;
                    return (
                      <div className="space-y-2 border-t border-border pt-2" data-testid="inspector-job-science-facts">
                        {extraFacts.length > 0 && (
                          <dl className="space-y-1.5 text-caption">
                            {extraFacts.map((f) => <Fact key={f.label} label={f.label} value={f.value} />)}
                          </dl>
                        )}
                        {qasm && (
                          <details className="rounded-chip border border-border bg-surface px-2 py-1 text-caption">
                            <summary className="cursor-pointer font-code text-muted">OpenQASM ({qasm.length} bytes)</summary>
                            <pre className="mt-1 max-h-40 overflow-auto font-code text-label-secondary">{qasm.slice(0, 1200)}</pre>
                          </details>
                        )}
                      </div>
                    );
                  })()}
                  {selectedObject.basis && <p className="k-inspector-basis">{selectedObject.basis}</p>}
                  {selectedObject.sources?.length ? (
                    <div>
                      <div className="k-inspector-section-label">Sources</div>
                      <ul className="k-inspector-sources">
                        {selectedObject.sources.map((source) => (
                          <li key={source.label}>
                            {source.url
                              ? <a href={source.url} target="_blank" rel="noreferrer">{source.label}</a>
                              : source.label}
                          </li>
                        ))}
                      </ul>
                    </div>
                  ) : null}
                  {selectedObject.ref && <p className="font-mono text-[12px] text-faint">{selectedObject.ref.domain}:{selectedObject.ref.id}</p>}
                  <div className="flex flex-wrap gap-2 pt-1">
                    {onOpenObject && <Button type="button" size="compact" onClick={() => onOpenObject(selectedObject)}>Open</Button>}
                    {onFocusObject && <Button type="button" size="compact" variant="ghost" onClick={() => onFocusObject(selectedObject)}>Focus</Button>}
                    {onRemoveObject && <Button type="button" size="compact" variant="ghost" onClick={() => onRemoveObject(selectedObject)}>Remove from canvas</Button>}
                    {onCreateTask && selectedObject.kind !== 'task' && selectedObject.ref && (
                      <Button type="button" size="compact" variant="ghost" onClick={() => onCreateTask(selectedObject)}>Create task</Button>
                    )}
                    {onTaskStatus && selectedObject.kind === 'task' && selectedObject.ref && (() => {
                      const task = tasks.find((item) => item.id === selectedObject.ref!.id);
                      if (!task) return null;
                      const next = task.status === 'done' ? 'open' : 'done';
                      return <Button type="button" size="compact" variant="ghost" onClick={() => onTaskStatus(task.id, next)}>{next === 'done' ? 'Mark done' : 'Reopen task'}</Button>;
                    })()}
                  </div>
                  {selectedObject.ref?.domain === 'job' && campaign?.session_id && (
                    <JobAnnotationsPanel sessionId={campaign.session_id} jobId={selectedObject.ref.id} />
                  )}
                </>
              ) : campaign ? (
                <>
                  <h2 className="text-body-large font-semibold text-text">{campaign.target_system || 'Campaign'}</h2>
                  <p className="text-[12px] leading-relaxed text-muted">{campaign.research_goal || 'No research goal recorded.'}</p>
                  <dl className="space-y-2 text-[12px]">
                    <Fact label="Epistemic state" value={epistemics?.status || 'UNVERIFIED'} />
                    <Fact label="Hypothesis" value={campaign.hypothesis_id || 'not recorded'} />
                    <Fact label="Backend" value={campaign.quantum_factors?.recommended_backend || 'not chosen'} />
                    <Fact label="Anchor" value={anchor?.anchor_computed ? anchor.method : 'not computed'} />
                  </dl>
                </>
              ) : <p className="text-[12px] text-muted">No campaign selected.</p>}
            </section>
          )}

          {tab === 'evidence' && (
            <section role="tabpanel" aria-label="Evidence" className="space-y-4 text-[12px]">
              {campaign ? (
                <>
                  <div data-provenance={epistemics ? 'measured' : undefined}>
                    <div className="flex items-center gap-2 text-[12px] uppercase tracking-wide text-faint">
                      <span>Epistemic state</span>
                      {epistemics && <ProvenanceBadge kind="measured" detail="Evaluated claim record." />}
                    </div>
                    <p className="mt-1 leading-relaxed text-text">{epistemics?.statement || 'No evaluated claim yet.'}</p>
                    <p className="mt-1 text-muted">{epistemics?.status || 'UNVERIFIED'}</p>
                  </div>
                  <dl data-provenance={epistemics || anchor?.anchor_computed ? 'measured' : undefined} className="space-y-2">
                    <Fact label="Corroborated α" value={typeof epistemics?.alpha_corroborated === 'number' && epistemics.alpha_corroborated >= 0 ? num(epistemics.alpha_corroborated, 3) : 'unmeasured'} />
                    <Fact label="Contested β" value={typeof epistemics?.beta_contested === 'number' && epistemics.beta_contested >= 0 ? num(epistemics.beta_contested, 3) : 'unmeasured'} />
                    <Fact label="Unverified γ" value={typeof epistemics?.gamma_unverified === 'number' && epistemics.gamma_unverified >= 0 ? num(epistemics.gamma_unverified, 3) : 'unmeasured'} />
                    <Fact label="FCI anchor" value={`${num(anchor?.fci_exact_energy)} Ha`} />
                    <Fact label="VQE" value={`${num(anchor?.vqe_expectation_energy)} Ha`} />
                    <Fact label="Δ" value={`${num(anchor?.discrepancy_mha, 2)} mHa`} />
                    <Fact label="Provenance" value={notebook?.provenance_hash || 'not recorded'} />
                  </dl>
                  {(epistemics?.sources?.length ?? 0) > 0 && (
                    <div className="min-w-0">
                      <div className="text-[12px] uppercase tracking-wide text-faint">Sources</div>
                      <ul className="mt-1 space-y-1 font-mono text-label-secondary break-all">
                        {epistemics!.sources.map((source) => <li key={source} className="min-w-0">{source}</li>)}
                      </ul>
                    </div>
                  )}
                </>
              ) : <p className="text-muted">No campaign evidence.</p>}
            </section>
          )}

          {tab === 'jobs' && (
            <section role="tabpanel" aria-label="Jobs" className="space-y-2">
              {jobsError && (
                <div role="alert" className="rounded-row border border-[color-mix(in_srgb,var(--color-warning)_35%,transparent)] bg-[color-mix(in_srgb,var(--color-warning)_12%,var(--color-surface))] p-2.5 text-[12px] text-warning">
                  <p>Jobs unavailable: {jobsError}</p>
                  {onRefreshJobs && <button type="button" onClick={onRefreshJobs} className="mt-1 underline underline-offset-2">Retry</button>}
                </div>
              )}
              {!jobsError && jobs.length === 0 ? <p className="text-[12px] text-muted">{jobsStatus === 'loading' ? 'Loading jobs…' : 'No jobs recorded for this campaign.'}</p> : jobs.map((job) => {
                const statusStr = jobStatusLabel(job.status);
                const isActive = statusStr === 'QUEUED' || statusStr === 'RUNNING';
                const parsedRes = (() => {
                  if (!job.result_json) return null;
                  if (typeof job.result_json === 'object') return job.result_json as Record<string, unknown>;
                  try { return JSON.parse(String(job.result_json)) as Record<string, unknown>; } catch { return null; }
                })();
                const errText = typeof parsedRes?.error === 'string' && parsedRes.error.trim()
                  ? parsedRes.error.trim()
                  : typeof parsedRes?.error_message === 'string' && parsedRes.error_message.trim()
                    ? parsedRes.error_message.trim()
                    : null;
                const costUsd = typeof parsedRes?.actual_usd === 'number' && Number.isFinite(parsedRes.actual_usd)
                  ? parsedRes.actual_usd
                  : null;
                const content = (
                  <>
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-mono text-label-secondary">{job.job_type || 'job'}</span>
                      <span className={statusStr === 'FAILED' ? 'text-danger-ink font-semibold' : 'text-muted'}>{statusStr}</span>
                    </div>
                    <div className="mt-1 flex items-center justify-between gap-2 font-mono text-faint">
                      <span>{job.id.slice(0, 12)}</span>
                      {costUsd !== null && <span>${costUsd.toFixed(2)}</span>}
                    </div>
                    <div className="mt-1 text-faint">created {job.created_at || 'unknown'}{job.completed_at ? ` · completed ${job.completed_at}` : ''}</div>
                    {errText && <div className="mt-1 text-danger-ink break-words line-clamp-2">{errText}</div>}
                  </>
                );
                return (
                  <div key={job.id} className="rounded-row border border-border bg-fill p-2.5 text-[12px] space-y-1.5">
                    {onFocusJob ? (
                      <button
                        type="button"
                        data-testid={`inspector-job-${job.id}`}
                        onClick={() => onFocusJob(job)}
                        title="Focus this job card on the workbench canvas"
                        className="w-full text-start hover:opacity-90 transition-opacity"
                      >
                        {content}
                      </button>
                    ) : (
                      <div>{content}</div>
                    )}
                    {isActive && (
                      <div className="pt-1 border-t border-border flex justify-end">
                        <Button
                          type="button"
                          size="compact"
                          variant="ghost"
                          onClick={() => setCancelJobId(job.id)}
                        >
                          Cancel job
                        </Button>
                      </div>
                    )}
                  </div>
                );
              })}
            </section>
          )}

          {tab === 'copilot' && <section role="tabpanel" aria-label="Copilot" className="h-full">{copilot}</section>}
        </div>
      </aside>
      <ConfirmDialog
        open={cancelJobId !== null}
        title="Cancel this job?"
        body="Cancellation is final for queued work and requests a vendor cancel for a dispatched job; measured usage is still settled. The job row stays in the ledger."
        confirmLabel="Confirm cancel"
        danger
        onCancel={() => setCancelJobId(null)}
        onConfirm={async () => {
          const id = cancelJobId;
          setCancelJobId(null);
          if (id) {
            await cancelQuantumJob(id, 'cancelled from Inspector');
            onRefreshJobs?.();
          }
        }}
      />
    </>
  );
});
