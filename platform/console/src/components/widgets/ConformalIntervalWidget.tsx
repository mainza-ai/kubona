'use client';

import React from 'react';
import { ShieldCheck } from 'lucide-react';
import { Badge } from '@/components/ui/Badge';

export interface ConformalReceiptItem {
  jobId: string;
  jobType: string;
  estimate: number;
  ciLow: number;
  ciHigh: number;
  unit: string;
  label: string;
}

export function ConformalIntervalWidget({ intervals }: { intervals: ConformalReceiptItem[] }) {
  return (
    <div
      data-provenance={intervals.length > 0 ? 'measured' : undefined}
      className="rounded-card border border-border bg-surface p-5 text-text space-y-3"
    >
      <div className="flex items-center justify-between gap-2 border-b border-border pb-3">
        <div className="flex items-center gap-3">
          <div className="p-2 rounded-row bg-success-wash border border-success-edge text-success-ink">
            <ShieldCheck className="w-5 h-5" />
          </div>
          <div>
            <h3 className="text-body-strong font-semibold text-text">Confidence &amp; Conformal Intervals</h3>
            <p className="text-label text-muted">Ledger-recorded uncertainty bounds across completed jobs.</p>
          </div>
        </div>
        <Badge tone="neutral">{intervals.length} bound{intervals.length === 1 ? '' : 's'}</Badge>
      </div>
      {intervals.length === 0 ? (
        <p className="text-caption text-muted">
          No uncertainty or split-conformal bounds recorded for this session yet.
        </p>
      ) : (
        <ul className="space-y-2 text-caption font-code">
          {intervals.slice(0, 6).map((row) => (
            <li key={row.jobId} className="rounded-row border border-border bg-card p-2.5 flex flex-wrap items-center justify-between gap-2">
              <span className="text-text">{row.label} ({row.jobId.slice(0, 8)})</span>
              <span className="text-muted">
                {row.estimate.toFixed(4)} [{row.ciLow.toFixed(4)}, {row.ciHigh.toFixed(4)}] {row.unit}
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
