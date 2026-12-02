'use client';

import React from 'react';
import { Activity } from 'lucide-react';
import { Badge } from '@/components/ui/Badge';

export interface QemAblationReceipt {
  jobId: string;
  method: string;
  backend: string;
  rawErrorMha: number | null;
  mitigatedErrorMha: number | null;
  powerGateVerdict: string | null;
}

export function QemAblationWidget({ ablations }: { ablations: QemAblationReceipt[] }) {
  return (
    <div
      data-provenance={ablations.length > 0 ? 'measured' : undefined}
      className="rounded-card border border-border bg-surface p-5 text-text space-y-3"
    >
      <div className="flex items-center justify-between gap-2 border-b border-border pb-3">
        <div className="flex items-center gap-3">
          <div className="p-2 rounded-row bg-warning-wash border border-warning-edge text-warning-ink">
            <Activity className="w-5 h-5" />
          </div>
          <div>
            <h3 className="text-body-strong font-semibold text-text">Frontier QEM Ablation &amp; Power Gate</h3>
            <p className="text-label text-muted">Recorded mitigation receipts comparing raw vs mitigated error.</p>
          </div>
        </div>
        <Badge tone="neutral">{ablations.length} run{ablations.length === 1 ? '' : 's'}</Badge>
      </div>
      {ablations.length === 0 ? (
        <p className="text-caption text-muted">
          No mitigated hardware or noisy-emulator QEM ablation receipts recorded for this campaign yet.
        </p>
      ) : (
        <ul className="space-y-2 text-caption font-code">
          {ablations.slice(0, 6).map((row) => (
            <li key={row.jobId} className="rounded-row border border-border bg-card p-2.5 flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge tone="info">{row.method}</Badge>
                <span className="text-text">{row.backend}</span>
                <span className="text-muted">({row.jobId.slice(0, 8)})</span>
              </div>
              <div className="flex flex-wrap items-center gap-2 text-muted">
                {row.rawErrorMha != null && <span>raw {row.rawErrorMha.toFixed(2)} mHa</span>}
                {row.mitigatedErrorMha != null && (
                  <span className="text-text">mitigated {row.mitigatedErrorMha.toFixed(2)} mHa</span>
                )}
                {row.powerGateVerdict && <Badge tone="neutral">{row.powerGateVerdict}</Badge>}
              </div>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
