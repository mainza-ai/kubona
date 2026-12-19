'use client';

import React from 'react';
import { BackendStatusBar } from '@/components/common/BackendStatusBar';
import { CheckInStrip } from '@/components/sovereign/CheckInStrip';
import { ApiProblemChip } from '@/components/shell/Banners';
import { dismissApiProblem, useApiProblem } from '@/domain/api-problem-state';
import type { Loop } from '@/types';

/** Vertical separator matching the shared Controls primitive's DOM/classes. */
function VerticalSeparator() {
  return <div role="separator" aria-orientation="vertical" className="k-separator k-separator-vertical" />;
}

/** One operational line: backend readiness + loops/spend/attention. */
export const StatusStrip = React.memo(function StatusStrip({ loops, error, streamLive, lastEventAt }: { loops: Loop[]; error?: string | null; streamLive?: boolean; lastEventAt?: string | null }) {
  const problem = useApiProblem();
  return (
    <div className="flex min-h-8 min-w-0 max-w-full items-center gap-2 overflow-x-auto border-t border-border bg-chrome px-2 sm:px-3 py-1">
      <div className="min-w-0 max-w-[60vw] sm:max-w-none shrink truncate">
        <BackendStatusBar compact />
      </div>
      <VerticalSeparator />
      <div className="min-w-0 flex-1 overflow-x-auto">
        <CheckInStrip loops={loops} compact />
      </div>
      <span className="hidden 2xl:inline shrink-0 font-mono text-[12px] text-muted">
        {streamLive ? 'stream live' : 'stream idle'}
      </span>
      <span className="hidden xl:contents">
        <VerticalSeparator />
        <span className="max-w-40 shrink-0 truncate font-mono text-[12px] text-muted" title={lastEventAt ?? undefined}>
          {lastEventAt ? `last ${lastEventAt.slice(11, 19)}` : 'no events'}
        </span>
      </span>
      {problem && <ApiProblemChip problem={problem} onDismiss={() => dismissApiProblem(problem)} />}
      {error && (
        <span role="status" title={error} className="max-w-48 shrink-0 truncate font-mono text-[12px] text-warning">
          data refused
        </span>
      )}
    </div>
  );
});
