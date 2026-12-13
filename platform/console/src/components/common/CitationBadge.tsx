'use client';

import { Button } from '@/components/ui/Button';
import React, { useId, useState } from 'react';
import { AlertTriangle, ShieldCheck } from 'lucide-react';
import type { CitationClaim, CitationReport } from '@/types';

function statusLabel(status: string): string {
  switch (status) {
    case 'uncited':
      return 'no citation';
    case 'unknown_observation':
      return 'unknown observation id';
    case 'not_in_observation':
      return 'number not in that observation';
    default:
      return status;
  }
}

/**
 * B5/G-06 — one badge per reply: how many numeric claims cite a matching
 * observation. The badge is a disclosure: every claim (not only the first
 * eight in a title) is listed in an accessible popover, with the observation
 * it cites when the citation names one.
 */
export function CitationBadge({ report }: { report?: CitationReport | null }) {
  const [open, setOpen] = useState(false);
  const detailId = useId();
  if (!report || !Array.isArray(report.claims) || report.claims.length === 0) return null;
  const total = report.claims.length;
  const unverified: CitationClaim[] = report.claims.filter((claim) => claim.status !== 'verified');
  const details = unverified
    .slice(0, 8)
    .map((claim) => `${claim.number}${claim.citation ? ` [${claim.citation}]` : ''} — ${statusLabel(claim.status)}`)
    .join('\n');
  const tone = unverified.length > 0 ? 'partial' : 'verified';
  const observations = Array.isArray(report.observations) ? report.observations : [];
  return (
    <div
      className="relative inline-block max-w-full"
      onKeyDown={(event) => {
        if (event.key === 'Escape') setOpen(false);
      }}
    >
      <Button
        type="button"
        data-testid="citation-badge"
        data-state={tone}
        aria-expanded={open}
        aria-controls={detailId}
        title={details || 'Every numeric claim cites a matching observation.'}
        onClick={() => setOpen((v) => !v)}
        className={`mt-1 inline-flex max-w-full items-center gap-1.5 rounded-control-compact border px-2 py-1 font-code text-caption ${
          unverified.length > 0
            ? 'border-warning-edge bg-warning-wash text-warning-ink'
            : 'border-success-edge bg-success-wash text-success-ink'
        }`}
      >
        {unverified.length > 0 ? <AlertTriangle className="h-3 w-3" /> : <ShieldCheck className="h-3 w-3" />}
        <span>{`${report.verified}/${total} numeric claims verified${unverified.length > 0 ? ` · ${unverified.length} unverified` : ''}`}</span>
      </Button>
      {open && (
        <div
          id={detailId}
          role="dialog"
          aria-label="Citation details"
          className="absolute left-0 top-full z-40 mt-1 w-80 max-w-[90vw] rounded-control border border-border bg-float p-2 text-caption shadow-[var(--shadow-float)]"
        >
          <ul className="space-y-1">
            {report.claims.map((claim, i) => {
              const obs = observations.find(
                (o) => o.id === claim.citation || `[${o.id}]` === claim.citation,
              );
              return (
                <li key={`${claim.number}-${i}`} className="flex flex-wrap items-center gap-1">
                  <span className="font-code text-text">{claim.number}</span>
                  <span className="text-muted">{claim.citation ? `→ ${claim.citation}` : '→ no citation'}</span>
                  <span className={claim.status === 'verified' ? 'text-success-ink' : 'text-warning-ink'}>
                    {statusLabel(claim.status)}
                  </span>
                  {obs && (
                    <span className="text-info-ink">
                      observation {obs.id} ({obs.tool})
                    </span>
                  )}
                </li>
              );
            })}
          </ul>
          <Button type="button" onClick={() => setOpen(false)} className="mt-1 text-caption text-muted hover:text-text">
            Close
          </Button>
        </div>
      )}
    </div>
  );
}
