'use client';

import React, { useCallback, useEffect, useState } from 'react';
import {
  fetchCapabilities,
  fetchFidelity,
  fetchSessionContext,
  runContextRestartDrill,
  type CapabilitiesPayload,
  type SessionContext,
} from '@/lib/api';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';

export function SystemReadinessPanel({ sessionId }: { sessionId?: string | null }) {
  const [caps, setCaps] = useState<CapabilitiesPayload | null>(null);
  const [ctx, setCtx] = useState<SessionContext | null>(null);
  const [device, setDevice] = useState('ibm_heron');
  const [depth, setDepth] = useState('12');
  const [twoQ, setTwoQ] = useState('8');
  const [fidelity, setFidelity] = useState<Record<string, unknown> | null>(null);
  const [drillBusy, setDrillBusy] = useState(false);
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
              Model-aware context pressure (`60%` Stage-1 mask · `75%` Stage-2 fold · `90%` Stage-3 checkpoint &amp; clean restart).
            </p>
          </div>
          <div className="flex items-center gap-1.5">
            <Badge tone={stageTone}>stage: {stage}</Badge>
            <Button size="compact" variant="secondary" pending={drillBusy} disabled={!sessionId} onClick={() => void handleRestartDrill()}>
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
          <div className="flex justify-between text-[11px] font-code text-muted">
            <span>0%</span>
            <span>60% mask ({ctx?.thresholds?.stage1_mask?.toLocaleString() ?? '76,800'})</span>
            <span>75% fold ({ctx?.thresholds?.stage2_fold?.toLocaleString() ?? '96,000'})</span>
            <span>90% restart ({ctx?.thresholds?.stage3_restart?.toLocaleString() ?? '115,200'})</span>
          </div>
        </div>

        {drillReport && (
          <div className="rounded-row border border-info-edge bg-info-wash p-2.5 text-caption font-code text-text" data-testid="restart-drill-report">
            <div className="font-semibold text-info-ink">10-Checkpoint Restart Drill Verified</div>
            <pre className="text-[11px] overflow-x-auto mt-1">{JSON.stringify(drillReport, null, 2)}</pre>
          </div>
        )}

        {Array.isArray(ctx?.checkpoints) && ctx.checkpoints.length > 0 && (
          <div className="space-y-1 pt-1 border-t border-border text-caption font-code">
            <div className="text-muted">Recent sealed `context_checkpoint_saved` ledger events:</div>
            {ctx.checkpoints.slice(0, 5).map((cp, idx) => (
              <div key={cp.event_id ?? idx} className="text-text truncate">
                #{cp.event_id ?? idx} · {cp.timestamp ?? 'sealed'} · {JSON.stringify(cp.payload ?? {}).slice(0, 100)}
              </div>
            ))}
          </div>
        )}
      </div>

      {error && <p role="alert" className="text-[12px] text-danger-ink">{error}</p>}
    </div>
  );
}
