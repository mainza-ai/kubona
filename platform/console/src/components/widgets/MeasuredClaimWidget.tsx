'use client';

import React from 'react';
import { Activity } from 'lucide-react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { EmptyState } from '@/components/ui/EmptyState';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import { receiptForJob, signedReceiptCount, summarizeClaim } from '@/domain/gallery';
import type { CampaignState } from '@/types';

function fmt(v: number | null, digits: number, unit: string): string {
  return typeof v === 'number' && Number.isFinite(v) ? `${v.toFixed(digits)} ${unit}` : 'not recorded';
}

/**
 * The campaign's primary measured claim, bound to the job and receipt that
 * produced it. Plan values (notebook) render as PROPOSED, never MEASURED.
 */
export function MeasuredClaimWidget({
  campaign,
  onOpenResults,
  onLaunchExperiment,
}: {
  campaign: CampaignState | null;
  onOpenResults?: () => void;
  onLaunchExperiment?: () => void;
}) {
  const claim = summarizeClaim(campaign);
  const receipt = receiptForJob(campaign, claim?.jobId ?? null);
  const signed = signedReceiptCount(campaign);

  if (!claim) {
    return (
      <div className="rounded-card border border-border bg-surface p-5 text-text space-y-3">
        <div className="flex items-center gap-2">
          <Activity className="w-4 h-4 text-accent-ink" />
          <h3 className="text-body-strong font-semibold text-text">Measured claim</h3>
        </div>
        <EmptyState title="No measured claim is recorded for this campaign.">
          The claim card appears when a job folds a measured energy (or a
          notebook records one); no template value is shown.
        </EmptyState>
        <div className="flex flex-wrap gap-2">
          {onLaunchExperiment && (
            <Button size="compact" variant="secondary" onClick={onLaunchExperiment}>
              Launch an experiment
            </Button>
          )}
          {onOpenResults && (
            <Button size="compact" variant="ghost" onClick={onOpenResults}>
              Open Results Studio
            </Button>
          )}
        </div>
      </div>
    );
  }

  const provenance = claim.measured ? 'measured' as const : 'proposed' as const;
  return (
    <div data-provenance={provenance} className="rounded-card border border-border bg-surface p-5 text-text space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
        <div className="flex items-center gap-2">
          <div className="p-2 rounded-row bg-success-wash border border-success-edge text-success-ink">
            <Activity className="w-5 h-5" />
          </div>
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-body-strong font-semibold text-text">Measured claim</h3>
              <ProvenanceBadge
                kind={provenance}
                detail={claim.measured
                  ? 'Folded from the recorded measurement and its receipt.'
                  : 'Notebook plan values; no measured claim has folded yet.'}
              />
            </div>
            <p className="text-label text-muted">
              {claim.measured ? 'Primary campaign measurement' : 'Plan values — not a measured result'}
            </p>
          </div>
        </div>
        {claim.chemicalAccuracy !== null && (
          <Badge tone={claim.chemicalAccuracy ? 'success' : 'warning'}>
            {claim.chemicalAccuracy ? 'chemical accuracy met' : 'chemical accuracy not met'}
          </Badge>
        )}
      </div>

      <dl className="grid grid-cols-2 md:grid-cols-4 gap-3 text-label">
        <div className="p-2.5 rounded-row bg-card border border-border">
          <dt className="text-muted text-caption">Energy</dt>
          <dd data-metric className="font-mono text-body-strong font-semibold text-text">{fmt(claim.energy, 6, 'Ha')}</dd>
        </div>
        <div className="p-2.5 rounded-row bg-card border border-border">
          <dt className="text-muted text-caption">Exact anchor</dt>
          <dd data-metric className="font-mono text-body-strong font-semibold text-info-ink">{fmt(claim.exact, 6, 'Ha')}</dd>
        </div>
        <div className="p-2.5 rounded-row bg-card border border-border">
          <dt className="text-muted text-caption">Discrepancy</dt>
          <dd data-metric className="font-mono text-body-strong font-semibold text-warning-ink">{fmt(claim.deltaMha, 3, 'mHa')}</dd>
        </div>
        <div className="p-2.5 rounded-row bg-card border border-border">
          <dt className="text-muted text-caption">Uncertainty (95% CI)</dt>
          <dd data-metric className="font-mono text-body-strong font-semibold text-text">
            {claim.uncertaintyMha !== null ? `± ${claim.uncertaintyMha.toFixed(3)} mHa` : 'not recorded'}
          </dd>
        </div>
      </dl>

      <div className="grid grid-cols-1 md:grid-cols-2 gap-2 text-caption font-code text-muted">
        <p>job <span className="text-text">{claim.jobId ? claim.jobId.slice(0, 8) : 'not recorded'}</span>
          {claim.jobId && <span className="text-faint"> · {claim.jobId}</span>}
        </p>
        <p>backend <span className="text-text">{claim.backend ?? 'not recorded'}</span></p>
        <p>provenance <span className="text-text">{claim.provenanceHash ?? 'not recorded'}</span></p>
        <p>
          receipt{' '}
          {receipt?.signed ? (
            <span className="text-success-ink">
              signed · {receipt.algorithm} · {(receipt.ledger_entry_hash ?? receipt.result_sha256 ?? '').slice(0, 16)}
            </span>
          ) : (
            <span className="text-faint">{signed > 0 ? `no receipt bound to this job (${signed} signed in campaign)` : 'none recorded'}</span>
          )}
        </p>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3">
        <span className="text-caption text-muted">
          {claim.claimable === null ? 'Claimability not recorded.' : claim.claimable ? 'Campaign marks this claimable.' : 'Campaign marks this not claimable.'}
        </span>
        <div className="flex flex-wrap gap-2">
          {onLaunchExperiment && (
            <Button size="compact" variant="ghost" onClick={onLaunchExperiment}>Launch an experiment</Button>
          )}
          {onOpenResults && (
            <Button size="compact" variant="secondary" onClick={onOpenResults}>Open Results Studio</Button>
          )}
        </div>
      </div>
    </div>
  );
}
