'use client';

import React, { useCallback, useEffect, useState } from 'react';
import {
  API_BASE,
  apiFetch,
  fetchCapabilities,
  fetchFidelity,
  fetchSessionContext,
  runContextRestartDrill,
  type CapabilitiesPayload,
  type SessionContext,
} from '@/lib/api';
import { Badge } from '@/components/ui/Badge';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import { Button } from '@/components/ui/Button';
import { CryptoAuditPanel } from '@/components/common/CryptoAuditPanel';
import { OnboardingChecklistPanel } from '@/components/common/OnboardingChecklistPanel';

export function SystemReadinessPanel({ sessionId }: { sessionId?: string | null }) {
  const [caps, setCaps] = useState<CapabilitiesPayload | null>(null);
  const [readyInfo, setReadyInfo] = useState<{ ready?: boolean; degraded_capabilities?: Array<{ capability?: string; available?: boolean; reason?: string }> } | null>(null);
  const [ctx, setCtx] = useState<SessionContext | null>(null);
  const [device, setDevice] = useState('ibm_heron');
  const [depth, setDepth] = useState('12');
  const [twoQ, setTwoQ] = useState('8');
  const [fidelity, setFidelity] = useState<Record<string, unknown> | null>(null);
  const [drillBusy, setDrillBusy] = useState(false);
  const [confirmDrill, setConfirmDrill] = useState(false);
  const [drillReport, setDrillReport] = useState<Record<string, unknown> | null>(null);
  const [error, setError] = useState<string | null>(null);

  const loadContext = useCallback(async () => {
    if (!sessionId) {
      setCtx(null);
      return;
    }
    const next = await fetchSessionContext(sessionId);
    setCtx(next);
  }, [sessionId]);

  useEffect(() => {
    let live = true;
    fetchCapabilities().then((c) => {
      if (live) setCaps(c);
    });
    apiFetch(`${API_BASE}/api/ready`, { cache: 'no-store' })
      .then((r) => (r.ok ? r.json() : null))
      .then((data) => {
        if (live && data && typeof data === 'object') {
          setReadyInfo(data as { ready?: boolean; degraded_capabilities?: Array<{ capability?: string; available?: boolean; reason?: string }> });
        }
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, []);

  useEffect(() => {
    const timer = setTimeout(() => { void loadContext(); }, 0);
    return () => clearTimeout(timer);
  }, [loadContext]);

  const assess = async () => {
    setError(null);
    const d = Number(depth);
    const q = Number(twoQ);
    if (!Number.isInteger(d) || d < 1 || !Number.isInteger(q) || q < 0) {
      setError('depth must be >=1 and two-qubit gates >=0.');
      return;
    }
    const out = await fetchFidelity(device, d, q);
    if (!out) {
      setError('fidelity assessment refused — nothing assumed.');
      return;
    }
    setFidelity(out);
  };

  const handleRestartDrill = async () => {
    if (!sessionId) {
      setError('select a campaign session first to run the 10-checkpoint restart drill.');
      return;
    }
    setDrillBusy(true);
    setError(null);
    try {
      const res = await runContextRestartDrill(sessionId, 10);
      if (!res.ok) {
        setError(res.error);
      } else {
        setDrillReport(res.report);
        await loadContext();
      }
    } finally {
      setDrillBusy(false);
    }
  };

  const estTokens = ctx?.estimated_tokens ?? 0;
  const ctxWindow = ctx?.context_window ?? 128000;
  const fillPct = ctxWindow > 0 ? Math.min(100, Math.round((estTokens / ctxWindow) * 100)) : 0;
  const rawStage = ctx?.compaction_stage;
  const stage =
    rawStage === 3 || rawStage === 'restart'
      ? 'restart (Stage 3)'
      : rawStage === 2 || rawStage === 'fold'
        ? 'fold (Stage 2)'
        : rawStage === 1 || rawStage === 'mask'
          ? 'mask (Stage 1)'
          : 'normal (Stage 0)';
  const stageTone: 'success' | 'warning' | 'danger' | 'info' =
    stage.startsWith('restart') ? 'danger' : stage.startsWith('fold') ? 'warning' : stage.startsWith('mask') ? 'info' : 'success';

  return (
    <div className="rounded-card border border-border-strong bg-surface p-4 space-y-4" aria-label="System readiness">
      <div>
        <div className="text-label font-semibold text-text">Capabilities &amp; fidelity</div>
        <p className="text-[12px] text-muted">Runtime discovery plus the dispatch-grade floor assessment (no probe is run here).</p>
      </div>
      <div className="grid grid-cols-1 md:grid-cols-2 gap-2 text-[12px] font-mono text-text">
        <div className="p-2 rounded-row bg-card border border-border space-y-0.5">
          <div>catalog {caps?.catalog_digest?.slice(0, 16) ?? '—'}…</div>
          <div>harnesses {caps?.harnesses?.length ?? '—'} · tools {Array.isArray(caps?.tools) ? caps?.tools.length : '—'}</div>
          <div>reviewer {String(caps?.flags?.reviewer_configured ?? 'unknown')} · bridge {String(caps?.flags?.bridge_connected ?? 'unknown')}</div>
          <div>tool rounds {String(caps?.budget?.max_tool_rounds ?? '—')} · observation chars {String(caps?.budget?.max_observation_chars ?? '—')}</div>
          {readyInfo && (
            <div className="pt-1 border-t border-border space-y-0.5">
              <div>
                infra ready: <span className={readyInfo.ready ? 'text-success-ink' : 'text-danger-ink'}>{String(readyInfo.ready ?? false)}</span>
              </div>
              {Array.isArray(readyInfo.degraded_capabilities) && readyInfo.degraded_capabilities.length > 0 && (
                readyInfo.degraded_capabilities.map((d, idx) => (
                  <div key={idx} className="text-warning-ink">
                    degraded · {d.capability ?? 'capability'}: {d.reason ?? 'unavailable'}
                  </div>
                ))
              )}
            </div>
          )}
        </div>
        <div className="p-2 rounded-row bg-card border border-border space-y-1">
          <div className="flex gap-1">
            <input aria-label="Fidelity device" value={device} onChange={(e) => setDevice(e.target.value)} className="flex-1 min-w-0 bg-field border border-border rounded-chip px-2 py-1 text-text" />
            <input aria-label="Fidelity depth" value={depth} onChange={(e) => setDepth(e.target.value)} className="w-12 bg-field border border-border rounded-chip px-2 py-1 text-text" />
            <input aria-label="Fidelity two-qubit gates" value={twoQ} onChange={(e) => setTwoQ(e.target.value)} className="w-12 bg-field border border-border rounded-chip px-2 py-1 text-text" />
            <button type="button" onClick={() => void assess()} className="px-2 py-1 rounded-chip bg-info-wash border border-info-edge text-info-ink">Assess</button>
          </div>
          {fidelity && (
            <div className="text-muted">
              decision {String(fidelity.decision ?? 'unknown')} · forecast {String(fidelity.predicted_fidelity ?? '—')} · probe_run {String(fidelity.probe_run ?? false)} · {String(fidelity.reason ?? '')}
            </div>
          )}
        </div>
      </div>

      {/* M2 Context Budget & 3-Stage Compaction Telemetry */}
      <div className="rounded-row border border-border bg-card p-3 space-y-2.5" data-testid="context-compaction-panel">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="text-label font-semibold text-text">Context Window &amp; 3-Stage Compaction (M2)</div>
            <p className="text-caption text-muted">
              Model-aware context pressure (<code className="font-code">60%</code> Stage-1 mask · <code className="font-code">75%</code> Stage-2 fold · <code className="font-code">90%</code> Stage-3 checkpoint &amp; clean restart).
            </p>
          </div>
          <div className="flex items-center gap-1.5">
            <Badge tone={stageTone}>stage: {stage}</Badge>
            <Button size="compact" variant="secondary" pending={drillBusy} disabled={!sessionId} onClick={() => setConfirmDrill(true)}>
              Run 10-Checkpoint Restart Drill
            </Button>
          </div>
        </div>

        <div className="space-y-1">
          <div className="flex items-center justify-between text-caption font-code text-muted">
            <span>{estTokens.toLocaleString()} / {ctxWindow.toLocaleString()} tokens ({fillPct}%)</span>
            <span>model: {ctx?.model ?? 'default'} · checkpoints: {ctx?.checkpoints?.length ?? 0}</span>
          </div>
          <div className="relative h-2.5 w-full rounded-capsule bg-field border border-border overflow-hidden">
            <div
              className="h-full bg-info"
              style={{ width: `${Math.min(100, Math.max(2, fillPct))}%` }}
            />
          </div>
          <div className="flex justify-between text-caption font-code text-muted">
            <span>0%</span>
            <span>60% mask ({ctx?.thresholds?.stage1_mask?.toLocaleString() ?? '76,800'})</span>
            <span>75% fold ({ctx?.thresholds?.stage2_fold?.toLocaleString() ?? '96,000'})</span>
            <span>90% restart ({ctx?.thresholds?.stage3_restart?.toLocaleString() ?? '115,200'})</span>
          </div>
        </div>

        {drillReport && (
          <div className="rounded-row border border-info-edge bg-info-wash p-2.5 text-caption font-code text-text space-y-1.5" data-testid="restart-drill-report">
            <div className="font-semibold text-info-ink">10-Checkpoint Restart Drill Verified</div>
            <div className="flex flex-wrap gap-3 text-[12px]">
              <span>status: <strong>{drillReport.ok === false ? 'failed' : 'passed'}</strong></span>
              {typeof drillReport.checkpoints === 'number' && <span>checkpoints: <strong>{drillReport.checkpoints}</strong></span>}
              {typeof drillReport.verified === 'number' && <span>verified: <strong>{drillReport.verified}</strong></span>}
              {typeof drillReport.restarts === 'number' && <span>restarts: <strong>{drillReport.restarts}</strong></span>}
              {typeof drillReport.duration_ms === 'number' && <span>duration: <strong>{drillReport.duration_ms} ms</strong></span>}
            </div>
            <details className="text-caption text-muted">
              <summary className="cursor-pointer">Raw drill payload</summary>
              <pre className="overflow-x-auto mt-1 max-h-40">{JSON.stringify(drillReport, null, 2)}</pre>
            </details>
          </div>
        )}

        {Array.isArray(ctx?.checkpoints) && ctx.checkpoints.length > 0 && (
          <div className="space-y-1 pt-1 border-t border-border text-caption font-code">
            <div className="text-muted">Recent sealed `context_checkpoint_saved` ledger events:</div>
            {ctx.checkpoints.slice(0, 5).map((cp, idx) => {
              const p = (cp.payload && typeof cp.payload === 'object' ? cp.payload : {}) as Record<string, unknown>;
              const summary = typeof p.summary === 'string'
                ? p.summary
                : typeof p.stage === 'string'
                  ? `stage ${p.stage}${typeof p.tokens === 'number' ? ` · ${p.tokens} tokens` : ''}`
                  : typeof p.checkpoint_id === 'string'
                    ? `checkpoint ${p.checkpoint_id}`
                    : 'sealed context checkpoint';
              return (
                <div key={cp.event_id ?? idx} className="text-text truncate">
                  #{cp.event_id ?? idx} · {cp.timestamp ?? 'sealed'} · {summary}
                </div>
              );
            })}
          </div>
        )}
      </div>

      {error && <p role="alert" className="text-[12px] text-danger-ink">{error}</p>}
      <OnboardingChecklistPanel />
      <CryptoAuditPanel />
      <ConfirmDialog
        open={confirmDrill}
        title="Run the 10-checkpoint restart drill?"
        body="The drill writes ten validated context checkpoints and seals them in the ledger. It does not spend QPU budget, but it mutates the session's checkpoint history."
        confirmLabel="Run drill"
        busy={drillBusy}
        onCancel={() => setConfirmDrill(false)}
        onConfirm={async () => {
          setConfirmDrill(false);
          await handleRestartDrill();
        }}
      />
    </div>
  );
}
