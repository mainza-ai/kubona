'use client';

import React from 'react';
import { Rocket } from 'lucide-react';
import { Badge } from '@/components/ui/Badge';
import type { MissionRecord } from '@/lib/api';

export function MissionReceiptWidget({ missions }: { missions: MissionRecord[] }) {
  return (
    <div
      data-provenance={missions.length > 0 ? 'measured' : undefined}
      className="rounded-card border border-border bg-surface p-5 text-text space-y-3"
    >
      <div className="flex items-center justify-between gap-2 border-b border-border pb-3">
        <div className="flex items-center gap-3">
          <div className="p-2 rounded-row bg-info-wash border border-info-edge text-info-ink">
            <Rocket className="w-5 h-5" />
          </div>
          <div>
            <h3 className="text-body-strong font-semibold text-text">Mission Receipts</h3>
            <p className="text-label text-muted">Durable session missions and signed completion receipts.</p>
          </div>
        </div>
        <Badge tone="neutral">{missions.length} mission{missions.length === 1 ? '' : 's'}</Badge>
      </div>
      {missions.length === 0 ? (
        <p className="text-caption text-muted">
          No mission documents recorded for this campaign yet. Register or execute a mission in Mission Control.
        </p>
      ) : (
        <ul className="space-y-2 text-caption font-code">
          {missions.slice(0, 5).map((m) => (
            <li key={m.mission_id} className="rounded-row border border-border bg-card p-2.5 flex flex-wrap items-center justify-between gap-2">
              <div className="min-w-0">
                <div className="text-label font-sans font-medium text-text truncate">{m.objective}</div>
                <div className="text-muted">
                  {m.mission_id} · {m.domain} · steps {m.steps?.length ?? 0}
                </div>
              </div>
              <div className="flex items-center gap-1.5">
                <Badge tone={m.status === 'completed' ? 'success' : 'neutral'}>{m.status}</Badge>
                {m.report?.signed && <Badge tone="success">signed</Badge>}
              </div>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
