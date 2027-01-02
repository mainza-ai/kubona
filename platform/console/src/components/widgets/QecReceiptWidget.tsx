'use client';

import React from 'react';
import { ShieldCheck } from 'lucide-react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { EmptyState } from '@/components/ui/EmptyState';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import type { QecRunRecord } from '@/lib/api';

function outcomeTone(outcome: string): 'success' | 'warning' | 'danger' | 'neutral' {
  const value = outcome.toLowerCase();
  if (value === 'supports') return 'success';
  if (value === 'contradicts' || value === 'refutes') return 'danger';
  if (value === 'inconclusive' || value === 'mixed') return 'warning';
  return 'neutral';
}

function pct(level: number | undefined): string {
  return typeof level === 'number' && Number.isFinite(level) ? `${(level * 100).toFixed(0)}%` : '';
}

/**
 * Authoritative QEC evidence from M1 `qec_runs`. A multi-domain campaign's
 * primary evidence is often a logical error rate, not a chemistry energy, so
 * the gallery renders the newest run with its code, distance proof status,
 * interval, decoder, and outcome — each bound to its `run_id`.
 */
export function QecReceiptWidget({
  runs,
  onOpenQec,
}: {
  runs: QecRunRecord[];
  onOpenQec?: () => void;
}) {
  if (runs.length === 0) {
    return (
      <div className="rounded-card border border-border bg-surface p-5 text-text space-y-3">
        <div className="flex items-center gap-2">
          <ShieldCheck className="w-4 h-4 text-accent-ink" />
          <h3 className="text-body-strong font-semibold text-text">QEC evidence</h3>
        </div>
        <EmptyState title="No authoritative QEC run is recorded for this campaign.">
          Runs appear here after a QEC experiment folds into `qec_runs`; no
          reference LER or template code is shown.
        </EmptyState>
        {onOpenQec && (
          <Button size="compact" variant="secondary" onClick={onOpenQec}>Open QEC Frontier</Button>
        )}
      </div>
    );
  }

  const latest = runs[0];
  const codes = new Set(runs.map((run) => `${run.code_family} [[${run.n},${run.k}]]`));
  const distance = typeof latest.d_proved === 'number' && latest.d_proved > 0
    ? `d = ${latest.d_proved} proved`
    : 'd not proved';

  return (
    <div data-provenance="measured" className="rounded-card border border-border bg-surface p-5 text-text space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
        <div className="flex items-center gap-2">
          <div className="p-2 rounded-row bg-soft-sky-wash border border-soft-sky-edge text-soft-sky-ink">
            <ShieldCheck className="w-5 h-5" />
          </div>
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-body-strong font-semibold text-text">QEC evidence</h3>
              <ProvenanceBadge kind="measured" detail="Authoritative qec_runs record." />
            </div>
            <p className="text-label text-muted">
              {runs.length} recorded run{runs.length === 1 ? '' : 's'} · {codes.size} code{codes.size === 1 ? '' : 's'}
            </p>
          </div>
        </div>
        <Badge tone={outcomeTone(latest.scientific_outcome)}>{latest.scientific_outcome || 'unclassified'}</Badge>
      </div>

      <dl className="grid grid-cols-2 md:grid-cols-4 gap-3 text-label">
        <div className="p-2.5 rounded-row bg-card border border-border">
          <dt className="text-muted text-caption">Code</dt>
          <dd data-metric className="font-mono text-body-strong font-semibold text-text">{latest.code_family}</dd>
          <dd className="text-caption text-faint font-mono">[[{latest.n},{latest.k}]] · {distance}</dd>
        </div>
        <div className="p-2.5 rounded-row bg-card border border-border">
          <dt className="text-muted text-caption">Logical error rate</dt>
          <dd data-metric className="font-mono text-body-strong font-semibold text-warning-ink">
            {latest.shots > 0 && typeof latest.logical_error_rate === 'number' ? latest.logical_error_rate.toFixed(4) : '—'}
          </dd>
          <dd className="text-caption text-faint font-mono">
            {latest.shots > 0 && typeof latest.ci_low === 'number' && typeof latest.ci_high === 'number'
              ? `[${latest.ci_low.toFixed(4)}, ${latest.ci_high.toFixed(4)}]${pct(latest.ci_level) ? ` @ ${pct(latest.ci_level)}` : ''}`
              : 'not applicable (no shots)'}
          </dd>
        </div>
        <div className="p-2.5 rounded-row bg-card border border-border">
          <dt className="text-muted text-caption">Decoder / noise</dt>
          <dd data-metric className="font-mono text-body-strong font-semibold text-info-ink">{latest.decoder}</dd>
          <dd className="text-caption text-faint font-mono">
            {latest.noise_model} · p={latest.p_physical} · {latest.rounds} rounds
          </dd>
        </div>
        <div className="p-2.5 rounded-row bg-card border border-border">
          <dt className="text-muted text-caption">Sample</dt>
          <dd data-metric className="font-mono text-body-strong font-semibold text-text">{latest.shots} shots</dd>
          <dd className="text-caption text-faint font-mono">{latest.errors} errors · {(latest.seeds ?? []).join(',') || 'seed not recorded'}</dd>
        </div>
      </dl>

      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3 text-caption font-code text-muted">
        <span>
          run <span className="text-text">{latest.run_id}</span>
          {latest.created_at ? <span className="text-faint"> · {latest.created_at}</span> : null}
        </span>
        <div className="flex items-center gap-2">
          <span>{latest.measurement_status} · {latest.execution_status}</span>
          {onOpenQec && (
            <Button size="compact" variant="ghost" onClick={onOpenQec}>Open QEC Frontier</Button>
          )}
        </div>
      </div>
    </div>
  );
}
