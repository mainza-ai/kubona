'use client';

import React, { useCallback, useEffect, useState } from 'react';
import { fetchOnboardingChecklist, type OnboardingChecklist } from '@/domain/onboarding';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';

const TONE: Record<string, 'success' | 'warning' | 'danger'> = {
  ok: 'success',
  warn: 'warning',
  action_required: 'danger',
};

export function OnboardingChecklistPanel() {
  const [data, setData] = useState<OnboardingChecklist | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const next = await fetchOnboardingChecklist();
      setData(next);
      if (!next) setError('Onboarding checklist unavailable from the daemon.');
    } catch (err) {
      setError(`Onboarding checklist unavailable: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const timer = setTimeout(() => { void load(); }, 0);
    return () => clearTimeout(timer);
  }, [load]);

  const counts = data?.counts;
  return (
    <div className="rounded-row border border-border bg-card p-3 space-y-2" aria-label="First-boot go-live checklist">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <div className="text-label font-semibold text-text">First-boot go-live checklist</div>
          <p className="text-caption text-muted">
            Live status from daemon configuration and probes; secret values are never returned. Required items must be `ok` before launch.
          </p>
        </div>
        <div className="flex items-center gap-1.5">
          {data && (
            <Badge tone={data.launch_ready ? 'success' : 'danger'}>
              {data.launch_ready ? 'launch-ready' : `${counts?.action_required ?? 0} action(s) required`}
            </Badge>
          )}
          <Button size="compact" variant="secondary" pending={loading} onClick={() => void load()}>
            Recheck
          </Button>
        </div>
      </div>
      {error && <p role="alert" className="text-caption text-danger-ink">{error}</p>}
      {data && (
        <div className="space-y-1.5">
          {data.items.map((item) => (
            <div key={item.id} className="rounded-chip border border-border bg-surface p-2 text-caption">
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge tone={TONE[item.status] ?? 'neutral'}>{item.status.replace('_', ' ')}</Badge>
                <span className="font-semibold text-text">{item.label}</span>
              </div>
              <p className="text-muted mt-0.5">{item.detail}</p>
              {item.remediation && item.status !== 'ok' && (
                <p className="text-warning-ink mt-0.5">{item.remediation}</p>
              )}
              {item.docs && item.status !== 'ok' && (
                <p className="font-code text-muted mt-0.5">{item.docs}</p>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
