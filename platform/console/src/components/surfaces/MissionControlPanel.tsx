'use client';

import { useCallback, useEffect, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Field, Select } from '@/components/ui/Forms';
import { fetchMissions, saveMission, type Mission } from '@/lib/missions';

function missionTone(status: string): 'success' | 'warning' | 'danger' | 'info' | 'neutral' {
  const s = status.toLowerCase();
  if (s === 'completed' || s === 'succeeded') return 'success';
  if (s === 'paused' || s === 'waiting_approval' || s === 'blocked') return 'warning';
  if (s === 'failed' || s === 'aborted') return 'danger';
  if (s === 'running') return 'info';
  return 'neutral';
}

export function MissionControlPanel({ sessionId }: { sessionId: string }) {
  const [missions, setMissions] = useState<Mission[]>([]);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [newObjective, setNewObjective] = useState('');
  const [newDomain, setNewDomain] = useState<'qec' | 'chemistry' | 'math' | 'discovery'>('qec');
  const visibleMissions = sessionId ? missions : [];

  const load = useCallback(async () => {
    if (!sessionId) return;
    try {
      const body = await fetchMissions(sessionId);
      setMissions(body);
      setError('');
    } catch (e) {
      setError(e instanceof Error ? e.message : 'mission read failed');
    }
  }, [sessionId]);

  useEffect(() => {
    if (!sessionId) return;
    const timer = setTimeout(() => { void load(); }, 0);
    return () => clearTimeout(timer);
  }, [load, sessionId]);

  const handleCreateMission = async () => {
    if (!sessionId || !newObjective.trim()) return;
    setBusy(true);
    setError('');
    setNotice('');
    const missionId = `msn_${Date.now().toString(36)}`;
    const res = await saveMission(sessionId, {
      mission_id: missionId,
      session_id: sessionId,
      objective: newObjective.trim(),
      domain: newDomain,
      status: 'draft',
      budget_committed_usd: 0,
      measured_spend_usd: null,
      spend_basis: 'unstarted',
      steps: [],
    });
    if (!res.ok) {
      setError(res.error);
    } else {
      setNewObjective('');
      setNotice(`Saved mission draft ${res.mission_id}.`);
      await load();
    }
    setBusy(false);
  };

  const handleTransition = async (m: Mission, nextStatus: 'paused' | 'aborted') => {
    if (!sessionId) return;
    setBusy(true);
    setError('');
    setNotice('');
    const res = await saveMission(sessionId, {
      ...m,
      session_id: sessionId,
      status: nextStatus,
    });
    if (!res.ok) {
      setError(res.error);
    } else {
      setNotice(`Mission ${m.mission_id} updated to ${nextStatus}.`);
      await load();
    }
    setBusy(false);
  };

  return (
    <section aria-labelledby="mission-control-title" className="space-y-4">
      <header className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h1 id="mission-control-title" className="text-title font-semibold text-text">Mission Control</h1>
          <p className="text-body text-muted">
            Durable server-owned mission state, blockers, measured vs committed spend, oversight receipts,
            and Ed25519-verified reports. Missions run under the session autonomy policy; high-risk steps wait for approval.
          </p>
        </div>
        {sessionId && (
          <Button size="compact" variant="ghost" onClick={() => void load()} disabled={busy}>
            Refresh
          </Button>
        )}
      </header>

      {!sessionId && <p className="text-body text-muted">Select a campaign to view its missions.</p>}
      {error && <p role="alert" className="text-body text-danger">Mission state unavailable: {error}</p>}
      {notice && <p role="status" className="text-caption font-code text-info-ink">{notice}</p>}

      {sessionId && (
        <div className="rounded-row border border-border bg-card p-3 space-y-2">
          <div className="text-label font-semibold text-text">Register Mission Draft</div>
          <div className="grid grid-cols-1 sm:grid-cols-4 gap-2 items-end">
            <div className="sm:col-span-2">
              <Field
                label="Objective"
                placeholder="e.g. Benchmark Weight-5 BB [[18,4,3]] under SI1000 p=0.003"
                value={newObjective}
                onChange={(e) => setNewObjective(e.target.value)}
              />
            </div>
            <Select
              label="Domain"
              value={newDomain}
              onChange={(e) => setNewDomain(e.target.value as typeof newDomain)}
              options={[
                { value: 'qec', label: 'qec' },
                { value: 'chemistry', label: 'chemistry' },
                { value: 'math', label: 'math' },
                { value: 'discovery', label: 'discovery' },
              ]}
            />
            <Button size="compact" variant="primary" pending={busy} disabled={!newObjective.trim()} onClick={() => void handleCreateMission()}>
              Save Mission Draft
            </Button>
          </div>
        </div>
      )}

      <div className="space-y-2" data-testid="mission-list">
        {visibleMissions.map((m) => {
          const isOpen = expandedId === m.mission_id;
          const steps = Array.isArray(m.steps) ? m.steps : [];
          return (
            <article key={m.mission_id} className="rounded-row border border-border bg-surface p-3 space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="font-mono text-label text-text">{m.mission_id}</span>
                  <Badge tone="neutral">{m.domain}</Badge>
                  <Badge tone={missionTone(m.status)}>{m.status}</Badge>
                  {m.report?.signed ? (
                    <Badge tone="success">
                      Ed25519 verified{m.report.report_sha256 ? ` · ${m.report.report_sha256.slice(0, 10)}` : ''}
                    </Badge>
                  ) : (
                    <Badge tone="neutral">unsigned report</Badge>
                  )}
                </div>
                <div className="flex items-center gap-1.5">
                  {(m.status === 'running' || m.status === 'draft') && (
                    <Button size="compact" variant="ghost" disabled={busy} onClick={() => void handleTransition(m, 'paused')}>
                      Pause
                    </Button>
                  )}
                  {m.status !== 'aborted' && m.status !== 'completed' && (
                    <Button size="compact" variant="ghost" disabled={busy} onClick={() => void handleTransition(m, 'aborted')}>
                      Abort
                    </Button>
                  )}
                  <Button
                    size="compact"
                    variant="secondary"
                    aria-expanded={isOpen}
                    onClick={() => setExpandedId(isOpen ? null : m.mission_id)}
                  >
                    {isOpen ? 'Hide timeline' : `Timeline (${steps.length})`}
                  </Button>
                </div>
              </div>

              <p className="text-body text-text">{m.objective}</p>

              <div className="flex flex-wrap gap-3 text-caption font-code text-muted">
                <span>steps {steps.length}</span>
                <span>measured {typeof m.measured_spend_usd === 'number' ? `$${m.measured_spend_usd.toFixed(2)}` : '—'}</span>
                <span>committed {typeof m.budget_committed_usd === 'number' ? `$${m.budget_committed_usd.toFixed(2)}` : '—'}</span>
                {m.spend_basis && <span>basis {m.spend_basis}</span>}
                {m.oversight && (
                  <span>
                    approvals {m.oversight.approvals_granted ?? 0}/{m.oversight.approvals_required ?? 0}
                    {typeof m.oversight.human_minutes === 'number' ? ` · ${m.oversight.human_minutes.toFixed(1)} min` : ''}
                  </span>
                )}
              </div>

              {m.blocker && <p className="text-caption text-danger">{m.blocker}</p>}

              {isOpen && (
                <div className="rounded-control border border-border bg-page p-2.5 space-y-1.5 text-caption">
                  <div className="font-semibold text-text">Step Timeline &amp; Report Receipt</div>
                  {steps.length === 0 ? (
                    <p className="text-muted">No steps executed yet for this mission.</p>
                  ) : (
                    <ol className="space-y-1">
                      {steps.map((step, idx) => (
                        <li key={idx} className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-1 last:border-0">
                          <span className="font-code text-text">
                            #{step.index ?? idx + 1} · {step.kind || 'step'} {step.summary ? `— ${step.summary}` : ''}
                          </span>
                          <Badge tone={missionTone(step.status || 'neutral')}>{step.status || 'recorded'}</Badge>
                        </li>
                      ))}
                    </ol>
                  )}
                  {m.report?.report_sha256 && (
                    <div className="font-code text-muted break-all">
                      report_sha256: {m.report.report_sha256}
                      {m.report.success ? ` · outcome: ${m.report.success}` : ''}
                    </div>
                  )}
                </div>
              )}
            </article>
          );
        })}
        {sessionId && !error && visibleMissions.length === 0 && (
          <p className="text-body text-muted">No missions for this campaign.</p>
        )}
      </div>
    </section>
  );
}
