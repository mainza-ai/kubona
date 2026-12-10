'use client';

import React from 'react';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import { formatUSD } from '@/lib/format-science';

export const PAPER_MISSION_STAGES = [
  'triage',
  'literature',
  'hypothesize',
  'preregister',
  'execute',
  'verify',
  'compose',
  'review',
  'revise',
  'signoff',
  'deposit',
] as const;

export interface RivalDiscriminatorSummary {
  experimentId: string;
  rivalA: string;
  rivalB: string;
  expectedBits: number;
  adjustedBits: number;
  estimatedUsd: number;
  simulatorTrustWarning?: string;
}

export interface DiscoveryObservatoryProps {
  missionId: string;
  domain: string;
  completedSteps: number;
  measuredSpendUsd: number;
  evidenceBasis?: string;
  eigSelection?: RivalDiscriminatorSummary | null;
  evidenceRunIds?: string[];
  onInspectRun?: (runId: string) => void;
}

/**
 * Data-bound Discovery Observatory (P5.1): renders real mission stage progression
 * (11-stage paper mission rail), EIG rival discriminator attribution, and clickable
 * provenance links to authoritative ledger runs. Zero synthetic telemetry.
 */
export function DiscoveryObservatory({
  missionId,
  domain,
  completedSteps,
  measuredSpendUsd,
  evidenceBasis,
  eigSelection,
  evidenceRunIds = [],
  onInspectRun,
}: DiscoveryObservatoryProps) {
  const isPaper = domain === 'paper';
  const stageIdx = Math.max(0, Math.min(PAPER_MISSION_STAGES.length, completedSteps));

  return (
    <section
      data-testid="discovery-observatory"
      aria-label={`Discovery Observatory for ${missionId}`}
      className="rounded-row border border-border bg-card p-3 space-y-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="text-label font-semibold text-text">Discovery Observatory</h4>
          <span className="font-mono text-caption text-muted">{missionId}</span>
          <ProvenanceBadge kind={evidenceBasis === 'ledger_jobs' ? 'measured' : 'unverified'} />
        </div>
        <div className="font-mono text-caption tabular-nums text-muted">
          settled spend {formatUSD(measuredSpendUsd)} · {completedSteps} measured step{completedSteps === 1 ? '' : 's'}
        </div>
      </div>

      {isPaper && (
        <ol
          aria-label="Paper mission stages"
          className="grid grid-cols-2 sm:grid-cols-4 lg:grid-cols-6 gap-1.5"
        >
          {PAPER_MISSION_STAGES.map((stage, idx) => {
            const done = idx < stageIdx;
            const current = idx === stageIdx && stageIdx < PAPER_MISSION_STAGES.length;
            const cls = done
              ? 'border-success-edge bg-success-wash text-success-ink'
              : current
                ? 'border-info-edge bg-info-wash text-info-ink'
                : 'border-border bg-surface text-muted';
            return (
              <li
                key={stage}
                data-stage={stage}
                data-state={done ? 'done' : current ? 'active' : 'pending'}
                className={`rounded-row border px-2 py-1 font-mono text-caption flex items-center justify-between gap-1 ${cls}`}
              >
                <span>{idx + 1}. {stage}</span>
                <span aria-hidden="true">{done ? '✓' : current ? '•' : ''}</span>
              </li>
            );
          })}
        </ol>
      )}

      {eigSelection && (
        <div
          data-testid="eig-discriminator-card"
          className="rounded-row border border-border bg-surface p-2.5 space-y-1"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-caption font-semibold text-text">
              Next EIG Discriminator: <span className="font-mono">{eigSelection.experimentId}</span>
            </span>
            <span className="font-mono text-caption tabular-nums text-info-ink">
              {eigSelection.adjustedBits.toFixed(3)} bits (raw {eigSelection.expectedBits.toFixed(3)}) · est. {formatUSD(eigSelection.estimatedUsd)}
            </span>
          </div>
          <p className="font-mono text-caption text-muted">
            Discriminates <strong className="text-text">{eigSelection.rivalA}</strong> vs{' '}
            <strong className="text-text">{eigSelection.rivalB}</strong>
          </p>
          {eigSelection.simulatorTrustWarning && (
            <p role="status" className="text-caption text-warning-ink">
              {eigSelection.simulatorTrustWarning}
            </p>
          )}
        </div>
      )}

      {evidenceRunIds.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-caption text-muted">Authoritative ledger runs:</span>
          {evidenceRunIds.map((rid) =>
            onInspectRun ? (
              <button
                key={rid}
                type="button"
                onClick={() => onInspectRun(rid)}
                className="rounded-capsule border border-border-strong bg-surface px-2 py-0.5 font-mono text-caption text-info-ink hover:bg-info-wash focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-info-ink"
              >
                {rid}
              </button>
            ) : (
              <span
                key={rid}
                className="rounded-capsule border border-border bg-surface px-2 py-0.5 font-mono text-caption text-text"
              >
                {rid}
              </span>
            ),
          )}
        </div>
      )}
    </section>
  );
}
