'use client';

import React, { useEffect, useState } from 'react';
import { Button } from '@/components/ui/Button';
import { appendLedgerEvent, closeObligation, fetchEventsResult, runTribunal } from '@/lib/api';
import { useObligationsProjection } from '@/domain/useObligationsProjection';
import { acceptWrite, newWriteRequestId, settleWrite, writeSettlementLabel, IDLE_WRITE, type WriteSettlement } from '@/domain/write-settlement';

interface ObligationsPanelProps {
  sessionId?: string;
}

// Mandate-review queue (steady-state ops). A closed obligation is decided
// by the server's AttemptClose rules; this panel only lists open rows and
// lets an authorized session trigger closure, acknowledge anomalies, or retry
// stalled tribunal evaluations. Refusals stay visible.
export function ObligationsPanel({ sessionId }: ObligationsPanelProps = {}) {
  const { obligations, status, error, refresh } = useObligationsProjection();
  const rows = status === 'idle' || status === 'loading' ? null : obligations;
  const [busy, setBusy] = useState<string | null>(null);
  const [acknowledgedIds, setAcknowledgedIds] = useState<Record<string, boolean>>({});
  const [write, setWrite] = useState<WriteSettlement>(IDLE_WRITE);

  useEffect(() => {
    let live = true;
    queueMicrotask(() => {
      if (!live) return;
      setAcknowledgedIds({});
      setWrite(IDLE_WRITE);
    });
    const sid = sessionId?.trim();
    if (sid) {
      // G-10: hydrate acknowledgements from the ledger so a reload does not
      // re-offer an anomaly the operator already acknowledged.
      void fetchEventsResult(sid).then((res) => {
        if (!live || !res.ok) return;
        const acked: Record<string, boolean> = {};
        for (const ev of res.data ?? []) {
          if (ev.event_type !== 'operator_anomaly_acknowledged') continue;
          const payload = (ev.payload ?? {}) as Record<string, unknown>;
          const id = typeof payload.obligation_id === 'string' ? payload.obligation_id : '';
          if (id) acked[id] = true;
        }
        if (Object.keys(acked).length > 0) setAcknowledgedIds(acked);
      });
    }
    return () => { live = false; };
  }, [sessionId]);

  const acknowledgeAnomaly = async (obId: string, subjectKind: string, reasons: string[]) => {
    const targetSession = sessionId?.trim() || '';
    if (!targetSession) {
      const requestId = newWriteRequestId();
      setWrite(settleWrite(requestId, 'refused', 'bind an active session before acknowledging anomalies'));
      return;
    }
    setBusy(`ack-${obId}`);
    const requestId = newWriteRequestId();
    setWrite(acceptWrite(requestId, `acknowledging anomaly ${obId.slice(0, 8)}`));
    try {
      const res = await appendLedgerEvent(targetSession, 'operator_anomaly_acknowledged', {
        obligation_id: obId,
        subject_kind: subjectKind,
        reasons,
      });
      if (!res) {
        setWrite(settleWrite(requestId, 'refused', 'ledger event append refused — operator authority required'));
        return;
      }
      setAcknowledgedIds((prev) => ({ ...prev, [obId]: true }));
      setWrite(settleWrite(requestId, 'applied', `anomaly ${obId.slice(0, 8)} acknowledged`));
    } catch (err) {
      setWrite(settleWrite(requestId, 'refused', err instanceof Error ? err.message : String(err)));
    } finally {
      setBusy(null);
    }
  };

  const retryTribunal = async (obId: string, subjectId: string) => {
    const targetSession = sessionId?.trim() || '';
    if (!targetSession) {
      const requestId = newWriteRequestId();
      setWrite(settleWrite(requestId, 'refused', 'bind an active session before retrying tribunal'));
      return;
    }
    setBusy(`retry-${obId}`);
    const requestId = newWriteRequestId();
    setWrite(acceptWrite(requestId, `retrying tribunal for ${subjectId.slice(0, 8)}`));
    try {
      const out = await runTribunal(targetSession, `Re-evaluate stalled obligation ${obId} (${subjectId})`);
      if (!out) {
        setWrite(settleWrite(requestId, 'refused', 'tribunal retry unreachable'));
      } else {
        setWrite(settleWrite(requestId, 'applied', `tribunal retry dispatched for ${obId.slice(0, 8)}`));
        refresh();
      }
    } catch (err) {
      setWrite(settleWrite(requestId, 'refused', err instanceof Error ? err.message : String(err)));
    } finally {
      setBusy(null);
    }
  };

  const close = async (id: string) => {
    setBusy(id);
    const requestId = newWriteRequestId();
    setWrite(acceptWrite(requestId, `closing ${id.slice(0, 8)}`));
    try {
      const out = await closeObligation(id);
      if (!out.ok) {
        setWrite(settleWrite(requestId, 'refused', out.error ?? 'unknown'));
      } else if (out.closed) {
        setWrite(settleWrite(requestId, 'applied', `obligation ${id.slice(0, 8)} closed`));
      } else {
        setWrite(settleWrite(requestId, 'refused', `not close-ready: ${(out.reasons ?? []).join('; ') || 'server gave no reasons'}`));
      }
      refresh();
    } finally {
      setBusy(null);
    }
  };

  return (
    <div className="w-full rounded-card border border-border-strong bg-surface p-4 space-y-2" aria-label="Open obligations">
      <div className="flex items-center justify-between">
        <div>
          <span className="text-label font-semibold text-text">Open obligations · mandate review</span>
          <p className="text-[12px] text-muted">Closure only triggers the server rule; this panel cannot force-close.</p>
        </div>
        <button type="button" onClick={() => void refresh()} className="px-2 py-1 rounded-control-compact bg-fill hover:bg-fill-hover border border-border text-[12px] text-text">Refresh</button>
      </div>
      {rows === null && <p className="text-[12px] font-code text-muted">Loading obligations…</p>}
      {error && <p role="alert" className="text-[12px] text-danger-ink">Queue unavailable — {error}</p>}
      {rows !== null && !error && rows.length === 0 && <p className="text-[12px] text-muted">No open obligations.</p>}
      {(rows ?? []).map((ob) => (
        <div key={ob.id} className="px-2.5 py-2 rounded-row bg-card border border-border text-[12px] space-y-1">
          <div className="flex items-center justify-between gap-2">
            <span className="font-code text-text truncate" title={ob.id}>{ob.id.slice(0, 12)} · {ob.subject_kind}/{ob.subject_id.slice(0, 12)}</span>
            <div className="flex items-center gap-1.5 shrink-0">
              {!ob.close_ready && (
                <>
                  <Button
                    type="button"
                    size="compact"
                    variant="secondary"
                    disabled={busy !== null || acknowledgedIds[ob.id]}
                    onClick={() => void acknowledgeAnomaly(ob.id, ob.subject_kind, ob.close_reasons)}
                  >
                    {acknowledgedIds[ob.id] ? 'Acknowledged' : busy === `ack-${ob.id}` ? 'Saving…' : 'Acknowledge Anomaly'}
                  </Button>
                  {sessionId && (ob.subject_kind.includes('tribunal') || ob.subject_kind.includes('claim')) && (
                    <Button
                      type="button"
                      size="compact"
                      variant="secondary"
                      disabled={busy !== null}
                      onClick={() => void retryTribunal(ob.id, ob.subject_id)}
                    >
                      {busy === `retry-${ob.id}` ? 'Retrying…' : 'Retry Tribunal'}
                    </Button>
                  )}
                </>
              )}
              <button
                type="button"
                disabled={busy !== null || !ob.close_ready}
                title={ob.close_ready ? 'Trigger server closure evaluation' : (ob.close_reasons.join('; ') || 'not close-ready')}
                onClick={() => void close(ob.id)}
                className="shrink-0 px-2 py-1 rounded-control-compact bg-info-wash border border-info-edge text-info-ink disabled:opacity-40"
              >
                {busy === ob.id ? 'Closing…' : ob.close_ready ? 'Evaluate close' : 'Not close-ready'}
              </button>
            </div>
          </div>
          <div className="text-muted font-code">owner {ob.owner.slice(0, 24)} · disposition {ob.disposition}</div>
          {ob.close_reasons.length > 0 && <div className="text-warning-ink">{ob.close_reasons.join(' · ')}</div>}
        </div>
      ))}
      {write.phase !== 'idle' && <p role="status" className="text-[12px] text-text">{writeSettlementLabel(write)}</p>}
    </div>
  );
}
