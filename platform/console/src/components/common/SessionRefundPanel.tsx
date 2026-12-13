'use client';

import React, { useEffect, useState } from 'react';
import { fetchEventsResult, refundSessionSpend } from '@/lib/api';
import { signAdminActionWithCustody } from '@/lib/adminAction';
import type { Lab, Session } from '@/types';
import { useWriteSettlement } from '@/domain/use-write-settlement';
import { writeSettlementLabel } from '@/domain/write-settlement';
import { publishInvalidation } from '@/lib/invalidation';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import { Button } from '@/components/ui/Button';
import { Field, Select } from '@/components/ui/Forms';
import { formatUSD } from '@/lib/format-science';

// Audited session refund. The tenant admin envelope binds tenant, session,
// amount, and reason; the server independently verifies the session's tenant.
export function SessionRefundPanel({ labs, sessions }: { labs: Lab[]; sessions: Session[] }) {
  const [sessionIdState, setSessionId] = useState(sessions[0]?.id ?? '');
  const sessionId = sessionIdState || sessions[0]?.id || '';
  const [amount, setAmount] = useState('');
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [authMode, setAuthMode] = useState<'custody' | 'lab-admin' | null>(null);
  const [history, setHistory] = useState<Array<{ id: number; amount: number; reason: string; at: string }>>([]);
  const settlement = useWriteSettlement();
  const selectedSession = sessions.find((x) => x.id === sessionId) ?? null;

  useEffect(() => {
    if (!sessionId) { queueMicrotask(() => setHistory([])); return; }
    let live = true;
    void fetchEventsResult(sessionId).then((res) => {
      if (!live || !res.ok) return;
      const rows = (res.data ?? [])
        .filter((ev) => ev.event_type === 'session_spend_refunded')
        .slice(0, 20)
        .map((ev) => {
          const p = ev.payload ?? {};
          return {
            id: ev.id,
            amount: typeof p.amount_usd === 'number' ? p.amount_usd : Number(p.amount_usd ?? 0),
            reason: typeof p.reason === 'string' ? p.reason : '',
            at: ev.timestamp,
          };
        });
      setHistory(rows);
    });
    return () => { live = false; };
  }, [sessionId]);

  const validateAndConfirm = () => {
    setNotice(null);
    if (!selectedSession) { setNotice('pick a session.'); return; }
    const v = Number(amount);
    if (!Number.isFinite(v) || v <= 0) { setNotice('amount must be positive.'); return; }
    if (!reason.trim()) { setNotice('reason is required.'); return; }
    const tenantId = selectedSession.tenant_id || labs[0]?.id || '';
    if (!tenantId) { setNotice('session has no tenant binding.'); return; }
    setConfirmOpen(true);
  };

  const refund = async () => {
    setConfirmOpen(false);
    setNotice(null);
    const s = selectedSession;
    if (!s) { setNotice('pick a session.'); return; }
    const v = Number(amount);
    if (!Number.isFinite(v) || v <= 0) { setNotice('amount must be positive.'); return; }
    if (!reason.trim()) { setNotice('reason is required.'); return; }
    const tenantId = s.tenant_id || labs[0]?.id || '';
    if (!tenantId) { setNotice('session has no tenant binding.'); return; }
    setBusy(true);
    let requestId: string | null = null;
    try {
      requestId = settlement.begin('session refund');
      let action: Record<string, unknown> = {};
      try {
        action = (await signAdminActionWithCustody({
          tenantId,
          action: 'session_refund_spend',
          params: { tenant_id: tenantId, session_id: sessionId, amount_usd: v, reason: reason.trim() },
        })) as unknown as Record<string, unknown>;
        setAuthMode('custody');
      } catch {
        // No browser custody key: the server accepts the lab-admin cookie
        // session instead. Say so explicitly rather than trusting silently.
        action = {};
        setAuthMode('lab-admin');
        setNotice('Browser custody key unavailable — using the CSRF-protected lab-admin session for this refund.');
      }
      const out = await refundSessionSpend(sessionId, v, reason.trim(), action as unknown as Parameters<typeof refundSessionSpend>[3]);
      if (!out.ok) { settlement[out.unknown ? 'unknown' : 'refused'](requestId!, out.error || 'not confirmed'); setNotice(`refund refused: ${out.error}`); return; }
      settlement.applied(requestId, `${formatUSD(v)} refunded to ${sessionId.slice(0, 8)}`);
      setNotice(`Refunded ${formatUSD(v)} to ${sessionId.slice(0, 8)}.`);
      setAmount('');
      setReason('');
      publishInvalidation(new Set(['cost', 'campaign']));
      void fetchEventsResult(sessionId).then((res) => {
        if (!res.ok) return;
        setHistory((res.data ?? []).filter((ev) => ev.event_type === 'session_spend_refunded').slice(0, 20).map((ev) => {
          const p = ev.payload ?? {};
          return { id: ev.id, amount: typeof p.amount_usd === 'number' ? p.amount_usd : Number(p.amount_usd ?? 0), reason: typeof p.reason === 'string' ? p.reason : '', at: ev.timestamp };
        }));
      });
    } catch (err) {
      if (requestId) settlement.unknown(requestId, err instanceof Error ? err.message : String(err));
      setNotice(`refund failed: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="rounded-card border border-border-strong bg-surface p-4 space-y-2" aria-label="Session refunds">
      <div>
        <div className="text-label font-semibold text-text">Session spend refund</div>
        <p className="text-[12px] text-muted">
          Admin-signed, tenant-bound, reason-required. Refunds return consumed spend; they do not alter vendor charges.
        </p>
        {authMode && (
          <p className="text-[12px] text-label-secondary mt-1">
            Authority: {authMode === 'custody' ? 'browser custody key (Ed25519 admin action)' : 'lab-admin cookie session (no browser custody key)'}
          </p>
        )}
        {selectedSession && (
          <p className="text-[12px] font-mono text-label-secondary mt-1">
            Current spend: ${formatUSD(selectedSession.current_spend_usd ?? 0)} / ${formatUSD(selectedSession.spend_limit_usd ?? 0)}
          </p>
        )}
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5">
        <Select
          label="Refund session"
          hideLabel
          value={sessionId}
          onChange={(e) => setSessionId(e.target.value)}
          options={sessions.length === 0 ? [{ value: '', label: 'no sessions' }] : sessions.map((s) => ({ value: s.id, label: s.title || s.id.slice(0, 12) }))}
        />
        <Field label="Session refund amount" hideLabel value={amount} onChange={(e) => setAmount(e.target.value)} inputMode="decimal" placeholder="amount USD" />
      </div>
      <div className="flex gap-1.5 items-center">
        <Field label="Session refund reason" hideLabel value={reason} onChange={(e) => setReason(e.target.value)} placeholder="reason (required)" className="flex-1" />
        <Button size="compact" danger onClick={validateAndConfirm} disabled={busy}>Refund session</Button>
      </div>
      <ConfirmDialog
        open={confirmOpen}
        title="Confirm audited spend refund"
        body={`Credit ${formatUSD(Number(amount || 0))} back to session ${sessionId.slice(0, 12)} (${reason.trim()})? This records an irreversible ledger adjustment.`}
        confirmLabel="Confirm refund"
        danger
        onConfirm={() => void refund()}
        onCancel={() => setConfirmOpen(false)}
      />
      {history.length > 0 && (
        <div className="text-[12px]" aria-label="Refund history">
          <div className="font-semibold text-text">Recent refunds</div>
          <ul className="mt-1 space-y-0.5 font-mono text-label-secondary">
            {history.slice(0, 5).map((h) => (
              <li key={h.id}>{formatUSD(h.amount)} · {h.reason || 'no reason'} · {h.at}</li>
            ))}
          </ul>
        </div>
      )}
      {notice && <p role="status" className="text-[12px] text-text">{notice}</p>}
      {writeSettlementLabel(settlement.write) && (
        <p role="status" className="text-[12px] font-mono text-muted">{writeSettlementLabel(settlement.write)}</p>
      )}
    </div>
  );
}
