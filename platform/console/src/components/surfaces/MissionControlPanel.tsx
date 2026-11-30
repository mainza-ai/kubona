'use client';

import { useEffect, useState } from 'react';
import { fetchMissions, type Mission } from '@/lib/missions';

export function MissionControlPanel({ sessionId }: { sessionId: string }) {
  const [missions, setMissions] = useState<Mission[]>([]);
  const [error, setError] = useState('');
  const visibleMissions = sessionId ? missions : [];

  useEffect(() => {
    if (!sessionId) return;
    let cancelled = false;
    (async () => {
      try {
        const body = await fetchMissions(sessionId);
        if (!cancelled) { setMissions(body); setError(''); }
      } catch (e) {
        if (!cancelled) setError(e instanceof Error ? e.message : 'mission read failed');
      }
    })();
    return () => { cancelled = true; };
  }, [sessionId]);

  return (
    <section aria-labelledby="mission-control-title" className="space-y-4">
      <header>
        <h1 id="mission-control-title" className="text-title font-semibold text-text">Mission Control</h1>
        <p className="text-body text-muted">
          Durable mission state, blockers, spend, and signed reports. Missions run under the
          session autonomy policy; high-risk steps wait for approval.
        </p>
      </header>
      {!sessionId && <p className="text-body text-muted">Select a campaign to view its missions.</p>}
      {error && <p role="alert" className="text-body text-danger">Mission state unavailable: {error}</p>}
      <div className="space-y-2" data-testid="mission-list">
        {visibleMissions.map((m) => (
          <article key={m.mission_id} className="rounded-row border border-border bg-surface p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="font-mono text-label text-text">{m.mission_id}</span>
              <span className="rounded-pill border border-border px-2 py-0.5 text-caption text-muted">
                {m.domain} · {m.status}
              </span>
            </div>
            <p className="mt-1 text-body text-text">{m.objective}</p>
            <p className="mt-1 text-caption text-muted">
              steps {m.steps?.length ?? 0}
              {' · measured '}
              {typeof m.measured_spend_usd === 'number' ? `$${m.measured_spend_usd.toFixed(2)}` : '—'}
              {' · committed '}
              {typeof m.budget_committed_usd === 'number' ? `$${m.budget_committed_usd.toFixed(2)}` : '—'}
              {m.report?.signed ? ' · signed report' : ' · unsigned report'}
            </p>
            {m.blocker && <p className="mt-1 text-caption text-danger">{m.blocker}</p>}
          </article>
        ))}
        {sessionId && !error && visibleMissions.length === 0 && (
          <p className="text-body text-muted">No missions for this campaign.</p>
        )}
      </div>
    </section>
  );
}
